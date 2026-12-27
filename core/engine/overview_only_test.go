//go:build preentest

package engine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/executor"
	"github.com/iRavenIO/preen/core/memory"
	"github.com/iRavenIO/preen/core/overview"
	"github.com/iRavenIO/preen/core/plan"
	"github.com/iRavenIO/preen/core/scanner"
	"github.com/iRavenIO/preen/core/startup"
)

// onlyEnv is an Overview engine whose clock can be moved ahead and that counts
// the readings of memory and startup.
type onlyEnv struct {
	*ovEnv
	off       atomic.Int64 // nanoseconds added to the real clock
	memN      atomic.Int32
	startN    atomic.Int32
	memFail   atomic.Bool
	cancelMem func()
}

func newOnlyEnv(t *testing.T) *onlyEnv {
	t.Helper()
	o := &onlyEnv{}
	o.ovEnv = newOvEnv(t, func(s *seams) {
		s.now = func() time.Time { return time.Now().Add(time.Duration(o.off.Load())) }
		s.memTake = func(ctx context.Context) (*memory.Snapshot, error) {
			o.memN.Add(1)
			if o.cancelMem != nil {
				o.cancelMem()
				<-ctx.Done()
				return nil, ctx.Err()
			}
			if o.memFail.Load() {
				return nil, errors.New("memory boom")
			}
			return memory.Take(ctx)
		}
		s.startTake = func(ctx context.Context) (*startup.Snapshot, error) {
			o.startN.Add(1)
			return startup.Take(ctx)
		}
	})
	return o
}

func (o *onlyEnv) ahead(d time.Duration) { o.off.Store(int64(d)) }

func itemsOf(s *scanner.Session, module string) map[string]scanner.Item {
	out := map[string]scanner.Item{}
	for _, it := range s.Items() {
		if it.Module == module {
			out[it.ID] = it
		}
	}
	return out
}

func recOf(steps []scanner.StepRecord, id string) scanner.StepRecord {
	for _, r := range steps {
		if r.ID == id {
			return r
		}
	}
	return scanner.StepRecord{}
}

// Only the named steps are scanned; every other step is published with its
// carried record before the first scanned step starts.
func TestOverviewOnlyScansNamedSteps(t *testing.T) {
	o := newOnlyEnv(t)
	base := o.mustRun()
	o.memN.Store(0)
	o.startN.Store(0)
	res, ev, err := o.run(OverviewOptions{Only: []string{"developer", "memory"}, Base: base.Session.ID()})
	if err != nil {
		t.Fatal(err)
	}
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
	want = append(want, e{"developer", scanner.StepRunning}, e{"developer", scanner.StepDone})
	for _, id := range []string{"cleanup", "virtual-machines", "ai-models", "applications"} {
		want = append(want, e{id, scanner.StepDone})
	}
	want = append(want, e{"memory", scanner.StepRunning}, e{"memory", scanner.StepDone}, e{"startup", scanner.StepDone})
	if !reflect.DeepEqual(got, want) {
		t.Errorf("events\n got %v\nwant %v", got, want)
	}
	if o.memN.Load() != 1 || o.startN.Load() != 0 {
		t.Errorf("memory read %d times, startup %d times", o.memN.Load(), o.startN.Load())
	}
	// The developer items are new, the cleanup items are the base's.
	for id := range itemsOf(res.Session, "developer") {
		if _, ok := base.Session.Item(id); ok {
			t.Errorf("developer item %s was carried, not scanned", id)
		}
	}
	if len(itemsOf(res.Session, "developer")) == 0 {
		t.Error("developer found nothing")
	}
	for id := range itemsOf(base.Session, "cleanup") {
		if _, ok := res.Session.Item(id); !ok {
			t.Errorf("cleanup item %s was not carried", id)
		}
	}
	if res.Startup == nil || res.Startup.ID != base.Startup.ID {
		t.Error("the startup snapshot was not carried")
	}
	if res.Memory == nil || res.Memory == base.Memory {
		t.Error("memory was not read again")
	}
}

// Every step not named keeps its record, items, groups, notes and readings.
func TestOverviewOnlyCarriesTheRest(t *testing.T) {
	o := newOnlyEnv(t)
	base := o.mustRun()
	res, ev, err := o.run(OverviewOptions{Only: []string{"developer"}, Base: base.Session.ID()})
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range []string{"cleanup", "virtual-machines", "ai-models", "applications"} {
		b, n := itemsOf(base.Session, m), itemsOf(res.Session, m)
		if len(b) != len(n) {
			t.Errorf("%s: %d items in the base, %d carried", m, len(b), len(n))
		}
		for id, it := range b {
			c := n[id]
			if c.Session != res.Session.ID() {
				t.Errorf("%s: the carried item names session %q", it.Path, c.Session)
			}
			c.Session = it.Session
			if !reflect.DeepEqual(c, it) {
				t.Errorf("%s: carried item differs\n base %+v\n now  %+v", it.Path, it, c)
			}
		}
		if br, nr := recOf(base.Steps, m), recOf(res.Steps, m); !reflect.DeepEqual(br, nr) {
			t.Errorf("%s: record %+v, base %+v", m, nr, br)
		}
		if !reflect.DeepEqual(ev.figs[m], figOf(base, m)) {
			t.Errorf("%s: figures %+v, base %+v", m, ev.figs[m], figOf(base, m))
		}
	}
	if !reflect.DeepEqual(res.Session.Groups(), base.Session.Groups()) {
		t.Errorf("groups\n got %+v\nwant %+v", res.Session.Groups(), base.Session.Groups())
	}
	// The same notes; a scanned step adds its notes after the carried ones.
	if a, b := sortedNotes(res.Session), sortedNotes(base.Session); !reflect.DeepEqual(a, b) {
		t.Errorf("notes\n got %v\nwant %v", a, b)
	}
	if res.Memory != base.Memory || res.Startup != base.Startup {
		t.Error("the memory and startup readings were not carried")
	}
	for _, id := range []string{"memory", "startup"} {
		if !reflect.DeepEqual(recOf(base.Steps, id), recOf(res.Steps, id)) {
			t.Errorf("%s: record %+v, base %+v", id, recOf(res.Steps, id), recOf(base.Steps, id))
		}
	}
	if !reflect.DeepEqual(res.Summary.Storage, base.Summary.Storage) {
		t.Errorf("storage summary\n got %+v\nwant %+v", res.Summary.Storage, base.Summary.Storage)
	}
	if !reflect.DeepEqual(res.Session.IndexApps(), base.Session.IndexApps()) {
		t.Error("the app index was not carried")
	}
}

func sortedNotes(s *scanner.Session) []string {
	var out []string
	for _, n := range s.Notes() {
		out = append(out, fmt.Sprintf("%+v", n))
	}
	sort.Strings(out)
	return out
}

func figOf(res *OverviewResult, id string) any {
	for _, s := range res.Summary.Steps {
		if s.ID == id {
			return s.Figures
		}
	}
	return nil
}

// An item that is gone from disk since the base is not carried, and its step's
// counts leave it out.
func TestOverviewOnlyLeavesOutRemovedItems(t *testing.T) {
	o := newOnlyEnv(t)
	base := o.mustRun()
	plain := o.itemID(base, "Library/Caches/Plain")
	size := func() int64 { it, _ := base.Session.Item(plain); return it.SizeOnDisk }()
	if err := os.RemoveAll(filepath.Join(o.home, "Library/Caches/Plain")); err != nil {
		t.Fatal(err)
	}
	res, _, err := o.run(OverviewOptions{Only: []string{"developer"}, Base: base.Session.ID()})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := res.Session.Item(plain); ok {
		t.Error("a removed item was carried")
	}
	br, nr := recOf(base.Steps, "cleanup"), recOf(res.Steps, "cleanup")
	if nr.Items != br.Items-1 || nr.Bytes != br.Bytes-size {
		t.Errorf("cleanup counts %d/%d, base %d/%d, item size %d", nr.Items, nr.Bytes, br.Items, br.Bytes, size)
	}
	if _, err := o.e.PlanOverview(OverviewPlanRequest{Session: res.Session.ID(), Items: []string{plain}}); err != nil {
		t.Fatal(err)
	}
}

// A carried part never gets younger: the session is as old as its oldest part,
// and a plan over it is refused when that part is too old.
func TestOverviewOnlyKeepsOldestTime(t *testing.T) {
	o := newOnlyEnv(t)
	base := o.mustRun()
	bEnd := base.Session.EndedAt()
	o.ahead(10 * time.Minute)
	res, _, err := o.run(OverviewOptions{Only: []string{"developer"}, Base: base.Session.ID()})
	if err != nil {
		t.Fatal(err)
	}
	if got := res.Session.EndedAt(); got.After(bEnd) {
		t.Errorf("the session ends %v, after its oldest part %v", got, bEnd)
	}
	parts := res.Session.PartTimes()
	if !parts["developer"].After(bEnd.Add(9*time.Minute)) || parts["cleanup"].After(bEnd) {
		t.Errorf("part times %v, base end %v", parts, bEnd)
	}
	cache := o.itemID(res, "Library/Caches/Plain")
	o.ahead(plan.ScanTTL + time.Minute)
	if _, err := o.e.PlanOverview(OverviewPlanRequest{Session: res.Session.ID(), Items: []string{cache}}); !errors.Is(err, plan.ErrScanExpired) {
		t.Errorf("a plan over a session with a too old part: %v", err)
	}
	// Carried again, the oldest part still decides.
	o.ahead(12 * time.Minute)
	res2, _, err := o.run(OverviewOptions{Only: []string{"memory"}, Base: res.Session.ID()})
	if err != nil {
		t.Fatal(err)
	}
	if res2.Session.EndedAt().After(bEnd) {
		t.Errorf("carried twice, the session got younger: %v", res2.Session.EndedAt())
	}
	// Every step scanned again: the session is fresh.
	all := append([]string(nil), ovSteps...)
	res3, _, err := o.run(OverviewOptions{Only: all, Base: res2.Session.ID()})
	if err != nil {
		t.Fatal(err)
	}
	if !res3.Session.EndedAt().After(bEnd.Add(11 * time.Minute)) {
		t.Errorf("a full scan again is not fresh: %v", res3.Session.EndedAt())
	}
}

// A base that is too old is refused with the plan's error, and nothing is scanned.
func TestOverviewOnlyTooOldBase(t *testing.T) {
	o := newOnlyEnv(t)
	base := o.mustRun()
	o.ahead(plan.ScanTTL + time.Minute)
	items := 0
	ev := &stepEvents{}
	o.memN.Store(0)
	res, err := o.e.Overview(context.Background(), OverviewOptions{Only: []string{"developer"}, Base: base.Session.ID()},
		OverviewHooks{Item: func(scanner.Item) { items++ }, Step: ev.add})
	if !errors.Is(err, plan.ErrScanExpired) || res != nil {
		t.Fatalf("%v %+v", err, res)
	}
	if err := o.e.CheckOverviewOnly(OverviewOptions{Only: []string{"developer"}, Base: base.Session.ID()}); !errors.Is(err, plan.ErrScanExpired) {
		t.Errorf("check: %v", err)
	}
	if items != 0 || len(ev.recs) != 0 || o.memN.Load() != 0 {
		t.Errorf("something was scanned: %d items, %d step events, %d memory reads", items, len(ev.recs), o.memN.Load())
	}
}

// An unknown base, a base that is not an Overview's and fields that do not go
// together are refused before anything is scanned.
func TestOverviewOnlyUnknownBase(t *testing.T) {
	o := newOnlyEnv(t)
	base := o.mustRun()
	plain, err := o.e.Scan(context.Background(), []string{"cleanup"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	cases := map[string]struct {
		opts OverviewOptions
		want error
	}{
		"unknown":      {OverviewOptions{Only: []string{"developer"}, Base: "nope"}, plan.ErrUnknownSession},
		"plain scan":   {OverviewOptions{Only: []string{"developer"}, Base: plain.ID()}, ErrNotOverviewSession},
		"only alone":   {OverviewOptions{Only: []string{"developer"}}, ErrOverviewOnly},
		"base alone":   {OverviewOptions{Base: base.Session.ID()}, ErrOverviewOnly},
		"empty only":   {OverviewOptions{Only: []string{}, Base: base.Session.ID()}, ErrOverviewOnly},
		"with skip":    {OverviewOptions{Only: []string{"developer"}, Base: base.Session.ID(), Skip: []string{"memory"}}, ErrOverviewOnly},
		"unknown step": {OverviewOptions{Only: []string{"files"}, Base: base.Session.ID()}, ErrOverviewOnly},
		"twice":        {OverviewOptions{Only: []string{"developer", "developer"}, Base: base.Session.ID()}, ErrOverviewOnly},
	}
	for name, c := range cases {
		items := 0
		res, err := o.e.Overview(context.Background(), c.opts, OverviewHooks{Item: func(scanner.Item) { items++ }})
		if !errors.Is(err, c.want) || res != nil || items != 0 {
			t.Errorf("%s: %v (%d items), want %v", name, err, items, c.want)
		}
		if err := o.e.CheckOverviewOnly(c.opts); !errors.Is(err, c.want) {
			t.Errorf("%s: check %v", name, err)
		}
	}
	// The plan gives the same error for the same session.
	_, perr := o.e.PlanOverview(OverviewPlanRequest{Session: "nope", Items: []string{"x"}})
	_, oerr := o.e.Overview(context.Background(), OverviewOptions{Only: []string{"developer"}, Base: "nope"}, OverviewHooks{})
	if perr.Error() != oerr.Error() {
		t.Errorf("plan %q, overview %q", perr, oerr)
	}
}

// A named step that ends busy or failed keeps its part of the base, and its
// event has the state it ended in.
func TestOverviewOnlyBusyStepCarries(t *testing.T) {
	o := newOnlyEnv(t)
	base := o.mustRun()
	o.e.mu.Lock()
	o.e.busy, o.e.running = true, map[string]bool{"cleanup": true}
	o.e.mu.Unlock()
	o.memFail.Store(true)
	res, ev, err := o.run(OverviewOptions{Only: []string{"cleanup", "memory"}, Base: base.Session.ID()})
	if err != nil {
		t.Fatal(err)
	}
	if st := recOf(res.Steps, "cleanup").State; st != scanner.StepBusy {
		t.Errorf("cleanup ended %s", st)
	}
	if st := recOf(res.Steps, "memory").State; st != scanner.StepFailed {
		t.Errorf("memory ended %s", st)
	}
	var last scanner.StepRecord
	for _, r := range ev.recs {
		if r.ID == "cleanup" {
			last = r
		}
	}
	if last.State != scanner.StepBusy {
		t.Errorf("the last cleanup event is %s", last.State)
	}
	b, n := itemsOf(base.Session, "cleanup"), itemsOf(res.Session, "cleanup")
	if len(b) == 0 || len(b) != len(n) {
		t.Errorf("cleanup items: base %d, now %d", len(b), len(n))
	}
	for id := range b {
		if _, ok := n[id]; !ok {
			t.Errorf("cleanup item %s was not carried", id)
		}
	}
	if res.Memory != base.Memory || res.MemoryErr != nil {
		t.Errorf("the base's memory reading was not kept: %v", res.MemoryErr)
	}
	// The plan still takes a cleanup item once the module is free.
	o.e.mu.Lock()
	o.e.busy, o.e.running = false, nil
	o.e.mu.Unlock()
	if _, err := o.e.PlanOverview(OverviewPlanRequest{Session: res.Session.ID(), Items: []string{o.itemID(res, "Library/Caches/Plain")}}); err != nil {
		t.Error(err)
	}
}

// pausedOverview starts a scan of the developer step on a base and holds it at
// its first developer item. The cleanup step is carried. It returns a function
// that lets the scan go on and gives its end.
func (o *onlyEnv) pausedOverview(base *OverviewResult, ctx context.Context) func() error {
	o.t.Helper()
	reached, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	done := make(chan error, 1)
	go func() {
		_, err := o.e.Overview(ctx, OverviewOptions{Only: []string{"developer"}, Base: base.Session.ID()}, OverviewHooks{
			Item: func(it scanner.Item) {
				if it.Module == "developer" {
					once.Do(func() { close(reached) })
					<-release
				}
			},
		})
		done <- err
	}()
	select {
	case <-reached:
	case <-time.After(30 * time.Second):
		o.t.Fatal("the scan did not reach a developer item")
	}
	return func() error {
		close(release)
		return <-done
	}
}

func (o *onlyEnv) scanningCount() int {
	o.e.mu.Lock()
	defer o.e.mu.Unlock()
	return len(o.e.scanning)
}

// A run on a module the Overview carries is held back while the scan lasts.
func TestOverviewOnlyHoldsARunOnACarriedModule(t *testing.T) {
	o := newOnlyEnv(t)
	base := o.mustRun()
	cache := o.itemID(base, "Library/Caches/Plain")
	p, err := o.e.PlanOverview(OverviewPlanRequest{Session: base.Session.ID(), Items: []string{cache}})
	if err != nil {
		t.Fatal(err)
	}
	finish := o.pausedOverview(base, context.Background())
	_, err = o.e.ExecuteOverview(context.Background(), p.ID, true, OverviewRunOptions{}, nil, nil)
	if !errors.Is(err, ErrBusy) {
		t.Errorf("a run on a carried module during the scan: %v", err)
	}
	if err := finish(); err != nil {
		t.Fatal(err)
	}
}

// The hold on a carried module ends with the scan, a cancelled one too.
func TestOverviewOnlyReleasesACarriedModule(t *testing.T) {
	o := newOnlyEnv(t)
	base := o.mustRun()
	cache := o.itemID(base, "Library/Caches/Plain")
	p, err := o.e.PlanOverview(OverviewPlanRequest{Session: base.Session.ID(), Items: []string{cache}})
	if err != nil {
		t.Fatal(err)
	}
	// A scan that ends.
	finish := o.pausedOverview(base, context.Background())
	if n := o.scanningCount(); n == 0 {
		t.Error("nothing is held during the scan")
	}
	if err := finish(); err != nil {
		t.Fatal(err)
	}
	if n := o.scanningCount(); n != 0 {
		t.Errorf("scanning has %d entries after the scan", n)
	}
	if _, err := o.e.ExecuteOverview(context.Background(), p.ID, true, OverviewRunOptions{}, nil, nil); errors.Is(err, ErrBusy) {
		t.Errorf("a run after the scan is refused: %v", err)
	}
	// A scan that is cancelled.
	base2 := o.mustRun()
	p2, err := o.e.PlanOverview(OverviewPlanRequest{Session: base2.Session.ID(), Items: []string{o.itemID(base2, "Library/Caches/Plain")}})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	finish2 := o.pausedOverview(base2, ctx)
	cancel()
	if err := finish2(); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled scan: %v", err)
	}
	if n := o.scanningCount(); n != 0 {
		t.Errorf("scanning has %d entries after the cancelled scan", n)
	}
	if _, err := o.e.ExecuteOverview(context.Background(), p2.ID, true, OverviewRunOptions{}, nil, nil); errors.Is(err, ErrBusy) {
		t.Errorf("a run after the cancelled scan is refused: %v", err)
	}
}

// A cancelled scan of some parts leaves the base in the store and usable.
func TestOverviewOnlyCancelKeepsBase(t *testing.T) {
	o := newOnlyEnv(t)
	base := o.mustRun()
	cache := o.itemID(base, "Library/Caches/Plain")

	// Cancelled during the scan of a named step.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	res, err := o.e.Overview(ctx, OverviewOptions{Only: []string{"developer"}, Base: base.Session.ID()}, OverviewHooks{
		Item: func(it scanner.Item) {
			if it.Module == "developer" {
				cancel()
			}
		},
	})
	if !errors.Is(err, context.Canceled) || res == nil || !res.Cancelled {
		t.Fatalf("%v %+v", err, res)
	}
	// Cancelled while memory is read.
	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()
	o.cancelMem = cancel2
	res2, err := o.e.Overview(ctx2, OverviewOptions{Only: []string{"memory"}, Base: base.Session.ID()}, OverviewHooks{})
	o.cancelMem = nil
	if !errors.Is(err, context.Canceled) || res2 == nil || !res2.Cancelled {
		t.Fatalf("%v %+v", err, res2)
	}
	if _, ok := o.e.Session(base.Session.ID()); !ok {
		t.Fatal("the base left the store")
	}
	if _, err := o.e.PlanOverview(OverviewPlanRequest{Session: base.Session.ID(), Items: []string{cache}}); err != nil {
		t.Errorf("the base is not usable: %v", err)
	}
	if _, err := o.e.PlanOverview(OverviewPlanRequest{Session: res.Session.ID(), Items: []string{cache}}); err == nil {
		t.Error("a plan was made from a cancelled scan")
	}
	// And it can still be the base of a scan of some parts.
	if _, _, err := o.run(OverviewOptions{Only: []string{"developer"}, Base: base.Session.ID()}); err != nil {
		t.Errorf("the base cannot be used again: %v", err)
	}
}

// A carried item whose file changed after the base scan is refused by the plan,
// as a scanned one is: the identity check holds for carried items.
func TestOverviewOnlyPlanRechecksCarriedItem(t *testing.T) {
	o := newOnlyEnv(t)
	base := o.mustRun()
	cache := o.itemID(base, "Library/Caches/Plain")
	dir := filepath.Join(o.home, "Library/Caches/Plain")
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(dir, "other"), "a new folder under the old name")
	res, _, err := o.run(OverviewOptions{Only: []string{"developer"}, Base: base.Session.ID()})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := res.Session.Item(cache); !ok {
		t.Fatal("the item was not carried")
	}
	// The plan takes the item as it takes a scanned one; the run checks the
	// identity the base scan saw and skips the replaced folder as changed.
	p, err := o.e.PlanOverview(OverviewPlanRequest{Session: res.Session.ID(), Items: []string{cache}})
	if err != nil {
		t.Fatal(err)
	}
	var results []executor.Result
	if _, err := o.e.ExecuteOverview(context.Background(), p.ID, false, OverviewRunOptions{}, func(r executor.Result) {
		results = append(results, r)
	}, nil); err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 || results[0].ItemID != cache || results[0].State != executor.Skipped || results[0].Reason != executor.ReasonChanged {
		t.Errorf("results %+v", results)
	}
	if _, err := os.Stat(filepath.Join(dir, "other")); err != nil {
		t.Errorf("the new folder is gone: %v", err)
	}
	// The plan runs once, for a carried item as for a scanned one.
	if _, err := o.e.ExecuteOverview(context.Background(), p.ID, false, OverviewRunOptions{}, nil, nil); !errors.Is(err, plan.ErrPlanUsed) {
		t.Errorf("second run: %v", err)
	}
}

// On success the base leaves the store and the new session takes its place.
func TestOverviewOnlyDropsBaseOnSuccess(t *testing.T) {
	o := newOnlyEnv(t)
	base := o.mustRun()
	cache := o.itemID(base, "Library/Caches/Plain")
	res, _, err := o.run(OverviewOptions{Only: []string{"developer"}, Base: base.Session.ID()})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := o.e.Session(base.Session.ID()); ok {
		t.Error("the base is still in the store")
	}
	if _, err := o.e.PlanOverview(OverviewPlanRequest{Session: base.Session.ID(), Items: []string{cache}}); !errors.Is(err, plan.ErrUnknownSession) {
		t.Errorf("plan from the old base: %v", err)
	}
	if _, err := o.e.PlanOverview(OverviewPlanRequest{Session: res.Session.ID(), Items: []string{cache}}); err != nil {
		t.Errorf("plan from the new session: %v", err)
	}
	if _, _, err := o.run(OverviewOptions{Only: []string{"developer"}, Base: base.Session.ID()}); !errors.Is(err, plan.ErrUnknownSession) {
		t.Errorf("the old base as base again: %v", err)
	}
}

// streamOf runs an Overview and records its item and step events in the order
// they come: "item <id>" and "<step> <state>".
func (o *onlyEnv) streamOf(opts OverviewOptions) (*OverviewResult, []string, map[string]scanner.Item) {
	o.t.Helper()
	var mu sync.Mutex
	var out []string
	sent := map[string]scanner.Item{}
	res, err := o.e.Overview(context.Background(), opts, OverviewHooks{
		Item: func(it scanner.Item) {
			mu.Lock()
			out = append(out, "item "+it.ID)
			sent[it.ID] = it
			mu.Unlock()
		},
		Step: func(r scanner.StepRecord, _ overview.Figures) {
			mu.Lock()
			out = append(out, r.ID+" "+string(r.State))
			mu.Unlock()
		},
	})
	if err != nil {
		o.t.Fatal(err)
	}
	return res, out, sent
}

func indexOf(list []string, s string) int {
	for i, x := range list {
		if x == s {
			return i
		}
	}
	return -1
}

// The scanned steps come first; then each carried step sends its items followed
// by its step event, in order; then memory and startup.
func TestOverviewOnlySendsCarriedStepsAfterScanned(t *testing.T) {
	o := newOnlyEnv(t)
	base := o.mustRun()
	_, ev, sent := o.streamOf(OverviewOptions{Only: []string{"developer"}, Base: base.Session.ID()})
	devDone := indexOf(ev, "developer done")
	if devDone < 0 {
		t.Fatalf("no developer done in %v", ev)
	}
	prev := devDone
	for _, m := range []string{"cleanup", "virtual-machines", "ai-models", "applications"} {
		at := indexOf(ev, m+" done")
		if at <= prev {
			t.Fatalf("%s done at %d, after %d: %v", m, at, prev, ev)
		}
		for id, it := range itemsOf(base.Session, m) {
			i := indexOf(ev, "item "+id)
			if i <= prev || i >= at {
				t.Errorf("carried item %s of %s at %d, want between %d and %d", it.Path, m, i, prev, at)
			}
		}
		prev = at
	}
	if mem := indexOf(ev, "memory waiting"); mem > devDone {
		t.Errorf("memory waiting comes late: %v", ev)
	}
	if indexOf(ev, "memory done") <= prev || indexOf(ev, "startup done") <= indexOf(ev, "memory done") {
		t.Errorf("memory and startup are not last: %v", ev)
	}
	for id := range itemsOf(base.Session, "developer") {
		if _, ok := sent[id]; ok {
			t.Errorf("a developer item of the base was sent")
		}
	}
}

// A carried item whose path a scanned step offers again is left out before it
// is sent, and its step's figures lose it.
func TestOverviewOnlyDedupedItemIsNeverSent(t *testing.T) {
	o := newOnlyEnv(t)
	// With Cleanup skipped, the applications step offers Foo's cache folder.
	base, _, err := o.run(OverviewOptions{Skip: []string{"cleanup"}})
	if err != nil {
		t.Fatal(err)
	}
	cache := filepath.Join(o.home, "Library/Caches/com.acme.foo")
	var carried scanner.Item
	for _, it := range itemsOf(base.Session, "applications") {
		if it.Path == cache {
			carried = it
		}
	}
	if carried.ID == "" {
		t.Fatalf("the base offers no %s from the applications step", cache)
	}
	res, _, sent := o.streamOf(OverviewOptions{Only: []string{"cleanup"}, Base: base.Session.ID()})
	if _, ok := sent[carried.ID]; ok {
		t.Error("the carried item was sent although Cleanup offers its path")
	}
	n := 0
	for _, it := range res.Session.Items() {
		if it.Path == cache {
			n++
			if it.Module != "cleanup" {
				t.Errorf("the path is offered by %s", it.Module)
			}
		}
	}
	if n != 1 {
		t.Errorf("%d items offer %s, want 1", n, cache)
	}
	b, a := recOf(base.Session.Steps(), "applications"), recOf(res.Session.Steps(), "applications")
	if a.Items != b.Items-1 || a.Bytes != b.Bytes-carried.SizeOnDisk {
		t.Errorf("applications figures %d/%d, base %d/%d, left out %d", a.Items, a.Bytes, b.Items, b.Bytes, carried.SizeOnDisk)
	}
}

// A carried module owns only the paths its carried items hold: a part of Foo
// that appeared after the base scan, in a folder the carried Cleanup's rules
// match, is offered by the applications step and not turned into a note.
// (~/Library/Caches is not searched for leftovers, so a part stands in for one.)
func TestOverviewOnlyCarriedModuleOwnsOnlyItsItems(t *testing.T) {
	o := newOnlyEnv(t)
	base := o.mustRun()
	fresh := filepath.Join(o.home, "Library/Logs/com.acme.foo")
	put(t, filepath.Join(fresh, "x.log"), "new since the base")
	res, _, _ := o.streamOf(OverviewOptions{Only: []string{"applications"}, Base: base.Session.ID()})
	found := false
	for _, it := range res.Session.Items() {
		if it.Path == fresh {
			found = true
			if it.Module != "applications" {
				t.Errorf("the new part is offered by %s", it.Module)
			}
		}
	}
	if !found {
		t.Errorf("the new part is not offered; notes %v", res.Session.Notes())
	}
	// A path a carried item holds stays Cleanup's.
	foo := filepath.Join(o.home, "Library/Caches/com.acme.foo")
	for _, it := range res.Session.Items() {
		if it.Path == foo && it.Module != "cleanup" {
			t.Errorf("com.acme.foo is offered by %s", it.Module)
		}
	}
}
