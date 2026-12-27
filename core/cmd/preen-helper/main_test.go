//go:build preentest

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/datafile"
	"github.com/iRavenIO/preen/core/engine"
	"github.com/iRavenIO/preen/core/executor"
	"github.com/iRavenIO/preen/core/firewall"
	"github.com/iRavenIO/preen/core/helper"
	"github.com/iRavenIO/preen/core/memory"
	"github.com/iRavenIO/preen/core/netmon"
	"github.com/iRavenIO/preen/core/netview"
	"github.com/iRavenIO/preen/core/paths"
	"github.com/iRavenIO/preen/core/protect/act"
	"github.com/iRavenIO/preen/core/protect/scan"
	"github.com/iRavenIO/preen/core/root"
	"github.com/iRavenIO/preen/core/scanner"
)

const fakeTeam = "AAAAAAAAAA"

func TestItStartsOnlyWhenLaunchdStartedItAsRoot(t *testing.T) {
	cases := []struct {
		ppid, euid int
		ok         bool
	}{
		{1, 0, true},
		{1, 501, false},  // launchd, but not root
		{4242, 0, false}, // root from a shell or sudo
		{4242, 501, false},
		{0, 0, false},
		{1, -1, false},
	}
	for _, c := range cases {
		err := startedByLaunchd(c.ppid, c.euid)
		if (err == nil) != c.ok {
			t.Errorf("ppid %d euid %d: %v", c.ppid, c.euid, err)
		}
	}
}

func TestHardenSetsUmaskAndEmptiesTheEnvironment(t *testing.T) {
	saved := os.Environ()
	old := syscall.Umask(0o022)
	t.Cleanup(func() {
		syscall.Umask(old)
		os.Clearenv()
		for _, kv := range saved {
			for i := 0; i < len(kv); i++ {
				if kv[i] == '=' {
					os.Setenv(kv[:i], kv[i+1:])
					break
				}
			}
		}
	})
	os.Setenv("PREEN_TEST_VAR", "x")
	harden()
	if got := os.Environ(); len(got) != 0 {
		t.Errorf("environment %v", got)
	}
	if got := syscall.Umask(0o077); got != 0o077 {
		t.Errorf("umask %o", got)
	}
}

func TestBundleOf(t *testing.T) {
	for in, want := range map[string]string{
		"/Applications/Preen.app/Contents/MacOS/preen-helper": "/Applications/Preen.app",
		"/tmp/preen-helper": "",
		"":                  "",
		"/a.app":            "",
	} {
		if got := bundleOf(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}

// ---- run, over the pipe ----

type fakeEng struct{}

func (fakeEng) Scan(context.Context, root.Person, []string, func(scanner.Item)) (helper.ScanOut, error) {
	return helper.ScanOut{Session: "0123456789abcdef0123456789abcdef"}, nil
}
func (fakeEng) Plan(context.Context, root.Person, string, []string, map[string]bool) (*engine.RootPlan, error) {
	return nil, errors.New("no")
}
func (fakeEng) Execute(context.Context, root.Person, string, bool, string, func(executor.Result)) (engine.RootRun, error) {
	return engine.RootRun{}, errors.New("no")
}
func (fakeEng) Moves(root.Person) ([]root.MoveInfo, error) { return nil, nil }
func (fakeEng) Restore(context.Context, root.Person, string, bool, string) (root.Result, error) {
	return root.Result{}, errors.New("no")
}
func (fakeEng) Finish(context.Context, root.Person, string, bool, string) (root.Result, error) {
	return root.Result{}, errors.New("no")
}

func (fakeEng) StartupSnapshot(context.Context, root.Person) (root.StartupView, error) {
	return root.StartupView{}, errors.New("no")
}

func (fakeEng) StartupChange(context.Context, root.Person, root.StartupChangeRequest) (root.StartupResult, error) {
	return root.StartupResult{}, errors.New("no")
}

func (fakeEng) WifiForget(context.Context, root.Person, string, []string) (root.WifiResult, error) {
	return root.WifiResult{}, nil
}

func (fakeEng) MaintenanceRun(context.Context, root.Person, string) (root.MaintenanceResult, error) {
	return root.MaintenanceResult{}, nil
}

func (fakeEng) SnapshotsDelete(context.Context, root.Person, []string) (root.SnapshotsResult, error) {
	return root.SnapshotsResult{}, nil
}

func (fakeEng) BTMReset(context.Context, root.Person, bool) (root.Result, error) {
	return root.Result{}, errors.New("not in this test")
}

func (fakeEng) Prune() {}

func (fakeEng) NetSnapshot(context.Context, root.Person) (netview.Report, error) {
	return netview.Report{Rows: []netview.Row{}, Notes: []string{}}, nil
}

func (fakeEng) ProtectFile(context.Context, root.Person, string) (string, scan.Result, error) {
	return "", scan.Result{}, nil
}

func (fakeEng) ProtectScan(context.Context, root.Person, scan.Ignorer, func(scan.Progress)) (string, scan.Result, error) {
	return "", scan.Result{}, errors.New("not here")
}

func (fakeEng) ProtectPlan(context.Context, root.Person, string, []string) (*act.Plan, error) {
	return nil, errors.New("not here")
}

func (fakeEng) ProtectQuarantine(context.Context, root.Person) ([]act.ListEntry, error) {
	return nil, errors.New("not here")
}

func (fakeEng) ProtectRestore(context.Context, root.Person, string, bool) (act.RestoreResult, error) {
	return act.RestoreResult{}, errors.New("not here")
}

func (fakeEng) ProtectExecute(context.Context, root.Person, string, bool, string) ([]act.Result, error) {
	return nil, errors.New("not here")
}

func (fakeEng) Free(context.Context, root.Person) (memory.FreeResult, error) {
	return memory.FreeResult{}, errors.New("no")
}

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

type rig struct {
	t        *testing.T
	dir      string
	d        deps
	clk      *clock
	opened   int
	listened int
	result   chan error
	cancel   context.CancelFunc
	fin      chan struct{}
}

// emptyGeo points root's data places at an empty folder, so that no test reads
// what is installed on the Mac.
func emptyGeo(t *testing.T) {
	t.Helper()
	slot := t.TempDir()
	old := rootGeoPlaces
	rootGeoPlaces = func(string) datafile.Places { return datafile.Places{Slot: slot} }
	reloadRootGeo()
	t.Cleanup(func() { rootGeoPlaces = old; reloadRootGeo() })
}

func newRig(t *testing.T, build string) *rig {
	t.Helper()
	emptyGeo(t)
	t.Cleanup(paths.SetSystemRootForTest(t.TempDir()))
	t.Cleanup(root.SetAdminForTest(func(uint32) (bool, error) { return true, nil }))
	r := &rig{t: t, dir: t.TempDir(), clk: &clock{t: time.Unix(9000, 0)}, result: make(chan error, 1), fin: make(chan struct{})}
	// A failed test must not leave its helper registered under the service name.
	t.Cleanup(func() {
		if r.cancel == nil {
			return
		}
		r.cancel()
		select {
		case <-r.fin:
		case <-time.After(runLimit):
			t.Error("run did not return at cleanup")
		}
	})
	r.d = deps{
		build:   build,
		version: "0.15.0",
		bundle:  "/Applications/Preen.app",
		team:    func() (string, error) { return fakeTeam, nil },
		engine:  func() (helper.Engine, string, error) { r.opened++; return fakeEng{}, r.dir, nil },
		personFor: func(uid uint32) (root.Person, error) {
			return root.NewPersonForTest(uid, 20, "person", "/Users/person")
		},
		listen: func(c helper.ListenConfig) (helper.Listener, error) {
			r.listened++
			return helper.NewListener(c)
		},
		clock: r.clk.now,
		tick:  2 * time.Millisecond,
	}
	return r
}

func (r *rig) start(ctx context.Context) {
	// A helper an earlier test left would take the dials of this one and drop
	// them, since its requirement is another.
	if _, err := helper.Dial(helper.ServiceName, helper.PeerSpec{}); err == nil {
		r.t.Fatal("the helper of an earlier test still serves")
	}
	ctx, r.cancel = context.WithCancel(ctx)
	go func() {
		r.result <- run(ctx, r.d)
		close(r.fin)
	}()
}

func (r *rig) dial(floor uint64) *helper.Client {
	r.t.Helper()
	req, err := helper.AppRequirement(fakeTeam, floor)
	if err != nil {
		r.t.Fatal(err)
	}
	return r.dialServed(helper.ServiceName, helper.PeerSpec{UID: 502, Meets: req})
}

// dialServed waits until the service is served. It gives up when the program
// ended, not after a count of tries: a loaded Mac may take long to start it.
// The long limit is only for a program that neither serves nor ends.
func (r *rig) dialServed(service string, spec helper.PeerSpec) *helper.Client {
	r.t.Helper()
	limit := time.After(90 * time.Second)
	for {
		c, err := helper.Dial(service, spec)
		if err == nil {
			return c
		}
		select {
		case <-r.fin:
			r.t.Fatal("run ended before " + service + " was served")
		case <-limit:
			r.t.Fatal(service + " was not served")
		case <-time.After(time.Millisecond):
		}
	}
}

func hello(t *testing.T, c *helper.Client) map[string]any {
	t.Helper()
	b, _, err := c.Call([]byte(`{"op":"hello"}`))
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	json.Unmarshal(b, &m)
	return m
}

// runLimit is waited for in full only when run never ends. In a full run on a busy Mac an end took more than five seconds.
const runLimit = time.Minute

func (r *rig) wait() error {
	select {
	case err := <-r.result:
		return err
	case <-time.After(runLimit):
		r.t.Fatal("run did not return")
		return nil
	}
}

func TestRunStopsAtOnceWithoutATeam(t *testing.T) {
	r := newRig(t, "00000100")
	r.d.team = func() (string, error) { return "", errors.New("ad hoc") }
	if err := run(context.Background(), r.d); err == nil {
		t.Fatal("run went on without a team")
	}
	if r.opened != 0 || r.listened != 0 {
		t.Errorf("engine opened %d, listening %d", r.opened, r.listened)
	}
}

func TestRunRefusesABuildThatIsNotANumber(t *testing.T) {
	r := newRig(t, "dev")
	if err := run(context.Background(), r.d); err == nil || r.opened != 0 {
		t.Errorf("run: %v, engine %d", err, r.opened)
	}
}

func TestRunServesTheRequirementOfItsFloorAndEndsOnTheExitOp(t *testing.T) {
	r := newRig(t, "00000100")
	r.start(context.Background())
	c := r.dial(100)
	h := hello(t, c)
	if h["type"] != "hello" || h["build"] != "00000100" || h["floor"] != "00000100" || h["status"] != "ok" || h["bundle"] != "/Applications/Preen.app" {
		t.Errorf("hello %v", h)
	}
	// The floor was written, and a client that meets the requirement of another
	// floor is dropped.
	if got, _ := helper.FloorOf(r.dir); got != 100 {
		t.Errorf("floor %d", got)
	}
	low := r.dial(1)
	if _, _, err := low.Call([]byte(`{"op":"hello"}`)); !errors.Is(err, helper.ErrDropped) {
		t.Errorf("a client of another floor: %v", err)
	}
	b, _, err := c.Call([]byte(`{"op":"exit"}`))
	if err != nil {
		t.Fatal(err)
	}
	if string(b) == "" {
		t.Error("no reply to exit")
	}
	if err := r.wait(); err != nil {
		t.Errorf("run: %v", err)
	}
}

func TestRunEndsWhenIdleTenSecondsAfterTheLastConnection(t *testing.T) {
	r := newRig(t, "00000100")
	r.start(context.Background())
	c := r.dial(100)
	hello(t, c)
	r.clk.add(time.Hour)
	select {
	case <-r.result:
		t.Fatal("run ended with a connection open")
	case <-time.After(30 * time.Millisecond):
	}
	c.Close()
	r.clk.add(helper.IdleTime + time.Second)
	if err := r.wait(); err != nil {
		t.Errorf("run: %v", err)
	}
}

func TestRunEndsWhenItsContextEnds(t *testing.T) {
	r := newRig(t, "00000100")
	ctx, cancel := context.WithCancel(context.Background())
	r.start(ctx)
	r.dial(100).Close()
	cancel()
	if err := r.wait(); err != nil {
		t.Errorf("run: %v", err)
	}
}

func TestAHelperBelowTheFloorAnswersHelloOnly(t *testing.T) {
	r := newRig(t, "00000100")
	if _, err := helper.ApplyFloor(r.dir, 500); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r.start(ctx)
	// The requirement names the floor of the folder, 500: a newer app meets it.
	c := r.dial(500)
	h := hello(t, c)
	if h["status"] != "older-than-before" || h["floor"] != "00000500" {
		t.Errorf("hello %v", h)
	}
	b, _, _ := c.Call([]byte(`{"op":"scan","modules":["cleanup"]}`))
	var m map[string]any
	json.Unmarshal(b, &m)
	if m["code"] != "older-than-before" {
		t.Errorf("scan %v", m)
	}
	if got, _ := helper.FloorOf(r.dir); got != 500 {
		t.Errorf("floor lowered to %d", got)
	}
}

func TestANewerHelperRaisesTheFloor(t *testing.T) {
	r := newRig(t, "00000300")
	if _, err := helper.ApplyFloor(r.dir, 200); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r.start(ctx)
	h := hello(t, r.dial(300))
	if h["status"] != "ok" || h["floor"] != "00000300" {
		t.Errorf("hello %v", h)
	}
	if got, _ := helper.FloorOf(filepath.Clean(r.dir)); got != 300 {
		t.Errorf("floor %d", got)
	}
}

// personFor is root.FromPeer: refused when the program is not root, and
// refused when the user database does not know the user id (a test build has no
// database unless a test sets one).
func TestPersonForIsFromPeer(t *testing.T) {
	if _, err := personFor(502); !errors.Is(err, root.ErrNeedsRoot) {
		t.Errorf("not root: %v", err)
	}
	t.Cleanup(root.SetEffectiveUIDForTest(0))
	if _, err := personFor(502); !errors.Is(err, root.ErrNoPerson) {
		t.Errorf("unknown user: %v", err)
	}
	if _, err := personFor(0); !errors.Is(err, root.ErrNoPerson) {
		t.Errorf("root as the person: %v", err)
	}
}

// A build that is 0 or not 8 digits does not
// start, and nothing is opened.
func TestRunRefusesBuildsThatWouldMakeTheFloorClauseDoNothing(t *testing.T) {
	for _, b := range []string{"0", "", "00000000", "100", "000000100", "v1.2-3-gabc", "dev", "0000000a"} {
		r := newRig(t, b)
		if err := run(context.Background(), r.d); err == nil || r.opened != 0 || r.listened != 0 {
			t.Errorf("build %q: %v, engine %d, listening %d", b, err, r.opened, r.listened)
		}
	}
	r := newRig(t, "00000001")
	ctx, cancel := context.WithCancel(context.Background())
	r.start(ctx)
	hello(t, r.dial(1))
	cancel()
	if err := r.wait(); err != nil {
		t.Errorf("a good build: %v", err)
	}
}

// A requirement string that does not parse stops the program
// with a message, before the listener starts.
func TestRunExitsWhenTheRequirementDoesNotParse(t *testing.T) {
	r := newRig(t, "00000100")
	r.d.checkReq = func(string) error { return errors.New("status -67050") }
	err := run(context.Background(), r.d)
	if err == nil || !strings.Contains(err.Error(), "requirement") || r.listened != 0 {
		t.Errorf("run: %v, listening %d", err, r.listened)
	}
}

// blockEng is an engine whose scan ends when it is cancelled, after a delay (the
// item it is on), or never.
type blockEng struct {
	fakeEng
	started chan struct{}
	endAt   chan struct{}
	release chan struct{}
	delay   time.Duration
	forever bool
}

func (b blockEng) Scan(ctx context.Context, p root.Person, m []string, emit func(scanner.Item)) (helper.ScanOut, error) {
	close(b.started)
	<-ctx.Done()
	if b.forever {
		<-b.release
	}
	time.Sleep(b.delay)
	close(b.endAt)
	return helper.ScanOut{}, ctx.Err()
}

// On a signal the job is cancelled and waited for, and no new
// job is taken meanwhile.
func TestASignalWaitsForTheJobToEnd(t *testing.T) {
	r := newRig(t, "00000100")
	be := blockEng{started: make(chan struct{}), endAt: make(chan struct{}), delay: 150 * time.Millisecond}
	r.d.engine = func() (helper.Engine, string, error) { return be, r.dir, nil }
	ctx, cancel := context.WithCancel(context.Background())
	r.start(ctx)
	c := r.dial(100)
	scan := c.Go([]byte(`{"op":"scan","modules":["cleanup"]}`))
	<-be.started
	cancel()
	select {
	case <-r.result:
		select {
		case <-be.endAt:
		default:
			t.Fatal("the program ended before the job did")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("run did not end")
	}
	scan.Wait()
}

func TestASignalGivesUpOnAJobThatDoesNotEnd(t *testing.T) {
	r := newRig(t, "00000100")
	r.d.shutdown = 80 * time.Millisecond
	be := blockEng{started: make(chan struct{}), endAt: make(chan struct{}), release: make(chan struct{}), forever: true}
	r.d.engine = func() (helper.Engine, string, error) { return be, r.dir, nil }
	ctx, cancel := context.WithCancel(context.Background())
	r.start(ctx)
	c := r.dial(100)
	c.Go([]byte(`{"op":"scan","modules":["cleanup"]}`))
	<-be.started
	cancel()
	if err := r.wait(); err != nil {
		t.Errorf("run: %v", err)
	}
	close(be.release) // let the scan go, so that the client can close
}

// The idle exit does not stop a job that goes on.
func TestTheIdleExitWaitsForAJob(t *testing.T) {
	r := newRig(t, "00000100")
	be := blockEng{started: make(chan struct{}), endAt: make(chan struct{}), delay: time.Millisecond}
	r.d.engine = func() (helper.Engine, string, error) { return be, r.dir, nil }
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r.start(ctx)
	c := r.dial(100)
	c.Go([]byte(`{"op":"scan","modules":["cleanup"]}`))
	<-be.started
	r.clk.add(time.Hour)
	select {
	case <-r.result:
		t.Fatal("the idle exit stopped a job")
	case <-time.After(60 * time.Millisecond):
	}
	cancel()
	r.wait()
}

// fakeNames is the helper's name reader in a test: it records what run does
// with it.
type fakeNames struct {
	mu            sync.Mutex
	starts, stops int
}

func (f *fakeNames) Start() { f.mu.Lock(); f.starts++; f.mu.Unlock() }
func (f *fakeNames) Stop()  { f.mu.Lock(); f.stops++; f.mu.Unlock() }
func (f *fakeNames) Lookup([]netip.Addr) map[netip.Addr]string {
	return map[netip.Addr]string{}
}
func (f *fakeNames) Snapshot() []netmon.NameAddr {
	return []netmon.NameAddr{{Name: "www.example.com", Addr: netip.MustParseAddr("93.184.216.34")}}
}

func (f *fakeNames) counts() (int, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.starts, f.stops
}

func TestRunStartsTheNameReaderOnlyWhenAskedAndStopsItOnExit(t *testing.T) {
	r := newRig(t, "00000100")
	fn := &fakeNames{}
	r.d.names = func() nameReader { return fn }
	r.start(context.Background())
	c := r.dial(100)
	if _, _, err := c.Call([]byte(`{"op":"net_snapshot"}`)); err != nil {
		t.Fatal(err)
	}
	if s, _ := fn.counts(); s != 0 {
		t.Fatal("the reader started without names")
	}
	// A snapshot without names stops the reader, on a goroutine of its own.
	for i := 0; ; i++ {
		if _, st := fn.counts(); st == 1 {
			break
		}
		if i > 500 {
			t.Fatal("a snapshot without names did not stop the reader")
		}
		time.Sleep(10 * time.Millisecond)
	}
	b, _, err := c.Call([]byte(`{"op":"net_snapshot","names":true}`))
	if err != nil || !strings.Contains(string(b), `"type":"net_snapshot"`) {
		t.Fatalf("%s %v", b, err)
	}
	if s, st := fn.counts(); s != 1 || st != 1 {
		t.Fatalf("starts %d, stops %d", s, st)
	}
	if _, _, err := c.Call([]byte(`{"op":"exit"}`)); err != nil {
		t.Fatal(err)
	}
	if err := r.wait(); err != nil {
		t.Fatal(err)
	}
	if _, st := fn.counts(); st != 2 {
		t.Errorf("the reader was stopped %d times, exit included", st)
	}
}

func TestRunStopsTheNameReaderWhenIdle(t *testing.T) {
	r := newRig(t, "00000100")
	fn := &fakeNames{}
	r.d.names = func() nameReader { return fn }
	r.start(context.Background())
	c := r.dial(100)
	if _, _, err := c.Call([]byte(`{"op":"net_snapshot","names":true}`)); err != nil {
		t.Fatal(err)
	}
	c.Close()
	r.clk.add(helper.IdleTime + time.Second)
	if err := r.wait(); err != nil {
		t.Fatal(err)
	}
	if s, st := fn.counts(); s != 1 || st != 1 {
		t.Errorf("starts %d, stops %d", s, st)
	}
}

func TestRealDepsGiveTheBPFReader(t *testing.T) {
	d := realDeps()
	if d.names == nil {
		t.Fatal("no name reader")
	}
	nr := d.names()
	if _, ok := nr.(*netmon.Reader); !ok {
		t.Fatalf("%T", nr)
	}
	// Not started: no device is opened by making it.
	if nr.(*netmon.Reader).Running() {
		t.Error("the reader runs before a request asks for names")
	}
	nr.Stop()
}

// fakeFW is the helper's firewall in a test: it records, in one list with
// the listener's start and end, what run does with it.
type fakeFW struct {
	mu         sync.Mutex
	events     *[]string
	startErr   error
	refreshes  int
	refreshErr error
	closed     bool
	timerAt    int64
}

func (f *fakeFW) TimerAt() int64 { f.mu.Lock(); defer f.mu.Unlock(); return f.timerAt }

func (f *fakeFW) log(s string) { f.mu.Lock(); *f.events = append(*f.events, s); f.mu.Unlock() }

func (f *fakeFW) EnsureDefault() (bool, error) { f.log("fw default"); return false, nil }
func (f *fakeFW) Start(context.Context) error  { f.log("fw start"); return f.startErr }
func (f *fakeFW) Blocked(netip.Addr, uint16, string, string) (firewall.BlockedBy, bool) {
	return firewall.BlockedBy{}, false
}
func (f *fakeFW) Close() {
	f.log("fw close")
	f.mu.Lock()
	f.closed = true
	f.mu.Unlock()
}
func (f *fakeFW) NeedsNames() bool { return false }
func (f *fakeFW) Refresh(context.Context) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		f.refreshes = -1000 // a refresh after Close
	}
	f.refreshes++
	return false, f.refreshErr
}
func (f *fakeFW) refreshCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.refreshes
}
func (f *fakeFW) View() (firewall.View, error) {
	f.log("fw view")
	return firewall.View{}, nil
}
func (f *fakeFW) Add(context.Context, firewall.Rule) (firewall.View, error) {
	return firewall.View{}, nil
}
func (f *fakeFW) Replace(context.Context, firewall.Rule) (firewall.View, error) {
	return firewall.View{}, nil
}
func (f *fakeFW) Remove(context.Context, string) (firewall.View, error) {
	return firewall.View{}, nil
}
func (f *fakeFW) Enable(context.Context, bool) (firewall.View, error) {
	return firewall.View{}, nil
}
func (f *fakeFW) SetStrict(context.Context, bool) (firewall.View, error) {
	return firewall.View{}, nil
}
func (f *fakeFW) Reapply(context.Context) (firewall.View, error) { return f.View() }
func (f *fakeFW) SetList(context.Context, string, bool) (firewall.View, error) {
	return firewall.View{}, nil
}
func (f *fakeFW) AddListPart(context.Context, string, int, bool, string, string, []string) (firewall.View, string, bool, error) {
	return firewall.View{}, "", false, nil
}
func (f *fakeFW) DropStage(string) {}
func (f *fakeFW) RemoveList(context.Context, string) (firewall.View, error) {
	return firewall.View{}, nil
}
func (f *fakeFW) ListNames(string) ([]string, firewall.ListInfo, error) {
	return nil, firewall.ListInfo{}, nil
}
func (f *fakeFW) SetCategory(context.Context, string, bool) (firewall.View, error) {
	return firewall.View{}, nil
}
func (f *fakeFW) SetRule(context.Context, string, bool) (firewall.View, error) {
	return firewall.View{}, nil
}

func (f *fakeFW) got() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), *f.events...)
}

// loggedListener records when the listener starts and when it has stopped.
type loggedListener struct {
	l   helper.Listener
	log func(string)
}

func (l loggedListener) Serve(ctx context.Context) error {
	err := l.l.Serve(ctx)
	l.log("listener stopped")
	return err
}

func fwRig(t *testing.T, build string) (*rig, *fakeFW) {
	r := newRig(t, build)
	f := &fakeFW{events: &[]string{}}
	r.d.firewall = func(nameReader) fwService { return f }
	listen := r.d.listen
	r.d.listen = func(c helper.ListenConfig) (helper.Listener, error) {
		f.log("listen")
		l, err := listen(c)
		if err != nil {
			return nil, err
		}
		return loggedListener{l: l, log: f.log}, nil
	}
	return r, f
}

func (r *rig) exit(c *helper.Client) {
	r.t.Helper()
	if _, _, err := c.Call([]byte(`{"op":"exit"}`)); err != nil {
		r.t.Fatal(err)
	}
	if err := r.wait(); err != nil {
		r.t.Fatal(err)
	}
}

func TestRunStartsFirewallBeforeListening(t *testing.T) {
	r, f := fwRig(t, "00000100")
	r.start(context.Background())
	c := r.dial(100)
	h := hello(t, c)
	if fmt.Sprint(h["capabilities"]) != "[protect firewall monitor]" {
		t.Errorf("hello %v", h)
	}
	b, _, err := c.Call([]byte(`{"op":"fw_list"}`))
	if err != nil || !strings.Contains(string(b), `"type":"fw_state"`) {
		t.Fatalf("%s %v", b, err)
	}
	r.exit(c)
	// The default rule file is made once, before Start.
	if got := f.got(); len(got) < 3 || got[0] != "fw default" || got[1] != "fw start" || got[2] != "listen" {
		t.Errorf("events %v", got)
	}
}

func TestRunGoesOnWhenFirewallStartFails(t *testing.T) {
	r, f := fwRig(t, "00000100")
	f.startErr = errors.New("the rules could not be loaded")
	r.start(context.Background())
	c := r.dial(100)
	b, _, err := c.Call([]byte(`{"op":"fw_list"}`))
	if err != nil || !strings.Contains(string(b), `"type":"fw_state"`) {
		t.Fatalf("%s %v", b, err)
	}
	r.exit(c)
}

func TestRunClosesFirewallAfterTheListener(t *testing.T) {
	r, f := fwRig(t, "00000100")
	ctx, cancel := context.WithCancel(context.Background())
	r.start(ctx)
	r.dial(100).Close()
	cancel()
	if err := r.wait(); err != nil {
		t.Fatal(err)
	}
	got := f.got()
	if len(got) != 7 || got[4] != "listener stopped" || got[5] != "listener stopped" || got[6] != "fw close" {
		t.Errorf("events %v", got)
	}
}

func TestRunOlderFloorDoesNotStartFirewall(t *testing.T) {
	r, f := fwRig(t, "00000100")
	if _, err := helper.ApplyFloor(r.dir, 500); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	r.start(ctx)
	c := r.dial(500)
	b, _, _ := c.Call([]byte(`{"op":"fw_list"}`))
	if !strings.Contains(string(b), "older-than-before") {
		t.Errorf("fw_list %s", b)
	}
	cancel()
	if err := r.wait(); err != nil {
		t.Fatal(err)
	}
	for _, ev := range f.got() {
		if strings.HasPrefix(ev, "fw ") {
			t.Errorf("the firewall was used: %v", f.got())
		}
	}
}

func TestRealDepsGiveTheFirewallService(t *testing.T) {
	d := realDeps()
	if d.firewall == nil {
		t.Fatal("no firewall")
	}
	s, ok := d.firewall(nil).(*firewall.Service)
	if !ok || s.Path != "/Library/Application Support/Preen/firewall.json" || s.PF.Dir != "/Library/Application Support/Preen/firewall" || s.Inputs == nil ||
		s.Learned == nil || s.Learned.Path != "/Library/Application Support/Preen/firewall/learned.json" || s.Keep == nil || s.Live != nil || s.WantNames != nil {
		t.Fatalf("%+v", s)
	}
	if _, ok := s.PF.Runner.(root.Pfctl); !ok {
		t.Errorf("runner %T", s.PF.Runner)
	}
}

func TestRunRefreshesUntilTheListenerStops(t *testing.T) {
	r, f := fwRig(t, "00000100")
	r.d.refresh = 2 * time.Millisecond
	f.refreshErr = errors.New("the same failure each time")
	ctx, cancel := context.WithCancel(context.Background())
	r.start(ctx)
	r.dial(100).Close()
	for i := 0; f.refreshCount() < 3; i++ {
		if i > 500 {
			t.Fatal("the firewall was not refreshed")
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	if err := r.wait(); err != nil {
		t.Fatal(err)
	}
	n := f.refreshCount()
	if n < 3 {
		t.Fatalf("a refresh ran after Close: %d", n)
	}
	time.Sleep(20 * time.Millisecond)
	if f.refreshCount() != n {
		t.Fatal("refreshed after run returned")
	}
	got := f.got()
	if len(got) != 7 || got[4] != "listener stopped" || got[5] != "listener stopped" || got[6] != "fw close" {
		t.Errorf("events %v", got)
	}
}

// pfStandIn answers for pfctl in a test; it never runs a program.
type pfStandIn struct {
	mu    sync.Mutex
	calls int
}

func (p *pfStandIn) Run(_ context.Context, args []string) (string, string, int, error) {
	p.mu.Lock()
	p.calls++
	p.mu.Unlock()
	if len(args) == 1 && args[0] == "-E" {
		return "", "Token : 42\n", 0, nil
	}
	if len(args) == 2 && args[0] == "-s" && args[1] == "rules" {
		return "anchor \"com.apple/*\" all\n", "", 0, nil
	}
	if len(args) == 4 && args[2] == "-s" && args[3] == "rules" {
		return "block drop out quick on ! lo0 inet from any to <preen_block_out>\n", "", 0, nil
	}
	if len(args) == 2 && args[0] == "-s" {
		return "Status: Enabled for 0 days\n", "", 0, nil
	}
	return "", "", 0, nil
}

func TestRunStartsReaderWhenFirewallNeedsNames(t *testing.T) {
	r := newRig(t, "00000100")
	fn := &fakeNames{}
	r.d.names = func() nameReader { return fn }
	dir := t.TempDir()
	file, fwDir := filepath.Join(dir, "firewall.json"), filepath.Join(dir, "firewall")
	rule := firewall.Rule{ID: firewall.NewID(), Action: firewall.Block, Kind: firewall.KindDomain, Value: "example.com", Direction: firewall.Out}
	if err := firewall.Save(file, firewall.State{Version: 1, Enabled: true, Rules: []firewall.Rule{rule}}); err != nil {
		t.Fatal(err)
	}
	pf := &pfStandIn{}
	r.d.firewall = func(nr nameReader) fwService {
		s := newFirewall(nr, pf, file, fwDir, filepath.Join(fwDir, "learned.json"), "00000100")
		s.Keep = nil // the Mac's own DNS servers are not part of this test
		return s
	}
	r.start(context.Background())
	c := r.dial(100)
	if s, _ := fn.counts(); s != 1 {
		t.Fatalf("the reader was started %d times", s)
	}
	// The reader's names reached the rule set.
	b, err := os.ReadFile(filepath.Join(fwDir, firewall.TableOut+".table"))
	if err != nil || !strings.Contains(string(b), "93.184.216.34") {
		t.Fatalf("table %q %v", b, err)
	}
	// "Show host names" off does not stop the reader the firewall needs.
	m, _, err := c.Call([]byte(`{"op":"net_snapshot"}`))
	if err != nil || strings.Contains(string(m), `"host"`) {
		t.Fatalf("%s %v", m, err)
	}
	time.Sleep(100 * time.Millisecond)
	if _, st := fn.counts(); st != 0 {
		t.Fatal("the reader was stopped while the firewall needs names")
	}
	r.exit(c)
	if _, st := fn.counts(); st != 1 {
		t.Errorf("stops %d", st)
	}
}

func TestRealDepsGiveTheHistory(t *testing.T) {
	// Not called: it would open the real folder.
	if d := realDeps(); d.history == nil || nethistDir != "/Library/Application Support/Preen/nethist" {
		t.Fatalf("history %v at %q", d.history != nil, nethistDir)
	}
}

func TestRunRecordsUntilTheListenerStops(t *testing.T) {
	r := newRig(t, "00000100")
	dir := filepath.Join(t.TempDir(), "nethist")
	ticks := make(chan struct{}, 1000)
	var hist *helper.History
	r.d.historyEvery = 2 * time.Millisecond
	r.d.history = func(nr helper.NameSource) (*helper.History, error) {
		h, err := helper.OpenHistory(dir, helper.HistorySource{Flows: func(context.Context) ([]netview.FlowRow, error) {
			ticks <- struct{}{}
			return []netview.FlowRow{{Row: netview.Row{App: "Mail", BundleID: "com.apple.mail", PID: 10, Proto: "TCP", Direction: "outgoing"},
				Local: netip.MustParseAddrPort("192.168.1.5:50000"), Remote: netip.MustParseAddrPort("8.8.8.8:443")}}, nil
		}})
		hist = h
		return h, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	r.start(ctx)
	c := r.dial(100)
	<-ticks
	// The tick is sent before the rows are recorded, so ask until the key shows.
	var b []byte
	var err error
	deadline := time.Now().Add(5 * time.Second)
	for {
		b, _, err = c.Call([]byte(`{"op":"net_live","after":0}`))
		if err != nil || strings.Contains(string(b), `"key":"com.apple.mail"`) || time.Now().After(deadline) {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if err != nil || !strings.Contains(string(b), `"recording":true`) || !strings.Contains(string(b), `"key":"com.apple.mail"`) {
		t.Fatalf("%s %v", b, err)
	}
	c.Close()
	cancel()
	if err := r.wait(); err != nil {
		t.Fatal(err)
	}
	// Closed after the listener: the open request was stored as ended.
	if err := hist.Close(); err != nil {
		t.Errorf("close again: %v", err)
	}
	days, _ := filepath.Glob(filepath.Join(dir, "*.jsonl"))
	if len(days) != 1 {
		t.Errorf("day files %v", days)
	}
}

func TestRunWithoutTheHistoryStoreGoesOn(t *testing.T) {
	r := newRig(t, "00000100")
	r.d.history = func(helper.NameSource) (*helper.History, error) { return nil, errors.New("no folder") }
	r.start(context.Background())
	c := r.dial(100)
	b, _, err := c.Call([]byte(`{"op":"net_live","after":0}`))
	if err != nil || !strings.Contains(string(b), `"recording":false`) {
		t.Fatalf("%s %v", b, err)
	}
	r.exit(c)
}

func TestHelperStaysWhileATimedAllowIsPending(t *testing.T) {
	r, f := fwRig(t, "00000100")
	f.timerAt = 1
	r.start(context.Background())
	c := r.dial(100)
	hello(t, c)
	c.Close()
	r.clk.add(helper.IdleTime + time.Second)
	select {
	case <-r.result:
		t.Fatal("run ended while a timed allow waits for its end")
	case <-time.After(60 * time.Millisecond):
	}
	f.mu.Lock()
	f.timerAt = 0
	f.mu.Unlock()
	if err := r.wait(); err != nil {
		t.Errorf("run: %v", err)
	}
}

// blockedOnly is a firewall that blocks 192.0.2.1 and nothing else.
type blockedOnly struct{ *fakeFW }

func (blockedOnly) Blocked(a netip.Addr, _ uint16, _, _ string) (firewall.BlockedBy, bool) {
	return firewall.BlockedBy{}, a == netip.MustParseAddr("192.0.2.1")
}

// A learned address that the firewall blocks makes the history look at the
// connections again; one that is not blocked does not; before the history and
// the firewall exist the hook does nothing.
func TestKickOnBlocked(t *testing.T) {
	var hp atomic.Pointer[helper.History]
	var fp atomic.Pointer[fwService]
	hook := kickOnBlocked(&hp, &fp)
	hook(netip.MustParseAddr("192.0.2.1")) // nil pointers: no panic

	var calls atomic.Int32
	h, err := helper.OpenHistory(filepath.Join(t.TempDir(), "nethist"), helper.HistorySource{
		Flows: func(context.Context) ([]netview.FlowRow, error) { calls.Add(1); return nil, nil }})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	var fw fwService = blockedOnly{&fakeFW{events: new([]string)}}
	hp.Store(h)
	fp.Store(&fw)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { h.Run(ctx, time.Hour); close(done) }()
	defer func() { cancel(); <-done }()
	waitCalls := func(n int32, within time.Duration) bool {
		end := time.Now().Add(within)
		for time.Now().Before(end) {
			if calls.Load() >= n {
				return true
			}
			time.Sleep(5 * time.Millisecond)
		}
		return calls.Load() >= n
	}
	if !waitCalls(1, 5*time.Second) {
		t.Fatal("the first tick did not run")
	}
	hook(netip.MustParseAddr("192.0.2.2"))
	if waitCalls(2, 600*time.Millisecond) {
		t.Fatalf("an address that is not blocked made a look: %d", calls.Load())
	}
	hook(netip.MustParseAddr("192.0.2.1"))
	if !waitCalls(2, 5*time.Second) {
		t.Fatal("a blocked address did not make a look")
	}
}
