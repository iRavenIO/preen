//go:build preentest

package helper

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/engine"
	"github.com/iRavenIO/preen/core/executor"
	"github.com/iRavenIO/preen/core/memory"
	"github.com/iRavenIO/preen/core/netview"
	"github.com/iRavenIO/preen/core/paths"
	"github.com/iRavenIO/preen/core/plan"
	"github.com/iRavenIO/preen/core/protect/act"
	"github.com/iRavenIO/preen/core/protect/scan"
	"github.com/iRavenIO/preen/core/records"
	"github.com/iRavenIO/preen/core/root"
	"github.com/iRavenIO/preen/core/scanner"
)

// fakeEngine is the root engine behind the small interface. It records which
// person every call was for.
type fakeEngine struct {
	mu     sync.Mutex
	wifi   func(context.Context, string, []string) (root.WifiResult, error)
	calls  []string
	people []uint32

	scan    func(ctx context.Context, p root.Person, modules []string, emit func(scanner.Item)) (ScanOut, error)
	plan    func(ctx context.Context, p root.Person, session string, items []string, confirmed map[string]bool) (*engine.RootPlan, error)
	execute func(ctx context.Context, p root.Person, planID string, dry bool, digest string, emit func(executor.Result)) (engine.RootRun, error)
	moves   func(p root.Person) ([]root.MoveInfo, error)
	restore func(ctx context.Context, p root.Person, id string, dry bool, confirm string) (root.Result, error)
	free    func(ctx context.Context, p root.Person) (memory.FreeResult, error)

	snapshot func(ctx context.Context, p root.Person) (root.StartupView, error)
	change   func(ctx context.Context, p root.Person, req root.StartupChangeRequest) (root.StartupResult, error)

	btm    func(ctx context.Context, p root.Person, dry bool) (root.Result, error)
	prunes int

	pscan func(ctx context.Context, p root.Person, keep scan.Ignorer, progress func(scan.Progress)) (string, scan.Result, error)
	pfile func(ctx context.Context, p root.Person, path string) (string, scan.Result, error)
	pplan func(ctx context.Context, p root.Person, session string, items []string) (*act.Plan, error)
	pexec func(ctx context.Context, p root.Person, planID string, dry bool, digest string) ([]act.Result, error)
	// pquar and prestore answer the quarantine list and restore.
	pquar    func(ctx context.Context, p root.Person) ([]act.ListEntry, error)
	prestore func(ctx context.Context, p root.Person, id string, dry bool) (act.RestoreResult, error)

	net func(ctx context.Context, p root.Person) (netview.Report, error)
}

func (f *fakeEngine) BTMReset(ctx context.Context, p root.Person, dry bool) (root.Result, error) {
	f.note("btm_reset", p)
	if f.btm != nil {
		return f.btm(ctx, p, dry)
	}
	return root.Result{State: root.StateDone, Runs: []records.StartupRun{{Form: "resetbtm", Exit: 0}}}, nil
}

func (f *fakeEngine) WifiForget(ctx context.Context, p root.Person, device string, names []string) (root.WifiResult, error) {
	f.note("wifi_forget", p)
	if f.wifi != nil {
		return f.wifi(ctx, device, names)
	}
	return root.WifiResult{}, nil
}

func (f *fakeEngine) MaintenanceRun(_ context.Context, p root.Person, _ string) (root.MaintenanceResult, error) {
	f.note("maintenance_run", p)
	return root.MaintenanceResult{}, nil
}

func (f *fakeEngine) SnapshotsDelete(_ context.Context, p root.Person, _ []string) (root.SnapshotsResult, error) {
	f.note("snapshots_delete", p)
	return root.SnapshotsResult{}, nil
}

func (f *fakeEngine) Prune() {
	f.mu.Lock()
	f.prunes++
	f.mu.Unlock()
}

func (f *fakeEngine) StartupSnapshot(ctx context.Context, p root.Person) (root.StartupView, error) {
	f.note("startup", p)
	if f.snapshot != nil {
		return f.snapshot(ctx, p)
	}
	return root.StartupView{ID: "RS1"}, nil
}

func (f *fakeEngine) StartupChange(ctx context.Context, p root.Person, req root.StartupChangeRequest) (root.StartupResult, error) {
	f.note("startup_change", p)
	if f.change != nil {
		return f.change(ctx, p, req)
	}
	return root.StartupResult{State: "done"}, nil
}

func (f *fakeEngine) note(call string, p root.Person) {
	f.mu.Lock()
	f.calls = append(f.calls, call)
	f.people = append(f.people, p.UID())
	f.mu.Unlock()
}

func (f *fakeEngine) count(call string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		if c == call {
			n++
		}
	}
	return n
}

func (f *fakeEngine) total() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

func (f *fakeEngine) Scan(ctx context.Context, p root.Person, m []string, emit func(scanner.Item)) (ScanOut, error) {
	f.note("scan", p)
	if f.scan != nil {
		return f.scan(ctx, p, m, emit)
	}
	return ScanOut{Session: hex32}, nil
}

func (f *fakeEngine) Plan(ctx context.Context, p root.Person, s string, items []string, c map[string]bool) (*engine.RootPlan, error) {
	f.note("plan", p)
	if f.plan != nil {
		return f.plan(ctx, p, s, items, c)
	}
	return &engine.RootPlan{Plan: &plan.Plan{ID: "plan1"}, Digest: "digest1", Items: len(items), Expires: time.Unix(2000, 0)}, nil
}

func (f *fakeEngine) Execute(ctx context.Context, p root.Person, id string, dry bool, digest string, emit func(executor.Result)) (engine.RootRun, error) {
	f.note("execute", p)
	if f.execute != nil {
		return f.execute(ctx, p, id, dry, digest, emit)
	}
	return engine.RootRun{}, nil
}

func (f *fakeEngine) Moves(p root.Person) ([]root.MoveInfo, error) {
	f.note("moves", p)
	if f.moves != nil {
		return f.moves(p)
	}
	return nil, nil
}

func (f *fakeEngine) Restore(ctx context.Context, p root.Person, id string, dry bool, confirm string) (root.Result, error) {
	f.note("restore", p)
	if f.restore != nil {
		return f.restore(ctx, p, id, dry, confirm)
	}
	return root.Result{State: "done"}, nil
}

func (f *fakeEngine) Free(ctx context.Context, p root.Person) (memory.FreeResult, error) {
	f.note("free", p)
	if f.free != nil {
		return f.free(ctx, p)
	}
	return memory.FreeResult{State: memory.StateDone}, nil
}

func (f *fakeEngine) Finish(ctx context.Context, p root.Person, id string, dry bool, confirm string) (root.Result, error) {
	f.note("finish", p)
	return root.Result{State: "done"}, nil
}

// env is a handler on the pipe, with a fake machine behind it.
type env struct {
	t      *testing.T
	h      *Handler
	svc    string
	req    string
	fe     *fakeEngine
	admin  func(uint32) bool
	access Access
	cfg    Config
	clock  *fakeClock
}

const fakeBuild = "00000100"

type envOpt func(*env)

func newEnv(t *testing.T, opts ...envOpt) *env {
	t.Helper()
	t.Cleanup(paths.SetSystemRootForTest(t.TempDir()))
	e := &env{t: t, fe: &fakeEngine{}, svc: "svc." + t.Name(), admin: func(uid uint32) bool { return uid != 700 },
		access: Access{Trash: AccessYes, TCC: AccessNo}, clock: &fakeClock{t: time.Unix(5000, 0)}}
	for _, o := range opts {
		o(e)
	}
	e.cfg = Config{
		Engine: e.fe,
		PersonFor: func(uid uint32) (root.Person, error) {
			if uid < 501 {
				return root.Person{}, root.ErrNoPerson
			}
			return root.NewPersonForTest(uid, 20, fmt.Sprintf("u%d", uid), fmt.Sprintf("/Users/u%d", uid))
		},
		Admin:  func(p root.Person) (bool, error) { return e.admin(p.UID()), nil },
		Access: func(root.Person) Access { return e.access },
		Build:  fakeBuild, Bundle: "/Applications/Preen.app", Floor: FloorState{Floor: 100},
		Clock: e.clock.now, ScanTimeout: time.Minute,
	}
	return e
}

func (e *env) start(mods ...func(*Config)) {
	e.t.Helper()
	for _, m := range mods {
		m(&e.cfg)
	}
	h, err := New(e.cfg)
	if err != nil {
		e.t.Fatal(err)
	}
	e.h = h
	req, err := AppRequirement(fakeTeam, e.cfg.Floor.Floor)
	if err != nil {
		e.t.Fatal(err)
	}
	e.req = req
	l, err := NewListener(ListenConfig{Service: e.svc, Requirement: req, Accept: h})
	if err != nil {
		e.t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { l.Serve(ctx); close(done) }()
	for i := 0; i < 200; i++ {
		pipeMu.Lock()
		_, ok := pipes[e.svc]
		pipeMu.Unlock()
		if ok {
			break
		}
		time.Sleep(time.Millisecond)
	}
	e.t.Cleanup(func() { cancel(); <-done })
}

func (e *env) dial(uid uint32) *Client {
	e.t.Helper()
	c, err := Dial(e.svc, PeerSpec{UID: uid, Meets: e.req})
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(c.Close)
	return c
}

type msg map[string]any

func parse(t *testing.T, b []byte) msg {
	t.Helper()
	var m msg
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("not JSON: %s", b)
	}
	return m
}

func (e *env) call(c *Client, raw string) msg {
	e.t.Helper()
	r, _, err := c.Call([]byte(raw))
	if err != nil {
		e.t.Fatalf("%s: %v", raw, err)
	}
	return parse(e.t, r)
}

func wantErr(t *testing.T, m msg, code string) {
	t.Helper()
	if m["type"] != "error" || m["code"] != code {
		t.Fatalf("want error %s, got %v", code, m)
	}
}

func wantType(t *testing.T, m msg, typ string) {
	t.Helper()
	if m["type"] != typ {
		t.Fatalf("want %s, got %v", typ, m)
	}
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for i := 0; i < 2000; i++ {
		if cond() {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func item(session, id string) scanner.Item {
	return scanner.Item{ID: id, Session: session, Path: "/Library/Caches/" + id, RuleID: "r", Module: "cleanup", Group: "g", Title: id, SizeOnDisk: 10}
}

// ---- who the person is ----

// The person is made from the user id the system gave for the peer, never from
// a field of the message.
func TestPersonComesFromThePeerNotTheRequest(t *testing.T) {
	e := newEnv(t)
	e.start()
	c := e.dial(502)
	wantType(t, e.call(c, `{"op":"scan","modules":["cleanup"]}`), "scan_done")
	if len(e.fe.people) != 1 || e.fe.people[0] != 502 {
		t.Fatalf("the engine acted for %v", e.fe.people)
	}
	// There is no field to say otherwise.
	for _, raw := range []string{
		`{"op":"scan","modules":["cleanup"],"uid":501}`,
		`{"op":"scan","modules":["cleanup"],"user":"u501"}`,
		`{"op":"scan","modules":["cleanup"],"home":"/Users/u501"}`,
		`{"op":"scan","modules":["cleanup"],"person":{"uid":501}}`,
	} {
		wantErr(t, e.call(c, raw), CodeBadRequest)
	}
	if e.fe.count("scan") != 1 {
		t.Errorf("a refused request reached the engine")
	}
	// Another peer, another person.
	c2 := e.dial(503)
	e.call(c2, `{"op":"scan","modules":["cleanup"]}`)
	if e.fe.people[1] != 503 {
		t.Errorf("people %v", e.fe.people)
	}
}

func TestAPeerWithNoPersonIsRefused(t *testing.T) {
	e := newEnv(t)
	e.start()
	for _, uid := range []uint32{0, 99, 500} {
		c := e.dial(uid)
		wantErr(t, e.call(c, `{"op":"scan","modules":["cleanup"]}`), CodeNoPerson)
		wantErr(t, e.call(c, `{"op":"hello"}`), CodeNoPerson)
	}
	if e.fe.total() != 0 {
		t.Error("the engine was called")
	}
}

// A person made for another user id than the peer's is refused too.
func TestAPersonForAnotherUserIDIsRefused(t *testing.T) {
	e := newEnv(t)
	e.start(func(c *Config) {
		c.PersonFor = func(uid uint32) (root.Person, error) { return root.NewPersonForTest(uid+1, 20, "x", "/Users/x") }
	})
	wantErr(t, e.call(e.dial(502), `{"op":"scan","modules":["cleanup"]}`), CodeNoPerson)
	if e.fe.total() != 0 {
		t.Error("the engine was called")
	}
}

func TestAnAdministratorIsNeededForTheRootOps(t *testing.T) {
	e := newEnv(t)
	e.start()
	c := e.dial(700)
	h := e.call(c, `{"op":"hello"}`)
	wantType(t, h, "hello")
	if h["person"].(map[string]any)["admin"] != false || h["person"].(map[string]any)["uid"].(float64) != 700 {
		t.Errorf("hello %v", h)
	}
	if a := h["access"].(map[string]any); a["trash"] != "unknown" {
		t.Errorf("a standard user is not probed: %v", a)
	}
	for _, raw := range []string{
		`{"op":"scan","modules":["cleanup"]}`,
		`{"op":"plan","session":"s","items":["a"]}`,
		`{"op":"execute","plan":"p","dry_run":true}`,
		`{"op":"moves"}`,
		`{"op":"restore","record":"r","dry_run":true}`,
		`{"op":"cancel","request":"r"}`,
		`{"op":"exit"}`,
		`{"op":"free"}`,
	} {
		wantErr(t, e.call(c, raw), CodeNotAdmin)
	}
	if e.fe.total() != 0 {
		t.Errorf("the engine was called: %v", e.fe.calls)
	}
	select {
	case <-e.h.ExitRequested():
		t.Error("a standard user stopped the helper")
	default:
	}
}

func TestAnAdminGroupThatCannotBeReadIsNotAdmin(t *testing.T) {
	e := newEnv(t)
	e.start(func(c *Config) {
		c.Admin = func(root.Person) (bool, error) { return true, errors.New("no group database") }
	})
	wantErr(t, e.call(e.dial(502), `{"op":"scan","modules":["cleanup"]}`), CodeNotAdmin)
}

// ---- the requirement, before any message ----

func TestAPeerThatFailsTheRequirementGetsNoReplyAndNoConnection(t *testing.T) {
	e := newEnv(t)
	e.start()
	for name, meets := range map[string]string{
		"nothing":           "",
		"another team":      strings.Replace(e.req, "AAAAAAAAAA", "BBBBBBBBBB", 1),
		"a lower floor":     strings.Replace(e.req, `>= "00000100"`, `>= "00000001"`, 1),
		"the helper itself": strings.Replace(e.req, `"dev.koushamad.preen"`, `"dev.koushamad.preen.helper"`, 1),
		"no build clause":   strings.Split(e.req, " and info[")[0],
	} {
		c, err := Dial(e.svc, PeerSpec{UID: 502, Meets: meets})
		if err != nil {
			t.Fatal(err)
		}
		for _, raw := range []string{`{"op":"hello"}`, `{"op":"scan","modules":["cleanup"]}`, `not json`, `{"op":"exit"}`} {
			r, ev, err := c.Call([]byte(raw))
			if !errors.Is(err, ErrDropped) || r != nil || len(ev) != 0 {
				t.Errorf("%s: %q got a reply %s %v", name, raw, r, err)
			}
		}
		c.Close()
	}
	if e.fe.total() != 0 {
		t.Errorf("the engine was called: %v", e.fe.calls)
	}
	if n := e.h.Idle().Holding(); n != 0 {
		t.Errorf("a dropped peer holds the helper (%d)", n)
	}
	select {
	case <-e.h.ExitRequested():
		t.Error("a dropped peer stopped the helper")
	default:
	}
}

func TestConnectRefusesAnUnsignedPeer(t *testing.T) {
	e := newEnv(t)
	e.start()
	if c, err := e.h.Connect(Peer{UID: 502}); !errors.Is(err, ErrUntrusted) || c != nil {
		t.Errorf("Connect: %v %v", c, err)
	}
	if e.h.Idle().Holding() != 0 {
		t.Error("an untrusted peer holds the helper")
	}
}

// ---- floor ----

func TestAHelperBelowTheFloorAnswersOnlyHello(t *testing.T) {
	e := newEnv(t)
	e.start(func(c *Config) { c.Floor = FloorState{Floor: 300, Older: true} })
	c := e.dial(502)
	h := e.call(c, `{"op":"hello"}`)
	wantType(t, h, "hello")
	if h["status"] != "older-than-before" || h["floor"] != "00000300" || h["build"] != fakeBuild {
		t.Errorf("hello %v", h)
	}
	for _, raw := range []string{`{"op":"scan","modules":["cleanup"]}`, `{"op":"moves"}`, `{"op":"exit"}`} {
		wantErr(t, e.call(c, raw), CodeOlderThanBefore)
	}
	if e.fe.total() != 0 {
		t.Error("the engine was called")
	}
}

func TestHelloFields(t *testing.T) {
	e := newEnv(t)
	e.start()
	h := e.call(e.dial(502), `{"id":"h1","op":"hello"}`)
	if h["id"] != "h1" || h["type"] != "hello" || h["protocol"].(float64) != ProtocolVersion || h["build"] != fakeBuild ||
		h["bundle"] != "/Applications/Preen.app" || h["floor"] != "00000100" || h["status"] != "ok" {
		t.Errorf("hello %v", h)
	}
	if p := h["person"].(map[string]any); p["uid"].(float64) != 502 || p["admin"] != true {
		t.Errorf("person %v", p)
	}
	if a := h["access"].(map[string]any); a["trash"] != "yes" || a["tcc"] != "no" {
		t.Errorf("access %v", a)
	}
}

// ---- one at a time, cancel, disconnect ----

func TestASecondScanOrRunIsBusyAndReadsAreNot(t *testing.T) {
	e := newEnv(t)
	release := make(chan struct{})
	e.fe.scan = func(ctx context.Context, p root.Person, m []string, emit func(scanner.Item)) (ScanOut, error) {
		select {
		case <-release:
		case <-ctx.Done():
		}
		return ScanOut{Session: hex32}, ctx.Err()
	}
	e.start()
	a, b := e.dial(502), e.dial(502)
	first := a.Go([]byte(`{"id":"one","op":"scan","modules":["cleanup"]}`))
	waitFor(t, "the scan to start", func() bool { return e.fe.count("scan") == 1 })
	wantErr(t, e.call(b, `{"op":"scan","modules":["cleanup"]}`), CodeBusy)
	wantErr(t, e.call(a, `{"op":"scan","modules":["cleanup"]}`), CodeBusy)
	wantErr(t, e.call(b, `{"op":"execute","plan":"p","dry_run":true}`), CodeUnknownPlan) // not busy: the plan is unknown first
	wantType(t, e.call(b, `{"op":"hello"}`), "hello")
	wantType(t, e.call(b, `{"op":"moves"}`), "moves")
	if e.fe.count("scan") != 1 {
		t.Error("a busy scan reached the engine")
	}
	close(release)
	r, _, err := first.Wait()
	if err != nil {
		t.Fatal(err)
	}
	wantType(t, parse(t, r), "scan_done")
	wantType(t, e.call(b, `{"op":"scan","modules":["cleanup"]}`), "scan_done")
}

func TestBusyAlsoStopsAPlanAndARestore(t *testing.T) {
	e := newEnv(t)
	release := make(chan struct{})
	e.fe.scan = func(ctx context.Context, p root.Person, m []string, emit func(scanner.Item)) (ScanOut, error) {
		return ScanOut{Session: hex32}, nil
	}
	e.fe.execute = func(ctx context.Context, p root.Person, id string, dry bool, digest string, emit func(executor.Result)) (engine.RootRun, error) {
		<-release
		return engine.RootRun{}, nil
	}
	e.start()
	a := e.dial(502)
	wantType(t, e.call(a, `{"op":"scan","modules":["cleanup"]}`), "scan_done")
	wantType(t, e.call(a, `{"op":"plan","session":"`+hex32+`","items":["x"]}`), "plan_ready")
	run := a.Go([]byte(`{"op":"execute","plan":"plan1","dry_run":false,"confirm":"digest1"}`))
	waitFor(t, "the run", func() bool { return e.fe.count("execute") == 1 })
	b := e.dial(502)
	wantErr(t, e.call(b, `{"op":"restore","record":"`+hex32+`","dry_run":true}`), CodeBusy)
	wantErr(t, e.call(b, `{"op":"finish","record":"`+hex32+`","dry_run":true}`), CodeBusy)
	wantErr(t, e.call(b, `{"op":"scan","modules":["cleanup"]}`), CodeBusy)
	close(release)
	r, _, _ := run.Wait()
	wantType(t, parse(t, r), "run_done")
}

// A client that goes away cancels its scan; the helper is free for the next.
func TestAScanIsCancelledWhenTheClientGoesAway(t *testing.T) {
	e := newEnv(t)
	started := make(chan struct{})
	cancelled := make(chan struct{})
	e.fe.scan = func(ctx context.Context, p root.Person, m []string, emit func(scanner.Item)) (ScanOut, error) {
		close(started)
		<-ctx.Done()
		close(cancelled)
		return ScanOut{}, ctx.Err()
	}
	e.start()
	a := e.dial(502)
	call := a.Go([]byte(`{"op":"scan","modules":["cleanup"]}`))
	<-started
	if e.h.Idle().Holding() != 2 { // the connection and the scan
		t.Errorf("holding %d", e.h.Idle().Holding())
	}
	a.Close()
	select {
	case <-cancelled:
	case <-time.After(5 * time.Second):
		t.Fatal("the scan was not cancelled")
	}
	if _, _, err := call.Wait(); !errors.Is(err, ErrDropped) {
		t.Errorf("a closed connection got a reply: %v", err)
	}
	waitFor(t, "the slot", func() bool { return e.h.Idle().Holding() == 0 })
	e.fe.scan = nil
	wantType(t, e.call(e.dial(502), `{"op":"scan","modules":["cleanup"]}`), "scan_done")
}

// When its client goes, a run ends the item it is on and leaves the rest. The
// slot is given back once.
func TestARunStopsWhenTheClientGoesAway(t *testing.T) {
	e := newEnv(t)
	started := make(chan struct{})
	e.fe.execute = func(ctx context.Context, p root.Person, id string, dry bool, digest string, emit func(executor.Result)) (engine.RootRun, error) {
		close(started)
		<-ctx.Done()
		emit(executor.Result{ItemID: "late"}) // sent to nobody
		return engine.RootRun{}, nil
	}
	e.start()
	a := e.dial(502)
	wantType(t, e.call(a, `{"op":"scan","modules":["cleanup"]}`), "scan_done")
	wantType(t, e.call(a, `{"op":"plan","session":"`+hex32+`","items":["x"]}`), "plan_ready")
	a.Go([]byte(`{"op":"execute","plan":"plan1","dry_run":false,"confirm":"digest1"}`))
	<-started
	a.Close()
	waitFor(t, "the slot", func() bool { return e.h.Idle().Holding() == 0 })
	b := e.dial(502)
	e.fe.scan = nil
	wantType(t, e.call(b, `{"op":"scan","modules":["cleanup"]}`), "scan_done")
}

func TestCancelByRequestSessionAndRun(t *testing.T) {
	e := newEnv(t)
	started := make(chan struct{}, 1)
	e.fe.scan = func(ctx context.Context, p root.Person, m []string, emit func(scanner.Item)) (ScanOut, error) {
		emit(item("sess1", "i1"))
		started <- struct{}{}
		<-ctx.Done()
		return ScanOut{}, ctx.Err()
	}
	e.start()
	a := e.dial(502)
	// By the id of the scan request.
	call := a.Go([]byte(`{"id":"scan1","op":"scan","modules":["cleanup"]}`))
	<-started
	wantType(t, e.call(a, `{"op":"cancel","request":"scan1"}`), "ok")
	r, _, err := call.Wait()
	if err != nil {
		t.Fatal(err)
	}
	wantErr(t, parse(t, r), CodeCancelled)
	// By the session id the item events carried.
	call = a.Go([]byte(`{"id":"scan2","op":"scan","modules":["cleanup"]}`))
	<-started
	wantType(t, e.call(a, `{"op":"cancel","session":"sess1"}`), "ok")
	r, _, _ = call.Wait()
	wantErr(t, parse(t, r), CodeCancelled)
	// A cancel of nothing that is running is ok, of an id that is not the
	// person's is unknown.
	wantType(t, e.call(a, `{"op":"cancel","request":"nothing"}`), "ok")
	wantErr(t, e.call(a, `{"op":"cancel","session":"`+hex32+`"}`), CodeUnknownSession)
	wantErr(t, e.call(a, `{"op":"cancel","run":"`+hex32+`"}`), CodeUnknownPlan)
	// Another connection cannot cancel this one's scan.
	call = a.Go([]byte(`{"id":"scan3","op":"scan","modules":["cleanup"]}`))
	<-started
	b := e.dial(502)
	wantType(t, e.call(b, `{"op":"cancel","request":"scan3"}`), "ok")
	e.h.mu.Lock()
	err = e.h.job.ctx.Err()
	e.h.mu.Unlock()
	if err != nil {
		t.Fatalf("another connection cancelled the scan: %v", err)
	}
	wantType(t, e.call(a, `{"op":"cancel","request":"scan3"}`), "ok")
	call.Wait()

	// A run is cancelled by its plan id.
	e.fe.scan = nil
	runStarted := make(chan struct{})
	e.fe.execute = func(ctx context.Context, p root.Person, id string, dry bool, digest string, emit func(executor.Result)) (engine.RootRun, error) {
		close(runStarted)
		<-ctx.Done()
		return engine.RootRun{}, nil
	}
	wantType(t, e.call(a, `{"op":"scan","modules":["cleanup"]}`), "scan_done")
	wantType(t, e.call(a, `{"op":"plan","session":"`+hex32+`","items":["x"]}`), "plan_ready")
	call = a.Go([]byte(`{"op":"execute","plan":"plan1","dry_run":false,"confirm":"digest1"}`))
	<-runStarted
	wantType(t, e.call(a, `{"op":"cancel","run":"plan1"}`), "ok")
	r, _, _ = call.Wait()
	done := parse(t, r)
	wantType(t, done, "run_done")
	if done["cancelled"] != true {
		t.Errorf("run_done %v", done)
	}
}

// ---- bounds ----

func TestAScanOfTooManyItemsIsStopped(t *testing.T) {
	e := newEnv(t)
	var sawCancel bool
	e.fe.scan = func(ctx context.Context, p root.Person, m []string, emit func(scanner.Item)) (ScanOut, error) {
		for i := 0; i < 50; i++ {
			emit(item("s", fmt.Sprintf("i%d", i)))
		}
		sawCancel = ctx.Err() != nil
		return ScanOut{Session: hex32}, nil
	}
	e.start(func(c *Config) { c.MaxScanItems = 5 })
	c := e.dial(502)
	r, events, err := c.Call([]byte(`{"op":"scan","modules":["cleanup"]}`))
	if err != nil {
		t.Fatal(err)
	}
	wantErr(t, parse(t, r), CodeTooLarge)
	if len(events) != 5 || !sawCancel {
		t.Errorf("%d events, cancelled %v", len(events), sawCancel)
	}
}

func TestAScanThatTakesTooLongIsStopped(t *testing.T) {
	e := newEnv(t)
	e.fe.scan = func(ctx context.Context, p root.Person, m []string, emit func(scanner.Item)) (ScanOut, error) {
		<-ctx.Done()
		return ScanOut{}, ctx.Err()
	}
	e.start(func(c *Config) { c.ScanTimeout = 30 * time.Millisecond })
	wantErr(t, e.call(e.dial(502), `{"op":"scan","modules":["cleanup"]}`), CodeCancelled)
}

// The limit of time keeps what was listed and says that the list is a part.
func TestAScanOutOfTimeKeepsWhatWasListed(t *testing.T) {
	e := newEnv(t)
	e.fe.scan = func(ctx context.Context, p root.Person, m []string, emit func(scanner.Item)) (ScanOut, error) {
		emit(scanner.Item{Session: hex32, ID: "a", SizeOnDisk: 1})
		<-ctx.Done()
		return ScanOut{Session: hex32, Groups: []scanner.GroupSummary{{ID: "g", Items: 0, State: scanner.GroupEmpty}}}, ctx.Err()
	}
	e.start(func(c *Config) { c.ScanTimeout = 30 * time.Millisecond })
	r, events, err := e.dial(502).Call([]byte(`{"op":"scan","modules":["cleanup"]}`))
	if err != nil {
		t.Fatal(err)
	}
	done := parse(t, r)
	wantType(t, done, "scan_done")
	if !strings.Contains(string(r), outOfTimeDetail[:20]) || strings.Contains(string(r), scanner.GroupEmpty) || len(events) != 1 {
		t.Errorf("%d events, %s", len(events), r)
	}
}

func TestBadRequestsNeverReachTheEngine(t *testing.T) {
	e := newEnv(t)
	e.start()
	c := e.dial(502)
	for _, raw := range []string{
		`{"op":"scan"}`, `{"op":"shell","cmd":"id"}`, `[]`, ``, "{\"op\":\"hello\"}\x00",
		`{"op":"plan","session":"s","items":["a b"]}`,
		`{"op":"execute","plan":"p"}`,
		`{"op":"scan","modules":["cleanup"],"path":"/etc"}`,
		`{"op":"hello"}` + strings.Repeat(" ", MaxMessage),
	} {
		wantErr(t, e.call(c, raw), CodeBadRequest)
	}
	if e.fe.total() != 0 {
		t.Errorf("the engine was called: %v", e.fe.calls)
	}
}

// ---- ids belong to the person ----

func TestIDsBelongToThePersonThatMadeThem(t *testing.T) {
	e := newEnv(t)
	e.start()
	a, b := e.dial(502), e.dial(503)
	wantType(t, e.call(a, `{"op":"scan","modules":["cleanup"]}`), "scan_done")
	// 503 cannot plan from 502's session, not even to learn it exists.
	wantErr(t, e.call(b, `{"op":"plan","session":"`+hex32+`","items":["x"]}`), CodeUnknownSession)
	wantErr(t, e.call(b, `{"op":"cancel","session":"`+hex32+`"}`), CodeUnknownSession)
	if e.fe.count("plan") != 0 {
		t.Error("another person's plan reached the engine")
	}
	wantType(t, e.call(a, `{"op":"plan","session":"`+hex32+`","items":["x"]}`), "plan_ready")
	wantErr(t, e.call(b, `{"op":"execute","plan":"plan1","dry_run":true}`), CodeUnknownPlan)
	wantErr(t, e.call(b, `{"op":"cancel","run":"plan1"}`), CodeUnknownPlan)
	if e.fe.count("execute") != 0 {
		t.Error("another person's plan was run")
	}
	// A session is not a plan and a plan is not a session.
	wantErr(t, e.call(a, `{"op":"execute","plan":"`+hex32+`","dry_run":true}`), CodeUnknownPlan)
	wantErr(t, e.call(a, `{"op":"plan","session":"plan1","items":["x"]}`), CodeUnknownSession)
	// The same id used by the same person on another connection works: ids
	// belong to the person.
	a2 := e.dial(502)
	wantType(t, e.call(a2, `{"op":"execute","plan":"plan1","dry_run":true}`), "run_done")
}

// Whatever the engine says about another person's id looks like an id that does
// not exist; a move of another person is unknown.
func TestTheEnginesNotYoursLooksLikeUnknown(t *testing.T) {
	e := newEnv(t)
	e.fe.restore = func(ctx context.Context, p root.Person, id string, dry bool, confirm string) (root.Result, error) {
		return root.Result{}, fmt.Errorf("%w: x", engine.ErrUnknownMove)
	}
	e.fe.plan = func(ctx context.Context, p root.Person, s string, i []string, c map[string]bool) (*engine.RootPlan, error) {
		return nil, engine.ErrNotYours
	}
	e.start()
	c := e.dial(502)
	wantErr(t, e.call(c, `{"op":"restore","record":"`+hex32+`","dry_run":true}`), CodeUnknownMove)
	wantType(t, e.call(c, `{"op":"scan","modules":["cleanup"]}`), "scan_done")
	m := e.call(c, `{"op":"plan","session":"`+hex32+`","items":["x"]}`)
	wantErr(t, m, CodeUnknownSession)
	if strings.Contains(fmt.Sprint(m["message"]), "another person") {
		t.Errorf("the message tells that the id exists: %v", m)
	}
}

// ---- the confirmation is not an authorization ----

func TestARealRunNeedsTheDigestOfThePlanAndAnAdministrator(t *testing.T) {
	e := newEnv(t)
	e.start()
	a := e.dial(502)
	wantType(t, e.call(a, `{"op":"scan","modules":["cleanup"]}`), "scan_done")
	p := e.call(a, `{"op":"plan","session":"`+hex32+`","items":["x"]}`)
	wantType(t, p, "plan_ready")
	if p["digest"] != "digest1" || p["plan"] != "plan1" {
		t.Fatalf("plan %v", p)
	}
	for _, raw := range []string{
		`{"op":"execute","plan":"plan1","dry_run":false}`,
		`{"op":"execute","plan":"plan1","dry_run":false,"confirm":""}`,
		`{"op":"execute","plan":"plan1","dry_run":false,"confirm":"other"}`,
	} {
		wantErr(t, e.call(a, raw), CodeConfirmMismatch)
	}
	if e.fe.count("execute") != 0 {
		t.Fatal("a run was made without the digest")
	}
	// The plan was not spent by the tries.
	wantType(t, e.call(a, `{"op":"execute","plan":"plan1","dry_run":false,"confirm":"digest1"}`), "run_done")
	if e.fe.count("execute") != 1 {
		t.Error("the run did not reach the engine")
	}
	// Once taken, the plan is gone from the handler too.
	wantErr(t, e.call(a, `{"op":"execute","plan":"plan1","dry_run":true}`), CodeUnknownPlan)
}

func TestADryRunNeedsNoDigestAndARealRestoreNeedsTheMoveId(t *testing.T) {
	e := newEnv(t)
	e.start()
	a := e.dial(502)
	wantErr(t, e.call(a, `{"op":"restore","record":"`+hex32+`","dry_run":false}`), CodeConfirmMismatch)
	wantErr(t, e.call(a, `{"op":"restore","record":"`+hex32+`","dry_run":false,"confirm":"x"}`), CodeConfirmMismatch)
	if e.fe.count("restore") != 0 {
		t.Fatal("reached the engine")
	}
	wantType(t, e.call(a, `{"op":"restore","record":"`+hex32+`","dry_run":true}`), "restore_done")
	wantType(t, e.call(a, `{"op":"restore","record":"`+hex32+`","dry_run":false,"confirm":"`+hex32+`"}`), "restore_done")
	wantType(t, e.call(a, `{"op":"finish","record":"`+hex32+`","dry_run":true}`), "finish_done")
}

// ---- results and events ----

func TestScanEventsAndReply(t *testing.T) {
	e := newEnv(t)
	e.fe.scan = func(ctx context.Context, p root.Person, m []string, emit func(scanner.Item)) (ScanOut, error) {
		it := item("S1", "i1")
		it.Preselected = true // the helper never preselects
		emit(it)
		emit(item("S1", "i2"))
		return ScanOut{Session: "S1", Groups: []scanner.GroupSummary{{ID: "g", Items: 2, Size: 20, State: "ok"}},
			Notes: []scanner.RuleNote{{RuleID: "r", Reason: "no-access", Detail: "d"}}}, nil
	}
	e.start()
	r, events, err := e.dial(502).Call([]byte(`{"id":"q1","op":"scan","modules":["cleanup"]}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 3 {
		t.Fatalf("events %d", len(events))
	}
	first := parse(t, events[0])
	if first["type"] != "item" || first["id"] != "q1" || first["item"] != "i1" || first["preselected"] != false || first["size"].(float64) != 10 {
		t.Errorf("item event %v", first)
	}
	if g := parse(t, events[2]); g["type"] != "group" || g["group"] != "g" || g["items"].(float64) != 2 {
		t.Errorf("group event %v", g)
	}
	done := parse(t, r)
	if done["type"] != "scan_done" || done["id"] != "q1" || done["session"] != "S1" || done["items"].(float64) != 2 || done["bytes"].(float64) != 20 {
		t.Errorf("scan_done %v", done)
	}
	if n := done["notes"].([]any); len(n) != 1 {
		t.Errorf("notes %v", n)
	}
}

func TestPlanAndRunReplies(t *testing.T) {
	e := newEnv(t)
	e.fe.plan = func(ctx context.Context, p root.Person, s string, items []string, c map[string]bool) (*engine.RootPlan, error) {
		if s != hex32 || len(items) != 2 || !c["a"] {
			t.Errorf("plan call %s %v %v", s, items, c)
		}
		return &engine.RootPlan{
			Plan: &plan.Plan{ID: "P", Accepted: []plan.Accepted{{Item: item("s", "a"), Restore: &plan.RestoreFacts{Available: true, Entries: 3, Bytes: 9, Attributes: true}}},
				Rejected: []plan.Rejected{{ItemID: "b", Path: "/Library/Caches/b", Reason: "policy", Detail: "d"}}},
			Dry:   []executor.Result{{ItemID: "a", Path: "/Library/Caches/a", State: executor.Trashed, DryRun: true}},
			Items: 1, Bytes: 10, Digest: "D", Expires: time.Unix(4000, 0),
		}, nil
	}
	e.fe.execute = func(ctx context.Context, p root.Person, id string, dry bool, digest string, emit func(executor.Result)) (engine.RootRun, error) {
		emit(executor.Result{ItemID: "a", Path: "/Library/Caches/a", State: executor.Trashed, TrashedTo: "/Users/u502/.Trash/a"})
		return engine.RootRun{Summary: executor.Summary{Trashed: 1, TrashedBytes: 10}, Changed: 0}, nil
	}
	e.start()
	c := e.dial(502)
	wantType(t, e.call(c, `{"op":"scan","modules":["cleanup"]}`), "scan_done")
	pr := e.call(c, `{"id":"p1","op":"plan","session":"`+hex32+`","items":["a","b"],"confirmed":{"a":true}}`)
	wantType(t, pr, "plan_ready")
	acc := pr["accepted"].([]any)[0].(map[string]any)
	if pr["plan"] != "P" || pr["digest"] != "D" || pr["items"].(float64) != 1 || pr["bytes"].(float64) != 10 || pr["expires"] != "1970-01-01T01:06:40Z" ||
		acc["item"] != "a" || acc["restore"].(map[string]any)["attributes"] != true || len(pr["refused"].([]any)) != 1 || len(pr["dry"].([]any)) != 1 {
		t.Errorf("plan_ready %v", pr)
	}
	r, events, err := c.Call([]byte(`{"id":"x1","op":"execute","plan":"P","dry_run":false,"confirm":"D"}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || parse(t, events[0])["type"] != "result" || parse(t, events[0])["trashed_to"] != "/Users/u502/.Trash/a" {
		t.Errorf("events %s", events)
	}
	done := parse(t, r)
	if done["type"] != "run_done" || done["id"] != "x1" || done["trashed"].(float64) != 1 || done["trashed_bytes"].(float64) != 10 {
		t.Errorf("run_done %v", done)
	}
}

func TestMapErrors(t *testing.T) {
	cases := map[string]struct {
		err  error
		code string
	}{
		"busy":       {engine.ErrBusy, CodeBusy},
		"rootbusy":   {root.ErrBusy, CodeBusy},
		"noperson":   {root.ErrNoPerson, CodeNoPerson},
		"notadmin":   {root.ErrNotAdmin, CodeNotAdmin},
		"expired":    {fmt.Errorf("x: %w", plan.ErrPlanExpired), CodePlanExpired},
		"used":       {plan.ErrPlanUsed, CodePlanUsed},
		"unknown":    {plan.ErrUnknownPlan, CodeUnknownPlan},
		"toolarge":   {plan.ErrRootTooLarge, CodeTooLarge},
		"confirm":    {engine.ErrRootConfirmMismatch, CodeConfirmMismatch},
		"unfinished": {plan.ErrScanNotFinished, CodeScanNotFinished},
		"cancelled":  {context.Canceled, CodeCancelled},
		"other":      {errors.New("boom\nwith a newline"), CodeFailed},
	}
	for name, c := range cases {
		if got := mapErr(c.err, CodeUnknownSession); got.Code != c.code {
			t.Errorf("%s: %s", name, got.Code)
		}
	}
	if got := mapErr(engine.ErrNotYours, CodeUnknownPlan); got.Code != CodeUnknownPlan {
		t.Errorf("notyours %v", got)
	}
	if m := clip("a\nb\x00" + strings.Repeat("é", 600)); strings.ContainsAny(m, "\n\x00") || len(m) > 512 {
		t.Errorf("clip %q", m)
	}
}

func TestUnsupportedOpsAreDecodedAndRefused(t *testing.T) {
	e := newEnv(t)
	e.start()
	c := e.dial(502)
	for _, raw := range []string{`{"op":"read","read":"processes"}`} {
		wantErr(t, e.call(c, raw), CodeUnsupported)
	}
}

func TestMovesList(t *testing.T) {
	e := newEnv(t)
	e.fe.moves = func(p root.Person) ([]root.MoveInfo, error) {
		return []root.MoveInfo{{ID: hex32, Time: time.Unix(0, 0), Path: "/Library/Caches/a", TrashedTo: "/Users/u502/.Trash/a", Status: "done", Entries: 3, CanRestore: true}}, nil
	}
	e.start()
	m := e.call(e.dial(502), `{"id":"m","op":"moves"}`)
	wantType(t, m, "moves")
	row := m["moves"].([]any)[0].(map[string]any)
	if row["record"] != hex32 || row["can_restore"] != true || row["can_finish"] != false {
		t.Errorf("moves %v", m)
	}
}

// ---- exit and idle ----

func TestExitOpEndsTheHelper(t *testing.T) {
	e := newEnv(t)
	e.start()
	select {
	case <-e.h.ExitRequested():
		t.Fatal("exit before the op")
	default:
	}
	wantType(t, e.call(e.dial(502), `{"op":"exit"}`), "ok")
	select {
	case <-e.h.ExitRequested():
	case <-time.After(time.Second):
		t.Fatal("the exit op did not end the helper")
	}
	wantType(t, e.call(e.dial(502), `{"op":"exit"}`), "ok") // a second one is harmless
}

func TestTheHelperIsIdleOnlyWhenNothingIsConnectedOrRunning(t *testing.T) {
	e := newEnv(t)
	e.start()
	e.clock.advance(time.Hour)
	if !e.h.Idle().Expired() {
		t.Fatal("not idle with nobody there")
	}
	c := e.dial(502)
	// A peer that has sent nothing holds nothing: the connection object is made
	// at its first message.
	wantType(t, e.call(c, `{"op":"hello"}`), "hello")
	e.clock.advance(time.Hour)
	if e.h.Idle().Expired() {
		t.Error("idle with a connection open")
	}
	c.Close()
	if e.h.Idle().Expired() {
		t.Error("idle at the moment the last connection went")
	}
	e.clock.advance(IdleTime)
	if !e.h.Idle().Expired() {
		t.Error("not idle 10 s after the last connection")
	}
}

func TestNewNeedsAnEngineAndAPerson(t *testing.T) {
	if _, err := New(Config{}); err == nil {
		t.Error("New with nothing")
	}
}
