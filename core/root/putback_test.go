//go:build preentest

package root

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

// B4 of the review of C4: a name swapped between the check and the rename is
// put back with an exclusive rename; when that fails the result says where the
// object is; nothing is ever overwritten or deleted.

func TestThePutBackFailsAndTheResultSaysWhereTheObjectIs(t *testing.T) {
	mw := newMWorld(t)
	dir := filepath.Join(mw.caches, "com.example.cache")
	mw.write(filepath.Join(dir, "f"), "real")
	onRename(t, func() {
		os.Rename(dir, dir+".aside")
		mw.write(filepath.Join(dir, "f"), "decoy")
	})
	prev := renameat
	calls := 0
	renameat = func(a int, n string, b int, to string, f uint32) error {
		calls++
		if calls == 2 {
			return unix.EPERM
		}
		return prev(a, n, b, to, f)
	}
	t.Cleanup(func() { renameat = prev })
	res, err := mw.move(dir)
	me := wantMoveError(t, err, StateFailed, ReasonChanged)
	for _, want := range []string{"It is in your Trash as com.example.cache", "could not be put back", "Preen did not mean to move it"} {
		if !strings.Contains(me.Detail, want) {
			t.Errorf("the message does not say %q: %s", want, me.Detail)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(mw.trashPath("com.example.cache"), "f")); string(b) != "decoy" {
		t.Error("the swapped-in object is not in the Trash")
	}
	if mw.chownCount() != 0 || res.Restorable {
		t.Errorf("owners changed %d, result %+v", mw.chownCount(), res)
	}
	mw.wantLines("move:asked:", "move:moved:changed", "move:failed:changed")
}

func TestThePutBackNeverOverwritesANewName(t *testing.T) {
	mw := newMWorld(t)
	dir := filepath.Join(mw.caches, "com.example.cache")
	mw.write(filepath.Join(dir, "f"), "real")
	onRename(t, func() {
		os.Rename(dir, dir+".aside")
		mw.write(filepath.Join(dir, "f"), "decoy")
	})
	t.Cleanup(SetGiveHooksForTest(nil, nil, func(string) {
		// Something else takes the old name right after the rename.
		mw.write(filepath.Join(dir, "other"), "someone else's")
	}))
	_, err := mw.move(dir)
	me := wantMoveError(t, err, StateFailed, ReasonChanged)
	if !strings.Contains(me.Detail, "could not be put back") {
		t.Errorf("detail %q", me.Detail)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "other")); string(b) != "someone else's" {
		t.Error("the new name was overwritten")
	}
	if b, _ := os.ReadFile(filepath.Join(mw.trashPath("com.example.cache"), "f")); string(b) != "decoy" {
		t.Error("the object left the Trash")
	}
}
