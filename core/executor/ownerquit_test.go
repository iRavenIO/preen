//go:build preentest

package executor

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iRavenIO/preen/core/memory"
	"github.com/iRavenIO/preen/core/plan"
	"github.com/iRavenIO/preen/core/records"
	"github.com/iRavenIO/preen/core/trash"
)

const (
	oqID   = "com.x.foo"
	oqPath = "/Applications/Foo.app"
)

// oqFix is a qfix with an owner the plan quits and two items that wait on it.
type oqFix struct {
	*qfix
	reports  []OwnerReport
	reopened []string
	reopenFn func(ctx context.Context, path, id string) error
	noReopen bool
	items    []plan.Accepted
}

func newOQFix(t *testing.T) *oqFix {
	t.Helper()
	f := &oqFix{qfix: newQFix(t)}
	f.followOwners(oqID)
	inner := f.h.tweak
	f.h.tweak = func(d *Deps) {
		inner(d)
		d.OnOwner = func(o OwnerReport) { f.reports = append(f.reports, o) }
		if !f.noReopen {
			d.Reopen = func(ctx context.Context, path, id string) error {
				f.tr.add("reopen:%s", id)
				if ctx.Err() != nil {
					return errors.New("reopen got a dead context")
				}
				f.reopened = append(f.reopened, path)
				if f.reopenFn != nil {
					return f.reopenFn(ctx, path, id)
				}
				return nil
			}
		}
	}
	for _, n := range []string{"P1", "P2"} {
		it := f.part(n, "k", oqID)
		f.items = append(f.items, plan.Accepted{Item: it, Action: plan.ActionTrash, QuitOwners: []string{oqID}})
	}
	return f
}

func (f *oqFix) plan() *plan.Plan {
	p := &plan.Plan{ID: "plan-1", Accepted: plan.RunOrder(f.items), QuitOwners: []string{oqID}}
	p.OwnerQuits = []plan.OwnerQuit{{BundleID: oqID, Name: "Foo", BundlePath: oqPath, Items: len(f.items)}}
	return p
}

func (f *oqFix) runWith(p *plan.Plan, dry bool) ([]Result, Summary, error) {
	return f.runCtx(context.Background(), p, dry)
}

func (f *oqFix) runCtx(ctx context.Context, p *plan.Plan, dry bool) ([]Result, Summary, error) {
	var got []Result
	sum, err := f.h.executor().RunWith(ctx, p, Restated{QuitOwners: p.QuitOwners}, dry, func(r Result) { got = append(got, r) })
	return got, sum, err
}

func (f *oqFix) states(phase string) []string {
	var out []string
	for _, r := range f.reports {
		if r.Phase == phase {
			out = append(out, r.State)
		}
	}
	return out
}

func (f *oqFix) wantStates(phase string, want ...string) {
	f.t.Helper()
	got := f.states(phase)
	if len(got) != len(want) {
		f.t.Fatalf("%s states = %v, want %v", phase, got, want)
	}
	for i := range got {
		if got[i] != want[i] {
			f.t.Fatalf("%s states = %v, want %v", phase, got, want)
		}
	}
}

func (f *oqFix) allSkipped(rs []Result, reason string) {
	f.t.Helper()
	if len(rs) != len(f.items) {
		f.t.Fatalf("got %d results: %+v", len(rs), rs)
	}
	for _, r := range rs {
		want(f.t, r, Skipped, reason)
	}
}

func (f *oqFix) noForce() {
	f.t.Helper()
	if f.apps.nForce != 0 || f.tr.count("force:") != 0 {
		f.t.Errorf("Force was called %d times", f.apps.nForce)
	}
}

func TestOwnerQuitQuitsCleansReopens(t *testing.T) {
	f := newOQFix(t)
	rs, _, err := f.runWith(f.plan(), false)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rs {
		want(t, r, Trashed, "")
	}
	ask, first, last, re := f.tr.index("ask:"), f.tr.index("trash:"), -1, f.tr.index("reopen:")
	for i, s := range f.tr.steps {
		if len(s) > 6 && s[:6] == "trash:" {
			last = i
		}
	}
	if ask < 0 || ask > first || re < last || last < 0 {
		t.Errorf("order wrong: %v", f.tr.steps)
	}
	f.wantStates("quit", "quit")
	f.wantStates("reopen", "opened")
	if len(f.reopened) != 1 || f.reopened[0] != oqPath {
		t.Errorf("reopened %v", f.reopened)
	}
	f.noForce()
}

func TestOwnerQuitStillOpenKeepsItems(t *testing.T) {
	f := newOQFix(t)
	f.apps.quits = []memory.UninstallResult{{State: memory.StateStillRunning, MainRunning: true,
		Applications: []memory.Result{{Name: "Foo", State: memory.StateStillRunning}}}}
	rs, _, err := f.runWith(f.plan(), false)
	if err != nil {
		t.Fatal(err)
	}
	f.allSkipped(rs, ReasonOwnerRunning)
	f.wantStates("quit", "still-open")
	f.wantStates("reopen")
	if f.tr.count("reopen:") != 0 {
		t.Error("Reopen was called")
	}
	f.noForce()
}

func TestOwnerQuitWaitClearLeftKeepsItems(t *testing.T) {
	f := newOQFix(t)
	f.apps.onGone = nil // the app is still there after the wait
	f.apps.clears = [][]memory.SetMember{{f.member("Foo", true)}}
	rs, _, err := f.runWith(f.plan(), false)
	if err != nil {
		t.Fatal(err)
	}
	f.wantStates("quit", "still-open")
	f.allSkipped(rs, ReasonOwnerRunning)
	// The app's own program ended at our request, so it is opened again.
	f.wantStates("reopen", "opened")
}

func TestOwnerQuitGoneNoReopen(t *testing.T) {
	f := newOQFix(t)
	f.apps.quits = []memory.UninstallResult{{State: memory.StateGone}}
	f.running = false
	rs, _, err := f.runWith(f.plan(), false)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rs {
		want(t, r, Trashed, "")
	}
	f.wantStates("quit", "gone")
	f.wantStates("reopen")
	if f.tr.count("reopen:") != 0 {
		t.Error("Reopen was called")
	}
	f.noForce()
}

func TestOwnerQuitOtherCopyNotSent(t *testing.T) {
	f := newOQFix(t)
	m := f.member("Foo", true)
	m.BundlePath = "/Users/x/Other/Foo.app"
	f.apps.members = []memory.SetMember{m}
	rs, _, err := f.runWith(f.plan(), false)
	if err != nil {
		t.Fatal(err)
	}
	f.wantStates("quit", "not-sent")
	if f.reports[0].Detail == "" {
		t.Error("no detail")
	}
	if len(f.apps.acceptWhy) != 1 || f.apps.acceptWhy[0] != "another copy of the app runs" {
		t.Errorf("accept said %v", f.apps.acceptWhy)
	}
	f.allSkipped(rs, ReasonOwnerRunning)
	if f.tr.count("reopen:") != 0 {
		t.Error("Reopen was called")
	}
	f.noForce()
}

func TestOwnerQuitReopensAfterFailedItem(t *testing.T) {
	f := newOQFix(t)
	f.h.mover = traceMover{tr: f.tr, inner: trash.Default(), fail: "P1"}
	rs, _, err := f.runWith(f.plan(), false)
	if err != nil {
		t.Fatal(err)
	}
	failed := 0
	for _, r := range rs {
		if r.State == Failed {
			failed++
		}
	}
	if failed == 0 {
		t.Fatalf("no item failed: %+v", rs)
	}
	f.wantStates("reopen", "opened")
}

// cancelMover cancels the run after its first move.
type cancelMover struct {
	tr     *tracer
	inner  trash.Mover
	cancel func()
}

func (m cancelMover) Move(p string) (string, error) {
	m.tr.add("trash:%s", filepath.Base(p))
	out, err := m.inner.Move(p)
	m.cancel()
	return out, err
}

func TestOwnerQuitReopensAfterCancel(t *testing.T) {
	f := newOQFix(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	f.h.mover = cancelMover{tr: f.tr, inner: trash.Default(), cancel: cancel}
	rs, _, err := f.runCtx(ctx, f.plan(), false)
	if err != nil {
		t.Fatal(err)
	}
	cancelled := 0
	for _, r := range rs {
		if r.Reason == ReasonCancelled {
			cancelled++
		}
	}
	if cancelled == 0 {
		t.Fatalf("nothing was cancelled: %+v", rs)
	}
	f.wantStates("reopen", "opened")
}

func TestOwnerQuitReopensAfterPanic(t *testing.T) {
	f := newOQFix(t)
	f.h.mover = panicMover{}
	func() {
		defer func() {
			if recover() == nil {
				t.Error("the panic did not leave run")
			}
		}()
		_, _, _ = f.runWith(f.plan(), false)
	}()
	f.wantStates("reopen", "opened")
}

func TestOwnerQuitReopenNotSame(t *testing.T) {
	f := newOQFix(t)
	f.reopenFn = func(context.Context, string, string) error { return memory.ErrReopenNotSame }
	if _, _, err := f.runWith(f.plan(), false); err != nil {
		t.Fatal(err)
	}
	f.wantStates("reopen", "failed")
	last := f.reports[len(f.reports)-1]
	if last.Detail != "the app at that place is not the one that was quit" {
		t.Errorf("detail %q", last.Detail)
	}
}

func TestOwnerQuitReopenOtherError(t *testing.T) {
	f := newOQFix(t)
	f.reopenFn = func(context.Context, string, string) error { return memory.ErrReopenFailed }
	if _, _, err := f.runWith(f.plan(), false); err != nil {
		t.Fatal(err)
	}
	f.wantStates("reopen", "failed")
	if d := f.reports[len(f.reports)-1].Detail; d != memory.ErrReopenFailed.Error() {
		t.Errorf("detail %q", d)
	}
}

func TestOwnerQuitNoReopenFunc(t *testing.T) {
	f := newOQFix(t)
	f.noReopen = true
	if _, _, err := f.runWith(f.plan(), false); err != nil {
		t.Fatal(err)
	}
	f.wantStates("reopen", "failed")
	if d := f.reports[len(f.reports)-1].Detail; d != "this engine cannot open apps" {
		t.Errorf("detail %q", d)
	}
}

func TestOwnerQuitNeverForces(t *testing.T) {
	f := newOQFix(t)
	f.apps.quits = []memory.UninstallResult{{State: memory.StateStillRunning}}
	f.apps.forceErr = errors.New("must not be called")
	if _, _, err := f.runWith(f.plan(), false); err != nil {
		t.Fatal(err)
	}
	f.noForce()
}

func TestOwnerQuitDryRun(t *testing.T) {
	f := newOQFix(t)
	rs, _, err := f.runWith(f.plan(), true)
	if err != nil {
		t.Fatal(err)
	}
	if f.apps.nQuit != 0 || f.tr.count("reopen:") != 0 {
		t.Errorf("dry run asked: %v", f.tr.steps)
	}
	f.wantStates("quit", "would-quit")
	f.wantStates("reopen")
	for _, r := range rs {
		if r.State == Skipped || r.State == Failed {
			t.Errorf("item %s: %s %s", r.ItemID, r.State, r.Reason)
		}
	}
	if f.tr.count("trash:") != 0 {
		t.Errorf("dry run moved: %v", f.tr.steps)
	}
	f.noForce()
}

func TestOwnerQuitRestatedMismatch(t *testing.T) {
	f := newOQFix(t)
	p := f.plan()
	_, err := f.h.executor().RunWith(context.Background(), p, Restated{}, false, func(Result) {})
	if !errors.Is(err, ErrQuitMismatch) {
		t.Fatalf("err = %v", err)
	}
	if f.apps.nQuit != 0 || f.tr.count("trash:") != 0 {
		t.Errorf("something ran: %v", f.tr.steps)
	}
	if err := CheckRestated(p, Restated{QuitOwners: []string{oqID}}); err != nil {
		t.Errorf("equal sets refused: %v", err)
	}
}

func TestOwnerQuitAbsentRunUnchanged(t *testing.T) {
	f := newOQFix(t)
	p := f.plan()
	p.OwnerQuits, p.QuitOwners = nil, nil
	for i := range f.items {
		f.items[i].QuitOwners = nil
	}
	p.Accepted = plan.RunOrder(f.items)
	f.running = false
	rs, _, err := f.h.runCtx(context.Background(), p, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rs {
		want(t, r, Trashed, "")
	}
	if len(f.reports) != 0 || f.apps.nQuit != 0 || f.tr.count("reopen:") != 0 {
		t.Errorf("owner path ran: %v %v", f.reports, f.tr.steps)
	}
}

const oq2ID = "com.x.bar"

// twoOwners adds a second owner quit to the plan.
func twoOwners(p *plan.Plan) {
	p.QuitOwners = append(p.QuitOwners, oq2ID)
	p.OwnerQuits = append(p.OwnerQuits, plan.OwnerQuit{BundleID: oq2ID, Name: "Bar", BundlePath: "/Applications/Bar.app", Items: 1})
}

func TestOwnerQuitHelpersStillEndingReopens(t *testing.T) {
	f := newOQFix(t)
	f.apps.quits = []memory.UninstallResult{{
		State:        memory.StateStillRunning,
		MainRunning:  false,
		Applications: []memory.Result{{Name: "Foo", State: memory.StateQuit}},
	}}
	f.running = false
	if _, _, err := f.runWith(f.plan(), false); err != nil {
		t.Fatal(err)
	}
	if f.apps.nClear != 1 {
		t.Errorf("WaitClear called %d times", f.apps.nClear)
	}
	f.wantStates("quit", "quit")
	f.wantStates("reopen", "opened")
	f.noForce()

	// The helpers stay: the report says still-open, the app is opened all the same.
	g := newOQFix(t)
	g.apps.quits = f.apps.quits
	g.apps.clears = [][]memory.SetMember{{g.member("Helper", false)}}
	if _, _, err := g.runWith(g.plan(), false); err != nil {
		t.Fatal(err)
	}
	g.wantStates("quit", "still-open")
	g.wantStates("reopen", "opened")

	// The main program stays: nothing was quit, nothing is opened.
	h := newOQFix(t)
	h.apps.quits = []memory.UninstallResult{{
		State:        memory.StateStillRunning,
		MainRunning:  true,
		Applications: []memory.Result{{Name: "Foo", State: memory.StateStillRunning}},
	}}
	if _, _, err := h.runWith(h.plan(), false); err != nil {
		t.Fatal(err)
	}
	h.wantStates("quit", "still-open")
	h.wantStates("reopen")
	if h.apps.nClear != 0 {
		t.Error("WaitClear called with the main program running")
	}
}

func TestOwnerQuitStopDuringWaitReopens(t *testing.T) {
	cancelled := func(mainState string) []memory.UninstallResult {
		return []memory.UninstallResult{{
			State:        memory.StateFailed,
			Reason:       memory.ReasonCancelled,
			Applications: []memory.Result{{Name: "Foo", State: mainState}},
		}}
	}
	f := newOQFix(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	f.apps.onCancel = cancel
	f.apps.quits = cancelled(memory.StateQuit)
	if _, _, err := f.runCtx(ctx, f.plan(), false); err != nil {
		t.Fatal(err)
	}
	f.wantStates("quit", "quit")
	f.wantStates("reopen", "opened")

	g := newOQFix(t)
	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()
	g.apps.onCancel = cancel2
	g.apps.quits = cancelled(memory.StateFailed)
	if _, _, err := g.runCtx(ctx2, g.plan(), false); err != nil {
		t.Fatal(err)
	}
	g.wantStates("quit", "still-open")
	g.wantStates("reopen")
}

func TestOwnerQuitLogErrorStopsRun(t *testing.T) {
	f := newOQFix(t)
	f.apps.quitErr = fmt.Errorf("%w: disk full", memory.ErrLog)
	f.apps.quits = []memory.UninstallResult{{
		State:        memory.StateQuit,
		Applications: []memory.Result{{Name: "Foo", State: memory.StateQuit}},
	}}
	p := f.plan()
	twoOwners(p)
	rs, _, err := f.runWith(p, false)
	if !errors.Is(err, memory.ErrLog) {
		t.Fatalf("err = %v", err)
	}
	if f.apps.nQuit != 1 {
		t.Errorf("Quit called %d times", f.apps.nQuit)
	}
	f.wantStates("quit", "still-open", "not-sent")
	f.wantStates("reopen", "opened")
	f.allSkipped(rs, ReasonLogFailed)
}

func TestOwnerQuitSkippedAfterLogFailure(t *testing.T) {
	f := newOQFix(t)
	f.followOwners("com.acme.foo")
	b, parts, qp := f.app("Foo", "k1", "com.acme.foo", "foo.data")
	f.led.failOn = "quit-asked"
	p := f.plan()
	p.Accepted = plan.RunOrder(append(append([]plan.Accepted{}, f.items...), append(parts, b)...))
	p.Quits = []plan.QuitPlan{qp}
	p.QuitApps = []string{"k1"}
	_, err := f.h.executor().RunWith(context.Background(), p, Restated{QuitApps: p.QuitApps, QuitOwners: p.QuitOwners}, false, func(Result) {})
	if err == nil {
		t.Fatal("no error")
	}
	f.wantStates("quit", "not-sent")
	if f.reports[0].Detail != "the operations log could not be written" {
		t.Errorf("detail %q", f.reports[0].Detail)
	}
	if f.apps.nQuit != 1 {
		t.Errorf("Quit called %d times: the owner was asked", f.apps.nQuit)
	}
	f.wantStates("reopen")
}

func TestOwnerQuitLoginItemAccepted(t *testing.T) {
	f := newOQFix(t)
	m := f.member("Foo Helper", false)
	m.BundlePath = oqPath + "/Contents/Library/LoginItems/Helper.app"
	main := f.member("Foo", true)
	main.BundlePath = oqPath
	f.apps.members = []memory.SetMember{main, m}
	if _, _, err := f.runWith(f.plan(), false); err != nil {
		t.Fatal(err)
	}
	f.wantStates("quit", "quit")
	for _, ok := range f.apps.accepted {
		if !ok {
			t.Errorf("accept said %v %v", f.apps.accepted, f.apps.acceptWhy)
		}
	}
}

func TestOwnerQuitOutsideBundleRefused(t *testing.T) {
	for _, path := range []string{oqPath + "2", "/Applications", "/Users/x/Foo.app/Contents/Library/LoginItems/H.app", ""} {
		f := newOQFix(t)
		m := f.member("Foo", true)
		m.BundlePath = path
		f.apps.members = []memory.SetMember{m}
		if _, _, err := f.runWith(f.plan(), false); err != nil {
			t.Fatal(err)
		}
		f.wantStates("quit", "not-sent")
		f.wantStates("reopen")
	}
}

func TestOwnerQuitReopenRegisteredBeforePhase(t *testing.T) {
	f := newOQFix(t)
	p := f.plan()
	twoOwners(p)
	f.apps.onCancel = func() {
		if f.apps.nQuit == 2 {
			panic("second quit blew up")
		}
	}
	func() {
		defer func() {
			if recover() == nil {
				t.Error("the panic did not leave run")
			}
		}()
		_, _, _ = f.runWith(p, false)
	}()
	f.wantStates("reopen", "opened")
	if len(f.reopened) != 1 || f.reopened[0] != oqPath {
		t.Errorf("reopened %v", f.reopened)
	}
}

func TestOwnerQuitIdentityChangeNotSent(t *testing.T) {
	for _, why := range []string{"process 100 started at another time", "process 100 runs another program", "the system's application is not the process that was checked"} {
		f := newOQFix(t)
		f.apps.quits = []memory.UninstallResult{{State: memory.StateRefused, Reason: memory.ReasonChanged, Detail: why}}
		rs, _, err := f.runWith(f.plan(), false)
		if err != nil {
			t.Fatal(err)
		}
		f.wantStates("quit", "not-sent")
		if f.reports[0].Detail != why {
			t.Errorf("detail %q", f.reports[0].Detail)
		}
		f.wantStates("reopen")
		f.allSkipped(rs, ReasonOwnerRunning)
	}
}

func TestRunRefusesOwnerQuits(t *testing.T) {
	for name, edit := range map[string]func(p *plan.Plan){
		"quit owners": func(p *plan.Plan) { p.OwnerQuits = nil },
		"owner quits": func(p *plan.Plan) { p.QuitOwners = nil },
	} {
		f := newOQFix(t)
		p := f.plan()
		edit(p)
		_, err := f.h.executor().Run(context.Background(), p, false, func(Result) {})
		if !errors.Is(err, ErrRestatedRequired) {
			t.Errorf("%s: err = %v", name, err)
		}
		if f.apps.nQuit != 0 || f.tr.count("trash:") != 0 {
			t.Errorf("%s: something ran: %v", name, f.tr.steps)
		}
	}
}

func TestRootExecutorRefusesOwnerQuits(t *testing.T) {
	var logged []records.Record
	p := trashPlan(rootAppBundle("zb", "Zoom", "us.zoom.xos", "k1"))
	p.OwnerQuits = []plan.OwnerQuit{{BundleID: oqID, Name: "Foo", BundlePath: oqPath}}
	_, err := rootExec(t, &fakeRootMover{}, &logged).RunWith(context.Background(), p, Restated{}, true, nil)
	if err == nil || !strings.Contains(err.Error(), "takes no owner quits") {
		t.Fatalf("err = %v", err)
	}
}

func TestOwnerQuitLogsViaClean(t *testing.T) {
	f := newOQFix(t)
	if _, _, err := f.runWith(f.plan(), false); err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, q := range f.led.quits {
		if q.Via == records.ViaReopen {
			continue
		}
		n++
		if q.Via != records.ViaClean || q.AppKey != "" || q.Plan != "plan-1" {
			t.Errorf("quit line = %+v, want via clean, no app key, plan-1", q)
		}
	}
	if n == 0 {
		t.Error("no quit line was written")
	}
}

func TestOwnerReopenLogged(t *testing.T) {
	last := func(f *oqFix) records.QuitRecord {
		t.Helper()
		if len(f.led.quits) == 0 {
			t.Fatal("no lines")
		}
		return f.led.quits[len(f.led.quits)-1]
	}
	t.Run("opened", func(t *testing.T) {
		f := newOQFix(t)
		if _, _, err := f.runWith(f.plan(), false); err != nil {
			t.Fatal(err)
		}
		q := last(f)
		if q.Via != records.ViaReopen || q.State != records.QuitOpened || q.Plan != "plan-1" || q.BundleID != oqID || q.Name != "Foo" {
			t.Errorf("reopen line = %+v", q)
		}
	})
	t.Run("failed", func(t *testing.T) {
		f := newOQFix(t)
		f.reopenFn = func(context.Context, string, string) error { return errors.New("no way") }
		if _, _, err := f.runWith(f.plan(), false); err != nil {
			t.Fatal(err)
		}
		q := last(f)
		if q.Via != records.ViaReopen || q.State != records.QuitFailed || q.Detail != "no way" {
			t.Errorf("reopen line = %+v", q)
		}
	})
	t.Run("log failure is reported and does not stop the others", func(t *testing.T) {
		f := newOQFix(t)
		inner := f.h.tweak
		f.h.tweak = func(d *Deps) {
			inner(d)
			d.OnOwner = nil
		}
		f.led.failOn = "quit-opened"
		_, _, err := f.runWith(f.plan(), false)
		if err == nil || !errors.Is(err, memory.ErrLog) && !strings.Contains(err.Error(), "log") {
			t.Errorf("err = %v, want a log error", err)
		}
		if len(f.reopened) != 1 {
			t.Errorf("reopened %v", f.reopened)
		}
	})
}

func TestOwnerQuitLoginItemQuitDoesNotReopen(t *testing.T) {
	// The main program ended before the run. Only a login item of the app was
	// asked, and it quit: the app is not opened again.
	f := newOQFix(t)
	f.apps.quits = []memory.UninstallResult{{
		State:        memory.StateStillRunning,
		MainRunning:  false,
		Applications: []memory.Result{{Name: "Foo Helper", BundleID: oqID + ".helper", State: memory.StateQuit}},
	}}
	f.running = false
	if _, _, err := f.runWith(f.plan(), false); err != nil {
		t.Fatal(err)
	}
	f.wantStates("reopen")
}

// The reopen is noted before the quit is sent and taken out after the reopen.
func TestOwnerQuitNotesTheReopenBeforeTheQuit(t *testing.T) {
	f := newOQFix(t)
	inner := f.h.tweak
	f.h.tweak = func(d *Deps) {
		inner(d)
		d.Owe = func(_, _, id string) error { f.tr.add("owe:%s", id); return nil }
		d.Settle = func(_, id string) error { f.tr.add("settle:%s", id); return nil }
	}
	if _, _, err := f.runWith(f.plan(), false); err != nil {
		t.Fatal(err)
	}
	all := strings.Join(f.tr.steps, " ")
	owe, quit := strings.Index(all, "owe:"), strings.Index(all, "ask:")
	reopen, settle := strings.Index(all, "reopen:"), strings.Index(all, "settle:")
	if owe < 0 || quit < owe || reopen < quit || settle < reopen {
		t.Fatalf("%s", all)
	}
}

// A note that cannot be written does not stop the clean; the report says so.
func TestOwnerQuitCleansWhenTheNoteCannotBeWritten(t *testing.T) {
	f := newOQFix(t)
	inner := f.h.tweak
	f.h.tweak = func(d *Deps) {
		inner(d)
		d.Owe = func(_, _, _ string) error { return errors.New("disk full") }
	}
	if _, _, err := f.runWith(f.plan(), false); err != nil {
		t.Fatal(err)
	}
	all := strings.Join(f.tr.steps, " ")
	if !strings.Contains(all, "ask:") || !strings.Contains(all, "trash:P1") || len(f.reopened) != 1 {
		t.Fatalf("%s", all)
	}
	said := false
	for _, r := range f.reports {
		said = said || strings.Contains(r.Detail, NotNoted)
	}
	if !said {
		t.Fatalf("%+v", f.reports)
	}
}

// The whole app may end with only a login item asked. It was not open, so it is
// not opened.
func TestOwnerQuitAllGoneAfterALoginItemDoesNotReopen(t *testing.T) {
	f := newOQFix(t)
	f.apps.quits = []memory.UninstallResult{{
		State:        memory.StateQuit,
		Applications: []memory.Result{{Name: "Foo Helper", BundleID: oqID + ".helper", State: memory.StateQuit}},
	}}
	f.running = false
	if _, _, err := f.runWith(f.plan(), false); err != nil {
		t.Fatal(err)
	}
	if len(f.reopened) != 0 {
		t.Errorf("reopened %v", f.reopened)
	}
}
