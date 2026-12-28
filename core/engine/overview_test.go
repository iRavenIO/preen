//go:build preentest

package engine

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/apps"
	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/executor"
	"github.com/iRavenIO/preen/core/memory"
	"github.com/iRavenIO/preen/core/overview"
	"github.com/iRavenIO/preen/core/owner"
	"github.com/iRavenIO/preen/core/plan"
	"github.com/iRavenIO/preen/core/records"
	"github.com/iRavenIO/preen/core/scanner"
	"github.com/iRavenIO/preen/core/startup"
)

var ovSteps = []string{"cleanup", "developer", "virtual-machines", "ai-models", "applications", "memory", "startup"}

// ovEnv is an engine on a fake home and a fake Mac: some caches, a Developer
// folder and a model, a memory reading, and a startup list with working,
// broken and locked items. Nothing here reads the real Mac.
type ovEnv struct {
	t    *testing.T
	home string
	sim  *StartupSim
	e    *Engine
}

func noList(context.Context, catalogue.Tool, string) ([]owner.Record, error) { return nil, nil }

func newOvEnv(t *testing.T, mod func(*seams)) *ovEnv {
	t.Helper()
	home := fakeHome(t)
	sim := NewStartupSim(t, home)
	installMemMac(t, false)
	put(t, filepath.Join(home, "Library/Caches/Plain/data"), "0123456789")
	put(t, filepath.Join(home, "Library/Caches/com.acme.foo/data"), "0123456789")
	put(t, filepath.Join(home, "Library/Logs/app.log"), "log")
	put(t, filepath.Join(home, "Library/Developer/Xcode/DerivedData/Proj-abc/Build/x"), "build")
	put(t, filepath.Join(home, ".cache/huggingface/hub/models--a--b/blobs/x"), "model")
	sim.App("Foo", "com.acme.foo")
	sim.Agent("com.example.alpha", true, 812, false)                                  // working
	sim.AgentRunning("com.example.gone1", "/usr/local/bin/missing1", false, 0, false) // broken, removable
	sim.AgentRunning("com.example.gone2", "/usr/local/bin/missing2", false, 0, false) // broken, removable
	sim.AllUsersAgent("com.example.sys1", false, 0)                                   // working, all users
	sim.Agent("com.apple.thing", true, 901, false)                                    // Apple: locked
	f := newFakes()
	s := f.seams()
	s.list = noList
	if mod != nil {
		mod(&s)
	}
	e, err := build(Options{RecordsDir: filepath.Join(home, "records")}, s)
	if err != nil {
		t.Fatal(err)
	}
	return &ovEnv{t: t, home: home, sim: sim, e: e}
}

// stepEvents records the step events of one Overview.
type stepEvents struct {
	mu   sync.Mutex
	recs []scanner.StepRecord
	figs map[string]overview.Figures // of the end event of each step
}

func (s *stepEvents) add(r scanner.StepRecord, f overview.Figures) {
	s.mu.Lock()
	s.recs = append(s.recs, r)
	if r.State.Ended() {
		if s.figs == nil {
			s.figs = map[string]overview.Figures{}
		}
		s.figs[r.ID] = f
	}
	s.mu.Unlock()
}

func (s *stepEvents) ends() map[string]int {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := map[string]int{}
	for _, r := range s.recs {
		if r.State.Ended() {
			m[r.ID]++
		}
	}
	return m
}

func (o *ovEnv) run(opts OverviewOptions) (*OverviewResult, *stepEvents, error) {
	o.t.Helper()
	ev := &stepEvents{}
	res, err := o.e.Overview(context.Background(), opts, OverviewHooks{Step: ev.add})
	return res, ev, err
}

func (o *ovEnv) mustRun() *OverviewResult {
	o.t.Helper()
	res, _, err := o.run(OverviewOptions{})
	if err != nil {
		o.t.Fatal(err)
	}
	return res
}

func stateOfStep(steps []scanner.StepRecord, id string) scanner.StepState {
	for _, r := range steps {
		if r.ID == id {
			return r.State
		}
	}
	return ""
}

// treeOf lists every file and folder below root except the records folder
// (a dry run of the executor writes its log line there), to see that nothing
// else changed.
func treeOf(t *testing.T, root string) []string {
	t.Helper()
	var out []string
	filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err == nil && !strings.HasPrefix(p, filepath.Join(root, "records")) {
			out = append(out, p)
		}
		return nil
	})
	sort.Strings(out)
	return out
}

// ---- the steps -------------------------------------------------------------------

func TestOverviewRunsEveryStepInOrderAndRemovesNothing(t *testing.T) {
	o := newOvEnv(t, nil)
	before := treeOf(t, o.home)
	res, ev, err := o.run(OverviewOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if res.Cancelled || res.Session == nil || res.Session.State() != scanner.Finished {
		t.Fatalf("result %+v", res)
	}
	// One waiting event for each step first, then running and the end of each in turn.
	type e struct {
		id string
		st scanner.StepState
	}
	var got, want []e
	for _, r := range ev.recs {
		got = append(got, e{r.ID, r.State})
	}
	for _, id := range ovSteps {
		want = append(want, e{id, scanner.StepWaiting})
	}
	for _, id := range ovSteps {
		want = append(want, e{id, scanner.StepRunning}, e{id, scanner.StepDone})
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("events\n got %v\nwant %v", got, want)
	}
	var ids []string
	for _, r := range res.Steps {
		ids = append(ids, r.ID)
		if r.State != scanner.StepDone || r.Ended.IsZero() {
			t.Errorf("step %+v", r)
		}
	}
	if !reflect.DeepEqual(ids, ovSteps) {
		t.Errorf("steps %v", ids)
	}
	s := res.Summary
	if s.Storage.Ready.Items == 0 {
		t.Errorf("nothing ready: %+v", s.Storage.Ready)
	}
	// The end event of each step carries that step's figures, the same as the summary's.
	for _, so := range s.Steps {
		if got := ev.figs[so.ID]; !reflect.DeepEqual(got, so.Figures) {
			t.Errorf("%s: figures of the end event %+v, of the summary %+v", so.ID, got, so.Figures)
		}
	}
	if f := ev.figs["cleanup"].Storage; f == nil || f.Ready.Items == 0 {
		t.Errorf("cleanup figures %+v", ev.figs["cleanup"])
	}
	if f := ev.figs["startup"].Startup; f == nil || f.Removable != 2 {
		t.Errorf("startup figures %+v", ev.figs["startup"])
	}
	if res.Memory == nil || res.Startup == nil || s.Startup.Snapshot != res.Startup.ID || s.Startup.RemovableCount != 2 {
		t.Errorf("memory %v startup %v summary %+v", res.Memory != nil, res.Startup != nil, s.Startup)
	}
	if len(s.Steps) != len(ovSteps) {
		t.Errorf("summary steps %d", len(s.Steps))
	}
	if after := treeOf(t, o.home); !reflect.DeepEqual(before, after) {
		t.Errorf("the home changed:\n before %v\n after %v", before, after)
	}
	if got := logLines(t, o.e); len(got) != 0 {
		t.Errorf("the Overview wrote startup lines: %+v", got)
	}
	// The session is the engine's and can be planned from.
	if _, ok := o.e.Session(res.Session.ID()); !ok {
		t.Error("the session is not registered")
	}
}

// An Overview scan finds what a plain scan of the same modules finds.
func TestOverviewFindsWhatAPlainScanFinds(t *testing.T) {
	o := newOvEnv(t, nil)
	res := o.mustRun()
	plain, err := o.e.Scan(context.Background(), []string{"cleanup", "developer", "virtual-machines", "ai-models", "applications"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	view := func(items []scanner.Item) []scanner.Item {
		out := make([]scanner.Item, len(items))
		for i, it := range items {
			it.ID, it.Session, it.AppKey, it.AppKeys = "", "", "", nil
			out[i] = it
		}
		sort.Slice(out, func(i, j int) bool {
			return out[i].Path+out[i].RuleID+out[i].Part < out[j].Path+out[j].RuleID+out[j].Part
		})
		return out
	}
	if a, b := view(res.Session.Items()), view(plain.Items()); !reflect.DeepEqual(a, b) || len(a) < 5 {
		t.Errorf("items differ (%d and %d)", len(a), len(b))
	}
}

func TestOverviewBusyModuleIsNotScanned(t *testing.T) {
	o := newOvEnv(t, nil)
	o.e.mu.Lock()
	o.e.busy, o.e.running = true, map[string]bool{"cleanup": true}
	o.e.mu.Unlock()
	res, ev, err := o.run(OverviewOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if stateOfStep(res.Steps, "cleanup") != scanner.StepBusy || stateOfStep(res.Steps, "developer") != scanner.StepDone {
		t.Errorf("steps %+v", res.Steps)
	}
	for _, it := range res.Session.Items() {
		if it.Module == "cleanup" {
			t.Errorf("an item of the busy module: %s", it.Path)
		}
	}
	if n := ev.ends()["cleanup"]; n != 1 {
		t.Errorf("%d end events for the busy step", n)
	}
	if res.Summary.Storage.Ready.Items == 0 {
		t.Errorf("the other modules found nothing")
	}
	o.e.mu.Lock()
	left := len(o.e.scanning)
	o.e.mu.Unlock()
	if left != 0 {
		t.Errorf("scanning counters left behind: %v", o.e.scanning)
	}
}

// While an Overview runs, a plan that touches a module it covers is busy.
func TestOverviewCountsAsAScanWhileItRuns(t *testing.T) {
	in := make(chan struct{})
	rel := make(chan struct{})
	o := newOvEnv(t, func(s *seams) {
		s.memTake = func(ctx context.Context) (*memory.Snapshot, error) {
			close(in)
			<-rel
			return memory.Take(ctx)
		}
	})
	done := make(chan *OverviewResult)
	go func() {
		res, _, _ := o.run(OverviewOptions{})
		done <- res
	}()
	<-in
	o.e.mu.Lock()
	n := o.e.scanning["cleanup"]
	o.e.mu.Unlock()
	if n != 1 {
		t.Errorf("cleanup scans going on: %d", n)
	}
	close(rel)
	<-done
}

func TestOverviewSkipBeforeAndWhileRunning(t *testing.T) {
	in := make(chan struct{})
	ctl := NewOverviewControl()
	o := newOvEnv(t, func(s *seams) {
		s.memTake = func(ctx context.Context) (*memory.Snapshot, error) {
			close(in)
			<-ctx.Done()
			return nil, ctx.Err()
		}
	})
	if err := ctl.Skip("memory"); !errors.Is(err, ErrUnknownStep) {
		t.Errorf("skip before the start: %v", err)
	}
	done := make(chan *OverviewResult)
	go func() {
		res, _, err := o.run(OverviewOptions{Skip: []string{"developer"}, Control: ctl})
		if err != nil {
			t.Error(err)
		}
		done <- res
	}()
	<-in
	if err := ctl.Skip("memory"); err != nil {
		t.Fatal(err)
	}
	res := <-done
	want := map[string]scanner.StepState{"cleanup": scanner.StepDone, "developer": scanner.StepSkipped, "virtual-machines": scanner.StepDone,
		"ai-models": scanner.StepDone, "applications": scanner.StepDone, "memory": scanner.StepSkipped, "startup": scanner.StepDone}
	for id, st := range want {
		if got := stateOfStep(res.Steps, id); got != st {
			t.Errorf("%s: %v, want %v", id, got, st)
		}
	}
	for _, it := range res.Session.Items() {
		if it.Module == "developer" {
			t.Errorf("an item of a skipped step: %s", it.Path)
		}
	}
	if res.Memory != nil || res.Summary.Memory.State != scanner.StepSkipped {
		t.Errorf("memory %v / %+v", res.Memory, res.Summary.Memory.State)
	}
	if err := ctl.Skip("memory"); !errors.Is(err, ErrUnknownStep) {
		t.Errorf("skip after the end: %v", err)
	}
	if err := ctl.Skip("nope"); !errors.Is(err, ErrUnknownStep) {
		t.Errorf("unknown: %v", err)
	}
	if _, _, err := o.run(OverviewOptions{Skip: []string{"nope"}}); !errors.Is(err, ErrUnknownStep) {
		t.Errorf("unknown --skip: %v", err)
	}
}

func TestOverviewStepLimits(t *testing.T) {
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	// The storage limit holds for every storage step, also for those that must
	// end by themselves: it leaves room for a slow machine.
	t.Cleanup(SetOverviewLimitsForTest(10*time.Second, 50*time.Millisecond, time.Minute))
	o := newOvEnv(t, func(s *seams) {
		// A memory reading that never ends: the limit ends the step anyway.
		s.memTake = func(context.Context) (*memory.Snapshot, error) { <-release; return nil, nil }
		// A tool that never answers holds the Developer step.
		s.list = func(ctx context.Context, tl catalogue.Tool, name string) ([]owner.Record, error) {
			if tl.ID == "xcrun" {
				<-ctx.Done()
				return nil, ctx.Err()
			}
			return nil, nil
		}
	})
	start := time.Now()
	res, _, err := o.run(OverviewOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if time.Since(start) > 60*time.Second {
		t.Error("the limits did not end the steps")
	}
	want := map[string]scanner.StepState{"cleanup": scanner.StepDone, "developer": scanner.StepTimedOut, "virtual-machines": scanner.StepDone,
		"ai-models": scanner.StepDone, "applications": scanner.StepDone, "memory": scanner.StepTimedOut, "startup": scanner.StepDone}
	for id, st := range want {
		if got := stateOfStep(res.Steps, id); got != st {
			t.Errorf("%s: %v, want %v", id, got, st)
		}
	}
	// What the Developer step found before its limit stays.
	found := false
	for _, it := range res.Session.Items() {
		if it.Module == "developer" {
			found = true
		}
	}
	if !found {
		t.Error("the walked items of the timed-out step were dropped")
	}
	if !hasNote(res.Session, "developer", scanner.ReasonStepStopped) {
		t.Errorf("no step-stopped note: %+v", res.Session.Notes())
	}
}

func hasNote(s *scanner.Session, rule, reason string) bool {
	for _, n := range s.Notes() {
		if n.RuleID == rule && n.Reason == reason {
			return true
		}
	}
	return false
}

func TestOverviewFailedStepsAreIsolated(t *testing.T) {
	boom := errors.New("boom")
	o := newOvEnv(t, func(s *seams) {
		s.memTake = func(context.Context) (*memory.Snapshot, error) { return nil, boom }
	})
	res, _, err := o.run(OverviewOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if stateOfStep(res.Steps, "memory") != scanner.StepFailed || stateOfStep(res.Steps, "startup") != scanner.StepDone {
		t.Errorf("steps %+v", res.Steps)
	}
	if !errors.Is(res.MemoryErr, boom) || res.Memory != nil || res.Summary.Memory.Error == "" {
		t.Errorf("memory %v %v %+v", res.Memory, res.MemoryErr, res.Summary.Memory)
	}
	if res.Startup == nil || res.Session.State() != scanner.Finished {
		t.Error("the other steps did not go on")
	}
	// The same with the startup step failing.
	o = newOvEnv(t, func(s *seams) {
		s.startTake = func(context.Context) (*startup.Snapshot, error) { return nil, boom }
	})
	res, _, err = o.run(OverviewOptions{})
	if err != nil || stateOfStep(res.Steps, "startup") != scanner.StepFailed || res.Memory == nil || res.Summary.Startup.Error == "" {
		t.Errorf("startup failure: %v %+v", err, res.Steps)
	}
}

func TestOverviewCancel(t *testing.T) {
	// Cancelled while memory is read: every step has one end, no plan can be made.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	o := newOvEnv(t, func(s *seams) {
		s.memTake = func(c context.Context) (*memory.Snapshot, error) {
			cancel()
			<-c.Done()
			return nil, c.Err()
		}
	})
	ev := &stepEvents{}
	res, err := o.e.Overview(ctx, OverviewOptions{}, OverviewHooks{Step: ev.add})
	if !errors.Is(err, context.Canceled) || res == nil || !res.Cancelled {
		t.Fatalf("%v %+v", err, res)
	}
	if stateOfStep(res.Steps, "memory") != scanner.StepCancelled || stateOfStep(res.Steps, "startup") != scanner.StepCancelled {
		t.Errorf("steps %+v", res.Steps)
	}
	for _, id := range ovSteps {
		if n := ev.ends()[id]; n != 1 {
			t.Errorf("%s: %d end events", id, n)
		}
	}
	_, err = o.e.PlanOverview(OverviewPlanRequest{Session: res.Session.ID(), Items: []string{"x"}})
	if !errors.Is(err, plan.ErrUnknownSession) {
		t.Errorf("plan from a cancelled Overview: %v", err)
	}

	// Cancelled during the scan: the session is cancelled, and a plan is refused.
	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()
	n := 0
	ev = &stepEvents{}
	res, err = o.e.Overview(ctx2, OverviewOptions{}, OverviewHooks{
		Item: func(scanner.Item) {
			if n++; n == 1 {
				cancel2()
			}
		},
		Step: ev.add,
	})
	if !errors.Is(err, context.Canceled) || !res.Cancelled || res.Session.State() != scanner.Cancelled {
		t.Fatalf("%v %+v", err, res)
	}
	for _, id := range ovSteps {
		if n := ev.ends()[id]; n != 1 {
			t.Errorf("%s: %d end events", id, n)
		}
	}
	if _, err := o.e.PlanOverview(OverviewPlanRequest{Session: res.Session.ID(), Items: []string{"x"}}); err == nil {
		t.Error("a plan was made from a cancelled scan")
	}
}

func TestOverviewLimitsInATestBuildCanBeShortened(t *testing.T) {
	a, b, c := overviewLimits()
	if a != OverviewStorageLimit || b != OverviewMemoryLimit || c != OverviewStartupLimit {
		t.Errorf("defaults %v %v %v", a, b, c)
	}
	restore := SetOverviewLimitsForTest(time.Second, 2*time.Second, 3*time.Second)
	a, b, c = overviewLimits()
	restore()
	if a != time.Second || b != 2*time.Second || c != 3*time.Second {
		t.Errorf("set %v %v %v", a, b, c)
	}
	if a, _, _ := overviewLimits(); a != OverviewStorageLimit {
		t.Error("restore did not put the limit back")
	}
}

// ---- the one plan ------------------------------------------------------------------

func (o *ovEnv) itemID(res *OverviewResult, rel string) string {
	o.t.Helper()
	want := filepath.Join(o.home, rel)
	for _, it := range res.Session.Items() {
		if it.Path == want {
			return it.ID
		}
	}
	o.t.Fatalf("no item %s in %v", rel, res.Session.Items())
	return ""
}

func (o *ovEnv) rowID(res *OverviewResult, label string) string {
	o.t.Helper()
	for _, r := range res.Startup.Rows {
		if r.Label == label {
			return r.ID
		}
	}
	o.t.Fatalf("no row %s", label)
	return ""
}

func startupReq(res *OverviewResult, rows ...string) *OverviewStartup {
	return &OverviewStartup{Snapshot: res.Startup.ID, Rows: rows, Count: len(rows)}
}

func refusal(p *OverviewPlan, row string) (StartupRefusal, bool) {
	for _, r := range p.Refused {
		if r.Row == row {
			return r, true
		}
	}
	return StartupRefusal{}, false
}

func TestPlanOverviewTakesOnlyRemovableRowsAndStorageOfTheFourModules(t *testing.T) {
	o := newOvEnv(t, nil)
	res := o.mustRun()
	g1, g2 := o.rowID(res, "com.example.gone1"), o.rowID(res, "com.example.gone2")
	working := o.rowID(res, "com.example.alpha")
	locked := o.rowID(res, "com.apple.thing")
	cache := o.itemID(res, "Library/Caches/Plain")
	var bundle string
	for _, it := range res.Session.Items() {
		if it.Module == "applications" && strings.HasSuffix(it.Path, "Foo.app") {
			bundle = it.ID
		}
	}
	if bundle == "" {
		t.Fatal("no bundle item")
	}
	p, err := o.e.PlanOverview(OverviewPlanRequest{
		Session: res.Session.ID(), Items: []string{cache, bundle},
		Startup: startupReq(res, g1, working, locked, "r999", g2, g1),
	})
	if err != nil {
		t.Fatal(err)
	}
	if p.Storage == nil || len(p.Storage.Accepted) != 1 || p.Storage.Accepted[0].Item.ID != cache {
		t.Fatalf("storage %+v", p.Storage)
	}
	if len(p.Storage.Rejected) != 1 || p.Storage.Rejected[0].ItemID != bundle {
		t.Fatalf("rejected %+v", p.Storage.Rejected)
	}
	if r := p.Storage.Rejected[0]; r.Reason != plan.ReasonNotInScope {
		t.Errorf("the bundle is refused for %q (%s), want not-in-scope", r.Reason, r.Detail)
	}
	var rows []string
	for _, r := range p.Startup {
		rows = append(rows, r.Row)
	}
	if !reflect.DeepEqual(rows, []string{g1, g2}) {
		t.Errorf("accepted rows %v, want [%s %s]", rows, g1, g2)
	}
	for row, reason := range map[string]string{working: StartupNotBroken, locked: StartupNotBroken, "r999": StartupUnknownRow} {
		r, ok := refusal(p, row)
		if !ok || r.Reason != reason {
			t.Errorf("row %s: %+v (%v), want %s", row, r, ok, reason)
		}
	}
	// The plan has its own id: the storage plan's id is not an Overview plan, so
	// that nothing else can run the storage part alone under it.
	if p.ID == p.Storage.ID || !o.e.IsOverviewPlan(p.ID) || o.e.IsOverviewPlan(p.Storage.ID) {
		t.Errorf("plan id %q storage %q", p.ID, p.Storage.ID)
	}
}

// A broken row that is locked or needs an administrator is refused with its reason.
func TestPlanOverviewRefusesBrokenRowsThatAreNotRemovable(t *testing.T) {
	o := newOvEnv(t, nil)
	o.sim.AllUsersAgent("com.example.sysgone", false, 0)
	// An all-users agent whose program is missing needs an administrator.
	b, err := os.ReadFile(filepath.Join(o.sim.Sys, "Library/LaunchAgents/com.example.sysgone.plist"))
	if err != nil {
		t.Fatal(err)
	}
	o.sim.Put(filepath.Join(o.sim.Sys, "Library/LaunchAgents/com.example.sysgone.plist"),
		strings.ReplaceAll(string(b), o.sim.Tool, "/usr/local/bin/nowhere"))
	o.sim.AgentRunning("com.apple.brokenthing", "/usr/local/bin/missing3", false, 0, false)
	res := o.mustRun()
	sys := o.rowID(res, "com.example.sysgone")
	apple := o.rowID(res, "com.apple.brokenthing")
	p, err := o.e.PlanOverview(OverviewPlanRequest{Session: res.Session.ID(), Startup: startupReq(res, sys, apple)})
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Startup) != 0 || p.Storage != nil {
		t.Fatalf("accepted %+v", p.Startup)
	}
	for _, row := range []string{sys, apple} {
		if r, ok := refusal(p, row); !ok || r.Reason != StartupNotRemovable || r.Detail == "" {
			t.Errorf("row %s: %+v (%v)", row, r, ok)
		}
	}
}

func TestPlanOverviewWholeRequestRefusals(t *testing.T) {
	o := newOvEnv(t, nil)
	res := o.mustRun()
	g1 := o.rowID(res, "com.example.gone1")
	cache := o.itemID(res, "Library/Caches/Plain")
	sid := res.Session.ID()
	cases := map[string]struct {
		req  OverviewPlanRequest
		want error
	}{
		"nothing named":     {OverviewPlanRequest{Session: sid}, plan.ErrEmpty},
		"unknown session":   {OverviewPlanRequest{Session: "nope", Items: []string{cache}}, plan.ErrUnknownSession},
		"count mismatch":    {OverviewPlanRequest{Session: sid, Startup: &OverviewStartup{Snapshot: res.Startup.ID, Rows: []string{g1}, Count: 2}}, ErrStartupCount},
		"count mismatch 0":  {OverviewPlanRequest{Session: sid, Items: []string{cache}, Startup: &OverviewStartup{Snapshot: res.Startup.ID, Rows: []string{g1}, Count: 0}}, ErrStartupCount},
		"other snapshot":    {OverviewPlanRequest{Session: sid, Startup: &OverviewStartup{Snapshot: "abc", Rows: []string{g1}, Count: 1}}, ErrStartupSnapshot},
		"permanent removal": {OverviewPlanRequest{Session: sid, Items: []string{cache}, Removal: plan.RemovalDeletePermanently}, ErrOverviewRemoval},
	}
	for name, c := range cases {
		if _, err := o.e.PlanOverview(c.req); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
	// A session of a plain scan is not an Overview's.
	plain, err := o.e.Scan(context.Background(), []string{"cleanup"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := o.e.PlanOverview(OverviewPlanRequest{Session: plain.ID(), Items: []string{"x"}}); !errors.Is(err, ErrNotOverviewSession) {
		t.Errorf("plain session: %v", err)
	}
	// An old scan is refused.
	o.e.now = func() time.Time { return time.Now().Add(plan.ScanTTL + time.Minute) }
	if _, err := o.e.PlanOverview(OverviewPlanRequest{Session: sid, Items: []string{cache}}); !errors.Is(err, plan.ErrScanExpired) {
		t.Errorf("old scan: %v", err)
	}
}

func (o *ovEnv) plist(label string) string {
	return filepath.Join(o.sim.AgentDir(), label+".plist")
}

// A dry run changes nothing and writes no line, and the plan is spent.
func TestExecuteOverviewDryRun(t *testing.T) {
	o := newOvEnv(t, nil)
	res := o.mustRun()
	g1, g2 := o.rowID(res, "com.example.gone1"), o.rowID(res, "com.example.gone2")
	cache := o.itemID(res, "Library/Caches/Plain")
	p, err := o.e.PlanOverview(OverviewPlanRequest{Session: res.Session.ID(), Items: []string{cache}, Startup: startupReq(res, g1, g2)})
	if err != nil {
		t.Fatal(err)
	}
	before := treeOf(t, o.home)
	var rows []StartupOutcome
	var results []executor.Result
	out, err := o.e.ExecuteOverview(context.Background(), p.ID, true, OverviewRunOptions{},
		func(r executor.Result) { results = append(results, r) }, func(s StartupOutcome) { rows = append(rows, s) })
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 || !results[0].DryRun || len(rows) != 2 || len(out.Startup) != 2 {
		t.Fatalf("results %+v rows %+v", results, rows)
	}
	for _, r := range rows {
		if r.Err != nil || r.Result.State != startup.ResultDone || !r.Result.DryRun {
			t.Errorf("row %+v", r)
		}
	}
	if after := treeOf(t, o.home); !reflect.DeepEqual(before, after) {
		t.Errorf("a dry run changed the home:\n before %v\n after %v", before, after)
	}
	if got := logLines(t, o.e); len(got) != 0 {
		t.Errorf("a dry run wrote lines: %+v", got)
	}
	if _, err := o.e.ExecuteOverview(context.Background(), p.ID, true, OverviewRunOptions{}, nil, nil); !errors.Is(err, plan.ErrPlanUsed) {
		t.Errorf("a plan ran twice: %v", err)
	}
}

// The person's yes covers the listed rows and nothing else.
func TestExecuteOverviewCountMismatchRunsNothing(t *testing.T) {
	o := newOvEnv(t, nil)
	res := o.mustRun()
	g1, g2 := o.rowID(res, "com.example.gone1"), o.rowID(res, "com.example.gone2")
	cache := o.itemID(res, "Library/Caches/Plain")
	for name, count := range map[string]*int{"none": nil, "wrong": ptr(1), "too many": ptr(3)} {
		p, err := o.e.PlanOverview(OverviewPlanRequest{Session: res.Session.ID(), Items: []string{cache}, Startup: startupReq(res, g1, g2)})
		if err != nil {
			t.Fatal(err)
		}
		_, err = o.e.ExecuteOverview(context.Background(), p.ID, false, OverviewRunOptions{StartupCount: count}, nil, nil)
		if !errors.Is(err, ErrStartupCount) {
			t.Errorf("%s: %v", name, err)
		}
		if !exists(filepath.Join(o.home, "Library/Caches/Plain")) || !exists(o.plist("com.example.gone1")) {
			t.Fatalf("%s: something was removed", name)
		}
		// The plan is spent, the storage plan with it.
		if _, err := o.e.ExecuteOverview(context.Background(), p.ID, false, OverviewRunOptions{StartupCount: ptr(2)}, nil, nil); !errors.Is(err, plan.ErrPlanUsed) {
			t.Errorf("%s: a refused plan ran later: %v", name, err)
		}
		if _, err := o.e.ExecuteWith(context.Background(), p.Storage.ID, true, ExecuteOptions{}, nil); !errors.Is(err, plan.ErrPlanUsed) {
			t.Errorf("%s: the storage plan can still run: %v", name, err)
		}
	}
	if got := logLines(t, o.e); len(got) != 0 {
		t.Errorf("lines were written: %+v", got)
	}
	// A count when the plan holds no row is wrong too.
	p, err := o.e.PlanOverview(OverviewPlanRequest{Session: res.Session.ID(), Items: []string{cache}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := o.e.ExecuteOverview(context.Background(), p.ID, false, OverviewRunOptions{StartupCount: ptr(1)}, nil, nil); !errors.Is(err, ErrStartupCount) {
		t.Errorf("count without rows: %v", err)
	}
	if _, err := o.e.ExecuteOverview(context.Background(), "nope", false, OverviewRunOptions{}, nil, nil); !errors.Is(err, plan.ErrUnknownPlan) {
		t.Errorf("unknown plan: %v", err)
	}
}

func ptr(n int) *int { return &n }

// A real run on the fake home: each row goes first, one after another, then the
// storage items, and nothing else is touched.
func TestExecuteOverviewRemovesTheListedRowsThenStorageAndNothingElse(t *testing.T) {
	o := newOvEnv(t, nil)
	res := o.mustRun()
	g1, g2 := o.rowID(res, "com.example.gone1"), o.rowID(res, "com.example.gone2")
	cache := o.itemID(res, "Library/Caches/Plain")
	p, err := o.e.PlanOverview(OverviewPlanRequest{Session: res.Session.ID(), Items: []string{cache}, Startup: startupReq(res, g1, g2)})
	if err != nil {
		t.Fatal(err)
	}
	var order []string
	out, err := o.e.ExecuteOverview(context.Background(), p.ID, false, OverviewRunOptions{StartupCount: ptr(2)},
		func(r executor.Result) { order = append(order, "item:"+string(r.State)) },
		func(s StartupOutcome) { order = append(order, "row:"+s.Result.State) })
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(order, []string{"row:done", "row:done", "item:deleted"}) {
		t.Errorf("order %v", order)
	}
	if out.Storage.Summary.Deleted != 1 || len(out.Startup) != 2 {
		t.Errorf("outcome %+v", out)
	}
	if exists(filepath.Join(o.home, "Library/Caches/Plain")) || exists(o.plist("com.example.gone1")) || exists(o.plist("com.example.gone2")) {
		t.Error("something listed is still there")
	}
	// Everything not listed is untouched.
	for _, keep := range []string{"Library/Caches/com.acme.foo/data", "Library/Logs/app.log",
		"Library/Developer/Xcode/DerivedData/Proj-abc/Build/x", ".cache/huggingface/hub/models--a--b/blobs/x",
		"Library/LaunchAgents/com.example.alpha.plist", "Library/LaunchAgents/com.apple.thing.plist"} {
		if !exists(filepath.Join(o.home, keep)) {
			t.Errorf("%s was removed", keep)
		}
	}
	// Two removals, each with an asked and an outcome line.
	if lines := logLines(t, o.e); len(lines) != 4 {
		t.Errorf("%d startup lines: %+v", len(lines), lines)
	}
}

// A row that changed after the list was taken is skipped and reported, and
// the next row still runs.
func TestExecuteOverviewSkipsAChangedRowAndGoesOn(t *testing.T) {
	o := newOvEnv(t, nil)
	res := o.mustRun()
	g1, g2 := o.rowID(res, "com.example.gone1"), o.rowID(res, "com.example.gone2")
	p, err := o.e.PlanOverview(OverviewPlanRequest{Session: res.Session.ID(), Startup: startupReq(res, g1, g2)})
	if err != nil {
		t.Fatal(err)
	}
	if p.Storage != nil || !o.e.IsOverviewPlan(p.ID) {
		t.Fatalf("plan %+v", p)
	}
	// The first row's plist is rewritten before the run, with another program:
	// it is not what the list saw.
	old, err := os.ReadFile(o.plist("com.example.gone1"))
	if err != nil {
		t.Fatal(err)
	}
	o.sim.Put(o.plist("com.example.gone1"), strings.ReplaceAll(string(old), "/usr/local/bin/missing1", "/usr/local/bin/other1"))
	var rows []StartupOutcome
	out, err := o.e.ExecuteOverview(context.Background(), p.ID, false, OverviewRunOptions{StartupCount: ptr(2)}, nil,
		func(s StartupOutcome) { rows = append(rows, s) })
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || len(out.Startup) != 2 {
		t.Fatalf("rows %+v", rows)
	}
	if rows[0].Err != nil || rows[0].Result.State != startup.ResultRefused || !exists(o.plist("com.example.gone1")) {
		t.Errorf("the changed row was not skipped: %+v", rows[0])
	}
	if rows[1].Result.State != startup.ResultDone || exists(o.plist("com.example.gone2")) {
		t.Errorf("the second row did not run: %+v", rows[1])
	}
}

// A row the list no longer knows is reported with an error and the others go on.
func TestExecuteOverviewReportsAnUnknownRow(t *testing.T) {
	o := newOvEnv(t, nil)
	res := o.mustRun()
	g1, g2 := o.rowID(res, "com.example.gone1"), o.rowID(res, "com.example.gone2")
	p, err := o.e.PlanOverview(OverviewPlanRequest{Session: res.Session.ID(), Startup: startupReq(res, g1, g2)})
	if err != nil {
		t.Fatal(err)
	}
	// Remove the first row through the person's other screen first: the Overview's
	// run then finds it acted on.
	if r, err := o.e.StartupChange(context.Background(), res.Startup.ID, g1, StartupRemove, false); err != nil || r.State != startup.ResultDone {
		t.Fatalf("%+v %v", r, err)
	}
	var rows []StartupOutcome
	if _, err := o.e.ExecuteOverview(context.Background(), p.ID, false, OverviewRunOptions{StartupCount: ptr(2)}, nil,
		func(s StartupOutcome) { rows = append(rows, s) }); err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[0].Result.State != startup.ResultRefused || rows[0].Result.Reason != startup.ReasonChanged {
		t.Errorf("first row %+v", rows[0])
	}
	if rows[1].Result.State != startup.ResultDone || exists(o.plist("com.example.gone2")) {
		t.Errorf("second row %+v", rows[1])
	}
}

// A storage-only plan removes no startup row, and a plan with a busy engine
// leaves the Overview's plan usable.
func TestExecuteOverviewStorageOnlyAndBusy(t *testing.T) {
	o := newOvEnv(t, nil)
	res := o.mustRun()
	cache := o.itemID(res, "Library/Caches/Plain")
	p, err := o.e.PlanOverview(OverviewPlanRequest{Session: res.Session.ID(), Items: []string{cache}})
	if err != nil {
		t.Fatal(err)
	}
	o.e.mu.Lock()
	o.e.busy = true
	o.e.mu.Unlock()
	if _, err := o.e.ExecuteOverview(context.Background(), p.ID, false, OverviewRunOptions{}, nil, nil); !errors.Is(err, ErrBusy) {
		t.Fatalf("busy: %v", err)
	}
	o.e.mu.Lock()
	o.e.busy = false
	o.e.mu.Unlock()
	out, err := o.e.ExecuteOverview(context.Background(), p.ID, false, OverviewRunOptions{}, nil, nil)
	if err != nil || out.Storage.Summary.Deleted != 1 || len(out.Startup) != 0 {
		t.Fatalf("%+v %v", out, err)
	}
	if !exists(o.plist("com.example.gone1")) {
		t.Error("a startup row was removed by a storage-only plan")
	}
}

// ---- the second look, once only, order, what was not run --------------------------

// A row whose program is there again (a disk that was unplugged when the list was
// taken) is not broken any more: it is refused as changed and its plist stays.
// The other row and the storage part still run, and a dry run says the same.
func TestExecuteOverviewRefusesARowThatIsNoLongerBroken(t *testing.T) {
	for _, dry := range []bool{true, false} {
		o := newOvEnv(t, nil)
		res := o.mustRun()
		g1, g2 := o.rowID(res, "com.example.gone1"), o.rowID(res, "com.example.gone2")
		cache := o.itemID(res, "Library/Caches/Plain")
		p, err := o.e.PlanOverview(OverviewPlanRequest{Session: res.Session.ID(), Items: []string{cache}, Startup: startupReq(res, g1, g2)})
		if err != nil {
			t.Fatal(err)
		}
		o.sim.Put(filepath.Join(o.sim.Sys, "usr/local/bin/missing1"), "x") // the disk is back
		var rows []StartupOutcome
		_, err = o.e.ExecuteOverview(context.Background(), p.ID, dry, OverviewRunOptions{StartupCount: ptr(2)}, nil,
			func(s StartupOutcome) { rows = append(rows, s) })
		if err != nil || len(rows) != 2 {
			t.Fatalf("dry %v: %v %+v", dry, err, rows)
		}
		if r := rows[0].Result; r.State != startup.ResultRefused || r.Reason != startup.ReasonChanged || !exists(o.plist("com.example.gone1")) {
			t.Errorf("dry %v: the working agent was not refused: %+v", dry, r)
		}
		if r := rows[1].Result; r.State != startup.ResultDone || (!dry && exists(o.plist("com.example.gone2"))) {
			t.Errorf("dry %v: the broken agent: %+v", dry, r)
		}
		if got := exists(filepath.Join(o.home, "Library/Caches/Plain")); got != dry {
			t.Errorf("dry %v: the storage part did not run as it should", dry)
		}
	}
}

// Two runs at once of one plan: one has it, the other is told it was taken.
func TestExecuteOverviewRunsOnceWhenAskedTwiceAtOnce(t *testing.T) {
	o := newOvEnv(t, nil)
	res := o.mustRun()
	g1, g2 := o.rowID(res, "com.example.gone1"), o.rowID(res, "com.example.gone2")
	cache := o.itemID(res, "Library/Caches/Plain")
	p, err := o.e.PlanOverview(OverviewPlanRequest{Session: res.Session.ID(), Items: []string{cache}, Startup: startupReq(res, g1, g2)})
	if err != nil {
		t.Fatal(err)
	}
	const n = 8
	start := make(chan struct{})
	errs := make(chan error, n)
	rowsRun := make(chan int, n)
	for i := 0; i < n; i++ {
		go func() {
			<-start
			out, err := o.e.ExecuteOverview(context.Background(), p.ID, false, OverviewRunOptions{StartupCount: ptr(2)}, nil, nil)
			errs <- err
			rowsRun <- len(out.Startup)
		}()
	}
	close(start)
	var won, used, total int
	for i := 0; i < n; i++ {
		switch err := <-errs; {
		case err == nil:
			won++
		case errors.Is(err, plan.ErrPlanUsed):
			used++
		default:
			t.Errorf("unexpected error %v", err)
		}
		total += <-rowsRun
	}
	if won != 1 || used != n-1 || total != 2 {
		t.Errorf("won %d, used %d, rows run %d", won, used, total)
	}
	if lines := logLines(t, o.e); len(lines) != 4 {
		t.Errorf("%d startup lines, want 4 (two rows, asked and outcome)", len(lines))
	}
}

// A row that cannot be removed does not hold back the storage part.
func TestExecuteOverviewStorageStillRunsWhenRowsFail(t *testing.T) {
	o := newOvEnv(t, nil)
	res := o.mustRun()
	g1, g2 := o.rowID(res, "com.example.gone1"), o.rowID(res, "com.example.gone2")
	cache := o.itemID(res, "Library/Caches/Plain")
	p, err := o.e.PlanOverview(OverviewPlanRequest{Session: res.Session.ID(), Items: []string{cache}, Startup: startupReq(res, g1, g2)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(startup.SetMoveForTest(func(string) (string, error) { return "", errors.New("the Trash is full") }))
	var rows []StartupOutcome
	out, err := o.e.ExecuteOverview(context.Background(), p.ID, false, OverviewRunOptions{StartupCount: ptr(2)}, nil,
		func(s StartupOutcome) { rows = append(rows, s) })
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if r.Result.State != startup.ResultFailed || r.NotRun != "" {
			t.Errorf("row %+v", r)
		}
	}
	if out.Storage.Summary.Deleted != 1 || exists(filepath.Join(o.home, "Library/Caches/Plain")) {
		t.Errorf("the storage part did not run: %+v", out.Storage.Summary)
	}
	if !exists(o.plist("com.example.gone1")) || !exists(o.plist("com.example.gone2")) {
		t.Error("a plist went although its removal failed")
	}
}

// A run that is cancelled after the first row reports the others as not run,
// with the reason; the storage part sees the cancel too and removes nothing.
func TestExecuteOverviewReportsRowsItNeverReached(t *testing.T) {
	o := newOvEnv(t, nil)
	res := o.mustRun()
	g1, g2 := o.rowID(res, "com.example.gone1"), o.rowID(res, "com.example.gone2")
	cache := o.itemID(res, "Library/Caches/Plain")
	p, err := o.e.PlanOverview(OverviewPlanRequest{Session: res.Session.ID(), Items: []string{cache}, Startup: startupReq(res, g1, g2)})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var rows []StartupOutcome
	var items []executor.Result
	_, err = o.e.ExecuteOverview(ctx, p.ID, false, OverviewRunOptions{StartupCount: ptr(2)},
		func(r executor.Result) { items = append(items, r) },
		func(s StartupOutcome) {
			rows = append(rows, s)
			cancel()
		})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v", err)
	}
	if len(rows) != 2 || rows[0].NotRun != "" || rows[1].NotRun != NotRunCancelled || rows[1].Result.State != "" {
		t.Fatalf("rows %+v", rows)
	}
	if !exists(o.plist("com.example.gone2")) || !exists(filepath.Join(o.home, "Library/Caches/Plain")) {
		t.Error("something was removed after the cancel")
	}
	for _, r := range items {
		if r.State == executor.Deleted {
			t.Errorf("an item was deleted after the cancel: %+v", r)
		}
	}
	if _, err := o.e.ExecuteOverview(context.Background(), p.ID, true, OverviewRunOptions{}, nil, nil); !errors.Is(err, plan.ErrPlanUsed) {
		t.Errorf("a plan that was cancelled ran again: %v", err)
	}
}

// When the log cannot be written, no later row is run; each is reported as not
// run with that reason, and nothing is removed.
func TestExecuteOverviewStopsRowsWhenTheLogCannotBeWritten(t *testing.T) {
	o := newOvEnv(t, nil)
	res := o.mustRun()
	g1, g2 := o.rowID(res, "com.example.gone1"), o.rowID(res, "com.example.gone2")
	cache := o.itemID(res, "Library/Caches/Plain")
	p, err := o.e.PlanOverview(OverviewPlanRequest{Session: res.Session.ID(), Items: []string{cache}, Startup: startupReq(res, g1, g2)})
	if err != nil {
		t.Fatal(err)
	}
	// The lock file is there from an earlier run, so that the log is what fails.
	unlock, err := o.e.Hold(false)
	if err != nil {
		t.Fatal(err)
	}
	unlock()
	dir := filepath.Join(o.home, "records")
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o755) })
	if f := filepath.Join(dir, "operations.jsonl"); exists(f) {
		os.Chmod(f, 0o400)
		t.Cleanup(func() { os.Chmod(f, 0o644) })
	}
	if os.Geteuid() == 0 {
		t.Skip("root writes to a read-only folder")
	}
	var rows []StartupOutcome
	out, err := o.e.ExecuteOverview(context.Background(), p.ID, false, OverviewRunOptions{StartupCount: ptr(2)}, nil,
		func(s StartupOutcome) { rows = append(rows, s) })
	if err == nil {
		t.Error("no error although the log could not be written")
	}
	if len(rows) != 2 || !errors.Is(rows[0].Err, startup.ErrLog) || rows[1].NotRun != NotRunLogFailed {
		t.Fatalf("rows %+v", rows)
	}
	if !exists(o.plist("com.example.gone1")) || !exists(o.plist("com.example.gone2")) || !exists(filepath.Join(o.home, "Library/Caches/Plain")) {
		t.Errorf("something was removed with no log: %+v", out.Storage.Summary)
	}
}

// Every lock keeps a broken row out of the batch: the summary never marks it
// removable, the plan refuses it, and a plan forged with it (as nothing may
// make) is refused again by the run, which moves nothing.
func TestOverviewNeverRemovesALockedRow(t *testing.T) {
	o := newOvEnv(t, nil)
	sim := o.sim
	// A link instead of a file.
	linked := sim.AgentRunning("com.example.linked", "/usr/local/bin/missing9", false, 0, false)
	body, err := os.ReadFile(linked)
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(o.home, "elsewhere.plist")
	sim.Put(target, string(body))
	if err := os.Remove(linked); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, linked); err != nil {
		t.Fatal(err)
	}
	// An Apple label that is broken.
	sim.AgentRunning("com.apple.brokenthing", "/usr/local/bin/missing8", false, 0, false)
	// Tied to a protected app, and to Preen's own app.
	vault := sim.App("Vault", "com.1password.1password")
	sim.AgentRunning("com.example.vaulthelper", filepath.Join(vault, "Contents/MacOS/Gone"), false, 0, false)
	own := sim.App("Preen", apps.PreenID)
	sim.AgentRunning("com.example.preenhelper", filepath.Join(own, "Contents/MacOS/Gone"), false, 0, false)
	// Part of this session (the engine's own pid), and loaded from another file.
	sim.AgentRunning("com.example.session", "/usr/local/bin/missing10", true, 4242, false)
	sim.AgentRunning("com.example.elsewhere", "/usr/local/bin/missing11", true, 900, false)
	sim.mu.Lock()
	sim.loaded["com.example.elsewhere"] = filepath.Join(o.home, "Library/LaunchAgents/other.plist")
	sim.mu.Unlock()
	// launchd answers with something that cannot be read.
	sim.AgentRunning("com.example.unknown", "/usr/local/bin/missing12", false, 0, false)
	sim.sync()
	sim.mu.Lock()
	sim.answers["print gui/"+sim.uid()+"/com.example.unknown"] = simAnswer{exit: 7}
	sim.mu.Unlock()

	res := o.mustRun()
	broken := map[string]overview.BrokenRow{}
	for _, b := range res.Summary.Startup.Broken {
		broken[b.Label] = b
	}
	locked := []string{"com.apple.brokenthing", "com.example.linked", "com.example.vaulthelper", "com.example.preenhelper",
		"com.example.session", "com.example.elsewhere", "com.example.unknown"}
	for _, label := range locked {
		row := o.rowID(res, label)
		if b, ok := broken[label]; ok && (b.Outcome == overview.Removable || b.Ticked || b.Snapshot != "") {
			t.Errorf("%s is marked removable: %+v", label, b)
		}
		// The plan refuses it.
		p, err := o.e.PlanOverview(OverviewPlanRequest{Session: res.Session.ID(), Startup: startupReq(res, row)})
		if err != nil || len(p.Startup) != 0 || len(p.Refused) != 1 {
			t.Errorf("%s: plan %+v %v", label, p, err)
			continue
		}
		// A forged plan that holds it is refused by the run itself.
		id, _ := newPlanID()
		o.e.ov.mu.Lock()
		o.e.ov.plans[id] = &overviewPlan{id: id, created: time.Now(), expires: time.Now().Add(time.Hour),
			rows: []StartupRowRef{{Snapshot: res.Startup.ID, Row: row, Label: label}}}
		o.e.ov.mu.Unlock()
		var rows []StartupOutcome
		if _, err := o.e.ExecuteOverview(context.Background(), id, false, OverviewRunOptions{StartupCount: ptr(1)}, nil,
			func(s StartupOutcome) { rows = append(rows, s) }); err != nil {
			t.Errorf("%s: %v", label, err)
		}
		if len(rows) != 1 || rows[0].Result.State == startup.ResultDone {
			t.Errorf("%s: the run did not refuse it: %+v", label, rows)
		}
		if !exists(filepath.Join(o.sim.AgentDir(), label+".plist")) && label != "com.example.linked" {
			t.Errorf("%s: its plist went", label)
		}
	}
	if got := sim.Changes(); len(got) != 0 {
		t.Errorf("launchd was changed: %v", got)
	}
	if _, err := os.Lstat(linked); err != nil {
		t.Errorf("the link went: %v", err)
	}
}

// ---- the storage part is reserved before the first row ---------------------------

// A plan with rows and a storage part, made on a fresh Overview.
func (o *ovEnv) rowsAndStoragePlan(res *OverviewResult) *OverviewPlan {
	o.t.Helper()
	g1, g2 := o.rowID(res, "com.example.gone1"), o.rowID(res, "com.example.gone2")
	cache := o.itemID(res, "Library/Caches/Plain")
	p, err := o.e.PlanOverview(OverviewPlanRequest{Session: res.Session.ID(), Items: []string{cache}, Startup: startupReq(res, g1, g2)})
	if err != nil {
		o.t.Fatal(err)
	}
	return p
}

func (o *ovEnv) nothingRan(res *OverviewResult) {
	o.t.Helper()
	if !exists(o.plist("com.example.gone1")) || !exists(o.plist("com.example.gone2")) {
		o.t.Error("a startup row was removed")
	}
	if !exists(filepath.Join(o.home, "Library/Caches/Plain")) {
		o.t.Error("the storage item was removed")
	}
	if got := o.sim.Changes(); len(got) != 0 {
		o.t.Errorf("launchd was changed: %v", got)
	}
	if lines := logLines(o.t, o.e); len(lines) != 0 {
		o.t.Errorf("%d startup log lines", len(lines))
	}
}

// When the storage part cannot be taken, no row runs: the client gets the
// error and nothing has changed.
func TestExecuteOverviewStoragePartLostBeforeTheRowsRunsNoRow(t *testing.T) {
	// The storage plan was used up by another caller.
	o := newOvEnv(t, nil)
	res := o.mustRun()
	p := o.rowsAndStoragePlan(res)
	o.e.ov.mu.Lock()
	storage := o.e.ov.plans[p.ID].storage
	o.e.ov.mu.Unlock()
	if _, err := o.e.planner.Take(storage); err != nil {
		t.Fatal(err)
	}
	var rows int
	_, err := o.e.ExecuteOverview(context.Background(), p.ID, false, OverviewRunOptions{StartupCount: ptr(2)}, nil,
		func(StartupOutcome) { rows++ })
	if !errors.Is(err, plan.ErrPlanUsed) || rows != 0 {
		t.Errorf("used storage plan: %v, %d rows", err, rows)
	}
	o.nothingRan(res)

	// The engine is busy: the plan is given back and runs later.
	o = newOvEnv(t, nil)
	res = o.mustRun()
	p = o.rowsAndStoragePlan(res)
	o.e.mu.Lock()
	o.e.busy = true
	o.e.mu.Unlock()
	rows = 0
	_, err = o.e.ExecuteOverview(context.Background(), p.ID, false, OverviewRunOptions{StartupCount: ptr(2)}, nil,
		func(StartupOutcome) { rows++ })
	if !errors.Is(err, ErrBusy) || rows != 0 {
		t.Errorf("busy: %v, %d rows", err, rows)
	}
	o.nothingRan(res)
	o.e.mu.Lock()
	o.e.busy = false
	o.e.mu.Unlock()
	out, err := o.e.ExecuteOverview(context.Background(), p.ID, false, OverviewRunOptions{StartupCount: ptr(2)}, nil, nil)
	if err != nil || len(out.Startup) != 2 || out.Storage.Summary.Deleted != 1 {
		t.Errorf("run after busy: %+v %v", out, err)
	}

	// A scan of a module the plan touches counts as busy too.
	o = newOvEnv(t, nil)
	res = o.mustRun()
	p = o.rowsAndStoragePlan(res)
	o.e.mu.Lock()
	o.e.scanning["cleanup"] = 1
	o.e.mu.Unlock()
	if _, err = o.e.ExecuteOverview(context.Background(), p.ID, false, OverviewRunOptions{StartupCount: ptr(2)}, nil, nil); !errors.Is(err, ErrBusy) {
		t.Errorf("scanning: %v", err)
	}
	o.nothingRan(res)
}

// The engine is busy for the storage modules during the rows too, so that a
// run or scan that starts in between is refused.
func TestExecuteOverviewHoldsTheEngineBusyWhileRowsRun(t *testing.T) {
	o := newOvEnv(t, nil)
	res := o.mustRun()
	p := o.rowsAndStoragePlan(res)
	var busyDuringRow bool
	_, err := o.e.ExecuteOverview(context.Background(), p.ID, false, OverviewRunOptions{StartupCount: ptr(2)}, nil,
		func(StartupOutcome) {
			o.e.mu.Lock()
			busyDuringRow = o.e.busy
			o.e.mu.Unlock()
		})
	if err != nil || !busyDuringRow {
		t.Errorf("err %v, busy during a row: %v", err, busyDuringRow)
	}
	o.e.mu.Lock()
	idle := !o.e.busy && o.e.running == nil
	o.e.mu.Unlock()
	if !idle {
		t.Error("the engine stayed busy")
	}
}

// ---- the plan does not outlive its startup list ------------------------------------

func TestOverviewPlanLifeIsCappedByTheStartupList(t *testing.T) {
	o := newOvEnv(t, nil)
	res := o.mustRun()
	time.Sleep(100 * time.Millisecond) // the list is a little older than the plan
	made := time.Now()
	g1 := o.rowID(res, "com.example.gone1")
	cache := o.itemID(res, "Library/Caches/Plain")
	p, err := o.e.PlanOverview(OverviewPlanRequest{Session: res.Session.ID(), Items: []string{cache}, Startup: startupReq(res, g1)})
	if err != nil {
		t.Fatal(err)
	}
	if p.ExpiresIn <= 0 || p.ExpiresIn >= plan.ScanTTL {
		t.Fatalf("expires in %s, want less than %s", p.ExpiresIn, plan.ScanTTL)
	}
	// A plan with no rows lives the full scan limit.
	sp, err := o.e.PlanOverview(OverviewPlanRequest{Session: res.Session.ID(), Items: []string{cache}})
	if err != nil || sp.ExpiresIn != plan.ScanTTL {
		t.Errorf("storage-only: %v, expires in %s", err, sp.ExpiresIn)
	}
	// Past the list's life but inside the storage plan's: the whole plan is
	// refused as expired, no row runs, and the storage part is spent too.
	o.e.now = func() time.Time { return made.Add(p.ExpiresIn + 20*time.Millisecond) }
	var rows int
	_, err = o.e.ExecuteOverview(context.Background(), p.ID, false, OverviewRunOptions{StartupCount: ptr(1)}, nil,
		func(StartupOutcome) { rows++ })
	if !errors.Is(err, plan.ErrPlanExpired) || rows != 0 {
		t.Fatalf("%v, %d rows", err, rows)
	}
	if !exists(o.plist("com.example.gone1")) || !exists(filepath.Join(o.home, "Library/Caches/Plain")) {
		t.Error("something was removed")
	}
	o.e.ov.mu.Lock()
	storage := o.e.ov.plans[p.ID].storage
	o.e.ov.mu.Unlock()
	if _, err := o.e.planner.Take(storage); !errors.Is(err, plan.ErrPlanUsed) {
		t.Errorf("the storage plan was not spent: %v", err)
	}
	// A second try says the plan is used, not that it is expired again.
	if _, err := o.e.ExecuteOverview(context.Background(), p.ID, false, OverviewRunOptions{}, nil, nil); !errors.Is(err, plan.ErrPlanUsed) {
		t.Errorf("second try: %v", err)
	}
}

// ---- pruning ------------------------------------------------------------------------

func TestOverviewForgetsOldSessionsAndPlans(t *testing.T) {
	o := newOvEnv(t, nil)
	res := o.mustRun()
	cache := o.itemID(res, "Library/Caches/Plain")
	p, err := o.e.PlanOverview(OverviewPlanRequest{Session: res.Session.ID(), Items: []string{cache}})
	if err != nil {
		t.Fatal(err)
	}
	counts := func() (int, int) {
		o.e.ov.mu.Lock()
		defer o.e.ov.mu.Unlock()
		return len(o.e.ov.sessions), len(o.e.ov.plans)
	}
	if s, pl := counts(); s != 1 || pl != 1 {
		t.Fatalf("%d sessions, %d plans", s, pl)
	}
	// Inside twice the scan limit nothing goes.
	o.e.now = func() time.Time { return time.Now().Add(2*plan.ScanTTL - time.Minute) }
	o.e.pruneOverview()
	if s, pl := counts(); s != 1 || pl != 1 {
		t.Fatalf("pruned too early: %d, %d", s, pl)
	}
	// A new Overview after that time drops both old entries and keeps its own.
	o.e.now = func() time.Time { return time.Now().Add(2*plan.ScanTTL + time.Minute) }
	if _, _, err := o.run(OverviewOptions{}); err != nil {
		t.Fatal(err)
	}
	if s, pl := counts(); s != 1 || pl != 0 {
		t.Errorf("%d sessions, %d plans, want 1 and 0", s, pl)
	}
	if o.e.IsOverviewPlan(p.ID) {
		t.Error("the old plan is still known")
	}
	// Making a plan prunes too.
	o.e.now = func() time.Time { return time.Now().Add(5 * plan.ScanTTL) }
	o.e.ov.mu.Lock()
	o.e.ov.plans["old"] = &overviewPlan{id: "old", created: time.Now()}
	o.e.ov.mu.Unlock()
	_, _ = o.e.PlanOverview(OverviewPlanRequest{Session: "nope", Items: []string{"x"}})
	if _, pl := counts(); pl != 1 {
		t.Errorf("a plan request did not prune: %d plans", pl)
	}
}

// ---- the run log names the plan the client saw ---------------------------------------

func TestExecuteOverviewLogsTheOverviewPlanID(t *testing.T) {
	o := newOvEnv(t, nil)
	res := o.mustRun()
	p := o.rowsAndStoragePlan(res)
	if _, err := o.e.ExecuteOverview(context.Background(), p.ID, false, OverviewRunOptions{StartupCount: ptr(2)}, nil, nil); err != nil {
		t.Fatal(err)
	}
	var runs []records.Run
	err := o.e.Records().ReadEntries(func(en records.Entry) error {
		if en.Run != nil {
			runs = append(runs, *en.Run)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 1 || runs[0].Plan != p.ID || runs[0].Plan == p.Storage.ID {
		t.Errorf("run lines %+v, want plan %s (storage plan %s)", runs, p.ID, p.Storage.ID)
	}
}

// Privacy removes traces, not space. It is ready for the window, and no Overview scans, counts or plans it,
// whatever traces lie in the home.
func TestOverviewNeverScansPrivacy(t *testing.T) {
	o := newOvEnv(t, nil)
	if !o.e.cat.ModuleReady("privacy") {
		t.Fatal("privacy is not ready")
	}
	put(t, filepath.Join(o.home, "Library/Application Support/Google/Chrome/Default/History"), "h")
	put(t, filepath.Join(o.home, "Library/Application Support/Google/Chrome/Default/Cookies"), "c")
	put(t, filepath.Join(o.home, "Library/Application Support/com.apple.sharedfilelist/com.apple.LSSharedFileList.RecentDocuments.sfl3"), "r")
	if got := o.e.OverviewModules(); len(got) == 0 || containsString(got, "privacy") {
		t.Errorf("modules of the Overview: %v", got)
	}
	res, _, err := o.run(OverviewOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range res.Session.Items() {
		if it.Module == "privacy" {
			t.Errorf("the Overview found %s", it.Path)
		}
	}
	for _, m := range res.Session.Modules() {
		if m == "privacy" {
			t.Error("the Overview scanned privacy")
		}
	}
}

// Review finding 7: Files is never a step of the Overview, also when the module is
// ready. The Overview would otherwise walk the whole home and show items that its
// own plan refuses.
func TestOverviewHasNoFilesStepEvenWhenFilesIsReady(t *testing.T) {
	o := newOvEnv(t, nil)
	catalogue.SetModuleReadyForTest(o.e.cat, "files", true)
	if !o.e.cat.ModuleReady("files") {
		t.Fatal("the test did not make Files ready")
	}
	if got := o.e.OverviewModules(); reflect.DeepEqual(got, nil) || containsString(got, "files") {
		t.Errorf("modules of the Overview: %v", got)
	}
	// A file that Files would offer.
	big := make([]byte, 60_000_000)
	if err := os.WriteFile(filepath.Join(o.home, "Movies-big.bin"), big, 0o644); err != nil {
		t.Fatal(err)
	}
	res, ev, err := o.run(OverviewOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range ev.recs {
		if r.ID == "files" {
			t.Errorf("a files step: %+v", r)
		}
	}
	for _, m := range res.Session.Modules() {
		if m == "files" {
			t.Errorf("the session scanned files: %v", res.Session.Modules())
		}
	}
	for _, it := range res.Session.Items() {
		if it.Module == "files" {
			t.Errorf("a files item in the Overview: %s", it.Path)
		}
	}
	// Naming it as a step to skip is an unknown step.
	if _, _, err := o.run(OverviewOptions{Skip: []string{"files"}}); !errors.Is(err, ErrUnknownStep) {
		t.Errorf("skip files: %v", err)
	}
}

func containsString(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// A plug-in is chosen on its own: no Overview scans, counts or plans it.
func TestOverviewNeverScansExtensions(t *testing.T) {
	o := newOvEnv(t, nil)
	put(t, filepath.Join(o.home, "Library/PreferencePanes/A.prefPane/Contents/f"), "x")
	if got := o.e.OverviewModules(); len(got) == 0 || containsString(got, "extensions") {
		t.Errorf("modules of the Overview: %v", got)
	}
	res, _, err := o.run(OverviewOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range res.Session.Items() {
		if it.Module == "extensions" {
			t.Errorf("the Overview found %s", it.Path)
		}
	}
	for _, m := range res.Session.Modules() {
		if m == "extensions" {
			t.Error("the Overview scanned extensions")
		}
	}
}
