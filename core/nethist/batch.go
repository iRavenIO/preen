package nethist

import (
	"encoding/json"
	"fmt"

	"golang.org/x/sys/unix"
)

// AppendAll stores ended requests that never went through AddOpen, all or
// none: when a day file cannot be written, the files are cut back and nothing
// is counted. A request that is not valid or too long for a line is left out.
func (s *Store) AppendAll(rs []Request) error {
	var days []string
	lines := map[string][]byte{}
	var kept []Request
	for _, r := range rs {
		if r.Valid() != nil {
			continue
		}
		line, err := json.Marshal(r)
		if err != nil || len(line)+1 > maxLine {
			continue
		}
		name := dayName(r.At)
		if lines[name] == nil {
			days = append(days, name)
		}
		lines[name] = append(append(lines[name], line...), '\n')
		kept = append(kept, r)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.dirfd < 0 {
		return ErrClosed
	}
	before := map[string]int64{}
	for _, name := range days {
		size, had := s.days[name]
		if !had {
			size = -1
		}
		before[name] = size
		if err := s.writeLine(name, lines[name]); err != nil {
			s.cutBack(before)
			return fmt.Errorf("nethist: the batch was not stored: %w", err)
		}
	}
	for _, r := range kept {
		s.count(r, false)
	}
	if s.dropOld() {
		// The records are stored: a failure here must not ask for them again.
		_ = s.flushLocked()
	}
	return nil
}

// cutBack gives each day file the size it had; -1 means it was not there.
func (s *Store) cutBack(before map[string]int64) {
	for name, size := range before {
		f, err := s.openFile(name, unix.O_WRONLY)
		if err != nil {
			continue // never opened, so never written
		}
		if size < 0 {
			if unix.Unlinkat(s.dirfd, name, 0) == nil {
				delete(s.days, name)
			}
		} else if f.Truncate(size) == nil {
			s.days[name] = size
		}
		f.Close()
	}
}
