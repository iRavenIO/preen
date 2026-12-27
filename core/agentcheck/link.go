package agentcheck

// A file of an agent is often a link into a dotfiles folder, and a memory file
// can name more files with @. The agent obeys what is behind them, so such a
// file is read by its real path. What may be read that way is decided here, for
// both, and it is narrow: a plain file of the person, inside the home folder,
// in no place for secrets.

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/fsx"
)

// Tests replace these: beforeOpen runs between the resolution of a path and its
// opening, lstat and readlink are watched, and no test can make a file of
// another user.
var (
	beforeOpen = func(abs string) {}
	lstat      = unix.Lstat
	readlink   = os.Readlink
	fileOwner  = func() uint32 { return uint32(os.Getuid()) }
)

// target is the file behind a path, as the resolution saw it.
type target struct {
	home  string // the home folder, resolved
	rel   string // the file below it
	dev   uint64
	ino   uint64
	claim bool // the place itself is ~/.claude.json, so that file may be read
}

// refusedPart says why a path below the home folder is never read through a
// link or an import.
func refusedPart(rel string, claudeJSON bool) string {
	parts := strings.Split(strings.ToLower(rel), "/")
	for _, p := range parts {
		if secretStore(p) {
			return "secret"
		}
		for _, b := range browserNames {
			if p == b {
				return "refused"
			}
		}
	}
	// Below Library only the settings folder of one named app, as for a place.
	if parts[0] == "library" && (len(parts) < 4 || parts[1] != "application support") {
		return "refused"
	}
	// Only its tool-server parts are ever read, and only as its own place.
	if !claudeJSON && parts[len(parts)-1] == ".claude.json" {
		return "refused"
	}
	return ""
}

// maxLinks is the most links followed for one path.
const maxLinks = 40

// mounts says whether a path is one that touching can mount a network folder,
// or hang on a share that is gone.
func mounts(parts []string) bool {
	for _, m := range []string{"net", "network", "home", "volumes"} {
		if strings.EqualFold(parts[0], m) {
			return true
		}
	}
	return len(parts) > 1 && strings.EqualFold(parts[0], "system") && strings.EqualFold(parts[1], "volumes")
}

// within says whether p is one of the folders, holds one or is below one.
func within(p string, folders []string) bool {
	for _, f := range folders {
		if p == f || strings.HasPrefix(p, f+"/") || strings.HasPrefix(f, p+"/") {
			return true
		}
	}
	return false
}

// follow resolves abs one name at a time, asking only for the names
// themselves, so that each place is judged before it is touched: a stranger's
// project chooses these paths. own are the folders the check reads anyway, the
// home first. A ".." counts from where the links before it lead. why is empty,
// "missing", "permission", "link" (too many) or "outside" (not touched).
func follow(abs string, own []string) (real string, st unix.Stat_t, why string) {
	todo := strings.Split(abs, "/")
	var done []string
	links, fresh := 0, false
	for len(todo) > 0 {
		name := todo[0]
		todo = todo[1:]
		switch name {
		case "", ".":
			continue
		case "..":
			if len(done) > 0 {
				done, fresh = done[:len(done)-1], false
			}
			continue
		}
		parts := append(done[:len(done):len(done)], name)
		next := "/" + strings.Join(parts, "/")
		if mounts(parts) && !within(next, own) {
			return "", st, "outside"
		}
		if err := lstat(next, &st); err != nil {
			switch {
			case errors.Is(err, unix.ENOENT), errors.Is(err, unix.ENOTDIR), errors.Is(err, unix.ENAMETOOLONG):
				return "", st, "missing"
			case errors.Is(err, unix.EACCES), errors.Is(err, unix.EPERM):
				return "", st, "permission"
			}
			return "", st, "link"
		}
		if uint32(st.Mode)&unix.S_IFMT != unix.S_IFLNK {
			done, fresh = parts, true
			continue
		}
		if links++; links > maxLinks {
			return "", st, "link"
		}
		to, err := readlink(next)
		if err != nil {
			return "", st, "link"
		}
		if filepath.IsAbs(to) {
			done = done[:0]
		}
		fresh = false
		todo = append(strings.Split(to, "/"), todo...)
	}
	real = "/" + strings.Join(done, "/")
	if !fresh {
		if err := lstat(real, &st); err != nil {
			return "", st, "missing"
		}
	}
	return real, st, ""
}

// resolveTarget follows abs to the file behind it. why is empty when that file
// may be read; "missing" says that there is nothing.
func resolveTarget(abs string, own []string, claudeJSON bool) (t target, st unix.Stat_t, why string) {
	real, st, why := follow(abs, own)
	if why != "" {
		return t, st, why
	}
	if uint32(st.Mode)&unix.S_IFMT == unix.S_IFDIR {
		return t, st, "folder"
	}
	home := own[0]
	rel, err := filepath.Rel(home, real)
	if err != nil || rel == "." || !filepath.IsLocal(rel) {
		return t, st, "outside"
	}
	if why := refusedPart(rel, claudeJSON); why != "" {
		return t, st, why
	}
	if uint32(st.Mode)&unix.S_IFMT != unix.S_IFREG || st.Uid != fileOwner() || st.Nlink != 1 {
		return t, st, "refused"
	}
	return target{home: home, rel: rel, dev: uint64(st.Dev), ino: st.Ino, claim: claudeJSON}, st, ""
}

// nameOnDisk is the name of a file of d as the disk writes it, so that no
// letter case can hide a refused name. Empty when there is none.
func nameOnDisk(d *fsx.Dir, name string) string {
	names, err := d.Names()
	if err != nil {
		return ""
	}
	found := ""
	for _, n := range names {
		if n == name {
			return n
		}
		if strings.EqualFold(n, name) {
			found = n
		}
	}
	return found
}

// read opens the target from the home folder one name at a time, with no link
// followed, and reads it only when it is still the file that was resolved.
func (t target) read(limit int64) (data []byte, tooLarge bool, kind string) {
	beforeOpen(filepath.Join(t.home, t.rel))
	d, err := fsx.OpenRoot(t.home)
	if err != nil {
		return nil, false, errKind(err)
	}
	defer func() { d.Close() }()
	home, err := d.Path()
	if err != nil {
		return nil, false, "io"
	}
	parts := strings.Split(t.rel, "/")
	for _, p := range parts[:len(parts)-1] {
		sub, err := d.OpenDir(p)
		if err != nil {
			return nil, false, "link"
		}
		d.Close()
		d = sub
	}
	f, err := d.OpenFile(parts[len(parts)-1])
	if err != nil {
		return nil, false, "link"
	}
	defer f.Close()
	var st unix.Stat_t
	if err := unix.Fstat(int(f.Fd()), &st); err != nil {
		return nil, false, "io"
	}
	if uint64(st.Dev) != t.dev || st.Ino != t.ino || st.Nlink != 1 || st.Uid != fileOwner() {
		return nil, false, "link"
	}
	// Asked again of the names on disk.
	on, err := d.Path()
	name := nameOnDisk(d, parts[len(parts)-1])
	if err != nil || name == "" {
		return nil, false, "io"
	}
	rel, err := filepath.Rel(home, filepath.Join(on, name))
	if err != nil || !filepath.IsLocal(rel) || refusedPart(rel, t.claim) != "" {
		return nil, false, "link"
	}
	if st.Size > limit {
		return nil, true, ""
	}
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, false, errKind(err)
	}
	if int64(len(b)) > limit {
		return nil, true, ""
	}
	return b, false, ""
}
