package serve

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"gitlab.com/koushamad/preen/core/engine"
	"gitlab.com/koushamad/preen/core/executor"
	"gitlab.com/koushamad/preen/core/overview"
	"gitlab.com/koushamad/preen/core/plan"
	"gitlab.com/koushamad/preen/core/scanner"
)

// fakeOverview is a person's engine that also has an Overview. The Overview
// waits for the gate, then lists one item; its plan accepts what it is asked
// for; its run trashes the one item i1, once.
type fakeOverview struct {
	*fakeEngine
	gate  chan struct{}
	used  map[string]bool
	runs  int32
	mods  []string
	known map[string]bool
	// planned is the request the Overview's plan was made from.
	planned engine.OverviewPlanRequest
}

func newFakeOverview(t *testing.T, gate chan struct{}) *fakeOverview {
	return &fakeOverview{fakeEngine: relayFake(t, nil), gate: gate, used: map[string]bool{}}
}

func (f *fakeOverview) OverviewModules() []string {
	if f.mods != nil {
		return f.mods
	}
	return []string{"cleanup"}
}

func (f *fakeOverview) Overview(ctx context.Context, _ engine.OverviewOptions, hooks engine.OverviewHooks) (*engine.OverviewResult, error) {
	if f.gate != nil {
		select {
		case <-f.gate:
		case <-ctx.Done():
			return &engine.OverviewResult{Cancelled: true}, ctx.Err()
		}
	}
	hooks.Item(item(1))
	return &engine.OverviewResult{Summary: overview.Summary{}}, nil
}

func (f *fakeOverview) PlanOverview(req engine.OverviewPlanRequest) (*engine.OverviewPlan, error) {
	f.planned = req
	if len(req.Items) == 0 && (req.Startup == nil || len(req.Startup.Rows) == 0) {
		return nil, plan.ErrEmpty
	}
	p := &plan.Plan{ID: "P1", Session: req.Session, Created: relayT0}
	for _, id := range req.Items {
		p.Accepted = append(p.Accepted, plan.Accepted{Item: scanner.Item{ID: id, SizeOnDisk: 4096}, Action: plan.ActionDelete})
	}
	return &engine.OverviewPlan{ID: "OP1", ExpiresIn: 15 * time.Minute, Storage: p}, nil
}

func (f *fakeOverview) AppKnown(_ context.Context, id string) (bool, error) { return f.known[id], nil }

func (f *fakeOverview) IsOverviewPlan(id string) bool { return id == "OP1" }

func (f *fakeOverview) ExecuteOverview(_ context.Context, id string, dry bool, _ engine.OverviewRunOptions,
	emit func(executor.Result), _ func(engine.StartupOutcome)) (engine.OverviewOutcome, error) {
	if f.used[id] {
		return engine.OverviewOutcome{}, plan.ErrPlanUsed
	}
	f.used[id] = true
	atomic.AddInt32(&f.runs, 1)
	emit(executor.Result{ItemID: "i1", Path: "/fake/home/Library/Logs/f1", State: executor.Trashed, Bytes: 4096, DryRun: dry})
	return engine.OverviewOutcome{Storage: engine.Outcome{Summary: executor.Summary{Trashed: 1, TrashedBytes: 4096, DryRun: dry}}}, nil
}

func overviewRun(t *testing.T, f *fakeOverview) *relayRun {
	s := testServer(f.fakeEngine)
	s.eng = f
	return newRelayRunOn(t, s, f.gate)
}

func TestRelayOverviewScripts(t *testing.T) {
	for _, name := range []string{"ov-scan-ready", "ov-scan-none", "ov-scan-gone", "ov-plan", "ov-run-dry", "ov-run-real", "ov-run-expired", "ov-cancel"} {
		t.Run(name, func(t *testing.T) {
			gate := make(chan struct{})
			if name == "ov-scan-none" || name == "ov-cancel" {
				gate = nil
			}
			f := newFakeOverview(t, gate)
			r := checkRelayRun(t, name, overviewRun(t, f))
			r.finishRelay()
			if name == "ov-run-real" || name == "ov-run-dry" {
				if n := atomic.LoadInt32(&f.runs); n != 1 {
					t.Errorf("the person's part ran %d times", n)
				}
			}
		})
	}
}
