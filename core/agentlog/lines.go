package agentlog

import (
	"bufio"
	"context"
	"crypto/rand"
	"errors"
	"io"
	"strconv"
	"strings"
)

// maxUnended is the most bytes of one line that are read. Past it the line
// counts as unreadable and is passed over, so that a file with no line end is
// not read from its start at every run. A test lowers it.
var maxUnended int64 = 64 << 20

// errUnended comes with the bytes of the line read so far.
var errUnended = errors.New("agentlog: a line is too long")

// lineReader gives the lines of a session file one at a time. It never holds a
// whole line: of each JSON string only the first MaxString bytes are kept, and
// a cut string ends in "…". What is left is valid JSON when the line was.
type lineReader struct {
	r   *bufio.Reader
	buf []byte
	// lengths writes after the "…" of a cut string how long the whole string
	// was; uncut takes it off again.
	lengths bool
}

// cutMark starts the length of a cut string. It is new in every process, so
// no session file can hold it and name a false length.
var cutMark = "\x00" + rand.Text() + ":"

// uncut gives what was kept of a string, how many bytes the whole string had,
// and whether the line reader cut it.
func uncut(s string) (kept string, length int64, cut bool) {
	if i := strings.LastIndex(s, cutMark); i >= 0 {
		if n, err := strconv.ParseInt(s[i+len(cutMark):], 10, 64); err == nil {
			return s[:i], n, true
		}
	}
	return s, int64(len(s)), false
}

type line struct {
	text []byte // valid until the next call
	size int64  // bytes of the file, the newline included
	bad  bool   // too long or too deep even after the cut
}

func newLineReader(r io.Reader) *lineReader {
	return &lineReader{r: bufio.NewReaderSize(r, 64<<10)}
}

// cutter holds the state of one line between the chunks of the file.
type cutter struct {
	out     []byte
	depth   int
	inStr   bool
	kept    int // bytes of the current string
	cut     bool
	escape  int // bytes still to come of an escape
	unicode bool
	bad     bool

	lengths bool
	total   int64 // decoded bytes of the current string, also those dropped
	code    int   // the value of a \u escape
}

// hexDigit is the value of one digit of a \u escape.
func hexDigit(b byte) int {
	switch {
	case b >= '0' && b <= '9':
		return int(b - '0')
	case b|0x20 >= 'a' && b|0x20 <= 'f':
		return int(b|0x20-'a') + 10
	}
	return 0
}

// escaped is how many bytes of UTF-8 a \u escape stands for. Each half of a
// surrogate pair gives two of its four.
func escaped(code int) int64 {
	switch {
	case code < 0x80:
		return 1
	case code < 0x800, code >= 0xd800 && code < 0xe000:
		return 2
	}
	return 3
}

func (c *cutter) emit(b ...byte) {
	if len(c.out)+len(b) > MaxLine {
		c.bad = true
	}
	if !c.bad {
		c.out = append(c.out, b...)
	}
}

func (c *cutter) feed(p []byte) {
	for i := 0; i < len(p); i++ {
		b := p[i]
		switch {
		case !c.inStr:
			switch b {
			case '"':
				c.inStr, c.kept, c.cut, c.total = true, 0, false, 0
			case '{', '[':
				if c.depth++; c.depth > MaxDepth {
					c.bad = true
				}
			case '}', ']':
				c.depth--
			}
			c.emit(b)
		case c.escape > 0:
			// The byte after a backslash says how long the escape is.
			if c.unicode {
				c.code = c.code<<4 | hexDigit(b)
				if c.escape--; c.escape == 0 {
					c.total += escaped(c.code)
				}
			} else if b == 'u' {
				c.unicode, c.escape, c.code = true, 4, 0
			} else {
				c.escape = 0
				c.total++
			}
			if !c.cut {
				c.emit(b)
				c.kept++
			}
		case b == '\\':
			c.escape, c.unicode = 1, false
			// An escape is kept whole or not at all.
			if c.kept+6 > MaxString {
				c.cut = true
			}
			if !c.cut {
				c.emit(b)
				c.kept++
			}
		case b == '"':
			c.inStr = false
			if c.cut {
				c.emit([]byte("…")...)
				// Past the limit of a line on purpose: the same lines are too
				// long with and without the lengths.
				if c.lengths && !c.bad {
					c.out = append(c.out, `\u0000`+cutMark[1:]+strconv.FormatInt(c.total, 10)...)
				}
			}
			c.emit(b)
		default:
			// A run of plain bytes is taken at once.
			j := i + 1
			for j < len(p) && p[j] != '"' && p[j] != '\\' {
				j++
			}
			c.total += int64(j - i)
			if !c.cut {
				n := min(j-i, MaxString-c.kept)
				c.emit(p[i : i+n]...)
				c.kept += n
				c.cut = n < j-i
			}
			i = j - 1
		}
	}
}

// skip passes over the rest of a line, at most maxUnended bytes of it. ended
// says that its end was reached.
func (l *lineReader) skip(ctx context.Context) (size int64, ended bool, err error) {
	for size <= maxUnended {
		if err := ctx.Err(); err != nil {
			return size, false, err
		}
		p, err := l.r.ReadSlice('\n')
		size += int64(len(p))
		switch {
		case err == nil:
			return size, true, nil
		case err != bufio.ErrBufferFull:
			return size, false, err
		}
	}
	return size, false, nil
}

// next returns the next whole line. A last line without a newline is not
// returned: io.EOF.
func (l *lineReader) next(ctx context.Context) (line, error) {
	c := cutter{out: l.buf[:0], lengths: l.lengths}
	var size int64
	for {
		if err := ctx.Err(); err != nil {
			return line{}, err
		}
		p, err := l.r.ReadSlice('\n')
		size += int64(len(p))
		whole := err == nil
		if whole {
			p = p[:len(p)-1]
		}
		c.feed(p)
		l.buf = c.out
		switch {
		case whole:
			return line{text: c.out, size: size, bad: c.bad}, nil
		case size > maxUnended:
			return line{size: size}, errUnended
		case err != bufio.ErrBufferFull:
			return line{}, err
		}
	}
}
