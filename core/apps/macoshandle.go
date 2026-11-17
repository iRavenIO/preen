package apps

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

// KeptByMacOSAt is the verdict "macOS keeps this bundle" for an engine that
// acts on it as root (design part 8, 6.7, with the volume rule of the lead's
// ruling). It does not read anything by a path name: the system root and every
// folder of the chain below it are opened one by one with no link followed
// (openat with O_NOFOLLOW), and the flags and the volume are read from each
// open handle (fstat, fstatfs), the bundle's included. The bundle is kept when
//
//  1. the first name below the system root is System (compared without case),
//  2. the bundle, or a folder from the system root down to it, carries the
//     restricted flag, or the link it was reached through does, or
//  3. its volume is the volume of the system root or is mounted below /System/
//     other than /System/Volumes/Data.
//
// sysRoot is the resolved system root ("/" in a release build) and rel the
// names of the bundle below it. linkRel, when not empty, names the link the
// bundle was reached through, below the same root; its own flags are read
// without following it. Anything that cannot be read, or a link met on the way,
// is an error, and the caller treats the bundle as kept: the stricter reading.
func KeptByMacOSAt(sysRoot string, rel, linkRel []string) (bool, error) {
	j, err := JudgeBundleAt(sysRoot, rel, linkRel)
	return j.Kept, err
}

// Judgement is the verdict of JudgeBundleAt with the identity of the object
// that was judged: the device and inode of the bundle's own open handle. A
// caller compares them with the index's identity, so that the object judged is
// the object listed.
type Judgement struct {
	Kept     bool
	Dev, Ino uint64
}

// JudgeBundleAt is KeptByMacOSAt that also returns the bundle's device and
// inode, read from the handle the judgement was made on. They are zero when
// the verdict was reached without opening the bundle (a name below /System).
func JudgeBundleAt(sysRoot string, rel, linkRel []string) (Judgement, error) {
	kept, id, err := keptByMacOSAt(sysRoot, rel, linkRel)
	return Judgement{Kept: kept, Dev: id.dev, Ino: id.ino}, err
}

type handleID struct{ dev, ino uint64 }

func keptByMacOSAt(sysRoot string, rel, linkRel []string) (bool, handleID, error) {
	var none handleID
	if !filepath.IsAbs(sysRoot) || filepath.Clean(sysRoot) != sysRoot || len(rel) == 0 {
		return true, none, fmt.Errorf("apps: no clean absolute system root or no bundle name")
	}
	for _, n := range append(append([]string(nil), rel...), linkRel...) {
		if n == "" || n == "." || n == ".." || strings.ContainsAny(n, "/\x00") {
			return true, none, fmt.Errorf("apps: %q is not a plain name", n)
		}
	}
	if strings.EqualFold(rel[0], "System") || (len(linkRel) > 0 && strings.EqualFold(linkRel[0], "System")) {
		return true, none, nil
	}
	rootFD, err := openDir(-1, sysRoot)
	if err != nil {
		return true, none, err
	}
	defer unix.Close(rootFD)
	rootFlags, rootVol, err := fdFacts(rootFD, sysRoot)
	if err != nil {
		return true, none, err
	}
	if rootFlags&sfRestricted != 0 {
		return true, none, nil
	}

	// The link the bundle was reached through: its own flags, no following.
	if len(linkRel) > 0 {
		kept, err := linkRestricted(rootFD, sysRoot, linkRel)
		if err != nil || kept {
			return true, none, err
		}
	}

	fd, cur := rootFD, sysRoot
	var own []int
	defer func() {
		for _, f := range own {
			unix.Close(f)
		}
	}()
	var vol VolumeInfo
	for _, n := range rel {
		next, err := openDir(fd, n)
		if err != nil {
			return true, none, err
		}
		own = append(own, next)
		fd, cur = next, filepath.Join(cur, n)
		var flags uint32
		if flags, vol, err = fdFacts(fd, cur); err != nil {
			return true, none, err
		}
		if flags&sfRestricted != 0 {
			return true, none, nil
		}
	}
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return true, none, &os.PathError{Op: "fstat", Path: cur, Err: err}
	}
	id := handleID{dev: uint64(uint32(st.Dev)), ino: st.Ino}
	if mountKeptByMacOS(vol.Mount) || vol.ID == rootVol.ID {
		return true, id, nil
	}
	return false, id, nil
}

// linkRestricted reads the restricted flag of the link named by names, without
// following it, from the handle of its folder.
func linkRestricted(rootFD int, sysRoot string, names []string) (bool, error) {
	fd, cur := rootFD, sysRoot
	for _, n := range names[:len(names)-1] {
		next, err := openDir(fd, n)
		if err != nil {
			return true, err
		}
		defer unix.Close(next)
		fd, cur = next, filepath.Join(cur, n)
		flags, _, err := fdFacts(fd, cur)
		if err != nil || flags&sfRestricted != 0 {
			return true, err
		}
	}
	last := names[len(names)-1]
	var st unix.Stat_t
	if err := unix.Fstatat(fd, last, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return true, &os.PathError{Op: "fstatat", Path: last, Err: err}
	}
	return linkFlags(filepath.Join(cur, last), st.Flags)&sfRestricted != 0, nil
}

// openDir opens one folder with no link followed: below dirfd, or, with a
// dirfd of -1, the resolved absolute path itself.
func openDir(dirfd int, name string) (int, error) {
	const flags = unix.O_RDONLY | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC
	for {
		var fd int
		var err error
		if dirfd < 0 {
			fd, err = unix.Open(name, flags, 0)
		} else {
			fd, err = unix.Openat(dirfd, name, flags, 0)
		}
		if err == unix.EINTR {
			continue
		}
		if err != nil {
			return -1, &os.PathError{Op: "open", Path: name, Err: err}
		}
		return fd, nil
	}
}
