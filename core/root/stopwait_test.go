//go:build preentest

package root

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"gitlab.com/koushamad/preen/core/launchd"
)

// stepClock is a clock that moves only when the wait sleeps, so that no test
// waits 25 seconds of real time.
type stepClock struct {
	mu      sync.Mutex
	t       time.Time
	sleeps  int
	onSleep func(n int) bool
}

func newStepClock(t *testing.T) *stepClock {
	c := &stepClock{t: time.Unix(5000, 0)}
	t.Cleanup(launchd.SetStopWaiterForTest(launchd.Waiter{
		Interval: launchd.StopInterval, Limit: launchd.StopLimit,
		Now: func() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t },
		Sleep: func(ctx context.Context, d time.Duration) bool {
			c.mu.Lock()
			c.sleeps++
			n, f := c.sleeps, c.onSleep
			c.mu.Unlock()
			if f != nil && !f(n) {
				return false
			}
			if ctx.Err() != nil {
				return false
			}
			c.mu.Lock()
			c.t = c.t.Add(d)
			c.mu.Unlock()
			return true
		}}))
	return c
}

func (c *stepClock) waited() time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t.Sub(time.Unix(5000, 0))
}

func noBootstrap(t *testing.T, calls []string) {
	t.Helper()
	for _, c := range calls {
		if strings.HasPrefix(c, "bootstrap") {
			t.Errorf("the job was loaded again: %q", c)
		}
	}
}

// ---- switch off of a daemon ----

func TestDisableDaemonWaitsUntilLaunchdDropsIt(t *testing.T) {
	c := newStepClock(t)
	s := newSW(t)
	s.loaded[dlabel] = true
	s.f.linger = 3
	res := s.disable(dlabel)
	if res.State != StateDone || res.Loaded != "no" || !res.Stopped {
		t.Fatalf("%+v", res)
	}
	if c.sleeps != 2 || c.waited() != 2*launchd.StopInterval {
		t.Errorf("sleeps %d waited %v", c.sleeps, c.waited())
	}
}

func TestDisableDaemonWhenLaunchdNeverDropsIt(t *testing.T) {
	c := newStepClock(t)
	s := newSW(t)
	s.loaded[dlabel] = true
	s.f.linger = -1
	res := s.disable(dlabel)
	s.wantFailed(res, ReasonStopFailed)
	if !strings.Contains(res.Detail, "launchd was asked to stop it and still lists it. It is switched off") ||
		strings.Contains(res.Detail, "nothing was changed") {
		t.Errorf("detail %q", res.Detail)
	}
	if c.waited() != launchd.StopLimit {
		t.Errorf("waited %v", c.waited())
	}
	noBootstrap(t, s.f.changes())
}

func TestDisableDaemonCancelledDuringTheWait(t *testing.T) {
	c := newStepClock(t)
	s := newSW(t)
	s.loaded[dlabel] = true
	s.f.linger = -1
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c.onSleep = func(n int) bool {
		if n == 2 {
			cancel()
			return false
		}
		return true
	}
	res, err := DisableDaemon(ctx, s.log, dlabel, Options{})
	if err != nil {
		t.Fatal(err)
	}
	s.wantFailed(res, ReasonCancelled)
	if !strings.Contains(res.Detail, "not known whether it stopped") || c.sleeps != 2 {
		t.Errorf("detail %q sleeps %d", res.Detail, c.sleeps)
	}
}

// ---- the stop of a daemon of an app ----

func TestStopDaemonWaitsUntilLaunchdDropsIt(t *testing.T) {
	c := newStepClock(t)
	w := newWorld(t)
	w.daemon(gone+".plist", gone)
	w.loaded[gone] = true
	w.linger = 3
	res, err := StopDaemon(context.Background(), w.log, gone, gone, Options{})
	if err != nil || res.State != StateDone || !res.Stopped || c.sleeps != 2 {
		t.Fatalf("%+v %v sleeps %d", res, err, c.sleeps)
	}
}

func TestStopDaemonWhenLaunchdNeverDropsIt(t *testing.T) {
	c := newStepClock(t)
	w := newWorld(t)
	w.daemon(gone+".plist", gone)
	w.loaded[gone] = true
	w.linger = -1
	res, _ := StopDaemon(context.Background(), w.log, gone, gone, Options{})
	w.wantFailed(res, ReasonStopFailed)
	if res.Detail != "launchd was asked to stop it and still lists it; nothing was moved" || c.waited() != launchd.StopLimit {
		t.Errorf("detail %q waited %v", res.Detail, c.waited())
	}
	if last := w.log.lines[len(w.log.lines)-1]; last.State != "failed" || len(last.Runs) != 0 && last.Runs[0].Exit != 0 {
		t.Errorf("last line %+v", last)
	}
}

func TestStopDaemonCancelledDuringTheWait(t *testing.T) {
	c := newStepClock(t)
	w := newWorld(t)
	w.daemon(gone+".plist", gone)
	w.loaded[gone] = true
	w.linger = -1
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c.onSleep = func(n int) bool { cancel(); return false }
	res, _ := StopDaemon(ctx, w.log, gone, gone, Options{})
	w.wantFailed(res, ReasonCancelled)
	if !strings.Contains(res.Detail, "not known whether it stopped") {
		t.Errorf("detail %q", res.Detail)
	}
}

// ---- the stop of an agent of the person, when its plist is removed ----

func agentLinger(t *testing.T, w *stWorld, label string, reads int) {
	t.Helper()
	w.keepLoaded = true
	prev := agentLoadedNow
	n := 0
	agentLoadedNow = func(ctx context.Context, p Person, l string) string {
		w.mu.Lock()
		stopped := len(w.agents) > 0
		w.mu.Unlock()
		if stopped {
			n++
			if reads > 0 && n >= reads {
				w.edit(label, func(r *StartupRow) { r.Loaded = "no" })
			}
		}
		return prev(ctx, p, l)
	}
	t.Cleanup(func() { agentLoadedNow = prev })
}

func loadedAgent(w *stWorld) string {
	plist := w.agentPlist("com.example.agentbroken", programKeys("/usr/local/bin/gone"))
	ar := agentRow("com.example.agentbroken")
	ar.ProgramState, ar.Broken, ar.Loaded = "missing", true, "yes"
	w.set(ar)
	return plist
}

func TestRemoveOfAnAgentWaitsUntilLaunchdDropsIt(t *testing.T) {
	c := newStepClock(t)
	w := newST(t)
	plist := loadedAgent(w)
	v := w.snap()
	agentLinger(t, w, "com.example.agentbroken", 3)
	res := w.mustChange(v, "com.example.agentbroken", "remove")
	wantResult(t, res, StateDone, "")
	if exists(plist) || c.sleeps != 2 {
		t.Errorf("plist there %v, sleeps %d", exists(plist), c.sleeps)
	}
}

func TestRemoveOfAnAgentWhenLaunchdNeverDropsIt(t *testing.T) {
	c := newStepClock(t)
	w := newST(t)
	plist := loadedAgent(w)
	v := w.snap()
	agentLinger(t, w, "com.example.agentbroken", 0)
	res := w.mustChange(v, "com.example.agentbroken", "remove")
	wantResult(t, res, StateFailed, ReasonStopFailed)
	if !strings.Contains(res.Detail, "launchd was asked to stop it and still lists it; nothing was moved") || c.waited() != launchd.StopLimit {
		t.Errorf("detail %q waited %v", res.Detail, c.waited())
	}
	if !exists(plist) || len(w.trashNames()) != 0 {
		t.Error("something was moved")
	}
}

// ---- rule 14 to 16: links, one way, and what the list offers ----

// linkWorld puts programs on the fake Mac: a real file in a Cellar, a link to it
// in /opt/homebrew/bin, a chain of two links, and a link that leads nowhere.
func linkWorld(s *swWorld) {
	s.t.Helper()
	cell := filepath.Join(s.sys, "opt/homebrew/Cellar/cf/1/bin/cf")
	s.write(cell, "#!/bin/sh\n")
	os.Chmod(cell, 0o755)
	mk := func(link, target string) {
		p := filepath.Join(s.sys, link)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.Symlink(target, p); err != nil {
			s.t.Fatal(err)
		}
	}
	mk("opt/homebrew/bin/cf", "../Cellar/cf/1/bin/cf")
	mk("opt/homebrew/bin/step", "cf")
	mk("usr/local/bin/chain", "/opt/homebrew/bin/step")
	mk("opt/homebrew/bin/nowhere", "../Cellar/gone/bin/gone")
}

// ownedBy makes every path that ends with one of the suffixes belong to another
// user, as a program a person installed does.
func ownedBy(s *swWorld, suffixes ...string) {
	s.t.Cleanup(SetProgramOwnerForTest(func(p string) uint32 {
		for _, x := range suffixes {
			if strings.HasSuffix(p, x) {
				return s.uid + 1
			}
		}
		return s.uid
	}))
}

// Switch on trusts every hop of the way, not only the last file: each link, each
// folder and the file must be root's. A link in a root-only folder that leads to
// root's file is allowed, however long the chain; a switch off never looks at
// who owns anything.
func TestALinkChainOfRootsIsSwitchedOffAndOn(t *testing.T) {
	for _, program := range []string{"/opt/homebrew/bin/cf", "/usr/local/bin/chain"} {
		t.Run(program, func(t *testing.T) {
			s := newSW(t)
			linkWorld(s)
			s.plist(dlabel, programKeys(program))
			if res := s.disable(dlabel); res.State != StateDone {
				t.Fatalf("disable %+v", res)
			}
			if res := s.enable(dlabel); res.State != StateDone {
				t.Fatalf("enable %+v", res)
			}
		})
	}
}

// A link a person owns that points at root's file: the person can point it
// elsewhere after the switch on, so the switch on is refused. The switch off is
// not.
func TestAPersonsLinkToARootsFileIsNotSwitchedOn(t *testing.T) {
	s := newSW(t)
	linkWorld(s)
	ownedBy(s, "/opt/homebrew/bin/cf")
	s.plist(dlabel, programKeys("/opt/homebrew/bin/cf"))
	s.loaded[dlabel] = true
	if res := s.disable(dlabel); res.State != StateDone {
		t.Fatalf("disable %+v", res)
	}
	res := s.enable(dlabel)
	s.wantRefused(res, ReasonProgramNotSafe)
	if !strings.Contains(res.Detail, "/opt/homebrew/bin/cf is not owned by root") {
		t.Errorf("detail %q", res.Detail)
	}
	noBootstrap(t, s.f.changes())
}

// A link root owns in a folder that others can write: they can replace it.
func TestARootsLinkInAFolderOthersCanWriteIsNotSwitchedOn(t *testing.T) {
	s := newSW(t)
	linkWorld(s)
	if err := os.Chmod(filepath.Join(s.sys, "opt/homebrew/bin"), 0o777); err != nil {
		t.Fatal(err)
	}
	s.plist(dlabel, programKeys("/opt/homebrew/bin/cf"))
	res := s.enable(dlabel)
	s.wantRefused(res, ReasonProgramNotSafe)
	if !strings.Contains(res.Detail, "can write /opt/homebrew/bin") {
		t.Errorf("detail %q", res.Detail)
	}
	noBootstrap(t, s.f.changes())
}

// A chain of three hops with one weak hop in the middle is refused.
func TestAChainWithOneWeakHopIsNotSwitchedOn(t *testing.T) {
	s := newSW(t)
	linkWorld(s)
	ownedBy(s, "/opt/homebrew/bin/step")
	s.plist(dlabel, programKeys("/usr/local/bin/chain"))
	res := s.enable(dlabel)
	s.wantRefused(res, ReasonProgramNotSafe)
	if !strings.Contains(res.Detail, "/opt/homebrew/bin/step is not owned by root") {
		t.Errorf("detail %q", res.Detail)
	}
}

// Rule 15. A link to a program a person owns: the switch off goes through, the
// switch on is refused in plain words, and nothing is loaded.
func TestALinkToAPersonsProgramSwitchesOffButNotOn(t *testing.T) {
	for _, program := range []string{"/opt/homebrew/bin/cf", "/usr/local/bin/chain"} {
		t.Run(program, func(t *testing.T) {
			s := newSW(t)
			linkWorld(s)
			ownedBy(s, "/Cellar/cf/1/bin/cf")
			s.plist(dlabel, programKeys(program))
			s.loaded[dlabel] = true
			if res := s.disable(dlabel); res.State != StateDone {
				t.Fatalf("disable %+v", res)
			}
			res := s.enable(dlabel)
			s.wantRefused(res, ReasonProgramNotSafe)
			if !strings.Contains(res.Detail, "is not the system's own") || !strings.Contains(res.Detail, "/opt/homebrew/Cellar/cf/1/bin/cf") {
				t.Errorf("detail %q", res.Detail)
			}
			noBootstrap(t, s.f.changes())
		})
	}
}

// A link that leads nowhere is a program that is gone: it can be switched off,
// and it cannot be switched on.
func TestALinkToNowhereSwitchesOffAndNotOn(t *testing.T) {
	s := newSW(t)
	linkWorld(s)
	s.plist(dlabel, programKeys("/opt/homebrew/bin/nowhere"))
	if res := s.disable(dlabel); res.State != StateDone {
		t.Fatalf("disable %+v", res)
	}
	s.wantRefused(s.enable(dlabel), ReasonProgramNotSafe)
}

// A daemon row whose program a person owns carries one_way, and the list offers
// the switch off and not the switch on. Every offer is accepted by the change,
// and what is not offered is refused.
func TestWhatTheListOffersIsWhatTheChangeAccepts(t *testing.T) {
	w := newST(t)
	linkWorld(w.swWorld)
	ownedBy(w.swWorld, "/own/tool", "/Cellar/cf/1/bin/cf")
	w.write(filepath.Join(w.sys, "opt/own/tool"), "#!/bin/sh\n")
	os.Chmod(filepath.Join(w.sys, "opt/own/tool"), 0o755)
	type c struct {
		label, plistProgram, rowProgram, enabled string
		oneWay                                   bool
		want                                     []string
	}
	cases := []c{
		{"com.t.safe.on", "/usr/local/bin/exampled", "/usr/local/bin/exampled", "on", false, []string{"disable"}},
		{"com.t.safe.off", "/usr/local/bin/exampled", "/usr/local/bin/exampled", "off", false, []string{"enable"}},
		{"com.t.own.on", "/opt/own/tool", "/opt/own/tool", "on", true, []string{"disable"}},
		{"com.t.own.off", "/opt/own/tool", "/opt/own/tool", "off", false, []string{}},
		{"com.t.link.on", "/opt/homebrew/bin/cf", "/opt/homebrew/Cellar/cf/1/bin/cf", "on", true, []string{"disable"}},
		{"com.t.link.off", "/opt/homebrew/bin/cf", "/opt/homebrew/Cellar/cf/1/bin/cf", "off", false, []string{}},
		{"com.t.gone.on", "/opt/homebrew/bin/nowhere", "/opt/homebrew/bin/nowhere", "on", true, []string{"disable"}},
		{"com.t.gone.off", "/opt/homebrew/bin/nowhere", "/opt/homebrew/bin/nowhere", "off", false, []string{}},
	}
	for _, k := range cases {
		w.plist(k.label, programKeys(k.plistProgram))
		r := daemonRow(k.label)
		r.Program, r.Enabled = k.rowProgram, k.enabled
		if strings.HasSuffix(k.label, "gone.on") || strings.HasSuffix(k.label, "gone.off") {
			r.ProgramState = "missing"
		}
		w.set(r)
	}
	// An agent and a locked row offer no switch.
	w.agentPlist(startupAgentLabel, programKeys("/usr/local/bin/exampled"))
	w.set(agentRow(startupAgentLabel))
	lk := daemonRow("com.t.locked")
	lk.Locks, lk.WhyNot = []string{"protected"}, "protected"
	w.plist("com.t.locked", "")
	w.set(lk)
	v := w.snap()
	for _, k := range cases {
		r := rowOfView(t, v, k.label)
		if !reflect.DeepEqual(r.Actions, k.want) || r.OneWay != k.oneWay {
			t.Errorf("%s: offers %v one_way %v, want %v %v", k.label, r.Actions, r.OneWay, k.want, k.oneWay)
		}
	}
	for _, label := range []string{startupAgentLabel, "com.t.locked"} {
		if r := rowOfView(t, v, label); len(r.Actions) != 0 || r.OneWay {
			t.Errorf("%s: %v %v", label, r.Actions, r.OneWay)
		}
	}
	// Every row and each switch: offered means accepted, not offered means refused.
	all := []string{startupAgentLabel, "com.t.locked"}
	for _, k := range cases {
		all = append(all, k.label)
	}
	for _, label := range all {
		for _, action := range []string{"disable", "enable"} {
			res, err := w.change(v, label, action, true)
			if err != nil {
				t.Fatalf("%s %s: %v", label, action, err)
			}
			offered := hasAction(rowOfView(t, v, label).Actions, action)
			if offered && res.State != StateWould {
				t.Errorf("%s %s is offered and the change says %s %s (%s)", label, action, res.State, res.Reason, res.Detail)
			}
			if !offered && res.State != StateRefused {
				t.Errorf("%s %s is not offered and the change says %s", label, action, res.State)
			}
		}
	}
}

// Rule 17. A refusal that ran nothing still uses the row up, and no sentence
// tells the person to take a new snapshot.
func TestAUsedRowSaysNothingAboutASnapshot(t *testing.T) {
	w := newST(t)
	w.plist("com.a.daemon", "")
	w.set(daemonRow("com.a.daemon"))
	v := w.snap()
	w.write(w.lib("LaunchDaemons", "com.a.daemon.plist"), daemonXML("com.a.daemon", programKeys(w.program()))+" ")
	os.Chmod(w.lib("LaunchDaemons", "com.a.daemon.plist"), 0o666)
	first := w.mustChange(v, "com.a.daemon", "disable")
	wantResult(t, first, StateRefused, ReasonWritable)
	again := w.mustChange(v, "com.a.daemon", "disable")
	wantResult(t, again, StateRefused, ReasonChanged)
	for _, d := range []string{first.Detail, again.Detail} {
		if strings.Contains(strings.ToLower(d), "snapshot") || strings.Contains(d, "take a new") {
			t.Errorf("detail %q", d)
		}
	}
}

// ---- rule 16: Remove for a link that leads nowhere ----

// The row says the program is gone because the list followed the link. Root does
// not follow a link when it removes, so Remove is not offered, and the row says
// why in plain words. The change refuses it with the same words.
func TestARemoveIsNotOfferedForALinkThatLeadsNowhere(t *testing.T) {
	w := newST(t)
	linkWorld(w.swWorld)
	w.plist("com.t.dead", programKeys("/opt/homebrew/bin/nowhere"))
	r := daemonRow("com.t.dead")
	r.Program, r.ProgramState, r.Broken, r.BrokenWhy = "/opt/homebrew/bin/nowhere", "missing", true, "its program is missing"
	w.set(r)
	w.plist("com.t.gone", programKeys("/usr/local/bin/gone"))
	g := daemonRow("com.t.gone")
	g.Program, g.ProgramState, g.Broken = "/usr/local/bin/gone", "missing", true
	w.set(g)
	v := w.snap()
	dead := rowOfView(t, v, "com.t.dead")
	if hasAction(dead.Actions, "remove") || !hasAction(dead.Actions, "disable") || dead.BrokenWhy != danglingLinkWhy || !dead.Broken {
		t.Errorf("dead link: %+v", dead)
	}
	if !hasAction(rowOfView(t, v, "com.t.gone").Actions, "remove") {
		t.Errorf("a program that is plainly gone is not removable: %+v", rowOfView(t, v, "com.t.gone"))
	}
	res, err := w.change(v, "com.t.dead", "remove", true)
	if err != nil {
		t.Fatal(err)
	}
	wantResult(t, res, StateRefused, ReasonNotOffered)
	if res.Detail != danglingLinkWhy {
		t.Errorf("detail %q", res.Detail)
	}
}

// ---- rule 16: Disable is offered only where the change accepts it ----

func TestDisableIsOfferedOnlyWhereTheChangeAcceptsIt(t *testing.T) {
	w := newST(t)
	linkWorld(w.swWorld)
	type c struct {
		label  string
		plist  string // the plist's own keys
		mutate func(r *StartupRow)
		offer  bool
	}
	interp := `<key>ProgramArguments</key><array><string>/bin/sh</string></array>`
	cases := []c{
		{"com.t.fine", programKeys("/usr/local/bin/exampled"), func(r *StartupRow) {}, true},
		{"com.t.link", programKeys("/opt/homebrew/bin/cf"), func(r *StartupRow) { r.Program = "/opt/homebrew/Cellar/cf/1/bin/cf" }, true},
		{"com.t.hidden", programKeys("/opt/with space/prog"), func(r *StartupRow) { r.Program, r.ProgramHidden, r.ProgramState = "", true, "unknown" }, false},
		{"com.t.relative", programKeys("tool"), func(r *StartupRow) { r.Program, r.ProgramState = "tool", "unknown" }, false},
		{"com.t.noscript", interp, func(r *StartupRow) { r.Program, r.Script = "/bin/sh", "" }, false},
		{"com.t.volume", programKeys("/Volumes/Data/tool"), func(r *StartupRow) { r.Program, r.ProgramState = "/Volumes/Data/tool", "unknown" }, false},
	}
	for _, k := range cases {
		w.plist(k.label, k.plist)
		r := daemonRow(k.label)
		k.mutate(&r)
		w.set(r)
	}
	v := w.snap()
	for _, k := range cases {
		row := rowOfView(t, v, k.label)
		offered := hasAction(row.Actions, "disable")
		if offered != k.offer {
			t.Errorf("%s: offered %v, want %v", k.label, offered, k.offer)
		}
		if row.OneWay && !offered {
			t.Errorf("%s: one_way without a switch off", k.label)
		}
		res, err := w.change(v, k.label, "disable", true)
		if err != nil {
			t.Fatalf("%s: %v", k.label, err)
		}
		if offered && res.State != StateWould {
			t.Errorf("%s: offered and the change says %s %s (%s)", k.label, res.State, res.Reason, res.Detail)
		}
		if !offered && res.State != StateRefused {
			t.Errorf("%s: not offered and the change says %s", k.label, res.State)
		}
	}
}

// ---- rule 11, with a busy answer ----

// launchctl may answer with a status while launchd stops the job. The wait reads
// as after status 0, and the result follows the read; the record keeps the status.
func TestAStopThatAnswersBusyIsWaitedOn(t *testing.T) {
	c := newStepClock(t)
	w := newWorld(t)
	w.daemon(gone+".plist", gone)
	w.loaded[gone] = true
	w.bootExit = 36
	w.lingerOnFail = true
	w.linger = 3
	res, err := StopDaemon(context.Background(), w.log, gone, gone, Options{})
	if err != nil || res.State != StateDone || !res.Stopped || c.sleeps != 2 {
		t.Fatalf("%+v %v sleeps %d", res, err, c.sleeps)
	}
	if len(res.Runs) != 1 || res.Runs[0].Exit != 36 {
		t.Errorf("runs %+v", res.Runs)
	}
	// The same answer with a job that stays listed fails with the status.
	c2 := newStepClock(t)
	w2 := newWorld(t)
	w2.daemon(gone+".plist", gone)
	w2.loaded[gone] = true
	w2.bootExit = 36
	w2.linger = -1
	res, _ = StopDaemon(context.Background(), w2.log, gone, gone, Options{})
	w2.wantFailed(res, ReasonStopFailed)
	if !strings.Contains(res.Detail, "status 36") || c2.waited() != launchd.StopLimit {
		t.Errorf("detail %q waited %v", res.Detail, c2.waited())
	}
}

func TestDisableDaemonAfterABusyAnswerFollowsWhatItReads(t *testing.T) {
	newStepClock(t)
	s := newSW(t)
	s.loaded[dlabel] = true
	s.f.fail["bootout"] = 36
	s.f.applies["bootout"] = false
	s.f.linger = 3
	// The fake only lingers for a stop with status 0; a busy answer leaves the
	// daemon listed until the third read.
	s.f.lingerSeen[dlabel] = 0
	res := s.disable(dlabel)
	if res.State != StateDone || res.Loaded != "no" {
		t.Fatalf("%+v", res)
	}
}

// A stop of an agent that is waited on after a busy answer reads one label only,
// and the whole wait is the 25 s of the clock.
func TestTheAgentWaitAsksOneQuestionPerRead(t *testing.T) {
	c := newStepClock(t)
	w := newST(t)
	plist := loadedAgent(w)
	v := w.snap()
	w.agentX = 36
	reads := 0
	prevRows := readSystemRows
	readSystemRows = func(ctx context.Context, p Person) (startupList, error) {
		w.mu.Lock()
		stopped := len(w.agents) > 0
		w.mu.Unlock()
		if stopped {
			t.Error("the wait read the whole list")
		}
		return prevRows(ctx, p)
	}
	prevOne := agentLoadedNow
	agentLoadedNow = func(ctx context.Context, p Person, label string) string {
		reads++
		if reads >= 3 {
			return "no"
		}
		return "yes"
	}
	t.Cleanup(func() { readSystemRows = prevRows; agentLoadedNow = prevOne })
	res := w.mustChange(v, "com.example.agentbroken", "remove")
	wantResult(t, res, StateDone, "")
	if reads != 3 || c.sleeps != 2 || exists(plist) {
		t.Errorf("reads %d sleeps %d plist there %v", reads, c.sleeps, exists(plist))
	}
}

// Rule 13: a stop whose outcome is not known is not called "not stopped".
func TestAnUnknownStopIsNotCalledNotStopped(t *testing.T) {
	got := notStoppedText("", "com.a.b", "nothing of x was moved", "cancelled: The caller stopped waiting. launchd was asked to stop it, and it is not known whether it stopped")
	if strings.Contains(got, "was not stopped") || !strings.Contains(got, "it is not known whether it stopped") {
		t.Errorf("%q", got)
	}
	got = notStoppedText("", "com.a.b", "nothing of x was moved", "stop-failed: launchd was asked to stop it and still lists it; nothing was moved")
	if !strings.Contains(got, "com.a.b was not stopped, so nothing of x was moved") {
		t.Errorf("%q", got)
	}
}

// The helper tool must lie directly in /Library/PrivilegedHelperTools: a program
// that is a link into it does not qualify.
func TestAHelperToolReachedThroughALinkIsNotOne(t *testing.T) {
	direct := StartupRow{GoneApp: goneAppID, Program: goneHelperTool, programNamed: goneHelperTool}
	if _, ok := helperToolOf(direct); !ok {
		t.Error("a program that lies directly in the folder is the helper tool")
	}
	viaLink := StartupRow{GoneApp: goneAppID, Program: goneHelperTool, programNamed: "/usr/local/bin/h"}
	if _, ok := helperToolOf(viaLink); ok {
		t.Error("a link into the folder was taken for the helper tool")
	}
}
