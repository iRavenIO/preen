package control

// The note of what is paused. It is written before the first signal, so that
// after a crash Preen still knows what it froze. It lies beside the folder of
// the log, so that Clear does not take it.

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"golang.org/x/sys/unix"
)

const (
	noteName   = "agents-paused.json"
	asideName  = "agents-paused.damaged"
	lockName   = "agents-paused.lock"
	maxNote    = 1 << 20
	maxName    = 256
	maxRawPath = 4096
)

var (
	// ErrDamaged says that the note is there and cannot be trusted. Nothing of
	// it is used.
	ErrDamaged = errors.New("the note of the paused programs is damaged")
	errBusy    = errors.New("another Preen is pausing or ending programs")
	errRefused = errors.New("not a process Preen signals")
)

type entry struct {
	Agent   string    `json:"agent"`
	Session string    `json:"session"`
	PID     int       `json:"pid"`
	Start   int64     `json:"start"`
	Path    string    `json:"path"`
	Depth   int       `json:"depth"`
	Time    time.Time `json:"time"`
}

type noteFile struct {
	Version int     `json:"version"`
	Entries []entry `json:"entries"`
}

// noteDir is the open folder of the note.
type noteDir struct{ fd int }

func (d noteDir) close() { unix.Close(d.fd) }

// openNoteDir opens the folder, which make creates.
func openNoteDir(path string, create bool) (noteDir, error) {
	if create {
		if err := os.MkdirAll(path, 0o700); err != nil {
			return noteDir{}, err
		}
	}
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return noteDir{}, err
	}
	var st unix.Stat_t
	err = unix.Fstat(fd, &st)
	if err == nil && int(st.Uid) != os.Geteuid() {
		err = errors.New("the folder of the note is not yours")
	}
	if err == nil && create && st.Mode&0o777 != 0o700 {
		err = unix.Fchmod(fd, 0o700)
	}
	if err != nil {
		unix.Close(fd)
		return noteDir{}, err
	}
	return noteDir{fd}, nil
}

// lock lets one engine act at a time. It does not wait.
func (d noteDir) lock() (func(), error) {
	fd, err := unix.Openat(d.fd, lockName, unix.O_RDWR|unix.O_CREAT|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
	if err != nil {
		return nil, err
	}
	if err := unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB); err != nil {
		unix.Close(fd)
		if errors.Is(err, unix.EWOULDBLOCK) {
			return nil, errBusy
		}
		return nil, err
	}
	return func() { unix.Close(fd) }, nil
}

func plain(s string, max int) bool {
	return s != "" && len(s) <= max && strings.IndexFunc(s, unicode.IsControl) < 0
}

// read gives the entries, or ErrDamaged for anything that Preen would not have
// written. No note is no entries.
func (d noteDir) read() ([]entry, error) {
	fd, err := unix.Openat(d.fd, noteName, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if errors.Is(err, unix.ENOENT) {
		return nil, nil
	}
	if errors.Is(err, unix.ELOOP) {
		return nil, ErrDamaged
	}
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), noteName)
	defer f.Close()
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return nil, err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG || int(st.Uid) != os.Geteuid() || st.Nlink != 1 || st.Size > maxNote {
		return nil, ErrDamaged
	}
	b, err := io.ReadAll(io.LimitReader(f, maxNote+1))
	if err != nil {
		return nil, err
	}
	var n noteFile
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if len(b) > maxNote || dec.Decode(&n) != nil || n.Version != 1 {
		return nil, ErrDamaged
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, ErrDamaged
	}
	for _, e := range n.Entries {
		if !plain(e.Agent, maxName) || !plain(e.Session, maxName) || e.PID <= 1 || e.Start <= 0 || e.Depth < 0 ||
			!plain(e.Path, maxRawPath) || !filepath.IsAbs(e.Path) {
			return nil, ErrDamaged
		}
	}
	return n.Entries, nil
}

// write replaces the note whole, and removes it when nothing is paused.
func (d noteDir) write(entries []entry) error {
	if len(entries) == 0 {
		if err := unix.Unlinkat(d.fd, noteName, 0); err != nil && !errors.Is(err, unix.ENOENT) {
			return err
		}
		return unix.Fsync(d.fd)
	}
	b, err := json.Marshal(noteFile{Version: 1, Entries: entries})
	if err != nil {
		return err
	}
	if len(b) > maxNote {
		return errors.New("too many programs to note")
	}
	const tmp = noteName + ".new"
	// Only the holder of the lock writes, so an old one is from a crash.
	_ = unix.Unlinkat(d.fd, tmp, 0)
	fd, err := unix.Openat(d.fd, tmp, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
	if err != nil {
		return err
	}
	f := os.NewFile(uintptr(fd), tmp)
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	if c := f.Close(); err == nil {
		err = c
	}
	if err == nil {
		err = unix.Renameat(d.fd, tmp, d.fd, noteName)
	}
	if err != nil {
		_ = unix.Unlinkat(d.fd, tmp, 0)
		return err
	}
	return unix.Fsync(d.fd)
}

// setAside keeps a damaged note for a person to look at, out of the way of the
// next one.
func (d noteDir) setAside() error {
	return unix.Renameat(d.fd, noteName, d.fd, asideName)
}

// IsDamaged says that err is that of a note that cannot be trusted.
func IsDamaged(err error) bool { return errors.Is(err, ErrDamaged) }
