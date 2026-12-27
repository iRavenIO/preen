package act

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"strings"

	"golang.org/x/sys/unix"
)

// Everything below works through folder handles and calls that never follow a
// link. A path is opened only as a whole, with O_NOFOLLOW_ANY, so a link in
// any component, the last included, refuses it.

const (
	openDirFlags  = unix.O_NOFOLLOW_ANY | unix.O_DIRECTORY | unix.O_RDONLY | unix.O_CLOEXEC
	childDirFlags = unix.O_NOFOLLOW | unix.O_DIRECTORY | unix.O_RDONLY | unix.O_CLOEXEC
)

func eintr(f func() error) error {
	for {
		if err := f(); err != unix.EINTR {
			return err
		}
	}
}

// errLink says that a link was met where a real object was required.
var errLink = errors.New("a link")

func openAbs(path string) (int, error) {
	var fd int
	err := eintr(func() (err error) { fd, err = unix.Open(path, openDirFlags, 0); return })
	if err == unix.ELOOP || err == unix.ENOTDIR {
		var st unix.Stat_t
		if unix.Lstat(path, &st) == nil && st.Mode&unix.S_IFMT == unix.S_IFLNK {
			return -1, errLink
		}
	}
	if err != nil {
		return -1, err
	}
	return fd, nil
}

func openChild(fd int, name string) (int, error) {
	var nfd int
	err := eintr(func() (err error) { nfd, err = unix.Openat(fd, name, childDirFlags, 0); return })
	if err == unix.ELOOP || err == unix.ENOTDIR {
		var st unix.Stat_t
		if unix.Fstatat(fd, name, &st, unix.AT_SYMLINK_NOFOLLOW) == nil && st.Mode&unix.S_IFMT == unix.S_IFLNK {
			return -1, errLink
		}
	}
	if err != nil {
		return -1, err
	}
	return nfd, nil
}

func statAt(fd int, name string) (unix.Stat_t, error) {
	var st unix.Stat_t
	err := eintr(func() error { return unix.Fstatat(fd, name, &st, unix.AT_SYMLINK_NOFOLLOW) })
	return st, err
}

func fstat(fd int) (unix.Stat_t, error) {
	var st unix.Stat_t
	err := eintr(func() error { return unix.Fstat(fd, &st) })
	return st, err
}

func identOf(st *unix.Stat_t) Ident {
	return Ident{
		Dev: uint64(uint32(st.Dev)), Ino: st.Ino, Type: uint32(st.Mode) & unix.S_IFMT,
		BirthSec: int64(st.Btim.Sec), BirthNsec: int64(st.Btim.Nsec),
		Size: st.Size, MtimeSec: int64(st.Mtim.Sec), MtimeNsec: int64(st.Mtim.Nsec), UID: st.Uid,
	}
}

// sameObject compares what makes an object the same one: device, inode, kind
// and birth time. A folder is also the same after its contents change, so its
// size and times are not compared; a file's size and time are.
func sameObject(a, b Ident) bool {
	return a.Dev == b.Dev && a.Ino == b.Ino && a.Type == b.Type && a.BirthSec == b.BirthSec && a.BirthNsec == b.BirthNsec && a.UID == b.UID
}

func sameFile(a, b Ident) bool {
	if !sameObject(a, b) {
		return false
	}
	if a.Type == unix.S_IFREG {
		return a.Size == b.Size && a.MtimeSec == b.MtimeSec && a.MtimeNsec == b.MtimeNsec
	}
	return true
}

// hashAt hashes the regular file called name in fd, opened without following
// a link. It reads through the handle, so the file it hashes is the one it
// described.
func hashAt(fd int, name string, want Ident) (string, error) {
	var ffd int
	err := eintr(func() (err error) {
		ffd, err = unix.Openat(fd, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_NONBLOCK, 0)
		return
	})
	if err != nil {
		return "", err
	}
	f := os.NewFile(uintptr(ffd), "item")
	defer f.Close()
	st, err := fstat(ffd)
	if err != nil {
		return "", err
	}
	if !sameFile(identOf(&st), want) {
		return "", errChangedObj
	}
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

var errChangedObj = errors.New("the object changed")

// renameExcl moves one name to another folder without overwriting and
// without following a link. A move across volumes is EXDEV.
func renameExcl(srcfd int, from string, dstfd int, to string) error {
	return eintr(func() error {
		return unix.RenameatxNp(srcfd, from, dstfd, to, unix.RENAME_EXCL|unix.RENAME_NOFOLLOW_ANY)
	})
}

func randomID() (string, error) {
	var b [8]byte
	f, err := os.Open("/dev/urandom")
	if err != nil {
		return "", err
	}
	defer f.Close()
	if _, err := io.ReadFull(f, b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

func b64(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

func unb64(s string) (string, error) {
	b, err := base64.StdEncoding.DecodeString(s)
	return string(b), err
}

// ModeChange is one regular file that lost its execute bits.
type ModeChange struct {
	Rel string `json:"rel_b64"` // path inside the item, base64 of the raw bytes; "" is the item itself
	Old uint32 `json:"old_mode"`
}

const execBits = 0o111

// modeWalkLimit is MaxModeWalk; a test in this package lowers it.
var modeWalkLimit = MaxModeWalk

const maxModeDepth = 256

// Walk is what stripExec did.
type walkResult struct {
	Changes []ModeChange
	// Marked lists the files that got the quarantine attribute from Preen.
	Marked  []string
	Partial bool
}

// stripExec removes the execute bits (and setuid, setgid and sticky) of every
// regular file of the item called name in fd and gives each the quarantine
// attribute. The walk follows no link and visits at most modeWalkLimit
// entries; past that it stops and says so. A single file is only stripped: the
// caller marks the top item.
func stripExec(fd int, name string, when string) (walkResult, error) {
	var w walkResult
	st, err := statAt(fd, name)
	if err != nil {
		return w, err
	}
	budget := modeWalkLimit
	switch st.Mode & unix.S_IFMT {
	case unix.S_IFREG:
		c, err := chmodRegular(fd, name, "", &st, false)
		if c != nil {
			w.Changes = append(w.Changes, *c)
		}
		return w, err
	case unix.S_IFDIR:
		dfd, err := openChild(fd, name)
		if err != nil {
			return w, err
		}
		defer unix.Close(dfd)
		w.Partial = walkStrip(dfd, "", &budget, &w, 0, when)
		return w, nil
	}
	return w, nil
}

// planStrip writes into p the modes and marks that stripExec and the mark on
// the item will change, before anything is changed. It changes nothing.
func planStrip(parent, name string, p *Part) {
	pfd, err := openAbs(parent)
	if err != nil {
		return
	}
	defer unix.Close(pfd)
	st, err := statAt(pfd, name)
	if err != nil || st.Mode&unix.S_IFMT != unix.S_IFREG && st.Mode&unix.S_IFMT != unix.S_IFDIR {
		return
	}
	p.Planned = true
	had := hasMark(pfd, name)
	p.HadAttr, p.AttrSet = had, !had
	budget := modeWalkLimit
	planEntry(pfd, name, "", &st, p, &budget, 0)
}

func planEntry(dfd int, name, rel string, st *unix.Stat_t, p *Part, budget *int, depth int) {
	mode := uint32(st.Mode) & 0o7777
	if st.Mode&unix.S_IFMT == unix.S_IFREG {
		// A file inside a folder gets the mark too, and is opened to its owner
		// for it.
		widened := depth > 0 && mode&0o600 != 0o600
		if depth > 0 && !hasMark(dfd, name) {
			p.Marked = append(p.Marked, b64(rel))
		}
		if mode&(execBits|0o7000) != 0 || widened {
			p.Modes = append(p.Modes, ModeChange{Rel: b64(rel), Old: mode})
		}
		return
	}
	if st.Mode&unix.S_IFMT != unix.S_IFDIR || depth > maxModeDepth+1 {
		return
	}
	cfd, err := openChild(dfd, name)
	if err != nil {
		return
	}
	defer unix.Close(cfd)
	f, err := openDirAgain(cfd)
	if err != nil {
		return
	}
	names, _ := f.Readdirnames(-1)
	f.Close()
	for _, n := range names {
		if *budget <= 0 {
			return
		}
		*budget--
		child, err := statAt(cfd, n)
		if err != nil {
			continue
		}
		r := n
		if rel != "" {
			r = rel + "/" + n
		}
		planEntry(cfd, n, r, &child, p, budget, depth+1)
	}
}

func openDirAgain(dfd int) (*os.File, error) {
	fd, err := unix.Openat(dfd, ".", childDirFlags, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), "dir"), nil
}

// hasMark says whether the item carries the quarantine attribute.
func hasMark(dfd int, name string) bool {
	fd, err := openAny(dfd, name)
	if err != nil {
		return false
	}
	defer unix.Close(fd)
	_, err = unix.Fgetxattr(fd, quarantineAttr, nil)
	return err == nil
}

// chmodRegular strips the bits with fchmodat on the folder handle and the
// name, never following a link.
func chmodRegular(dfd int, name, rel string, st *unix.Stat_t, force bool) (*ModeChange, error) {
	mode := uint32(st.Mode) & 0o7777
	changes := mode&(execBits|0o7000) != 0
	if !changes && !force {
		return nil, nil
	}
	got, err := statAt(dfd, name)
	if err != nil || got.Ino != st.Ino || got.Dev != st.Dev || got.Mode&unix.S_IFMT != unix.S_IFREG {
		return nil, errChangedObj
	}
	if err := eintr(func() error { return unix.Fchmodat(dfd, name, mode&0o666&^execBits, unix.AT_SYMLINK_NOFOLLOW) }); err != nil {
		return nil, err
	}
	if !changes {
		return nil, nil
	}
	return &ModeChange{Rel: b64(rel), Old: mode}, nil
}

func walkStrip(dfd int, rel string, budget *int, w *walkResult, depth int, when string) (partial bool) {
	if depth > maxModeDepth {
		return true
	}
	nfd, err := unix.Openat(dfd, ".", childDirFlags, 0)
	if err != nil {
		return true
	}
	f := os.NewFile(uintptr(nfd), "dir")
	names, err := f.Readdirnames(-1)
	f.Close()
	if err != nil {
		partial = true
	}
	for _, n := range names {
		if *budget <= 0 {
			return true
		}
		*budget--
		st, err := statAt(dfd, n)
		if err != nil {
			partial = true
			continue
		}
		r := n
		if rel != "" {
			r = rel + "/" + n
		}
		switch st.Mode & unix.S_IFMT {
		case unix.S_IFREG:
			// The mark needs the file to be readable by its owner: open
			// the owner's read and write for a moment, then set the final
			// mode in one step.
			orig := uint32(st.Mode) & 0o7777
			widened := false
			if orig&0o600 != 0o600 {
				if err := eintr(func() error { return unix.Fchmodat(dfd, n, orig|0o600, unix.AT_SYMLINK_NOFOLLOW) }); err == nil {
					widened = true
				}
			}
			if had, err := markQuarantined(dfd, n, when); err != nil {
				partial = true
			} else if !had {
				w.Marked = append(w.Marked, b64(r))
			}
			c, err := chmodRegular(dfd, n, r, &st, widened)
			if err != nil {
				partial = true
			} else if c != nil {
				w.Changes = append(w.Changes, *c)
			}
		case unix.S_IFDIR:
			cfd, err := openChild(dfd, n)
			if err != nil {
				partial = true
				continue
			}
			if walkStrip(cfd, r, budget, w, depth+1, when) {
				partial = true
			}
			unix.Close(cfd)
		}
	}
	return partial
}

// restoreModes puts the recorded modes back on the item called name in fd.
// It follows no link, refuses a relative path that leaves the item and never
// sets more than the permission bits: no setuid, setgid or sticky.
func restoreModes(fd int, name string, changes []ModeChange) error {
	var firstErr error
	for _, c := range changes {
		parts, err := relParts(name, c.Rel)
		if err != nil {
			firstErr = orErr(firstErr, err)
			continue
		}
		if err := withEntry(fd, parts, func(dir int, last string) error {
			return eintr(func() error { return unix.Fchmodat(dir, last, c.Old&0o777, unix.AT_SYMLINK_NOFOLLOW) })
		}); err != nil {
			firstErr = orErr(firstErr, err)
		}
	}
	return firstErr
}

// unmarkFiles removes the quarantine attribute from the files Preen marked.
func unmarkFiles(fd int, name string, rels []string) error {
	var firstErr error
	for _, r := range rels {
		parts, err := relParts(name, r)
		if err != nil {
			firstErr = orErr(firstErr, err)
			continue
		}
		if err := withEntry(fd, parts, func(dir int, last string) error {
			ffd, err := openAny(dir, last)
			if err != nil {
				return err
			}
			defer unix.Close(ffd)
			if err := unix.Fremovexattr(ffd, quarantineAttr); err != nil && err != unix.ENOATTR {
				return err
			}
			return nil
		}); err != nil {
			firstErr = orErr(firstErr, err)
		}
	}
	return firstErr
}

func relParts(name, relB64 string) ([]string, error) {
	rel, err := unb64(relB64)
	if err != nil || strings.HasPrefix(rel, "/") {
		return nil, errors.New("a record is damaged")
	}
	parts := []string{name}
	if rel != "" {
		parts = append(parts, strings.Split(rel, "/")...)
	}
	for _, p := range parts {
		if p == "" || p == "." || p == ".." {
			return nil, errors.New("a record is damaged")
		}
	}
	return parts, nil
}

func orErr(a, b error) error {
	if a != nil {
		return a
	}
	return b
}

// withEntry opens the folders of parts without following a link and calls fn
// with the folder that holds the last name, if it is a regular file there.
func withEntry(fd int, parts []string, fn func(dir int, last string) error) error {
	cur := fd
	defer func() {
		if cur != fd {
			unix.Close(cur)
		}
	}()
	for _, p := range parts[:len(parts)-1] {
		n, err := openChild(cur, p)
		if err != nil {
			return err
		}
		if cur != fd {
			unix.Close(cur)
		}
		cur = n
	}
	last := parts[len(parts)-1]
	st, err := statAt(cur, last)
	if err != nil || st.Mode&unix.S_IFMT != unix.S_IFREG {
		return errChangedObj
	}
	return fn(cur, last)
}

const quarantineAttr = "com.apple.quarantine"

// markQuarantined sets the quarantine attribute on the item called name in fd
// and says whether it was already there. An attribute that is there is kept
// as it is, whatever its size.
func markQuarantined(fd int, name string, when string) (had bool, err error) {
	ffd, err := openAny(fd, name)
	if err != nil {
		return false, err
	}
	defer unix.Close(ffd)
	if _, e := unix.Fgetxattr(ffd, quarantineAttr, nil); e == nil {
		return true, nil
	} else if e != unix.ENOATTR {
		return false, e
	}
	val := []byte("0083;" + when + ";Preen;")
	return false, unix.Fsetxattr(ffd, quarantineAttr, val, 0)
}

func unmarkQuarantined(fd int, name string) error {
	ffd, err := openAny(fd, name)
	if err != nil {
		return err
	}
	defer unix.Close(ffd)
	return unix.Fremovexattr(ffd, quarantineAttr)
}

// openAny opens a file or folder without following a link.
func openAny(fd int, name string) (int, error) {
	var ffd int
	err := eintr(func() (err error) {
		ffd, err = unix.Openat(fd, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_NONBLOCK, 0)
		return
	})
	return ffd, err
}
