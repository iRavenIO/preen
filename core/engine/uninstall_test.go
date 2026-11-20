//go:build preentest

package engine

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"gitlab.com/koushamad/preen/core/executor"
	"gitlab.com/koushamad/preen/core/perms"
	"gitlab.com/koushamad/preen/core/plan"
	"gitlab.com/koushamad/preen/core/records"
	"gitlab.com/koushamad/preen/core/scanner"
)

// Nothing here asks a real process, launchd or tccutil: the apps, the jobs and
// the permissions are those of an UninstallSim.

// uninstallRun is an appRun with a fake Mac that holds the app of the fixture.
type uninstallRun struct {
	*appRun
	sim *UninstallSim
	app *SimApp
	key string
}

func newUninstallRun(t *testing.T, running bool, wait time.Duration) *uninstallRun {
	t.Helper()
	sim := NewUninstallSim(t)
	if wait > 0 {
		t.Cleanup(SetDecisionWaitForTest(wait))
	}
	r := newAppRun(t)
	app := sim.AddApp("Acme Foo", "com.acme.foo", r.bundlePath, running)
	sim.SetPerms(SimPermissions(
		SimGrant{App: app, Service: "kTCCServiceCamera", State: perms.AuthAllowed},
		SimGrant{App: app, Service: "location", State: perms.StateHasSettings}))
	u := &uninstallRun{appRun: r, sim: sim, app: app}
	for _, it := range r.sess.Items() {
		if it.ID == r.bundle {
			u.key = it.AppKey
		}
	}
	if u.key == "" {
		t.Fatal("the bundle has no app key")
	}
	return u
}

func (u *uninstallRun) items() []string { return append(u.ids(), u.bundle) }

func (u *uninstallRun) planQuit(settings bool) *plan.Plan {
	u.t.Helper()
	req := plan.Request{Session: u.sess.ID(), Items: u.items(), QuitApps: []string{u.key}}
	if settings {
		req.SettingsApps = []string{u.key}
	}
	p, err := u.e.Plan(req)
	if err != nil {
		u.t.Fatal(err)
	}
	return p
}

func (u *uninstallRun) opts(settings bool) ExecuteOptions {
	o := ExecuteOptions{QuitApps: []string{u.key}}
	if settings {
		o.SettingsApps = []string{u.key}
	}
	return o
}

func (u *uninstallRun) states(res []executor.Result) map[string]executor.State {
	m := map[string]executor.State{}
	for _, r := range res {
		m[r.ItemID] = r.State
	}
	return m
}

func (u *uninstallRun) exec(p *plan.Plan, dry bool, o ExecuteOptions) ([]executor.Result, Outcome, error) {
	var res []executor.Result
	out, err := u.e.ExecuteWith(context.Background(), p.ID, dry, o, func(r executor.Result) { res = append(res, r) })
	return res, out, err
}

// A running app is accepted with needs_quit, asked to quit, its job stopped, its
// permissions reset, and then removed; the run line counts the quit and the
// settings.
func TestEngineQuitsStopsResetsAndRemoves(t *testing.T) {
	u := newUninstallRun(t, true, 0)
	u.sim.AddJob(u.app, "com.acme.foo.helper", true)
	p := u.planQuit(true)
	if len(p.Rejected) != 0 || len(p.Accepted) != 4 {
		t.Fatalf("accepted %d, rejected %+v", len(p.Accepted), p.Rejected)
	}
	for _, a := range p.Accepted {
		if !a.NeedsQuit {
			t.Errorf("%s is not marked needs_quit", a.Item.Path)
		}
	}
	var quits []executor.QuitReport
	var sets []executor.SettingsReport
	o := u.opts(true)
	o.OnQuit = func(q executor.QuitReport) { quits = append(quits, q) }
	o.OnSettings = func(s executor.SettingsReport) { sets = append(sets, s) }
	res, out, err := u.exec(p, false, o)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(u.sim.Log(), "|"); got != "quit Acme Foo|stop com.acme.foo.helper|reset Camera com.acme.foo" {
		t.Errorf("the system was asked %v", u.sim.Log())
	}
	if out.Summary.Trashed != 4 || out.Summary.Quits != 1 || out.Summary.Settings != 1 {
		t.Errorf("%+v", out.Summary)
	}
	if len(quits) != 1 || quits[0].State != "quit" || len(sets) != 1 || len(sets[0].Resets) != 1 || sets[0].Resets[0].State != "gone" {
		t.Errorf("quits %+v settings %+v", quits, sets)
	}
	if _, err := os.Lstat(u.bundlePath); err == nil {
		t.Error("the app is still installed")
	}
	_ = res
	var run *records.Run
	var asked, done int
	u.e.Records().ReadLog(func(l records.Record) error { return nil })
	if err := u.e.Records().ReadEntries(func(e records.Entry) error {
		switch {
		case e.Run != nil:
			run = e.Run
		case e.Quit != nil:
			if e.Quit.Via != records.ViaUninstall || e.Quit.Plan != p.ID || e.Quit.AppKey != u.key {
				t.Errorf("quit line %+v", e.Quit)
			}
			if e.Quit.State == records.QuitAsked {
				asked++
			} else {
				done++
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if run == nil || run.Quits != 1 || run.Settings != 1 || asked != 1 || done != 1 {
		t.Errorf("run line %+v, quit lines asked %d done %d", run, asked, done)
	}
}

// A mismatch between what execute restates and the plan spends the plan and
// quits nothing.
func TestEngineRestatedMismatchSpendsThePlanAndQuitsNothing(t *testing.T) {
	for name, tc := range map[string]struct {
		opts func(u *uninstallRun) ExecuteOptions
		want error
	}{
		"quit apps missing": {func(u *uninstallRun) ExecuteOptions { return ExecuteOptions{SettingsApps: []string{u.key}} }, ErrQuitMismatch},
		"another app to quit": {func(u *uninstallRun) ExecuteOptions {
			return ExecuteOptions{QuitApps: []string{"other"}, SettingsApps: []string{u.key}}
		}, ErrQuitMismatch},
		"settings apps missing": {func(u *uninstallRun) ExecuteOptions { return ExecuteOptions{QuitApps: []string{u.key}} }, ErrSettingsMismatch},
		"extra settings app": {func(u *uninstallRun) ExecuteOptions {
			return ExecuteOptions{QuitApps: []string{u.key}, SettingsApps: []string{u.key, "x"}}
		}, ErrSettingsMismatch},
	} {
		t.Run(name, func(t *testing.T) {
			u := newUninstallRun(t, true, 0)
			p := u.planQuit(true)
			_, _, err := u.exec(p, false, tc.opts(u))
			if !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
			if len(u.sim.Log()) != 0 || !u.app.Running {
				t.Errorf("the mismatch quit something: %v", u.sim.Log())
			}
			if _, _, err := u.exec(p, false, u.opts(true)); !errors.Is(err, plan.ErrPlanUsed) {
				t.Errorf("the plan can still be run: %v", err)
			}
		})
	}
}

// A dry run asks nothing: the system is not asked, no line is written, the app
// still runs and every file is where it was.
func TestEngineDryRunChangesNothing(t *testing.T) {
	u := newUninstallRun(t, true, 0)
	u.sim.AddJob(u.app, "com.acme.foo.helper", true)
	before := tree(t, u.home)
	p := u.planQuit(true)
	var quits []executor.QuitReport
	o := u.opts(true)
	o.OnQuit = func(q executor.QuitReport) { quits = append(quits, q) }
	_, out, err := u.exec(p, true, o)
	if err != nil {
		t.Fatal(err)
	}
	if len(u.sim.Log()) != 0 || !u.app.Running || !u.sim.Jobs[0].Loaded {
		t.Errorf("a dry run changed the Mac: %v", u.sim.Log())
	}
	sameTree(t, before, tree(t, u.home))
	if len(quits) != 1 || quits[0].State != "would-quit" || out.Summary.Quits != 0 {
		t.Errorf("%+v %+v", quits, out.Summary)
	}
	lines := u.logLines()
	for _, l := range lines {
		if !l.DryRun {
			t.Errorf("a dry run wrote a real line: %+v", l)
		}
	}
	if err := u.e.Records().ReadEntries(func(e records.Entry) error {
		if e.Quit != nil || e.Permission != nil || e.Startup != nil || e.Run != nil {
			t.Errorf("a dry run wrote %+v", e)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// answerer answers the pending quits of a run with the given decisions, one per
// pending event, from another goroutine, as a window does. What AnswerQuit
// returned comes on the channel.
func answerer(t *testing.T, u *uninstallRun, decisions ...executor.Decision) (ExecuteOptions, chan error) {
	var mu sync.Mutex
	got := make(chan error, len(decisions))
	o := u.opts(true)
	next := 0
	o.OnPending = func(p PendingQuit) {
		mu.Lock()
		d := decisions[next]
		next++
		mu.Unlock()
		go func() { got <- u.e.AnswerQuit(p.Plan, p.AppKey, p.Seq, d, nil) }()
	}
	return o, got
}

// An app that stays: Force Quit is run only after the person answers force and
// only when it is allowed; Try Again asks once more; skip leaves the app.
func TestEngineForceOnlyOnDecision(t *testing.T) {
	t.Run("no answer function: skip, no force", func(t *testing.T) {
		u := newUninstallRun(t, true, 0)
		u.app.Stays = 3
		res, _, err := u.exec(u.planQuit(true), false, u.opts(true))
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range res {
			if r.State != executor.Skipped || r.Reason != executor.ReasonOwnerRunning {
				t.Errorf("%+v", r)
			}
		}
		if got := strings.Join(u.sim.Log(), "|"); got != "quit Acme Foo" {
			t.Errorf("the system was asked %v", u.sim.Log())
		}
	})
	t.Run("force answered", func(t *testing.T) {
		u := newUninstallRun(t, true, 0)
		u.app.Stays = 3
		o, errs := answerer(t, u, executor.DecisionForce)
		res, out, err := u.exec(u.planQuit(true), false, o)
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Join(u.sim.Log(), "|"); !strings.HasPrefix(got, "quit Acme Foo|force Acme Foo|") {
			t.Errorf("the system was asked %v", u.sim.Log())
		}
		if err := <-errs; out.Summary.Trashed != 4 || err != nil {
			t.Errorf("%+v %v %v", out.Summary, res, err)
		}
	})
	t.Run("force refused where it is not allowed", func(t *testing.T) {
		u := newUninstallRun(t, true, 0)
		u.app.Stays, u.app.NoForce = 3, true
		o := u.opts(true)
		answers := make(chan error, 2)
		o.OnPending = func(p PendingQuit) {
			go func() {
				// The answer is refused and the run still waits; a skip then ends it.
				answers <- u.e.AnswerQuit(p.Plan, p.AppKey, p.Seq, executor.DecisionForce, nil)
				answers <- u.e.AnswerQuit(p.Plan, p.AppKey, p.Seq, executor.DecisionSkip, nil)
			}()
		}
		if _, _, err := u.exec(u.planQuit(true), false, o); err != nil {
			t.Fatal(err)
		}
		first, second := <-answers, <-answers
		if !errors.Is(first, ErrForceNotAllowed) || second != nil {
			t.Errorf("answers %v then %v", first, second)
		}
		for _, l := range u.sim.Log() {
			if strings.HasPrefix(l, "force") {
				t.Errorf("a Force Quit ran where none was allowed: %v", u.sim.Log())
			}
		}
	})
	t.Run("try again once", func(t *testing.T) {
		u := newUninstallRun(t, true, 0)
		u.app.Stays = 1
		o, _ := answerer(t, u, executor.DecisionTryAgain)
		_, out, err := u.exec(u.planQuit(true), false, o)
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Join(u.sim.Log(), "|"); !strings.HasPrefix(got, "quit Acme Foo|quit Acme Foo|") || strings.Contains(got, "force") {
			t.Errorf("the system was asked %v", u.sim.Log())
		}
		if out.Summary.Trashed != 4 {
			t.Errorf("%+v", out.Summary)
		}
	})
}

// A decision for nothing, a bad word, a force or a try again that is not allowed
// are refused with their own errors.
func TestEngineAnswerQuitRefusals(t *testing.T) {
	fakeHome(t)
	e := appRunEngine(t)
	if err := e.AnswerQuit("p", "k", 1, executor.DecisionSkip, nil); !errors.Is(err, ErrNoPendingQuit) {
		t.Errorf("nothing pending: %v", err)
	}
	if err := e.AnswerQuit("p", "k", 1, "kill", nil); !errors.Is(err, ErrBadDecision) {
		t.Errorf("a bad word: %v", err)
	}
	w := &waiting{p: executor.Pending{Plan: "p", AppKey: "k", ForceOK: false, TryAgainLeft: false}, ch: make(chan executor.Decision, 1)}
	e.pend.add(pendingKey("p", "k"), w)
	if err := e.AnswerQuit("p", "k", w.seq, executor.DecisionForce, nil); !errors.Is(err, ErrForceNotAllowed) {
		t.Errorf("force: %v", err)
	}
	if err := e.AnswerQuit("p", "k", w.seq, executor.DecisionTryAgain, nil); !errors.Is(err, ErrTryAgainUsed) {
		t.Errorf("try again: %v", err)
	}
	// An answer with an old, a future or no number is not an answer to this question.
	for _, n := range []int{0, w.seq - 1, w.seq + 1} {
		if err := e.AnswerQuit("p", "k", n, executor.DecisionSkip, nil); !errors.Is(err, ErrNoPendingQuit) {
			t.Errorf("number %d: %v", n, err)
		}
	}
	var acked bool
	if err := e.AnswerQuit("p", "k", w.seq, executor.DecisionSkip, func() { acked = true }); err != nil || !acked {
		t.Errorf("skip: %v acked %v", err, acked)
	}
	if err := e.AnswerQuit("p", "k", w.seq, executor.DecisionSkip, nil); !errors.Is(err, ErrNoPendingQuit) {
		t.Errorf("a second answer: %v", err)
	}
	// An answer for another plan with the same app key finds nothing.
	w2 := &waiting{p: executor.Pending{Plan: "p", AppKey: "k"}, ch: make(chan executor.Decision, 1)}
	e.pend.add(pendingKey("p", "k"), w2)
	if w2.seq <= w.seq {
		t.Errorf("the numbers do not grow: %d then %d", w.seq, w2.seq)
	}
	if err := e.AnswerQuit("q", "k", w2.seq, executor.DecisionSkip, nil); !errors.Is(err, ErrNoPendingQuit) {
		t.Errorf("another plan: %v", err)
	}
}

// After Try Again the second question has its own number. A late or repeated
// answer to the first is refused and does not decide the second; and the second
// reports what is left of the window, not all of it.
func TestEngineLateAnswerDoesNotDecideTheNextQuestion(t *testing.T) {
	u := newUninstallRun(t, true, 600*time.Millisecond)
	u.app.Stays = 5
	var mu sync.Mutex
	var seen []PendingQuit
	late := make(chan error, 2)
	o := u.opts(true)
	o.OnPending = func(p PendingQuit) {
		mu.Lock()
		seen = append(seen, p)
		n := len(seen)
		mu.Unlock()
		go func() {
			if n == 1 {
				time.Sleep(150 * time.Millisecond)
				late <- u.e.AnswerQuit(p.Plan, p.AppKey, p.Seq, executor.DecisionTryAgain, nil)
				return
			}
			// The second question: the answer meant for the first is refused,
			// then the one with the right number is taken.
			mu.Lock()
			first := seen[0]
			mu.Unlock()
			late <- u.e.AnswerQuit(p.Plan, p.AppKey, first.Seq, executor.DecisionSkip, nil)
			late <- u.e.AnswerQuit(p.Plan, p.AppKey, p.Seq, executor.DecisionSkip, nil)
		}()
	}
	if _, _, err := u.exec(u.planQuit(true), false, o); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(seen) != 2 || seen[0].Seq == seen[1].Seq || seen[1].Seq < 1 {
		t.Fatalf("pending %+v", seen)
	}
	if err := <-late; err != nil {
		t.Errorf("the try again: %v", err)
	}
	if err := <-late; !errors.Is(err, ErrNoPendingQuit) {
		t.Errorf("the answer to the first question: %v", err)
	}
	if err := <-late; err != nil {
		t.Errorf("the answer to the second question: %v", err)
	}
	if seen[0].Window < 550*time.Millisecond || seen[0].Window > 600*time.Millisecond {
		t.Errorf("the first question reports %v", seen[0].Window)
	}
	if seen[1].Window >= 500*time.Millisecond || seen[1].Window <= 0 {
		t.Errorf("the second question reports %v: it should be what is left of the window", seen[1].Window)
	}
}

// A run that is cancelled while it waits for the person's decision ends with
// the app left alone, and an answer after that finds nothing waiting.
func TestEngineCancelWhilePending(t *testing.T) {
	u := newUninstallRun(t, true, 0)
	u.app.Stays = 5
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var mu sync.Mutex
	var seen []PendingQuit
	o := u.opts(true)
	o.OnPending = func(p PendingQuit) {
		mu.Lock()
		seen = append(seen, p)
		mu.Unlock()
		go cancel()
	}
	p := u.planQuit(true)
	if _, err := u.e.ExecuteWith(ctx, p.ID, false, o, func(executor.Result) {}); err != nil {
		t.Logf("the cancelled run ended with: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(seen) != 1 {
		t.Fatalf("pending %+v", seen)
	}
	if !u.app.Running {
		t.Error("the app was touched")
	}
	for _, l := range u.sim.Log() {
		if strings.HasPrefix(l, "force") || strings.HasPrefix(l, "reset") {
			t.Errorf("the system was asked %v", u.sim.Log())
		}
	}
	if err := u.e.AnswerQuit(seen[0].Plan, seen[0].AppKey, seen[0].Seq, executor.DecisionForce, nil); !errors.Is(err, ErrNoPendingQuit) {
		t.Errorf("an answer after the cancel: %v", err)
	}
}

// No answer within the window is a skip: nothing of the app is removed.
func TestEngineNoAnswerWithinTheWindowIsSkip(t *testing.T) {
	u := newUninstallRun(t, true, 80*time.Millisecond)
	u.app.Stays = 3
	// The question is asked on a goroutine of the executor's, so the list is locked.
	var mu sync.Mutex
	var pending []PendingQuit
	o := u.opts(true)
	o.OnPending = func(p PendingQuit) { mu.Lock(); pending = append(pending, p); mu.Unlock() }
	start := time.Now()
	res, _, err := u.exec(u.planQuit(true), false, o)
	if err != nil {
		t.Fatal(err)
	}
	if time.Since(start) > 10*time.Second {
		t.Error("the run waited far past the window")
	}
	mu.Lock()
	defer mu.Unlock()
	if len(pending) != 1 || pending[0].Window > 80*time.Millisecond || pending[0].Window < 50*time.Millisecond {
		t.Fatalf("pending %+v", pending)
	}
	for _, r := range res {
		if r.State != executor.Skipped || r.Reason != executor.ReasonOwnerRunning {
			t.Errorf("%+v", r)
		}
	}
	if !u.app.Running || strings.Contains(strings.Join(u.sim.Log(), "|"), "force") {
		t.Errorf("the app was forced or removed: %v", u.sim.Log())
	}
	// The answer comes too late: nothing waits any more.
	if err := u.e.AnswerQuit(pending[0].Plan, pending[0].AppKey, pending[0].Seq, executor.DecisionForce, nil); !errors.Is(err, ErrNoPendingQuit) {
		t.Errorf("a late answer: %v", err)
	}
}

// A synchronous Decide, as the command line has, is the answer, and a Decide
// that says force where none is allowed does not force.
func TestEngineSynchronousDecide(t *testing.T) {
	u := newUninstallRun(t, true, 0)
	u.app.Stays, u.app.NoForce = 3, true
	var mu sync.Mutex
	var asked []executor.Pending
	o := u.opts(true)
	o.Decide = func(_ context.Context, p executor.Pending) executor.Decision {
		mu.Lock()
		asked = append(asked, p)
		mu.Unlock()
		return executor.DecisionForce
	}
	res, _, err := u.exec(u.planQuit(true), false, o)
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	if len(asked) != 1 || asked[0].ForceOK || !asked[0].MainRunning {
		t.Errorf("asked %+v", asked)
	}
	mu.Unlock()
	for _, r := range res {
		if r.State != executor.Skipped {
			t.Errorf("%+v", r)
		}
	}
	if strings.Contains(strings.Join(u.sim.Log(), "|"), "force") {
		t.Errorf("the system was asked %v", u.sim.Log())
	}
}

// With job control always wired, a launch agent never moves while its job is
// loaded and cannot be stopped, and never without a look at the jobs.
func TestEngineLaunchAgentIsNotMovedBeforeItsJobIsStopped(t *testing.T) {
	sim := NewUninstallSim(t)
	r := newAppRun(t)
	app := sim.AddApp("Acme Foo", "com.acme.foo", r.bundlePath, false)
	agent := filepath.Join(r.home, "Library/LaunchAgents/com.acme.foo.plist")
	put(t, agent, "<plist/>")
	job := sim.AddJob(app, "com.acme.foo", true)
	job.Plist = agent
	sess, err := r.e.Scan(context.Background(), []string{"applications"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var id string
	for _, it := range sess.Items() {
		if it.Part == "launch-agent" {
			id = it.ID
		}
	}
	if id == "" {
		t.Fatal("no launch-agent part")
	}
	// The bundle is not in the plan: with it, the bundle would move first (rule 10)
	// and the second run below would have no bundle left to plan.
	run := func(failStop bool) (executor.Result, bool) {
		job.FailStop, job.Loaded = failStop, true
		put(t, agent, "<plist/>")
		p, err := r.e.Plan(plan.Request{Session: sess.ID(), Items: []string{id}})
		if err != nil {
			t.Fatal(err)
		}
		var got executor.Result
		if _, err := r.e.Execute(context.Background(), p.ID, false, func(x executor.Result) {
			if x.ItemID == id {
				got = x
			}
		}); err != nil {
			t.Fatal(err)
		}
		_, statErr := os.Lstat(agent)
		return got, statErr == nil
	}
	// The stop fails: the plist stays.
	res, stays := run(true)
	if res.State != executor.Skipped || res.Reason != executor.ReasonJobNotStopped || !stays {
		t.Errorf("failed stop: %+v, plist there %v", res, stays)
	}
	// The stop works: the job is stopped, and then the plist moves.
	sim.Asked = nil
	res, stays = run(false)
	if res.State != executor.Trashed || stays || len(sim.Log()) == 0 || sim.Log()[0] != "stop com.acme.foo" {
		t.Errorf("stop: %+v, plist there %v, asked %v", res, stays, sim.Log())
	}
}

// The jobs the engine reads for an app, the quit set and the permissions all come
// from the controls, and a plan made without any of the new fields is the plan of
// before: no quits, no settings, nothing marked.
func TestEnginePlanWithoutTheNewFieldsIsUnchanged(t *testing.T) {
	u := newUninstallRun(t, false, 0)
	p, err := u.e.Plan(plan.Request{Session: u.sess.ID(), Items: u.items()})
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Quits) != 0 || len(p.Settings) != 0 || len(p.QuitApps) != 0 || len(p.SettingsApps) != 0 {
		t.Errorf("%+v", p)
	}
	for _, a := range p.Accepted {
		if a.NeedsQuit {
			t.Errorf("%+v", a)
		}
	}
	if _, err := u.e.Plan(plan.Request{Session: u.sess.ID(), Items: u.items(), QuitApps: []string{"nobody"}}); !errors.Is(err, plan.ErrQuitNeedsBundle) {
		t.Errorf("quit_apps without a bundle: %v", err)
	}
}

// The permissions list and the reset of one app that stays installed: a dry run
// first, nothing asked of the system, then the real reset.
func TestEnginePermissionsSnapshotAndReset(t *testing.T) {
	u := newUninstallRun(t, false, 0)
	snap, err := u.e.PermissionsSnapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	key := snap.Apps[0].Key
	dry, err := u.e.PermissionsReset(context.Background(), snap.ID, key, []string{"kTCCServiceCamera"}, true)
	if err != nil || dry.State != perms.ResetDone || !dry.DryRun || dry.Items[0].Would != "tccutil reset Camera com.acme.foo" {
		t.Fatalf("%+v %v", dry, err)
	}
	if len(u.sim.Log()) != 0 {
		t.Errorf("a dry run asked the system: %v", u.sim.Log())
	}
	real, err := u.e.PermissionsReset(context.Background(), snap.ID, key, []string{"kTCCServiceCamera"}, false)
	if err != nil || real.Items[0].Verified != records.VerifiedGone || strings.Join(u.sim.Log(), "|") != "reset Camera com.acme.foo" {
		t.Fatalf("%+v %v %v", real, err, u.sim.Log())
	}
	var perm int
	u.e.Records().ReadEntries(func(e records.Entry) error {
		if e.Permission != nil {
			perm++
		}
		return nil
	})
	if perm != 2 {
		t.Errorf("%d permission lines, want asked and done", perm)
	}
	if _, err := u.e.PermissionsReset(context.Background(), "unknown", key, []string{"kTCCServiceCamera"}, true); !errors.Is(err, ErrUnknownPermissions) {
		t.Errorf("an unknown list: %v", err)
	}
	if _, err := u.e.PermissionsReset(context.Background(), snap.ID, "nobody", []string{"kTCCServiceCamera"}, true); !errors.Is(err, ErrUnknownApp) {
		t.Errorf("an unknown app: %v", err)
	}
}

// The plan reads the running set, the jobs and the permissions once each per
// plan, from the controls.
func TestEnginePlanReadsTheControls(t *testing.T) {
	u := newUninstallRun(t, true, 0)
	u.sim.AddJob(u.app, "com.acme.foo.helper", true)
	p := u.planQuit(true)
	if len(p.Quits) != 1 || len(p.Quits[0].Jobs) != 1 || p.Quits[0].Jobs[0].Label != "com.acme.foo.helper" || len(p.Quits[0].Ask) != 1 {
		t.Errorf("%+v", p.Quits)
	}
	if len(p.Settings) != 1 || len(p.Settings[0].Reset) != 1 || p.Settings[0].Reset[0].Key != "kTCCServiceCamera" {
		t.Errorf("%+v", p.Settings)
	}
	if len(u.sim.Log()) != 0 {
		t.Errorf("planning asked the system to act: %v", u.sim.Log())
	}
	_ = scanner.Item{}
}

// The real planner and the real executor with a root step like serve's (fixes 0.2.1,
// rule 10): the step runs once, in the middle of the run; with "moved" the parts and
// the settings of the app go after it, with "not moved" the parts are refused as
// app-stays, the permissions are left alone and the bundle is never touched here.
func TestRealRunWithTheRootStep(t *testing.T) {
	for _, moved := range []bool{true, false} {
		name := "not moved"
		if moved {
			name = "moved"
		}
		t.Run(name, func(t *testing.T) {
			u := newUninstallRun(t, false, 0)
			var b scanner.Item
			for _, it := range u.sess.Items() {
				if it.ID == u.bundle {
					b = it
				}
			}
			p, err := u.e.Plan(plan.Request{Session: u.sess.ID(), Items: u.items(), QuitApps: []string{u.key}, SettingsApps: []string{u.key},
				RootApps: []plan.RootApp{{AppKey: u.key, Path: b.Path, Identity: b.Identity}}})
			if err != nil {
				t.Fatal(err)
			}
			if len(p.RootApps) != 1 || len(p.Accepted) != 3 {
				t.Fatalf("root apps %d accepted %d rejected %+v", len(p.RootApps), len(p.Accepted), p.Rejected)
			}
			calls := 0
			var sawLog []string
			o := u.opts(true)
			o.RootStep = func(_ context.Context, reps []executor.RootAppReport) map[string]bool {
				calls++
				sawLog = append([]string(nil), u.sim.Log()...)
				if len(reps) != 1 || !reps[0].Ready {
					t.Errorf("reports %+v", reps)
				}
				if moved {
					return map[string]bool{u.key: true}
				}
				return nil
			}
			var sets []executor.SettingsReport
			o.OnSettings = func(s executor.SettingsReport) { sets = append(sets, s) }
			res, out, err := u.exec(p, false, o)
			if err != nil {
				t.Fatal(err)
			}
			if calls != 1 {
				t.Errorf("the root step ran %d times", calls)
			}
			if len(sawLog) != 0 {
				t.Errorf("the system was asked before the root step: %v", sawLog)
			}
			if _, err := os.Lstat(u.bundlePath); err != nil {
				t.Error("the executor moved the bundle of a root app")
			}
			for _, r := range res {
				switch {
				case r.ItemID == u.bundle:
					t.Errorf("a result for the bundle of a root app: %+v", r)
				case moved && r.State != executor.Trashed:
					t.Errorf("moved: %+v", r)
				case !moved && (r.State != executor.Skipped || r.Reason != executor.ReasonAppStays):
					t.Errorf("not moved: %+v", r)
				}
			}
			reset := strings.Contains(strings.Join(u.sim.Log(), "|"), "reset Camera")
			if reset != moved || (moved && out.Summary.Settings != 1) || (!moved && out.Summary.Settings != 0) {
				t.Errorf("reset %v, summary %+v, log %v", reset, out.Summary, u.sim.Log())
			}
			if len(sets) != 1 || (moved && len(sets[0].Resets) != 1) || (!moved && len(sets[0].Resets) != 0) {
				t.Errorf("settings reports %+v", sets)
			}
		})
	}
}
