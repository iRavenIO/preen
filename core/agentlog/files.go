package agentlog

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/fsx"
)

// files is how every reader finds and opens session files. A reader adds which
// files they are and what one of their lines means.
type files struct {
	uid uint32 // the person; a file of another owner is not read
}

func newFiles() files { return files{uid: uint32(os.Getuid())} }

// splitPath gives the names of a path below home, when none of them leads
// elsewhere.
func splitPath(path string) ([]string, bool) {
	p := strings.Split(path, "/")
	for _, s := range p {
		if s == "" || s == "." || s == ".." || strings.ContainsRune(s, 0) {
			return nil, false
		}
	}
	return p, true
}

// openHome opens the home folder. Links in the path of home itself are
// followed; below it none is.
func openHome(home string) (*fsx.Dir, error) {
	resolved, err := filepath.EvalSymlinks(home)
	if err != nil {
		return nil, err
	}
	return fsx.OpenRoot(resolved)
}

func (c files) plainFile(st *unix.Stat_t) bool {
	return uint32(st.Mode)&unix.S_IFMT == unix.S_IFREG && st.Uid == c.uid
}

// open opens a session file with no link followed. What is no plain file of the
// person is not opened.
func (c files) open(home string, parts []string) (*os.File, unix.Stat_t, error) {
	var st unix.Stat_t
	d, err := openHome(home)
	if err != nil {
		return nil, st, err
	}
	defer func() { d.Close() }()
	for _, name := range parts[:len(parts)-1] {
		next, err := d.OpenDir(name)
		if err != nil {
			if errors.Is(err, fsx.ErrLink) {
				err = ErrNotPlain
			}
			return nil, st, err
		}
		d.Close()
		d = next
	}
	last := parts[len(parts)-1]
	_, before, err := d.Lstat(last)
	if err != nil {
		return nil, st, err
	}
	if !c.plainFile(&before) {
		return nil, st, ErrNotPlain
	}
	f, err := d.OpenFile(last)
	if err != nil {
		if errors.Is(err, fsx.ErrLink) {
			err = ErrNotPlain
		}
		return nil, st, err
	}
	// The name may lead elsewhere since the look: judge what was opened.
	if err := unix.Fstat(int(f.Fd()), &st); err != nil || !c.plainFile(&st) {
		f.Close()
		return nil, st, ErrNotPlain
	}
	return f, st, nil
}

type search struct {
	c       files
	isFile  func(path string) bool // whether a path is one of the agent's session files
	ctx     context.Context
	since   time.Time
	found   Found
	entries int
}

// each calls do for every entry of d, up to the limit of entries.
func (s *search) each(d *fsx.Dir, rel string, do func(e fsx.Entry, path string, st *unix.Stat_t)) error {
	list, err := d.List()
	if err != nil {
		s.found.Unreadable = append(s.found.Unreadable, rel)
		return nil
	}
	for _, e := range list {
		if err := s.ctx.Err(); err != nil {
			return err
		}
		if s.entries++; s.entries > maxEntries {
			s.found.Cut = true
			return nil
		}
		_, st, err := d.Lstat(e.Name)
		if err != nil {
			continue // gone since the list
		}
		do(e, rel+"/"+e.Name, &st)
	}
	return s.ctx.Err()
}

// enter opens the folder name below d. A link is noted, not followed.
func (s *search) enter(d *fsx.Dir, name, path string) *fsx.Dir {
	sub, err := d.OpenDir(name)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			s.found.Unreadable = append(s.found.Unreadable, path)
		}
		return nil
	}
	return sub
}

func isLink(st *unix.Stat_t) bool { return uint32(st.Mode)&unix.S_IFMT == unix.S_IFLNK }
func isDir(st *unix.Stat_t) bool  { return uint32(st.Mode)&unix.S_IFMT == unix.S_IFDIR }

func (s *search) file(path string, st *unix.Stat_t) {
	if !s.isFile(path) {
		return
	}
	if !s.c.plainFile(st) {
		s.found.Unreadable = append(s.found.Unreadable, path)
		return
	}
	mod := time.Unix(int64(st.Mtim.Sec), int64(st.Mtim.Nsec))
	if !s.since.IsZero() && mod.Before(s.since) {
		return
	}
	s.found.Files = append(s.found.Files, File{Path: path, Size: st.Size, ModTime: mod})
}

// discover walks the folders of one agent and gives its files, newest first.
func discover(ctx context.Context, c files, home string, since time.Time, isFile func(string) bool,
	walk func(*search, *fsx.Dir) error) (Found, error) {
	s := &search{c: c, ctx: ctx, since: since, isFile: isFile}
	d, err := openHome(home)
	if err != nil {
		return Found{}, err
	}
	defer d.Close()
	err = walk(s, d)
	if err == nil {
		err = ctx.Err()
	}
	slices.SortFunc(s.found.Files, func(a, b File) int {
		if n := b.ModTime.Compare(a.ModTime); n != 0 {
			return n
		}
		return strings.Compare(a.Path, b.Path)
	})
	if len(s.found.Files) > MaxFiles {
		s.found.Files, s.found.Cut = s.found.Files[:MaxFiles], true
	}
	return s.found, err
}

// same says whether the file still is the one the cursor read: the same file,
// not shorter, and with a line end just before the offset.
func same(f *os.File, st *unix.Stat_t, from Cursor) bool {
	if from.Dev != uint64(uint32(st.Dev)) || from.Ino != st.Ino || from.Offset < 0 || from.Offset > st.Size {
		return false
	}
	// Inside a line that is passed over there is no line end before the offset.
	if from.Offset == 0 || from.Skipping {
		return true
	}
	var b [1]byte
	_, err := f.ReadAt(b[:], from.Offset-1)
	return err == nil && b[0] == '\n'
}

// follow reads the new lines of a file that only grows. parse gives what one
// line means; it may keep in the cursor what later lines need.
func (c files) follow(ctx context.Context, home string, parts []string, from Cursor, keep Keep,
	parse func(text []byte, state *Cursor) ([]event, int)) (Batch, error) {
	f, st, err := c.open(home, parts)
	if err != nil {
		return Batch{Cursor: from}, err
	}
	defer f.Close()
	if !same(f, &st, from) {
		from = Cursor{Dev: uint64(uint32(st.Dev)), Ino: st.Ino}
	}
	j := newJoin(ctx, from, home)
	// Only up to the size at the look, so a file that grows ends the read.
	lines := newLineReader(io.NewSectionReader(f, from.Offset, st.Size-from.Offset))
	lines.lengths = keep == Everything
	offset := from.Offset
	for {
		if j.full() {
			j.batch.More = true
			break
		}
		if j.batch.Cursor.Skipping {
			size, ended, err := lines.skip(ctx)
			offset += size
			if err == io.EOF {
				break
			}
			if err != nil {
				return j.result(offset), err
			}
			if !ended {
				// The rest waits for the next read.
				j.batch.More = true
				break
			}
			j.batch.Cursor.Skipping = false
			continue
		}
		l, err := lines.next(ctx)
		if err == io.EOF {
			break
		}
		if err == errUnended {
			offset += l.size
			j.batch.Unreadable++
			j.batch.Cursor.Skipping = true
			continue
		}
		if err != nil {
			return j.result(offset), err
		}
		offset += l.size
		if l.bad {
			j.batch.Unreadable++
			continue
		}
		events, unreadable := parse(l.text, &j.batch.Cursor)
		j.batch.Unreadable += unreadable
		for _, e := range events {
			j.add(e)
		}
	}
	return j.result(offset), nil
}
