package store

// The memory of duplicates: a resumed or forked session copies old lines, so a
// call already stored under another session is not stored again.

import (
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"sync"

	"golang.org/x/sys/unix"
)

// maxSeenCalls bounds the calls remembered. Past it the oldest are forgotten,
// and a copy of one of those is stored a second time, under its new session.
const maxSeenCalls = 200_000

const seenRecord = 16

type seen struct {
	most  int
	calls map[uint64]uint64 // hash of agent and call to hash of the session
	order []uint64          // the calls, oldest first
	added []byte            // records not written yet
	lines int               // records in the file
}

func hashOf(parts ...string) uint64 {
	h := sha256.New()
	for _, p := range parts {
		h.Write([]byte(p))
		h.Write([]byte{0})
	}
	return binary.LittleEndian.Uint64(h.Sum(nil))
}

func (s *seen) put(call, session uint64) {
	if _, ok := s.calls[call]; ok {
		return
	}
	s.calls[call] = session
	s.order = append(s.order, call)
	for len(s.order) > s.most {
		delete(s.calls, s.order[0])
		s.order = s.order[1:]
	}
}

func (d *folder) loadSeen(most int) *seen {
	s := &seen{most: most, calls: map[uint64]uint64{}}
	b, err := d.read(seenName, int64(4*most*seenRecord))
	if err != nil {
		if !errors.Is(err, unix.ENOENT) {
			unix.Unlinkat(d.fd, seenName, 0) // made anew
		}
		return s
	}
	for ; len(b) >= seenRecord; b = b[seenRecord:] {
		s.put(binary.LittleEndian.Uint64(b), binary.LittleEndian.Uint64(b[8:]))
		s.lines++
	}
	if len(b) > 0 {
		s.lines = 2*most + 1 // a cut record: write the file anew
	}
	return s
}

// keptSeen is the memory of duplicates between two collections, so that the
// file is not read and built again while it is the one that was left.
type keptSeen struct {
	mu   sync.Mutex
	dir  string
	mark seenMark
	s    *seen
}

type seenMark struct {
	dev, ino   uint64
	size       int64
	sec, nanos int64
}

func (d *folder) seenMark() (seenMark, bool) {
	var st unix.Stat_t
	if unix.Fstatat(d.fd, seenName, &st, unix.AT_SYMLINK_NOFOLLOW) != nil {
		return seenMark{}, false
	}
	return seenMark{uint64(st.Dev), st.Ino, st.Size, int64(st.Mtim.Sec), int64(st.Mtim.Nsec)}, true
}

// take gives what was kept of the folder, when its file is still the same. It
// is given once: the one who takes it puts it back after its records are saved.
func (k *keptSeen) take(d *folder, dir string, most int) *seen {
	k.mu.Lock()
	defer k.mu.Unlock()
	s := k.s
	if s == nil || k.dir != dir || s.most != most {
		return nil
	}
	k.s = nil
	if mark, ok := d.seenMark(); !ok || mark != k.mark {
		return nil
	}
	return s
}

func (k *keptSeen) put(d *folder, dir string, s *seen) {
	mark, ok := d.seenMark()
	if s == nil || len(s.added) > 0 || !ok {
		return
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	k.dir, k.mark, k.s = dir, mark, s
}

func (k *keptSeen) drop(dir string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.dir == dir {
		k.s = nil
	}
}

func record(b []byte, call, session uint64) []byte {
	return binary.LittleEndian.AppendUint64(binary.LittleEndian.AppendUint64(b, call), session)
}

// claim says whether the call may be stored under the session, and remembers it.
func (s *seen) claim(call, session uint64) bool {
	if have, ok := s.calls[call]; ok {
		return have == session
	}
	s.put(call, session)
	s.added = record(s.added, call, session)
	return true
}

// save appends what is new, and writes the file anew when it holds twice the
// bound.
func (d *folder) saveSeen(s *seen) error {
	if len(s.added) == 0 {
		return nil
	}
	if s.lines+len(s.added)/seenRecord > 2*s.most {
		var b []byte
		for _, call := range s.order {
			b = record(b, call, s.calls[call])
		}
		if err := d.replace(seenName, b, nil); err != nil {
			return err
		}
		s.lines, s.added = len(s.order), nil
		return nil
	}
	f, err := d.open(seenName, unix.O_WRONLY|unix.O_APPEND|unix.O_CREAT)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := f.Write(s.added); err != nil {
		return err
	}
	s.lines += len(s.added) / seenRecord
	s.added = nil
	return f.Close()
}
