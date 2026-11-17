//go:build preentest

package root

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

// These tests change names at the three moments that SetGiveHooksForTest
// marks, every time, so that what they prove does not depend on chance. They
// tell objects apart by inode.

// giveWorld is a source folder, a Trash and a victim file outside both.
type giveWorld struct {
	t                  *testing.T
	src, trash, victim string
	sfd, tfd           int
	victimSt           unix.Stat_t
	name               string
	uid, gid, otherGid uint32
}

func newGiveWorld(t *testing.T) *giveWorld {
	t.Helper()
	needGroup(t)
	base, _ := filepath.EvalSymlinks(t.TempDir())
	g := &giveWorld{t: t, src: filepath.Join(base, "src"), trash: filepath.Join(base, "trash"),
		victim: filepath.Join(base, "victim"), name: "com.gone.app.helper",
		uid: uint32(os.Getuid()), gid: uint32(os.Getgid()), otherGid: otherGroup}
	for _, d := range []string{g.src, g.trash} {
		if err := os.Mkdir(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(g.victim, []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	g.victimSt = statOf(t, g.victim)
	var err error
	if g.sfd, err = openFolder(g.src); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { unix.Close(g.sfd) })
	if g.tfd, err = openFolder(g.trash); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { unix.Close(g.tfd) })
	return g
}

func (g *giveWorld) item() string { return filepath.Join(g.src, g.name) }

// moveAndGive renames the item into the Trash and gives it to the test user
// and the other group.
func (g *giveWorld) moveAndGive() (string, handed) {
	g.t.Helper()
	final, h, pr := g.tryMoveAndGive()
	if pr != nil {
		g.t.Fatalf("%s: %s", pr.reason, pr.detail)
	}
	return final, h
}

func (g *giveWorld) tryMoveAndGive() (string, handed, *problem) {
	g.t.Helper()
	want := identityOf(&[]unix.Stat_t{statOf(g.t, g.item())}[0])
	return renameAndGive(g.sfd, g.name, want, g.tfd, nil, func(efd int) (int, error) {
		return giveHandle(efd, g.uid, g.otherGid)
	})
}

// given says whether the object with the inode, found below root by its
// inode whatever its name now is, was given.
func (g *giveWorld) given(root string, ino uint64) bool {
	g.t.Helper()
	var found *unix.Stat_t
	filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		st := statOf(g.t, p)
		if st.Ino == ino {
			found = &st
		}
		return nil
	})
	if found == nil {
		g.t.Fatalf("no object with inode %d below %s", ino, root)
	}
	return found.Gid == g.otherGid
}

func (g *giveWorld) victimUnchanged() {
	g.t.Helper()
	if got := statOf(g.t, g.victim); !sameOwnerAndMode(g.victimSt, got) {
		g.t.Fatalf("the victim changed: gid %d mode %o, was gid %d mode %o", got.Gid, got.Mode, g.victimSt.Gid, g.victimSt.Mode)
	}
}

// Mutations caught: a child is given by the description of its name instead
// of the description of its handle; a child is given by its name after it was
// opened (fchmodat, fchownat); a child is opened following a link. A child's
// name is swapped, after its name was described or after it was opened, with
// a hard link to the victim, a link to the victim, or a one-link file of the
// item. What is given must be the object that was opened, and the victim must
// never change.
func TestGiveFollowsTheHandleNotTheName(t *testing.T) {
	type want struct {
		left      int
		swapGiven bool // whether the object first named "swap" was given
	}
	cases := map[string]want{
		"after the stat/hard link":     {1, false},
		"after the stat/symbolic link": {1, false},
		"after the stat/one-link file": {0, true},
		"after the open/hard link":     {0, false},
		"after the open/symbolic link": {0, false},
		"after the open/one-link file": {0, false},
	}
	for name, w := range cases {
		moment, kind, _ := strings.Cut(name, "/")
		t.Run(name, func(t *testing.T) {
			g := newGiveWorld(t)
			item := g.item()
			os.Mkdir(item, 0o755)
			child, swap := filepath.Join(item, "child"), filepath.Join(item, "swap")
			os.WriteFile(child, []byte("x"), 0o644)
			switch kind {
			case "hard link":
				os.Link(g.victim, swap)
			case "symbolic link":
				os.Symlink(g.victim, swap)
			case "one-link file":
				os.WriteFile(swap, []byte("d"), 0o644)
			}
			childIno, swapIno := statOf(t, child).Ino, statOf(t, swap).Ino
			swaps := 0
			hook := func(n string) {
				if n != "child" {
					return
				}
				d := filepath.Join(g.trash, g.name)
				if err := unix.RenamexNp(filepath.Join(d, "child"), filepath.Join(d, "swap"), unix.RENAME_SWAP); err != nil {
					t.Errorf("swap: %v", err)
					return
				}
				swaps++
			}
			if moment == "after the stat" {
				t.Cleanup(SetGiveHooksForTest(hook, nil, nil))
			} else {
				t.Cleanup(SetGiveHooksForTest(nil, hook, nil))
			}
			final, h := g.moveAndGive()
			if swaps != 1 {
				t.Fatalf("the hook swapped %d times, want 1", swaps)
			}
			g.victimUnchanged()
			moved := filepath.Join(g.trash, final)
			if !g.given(moved, childIno) {
				t.Error("the child, which was opened, was not given")
			}
			if !g.given(g.trash, statOf(t, moved).Ino) {
				t.Error("the item itself was not given")
			}
			if kind != "hard link" && g.given(moved, swapIno) != w.swapGiven {
				t.Errorf("the object first named swap: given %v, want %v", !w.swapGiven, w.swapGiven)
			}
			if h.left != w.left || h.stopped {
				t.Errorf("left %d stopped %v, want left %d", h.left, h.stopped, w.left)
			}
		})
	}
}

// Mutation caught: after the rename into the Trash, the item is opened again by
// its name there and that object is given; or the check after the rename is
// dropped. The name is swapped right after the rename with a one-link file or
// folder of the test user's, a hard link to the victim, or a link to it. The
// name in the Trash then does not lead to the object held open, so nothing is
// given at all (S1 of the R3 review: a swap at the rename gives nothing), and
// the move fails as changed.
func TestGiveOfTheMovedItemFollowsItsHandle(t *testing.T) {
	for _, kind := range []string{"file", "folder"} {
		for _, decoy := range []string{"one-link decoy", "hard link", "symbolic link"} {
			t.Run(kind+"/"+decoy, func(t *testing.T) {
				g := newGiveWorld(t)
				item := g.item()
				d := filepath.Join(g.trash, "decoy")
				var decoyChild string
				if kind == "file" {
					os.WriteFile(item, []byte("x"), 0o755)
				} else {
					os.Mkdir(item, 0o755)
					os.WriteFile(filepath.Join(item, "c"), []byte("x"), 0o644)
				}
				switch {
				case decoy == "hard link":
					os.Link(g.victim, d)
				case decoy == "symbolic link":
					os.Symlink(g.victim, d)
				case kind == "file":
					os.WriteFile(d, []byte("d"), 0o644)
				default:
					os.Mkdir(d, 0o755)
					decoyChild = filepath.Join(d, "dc")
					os.WriteFile(decoyChild, []byte("d"), 0o644)
				}
				itemIno, decoyIno := statOf(t, item).Ino, statOf(t, d).Ino
				var childIno uint64
				if kind == "folder" {
					childIno = statOf(t, filepath.Join(item, "c")).Ino
				}
				var decoyChildIno uint64
				if decoyChild != "" {
					decoyChildIno = statOf(t, decoyChild).Ino
				}
				swaps := 0
				t.Cleanup(SetGiveHooksForTest(nil, nil, func(final string) {
					if err := unix.RenamexNp(filepath.Join(g.trash, final), d, unix.RENAME_SWAP); err != nil {
						t.Errorf("swap: %v", err)
						return
					}
					swaps++
				}))
				_, _, pr := g.tryMoveAndGive()
				if swaps != 1 {
					t.Fatalf("the hook swapped %d times, want 1", swaps)
				}
				if pr == nil || pr.reason != ReasonChanged {
					t.Fatalf("problem %+v, want changed", pr)
				}
				g.victimUnchanged()
				if g.given(filepath.Dir(g.trash), itemIno) {
					t.Error("the item was given although the name in the Trash did not lead to it")
				}
				if kind == "folder" && g.given(filepath.Dir(g.trash), childIno) {
					t.Error("the item's child was given")
				}
				if decoy != "symbolic link" && g.given(filepath.Dir(g.trash), decoyIno) {
					t.Error("the decoy now named as the item was given")
				}
				if decoy == "symbolic link" {
					// The swapped-in link was put back at the old name.
					if st := statOf(t, filepath.Join(g.src, g.name)); st.Gid == g.otherGid {
						t.Error("the link now named as the item was given")
					}
				}
				if decoyChildIno != 0 && g.given(filepath.Dir(g.trash), decoyChildIno) {
					t.Error("the decoy's child was given")
				}
			})
		}
	}
}

// Mutation caught: an entry of another user is given to the person (its owner
// is not compared with root and the person).
func TestGiveLeavesEntriesOfOtherUsers(t *testing.T) {
	g := newGiveWorld(t)
	item := g.item()
	os.Mkdir(item, 0o755)
	os.WriteFile(filepath.Join(item, "f"), []byte("x"), 0o644)
	before := []unix.Stat_t{statOf(t, item), statOf(t, filepath.Join(item, "f"))}
	efd, _, err := openEntry(g.sfd, g.name)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(efd)
	// Every entry here is the test user's, which is another user than the
	// one the item is given to.
	left, err := giveHandle(efd, g.uid+1, g.otherGid)
	if err != nil || left != 1 {
		t.Fatalf("left %d, %v; want 1 and no error", left, err)
	}
	for i, p := range []string{item, filepath.Join(item, "f")} {
		if !sameOwnerAndMode(before[i], statOf(t, p)) {
			t.Errorf("%s changed", p)
		}
	}
}

// Mutation caught: the walk has no bound on the number of entries, or reaching
// a bound fails the hand-over instead of stopping it, or the folders the walk
// is inside of are not given when it stops.
func TestGiveStopsAtItsBounds(t *testing.T) {
	countGiven := func(g *giveWorld, root string) int {
		n := 0
		filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
			if err == nil && p != root && statOf(g.t, p).Gid == g.otherGid {
				n++
			}
			return nil
		})
		return n
	}
	give := func(g *giveWorld) (int, error) {
		efd, _, err := openEntry(g.sfd, g.name)
		if err != nil {
			g.t.Fatal(err)
		}
		defer unix.Close(efd)
		return giveHandle(efd, g.uid, g.otherGid)
	}
	t.Run("entries in one folder", func(t *testing.T) {
		g := newGiveWorld(t)
		prev := maxGiveEntries
		maxGiveEntries = 3
		t.Cleanup(func() { maxGiveEntries = prev })
		os.Mkdir(g.item(), 0o755)
		for i := 0; i < 6; i++ {
			os.WriteFile(filepath.Join(g.item(), fmt.Sprintf("f%d", i)), []byte("x"), 0o644)
		}
		if _, err := give(g); !errors.Is(err, errGiveStopped) {
			t.Fatalf("err %v, want the walk to stop", err)
		}
		if n := countGiven(g, g.item()); n != 3 {
			t.Errorf("%d entries given, want 3", n)
		}
		if statOf(t, g.item()).Gid != g.otherGid {
			t.Error("the item was not given")
		}
	})
	t.Run("entries across folders", func(t *testing.T) {
		g := newGiveWorld(t)
		prev := maxGiveEntries
		maxGiveEntries = 3
		t.Cleanup(func() { maxGiveEntries = prev })
		for _, p := range []string{"a/f1", "a/f2", "b/g1", "b/g2"} {
			os.MkdirAll(filepath.Join(g.item(), filepath.Dir(p)), 0o755)
			os.WriteFile(filepath.Join(g.item(), p), []byte("x"), 0o644)
		}
		if _, err := give(g); !errors.Is(err, errGiveStopped) {
			t.Fatalf("err %v, want the walk to stop", err)
		}
		if n := countGiven(g, g.item()); n != 3 {
			t.Errorf("%d entries given, want 3", n)
		}
		if statOf(t, filepath.Join(g.item(), "b")).Gid == g.otherGid {
			t.Error("an entry beyond the bound was given")
		}
	})
	t.Run("depth", func(t *testing.T) {
		g := newGiveWorld(t)
		p := g.item()
		for i := 0; i <= maxGiveDepth+2; i++ {
			p = filepath.Join(p, "n")
		}
		os.MkdirAll(p, 0o755)
		os.WriteFile(filepath.Join(p, "deep"), []byte("x"), 0o644)
		left, err := give(g)
		if !errors.Is(err, errGiveStopped) || left != 1 {
			t.Fatalf("left %d, %v; want 1 and the walk to stop", left, err)
		}
		if statOf(t, g.item()).Gid != g.otherGid || statOf(t, filepath.Join(g.item(), "n")).Gid != g.otherGid {
			t.Error("the folders the walk was inside of were not given")
		}
		if statOf(t, filepath.Join(p, "deep")).Gid == g.otherGid {
			t.Error("an entry beyond the depth was given")
		}
	})
}

// Mutation caught: the result does not say exactly how many entries stayed
// with someone other than the person, that the walk stopped, or what that
// means for the person; or a stopped walk ends the removal as failed.
func TestLeftIsSaidExactly(t *testing.T) {
	needGroup(t)
	const admin = "You can still move the item out of the Trash, but emptying the Trash may need an administrator"
	realGive := func(efd int, uid, gid uint32) (int, error) { return giveHandle(efd, uid, otherGroup) }
	t.Run("one entry", func(t *testing.T) {
		w := newWorld(t)
		d := w.lib("Application Support", gone)
		w.write(filepath.Join(d, "f"), "x")
		if err := unix.Mkfifo(filepath.Join(d, "fifo"), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(SetGiveForTest(realGive))
		res := w.remove(gone, "/Library/Application Support/"+gone)
		if res.State != StateDone || res.Left != 1 || res.GiveStopped {
			t.Fatalf("%+v", res)
		}
		for _, s := range []string{"1 entry of the item stayed owned by someone other than you", admin} {
			if !strings.Contains(res.Detail, s) {
				t.Errorf("detail %q lacks %q", res.Detail, s)
			}
		}
	})
	t.Run("several entries", func(t *testing.T) {
		w := newWorld(t)
		w.write(w.lib("Application Support", gone, "f"), "x")
		t.Cleanup(SetGiveForTest(func(int, uint32, uint32) (int, error) { return 3, nil }))
		res := w.remove(gone, "/Library/Application Support/"+gone)
		if res.State != StateDone || res.Left != 3 || !strings.Contains(res.Detail, "3 entries of the item stayed owned by someone other than you") ||
			!strings.Contains(res.Detail, admin) {
			t.Fatalf("%+v", res)
		}
	})
	t.Run("nothing left", func(t *testing.T) {
		w := newWorld(t)
		w.write(w.lib("Application Support", gone, "f"), "x")
		t.Cleanup(SetGiveForTest(realGive))
		if res := w.remove(gone, "/Library/Application Support/"+gone); res.State != StateDone || res.Left != 0 || res.Detail != "" {
			t.Fatalf("%+v", res)
		}
	})
	t.Run("the walk stopped", func(t *testing.T) {
		w := newWorld(t)
		for i := 0; i < 3; i++ {
			w.write(w.lib("Application Support", gone, fmt.Sprintf("f%d", i)), "x")
		}
		prev := maxGiveEntries
		maxGiveEntries = 1
		t.Cleanup(func() { maxGiveEntries = prev })
		t.Cleanup(SetGiveForTest(realGive))
		res := w.remove(gone, "/Library/Application Support/"+gone)
		if res.State != StateDone || !res.GiveStopped || res.TrashedTo != trashed(gone) {
			t.Fatalf("%+v", res)
		}
		for _, s := range []string{"stopped after 1 entries", "everything it did not reach stayed owned by someone other than you", admin} {
			if !strings.Contains(res.Detail, s) {
				t.Errorf("detail %q lacks %q", res.Detail, s)
			}
		}
		if w.log.states() != "remove-system-file:asked,remove-system-file:done" {
			t.Errorf("lines %s", w.log.states())
		}
	})
}
