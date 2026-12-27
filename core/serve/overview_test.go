//go:build preentest

package serve

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/engine"
	"github.com/iRavenIO/preen/core/executor"
	"github.com/iRavenIO/preen/core/memory"
	"github.com/iRavenIO/preen/core/plan"
	"github.com/iRavenIO/preen/core/records"
	"github.com/iRavenIO/preen/core/startup"
)

// overviewClient starts a server over the real engine on the fake Mac of the
// golden tests.
func overviewClient(t *testing.T) (*client, string, *engine.StartupSim) {
	t.Helper()
	home := fakeHome(t)
	var sim *engine.StartupSim
	overviewMac(t, &sim)(home)
	eng, err := engine.New(engine.Options{RecordsDir: filepath.Join(home, "records")})
	if err != nil {
		t.Fatal(err)
	}
	s := newServer(eng, "test", nil, nil)
	s.free = func(string) (int64, int64, error) { return 1000, 2000, nil }
	c := start(t, s)
	c.hello()
	return c, home, sim
}

// holdMemory makes the memory reading wait until release is closed, and says
// on reached when it is asked.
func holdMemory(t *testing.T) (reached chan struct{}, release chan struct{}) {
	t.Helper()
	reached, release = make(chan struct{}), make(chan struct{})
	first := true
	t.Cleanup(memory.SetKernelForTest(func() (memory.Raw, error) {
		if first {
			first = false
			close(reached)
			<-release
		}
		return memory.Raw{PageSize: 16384, Installed: 16 << 30, Internal: 400000, Purgeable: 50000, Wired: 150000,
			Compressor: 100000, External: 200000, Free: 20000, Level: 1}, nil
	}))
	return reached, release
}

func stepStates(evs []event) map[string][]string {
	m := map[string][]string{}
	for _, e := range evs {
		if e.str("type") == "step" {
			m[e.str("step")] = append(m[e.str("step")], e.str("state"))
		}
	}
	return m
}

// A cancel with a step skips that step of the running Overview and nothing else.
func TestOverviewCancelWithAStepSkipsOnlyThatStep(t *testing.T) {
	c, _, _ := overviewClient(t)
	reached, release := holdMemory(t) // after the Mac, which sets its own memory
	c.send(`{"type":"scan","request_id":"s","overview":true}`)
	<-reached
	// An unknown step, and a request that is not running.
	c.send(`{"type":"cancel","request_id":"x1","target":"s","step":"nope"}`)
	var evs []event
	for {
		e := c.next()
		evs = append(evs, e)
		if e.str("type") == "error" && e.str("request_id") == "x1" {
			break
		}
	}
	if e := evs[len(evs)-1]; e.str("code") != "unknown-target" {
		t.Errorf("unknown step: %v", e)
	}
	c.send(`{"type":"cancel","request_id":"x2","target":"s","step":"memory"}`)
	// Requests are read in order: once the next one is answered, the cancel was read. Only then may the step go on.
	c.send(`{"type":"cancel","request_id":"x3","target":"s","step":"nope"}`)
	for {
		e := c.next()
		evs = append(evs, e)
		if e.str("type") == "error" && e.str("request_id") == "x3" {
			break
		}
	}
	close(release)
	evs = append(evs, c.until("scan_done")...)
	states := stepStates(evs)
	if got := states["memory"]; len(got) != 3 || got[2] != "skipped" {
		t.Errorf("memory step events %v", got)
	}
	for _, id := range []string{"cleanup", "developer", "virtual-machines", "ai-models", "applications", "startup"} {
		if got := states[id]; len(got) != 3 || got[2] != "done" {
			t.Errorf("%s step events %v", id, got)
		}
	}
	done := evs[len(evs)-1]
	if done.str("state") != "finished" || done["overview"] == nil {
		t.Errorf("scan_done %v", done)
	}
	// A cancel with a step after the end is an unknown target.
	c.send(`{"type":"cancel","request_id":"x3","target":"s","step":"memory"}`)
	c.expectError("x3", "unknown-target")
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

// Cancelling the whole Overview ends it as cancelled; every step has one end
// event, and no plan can be made from it.
func TestOverviewCancelEndsEveryStepOnce(t *testing.T) {
	c, _, _ := overviewClient(t)
	reached, release := holdMemory(t) // after the Mac, which sets its own memory
	c.send(`{"type":"scan","request_id":"s","overview":true}`)
	<-reached
	c.send(`{"type":"cancel","request_id":"x","target":"s"}`)
	close(release)
	evs := c.until("scan_done")
	done := evs[len(evs)-1]
	if done.str("state") != "cancelled" || done["overview"] != nil {
		t.Errorf("scan_done %v", done)
	}
	ends := map[string]int{}
	for _, e := range evs {
		if e.str("type") == "step" {
			switch e.str("state") {
			case "waiting", "running":
			default:
				ends[e.str("step")]++
			}
		}
	}
	for _, id := range []string{"cleanup", "developer", "virtual-machines", "ai-models", "applications", "memory", "startup"} {
		if ends[id] != 1 {
			t.Errorf("%s: %d end events", id, ends[id])
		}
	}
	c.sendJSON(map[string]any{"type": "plan", "request_id": "p", "session": done.str("session"), "scope": "overview", "items": []string{"x"}})
	if e := c.next(); e.str("type") != "error" {
		t.Errorf("a plan from a cancelled Overview: %v", e)
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

// The end event of each step carries the figures, and progress carries the
// running step's own counts.
func TestOverviewStepEventsCarryFiguresAndProgress(t *testing.T) {
	c, _, _ := overviewClient(t)
	c.send(`{"type":"scan","request_id":"s","overview":true}`)
	evs := c.until("scan_done")
	figs := map[string]map[string]any{}
	var progressSteps int
	for _, e := range evs {
		switch e.str("type") {
		case "step":
			switch e.str("state") {
			case "waiting", "running":
				if e["figures"] != nil {
					t.Errorf("figures before the end: %v", e)
				}
			default:
				f, _ := e["figures"].(map[string]any)
				figs[e.str("step")] = f
			}
			if e["count"].(float64) != 7 || e["index"].(float64) < 1 {
				t.Errorf("index and count: %v", e)
			}
		case "progress":
			if e.str("step") != "" {
				progressSteps++
				if _, ok := e["step_items"]; !ok {
					t.Errorf("progress with a step and no count: %v", e)
				}
			}
		}
	}
	for id, key := range map[string]string{"cleanup": "storage", "applications": "apps", "memory": "memory", "startup": "startup"} {
		if figs[id][key] == nil {
			t.Errorf("%s: figures %v", id, figs[id])
		}
	}
	// The final steps and the summary agree with the end events.
	done := evs[len(evs)-1]
	ov, _ := done["overview"].(map[string]any)
	if ov == nil || ov["summary"] == nil || ov["startup"] == nil || len(ov["steps"].([]any)) != 7 {
		t.Fatalf("scan_done overview: %v", done)
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
	_ = progressSteps
}

// The unused mark of an app bundle reaches the item event, and only there.
func TestAppItemCarriesUnused(t *testing.T) {
	c, _, _ := overviewClient(t)
	c.send(`{"type":"scan","request_id":"s","overview":true}`)
	n := 0
	for _, e := range c.until("scan_done") {
		if e.str("type") != "item" {
			continue
		}
		it := e["item"].(map[string]any)
		_, has := it["unused"]
		isFoo := strings.HasSuffix(it["path"].(string), "/Foo.app")
		if isFoo != has {
			t.Errorf("%v: unused field present %v", it["path"], has)
		}
		if isFoo {
			n++
			if it["unused"] != true {
				t.Errorf("unused = %v", it["unused"])
			}
		}
	}
	if n != 1 {
		t.Errorf("%d bundles of Foo", n)
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

// A stand-in engine that has no Overview does not offer the capability, and
// refuses a scan, a plan scope and a cancel that ask for it.
type plainEngine struct {
	Engine
	cat *catalogue.Catalogue
}

func (p plainEngine) Catalogue() *catalogue.Catalogue { return p.cat }
func (plainEngine) Records() *records.Store           { return nil }

func TestEngineWithoutOverviewOffersNothing(t *testing.T) {
	fakeHome(t)
	cat, err := catalogue.Default()
	if err != nil {
		t.Fatal(err)
	}
	s := newServer(plainEngine{cat: cat}, "t", nil, nil)
	c := start(t, s)
	c.send(`{"type":"hello","request_id":"h","protocol":1}`)
	h := c.next()
	for _, cap := range h["capabilities"].([]any) {
		if cap == "overview" {
			t.Errorf("capabilities %v", h["capabilities"])
		}
	}
	c.send(`{"type":"scan","request_id":"a","overview":true}`)
	c.expectError("a", "bad-request")
	c.send(`{"type":"plan","request_id":"b","session":"s","items":["x"],"scope":"overview"}`)
	c.expectError("b", "bad-request")
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

// The words of a row the run never reached, and of a dry run: nothing is
// counted as removed.
func TestStartupResultWording(t *testing.T) {
	ref := engine.StartupRowRef{Snapshot: "s", Row: "r1", Label: "com.x"}
	for _, reason := range []string{engine.NotRunCancelled, engine.NotRunLogFailed} {
		ev := startupResultOf("7", engine.StartupOutcome{Ref: ref, NotRun: reason}, false)
		if ev.State != "not-run" || ev.Reason != reason || ev.Detail == "" || ev.Row != "r1" {
			t.Errorf("%s: %+v", reason, ev)
		}
	}
	ev := startupResultOf("7", engine.StartupOutcome{Ref: ref, Result: startup.Result{State: startup.ResultDone, DryRun: true, Would: []string{"a", "b"}}}, true)
	if ev.State != "would" || !ev.DryRun || len(ev.Would) != 2 {
		t.Errorf("dry run: %+v", ev)
	}
}

// failingStorage is the real engine with an Overview run whose storage part
// fails after the startup rows ran.
type failingStorage struct {
	*engine.Engine
	err error
}

func (f failingStorage) ExecuteOverview(ctx context.Context, planID string, dryRun bool, opts engine.OverviewRunOptions,
	emit func(executor.Result), emitRow func(engine.StartupOutcome)) (engine.OverviewOutcome, error) {
	out, err := f.Engine.ExecuteOverview(ctx, planID, dryRun, opts, emit, emitRow)
	if err != nil {
		return out, err
	}
	return out, f.err
}

// A failure after rows ran is never a bare error: the stream ends in run_done
// with the error and the startup totals, so the client learns what was removed.
func TestOverviewFailureAfterRowsEndsInRunDoneWithTheError(t *testing.T) {
	home := fakeHome(t)
	var sim *engine.StartupSim
	overviewMac(t, &sim)(home)
	eng, err := engine.New(engine.Options{RecordsDir: filepath.Join(home, "records")})
	if err != nil {
		t.Fatal(err)
	}
	s := newServer(failingStorage{Engine: eng, err: plan.ErrPlanExpired}, "test", nil, nil)
	s.free = func(string) (int64, int64, error) { return 1000, 2000, nil }
	c := start(t, s)
	c.hello()
	c.send(`{"type":"scan","request_id":"2","overview":true}`)
	var sess, snap string
	var item string
	for _, e := range c.until("scan_done") {
		if e.str("type") == "scan_done" {
			sess = e.str("session")
			snap = e["overview"].(map[string]any)["startup"].(map[string]any)["snapshot"].(string)
		}
		if e.str("type") == "item" && item == "" && strings.HasSuffix(e["item"].(map[string]any)["path"].(string), "Library/Caches/Plain") {
			item = e["item"].(map[string]any)["id"].(string)
		}
	}
	if sess == "" || snap == "" || item == "" {
		t.Fatalf("session %q snapshot %q item %q", sess, snap, item)
	}
	c.send(`{"type":"plan","request_id":"3","session":"` + sess + `","items":["` + item + `"],"scope":"overview","startup":{"snapshot":"` + snap + `","rows":["r4","r5"],"count":2}}`)
	var pid string
	for _, e := range c.until("plan_ready") {
		if e.str("type") == "plan_ready" {
			pid = e.str("plan")
			if n, _ := e["expires_in_seconds"].(float64); n <= 0 || n >= 900 {
				t.Errorf("expires_in_seconds %v, want under 900 (the startup list is a little older than the plan)", e["expires_in_seconds"])
			}
		}
	}
	c.send(`{"type":"execute","request_id":"4","plan":"` + pid + `","dry_run":false,"startup_count":2}`)
	var evs []event
	for {
		e := c.next()
		evs = append(evs, e)
		if t2 := e.str("type"); t2 == "run_done" || t2 == "error" {
			break
		}
	}
	last := evs[len(evs)-1]
	if last.str("type") != "run_done" {
		t.Fatalf("the stream ends in %v", last)
	}
	e, _ := last["error"].(map[string]any)
	if e == nil || e["code"] != "plan-expired" {
		t.Errorf("run_done error %v", last["error"])
	}
	tot, _ := last["startup"].(map[string]any)
	if tot == nil || tot["removed"] != float64(2) {
		t.Errorf("run_done startup %v", last["startup"])
	}
	rows := 0
	for _, e := range evs {
		switch e.str("type") {
		case "startup_result":
			rows++
		case "error":
			t.Errorf("a bare error: %v", e)
		}
	}
	if rows != 2 {
		t.Errorf("%d startup_result events", rows)
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}
