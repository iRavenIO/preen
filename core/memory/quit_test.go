//go:build preentest

package memory

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/records"
	"github.com/iRavenIO/preen/core/speedtest"
)

var _ Logger = (*records.Store)(nil)

const mac = "/Contents/MacOS/"

// world is a fake machine: a table of running processes, a record of every
// request to quit, and nothing real. No test here can reach a real process.
type world struct {
	t  *testing.T
	mu sync.Mutex

	live map[int]Process
	asks []ask
	// targets is what each request carried.
	targets []QuitTarget
	// quitsOnAsk makes every process of the app of the asked pid end when
	// the request arrives, as an app that quits at once.
	quitsOnAsk bool
	// askFn, when set, answers a request instead of the default (sent, nil).
	askFn func(w *world, pid int, force bool) (bool, error)
	// inspectErr makes a lookup of that pid fail.
	inspectErr map[int]error
	// errAfterAsk makes every lookup of the main pid fail once a request
	// has been made.
	errAfterAsk bool
	kernelCalls int
	inspects    int
}

type ask struct {
	pid   int
	force bool
}

func (w *world) askList() []ask {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]ask(nil), w.asks...)
}

func (w *world) remove(pids ...int) {
	w.mu.Lock()
	for _, p := range pids {
		delete(w.live, p)
	}
	w.mu.Unlock()
}

// revive puts processes of the fixture back, as they were.
func (w *world) revive(pids ...int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, pr := range fixtureProcs() {
		for _, pid := range pids {
			if pr.PID == pid {
				w.live[pid] = pr
			}
		}
	}
}

func (w *world) set(pid int, f func(*Process)) {
	w.mu.Lock()
	p := w.live[pid]
	f(&p)
	w.live[pid] = p
	w.mu.Unlock()
}

func fixtureProcs() []Process {
	return []Process{
		p(100, "/Applications/Notes.app"+mac+"Notes", 300),
		p(101, "/Applications/Notes.app/Contents/Frameworks/H.app"+mac+"H", 100),
		p(102, "/Applications/Notes.app/Contents/Frameworks/H2.app"+mac+"H2", 100),
		p(110, "/Applications/Agent.app"+mac+"Agent", 10),
		p(120, "/System/Library/CoreServices/Finder.app"+mac+"Finder", 50),
		p(130, "/Applications/Mystery.app"+mac+"Mystery", 10),
		p(140, "/usr/bin/lone", 10),
		p(150, "/Applications/Other.app"+mac+"Other", 200),
		p(160, "/Applications/Terminal.app"+mac+"Terminal", 20),
		p(180, "/usr/local/bin/preen-engine", 20),
	}
}

// newWorld installs every seam, short waits and a clean quit state, and
// returns the world with the snapshot of its processes taken through Take.
func newWorld(t *testing.T) (*world, *Snapshot) {
	t.Helper()
	w := &world{t: t, live: map[int]Process{}, inspectErr: map[int]error{}}
	procs := fixtureProcs()
	for _, pr := range procs {
		w.live[pr.PID] = pr
	}
	t.Cleanup(SetKernelForTest(func() (Raw, error) {
		w.mu.Lock()
		defer w.mu.Unlock()
		r := recorded()
		r.Free += uint64(w.kernelCalls) * 1000
		w.kernelCalls++
		return r, nil
	}))
	t.Cleanup(SetProcessesForTest(func() ([]Process, int, error) { return procs, 0, nil }))
	t.Cleanup(SetBundleIDForTest(func(path string) string {
		return map[string]string{
			"/Applications/Notes.app":                 "org.example.notes",
			"/Applications/Agent.app":                 "org.example.agent",
			"/System/Library/CoreServices/Finder.app": "com.apple.finder",
			"/Applications/Mystery.app":               "org.example.mystery",
			"/Applications/Other.app":                 "org.example.other",
			"/Applications/Terminal.app":              "org.example.terminal",
		}[path]
	}))
	t.Cleanup(SetAppKindForTest(func(pid int) (bool, bool) {
		switch pid {
		case 100, 120, 150, 160:
			return true, true
		case 110:
			return false, true
		}
		return false, false
	}))
	t.Cleanup(SetSelfForTest(180, 160, "/usr/local/bin/preen-engine"))
	t.Cleanup(SetInspectForTest(func(pid int) (Process, bool, error) {
		w.mu.Lock()
		defer w.mu.Unlock()
		w.inspects++
		if err := w.inspectErr[pid]; err != nil {
			return Process{}, false, err
		}
		if w.errAfterAsk && len(w.asks) > 0 && pid == 100 {
			return Process{}, false, errors.New("lookup failed")
		}
		pr, ok := w.live[pid]
		return pr, ok, nil
	}))
	t.Cleanup(SetRequestQuitForTest(func(tg QuitTarget, force bool) (bool, error) {
		pid := tg.PID
		w.mu.Lock()
		w.asks = append(w.asks, ask{pid, force})
		w.targets = append(w.targets, tg)
		fn, quits := w.askFn, w.quitsOnAsk
		w.mu.Unlock()
		if fn != nil {
			return fn(w, pid, force)
		}
		if quits {
			w.remove(100, 101, 102)
		}
		return true, nil
	}))

	pw, pe, pp := quitWait, forceWait, pollEvery
	quitWait, forceWait, pollEvery = 60*time.Millisecond, 30*time.Millisecond, 2*time.Millisecond
	resetQuitState()
	resetKept()
	t.Cleanup(func() {
		quitWait, forceWait, pollEvery = pw, pe, pp
		resetQuitState()
		resetKept()
	})

	snap, err := Take(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	// The three reads of the kernel figures are counted from here.
	w.mu.Lock()
	w.kernelCalls = 0
	w.mu.Unlock()
	return w, snap
}

func resetKept() {
	keepMu.Lock()
	kept = nil
	keepMu.Unlock()
}

func resetQuitState() {
	quitMu.Lock()
	stayed = map[forceKey]time.Time{}
	inflight = map[string]bool{}
	quitMu.Unlock()
}

const notes = "/Applications/Notes.app"

// forge returns a copy of snap in which the row key is changed by f.
func forge(snap *Snapshot, key string, f func(*Row)) *Snapshot {
	c := *snap
	c.Rows = make([]Row, len(snap.Rows))
	for i, r := range snap.Rows {
		r.PIDs = append([]ProcRef(nil), r.PIDs...)
		c.Rows[i] = r
	}
	for i := range c.Rows {
		if c.Rows[i].Key == key {
			f(&c.Rows[i])
			return &c
		}
	}
	panic("no row " + key)
}

func mustQuit(t *testing.T, snap *Snapshot, key string, force bool) Result {
	t.Helper()
	res, err := quit(context.Background(), nil, snap, key, force)
	if err != nil {
		t.Fatalf("Quit: %v", err)
	}
	return res
}

func wantRefused(t *testing.T, w *world, res Result, reason string) {
	t.Helper()
	if res.State != StateRefused || res.Reason != reason {
		t.Errorf("result = %+v; want refused %q", res, reason)
	}
	if got := w.askList(); len(got) != 0 {
		t.Errorf("a refusal sent requests: %v", got)
	}
	if res.Before != nil || res.After != nil {
		t.Errorf("a refusal carries figures: %+v", res)
	}
}

func TestFixtureRows(t *testing.T) {
	_, snap := newWorld(t)
	n := rowByKey(t, snap.Rows, notes)
	if !n.Quittable || n.Main.PID != 100 || len(n.PIDs) != 3 || n.Main.Exe != "/Applications/Notes.app"+mac+"Notes" || n.Main.UID != 501 {
		t.Fatalf("notes row = %+v", n)
	}
	if rowByKey(t, snap.Rows, "pid:140").Main.PID != 0 {
		t.Error("a lone process has a main process")
	}
}

// A graceful quit that ends: one request on the main pid, the helpers are not
// asked, figures before and after are the two kernel reads.
func TestGracefulQuitEnds(t *testing.T) {
	w, snap := newWorld(t)
	w.quitsOnAsk = true
	res := mustQuit(t, snap, notes, false)
	if res.State != StateQuit || res.Reason != "" || res.Name != "Notes" || res.BundleID != "org.example.notes" ||
		res.PID != 100 || res.Force {
		t.Errorf("result = %+v", res)
	}
	if got := w.askList(); len(got) != 1 || got[0] != (ask{100, false}) {
		t.Errorf("requests = %v", got)
	}
	if res.Before == nil || res.After == nil || res.After.Free <= res.Before.Free {
		t.Errorf("figures = %v / %v", res.Before, res.After)
	}
	// Quit leaves the snapshot alone.
	if !rowByKey(t, snap.Rows, notes).Quittable {
		t.Error("the snapshot was changed")
	}
}

// A pid taken by another process after the request means the original ended.
func TestQuitCountsAReusedPidAsEnded(t *testing.T) {
	w, snap := newWorld(t)
	w.askFn = func(w *world, pid int, force bool) (bool, error) {
		w.set(100, func(p *Process) { p.Start = p.Start.Add(time.Hour) })
		return true, nil
	}
	if res := mustQuit(t, snap, notes, false); res.State != StateQuit {
		t.Errorf("result = %+v", res)
	}
}

// One that stays: still-running with its wait; then force is allowed, goes
// through, and is used up.
func TestStaysThenForceWorks(t *testing.T) {
	w, snap := newWorld(t)
	start := time.Now()
	res := mustQuit(t, snap, notes, false)
	if res.State != StateStillRunning || res.Before == nil || res.After == nil {
		t.Fatalf("result = %+v", res)
	}
	if time.Since(start) < quitWait {
		t.Errorf("the wait was cut short: %v", time.Since(start))
	}
	w.quitsOnAsk = true
	res = mustQuit(t, snap, notes, true)
	if res.State != StateQuit || !res.Force {
		t.Errorf("force result = %+v", res)
	}
	want := []ask{{100, false}, {100, true}}
	if got := w.askList(); len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Errorf("requests = %v; want %v", got, want)
	}
}

func TestForceIsUsedUp(t *testing.T) {
	w, snap := newWorld(t)
	mustQuit(t, snap, notes, false) // stays
	res := mustQuit(t, snap, notes, true)
	if res.State != StateStillRunning {
		t.Fatalf("force result = %+v", res)
	}
	n := len(w.askList())
	res = mustQuit(t, snap, notes, true)
	if res.State != StateRefused || res.Reason != ReasonForceNotAllowed || len(w.askList()) != n {
		t.Errorf("second force = %+v, requests %d", res, len(w.askList()))
	}
}

func TestForceTimesAreSeparate(t *testing.T) {
	_, snap := newWorld(t)
	start := time.Now()
	mustQuit(t, snap, notes, false)
	graceful := time.Since(start)
	start = time.Now()
	mustQuit(t, snap, notes, true)
	forced := time.Since(start)
	if graceful < quitWait || forced < forceWait {
		t.Errorf("graceful waited %v (want >= %v), force waited %v (want >= %v)",
			graceful, quitWait, forced, forceWait)
	}
	if forced >= graceful {
		speedtest.Slow(t, "force waited %v, as long as the graceful quit with %v", forced, graceful)
	}
}

func TestForceWithoutAStayIsRefused(t *testing.T) {
	w, snap := newWorld(t)
	wantRefused(t, w, mustQuit(t, snap, notes, true), ReasonForceNotAllowed)
}

func TestForceNeedsTheSameRowAndTheSameProcess(t *testing.T) {
	w, snap := newWorld(t)
	mustQuit(t, snap, notes, false) // Notes stays
	// Another row is not allowed by it.
	res := mustQuit(t, snap, "/Applications/Other.app", true)
	if res.State != StateRefused || res.Reason != ReasonForceNotAllowed {
		t.Errorf("other row = %+v", res)
	}
	// The same row with a main process that started later is another process.
	newer := forge(snap, notes, func(r *Row) {
		r.Main.Start = r.Main.Start.Add(time.Second)
		r.PIDs[0].Start = r.Main.Start
	})
	w.set(100, func(p *Process) { p.Start = p.Start.Add(time.Second) })
	res = mustQuit(t, newer, notes, true)
	if res.State != StateRefused || res.Reason != ReasonForceNotAllowed {
		t.Errorf("restarted app = %+v", res)
	}
	if got := w.askList(); len(got) != 1 {
		t.Errorf("requests = %v", got)
	}
}

// A graceful quit that ended, or that never reached the app, allows no force.
func TestOnlyAStayAllowsForce(t *testing.T) {
	t.Run("quit", func(t *testing.T) {
		w, snap := newWorld(t)
		w.quitsOnAsk = true
		mustQuit(t, snap, notes, false)
		w.revive(100, 101, 102) // the app comes back with the same identity
		wantRefused2(t, mustQuit(t, snap, notes, true), ReasonForceNotAllowed)
	})
	t.Run("not sent", func(t *testing.T) {
		w, snap := newWorld(t)
		w.askFn = func(*world, int, bool) (bool, error) { return false, nil }
		if res := mustQuit(t, snap, notes, false); res.State != StateFailed {
			t.Fatalf("result = %+v", res)
		}
		wantRefused2(t, mustQuit(t, snap, notes, true), ReasonForceNotAllowed)
	})
	t.Run("error", func(t *testing.T) {
		w, snap := newWorld(t)
		w.askFn = func(*world, int, bool) (bool, error) { return false, errors.New("no") }
		mustQuit(t, snap, notes, false)
		wantRefused2(t, mustQuit(t, snap, notes, true), ReasonForceNotAllowed)
	})
	t.Run("refused", func(t *testing.T) {
		_, snap := newWorld(t)
		mustQuit(t, snap, "/Applications/Agent.app", false)
		wantRefused2(t, mustQuit(t, snap, "/Applications/Agent.app", true), ReasonNotQuittable)
	})
}

func wantRefused2(t *testing.T, res Result, reason string) {
	t.Helper()
	if res.State != StateRefused || res.Reason != reason {
		t.Errorf("result = %+v; want refused %q", res, reason)
	}
}

func TestStayTableIsBounded(t *testing.T) {
	resetQuitState()
	t.Cleanup(resetQuitState)
	for i := 0; i < maxStayed+50; i++ {
		markStayed(forceKey{row: "r", pid: i, start: 1})
	}
	quitMu.Lock()
	n := len(stayed)
	quitMu.Unlock()
	if n > maxStayed {
		t.Errorf("table holds %d entries", n)
	}
	if !hasStayed(forceKey{row: "r", pid: maxStayed + 49, start: 1}) {
		t.Error("the newest entry was dropped")
	}
}

func TestStaleSnapshot(t *testing.T) {
	w, snap := newWorld(t)
	for name, taken := range map[string]time.Time{
		"old":    time.Now().Add(-61 * time.Second),
		"zero":   {},
		"future": time.Now().Add(10 * time.Minute),
	} {
		c := *snap
		c.Taken = taken
		t.Run(name, func(t *testing.T) { wantRefused(t, w, mustQuit(t, &c, notes, false), ReasonStale) })
	}
	// A snapshot that is nearly a minute old is still good.
	w.quitsOnAsk = true
	c := *snap
	c.Taken = time.Now().Add(-50 * time.Second)
	if res := mustQuit(t, &c, notes, false); res.State != StateQuit {
		t.Errorf("fresh enough snapshot = %+v", res)
	}
}

func TestUnknownKeyAndNoSnapshot(t *testing.T) {
	w, snap := newWorld(t)
	for _, key := range []string{"", "nope", "100", "pid:100", "/Applications/Notes.app/"} {
		if res, err := quit(context.Background(), nil, snap, key, false); err == nil {
			t.Errorf("key %q: result %+v", key, res)
		}
	}
	if _, err := quit(context.Background(), nil, nil, notes, false); err == nil {
		t.Error("nil snapshot accepted")
	}
	if got := w.askList(); len(got) != 0 {
		t.Errorf("requests = %v", got)
	}
}

func TestNotQuittableForEachWhyNot(t *testing.T) {
	w, snap := newWorld(t)
	for key, why := range map[string]string{
		"/Applications/Agent.app":                 WhyBackground,
		"/System/Library/CoreServices/Finder.app": WhySystem,
		"/Applications/Mystery.app":               WhyUnknown,
		"pid:140":                                 WhyNotApp,
		"/Applications/Terminal.app":              WhyPreen,
		"pid:180":                                 WhyPreen,
	} {
		if r := rowByKey(t, snap.Rows, key); r.Quittable || r.WhyNot != why {
			t.Fatalf("fixture row %s = %+v", key, r)
		}
		res := mustQuit(t, snap, key, false)
		wantRefused(t, w, res, ReasonNotQuittable)
		if res.Detail != why {
			t.Errorf("%s: detail %q; want %q", key, res.Detail, why)
		}
	}
}

func TestChangedProcess(t *testing.T) {
	for name, mod := range map[string]func(*Process){
		"start":      func(p *Process) { p.Start = p.Start.Add(time.Second) },
		"executable": func(p *Process) { p.Exe = "/Applications/Evil.app" + mac + "Notes" },
		"user":       func(p *Process) { p.UID = 0 },
	} {
		for _, pid := range []int{100, 101} { // the main process and a helper
			t.Run(name+"/"+map[int]string{100: "main", 101: "helper"}[pid], func(t *testing.T) {
				w, snap := newWorld(t)
				w.set(pid, mod)
				res := mustQuit(t, snap, notes, false)
				wantRefused(t, w, res, ReasonChanged)
				if !strings.Contains(res.Detail, "process "+map[int]string{100: "100", 101: "101"}[pid]) {
					t.Errorf("detail = %q", res.Detail)
				}
			})
		}
	}
}

func TestProcessThatCannotBeChecked(t *testing.T) {
	w, snap := newWorld(t)
	w.inspectErr[101] = errors.New("denied")
	wantRefused(t, w, mustQuit(t, snap, notes, false), ReasonChanged)
}

func TestHelperGoneIsFine(t *testing.T) {
	w, snap := newWorld(t)
	w.quitsOnAsk = true
	w.remove(101, 102)
	res := mustQuit(t, snap, notes, false)
	if res.State != StateQuit {
		t.Errorf("result = %+v", res)
	}
	if got := w.askList(); len(got) != 1 || got[0].pid != 100 {
		t.Errorf("requests = %v", got)
	}
}

func TestMainGoneBeforeTheRequest(t *testing.T) {
	w, snap := newWorld(t)
	w.remove(100, 101, 102)
	res := mustQuit(t, snap, notes, false)
	if res.State != StateGone || res.Reason != ReasonAlreadyGone || res.PID != 100 || res.Name != "Notes" {
		t.Errorf("result = %+v", res)
	}
	if got := w.askList(); len(got) != 0 {
		t.Errorf("requests = %v", got)
	}
	// With the helpers still there it is the same.
	w, snap = newWorld(t)
	w.remove(100)
	if res := mustQuit(t, snap, notes, false); res.State != StateGone || len(w.askList()) != 0 {
		t.Errorf("result = %+v", res)
	}
}

func TestRequestNotSent(t *testing.T) {
	w, snap := newWorld(t)
	w.askFn = func(*world, int, bool) (bool, error) { return false, nil }
	res := mustQuit(t, snap, notes, false)
	if res.State != StateFailed || res.Reason != ReasonNotSent || res.After != nil {
		t.Errorf("result = %+v", res)
	}
	if got := w.askList(); len(got) != 1 {
		t.Errorf("requests = %v", got)
	}
	// Not sent because the app ended a moment ago: gone, not failed.
	w, snap = newWorld(t)
	w.askFn = func(w *world, pid int, force bool) (bool, error) { w.remove(100, 101, 102); return false, nil }
	if res := mustQuit(t, snap, notes, false); res.State != StateGone {
		t.Errorf("result = %+v", res)
	}
}

func TestRequestError(t *testing.T) {
	w, snap := newWorld(t)
	w.askFn = func(*world, int, bool) (bool, error) { return false, errors.New("the system said no") }
	res := mustQuit(t, snap, notes, false)
	if res.State != StateFailed || res.Reason != ReasonRequestError || res.Detail != "the system said no" {
		t.Errorf("result = %+v", res)
	}
	if got := w.askList(); len(got) != 1 {
		t.Errorf("requests = %v", got)
	}
}

func TestProcessCannotBeCheckedAfterTheRequest(t *testing.T) {
	w, snap := newWorld(t)
	w.errAfterAsk = true
	res := mustQuit(t, snap, notes, false)
	if res.State != StateFailed || res.Reason != ReasonUnverified {
		t.Errorf("result = %+v", res)
	}
	// Not a stay: force stays closed.
	w.errAfterAsk = false
	wantRefused2(t, mustQuit(t, snap, notes, true), ReasonForceNotAllowed)
}

func TestContextCancelledDuringTheWait(t *testing.T) {
	w, snap := newWorld(t)
	quitWait = 5 * time.Minute
	ctx, cancel := context.WithCancel(context.Background())
	w.askFn = func(*world, int, bool) (bool, error) { cancel(); return true, nil }
	start := time.Now()
	res, err := quit(ctx, nil, snap, notes, false)
	if err != nil {
		t.Fatal(err)
	}
	if time.Since(start) > time.Minute {
		t.Errorf("the wait did not stop: %v", time.Since(start))
	}
	if res.State != StateFailed || res.Reason != ReasonCancelled || res.After == nil {
		t.Errorf("result = %+v", res)
	}
	// The app that ended in the meantime is reported as quit.
	w, snap = newWorld(t)
	quitWait = 5 * time.Second
	ctx, cancel = context.WithCancel(context.Background())
	w.askFn = func(w *world, pid int, force bool) (bool, error) { cancel(); w.remove(100, 101, 102); return true, nil }
	if res, _ := quit(ctx, nil, snap, notes, false); res.State != StateQuit {
		t.Errorf("result = %+v", res)
	}
	// A stopped wait is not a stay: force stays closed.
	w, snap = newWorld(t)
	quitWait = 5 * time.Second
	ctx, cancel = context.WithCancel(context.Background())
	w.askFn = func(*world, int, bool) (bool, error) { cancel(); return true, nil }
	quit(ctx, nil, snap, notes, false)
	wantRefused2(t, mustQuit(t, snap, notes, true), ReasonForceNotAllowed)
}

func TestContextCancelledBeforeTheRequest(t *testing.T) {
	w, snap := newWorld(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if res, err := quit(ctx, nil, snap, notes, false); err == nil || !errors.Is(err, context.Canceled) {
		t.Errorf("result %+v err %v", res, err)
	}
	// Cancelled at the last moment before the request, from the kernel read.
	ctx, cancel = context.WithCancel(context.Background())
	t.Cleanup(SetKernelForTest(func() (Raw, error) { cancel(); return recorded(), nil }))
	if _, err := quit(ctx, nil, snap, notes, false); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v", err)
	}
	if got := w.askList(); len(got) != 0 {
		t.Errorf("requests = %v", got)
	}
}

// Whatever the snapshot says, the rules are applied again to what runs now.
func TestRulesAreCheckedAgainAtQuitTime(t *testing.T) {
	const finder = "/System/Library/CoreServices/Finder.app"
	cases := []struct {
		name  string
		key   string
		forge func(*Row)
		setup func(*testing.T, *world)
		self  *self
		want  string // the detail
		why   string // the reason
	}{
		{name: "never list, snapshot flag forged", key: finder,
			forge: func(r *Row) { r.Quittable, r.WhyNot = true, "" }, want: WhySystem, why: ReasonNotQuittable},
		{name: "never list, id forged away", key: finder,
			forge: func(r *Row) { r.Quittable, r.WhyNot, r.BundleID = true, "", "org.example.finder" },
			want:  WhySystem, why: ReasonNotQuittable},
		{name: "never list, snapshot says so and the bundle reads otherwise", key: notes,
			forge: func(r *Row) { r.BundleID = "com.apple.dock" }, want: WhySystem, why: ReasonNotQuittable},
		{name: "bundle id changed", key: notes,
			forge: func(r *Row) { r.BundleID = "org.example.other" }, why: ReasonChanged},
		{name: "bundle id lost", key: notes,
			forge: func(r *Row) { r.BundleID = "" }, why: ReasonChanged},
		{name: "Preen's parent", key: "/Applications/Terminal.app",
			forge: func(r *Row) { r.Quittable, r.WhyNot = true, "" }, want: WhyPreen, why: ReasonNotQuittable},
		{name: "Preen itself", key: "pid:180",
			forge: func(r *Row) {
				r.Quittable, r.WhyNot = true, ""
				r.Main = r.PIDs[0]
			}, want: WhyPreen, why: ReasonNotQuittable},
		{name: "Preen's executable in the bundle", key: notes,
			self: &self{PID: 900, PPID: 800, Exe: "/Applications/Notes.app/Contents/Resources/engine"},
			want: WhyPreen, why: ReasonNotQuittable},
		{name: "Preen's pid inside the row", key: notes,
			self: &self{PID: 102, PPID: 800, Exe: "/usr/local/bin/preen-engine"},
			want: WhyPreen, why: ReasonNotQuittable},
		{name: "no bundle", key: "pid:140",
			forge: func(r *Row) {
				r.Quittable, r.WhyNot = true, ""
				r.Main = r.PIDs[0]
			}, want: WhyNotApp, why: ReasonNotQuittable},
		{name: "now a background app", key: notes,
			setup: func(t *testing.T, _ *world) {
				t.Cleanup(SetAppKindForTest(func(int) (bool, bool) { return false, true }))
			}, want: WhyBackground, why: ReasonNotQuittable},
		{name: "now unknown to the system", key: notes,
			setup: func(t *testing.T, _ *world) {
				t.Cleanup(SetAppKindForTest(func(int) (bool, bool) { return false, false }))
			}, want: WhyUnknown, why: ReasonNotQuittable},
		{name: "own identity unknown", key: notes,
			setup: func(*testing.T, *world) { selfStubOff() }, want: WhyUnknown, why: ReasonNotQuittable},
		{name: "main not listed", key: notes,
			forge: func(r *Row) { r.Main = ProcRef{PID: 101, Start: time.Unix(1, 0)} },
			want:  WhyUnknown, why: ReasonNotQuittable},
		{name: "no main", key: notes,
			forge: func(r *Row) { r.Main = ProcRef{} }, want: WhyUnknown, why: ReasonNotQuittable},
		{name: "pid 1", key: notes,
			forge: func(r *Row) { r.Main = ProcRef{PID: 1, Start: time.Unix(1, 0)}; r.PIDs = append(r.PIDs, r.Main) },
			want:  WhyUnknown, why: ReasonNotQuittable},
		{name: "bundle id cannot be read now", key: notes,
			setup: func(t *testing.T, _ *world) {
				t.Cleanup(SetBundleIDForTest(func(string) string { return "" }))
			}, want: WhyUnknown, why: ReasonNotQuittable},
		{name: "never list bundle with no readable id", key: finder,
			forge: func(r *Row) { r.Quittable, r.WhyNot, r.BundleID = true, "", "" },
			setup: func(t *testing.T, _ *world) {
				t.Cleanup(SetBundleIDForTest(func(string) string { return "" }))
			}, want: WhyUnknown, why: ReasonNotQuittable},
		{name: "Preen's own bundle id", key: notes,
			forge: func(r *Row) { r.BundleID = "dev.koushamad.preen" }, want: WhySystem, why: ReasonNotQuittable},
		{name: "processes of another user", key: notes,
			setup: func(_ *testing.T, w *world) {
				for _, pid := range []int{100, 101, 102} {
					w.set(pid, func(p *Process) { p.UID = 0 })
				}
			},
			forge: func(r *Row) {
				for i := range r.PIDs {
					r.PIDs[i].UID = 0
				}
				r.Main = r.PIDs[0]
			}, want: WhyOtherUser, why: ReasonNotQuittable},
		{name: "main is a helper", key: notes,
			forge: func(r *Row) { r.Main = r.PIDs[1] }, want: WhyUnknown, why: ReasonNotQuittable},
		{name: "main program outside Contents/MacOS", key: notes,
			setup: func(_ *testing.T, w *world) {
				w.set(100, func(p *Process) { p.Exe = "/Applications/Notes.app/Contents/Resources/tool" })
			},
			forge: func(r *Row) {
				r.PIDs[0].Exe = "/Applications/Notes.app/Contents/Resources/tool"
				r.Main = r.PIDs[0]
			}, want: WhyUnknown, why: ReasonNotQuittable},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w, snap := newWorld(t)
			if c.setup != nil {
				c.setup(t, w)
			}
			if c.self != nil {
				t.Cleanup(SetSelfForTest(c.self.PID, c.self.PPID, c.self.Exe))
			}
			use := snap
			if c.forge != nil {
				use = forge(snap, c.key, c.forge)
			}
			res := mustQuit(t, use, c.key, false)
			wantRefused(t, w, res, c.why)
			if c.want != "" && res.Detail != c.want {
				t.Errorf("detail = %q; want %q", res.Detail, c.want)
			}
		})
	}
}

// selfStubOff removes the engine's own identity, as a test build does with
// no stub: the quit must then fail closed.
func selfStubOff() {
	seamMu.Lock()
	selfStub = nil
	seamMu.Unlock()
}

// A forged row for the never list is refused even when the process is gone,
// and is never answered with "gone" for a row of Preen's own.
func TestForgedNeverRowIsNotGoneEither(t *testing.T) {
	w, snap := newWorld(t)
	w.remove(120)
	use := forge(snap, "/System/Library/CoreServices/Finder.app", func(r *Row) { r.Quittable, r.WhyNot = true, "" })
	wantRefused(t, w, mustQuit(t, use, "/System/Library/CoreServices/Finder.app", false), ReasonNotQuittable)
}

func TestExactlyOneRequestOnTheMainPid(t *testing.T) {
	w, snap := newWorld(t)
	for i := 0; i < 3; i++ {
		resetQuitState()
		mustQuit(t, snap, notes, false)
		if got := w.askList(); len(got) != i+1 {
			t.Fatalf("after %d quits: %v", i+1, got)
		}
	}
	for _, a := range w.askList() {
		if a.pid != 100 || a.force {
			t.Errorf("request %v is not a graceful one on the main pid", a)
		}
	}
	// A force after a stay: exactly one more, on the main pid again.
	mustQuit(t, snap, notes, false)
	mustQuit(t, snap, notes, true)
	got := w.askList()
	if len(got) != 5 || got[4] != (ask{100, true}) {
		t.Errorf("requests = %v", got)
	}
}

func TestTwoQuitsOfOneRowDoNotOverlap(t *testing.T) {
	w, snap := newWorld(t)
	asked, release := make(chan struct{}), make(chan struct{})
	w.askFn = func(*world, int, bool) (bool, error) { close(asked); <-release; return true, nil }
	done := make(chan Result, 1)
	go func() {
		res, _ := quit(context.Background(), nil, snap, notes, false)
		done <- res
	}()
	<-asked
	if res := mustQuit(t, snap, notes, false); res.State != StateRefused || res.Reason != ReasonBusy {
		t.Errorf("overlapping quit = %+v", res)
	}
	close(release)
	if res := <-done; res.State != StateStillRunning {
		t.Errorf("first quit = %+v", res)
	}
	if got := w.askList(); len(got) != 1 {
		t.Errorf("requests = %v", got)
	}
	// The row is free again.
	w.askFn = nil
	w.quitsOnAsk = true
	if res := mustQuit(t, snap, notes, false); res.State != StateQuit {
		t.Errorf("later quit = %+v", res)
	}
}

func TestNoRealProcessIsReachable(t *testing.T) {
	// With no stub, nothing is read and nothing is asked: both fail closed.
	if _, _, err := inspectPID(os.Getpid()); err == nil {
		t.Error("inspectPID worked with no stub")
	}
	if sent, err := requestQuit(QuitTarget{PID: os.Getpid()}, false); sent || err == nil {
		t.Errorf("requestQuit with no stub: %v %v", sent, err)
	}
}

func TestSettersRestoreQuitSeams(t *testing.T) {
	SetInspectForTest(func(int) (Process, bool, error) { return Process{}, true, nil })()
	SetRequestQuitForTest(func(QuitTarget, bool) (bool, error) { return true, nil })()
	if _, _, err := inspectPID(1); err == nil {
		t.Error("inspect stub still set")
	}
	if sent, _ := requestQuit(QuitTarget{PID: 1}, false); sent {
		t.Error("request stub still set")
	}
}

// The line in the operations log.
func TestLogRecordContent(t *testing.T) {
	r := Result{State: StateStillRunning, Reason: "r", Detail: "d", Name: "Notes", BundleID: "org.example.notes", PID: 100, Force: true}
	q := Record(r)
	if q.Name != "Notes" || q.BundleID != "org.example.notes" || q.PID != 100 || !q.Force ||
		q.State != records.QuitStillRunning || q.Reason != "r" || q.Detail != "d" {
		t.Errorf("record = %+v", q)
	}
	for _, s := range []string{StateQuit, StateStillRunning, StateGone, StateRefused, StateFailed} {
		if records.QuitState(s) != map[string]records.QuitState{
			StateQuit: records.QuitDone, StateStillRunning: records.QuitStillRunning, StateGone: records.QuitGone,
			StateRefused: records.QuitRefused, StateFailed: records.QuitFailed,
		}[s] {
			t.Errorf("state %q does not match the records package", s)
		}
	}
}

func openStore(t *testing.T) *records.Store {
	t.Helper()
	st, err := records.Open(filepath.Join(t.TempDir(), "preen"))
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func readQuits(t *testing.T, st *records.Store) []records.QuitRecord {
	t.Helper()
	var out []records.QuitRecord
	if err := st.ReadEntries(func(e records.Entry) error {
		if e.Quit != nil {
			out = append(out, *e.Quit)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return out
}

// A logger that notes each call, and an order of events shared with the
// request seam, to show what comes first.
type seqLog struct {
	mu     sync.Mutex
	events *[]string
	failOn int // the call number that fails, from 1; 0 for none
	calls  int
	lines  []records.QuitRecord
}

func (l *seqLog) AppendQuit(q records.QuitRecord) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.calls++
	if l.events != nil {
		*l.events = append(*l.events, "log:"+string(q.State))
	}
	if l.calls == l.failOn {
		return errors.New("disk full")
	}
	l.lines = append(l.lines, q)
	return nil
}

func ids(lines []records.QuitRecord) string {
	var out []string
	for _, q := range lines {
		out = append(out, string(q.State))
	}
	return strings.Join(out, ",")
}

func quitVia(t *testing.T, l Logger, snap *Snapshot, key string, force bool) (Result, error) {
	t.Helper()
	return Quit(context.Background(), l, snap.ID, key, force)
}

// The line "asked" is in the log before the request seam is called, and the
// outcome follows it.
func TestAskedLineComesBeforeTheRequest(t *testing.T) {
	w, snap := newWorld(t)
	var events []string
	var emu sync.Mutex
	l := &seqLog{events: &events}
	w.askFn = func(w *world, pid int, force bool) (bool, error) {
		emu.Lock()
		events = append(events, "request")
		emu.Unlock()
		w.remove(100, 101, 102)
		return true, nil
	}
	res, err := quitVia(t, l, snap, notes, false)
	if err != nil || res.State != StateQuit {
		t.Fatalf("result %+v err %v", res, err)
	}
	if got := strings.Join(events, ","); got != "log:asked,request,log:quit" {
		t.Errorf("order = %s", got)
	}
	a := l.lines[0]
	if a.State != records.QuitAsked || a.Name != "Notes" || a.BundleID != "org.example.notes" || a.PID != 100 || a.Force {
		t.Errorf("asked line = %+v", a)
	}
}

func TestLogLinesOnDiskForStayThenForce(t *testing.T) {
	_, snap := newWorld(t)
	st := openStore(t)
	for _, c := range []struct {
		key   string
		force bool
	}{{notes, false}, {notes, true}, {"/Applications/Agent.app", false}} {
		if _, err := quitVia(t, st, snap, c.key, c.force); err != nil {
			t.Fatal(err)
		}
	}
	got := readQuits(t, st)
	if ids(got) != "asked,still-running,asked,still-running,refused" {
		t.Fatalf("lines = %s", ids(got))
	}
	if got[0].Force || !got[2].Force || !got[3].Force || got[0].Kind != "quit" || got[0].Time.IsZero() {
		t.Errorf("lines = %+v", got)
	}
	last := got[4]
	if last.Name != "Agent" || last.PID != 110 || last.Reason != ReasonNotQuittable || last.Detail != WhyBackground ||
		last.BundleID != "org.example.agent" {
		t.Errorf("refusal line = %+v", last)
	}
}

// A refusal asks nothing, so it has no asked line: one outcome line only.
func TestRefusalWritesOneLine(t *testing.T) {
	w, snap := newWorld(t)
	l := &seqLog{}
	res, err := quitVia(t, l, snap, "/Applications/Agent.app", false)
	if err != nil || res.State != StateRefused || ids(l.lines) != "refused" || len(w.askList()) != 0 {
		t.Errorf("result %+v err %v lines %s", res, err, ids(l.lines))
	}
}

// If the first line cannot be written, nothing is asked.
func TestFailingAskedLineAsksNothing(t *testing.T) {
	w, snap := newWorld(t)
	l := &seqLog{failOn: 1}
	res, err := quitVia(t, l, snap, notes, false)
	if !errors.Is(err, ErrLog) {
		t.Fatalf("err = %v", err)
	}
	if res.State != StateFailed || res.Reason != ReasonLogFailed || !strings.Contains(res.Detail, "disk full") ||
		!strings.Contains(res.Detail, "nothing was asked") {
		t.Errorf("result = %+v", res)
	}
	if got := w.askList(); len(got) != 0 {
		t.Errorf("requests = %v", got)
	}
	if l.calls != 1 {
		t.Errorf("the log was called %d times", l.calls)
	}
	// And it opens no force.
	wantRefused2(t, mustQuit(t, snap, notes, true), ReasonForceNotAllowed)
}

// If only the outcome line cannot be written, the outcome is reported as it
// was, with the failure in its Detail.
func TestFailingOutcomeLineIsReported(t *testing.T) {
	w, snap := newWorld(t)
	w.quitsOnAsk = true
	l := &seqLog{failOn: 2}
	res, err := quitVia(t, l, snap, notes, false)
	if !errors.Is(err, ErrLog) || l.calls != 2 {
		t.Fatalf("err = %v, calls %d", err, l.calls)
	}
	if res.State != StateQuit || !strings.Contains(res.Detail, "operations log could not be written") ||
		!strings.Contains(res.Detail, "disk full") {
		t.Errorf("result = %+v", res)
	}
	if got := w.askList(); len(got) != 1 {
		t.Errorf("requests = %v", got)
	}
	if ids(l.lines) != "asked" {
		t.Errorf("lines = %s", ids(l.lines))
	}
	// A detail already there is kept.
	_, snap2 := newWorld(t)
	l = &seqLog{failOn: 2}
	res, err = quitVia(t, l, snap2, notes, false)
	if !errors.Is(err, ErrLog) || res.State != StateStillRunning || !strings.Contains(res.Detail, "may be asking to save") ||
		!strings.Contains(res.Detail, "disk full") {
		t.Errorf("result %+v err %v", res, err)
	}
}

// With no log, or with no snapshot of the engine's own, nothing is asked.
func TestExportedQuitNeedsALogAndAKeptSnapshot(t *testing.T) {
	w, snap := newWorld(t)
	if _, err := Quit(context.Background(), nil, snap.ID, notes, false); err == nil {
		t.Error("no log accepted")
	}
	l := &seqLog{}
	for _, id := range []string{"", "0000000000000000", snap.ID + "x"} {
		if _, err := Quit(context.Background(), l, id, notes, false); !errors.Is(err, ErrNoSnapshot) {
			t.Errorf("id %q: err = %v", id, err)
		}
	}
	if _, err := quitVia(t, l, snap, "nope", false); err == nil {
		t.Error("unknown key accepted")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Quit(ctx, l, snap.ID, notes, false); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v", err)
	}
	if l.calls != 0 || len(w.askList()) != 0 {
		t.Errorf("log calls %d, requests %v", l.calls, w.askList())
	}
	if err := WriteLog(nil, Result{Name: "x", State: StateQuit}); err == nil {
		t.Error("WriteLog with no log accepted")
	}
}

// The request carries what was checked: the main process's bundle, program
// and start time.
func TestRequestCarriesTheCheckedTarget(t *testing.T) {
	w, snap := newWorld(t)
	w.quitsOnAsk = true
	mustQuit(t, snap, notes, false)
	if len(w.targets) != 1 {
		t.Fatalf("targets = %v", w.targets)
	}
	want := QuitTarget{PID: 100, BundlePath: notes, Exe: notes + mac + "Notes", Start: time.Unix(1100, 0)}
	if got := w.targets[0]; got.PID != want.PID || got.BundlePath != want.BundlePath || got.Exe != want.Exe || !got.Start.Equal(want.Start) {
		t.Errorf("target = %+v; want %+v", got, want)
	}
}

// When the system's application is not the one checked, the request is not
// made: refused as changed, and that opens no force.
func TestApplicationNotTheSameIsRefusedAsChanged(t *testing.T) {
	w, snap := newWorld(t)
	w.askFn = func(*world, int, bool) (bool, error) { return false, ErrNotSame }
	l := &seqLog{}
	res, err := quitVia(t, l, snap, notes, false)
	if err != nil || res.State != StateRefused || res.Reason != ReasonChanged || res.Before != nil || res.After != nil {
		t.Errorf("result %+v err %v", res, err)
	}
	if ids(l.lines) != "asked,refused" {
		t.Errorf("lines = %s", ids(l.lines))
	}
	wantRefused2(t, mustQuit(t, snap, notes, true), ReasonForceNotAllowed)
}

// The snapshots the engine keeps: the newest eight, each for two minutes,
// copies on the way in and out, and Take keeps its own.
func TestKeptSnapshots(t *testing.T) {
	_, snap := newWorld(t)
	if got, ok := Find(snap.ID); !ok || got.ID != snap.ID || len(got.Rows) != len(snap.Rows) {
		t.Fatalf("Take did not keep its snapshot: %v %v", got, ok)
	}
	// Copies: a change to what Find returns does not reach the store.
	got, _ := Find(snap.ID)
	got.Rows[0].Quittable = !got.Rows[0].Quittable
	got.Rows[0].PIDs[0].PID = -5
	again, _ := Find(snap.ID)
	if again.Rows[0].Quittable != snap.Rows[0].Quittable || again.Rows[0].PIDs[0].PID == -5 {
		t.Error("Find returns the stored snapshot itself")
	}
	// What was given to Keep cannot be changed afterwards either.
	c := copySnapshot(snap)
	c.ID = "copy"
	Keep(c)
	c.Rows[0].Name = "changed"
	if f, _ := Find("copy"); f.Rows[0].Name == "changed" {
		t.Error("Keep stored the caller's snapshot itself")
	}
	if _, ok := Find(""); ok {
		t.Error("an empty id was found")
	}
	Keep(nil)
	Keep(&Snapshot{})

	// At most eight.
	for i := 0; i < 12; i++ {
		Keep(&Snapshot{ID: string(rune('a' + i)), Taken: time.Now()})
	}
	keepMu.Lock()
	n := len(kept)
	keepMu.Unlock()
	if n != 8 {
		t.Errorf("%d kept", n)
	}
	if _, ok := Find("a"); ok {
		t.Error("the oldest is still there")
	}
	if _, ok := Find("l"); !ok {
		t.Error("the newest is gone")
	}
	// Keeping one again does not duplicate it.
	Keep(&Snapshot{ID: "l", Taken: time.Now()})
	keepMu.Lock()
	n = len(kept)
	keepMu.Unlock()
	if n != 8 {
		t.Errorf("%d kept after a repeat", n)
	}
}

func TestKeptSnapshotsExpire(t *testing.T) {
	resetKept()
	t.Cleanup(resetKept)
	old := keepFor
	keepFor = 20 * time.Millisecond
	t.Cleanup(func() { keepFor = old })
	Keep(&Snapshot{ID: "x", Taken: time.Now()})
	if _, ok := Find("x"); !ok {
		t.Fatal("not kept")
	}
	time.Sleep(40 * time.Millisecond)
	if _, ok := Find("x"); ok {
		t.Error("kept past its time")
	}
}

// An app row is named by its bundle path; anything else is not acted on, and
// the busy lock cannot be dodged by a spelling of the key.
func TestRowKeyMustBeTheBundlePath(t *testing.T) {
	w, snap := newWorld(t)
	other := forge(snap, notes, func(r *Row) { r.Key = "other" })
	wantRefused(t, w, mustQuit(t, other, "other", false), ReasonNotQuittable)
	if res := mustQuit(t, other, "other", false); res.Detail != WhyUnknown {
		t.Errorf("detail = %q", res.Detail)
	}
	r := rowByKey(t, snap.Rows, notes)
	r2 := r
	r2.BundlePath = strings.ToUpper(r.BundlePath)
	if lockKey(&r) != lockKey(&r2) {
		t.Errorf("lock keys %q and %q differ by case", lockKey(&r), lockKey(&r2))
	}
	lone := rowByKey(t, snap.Rows, "pid:140")
	if lockKey(&lone) != "pid:140" {
		t.Errorf("lone lock key = %q", lockKey(&lone))
	}
	if forceKeyOf(&r) != forceKeyOf(&r2) {
		t.Error("force keys differ by case")
	}
}

// The same app under another spelling of its path meets the same lock.
func TestBusyLockIsByBundlePath(t *testing.T) {
	w, snap := newWorld(t)
	asked, release := make(chan struct{}), make(chan struct{})
	w.askFn = func(*world, int, bool) (bool, error) { close(asked); <-release; return true, nil }
	done := make(chan struct{})
	go func() { mustQuit(t, snap, notes, false); close(done) }()
	<-asked
	spelled := forge(snap, notes, func(r *Row) {
		r.BundlePath = "/applications/notes.app"
		r.Key = "/applications/notes.app"
	})
	if res := mustQuit(t, spelled, "/applications/notes.app", false); res.State != StateRefused || res.Reason != ReasonBusy {
		t.Errorf("result = %+v", res)
	}
	close(release)
	<-done
}

// The engine of the root user quits nothing.
func TestRootQuitsNothing(t *testing.T) {
	for name, ids := range map[string][2]uint32{"euid": {501, 0}, "uid": {0, 501}, "both": {0, 0}} {
		t.Run(name, func(t *testing.T) {
			w, snap := newWorld(t)
			t.Cleanup(SetUserForTest(ids[0], ids[1]))
			for _, key := range []string{notes, "/Applications/Other.app", "/Applications/Agent.app"} {
				res := mustQuit(t, snap, key, false)
				wantRefused(t, w, res, ReasonNotQuittable)
				if res.Detail != "root" {
					t.Errorf("%s: detail = %q", key, res.Detail)
				}
			}
			wantRefused(t, w, mustQuit(t, snap, notes, true), ReasonNotQuittable)
		})
	}
}

// Rows of other users have no Quit.
func TestOtherUsersRowsAreNotQuittable(t *testing.T) {
	procs := []Process{
		p(1, "/Applications/Mine.app"+mac+"Mine", 10),
		p(2, "/Applications/Theirs.app"+mac+"Theirs", 10),
		p(3, "/Applications/Mixed.app"+mac+"Mixed", 10),
		p(4, "/Applications/Mixed.app/Contents/Frameworks/H.app"+mac+"H", 10),
	}
	procs[1].UID = 502
	procs[3].UID = 0
	ids := map[string]string{"/Applications/Mine.app": "a", "/Applications/Theirs.app": "b", "/Applications/Mixed.app": "c"}
	kinds := map[int][2]bool{1: {true, true}, 2: {true, true}, 3: {true, true}}
	rows := buildRows(procs, 1<<30, testEnv(ids, kinds, self{PID: 900, UID: 501, EUID: 501}))
	for key, want := range map[string]string{
		"/Applications/Mine.app": "", "/Applications/Theirs.app": WhyOtherUser, "/Applications/Mixed.app": WhyOtherUser,
	} {
		if r := rowByKey(t, rows, key); r.WhyNot != want || r.Quittable != (want == "") {
			t.Errorf("%s: %+v", key, r)
		}
	}
}

// A bundle whose identifier cannot be read cannot be checked against the
// never list: it is not quittable.
func TestBundleWithoutAnIdentifierIsNotQuittable(t *testing.T) {
	procs := []Process{p(1, "/System/Library/CoreServices/Finder.app"+mac+"Finder", 10)}
	rows := buildRows(procs, 1<<30, testEnv(nil, map[int][2]bool{1: {true, true}}, self{PID: 900}))
	if rows[0].Quittable || rows[0].WhyNot != WhyUnknown {
		t.Errorf("row = %+v", rows[0])
	}
}

// Ancestors: every process above the engine is Preen's own, as is the bundle
// that holds one of their programs.
func TestAncestorsAreNotQuittableInRows(t *testing.T) {
	const ghostty = "/Applications/Ghostty.app"
	procs := []Process{
		p(700, ghostty+mac+"ghostty", 10),
		p(710, "/bin/zsh", 10),
		p(720, "/Applications/Tmux.app"+mac+"tmux", 10),
		p(730, "/Applications/Deep.app"+mac+"deep", 10),
		p(740, "/Applications/Holder.app/Contents/Frameworks/Aux.app"+mac+"aux", 10),
		p(750, "/Applications/Free.app"+mac+"free", 10),
		p(900, "/usr/local/bin/preen-engine", 10),
	}
	ids := map[string]string{
		ghostty: "i1", "/Applications/Tmux.app": "i2", "/Applications/Deep.app": "i3",
		"/Applications/Holder.app": "i4", "/Applications/Free.app": "i5",
	}
	kinds := map[int][2]bool{700: {true, true}, 720: {true, true}, 730: {true, true}, 740: {true, true}, 750: {true, true}}
	// The engine runs under zsh, under a multiplexer, under a terminal, and
	// four more steps up there is another app. Holder is not an ancestor
	// but holds the program of one.
	chain := []Ancestor{
		{PID: 710, Exe: "/bin/zsh"},
		{PID: 720, Exe: "/Applications/Tmux.app" + mac + "tmux"},
		{PID: 700, Exe: ghostty + mac + "ghostty"},
		{PID: 730}, // no program known: the pid alone protects it
		{PID: 5, Exe: "/Applications/Holder.app/Contents/Frameworks/Aux.app" + mac + "aux2"},
		{PID: 1, Exe: "/sbin/launchd"},
	}
	e := testEnv(ids, kinds, self{PID: 900, PPID: 710, Exe: "/usr/local/bin/preen-engine", Ancestors: chain})
	rows := buildRows(procs, 1<<30, e)
	for key, want := range map[string]string{
		ghostty: WhyPreen, "/Applications/Tmux.app": WhyPreen, "/Applications/Deep.app": WhyPreen,
		"/Applications/Holder.app": WhyPreen, "/Applications/Free.app": "",
		"pid:710": WhyPreen, "pid:900": WhyPreen,
	} {
		if r := rowByKey(t, rows, key); r.WhyNot != want || r.Quittable != (want == "") {
			t.Errorf("%s: %+v", key, r)
		}
	}
	// A chain that could not be read: nothing is quittable.
	e.self.AncestorsUnreadable = true
	for _, r := range buildRows(procs, 1<<30, e) {
		if r.Quittable {
			t.Errorf("%s is quittable with an unreadable chain", r.Key)
		}
	}
	if r := rowByKey(t, buildRows(procs, 1<<30, e), "/Applications/Free.app"); r.WhyNot != WhyUnknown {
		t.Errorf("free row = %+v", r)
	}
}

// The same at quit time: the snapshot was taken with the terminal not in the
// chain, but it is in it now. And the chain that cannot be read.
func TestAncestorsAreCheckedAtQuitTime(t *testing.T) {
	const ghostty = "/Applications/Ghostty.app"
	extra := []Process{
		p(700, ghostty+mac+"ghostty", 10),
		p(710, "/bin/zsh", 10),
	}
	build := func(t *testing.T) (*world, *Snapshot) {
		w, _ := newWorld(t)
		all := append(fixtureProcs(), extra...)
		for _, pr := range extra {
			w.live[pr.PID] = pr
		}
		t.Cleanup(SetProcessesForTest(func() ([]Process, int, error) { return all, 0, nil }))
		t.Cleanup(SetBundleIDForTest(func(path string) string {
			if path == ghostty {
				return "org.example.ghostty"
			}
			return map[string]string{"/Applications/Notes.app": "org.example.notes", "/Applications/Other.app": "org.example.other",
				"/Applications/Agent.app": "org.example.agent"}[path]
		}))
		t.Cleanup(SetAppKindForTest(func(pid int) (bool, bool) { return pid == 100 || pid == 150 || pid == 700, true }))
		snap, err := Take(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		return w, snap
	}
	t.Run("grandparent", func(t *testing.T) {
		w, snap := build(t)
		if r := rowByKey(t, snap.Rows, ghostty); !r.Quittable {
			t.Fatalf("the terminal row should be quittable when taken: %+v", r)
		}
		t.Cleanup(SetAncestorsForTest([]Ancestor{{PID: 160}, {PID: 710, Exe: "/bin/zsh"}, {PID: 700}, {PID: 1}}, true))
		res := mustQuit(t, snap, ghostty, false)
		wantRefused(t, w, res, ReasonNotQuittable)
		if res.Detail != WhyPreen {
			t.Errorf("detail = %q", res.Detail)
		}
	})
	t.Run("bundle holds an ancestor's program", func(t *testing.T) {
		w, snap := build(t)
		t.Cleanup(SetAncestorsForTest([]Ancestor{{PID: 160}, {PID: 9999, Exe: ghostty + "/Contents/Resources/login"}}, true))
		res := mustQuit(t, snap, ghostty, false)
		wantRefused(t, w, res, ReasonNotQuittable)
		if res.Detail != WhyPreen {
			t.Errorf("detail = %q", res.Detail)
		}
	})
	t.Run("chain cannot be read", func(t *testing.T) {
		w, snap := build(t)
		t.Cleanup(SetAncestorsForTest([]Ancestor{{PID: 160}}, false))
		for _, key := range []string{notes, ghostty, "/Applications/Other.app"} {
			res := mustQuit(t, snap, key, false)
			wantRefused(t, w, res, ReasonNotQuittable)
			if res.Detail != WhyUnknown {
				t.Errorf("%s: detail = %q", key, res.Detail)
			}
		}
	})
	t.Run("chain cannot be read when taken", func(t *testing.T) {
		_, _ = newWorld(t)
		t.Cleanup(SetAncestorsForTest(nil, false))
		snap, err := Take(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range snap.Rows {
			if r.Quittable {
				t.Errorf("%s quittable", r.Key)
			}
		}
	})
}

// The records package refuses what a bad result would write.
func TestWriteLogRefusesABadResult(t *testing.T) {
	st := openStore(t)
	if err := WriteLog(st, Result{State: "exploded", Name: "x"}); err == nil {
		t.Error("unknown state written")
	}
	if err := WriteLog(st, Result{State: StateQuit}); err == nil {
		t.Error("empty name written")
	}
}

// The permission to force runs out two minutes after the "still running"
// result, measured by the stay clock.
func TestForcePermissionExpires(t *testing.T) {
	w, snap := newWorld(t)
	now := time.Now()
	t.Cleanup(SetStayClockForTest(func() time.Time { return now }))
	if res := mustQuit(t, snap, notes, false); res.State != StateStillRunning {
		t.Fatalf("result = %+v", res)
	}
	n := len(w.askList())
	now = now.Add(forceFor + time.Second)
	res := mustQuit(t, snap, notes, true)
	wantRefused2(t, res, ReasonForceNotAllowed)
	if len(w.askList()) != n {
		t.Errorf("an expired force asked: %v", w.askList())
	}
	// Asking normally again gives a new permission.
	if res := mustQuit(t, snap, notes, false); res.State != StateStillRunning {
		t.Fatalf("second quit = %+v", res)
	}
	now = now.Add(forceFor - time.Second)
	w.quitsOnAsk = true
	if res := mustQuit(t, snap, notes, true); res.State != StateQuit {
		t.Errorf("a force inside the limit = %+v", res)
	}
}
