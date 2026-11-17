//go:build preentest

package root

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"gitlab.com/koushamad/preen/core/records"
)

// personOf makes the person of a world the way the command line does.
func personOf(t *testing.T) Person {
	t.Helper()
	p, err := FromSudo()
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// R4: the person from sudo. Every refusal is the engine's, before anything is
// done, and says why. Mutation caught: SUDO_UID is trusted without a check of
// the user database or the home folder, or root and system accounts are people.
func TestFromSudoRefusesWhatIsNotAPerson(t *testing.T) {
	cases := map[string]func(w *world){
		"missing":      func(w *world) { SetSudoUIDForTest("", false) },
		"empty":        func(w *world) { SetSudoUIDForTest("", true) },
		"root itself":  func(w *world) { SetSudoUIDForTest("0", true) },
		"system user":  func(w *world) { SetSudoUIDForTest("200", true) },
		"just below":   func(w *world) { SetSudoUIDForTest("500", true) },
		"not a number": func(w *world) { SetSudoUIDForTest("abc", true) },
		"name not in the user database": func(w *world) {
			SetPersonLookupForTest(func(uint32) (UserEntry, error) { return UserEntry{}, errors.New("no such user") })
		},
		"database answers for another user": func(w *world) {
			SetPersonLookupForTest(func(u uint32) (UserEntry, error) { return UserEntry{UID: u + 1, Home: personHome}, nil })
		},
		"home outside /Users": func(w *world) {
			SetPersonLookupForTest(func(u uint32) (UserEntry, error) { return UserEntry{UID: u, GID: w.gid, Home: "/tmp/person"}, nil })
		},
		"home is a link": func(w *world) {
			os.Remove(filepath.Join(w.home, ".Trash"))
			os.Remove(w.home)
			os.Symlink(w.eng, w.home)
		},
		"home is not theirs": func(w *world) {
			// The database names a user id that does not own the folder.
			other := w.uid + 1
			SetSudoUIDForTest(strconv.Itoa(int(other)), true)
			SetPersonLookupForTest(func(u uint32) (UserEntry, error) { return UserEntry{UID: u, GID: w.gid, Home: personHome}, nil })
		},
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			setup(w)
			p, err := FromSudo()
			if !errors.Is(err, ErrNoPerson) || p.Valid() || p.UID() != 0 {
				t.Errorf("person %+v, err %v", p, err)
			}
			if _, err := NewMoverFor(&faultStore{}, p); !errors.Is(err, ErrNoPerson) {
				t.Errorf("a mover was made for a person that is not valid: %v", err)
			}
		})
	}
}

func TestFromSudoMakesTheCheckedPerson(t *testing.T) {
	w := newWorld(t)
	SetPersonLookupForTest(func(u uint32) (UserEntry, error) {
		return UserEntry{UID: u, GID: w.gid, Name: "person", Home: personHome}, nil
	})
	p := personOf(t)
	if !p.Valid() || p.UID() != w.uid || p.Name() != "person" || p.Home() != personHome || p.Source() != SourceSudo {
		t.Errorf("person %+v", p)
	}
	// Not root: sudo did not run it.
	SetEffectiveUIDForTest(501)
	if _, err := FromSudo(); !errors.Is(err, ErrNeedsRoot) {
		t.Errorf("not root: %v", err)
	}
}

// A person that a caller built by hand is not valid: no constructor looked at it.
func TestAPersonBuiltByHandIsNotValid(t *testing.T) {
	w := newWorld(t)
	hand := Person{uid: w.uid, gid: w.gid, home: personHome, source: SourceSudo}
	if hand.Valid() {
		t.Error("valid")
	}
	if _, err := NewMoverFor(&faultStore{}, hand); !errors.Is(err, ErrNoPerson) {
		t.Errorf("mover: %v", err)
	}
	t.Cleanup(SetAdminForTest(func(uint32) (bool, error) { return true, nil }))
	if _, err := IsAdmin(hand); !errors.Is(err, ErrNoPerson) {
		t.Errorf("admin: %v", err)
	}
}

// The admin check is behind a seam and fails closed.
func TestIsAdmin(t *testing.T) {
	w := newWorld(t)
	p := personOf(t)
	_ = w
	if ok, err := IsAdmin(p); ok || err == nil {
		t.Errorf("no group database: %v %v", ok, err)
	}
	t.Cleanup(SetAdminForTest(func(uid uint32) (bool, error) { return uid == p.UID(), nil }))
	if ok, err := IsAdmin(p); !ok || err != nil {
		t.Errorf("admin: %v %v", ok, err)
	}
	t.Cleanup(SetAdminForTest(func(uint32) (bool, error) { return false, nil }))
	if ok, err := IsAdmin(p); ok || err != nil {
		t.Errorf("standard user: %v %v", ok, err)
	}
	t.Cleanup(SetAdminForTest(func(uint32) (bool, error) { return true, errors.New("group database unreadable") }))
	if ok, err := IsAdmin(p); ok || err == nil {
		t.Errorf("an error is not a yes: %v %v", ok, err)
	}
}

// logChain makes root's home below the fake system root and returns the folder
// root's log goes in.
func logChain(t *testing.T, w *world) (home, place string) {
	t.Helper()
	t.Cleanup(SetRootHomeForTest("/var/root"))
	for _, d := range []string{"private", "private/var", "private/var/root"} {
		p := filepath.Join(w.sys, d)
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	home = filepath.Join(w.sys, "private/var/root")
	os.Chmod(home, 0o750) // as on the Mac
	return home, filepath.Join(home, "Library/Application Support/preen")
}

func TestOpenRootLogMakesItAtItsFixedPlace(t *testing.T) {
	w := newWorld(t)
	home, place := logChain(t, w)
	// The environment and the user running the engine decide nothing.
	st, err := OpenRootLog()
	if err != nil {
		t.Fatal(err)
	}
	if st.Dir() != place {
		t.Errorf("the log is in %s, want %s (the link /var is followed by name)", st.Dir(), place)
	}
	for _, d := range []string{"Library", "Library/Application Support", "Library/Application Support/preen"} {
		if fi, err := os.Stat(filepath.Join(home, d)); err != nil || fi.Mode().Perm() != 0o700 {
			t.Errorf("%s: %v %v", d, fi, err)
		}
	}
	// Again, with everything in place.
	if _, err := OpenRootLog(); err != nil {
		t.Errorf("a second open: %v", err)
	}
	// It is where the engine's own records are, not the home of the user.
	if strings.Contains(st.Dir(), w.eng) {
		t.Error("the log is in the home of the engine's user")
	}
	// A restore folder that others can reach is refused by the records.
	if err := os.MkdirAll(filepath.Join(place, "restore"), 0o755); err != nil {
		t.Fatal(err)
	}
	os.Chmod(filepath.Join(place, "restore"), 0o755)
	if err := st.PutRestore(strings.Repeat("a", 32), "pre", []byte("{}")); err == nil || !strings.Contains(err.Error(), "reached by others") {
		t.Errorf("a restore folder open to others: %v", err)
	}
}

// On a Mac as it ships, root's home is 0750 and its Library and Application
// Support are 0755: others cannot reach them through the home. Found on the
// real Mac: the first sudo preen root scan was refused over the 0755.
func TestOpenRootLogTakesTheFoldersAsTheMacShipsThem(t *testing.T) {
	w := newWorld(t)
	home, place := logChain(t, w)
	for _, d := range []string{"Library", "Library/Application Support"} {
		if err := os.MkdirAll(filepath.Join(home, d), 0o755); err != nil {
			t.Fatal(err)
		}
		os.Chmod(filepath.Join(home, d), 0o755)
	}
	st, err := OpenRootLog()
	if err != nil {
		t.Fatalf("the folders of a real Mac are refused: %v", err)
	}
	if fi, err := os.Stat(place); err != nil || fi.Mode().Perm() != 0o700 {
		t.Errorf("the log folder: %v %v", fi, err)
	}
	if st.Dir() != place {
		t.Errorf("the log is in %s, want %s", st.Dir(), place)
	}
}

// Every folder on the way is checked: its owner, its mode, and that it is not a
// link. Mutation caught: the check looks at the last folder only.
func TestOpenRootLogRefusesAWrongFolderAnywhereOnTheWay(t *testing.T) {
	type step struct {
		name   string
		break_ func(t *testing.T, w *world, home, place string)
	}
	steps := []step{
		{"private writable by the group", func(t *testing.T, w *world, _, _ string) { os.Chmod(filepath.Join(w.sys, "private"), 0o775) }},
		{"var writable by others", func(t *testing.T, w *world, _, _ string) { os.Chmod(filepath.Join(w.sys, "private/var"), 0o757) }},
		{"home writable by the group", func(t *testing.T, w *world, home, _ string) { os.Chmod(home, 0o770) }},
		{"home open to others", func(t *testing.T, w *world, home, _ string) { os.Chmod(home, 0o755) }},
		{"Library writable by others", func(t *testing.T, w *world, home, _ string) { os.Chmod(filepath.Join(home, "Library"), 0o757) }},
		{"Application Support writable", func(t *testing.T, w *world, home, _ string) {
			os.Chmod(filepath.Join(home, "Library/Application Support"), 0o777)
		}},
		{"preen open to the group", func(t *testing.T, w *world, _, place string) { os.Chmod(place, 0o750) }},
		{"preen open to others", func(t *testing.T, w *world, _, place string) { os.Chmod(place, 0o705) }},
		{"Library is a link", func(t *testing.T, w *world, home, _ string) {
			lib := filepath.Join(home, "Library")
			elsewhere := filepath.Join(w.eng, "elsewhere")
			os.MkdirAll(filepath.Join(elsewhere, "Application Support/preen"), 0o700)
			os.Rename(lib, lib+".old")
			os.Symlink(elsewhere, lib)
		}},
		{"preen is a link", func(t *testing.T, w *world, _, place string) {
			elsewhere := filepath.Join(w.eng, "elsewhere2")
			os.MkdirAll(elsewhere, 0o700)
			os.Rename(place, place+".old")
			os.Symlink(elsewhere, place)
		}},
	}
	for _, s := range steps {
		t.Run(s.name, func(t *testing.T) {
			w := newWorld(t)
			home, place := logChain(t, w)
			if _, err := OpenRootLog(); err != nil {
				t.Fatal(err)
			}
			s.break_(t, w, home, place)
			if st, err := OpenRootLog(); !errors.Is(err, ErrLogPlace) || st != nil {
				t.Errorf("opened: %v %v", st, err)
			}
		})
	}
	t.Run("the first open too", func(t *testing.T) {
		w := newWorld(t)
		home, _ := logChain(t, w)
		os.Chmod(filepath.Join(w.sys, "private/var"), 0o777)
		if _, err := OpenRootLog(); !errors.Is(err, ErrLogPlace) {
			t.Errorf("err %v", err)
		}
		if exists(filepath.Join(home, "Library")) {
			t.Error("something was made below a folder that was not checked")
		}
	})
}

func TestOpenRootLogRefusesAnotherOwner(t *testing.T) {
	w := newWorld(t)
	logChain(t, w)
	if _, err := OpenRootLog(); err != nil {
		t.Fatal(err)
	}
	stagingOwnedBy(t, w.uid+1) // the folders belong to the test user, who is not "root" now
	if _, err := OpenRootLog(); !errors.Is(err, ErrLogPlace) || !strings.Contains(err.Error(), "not to root") {
		t.Errorf("err %v", err)
	}
}

func TestOpenRootLogNeedsRootAndAHome(t *testing.T) {
	w := newWorld(t)
	logChain(t, w)
	SetEffectiveUIDForTest(501)
	if _, err := OpenRootLog(); !errors.Is(err, ErrNeedsRoot) {
		t.Errorf("not root: %v", err)
	}
	SetEffectiveUIDForTest(0)
	// Root's home is not made by Preen.
	os.RemoveAll(filepath.Join(w.sys, "private/var/root"))
	if _, err := OpenRootLog(); !errors.Is(err, ErrLogPlace) {
		t.Errorf("no home: %v", err)
	}
	if exists(filepath.Join(w.sys, "private/var/root")) {
		t.Error("root's home was made")
	}
	for _, bad := range []string{"relative", "/a/../b", "/"} {
		SetRootHomeForTest(bad)
		if _, err := OpenRootLog(); !errors.Is(err, ErrLogPlace) {
			t.Errorf("home %q: %v", bad, err)
		}
	}
}

// crashedMove leaves a move that stopped between its rename into the Trash and
// its outcome line: the moved line is in the log, the outcome could not be
// written. It returns the id and the place.
func crashedMove(t *testing.T, mw *mworld) (id, place string) {
	t.Helper()
	dir := filepath.Join(mw.caches, "com.example.cache")
	mw.write(filepath.Join(dir, "a"), "aaa")
	mw.write(filepath.Join(dir, "sub", "b"), "bbb")
	mw.store.mu.Lock()
	mw.store.failState = records.RootFailed
	mw.store.mu.Unlock()
	crashAt = func(s string) error {
		if s == stageAfterMovedLine {
			return errors.New("simulated crash")
		}
		return nil
	}
	mw.move(dir)
	crashAt = func(string) error { return nil }
	mw.store.mu.Lock()
	mw.store.failState = ""
	mw.store.mu.Unlock()
	mw.wantLines("move:asked:", "move:moved:")
	return firstID(t, mw), dir
}

// An interrupted hand-over is finished from the entry record: the item is given
// to the person, the move has its outcome, and Restore then works.
func TestFinishCompletesAHandOverThatStopped(t *testing.T) {
	mw := newMWorld(t)
	id, dir := crashedMove(t, mw)
	if mw.chownCount() != 0 {
		t.Fatal("the crash left a hand-over behind")
	}
	// Restore says what is wrong, and where the item is.
	_, err := mw.restore(id)
	wantMoveError(t, err, StateRefused, ReasonUnfinished)
	list, err := ListMoves(mw.store.Store, personOf(t))
	if err != nil || len(list) != 1 || list[0].Status != MoveUnfinished || !list[0].CanFinish || list[0].CanRestore {
		t.Fatalf("list %+v %v", list, err)
	}
	// A dry run changes nothing and writes no line.
	before := len(mw.lines())
	dry, err := mw.m.Finish(context.Background(), id, Options{DryRun: true})
	if err != nil || dry.State != StateWould || mw.chownCount() != 0 || len(mw.lines()) != before {
		t.Fatalf("dry %+v %v lines %v", dry, err, mw.lines())
	}
	res, err := mw.m.Finish(context.Background(), id, Options{})
	if err != nil || res.State != StateDone || !res.Restorable || res.Entries != 4 {
		t.Fatalf("finish %+v %v", res, err)
	}
	if mw.chownCount() != 4 {
		t.Errorf("%d entries given, want 4 (the folder, a, sub, b)", mw.chownCount())
	}
	mw.wantLines("move:asked:", "move:moved:", "restore:asked:", "restore:refused:unfinished", "finish:asked:", "move:done:", "finish:done:")
	// It is finished once.
	if _, err := mw.m.Finish(context.Background(), id, Options{}); err == nil {
		t.Error("finished twice")
	} else {
		wantMoveError(t, err, StateRefused, ReasonNotUnfinished)
	}
	list, _ = ListMoves(mw.store.Store, personOf(t))
	if len(list) != 1 || list[0].Status != MoveRestorable || !list[0].CanRestore || list[0].CanFinish {
		t.Fatalf("list after %+v", list)
	}
	// And the move can be put back.
	if _, err := mw.restore(id); err != nil {
		t.Fatalf("restore after finish: %v", err)
	}
	if !exists(filepath.Join(dir, "sub", "b")) {
		t.Error("the item was not put back")
	}
}

// Finish gives only the object that was moved: a name in the Trash that now
// leads to another object, a move of another person and a forged place are
// refused, and nothing is given.
func TestFinishRefusesWhatIsNotTheMovedItem(t *testing.T) {
	mw := newMWorld(t)
	id, _ := crashedMove(t, mw)
	item := mw.trashPath("com.example.cache")
	// The person swaps the name for another folder.
	moved := item + ".real"
	if err := os.Rename(item, moved); err != nil {
		t.Fatal(err)
	}
	mw.mkdir(item)
	_, err := mw.m.Finish(context.Background(), id, Options{})
	wantMoveError(t, err, StateRefused, ReasonChanged)
	if mw.chownCount() != 0 {
		t.Error("something was given")
	}
	os.Remove(item)
	if err := os.Rename(moved, item); err != nil {
		t.Fatal(err)
	}
	// Gone.
	os.Rename(item, item+".away")
	_, err = mw.m.Finish(context.Background(), id, Options{})
	wantMoveError(t, err, StateRefused, ReasonGone)
	os.Rename(item+".away", item)
	// For another person.
	other, err := NewMoverFor(mw.store, Person{uid: personOf(t).UID() + 1, home: personHome, source: SourceSudo, phys: mw.home})
	if err != nil {
		t.Fatal(err)
	}
	_, err = other.Finish(context.Background(), id, Options{})
	wantMoveError(t, err, StateRefused, ReasonNotYours)
	// A forged id.
	_, err = mw.m.Finish(context.Background(), strings.Repeat("0", 32), Options{})
	wantMoveError(t, err, StateRefused, ReasonUnknownMove)
	_, err = mw.m.Finish(context.Background(), "../x", Options{})
	wantMoveError(t, err, StateRefused, ReasonBadID)
	if mw.chownCount() != 0 {
		t.Error("something was given")
	}
	// A finished move is not an unfinished one.
	if res, err := mw.m.Finish(context.Background(), id, Options{}); err != nil || res.State != StateDone {
		t.Fatalf("finish: %+v %v", res, err)
	}
}

// A Restore holds the lock while it is a dry run too: it reads and hashes what
// is in the Trash as root. Mutation caught: the dry run takes no lock.
func TestADryRestoreIsUnderTheLock(t *testing.T) {
	mw := newMWorld(t)
	_, res := mw.movedFolder()
	ctx, end, err := mw.m.Begin(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	// Another request, not of the run, is busy.
	_, err = mw.m.Restore(context.Background(), res.ID, Options{DryRun: true})
	if !errors.Is(err, ErrBusy) {
		t.Errorf("dry restore while a run holds the lock: %v", err)
	}
	// One of the run itself goes on.
	if _, err := mw.m.Restore(ctx, res.ID, Options{DryRun: true}); err != nil {
		t.Errorf("dry restore inside the run: %v", err)
	}
	end()
	if dry, err := mw.m.Restore(context.Background(), res.ID, Options{DryRun: true}); err != nil || dry.State != StateWould {
		t.Errorf("dry restore after: %+v %v", dry, err)
	}
	// And the lock is free again for a real one.
	if _, end2, err := mw.m.Begin(context.Background()); err != nil {
		t.Errorf("the dry run kept the lock: %v", err)
	} else {
		end2()
	}
}

// A Restore that died after its asked line has no outcome. It may have made its
// rename, so the move is not restored again by its id once the log is settled.
func TestAnInterruptedRestoreIsNotRepeated(t *testing.T) {
	mw := newMWorld(t)
	_, res := mw.movedFolder()
	// The Restore dies before its outcome is written.
	mw.store.mu.Lock()
	mw.store.failState = records.RootDone
	mw.store.mu.Unlock()
	mw.restore(res.ID)
	mw.store.mu.Lock()
	mw.store.failState = ""
	mw.store.mu.Unlock()
	n, err := Reconcile(mw.store.Store)
	if err != nil || n != 1 {
		t.Fatalf("reconcile wrote %d: %v", n, err)
	}
	if n, _ := Reconcile(mw.store.Store); n != 0 {
		t.Errorf("a second reconcile wrote %d", n)
	}
	// The old place is free again (the person moved the restored copy away).
	os.RemoveAll(filepath.Join(mw.caches, "com.example.cache"))
	_, err = mw.restore(res.ID)
	wantMoveError(t, err, StateRefused, ReasonInterrupted)
	list, _ := ListMoves(mw.store.Store, personOf(t))
	if len(list) != 1 || list[0].Status != MoveInterrupted || list[0].CanRestore {
		t.Errorf("list %+v", list)
	}
}

// Reconcile touches nothing while another run holds the lock, and it leaves a
// move that has a moved line for Finish.
func TestReconcileWaitsForALiveRunAndKeepsUnfinishedMoves(t *testing.T) {
	mw := newMWorld(t)
	crashedMove(t, mw)
	// A line that has an asked line and no outcome and no moved line.
	mw.store.AppendRoot(records.RootRecord{Action: ActionMove, State: records.RootAsked, Person: personOf(t).UID(), ID: strings.Repeat("b", 32), Path: "/Library/Caches/x"})
	_, end, err := mw.m.Begin(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if n, err := Reconcile(mw.store.Store); n != 0 || !errors.Is(err, ErrBusy) {
		t.Errorf("while a run holds the lock: %d %v", n, err)
	}
	end()
	n, err := Reconcile(mw.store.Store)
	if err != nil || n != 1 {
		t.Fatalf("reconcile: %d %v", n, err)
	}
	list, _ := ListMoves(mw.store.Store, personOf(t))
	var unfinished, failed int
	for _, m := range list {
		switch m.Status {
		case MoveUnfinished:
			unfinished++
		case MoveFailed:
			failed++
			if m.Reason != ReasonInterrupted {
				t.Errorf("reason %q", m.Reason)
			}
		}
	}
	if unfinished != 1 || failed != 1 {
		t.Errorf("list %+v", list)
	}
}

// Finish checks the person before the state of the move: another person gets
// the same answer for an unfinished move and for one that has an outcome, and
// so learns nothing about it. Mutation caught: the state is checked first.
func TestFinishChecksThePersonBeforeTheOutcome(t *testing.T) {
	mw := newMWorld(t)
	id, _ := crashedMove(t, mw)
	other, err := NewMoverFor(mw.store, Person{uid: personOf(t).UID() + 1, home: personHome, source: SourceSudo, phys: mw.home})
	if err != nil {
		t.Fatal(err)
	}
	_, err = other.Finish(context.Background(), id, Options{})
	wantMoveError(t, err, StateRefused, ReasonNotYours)
	if res, err := mw.m.Finish(context.Background(), id, Options{}); err != nil || res.State != StateDone {
		t.Fatalf("finish: %+v %v", res, err)
	}
	// The move now has an outcome.
	_, err = other.Finish(context.Background(), id, Options{})
	wantMoveError(t, err, StateRefused, ReasonNotYours)
	_, err = mw.m.Finish(context.Background(), id, Options{})
	wantMoveError(t, err, StateRefused, ReasonNotUnfinished)
}

// SUDO_UID is trusted only when it is the user the session was started for (the
// audit user id, which sudo and the environment cannot change) and SUDO_USER is
// that account's name. Mutation caught: SUDO_UID alone names the person.
func TestFromSudoNeedsTheAuditUserAndTheName(t *testing.T) {
	w := newWorld(t)
	name := "person"
	SetPersonLookupForTest(func(u uint32) (UserEntry, error) {
		return UserEntry{UID: u, GID: w.gid, Name: name, Home: personHome}, nil
	})
	t.Cleanup(SetAuditUIDForTest(w.uid, true))
	t.Cleanup(SetSudoUserForTest(name, true))
	if p, err := FromSudo(); err != nil || !p.Valid() {
		t.Fatalf("equal ids and the name: %+v %v", p, err)
	}
	cases := map[string]func() func(){
		"another administrator in SUDO_UID": func() func() { return SetAuditUIDForTest(w.uid+1, true) },
		"no audit id":                       func() func() { return SetAuditUIDForTest(0, false) },
		"SUDO_USER of another account":      func() func() { return SetSudoUserForTest("other", true) },
		"SUDO_USER missing":                 func() func() { return SetSudoUserForTest("", false) },
		"SUDO_USER empty":                   func() func() { return SetSudoUserForTest("", true) },
	}
	for label, set := range cases {
		restore := set()
		p, err := FromSudo()
		if !errors.Is(err, ErrNoPerson) || p.Valid() {
			t.Errorf("%s: %+v %v", label, p, err)
		}
		restore()
	}
	if _, err := FromSudo(); err != nil {
		t.Errorf("after the cases: %v", err)
	}
}

// A copy of a person cannot be made into another: the fields are not exported,
// so the only changes a caller can make are none.
func TestPersonIsSealed(t *testing.T) {
	typ := reflect.TypeOf(Person{})
	for i := 0; i < typ.NumField(); i++ {
		if f := typ.Field(i); f.IsExported() {
			t.Errorf("Person has the exported field %s", f.Name)
		}
	}
	w := newWorld(t)
	_ = w
	p := personOf(t)
	q := p
	if q.UID() != p.UID() || q.Home() != p.Home() || q.Name() != p.Name() || q.GID() != p.GID() || q.Source() != SourceSudo {
		t.Errorf("getters: %+v", q)
	}
}

// Groups: the person's groups, read by the engine from the user database, the
// primary group first, no group twice; a list that cannot be read is an error.
func TestThePersonsGroups(t *testing.T) {
	w := newWorld(t)
	p := personOf(t)
	_ = w
	admin := uint32(80)
	t.Run("several groups with the admin group", func(t *testing.T) {
		t.Cleanup(SetGroupsForTest(func(uid uint32) ([]uint32, error) {
			if uid != p.UID() {
				t.Errorf("asked for user %d, not the person's %d", uid, p.UID())
			}
			return []uint32{12, admin, p.GID(), 61, admin, 33}, nil
		}))
		got, err := p.Groups()
		if err != nil {
			t.Fatal(err)
		}
		want := []uint32{p.GID(), 12, admin, 61, 33}
		if len(got) != len(want) {
			t.Fatalf("%v, want %v", got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("%v, want %v", got, want)
			}
		}
	})
	t.Run("only the primary group", func(t *testing.T) {
		t.Cleanup(SetGroupsForTest(func(uint32) ([]uint32, error) { return nil, nil }))
		if got, err := p.Groups(); err != nil || len(got) != 1 || got[0] != p.GID() {
			t.Errorf("%v %v", got, err)
		}
	})
	t.Run("a failed read", func(t *testing.T) {
		t.Cleanup(SetGroupsForTest(func(uint32) ([]uint32, error) { return nil, errors.New("no directory service") }))
		got, err := p.Groups()
		if err == nil || !errors.Is(err, ErrNoGroups) || got != nil {
			t.Errorf("%v %v", got, err)
		}
	})
	t.Run("no database in a test build", func(t *testing.T) {
		if _, err := p.Groups(); !errors.Is(err, ErrNoGroups) {
			t.Errorf("%v", err)
		}
	})
	t.Run("too many groups is an error, not a cut list", func(t *testing.T) {
		t.Cleanup(SetGroupsForTest(func(uint32) ([]uint32, error) {
			var l []uint32
			for i := uint32(1000); i < 1000+MaxGroups+5; i++ {
				l = append(l, i)
			}
			return l, nil
		}))
		if got, err := p.Groups(); !errors.Is(err, ErrNoGroups) || got != nil {
			t.Errorf("%v %v", got, err)
		}
	})
	t.Run("a person that is not valid", func(t *testing.T) {
		t.Cleanup(SetGroupsForTest(func(uint32) ([]uint32, error) { return []uint32{20}, nil }))
		if _, err := (Person{}).Groups(); !errors.Is(err, ErrNoGroups) {
			t.Errorf("%v", err)
		}
	})
}
