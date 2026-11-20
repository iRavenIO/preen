package fsx

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

// A SearchDir is a folder opened for search only (macOS O_SEARCH, which is
// O_EXEC with O_DIRECTORY). The handle lets the holder name what lies inside
// the folder, look at it and open it by name. It cannot list the folder: the
// type has no listing call, and the descriptor was not opened for reading.
//
// macOS keeps some folders, such as the one that holds the person's privacy
// database from macOS 27, closed for reading even to an app with Full Disk
// Access, but open for search. A walk through them must use this type.

// searchFlags opens a child folder for search, with no link followed.
const searchFlags = unix.O_NOFOLLOW | unix.O_SEARCH | unix.O_CLOEXEC

// searchRootFlags opens the root of a walk for search. O_NOFOLLOW_ANY covers
// every component and is refused together with O_NOFOLLOW, so the two are not
// mixed.
const searchRootFlags = unix.O_NOFOLLOW_ANY | unix.O_SEARCH | unix.O_CLOEXEC

// SearchDir is an open folder handle that may search and not read.
type SearchDir struct {
	fd int
}

// OpenRootSearch opens an absolute, already resolved path for search only. A
// symbolic link in any component, the last one included, is refused with
// ErrLink.
func OpenRootSearch(resolvedAbs string) (*SearchDir, error) {
	if !filepath.IsAbs(resolvedAbs) || strings.IndexByte(resolvedAbs, 0) >= 0 {
		return nil, fmt.Errorf("%w: root %q is not an absolute path", ErrName, resolvedAbs)
	}
	var fd int
	err := eintr(func() (err error) {
		fd, err = unix.Open(resolvedAbs, searchRootFlags, 0)
		return err
	})
	if err != nil {
		if err == unix.ELOOP {
			return nil, fmt.Errorf("%w: %s", ErrLink, resolvedAbs)
		}
		if err == unix.ENOTDIR {
			var st unix.Stat_t
			if unix.Lstat(resolvedAbs, &st) == nil && uint32(st.Mode)&unix.S_IFMT == unix.S_IFLNK {
				return nil, fmt.Errorf("%w: %s", ErrLink, resolvedAbs)
			}
		}
		return nil, &os.PathError{Op: "open", Path: resolvedAbs, Err: err}
	}
	return &SearchDir{fd: fd}, nil
}

// Close releases the handle. It is safe to call twice.
func (d *SearchDir) Close() error {
	if d == nil || d.fd < 0 {
		return nil
	}
	fd := d.fd
	d.fd = -1
	return unix.Close(fd)
}

// OpenDirSearch opens the folder called name inside d, again for search only.
// name is one component. A symbolic link is refused with ErrLink.
func (d *SearchDir) OpenDirSearch(name string) (*SearchDir, error) {
	if err := checkName(name); err != nil {
		return nil, err
	}
	fd, err := openDirAtFlags(d.fd, name, searchFlags)
	if err != nil {
		return nil, err
	}
	return &SearchDir{fd: fd}, nil
}

// Lstat describes name inside d, without following a link.
func (d *SearchDir) Lstat(name string) (Identity, unix.Stat_t, error) {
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
func (d *SearchDir) Identity() (Identity, error) {
	var st unix.Stat_t
	if err := eintr(func() error { return unix.Fstat(d.fd, &st) }); err != nil {
		return Identity{}, &os.PathError{Op: "fstat", Path: "<dir>", Err: err}
	}
	return identityOf(&st), nil
}

// OpenFile opens the plain file called name inside d for reading, with no
// link followed. It is the same call as Dir.OpenFile.
func (d *SearchDir) OpenFile(name string) (*os.File, error) {
	return openFileAt(d.fd, name)
}
