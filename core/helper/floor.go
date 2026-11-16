package helper

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

// The floor (design 7.4): the highest build this helper has run, kept in a
// file in root's log folder and only ever raised. A helper whose own build is
// below it refuses everything but hello (older-than-before), and the
// requirement on the app (design 13.1) names the floor as its lowest build, so
// that an old app cannot drive a newer helper and an old helper is not
// started in place of a newer one.

// FloorFile is the name of the floor file in root's log folder.
const FloorFile = "helper-floor"

// ErrFloorFile means the floor file cannot be trusted or read.
var ErrFloorFile = errors.New("helper: the floor file cannot be used")

// ParseBuild reads a build number: decimal digits only, at most 18 of them
// (the build is the commit count padded to 8 digits).
func ParseBuild(s string) (uint64, error) {
	if s == "" || len(s) > 18 {
		return 0, fmt.Errorf("helper: %q is not a build number", s)
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, fmt.Errorf("helper: %q is not a build number", s)
		}
	}
	return strconv.ParseUint(s, 10, 64)
}

// FloorState is what the floor says about this helper's own build.
type FloorState struct {
	// Floor is the highest build that ran on this Mac, this one included when
	// it is not below it.
	Floor uint64
	// Older is set when the helper's build is below the floor.
	Older bool
}

// ApplyFloor reads the floor file in dir (root's log folder, checked by the
// caller), compares it with build and raises it when build is higher. The file
// is opened through the folder's handle with no link followed, must be a plain
// file of root's (the effective user's: the helper runs as root), with one
// name and no access for the group or others; it is written only to raise it.
// A file that is missing is made (0600).
func ApplyFloor(dir string, build uint64) (FloorState, error) {
	dfd, err := unix.Open(dir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return FloorState{}, fmt.Errorf("%w: the folder: %v", ErrFloorFile, err)
	}
	defer unix.Close(dfd)
	fd, err := openFloor(dfd, true)
	if err != nil {
		return FloorState{}, err
	}
	defer unix.Close(fd)
	cur, err := readFloor(fd)
	if err != nil {
		return FloorState{}, err
	}
	if build < cur {
		return FloorState{Floor: cur, Older: true}, nil
	}
	if build > cur {
		if err := writeFloor(fd, build); err != nil {
			return FloorState{}, err
		}
	}
	return FloorState{Floor: build}, nil
}

// ForgetFloor removes the floor file: an administrator's act, for going back
// to an older build on purpose. The command line calls it under sudo
// (`sudo preen root forget-helper-floor`); the helper has no op for it and
// refuses nothing else to do with it. The folder is opened with no link
// followed and the name is unlinked relative to it. A missing file is not an
// error.
func ForgetFloor(dir string) error {
	dfd, err := unix.Open(dir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return fmt.Errorf("%w: the folder: %v", ErrFloorFile, err)
	}
	defer unix.Close(dfd)
	fd, err := openFloor(dfd, false)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	unix.Close(fd)
	if err := unix.Unlinkat(dfd, FloorFile, 0); err != nil && err != unix.ENOENT {
		return fmt.Errorf("%w: %v", ErrFloorFile, err)
	}
	return nil
}

// FloorOf reads the floor of the folder without changing it; 0 when there is
// no file.
func FloorOf(dir string) (uint64, error) {
	dfd, err := unix.Open(dir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return 0, fmt.Errorf("%w: the folder: %v", ErrFloorFile, err)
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
	fd, err := unix.Openat(dfd, FloorFile, flags, 0o600)
	if err == unix.ENOENT {
		return -1, os.ErrNotExist
	}
	if err != nil {
		return -1, fmt.Errorf("%w: %v", ErrFloorFile, err)
	}
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		unix.Close(fd)
		return -1, fmt.Errorf("%w: %v", ErrFloorFile, err)
	}
	switch {
	case st.Mode&unix.S_IFMT != unix.S_IFREG:
		unix.Close(fd)
		return -1, fmt.Errorf("%w: it is not a plain file", ErrFloorFile)
	case st.Uid != uint32(os.Geteuid()):
		unix.Close(fd)
		return -1, fmt.Errorf("%w: it belongs to user %d", ErrFloorFile, st.Uid)
	case st.Nlink != 1:
		unix.Close(fd)
		return -1, fmt.Errorf("%w: it has more than one name", ErrFloorFile)
	case st.Mode&0o077 != 0:
		unix.Close(fd)
		return -1, fmt.Errorf("%w: others can reach it (mode %o)", ErrFloorFile, st.Mode&0o7777)
	case st.Size > 64:
		unix.Close(fd)
		return -1, fmt.Errorf("%w: it is too long", ErrFloorFile)
	}
	return fd, nil
}

func readFloor(fd int) (uint64, error) {
	buf := make([]byte, 65)
	n, err := unix.Pread(fd, buf, 0)
	if err != nil {
		return 0, fmt.Errorf("%w: %v", ErrFloorFile, err)
	}
	s := strings.TrimSpace(string(buf[:n]))
	if s == "" {
		return 0, nil
	}
	v, err := ParseBuild(s)
	if err != nil {
		return 0, fmt.Errorf("%w: it does not hold a build number", ErrFloorFile)
	}
	return v, nil
}

func writeFloor(fd int, build uint64) error {
	if err := unix.Ftruncate(fd, 0); err != nil {
		return fmt.Errorf("%w: %v", ErrFloorFile, err)
	}
	if _, err := unix.Pwrite(fd, []byte(fmt.Sprintf("%08d\n", build)), 0); err != nil {
		return fmt.Errorf("%w: %v", ErrFloorFile, err)
	}
	if err := unix.Fsync(fd); err != nil {
		return fmt.Errorf("%w: %v", ErrFloorFile, err)
	}
	return nil
}
