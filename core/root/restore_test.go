//go:build preentest

package root

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/paths"
	"github.com/iRavenIO/preen/core/records"
	"golang.org/x/sys/unix"
)

// movedFolder makes a folder with a few entries in /Library/Caches and moves it.
func (mw *mworld) movedFolder() (place string, res MoveResult) {
	mw.t.Helper()
	dir := filepath.Join(mw.caches, "com.example.cache")
	mw.write(filepath.Join(dir, "a"), "aaa")
	mw.write(filepath.Join(dir, "sub", "b"), "bbb")
	mw.write(filepath.Join(dir, "sub", "c"), "ccc")
	os.Symlink("a", filepath.Join(dir, "link"))
	res, err := mw.move(dir)
	if err != nil {
		mw.t.Fatal(err)
	}
	return dir, res
}

func (mw *mworld) restore(id string) (Result, error) {
	return mw.m.Restore(context.Background(), id, Options{})
}

// settle lets the clock move past the change time the hand-over left, so that a
// change by the person shows in the change time.
func settle() { time.Sleep(20 * time.Millisecond) }

// Restore makes the item anew. Every entry in the
// old place is a new object (no inode of the Trash goes back), with the recorded
// content, owner and mode; the item in the Trash stays there, the person's; the
// staging folder is left empty of the attempt.
func TestRestorePutsTheItemBack(t *testing.T) {
	mw := newMWorld(t)
	dir, res := mw.movedFolder()
	inTrash := mw.trashPath("com.example.cache")
	trashInos := map[uint64]bool{}
	filepath.WalkDir(inTrash, func(p string, d os.DirEntry, err error) error {
		if err == nil {
			trashInos[statOf(t, p).Ino] = true
		}
		return nil
	})
	given := mw.chownCount()
	got, err := mw.restore(res.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != StateDone || got.Path != "/Library/Caches/com.example.cache" || !strings.Contains(got.Detail, "is yours to remove") {
		t.Errorf("result %+v", got)
	}
	if !exists(dir) || !exists(inTrash) {
		t.Errorf("place %v, trash %v", exists(dir), mw.trashNames())
	}
	n := 0
	filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err == nil {
			n++
			if trashInos[statOf(t, p).Ino] {
				t.Errorf("%s is an object of the Trash", p)
			}
		}
		return nil
	})
	if n != 6 {
		t.Errorf("%d entries in the old place, want 6", n)
	}
	for p, want := range map[string]string{"a": "aaa", "sub/b": "bbb", "sub/c": "ccc"} {
		if b, _ := os.ReadFile(filepath.Join(dir, p)); string(b) != want {
			t.Errorf("%s holds %q", p, b)
		}
	}
	if l, _ := os.Readlink(filepath.Join(dir, "link")); l != "a" {
		t.Errorf("the link points to %q", l)
	}
	// The recorded owner (root, in the eyes of the test) was given to every new
	// file and folder (the folder, a, sub, b, c) and to the new link.
	var back int
	mw.cmu.Lock()
	for _, c := range mw.chowns[given:] {
		if c.uid == 0 {
			back++
		}
	}
	links := len(mw.links)
	mw.cmu.Unlock()
	if back != 5 || links != 1 {
		t.Errorf("owners given: %d files and folders, %d links; want 5 and 1 (calls %v)", back, links, mw.chowns[given:])
	}
	if es := mw.staged(); len(es) != 0 {
		t.Errorf("the staging folder holds %v", es)
	}
	mw.wantLines("move:asked:", "move:moved:", "move:done:", "restore:asked:", "restore:moved:", "restore:done:")
	var of []string
	mw.store.ReadEntries(func(e records.Entry) error {
		if e.Root != nil && e.Root.Action == ActionRestore {
			of = append(of, e.Root.Of)
		}
		return nil
	})
	if len(of) != 3 || of[0] != res.ID || of[1] != res.ID || of[2] != res.ID {
		t.Errorf("the restore lines do not name the move: %v", of)
	}
}

// The recorded mode and modification time are given to the new objects. (A
// setuid file of root is not moved at all: TestMoveRefusesASetuidFileOfRoot.)
func TestRestoreGivesBackTheRecordedModeAndTime(t *testing.T) {
	mw := newMWorld(t)
	dir := filepath.Join(mw.caches, "com.example.cache")
	p := filepath.Join(dir, "tool")
	mw.write(p, "x")
	old := time.Date(2025, 3, 4, 5, 6, 7, 0, time.UTC)
	os.Chmod(p, 0o750)
	os.Chtimes(p, old, old)
	os.Chmod(dir, 0o711)
	res, err := mw.move(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mw.restore(res.ID); err != nil {
		t.Fatal(err)
	}
	st := statOf(t, p)
	if st.Mode&0o7777 != 0o750 || statOf(t, dir).Mode&0o7777 != 0o711 {
		t.Errorf("restored modes %o and %o, want 750 and 711", st.Mode&0o7777, statOf(t, dir).Mode&0o7777)
	}
	if st.Mtim.Sec != old.Unix() {
		t.Errorf("restored modification time %d, want %d", st.Mtim.Sec, old.Unix())
	}
}

func TestRestoreRefusesWhatThePersonChanged(t *testing.T) {
	cases := []struct {
		name   string
		change func(mw *mworld, trash string)
		detail string
	}{
		{"content", func(mw *mworld, trash string) {
			os.WriteFile(filepath.Join(trash, "a"), []byte("xxx"), 0o644) // same length
		}, "a was changed"},
		{"content of a deeper file", func(mw *mworld, trash string) {
			os.WriteFile(filepath.Join(trash, "sub", "b"), []byte("BBB"), 0o644)
		}, "sub/b was changed"},
		{"mode", func(mw *mworld, trash string) {
			os.Chmod(filepath.Join(trash, "a"), 0o600)
		}, "a changed in mode"},
		{"mode of the folder", func(mw *mworld, trash string) {
			os.Chmod(trash, 0o700)
		}, "changed in mode"},
		{"a file added", func(mw *mworld, trash string) {
			os.WriteFile(filepath.Join(trash, "sub", "planted"), []byte("#!/bin/sh"), 0o755)
		}, "sub/planted was added"},
		{"a file removed", func(mw *mworld, trash string) {
			os.Remove(filepath.Join(trash, "sub", "c"))
		}, "sub/c was removed"},
		{"a file replaced by a link", func(mw *mworld, trash string) {
			os.Remove(filepath.Join(trash, "a"))
			os.Symlink("/usr/bin/true", filepath.Join(trash, "a"))
		}, "a is not the kind of entry it was"},
		{"a link retargeted", func(mw *mworld, trash string) {
			os.Remove(filepath.Join(trash, "link"))
			os.Symlink("b", filepath.Join(trash, "link"))
		}, "link was changed"},
		{"a folder replaced by a file", func(mw *mworld, trash string) {
			os.RemoveAll(filepath.Join(trash, "sub"))
			os.WriteFile(filepath.Join(trash, "sub"), []byte("x"), 0o644)
		}, "sub"},
		{"a hard link made to a file", func(mw *mworld, trash string) {
			os.Link(filepath.Join(trash, "a"), filepath.Join(mw.home, "leak"))
		}, "a "},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			mw := newMWorld(t)
			dir, res := mw.movedFolder()
			trash := mw.trashPath("com.example.cache")
			given := mw.chownCount()
			settle()
			c.change(mw, trash)
			_, err := mw.restore(res.ID)
			me := wantMoveError(t, err, StateRefused, ReasonChanged)
			if !strings.Contains(me.Detail, c.detail) {
				t.Errorf("detail %q does not say %q", me.Detail, c.detail)
			}
			if exists(dir) {
				t.Error("something was put back")
			}
			if !exists(trash) {
				t.Error("the item left the Trash")
			}
			if mw.chownCount() != given {
				t.Error("an owner was given back although the item changed")
			}
			mw.wantLines("move:asked:", "move:moved:", "move:done:", "restore:asked:", "restore:refused:changed")
		})
	}
}

func TestRestoreRefusesAChangedSingleFile(t *testing.T) {
	mw := newMWorld(t)
	p := mw.cache("tool", "abc")
	res, err := mw.move(p)
	if err != nil {
		t.Fatal(err)
	}
	settle()
	os.WriteFile(mw.trashPath("tool"), []byte("xyz"), 0o755)
	_, err = mw.restore(res.ID)
	wantMoveError(t, err, StateRefused, ReasonChanged)
	if exists(p) {
		t.Error("a changed file was put back")
	}
}

func TestRestoreWhenTheOldPlaceIsTaken(t *testing.T) {
	mw := newMWorld(t)
	dir, res := mw.movedFolder()
	mw.write(dir, "someone else's file")
	given := mw.chownCount()
	_, err := mw.restore(res.ID)
	wantMoveError(t, err, StateRefused, ReasonPlaceTaken)
	if b, _ := os.ReadFile(dir); string(b) != "someone else's file" {
		t.Error("the file in the old place was touched")
	}
	if !exists(mw.trashPath("com.example.cache")) || mw.chownCount() != given {
		t.Error("the item or its owners changed")
	}
}

func TestRestoreTwice(t *testing.T) {
	mw := newMWorld(t)
	_, res := mw.movedFolder()
	if _, err := mw.restore(res.ID); err != nil {
		t.Fatal(err)
	}
	given := mw.chownCount()
	_, err := mw.restore(res.ID)
	wantMoveError(t, err, StateRefused, ReasonAlreadyRestored)
	if mw.chownCount() != given || !exists(mw.trashPath("com.example.cache")) {
		t.Error("a second restore changed owners, or the item in the Trash")
	}
	mw.wantLines("move:asked:", "move:moved:", "move:done:", "restore:asked:", "restore:moved:", "restore:done:", "restore:asked:", "restore:refused:already-restored")
}

func TestRestoreWithAMissingRecord(t *testing.T) {
	for _, stage := range []string{"pre", "post"} {
		t.Run(stage, func(t *testing.T) {
			mw := newMWorld(t)
			dir, res := mw.movedFolder()
			// A test may delete its own files; the package never does.
			if err := os.Remove(filepath.Join(mw.store.Dir(), "restore", res.ID+"."+stage+".json")); err != nil {
				t.Fatal(err)
			}
			given := mw.chownCount()
			_, err := mw.restore(res.ID)
			wantMoveError(t, err, StateRefused, ReasonNoRecord)
			if exists(dir) || !exists(mw.trashPath("com.example.cache")) || mw.chownCount() != given {
				t.Error("something changed")
			}
		})
	}
	t.Run("unknown id", func(t *testing.T) {
		mw := newMWorld(t)
		mw.movedFolder()
		_, err := mw.restore(strings.Repeat("a", 32))
		wantMoveError(t, err, StateRefused, ReasonUnknownMove)
		_, err = mw.restore("../../etc/passwd")
		wantMoveError(t, err, StateRefused, ReasonBadID)
	})
	t.Run("a damaged record", func(t *testing.T) {
		mw := newMWorld(t)
		_, res := mw.movedFolder()
		f := filepath.Join(mw.store.Dir(), "restore", res.ID+".post.json")
		os.Chmod(f, 0o600)
		os.WriteFile(f, []byte("{not json"), 0o600)
		_, err := mw.restore(res.ID)
		wantMoveError(t, err, StateRefused, ReasonNoRecord)
	})
}

func TestRestoreIsForTheSamePerson(t *testing.T) {
	mw := newMWorld(t)
	_, res := mw.movedFolder()
	mw.m.person = func() (Person, string) {
		pe, why := resolvePerson()
		pe.uid++
		return pe, why
	}
	_, err := mw.restore(res.ID)
	wantMoveError(t, err, StateRefused, ReasonNotYours)
}

func TestRestoreWhenTheFolderIsNotTheOneItCameFrom(t *testing.T) {
	mw := newMWorld(t)
	dir, res := mw.movedFolder()
	os.Rename(mw.caches, mw.caches+".orig")
	mw.mkdir(mw.caches)
	_, err := mw.restore(res.ID)
	wantMoveError(t, err, StateRefused, ReasonChanged)
	if exists(dir) || !exists(mw.trashPath("com.example.cache")) {
		t.Error("the item was put into another folder")
	}
}

func TestRestoreWhenTheItemInTheTrashIsAnotherObject(t *testing.T) {
	mw := newMWorld(t)
	_, res := mw.movedFolder()
	trash := mw.trashPath("com.example.cache")
	os.Rename(trash, trash+"-aside")
	mw.write(filepath.Join(trash, "a"), "aaa")
	_, err := mw.restore(res.ID)
	wantMoveError(t, err, StateRefused, ReasonChanged)
	if !exists(trash) {
		t.Error("the object in the Trash was moved")
	}
	// The item left the Trash: nothing to restore.
	os.RemoveAll(trash)
	os.RemoveAll(trash + "-aside")
	_, err = mw.restore(res.ID)
	wantMoveError(t, err, StateRefused, ReasonGone)
}

func TestRestoreChecksTheRootListsAgain(t *testing.T) {
	mw := newMWorld(t)
	dir, res := mw.movedFolder()
	mw.m.checker = func() (*paths.RootChecker, error) {
		return paths.NewRootCheckerWith(func(logical string) (bool, error) { return logical == "/Library/Caches", nil })
	}
	_, err := mw.restore(res.ID)
	wantMoveError(t, err, StateRefused, ReasonRestricted)
	if exists(dir) || !exists(mw.trashPath("com.example.cache")) {
		t.Error("an item was put back into a place that is refused now")
	}
}

func TestRestoreNeedsRoot(t *testing.T) {
	mw := newMWorld(t)
	_, res := mw.movedFolder()
	defer SetEffectiveUIDForTest(501)()
	_, err := mw.restore(res.ID)
	wantMoveError(t, err, StateRefused, ReasonNeedsRoot)
}

func TestRestoreDryRun(t *testing.T) {
	mw := newMWorld(t)
	dir, res := mw.movedFolder()
	snap := strings.Join(mw.snapshot(), "\n")
	lines := len(mw.lines())
	given := mw.chownCount()
	got, err := mw.m.Restore(context.Background(), res.ID, Options{DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if got.State != StateWould || len(got.Steps) != 1 {
		t.Errorf("result %+v", got)
	}
	if strings.Join(mw.snapshot(), "\n") != snap || len(mw.lines()) != lines || mw.chownCount() != given || exists(dir) {
		t.Error("a dry run changed something")
	}
	// A dry run refuses what a real one refuses.
	settle()
	os.WriteFile(filepath.Join(mw.trashPath("com.example.cache"), "a"), []byte("xxx"), 0o644)
	_, err = mw.m.Restore(context.Background(), res.ID, Options{DryRun: true})
	wantMoveError(t, err, StateRefused, ReasonChanged)
}

func TestTheOutcomeLineOfARestoreIsWritten(t *testing.T) {
	mw := newMWorld(t)
	_, res := mw.movedFolder()
	mw.store.failState = "done"
	_, err := mw.restore(res.ID)
	if !errors.Is(err, ErrLog) {
		t.Errorf("error %v", err)
	}
}

// A request that is refused before its asked line says nothing about the Restore
// before it, which died after its rename.
func TestARefusalWithNoAskedLineDoesNotSettleADeadRestore(t *testing.T) {
	for _, reason := range []string{ReasonBusy, ReasonNeedsRoot, ReasonNoPerson} {
		lines := []records.RootRecord{{State: records.RootAsked}, {State: records.RootMoved},
			{State: records.RootRefused, Reason: reason}}
		if restored, crashed, open := restoreHistory(lines); restored || !crashed || !open {
			t.Errorf("%s: restored %v, crashed %v, open %v", reason, restored, crashed, open)
		}
	}
}

func TestReconcileIgnoresARefusalWithNoAskedLine(t *testing.T) {
	mw := newMWorld(t)
	of := strings.Repeat("a", 32)
	for _, ln := range []records.RootRecord{{State: records.RootAsked}, {State: records.RootMoved},
		{State: records.RootRefused, Reason: ReasonBusy}} {
		ln.Action, ln.Of, ln.Person = ActionRestore, of, mw.uid
		if err := mw.store.AppendRoot(ln); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := Reconcile(mw.store.Store); n != 1 || err != nil {
		t.Errorf("wrote %d, %v", n, err)
	}
}

func TestReconcileDoesNotSayThatNothingWasMoved(t *testing.T) {
	mw := newMWorld(t)
	id := strings.Repeat("b", 32)
	if err := mw.store.AppendRoot(records.RootRecord{Action: ActionMove, ID: id, State: records.RootAsked, Person: mw.uid}); err != nil {
		t.Fatal(err)
	}
	if n, err := Reconcile(mw.store.Store); n != 1 || err != nil {
		t.Fatalf("wrote %d, %v", n, err)
	}
	lines, _ := mw.store.RootLines(id)
	if got := lines[len(lines)-1].Detail; !strings.Contains(got, "may be in your Trash already") {
		t.Errorf("detail %q", got)
	}
}

// The set-group bit is put back only for the person's own group.
func TestSetGroupBitOnlyForTheOwnGroup(t *testing.T) {
	for name, own := range map[string]bool{"own group": true, "another group": false} {
		dir, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		file := filepath.Join(dir, "f")
		if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chown(file, -1, os.Getgid()); err != nil {
			t.Fatal(err)
		}
		st := statOf(t, file)
		gid := st.Gid
		primary := gid
		if !own {
			primary = gid + 1
		}
		fd, err := openFolder(dir)
		if err != nil {
			t.Fatal(err)
		}
		b := &builder{setid: []setidEntry{{mode: 0o2755, gid: gid, key: keyOf(&st)}}}
		undone, err := b.applySetID(fd, "f", primary)
		unix.Close(fd)
		set := statOf(t, file).Mode&unix.S_ISGID != 0
		if set != own || (undone == 0) != own || (err == nil) != own {
			t.Errorf("%s: bit %v, undone %d, %v", name, set, undone, err)
		}
	}
}

func TestAMoveWithNoIDIsAnError(t *testing.T) {
	mw := newMWorld(t)
	p := mw.cache("com.example.cache", "x")
	prev := newMoveID
	newMoveID = func() (string, error) { return "", errors.New("no random bytes") }
	t.Cleanup(func() { newMoveID = prev })
	_, err := mw.move(p)
	wantMoveError(t, err, StateFailed, ReasonRecordFailed)
}

// A copy that lost its name right after the rename is a failure, and the staging
// folder does not stay behind.
func TestRestoreWithTheNameLostClearsTheStagingFolder(t *testing.T) {
	mw := newMWorld(t)
	dir, moved := mw.movedFolder()
	prev := renameat
	renameat = func(a int, n string, b int, to string, f uint32) error {
		err := prev(a, n, b, to, f)
		if err == nil {
			err = os.Rename(dir, dir+".aside")
		}
		return err
	}
	t.Cleanup(func() { renameat = prev })
	_, err := mw.restore(moved.ID)
	wantMoveError(t, err, StateFailed, ReasonChanged)
	if left := mw.staged(); len(left) != 0 {
		t.Errorf("staging left: %v", left)
	}
}

func TestAnotherPersonLearnsNothingOfAnUnfinishedMove(t *testing.T) {
	mw := newMWorld(t)
	id := strings.Repeat("c", 32)
	for _, state := range []records.RootState{records.RootAsked, records.RootMoved} {
		ln := records.RootRecord{Action: ActionMove, ID: id, State: state, Person: mw.uid + 1, TrashedTo: "/Users/other/.Trash/x"}
		if err := mw.store.AppendRoot(ln); err != nil {
			t.Fatal(err)
		}
	}
	_, err := mw.restore(id)
	me := wantMoveError(t, err, StateRefused, ReasonNotYours)
	if strings.Contains(me.Detail, ".Trash") {
		t.Errorf("detail %q", me.Detail)
	}
}

func TestTheSumOfTwoHugeSizesStaysAboveTheBound(t *testing.T) {
	const five = int64(5) << 60
	if got := addSize(five, five); got <= maxHashBytes {
		t.Errorf("sum %d", got)
	}
}
