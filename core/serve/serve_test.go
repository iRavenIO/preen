package serve

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/access"
	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/engine"
	"github.com/iRavenIO/preen/core/executor"
	"github.com/iRavenIO/preen/core/memory"
	"github.com/iRavenIO/preen/core/plan"
	"github.com/iRavenIO/preen/core/records"
	"github.com/iRavenIO/preen/core/scanner"
	"github.com/iRavenIO/preen/core/startup"
)

// fakeEngine lets a test decide what each call does.
type fakeEngine struct {
	scan    func(ctx context.Context, modules []string, emit func(scanner.Item)) (*scanner.Session, error)
	plan    func(req plan.Request) (*plan.Plan, error)
	execute func(ctx context.Context, id string, dry bool, emit func(executor.Result)) (executor.Summary, error)
	store   *records.Store
	cat     *catalogue.Catalogue

	// The memory calls; a nil one answers that the engine has no memory.
	memSnap func(ctx context.Context) (*memory.Snapshot, error)
	memQuit func(ctx context.Context, snapshot, row string, force bool) (memory.Result, error)
	memFree func(ctx context.Context) (memory.FreeResult, error)

	// The startup calls; a nil one answers that the engine has no startup.
	startSnap   func(ctx context.Context) (*startup.Snapshot, error)
	startChange func(ctx context.Context, snapshot, row, action string, dry bool) (startup.Result, error)

	// freeBefore and freeAfter are what a real run reports as measured.
	freeBefore, freeAfter *int64
	mu                    sync.Mutex
	dry                   []bool
	opts                  []engine.ExecuteOptions
}

func (f *fakeEngine) Scan(ctx context.Context, m []string, emit func(scanner.Item)) (*scanner.Session, error) {
	return f.scan(ctx, m, emit)
}
func (f *fakeEngine) Plan(r plan.Request) (*plan.Plan, error) { return f.plan(r) }

// ExecuteWith stands in for the engine: it records the dry flag and the options
// it was given, and like the engine it measures free space only for a real run.
func (f *fakeEngine) ExecuteWith(ctx context.Context, id string, dry bool, opts engine.ExecuteOptions, emit func(executor.Result)) (engine.Outcome, error) {
	f.mu.Lock()
	f.dry = append(f.dry, dry)
	f.opts = append(f.opts, opts)
	f.mu.Unlock()
	sum, err := f.execute(ctx, id, dry, emit)
	o := engine.Outcome{Summary: sum}
	if !dry {
		o.FreeBefore, o.FreeAfter = f.freeBefore, f.freeAfter
	}
	return o, err
}

// dryFlags returns the dry flag of every Execute call so far.
func (f *fakeEngine) dryFlags() []bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]bool(nil), f.dry...)
}
func (f *fakeEngine) Records() *records.Store { return f.store }

func (f *fakeEngine) MemorySnapshot(ctx context.Context) (*memory.Snapshot, error) {
	if f.memSnap == nil {
		return nil, errors.New("no memory in this fake")
	}
	return f.memSnap(ctx)
}

func (f *fakeEngine) MemoryQuit(ctx context.Context, snapshot, row string, force bool) (memory.Result, error) {
	if f.memQuit == nil {
		return memory.Result{}, errors.New("no memory in this fake")
	}
	return f.memQuit(ctx, snapshot, row, force)
}

func (f *fakeEngine) MemoryFree(ctx context.Context) (memory.FreeResult, error) {
	if f.memFree == nil {
		return memory.FreeResult{}, errors.New("no memory in this fake")
	}
	return f.memFree(ctx)
}

func (f *fakeEngine) StartupSnapshot(ctx context.Context) (*startup.Snapshot, error) {
	if f.startSnap == nil {
		return nil, errors.New("no startup in this fake")
	}
	return f.startSnap(ctx)
}

func (f *fakeEngine) StartupChange(ctx context.Context, snapshot, row, action string, dry bool) (startup.Result, error) {
	if f.startChange == nil {
		return startup.Result{}, errors.New("no startup in this fake")
	}
	return f.startChange(ctx, snapshot, row, action, dry)
}

// Catalogue is the built-in one, loaded with stub path checks so that no test
// depends on a home folder.
func (f *fakeEngine) Catalogue() *catalogue.Catalogue {
	if f.cat != nil {
		return f.cat
	}
	cat, err := catalogue.Builtin(catalogue.Options{
		Expand:      func(s string) (string, error) { return "/fake/home" + strings.TrimPrefix(s, "~"), nil },
		CheckItem:   func(string) error { return nil },
		CheckParent: func(string) error { return nil },
	})
	if err != nil {
		panic(err)
	}
	return cat
}

// fakeProbe answers the same for every call and never looks at the machine.
func fakeProbe(fda, loc string) access.Prober {
	return access.Prober{
		FDA:      func() string { return fda },
		Location: func(string) string { return loc },
		Expand:   func(s string) (string, error) { return "/fake/home" + strings.TrimPrefix(s, "~"), nil },
	}
}

// testServer builds a server over a fake engine with fixed free space and
// home, so nothing here looks at the real machine.
func testServer(f *fakeEngine) *server {
	s := newServer(f, "9.9.9", io.Discard, io.Discard)
	s.home = func() (string, error) { return "/fake/home", nil }
	s.probe = fakeProbe(access.FDAGranted, access.LocReadable)
	s.free = func(p string) (int64, int64, error) {
		if p != "/fake/home" {
			return 0, 0, fmt.Errorf("free asked about %q", p)
		}
		return 1000, 2000, nil
	}
	return s
}

func openStore(t *testing.T) *records.Store {
	t.Helper()
	st, err := records.Open(filepath.Join(t.TempDir(), "records"))
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func item(n int) scanner.Item {
	return scanner.Item{
		ID: fmt.Sprintf("i%d", n), Path: fmt.Sprintf("/fake/home/Library/Logs/f%d", n), RuleID: "cleanup.user-logs",
		Module: "cleanup", Group: "user-logs", Title: "User logs", Risk: "safe", Remove: "delete",
		Preselected: true, SizeOnDisk: 4096, NominalSize: 10,
	}
}

func TestHelloAnswersWithVersion(t *testing.T) {
	c := start(t, testServer(&fakeEngine{}))
	c.send(`{"type":"hello","request_id":"1","protocol":1,"extra":[1,2]}`)
	e := c.next()
	if e.str("type") != "hello" || e.str("request_id") != "1" || e.str("version") != "9.9.9" || e["protocol"] != float64(1) {
		t.Errorf("hello answer = %v", e)
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestProtocolMismatchRefusesEverythingAfter(t *testing.T) {
	c := start(t, testServer(&fakeEngine{}))
	c.send(`{"type":"hello","request_id":"1","protocol":2}`)
	e := c.expectError("1", "protocol-mismatch")
	if msg := e.str("message"); !strings.Contains(msg, "2") || !strings.Contains(msg, "1") {
		t.Errorf("message does not name both versions: %q", msg)
	}
	c.send(`{"type":"hello","request_id":"2","protocol":1}`)
	c.expectError("2", "protocol-mismatch")
	c.send(`{"type":"scan","request_id":"3","modules":["cleanup"]}`)
	c.expectError("3", "protocol-mismatch")
	c.send(`{"type":"ignore","request_id":"4","op":"list","module":"cleanup"}`)
	c.expectError("4", "protocol-mismatch")
	c.send(`{"type":"hello","request_id":"5"}`)
	c.expectError("5", "protocol-mismatch")
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestProtocolMissingIsMismatch(t *testing.T) {
	c := start(t, testServer(&fakeEngine{}))
	c.send(`{"type":"hello","request_id":"1"}`)
	c.expectError("1", "protocol-mismatch")
	c.finish()
}

func TestRequestBeforeHello(t *testing.T) {
	c := start(t, testServer(&fakeEngine{}))
	for _, typ := range []string{"status", "scan", "cancel", "plan", "execute", "ignore", "roots", "bogus"} {
		c.send(fmt.Sprintf(`{"type":%q,"request_id":"r-%s"}`, typ, typ))
		c.expectError("r-"+typ, "hello-required")
	}
	c.hello()
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestUnknownRequest(t *testing.T) {
	c := start(t, testServer(&fakeEngine{}))
	c.hello()
	c.send(`{"type":"frobnicate","request_id":"7"}`)
	c.expectError("7", "unknown-request")
	c.send(`{"request_id":"8"}`)
	c.expectError("8", "unknown-request")
	c.finish()
}

func TestBadRequests(t *testing.T) {
	c := start(t, testServer(&fakeEngine{}))
	c.hello()
	for _, l := range []string{
		`not json at all`,
		`[1,2,3]`,
		`"text"`,
		`null`,
		`42`,
		`{"type":"scan"`,
		`{"type":"scan"}`,
		`{"type":"scan","request_id":""}`,
		`{"type":"scan","request_id":5}`,
		`{"type":"scan","request_id":null}`,
	} {
		c.send(l)
		c.expectError("", "bad-request")
	}
	// The id is known, so the error carries it.
	c.send(`{"type":"scan","request_id":"w1","modules":"cleanup"}`)
	c.expectError("w1", "bad-request")
	c.send(`{"type":"plan","request_id":"w2","items":[1]}`)
	c.expectError("w2", "bad-request")
	// A blank line is not a request.
	c.send("")
	c.send("   ")
	c.noMore()
	c.hello()
	c.finish()
}

func TestOverlongLineIsDropped(t *testing.T) {
	c := start(t, testServer(&fakeEngine{}))
	c.hello()
	c.send(`{"type":"hello","request_id":"x","pad":"` + lineOf(maxLine+10) + `"}`)
	c.expectError("", "bad-request")
	c.send(lineOf(5 * maxLine))
	c.expectError("", "bad-request")
	c.hello()

	// A line of exactly the limit is still read.
	pre := `{"type":"hello","request_id":"edge","protocol":1,"pad":"`
	post := `"}`
	c.send(pre + lineOf(maxPlainLine-len(pre)-len(post)) + post)
	if e := c.next(); e.str("type") != "hello" || e.str("request_id") != "edge" {
		t.Errorf("line at the limit: %v", e)
	}
	c.send(pre + lineOf(maxPlainLine-len(pre)-len(post)+1) + post)
	c.expectError("edge", "bad-request")
	// Only a root_reply may be longer than that, up to maxLine.
	c.send(`{"type":"root_reply","request_id":"big","call":"c9","error":"x","pad":"` + lineOf(maxPlainLine+10) + `"}`)
	c.expectError("big", "unknown-call")
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestLastLineWithoutNewlineIsServed(t *testing.T) {
	c := start(t, testServer(&fakeEngine{}))
	io.WriteString(c.in, `{"type":"hello","request_id":"z","protocol":1}`)
	c.in.Close()
	c.closed = true
	if e := c.next(); e.str("type") != "hello" {
		t.Errorf("got %v", e)
	}
	c.sink.close()
	if err := <-c.done; err != nil {
		t.Fatal(err)
	}
}

func TestScanStreamsItemsAndFinishes(t *testing.T) {
	f := &fakeEngine{scan: func(ctx context.Context, m []string, emit func(scanner.Item)) (*scanner.Session, error) {
		if len(m) != 1 || m[0] != "cleanup" {
			t.Errorf("modules = %v", m)
		}
		it := item(1)
		it.LastUsed = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
		emit(it)
		blocked := item(2)
		blocked.Preselected, blocked.Blocked, blocked.BlockedBy = false, scanner.BlockedOwnerRunning, "Example Tool"
		emit(blocked)
		return nil, nil
	}}
	c := start(t, testServer(f))
	c.hello()
	c.send(`{"type":"scan","request_id":"s","modules":["cleanup"]}`)
	evs := c.until("scan_done")
	var items []event
	for _, e := range evs {
		if e.str("request_id") != "s" {
			t.Errorf("event %v has the wrong request id", e)
		}
		if e.str("type") == "item" {
			items = append(items, e)
		}
	}
	if len(items) != 2 {
		t.Fatalf("%d items", len(items))
	}
	b := items[0]["item"].(map[string]any)
	if b["id"] != "i1" || b["last_used"] != "2026-01-02T03:04:05Z" || b["preselected"] != true || b["size_on_disk"] != float64(4096) || b["partial"] != false {
		t.Errorf("item 1 = %v", b)
	}
	if items[1]["item"].(map[string]any)["last_used"] != nil {
		t.Errorf("unknown last_used is not null: %v", items[1])
	}
	if b["blocked"] != "" || b["blocked_by"] != "" {
		t.Errorf("item 1 is blocked: %v", b)
	}
	b2 := items[1]["item"].(map[string]any)
	if b2["blocked"] != "owner-running" || b2["blocked_by"] != "Example Tool" || b2["preselected"] != false {
		t.Errorf("item 2 = %v", b2)
	}
	done := evs[len(evs)-1]
	free := done["free"].(map[string]any)
	if done.str("state") != "finished" || free["raw"] != float64(1000) || free["with_purgeable"] != float64(2000) {
		t.Errorf("scan_done = %v", done)
	}
	if _, ok := done["notes"].([]any); !ok {
		t.Errorf("notes is not an array: %v", done)
	}
	if _, ok := done["groups"].([]any); !ok {
		t.Errorf("groups is not an array: %v", done)
	}
	c.finish()
}

func TestScanErrorCodes(t *testing.T) {
	for _, tc := range []struct {
		err  error
		code string
	}{
		{fmt.Errorf("%w: %q", scanner.ErrUnknownModule, "x"), "unknown-module"},
		{engine.ErrBusy, "busy"},
		{fmt.Errorf("wrapped: %w", engine.ErrBusy), "busy"},
		{errors.New("disk on fire"), "scan-failed"},
	} {
		err := tc.err
		f := &fakeEngine{scan: func(context.Context, []string, func(scanner.Item)) (*scanner.Session, error) { return nil, err }}
		c := start(t, testServer(f))
		c.hello()
		c.send(`{"type":"scan","request_id":"s","modules":["x"]}`)
		c.expectError("s", tc.code)
		c.noMore()
		c.finish()
	}
}

// blockingScan emits one item, then waits for the context.
func blockingScan(started chan<- struct{}) func(context.Context, []string, func(scanner.Item)) (*scanner.Session, error) {
	return func(ctx context.Context, _ []string, emit func(scanner.Item)) (*scanner.Session, error) {
		emit(item(1))
		started <- struct{}{}
		<-ctx.Done()
		return nil, ctx.Err()
	}
}

func TestCancelScanMidWalk(t *testing.T) {
	started := make(chan struct{}, 1)
	c := start(t, testServer(&fakeEngine{scan: blockingScan(started)}))
	c.hello()
	c.send(`{"type":"scan","request_id":"s","modules":["cleanup"]}`)
	<-started
	c.send(`{"type":"cancel","request_id":"c","target":"s"}`)
	t0 := time.Now()
	evs := c.until("scan_done")
	if d := time.Since(t0); d > 10*time.Second {
		t.Errorf("cancel took %v", d)
	}
	done := evs[len(evs)-1]
	if done.str("state") != "cancelled" || done.str("request_id") != "s" {
		t.Errorf("scan_done = %v", done)
	}
	// The scan is over: cancelling it again, or something never started, is unknown.
	c.send(`{"type":"cancel","request_id":"c2","target":"s"}`)
	c.expectError("c2", "unknown-target")
	c.send(`{"type":"cancel","request_id":"c3","target":"nope"}`)
	c.expectError("c3", "unknown-target")
	c.send(`{"type":"cancel","request_id":"c4"}`)
	c.expectError("c4", "unknown-target")
	c.finish()
}

func TestInputClosedCancelsRunningScans(t *testing.T) {
	started := make(chan struct{}, 3)
	c := start(t, testServer(&fakeEngine{scan: blockingScan(started)}))
	c.hello()
	for i := 0; i < 3; i++ {
		c.send(fmt.Sprintf(`{"type":"scan","request_id":"s%d","modules":["cleanup"]}`, i))
		<-started
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
	cancelled := 0
	for _, e := range c.rest() {
		if e.str("type") == "scan_done" && e.str("state") == "cancelled" {
			cancelled++
		}
	}
	if cancelled != 3 {
		t.Errorf("%d scans reported cancelled, want 3", cancelled)
	}
}

func TestDuplicateRequestIDWhileRunning(t *testing.T) {
	started := make(chan struct{}, 1)
	c := start(t, testServer(&fakeEngine{scan: blockingScan(started)}))
	c.hello()
	c.send(`{"type":"scan","request_id":"s","modules":["cleanup"]}`)
	<-started
	c.until("progress")
	c.send(`{"type":"scan","request_id":"s","modules":["cleanup"]}`)
	c.expectError("s", "bad-request")
	c.finish()
}

func TestProgressAtMostEvery200ms(t *testing.T) {
	var clock atomic.Int64
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	f := &fakeEngine{scan: func(ctx context.Context, _ []string, emit func(scanner.Item)) (*scanner.Session, error) {
		emit(item(1))
		emit(item(2))
		emit(item(3))
		clock.Add(int64(199 * time.Millisecond))
		emit(item(4))
		clock.Add(int64(time.Millisecond))
		emit(item(5))
		emit(item(6))
		return nil, nil
	}}
	s := testServer(f)
	s.now = func() time.Time { return base.Add(time.Duration(clock.Load())) }
	c := start(t, s)
	c.hello()
	c.send(`{"type":"scan","request_id":"s","modules":["cleanup"]}`)
	var prog []event
	for _, e := range c.until("scan_done") {
		if e.str("type") == "progress" {
			prog = append(prog, e)
		}
	}
	if len(prog) != 2 || prog[0]["items"] != float64(1) || prog[1]["items"] != float64(5) || prog[1]["bytes"] != float64(5*4096) {
		t.Errorf("progress events = %v", prog)
	}
	c.finish()
}

func TestPlanErrorCodes(t *testing.T) {
	for _, tc := range []struct {
		err  error
		code string
	}{
		{plan.ErrUnknownSession, "unknown-session"},
		{fmt.Errorf("%w (scan is running)", plan.ErrScanNotFinished), "scan-not-finished"},
		{plan.ErrScanExpired, "scan-expired"},
		{plan.ErrEmpty, "empty"},
		{errors.New("checker broke"), "plan-failed"},
	} {
		err := tc.err
		f := &fakeEngine{plan: func(plan.Request) (*plan.Plan, error) { return nil, err }}
		c := start(t, testServer(f))
		c.hello()
		c.send(`{"type":"plan","request_id":"p","session":"x","items":["a"]}`)
		c.expectError("p", tc.code)
		c.finish()
	}
}

func TestPlanReady(t *testing.T) {
	var got plan.Request
	f := &fakeEngine{plan: func(r plan.Request) (*plan.Plan, error) {
		got = r
		return &plan.Plan{ID: "P", Accepted: []plan.Accepted{{Item: item(1), Action: plan.ActionTrash}},
			Rejected: []plan.Rejected{{ItemID: "i2", Reason: plan.ReasonNeedsConfirmation, Detail: "d"}}}, nil
	}}
	c := start(t, testServer(f))
	c.hello()
	c.send(`{"type":"plan","request_id":"p","session":"S","items":["i1","i2"],"confirmed":{"i2":true}}`)
	e := c.next()
	if got.Session != "S" || len(got.Items) != 2 || !got.Confirmed["i2"] {
		t.Errorf("request to engine = %+v", got)
	}
	acc := e["accepted"].([]any)[0].(map[string]any)
	rej := e["rejected"].([]any)[0].(map[string]any)
	if e.str("type") != "plan_ready" || e.str("plan") != "P" || acc["item"] != "i1" || acc["action"] != "trash" ||
		rej["item"] != "i2" || rej["reason"] != "needs-confirmation" || rej["detail"] != "d" {
		t.Errorf("plan_ready = %v", e)
	}
	c.finish()
}

func TestExecuteErrorCodes(t *testing.T) {
	for _, tc := range []struct {
		err  error
		code string
	}{
		{plan.ErrUnknownPlan, "unknown-plan"},
		{plan.ErrPlanUsed, "plan-used"},
		{plan.ErrPlanExpired, "plan-expired"},
		{engine.ErrBusy, "busy"},
		{errors.New("no checker"), "run-failed"},
	} {
		err := tc.err
		f := &fakeEngine{execute: func(context.Context, string, bool, func(executor.Result)) (executor.Summary, error) {
			return executor.Summary{}, err
		}}
		c := start(t, testServer(f))
		c.hello()
		c.send(`{"type":"execute","request_id":"x","plan":"P","dry_run":false}`)
		c.expectError("x", tc.code)
		c.noMore()
		c.finish()
	}
}

func TestExecuteReportsResultsAndSummary(t *testing.T) {
	f := &fakeEngine{execute: func(_ context.Context, id string, dry bool, emit func(executor.Result)) (executor.Summary, error) {
		if id != "P" || !dry {
			t.Errorf("execute(%q, %v)", id, dry)
		}
		emit(executor.Result{ItemID: "i1", Path: "/p/1", State: executor.Deleted, Bytes: 4096, DryRun: true})
		emit(executor.Result{ItemID: "i2", Path: "/p/2", State: executor.Trashed, Bytes: 8192, DryRun: true, TrashedTo: "/t/2"})
		emit(executor.Result{ItemID: "i3", Path: "/p/3", State: executor.Skipped, Reason: "gone", DryRun: true})
		return executor.Summary{Deleted: 1, Trashed: 1, Skipped: 1, FreedBytes: 4096, TrashedBytes: 8192, DryRun: true}, nil
	}}
	c := start(t, testServer(f))
	c.hello()
	c.send(`{"type":"execute","request_id":"x","plan":"P","dry_run":true}`)
	evs := c.until("run_done")
	if len(evs) != 4 {
		t.Fatalf("%d events", len(evs))
	}
	r := evs[1]
	if r.str("type") != "result" || r.str("state") != "trashed" || r.str("trashed_to") != "/t/2" || r["bytes"] != float64(8192) || r["dry_run"] != true {
		t.Errorf("result = %v", r)
	}
	s := evs[3]["summary"].(map[string]any)
	if s["deleted"] != float64(1) || s["freed_bytes"] != float64(4096) || s["trashed_bytes"] != float64(8192) || s["dry_run"] != true {
		t.Errorf("summary = %v", s)
	}
	c.finish()
}

// runGate stands in for the executor: it works through items one at a time,
// each waiting on gate, and skips the rest once ctx is done. It writes a log
// line before it reports an item.
type runGate struct {
	items   int
	gate    chan struct{}
	started chan struct{}
	seen    chan struct{} // closed when ctx is seen to be done
	mu      sync.Mutex
	log     []string
}

func newRunGate(items int) *runGate {
	return &runGate{items: items, gate: make(chan struct{}), started: make(chan struct{}, items), seen: make(chan struct{})}
}

func (g *runGate) execute(ctx context.Context, _ string, _ bool, emit func(executor.Result)) (executor.Summary, error) {
	go func() { <-ctx.Done(); close(g.seen) }()
	var sum executor.Summary
	for i := 1; i <= g.items; i++ {
		id := fmt.Sprintf("i%d", i)
		r := executor.Result{ItemID: id, Path: "/p/" + id}
		if ctx.Err() != nil {
			r.State, r.Reason = executor.Skipped, executor.ReasonCancelled
			sum.Skipped++
		} else {
			g.started <- struct{}{}
			<-g.gate
			r.State = executor.Deleted
			sum.Deleted++
		}
		g.mu.Lock()
		g.log = append(g.log, id)
		g.mu.Unlock()
		emit(r)
	}
	return sum, nil
}

func TestCancelRunSkipsTheRest(t *testing.T) {
	g := newRunGate(3)
	c := start(t, testServer(&fakeEngine{execute: g.execute}))
	c.hello()
	c.send(`{"type":"execute","request_id":"x","plan":"P","dry_run":false}`)
	<-g.started
	c.send(`{"type":"cancel","request_id":"c","target":"x"}`)
	<-g.seen
	c.noMore() // the current item has not finished, so nothing is reported
	close(g.gate)
	evs := c.until("run_done")
	var states []string
	for _, e := range evs[:3] {
		states = append(states, e.str("state")+"/"+e.str("reason"))
	}
	if strings.Join(states, " ") != "deleted/ skipped/cancelled skipped/cancelled" {
		t.Errorf("results = %v", states)
	}
	s := evs[3]["summary"].(map[string]any)
	if s["deleted"] != float64(1) || s["skipped"] != float64(2) {
		t.Errorf("summary = %v", s)
	}
	// The run is over, so cancelling it is unknown.
	c.send(`{"type":"cancel","request_id":"c2","target":"x"}`)
	c.expectError("c2", "unknown-target")
	c.finish()
}

func TestInputClosedMidRunFinishesCurrentItem(t *testing.T) {
	g := newRunGate(3)
	c := start(t, testServer(&fakeEngine{execute: g.execute}))
	c.hello()
	c.send(`{"type":"execute","request_id":"x","plan":"P","dry_run":false}`)
	<-g.started
	c.closed = true
	c.in.Close()
	<-g.seen // Run has passed the end of input on to the run
	select {
	case err := <-c.done:
		t.Fatalf("Run returned (%v) while an item was still being removed", err)
	case <-time.After(100 * time.Millisecond):
	}
	close(g.gate)
	select {
	case err := <-c.done:
		if err != nil {
			t.Errorf("Run = %v, want nil", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not return")
	}
	c.sink.close()
	var results []string
	var done event
	for _, e := range c.rest() {
		switch e.str("type") {
		case "result":
			results = append(results, e.str("item")+":"+e.str("state"))
		case "run_done":
			done = e
		}
	}
	if strings.Join(results, " ") != "i1:deleted i2:skipped i3:skipped" || done == nil {
		t.Errorf("results %v, run_done %v", results, done)
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if strings.Join(g.log, " ") != "i1 i2 i3" {
		t.Errorf("log lines = %v", g.log)
	}
}

func TestSecondExecuteWhileRunningIsBusy(t *testing.T) {
	g := newRunGate(1)
	var mu sync.Mutex
	running := false
	f := &fakeEngine{execute: func(ctx context.Context, id string, dry bool, emit func(executor.Result)) (executor.Summary, error) {
		mu.Lock()
		if running {
			mu.Unlock()
			return executor.Summary{}, engine.ErrBusy
		}
		running = true
		mu.Unlock()
		defer func() { mu.Lock(); running = false; mu.Unlock() }()
		return g.execute(ctx, id, dry, emit)
	}}
	c := start(t, testServer(f))
	c.hello()
	c.send(`{"type":"execute","request_id":"x1","plan":"P1","dry_run":false}`)
	<-g.started
	c.send(`{"type":"execute","request_id":"x2","plan":"P2","dry_run":false}`)
	c.expectError("x2", "busy")
	close(g.gate)
	evs := c.until("run_done")
	if evs[len(evs)-1].str("request_id") != "x1" {
		t.Errorf("run_done = %v", evs[len(evs)-1])
	}
	c.finish()
}

func TestIgnoreAddListRemove(t *testing.T) {
	c := start(t, testServer(&fakeEngine{store: openStore(t)}))
	c.hello()
	ask := func(id, op, path string) event {
		c.sendJSON(map[string]string{"type": "ignore", "request_id": id, "op": op, "module": "cleanup", "path": path})
		return c.next()
	}
	paths := func(e event) string {
		var out []string
		for _, p := range e["paths"].([]any) {
			out = append(out, p.(string))
		}
		return strings.Join(out, ",")
	}
	if e := ask("1", "list", ""); e.str("type") != "ignore" || e.str("module") != "cleanup" || paths(e) != "" {
		t.Errorf("empty list = %v", e)
	}
	if e := ask("2", "add", "/a/b"); paths(e) != "/a/b" {
		t.Errorf("add = %v", e)
	}
	if e := ask("3", "add", "/a/b"); paths(e) != "/a/b" {
		t.Errorf("add twice = %v", e)
	}
	if e := ask("4", "add", "/a/c"); paths(e) != "/a/b,/a/c" {
		t.Errorf("second add = %v", e)
	}
	if e := ask("5", "remove", "/a/b"); paths(e) != "/a/c" {
		t.Errorf("remove = %v", e)
	}
	if e := ask("6", "remove", "/never/was"); paths(e) != "/a/c" {
		t.Errorf("remove of absent = %v", e)
	}
	if e := ask("7", "add", "relative/path"); e.str("code") != "bad-request" || e.str("request_id") != "7" {
		t.Errorf("relative path = %v", e)
	}
	if e := ask("8", "frob", "/x"); e.str("code") != "bad-request" {
		t.Errorf("unknown op = %v", e)
	}
	c.send(`{"type":"ignore","request_id":"9","op":"list"}`)
	c.expectError("9", "bad-request")
	c.finish()
}

// Many scans write at once; every line must still be one whole object and
// every event must carry the id of the scan that caused it.
func TestConcurrentScansWriteWholeLines(t *testing.T) {
	const scans, per = 12, 300
	f := &fakeEngine{scan: func(ctx context.Context, m []string, emit func(scanner.Item)) (*scanner.Session, error) {
		var wg sync.WaitGroup
		for w := 0; w < 3; w++ { // the engine may call emit from several goroutines
			wg.Add(1)
			go func() {
				defer wg.Done()
				for i := 0; i < per/3; i++ {
					emit(item(i))
				}
			}()
		}
		wg.Wait()
		return nil, nil
	}}
	c := start(t, testServer(f))
	c.hello()
	for i := 0; i < scans; i++ {
		c.send(fmt.Sprintf(`{"type":"scan","request_id":"s%d","modules":["cleanup"]}`, i))
	}
	counts := map[string]int{}
	done := 0
	for done < scans {
		e := c.next()
		id := e.str("request_id")
		if !strings.HasPrefix(id, "s") {
			t.Fatalf("event without a scan id: %v", e)
		}
		switch e.str("type") {
		case "item":
			counts[id]++
		case "scan_done":
			if counts[id] != per {
				t.Errorf("%s: %d items before scan_done, want %d", id, counts[id], per)
			}
			done++
		case "progress":
		default:
			t.Fatalf("unexpected %v", e)
		}
	}
	c.finish()
}

type failingWriter struct{ n int }

func (w *failingWriter) Write(p []byte) (int, error) {
	if w.n--; w.n < 0 {
		return 0, errors.New("pipe closed")
	}
	return len(p), nil
}

func TestWriteFailureStopsEverythingAndIsReturned(t *testing.T) {
	started := make(chan struct{}, 1)
	s := testServer(&fakeEngine{scan: blockingScan(started)})
	pr, pw := io.Pipe()
	s.out = &failingWriter{n: 3}
	done := make(chan error, 1)
	go func() { done <- s.run(context.Background(), pr) }()
	io.WriteString(pw, `{"type":"hello","request_id":"h","protocol":1}`+"\n")
	io.WriteString(pw, `{"type":"scan","request_id":"s","modules":["cleanup"]}`+"\n")
	<-started
	// hello, item and progress were written; scan_done after the cancel fails.
	pw.Close()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "pipe closed") {
			t.Errorf("Run = %v, want the write error", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not return")
	}
}

func TestHelloListsModulesFromTheCatalogue(t *testing.T) {
	c := start(t, testServer(&fakeEngine{}))
	c.send(`{"type":"hello","request_id":"1","protocol":1}`)
	e := c.next()
	mods, _ := e["modules"].([]any)
	// All eight modules, in catalogue order.
	var ids []string
	for _, x := range mods {
		ids = append(ids, x.(map[string]any)["id"].(string))
	}
	if want := []string{"cleanup", "developer", "virtual-machines", "ai-models", "applications", "files", "privacy", "extensions"}; !reflect.DeepEqual(ids, want) {
		t.Fatalf("modules = %v, want %v", ids, want)
	}
	m := mods[0].(map[string]any)
	if m["id"] != "cleanup" || m["title"] != "Cleanup" || m["summary"] == "" {
		t.Errorf("module = %v", m)
	}
	groups, _ := m["groups"].([]any)
	if len(groups) != 12 {
		t.Fatalf("groups = %v", m["groups"])
	}
	first := groups[0].(map[string]any)
	last := groups[11].(map[string]any)
	if first["id"] != "user-caches" || first["title"] != "User caches" || last["id"] != "ios-backups" || last["title"] != "iOS device backups" {
		t.Errorf("groups = %v", groups)
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

// The window has a page for privacy, so hello offers it with its groups. No Overview counts it as a step.
func TestHelloOffersPrivacyAndTheOverviewStepsLeaveItOut(t *testing.T) {
	s := testServer(&fakeEngine{})
	c := start(t, s)
	c.send(`{"type":"hello","request_id":"1","protocol":1}`)
	mods, _ := c.next()["modules"].([]any)
	var groups []string
	for _, x := range mods {
		if m := x.(map[string]any); m["id"] == "privacy" {
			for _, g := range m["groups"].([]any) {
				groups = append(groups, g.(map[string]any)["id"].(string))
			}
		}
	}
	if want := []string{"browser-history", "browser-cookies", "recent-items"}; !reflect.DeepEqual(groups, want) {
		t.Errorf("groups of privacy = %v", groups)
	}
	// cleanup, developer, virtual-machines, ai-models, applications, memory, startup.
	if got := overviewStepCount(s.eng.Catalogue()); got != 7 {
		t.Errorf("steps of the Overview = %d, want 7", got)
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestStatusAnswers(t *testing.T) {
	tests := []struct{ fda, loc string }{
		{access.FDAGranted, access.LocReadable},
		{access.FDADenied, access.LocNotReadable},
		{access.FDAUnknown, access.LocNotPresent},
	}
	for _, tc := range tests {
		t.Run(tc.fda+"/"+tc.loc, func(t *testing.T) {
			s := testServer(&fakeEngine{})
			s.probe = fakeProbe(tc.fda, tc.loc)
			c := start(t, s)
			c.hello()
			c.send(`{"type":"status","request_id":"s1"}`)
			e := c.next()
			if e.str("type") != "status" || e.str("request_id") != "s1" || e.str("version") != "9.9.9" || e.str("full_disk_access") != tc.fda {
				t.Fatalf("status = %v", e)
			}
			locs, _ := e["locations"].([]any)
			wantIDs := []string{"trash", "mail-downloads", "ios-backups"}
			wantTitles := []string{"Trash", "Mail downloads", "iOS device backups"}
			if len(locs) != 3 {
				t.Fatalf("locations = %v", e["locations"])
			}
			for i, l := range locs {
				m := l.(map[string]any)
				if m["id"] != wantIDs[i] || m["title"] != wantTitles[i] || m["state"] != tc.loc {
					t.Errorf("location %d = %v", i, m)
				}
			}
			if err := c.finish(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestStatusStatesPerLocation(t *testing.T) {
	s := testServer(&fakeEngine{})
	s.probe = fakeProbe(access.FDAGranted, "")
	s.probe.Location = func(p string) string {
		switch {
		case strings.HasSuffix(p, ".Trash"):
			return access.LocNotReadable
		case strings.HasSuffix(p, "Mail Downloads"):
			return access.LocReadable
		}
		return access.LocNotPresent
	}
	c := start(t, s)
	c.hello()
	c.send(`{"type":"status","request_id":"s1"}`)
	e := c.next()
	var got []string
	for _, l := range e["locations"].([]any) {
		got = append(got, l.(map[string]any)["state"].(string))
	}
	if want := []string{"not readable", "readable", "not present"}; !reflect.DeepEqual(got, want) {
		t.Errorf("states = %v, want %v", got, want)
	}
	c.finish()
}

func TestStatusDuringScanIsNotABusyJob(t *testing.T) {
	release := make(chan struct{})
	started := make(chan struct{})
	f := &fakeEngine{scan: func(ctx context.Context, m []string, emit func(scanner.Item)) (*scanner.Session, error) {
		close(started)
		select {
		case <-release:
		case <-ctx.Done():
		}
		return nil, nil
	}}
	c := start(t, testServer(f))
	c.hello()
	c.send(`{"type":"scan","request_id":"2","modules":["cleanup"]}`)
	<-started
	// The same id as the running scan is refused, a fresh one is answered.
	c.send(`{"type":"status","request_id":"3"}`)
	if e := c.next(); e.str("type") != "status" || e.str("request_id") != "3" {
		t.Fatalf("got %v", e)
	}
	c.send(`{"type":"status","request_id":"4"}`)
	if e := c.next(); e.str("type") != "status" {
		t.Fatalf("got %v", e)
	}
	close(release)
	c.until("scan_done")
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestExecuteNeedsDryRun(t *testing.T) {
	called := false
	f := &fakeEngine{execute: func(context.Context, string, bool, func(executor.Result)) (executor.Summary, error) {
		called = true
		return executor.Summary{}, nil
	}}
	c := start(t, testServer(f))
	c.hello()
	c.send(`{"type":"execute","request_id":"x","plan":"P"}`)
	e := c.next()
	if e.str("type") != "error" || e.str("code") != "bad-request" || e.str("message") != "execute needs dry_run" {
		t.Errorf("event = %v", e)
	}
	c.noMore()
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
	if called {
		t.Error("Execute was called without dry_run")
	}
}

func TestExecuteFailureAfterResultsEndsWithRunDone(t *testing.T) {
	f := &fakeEngine{execute: func(_ context.Context, _ string, _ bool, emit func(executor.Result)) (executor.Summary, error) {
		emit(executor.Result{ItemID: "i1", Path: "/p/1", State: executor.Deleted, Bytes: 4096})
		return executor.Summary{Deleted: 1, FreedBytes: 4096}, errors.New("log write failed")
	}}
	c := start(t, testServer(f))
	c.hello()
	c.send(`{"type":"execute","request_id":"x","plan":"P","dry_run":false}`)
	evs := c.until("run_done")
	if len(evs) != 2 || evs[0].str("type") != "result" {
		t.Fatalf("events = %v", evs)
	}
	done := evs[1]
	eb, _ := done["error"].(map[string]any)
	if eb["code"] != "run-failed" || eb["message"] != "log write failed" {
		t.Errorf("error = %v", done["error"])
	}
	if s := done["summary"].(map[string]any); s["deleted"] != float64(1) || s["freed_bytes"] != float64(4096) {
		t.Errorf("summary = %v", s)
	}
	c.noMore() // no separate error event
	c.finish()
}

func TestExecuteFailureBeforeResultsIsOnlyAnError(t *testing.T) {
	f := &fakeEngine{execute: func(context.Context, string, bool, func(executor.Result)) (executor.Summary, error) {
		return executor.Summary{}, errors.New("no checker")
	}}
	c := start(t, testServer(f))
	c.hello()
	c.send(`{"type":"execute","request_id":"x","plan":"P","dry_run":false}`)
	c.expectError("x", "run-failed")
	c.noMore()
	c.finish()
}

func i64(n int64) *int64 { return &n }

func TestRunDoneFreeSpace(t *testing.T) {
	run := func(dry bool, before, after *int64) (event, []bool) {
		f := &fakeEngine{freeBefore: before, freeAfter: after,
			execute: func(context.Context, string, bool, func(executor.Result)) (executor.Summary, error) {
				return executor.Summary{}, nil
			}}
		s := testServer(f)
		// The server must not measure on its own for a run.
		s.free = func(string) (int64, int64, error) {
			t.Error("serve measured free space for execute")
			return 0, 0, errors.New("not expected")
		}
		c := start(t, s)
		c.hello()
		c.send(fmt.Sprintf(`{"type":"execute","request_id":"x","plan":"P","dry_run":%v}`, dry))
		evs := c.until("run_done")
		c.finish()
		return evs[len(evs)-1], f.dryFlags()
	}
	e, flags := run(false, i64(100), i64(250))
	if len(flags) != 1 || flags[0] {
		t.Errorf("Execute got dry flags %v, want [false]", flags)
	}
	b, _ := e["free_before"].(map[string]any)
	a, _ := e["free_after"].(map[string]any)
	if b["raw"] != float64(100) || a["raw"] != float64(250) {
		t.Errorf("free_before %v, free_after %v", e["free_before"], e["free_after"])
	}
	e, flags = run(true, i64(1), i64(2)) // the engine gives nothing for a dry run
	if len(flags) != 1 || !flags[0] {
		t.Errorf("Execute got dry flags %v, want [true]", flags)
	}
	if _, ok := e["free_before"]; ok {
		t.Errorf("dry run has free_before: %v", e)
	}
	if _, ok := e["free_after"]; ok {
		t.Errorf("dry run has free_after: %v", e)
	}
	e, _ = run(false, nil, nil) // a failed measurement is left out
	if _, ok := e["free_before"]; ok {
		t.Errorf("failed measurement left free_before: %v", e)
	}
	if _, ok := e["free_after"]; ok {
		t.Errorf("failed measurement left free_after: %v", e)
	}
	e, _ = run(false, nil, i64(7)) // each one stands on its own
	if _, ok := e["free_before"]; ok {
		t.Errorf("free_before present: %v", e)
	}
	if a, _ := e["free_after"].(map[string]any); a["raw"] != float64(7) {
		t.Errorf("free_after = %v", e["free_after"])
	}
}

func TestExecuteNullDryRunIsRefused(t *testing.T) {
	f := &fakeEngine{execute: func(context.Context, string, bool, func(executor.Result)) (executor.Summary, error) {
		return executor.Summary{}, nil
	}}
	c := start(t, testServer(f))
	c.hello()
	c.send(`{"type":"execute","request_id":"x","plan":"P","dry_run":null}`)
	c.expectError("x", "bad-request")
	c.noMore()
	c.finish()
	if got := f.dryFlags(); len(got) != 0 {
		t.Errorf("Execute was called: %v", got)
	}
}

func TestCancelThenErrorGivesOneRunDoneWithError(t *testing.T) {
	started := make(chan struct{})
	f := &fakeEngine{execute: func(ctx context.Context, _ string, _ bool, emit func(executor.Result)) (executor.Summary, error) {
		emit(executor.Result{ItemID: "i1", Path: "/p/1", State: executor.Deleted, Bytes: 10})
		close(started)
		<-ctx.Done()
		emit(executor.Result{ItemID: "i2", Path: "/p/2", State: executor.Skipped, Reason: "cancelled"})
		return executor.Summary{Deleted: 1, Skipped: 1, FreedBytes: 10}, errors.New("log write failed")
	}}
	c := start(t, testServer(f))
	c.hello()
	c.send(`{"type":"execute","request_id":"x","plan":"P","dry_run":false}`)
	<-started
	c.send(`{"type":"cancel","request_id":"c","target":"x"}`)
	evs := c.until("run_done")
	var errs, dones int
	for _, e := range evs {
		switch e.str("type") {
		case "error":
			errs++
		case "run_done":
			dones++
		}
	}
	last := evs[len(evs)-1]
	if errs != 0 || dones != 1 {
		t.Fatalf("%d error events, %d run_done: %v", errs, dones, evs)
	}
	if eb, _ := last["error"].(map[string]any); eb["code"] != "run-failed" {
		t.Errorf("error = %v", last["error"])
	}
	if s := last["summary"].(map[string]any); s["deleted"] != float64(1) || s["skipped"] != float64(1) {
		t.Errorf("summary = %v", s)
	}
	c.noMore()
	c.finish()
}

// countingFailWriter fails every write from the failAt-th on and counts the
// writes it was asked for, so a test can see that none follows the first
// failure.
type countingFailWriter struct {
	mu     sync.Mutex
	failAt int
	calls  int
}

func (w *countingFailWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.calls++
	if w.calls >= w.failAt {
		return 0, errors.New("broken pipe")
	}
	return len(p), nil
}

func (w *countingFailWriter) count() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.calls
}

// A failed write to stdout cancels a running scan at once, while stdin is
// still open, and no write is tried after it.
func TestWriteFailureCancelsScanBeforeInputEnds(t *testing.T) {
	cancelled := make(chan struct{})
	started := make(chan struct{}, 1)
	scan := func(ctx context.Context, _ []string, emit func(scanner.Item)) (*scanner.Session, error) {
		emit(item(1)) // the second write of the server: it fails
		started <- struct{}{}
		<-ctx.Done()
		close(cancelled)
		return nil, ctx.Err()
	}
	s := testServer(&fakeEngine{scan: scan})
	w := &countingFailWriter{failAt: 2} // hello is written, the item is not
	s.out = w
	pr, pw := io.Pipe()
	done := make(chan error, 1)
	go func() { done <- s.run(context.Background(), pr) }()
	io.WriteString(pw, `{"type":"hello","request_id":"h","protocol":1}`+"\n")
	io.WriteString(pw, `{"type":"scan","request_id":"s","modules":["cleanup"]}`+"\n")
	<-started
	select {
	case <-cancelled:
	case <-time.After(10 * time.Second):
		t.Fatal("the scan was not cancelled after the write failed")
	}
	pw.Close()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "broken pipe") {
			t.Errorf("Run = %v, want the write error", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not return")
	}
	if n := w.count(); n != 2 {
		t.Errorf("%d writes were tried, want 2 (hello and the failed item)", n)
	}
}

// Once the first write has failed, requests that follow start no work.
func TestNoNewJobAfterWriteFailure(t *testing.T) {
	var executed atomic.Int32
	exec := func(_ context.Context, _ string, _ bool, _ func(executor.Result)) (executor.Summary, error) {
		executed.Add(1)
		return executor.Summary{}, nil
	}
	s := testServer(&fakeEngine{execute: exec})
	w := &countingFailWriter{failAt: 1} // the answer to hello fails
	s.out = w
	pr, pw := io.Pipe()
	done := make(chan error, 1)
	go func() { done <- s.run(context.Background(), pr) }()
	io.WriteString(pw, `{"type":"hello","request_id":"h","protocol":1}`+"\n")
	pw.Close()
	select {
	case err := <-done:
		if err == nil {
			t.Error("Run = nil, want the write error")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not return")
	}
	if executed.Load() != 0 || w.count() != 1 {
		t.Errorf("%d runs started, %d writes tried; want 0 and 1", executed.Load(), w.count())
	}
}

func TestHelloAndStatusCarryLogPath(t *testing.T) {
	st := openStore(t)
	c := start(t, testServer(&fakeEngine{store: st}))
	c.send(`{"type":"hello","request_id":"1","protocol":1}`)
	if got := c.next().str("log_path"); got != st.LogPath() || !filepath.IsAbs(got) {
		t.Errorf("hello log_path = %q, want %q", got, st.LogPath())
	}
	c.send(`{"type":"status","request_id":"2"}`)
	if got := c.next().str("log_path"); got != st.LogPath() {
		t.Errorf("status log_path = %q, want %q", got, st.LogPath())
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}
