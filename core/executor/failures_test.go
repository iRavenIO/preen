//go:build preentest

package executor

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/iRavenIO/preen/core/memory"
	"github.com/iRavenIO/preen/core/perms"
	"github.com/iRavenIO/preen/core/plan"
	"github.com/iRavenIO/preen/core/plan/cmdtest"
	"github.com/iRavenIO/preen/core/records"
	"github.com/iRavenIO/preen/core/root"
	"github.com/iRavenIO/preen/core/startup"
	"github.com/iRavenIO/preen/core/trash"
)

// movesThenFails moves the item and reports an error all the same.
type movesThenFails struct{ inner trash.Mover }

func (m movesThenFails) Move(p string) (string, error) {
	if _, err := m.inner.Move(p); err != nil {
		return "", err
	}
	return "", errors.New("late trouble")
}

func TestAFailedTrashMoveSaysItsCauseAndWhereTheItemIs(t *testing.T) {
	for name, c := range map[string]struct {
		mover        trash.Mover
		reason, text string
	}{
		"still in place": {errMover{}, ReasonTrashFailed, "Finder says no"},
		"moved all the same": {movesThenFails{trash.Default()}, ReasonChangedDuringTrash,
			"the item left its place, so it may be in your Trash; look there. macOS said: late trouble"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newAppFix(t)
			p := f.part("one", "k1", "com.acme.foo")
			f.h.mover = c.mover
			res, _ := f.run(false, p)
			r := only(t, res)
			want(t, r, Failed, c.reason)
			if r.Detail != c.text {
				t.Errorf("detail %q", r.Detail)
			}
		})
	}
}

func TestAFileOfASetThatMovedAllTheSameIsNotCalledStillInPlace(t *testing.T) {
	x := newBX(t)
	x.moveAt = func(_ int, p string) error {
		if _, err := trash.Default().Move(p); err != nil {
			t.Error(err)
		}
		return errors.New("late trouble")
	}
	r := x.run(false)
	want(t, r, Failed, ReasonChangedDuringTrash)
	if !strings.Contains(r.Detail, "History-shm"+TextChangedOnTheWay) || !strings.Contains(r.Detail, "late trouble") ||
		strings.Contains(r.Detail, "still in place: History-shm") {
		t.Errorf("detail %q", r.Detail)
	}
}

func TestAPartOfABundleThatWasGoneSaysSo(t *testing.T) {
	f := newAppFix(t)
	b := f.bundle("Foo", "k1", "com.acme.foo")
	p := f.part("one", "k1", "com.acme.foo")
	if err := removeAll(b.Path); err != nil {
		t.Fatal(err)
	}
	res, _ := f.run(false, p, b)
	m := byID(res)
	want(t, m["Foo"], Skipped, ReasonGone)
	if m["one"].Detail != DetailAppGone {
		t.Errorf("detail %q", m["one"].Detail)
	}
}

func TestADeleteThatStaysIncompleteSaysWhy(t *testing.T) {
	home := fakeHome(t)
	put(t, home+"/Library/Caches/c1/f", "f")
	lock(t, home+"/Library/Caches/c1/f")
	it := scanAll(t, home)["Library/Caches/c1"]
	res, _, _ := newHarness(t).run(accept(it), false)
	r := only(t, res)
	want(t, r, Failed, ReasonIncomplete)
	if !strings.Contains(r.Detail, "entries are left at "+it.Path) || !strings.Contains(r.Detail, "f: ") {
		t.Errorf("detail %q", r.Detail)
	}
}

func TestNoPermissionIsResetAfterTheBundlesLineFailed(t *testing.T) {
	f := newQFix(t)
	f.running = false
	b, parts, _ := f.app("Foo", "k1", "com.acme.foo", "foo.data")
	sp := settingsOf("k1", "Foo", "com.acme.foo", b.Item.Path, "kTCCServiceCamera")
	f.holds(b.Item.Path, "com.acme.foo", "kTCCServiceCamera")
	failed := false
	f.h.logErr = func(int) error {
		if failed || f.tr.count("trash:Foo.app") == 0 {
			return nil
		}
		failed = true
		return errors.New("disk full")
	}
	_, _, err := f.run(false, f.settingsOnly(sp, append(parts, b)...))
	if err == nil || !failed {
		t.Fatalf("err %v, failed %v", err, failed)
	}
	if len(f.perms.resets) != 0 {
		t.Errorf("resets %v", f.perms.resets)
	}
	if len(f.setRep) != 1 || f.setRep[0].Detail != DetailSettingsStopped {
		t.Errorf("reports %+v", f.setRep)
	}
}

func TestResetOfEverythingCutOffByTheLogIsReported(t *testing.T) {
	f := newQFix(t)
	f.running = false
	b, parts, _ := f.app("Foo", "k1", "com.acme.foo", "foo.data")
	sp := settingsOf("k1", "Foo", "com.acme.foo", b.Item.Path, "kTCCServiceCamera")
	sp.ResetAll = true
	f.holds(b.Item.Path, "com.acme.foo", "kTCCServiceCamera")
	f.perms.resErr = perms.ErrLog
	f.run(false, f.settingsOnly(sp, append(parts, b)...))
	if f.perms.allCalls != 0 || len(f.setRep) != 1 {
		t.Fatalf("all %d, reports %+v", f.perms.allCalls, f.setRep)
	}
	got := f.setRep[0].Resets
	if last := got[len(got)-1]; last.State != "failed" || last.Reason != ReasonLogFailed || last.Detail != DetailSettingsStopped {
		t.Errorf("resets %+v", got)
	}
}

func TestATryAgainThatWorksLeavesNoTraceOfTheFailedStop(t *testing.T) {
	f := newQFix(t)
	f.followOwners("com.acme.foo")
	b, parts, qp := f.app("Foo", "k1", "com.acme.foo", "foo.data")
	qp.Jobs = []plan.JobFact{{Label: "agent", Loaded: startup.Yes}}
	f.jobs.rows = []startup.Row{{ID: "r1", Domain: "gui", Match: startup.MatchProgram, Label: "agent", App: "com.acme.foo",
		AppPath: b.Item.Path, Loaded: startup.Yes, LoadedFrom: b.Item.Path + "/a.plist"}}
	stops := 0
	f.jobs.stop = func(row startup.Row) startup.StopResult {
		if stops++; stops == 1 {
			return startup.StopResult{State: startup.ResultFailed, Reason: startup.ReasonStopFailed, Label: row.Label}
		}
		return startup.StopResult{State: startup.ResultDone, Label: row.Label, Ran: true}
	}
	f.apps.clears = [][]memory.SetMember{{f.member("Helper", false)}, nil}
	f.dec.answers = []Decision{DecisionTryAgain}
	f.mustRun(false, f.plan([]plan.QuitPlan{qp}, nil, append(parts, b)...))
	if len(f.reports) != 1 {
		t.Fatalf("reports %+v", f.reports)
	}
	q := f.reports[0]
	if q.State != "quit" || q.Reason != "" || len(q.Jobs) != 1 || len(q.Running) != 0 {
		t.Errorf("report %+v", q)
	}
}

func TestAnAppFoundGoneHasItsJobsStopped(t *testing.T) {
	f := newQFix(t)
	f.running = false
	b, parts, qp := f.app("Foo", "k1", "com.acme.foo", "foo.data")
	qp.Jobs = []plan.JobFact{{Label: "agent", Loaded: startup.Yes}}
	f.jobs.rows = []startup.Row{{ID: "r1", Domain: "gui", Match: startup.MatchProgram, Label: "agent", App: "com.acme.foo",
		AppPath: b.Item.Path, Loaded: startup.Yes, LoadedFrom: b.Item.Path + "/a.plist"}}
	f.apps.quits = []memory.UninstallResult{{State: memory.StateGone}}
	f.mustRun(false, f.plan([]plan.QuitPlan{qp}, nil, append(parts, b)...))
	if len(f.jobs.stops) == 0 || f.jobs.stops[0] != "agent" || len(f.reports) != 1 || f.reports[0].State != "gone" {
		t.Errorf("stops %v, reports %+v", f.jobs.stops, f.reports)
	}
}

func TestTheLastListsPlaceIsKeptWhenItsLineFails(t *testing.T) {
	x := newRX(t)
	var it = x.items[0]
	for _, i := range x.items {
		if len(i.Members) == 2 {
			it = i
		}
	}
	x.h.logErr = func(n int) error {
		if n == 2 {
			return errors.New("disk full")
		}
		return nil
	}
	res, _, err := x.h.run(accept(it), false)
	if err == nil {
		t.Fatal("no error")
	}
	r := only(t, res)
	want(t, r, Trashed, "")
	if !strings.Contains(r.Detail, "the log could not be written, ") || !strings.Contains(r.Detail, ".sfl") || !strings.Contains(r.Detail, " is at /") {
		t.Errorf("detail %q", r.Detail)
	}
}

func TestNoCommandStartsWhenTheAskedLineFails(t *testing.T) {
	h := newCmdHarness(t, "5s")
	it := h.walked()
	h.logErr = func(int) error { return errors.New("disk full") }
	res, _, err := h.run(acceptCmd(it), false)
	if err == nil {
		t.Fatal("no error")
	}
	want(t, only(t, res), Skipped, ReasonLogFailed)
	if len(h.f.Removes()) != 0 || !exists(it.Path) {
		t.Error("the command ran")
	}
}

func TestADryRunOfACommandCountsAnOwnerThatWouldBeQuit(t *testing.T) {
	h := newCmdHarness(t, "5s")
	p := h.f.Mkdir(h.f.Home + "/Library/Caches/ftowned")
	h.f.Target(p)
	h.f.Where(p)
	it := h.f.Item(cmdtest.Owned, p, "")
	const app = "com.example.app"
	h.ownerRun[app] = true
	pl := acceptCmd(it)
	pl.QuitOwners = []string{app}
	pl.Accepted[0].QuitOwners = []string{app}
	pl.OwnerQuits = []plan.OwnerQuit{{BundleID: app, Name: "Srv", Items: 1}}
	var got []Result
	if _, err := h.executor().RunWith(context.Background(), pl, Restated{QuitOwners: pl.QuitOwners}, true,
		func(r Result) { got = append(got, r) }); err != nil {
		t.Fatal(err)
	}
	want(t, only(t, got), Deleted, "")
}

// cancelsAndBreaks ends the run's context after a stop, and then the move fails.
type cancelsAndBreaks struct{ cancelsAfterStop }

func (f *cancelsAndBreaks) MoveBundle(context.Context, root.BundleRequest) (root.MoveResult, error) {
	return root.MoveResult{}, errors.New("disk broke")
}

func TestTheCauseOfAFailedRootMoveSurvivesACancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := &cancelsAndBreaks{cancelsAfterStop{runningApp: runningApp{running: true}, cancel: cancel}}
	zb := rootAppBundle("zb", "Zoom", "us.zoom.xos", "k1", "us.zoom.ZoomDaemon")
	var logged []records.Record
	var got []Result
	if _, err := rootAppExec(t, m, &logged).Run(ctx, trashPlan(zb), false, func(r Result) { got = append(got, r) }); err != nil {
		t.Fatal(err)
	}
	r := only(t, got)
	if r.Reason == ReasonCancelled || !strings.Contains(r.Detail, "disk broke") {
		t.Errorf("%+v", r)
	}
}
