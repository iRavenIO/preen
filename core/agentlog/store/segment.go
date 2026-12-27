package store

// The segments: one file of JSON lines per day in UTC. A line starts with its
// kind, time and ID, in that order, so that a reader can place it without
// decoding the whole line.

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/agentlog"
	"github.com/iRavenIO/preen/core/agentlog/look"
)

// maxLine is the longest line, its end included.
const maxLine = 1 << 20

// Action is a stored action.
type Action struct {
	agentlog.Action
}

// line is one line of a segment. An action that ended is written again in full
// with the same ID; the last line of an ID counts.
type line struct {
	K  string          `json:"k"`
	At int64           `json:"at"`
	ID string          `json:"id"`
	A  *Action         `json:"a,omitempty"`
	E  *agentlog.Entry `json:"e,omitempty"`
	U  *agentlog.Usage `json:"u,omitempty"`
	P  *programLine    `json:"p,omitempty"`
}

const (
	lineAction = "a"
	lineEntry  = "e"
	// A usage that changed is written again with the same ID, as an action is.
	lineUsage = "u"
	// A program that ran in the tree of an agent, see programs.go. Readers of
	// actions, words and calls take no such line.
	lineProgram = "p"
)

// plainText says that no string holds a control character other than a line
// end or a tab. The readers take them out, so one here is a fault.
func plainText(s ...string) bool {
	for _, v := range s {
		if strings.IndexFunc(v, func(r rune) bool { return r != '\n' && r != '\t' && unicode.IsControl(r) }) >= 0 {
			return false
		}
	}
	return true
}

func plainAction(a *Action) bool {
	return plainText(a.ID, a.Agent, a.Version, a.Session, a.ParentSession, a.Project, string(a.Kind),
		a.Tool, a.Target, a.Detail, string(a.Result), string(a.RefusedBy)) && plainText(a.Created...) &&
		!slices.ContainsFunc(a.Look, func(m look.Mark) bool { return !plainText(m.Rule, m.Why) })
}

func plainEntry(e *agentlog.Entry) bool {
	return plainText(e.ID, e.Agent, e.Session, e.ParentSession, string(e.Kind), e.Action, string(e.By),
		e.Text, e.Path, e.Removed, e.Added)
}

func plainUsage(u *agentlog.Usage) bool {
	return plainText(u.ID, u.Agent, u.Session, u.ParentSession, u.Project, u.Model)
}

func encode(l *line) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(l); err != nil {
		return nil, err
	}
	if b.Len() > maxLine {
		return nil, errors.New("agent log: the line is too long")
	}
	return b.Bytes(), nil
}

// head reads the kind, time and ID at the start of a line. A line that was cut
// does not end in a brace and is refused.
func head(b []byte) (kind byte, at int64, id []byte, ok bool) {
	rest, ok := bytes.CutPrefix(b, []byte(`{"k":"`))
	if !ok || len(rest) < 2 || b[len(b)-1] != '}' {
		return 0, 0, nil, false
	}
	kind = rest[0]
	rest, ok = bytes.CutPrefix(rest[1:], []byte(`","at":`))
	n := bytes.IndexByte(rest, ',')
	if !ok || n < 0 {
		return 0, 0, nil, false
	}
	at, err := strconv.ParseInt(string(rest[:n]), 10, 64)
	rest, ok = bytes.CutPrefix(rest[n:], []byte(`,"id":"`))
	end := bytes.IndexByte(rest, '"')
	if err != nil || !ok || end < 0 {
		return 0, 0, nil, false
	}
	return kind, at, rest[:end], true
}

func dayName(t time.Time) string { return t.UTC().Format("2006-01-02") + ".jsonl" }

// dayStart is the first moment of the day of a segment.
func dayStart(name string) time.Time {
	t, _ := time.Parse("2006-01-02", strings.TrimSuffix(name, ".jsonl"))
	return t
}

func isDayName(name string) bool {
	day, ok := strings.CutSuffix(name, ".jsonl")
	if !ok {
		return false
	}
	t, err := time.Parse("2006-01-02", day)
	return err == nil && t.Format("2006-01-02") == day
}

type segment struct {
	name string
	size int64
}

// segments lists the day files, oldest first. A link with such a name is not
// one and is never read.
func (d *folder) segments() ([]segment, error) {
	names, err := d.names()
	if err != nil {
		return nil, err
	}
	var out []segment
	for _, n := range names {
		var st unix.Stat_t
		if isDayName(n) && unix.Fstatat(d.fd, n, &st, unix.AT_SYMLINK_NOFOLLOW) == nil &&
			st.Mode&unix.S_IFMT == unix.S_IFREG {
			out = append(out, segment{n, st.Size})
		}
	}
	slices.SortFunc(out, func(a, b segment) int { return strings.Compare(a.name, b.name) })
	return out, nil
}

// appendLines adds whole lines to a day file. A line that a crash cut is closed
// first, so that it spoils only itself.
func (d *folder) appendLines(name string, b []byte) error {
	f, err := d.open(name, unix.O_RDWR|unix.O_APPEND|unix.O_CREAT)
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	if st.Size() > 0 {
		last := make([]byte, 1)
		if _, err := f.ReadAt(last, st.Size()-1); err != nil {
			return fmt.Errorf("agent log: %s: %w", name, err)
		}
		if last[0] != '\n' {
			b = append([]byte{'\n'}, b...)
		}
	}
	if _, err := f.Write(b); err != nil {
		return fmt.Errorf("agent log: cannot write %s: %w", name, err)
	}
	return f.Close()
}

// sync asks for the segments to be on the disk, before the cursors that rest
// on them are.
func (d *folder) sync(name string) error {
	f, err := d.open(name, unix.O_RDONLY)
	if errors.Is(err, unix.ENOENT) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	return unix.Fsync(int(f.Fd()))
}

// scan calls do for every line of a day file from the offset from, and gives
// where the last whole line ended and how many lines could not be read. A day
// that was removed meanwhile is empty.
func (d *folder) scan(ctx context.Context, name string, from int64,
	do func(l []byte, off int64, kind byte, at int64, id []byte) bool) (end int64, bad int, err error) {
	f, err := d.open(name, unix.O_RDONLY)
	if errors.Is(err, unix.ENOENT) {
		return from, 0, nil
	}
	if err != nil {
		return from, 0, err
	}
	defer f.Close()
	if _, err := f.Seek(from, io.SeekStart); err != nil {
		return from, 0, err
	}
	r := bufio.NewReaderSize(f, maxLine)
	off, long := from, false
	for n := 0; ; n++ {
		if n%1024 == 0 && ctx.Err() != nil {
			return off, bad, ctx.Err()
		}
		b, err := r.ReadSlice('\n')
		switch {
		case err == bufio.ErrBufferFull:
			off, long = off+int64(len(b)), true
			continue
		case err == io.EOF:
			if len(b) > 0 || long {
				bad++ // cut by a crash, or still being written
			}
			return off, bad, nil
		case err != nil:
			return off, bad, err
		}
		at := off
		off += int64(len(b))
		if long {
			long = false
			bad++
			continue
		}
		b = b[:len(b)-1]
		if len(b) == 0 {
			continue
		}
		kind, t, id, ok := head(b)
		if !ok {
			bad++
			continue
		}
		if !do(b, at, kind, t, id) {
			return off, bad, nil
		}
	}
}
