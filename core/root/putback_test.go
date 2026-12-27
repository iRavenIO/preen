//go:build preentest

package root

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// The Trash is the person's folder, so root never renames anything out of it,
// whatever the name in it leads to.

func TestNothingLeavesTheTrashAfterASwap(t *testing.T) {
	mw := newMWorld(t)
	p := mw.plugin(onePlugin, "o.e.a")
	aside := filepath.Join(mw.home, "aside")
	t.Cleanup(SetGiveHooksForTest(nil, nil, func(name string) {
		os.Rename(mw.trashPath(name), aside)
		mw.write(filepath.Join(mw.trashPath(name), "planted"), "planted")
	}))
	prev := renameat
	calls := 0
	renameat = func(a int, n string, b int, to string, f uint32) error {
		calls++
		return prev(a, n, b, to, f)
	}
	t.Cleanup(func() { renameat = prev })
	res, err := mw.m.Move(context.Background(), mw.pluginReq(p))
	wantMoveError(t, err, StateFailed, ReasonChanged)
	if calls != 1 {
		t.Errorf("%d renames, want only the move into the Trash", calls)
	}
	if _, err := os.Lstat(p); !os.IsNotExist(err) {
		t.Errorf("the plug-in folder holds something again: %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(mw.trashPath(filepath.Base(p)), "planted")); string(b) != "planted" {
		t.Error("the planted folder is not in the Trash")
	}
	if mw.chownCount() != 0 || res.Restorable || res.TrashedTo == "" {
		t.Errorf("owners changed %d, result %+v", mw.chownCount(), res)
	}
}
