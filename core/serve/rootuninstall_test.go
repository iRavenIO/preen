package serve

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"gitlab.com/koushamad/preen/core/engine"
	"gitlab.com/koushamad/preen/core/executor"
	"gitlab.com/koushamad/preen/core/fsx"
	"gitlab.com/koushamad/preen/core/plan"
	"gitlab.com/koushamad/preen/core/scanner"
)

// fakeUninstall is a person's engine with an app that only an administrator can
// move: its bundle item, one file in the home, and the person's side of a root
// uninstall (the plan sends the bundle to root, the run reports whether the app's
// own side is ready). It knows which ids Launch Services knows.
type fakeUninstall struct {
	*fakeEngine
	mu    sync.Mutex
	gate  chan struct{}
	known map[string]bool
	ready bool
	// ident is the identity of the person's bundle item.
	ident fsx.Identity
	plans map[string]*plan.Plan
	// refuseBundle makes the person's plan refuse the app.
	refuseBundle bool
	// alterStops makes the person's plan name other stops than it was given.
	alterStops bool
	// unblocked makes the person's own row of the app free of any block, as an app
	// in a folder the person can write is; extraRow adds a second app that has no
	// root part; daemonRuns adds the quit set of an app whose daemon runs.
	unblocked, extraRow, daemonRuns bool
	// stopped are the jobs the person's side stopped for the app.
	stopped []string
	// stepOpts are the options of the run being made: the fake calls their RootStep
	// as the executor does.
	stepOpts engine.ExecuteOptions
}

// ExecuteWith keeps the options of the run, so that execute can call the root step.
func (f *fakeUninstall) ExecuteWith(ctx context.Context, id string, dry bool, opts engine.ExecuteOptions, emit func(executor.Result)) (engine.Outcome, error) {
	f.mu.Lock()
	f.stepOpts = opts
	f.mu.Unlock()
	return f.fakeEngine.ExecuteWith(ctx, id, dry, opts, emit)
}

var uninstallBirth = time.Date(2026, 1, 2, 3, 4, 5, 6, time.UTC)

func newFakeUninstall(t *testing.T, gate chan struct{}) *fakeUninstall {
	f := &fakeUninstall{fakeEngine: &fakeEngine{store: openStore(t)}, gate: gate, known: map[string]bool{}, ready: true,
		ident: fsx.Identity{Dev: 16, Ino: 100, Birth: uninstallBirth}, plans: map[string]*plan.Plan{}}
	f.scan = func(ctx context.Context, _ []string, emit func(scanner.Item)) (*scanner.Session, error) {
		if gate != nil {
			select {
			case <-gate:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		b1 := scanner.Item{ID: "b1", Session: "x", Path: "/Applications/zoom.us.app", RuleID: plan.RuleBundle, Module: "applications", Group: "installed-apps",
			Title: "zoom.us", Risk: "review", Remove: "trash", SizeOnDisk: 1100, NominalSize: 1000, AppKey: "k1", App: "us.zoom.xos", AppName: "zoom.us",
			Part: "bundle", Match: "bundle", Blocked: scanner.BlockedNeedsAdmin, BlockedBy: "needs an administrator", Identity: f.ident,
			NeedsHelper: true} // root owns it
		if f.unblocked {
			b1.Blocked, b1.BlockedBy, b1.ViaFinder, b1.NeedsHelper = "", "", true, false
		}
		emit(b1)
		if f.extraRow {
			emit(scanner.Item{ID: "b2", Session: "x", Path: "/Applications/other.app", RuleID: plan.RuleBundle, Module: "applications", Group: "installed-apps",
				Title: "other", Risk: "review", Remove: "trash", SizeOnDisk: 500, NominalSize: 500, AppKey: "k2", App: "com.other.app", AppName: "other",
				Part: "bundle", Match: "bundle", Identity: fsx.Identity{Dev: 16, Ino: 200, Birth: uninstallBirth}})
		}
		emit(scanner.Item{ID: "p1", Session: "x", Path: "/fake/home/Library/Application Support/zoom.us", RuleID: scanner.RulePart, Module: "applications",
			Group: "installed-apps", Title: "Support files", Risk: "review", Remove: "trash", SizeOnDisk: 200, NominalSize: 200, AppKey: "k1", App: "us.zoom.xos",
			AppName: "zoom.us", Part: "support", Match: "id"})
		return nil, nil
	}
	f.plan = func(req plan.Request) (*plan.Plan, error) {
		p := &plan.Plan{ID: "P1", Session: req.Session, Created: relayT0, Removal: req.Removal}
		roots := map[string]plan.RootApp{}
		for _, ra := range req.RootApps {
			roots[ra.AppKey] = ra
		}
		refused := map[string]plan.RootRefused{}
		for _, r := range req.RootRefused {
			refused[r.AppKey] = r
		}
		for _, id := range req.Items {
			if r, ok := refused["k1"]; ok && (id == "b1" || id == "p1") {
				// The root side refused the app: nothing of it is planned (rule 9).
				p.Rejected = append(p.Rejected, plan.Rejected{ItemID: id, Reason: r.Reason, Detail: r.Detail})
				continue
			}
			if id != "b1" {
				p.Accepted = append(p.Accepted, plan.Accepted{Item: scanner.Item{ID: id, SizeOnDisk: 200, AppKey: "k1"}, Action: plan.ActionTrash})
				continue
			}
			ra, ok := roots["k1"]
			switch {
			case ok && !f.refuseBundle:
				p.RootApps = append(p.RootApps, plan.RootAppPlan{AppKey: "k1", Name: "zoom.us", BundleID: "us.zoom.xos", BundlePath: ra.Path,
					BundleItem: "b1", Identity: ra.Identity, Stops: stopsOf(ra.Stops, f.alterStops), Bundle: plan.BundleByAdministrator})
			default:
				p.Rejected = append(p.Rejected, plan.Rejected{ItemID: "b1", Path: "/Applications/zoom.us.app", Reason: plan.ReasonNeedsAdmin, Detail: "needs an administrator"})
			}
		}
		if f.daemonRuns && len(p.RootApps) > 0 {
			p.Quits = append(p.Quits, plan.QuitPlan{AppKey: "k1", Name: "zoom.us", BundleID: "us.zoom.xos", BundlePath: p.RootApps[0].BundlePath,
				BundleItem: "b1", Running: []plan.RunFact{}, RootStops: p.RootApps[0].Stops, RootStopped: []plan.RunFact{{Name: "ZoomDaemon"}}})
		}
		f.mu.Lock()
		f.plans[p.ID] = p
		f.mu.Unlock()
		return p, nil
	}
	// The run is the person's engine's, in the order of fixes 0.2.1, rule 10: its
	// quit phase, then the root step, which moves the bundle of the app that goes
	// to root; the person's parts of that app run only when it moved.
	f.execute = func(ctx context.Context, id string, dry bool, emit func(executor.Result)) (executor.Summary, error) {
		f.mu.Lock()
		p := f.plans[id]
		opts := f.stepOpts
		f.mu.Unlock()
		sum := executor.Summary{DryRun: dry}
		moved := map[string]bool{}
		if p != nil && len(p.RootApps) > 0 {
			for _, ra := range p.RootApps {
				rep := executor.RootAppReport{AppKey: ra.AppKey, Name: ra.Name, BundleID: ra.BundleID, BundlePath: ra.BundlePath, Ready: f.ready}
				if !f.ready {
					rep.Reason, rep.Detail = executor.ReasonOwnerRunning, "zoom.us is still running"
				}
				sum.RootApps = append(sum.RootApps, rep)
			}
			if opts.RootStep != nil {
				moved = opts.RootStep(ctx, append([]executor.RootAppReport(nil), sum.RootApps...))
			}
			for i := range sum.RootApps {
				sum.RootApps[i].Stopped = f.stopped
				if moved[sum.RootApps[i].AppKey] {
					sum.RootApps[i].Reset = []string{"Camera"}
				}
			}
		}
		if p != nil && len(p.RootApps) > 0 && !moved["k1"] {
			// The bundle did not move: the person's part of the app is left alone.
			emit(executor.Result{ItemID: "p1", Path: "/fake/home/Library/Application Support/zoom.us", State: executor.Skipped, Reason: executor.ReasonAppStays,
				Detail: executor.DetailAppStays, DryRun: dry})
			sum.Skipped = 1
			return sum, nil
		}
		emit(executor.Result{ItemID: "p1", Path: "/fake/home/Library/Application Support/zoom.us", State: executor.Trashed, Bytes: 200, DryRun: dry})
		sum.Trashed, sum.TrashedBytes = 1, 200
		return sum, nil
	}
	return f
}

func stopsOf(s []string, alter bool) []string {
	if alter {
		return append(append([]string(nil), s...), "us.zoom.Other")
	}
	return s
}

func (f *fakeUninstall) AppKnown(_ context.Context, id string) (bool, error) { return f.known[id], nil }

func uninstallRun(t *testing.T, f *fakeUninstall) *relayRun {
	s := testServer(f.fakeEngine)
	s.eng = f
	return newRelayRunOn(t, s, f.gate)
}

func TestRelayUninstallScripts(t *testing.T) {
	for _, name := range []string{"un-none", "un-run", "un-dry", "un-not-ready", "un-identity", "un-blocked", "un-blocked-ext", "un-leftovers", "un-permanent",
		"un-bad-plan", "un-bad-run", "un-refused-by-person", "un-root-refuses", "un-mismatch",
		"un-held-rows", "un-root-blocked-row", "un-part-refused", "un-no-answer", "un-daemon-runs", "un-groups-unreadable", "un-helper-disagrees", "un-part-stays"} {
		t.Run(name, func(t *testing.T) {
			gate := make(chan struct{})
			if name == "un-none" {
				gate = nil
			}
			f := newFakeUninstall(t, gate)
			switch name {
			case "un-identity":
				// The root list names the same path with another inode (set in the script).
			case "un-not-ready":
				f.ready = false
			case "un-leftovers":
				f.known["com.known.old"] = true
			case "un-refused-by-person":
				f.refuseBundle = true
			case "un-mismatch":
				f.alterStops = true
			case "un-held-rows":
				f.unblocked, f.extraRow = true, true
			case "un-root-blocked-row", "un-part-refused", "un-no-answer", "un-helper-disagrees":
				f.unblocked = name == "un-root-blocked-row"
			case "un-daemon-runs":
				f.daemonRuns = true
			case "un-groups-unreadable":
				f.cat = nil // the built-in catalogue has the groups of the applications module
			}
			r := checkRelayRun(t, name, uninstallRun(t, f))
			r.finishRelay()
		})
	}
}

// A plan that names the bundle row of an app that goes to root carries
// RootApps from the root scan session, never from the window.
func TestRelayUninstallPlanRequestComesFromTheScan(t *testing.T) {
	gate := make(chan struct{})
	f := newFakeUninstall(t, gate)
	var got plan.Request
	inner := f.plan
	f.plan = func(req plan.Request) (*plan.Plan, error) {
		got = req
		return inner(req)
	}
	r := checkRelayRun(t, "un-run", uninstallRun(t, f))
	r.finishRelay()
	if len(got.RootApps) != 1 || got.RootApps[0].AppKey != "k1" || got.RootApps[0].Path != "/Applications/zoom.us.app" ||
		got.RootApps[0].Identity.Ino != 100 || strings.Join(got.RootApps[0].Stops, ",") != "us.zoom.ZoomDaemon" {
		t.Errorf("RootApps %+v", got.RootApps)
	}
	if fmt.Sprint(got.Items) != "[b1 p1]" {
		t.Errorf("items %v", got.Items)
	}
}

// A combined plan that leaves the store (more than maxCombined are kept) is spent
// for good: its person's part must never run alone later.
func TestRelayEvictedCombinedPlanIsSpent(t *testing.T) {
	f := &fakeEngine{store: openStore(t)}
	ran := false
	f.execute = func(context.Context, string, bool, func(executor.Result)) (executor.Summary, error) {
		ran = true
		return executor.Summary{}, nil
	}
	s := testServer(f)
	s.now = func() time.Time { return relayT0 }
	for i := 0; i < maxCombined+1; i++ {
		s.storeCombined(&combinedPlan{id: fmt.Sprintf("rp%d", i), expires: relayT0.Add(time.Hour)})
	}
	if !s.wasCombined("rp0") {
		t.Fatal("the plan that left the store is not marked spent")
	}
	if s.wasCombined(fmt.Sprintf("rp%d", maxCombined)) {
		t.Error("a plan that is still stored is marked spent")
	}
	c := start(t, s)
	c.send(`{"type":"hello","request_id":"h","protocol":1}`)
	c.send(`{"type":"execute","request_id":"x1","plan":"rp0","dry_run":false}`)
	for {
		e := c.next()
		if e.str("type") == "error" {
			if e.str("code") != "plan-used" {
				t.Errorf("code %q, want plan-used", e.str("code"))
			}
			break
		}
	}
	if ran {
		t.Error("the person's part ran alone")
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

// Rule 7 (fixes 0.2.1): a scan that listed the apps without the helper's part says
// so, with a code the window words ("Scan again to remove it as administrator")
// when the helper is ready now. No other scan says it.
func TestAScanWithoutTheHelpersPartSaysSo(t *testing.T) {
	s := testServer(&fakeEngine{store: openStore(t)})
	apps := []string{applicationsModule}
	if n := s.noRootPartNote(apps, nil, rootScanOutcome{}, false, true); n != nil {
		t.Errorf("an app that does not know the relay was told: %+v", n)
	}
	s.relay.known = true
	n := s.noRootPartNote(apps, nil, rootScanOutcome{}, false, true)
	if n == nil || n.Reason != "no-root-part" || !strings.Contains(n.Detail, "Scan again to remove it as administrator") {
		t.Fatalf("no helper in the scan: %+v", n)
	}
	rs := &rootScan{}
	if n := s.noRootPartNote(apps, rs, rootScanOutcome{ok: true}, false, true); n != nil {
		t.Errorf("a scan with the helper's part: %+v", n)
	}
	if n := s.noRootPartNote(apps, rs, rootScanOutcome{ok: false, code: "no-answer"}, false, true); n == nil || n.Reason != "no-root-part" {
		t.Errorf("a helper part that failed: %+v", n)
	}
	if n := s.noRootPartNote(apps, nil, rootScanOutcome{}, true, true); n != nil {
		t.Errorf("a cancelled scan: %+v", n)
	}
	if n := s.noRootPartNote([]string{"cleanup"}, nil, rootScanOutcome{}, false, true); n != nil {
		t.Errorf("a scan that does not cover the apps: %+v", n)
	}
	if n := s.noRootPartNote(apps, nil, rootScanOutcome{}, false, false); n != nil {
		t.Errorf("a scan that found no app that root owns: %+v", n)
	}
}

// Fixes 0.2.1, review finding 1: when the helper refuses one part of an app (a cut
// app), every item of the app is refused in the plan, the person's files too, and the
// bundle is named once. The stream is the recorded one of un-part-refused, which
// TestRelayUninstallScripts checks against the code.
func TestACutAppLeavesNothingInThePlan(t *testing.T) {
	b, err := os.ReadFile("testdata/rootrelay/un-part-refused.out.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, line := range strings.Split(string(b), "\n") {
		if !strings.Contains(line, `"type":"plan_ready"`) {
			continue
		}
		found = true
		var ev struct {
			Accepted []struct{ Item string }         `json:"accepted"`
			Rejected []struct{ Item, Reason string } `json:"rejected"`
		}
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			t.Fatal(err)
		}
		for _, a := range ev.Accepted {
			if a.Item == "p1" || a.Item == "b1" {
				t.Errorf("%s is accepted", a.Item)
			}
		}
		seen := map[string]int{}
		for _, r := range ev.Rejected {
			seen[r.Item]++
			if (r.Item == "p1" || r.Item == "b1") && r.Reason == "" {
				t.Errorf("%s: no reason", r.Item)
			}
		}
		if seen["p1"] != 1 || seen["b1"] != 1 {
			t.Errorf("rejected %v, want p1 and b1 once each", seen)
		}
	}
	if !found {
		t.Fatal("no plan_ready in the stream")
	}
}
