//go:build preentest

package startup

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

// A fake Mac with an app Foo and the jobs around it. No program is started:
// launchctl is the simulation of action_test.go.

type fooMac struct {
	*simMac
	app       string
	userPlist string // the launch-agent part of the app
}

func newFoo(t *testing.T) *fooMac {
	t.Helper()
	s := newSim(t)
	f := &fooMac{simMac: s, app: filepath.Join(s.sys, "Applications", "Foo.app")}
	// The index names bundles by their resolved path.
	if r, err := filepath.EvalSymlinks(filepath.Dir(f.app)); err == nil {
		f.app = filepath.Join(r, "Foo.app")
	}
	put(t, filepath.Join(f.app, "Contents/Info.plist"), s.plistInfo("Foo", "com.foo.app"))
	put(t, filepath.Join(f.app, "Contents/MacOS/agent"), "x")
	return f
}

// idAgent is a job tied by rule 4: its label is the app's id.
func (f *fooMac) idAgent(loaded bool) string {
	p := filepath.Join(f.agentDir(), "com.foo.app.plist")
	put(f.t, p, agentPlist("com.foo.app", f.tool, ""))
	f.byPlist[p] = "com.foo.app"
	if loaded {
		f.loaded["com.foo.app"] = p
	}
	f.sync()
	f.userPlist = p
	return p
}

// programAgent is a job tied by rule 1: its program is inside the bundle.
func (f *fooMac) programAgent(label string, loaded bool) string {
	p := filepath.Join(f.agentDir(), label+".plist")
	put(f.t, p, agentPlist(label, f.app+"/Contents/MacOS/agent", ""))
	f.byPlist[p] = label
	if loaded {
		f.loaded[label] = p
	}
	f.sync()
	return p
}

// inside is what the executor passes: the bundle and the launch-agent part.
func (f *fooMac) inside(p string) bool {
	return strings.HasPrefix(p, f.app+"/") || (f.userPlist != "" && p == f.userPlist)
}

func jobNamed(t *testing.T, jobs []AppJob, label string) AppJob {
	t.Helper()
	for _, j := range jobs {
		if j.Label == label {
			return j
		}
	}
	t.Fatalf("no job %q in %+v", label, jobs)
	return AppJob{}
}

func TestJobsOfAppListsRulesOneTwoAndFour(t *testing.T) {
	f := newFoo(t)
	f.idAgent(true)
	f.programAgent("com.zed.worker", true)
	f.programAgent("com.abc.idle", false)
	// A job tied by a declaration alone, a job of another app, an unrelated
	// job and a daemon are not in the list.
	put(t, filepath.Join(f.agentDir(), "com.zzz.declared.plist"),
		agentPlist("com.zzz.declared", f.tool, `<key>AssociatedBundleIdentifiers</key><string>com.foo.app</string>`))
	f.agent("com.other.thing", true)
	put(t, filepath.Join(f.daemonDir(), "com.foo.app.daemon.plist"), agentPlist("com.foo.app.daemon", f.app+"/Contents/MacOS/agent", ""))
	f.sync()
	snap := f.take()

	got := JobsOfApp(snap, "com.foo.app", f.app)
	var labels []string
	for _, j := range got {
		labels = append(labels, j.Label)
	}
	if !reflect.DeepEqual(labels, []string{"com.abc.idle", "com.foo.app", "com.zed.worker"}) {
		t.Fatalf("labels %v", labels)
	}
	if j := jobNamed(t, got, "com.foo.app"); j.Match != MatchID || j.Loaded != Yes || j.LoadedFrom != f.userPlist || j.RowID == "" || j.Kind != KindAgent {
		t.Errorf("id job: %+v", j)
	}
	if j := jobNamed(t, got, "com.zed.worker"); j.Match != MatchProgram || j.Loaded != Yes {
		t.Errorf("program job: %+v", j)
	}
	if j := jobNamed(t, got, "com.abc.idle"); j.Loaded != No {
		t.Errorf("idle job: %+v", j)
	}
	// The case of the id does not matter; another bundle folder does.
	if len(JobsOfApp(snap, "COM.FOO.APP", strings.ToUpper(f.app))) != 3 {
		t.Error("the match must ignore case")
	}
	if len(JobsOfApp(snap, "com.foo.app", "/Applications/Other/Foo.app")) != 0 {
		t.Error("a job of another copy of the app was listed")
	}
	if len(JobsOfApp(snap, "", "")) != 0 || len(JobsOfApp(nil, "com.foo.app", "")) != 0 {
		t.Error("no id, no jobs")
	}
}

func TestJobsOfAppShowsALockButNeverEndsIt(t *testing.T) {
	s := newSim(t)
	app := filepath.Join(s.sys, "Applications", "Vault.app")
	if r, err := filepath.EvalSymlinks(filepath.Dir(app)); err == nil {
		app = filepath.Join(r, "Vault.app")
	}
	put(t, filepath.Join(app, "Contents/Info.plist"), s.plistInfo("Vault", "com.1password.1password"))
	p := filepath.Join(s.agentDir(), "com.1password.1password.plist")
	put(t, p, agentPlist("com.1password.1password", s.tool, ""))
	s.byPlist[p] = "com.1password.1password"
	s.loaded["com.1password.1password"] = p
	s.sync()
	snap := s.take()
	jobs := JobsOfApp(snap, "com.1password.1password", app)
	if len(jobs) != 1 || jobs[0].WhyNot != ReasonProtected {
		t.Fatalf("%+v", jobs)
	}
	res, err := StopJob(context.Background(), snap.ID, jobs[0].RowID, StopOptions{Inside: func(string) bool { return true }})
	if err != nil || res.State != ResultRefused || res.Reason != ReasonProtected || res.Ran {
		t.Fatalf("%+v %v", res, err)
	}
	s.forms2()
}

func stopOne(t *testing.T, f *fooMac, label string, o StopOptions) (StopResult, error) {
	t.Helper()
	snap := f.take()
	j := jobNamed(t, JobsOfApp(snap, "com.foo.app", f.app), label)
	if o.Inside == nil {
		o.Inside = f.inside
	}
	return StopJob(context.Background(), snap.ID, j.RowID, o)
}

func TestStopRunsOneBootoutForTheOwnDomain(t *testing.T) {
	f := newFoo(t)
	f.idAgent(true)
	var order []string
	f.hook = func(args []string) { order = append(order, "run:"+strings.Join(args, " ")) }
	var asked [][]string
	res, err := stopOne(t, f, "com.foo.app", StopOptions{Asked: func(a []string) error {
		order = append(order, "asked")
		asked = append(asked, a)
		return nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	want := "bootout gui/" + f.u() + "/com.foo.app"
	f.forms2(want)
	if res.State != ResultDone || !res.Ran || res.Loaded != No || res.RunForm != want || res.RunExit != 0 ||
		!reflect.DeepEqual(res.Args, []string{"bootout", "gui/" + f.u() + "/com.foo.app"}) {
		t.Errorf("%+v", res)
	}
	// The caller's line comes before launchctl, with the same argument list.
	if !reflect.DeepEqual(order, []string{"asked", "run:" + want}) || !reflect.DeepEqual(asked, [][]string{res.Args}) {
		t.Errorf("order %v asked %v", order, asked)
	}
	if res.Label != "com.foo.app" || res.Kind != KindAgent || res.Scope != ScopeUser || res.App != "com.foo.app" || res.Plist != f.userPlist {
		t.Errorf("fields %+v", res)
	}
}

func TestStopOfAProgramInsideTheBundle(t *testing.T) {
	f := newFoo(t)
	f.idAgent(false)
	plist := f.programAgent("com.foo.worker", true)
	// Loaded from a plist that is neither inside the bundle nor the app's own
	// launch-agent part: not ended, though its program is the app's.
	res, err := stopOne(t, f, "com.foo.worker", StopOptions{})
	if err != nil || res.State != ResultRefused || res.Reason != ReasonLoadedElsewhere {
		t.Fatalf("%+v %v", res, err)
	}
	f.forms2()
	res, err = stopOne(t, f, "com.foo.worker", StopOptions{Inside: func(p string) bool { return p == plist }})
	if err != nil || res.State != ResultDone {
		t.Fatalf("%+v %v", res, err)
	}
	f.forms2("bootout gui/" + f.u() + "/com.foo.worker")
}

func TestStopOfAJobThatIsNotLoadedRunsNothing(t *testing.T) {
	f := newFoo(t)
	f.idAgent(false)
	called := false
	res, err := stopOne(t, f, "com.foo.app", StopOptions{Asked: func([]string) error { called = true; return nil }})
	if err != nil || res.State != ResultDone || res.Ran || res.Loaded != No || called {
		t.Fatalf("%+v %v", res, err)
	}
	f.forms2()
}

func TestStopDryRunRunsAndAsksNothing(t *testing.T) {
	f := newFoo(t)
	f.idAgent(true)
	called := false
	snap := f.take()
	j := jobNamed(t, JobsOfApp(snap, "com.foo.app", f.app), "com.foo.app")
	o := StopOptions{DryRun: true, Inside: f.inside, Asked: func([]string) error { called = true; return nil }}
	for i := 0; i < 2; i++ { // a dry run does not use the row up
		res, err := StopJob(context.Background(), snap.ID, j.RowID, o)
		if err != nil || res.State != ResultDone || !res.DryRun || len(res.Args) != 2 || res.Args[0] != "bootout" {
			t.Fatalf("%+v %v", res, err)
		}
	}
	if called {
		t.Error("Asked was called in a dry run")
	}
	f.forms2()
	if res, _ := StopJob(context.Background(), snap.ID, j.RowID, StopOptions{Inside: f.inside}); res.State != ResultDone {
		t.Errorf("the real stop after the dry runs: %+v", res)
	}
}

func TestAskedErrorRunsNothingAndKeepsTheRow(t *testing.T) {
	f := newFoo(t)
	f.idAgent(true)
	snap := f.take()
	j := jobNamed(t, JobsOfApp(snap, "com.foo.app", f.app), "com.foo.app")
	res, err := StopJob(context.Background(), snap.ID, j.RowID, StopOptions{Inside: f.inside, Asked: func([]string) error { return errors.New("disk full") }})
	if !errors.Is(err, ErrLog) || res.State != ResultFailed || res.Reason != ReasonLogFailed || res.Ran {
		t.Fatalf("%+v %v", res, err)
	}
	f.forms2()
	res, err = StopJob(context.Background(), snap.ID, j.RowID, StopOptions{Inside: f.inside})
	if err != nil || res.State != ResultDone {
		t.Errorf("a retry after the log failed: %+v %v", res, err)
	}
}

func TestStopRefusesAJobLoadedFromElsewhere(t *testing.T) {
	f := newFoo(t)
	f.idAgent(true)
	res, err := stopOne(t, f, "com.foo.app", StopOptions{Inside: func(string) bool { return false }})
	if err != nil || res.State != ResultRefused || res.Reason != ReasonLoadedElsewhere || res.Ran {
		t.Fatalf("%+v %v", res, err)
	}
	f.forms2()
}

func TestStopRefusesWhenLaunchdLoadedItFromAnotherPlist(t *testing.T) {
	f := newFoo(t)
	f.idAgent(true)
	f.loaded["com.foo.app"] = "/somewhere/else.plist"
	f.sync()
	snap := f.take()
	j := jobNamed(t, JobsOfApp(snap, "com.foo.app", f.app), "com.foo.app")
	res, _ := StopJob(context.Background(), snap.ID, j.RowID, StopOptions{Inside: func(string) bool { return true }})
	if res.State != ResultRefused || res.Reason != ReasonLoadedElsewhere || res.Ran {
		t.Fatalf("%+v", res)
	}
	f.forms2()
}

func TestStopRefusesWhatChangedSinceTheList(t *testing.T) {
	cases := map[string]func(f *fooMac, p string){
		"the plist was replaced": func(f *fooMac, p string) {
			os.Remove(p)
			put(f.t, p, agentPlist("com.foo.app", f.tool, `<key>RunAtLoad</key><true/>`))
		},
		"the job was unloaded": func(f *fooMac, p string) {
			delete(f.loaded, "com.foo.app")
			f.sync()
		},
		"another process holds the pid of the engine's parent": func(f *fooMac, p string) {
			f.pid["com.foo.app"] = 4000
			f.sync()
		},
		"the plist is gone": func(f *fooMac, p string) { os.Remove(p) },
	}
	for name, alter := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFoo(t)
			p := f.idAgent(true)
			snap := f.take()
			j := jobNamed(t, JobsOfApp(snap, "com.foo.app", f.app), "com.foo.app")
			alter(f, p)
			res, err := StopJob(context.Background(), snap.ID, j.RowID, StopOptions{Inside: f.inside})
			if err != nil || res.State == ResultDone && res.Ran || res.Ran {
				t.Fatalf("a changed job was ended: %+v %v", res, err)
			}
			f.forms2()
			if name != "the job was unloaded" && res.State != ResultRefused {
				t.Errorf("%+v", res)
			}
		})
	}
}

func TestStopUsesTheRowUpOnce(t *testing.T) {
	f := newFoo(t)
	f.idAgent(true)
	snap := f.take()
	j := jobNamed(t, JobsOfApp(snap, "com.foo.app", f.app), "com.foo.app")
	o := StopOptions{Inside: f.inside}
	if res, _ := StopJob(context.Background(), snap.ID, j.RowID, o); res.State != ResultDone {
		t.Fatalf("%+v", res)
	}
	res, _ := StopJob(context.Background(), snap.ID, j.RowID, o)
	if res.State != ResultRefused || res.Reason != ReasonChanged {
		t.Errorf("a second stop: %+v", res)
	}
	if len(f.forms()) != 1 {
		t.Errorf("forms %v", f.forms())
	}
}

func TestStopFailures(t *testing.T) {
	t.Run("launchctl fails and the job stays", func(t *testing.T) {
		f := newFoo(t)
		f.idAgent(true)
		f.exit["bootout"] = 5
		res, err := stopOne(t, f, "com.foo.app", StopOptions{})
		if err != nil || res.State != ResultFailed || res.Reason != ReasonStopFailed || res.Loaded != Yes || res.RunExit != 5 || !res.Ran {
			t.Fatalf("%+v %v", res, err)
		}
	})
	t.Run("launchctl says ok and the job stays", func(t *testing.T) {
		f := newFoo(t)
		f.idAgent(true)
		f.ignore["bootout"] = true
		res, _ := stopOne(t, f, "com.foo.app", StopOptions{})
		if res.State != ResultFailed || res.Reason != ReasonStopFailed || res.RunExit != 0 {
			t.Fatalf("%+v", res)
		}
	})
	t.Run("launchctl runs out of time and the job is gone", func(t *testing.T) {
		f := newFoo(t)
		f.idAgent(true)
		f.applyErr["bootout"] = true
		res, _ := stopOne(t, f, "com.foo.app", StopOptions{})
		if res.State != ResultDone || res.Loaded != No || res.RunExit != -1 || !strings.Contains(res.Detail, "did not end well") {
			t.Fatalf("%+v", res)
		}
	})
	t.Run("the state cannot be read afterwards", func(t *testing.T) {
		f := newFoo(t)
		f.idAgent(true)
		f.hook = func(args []string) {
			f.lc.mu.Lock()
			f.lc.answers = map[string]lcAnswer{}
			f.lc.mu.Unlock()
		}
		f.ignore["bootout"] = true
		res, _ := stopOne(t, f, "com.foo.app", StopOptions{})
		if res.State != ResultFailed || res.Reason != ReasonUnverified || res.Loaded != Unknown {
			t.Fatalf("%+v", res)
		}
	})
}

func TestStopCancelledBeforeAnything(t *testing.T) {
	f := newFoo(t)
	f.idAgent(true)
	snap := f.take()
	j := jobNamed(t, JobsOfApp(snap, "com.foo.app", f.app), "com.foo.app")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := StopJob(ctx, snap.ID, j.RowID, StopOptions{Inside: f.inside}); err == nil {
		t.Error("a cancelled context ran")
	}
	f.forms2()
}

func TestStopInputErrors(t *testing.T) {
	f := newFoo(t)
	f.idAgent(true)
	snap := f.take()
	j := jobNamed(t, JobsOfApp(snap, "com.foo.app", f.app), "com.foo.app")
	if _, err := StopJob(context.Background(), snap.ID, j.RowID, StopOptions{}); err == nil {
		t.Error("no Inside")
	}
	if _, err := StopJob(context.Background(), snap.ID, "r9999", StopOptions{Inside: f.inside}); !errors.Is(err, ErrNoRow) {
		t.Errorf("unknown row: %v", err)
	}
	res, _ := StopJob(context.Background(), "nosuchsnapshot", j.RowID, StopOptions{Inside: f.inside})
	if res.State != ResultRefused || res.Reason != ReasonChanged {
		t.Errorf("unknown snapshot: %+v", res)
	}
	f.forms2()
}

func TestStopRefusesRowsThatAreNotJobsOfTheApp(t *testing.T) {
	f := newFoo(t)
	f.idAgent(true)
	f.agent("com.other.thing", true)
	put(t, filepath.Join(f.agentDir(), "com.zzz.declared.plist"),
		agentPlist("com.zzz.declared", f.tool, `<key>AssociatedBundleIdentifiers</key><string>com.foo.app</string>`))
	put(t, filepath.Join(f.daemonDir(), "com.foo.app.daemon.plist"), agentPlist("com.foo.app.daemon", f.app+"/Contents/MacOS/agent", ""))
	f.sync()
	snap := f.take()
	for _, label := range []string{"com.other.thing", "com.zzz.declared", "com.foo.app.daemon"} {
		r := rowNamed(t, snap, label)
		res, err := StopJob(context.Background(), snap.ID, r.ID, StopOptions{Inside: func(string) bool { return true }})
		if err != nil || res.State != ResultRefused || res.Ran {
			t.Errorf("%s: %+v %v", label, res, err)
		}
		if label != "com.other.thing" && res.Reason != ReasonNoJob {
			t.Errorf("%s: %+v", label, res)
		}
	}
	f.forms2()
}

// A job that has no plist (an app service) is judged from a fresh snapshot.
var handSeq int

func handJob(f *fooMac, mutate func(*Row)) (*Snapshot, Row) {
	handSeq++
	r := Row{ID: "r1", Kind: KindAppService, Scope: ScopeUser, Domain: "gui", Label: "com.foo.app.svc", App: "com.foo.app",
		AppPath: f.app, LoadedFrom: f.app + "/Contents/Library/LoginItems/svc", Match: MatchRegistered, Enabled: On, Loaded: Yes, Running: Yes, ProgramState: ProgramPresent, Change: ChangeSystemSettings}
	if mutate != nil {
		mutate(&r)
	}
	return &Snapshot{ID: "hand" + strconv.Itoa(handSeq), Taken: time.Now(), Rows: []Row{r}}, r
}

func TestStopOfAnAppServiceUsesAFreshSnapshot(t *testing.T) {
	f := newFoo(t)
	f.loaded["com.foo.app.svc"] = "(submitted by smd.376)"
	f.sync()
	snap, row := handJob(f, nil)
	keep(snap)
	calls := 0
	defer SetFreshSnapshotForTest(func(context.Context) (*Snapshot, error) {
		calls++
		c := *snap
		return &c, nil
	})()
	res, err := StopJob(context.Background(), snap.ID, row.ID, StopOptions{Inside: f.inside})
	if err != nil || res.State != ResultDone || !res.Ran || calls != 1 {
		t.Fatalf("%+v %v calls=%d", res, err, calls)
	}
	f.forms2("bootout gui/" + f.u() + "/com.foo.app.svc")
}

func TestStopOfAnAppServiceRefusesWhatChanged(t *testing.T) {
	cases := map[string]struct {
		fresh  func(r *Row)
		gone   bool
		fail   bool
		reason string
	}{
		"parent changed":   {fresh: func(r *Row) { r.App = "com.other.app" }, reason: ReasonChanged},
		"now locked":       {fresh: func(r *Row) { r.WhyNot = ReasonProtected }, reason: ReasonProtected},
		"not in the list":  {gone: true, reason: ReasonChanged},
		"the list fails":   {fail: true, reason: ReasonStateUnknown},
		"state unknown":    {fresh: func(r *Row) { r.Loaded = Unknown }, reason: ReasonChanged},
		"loaded elsewhere": {fresh: func(r *Row) { r.LoadedFrom = "/Elsewhere/x.plist" }, reason: ReasonChanged},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFoo(t)
			f.loaded["com.foo.app.svc"] = "(submitted by smd.376)"
			f.sync()
			snap, row := handJob(f, nil)
			keep(snap)
			defer SetFreshSnapshotForTest(func(context.Context) (*Snapshot, error) {
				if c.fail {
					return nil, errors.New("no list")
				}
				s2, _ := handJob(f, c.fresh)
				s2.ID = snap.ID
				if c.gone {
					s2.Rows = nil
				}
				return s2, nil
			})()
			res, err := StopJob(context.Background(), snap.ID, row.ID, StopOptions{Inside: f.inside})
			if err != nil || res.State != ResultRefused || res.Reason != c.reason || res.Ran {
				t.Fatalf("%+v %v", res, err)
			}
			f.forms2()
		})
	}
}

func TestStopOfAJobWithoutLaunchdsPathIsNeverEnded(t *testing.T) {
	// Neither a registration nor a program inside the bundle says where
	// launchd loaded the job from: another copy of the app may have loaded a
	// job of the same label.
	for name, mutate := range map[string]func(r *Row){
		"registered": func(r *Row) { r.LoadedFrom = ""; r.Match = MatchRegistered },
		"program":    func(r *Row) { r.LoadedFrom = ""; r.Match = MatchProgram; r.Program = "x" },
	} {
		t.Run(name, func(t *testing.T) {
			f := newFoo(t)
			f.loaded["com.foo.app.svc"] = "(submitted by smd.376)"
			f.sync()
			snap, row := handJob(f, func(r *Row) {
				mutate(r)
				if r.Program != "" {
					r.Program = f.app + "/Contents/MacOS/agent"
				}
			})
			keep(snap)
			defer SetFreshSnapshotForTest(func(context.Context) (*Snapshot, error) { c := *snap; return &c, nil })()
			res, _ := StopJob(context.Background(), snap.ID, row.ID, StopOptions{Inside: func(string) bool { return true }})
			if res.State != ResultRefused || res.Reason != ReasonStateUnknown || res.Ran {
				t.Fatalf("%+v", res)
			}
			f.forms2()
		})
	}
}

// Ran says whether launchctl was started, not whether it was meant to be.
func TestRanIsFalseWhenNothingWasStarted(t *testing.T) {
	f := newFoo(t)
	f.idAgent(true)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	snap := f.take()
	j := jobNamed(t, JobsOfApp(snap, "com.foo.app", f.app), "com.foo.app")
	res, err := StopJob(ctx, snap.ID, j.RowID, StopOptions{Inside: f.inside, Asked: func([]string) error { cancel(); return nil }})
	if err != nil {
		t.Fatal(err)
	}
	if res.Ran || res.RunForm != "" || res.State != ResultFailed || res.Reason != ReasonCancelled {
		t.Fatalf("%+v", res)
	}
	f.forms2()
}

func TestLoadedInside(t *testing.T) {
	in := func(p string) bool { return strings.HasPrefix(p, "/App/") }
	for _, c := range []struct {
		r    Row
		want bool
	}{
		{Row{LoadedFrom: "/App/x"}, true},
		{Row{LoadedFrom: "/Other/x", Match: MatchRegistered}, false},
		{Row{Match: MatchRegistered}, false},
		{Row{Match: MatchProgram, Program: "/App/bin"}, false},
		{Row{Match: MatchID, Program: "/usr/bin/x"}, false},
		{Row{Match: MatchID}, false},
	} {
		if got := loadedInside(c.r, in); got != c.want {
			t.Errorf("%+v: %v", c.r, got)
		}
	}
}
