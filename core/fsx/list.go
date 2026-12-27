package fsx

import (
	"fmt"
	"os"
	"sort"

	"golang.org/x/sys/unix"
)

// Entry is one name in a folder and the kind of object the system reports for
// it: S_IFDIR, S_IFREG, S_IFLNK, or S_IFMT itself for any other kind (a pipe,
// a device, a socket).
type Entry struct {
	Name string
	Type uint32
}

// List lists the folder with the type of every entry, sorted by name, without
// "." and "..". It reads through the handle: the folder is opened again with
// openat(".") and no path is used, so it works at any depth. The types come
// with the listing (getattrlistbulk, as Measure uses it), so a file costs
// nothing beyond the listing. The type of a link is the link's own, and it is
// never followed. An entry the bulk call cannot describe is asked of the file
// system by name, and one that vanished meanwhile is left out.
func (d *Dir) List() ([]Entry, error) {
	fd, err := d.reopen()
	if err != nil {
		return nil, err
	}
	defer unix.Close(fd)
	buf := make([]byte, 128<<10)
	var out []Entry
	for {
		n, err := bulkCall(fd, buf)
		if err != nil {
			return nil, &os.PathError{Op: "getattrlistbulk", Path: "<dir>", Err: err}
		}
		if n == 0 {
			break
		}
		b := buf
		for i := 0; i < n; i++ {
			r, length, ok := parseRecord(b)
			if length == 0 {
				return nil, fmt.Errorf("fsx: a directory record cannot be read")
			}
			b = b[length:]
			if !ok && r.name == "" {
				return nil, fmt.Errorf("fsx: a directory record cannot be read")
			}
			if r.name == "." || r.name == ".." {
				continue
			}
			if !ok || r.errno != 0 {
				var st unix.Stat_t
				if err := eintr(func() error { return unix.Fstatat(d.fd, r.name, &st, unix.AT_SYMLINK_NOFOLLOW) }); err != nil {
					if err == unix.ENOENT {
						continue
					}
					return nil, &os.PathError{Op: "fstatat", Path: r.name, Err: err}
				}
				out = append(out, Entry{Name: r.name, Type: entryType(uint32(st.Mode))})
				continue
			}
			out = append(out, Entry{Name: r.name, Type: r.mode})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// entryType reduces a file mode to the kinds Entry promises.
func entryType(mode uint32) uint32 {
	switch t := mode & unix.S_IFMT; t {
	case unix.S_IFDIR, unix.S_IFREG, unix.S_IFLNK:
		return t
	}
	return unix.S_IFMT
}

// OpenFile opens the regular file called name inside d for reading. The open
// is an openat on the handle with O_NOFOLLOW and O_NONBLOCK (so a pipe cannot
// block it), and what was opened must then be a regular file, else it is
// closed and an error returned. A link is refused with ErrLink. name is one
// component.
func (d *Dir) OpenFile(name string) (*os.File, error) {
	return openFileAt(d.fd, name)
}

// openFileAt opens a plain file below the folder fd, with no link followed.
func openFileAt(dirfd int, name string) (*os.File, error) {
	if err := checkName(name); err != nil {
		return nil, err
	}
	var fd int
	err := eintr(func() (err error) {
		fd, err = unix.Openat(dirfd, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
		return err
	})
	if err != nil {
		if err == unix.ELOOP {
			return nil, fmt.Errorf("%w: %s", ErrLink, name)
		}
		return nil, &os.PathError{Op: "openat", Path: name, Err: err}
	}
	var st unix.Stat_t
	if err := eintr(func() error { return unix.Fstat(fd, &st) }); err != nil {
		unix.Close(fd)
		return nil, &os.PathError{Op: "fstat", Path: name, Err: err}
	}
	if uint32(st.Mode)&unix.S_IFMT != unix.S_IFREG {
		unix.Close(fd)
		return nil, fmt.Errorf("fsx: %s is not a regular file", name)
	}
	return os.NewFile(uintptr(fd), name), nil
}
