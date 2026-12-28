//go:build preentest

package main

import (
	"context"
	"io"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/engine"
	"github.com/iRavenIO/preen/core/executor"
	"github.com/iRavenIO/preen/core/memory"
	"github.com/iRavenIO/preen/core/scanner"
)

// twoApps is the world of uninstallWorld with a second app, Beta Bar, that
// runs as well. Both ignore the request to quit.
func twoApps(t *testing.T) (*macWorld, *engine.SimApp) {
	t.Helper()
	w := uninstallWorld(t, true)
	putText(t, filepath.Join(w.root, "Beta Bar.app", "Contents", "Info.plist"), plistFor("com.beta.bar", "Beta Bar"))
	putText(t, filepath.Join(w.home, "Library/Caches/com.beta.bar/c"), "cache")
	beta := w.sim.AddApp("Beta Bar", "com.beta.bar", filepath.Join(w.root, "Beta Bar.app"), true)
	w.running["com.beta.bar"] = "Beta Bar"
	w.app.Stays, beta.Stays = 5, 5
	return w, beta
}

// A pipe that the test feeds, so that a question can run out of time. Closing
// it ends every read.
func feed(t *testing.T) *io.PipeWriter {
	t.Helper()
	pr, pw := io.Pipe()
	t.Cleanup(func() { pw.Close(); pr.Close() })
	feedReader = pr
	return pw
}

var feedReader io.Reader

// spentWindows is the timer of questions whose time is up as soon as they are
// asked, so that no test waits on the clock. The window of the run is a minute:
// a question ends a little before it, and only by its own timer within a test.
type spentWindows struct{ left []time.Duration }

func (s *spentWindows) timer(d time.Duration) <-chan time.Time {
	s.left = append(s.left, d)
	c := make(chan time.Time, 1)
	c <- time.Time{}
	return c
}

func (s *spentWindows) check(t *testing.T) {
	t.Helper()
	if len(s.left) != 2 {
		t.Fatalf("%d questions had a timer of their own, want 2", len(s.left))
	}
	for _, d := range s.left {
		if d < 50*time.Second || d >= time.Minute {
			t.Errorf("a question waits %v of a window of a minute", d)
		}
	}
}

// Two apps that both stay, and nobody answers: each question ends with its own
// window, says so, and neither reads the terminal at the same time as the
// other. Run with -race.
func TestCleanQuitTwoAppsStayAndNobodyAnswers(t *testing.T) {
	w, beta := twoApps(t)
	t.Cleanup(engine.SetDecisionWaitForTest(time.Minute))
	feed(t)
	var windows spentWindows
	r := w.cmd(opts{terminal: true, reader: feedReader, window: windows.timer}, "clean", cleanAcme, "--app", "Acme Foo", "--app", "Beta Bar", "--apply", "--quit", "--yes")
	windows.check(t)
	if n := strings.Count(r.err, "no answer in"); n != 2 {
		t.Errorf("%d timeouts said, want 2:\n%s", n, r.err)
	}
	if !strings.Contains(r.err, "no answer within") {
		t.Errorf("the question does not state its limit:\n%s", r.err)
	}
	if !w.bundleThere() || !exists(beta.Path) || strings.Contains(w.asked(), "force") {
		t.Errorf("something was removed or forced: %v", w.sim.Log())
	}
	if strings.Count(r.stdout, "was not quit (owner-running") != 2 {
		t.Errorf("each app should be reported as not quit:\n%s", r.stdout)
	}
}

// A fake clock that the test sets, and a decider app fed by a pipe. The
// questions are asked straight to decideQuit with short real windows; nothing
// sleeps for the arming delay.
type testClock struct {
	mu    sync.Mutex
	t     time.Time
	calls int
}

func (c *testClock) now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); c.calls++; return c.t }
func (c *testClock) set(d time.Duration) {
	c.mu.Lock()
	c.t = time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC).Add(d)
	c.mu.Unlock()
}

// typeAt sets the clock and types a line, then waits until the read of that line
// has been stamped, so that the next change of the clock cannot reach it.
func (w *askWorld) typeAt(d time.Duration, line string) {
	w.clk.set(d)
	w.clk.mu.Lock()
	n := w.clk.calls
	w.clk.mu.Unlock()
	io.WriteString(w.pw, line)
	for {
		w.clk.mu.Lock()
		c := w.clk.calls
		w.clk.mu.Unlock()
		if c > n {
			return
		}
		runtime.Gosched()
	}
}

type askWorld struct {
	a   *app
	clk *testClock
	pw  *io.PipeWriter
	err *syncBuilder
}

type syncBuilder struct {
	mu sync.Mutex
	sb strings.Builder
}

func (b *syncBuilder) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.sb.Write(p)
}
func (b *syncBuilder) String() string { b.mu.Lock(); defer b.mu.Unlock(); return b.sb.String() }

func newAskWorld(t *testing.T) *askWorld {
	t.Helper()
	pr, pw := io.Pipe()
	t.Cleanup(func() { pw.Close(); pr.Close() })
	w := &askWorld{clk: &testClock{}, pw: pw, err: &syncBuilder{}}
	w.clk.set(0)
	w.a = newApp(pr, io.Discard, w.err)
	w.a.isTerminal = func(io.Reader) bool { return true }
	w.a.clock = w.clk.now
	return w
}

// ask runs one question with a window of the given length and returns its
// decision once it ends. before runs after the prompt is on screen.
func (w *askWorld) ask(t *testing.T, name string, window time.Duration, before func()) executor.Decision {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), window)
	defer cancel()
	got := make(chan executor.Decision, 1)
	go func() {
		got <- w.a.decideQuit(ctx, executor.Pending{Name: name, ForceOK: true, TryAgainLeft: true})
	}()
	if before != nil {
		// The prompt is written first: wait for it, then act.
		deadline := time.After(5 * time.Second)
		for !strings.Contains(w.err.String(), "press Enter to skip") || strings.Count(w.err.String(), name+" did not quit") < 1 {
			select {
			case <-deadline:
				t.Fatal("no prompt")
			case <-time.After(2 * time.Millisecond):
			}
		}
		before()
	}
	select {
	case d := <-got:
		return d
	case <-time.After(10 * time.Second):
		t.Fatal("the question did not end")
	}
	return ""
}

// A line that arrives before the arming delay is dropped, with one notice, and
// does not decide; the same word typed after the delay does.
func TestAnswerBeforeTheArmingDelayIsIgnored(t *testing.T) {
	w := newAskWorld(t)
	d := w.ask(t, "Acme Foo", 5*time.Second, func() {
		w.typeAt(500*time.Millisecond, "force\n") // 0.5 s after the prompt
		w.typeAt(600*time.Millisecond, "force\n")
		w.typeAt(2*time.Second, "force\n")
	})
	if d != executor.DecisionForce {
		t.Errorf("the armed answer was not taken: %q", d)
	}
	if n := strings.Count(w.err.String(), "that answer came too early and was ignored; type it again"); n != 1 {
		t.Errorf("the notice was said %d times:\n%s", n, w.err.String())
	}
}

// An answer that arrives too early never decides anything: with nothing typed
// after it, the question ends in a skip.
func TestAnswerTooEarlyDoesNotDecide(t *testing.T) {
	w := newAskWorld(t)
	d := w.ask(t, "Acme Foo", 300*time.Millisecond, func() {
		w.typeAt(100*time.Millisecond, "force\n")
	})
	if d != executor.DecisionSkip {
		t.Errorf("decision %q", d)
	}
}

// After a question ran out of time, the next one takes Force Quit only with
// the app's name. A line read for the first question, arriving before the
// second one is armed, decides nothing.
func TestForceAfterATimeoutNeedsTheName(t *testing.T) {
	w := newAskWorld(t)
	// First question: nobody answers.
	w.a.windowTimer = func(time.Duration) <-chan time.Time {
		c := make(chan time.Time, 1)
		c <- time.Time{}
		return c
	}
	d := w.ask(t, "Acme Foo", time.Minute, nil)
	w.a.windowTimer = nil
	if d != executor.DecisionSkip {
		t.Fatalf("first: %q", d)
	}
	if !strings.Contains(w.err.String(), "no answer in") {
		t.Fatalf("the timeout was not said:\n%s", w.err.String())
	}
	// The second question is shown at time 10 s. A slow "force" for the first
	// app arrives at 10.2 s: dropped. Plain "force" at 12 s is not enough. With
	// the name it decides.
	w.clk.set(10 * time.Second)
	d = w.ask(t, "Beta Bar", 5*time.Second, func() {
		w.typeAt(10*time.Second+200*time.Millisecond, "force\n")
		w.typeAt(12*time.Second, "force\n")
		w.typeAt(14*time.Second, "force Beta Bar\n")
	})
	out := w.err.String()
	if d != executor.DecisionForce {
		t.Errorf("decision %q\n%s", d, out)
	}
	for _, want := range []string{"type force Beta Bar to Force Quit it", "type: force Beta Bar", "came too early"} {
		if !strings.Contains(out, want) {
			t.Errorf("the prompt lacks %q:\n%s", want, out)
		}
	}
}

// When the window of the run ends before the question's own timer, nothing more
// is written, and the next question still wants the name.
func TestAMissedDeadlineAlsoNeedsTheName(t *testing.T) {
	w := newAskWorld(t)
	w.a.windowTimer = func(time.Duration) <-chan time.Time { return nil }
	if d := w.ask(t, "Acme Foo", 100*time.Millisecond, nil); d != executor.DecisionSkip {
		t.Fatalf("decision %q", d)
	}
	if strings.Contains(w.err.String(), "no answer in") {
		t.Errorf("the question wrote after its window:\n%s", w.err.String())
	}
	if !w.a.quitTimedOut {
		t.Error("the next question would take force without the name")
	}
}

// Nothing typed: every app that stayed is skipped, each with its notice.
func TestNothingTypedSkipsBothApps(t *testing.T) {
	w, beta := twoApps(t)
	t.Cleanup(engine.SetDecisionWaitForTest(time.Minute))
	feed(t)
	var windows spentWindows
	r := w.cmd(opts{terminal: true, reader: feedReader, window: windows.timer}, "clean", cleanAcme, "--app", "Acme Foo", "--app", "Beta Bar", "--apply", "--quit", "--yes")
	windows.check(t)
	if strings.Count(r.err, "no answer in") != 2 || strings.Contains(w.asked(), "force") || !w.bundleThere() || !exists(beta.Path) {
		t.Errorf("%v\n%s", w.sim.Log(), r.err)
	}
}

// decideQuit gives up when its context ends, whatever stdin does. Its own
// timer and the context are never left to race: each case lets only one end it.
func TestDecideQuitEndsWithItsContext(t *testing.T) {
	spent := func(time.Duration) <-chan time.Time {
		c := make(chan time.Time, 1)
		c <- time.Time{}
		return c
	}
	never := func(time.Duration) <-chan time.Time { return nil }
	for _, tc := range []struct {
		name     string
		deadline time.Duration
		cancel   bool
		timer    func(time.Duration) <-chan time.Time
		said     bool
		timedOut bool
	}{
		{name: "the window runs out", deadline: time.Minute, timer: spent, said: true, timedOut: true},
		{name: "the context is cancelled", deadline: time.Minute, cancel: true, timer: never},
		{name: "the deadline has passed", deadline: -time.Second, timer: never, timedOut: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out, errb strings.Builder
			a := newApp(blockedReader{}, &out, &errb)
			a.isTerminal = func(io.Reader) bool { return true }
			a.windowTimer = tc.timer
			ctx, cancel := context.WithTimeout(context.Background(), tc.deadline)
			defer cancel()
			if tc.cancel {
				cancel()
			}
			got := make(chan executor.Decision, 1)
			go func() {
				got <- a.decideQuit(ctx, executor.Pending{Name: "Acme Foo", ForceOK: true, TryAgainLeft: true})
			}()
			select {
			case d := <-got:
				if d != executor.DecisionSkip {
					t.Errorf("decision %q", d)
				}
			case <-time.After(time.Minute):
				t.Fatal("decideQuit did not end with its context")
			}
			if said := strings.Contains(errb.String(), "no answer in"); said != tc.said {
				t.Errorf("the timeout said: %v, want %v: %q", said, tc.said, errb.String())
			}
			if a.quitTimedOut != tc.timedOut {
				t.Errorf("quitTimedOut = %v, want %v", a.quitTimedOut, tc.timedOut)
			}
		})
	}
}

type blockedReader struct{}

func (blockedReader) Read([]byte) (int, error) { select {} }

// The yes to quit names the reset of the permissions; a run that asks no yes
// says it on stderr; an unreadable list says all that macOS holds.
func TestCleanNamesThePermissionResetBeforeARealRun(t *testing.T) {
	w := uninstallWorld(t, true)
	r := w.cmd(opts{terminal: true, stdin: "n\n"}, "clean", cleanAcme, "--app", "Acme Foo", "--apply", "--quit")
	if !strings.Contains(r.err, "It will also reset the permissions of the apps it removes (Acme Foo: Camera, Screen recording)") {
		t.Errorf("the quit question does not name the reset:\n%s", r.err)
	}
	w = uninstallWorld(t, false)
	r = w.cmd(opts{}, "clean", cleanAcme, "--app", "Acme Foo", "--apply")
	if !strings.Contains(r.err, "It will also reset the permissions of the apps it removes (Acme Foo: Camera, Screen recording)") {
		t.Errorf("a run with no quit says nothing of the reset:\n%s", r.err)
	}
	r = w.cmd(opts{}, "clean", cleanAcme, "--app", "Acme Foo", "--apply", "--keep-settings")
	if strings.Contains(r.err, "reset the permissions") {
		t.Errorf("--keep-settings still names a reset:\n%s", r.err)
	}
	// Preen could not read the permissions: the words of every part of Preen.
	w = uninstallWorld(t, true)
	w.sim.Unreadable = true
	r = w.cmd(opts{terminal: true, stdin: "n\n"}, "clean", cleanAcme, "--app", "Acme Foo", "--apply", "--quit")
	if !strings.Contains(r.err, "all permissions macOS holds for com.acme.foo") {
		t.Errorf("an unreadable list is not named:\n%s", r.err)
	}
	// A dry run says "would".
	w = uninstallWorld(t, true)
	w.sim.Unreadable = true
	r = w.cmd(opts{}, "clean", cleanAcme, "--app", "Acme Foo", "--quit")
	if !strings.Contains(r.stdout, "so it would reset all that macOS holds for its id") || strings.Contains(r.stdout, "so it resets") {
		t.Errorf("the dry run does not say would:\n%s", r.stdout)
	}
}

// An app that stays installed because it may not be quit says that none of it
// goes, and with --apply that nothing was run, without a hint to use --reset
// when there is no data that would go.
func TestCleanStayInstalledSaysTheTruth(t *testing.T) {
	w := uninstallWorld(t, true)
	w.app.Refuse = &memory.Refusal{Reason: memory.UninstallRefused, Detail: "Acme Foo is a protected app: quit it yourself"}
	r := w.cmd(opts{}, "clean", cleanAcme, "--app", "Acme Foo", "--quit")
	if !strings.Contains(r.stdout, "Acme Foo would stay installed") || !strings.Contains(r.stdout, "nothing of it would be removed") ||
		strings.Contains(r.stdout, "only its data") {
		t.Errorf("dry run:\n%s", r.stdout)
	}
	r = w.cmd(opts{}, "clean", cleanAcme, "--app", "Acme Foo", "--quit", "--apply", "--yes")
	if r.code != exitUsage || !strings.Contains(r.err, "Acme Foo stays installed") || !strings.Contains(r.err, "nothing was run") ||
		strings.Contains(r.err, "only its data") || strings.Contains(r.err, "use --reset") {
		t.Errorf("apply: exit %d\n%s", r.code, r.err)
	}
	if w.asked() != "" || !w.bundleThere() {
		t.Errorf("something was done: %v", w.sim.Log())
	}
}

// With --json a decline goes to stderr, so that stdout stays one JSON object or
// nothing.
func TestJSONDeclinesLeaveStdoutEmpty(t *testing.T) {
	w := uninstallWorld(t, true)
	r := w.cmd(opts{terminal: true, stdin: "n\n"}, "clean", cleanAcme, "--app", "Acme Foo", "--apply", "--quit", "--json")
	if r.code != exitDeclined || r.stdout != "" || !strings.Contains(r.err, "Nothing was quit or removed.") {
		t.Errorf("clean: exit %d stdout %q stderr %q", r.code, r.stdout, r.err)
	}
	w = uninstallWorld(t, false)
	r = w.cmd(opts{terminal: true, stdin: "n\n"}, "permissions", "reset", "Acme Foo", "--apply", "--json")
	if r.code != exitDeclined || r.stdout != "" || !strings.Contains(r.err, "Nothing was reset.") {
		t.Errorf("permissions reset: exit %d stdout %q stderr %q", r.code, r.stdout, r.err)
	}
	// Without --json the words stay on stdout.
	r = w.cmd(opts{terminal: true, stdin: "n\n"}, "permissions", "reset", "Acme Foo", "--apply")
	if !strings.Contains(r.stdout, "Nothing was reset.") {
		t.Errorf("text mode: %q", r.stdout)
	}
}

// --yes on clean stands for the yes to quit apps and means nothing without
// --apply and --quit.
func TestCleanYesNeedsApplyAndQuit(t *testing.T) {
	w := uninstallWorld(t, true)
	for name, args := range map[string][]string{
		"alone":           {"clean", cleanAcme, "--yes"},
		"apply only":      {"clean", cleanAcme, "--app", "Acme Foo", "--apply", "--yes"},
		"quit only":       {"clean", cleanAcme, "--app", "Acme Foo", "--quit", "--yes"},
		"dry run and app": {"clean", cleanAcme, "--app", "Acme Foo", "--yes"},
	} {
		r := w.cmd(opts{}, args...)
		if r.code != exitUsage || !strings.Contains(r.err, "--yes goes with --apply and --quit") || r.stdout != "" {
			t.Errorf("%s: exit %d %q %q", name, r.code, r.stdout, r.err)
		}
	}
	if w.asked() != "" || !w.bundleThere() {
		t.Errorf("a usage error did something: %v", w.sim.Log())
	}
}

// The never-auto yes is asked for an item whose owner runs when the run quits
// that owner, and not for one whose owner stays.
func TestConfirmAsksNeverAutoItemsOfAppsToQuit(t *testing.T) {
	items := map[string]scanner.Item{
		"a": {ID: "a", Path: "/h/Library/Foo", Risk: catalogue.RiskNeverAuto, Blocked: "owner-running", AppKey: "k1"},
		"b": {ID: "b", Path: "/h/Library/Bar", Risk: catalogue.RiskNeverAuto, Blocked: "owner-running", AppKey: "k2"},
		"c": {ID: "c", Path: "/h/Library/Baz", Risk: catalogue.RiskNeverAuto, Blocked: "protected"},
		"d": {ID: "d", Path: "/h/Library/Qux", Risk: catalogue.RiskNeverAuto, AppKey: "k1"},
	}
	look := func(id string) (scanner.Item, bool) { it, ok := items[id]; return it, ok }
	var errb strings.Builder
	a := newApp(strings.NewReader("y\ny\ny\n"), io.Discard, &errb)
	a.isTerminal = func(io.Reader) bool { return true }
	got := a.confirm(look, []string{"a", "b", "c", "d"}, true, []string{"k1"})
	if !got["a"] || !got["d"] || got["b"] || got["c"] || len(got) != 2 {
		t.Errorf("confirmed %v", got)
	}
	if strings.Contains(errb.String(), "Bar") || strings.Contains(errb.String(), "Baz") {
		t.Errorf("an item that is refused anyway was asked about:\n%s", errb.String())
	}
	// Without the app among those to quit, its blocked item is not asked.
	a = newApp(strings.NewReader("y\ny\ny\n"), io.Discard, &errb)
	a.isTerminal = func(io.Reader) bool { return true }
	if got := a.confirm(look, []string{"a"}, true, nil); len(got) != 0 {
		t.Errorf("confirmed %v", got)
	}
}

// What the jobs of an app that does not run could not be stopped says that the
// app does not run.
func TestQuitTextGoneIncomplete(t *testing.T) {
	got := quitText(jsonQuit{Name: "Acme Foo", State: "gone-incomplete", Detail: "a job stayed"})
	if strings.Contains(got, "quit, but") || !strings.Contains(got, "does not run, but its jobs could not be stopped") {
		t.Errorf("%q", got)
	}
}
