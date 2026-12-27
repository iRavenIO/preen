package fsx

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

// tree records every path below root with its type, size, mode, link target
// and content, so that a test can say a folder is exactly as it was.
func tree(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		info, err := os.Lstat(p)
		if err != nil {
			return err
		}
		desc := fmt.Sprintf("%v %d", info.Mode(), info.Size())
		switch {
		case info.Mode()&os.ModeSymlink != 0:
			l, _ := os.Readlink(p)
			desc += " -> " + l
		case info.Mode().IsRegular():
			b, _ := os.ReadFile(p)
			desc += " " + string(b)
		}
		out[rel] = desc
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func put(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func idOf(t *testing.T, d *Dir, name string) Identity {
	t.Helper()
	id, _, err := d.Lstat(name)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func exists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

func setHook(t *testing.T, f func(stage string, dir *Dir, name string)) {
	t.Helper()
	testHook = f
	t.Cleanup(func() { testHook = nil })
}

var bg = context.Background()

func TestRemoveItemFolderWithNesting(t *testing.T) {
	root := realDir(t)
	put(t, filepath.Join(root, "item", "a", "b", "c.txt"), "hello")
	put(t, filepath.Join(root, "item", "a", "d.txt"), "x")
	put(t, filepath.Join(root, "item", "top.txt"), "y")
	if err := os.MkdirAll(filepath.Join(root, "item", "empty", "deeper"), 0o755); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(root, "sibling", "keep.txt"), "keep")
	put(t, filepath.Join(root, "item2", "keep.txt"), "keep")

	d := openRoot(t, root)
	st, err := d.RemoveItem(bg, "item", idOf(t, d, "item"), nil)
	if err != nil {
		t.Fatalf("RemoveItem: %v", err)
	}
	if exists(filepath.Join(root, "item")) {
		t.Error("item still exists")
	}
	// 3 files, folders a, a/b, empty, empty/deeper, and the item itself.
	if st.Removed != 8 || st.Left != 0 {
		t.Errorf("stats = %+v, want 8 removed, 0 left", st)
	}
	if st.Freed <= 0 {
		t.Errorf("Freed = %d, want positive", st.Freed)
	}
	for _, p := range []string{"sibling/keep.txt", "item2/keep.txt"} {
		if !exists(filepath.Join(root, p)) {
			t.Errorf("%s was removed", p)
		}
	}
}

func TestRemoveItemFile(t *testing.T) {
	root := realDir(t)
	put(t, filepath.Join(root, "f.bin"), strings.Repeat("z", 9000))
	d := openRoot(t, root)
	st, err := d.RemoveItem(bg, "f.bin", idOf(t, d, "f.bin"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if exists(filepath.Join(root, "f.bin")) {
		t.Error("file still exists")
	}
	if st.Removed != 1 || st.Freed < 9000 {
		t.Errorf("stats = %+v", st)
	}
}

func TestRemoveItemLinkInsideRemovedAsLink(t *testing.T) {
	root := realDir(t)
	victim := filepath.Join(root, "victim")
	put(t, filepath.Join(victim, "precious.txt"), "precious")
	put(t, filepath.Join(root, "outside.txt"), "outside")
	put(t, filepath.Join(root, "item", "real.txt"), "r")
	if err := os.Symlink(victim, filepath.Join(root, "item", "to-dir")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "outside.txt"), filepath.Join(root, "item", "to-file")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "nowhere"), filepath.Join(root, "item", "dangling")); err != nil {
		t.Fatal(err)
	}
	before := tree(t, victim)

	d := openRoot(t, root)
	if _, err := d.RemoveItem(bg, "item", idOf(t, d, "item"), nil); err != nil {
		t.Fatalf("RemoveItem: %v", err)
	}
	if exists(filepath.Join(root, "item")) {
		t.Error("item still exists")
	}
	if !reflect.DeepEqual(tree(t, victim), before) {
		t.Error("the link target changed")
	}
	if b, _ := os.ReadFile(filepath.Join(root, "outside.txt")); string(b) != "outside" {
		t.Error("the file behind a link changed")
	}
}

func TestRemoveItemItselfALink(t *testing.T) {
	root := realDir(t)
	victim := filepath.Join(root, "victim")
	put(t, filepath.Join(victim, "precious.txt"), "precious")
	if err := os.Symlink(victim, filepath.Join(root, "lnk")); err != nil {
		t.Fatal(err)
	}
	before := tree(t, victim)
	d := openRoot(t, root)
	st, err := d.RemoveItem(bg, "lnk", idOf(t, d, "lnk"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if exists(filepath.Join(root, "lnk")) || st.Removed != 1 {
		t.Errorf("link not removed: %+v", st)
	}
	if !reflect.DeepEqual(tree(t, victim), before) {
		t.Error("the link target changed")
	}
}

// The item is swapped for a link to a victim folder right after the identity
// check. The open must refuse it, and nothing in the victim may go.
func TestRemoveItemSwappedForLinkAfterCheck(t *testing.T) {
	root := realDir(t)
	victim := filepath.Join(root, "victim")
	put(t, filepath.Join(victim, "a", "precious.txt"), "precious")
	put(t, filepath.Join(victim, "top.txt"), "top")
	put(t, filepath.Join(root, "item", "x.txt"), "x")
	before := tree(t, victim)

	d := openRoot(t, root)
	want := idOf(t, d, "item")
	setHook(t, func(stage string, dir *Dir, name string) {
		if stage != "checked" {
			return
		}
		if err := os.Rename(filepath.Join(root, "item"), filepath.Join(root, "moved")); err != nil {
			t.Error(err)
		}
		if err := os.Symlink(victim, filepath.Join(root, "item")); err != nil {
			t.Error(err)
		}
	})
	st, err := d.RemoveItem(bg, "item", want, nil)
	if !errors.Is(err, ErrChanged) {
		t.Fatalf("err = %v, want ErrChanged", err)
	}
	if st.Removed != 0 {
		t.Errorf("stats = %+v, want nothing removed", st)
	}
	if !reflect.DeepEqual(tree(t, victim), before) {
		t.Error("the victim folder changed")
	}
	if !exists(filepath.Join(root, "moved", "x.txt")) {
		t.Error("the original folder was touched")
	}
}

// The item is swapped for another real folder after the check: the identity
// of the opened handle differs.
func TestRemoveItemSwappedForOtherFolderAfterCheck(t *testing.T) {
	root := realDir(t)
	put(t, filepath.Join(root, "item", "x.txt"), "x")
	put(t, filepath.Join(root, "other", "y.txt"), "y")
	d := openRoot(t, root)
	want := idOf(t, d, "item")
	setHook(t, func(stage string, dir *Dir, name string) {
		if stage != "checked" {
			return
		}
		os.Rename(filepath.Join(root, "item"), filepath.Join(root, "moved"))
		os.Rename(filepath.Join(root, "other"), filepath.Join(root, "item"))
	})
	_, err := d.RemoveItem(bg, "item", want, nil)
	if !errors.Is(err, ErrChanged) {
		t.Fatalf("err = %v, want ErrChanged", err)
	}
	if !exists(filepath.Join(root, "item", "y.txt")) || !exists(filepath.Join(root, "moved", "x.txt")) {
		t.Error("a folder was touched")
	}
}

func TestRemoveItemReplacedByDifferentFile(t *testing.T) {
	root := realDir(t)
	put(t, filepath.Join(root, "item"), "first")
	d := openRoot(t, root)
	want := idOf(t, d, "item")
	if err := os.Remove(filepath.Join(root, "item")); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(root, "item"), "second")
	_, err := d.RemoveItem(bg, "item", want, nil)
	if !errors.Is(err, ErrChanged) {
		t.Fatalf("err = %v, want ErrChanged", err)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "item")); string(b) != "second" {
		t.Error("the replacement was touched")
	}
}

func TestRemoveItemFolderReplacedByFile(t *testing.T) {
	root := realDir(t)
	put(t, filepath.Join(root, "item", "x"), "x")
	d := openRoot(t, root)
	want := idOf(t, d, "item")
	os.RemoveAll(filepath.Join(root, "item"))
	put(t, filepath.Join(root, "item"), "now a file")
	if _, err := d.RemoveItem(bg, "item", want, nil); !errors.Is(err, ErrChanged) {
		t.Fatalf("err = %v, want ErrChanged", err)
	}
	if !exists(filepath.Join(root, "item")) {
		t.Error("the replacement was removed")
	}
}

func TestRemoveItemGone(t *testing.T) {
	root := realDir(t)
	put(t, filepath.Join(root, "item", "x"), "x")
	d := openRoot(t, root)
	want := idOf(t, d, "item")
	os.RemoveAll(filepath.Join(root, "item"))
	if _, err := d.RemoveItem(bg, "item", want, nil); !errors.Is(err, ErrGone) {
		t.Fatalf("err = %v, want ErrGone", err)
	}
}

func TestRemoveItemSameInodeNewBirthIsChanged(t *testing.T) {
	root := realDir(t)
	put(t, filepath.Join(root, "item"), "x")
	d := openRoot(t, root)
	want := idOf(t, d, "item")
	want.Birth = want.Birth.Add(1e9)
	if _, err := d.RemoveItem(bg, "item", want, nil); !errors.Is(err, ErrChanged) {
		t.Fatalf("err = %v, want ErrChanged", err)
	}
	if !exists(filepath.Join(root, "item")) {
		t.Error("item removed")
	}
}

func TestRemoveItemRefusedEntryLeft(t *testing.T) {
	root := realDir(t)
	put(t, filepath.Join(root, "item", "ok.txt"), "ok")
	put(t, filepath.Join(root, "item", "sub", "ok2.txt"), "ok")
	put(t, filepath.Join(root, "item", "sub", "keepme", "inner.txt"), "inner")
	put(t, filepath.Join(root, "item", "keepme.txt"), "keep")
	refuse := func(name string) bool { return strings.HasPrefix(name, "keepme") }

	d := openRoot(t, root)
	st, err := d.RemoveItem(bg, "item", idOf(t, d, "item"), refuse)
	if !errors.Is(err, ErrIncomplete) {
		t.Fatalf("err = %v, want ErrIncomplete", err)
	}
	if st.Left == 0 || st.Removed == 0 {
		t.Errorf("stats = %+v", st)
	}
	for _, p := range []string{"item/keepme.txt", "item/sub/keepme/inner.txt"} {
		if !exists(filepath.Join(root, p)) {
			t.Errorf("%s was removed", p)
		}
	}
	for _, p := range []string{"item/ok.txt", "item/sub/ok2.txt"} {
		if exists(filepath.Join(root, p)) {
			t.Errorf("%s was not removed", p)
		}
	}
}

func TestRemoveItemRefusedTopName(t *testing.T) {
	root := realDir(t)
	put(t, filepath.Join(root, "Photos.photoslibrary", "x"), "x")
	d := openRoot(t, root)
	st, err := d.RemoveItem(bg, "Photos.photoslibrary", idOf(t, d, "Photos.photoslibrary"),
		func(n string) bool { return strings.HasSuffix(n, ".photoslibrary") })
	if !errors.Is(err, ErrIncomplete) || st.Removed != 0 {
		t.Fatalf("st = %+v, err = %v", st, err)
	}
	if !exists(filepath.Join(root, "Photos.photoslibrary", "x")) {
		t.Error("refused item was touched")
	}
}

func TestRemoveItemUnreadableSubfolder(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores modes")
	}
	root := realDir(t)
	put(t, filepath.Join(root, "item", "ok.txt"), "ok")
	put(t, filepath.Join(root, "item", "locked", "in.txt"), "in")
	put(t, filepath.Join(root, "item", "other", "o.txt"), "o")
	locked := filepath.Join(root, "item", "locked")
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(locked, 0o755) })

	d := openRoot(t, root)
	st, err := d.RemoveItem(bg, "item", idOf(t, d, "item"), nil)
	if !errors.Is(err, ErrIncomplete) {
		t.Fatalf("err = %v, want ErrIncomplete", err)
	}
	if st.Left < 2 { // the locked folder and the item
		t.Errorf("stats = %+v", st)
	}
	if exists(filepath.Join(root, "item", "ok.txt")) || exists(filepath.Join(root, "item", "other")) {
		t.Error("the readable part was not removed")
	}
	if !exists(locked) {
		t.Error("locked folder removed")
	}
}

// A folder in the middle of the walk is swapped for a link after it was
// described. The open refuses the link, and the victim stays whole.
func TestRemoveItemMiddleFolderSwappedForLink(t *testing.T) {
	root := realDir(t)
	victim := filepath.Join(root, "victim")
	put(t, filepath.Join(victim, "precious.txt"), "precious")
	put(t, filepath.Join(victim, "deep", "p2.txt"), "p2")
	put(t, filepath.Join(root, "item", "mid", "x.txt"), "x")
	put(t, filepath.Join(root, "item", "other.txt"), "o")
	before := tree(t, victim)

	d := openRoot(t, root)
	setHook(t, func(stage string, dir *Dir, name string) {
		if stage != "listed" || name != "mid" {
			return
		}
		p, err := dir.Path()
		if err != nil {
			t.Error(err)
			return
		}
		os.Rename(filepath.Join(p, "mid"), filepath.Join(root, "moved"))
		os.Symlink(victim, filepath.Join(p, "mid"))
	})
	_, err := d.RemoveItem(bg, "item", idOf(t, d, "item"), nil)
	if !errors.Is(err, ErrIncomplete) {
		t.Fatalf("err = %v, want ErrIncomplete", err)
	}
	if !reflect.DeepEqual(tree(t, victim), before) {
		t.Error("the victim folder changed")
	}
	if !exists(filepath.Join(root, "moved", "x.txt")) {
		t.Error("the original middle folder was touched")
	}
	if exists(filepath.Join(root, "item", "other.txt")) {
		t.Error("the rest was not removed")
	}
	// The planted link is left in place (it was not part of the scan).
	if !exists(filepath.Join(root, "item", "mid")) {
		t.Error("planted link removed although it could not be vouched for")
	}
}

// A middle folder swapped for a different real folder: the handle's identity
// differs from what the walk saw.
func TestRemoveItemMiddleFolderSwappedForOtherFolder(t *testing.T) {
	root := realDir(t)
	put(t, filepath.Join(root, "item", "mid", "x.txt"), "x")
	put(t, filepath.Join(root, "decoy", "keep.txt"), "keep")
	d := openRoot(t, root)
	setHook(t, func(stage string, dir *Dir, name string) {
		if stage != "listed" || name != "mid" {
			return
		}
		p, _ := dir.Path()
		os.Rename(filepath.Join(p, "mid"), filepath.Join(root, "moved"))
		os.Rename(filepath.Join(root, "decoy"), filepath.Join(p, "mid"))
	})
	_, err := d.RemoveItem(bg, "item", idOf(t, d, "item"), nil)
	if !errors.Is(err, ErrIncomplete) {
		t.Fatalf("err = %v, want ErrIncomplete", err)
	}
	if !exists(filepath.Join(root, "item", "mid", "keep.txt")) {
		t.Error("the swapped-in folder was emptied")
	}
}

func TestRemoveItemHardLinkOutsideSurvives(t *testing.T) {
	root := realDir(t)
	put(t, filepath.Join(root, "outside.txt"), strings.Repeat("h", 8192))
	put(t, filepath.Join(root, "item", "solo.txt"), strings.Repeat("s", 8192))
	if err := os.Link(filepath.Join(root, "outside.txt"), filepath.Join(root, "item", "linked.txt")); err != nil {
		t.Fatal(err)
	}
	d := openRoot(t, root)
	st, err := d.RemoveItem(bg, "item", idOf(t, d, "item"), nil)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(root, "outside.txt"))
	if string(b) != strings.Repeat("h", 8192) {
		t.Error("hard-linked content did not survive")
	}
	// Only the file with a single link counts as freed.
	if st.Freed < 8192 || st.Freed >= 2*8192 {
		t.Errorf("Freed = %d, want only the unshared file", st.Freed)
	}
}

func TestRemoveItemRejectsBadNames(t *testing.T) {
	root := realDir(t)
	d := openRoot(t, root)
	for _, n := range []string{"", ".", "..", "a/b", "a\x00"} {
		if _, err := d.RemoveItem(bg, n, Identity{}, nil); !errors.Is(err, ErrName) {
			t.Errorf("name %q: err = %v, want ErrName", n, err)
		}
	}
}

func TestRemoveItemDeviceIsPartOfIdentity(t *testing.T) {
	root := realDir(t)
	put(t, filepath.Join(root, "item", "x"), "x")
	d := openRoot(t, root)
	want := idOf(t, d, "item")
	want.Dev++ // the recorded device differs from the folder's
	_, err := d.RemoveItem(bg, "item", want, nil)
	if !errors.Is(err, ErrChanged) {
		t.Fatalf("err = %v, want ErrChanged (identity includes the device)", err)
	}
	if !exists(filepath.Join(root, "item", "x")) {
		t.Error("item touched")
	}
}

func TestRemoveItemDeepNesting(t *testing.T) {
	root := realDir(t)
	p := filepath.Join(root, "item")
	for i := 0; i < 40; i++ {
		p = filepath.Join(p, "d")
	}
	put(t, filepath.Join(p, "f"), "f")
	d := openRoot(t, root)
	if _, err := d.RemoveItem(bg, "item", idOf(t, d, "item"), nil); err != nil {
		t.Fatal(err)
	}
	if exists(filepath.Join(root, "item")) {
		t.Error("item still exists")
	}
}

func TestRemoveItemIgnoresCancelledContext(t *testing.T) {
	root := realDir(t)
	put(t, filepath.Join(root, "item", "x"), "x")
	ctx, cancel := context.WithCancel(bg)
	cancel()
	d := openRoot(t, root)
	if _, err := d.RemoveItem(ctx, "item", idOf(t, d, "item"), nil); err != nil {
		t.Fatalf("err = %v: an item that was begun must be finished", err)
	}
	if exists(filepath.Join(root, "item")) {
		t.Error("item still exists")
	}
}

func TestRemoveItemEntryOnAnotherDeviceIsLeft(t *testing.T) {
	root := realDir(t)
	put(t, filepath.Join(root, "item", "ok.txt"), "ok")
	put(t, filepath.Join(root, "item", "foreign", "inner.txt"), "inner")
	put(t, filepath.Join(root, "item", "foreignfile"), "f")
	d := openRoot(t, root)
	want := idOf(t, d, "item")
	prev := entryDevice
	entryDevice = func(st *unix.Stat_t) uint64 {
		d := prev(st)
		// The two entries named foreign* count as mounted elsewhere.
		if foreignIno[st.Ino] {
			return d + 1
		}
		return d
	}
	t.Cleanup(func() { entryDevice = prev })
	for _, n := range []string{"item/foreign", "item/foreignfile"} {
		var st unix.Stat_t
		if err := unix.Lstat(filepath.Join(root, n), &st); err != nil {
			t.Fatal(err)
		}
		foreignIno[st.Ino] = true
	}
	t.Cleanup(func() { foreignIno = map[uint64]bool{} })

	st, err := d.RemoveItem(bg, "item", want, nil)
	if !errors.Is(err, ErrIncomplete) {
		t.Fatalf("err = %v, want ErrIncomplete", err)
	}
	if st.Left < 3 { // the two entries and the item
		t.Errorf("stats = %+v", st)
	}
	if !exists(filepath.Join(root, "item", "foreign", "inner.txt")) || !exists(filepath.Join(root, "item", "foreignfile")) {
		t.Error("an entry on another device was touched")
	}
	if exists(filepath.Join(root, "item", "ok.txt")) {
		t.Error("the rest was not removed")
	}
}

var foreignIno = map[uint64]bool{}

// A folder that another process takes away during the walk counts as gone.
func TestRemoveItemSubfolderGoneDuringWalk(t *testing.T) {
	root := realDir(t)
	put(t, filepath.Join(root, "item", "mid", "x"), "x")
	d := openRoot(t, root)
	want := idOf(t, d, "item")
	setHook(t, func(stage string, _ *Dir, name string) {
		if stage == "listed" && name == "mid" {
			if err := os.RemoveAll(filepath.Join(root, "item", "mid")); err != nil {
				t.Error(err)
			}
		}
	})
	stats, err := d.RemoveItem(bg, "item", want, nil)
	if err != nil || stats.Left != 0 {
		t.Fatalf("stats = %+v, err = %v, want nothing left and no error", stats, err)
	}
	if exists(filepath.Join(root, "item")) {
		t.Error("the item stays")
	}
}

// The item itself may be moved away while its content is being removed.
func TestRemoveItemGoneBeforeItsOwnRemoval(t *testing.T) {
	root := realDir(t)
	put(t, filepath.Join(root, "item", "mid", "x"), "x")
	d := openRoot(t, root)
	want := idOf(t, d, "item")
	setHook(t, func(stage string, _ *Dir, name string) {
		if stage == "listed" && name == "mid" {
			if err := os.Rename(filepath.Join(root, "item"), filepath.Join(root, "moved")); err != nil {
				t.Error(err)
			}
		}
	})
	stats, err := d.RemoveItem(bg, "item", want, nil)
	if err != nil || stats.Left != 0 {
		t.Fatalf("stats = %+v, err = %v, want nothing left and no error", stats, err)
	}
}

// The system cannot hand out such a name from a real folder, so the step is
// asked directly.
func TestRemoveEntryBadNameIsCountedAndNamed(t *testing.T) {
	var stats RemoveStats
	w := &remover{stats: &stats}
	if w.removeEntry(-1, "a/b", 1) {
		t.Error("a bad name counts as gone")
	}
	if stats.Left != 1 || !errors.Is(w.incomplete("item"), ErrIncomplete) ||
		!strings.Contains(w.incomplete("item").Error(), "a/b") {
		t.Errorf("stats = %+v, err = %v", stats, w.incomplete("item"))
	}
}

func TestEntryTypeKeepsOnlyFolderFileAndLink(t *testing.T) {
	for mode, want := range map[uint32]uint32{
		unix.S_IFDIR | 0o700: unix.S_IFDIR,
		unix.S_IFREG | 0o600: unix.S_IFREG,
		unix.S_IFLNK:         unix.S_IFLNK,
		unix.S_IFIFO:         unix.S_IFMT,
		unix.S_IFSOCK:        unix.S_IFMT,
		unix.S_IFCHR:         unix.S_IFMT,
	} {
		if got := entryType(mode); got != want {
			t.Errorf("entryType(%o) = %o, want %o", mode, got, want)
		}
	}
}

// A tree deeper than the limit is neither removed whole nor measured whole.
func TestDepthLimitOfRemoveAndMeasure(t *testing.T) {
	root := realDir(t)
	if err := os.Mkdir(filepath.Join(root, "item"), 0o700); err != nil {
		t.Fatal(err)
	}
	fd, err := unix.Open(filepath.Join(root, "item"), unix.O_DIRECTORY|unix.O_RDONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < maxDepth+1; i++ {
		if err := unix.Mkdirat(fd, "d", 0o700); err != nil {
			t.Fatal(err)
		}
		next, err := unix.Openat(fd, "d", unix.O_DIRECTORY|unix.O_RDONLY, 0)
		unix.Close(fd)
		if err != nil {
			t.Fatal(err)
		}
		fd = next
	}
	unix.Close(fd)
	d := openRoot(t, root)
	u, err := d.Measure(bg, "item", nil)
	if err != nil || !u.Partial {
		t.Errorf("Measure: %+v, %v, want Partial", u, err)
	}
	if _, err := d.RemoveItem(bg, "item", idOf(t, d, "item"), nil); !errors.Is(err, ErrIncomplete) {
		t.Errorf("RemoveItem: %v, want ErrIncomplete", err)
	}
}
