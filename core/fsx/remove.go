// Removal through handles. Some windows remain that cannot be closed without
// a delete-by-handle call, which the system does not offer:
//
//   - A file, link or other non-folder item that is replaced by a rename
//     after its identity check is unlinked under that name, whatever it is
//     by then.
//   - A subfolder that is renamed out of the item during the walk is still
//     emptied, through the handle that was already open on it.
//   - The final removal of a folder takes away whatever empty folder has
//     that name at that moment.
//
// Folders are opened and compared by handle, so a swap for a link or for
// another folder is caught before anything below it is touched.
package fsx

import (
	"context"
	"errors"
	"fmt"

	"golang.org/x/sys/unix"
)

// Errors of RemoveItem.
var (
	// ErrChanged means the name no longer leads to the object that was
	// scanned. Nothing was removed.
	ErrChanged = errors.New("fsx: item changed since the scan")
	// ErrGone means the name does not exist.
	ErrGone = errors.New("fsx: item is gone")
	// ErrOtherDevice means the item lives on another device than the folder
	// that holds it. Nothing was removed.
	ErrOtherDevice = errors.New("fsx: item is on another device")
	// ErrIncomplete means something was left behind. What was removed stays
	// removed.
	ErrIncomplete = errors.New("fsx: some entries were left")
)

// RemoveStats says what a removal did.
type RemoveStats struct {
	Freed   int64 // allocated bytes of the files removed
	Removed int64 // entries removed, the item itself included
	Left    int64 // entries left behind
}

// testHook is called by tests only, at the two points where another process
// could swap a name. stage is "checked" (the item passed its identity check,
// name is the item) or "listed" (an entry was described but not yet opened,
// dir is the folder that holds it). It is nil in normal use.
var testHook func(stage string, dir *Dir, name string)

// entryDevice says which device an entry is on. Tests replace it to stand in
// for a mount point, which a test cannot make.
var entryDevice = func(st *unix.Stat_t) uint64 { return uint64(uint32(st.Dev)) }

func hook(stage string, fd int, name string) {
	if testHook != nil {
		testHook(stage, &Dir{fd: fd}, name)
	}
}

// RemoveItem removes the file, link or folder called name inside d. want is
// the identity recorded when the item was scanned: the item is removed only
// if it still has it. Everything is done through directory handles and calls
// that never follow a link, so a name swapped for a link cannot redirect the
// removal. A link is removed as a link and its target is not touched.
//
// refuse is asked about the item's name and about every entry name met
// below it. An entry it refuses, and anything on another device than d, is
// left alone and not entered; the result is then ErrIncomplete.
//
// ctx is not looked at inside one item: an item is finished once begun.
func (d *Dir) RemoveItem(ctx context.Context, name string, want Identity, refuse func(name string) bool) (RemoveStats, error) {
	var stats RemoveStats
	if err := checkName(name); err != nil {
		return stats, err
	}
	if refuse != nil && refuse(name) {
		stats.Left = 1
		return stats, fmt.Errorf("%w: %s is refused", ErrIncomplete, name)
	}
	self, err := d.Identity()
	if err != nil {
		return stats, err
	}
	id, st, err := d.Lstat(name)
	if err != nil {
		if errors.Is(err, unix.ENOENT) {
			return stats, ErrGone
		}
		return stats, err
	}
	if !sameIdentity(id, want) {
		return stats, ErrChanged
	}
	if id.Dev != self.Dev {
		return stats, ErrOtherDevice
	}
	hook("checked", d.fd, name)

	if id.Type != unix.S_IFDIR {
		if err := eintr(func() error { return unix.Unlinkat(d.fd, name, 0) }); err != nil {
			if err == unix.ENOENT {
				return stats, ErrGone
			}
			stats.Left = 1
			return stats, fmt.Errorf("%w: %s: %v", ErrIncomplete, name, err)
		}
		stats.Removed = 1
		if st.Nlink == 1 {
			stats.Freed = st.Blocks * 512
		}
		return stats, nil
	}

	fd, err := openDirAt(d.fd, name)
	if err != nil {
		switch {
		case errors.Is(err, ErrLink), errors.Is(err, unix.ENOTDIR), errors.Is(err, unix.ELOOP):
			return stats, ErrChanged
		case errors.Is(err, unix.ENOENT):
			return stats, ErrGone
		}
		stats.Left = 1
		return stats, fmt.Errorf("%w: %s: %v", ErrIncomplete, name, err)
	}
	// The open followed a name, not the earlier check. Describe the handle
	// itself: this is what closes the window between the two.
	var got unix.Stat_t
	if err := eintr(func() error { return unix.Fstat(fd, &got) }); err != nil || !sameIdentity(identityOf(&got), want) {
		unix.Close(fd)
		return stats, ErrChanged
	}

	w := &remover{refuse: refuse, dev: self.Dev, stats: &stats}
	empty := w.walk(fd, 1)
	unix.Close(fd)
	if !empty {
		stats.Left++
		return stats, w.incomplete(name)
	}
	if err := eintr(func() error { return unix.Unlinkat(d.fd, name, unix.AT_REMOVEDIR) }); err != nil {
		if err == unix.ENOENT {
			// Someone else took the emptied folder away: nothing is left.
			return stats, nil
		}
		stats.Left++
		w.note(name, err)
		return stats, w.incomplete(name)
	}
	stats.Removed++
	return stats, nil
}

func sameIdentity(a, b Identity) bool {
	return a.Dev == b.Dev && a.Ino == b.Ino && a.Type == b.Type && a.Birth.Equal(b.Birth)
}

type remover struct {
	refuse func(string) bool
	dev    uint64
	stats  *RemoveStats
	first  error
}

// note keeps the first cause, for the error message.
func (w *remover) note(name string, err error) {
	if w.first == nil {
		w.first = fmt.Errorf("%s: %v", name, err)
	}
}

func (w *remover) incomplete(item string) error {
	if w.first != nil {
		return fmt.Errorf("%w (%v)", ErrIncomplete, w.first)
	}
	return fmt.Errorf("%w in %s", ErrIncomplete, item)
}

// walk removes the contents of the folder open as fd. It reports whether the
// folder is now empty. fd stays open and belongs to the caller.
func (w *remover) walk(fd, depth int) (empty bool) {
	if depth > maxDepth {
		w.note("<deep>", unix.ENAMETOOLONG)
		return false
	}
	// A second handle has its own read position, and "." names the handle
	// itself, so no path is walked.
	rfd, err := openDirAt(fd, ".")
	if err != nil {
		w.note("<dir>", err)
		return false
	}
	names, err := readNames(rfd)
	if err != nil {
		w.note("<dir>", err)
		return false
	}
	empty = true
	for _, name := range names {
		if name == "." || name == ".." {
			continue
		}
		if !w.removeEntry(fd, name, depth) {
			empty = false
		}
	}
	return empty
}

// removeEntry removes the entry name of the folder open as fd. It reports
// whether the entry is gone.
func (w *remover) removeEntry(fd int, name string, depth int) bool {
	if err := checkName(name); err != nil {
		w.stats.Left++
		w.note(name, err)
		return false
	}
	if w.refuse != nil && w.refuse(name) {
		w.stats.Left++
		w.note(name, errors.New("refused"))
		return false
	}
	var st unix.Stat_t
	if err := eintr(func() error { return unix.Fstatat(fd, name, &st, unix.AT_SYMLINK_NOFOLLOW) }); err != nil {
		if err == unix.ENOENT {
			return true // already gone
		}
		w.stats.Left++
		w.note(name, err)
		return false
	}
	if entryDevice(&st) != w.dev {
		w.stats.Left++
		w.note(name, errors.New("on another device"))
		return false
	}
	if uint32(st.Mode)&unix.S_IFMT == unix.S_IFDIR {
		return w.removeDir(fd, name, &st, depth)
	}
	return w.removeFile(fd, name, &st)
}

func (w *remover) removeFile(fd int, name string, st *unix.Stat_t) bool {
	if err := eintr(func() error { return unix.Unlinkat(fd, name, 0) }); err != nil {
		if err == unix.ENOENT {
			return true
		}
		w.stats.Left++
		w.note(name, err)
		return false
	}
	w.stats.Removed++
	if st.Nlink == 1 {
		w.stats.Freed += st.Blocks * 512
	}
	return true
}

// removeDir empties and removes the folder name below fd. st is what the
// last look at the name saw; the handle must agree with it.
func (w *remover) removeDir(fd int, name string, st *unix.Stat_t, depth int) bool {
	hook("listed", fd, name)
	sub, err := openDirAt(fd, name)
	if err != nil {
		if errors.Is(err, unix.ENOENT) {
			return true // already gone
		}
		w.stats.Left++
		w.note(name, err)
		return false
	}
	var got unix.Stat_t
	if err := eintr(func() error { return unix.Fstat(sub, &got) }); err != nil ||
		got.Ino != st.Ino || uint64(uint32(got.Dev)) != uint64(uint32(st.Dev)) {
		unix.Close(sub)
		w.stats.Left++
		w.note(name, errors.New("changed during the walk"))
		return false
	}
	empty := w.walk(sub, depth+1)
	unix.Close(sub)
	if !empty {
		w.stats.Left++
		return false
	}
	if err := eintr(func() error { return unix.Unlinkat(fd, name, unix.AT_REMOVEDIR) }); err != nil {
		if err == unix.ENOENT {
			return true // already gone
		}
		w.stats.Left++
		w.note(name, err)
		return false
	}
	w.stats.Removed++
	return true
}
