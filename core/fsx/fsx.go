// Package fsx is the only place that opens, stats and walks files for the
// scanner. Everything goes through directory handles and calls that never
// follow a symbolic link, so a link planted below a rule's folder cannot
// lead the engine somewhere else.
package fsx

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

// ErrLink is wrapped by errors that mean a symbolic link was met where a
// real folder was required.
var ErrLink = errors.New("fsx: symbolic link")

// ErrName is returned for a name that is not a single plain component.
var ErrName = errors.New("fsx: invalid name")

// Identity says which object a name led to, and what kind it is.
type Identity struct {
	Dev   uint64
	Ino   uint64
	Type  uint32 // mode & S_IFMT
	Birth time.Time
}

func identityOf(st *unix.Stat_t) Identity {
	return Identity{
		Dev:   uint64(uint32(st.Dev)),
		Ino:   st.Ino,
		Type:  uint32(st.Mode) & unix.S_IFMT,
		Birth: time.Unix(int64(st.Btim.Sec), int64(st.Btim.Nsec)),
	}
}

// Dir is an open directory handle.
type Dir struct {
	fd int
}

const dirFlags = unix.O_NOFOLLOW | unix.O_DIRECTORY | unix.O_RDONLY | unix.O_CLOEXEC

// rootFlags uses O_NOFOLLOW_ANY, which covers every component. The kernel
// refuses it together with O_NOFOLLOW (EINVAL), so the two are not mixed.
const rootFlags = unix.O_NOFOLLOW_ANY | unix.O_DIRECTORY | unix.O_RDONLY | unix.O_CLOEXEC

func eintr(f func() error) error {
	for {
		err := f()
		if err != unix.EINTR {
			return err
		}
	}
}

// OpenRoot opens an absolute, already resolved path. A symbolic link in any
// component, the last one included, is refused with ErrLink.
func OpenRoot(resolvedAbs string) (*Dir, error) {
	if !filepath.IsAbs(resolvedAbs) || strings.IndexByte(resolvedAbs, 0) >= 0 {
		return nil, fmt.Errorf("%w: root %q is not an absolute path", ErrName, resolvedAbs)
	}
	var fd int
	err := eintr(func() (err error) {
		fd, err = unix.Open(resolvedAbs, rootFlags, 0)
		return err
	})
	if err != nil {
		if err == unix.ELOOP {
			return nil, fmt.Errorf("%w: %s", ErrLink, resolvedAbs)
		}
		if err == unix.ENOTDIR {
			// A link as the last component gives ENOTDIR with O_DIRECTORY on
			// some systems, so ask what is really there.
			var st unix.Stat_t
			if unix.Lstat(resolvedAbs, &st) == nil && uint32(st.Mode)&unix.S_IFMT == unix.S_IFLNK {
				return nil, fmt.Errorf("%w: %s", ErrLink, resolvedAbs)
			}
		}
		return nil, &os.PathError{Op: "open", Path: resolvedAbs, Err: err}
	}
	return &Dir{fd: fd}, nil
}

func checkName(name string) error {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\x00") {
		return fmt.Errorf("%w: %q", ErrName, name)
	}
	return nil
}

// Close releases the handle. It is safe to call twice.
func (d *Dir) Close() error {
	if d == nil || d.fd < 0 {
		return nil
	}
	fd := d.fd
	d.fd = -1
	return unix.Close(fd)
}

// openDirAt opens one folder below fd without following a link. A link, which
// the kernel reports as ENOTDIR or ELOOP, is told apart from a plain file.
func openDirAt(fd int, name string) (int, error) {
	return openDirAtFlags(fd, name, dirFlags)
}

// openDirAtFlags is openDirAt with the open flags given.
func openDirAtFlags(fd int, name string, flags int) (int, error) {
	var nfd int
	err := eintr(func() (err error) {
		nfd, err = unix.Openat(fd, name, flags, 0)
		return err
	})
	if err == nil {
		return nfd, nil
	}
	if err == unix.ENOTDIR || err == unix.ELOOP {
		var st unix.Stat_t
		if unix.Fstatat(fd, name, &st, unix.AT_SYMLINK_NOFOLLOW) == nil &&
			uint32(st.Mode)&unix.S_IFMT == unix.S_IFLNK {
			return -1, fmt.Errorf("%w: %s", ErrLink, name)
		}
	}
	return -1, &os.PathError{Op: "openat", Path: name, Err: err}
}

// OpenDir opens the folder called name inside d. name is one component. A
// symbolic link is refused with ErrLink.
func (d *Dir) OpenDir(name string) (*Dir, error) {
	if err := checkName(name); err != nil {
		return nil, err
	}
	fd, err := openDirAt(d.fd, name)
	if err != nil {
		return nil, err
	}
	return &Dir{fd: fd}, nil
}

// Lstat describes name inside d, without following a link.
func (d *Dir) Lstat(name string) (Identity, unix.Stat_t, error) {
	if err := checkName(name); err != nil {
		return Identity{}, unix.Stat_t{}, err
	}
	var st unix.Stat_t
	if err := eintr(func() error { return unix.Fstatat(d.fd, name, &st, unix.AT_SYMLINK_NOFOLLOW) }); err != nil {
		return Identity{}, unix.Stat_t{}, &os.PathError{Op: "fstatat", Path: name, Err: err}
	}
	return identityOf(&st), st, nil
}

// Identity describes the folder the handle points at.
func (d *Dir) Identity() (Identity, error) {
	var st unix.Stat_t
	if err := eintr(func() error { return unix.Fstat(d.fd, &st) }); err != nil {
		return Identity{}, &os.PathError{Op: "fstat", Path: "<dir>", Err: err}
	}
	return identityOf(&st), nil
}

// reopen opens the folder again as a fresh handle, with its own read
// position. The name "." refers to the handle itself, so no path is walked.
func (d *Dir) reopen() (int, error) {
	return openDirAt(d.fd, ".")
}

// readNames lists a folder through a fresh handle, in directory order.
func readNames(fd int) ([]string, error) {
	f := os.NewFile(uintptr(fd), "dir")
	defer f.Close()
	return f.Readdirnames(-1)
}

// Names lists the entries of the folder, sorted, without "." and "..".
func (d *Dir) Names() ([]string, error) {
	fd, err := d.reopen()
	if err != nil {
		return nil, err
	}
	names, err := readNames(fd)
	sort.Strings(names)
	return names, err
}

// Path returns the path the system reports for the handle. It is for checks
// and messages only: never open anything by it.
func (d *Dir) Path() (string, error) {
	var buf [1024]byte
	_, _, e := unix.Syscall(unix.SYS_FCNTL, uintptr(d.fd), unix.F_GETPATH, uintptr(unsafe.Pointer(&buf[0])))
	if e != 0 {
		return "", &os.PathError{Op: "fcntl", Path: "<dir>", Err: e}
	}
	n := 0
	for n < len(buf) && buf[n] != 0 {
		n++
	}
	if n == 0 {
		return "", errors.New("fsx: empty path for handle")
	}
	return string(buf[:n]), nil
}
