//go:build preentest

package root

import (
	"bufio"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"gitlab.com/koushamad/preen/core/records"
)

// The tests of the fixes of the R3 review (docs/research/review-r3.md). Each
// race acts through a seam at the exact moment of the window, not before the
// last check.

// onRename sets the seam between the last identity check of an item and its
// rename into the Trash.
func onRename(t *testing.T, f func()) {
	seamMu.Lock()
	prev := renameHook
	renameHook = f
	seamMu.Unlock()
	t.Cleanup(func() { seamMu.Lock(); renameHook = prev; seamMu.Unlock() })
}

// onStep sets the seam at the moments of a Restore.
func onStep(t *testing.T, f func(stage string)) {
	seamMu.Lock()
	prev := stepHook
	stepHook = f
	seamMu.Unlock()
	t.Cleanup(func() { seamMu.Lock(); stepHook = prev; seamMu.Unlock() })
}

func stagingOwnedBy(t *testing.T, uid uint32) {
	seamMu.Lock()
	prev := stageOwner
	stageOwner = &uid
	seamMu.Unlock()
	t.Cleanup(func() { seamMu.Lock(); stageOwner = prev; seamMu.Unlock() })
}

// staged lists what is in the staging folder restoring, "" names none.
func (mw *mworld) staged() []string {
	es, err := os.ReadDir(mw.lib("Application Support", stagingOwnName, stagingName))
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range es {
		out = append(out, e.Name())
	}
	return out
}

// givenIno says whether the hand-over changed the owner of the object.
func (mw *mworld) givenIno(ino uint64) bool {
	mw.cmu.Lock()
	defer mw.cmu.Unlock()
	for _, c := range mw.chowns {
		if c.ino == ino {
			return true
		}
	}
	return false
}

func clearFlags(t *testing.T, paths ...string) {
	t.Cleanup(func() {
		for _, p := range paths {
			unix.Chflags(p, 0)
		}
	})
}

// S1: the item's name is swapped between the last identity check and the rename.
// What reaches the Trash is the decoy; nothing is given; the move fails as
// changed; the checked item stays where the swap put it.
// Mutation caught: the check after the rename is dropped (the held item would be
// given while it stands in /Library/Caches).
func TestMoveSwapAtTheRenameGivesNothing(t *testing.T) {
	mw := newMWorld(t)
	dir := filepath.Join(mw.caches, "com.example.cache")
	mw.write(filepath.Join(dir, "f"), "real")
	aside := dir + ".aside"
	swaps := 0
	onRename(t, func() {
		os.Rename(dir, aside)
		mw.write(filepath.Join(dir, "f"), "decoy")
		swaps++
	})
	res, err := mw.move(dir)
	me := wantMoveError(t, err, StateFailed, ReasonChanged)
	if swaps != 1 || !strings.Contains(me.Detail, "Nothing was given to you") {
		t.Errorf("swaps %d, detail %q", swaps, me.Detail)
	}
	if mw.chownCount() != 0 {
		t.Errorf("%d owners were changed", mw.chownCount())
	}
	if b, _ := os.ReadFile(filepath.Join(aside, "f")); string(b) != "real" {
		t.Error("the checked item is not where the swap put it")
	}
	// The decoy that went into the Trash was put back at its old name.
	if b, _ := os.ReadFile(filepath.Join(dir, "f")); string(b) != "decoy" {
		t.Error("the decoy was not put back at the old name")
	}
	if _, err := os.Lstat(mw.trashPath("com.example.cache")); err == nil {
		t.Error("something is left in the Trash")
	}
	if !strings.Contains(me.Detail, "put back") || res.Restorable {
		t.Errorf("result %+v detail %q", res, me.Detail)
	}
	mw.wantLines("move:asked:", "move:failed:changed")
}

// S1 for part 5: the same swap in RemoveSystemFile gives nothing either.
func TestRemoveSystemFileSwapAtTheRenameGivesNothing(t *testing.T) {
	w := newWorld(t)
	p := w.lib("Application Support", gone)
	w.write(filepath.Join(p, "a"), "x")
	onRename(t, func() {
		os.Rename(p, p+".aside")
		w.write(filepath.Join(p, "b"), "decoy")
	})
	res := w.remove(gone, "/Library/Application Support/"+gone)
	w.wantFailed(res, ReasonChanged)
	if len(w.given) != 0 {
		t.Errorf("given %v", w.given)
	}
	if !exists(filepath.Join(p+".aside", "a")) || res.TrashedTo != "" || !exists(filepath.Join(p, "b")) {
		t.Errorf("%+v", res)
	}
	if w.log.states() != "remove-system-file:asked,remove-system-file:failed" {
		t.Errorf("lines %s", w.log.states())
	}
}

// S2: an entry inside the item is replaced between the survey and the hand-over
// by another object with one name. It was not met by the survey, so it is not
// given; the rest is.
// Mutation caught: the hand-over matches entries by path only.
func TestAnEntryReplacedAfterTheSurveyIsNotGiven(t *testing.T) {
	mw := newMWorld(t)
	dir := filepath.Join(mw.caches, "com.example.cache")
	mw.write(filepath.Join(dir, "sub", "f"), "f")
	mw.write(filepath.Join(dir, "keep"), "k")
	var planted uint64
	onRename(t, func() {
		f := filepath.Join(dir, "sub", "f")
		os.Remove(f)
		mw.write(f, "planted")
		planted = statOf(t, f).Ino
	})
	res, err := mw.move(dir)
	if err != nil {
		t.Fatal(err)
	}
	if mw.givenIno(planted) {
		t.Error("the object put there after the survey was given")
	}
	if !mw.givenIno(statOf(t, filepath.Join(mw.trashPath("com.example.cache"), "keep")).Ino) {
		t.Error("an entry the survey met was not given")
	}
	if res.Left != 0 && res.Left != 1 {
		t.Errorf("left %d", res.Left)
	}
}

// S2: a hard link to a file outside the item is dropped into a folder of the item
// that the hand-over has not walked yet. It is not given and the file outside
// does not change.
func TestAHardLinkDroppedIntoAFolderNotYetWalked(t *testing.T) {
	mw := newMWorld(t)
	victim := mw.lib("victim")
	mw.write(victim, "secret")
	vst := statOf(t, victim)
	dir := filepath.Join(mw.caches, "com.example.cache")
	mw.write(filepath.Join(dir, "a", "x"), "x")
	mw.write(filepath.Join(dir, "z", "y"), "y")
	dropped := 0
	t.Cleanup(SetGiveHooksForTest(func(name string) {
		if name == "a" && dropped == 0 {
			if err := os.Link(victim, filepath.Join(mw.trashPath("com.example.cache"), "z", "linked")); err != nil {
				t.Errorf("link: %v", err)
			}
			dropped++
		}
	}, nil, nil))
	res, err := mw.move(dir)
	if err != nil {
		t.Fatal(err)
	}
	// (Left does not count it here: the victim is the test user's, who is the
	// person, and Left counts what is not already the person's.)
	if dropped != 1 || mw.givenIno(vst.Ino) || res.TrashedTo == "" {
		t.Errorf("dropped %d, victim given %v, result %+v", dropped, mw.givenIno(vst.Ino), res)
	}
	if got := statOf(t, victim); !sameOwnerAndMode(vst, got) {
		t.Error("the file outside changed")
	}
}

// S3: an entry with a flag that stops a change of owner or mode is refused by the
// survey; a flag set after the survey leaves that one entry and the hand-over
// goes on, whether the hand-over reads it (set before the hand-over) or the
// system refuses the change (set in the window between the open and the change).
// Mutation caught: the flags are not looked at; an EPERM fails the whole hand-over.
func TestFlagsThatStopTheHandOver(t *testing.T) {
	t.Run("before the survey", func(t *testing.T) {
		mw := newMWorld(t)
		dir := filepath.Join(mw.caches, "com.example.cache")
		f := filepath.Join(dir, "locked")
		mw.write(f, "x")
		if err := unix.Chflags(f, ufImmutable); err != nil {
			t.Skip("cannot set uchg:", err)
		}
		clearFlags(t, f)
		_, err := mw.move(dir)
		wantMoveError(t, err, StateRefused, ReasonFlags)
		mw.untouched(dir)
	})
	for _, moment := range []string{"after the survey", "between the open and the change"} {
		t.Run(moment, func(t *testing.T) {
			mw := newMWorld(t)
			dir := filepath.Join(mw.caches, "com.example.cache")
			mw.write(filepath.Join(dir, "locked"), "x")
			mw.write(filepath.Join(dir, "other"), "y")
			locked := filepath.Join(mw.trashPath("com.example.cache"), "locked")
			clearFlags(t, locked, filepath.Join(dir, "locked"))
			set := func() {
				if err := unix.Chflags(locked, ufImmutable); err != nil {
					t.Errorf("chflags: %v", err)
				}
			}
			if moment == "after the survey" {
				t.Cleanup(SetGiveHooksForTest(nil, nil, func(string) { set() }))
			} else {
				t.Cleanup(SetGiveHooksForTest(nil, func(name string) {
					if name == "locked" {
						set()
					}
				}, nil))
			}
			refused := 0
			chmodFd = func(fd int, mode uint32) error {
				err := unix.Fchmod(fd, mode)
				if errors.Is(err, unix.EPERM) {
					refused++
				}
				return err
			}
			_, err := mw.move(dir)
			if err != nil {
				t.Fatalf("the hand-over failed as a whole: %v", err)
			}
			// (Left does not count it: the file is the test user's, who is the
			// person.)
			if mw.givenIno(statOf(t, locked).Ino) {
				t.Error("the flagged entry was given")
			}
			if !mw.givenIno(statOf(t, filepath.Join(mw.trashPath("com.example.cache"), "other")).Ino) {
				t.Error("the hand-over did not go on after the flagged entry")
			}
			if want := map[string]int{"after the survey": 0, "between the open and the change": 1}[moment]; refused != want {
				t.Errorf("the system refused %d changes, want %d (the window was not hit)", refused, want)
			}
		})
	}
}

// S4: an entry of another person's account is refused; one of a system account
// is not.
func TestMoveRefusesAnEntryOfAnotherPerson(t *testing.T) {
	mw := newMWorld(t)
	dir := filepath.Join(mw.caches, "com.example.cache")
	mw.write(filepath.Join(dir, "theirs"), "x")
	theirs := statOf(t, filepath.Join(dir, "theirs")).Ino
	for _, c := range []struct {
		uid    uint32
		reason string
	}{{70000, ReasonOtherPerson}, {uint32(os.Getuid()) + 1, ReasonOtherPerson}, {500, ReasonOtherPerson}, {241, ""}, {uint32(os.Getuid()), ""}} {
		entryUID = func(st *unix.Stat_t) uint32 {
			if st.Ino == theirs {
				return c.uid
			}
			return 0
		}
		r := mw.req(dir)
		r.DryRun = true
		_, err := mw.m.Move(context.Background(), r)
		if c.reason == "" {
			if err != nil {
				t.Errorf("uid %d: %v", c.uid, err)
			}
			continue
		}
		wantMoveError(t, err, StateRefused, c.reason)
	}
}

// S5: a setuid or setgid entry of root is refused; the access list of each given
// entry is cleared.
func TestMoveRefusesASetuidFileOfRoot(t *testing.T) {
	mw := newMWorld(t)
	for _, mode := range []os.FileMode{0o755 | os.ModeSetuid, 0o755 | os.ModeSetgid} {
		dir := filepath.Join(mw.caches, "com.example.cache")
		os.RemoveAll(dir)
		mw.write(filepath.Join(dir, "tool"), "x")
		os.Chmod(filepath.Join(dir, "tool"), mode)
		_, err := mw.move(dir)
		wantMoveError(t, err, StateRefused, ReasonSetID)
		mw.untouched(dir)
	}
}

func TestTheHandOverClearsTheAccessList(t *testing.T) {
	mw := newMWorld(t)
	dir := filepath.Join(mw.caches, "com.example.cache")
	f := filepath.Join(dir, "f")
	mw.write(f, "x")
	if out, err := exec.Command("/bin/chmod", "+a", "everyone allow write", f).CombinedOutput(); err != nil {
		t.Skipf("chmod +a: %v %s", err, out)
	}
	if out, _ := exec.Command("/bin/ls", "-le", f).CombinedOutput(); !strings.Contains(string(out), "everyone allow write") {
		t.Skipf("no access list was set: %s", out)
	}
	if _, err := mw.move(dir); err != nil {
		t.Fatal(err)
	}
	out, _ := exec.Command("/bin/ls", "-le", filepath.Join(mw.trashPath("com.example.cache"), "f")).CombinedOutput()
	if strings.Contains(string(out), "everyone") {
		t.Errorf("the access list is still there:\n%s", out)
	}
}

// S6: the moved line, with where the item went, is written right after the
// rename and before anything is given.
func TestTheMovedLineComesBeforeTheHandOver(t *testing.T) {
	mw := newMWorld(t)
	p := mw.cache("com.example.cache", "x")
	var at []string
	crashAt = func(s string) error {
		if s == stageAfterMovedLine {
			at = mw.lines()
			if mw.chownCount() != 0 {
				t.Error("something was given before the moved line")
			}
		}
		return nil
	}
	if _, err := mw.move(p); err != nil {
		t.Fatal(err)
	}
	if strings.Join(at, " ") != "move:asked: move:moved:" {
		t.Errorf("lines at the hand-over: %v", at)
	}
	lines, _ := mw.store.RootLines(firstID(t, mw))
	if len(lines) != 3 || lines[1].TrashedTo != personHome+"/.Trash/com.example.cache" || lines[1].State != records.RootMoved {
		t.Errorf("lines %+v", lines)
	}
}

func firstID(t *testing.T, mw *mworld) string {
	var id string
	mw.store.ReadEntries(func(e records.Entry) error {
		if e.Root != nil && id == "" {
			id = e.Root.ID
		}
		return nil
	})
	return id
}

// S6 with a real crash: a child process makes the move and is killed right after
// the moved line, before the hand-over. Root's log then holds the asked and the
// moved line and no outcome; Restore says the move did not finish and where the
// item is, and moves nothing.
func TestAKilledMoveLeavesTheMovedLine(t *testing.T) {
	if dir := os.Getenv("PREEN_R3_CHILD"); dir != "" {
		t.Skip("in the child")
	}
	mw := newMWorld(t)
	item := mw.cache("com.example.cache", "x")
	cmd := exec.Command(os.Args[0], "-test.run=^TestKilledMoveChild$", "-test.count=1")
	cmd.Env = append(os.Environ(), "PREEN_R3_CHILD=1", "PREEN_R3_SYS="+mw.sys, "PREEN_R3_ENG="+mw.eng)
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	ready := make(chan bool, 1)
	go func() {
		sc := bufio.NewScanner(out)
		for sc.Scan() {
			if strings.Contains(sc.Text(), "MOVED-LINE-WRITTEN") {
				ready <- true
				return
			}
		}
		ready <- false
	}()
	select {
	case ok := <-ready:
		if !ok {
			cmd.Wait()
			t.Fatal("the child ended before the moved line")
		}
	case <-time.After(60 * time.Second):
		cmd.Process.Kill()
		t.Fatal("the child did not reach the moved line")
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	cmd.Wait()
	mw.wantLines("move:asked:", "move:moved:")
	if exists(item) || !exists(mw.trashPath("com.example.cache")) {
		t.Error("the item is not in the Trash")
	}
	if mw.chownCount() != 0 {
		t.Error("the parent gave something")
	}
	_, err = mw.restore(firstID(t, mw))
	me := wantMoveError(t, err, StateRefused, ReasonUnfinished)
	if !strings.Contains(me.Detail, personHome+"/.Trash/com.example.cache") {
		t.Errorf("detail %q does not say where the item is", me.Detail)
	}
	if !exists(mw.trashPath("com.example.cache")) || exists(item) {
		t.Error("restore moved something")
	}
}

// TestKilledMoveChild is the child of TestAKilledMoveLeavesTheMovedLine. It runs
// only when the parent starts it.
func TestKilledMoveChild(t *testing.T) {
	if os.Getenv("PREEN_R3_CHILD") == "" {
		t.Skip("only as the child of TestAKilledMoveLeavesTheMovedLine")
	}
	mw := newMWorldAt(t, os.Getenv("PREEN_R3_SYS"), os.Getenv("PREEN_R3_ENG"))
	crashAt = func(s string) error {
		if s == stageAfterMovedLine {
			os.Stdout.WriteString("MOVED-LINE-WRITTEN\n")
			time.Sleep(time.Minute) // the parent kills the process here
		}
		return nil
	}
	mw.move(filepath.Join(mw.caches, "com.example.cache"))
	t.Error("the child was not killed")
}

// S7: an item over the bound of hashing is moved and handed over, is not
// restorable, and says so in the dry run, before the move; a move made on the
// word that Restore is available is refused when it is not.
func TestAnItemOverTheHashBound(t *testing.T) {
	mw := newMWorld(t)
	maxHashBytes = 10
	dir := filepath.Join(mw.caches, "com.example.cache")
	mw.write(filepath.Join(dir, "big"), "more than ten bytes")
	r := mw.req(dir)
	r.DryRun = true
	dry, err := mw.m.Move(context.Background(), r)
	if err != nil {
		t.Fatal(err)
	}
	if dry.Restorable || dry.Entries != 2 || dry.Bytes != 19 || !strings.Contains(dry.Why, "MB of files") || !strings.Contains(dry.Detail, "Restore would not be available") {
		t.Fatalf("dry run %+v", dry)
	}
	r.DryRun, r.NeedRestore = false, true
	_, err = mw.m.Move(context.Background(), r)
	wantMoveError(t, err, StateRefused, ReasonChanged)
	mw.untouched(dir)
	res, err := mw.move(dir)
	if err != nil {
		t.Fatal(err)
	}
	if res.Restorable || !strings.Contains(res.Detail, "Restore is not available") || mw.chownCount() != 2 {
		t.Errorf("result %+v, %d owners changed", res, mw.chownCount())
	}
	_, err = mw.restore(res.ID)
	wantMoveError(t, err, StateRefused, ReasonNotRestorable)
}

// S7: an item with a fifo is moved and is not restorable, and the dry run says
// so.
func TestAnItemWithAFifoIsNotRestorable(t *testing.T) {
	mw := newMWorld(t)
	dir := filepath.Join(mw.caches, "com.example.cache")
	mw.write(filepath.Join(dir, "f"), "x")
	if err := unix.Mkfifo(filepath.Join(dir, "pipe"), 0o644); err != nil {
		t.Fatal(err)
	}
	r := mw.req(dir)
	r.DryRun = true
	dry, err := mw.m.Move(context.Background(), r)
	if err != nil || dry.Restorable || !strings.Contains(dry.Why, "fifo") {
		t.Fatalf("dry run %+v %v", dry, err)
	}
}

// The lock is taken per request inside one process: while one move acts, a
// second request of the same process is busy.
func TestTwoRequestsOfOneProcessDoNotActAtOnce(t *testing.T) {
	mw := newMWorld(t)
	a, b := mw.cache("a", "a"), mw.cache("b", "b")
	inside, release := make(chan bool), make(chan bool)
	onRename(t, func() {
		inside <- true
		<-release
	})
	var wg sync.WaitGroup
	wg.Add(1)
	var errA error
	go func() { defer wg.Done(); _, errA = mw.move(a) }()
	<-inside
	_, errB := mw.m.Move(context.Background(), mw.req(b))
	close(release)
	wg.Wait()
	if errA != nil {
		t.Errorf("the first move: %v", errA)
	}
	if !errors.Is(errB, ErrBusy) {
		t.Errorf("the second request acted while the first did: %v", errB)
	}
}

// B1: the person keeps a descriptor that can write on a file of the item in the
// Trash, and writes through it after Restore finished. The file in the old place
// is another object and holds the recorded bytes.
// Mutation caught: Restore gives the Trash's object back (rename and chown).
func TestAKeptDescriptorWritesNothingIntoTheRestoredItem(t *testing.T) {
	mw := newMWorld(t)
	p := mw.cache("com.foo.helper", "good code")
	res, err := mw.move(p)
	if err != nil {
		t.Fatal(err)
	}
	kept, err := os.OpenFile(mw.trashPath("com.foo.helper"), os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer kept.Close()
	if _, err := mw.restore(res.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := kept.WriteAt([]byte("EVIL CODE"), 0); err != nil {
		t.Fatal(err)
	}
	var kst unix.Stat_t
	unix.Fstat(int(kept.Fd()), &kst)
	if st := statOf(t, p); st.Ino == kst.Ino {
		t.Fatal("the restored file is the object the person holds open")
	}
	if b, _ := os.ReadFile(p); string(b) != "good code" {
		t.Errorf("the restored file holds %q", b)
	}
}

// B1: the content of a file is changed after the early check, keeping its size
// and times: the hash of the copy refuses it, nothing is put back and the
// attempt's staging folder is cleared.
func TestRestoreRefusesContentChangedWithSizeAndTimeKept(t *testing.T) {
	for _, dry := range []bool{false, true} {
		mw := newMWorld(t)
		dir, res := mw.movedFolder()
		f := filepath.Join(mw.trashPath("com.example.cache"), "sub", "b")
		onStep(t, func(stage string) {
			if stage != "checked" && !(dry && strings.HasPrefix(stage, "listed:")) {
				return
			}
			st := statOf(t, f)
			os.WriteFile(f, []byte("BAD"), 0o644)
			os.Chtimes(f, time.Unix(int64(st.Atim.Sec), int64(st.Atim.Nsec)), time.Unix(int64(st.Mtim.Sec), int64(st.Mtim.Nsec)))
		})
		_, err := mw.m.Restore(context.Background(), res.ID, Options{DryRun: dry})
		me := wantMoveError(t, err, StateRefused, ReasonChanged)
		if !strings.Contains(me.Detail, "sub/b was changed: its bytes are not the ones that were moved") {
			t.Errorf("detail %q", me.Detail)
		}
		if exists(dir) || len(mw.staged()) != 0 {
			t.Errorf("place %v, staging %v", exists(dir), mw.staged())
		}
	}
}

// B2: a file is planted in a folder of the item in the Trash. Before the folder
// is listed, Restore refuses; after it was listed, the file is not copied.
func TestRestoreAndAFilePlantedInAFolder(t *testing.T) {
	t.Run("before the listing", func(t *testing.T) {
		mw := newMWorld(t)
		dir, res := mw.movedFolder()
		onStep(t, func(stage string) {
			if stage == "checked" {
				os.WriteFile(filepath.Join(mw.trashPath("com.example.cache"), "sub", "planted"), []byte("#!/bin/sh"), 0o755)
			}
		})
		_, err := mw.restore(res.ID)
		me := wantMoveError(t, err, StateRefused, ReasonChanged)
		if !strings.Contains(me.Detail, "sub/planted was added") || exists(dir) || len(mw.staged()) != 0 {
			t.Errorf("detail %q, place %v, staging %v", me.Detail, exists(dir), mw.staged())
		}
	})
	t.Run("after the listing", func(t *testing.T) {
		mw := newMWorld(t)
		dir, res := mw.movedFolder()
		onStep(t, func(stage string) {
			if stage == "listed:sub" {
				os.WriteFile(filepath.Join(mw.trashPath("com.example.cache"), "sub", "planted"), []byte("#!/bin/sh"), 0o755)
			}
		})
		if _, err := mw.restore(res.ID); err != nil {
			t.Fatal(err)
		}
		if exists(filepath.Join(dir, "sub", "planted")) {
			t.Error("the planted file reached the old place")
		}
	})
}

// B2: the item in the Trash is swapped for another object during the Restore.
// The copy is made from the object that was checked (held open), or, for a
// folder inside it swapped for other bytes, refused.
func TestRestoreWhenTheTrashIsSwappedDuringIt(t *testing.T) {
	t.Run("the item", func(t *testing.T) {
		mw := newMWorld(t)
		dir, res := mw.movedFolder()
		trash := mw.trashPath("com.example.cache")
		onStep(t, func(stage string) {
			if stage == "checked" {
				os.Rename(trash, trash+".aside")
				mw.write(filepath.Join(trash, "a"), "EVIL")
			}
		})
		if _, err := mw.restore(res.ID); err != nil {
			t.Fatal(err)
		}
		if b, _ := os.ReadFile(filepath.Join(dir, "a")); string(b) != "aaa" {
			t.Errorf("the old place holds %q", b)
		}
		if b, _ := os.ReadFile(filepath.Join(trash, "a")); string(b) != "EVIL" {
			t.Error("the decoy was touched")
		}
	})
	t.Run("a folder inside it", func(t *testing.T) {
		mw := newMWorld(t)
		dir, res := mw.movedFolder()
		sub := filepath.Join(mw.trashPath("com.example.cache"), "sub")
		onStep(t, func(stage string) {
			if stage == "checked" {
				os.Rename(sub, sub+".aside")
				mw.write(filepath.Join(sub, "b"), "BAD")
				mw.write(filepath.Join(sub, "c"), "ccc")
			}
		})
		_, err := mw.restore(res.ID)
		wantMoveError(t, err, StateRefused, ReasonChanged)
		if exists(dir) || len(mw.staged()) != 0 {
			t.Error("something was put back, or the staging folder kept it")
		}
	})
}

// The staging folder with a link, a wrong owner or a mode that lets others in, on
// the way: Restore refuses, writes nothing where the link leads.
func TestRestoreRefusesABadStagingFolder(t *testing.T) {
	cases := map[string]func(mw *mworld, elsewhere string){
		"a link": func(mw *mworld, elsewhere string) {
			os.Symlink(elsewhere, mw.lib("Application Support", stagingOwnName))
		},
		"a link below": func(mw *mworld, elsewhere string) {
			mw.mkdir(mw.lib("Application Support", stagingOwnName))
			os.Chmod(mw.lib("Application Support", stagingOwnName), 0o700)
			os.Symlink(elsewhere, mw.lib("Application Support", stagingOwnName, stagingName))
		},
		"a wrong owner": func(mw *mworld, elsewhere string) { stagingOwnedBy(mw.t, 4242) },
		"others can enter": func(mw *mworld, elsewhere string) {
			mw.mkdir(mw.lib("Application Support", stagingOwnName))
			os.Chmod(mw.lib("Application Support", stagingOwnName), 0o755)
		},
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			mw := newMWorld(t)
			dir, res := mw.movedFolder()
			elsewhere := mw.lib("elsewhere")
			mw.mkdir(elsewhere)
			setup(mw, elsewhere)
			_, err := mw.restore(res.ID)
			var me *MoveError
			if !errors.As(err, &me) || me.State != StateRefused || (me.Reason != ReasonLink && me.Reason != ReasonStaging) {
				t.Fatalf("error %v", err)
			}
			if es, _ := os.ReadDir(elsewhere); len(es) != 0 {
				t.Errorf("something was made where the link leads: %v", es)
			}
			if exists(dir) || !exists(mw.trashPath("com.example.cache")) {
				t.Error("something moved")
			}
		})
	}
}

// The old place is taken at the last moment, after its last check and before the
// rename: the rename is exclusive, so nothing is put there, the file there is
// not touched, and the attempt is cleared.
func TestRestoreWhenThePlaceIsTakenAtTheLastMoment(t *testing.T) {
	mw := newMWorld(t)
	dir, res := mw.movedFolder()
	onStep(t, func(stage string) {
		if stage == "rename" {
			mw.write(dir, "someone else's")
		}
	})
	_, err := mw.restore(res.ID)
	wantMoveError(t, err, StateRefused, ReasonPlaceTaken)
	if b, _ := os.ReadFile(dir); string(b) != "someone else's" {
		t.Error("the file in the old place was touched")
	}
	if len(mw.staged()) != 0 || !exists(mw.trashPath("com.example.cache")) {
		t.Errorf("staging %v", mw.staged())
	}
}

// Restore copies, so it needs room: without it, it refuses before it makes
// anything.
func TestRestoreNeedsFreeSpace(t *testing.T) {
	mw := newMWorld(t)
	dir, res := mw.movedFolder()
	freeSpace = func(int) (uint64, error) { return 1 << 20, nil }
	_, err := mw.restore(res.ID)
	me := wantMoveError(t, err, StateRefused, ReasonNoSpace)
	if !strings.Contains(me.Detail, "MB free") || exists(dir) || exists(mw.lib("Application Support", stagingOwnName)) {
		t.Errorf("detail %q", me.Detail)
	}
}

// A crash at each step of a Restore (the engine dies: no outcome line). Before
// the rename it leaves only a partial copy in root's staging folder, which a
// later Restore does not trip over; after it, the item is back and a later
// Restore finds the place taken.
func TestRestoreCrashes(t *testing.T) {
	for _, stage := range []string{stageRestoreStaged, stageRestoreBuilt, stageRestoreMoved} {
		t.Run(stage, func(t *testing.T) {
			mw := newMWorld(t)
			dir, res := mw.movedFolder()
			crashAt = func(s string) error {
				if s == stage {
					return errors.New("the engine died")
				}
				return nil
			}
			mw.restore(res.ID)
			crashAt = func(string) error { return nil }
			if stage == stageRestoreMoved {
				// The rename was made and its line written: R4 keeps the move from
				// being restored a second time by its id.
				mw.wantLines("move:asked:", "move:moved:", "move:done:", "restore:asked:", "restore:moved:")
			} else {
				mw.wantLines("move:asked:", "move:moved:", "move:done:", "restore:asked:")
			}
			if !exists(mw.trashPath("com.example.cache")) {
				t.Error("the item in the Trash was touched")
			}
			if stage == stageRestoreMoved {
				if !exists(filepath.Join(dir, "sub", "b")) {
					t.Fatal("the item is not back")
				}
				_, err := mw.restore(res.ID)
				wantMoveError(t, err, StateRefused, ReasonInterrupted)
				// Even with the place free again, it is not put back twice.
				os.RemoveAll(dir)
				_, err = mw.restore(res.ID)
				wantMoveError(t, err, StateRefused, ReasonInterrupted)
				return
			}
			if exists(dir) || len(mw.staged()) != 1 {
				t.Fatalf("place %v, staging %v", exists(dir), mw.staged())
			}
			if _, err := mw.restore(res.ID); err != nil {
				t.Fatalf("a later Restore: %v", err)
			}
			if b, _ := os.ReadFile(filepath.Join(dir, "sub", "b")); string(b) != "bbb" || len(mw.staged()) != 1 {
				t.Errorf("content %q, staging %v", b, mw.staged())
			}
		})
	}
}

// The one function that unlinks is narrow: it unlinks only what the attempt made,
// below the attempt's folder. Something put into the staging folder by anyone
// else (a file, a link to a folder outside, a hard link to a file outside, a
// folder of the attempt swapped for a link) is left, the attempt's folder stays,
// and nothing outside changes.
// Mutation caught: the check against the set of what was made is dropped; a link
// is followed.
func TestClearStagingUnlinksOnlyWhatTheAttemptMade(t *testing.T) {
	mw := newMWorld(t)
	outside := mw.lib("outside")
	mw.write(filepath.Join(outside, "keep"), "keep")
	victim := mw.lib("victim")
	mw.write(victim, "v")
	before := strings.Join(mw.snapshotOf(outside), "\n")
	vst := statOf(t, victim)
	s, pr := openStaging(strings.Repeat("d", 32), volumeIDOf(t, mw.lib("Application Support")))
	if pr != nil {
		t.Fatal(pr.detail)
	}
	defer s.close()
	// What the attempt makes, through the builder's own calls.
	b := newBuilder(nil, s, s.vol)
	if err := unix.Mkdirat(s.dir, "made", 0o700); err != nil {
		t.Fatal(err)
	}
	b.made(s.dir, "made")
	if err := unix.Mkdirat(s.dir, "swapped", 0o700); err != nil {
		t.Fatal(err)
	}
	b.made(s.dir, "swapped")
	base := filepath.Join(mw.lib("Application Support", stagingOwnName, stagingName), s.name)
	// What others put there.
	os.WriteFile(filepath.Join(base, "foreign"), []byte("f"), 0o644)
	os.Symlink(outside, filepath.Join(base, "link"))
	os.Link(victim, filepath.Join(base, "hard"))
	os.Remove(filepath.Join(base, "swapped"))
	os.Symlink(outside, filepath.Join(base, "swapped"))
	left, err := clearStaging(s)
	if err == nil || left != 4 {
		t.Errorf("left %d, err %v; want 4 left and an error", left, err)
	}
	for _, n := range []string{"foreign", "link", "hard", "swapped"} {
		if !exists(filepath.Join(base, n)) {
			t.Errorf("%s was unlinked", n)
		}
	}
	if exists(filepath.Join(base, "made")) {
		t.Error("what the attempt made was not cleared")
	}
	if strings.Join(mw.snapshotOf(outside), "\n") != before || statOf(t, victim).Nlink != vst.Nlink+1 {
		t.Error("something outside changed")
	}
	// Once only what it made is there, it clears its folder too.
	for _, n := range []string{"foreign", "link", "hard", "swapped"} {
		os.Remove(filepath.Join(base, n))
	}
	if left, err := clearStaging(s); err != nil || left != 0 || exists(base) {
		t.Errorf("left %d, err %v, folder there %v", left, err, exists(base))
	}
}

func (mw *mworld) snapshotOf(root string) []string {
	var out []string
	filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err == nil {
			st := statOf(mw.t, p)
			out = append(out, p+" "+string(rune('0'+st.Nlink)))
		}
		return nil
	})
	return out
}

// The text of a stopped hand-over names the bound of that hand-over: the mover's
// walk stops at the survey's bound, part 5's at its own.
// Mutation caught: the mover's text names part 5's bound (the R3 review's
// leftDetail point).
func TestLeftDetailNamesTheBoundOfItsWalk(t *testing.T) {
	h := handed{left: 3, stopped: true}
	if d := leftDetail(h, maxSurveyEntries); !strings.Contains(d, "stopped after 1000000 entries") {
		t.Errorf("mover: %q", d)
	}
	if d := leftDetail(h, maxGiveEntries); !strings.Contains(d, "stopped after 200000 entries") {
		t.Errorf("part 5: %q", d)
	}
}
