// Package floor is the helper's downgrade floor: the
// highest build the helper has run, kept in a root-only file. It is pure Go, so
// the person's command line can forget the floor (sudo preen root
// forget-helper-floor) without linking the helper's XPC listener.
package floor

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

// The floor: the highest build this helper has run, kept in a
// file in root's log folder and only ever raised. A helper whose own build is
// below it refuses everything but hello (older-than-before), and the
// requirement on the app names the floor as its lowest build, so
// that an old app cannot drive a newer helper and an old helper is not
// started in place of a newer one.

// File is the name of the floor file in root's log folder.
const File = "helper-floor"

// ErrFile means the floor file cannot be trusted or read.
var ErrFile = errors.New("floor: the floor file cannot be used")

// ParseBuild reads a build number: decimal digits only, at most 18 of them
// (the build is the commit count padded to 8 digits).
func ParseBuild(s string) (uint64, error) {
	if s == "" || len(s) > 18 {
		return 0, fmt.Errorf("floor: %q is not a build number", s)
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, fmt.Errorf("floor: %q is not a build number", s)
		}
	}
	return strconv.ParseUint(s, 10, 64)
}

// State is what the floor says about this helper's own build.
type State struct {
	// Floor is the highest build that ran on this Mac, this one included when
	// it is not below it.
	Floor uint64
	// Older is set when the helper's build is below the floor.
	Older bool
}

// Apply reads the floor file in dir (root's log folder, checked by the
// caller), compares it with build and raises it when build is higher. The file
// is opened through the folder's handle with no link followed, must be a plain
// file of root's (the effective user's: the helper runs as root), with one
// name and no access for the group or others; it is written only to raise it.
// A file that is missing is made (0600).
func Apply(dir string, build uint64) (State, error) {
	dfd, err := unix.Open(dir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return State{}, fmt.Errorf("%w: the folder: %v", ErrFile, err)
	}
	defer unix.Close(dfd)
	fd, err := openFloor(dfd, true)
	if err != nil {
		return State{}, err
	}
	defer unix.Close(fd)
	cur, err := readFloor(fd)
	if err != nil {
		return State{}, err
	}
	if build < cur {
		return State{Floor: cur, Older: true}, nil
	}
	if build > cur {
		if err := writeFloor(fd, build); err != nil {
			return State{}, err
		}
	}
	return State{Floor: build}, nil
}

// Forget removes the floor file: an administrator's act, for going back to an
// older build on purpose. The command line calls it under sudo
// (`sudo preen root forget-helper-floor`); the helper has no op for it. The
// folder is opened with no link followed and the name is unlinked relative to
// it. It says whether a file was removed; a missing file is not an error.
func Forget(dir string) (removed bool, err error) {
	dfd, err := unix.Open(dir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return false, fmt.Errorf("%w: the folder: %v", ErrFile, err)
	}
	defer unix.Close(dfd)
	fd, err := openFloor(dfd, false)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	unix.Close(fd)
	if err := unix.Unlinkat(dfd, File, 0); err != nil {
		if err == unix.ENOENT {
			return false, nil
		}
		return false, fmt.Errorf("%w: %v", ErrFile, err)
	}
	return true, nil
}

// Of reads the floor of the folder without changing it; 0 when there is
// no file.
func Of(dir string) (uint64, error) {
	dfd, err := unix.Open(dir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return 0, fmt.Errorf("%w: the folder: %v", ErrFile, err)
	}
	defer unix.Close(dfd)
	fd, err := openFloor(dfd, false)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	defer unix.Close(fd)
	return readFloor(fd)
}

func openFloor(dfd int, create bool) (int, error) {
	flags := unix.O_RDWR | unix.O_NOFOLLOW | unix.O_CLOEXEC
	if create {
		flags |= unix.O_CREAT
	}
	fd, err := unix.Openat(dfd, File, flags, 0o600)
	if err == unix.ENOENT {
		return -1, os.ErrNotExist
	}
	if err != nil {
		return -1, fmt.Errorf("%w: %v", ErrFile, err)
	}
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		unix.Close(fd)
		return -1, fmt.Errorf("%w: %v", ErrFile, err)
	}
	switch {
	case st.Mode&unix.S_IFMT != unix.S_IFREG:
		unix.Close(fd)
		return -1, fmt.Errorf("%w: it is not a plain file", ErrFile)
	case st.Uid != uint32(os.Geteuid()):
		unix.Close(fd)
		return -1, fmt.Errorf("%w: it belongs to user %d", ErrFile, st.Uid)
	case st.Nlink != 1:
		unix.Close(fd)
		return -1, fmt.Errorf("%w: it has more than one name", ErrFile)
	case st.Mode&0o077 != 0:
		unix.Close(fd)
		return -1, fmt.Errorf("%w: others can reach it (mode %o)", ErrFile, st.Mode&0o7777)
	case st.Size > 64:
		unix.Close(fd)
		return -1, fmt.Errorf("%w: it is too long", ErrFile)
	}
	return fd, nil
}

func readFloor(fd int) (uint64, error) {
	buf := make([]byte, 65)
	n, err := unix.Pread(fd, buf, 0)
	if err != nil {
		return 0, fmt.Errorf("%w: %v", ErrFile, err)
	}
	s := strings.TrimSpace(string(buf[:n]))
	if s == "" {
		return 0, nil
	}
	v, err := ParseBuild(s)
	if err != nil {
		return 0, fmt.Errorf("%w: it does not hold a build number", ErrFile)
	}
	return v, nil
}

// The two writes of writeFloor, so that a test sees their order.
var (
	pwrite    = unix.Pwrite
	ftruncate = unix.Ftruncate
)

// writeFloor writes the new build over the old content and then cuts the file
// to the length of the new text. It never empties the file first: a crash
// between the two steps leaves the new number (and maybe a stale tail), never
// an empty file, which would read as 0 and lose the floor.
func writeFloor(fd int, build uint64) error {
	text := []byte(fmt.Sprintf("%08d\n", build))
	if _, err := pwrite(fd, text, 0); err != nil {
		return fmt.Errorf("%w: %v", ErrFile, err)
	}
	if err := ftruncate(fd, int64(len(text))); err != nil {
		return fmt.Errorf("%w: %v", ErrFile, err)
	}
	if err := unix.Fsync(fd); err != nil {
		return fmt.Errorf("%w: %v", ErrFile, err)
	}
	return nil
}
