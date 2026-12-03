package rules

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

// XProtectDir is where macOS keeps Apple's XProtect rules.
const XProtectDir = "/Library/Apple/System/Library/CoreServices/XProtect.bundle/Contents/Resources"

// MaxRuleFile is the largest rule file that is read.
const MaxRuleFile = 16 << 20

// checkDir refuses a directory of the path that is not owned by root or that
// group or others may write to.
func checkDir(fd int, what string) error {
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFDIR {
		return errors.New(what + " is not a directory")
	}
	if !fileOwnerOK(st.Uid) {
		return errors.New(what + " is not owned by root")
	}
	if st.Mode&(unix.S_IWGRP|unix.S_IWOTH) != 0 {
		return errors.New(what + " is writable by group or others")
	}
	return nil
}

// readRuleFile walks the path from "/", opening each folder no-follow and as a
// directory and checking it, then opens the file no-follow and non-blocking
// (a FIFO must not block the open), checks it with fstat and reads at most
// MaxRuleFile bytes from that same descriptor.
//
// A file or folder that grants write through an ACL is not detected: reading
// an ACL needs a raw system call, which the release guard bans.
func readRuleFile(path string) ([]byte, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return nil, errors.New("path must be absolute and clean")
	}
	parts := strings.Split(strings.TrimPrefix(path, "/"), "/")
	dir, err := unix.Open("/", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	if err := checkDir(dir, "/"); err != nil {
		unix.Close(dir)
		return nil, err
	}
	for i, name := range parts[:len(parts)-1] {
		next, err := unix.Openat(dir, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
		unix.Close(dir)
		if err != nil {
			return nil, err
		}
		dir = next
		if err := checkDir(dir, "folder "+strings.Join(parts[:i+1], "/")); err != nil {
			unix.Close(dir)
			return nil, err
		}
	}
	fd, err := unix.Openat(dir, parts[len(parts)-1], unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	unix.Close(dir)
	if err != nil {
		return nil, err
	}
	defer unix.Close(fd)
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return nil, err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG {
		return nil, errors.New("not a regular file")
	}
	if !fileOwnerOK(st.Uid) {
		return nil, errors.New("not owned by root")
	}
	if st.Mode&(unix.S_IWGRP|unix.S_IWOTH) != 0 {
		return nil, errors.New("writable by group or others")
	}
	if st.Size > MaxRuleFile {
		return nil, errors.New("larger than 16 MiB")
	}
	b := make([]byte, 0, st.Size)
	buf := make([]byte, 1<<16)
	for {
		n, err := unix.Read(fd, buf)
		if err != nil {
			return nil, err
		}
		if n == 0 {
			return b, nil
		}
		b = append(b, buf[:n]...)
		if len(b) > MaxRuleFile {
			return nil, errors.New("larger than 16 MiB")
		}
	}
}

// LoadXProtect reads XProtect.plist, XProtect.meta.plist, XProtect.yara and
// XPScripts.yr from dir. A file that is missing is left out without an error.
// A file that fails a check or does not parse is left out and named in the
// returned error; the files that did load are still in the set.
func LoadXProtect(dir string) (*Set, Stats, error) {
	if !dirAllowed(dir) {
		return Merge(), Stats{}, fmt.Errorf("rules: %s is not the XProtect folder", dir)
	}
	var (
		sets []*Set
		st   Stats
		errs []error
	)
	type loader struct {
		file string
		fn   func([]byte) (*Set, Stats, error)
	}
	for _, l := range []loader{
		{"XProtect.plist", FromXProtectPlist},
		{"XProtect.meta.plist", FromXProtectMeta},
		{"XProtect.yara", func(b []byte) (*Set, Stats, error) { return FromYARA(b, "XProtect.yara") }},
		{"XPScripts.yr", func(b []byte) (*Set, Stats, error) { return FromYARA(b, "XPScripts.yr") }},
	} {
		b, err := readRuleFile(filepath.Join(dir, l.file))
		if err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				errs = append(errs, fmt.Errorf("rules: %s: %w", l.file, err))
			}
			continue
		}
		s, ls, err := l.fn(b)
		if err != nil {
			errs = append(errs, fmt.Errorf("rules: %s: %w", l.file, err))
			continue
		}
		sets = append(sets, s)
		st.add(ls)
	}
	return Merge(sets...), st, errors.Join(errs...)
}
