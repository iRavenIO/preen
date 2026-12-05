package nethist

import (
	"bytes"
	"io"
	"os"
	"regexp"
	"sort"
	"strconv"

	"golang.org/x/sys/unix"
)

// Cursor marks where the next page of History begins. It is opaque to the
// caller; History checks it strictly.
type Cursor string

// Page is one page of an app's requests, newest first.
type Page struct {
	Requests []Request `json:"requests"`
	// Next is the cursor of the next page; empty at the end. A page can hold
	// fewer requests than asked, even none, with Next not empty: the call
	// stopped at its read budget, and the next page goes on from there.
	Next Cursor `json:"next,omitempty"`
	// DroppedBefore is the time before which details were dropped to keep
	// the size limit, or 0.
	DroppedBefore int64 `json:"dropped_before,omitempty"`
	// Unreadable counts the lines this page skipped because they could not
	// be read.
	Unreadable int `json:"unreadable,omitempty"`
}

const (
	// MaxPage is the largest page History gives.
	MaxPage = 200
	// HistoryReadBudget is how many bytes of day files one History call reads
	// at most, so that it holds the store back only for a short time.
	HistoryReadBudget = 32 << 20
	// window is how much of a day file is held in memory at once.
	window = 256 << 10
)

var cursorRE = regexp.MustCompile(`^([0-9]{4}-[0-9]{2}-[0-9]{2}):(0|[1-9][0-9]{0,11})$`)

func makeCursor(day string, off int64) Cursor {
	return Cursor(day[:10] + ":" + strconv.FormatInt(off, 10))
}

// History gives the requests of one app, newest first, at most limit (1 to
// MaxPage), from before the cursor (the newest when empty). It reads the day
// files backwards and holds at most a window of one file in memory. One call
// reads at most HistoryReadBudget bytes: when that is spent it returns the
// page so far, which may hold fewer than limit requests or none, with Next
// where it stopped. Only an empty Next means there is nothing older.
func (s *Store) History(appKey string, before Cursor, limit int) (Page, error) {
	if limit < 1 || limit > MaxPage {
		return Page{}, ErrBadLimit
	}
	if checkText("app", appKey, maxText, true) != nil {
		return Page{}, ErrBadApp
	}
	return s.page(before, limit, func(r Request) bool { return r.AppKey == appKey })
}

// Blocked gives the blocked requests that match (every one when match is
// nil), newest first across the day files, at most limit (1 to MaxPage), from
// before the cursor (the newest when empty). Its cursor and its bound are
// those of History: one call reads at most HistoryReadBudget bytes of day
// files and holds one window of one file, and when the budget is spent it
// gives the requests so far with next where it stopped. Only an empty next
// means there is nothing older.
func (s *Store) Blocked(before string, limit int, match func(Request) bool) (reqs []Request, next string, err error) {
	if limit < 1 || limit > MaxPage {
		return nil, "", ErrBadLimit
	}
	p, err := s.page(Cursor(before), limit, func(r Request) bool { return r.Blocked && (match == nil || match(r)) })
	if err != nil {
		return nil, "", err
	}
	return p.Requests, string(p.Next), nil
}

// page reads the day files backwards from before and keeps the requests keep
// takes, at most limit.
func (s *Store) page(before Cursor, limit int, keep func(Request) bool) (Page, error) {
	startDay, startOff := "", int64(-1)
	if before != "" {
		m := cursorRE.FindStringSubmatch(string(before))
		if m == nil || !isDay(m[1]) {
			return Page{}, ErrBadCursor
		}
		off, err := strconv.ParseInt(m[2], 10, 64)
		if err != nil {
			return Page{}, ErrBadCursor
		}
		startDay, startOff = m[1]+".jsonl", off
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.dirfd < 0 {
		return Page{}, ErrClosed
	}
	p := Page{Requests: []Request{}, DroppedBefore: s.droppedBefore}
	budget := s.readBudget
	days := s.sortedDays()
	for i := len(days) - 1; i >= 0; i-- {
		day := days[i]
		if startDay != "" && day > startDay {
			continue
		}
		f, err := s.openFile(day, unix.O_RDONLY)
		if err != nil {
			continue
		}
		st, err := f.Stat()
		if err != nil {
			f.Close()
			continue
		}
		end := st.Size()
		if day == startDay {
			if startOff > end || !lineStart(f, startOff) {
				f.Close()
				return Page{}, ErrBadCursor
			}
			end = startOff
		}
		sc := &revScanner{f: f, pos: end}
		for {
			if budget <= 0 {
				f.Close()
				if sc.pos > 0 || i > 0 {
					p.Next = makeCursor(day, sc.pos)
				}
				return p, nil
			}
			before := sc.pos
			line, start, tooLong, ok := sc.next()
			if !ok {
				break
			}
			budget -= before - sc.pos
			if tooLong {
				p.Unreadable++
				continue
			}
			r, good := parseLine(line)
			if !good {
				p.Unreadable++
				continue
			}
			if !keep(r) {
				continue
			}
			p.Requests = append(p.Requests, r)
			if len(p.Requests) == limit {
				f.Close()
				if start > 0 || i > 0 {
					p.Next = makeCursor(day, start)
				}
				return p, nil
			}
		}
		f.Close()
	}
	return p, nil
}

// lineStart reports whether off is where a line begins.
func lineStart(f *os.File, off int64) bool {
	if off == 0 {
		return true
	}
	b := make([]byte, 1)
	_, err := f.ReadAt(b, off-1)
	return err == nil && b[0] == '\n'
}

// revScanner reads the lines of a file backwards from pos. It holds one
// window of the file.
type revScanner struct {
	f        io.ReaderAt
	pos      int64 // every line before pos is still to be read
	buf      []byte
	winStart int64
	failed   bool
}

// load fills the window with the bytes that end at end.
func (s *revScanner) load(end int64) bool {
	start := max(0, end-window)
	if s.buf == nil {
		s.buf = make([]byte, window)
	}
	n, err := s.f.ReadAt(s.buf[:end-start], start)
	if int64(n) != end-start && err != nil {
		s.failed = true
		return false
	}
	s.buf = s.buf[:end-start]
	s.winStart = start
	return true
}

func (s *revScanner) covers(end int64) bool {
	return s.buf != nil && s.winStart < end && end <= s.winStart+int64(len(s.buf))
}

// next gives the line that ends at pos, without its newline, and where it
// starts. A line longer than maxLine is reported with tooLong and no bytes.
// ok is false at the start of the file or after a read error.
func (s *revScanner) next() (line []byte, start int64, tooLong, ok bool) {
	if s.pos <= 0 || s.failed {
		return nil, 0, false, false
	}
	end := s.pos
	for attempt := 0; attempt < 2; attempt++ {
		if attempt == 1 || !s.covers(end) {
			if !s.load(end) {
				return nil, 0, false, false
			}
		}
		contentEnd := end - s.winStart
		if s.buf[contentEnd-1] == '\n' {
			contentEnd--
		}
		idx := bytes.LastIndexByte(s.buf[:contentEnd], '\n')
		if idx >= 0 || s.winStart == 0 {
			start = s.winStart + int64(idx+1)
			line = s.buf[idx+1 : contentEnd]
			s.pos = start
			if len(line)+1 > maxLine {
				return nil, start, true, true
			}
			return line, start, false, true
		}
		if s.winStart == max(0, end-window) && s.winStart+int64(len(s.buf)) == end {
			break // the window already reaches as far back as it can
		}
	}
	// The line is longer than a window: find its start without holding it.
	for {
		if !s.load(s.winStart) {
			return nil, 0, false, false
		}
		if i := bytes.LastIndexByte(s.buf, '\n'); i >= 0 {
			s.pos = s.winStart + int64(i+1)
			return nil, s.pos, true, true
		}
		if s.winStart == 0 {
			s.pos = 0
			return nil, 0, true, true
		}
	}
}

// recent reads the newest requests of each app, at most perApp each, reading
// at most budget bytes of the day files. It gives them newest first and the
// count of lines it could not read.
func (s *Store) recent(perApp int, budget int64) (map[string][]Request, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string][]Request{}
	bad := 0
	if s.dirfd < 0 {
		return out, 0
	}
	days := s.sortedDays()
	for i := len(days) - 1; i >= 0 && budget > 0; i-- {
		f, err := s.openFile(days[i], unix.O_RDONLY)
		if err != nil {
			continue
		}
		st, err := f.Stat()
		if err != nil {
			f.Close()
			continue
		}
		sc := &revScanner{f: f, pos: st.Size()}
		for budget > 0 {
			before := sc.pos
			line, _, tooLong, ok := sc.next()
			if !ok {
				break
			}
			budget -= before - sc.pos
			if tooLong {
				bad++
				continue
			}
			r, good := parseLine(line)
			if !good {
				bad++
				continue
			}
			if len(out[r.AppKey]) < perApp {
				out[r.AppKey] = append(out[r.AppKey], r)
			}
		}
		f.Close()
	}
	for k := range out {
		rs := out[k]
		sort.SliceStable(rs, func(i, j int) bool { return newer(rs[i], rs[j]) })
	}
	return out, bad
}

// newer orders requests newest first: by At, then by Seq.
func newer(a, b Request) bool {
	if a.At != b.At {
		return a.At > b.At
	}
	return a.Seq > b.Seq
}
