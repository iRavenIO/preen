//go:build darwin

package codesig

import (
	"path/filepath"

	"golang.org/x/sys/unix"
)

// entry is what one look at a path tells, with no link followed anywhere.
type entry struct {
	mode     uint32
	size     int64
	dev, ino uint64
}

func (e entry) isLink() bool      { return e.mode&unix.S_IFMT == unix.S_IFLNK }
func (e entry) isDir() bool       { return e.mode&unix.S_IFMT == unix.S_IFDIR }
func (e entry) isRegular() bool   { return e.mode&unix.S_IFMT == unix.S_IFREG }
func (e entry) same(o entry) bool { return e.dev == o.dev && e.ino == o.ino }

// lookChain looks at path without following a link in any component: the
// parent folder is opened with O_NOFOLLOW_ANY, which refuses a link anywhere
// in its path, and the last component is read with AT_SYMLINK_NOFOLLOW.
// The path must already be resolved.
func lookChain(path string) (entry, error) {
	parent, name := filepath.Split(path)
	if name == "" {
		return entry{}, ErrBadRequest
	}
	var fd int
	var err error
	for {
		fd, err = unix.Open(parent, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW_ANY|unix.O_CLOEXEC, 0)
		if err != unix.EINTR {
			break
		}
	}
	if err != nil {
		if err == unix.ELOOP {
			return entry{}, ErrLink
		}
		return entry{}, err
	}
	defer unix.Close(fd)
	var st unix.Stat_t
	for {
		err = unix.Fstatat(fd, name, &st, unix.AT_SYMLINK_NOFOLLOW)
		if err != unix.EINTR {
			break
		}
	}
	if err != nil {
		return entry{}, err
	}
	e := entry{mode: uint32(st.Mode), size: st.Size, dev: uint64(st.Dev), ino: uint64(st.Ino)}
	if e.isLink() {
		return e, ErrLink
	}
	return e, nil
}
