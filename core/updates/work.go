package updates

// The work folder of one update:
// ~/Library/Application Support/Preen/updates/<random>. It is made and removed
// through folder handles with no link followed, and a lock file in it is held
// while it is in use.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/apps"
	"github.com/iRavenIO/preen/core/fsx"
	"github.com/iRavenIO/preen/core/trash"
)

var workParts = []string{"Library", "Application Support", "Preen", "updates"}

const (
	lockName  = "lock"
	mountName = "mnt"
	staleAge  = 24 * time.Hour
	// maxDepth bounds every walk of a tree.
	maxDepth = 256

	openFolder = unix.O_RDONLY | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC
)

var errWork = errors.New("updates: the work folder cannot be used")

// openBase walks from home down to the folder of the work folders and refuses a
// link or a folder of somebody else. With create the missing parts are made;
// without it the walk ends at the deepest part there is. It gives the handle
// and the path of what it reached.
func openBase(home string, uid uint32, create bool) (int, string, error) {
	fd, err := unix.Open(home, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW_ANY|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, "", errWork
	}
	path := home
	owned := func(fd int) bool {
		var st unix.Stat_t
		return unix.Fstat(fd, &st) == nil && st.Uid == uid
	}
	if !owned(fd) {
		unix.Close(fd)
		return -1, "", errWork
	}
	for _, name := range workParts {
		if create {
			if err := unix.Mkdirat(fd, name, 0o700); err != nil && err != unix.EEXIST {
				unix.Close(fd)
				return -1, "", errWork
			}
		}
		next, err := unix.Openat(fd, name, openFolder, 0)
		if err == unix.ENOENT && !create {
			return fd, path, nil
		}
		unix.Close(fd)
		if err != nil {
			return -1, "", errWork
		}
		fd, path = next, filepath.Join(path, name)
		if !owned(fd) {
			unix.Close(fd)
			return -1, "", errWork
		}
	}
	return fd, path, nil
}

// workDir is one work folder in use.
type workDir struct {
	base     *fsx.Dir // the folder of the work folders
	name     string
	path     string
	fd       int // the work folder
	lock     int
	identity fsx.Identity
}

func newWork(home string, uid uint32) (*workDir, error) {
	base, basePath, err := openBase(home, uid, true)
	if err != nil {
		return nil, err
	}
	defer unix.Close(base)
	if err := unix.Fchmod(base, 0o700); err != nil {
		return nil, errWork
	}
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return nil, errWork
	}
	name := hex.EncodeToString(b[:])
	if err := unix.Mkdirat(base, name, 0o700); err != nil {
		return nil, errWork
	}
	w, err := useWork(basePath, name)
	if err != nil {
		_ = unix.Unlinkat(base, name, unix.AT_REMOVEDIR)
		return nil, err
	}
	return w, nil
}

// useWork opens the work folder called name and takes its lock. It fails when
// somebody else holds the lock.
func useWork(basePath, name string) (*workDir, error) {
	base, err := fsx.OpenRoot(basePath)
	if err != nil {
		return nil, errWork
	}
	w := &workDir{base: base, name: name, path: filepath.Join(basePath, name), fd: -1, lock: -1}
	ok := false
	defer func() {
		if !ok {
			w.release()
		}
	}()
	id, _, err := base.Lstat(name)
	if err != nil || id.Type != unix.S_IFDIR {
		return nil, errWork
	}
	w.identity = id
	if w.fd, err = unix.Open(w.path, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW_ANY|unix.O_CLOEXEC, 0); err != nil {
		return nil, errWork
	}
	if !w.still() {
		return nil, errWork
	}
	if w.lock, err = unix.Openat(w.fd, lockName, unix.O_RDONLY|unix.O_CREAT|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0o600); err != nil {
		return nil, errWork
	}
	if err := unix.Flock(w.lock, unix.LOCK_EX|unix.LOCK_NB); err != nil {
		return nil, errWork
	}
	ok = true
	return w, nil
}

// still says whether the path of the work folder leads to the folder held, with
// no link in it. It is asked before a program gets a path below it.
func (w *workDir) still() bool {
	fd, err := unix.Open(w.path, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW_ANY|unix.O_CLOEXEC, 0)
	if err != nil {
		return false
	}
	defer unix.Close(fd)
	var now, held unix.Stat_t
	return unix.Fstat(fd, &now) == nil && unix.Fstat(w.fd, &held) == nil && now.Dev == held.Dev && now.Ino == held.Ino
}

func (w *workDir) release() {
	if w.lock >= 0 {
		unix.Close(w.lock)
	}
	if w.fd >= 0 {
		unix.Close(w.fd)
	}
	w.lock, w.fd = -1, -1
	w.base.Close()
}

// remove lets a mounted image go and removes the work folder, and nothing else.
// What is still mounted is on another device and is not entered; the folder
// then stays for Sweep. A folder with a journal stays whoever asks.
func (w *workDir) remove(run toolRun) error {
	if w.fd < 0 {
		return nil
	}
	defer w.release()
	if hasJournal(w.fd, journalName) {
		return errWork
	}
	var let error
	var mnt unix.Stat_t
	if unix.Fstatat(w.fd, mountName, &mnt, unix.AT_SYMLINK_NOFOLLOW) == nil {
		let = letGo(context.Background(), run, w.path)
	}
	var st unix.Stat_t
	if err := unix.Fstat(w.fd, &st); err != nil {
		return errWork
	}
	loosen(w.fd, st.Dev, 0)
	if _, err := w.base.RemoveItem(context.Background(), w.name, w.identity, nil); err != nil {
		return errWork
	}
	if let != nil {
		return errWork
	}
	return nil
}

// names lists the folder behind fd through a handle of its own.
func names(fd int) ([]string, error) {
	again, err := unix.Openat(fd, ".", openFolder, 0)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(again), "folder")
	defer f.Close()
	return f.Readdirnames(-1)
}

// loosen takes away what an unpacked app can carry to keep itself from being
// removed: a folder that may not be written, and a lock flag.
func loosen(fd int, dev int32, depth int) {
	const locked = unix.UF_IMMUTABLE | unix.UF_APPEND
	list, err := names(fd)
	if err != nil || depth > maxDepth {
		return
	}
	for _, n := range list {
		var st unix.Stat_t
		if unix.Fstatat(fd, n, &st, unix.AT_SYMLINK_NOFOLLOW) != nil || st.Dev != dev {
			continue
		}
		kind := uint32(st.Mode) & unix.S_IFMT
		if kind != unix.S_IFDIR && (kind != unix.S_IFREG || st.Flags&locked == 0) {
			continue
		}
		if kind == unix.S_IFDIR && st.Mode&0o700 != 0o700 {
			_ = unix.Fchmodat(fd, n, uint32(st.Mode&0o777)|0o700, unix.AT_SYMLINK_NOFOLLOW)
		}
		child, err := unix.Openat(fd, n, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
		if err != nil {
			continue
		}
		if st.Flags&locked != 0 {
			_ = unix.Fchflags(child, int(st.Flags&^uint32(locked)))
		}
		if kind == unix.S_IFDIR {
			loosen(child, dev, depth+1)
		}
		unix.Close(child)
	}
}

// Leftover is a work folder that Sweep could not settle: it can hold an app.
type Leftover struct {
	// Path is the work folder; Name is the app, "" when it cannot be told.
	Path, Name string
}

// Sweep looks at the work folders that earlier runs left under the home of d
// and that nobody uses. One with a journal is settled, whatever its age: the
// old app goes to the Trash with mover, or the new one that never came into
// place is removed. What cannot be settled stays and is returned. One without
// a journal is removed when it is more than a day old; a mounted image in it is
// let go first. It runs when the person asked for a check or an update, never
// by itself.
func Sweep(ctx context.Context, d Deps, mover trash.Mover) ([]Leftover, error) {
	if d.sys.euid == 0 {
		return nil, ErrRoot
	}
	return sweep(ctx, d.home, d.sys.uid, time.Now(), d.run, d.sys.roots, mover, d.verify)
}

func sweep(ctx context.Context, home string, uid uint32, now time.Time, run toolRun, roots []apps.Root, mover trash.Mover,
	verify func(ctx context.Context, path string) (signed, error)) ([]Leftover, error) {
	fd, path, err := openBase(home, uid, false)
	if err != nil {
		return nil, err
	}
	defer unix.Close(fd)
	// Without all the parts there was no update.
	if !strings.HasSuffix(path, "/"+strings.Join(workParts, "/")) {
		return nil, nil
	}
	list, err := names(fd)
	if err != nil {
		return nil, errWork
	}
	var left []Leftover
	var failed error
	for _, n := range list {
		// Only a folder with a name that newWork makes is touched.
		if b, err := hex.DecodeString(n); err != nil || len(b) != 16 {
			continue
		}
		var st unix.Stat_t
		if unix.Fstatat(fd, n, &st, unix.AT_SYMLINK_NOFOLLOW) != nil || uint32(st.Mode)&unix.S_IFMT != unix.S_IFDIR ||
			st.Uid != uid {
			continue
		}
		journaled := hasJournal(fd, n+"/"+journalName)
		if !journaled && now.Sub(time.Unix(st.Btim.Sec, st.Btim.Nsec)) < staleAge {
			continue
		}
		w, err := useWork(path, n)
		if err != nil {
			continue // in use
		}
		// Asked again under the lock.
		if hasJournal(w.fd, journalName) {
			j, err := readJournal(w, roots)
			if err != nil || !settle(ctx, w, j, mover, verify) {
				left = append(left, Leftover{Path: w.path, Name: journalApp(j)})
				w.release()
				continue
			}
		}
		if err := w.remove(run); err != nil {
			failed = err
		}
	}
	return left, failed
}
