//go:build preentest

package control

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/procs"
)

var ctx = context.Background()

func three() spec {
	return spec{Label: "claude", Exe: "claude", Kids: []spec{{Label: "a", Exe: "tool", Kids: []spec{{Label: "b", Exe: "tool"}}}}}
}

func two() spec { return spec{Label: "claude", Exe: "claude", Kids: []spec{{Label: "a", Exe: "tool"}}} }

func reasons(r Result) map[int]string {
	out := map[int]string{}
	for _, p := range r.Programs {
		out[p.PID] = p.Outcome + " " + p.Reason
	}
	return out
}

func (w *world) wantStopped(p map[string]int, stopped bool, labels ...string) {
	w.t.Helper()
	for _, l := range labels {
		r, ok := w.row(p[l])
		if !ok || r.Stopped != stopped {
			w.t.Errorf("%s: alive %v, stopped %v, want stopped %v", l, ok, r.Stopped, stopped)
		}
	}
}

func TestPauseTreeOfThree(t *testing.T) {
	w := newWorld(t)
	p := w.run(three())
	c := w.control()
	got := signals(t, nil)
	r := c.Pause(ctx, key)
	if r.State != StatePaused || r.Counts.Paused != 3 {
		t.Fatalf("%+v", r)
	}
	w.wantStopped(p, true, "claude", "a", "b")
	if s := got(); len(s) != 3 || s[0].pid != p["claude"] || s[1].pid != p["a"] {
		t.Errorf("not root first: %v", s)
	}
	held, err := c.Held()
	if err != nil || len(held) != 1 || held[0].Alive != 3 {
		t.Fatalf("held %v %v", held, err)
	}
	r = c.Continue(ctx, key)
	if r.State != StateContinued || r.Counts.Continued != 3 || r.NeedsFg {
		t.Fatalf("%+v", r)
	}
	w.wantStopped(p, false, "claude", "a", "b")
	if s := got(); s[3].pid != p["b"] || s[5].pid != p["claude"] {
		t.Errorf("not children first: %v", s[3:])
	}
	if held, _ := c.Held(); len(held) != 0 {
		t.Errorf("still held: %v", held)
	}
}

func TestPauseCatchesNewChildren(t *testing.T) {
	w := newWorld(t)
	p := w.run(spec{Label: "claude", Exe: "claude", Mode: "forker"})
	time.Sleep(100 * time.Millisecond)
	var once sync.Once
	// The agent goes on forking after the first read.
	signals(t, func(sent) { once.Do(func() { time.Sleep(200 * time.Millisecond) }) })
	r := w.control().Pause(ctx, key)
	if r.Incomplete || r.Counts.Paused < 3 {
		t.Fatalf("%+v", r.Counts)
	}
	time.Sleep(100 * time.Millisecond)
	rows, err := w.rows()
	if err != nil {
		t.Fatal(err)
	}
	running := 0
	for _, row := range rows {
		if !row.Zombie && !row.Stopped {
			running++
			t.Logf("runs: %+v; claude %d; counts %+v; programs %+v", row, p["claude"], r.Counts, r.Programs)
		}
	}
	if running != 0 || !w.stopped(p["claude"]) {
		t.Errorf("%d of %d still run", running, len(rows))
	}
}

// A program may stop only some time after its signal. Until then it can start
// others, so the pause is not over.
func TestPauseWaitsUntilTheSignalledHaveStopped(t *testing.T) {
	w := newWorld(t)
	p := w.run(three())
	c := w.control()
	var late func()
	reads := 0
	table := c.Sys.Reads.Table
	c.Sys.Reads.Table = func() ([]procs.Row, error) {
		if late != nil {
			if reads++; reads == 8 {
				late()
			}
		}
		return table()
	}
	t.Cleanup(HookSignalsForTest(func(pid int, start int64, sig unix.Signal) (bool, error) {
		if pid != p["claude"] || sig != unix.SIGSTOP || late != nil {
			return false, nil
		}
		late = func() {
			if err := send(pid, start, sig); err != nil {
				t.Error(err)
			}
		}
		return true, nil
	}))
	if r := c.Pause(ctx, key); r.State != StatePaused || r.Counts.Paused != 3 {
		t.Fatalf("%+v", r)
	}
	w.wantStopped(p, true, "claude", "a", "b")
}

func TestPauseReachesOneThatCutItselfLoose(t *testing.T) {
	w := newWorld(t)
	p := w.run(spec{Label: "claude", Exe: "claude", Kids: []spec{{Label: "mid", Exe: "tool", Mode: "leaves",
		Kids: []spec{{Label: "grand", Exe: "tool"}}}}})
	c := w.watching()
	if err := os.WriteFile(filepath.Join(w.root, "leave"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for until := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if r, ok := w.row(p["grand"]); ok && r.PPID == 1 {
			break
		}
		if time.Now().After(until) {
			t.Fatal("it did not come loose")
		}
	}
	if r := c.Pause(ctx, key); r.Counts.Paused != 2 {
		t.Fatalf("%+v", r)
	}
	w.wantStopped(p, true, "claude", "grand")
}

func TestNumberUsedAgainIsNeverSignalled(t *testing.T) {
	// From the first look, and only from the look right before the signal.
	for _, from := range []int{1, 2} {
		w := newWorld(t)
		p := w.run(two())
		c := w.control()
		look, n := c.Sys.Look, 0
		c.Sys.Look = func(pid int) (info, error) {
			v, err := look(pid)
			if pid == p["a"] {
				if n++; n >= from {
					v.Start++
				}
			}
			return v, err
		}
		got := signals(t, nil)
		c.Pause(ctx, key)
		for _, s := range got() {
			if s.pid == p["a"] {
				t.Errorf("from %d: signalled %v", from, s)
			}
		}
		w.wantStopped(p, false, "a")
		w.wantStopped(p, true, "claude")
	}
}

func TestChangedPathIsNeverSignalled(t *testing.T) {
	w := newWorld(t)
	p := w.run(two())
	c := w.watching()
	path, n := c.Sys.Reads.Path, 0
	c.Sys.Reads.Path = func(pid int, start int64) (string, error) {
		v, err := path(pid, start)
		if pid == p["a"] {
			if n++; n >= 2 {
				v += itoa(n)
			}
		}
		return v, err
	}
	r := c.Pause(ctx, key)
	if r.State != StatePartly || reasons(r)[p["a"]] != "spared changed" {
		t.Fatalf("%+v", r)
	}
	w.wantStopped(p, false, "a")
}

func TestPreenAndItsParentsAreSpared(t *testing.T) {
	w := newWorld(t)
	p := w.run(spec{Label: "claude", Exe: "claude", Kids: []spec{
		{Label: "mid", Exe: "tool", Kids: []spec{{Label: "preen", Exe: "preen", Kids: []spec{{Label: "under", Exe: "tool"}}}}},
		{Label: "other", Exe: "tool"}}})
	c := w.control()
	c.Sys.Self = p["preen"]
	r := c.Pause(ctx, key)
	got := reasons(r)
	for _, l := range []string{"claude", "mid", "preen", "under"} {
		if got[p[l]] != "spared preen" {
			t.Errorf("%s: %q", l, got[p[l]])
		}
		w.wantStopped(p, false, l)
	}
	w.wantStopped(p, true, "other")
	if r.State != StatePartly {
		t.Errorf("%s", r.State)
	}
}

func TestAppsAndTmuxAreSpared(t *testing.T) {
	w := newWorld(t)
	kid := func(l, exe string) spec { return spec{Label: l, Exe: exe} }
	s := spec{Label: "claude", Exe: "claude", Kids: []spec{
		{Label: "app", Exe: "Foo.app/Contents/MacOS/app", Kids: []spec{kid("appkid", "tool")}},
		{Label: "tmux", Exe: "tmux", Kids: []spec{kid("tmuxkid", "tool")}},
		kid("screen", "screen"), kid("zellij", "zellij"), kid("plain", "tool")}}
	p := w.run(s)
	got := reasons(w.control().Pause(ctx, key))
	for l, want := range map[string]string{"app": "app", "appkid": "app", "tmux": "terminal", "tmuxkid": "terminal",
		"screen": "terminal", "zellij": "terminal"} {
		if got[p[l]] != "spared "+want {
			t.Errorf("%s: %q", l, got[p[l]])
		}
		w.wantStopped(p, false, l)
	}
	w.wantStopped(p, true, "claude", "plain")

	// A helper inside the agent's own bundle is part of the agent.
	w = newWorld(t)
	p = w.run(spec{Label: "claude", Exe: "Own.app/Contents/MacOS/claude",
		Kids: []spec{kid("helper", "Own.app/Contents/Helpers/helper")}})
	if r := w.control().Pause(ctx, key); r.Counts.Paused != 2 {
		t.Errorf("own bundle: %+v", r)
	}
}

func TestSharedSessionIsRefused(t *testing.T) {
	for name, more := range map[string]func(*world){
		"two sessions": func(w *world) { w.session("s2"); w.run(two()) },
		"two processes": func(w *world) {
			w.run(two())
			w.run(two())
		},
	} {
		w := newWorld(t)
		more(w)
		got := signals(t, nil)
		r := w.control().Pause(ctx, key)
		if r.State != StateRefused || r.Reason != ReasonShared || len(got()) != 0 {
			t.Errorf("%s: %+v, signals %v", name, r, got())
		}
	}
}

func TestAlreadyStoppedIsLeftAlone(t *testing.T) {
	w := newWorld(t)
	p := w.run(two())
	w.signalOwn(p["a"], syscall.SIGSTOP)
	time.Sleep(50 * time.Millisecond)
	c := w.control()
	got := signals(t, nil)
	c.Pause(ctx, key)
	c.Continue(ctx, key)
	for _, s := range got() {
		if s.pid == p["a"] {
			t.Errorf("signalled %v", s)
		}
	}
	w.wantStopped(p, true, "a")
	w.wantStopped(p, false, "claude")
}

func TestContinueOnlyWhatPreenPaused(t *testing.T) {
	w := newWorld(t)
	p := w.run(two())
	w.signalOwn(p["a"], syscall.SIGSTOP)
	time.Sleep(50 * time.Millisecond)
	got := signals(t, nil)
	r := w.control().Continue(ctx, key)
	if r.State != StateRefused || r.Reason != ReasonNotRunning || len(got()) != 0 {
		t.Fatalf("%+v %v", r, got())
	}
	w.wantStopped(p, true, "a")
}

// A terminal made with the system's own calls: the leader of its session stays
// in front and starts the agent in a group of its own, so that the agent is a
// background job of the terminal.
func TestContinueInATerminalNeedsFg(t *testing.T) {
	m, err := unix.Open("/dev/ptmx", unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Skipf("no pty: %v", err)
	}
	defer unix.Close(m)
	name := make([]byte, 128)
	for _, req := range []uint{unix.TIOCPTYGRANT, unix.TIOCPTYUNLK} {
		if err := unix.IoctlSetInt(m, req, 0); err != nil {
			t.Skipf("no pty: %v", err)
		}
	}
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, uintptr(m), unix.TIOCPTYGNAME, uintptr(unsafePtr(&name[0]))); e != 0 {
		t.Skipf("no pty: %v", e)
	}
	tty, err := os.OpenFile(strings.TrimRight(string(name), "\x00"), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Skipf("no pty: %v", err)
	}
	defer tty.Close()
	w := newWorld(t)
	p := w.runWith(spec{Label: "shell", Exe: "shell", Kids: []spec{{Label: "claude", Exe: "claude", Group: true}}},
		&syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}, tty)
	c := w.control()
	if r := c.Pause(ctx, key); r.Counts.Paused != 1 {
		t.Fatalf("%+v", r)
	}
	r := c.Continue(ctx, key)
	if r.State != StateContinued || !r.NeedsFg {
		t.Fatalf("%+v", r)
	}
	w.wantStopped(p, false, "claude")
}

func stopTree() spec {
	return spec{Label: "claude", Exe: "claude", Kids: []spec{
		{Label: "polite", Exe: "tool"}, {Label: "stubborn", Exe: "tool", Mode: "ignoreterm"}}}
}

func (w *world) wantGone(p map[string]int) {
	w.t.Helper()
	for l, pid := range p {
		if r, ok := w.row(pid); ok {
			w.t.Errorf("%s lives, stopped %v", l, r.Stopped)
		}
	}
}

func TestStopAsksThenForces(t *testing.T) {
	w := newWorld(t)
	p := w.run(stopTree())
	got := signals(t, nil)
	r := w.control().Stop(ctx, key)
	if r.State != StateStopped || r.Counts.Ended != 2 || r.Counts.Forced != 1 {
		t.Fatalf("%+v", r)
	}
	if reasons(r)[p["stubborn"]] != "forced " {
		t.Errorf("%v", reasons(r))
	}
	for _, s := range got() {
		if s.sig == unix.SIGKILL && s.pid != p["stubborn"] {
			t.Errorf("forced %d", s.pid)
		}
	}
	w.wantGone(p)
}

func TestStopOfAPausedSession(t *testing.T) {
	w := newWorld(t)
	p := w.run(two())
	if r := w.control().Pause(ctx, key); r.Counts.Paused != 2 {
		t.Fatalf("%+v", r)
	}
	// Another engine, as after a restart, with the log off.
	if err := w.st.SetSetting(false, ""); err != nil {
		_ = w.st.SetSetting(false, "everything")
	}
	r := w.control().Stop(ctx, key)
	if r.State != StateStopped || r.Counts.Ended+r.Counts.Forced != 2 {
		t.Fatalf("%+v", r)
	}
	w.wantGone(p)
}

func TestStopLeavesNothingFrozen(t *testing.T) {
	w := newWorld(t)
	p := w.run(stopTree())
	cancelled, cancel := context.WithCancel(ctx)
	defer cancel()
	signals(t, func(s sent) {
		if s.sig == unix.SIGTERM {
			cancel()
		}
	})
	c := w.control()
	c.Stop(cancelled, key)
	w.wantGone(p)
	if held, _ := c.Held(); len(held) != 0 {
		t.Errorf("held %v", held)
	}
}

func TestNoteSurvivesACrash(t *testing.T) {
	w := newWorld(t)
	p := w.run(two())
	w.control().Pause(ctx, key)
	after := w.control()
	held, err := after.Held()
	if err != nil || len(held) != 1 || held[0].Alive != 2 || held[0].Session != "s1" {
		t.Fatalf("%v %v", held, err)
	}
	if r := after.Continue(ctx, key); r.Counts.Continued != 2 {
		t.Fatalf("%+v", r)
	}
	w.wantStopped(p, false, "claude", "a")
}

func TestNoteDamagedOrForged(t *testing.T) {
	w := newWorld(t)
	p := w.run(two())
	c := w.control()
	note := filepath.Join(w.root, "home", "support", noteName)
	at, _ := startOf(p["a"])
	entryOf := func(pid int, start int64, path string) string {
		return `{"version":1,"entries":[{"agent":"Claude Code","session":"s1","pid":` + itoa(pid) + `,"start":` +
			itoa(int(start)) + `,"path":"` + path + `","depth":1,"time":"2026-01-01T00:00:00Z"}]}`
	}
	got := signals(t, nil)
	good := entryOf(p["a"], at, filepath.Join(w.root, "tool"))
	for name, text := range map[string]string{
		"garbage": "{", "pid one": entryOf(1, at, "/sbin/launchd"), "unknown field": `{"version":1,"signal":9}`,
		"two values": good + good, "too big": good + strings.Repeat(" ", maxNote), "relative": entryOf(p["a"], at, "tool"),
	} {
		if err := os.WriteFile(note, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := c.Held(); !errors.Is(err, ErrDamaged) {
			t.Errorf("%s: %v", name, err)
		}
		if r := c.Continue(ctx, key); r.State != StateRefused || !r.Damaged {
			t.Errorf("%s: %+v", name, r)
		}
	}
	// A link is not followed.
	real := note + ".real"
	if err := os.WriteFile(real, []byte(good), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(note)
	if err := os.Symlink(real, note); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Held(); !errors.Is(err, ErrDamaged) {
		t.Errorf("link: %v", err)
	}
	_ = os.Remove(note)
	// Forged notes: a running process, and a frozen one with another start.
	forged := func(text string) {
		if err := os.WriteFile(note, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		c.Continue(ctx, key)
	}
	forged(good)
	w.signalOwn(p["a"], syscall.SIGSTOP)
	time.Sleep(50 * time.Millisecond)
	forged(entryOf(p["a"], at+1, filepath.Join(w.root, "tool")))
	if len(got()) != 0 {
		t.Errorf("signals %v", got())
	}
	w.wantStopped(p, true, "a")
}

func TestNoteIsWrittenBeforeTheSignal(t *testing.T) {
	w := newWorld(t)
	w.run(three())
	note := filepath.Join(w.root, "home", "support", noteName)
	n := 0
	signals(t, func(s sent) {
		n++
		b, _ := os.ReadFile(note)
		if !strings.Contains(string(b), `"pid":`+itoa(s.pid)+",") {
			t.Errorf("%d was signalled before it was noted", s.pid)
		}
		if st, err := os.Stat(note); err == nil && st.Mode().Perm() != 0o600 {
			t.Errorf("mode %v", st.Mode())
		}
	})
	w.control().Pause(ctx, key)
	if n != 3 {
		t.Errorf("%d signals", n)
	}
}

func TestTwoEnginesOneActs(t *testing.T) {
	w := newWorld(t)
	w.run(two())
	at, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	signals(t, func(sent) { once.Do(func() { close(at); <-release }) })
	done := make(chan Result)
	go func() { done <- w.control().Pause(ctx, key) }()
	select {
	case <-at:
	case r := <-done:
		t.Fatalf("nothing was signalled: %+v", r)
	}
	if r := w.control().Pause(ctx, key); r.State != StateRefused || r.Reason != ReasonBusy {
		t.Errorf("%+v", r)
	}
	close(release)
	if r := <-done; r.State != StatePaused {
		t.Errorf("%+v", r)
	}
}

// Signal 0 reaches nobody, so this is safe even if the seam failed.
func TestSignalSeamRefusesStrangers(t *testing.T) {
	refuses := func(name string, pid int, start int64) {
		defer func() {
			if recover() == nil {
				t.Errorf("%s was let through", name)
			}
		}()
		_ = send(pid, start, 0)
	}
	parent, _ := startOf(os.Getppid())
	self, _ := startOf(os.Getpid())
	refuses("the parent", os.Getppid(), parent)
	refuses("itself", os.Getpid(), self)
	refuses("number 1", 1, 1)
	w := newWorld(t)
	p := w.run(two())
	at, _ := startOf(p["a"])
	refuses("another start", p["a"], at+1)
}

func TestPauseCatchesAChildThatExecs(t *testing.T) {
	// The path differs between the list and the look before the signal.
	w := newWorld(t)
	p := w.run(two())
	c := w.watching()
	path, n := c.Sys.Reads.Path, 0
	c.Sys.Reads.Path = func(pid int, start int64) (string, error) {
		v, err := path(pid, start)
		if pid == p["a"] {
			if n++; n >= 2 {
				v += "-new"
			}
		}
		return v, err
	}
	if r := c.Pause(ctx, key); r.State != StatePaused || r.Counts.Paused != 2 {
		t.Fatalf("injected: %+v", r)
	}
	w.wantStopped(p, true, "a")
	note, _ := os.ReadFile(filepath.Join(w.root, "home", "support", noteName))
	if !strings.Contains(string(note), "tool-new") {
		t.Errorf("the note keeps the old path: %s", note)
	}

	// A real child that becomes another program after it was listed.
	w = newWorld(t)
	w.copyExe("other")
	p = w.run(spec{Label: "claude", Exe: "claude", Kids: []spec{{Label: "a", Exe: "tool", Mode: "execs"}}})
	var once sync.Once
	signals(t, func(sent) {
		once.Do(func() {
			if err := os.WriteFile(filepath.Join(w.root, "exec"), nil, 0o600); err != nil {
				t.Error(err)
			}
			for until := time.Now().Add(10 * time.Second); time.Now().Before(until); time.Sleep(10 * time.Millisecond) {
				if slices.ContainsFunc(w.pids(), func(l pidLine) bool { return l.label == "after" }) {
					return
				}
			}
			t.Error("it did not exec")
		})
	})
	r := w.control().Pause(ctx, key)
	if r.State != StatePaused || reasons(r)[p["a"]] != "paused " {
		t.Fatalf("real: %+v", r)
	}
	w.wantStopped(p, true, "a")
}

// takeFile removes or moves the program file of a running helper.
func takeFile(t *testing.T, w *world, how string) {
	t.Helper()
	p := filepath.Join(w.root, "tool")
	var err error
	if how == "moved" {
		err = os.Rename(p, p+".moved")
	} else {
		err = os.Remove(p)
	}
	if err != nil {
		t.Fatal(err)
	}
}

func TestContinueWhenTheFileIsGone(t *testing.T) {
	for _, how := range []string{"deleted", "moved"} {
		w := newWorld(t)
		p := w.run(two())
		w.control().Pause(ctx, key)
		takeFile(t, w, how)
		c := w.control()
		if held, err := c.Held(); err != nil || len(held) != 1 || held[0].Alive != 2 {
			t.Fatalf("%s: held %v %v", how, held, err)
		}
		if r := c.Continue(ctx, key); r.State != StateContinued || r.Counts.Continued != 2 {
			t.Fatalf("%s: %+v", how, r)
		}
		w.wantStopped(p, false, "claude", "a")
	}
}

func TestStopWhenTheFileIsGone(t *testing.T) {
	for _, how := range []string{"deleted", "moved", "unreadable"} {
		w := newWorld(t)
		p := w.run(two())
		w.control().Pause(ctx, key)
		c := w.control()
		if how == "unreadable" {
			path := c.Sys.Reads.Path
			c.Sys.Reads.Path = func(pid int, start int64) (string, error) {
				if pid == p["a"] {
					return "", errors.New("cannot be read")
				}
				return path(pid, start)
			}
		} else {
			takeFile(t, w, how)
		}
		if r := c.Stop(ctx, key); r.State != StateStopped || r.Counts.Ended+r.Counts.Forced != 2 {
			t.Fatalf("%s: %+v", how, r)
		}
		w.wantGone(p)
	}
}

// A path that reads as another one is refused for every ending signal, also for
// what is in the note.
func TestChangedPathIsNotEnded(t *testing.T) {
	w := newWorld(t)
	p := w.run(two())
	w.control().Pause(ctx, key)
	c := w.control()
	path, n := c.Sys.Reads.Path, 0
	c.Sys.Reads.Path = func(pid int, start int64) (string, error) {
		v, err := path(pid, start)
		if pid == p["a"] {
			n++
			v += itoa(n)
		}
		return v, err
	}
	got := signals(t, nil)
	c.Stop(ctx, key)
	for _, s := range got() {
		if s.pid == p["a"] && s.sig != unix.SIGCONT {
			t.Errorf("signalled %v", s)
		}
	}
	if _, ok := w.row(p["a"]); !ok || w.stopped(p["a"]) {
		t.Errorf("a: alive %v, stopped %v", ok, w.stopped(p["a"]))
	}
}

func TestAncestorsOfRootAreWalked(t *testing.T) {
	// Preen under a process of root under the agent.
	w := newWorld(t)
	p := w.run(two())
	at, _ := startOf(p["claude"])
	c := w.control()
	parent := c.Sys.Parent
	const self, root = 1 << 30, 1<<30 - 1
	c.Sys.Parent = func(pid int) (int, int64, error) {
		switch pid {
		case self:
			return root, at + 2, nil
		case root:
			return p["claude"], at + 1, nil
		}
		return parent(pid)
	}
	if got := reasons(c.Pause(ctx, key)); got[p["claude"]] != "spared preen" {
		t.Errorf("claude: %q", got[p["claude"]])
	}
	w.wantStopped(p, false, "claude")
	w.wantStopped(p, true, "a")
	c.Continue(ctx, key)

	got := signals(t, nil)
	c.Sys.Parent = func(pid int) (int, int64, error) {
		switch pid {
		case self:
			return root, at + 2, nil
		case root:
			return 0, 0, errors.New("cannot be read")
		}
		return parent(pid)
	}
	for _, r := range []Result{c.Pause(ctx, key), c.Stop(ctx, key), c.Plan(ctx, ActionPause, key)} {
		if r.State != StateRefused || r.Reason != ReasonUnknown {
			t.Errorf("%+v", r)
		}
	}
	if len(got()) != 0 {
		t.Errorf("signals %v", got())
	}
}

// A program that answers the first signal by starting another file is the same
// process still, and is ended by force.
func TestProgramThatStartsAnotherFileIsForced(t *testing.T) {
	w := newWorld(t)
	w.copyExe("other")
	p := w.run(spec{Label: "claude", Exe: "claude", Kids: []spec{{Label: "a", Exe: "tool", Mode: "turns"}}})
	r := w.control().Stop(ctx, key)
	if reasons(r)[p["a"]] != "forced " {
		t.Fatalf("%+v", r)
	}
	w.wantGone(map[string]int{"a": p["a"]})
}

// The process was started for one session and works on a newer one, as after
// /clear: nothing is signalled for either.
func TestProcessOfAnOlderSessionIsShared(t *testing.T) {
	const old = "3f2b8c1e-9a4d-4f7b-b1c2-0d9e8f7a6b5c"
	w := newWorld(t)
	w.sessionAt(old, time.Now().Add(-time.Hour))
	s := two()
	s.Args = []string{"--resume", old}
	w.run(s)
	got := signals(t, nil)
	c := w.control()
	for name, r := range map[string]Result{
		"stop the old":  c.Stop(ctx, Key{"Claude Code", old}),
		"pause the old": c.Pause(ctx, Key{"Claude Code", old}),
		"pause the new": c.Pause(ctx, key),
	} {
		if r.State != StateRefused || r.Reason != ReasonShared {
			t.Errorf("%s: %+v", name, r)
		}
	}
	if len(got()) != 0 {
		t.Errorf("signals %v", got())
	}
}
