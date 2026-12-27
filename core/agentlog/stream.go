package agentlog

import (
	"bytes"
	"context"
	"io"
)

// stream reads a JSON file that may be far larger than memory should hold. The
// values of its list "messages", at the top or below "$set", come one at a
// time; what stands around them comes as one value with an empty list. Long
// strings are cut as by the line reader.
type stream struct {
	c     cutter
	lines bool // one value in each line
	// of names another list than "messages", as the JSON writes its key.
	of string

	// around is what stands around the list, kept while inside it.
	around    []byte
	aroundBad bool
	item      []byte
	junk      []byte
	list      int  // the depth inside the list, 0 outside it
	in        bool // inside an item
	set       bool // below "$set"
	headed    bool // head was given
	key       []byte
	start     int // where the current string starts

	// head is given the values before a list, message one item, value what a
	// whole value was, and end the offset after a line. A false from message or
	// value ends the reading.
	head    func([]byte)
	message func(item []byte, bad bool, after int64, list int) bool
	value   func(v []byte, bad bool) bool
	end     func(after int64)
}

func (s *stream) listKey() string {
	if s.of == "" {
		return `"messages"`
	}
	return s.of
}

// inside starts the stream in the list, where an earlier read stopped.
func (s *stream) inside(list int) {
	s.around = []byte(`{"messages":[`)
	if list > 2 {
		s.around, s.set = []byte(`{"$set":{"messages":[`), true
	}
	s.list, s.c.depth, s.c.out = list, list, s.junk[:0]
}

func (s *stream) reset() {
	lengths := s.c.lengths
	s.c = cutter{out: s.c.out[:0], lengths: lengths}
	if s.list > 0 {
		s.c.out = s.around[:0]
	}
	s.list, s.in, s.set, s.key = 0, false, false, s.key[:0]
}

// feed takes the bytes at offset. It gives false when a callback ended the
// reading.
func (s *stream) feed(p []byte, offset int64) bool {
	c := &s.c
	for i := 0; i < len(p); i++ {
		b := p[i]
		if s.lines && b == '\n' {
			// A line that is not one whole value is given as it is, as bad.
			if c.depth != 0 || c.inStr || s.list > 0 || len(bytes.TrimSpace(c.out)) > 0 {
				if !s.value(nil, true) {
					return false
				}
			}
			s.reset()
			s.end(offset + int64(i) + 1)
			continue
		}
		if c.inStr {
			if c.escape == 0 && b != '"' && b != '\\' {
				j := i + 1
				for j < len(p) && p[j] != '"' && p[j] != '\\' && !(s.lines && p[j] == '\n') {
					j++
				}
				c.feed(p[i:j])
				i = j - 1
				continue
			}
			c.feed(p[i : i+1])
			if !c.inStr && s.list == 0 {
				s.key = append(s.key[:0], c.out[min(s.start, len(c.out)):]...)
			}
			continue
		}
		outside := s.list > 0 && !s.in // between the items
		switch {
		case outside && b == '{' && c.depth == s.list:
			s.in, c.out, c.bad = true, s.item[:0], false
			c.feed(p[i : i+1])
		case outside && b == ']' && c.depth == s.list:
			c.out, c.bad, s.list = s.around, s.aroundBad, 0
			c.feed(p[i : i+1])
		case outside && (b == '{' || b == '[' || b == '"' || b == '}' || b == ']'):
			// Something that is no message stands in the list: it is read over.
			c.out = s.junk[:0]
			c.feed(p[i : i+1])
			s.junk = c.out
		case outside:
		case b == '"':
			s.start = len(c.out)
			c.feed(p[i : i+1])
		case b == '[' && s.list == 0 && string(s.key) == s.listKey() && (c.depth == 1 || c.depth == 2 && s.set):
			c.feed(p[i : i+1])
			s.list, s.around, s.aroundBad = c.depth, c.out, c.bad
			// Once: a file that opens the list again and again must not be
			// copied each time.
			if !s.headed {
				s.headed = true
				head := append(bytes.Clone(s.around), ']', '}')
				if c.depth > 2 {
					head = append(head, '}')
				}
				s.head(head)
			}
			c.out = s.junk[:0]
		default:
			c.feed(p[i : i+1])
			switch {
			case b == '{' && s.list == 0 && c.depth == 2:
				s.set = string(s.key) == `"$set"`
			case b == '}' && s.in && c.depth == s.list:
				s.in = false
				item, bad := c.out, c.bad
				s.item, c.out, c.bad = item, s.junk[:0], false
				if !s.message(item, bad, offset+int64(i)+1, s.list) {
					return false
				}
			case b == '}' && s.list == 0 && c.depth == 0:
				v, bad := c.out, c.bad
				if !s.value(v, bad) {
					return false
				}
				c.out, c.bad, s.set, s.key = v[:0], false, false, s.key[:0]
			}
		}
	}
	return true
}

// read feeds r, which starts at offset. It gives false when a callback ended
// the reading, and whole when the last value was closed.
func (s *stream) read(ctx context.Context, r io.Reader, offset int64) (ran, whole bool, err error) {
	buf := make([]byte, 64<<10)
	for {
		if err := ctx.Err(); err != nil {
			return false, false, err
		}
		n, err := r.Read(buf)
		if !s.feed(buf[:n], offset) {
			return false, false, nil
		}
		offset += int64(n)
		if err == io.EOF {
			return true, s.c.depth == 0 && !s.c.inStr && s.list == 0, nil
		}
		if err != nil {
			return false, false, err
		}
	}
}
