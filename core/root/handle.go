package root

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"golang.org/x/sys/unix"
)

// This file is the only place of the package that opens, reads, renames or
// gives away a file. Everything goes through folder handles and calls that do
// not follow a link. No call here removes anything: an item only ever changes
// its name and its place.

var (
	errLink        = errors.New("a symbolic link")
	errOtherVolume = errors.New("not the same volume")
)

const openDirFlags = unix.O_NOFOLLOW_ANY | unix.O_DIRECTORY | unix.O_RDONLY | unix.O_CLOEXEC

// maxPlist is the most of a launch daemon's plist that is read.
const maxPlist = 1 << 20

func eintr(f func() error) error {
	for {
		if err := f(); err != unix.EINTR {
			return err
		}
	}
}

// openFolder opens an absolute, already resolved folder. A symbolic link in
// any component, the last included, is refused with errLink.
func openFolder(resolved string) (int, error) {
	if !filepath.IsAbs(resolved) || strings.IndexByte(resolved, 0) >= 0 {
		return -1, fmt.Errorf("%q is not an absolute path", resolved)
	}
	var fd int
	err := eintr(func() (err error) {
		fd, err = unix.Open(resolved, openDirFlags, 0)
		return err
	})
	if err == nil {
		return fd, nil
	}
	if err == unix.ELOOP {
		return -1, fmt.Errorf("%w: %s", errLink, resolved)
	}
	if err == unix.ENOTDIR {
		var st unix.Stat_t
		if unix.Lstat(resolved, &st) == nil && uint32(st.Mode)&unix.S_IFMT == unix.S_IFLNK {
			return -1, fmt.Errorf("%w: %s", errLink, resolved)
		}
	}
	return -1, &os.PathError{Op: "open", Path: resolved, Err: err}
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

// statEntry describes one entry of the folder without following a link.
func statEntry(fd int, name string) (unix.Stat_t, error) {
	var st unix.Stat_t
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\x00") {
		return st, fmt.Errorf("%q is not a plain name", name)
	}
	if err := eintr(func() error { return unix.Fstatat(fd, name, &st, unix.AT_SYMLINK_NOFOLLOW) }); err != nil {
		return st, &os.PathError{Op: "fstatat", Path: name, Err: err}
	}
	return st, nil
}

func statFolder(fd int) (unix.Stat_t, error) {
	var st unix.Stat_t
	if err := eintr(func() error { return unix.Fstat(fd, &st) }); err != nil {
		return st, &os.PathError{Op: "fstat", Path: "<folder>", Err: err}
	}
	return st, nil
}

// identity says which object a name led to: device, inode, kind and creation
// time. It is compared right before an item is moved.
type identity struct {
	Dev, Ino   uint64
	Kind       uint32
	BirthSec   int64
	BirthNsec  int64
	Size, Mode uint64
}

func identityOf(st *unix.Stat_t) identity {
	return identity{
		Dev: uint64(uint32(st.Dev)), Ino: st.Ino, Kind: uint32(st.Mode) & unix.S_IFMT,
		BirthSec: int64(st.Btim.Sec), BirthNsec: int64(st.Btim.Nsec),
	}
}

func kindOf(st *unix.Stat_t) uint32 { return uint32(st.Mode) & unix.S_IFMT }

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
		err := eintr(func() error { return renameat(src, name, dst, to, unix.RENAME_EXCL) })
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

// openChildFolder opens the folder called name of the folder fd without
// following a link, and checks that what was opened is the folder that want
// describes.
func openChildFolder(fd int, name string, want unix.Stat_t) (int, error) {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\x00") {
		return -1, fmt.Errorf("%q is not a plain name", name)
	}
	var nfd int
	err := eintr(func() (err error) {
		nfd, err = unix.Openat(fd, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		return err
	})
	if err != nil {
		return -1, &os.PathError{Op: "openat", Path: name, Err: err}
	}
	var st unix.Stat_t
	if err := eintr(func() error { return unix.Fstat(nfd, &st) }); err != nil {
		unix.Close(nfd)
		return -1, &os.PathError{Op: "fstat", Path: name, Err: err}
	}
	if kindOf(&st) != unix.S_IFDIR || st.Ino != want.Ino || st.Dev != want.Dev {
		unix.Close(nfd)
		return -1, fmt.Errorf("%s changed while it was opened", name)
	}
	return nfd, nil
}

// maxLinkText is the longest link target that is read.
const maxLinkText = 1024

// readLink reads the target of the link called name of the folder fd.
func readLink(fd int, name string) (string, error) {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\x00") {
		return "", fmt.Errorf("%q is not a plain name", name)
	}
	buf := make([]byte, maxLinkText+1)
	var n int
	err := eintr(func() (err error) {
		n, err = unix.Readlinkat(fd, name, buf)
		return err
	})
	if err != nil {
		return "", &os.PathError{Op: "readlinkat", Path: name, Err: err}
	}
	if n <= 0 || n > maxLinkText {
		return "", fmt.Errorf("the link %s is empty or too long", name)
	}
	return string(buf[:n]), nil
}

// maxGiveDepth bounds how deep an item is walked when it is given away.
const maxGiveDepth = 64

// maxGiveEntries bounds how many entries of an item are walked when it is
// given away. A variable so that a test can lower it.
var maxGiveEntries = 200000

// errGiveStopped says that the walk of giveHandle reached maxGiveEntries or
// maxGiveDepth and stopped there. What it reached was given; what lies beyond
// was not looked at and stays as it was.
var errGiveStopped = errors.New("the item is too large or nested too deeply to be given away in full")

// modeBits are the permission bits of a mode, setuid and setgid included.
const modeBits = 0o7777

// giveHandle hands the object behind the handle efd, and everything below it,
// over to uid and gid, and clears the setuid and setgid bits of each. It never
// looks anything up by name for a change: a regular file is checked through its
// own handle (one link, the item's volume, its owner) and changed through that
// handle with fchmod and fchown. A folder's children are opened with openat
// from the folder's handle without following a link, checked with fstat on the
// child's handle, and given before the folder itself.
//
// Only an entry owned by root or already by the person is given. A link, a
// fifo, a socket, a device, a file with more than one link, an entry on
// another volume than the item and an entry of any other user are left as
// they were. left is how many entries were left that are not already the
// person's (owner and group), or whose owner could not be read. The walk takes at most
// maxGiveEntries entries and goes at most maxGiveDepth folders deep; when it
// reaches either, it stops, gives the folders it is inside of, and returns
// errGiveStopped with the count so far. Any other error means something that
// should be given could not be.
func giveHandle(efd int, uid, gid uint32) (left int, err error) {
	var st unix.Stat_t
	if err := eintr(func() error { return unix.Fstat(efd, &st) }); err != nil {
		return 0, &os.PathError{Op: "fstat", Path: "<item>", Err: err}
	}
	if k := kindOf(&st); k != unix.S_IFREG && k != unix.S_IFDIR {
		return 0, errors.New("the item is neither a file nor a folder")
	}
	g := &giver{uid: uid, gid: gid, vol: volumeID("item", &st)}
	if err := g.walk(efd, &st, 0); err != nil {
		return g.left, err
	}
	if g.stopped {
		return g.left, errGiveStopped
	}
	return g.left, nil
}

// giver is one walk of giveHandle.
type giver struct {
	uid, gid uint32
	vol      uint64
	seen     int  // entries taken from folders so far
	left     int  // entries left that are not the person's
	stopped  bool // a bound was reached
}

// leave counts an entry that is left as it was, unless it is already the
// person's: owned by the person and of the group the item is given to.
func (g *giver) leave(st *unix.Stat_t) {
	if st == nil || st.Uid != g.uid || st.Gid != g.gid {
		g.left++
	}
}

func (g *giver) walk(h int, st *unix.Stat_t, depth int) error {
	kind := kindOf(st)
	if volumeID("item", st) != g.vol || (kind == unix.S_IFREG && st.Nlink > 1) || (st.Uid != 0 && st.Uid != g.uid) {
		g.leave(st)
		return nil
	}
	if kind == unix.S_IFDIR {
		if depth >= maxGiveDepth {
			g.stopped = true
			g.leave(st)
			return nil
		}
		names, more, err := folderNamesUpTo(h, maxGiveEntries-g.seen)
		if err != nil {
			return err
		}
		for _, name := range names {
			if g.seen >= maxGiveEntries {
				g.stopped = true
			}
			if g.stopped {
				break
			}
			g.seen++
			if err := g.child(h, name, depth); err != nil {
				return err
			}
		}
		if more {
			g.stopped = true
		}
	}
	if err := eintr(func() error { return unix.Fchmod(h, uint32(st.Mode)&modeBits&^(unix.S_ISUID|unix.S_ISGID)) }); err != nil {
		return &os.PathError{Op: "fchmod", Path: "<item>", Err: err}
	}
	if err := eintr(func() error { return unix.Fchown(h, int(g.uid), int(g.gid)) }); err != nil {
		return &os.PathError{Op: "fchown", Path: "<item>", Err: err}
	}
	return nil
}

// child opens one child of the folder handle h and gives it. A name that is
// gone is passed over. A name that is no longer what it was, or a kind that is
// not a file or a folder, is left and counted.
func (g *giver) child(h int, name string, depth int) error {
	// The name's kind is only a hint to avoid opening a fifo or a device; the
	// handle is what decides.
	hint, err := statEntry(h, name)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			g.leave(nil)
		}
		return nil
	}
	if k := kindOf(&hint); k != unix.S_IFREG && k != unix.S_IFDIR {
		g.leave(&hint)
		return nil
	}
	afterEntryStat(name)
	cfd, cst, err := openEntry(h, name)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			g.leave(nil)
		}
		return nil
	}
	defer unix.Close(cfd)
	if k := kindOf(&cst); k != unix.S_IFREG && k != unix.S_IFDIR {
		g.leave(&cst)
		return nil
	}
	afterEntryOpen(name)
	return g.walk(cfd, &cst, depth+1)
}
