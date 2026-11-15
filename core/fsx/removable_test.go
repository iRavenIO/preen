package fsx

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

var me = uint32(os.Getuid())

func inoOf(t *testing.T, p string) uint64 {
	t.Helper()
	var st unix.Stat_t
	if err := unix.Lstat(p, &st); err != nil {
		t.Fatal(err)
	}
	return st.Ino
}

// ownedBy makes the entries with these inode numbers look owned by uid.
func ownedBy(t *testing.T, uid uint32, inos ...uint64) {
	t.Helper()
	prev := entryOwner
	set := map[uint64]bool{}
	for _, i := range inos {
		set[i] = true
	}
	entryOwner = func(st *unix.Stat_t) uint32 {
		if set[st.Ino] {
			return uid
		}
		return prev(st)
	}
	t.Cleanup(func() { entryOwner = prev })
}

// flagged makes the entries with these inode numbers carry flags.
func flagged(t *testing.T, flags uint32, inos ...uint64) {
	t.Helper()
	prev := entryFlags
	set := map[uint64]bool{}
	for _, i := range inos {
		set[i] = true
	}
	entryFlags = func(st *unix.Stat_t) uint32 {
		if set[st.Ino] {
			return prev(st) | flags
		}
		return prev(st)
	}
	t.Cleanup(func() { entryFlags = prev })
}

// check runs CheckRemovable on item in root and requires that it changed
// nothing below root.
func check(t *testing.T, root, item string, refuse func(string) bool) (int64, error) {
	t.Helper()
	before := tree(t, root)
	d := openRoot(t, root)
	n, err := d.CheckRemovable(bg, item, idOf(t, d, item), me, refuse)
	if !reflect.DeepEqual(tree(t, root), before) {
		t.Error("the walk changed the tree")
	}
	return n, err
}

func wantNo(t *testing.T, err error, words string) {
	t.Helper()
	if !errors.Is(err, ErrNotRemovable) {
		t.Fatalf("err = %v, want ErrNotRemovable", err)
	}
	if !strings.Contains(err.Error(), words) {
		t.Errorf("err = %q, want it to say %q", err, words)
	}
}

func TestCheckRemovablePlainTreePasses(t *testing.T) {
	root := realDir(t)
	put(t, filepath.Join(root, "item", "a", "b", "c.txt"), "hello")
	put(t, filepath.Join(root, "item", "top.txt"), "y")
	if err := os.MkdirAll(filepath.Join(root, "item", "empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(root, "sibling", "keep.txt"), "keep")
	n, err := check(t, root, "item", nil)
	if err != nil {
		t.Fatal(err)
	}
	// item, a, b, c.txt, top.txt, empty
	if n != 6 {
		t.Errorf("entries = %d, want 6", n)
	}
}

func TestCheckRemovableFileAndLinkItems(t *testing.T) {
	root := realDir(t)
	put(t, filepath.Join(root, "file"), "x")
	put(t, filepath.Join(root, "victim", "f"), "v")
	if err := os.Symlink(filepath.Join(root, "victim"), filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	// The target is owned by someone else; a link is looked at, not followed.
	ownedBy(t, me+1, inoOf(t, filepath.Join(root, "victim")))
	for _, item := range []string{"file", "link"} {
		n, err := check(t, root, item, nil)
		if err != nil || n != 1 {
			t.Errorf("%s: n = %d, err = %v", item, n, err)
		}
	}
}

func TestCheckRemovableLinkInsideIsNotFollowed(t *testing.T) {
	root := realDir(t)
	put(t, filepath.Join(root, "outside", "deep", "f"), "f")
	put(t, filepath.Join(root, "item", "x"), "x")
	if err := os.Symlink(filepath.Join(root, "outside"), filepath.Join(root, "item", "ln")); err != nil {
		t.Fatal(err)
	}
	// Everything outside is owned by someone else, immutable and sticky; none
	// of it may count, because the link is not followed.
	out := inoOf(t, filepath.Join(root, "outside"))
	deep := inoOf(t, filepath.Join(root, "outside", "deep"))
	f := inoOf(t, filepath.Join(root, "outside", "deep", "f"))
	ownedBy(t, me+1, out, deep, f)
	flagged(t, unix.UF_IMMUTABLE, out, deep, f)
	n, err := check(t, root, "item", nil)
	if err != nil {
		t.Fatal(err)
	}
	if n != 3 { // item, x, ln
		t.Errorf("entries = %d, want 3", n)
	}
}

// The link itself may carry a flag that stops its removal.
func TestCheckRemovableFlaggedLinkInside(t *testing.T) {
	root := realDir(t)
	put(t, filepath.Join(root, "item", "x"), "x")
	if err := os.Symlink("x", filepath.Join(root, "item", "ln")); err != nil {
		t.Fatal(err)
	}
	flagged(t, unix.UF_IMMUTABLE, inoOf(t, filepath.Join(root, "item", "ln")))
	_, err := check(t, root, "item", nil)
	wantNo(t, err, "ln")
}

func TestCheckRemovableBlockingFlags(t *testing.T) {
	for name, flag := range map[string]uint32{
		"user immutable":   unix.UF_IMMUTABLE,
		"user append":      unix.UF_APPEND,
		"system immutable": unix.SF_IMMUTABLE,
		"system append":    unix.SF_APPEND,
		"restricted":       unix.SF_RESTRICTED,
		"system no unlink": 0x100000, // SF_NOUNLINK
	} {
		t.Run(name, func(t *testing.T) {
			root := realDir(t)
			put(t, filepath.Join(root, "item", "a", "f"), "f")
			put(t, filepath.Join(root, "item", "ok"), "ok")
			flagged(t, flag, inoOf(t, filepath.Join(root, "item", "a", "f")))
			_, err := check(t, root, "item", nil)
			wantNo(t, err, "item/a/f carries a flag")
		})
	}
}

// A flag that does not stop a removal is no reason to refuse.
func TestCheckRemovableOtherFlagsPass(t *testing.T) {
	root := realDir(t)
	put(t, filepath.Join(root, "item", "f"), "f")
	flagged(t, unix.UF_NODUMP|unix.UF_HIDDEN, inoOf(t, filepath.Join(root, "item", "f")))
	if _, err := check(t, root, "item", nil); err != nil {
		t.Fatal(err)
	}
}

func TestCheckRemovableItemItselfFlagged(t *testing.T) {
	root := realDir(t)
	put(t, filepath.Join(root, "item", "f"), "f")
	flagged(t, unix.UF_IMMUTABLE, inoOf(t, filepath.Join(root, "item")))
	_, err := check(t, root, "item", nil)
	wantNo(t, err, "item carries a flag")
}

// A real user immutable flag, set by the person on a file in a temporary
// folder, which is the flag the walk must see on a real Mac.
func TestCheckRemovableRealImmutableFlag(t *testing.T) {
	root := realDir(t)
	f := filepath.Join(root, "item", "locked")
	put(t, f, "x")
	if err := unix.Chflags(f, unix.UF_IMMUTABLE); err != nil {
		t.Skipf("cannot set a flag here: %v", err)
	}
	t.Cleanup(func() { unix.Chflags(f, 0) })
	_, err := check(t, root, "item", nil)
	wantNo(t, err, "locked carries a flag")
	// The flag is gone, so is the objection.
	if err := unix.Chflags(f, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := check(t, root, "item", nil); err != nil {
		t.Fatal(err)
	}
}

func TestCheckRemovableFolderOwnedByAnotherUser(t *testing.T) {
	root := realDir(t)
	put(t, filepath.Join(root, "item", "sub", "f"), "f")
	ownedBy(t, me+1, inoOf(t, filepath.Join(root, "item", "sub")))
	_, err := check(t, root, "item", nil)
	wantNo(t, err, "sub is a folder the person does not own")

	// The item folder itself too.
	root = realDir(t)
	put(t, filepath.Join(root, "item", "f"), "f")
	ownedBy(t, 0, inoOf(t, filepath.Join(root, "item")))
	_, err = check(t, root, "item", nil)
	wantNo(t, err, "item is a folder the person does not own")
}

// A file of another user in a folder of the person, which is not sticky, can
// be unlinked by the folder's owner.
func TestCheckRemovableFileOfAnotherUserInPlainFolderPasses(t *testing.T) {
	root := realDir(t)
	put(t, filepath.Join(root, "item", "f"), "f")
	ownedBy(t, 0, inoOf(t, filepath.Join(root, "item", "f")))
	if _, err := check(t, root, "item", nil); err != nil {
		t.Fatal(err)
	}
}

func TestCheckRemovableFolderWithoutWriteOrSearchBit(t *testing.T) {
	for name, mode := range map[string]os.FileMode{"no write": 0o500, "no search": 0o600} {
		t.Run(name, func(t *testing.T) {
			root := realDir(t)
			sub := filepath.Join(root, "item", "sub")
			put(t, filepath.Join(sub, "f"), "f")
			if err := os.Chmod(sub, mode); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { os.Chmod(sub, 0o755) })
			d := openRoot(t, root)
			_, err := d.CheckRemovable(bg, "item", idOf(t, d, "item"), me, nil)
			wantNo(t, err, "sub is a folder the owner cannot write to and search")
		})
	}
}

func TestCheckRemovableItemFolderWithoutWriteBit(t *testing.T) {
	root := realDir(t)
	item := filepath.Join(root, "item")
	put(t, filepath.Join(item, "f"), "f")
	if err := os.Chmod(item, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(item, 0o755) })
	d := openRoot(t, root)
	_, err := d.CheckRemovable(bg, "item", idOf(t, d, "item"), me, nil)
	wantNo(t, err, "item is a folder the owner cannot write to and search")
}

func TestCheckRemovableStickyFolder(t *testing.T) {
	root := realDir(t)
	sub := filepath.Join(root, "item", "sticky")
	put(t, filepath.Join(sub, "mine"), "m")
	put(t, filepath.Join(sub, "theirs"), "t")
	if err := os.Chmod(sub, 0o755|os.ModeSticky); err != nil {
		t.Fatal(err)
	}
	// Every entry is the person's: passes.
	if _, err := check(t, root, "item", nil); err != nil {
		t.Fatalf("own files in a sticky folder: %v", err)
	}
	// One entry belongs to someone else: refused.
	ownedBy(t, 0, inoOf(t, filepath.Join(sub, "theirs")))
	_, err := check(t, root, "item", nil)
	wantNo(t, err, "theirs is owned by someone else in a sticky folder")

	// The same file in a folder that is not sticky passes.
	if err := os.Chmod(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := check(t, root, "item", nil); err != nil {
		t.Fatalf("the same file without the sticky bit: %v", err)
	}
}

func TestCheckRemovableEntryOnAnotherDevice(t *testing.T) {
	root := realDir(t)
	put(t, filepath.Join(root, "item", "ok"), "ok")
	put(t, filepath.Join(root, "item", "mount", "inner"), "i")
	mount := inoOf(t, filepath.Join(root, "item", "mount"))
	prev := entryDevice
	entryDevice = func(st *unix.Stat_t) uint64 {
		if st.Ino == mount {
			return prev(st) + 1
		}
		return prev(st)
	}
	t.Cleanup(func() { entryDevice = prev })
	_, err := check(t, root, "item", nil)
	wantNo(t, err, "mount is on another device")
}

func TestCheckRemovableEntryCap(t *testing.T) {
	root := realDir(t)
	for _, n := range []string{"a", "b", "c"} {
		put(t, filepath.Join(root, "item", n), n)
	}
	prev := maxRemovableEntries
	t.Cleanup(func() { maxRemovableEntries = prev })

	maxRemovableEntries = 4 // item and three files: exactly at the cap
	if n, err := check(t, root, "item", nil); err != nil || n != 4 {
		t.Fatalf("at the cap: n = %d, err = %v", n, err)
	}
	maxRemovableEntries = 3
	_, err := check(t, root, "item", nil)
	wantNo(t, err, "too many entries")
	if prev != 1_000_000 {
		t.Errorf("the cap is %d, want 1,000,000", prev)
	}
}

func TestCheckRemovableDepthLimit(t *testing.T) {
	root := realDir(t)
	put(t, filepath.Join(root, "item", "a", "b", "c", "f"), "f")
	prev := maxRemovableDepth
	t.Cleanup(func() { maxRemovableDepth = prev })

	maxRemovableDepth = 4 // item, a, b, c
	if _, err := check(t, root, "item", nil); err != nil {
		t.Fatalf("at the limit: %v", err)
	}
	maxRemovableDepth = 3
	_, err := check(t, root, "item", nil)
	wantNo(t, err, "nested too deep")
	if prev != maxDepth {
		t.Errorf("the limit is %d, want %d", prev, maxDepth)
	}
}

func TestCheckRemovableRefusedNames(t *testing.T) {
	root := realDir(t)
	put(t, filepath.Join(root, "item", "a", "keepme"), "k")
	put(t, filepath.Join(root, "item", "b"), "b")
	refuse := func(n string) bool { return n == "keepme" }
	_, err := check(t, root, "item", refuse)
	wantNo(t, err, "keepme is refused")
	_, err = check(t, root, "item", func(n string) bool { return n == "item" })
	wantNo(t, err, "item is refused")
}

func TestCheckRemovableIdentity(t *testing.T) {
	root := realDir(t)
	put(t, filepath.Join(root, "item", "f"), "f")
	d := openRoot(t, root)
	want := idOf(t, d, "item")

	if _, err := d.CheckRemovable(bg, "nothere", want, me, nil); !errors.Is(err, ErrGone) {
		t.Errorf("missing: %v", err)
	}
	other := want
	other.Ino++
	if _, err := d.CheckRemovable(bg, "item", other, me, nil); !errors.Is(err, ErrChanged) {
		t.Errorf("another inode: %v", err)
	}
	other = want
	other.Dev++
	if _, err := d.CheckRemovable(bg, "item", other, me, nil); !errors.Is(err, ErrChanged) {
		t.Errorf("another recorded device: %v", err)
	}
	for _, bad := range []string{"", "..", "a/b"} {
		if _, err := d.CheckRemovable(bg, bad, want, me, nil); !errors.Is(err, ErrName) {
			t.Errorf("name %q: %v", bad, err)
		}
	}
}

func TestCheckRemovableCancelledContext(t *testing.T) {
	root := realDir(t)
	put(t, filepath.Join(root, "item", "a", "f"), "f")
	ctx, cancel := context.WithCancel(bg)
	cancel()
	d := openRoot(t, root)
	_, err := d.CheckRemovable(ctx, "item", idOf(t, d, "item"), me, nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
}

// A subfolder swapped for a link after the listing is not followed, and the
// folder is not removable.
func TestCheckRemovableSubfolderSwappedForLink(t *testing.T) {
	root := realDir(t)
	victim := filepath.Join(root, "victim")
	put(t, filepath.Join(victim, "precious"), "p")
	put(t, filepath.Join(root, "item", "mid", "x"), "x")
	d := openRoot(t, root)
	want := idOf(t, d, "item")
	beforeVictim := tree(t, victim)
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
	_, err := d.CheckRemovable(bg, "item", want, me, nil)
	wantNo(t, err, "mid cannot be opened")
	if !reflect.DeepEqual(tree(t, victim), beforeVictim) {
		t.Error("the victim changed")
	}
}

// A subfolder swapped for another folder is caught by its handle.
func TestCheckRemovableSubfolderSwappedForOtherFolder(t *testing.T) {
	root := realDir(t)
	put(t, filepath.Join(root, "item", "mid", "x"), "x")
	put(t, filepath.Join(root, "other", "y"), "y")
	d := openRoot(t, root)
	want := idOf(t, d, "item")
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
		os.Rename(filepath.Join(root, "other"), filepath.Join(p, "mid"))
	})
	_, err := d.CheckRemovable(bg, "item", want, me, nil)
	wantNo(t, err, "mid changed during the walk")
}

func TestCheckRemovableUnreadableSubfolder(t *testing.T) {
	root := realDir(t)
	sub := filepath.Join(root, "item", "sub")
	put(t, filepath.Join(sub, "f"), "f")
	if err := os.Chmod(sub, 0o300); err != nil { // write and search, no read
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(sub, 0o755) })
	d := openRoot(t, root)
	_, err := d.CheckRemovable(bg, "item", idOf(t, d, "item"), me, nil)
	wantNo(t, err, "sub")
}

func TestCheckRemovableMessagesNameThePathInsideTheItem(t *testing.T) {
	root := realDir(t)
	put(t, filepath.Join(root, "item", "a", "b", "f"), "f")
	flagged(t, unix.UF_IMMUTABLE, inoOf(t, filepath.Join(root, "item", "a", "b", "f")))
	_, err := check(t, root, "item", nil)
	wantNo(t, err, "item/a/b/f carries")
	_, err = check(t, root, "item", func(n string) bool { return n == "b" })
	wantNo(t, err, "item/a/b is refused")
}

// The folder that holds the item is looked at too.
func TestCheckRemovableParentFolder(t *testing.T) {
	const who = "the folder that holds it"
	setup := func(t *testing.T) (string, *Dir) {
		root := realDir(t)
		put(t, filepath.Join(root, "item", "f"), "f")
		return root, openRoot(t, root)
	}
	run := func(d *Dir) error {
		_, err := d.CheckRemovable(bg, "item", idOf(t, d, "item"), me, nil)
		return err
	}
	t.Run("plain parent passes", func(t *testing.T) {
		_, d := setup(t)
		if err := run(d); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("no write access", func(t *testing.T) {
		root, d := setup(t)
		if err := os.Chmod(root, 0o555); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.Chmod(root, 0o755) })
		if os.Getuid() == 0 {
			t.Skip("root can write anywhere")
		}
		wantNo(t, run(d), who+" cannot be written to and searched")
	})
	t.Run("access seam", func(t *testing.T) {
		_, d := setup(t)
		prev := parentAccess
		parentAccess = func(int) error { return unix.EACCES }
		t.Cleanup(func() { parentAccess = prev })
		wantNo(t, run(d), who)
	})
	t.Run("parent flag", func(t *testing.T) {
		root, d := setup(t)
		flagged(t, unix.UF_APPEND, inoOf(t, root))
		wantNo(t, run(d), who+" carries a flag")
	})
	t.Run("sticky parent, item of someone else", func(t *testing.T) {
		root, d := setup(t)
		if err := os.Chmod(root, 0o755|os.ModeSticky); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.Chmod(root, 0o755) })
		if err := run(d); err != nil {
			t.Fatalf("sticky parent, own item: %v", err)
		}
		ownedBy(t, 0, inoOf(t, filepath.Join(root, "item")))
		wantNo(t, run(d), who+" is sticky")
	})
	t.Run("acl on the parent", func(t *testing.T) {
		root, d := setup(t)
		withACL(t, inoOf(t, root))
		wantNo(t, run(d), who+" carries an access control list")
	})
	t.Run("acl unknown on the parent", func(t *testing.T) {
		_, d := setup(t)
		aclFails(t)
		wantNo(t, run(d), who+" cannot be asked")
	})
}

// withACL makes the entries with these inode numbers report an ACL, and the
// others none, by name below the handle.
func withACL(t *testing.T, inos ...uint64) {
	t.Helper()
	set := map[uint64]bool{}
	for _, i := range inos {
		set[i] = true
	}
	prev := entryACL
	entryACL = func(fd int, name string) (bool, error) {
		var st unix.Stat_t
		if err := unix.Fstatat(fd, name, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
			return false, err
		}
		return set[st.Ino], nil
	}
	t.Cleanup(func() { entryACL = prev })
}

func aclFails(t *testing.T) {
	t.Helper()
	prev := entryACL
	entryACL = func(int, string) (bool, error) { return false, unix.EIO }
	t.Cleanup(func() { entryACL = prev })
}

func TestCheckRemovableACLSeam(t *testing.T) {
	root := realDir(t)
	put(t, filepath.Join(root, "item", "a", "f"), "f")
	withACL(t, inoOf(t, filepath.Join(root, "item", "a", "f")))
	_, err := check(t, root, "item", nil)
	wantNo(t, err, "item/a/f carries an access control list")
}

func TestCheckRemovableACLUnknownIsNotRemovable(t *testing.T) {
	root := realDir(t)
	put(t, filepath.Join(root, "item", "f"), "f")
	aclFails(t)
	_, err := check(t, root, "item", nil)
	wantNo(t, err, "cannot be asked about its access control list")
}

// The real read: an ACL made with chmod +a in a temporary folder is found
// on a file, a folder and a link, and an entry without one is not.
func TestCheckRemovableRealACL(t *testing.T) {
	root := realDir(t)
	put(t, filepath.Join(root, "item", "plain"), "p")
	put(t, filepath.Join(root, "item", "sub", "f"), "f")
	put(t, filepath.Join(root, "item", "acl"), "a")
	d := openRoot(t, root)
	item, err := d.OpenDir("item")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { item.Close() })
	// A deny-delete ACL would stop the folder's own clean-up, so strip them.
	t.Cleanup(func() { exec.Command("chmod", "-R", "-N", root).Run() })
	has, err := hasACL(item.fd, "plain")
	if err != nil || has {
		t.Fatalf("plain file: %v, %v", has, err)
	}
	for _, target := range []string{"acl", "sub"} {
		out, err := exec.Command("chmod", "+a", "everyone deny delete", filepath.Join(root, "item", target)).CombinedOutput()
		if err != nil {
			t.Skipf("cannot set an ACL here: %v %s", err, out)
		}
		if has, err := hasACL(item.fd, target); err != nil || !has {
			t.Fatalf("%s: has = %v, err = %v", target, has, err)
		}
	}
	if has, err := hasACL(item.fd, "plain"); err != nil || has {
		t.Fatalf("plain file after: %v, %v", has, err)
	}
	if has, err := hasACL(item.fd, "."); err != nil || has {
		t.Fatalf("the folder itself: %v, %v", has, err)
	}
	// A link to a file with an ACL has none of its own: it is not followed.
	if err := os.Symlink("acl", filepath.Join(root, "item", "ln")); err != nil {
		t.Fatal(err)
	}
	if has, err := hasACL(item.fd, "ln"); err != nil || has {
		t.Fatalf("link: %v, %v", has, err)
	}
	// And the walk refuses the item, naming the entry.
	_, err = d.CheckRemovable(bg, "item", idOf(t, d, "item"), me, nil)
	wantNo(t, err, "carries an access control list")
	// The folder with an ACL as the item's parent.
	out, err := exec.Command("chmod", "+a", "everyone deny delete", root).CombinedOutput()
	if err != nil {
		t.Skipf("%v %s", err, out)
	}
	t.Cleanup(func() { exec.Command("chmod", "-N", root).Run() })
	if has, err := hasACL(d.fd, "."); err != nil || !has {
		t.Fatalf("parent: %v, %v", has, err)
	}
}

func TestCheckRemovableCancelledInsideTheEntryLoop(t *testing.T) {
	root := realDir(t)
	for i := 0; i < 600; i++ {
		put(t, filepath.Join(root, "item", "f"+string(rune('a'+i%26))+string(rune('a'+i/26%26))+string(rune('a'+i/676))), "x")
	}
	ctx, cancel := context.WithCancel(bg)
	defer cancel()
	calls := 0
	refuse := func(string) bool {
		if calls++; calls == 10 {
			cancel() // while the walk is inside the one folder
		}
		return false
	}
	d := openRoot(t, root)
	_, err := d.CheckRemovable(ctx, "item", idOf(t, d, "item"), me, refuse)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if calls >= 600 {
		t.Errorf("the walk went on to the end (%d entries)", calls)
	}
}
