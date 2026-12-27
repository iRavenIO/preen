//go:build preentest

package scanner

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/apps"
	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/owner"
)

var fiveModules = []string{"cleanup", "developer", "virtual-machines", "ai-models", "applications"}

func stepsOf(mods ...string) []Step {
	var out []Step
	for _, m := range mods {
		out = append(out, Step{Module: m})
	}
	return out
}

// setSeam installs a step seam for one test.
func setSeam(t *testing.T, f func(ctx context.Context, module string) error) {
	t.Helper()
	prev := afterStepWork
	afterStepWork = f
	t.Cleanup(func() { afterStepWork = prev })
}

// fiveFix is a fake home with something in each of the five ready modules.
func fiveFix(t *testing.T) *appsFix {
	t.Helper()
	f := newAppsFix(t)
	// Cleanup: a cache of an installed app, one plain cache, a log, the Trash.
	mkfile(t, filepath.Join(f.home, "Library/Caches/com.acme.foo/data"), 5000)
	mkfile(t, filepath.Join(f.home, "Library/Caches/Plain/data"), 5000)
	mkfile(t, filepath.Join(f.home, "Library/Logs/app.log"), 3000)
	mkfile(t, filepath.Join(f.home, ".Trash/trashed"), 2000)
	// Developer, Virtual Machines, AI Models.
	mkfile(t, filepath.Join(f.home, "Library/Developer/Xcode/DerivedData/Proj-abc/Build/x"), 8000)
	// Device support folders are kept back until their entry is done (the
	// newest is left unticked), so they reach the session in one release.
	for _, v := range []string{"16.0 (20A1)", "17.0 (21A1)", "17.5 (21F79)"} {
		mkfile(t, filepath.Join(f.home, "Library/Developer/Xcode/iOS DeviceSupport", v, "x"), 4000)
	}
	mkfile(t, filepath.Join(f.home, "Library/Group Containers/HUC928SN6S.dev.orbstack/data/disk"), 9000)
	mkfile(t, filepath.Join(f.home, ".cache/huggingface/hub/models--foo--bar/blobs/x"), 7000)
	// Applications: an app with a part and an old open date, one with no date,
	// and a leftover of an app that is gone.
	a := f.app("", "Acme Foo", "com.acme.foo")
	f.nested(a, "Contents/Frameworks/Helper.app", "com.acme.foo.helper")
	mkfile(t, filepath.Join(a, "Contents/Resources/big.bin"), 30000)
	f.app("", "Quiet App", "com.acme.quiet")
	f.data("Library/Application Support/com.acme.foo")
	f.data("Library/Application Support/com.gone.app")
	f.age("Library/Application Support/com.gone.app", 90)
	f.evidence("com.gone.app")
	t.Cleanup(apps.SetLastOpenedForTest(func(p string) (time.Time, bool) {
		if strings.HasSuffix(p, "/Acme Foo.app") {
			return appsNow.AddDate(0, -7, 0), true
		}
		return time.Time{}, false
	}))
	return f
}

func (f *appsFix) five() *Scanner {
	sc := f.scanner()
	sc.List = noLists
	sc.Owners = fakeOwners(map[string]string{"com.acme.foo": "Acme Foo"})
	return sc
}

// plainView is an item with the fields that differ between sessions cleared.
func plainView(items []Item) []Item {
	out := make([]Item, len(items))
	for i, it := range items {
		it.ID, it.Session, it.AppKey, it.AppKeys = "", "", "", nil
		out[i] = it
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Path != out[j].Path {
			return out[i].Path < out[j].Path
		}
		return out[i].RuleID+out[i].Part < out[j].RuleID+out[j].Part
	})
	return out
}

func notesView(s *Session) []RuleNote {
	var out []RuleNote
	for _, n := range s.Notes() {
		if n.Reason != ReasonStepStopped {
			out = append(out, n)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		return strings.Join([]string{a.RuleID, a.Path, a.Reason, a.Detail}, "\x00") < strings.Join([]string{b.RuleID, b.Path, b.Reason, b.Detail}, "\x00")
	})
	return out
}

func runSteps(t *testing.T, sc *Scanner, steps []Step, hooks StepHooks) *Session {
	t.Helper()
	s, err := sc.ScanSteps(context.Background(), steps, nil, hooks)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func stateOf(s *Session, id string) StepState {
	for _, r := range s.Steps() {
		if r.ID == id {
			return r.State
		}
	}
	return ""
}

// ---- the same findings ------------------------------------------------------

func TestStepsFindWhatAPlainScanFinds(t *testing.T) {
	f := fiveFix(t)
	plain := f.scanWith(f.five(), fiveModules...)
	if len(plain.Items()) < 10 {
		t.Fatalf("the fake home gives only %d items: %v", len(plain.Items()), rels(f.home, plain.Items()))
	}
	mods := map[string]bool{}
	for _, it := range plain.Items() {
		mods[it.Module] = true
	}
	for _, m := range fiveModules {
		if !mods[m] {
			t.Errorf("the plain scan has no item of %s; the test would prove nothing for it", m)
		}
	}
	orders := [][]string{
		fiveModules,
		{"applications", "ai-models", "virtual-machines", "developer", "cleanup"},
	}
	for _, order := range orders {
		got := runSteps(t, f.five(), stepsOf(order...), StepHooks{})
		if got.State() != Finished {
			t.Fatalf("%v: state %v", order, got.State())
		}
		if !reflect.DeepEqual(plainView(got.Items()), plainView(plain.Items())) {
			t.Errorf("%v: items differ\n steps: %v\n plain: %v", order, rels(f.home, got.Items()), rels(f.home, plain.Items()))
		}
		if !reflect.DeepEqual(notesView(got), notesView(plain)) {
			t.Errorf("%v: notes differ\n steps: %+v\n plain: %+v", order, notesView(got), notesView(plain))
		}
		if !reflect.DeepEqual(got.Groups(), plain.Groups()) && len(order) > 0 && order[0] == "cleanup" {
			t.Errorf("groups differ\n steps: %+v\n plain: %+v", got.Groups(), plain.Groups())
		}
		if len(got.IndexApps()) != len(plain.IndexApps()) {
			t.Errorf("index apps %d, plain %d", len(got.IndexApps()), len(plain.IndexApps()))
		}
	}
}

func TestCacheOfAnInstalledAppStaysCleanups(t *testing.T) {
	f := fiveFix(t)
	s := runSteps(t, f.five(), stepsOf(fiveModules...), StepHooks{})
	cache := byRel(t, f.home, s, "Library/Caches/com.acme.foo")
	if cache.Module != "cleanup" {
		t.Errorf("the cache of an installed app is item of %s", cache.Module)
	}
	// The same, with the applications step first.
	s = runSteps(t, f.five(), stepsOf("applications", "cleanup"), StepHooks{})
	if cache := byRel(t, f.home, s, "Library/Caches/com.acme.foo"); cache.Module != "cleanup" {
		t.Errorf("applications first: the cache is item of %s", cache.Module)
	}
}

// ---- order, events, counters -------------------------------------------------

func TestStepEventsAndRecords(t *testing.T) {
	f := fiveFix(t)
	var events []StepRecord
	var stages []string
	hooks := StepHooks{
		Step:  func(r StepRecord) { events = append(events, r) },
		Stage: func(m, st string) { stages = append(stages, m+"/"+st) },
	}
	s := runSteps(t, f.five(), stepsOf(fiveModules...), hooks)

	type ev struct {
		id    string
		state StepState
	}
	var got []ev
	for _, e := range events {
		got = append(got, ev{e.ID, e.State})
	}
	var want []ev
	for _, m := range fiveModules {
		want = append(want, ev{m, StepWaiting})
	}
	for _, m := range fiveModules {
		want = append(want, ev{m, StepRunning}, ev{m, StepDone})
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("events\n got %v\nwant %v", got, want)
	}
	steps := s.Steps()
	if len(steps) != len(fiveModules) {
		t.Fatalf("%d records", len(steps))
	}
	per := map[string]int{}
	size := map[string]int64{}
	for _, it := range s.Items() {
		per[it.Module]++
		size[it.Module] += it.SizeOnDisk
	}
	for i, r := range steps {
		if r.ID != fiveModules[i] || r.State != StepDone || r.Err != nil || r.Started.IsZero() || r.Ended.IsZero() {
			t.Errorf("record %d: %+v", i, r)
		}
		if r.Items != per[r.ID] || r.Bytes != size[r.ID] || r.Items == 0 {
			t.Errorf("%s: counters %d items %d bytes, want %d and %d", r.ID, r.Items, r.Bytes, per[r.ID], size[r.ID])
		}
	}
	held := 0
	for _, it := range s.Items() {
		if it.RuleID == "developer.xcode.device-support" {
			held++
		}
	}
	if held != 3 {
		t.Errorf("%d device support items, want 3 (the kept-back ones must be counted too)", held)
	}
	if len(stages) != 3 || stages[0] != "applications/app-index" {
		t.Errorf("stages %v", stages)
	}
	// The events are copies: the running one has no end yet.
	for _, e := range events {
		if e.State == StepRunning && !e.Ended.IsZero() {
			t.Errorf("running event with an end time: %+v", e)
		}
	}
}

func TestStepsStartOneAtATime(t *testing.T) {
	f := fiveFix(t)
	running := 0
	maxRunning := 0
	var order []string
	hooks := StepHooks{Step: func(r StepRecord) {
		switch {
		case r.State == StepRunning:
			running++
			order = append(order, r.ID)
		case r.State.Ended():
			running--
		}
		if running > maxRunning {
			maxRunning = running
		}
	}}
	runSteps(t, f.five(), stepsOf(fiveModules...), hooks)
	if maxRunning != 1 || !reflect.DeepEqual(order, fiveModules) {
		t.Errorf("max running %d, order %v", maxRunning, order)
	}
}

func TestPlainScanHasNoSteps(t *testing.T) {
	f := fiveFix(t)
	s := f.scanWith(f.five(), "cleanup")
	if len(s.Steps()) != 0 {
		t.Errorf("steps %v", s.Steps())
	}
}

func TestStepErrorsBeforeAnythingIsWalked(t *testing.T) {
	f := newAppsFix(t)
	sc := f.five()
	if _, err := sc.ScanSteps(context.Background(), nil, nil, StepHooks{}); !errors.Is(err, ErrUnknownModule) {
		t.Errorf("no steps: %v", err)
	}
	if s, err := sc.ScanSteps(context.Background(), stepsOf("cleanup", "nope"), nil, StepHooks{}); !errors.Is(err, ErrUnknownModule) || s != nil {
		t.Errorf("unknown module: %v %v", s, err)
	}
	if _, err := (&Scanner{}).ScanSteps(context.Background(), stepsOf("cleanup"), nil, StepHooks{}); err == nil {
		t.Error("no catalogue")
	}
	s := runSteps(t, sc, stepsOf("cleanup", "cleanup"), StepHooks{})
	if len(s.Steps()) != 1 {
		t.Errorf("a module named twice: %+v", s.Steps())
	}
}

// ---- failure, limit, skip, cancel, busy ---------------------------------------

func TestFailedStepKeepsItsItemsAndTheOthersRun(t *testing.T) {
	f := fiveFix(t)
	boom := errors.New("boom")
	setSeam(t, func(_ context.Context, m string) error {
		if m == "developer" {
			return boom
		}
		return nil
	})
	var events []StepRecord
	s := runSteps(t, f.five(), stepsOf(fiveModules...), StepHooks{Step: func(r StepRecord) { events = append(events, r) }})
	if s.State() != Finished {
		t.Errorf("session %v", s.State())
	}
	want := map[string]StepState{"cleanup": StepDone, "developer": StepFailed, "virtual-machines": StepDone, "ai-models": StepDone, "applications": StepDone}
	for id, st := range want {
		if got := stateOf(s, id); got != st {
			t.Errorf("%s: %v, want %v", id, got, st)
		}
	}
	dev := s.Steps()[1]
	if !errors.Is(dev.Err, boom) || dev.Ended.IsZero() || dev.Items == 0 {
		t.Errorf("developer record %+v", dev)
	}
	byRule := map[string]bool{}
	for _, it := range s.Items() {
		byRule[it.Module] = true
	}
	for _, m := range fiveModules {
		if !byRule[m] {
			t.Errorf("no item of %s", m)
		}
	}
	if !hasNoteDetail(s, "developer", ReasonStepStopped, "failed") {
		t.Errorf("no step-stopped note: %+v", s.Notes())
	}
	for _, n := range s.Notes() {
		if n.Reason == ReasonStepStopped && n.RuleID != "developer" {
			t.Errorf("unexpected note %+v", n)
		}
	}
	last := events[len(events)-1]
	if last.ID != "applications" || last.State != StepDone {
		t.Errorf("last event %+v", last)
	}
}

func hasNoteDetail(s *Session, rule, reason, detail string) bool {
	for _, n := range s.Notes() {
		if n.RuleID == rule && n.Reason == reason && n.Detail == detail {
			return true
		}
	}
	return false
}

func TestStepEndsAtItsLimit(t *testing.T) {
	f := fiveFix(t)
	setSeam(t, func(ctx context.Context, m string) error {
		if m == "developer" {
			<-ctx.Done()
			return ctx.Err()
		}
		return nil
	})
	steps := stepsOf(fiveModules...)
	steps[1].Limit = 50 * time.Millisecond
	steps[0].Limit = time.Hour // a limit that is not reached
	start := time.Now()
	s := runSteps(t, f.five(), steps, StepHooks{})
	if time.Since(start) > 30*time.Second {
		t.Error("the limit did not end the step")
	}
	if s.State() != Finished {
		t.Errorf("session %v", s.State())
	}
	if got := stateOf(s, "developer"); got != StepTimedOut {
		t.Errorf("developer %v", got)
	}
	for _, id := range []string{"cleanup", "virtual-machines", "ai-models", "applications"} {
		if got := stateOf(s, id); got != StepDone {
			t.Errorf("%s: %v", id, got)
		}
	}
	if !hasNoteDetail(s, "developer", ReasonStepStopped, "timed-out") {
		t.Errorf("notes %+v", s.Notes())
	}
	if s.Steps()[1].Err != nil || s.Steps()[1].Items == 0 {
		t.Errorf("record %+v", s.Steps()[1])
	}
}

// A tool that never answers: the step's limit ends the wait for it, the
// walked items of the step stay and the next step runs.
func TestStepEndsAtItsLimitWhileAToolIsSlow(t *testing.T) {
	f := fiveFix(t)
	mkfile(t, filepath.Join(f.home, "Library/Developer/Xcode/DerivedData/Other/x"), 100)
	sc := f.five()
	sc.List = func(ctx context.Context, tl catalogue.Tool, name string) ([]owner.Record, error) {
		if tl.ID == "xcrun" {
			<-ctx.Done()
			return nil, ctx.Err()
		}
		return nil, nil
	}
	steps := stepsOf("developer", "ai-models")
	steps[0].Limit = 2 * time.Second // long enough for the walk on a busy Mac
	s := runSteps(t, sc, steps, StepHooks{})
	if stateOf(s, "developer") != StepTimedOut || stateOf(s, "ai-models") != StepDone {
		t.Errorf("states %+v", s.Steps())
	}
	if _, ok := itemAt(s, f.home, "Library/Developer/Xcode/DerivedData/Other"); !ok {
		t.Errorf("walked items lost: %v", rels(f.home, s.Items()))
	}
	if s.Steps()[0].Items == 0 {
		t.Errorf("counters %+v", s.Steps()[0])
	}
}

func itemAt(s *Session, home, rel string) (Item, bool) {
	for _, it := range s.Items() {
		if r, _ := filepath.Rel(home, it.Path); r == rel {
			return it, true
		}
	}
	return Item{}, false
}

func TestSkipARunningStep(t *testing.T) {
	f := fiveFix(t)
	inWork := make(chan string, 8)
	setSeam(t, func(ctx context.Context, m string) error {
		if m == "virtual-machines" {
			inWork <- m
			<-ctx.Done()
			return ctx.Err()
		}
		return nil
	})
	skips := map[string]func(){}
	var mu sync.Mutex
	hooks := StepHooks{Begin: func(id string, skip func()) {
		mu.Lock()
		skips[id] = skip
		mu.Unlock()
	}}
	done := make(chan *Session)
	go func() {
		s, err := f.five().ScanSteps(context.Background(), stepsOf(fiveModules...), nil, hooks)
		if err != nil {
			t.Error(err)
		}
		done <- s
	}()
	<-inWork
	mu.Lock()
	skip := skips["virtual-machines"]
	mu.Unlock()
	skip()
	s := <-done
	skip() // after the end: nothing happens
	if s.State() != Finished {
		t.Errorf("session %v", s.State())
	}
	want := map[string]StepState{"cleanup": StepDone, "developer": StepDone, "virtual-machines": StepSkipped, "ai-models": StepDone, "applications": StepDone}
	for id, st := range want {
		if got := stateOf(s, id); got != st {
			t.Errorf("%s: %v, want %v", id, got, st)
		}
	}
	if !hasNoteDetail(s, "virtual-machines", ReasonStepStopped, "skipped") {
		t.Errorf("notes %+v", s.Notes())
	}
	if len(skips) != len(fiveModules) {
		t.Errorf("Begin was called for %d steps", len(skips))
	}
}

func TestSkipAWaitingStep(t *testing.T) {
	f := fiveFix(t)
	var asked []string
	var begun []string
	hooks := StepHooks{
		Skip:  func(id string) bool { asked = append(asked, id); return id == "ai-models" },
		Begin: func(id string, _ func()) { begun = append(begun, id) },
	}
	s := runSteps(t, f.five(), stepsOf(fiveModules...), hooks)
	if stateOf(s, "ai-models") != StepSkipped || stateOf(s, "applications") != StepDone {
		t.Errorf("steps %+v", s.Steps())
	}
	rec := s.Steps()[3]
	if !rec.Started.IsZero() || rec.Ended.IsZero() || rec.Items != 0 {
		t.Errorf("skipped record %+v", rec)
	}
	if !reflect.DeepEqual(asked, fiveModules) || reflect.DeepEqual(begun, fiveModules) || len(begun) != 4 {
		t.Errorf("asked %v begun %v", asked, begun)
	}
	for _, it := range s.Items() {
		if it.Module == "ai-models" {
			t.Errorf("an item of a skipped step: %s", it.Path)
		}
	}
	if !hasNoteDetail(s, "ai-models", ReasonStepStopped, "skipped") {
		t.Errorf("a skipped step has no note: %+v", s.Notes())
	}
}

func TestCancelEndsTheWholeScan(t *testing.T) {
	f := fiveFix(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	setSeam(t, func(c context.Context, m string) error {
		if m == "developer" {
			cancel()
			<-c.Done()
			return c.Err()
		}
		return nil
	})
	var events []StepRecord
	s, err := f.five().ScanSteps(ctx, stepsOf(fiveModules...), nil, StepHooks{Step: func(r StepRecord) { events = append(events, r) }})
	if !errors.Is(err, context.Canceled) || s == nil || s.State() != Cancelled {
		t.Fatalf("state %v err %v", s, err)
	}
	want := []StepState{StepDone, StepCancelled, StepCancelled, StepCancelled, StepCancelled}
	var got []StepState
	for _, r := range s.Steps() {
		got = append(got, r.State)
		if r.Ended.IsZero() {
			t.Errorf("%s has no end time", r.ID)
		}
	}
	ends := map[string]int{}
	for _, e := range events {
		if e.State.Ended() {
			ends[e.ID]++
		}
	}
	for _, m := range fiveModules {
		if ends[m] != 1 {
			t.Errorf("%s: %d end events", m, ends[m])
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("states %v, want %v", got, want)
	}
	for _, n := range s.Notes() {
		if n.Reason == ReasonStepStopped {
			t.Errorf("a cancelled scan has a step-stopped note: %+v", n)
		}
	}
}

func TestAlreadyCancelledStepScan(t *testing.T) {
	f := fiveFix(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	s, err := f.five().ScanSteps(ctx, stepsOf("cleanup", "developer"), nil, StepHooks{})
	if !errors.Is(err, context.Canceled) || s.State() != Cancelled || len(s.Items()) != 0 {
		t.Fatalf("%v %v", s.State(), err)
	}
	for _, r := range s.Steps() {
		if r.State != StepCancelled || r.Ended.IsZero() {
			t.Errorf("%+v", r)
		}
	}
}

func TestCancelFromEmitInAStep(t *testing.T) {
	f := fiveFix(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	n := 0
	s, err := f.five().ScanSteps(ctx, stepsOf(fiveModules...), func(Item) {
		if n++; n == 1 {
			cancel()
		}
	}, StepHooks{})
	if !errors.Is(err, context.Canceled) || s.State() != Cancelled {
		t.Fatalf("%v %v", s.State(), err)
	}
	if got := stateOf(s, "cleanup"); got != StepCancelled {
		t.Errorf("cleanup %v", got)
	}
	if stateOf(s, "applications") != StepCancelled {
		t.Errorf("applications %v", stateOf(s, "applications"))
	}
}

func TestBusyModuleIsNotScanned(t *testing.T) {
	f := fiveFix(t)
	steps := stepsOf(fiveModules...)
	steps[2].Busy = true
	var events []StepRecord
	s := runSteps(t, f.five(), steps, StepHooks{Step: func(r StepRecord) { events = append(events, r) }})
	if stateOf(s, "virtual-machines") != StepBusy {
		t.Errorf("steps %+v", s.Steps())
	}
	for _, id := range []string{"cleanup", "developer", "ai-models", "applications"} {
		if stateOf(s, id) != StepDone {
			t.Errorf("%s %v", id, stateOf(s, id))
		}
	}
	for _, it := range s.Items() {
		if it.Module == "virtual-machines" {
			t.Errorf("item of the busy module: %s", it.Path)
		}
	}
	for _, m := range s.Modules() {
		if m == "virtual-machines" {
			t.Error("the busy module is in the session")
		}
	}
	for _, g := range s.Groups() {
		if g.ID == "docker" {
			t.Errorf("group of the busy module: %+v", g)
		}
	}
	// The busy step is published once, as busy, and never runs.
	busy := 0
	for _, e := range events {
		if e.ID == "virtual-machines" {
			busy++
			if e.State != StepBusy {
				t.Errorf("event %+v", e)
			}
		}
	}
	if busy != 1 {
		t.Errorf("%d events for the busy step", busy)
	}
}

func TestStepModeOwnersAreReadOnce(t *testing.T) {
	f := fiveFix(t)
	sc := f.five()
	calls := 0
	inner := sc.Owners
	sc.Owners = func() (OwnerCheck, error) { calls++; return inner() }
	runSteps(t, sc, stepsOf(fiveModules...), StepHooks{})
	if calls != 1 {
		t.Errorf("%d process snapshots", calls)
	}
}

// ---- the unused field ------------------------------------------------------

func TestUnusedFieldOfBundles(t *testing.T) {
	f := newAppsFix(t)
	cutoff := time.Date(2026, 5, 14, 12, 0, 0, 0, time.UTC) // appsNow less six months
	dates := map[string]time.Time{
		"Old.app":       cutoff.Add(-time.Second),
		"Edge.app":      cutoff,
		"Recent.app":    cutoff.Add(time.Second),
		"Opened.app":    appsNow.Add(-time.Hour),
		"OtherZone.app": cutoff.Add(-time.Second).In(time.FixedZone("x", 5*3600)),
	}
	for name := range dates {
		n := strings.TrimSuffix(name, ".app")
		f.app("", n, "com.acme."+strings.ToLower(n))
	}
	f.app("", "NoDate", "com.acme.nodate")
	t.Cleanup(apps.SetLastOpenedForTest(func(p string) (time.Time, bool) {
		for name, d := range dates {
			if strings.HasSuffix(p, "/"+name) {
				return d, true
			}
		}
		return time.Time{}, false
	}))
	check := func(label string, s *Session) {
		t.Helper()
		bs := bundles(s)
		want := map[string]bool{"Old.app": true, "OtherZone.app": true}
		for _, n := range []string{"Old.app", "Edge.app", "Recent.app", "Opened.app", "OtherZone.app", "NoDate.app"} {
			b, ok := bs[n]
			if !ok {
				t.Fatalf("%s: no bundle %s", label, n)
			}
			if b.Unused != want[n] {
				t.Errorf("%s: %s unused = %v (last %v)", label, n, b.Unused, b.LastUsed)
			}
		}
		for _, it := range s.Items() {
			if it.Unused && it.RuleID != apps.RuleBundle {
				t.Errorf("%s: unused set on %s %s", label, it.RuleID, it.Path)
			}
		}
	}
	check("plain", f.scan())
	sc := f.scanner()
	check("steps", runSteps(t, sc, stepsOf("applications"), StepHooks{}))
	// A later clock moves the line.
	sc.Now = func() time.Time { return appsNow.Add(48 * time.Hour) }
	s := runSteps(t, sc, stepsOf("applications"), StepHooks{})
	if !bundles(s)["Edge.app"].Unused || !bundles(s)["Recent.app"].Unused {
		t.Error("the scan's clock is not the one used")
	}
	if bundles(s)["NoDate.app"].Unused {
		t.Error("an app with no date was judged")
	}
}

func TestStepScanChangesNothing(t *testing.T) {
	f := fiveFix(t)
	before := snapshot(t, f.home)
	runSteps(t, f.five(), stepsOf(fiveModules...), StepHooks{})
	if after := snapshot(t, f.home); !reflect.DeepEqual(before, after) {
		t.Errorf("the home changed:\n before %v\n after %v", before, after)
	}
}

// ---- ownership of a path ---------------------------------------------------

// offeredElsewhere says whether the scan wrote the note that leaves the path
// to another module.
func offeredElsewhere(s *Session, home, rel string) bool {
	for _, n := range s.Notes() {
		if n.Reason == ReasonOfferedElsewhere && n.Path == filepath.Join(home, rel) {
			return true
		}
	}
	return false
}

// A module whose step was skipped, failed or timed out does not own a path, so
// the app source offers the path itself and nothing is hidden.
func TestPathOfAStoppedModuleIsOfferedByApplications(t *testing.T) {
	const cache = "Library/Caches/com.acme.foo"
	f := fiveFix(t)
	// Control: cleanup finishes and keeps the path.
	s := runSteps(t, f.five(), stepsOf("cleanup", "applications"), StepHooks{})
	if !offeredElsewhere(s, f.home, cache) {
		t.Fatalf("control: no offered-elsewhere note for %s: %+v", cache, s.Notes())
	}
	if it := byRel(t, f.home, s, cache); it.Module != "cleanup" {
		t.Fatalf("control: %s", it.Module)
	}

	cases := map[string]struct {
		hooks StepHooks
		steps []Step
		seam  func(context.Context, string) error
		state StepState
	}{
		"skipped before the start": {hooks: StepHooks{Skip: func(id string) bool { return id == "cleanup" }}, state: StepSkipped},
		"failed": {seam: func(_ context.Context, m string) error {
			if m == "cleanup" {
				return errors.New("boom")
			}
			return nil
		}, state: StepFailed},
		"timed out": {seam: func(ctx context.Context, m string) error {
			if m == "cleanup" {
				<-ctx.Done()
				return ctx.Err()
			}
			return nil
		}, steps: []Step{{Module: "cleanup", Limit: 30 * time.Millisecond}, {Module: "applications"}}, state: StepTimedOut},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			setSeam(t, c.seam)
			steps := c.steps
			if steps == nil {
				steps = stepsOf("cleanup", "applications")
			}
			s := runSteps(t, f.five(), steps, c.hooks)
			if got := stateOf(s, "cleanup"); got != c.state {
				t.Fatalf("cleanup %v, want %v", got, c.state)
			}
			if c.state == StepFailed || c.state == StepTimedOut {
				// What cleanup found before it stopped stays its own.
				var held []string
				for _, it := range s.Items() {
					if it.Path == filepath.Join(f.home, cache) {
						held = append(held, it.Module)
					}
				}
				if len(held) != 1 || held[0] != "cleanup" {
					t.Errorf("%s is held by %v, want cleanup once", cache, held)
				}
				for _, n := range s.Notes() {
					if n.Reason == ReasonOfferedElsewhere && !slices.ContainsFunc(s.Items(), func(i Item) bool { return i.Path == n.Path }) {
						t.Errorf("a note for a path that no item has: %+v", n)
					}
				}
				return
			}
			if offeredElsewhere(s, f.home, cache) {
				t.Errorf("a path is left to a module that did not run: %+v", s.Notes())
			}
			it := byRel(t, f.home, s, cache)
			if it.Module != "applications" {
				t.Errorf("%s is an item of %s, want applications", cache, it.Module)
			}
		})
	}
}

// ---- the clock, the stage hook ------------------------------------------------

func TestUnusedUsesOneClockPerScan(t *testing.T) {
	f := newAppsFix(t)
	cutoff := time.Date(2026, 5, 14, 12, 0, 0, 0, time.UTC)
	f.app("", "Edge", "com.acme.edge")
	f.app("", "Recent", "com.acme.recent")
	t.Cleanup(apps.SetLastOpenedForTest(func(p string) (time.Time, bool) {
		switch {
		case strings.HasSuffix(p, "/Edge.app"):
			return cutoff, true
		case strings.HasSuffix(p, "/Recent.app"):
			return cutoff.Add(time.Second), true
		}
		return time.Time{}, false
	}))
	sc := f.scanner()
	calls := 0
	sc.Now = func() time.Time {
		calls++
		if calls == 1 {
			return appsNow
		}
		return appsNow.Add(48 * time.Hour) // a clock that moves on
	}
	for label, s := range map[string]*Session{
		"steps": runSteps(t, sc, stepsOf("applications"), StepHooks{}),
	} {
		for n, b := range bundles(s) {
			if b.Unused {
				t.Errorf("%s: %s judged with a later clock", label, n)
			}
		}
	}
	calls = 0
	for n, b := range bundles(f.scanWith(sc)) {
		if b.Unused {
			t.Errorf("plain: %s judged with a later clock", n)
		}
	}
}

func TestStepScanFallsBackToTheScannersStageHook(t *testing.T) {
	f := fiveFix(t)
	sc := f.five()
	var stages []string
	sc.Stage = func(m, st string) { stages = append(stages, m+"/"+st) }
	runSteps(t, sc, stepsOf("applications"), StepHooks{})
	if len(stages) != 3 {
		t.Errorf("stages %v", stages)
	}
	stages = nil
	var own []string
	runSteps(t, sc, stepsOf("applications"), StepHooks{Stage: func(m, st string) { own = append(own, st) }})
	if len(stages) != 0 || len(own) != 3 {
		t.Errorf("the hook of the call must win: %v %v", stages, own)
	}
}

func TestStepScanHandsOutItsSessionFirst(t *testing.T) {
	f := fiveFix(t)
	var got *Session
	var firstEvent bool
	hooks := StepHooks{
		Session: func(s *Session) { got = s },
		Step: func(StepRecord) {
			if got != nil {
				firstEvent = true
			}
		},
	}
	s := runSteps(t, f.five(), stepsOf("cleanup"), hooks)
	if got != s || !firstEvent {
		t.Errorf("session handed out: %v, before the first step event: %v", got == s, firstEvent)
	}
}
