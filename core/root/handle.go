package root

import (
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/progpath"
)

// This file holds the calls that open, read, rename and give away an entry by a
// folder handle, with no link followed. Nothing here removes anything. walk.go
// opens and gives too; only build.go creates and unlinks, in Restore's staging
// folder.

var (
	errLink        = progpath.ErrLink
	errOtherVolume = errors.New("not the same volume")
	errACL         = errors.New("the access list could not be cleared")
)

// maxPlist is the most of a launch daemon's plist that is read.
const maxPlist = 1 << 20

// The handle calls that the look-up of a program also needs live in package
// progpath.

func openFolder(resolved string) (int, error)            { return progpath.OpenFolder(resolved) }
func statEntry(fd int, name string) (unix.Stat_t, error) { return progpath.StatEntry(fd, name) }
func statFolder(fd int) (unix.Stat_t, error)             { return progpath.StatFolder(fd) }
func kindOf(st *unix.Stat_t) uint32                      { return progpath.KindOf(st) }
func readLink(fd int, name string) (string, error)       { return progpath.ReadLink(fd, name) }
func openChildFolder(fd int, name string, want unix.Stat_t) (int, error) {
	return progpath.OpenChildFolder(fd, name, want)
}

func eintr(f func() error) error {
	for {
		if err := f(); err != unix.EINTR {
			return err
		}
	}
}

// folderNames lists the names in the folder, through a fresh handle on it.
func folderNames(fd int) ([]string, error) {
	var nfd int
	err := eintr(func() (err error) {
		nfd, err = unix.Openat(fd, ".", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
		return err
	})
	if err != nil {
		return nil, &os.PathError{Op: "openat", Path: ".", Err: err}
	}
	f := os.NewFile(uintptr(nfd), "folder")
	defer f.Close()
	names, err := f.Readdirnames(-1)
	sort.Strings(names)
	return names, err
}

// folderNamesUpTo lists at most max names of the folder, through a fresh
// handle on it, reading them a few at a time. more says that the folder holds
// more than max.
func folderNamesUpTo(fd int, max int) (names []string, more bool, err error) {
	if max < 0 {
		max = 0
	}
	var nfd int
	err = eintr(func() (err error) {
		nfd, err = unix.Openat(fd, ".", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
		return err
	})
	if err != nil {
		return nil, false, &os.PathError{Op: "openat", Path: ".", Err: err}
	}
	f := os.NewFile(uintptr(nfd), "folder")
	defer f.Close()
	for {
		chunk, rerr := f.Readdirnames(256)
		names = append(names, chunk...)
		if len(names) > max {
			names, more = names[:max], true
			break
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return nil, false, rerr
		}
	}
	sort.Strings(names)
	return names, more, nil
}

// identity says which object a name led to: device, inode, kind and creation
// time. It is compared right before an item is moved.
type identity struct {
	Dev, Ino  uint64
	Kind      uint32
	BirthSec  int64
	BirthNsec int64
}

func identityOf(st *unix.Stat_t) identity {
	return identity{
		Dev: uint64(uint32(st.Dev)), Ino: st.Ino, Kind: uint32(st.Mode) & unix.S_IFMT,
		BirthSec: int64(st.Btim.Sec), BirthNsec: int64(st.Btim.Nsec),
	}
}

// readEntry reads the regular file called name, at most limit bytes. The file
// is opened through the folder's handle without following a link, and what was
// opened must be the object the caller described.
func readEntry(fd int, name string, want unix.Stat_t, limit int64) ([]byte, error) {
	if kindOf(&want) != unix.S_IFREG {
		return nil, errors.New("not a regular file")
	}
	var nfd int
	err := eintr(func() (err error) {
		nfd, err = unix.Openat(fd, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
		return err
	})
	if err != nil {
		if err == unix.ELOOP {
			return nil, fmt.Errorf("%w: %s", errLink, name)
		}
		return nil, &os.PathError{Op: "openat", Path: name, Err: err}
	}
	f := os.NewFile(uintptr(nfd), name)
	defer f.Close()
	var st unix.Stat_t
	if err := eintr(func() error { return unix.Fstat(nfd, &st) }); err != nil {
		return nil, err
	}
	if kindOf(&st) != unix.S_IFREG || st.Ino != want.Ino || uint64(uint32(st.Dev)) != uint64(uint32(want.Dev)) {
		return nil, errors.New("changed while it was opened")
	}
	if st.Size > limit {
		return nil, fmt.Errorf("larger than %d bytes", limit)
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("larger than %d bytes", limit)
	}
	return data, nil
}

// renameat is the one rename of the package: an exclusive rename of one name
// between two folder handles. Tests in the package replace it to see how a
// failure of the system call is reported.
var renameat = unix.RenameatxNp

// maxNameTries bounds the search for a free name in the Trash.
const maxNameTries = 1000

// moveInto renames the entry called name of the folder src into the folder dst
// and returns the name it has there. It is one rename of one name on one
// volume: nothing is copied and nothing is overwritten. When dst already has
// the name, " 2", " 3" and so on is added until a free one is found. A rename
// across volumes ends in errOtherVolume and leaves the item where it was.
func moveInto(src int, name string, dst int) (string, error) {
	for n := 1; n <= maxNameTries; n++ {
		to := name
		if n > 1 {
			to = fmt.Sprintf("%s %d", name, n)
		}
		err := eintr(func() error { return renameat(src, name, dst, to, unix.RENAME_EXCL|unix.RENAME_NOFOLLOW_ANY) })
		switch err {
		case nil:
			return to, nil
		case unix.EEXIST:
			continue
		case unix.EXDEV:
			return "", errOtherVolume
		}
		return "", &os.PathError{Op: "rename", Path: name, Err: err}
	}
	return "", errors.New("no free name in the Trash")
}

// openEntry opens the entry called name of the folder fd without following a
// link, for reading only and without blocking, and describes what was opened.
// It is the handle every later step works through: a name is never used again
// to find the object, because a name in a folder the person can reach can be
// swapped for another object at any moment.
func openEntry(fd int, name string) (int, unix.Stat_t, error) {
	var st unix.Stat_t
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\x00") {
		return -1, st, fmt.Errorf("%q is not a plain name", name)
	}
	var efd int
	err := eintr(func() (err error) {
		efd, err = unix.Openat(fd, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
		return err
	})
	if err != nil {
		if err == unix.ELOOP {
			return -1, st, fmt.Errorf("%w: %s", errLink, name)
		}
		return -1, st, &os.PathError{Op: "openat", Path: name, Err: err}
	}
	if err := eintr(func() error { return unix.Fstat(efd, &st) }); err != nil {
		unix.Close(efd)
		return -1, st, &os.PathError{Op: "fstat", Path: name, Err: err}
	}
	return efd, st, nil
}

// errGiveStopped says that the hand-over reached maxSurveyEntries or
// maxSurveyDepth and stopped there. What it reached was given; what lies beyond
// was not looked at and stays as it was.
var errGiveStopped = errors.New("the item is too large or nested too deeply to be given away in full")

// modeBits are the permission bits of a mode, setuid and setgid included.
const modeBits = 0o7777

// openToRead opens the file or folder at a resolved path, with no link in any
// component, to read what it is.
func openToRead(phys string) (int, error) {
	var fd int
	err := eintr(func() (err error) {
		fd, err = unix.Open(phys, unix.O_RDONLY|unix.O_NOFOLLOW_ANY|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
		return err
	})
	return fd, err
}
