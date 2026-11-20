// Package progpath looks up the program a launchd plist names: whether an
// absolute path leads to something on the system's own volumes. It walks the
// path one name at a time through folder handles and follows no link unless
// asked to, and it never looks into a network share, another volume or a
// mount folder. It reads and changes nothing. It is shared by the root engine
// and the startup list so that both apply one rule.
package progpath

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"

	"gitlab.com/koushamad/preen/core/paths"
)

// ErrLink is wrapped by the error of OpenFolder for a symbolic link.
var ErrLink = errors.New("a symbolic link")

const openDirFlags = unix.O_NOFOLLOW_ANY | unix.O_DIRECTORY | unix.O_RDONLY | unix.O_CLOEXEC

func eintr(f func() error) error {
	for {
		if err := f(); err != unix.EINTR {
			return err
		}
	}
}

// below maps a logical absolute path below the resolved system root.
func below(logical string) (string, error) {
	plain, err := paths.SystemPath(logical)
	if err != nil {
		return "", err
	}
	root, err := paths.SystemRoot()
	if err != nil {
		return "", err
	}
	res, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", err
	}
	return filepath.Join(res, strings.TrimPrefix(plain, root)), nil
}

// OpenFolder opens an absolute, already resolved folder. A symbolic link in
// any component, the last included, is refused with ErrLink.
func OpenFolder(resolved string) (int, error) {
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
		return -1, fmt.Errorf("%w: %s", ErrLink, resolved)
	}
	if err == unix.ENOTDIR {
		var st unix.Stat_t
		if unix.Lstat(resolved, &st) == nil && uint32(st.Mode)&unix.S_IFMT == unix.S_IFLNK {
			return -1, fmt.Errorf("%w: %s", ErrLink, resolved)
		}
	}
	return -1, &os.PathError{Op: "open", Path: resolved, Err: err}
}

// StatEntry describes one entry of the folder without following a link.
func StatEntry(fd int, name string) (unix.Stat_t, error) {
	var st unix.Stat_t
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\x00") {
		return st, fmt.Errorf("%q is not a plain name", name)
	}
	if err := eintr(func() error { return unix.Fstatat(fd, name, &st, unix.AT_SYMLINK_NOFOLLOW) }); err != nil {
		return st, &os.PathError{Op: "fstatat", Path: name, Err: err}
	}
	return st, nil
}

// StatFolder describes the folder a handle points at.
func StatFolder(fd int) (unix.Stat_t, error) {
	var st unix.Stat_t
	if err := eintr(func() error { return unix.Fstat(fd, &st) }); err != nil {
		return st, &os.PathError{Op: "fstat", Path: "<folder>", Err: err}
	}
	return st, nil
}

// KindOf is the file type bits of a description.
func KindOf(st *unix.Stat_t) uint32 { return uint32(st.Mode) & unix.S_IFMT }

// OpenChildFolder opens the folder called name of the folder fd without
// following a link, and checks that what was opened is the folder that want
// describes.
func OpenChildFolder(fd int, name string, want unix.Stat_t) (int, error) {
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
	if KindOf(&st) != unix.S_IFDIR || st.Ino != want.Ino || st.Dev != want.Dev {
		unix.Close(nfd)
		return -1, fmt.Errorf("%s changed while it was opened", name)
	}
	return nfd, nil
}

// maxLinkText is the longest link target that is read.
const maxLinkText = 1024

// ReadLink reads the target of the link called name of the folder fd.
func ReadLink(fd int, name string) (string, error) {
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

// PlainVolume is the volume figure of a description when nothing tells the
// roles apart: its device.
func PlainVolume(_ string, st *unix.Stat_t) uint64 { return uint64(uint32(st.Dev)) }

// Found is what a look-up of a path that a plist names came to.
type Found int

const (
	FoundNot       Found = iota // nothing is there
	FoundYes                    // something is there
	FoundUnsure                 // it cannot be told
	FoundElsewhere              // the path leads off the system's own volumes
)

// mountFolders are the folders below which a network share or another volume
// is mounted, or below which a look-up can make the system mount one. A path
// there is never looked up.
var mountFolders = []string{"/net", "/Network", "/Volumes", "/home", "/automount"}

// dataPrefix is the place where the system's data volume is reached by a
// second name: /System/Volumes/Data/Library is /Library.
const dataPrefix = "/System/Volumes/Data"

// LogicalForm drops the data volume's second name from the front of a clean
// absolute path.
func LogicalForm(clean string) string {
	if len(clean) > len(dataPrefix) && strings.EqualFold(clean[:len(dataPrefix)], dataPrefix) && clean[len(dataPrefix)] == '/' {
		return clean[len(dataPrefix):]
	}
	if strings.EqualFold(clean, dataPrefix) {
		return "/"
	}
	return clean
}

// underMount says whether the clean absolute path is one of mountFolders or
// below one, ignoring case as the volume does.
func underMount(clean string) bool {
	for _, m := range mountFolders {
		if strings.EqualFold(clean, m) || (len(clean) > len(m) && strings.EqualFold(clean[:len(m)], m) && clean[len(m)] == '/') {
			return true
		}
	}
	return false
}

// maxLinks bounds how many links one look-up follows.
const maxLinks = 32

// systemVolumes are the volumes a look-up may walk on: the one of the system
// root and the one of its /Library, which is the data volume on a Mac.
func systemVolumes(rootFd int, volume func(role string, st *unix.Stat_t) uint64) (map[uint64]bool, bool) {
	st, err := StatFolder(rootFd)
	if err != nil {
		return nil, false
	}
	devs := map[uint64]bool{volume("system", &st): true}
	lib, err := below("/Library")
	if err != nil {
		return nil, false
	}
	lfd, err := OpenFolder(lib)
	if err != nil {
		return nil, false
	}
	defer unix.Close(lfd)
	lst, err := StatFolder(lfd)
	if err != nil {
		return nil, false
	}
	devs[volume("system", &lst)] = true
	return devs, true
}

// slicesHas says whether list holds s.
func slicesHas(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// pathParts splits a path into its names, without empty ones and ".".
func pathParts(p string) []string {
	var out []string
	for _, c := range strings.Split(p, "/") {
		if c != "" && c != "." {
			out = append(out, c)
		}
	}
	return out
}

// lookUpPath finds what the absolute logical path leads to, below the system
// root, one name at a time through folder handles. Before each name it checks
// that the path so far is not a mount folder, and each name is described
// without following a link and must be on one of the system's volumes; a
// folder is only opened once that holds, so nothing on a share or another
// volume is ever opened. With follow false a link anywhere cannot be told.
// With follow true a link is read and followed, at most maxLinks times; a
// ".." in a link's target goes one folder up, a ".." in the path itself
// cannot be told. It returns the description of what is there.
func lookUpPath(logical string, follow bool, volume func(role string, st *unix.Stat_t) uint64, hops *[]Hop) (unix.Stat_t, string, Found) {
	var none unix.Stat_t
	note := func(path string, st *unix.Stat_t, link bool) {
		if hops != nil {
			*hops = append(*hops, Hop{Path: path, Link: link, Uid: st.Uid, Mode: uint32(st.Mode)})
		}
	}
	if !filepath.IsAbs(logical) || strings.IndexByte(logical, 0) >= 0 {
		return none, "", FoundUnsure
	}
	for _, c := range strings.Split(logical, "/") {
		if c == ".." {
			return none, "", FoundUnsure
		}
	}
	rootPhys, err := below("/")
	if err != nil {
		return none, "", FoundUnsure
	}
	rootFd, err := OpenFolder(rootPhys)
	if err != nil {
		return none, "", FoundUnsure
	}
	// fds holds the handle of each folder walked so far, the root first; names
	// holds the name of each but the root.
	fds, names := []int{rootFd}, []string(nil)
	defer func() {
		for _, fd := range fds {
			unix.Close(fd)
		}
	}()
	devs, ok := systemVolumes(rootFd, volume)
	if !ok {
		return none, "", FoundUnsure
	}
	if hops != nil {
		if rst, err := StatFolder(rootFd); err == nil {
			note("/", &rst, false)
		}
	}
	pending := pathParts(LogicalForm(filepath.Clean(logical)))
	links := 0
	for len(pending) > 0 {
		c := pending[0]
		pending = pending[1:]
		if c == ".." {
			if len(names) > 0 {
				unix.Close(fds[len(fds)-1])
				fds, names = fds[:len(fds)-1], names[:len(names)-1]
			}
			continue
		}
		cur := LogicalForm("/" + strings.Join(append(append([]string(nil), names...), c), "/"))
		if underMount(cur) {
			return none, "", FoundElsewhere
		}
		fd := fds[len(fds)-1]
		st, err := StatEntry(fd, c)
		switch {
		case errors.Is(err, os.ErrNotExist), errors.Is(err, unix.ENOTDIR):
			return none, "", FoundNot
		case err != nil:
			return none, "", FoundUnsure
		}
		if !devs[volume("program", &st)] {
			return none, "", FoundElsewhere
		}
		switch KindOf(&st) {
		case unix.S_IFLNK:
			if !follow {
				return st, "", FoundUnsure
			}
			if links++; links > maxLinks {
				return none, "", FoundUnsure
			}
			note(cur, &st, true)
			target, err := ReadLink(fd, c)
			if err != nil || strings.IndexByte(target, 0) >= 0 {
				return none, "", FoundUnsure
			}
			if strings.HasPrefix(target, "/") {
				for _, f := range fds[1:] {
					unix.Close(f)
				}
				fds, names = fds[:1], nil
				// Only empty names and "." are dropped: a ".." goes up one
				// folder of the walk, as the system does after a link. The
				// data volume's second name is dropped only from a target
				// without "..", where that changes nothing.
				parts := pathParts(target)
				target = "/" + strings.Join(parts, "/")
				if !slicesHas(parts, "..") {
					target = LogicalForm(target)
				}
			}
			pending = append(pathParts(target), pending...)
			continue
		case unix.S_IFDIR:
		default:
			if len(pending) == 0 {
				note(joinPath(append(names, c)), &st, false)
				return st, joinPath(append(names, c)), FoundYes
			}
			return none, "", FoundNot
		}
		if len(pending) == 0 {
			note(joinPath(append(names, c)), &st, false)
			return st, joinPath(append(names, c)), FoundYes
		}
		nfd, err := OpenChildFolder(fd, c, st)
		switch {
		case errors.Is(err, os.ErrNotExist):
			return none, "", FoundNot
		case err != nil:
			return none, "", FoundUnsure
		}
		fds, names = append(fds, nfd), append(names, c)
		note(joinPath(names), &st, false)
	}
	st, err := StatFolder(fds[len(fds)-1])
	if err != nil {
		return none, "", FoundUnsure
	}
	return st, joinPath(names), FoundYes
}

// joinPath makes the logical path of a list of names.
func joinPath(names []string) string { return "/" + strings.Join(names, "/") }

// LookUp is LookUpPath without the path.
func LookUp(logical string, follow bool, volume func(role string, st *unix.Stat_t) uint64) (unix.Stat_t, Found) {
	st, _, f := lookUpPath(logical, follow, volume, nil)
	return st, f
}

// LookUpPath is LookUp that also returns the logical path of what was found,
// with every link on the way read and followed when follow is true. The path
// is empty unless something was found.
func LookUpPath(logical string, follow bool, volume func(role string, st *unix.Stat_t) uint64) (unix.Stat_t, string, Found) {
	return lookUpPath(logical, follow, volume, nil)
}

// Hop is one thing a look-up passed: a folder it walked through, a link it
// followed, or the file it ended at. Path is the logical path of the entry.
// Link says that it is a link; Uid and Mode are what lstat or fstat said.
type Hop struct {
	Path string
	Link bool
	Uid  uint32
	Mode uint32
}

// LookUpHops is LookUpPath with links followed that also returns every hop of
// the walk, in order: the root folder, each folder below it, each link and the
// last entry. A caller that must trust the whole way, not only the end, checks
// each hop.
func LookUpHops(logical string, volume func(role string, st *unix.Stat_t) uint64) (unix.Stat_t, string, []Hop, Found) {
	var hops []Hop
	st, got, f := lookUpPath(logical, true, volume, &hops)
	return st, got, hops, f
}
