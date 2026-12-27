//go:build preentest

package executor

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/apps"
	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/fsx"
	"github.com/iRavenIO/preen/core/memory"
	"github.com/iRavenIO/preen/core/paths"
	"github.com/iRavenIO/preen/core/perms"
	"github.com/iRavenIO/preen/core/plan"
	"github.com/iRavenIO/preen/core/records"
	"github.com/iRavenIO/preen/core/scanner"
	"github.com/iRavenIO/preen/core/startup"
	"github.com/iRavenIO/preen/core/trash"
)

// The doubles of the quit, the jobs and the permissions. Nothing here quits a
// process, runs launchctl or tccutil, or touches anything outside the fake
// home.

type tracer struct{ steps []string }

func (t *tracer) add(format string, a ...any) { t.steps = append(t.steps, fmt.Sprintf(format, a...)) }

func (t *tracer) index(prefix string) int {
	for i, s := range t.steps {
		if strings.HasPrefix(s, prefix) {
			return i
		}
	}
	return -1
}

func (t *tracer) count(prefix string) int {
	n := 0
	for _, s := range t.steps {
		if strings.HasPrefix(s, prefix) {
			n++
		}
	}
	return n
}

// ledger records every line and can refuse one kind of line.
type ledger struct {
	quits    []records.QuitRecord
	startups []records.StartupRecord
	perms    []records.PermissionRecord
	failOn   string // "quit-asked", "startup-asked", "permission-asked" or ""
	tr       *tracer
}

func (l *ledger) AppendQuit(r records.QuitRecord) error {
	if l.failOn == "quit-"+string(r.State) {
		return errors.New("disk full")
	}
	l.quits = append(l.quits, r)
	return nil
}

func (l *ledger) AppendStartup(r records.StartupRecord) error {
	if l.failOn == "startup-"+string(r.State) {
		return errors.New("disk full")
	}
	l.startups = append(l.startups, r)
	return nil
}

func (l *ledger) AppendPermission(r records.PermissionRecord) error {
	if l.failOn == "permission-"+string(r.State) {
		return errors.New("disk full")
	}
	l.perms = append(l.perms, r)
	return nil
}

// fakeApps stands in for macOS. Quit writes the lines that memory writes.
type fakeApps struct {
	onCancel func()
	tr       *tracer
	set      memory.QuitSet
	setErr   error
	quits    []memory.UninstallResult // answer of each call of Quit; the last repeats
	quitErr  error
	clears   [][]memory.SetMember // answer of each call of WaitClear; the last repeats
	force    memory.Result
	forceErr error
	members  []memory.SetMember // offered to Accept by Quit
	// onGone runs when the app has ended, as seen by Quit or Force.
	onGone                      func()
	stillFn                     func() []memory.SetMember
	nStill                      int
	nQuit, nClear, nForce, nSet int
	nPrograms                   int
	lastApp                     memory.UninstallApp
	allApps                     []memory.UninstallApp
	accepted                    []bool
	acceptWhy                   []string
	forceLines                  int
}

func (a *fakeApps) RunningSet(_ context.Context, app memory.UninstallApp) (memory.QuitSet, error) {
	a.nSet++
	a.tr.add("set")
	return a.set, a.setErr
}

func (a *fakeApps) Programs(app memory.UninstallApp) ([]string, error) {
	a.nPrograms++
	return []string{"Foo"}, nil
}

func (a *fakeApps) Quit(_ context.Context, l memory.Logger, app memory.UninstallApp, opt memory.UninstallOptions) (memory.UninstallResult, error) {
	a.nQuit++
	a.lastApp = app
	a.allApps = append(a.allApps, app)
	if a.onCancel != nil {
		a.onCancel()
	}
	if opt.Accept != nil {
		for _, m := range a.members {
			ok, why := opt.Accept(m)
			a.accepted, a.acceptWhy = append(a.accepted, ok), append(a.acceptWhy, why)
			if !ok {
				return memory.UninstallResult{State: memory.StateRefused, Reason: memory.ReasonChanged, Detail: why, Name: app.Name}, nil
			}
		}
	}
	res := a.quits[min(a.nQuit-1, len(a.quits)-1)]
	res.Name = app.Name
	// Memory names the app's bundle id on each result it returns.
	res.Applications = append([]memory.Result(nil), res.Applications...)
	for i := range res.Applications {
		if res.Applications[i].BundleID == "" {
			res.Applications[i].BundleID = app.BundleID
		}
	}
	if a.quitErr != nil {
		return res, a.quitErr
	}
	if res.State == memory.StateGone {
		return res, nil
	}
	a.tr.add("ask:%s", app.Name)
	if len(res.Applications) == 0 && res.State != memory.StateRefused {
		res.Applications = []memory.Result{{Name: app.Name, BundleID: app.BundleID, State: res.State}}
	}
	if err := l.AppendQuit(memory.Record(memory.Result{Name: app.Name, State: string(records.QuitAsked)})); err != nil {
		return memory.UninstallResult{State: memory.StateFailed, Reason: memory.ReasonLogFailed}, fmt.Errorf("%w: %v", memory.ErrLog, err)
	}
	if err := l.AppendQuit(memory.Record(memory.Result{Name: app.Name, State: res.State})); err != nil {
		return res, fmt.Errorf("%w: %v", memory.ErrLog, err)
	}
	if res.State == memory.StateQuit && a.onGone != nil {
		a.onGone()
	}
	return res, nil
}

func (a *fakeApps) WaitClear(context.Context, memory.UninstallApp) ([]memory.SetMember, error) {
	a.nClear++
	a.tr.add("clear")
	if len(a.clears) == 0 {
		return nil, nil
	}
	return a.clears[min(a.nClear-1, len(a.clears)-1)], nil
}

func (a *fakeApps) StillRunning(context.Context, memory.UninstallApp) ([]memory.SetMember, error) {
	a.nStill++
	a.tr.add("still")
	if a.stillFn != nil {
		return a.stillFn(), nil
	}
	return nil, nil
}

func (a *fakeApps) Force(_ context.Context, l memory.Logger, app memory.UninstallApp) (memory.Result, error) {
	a.nForce++
	a.tr.add("force:%s", app.Name)
	if a.forceErr != nil {
		return memory.Result{}, a.forceErr
	}
	if err := l.AppendQuit(memory.Record(memory.Result{Name: app.Name, Force: true, State: string(records.QuitAsked)})); err != nil {
		return memory.Result{State: memory.StateFailed, Reason: memory.ReasonLogFailed}, fmt.Errorf("%w: %v", memory.ErrLog, err)
	}
	a.forceLines++
	if a.force.State == memory.StateQuit && a.onGone != nil {
		a.onGone()
	}
	return a.force, nil
}

// fakeJobs holds a startup snapshot and records the stops.
type fakeJobs struct {
	tr      *tracer
	rows    []startup.Row
	takeErr error
	stop    func(row startup.Row) startup.StopResult
	stopErr error
	stops   []string
	nTake   int
}

func (j *fakeJobs) Take(context.Context) (*startup.Snapshot, error) {
	j.nTake++
	if j.takeErr != nil {
		return nil, j.takeErr
	}
	return &startup.Snapshot{ID: "snap-1", Rows: j.rows}, nil
}

func (j *fakeJobs) Stop(_ context.Context, snapshotID, rowID string, o startup.StopOptions) (startup.StopResult, error) {
	var row startup.Row
	for _, r := range j.rows {
		if r.ID == rowID {
			row = r
		}
	}
	j.tr.add("stop:%s", row.Label)
	j.stops = append(j.stops, row.Label)
	if j.stopErr != nil {
		return startup.StopResult{}, j.stopErr
	}
	res := startup.StopResult{State: startup.ResultDone, Label: row.Label, Ran: true, RunForm: "bootout gui/501/" + row.Label}
	if j.stop != nil {
		res = j.stop(row)
	}
	if res.Ran || res.State == startup.ResultDone {
		if !o.Inside(row.LoadedFrom) && row.LoadedFrom != "" {
			return startup.StopResult{State: startup.ResultRefused, Reason: startup.ReasonLoadedElsewhere}, nil
		}
		if o.Asked != nil {
			if err := o.Asked([]string{"bootout", "gui/501/" + row.Label}); err != nil {
				return startup.StopResult{State: startup.ResultFailed, Reason: startup.ReasonLogFailed}, fmt.Errorf("%w: %v", startup.ErrLog, err)
			}
		}
	}
	return res, nil
}

// fakePerms holds a permissions snapshot and answers a reset by service.
type fakePerms struct {
	tr      *tracer
	snap    *perms.Snapshot
	takeErr error
	// answer gives the result of a service; the default is reset and gone.
	answer  func(key string) perms.ResetItem
	resets  [][]string
	appKeys []string
	plans   []string
	resErr  error
	// allFn answers ResetAll; allCalls counts them.
	allFn    func() (perms.ResetResult, error)
	allCalls int
	// A dry run asks with DryRun: dryResets and dryAll count those calls, and
	// dryAnswer, when set, answers a dry ResetAll. allPaths and allOpts are what
	// a real ResetAll was given.
	dryResets [][]string
	dryAll    int
	dryAnswer func() (perms.ResetResult, error)
	dryItem   func(key string) perms.ResetItem
	allPaths  []string
	allOpts   []perms.ResetOptions
	// appID is the id ReadApp gives, readErr its error, readPaths the paths it was
	// asked for, and indexed the apps IndexWith was given.
	appID     string
	readErr   error
	readPaths []string
	indexed   []apps.App
}

func (p *fakePerms) Take(context.Context) (*perms.Snapshot, error) {
	if p.takeErr != nil {
		return nil, p.takeErr
	}
	return p.snap, nil
}

func (p *fakePerms) Reset(ctx context.Context, l perms.Logger, snapshotID, appKey string, services []string, o perms.ResetOptions) (perms.ResetResult, error) {
	if o.Index != nil {
		// The real reset asks the index for its second look.
		_, _ = o.Index(ctx)
	}
	if o.DryRun {
		p.dryResets = append(p.dryResets, services)
		res := perms.ResetResult{State: perms.ResetDone, AppKey: appKey, DryRun: true}
		for _, k := range services {
			it := perms.ResetItem{Key: k, Service: strings.TrimPrefix(k, "kTCCService"), State: perms.ResetDone, Would: "tccutil reset " + k, Exit: -1}
			if p.dryItem != nil {
				it = p.dryItem(k)
			}
			res.Items = append(res.Items, it)
		}
		return res, nil
	}
	p.resets = append(p.resets, services)
	p.appKeys = append(p.appKeys, appKey)
	p.plans = append(p.plans, o.Plan)
	p.tr.add("reset:%s", strings.Join(services, ","))
	res := perms.ResetResult{State: perms.ResetDone, AppKey: appKey}
	for _, k := range services {
		it := perms.ResetItem{Key: k, Service: strings.TrimPrefix(k, "kTCCService"), State: perms.ResetDone, Verified: records.VerifiedGone, Ran: true}
		if p.answer != nil {
			it = p.answer(k)
		}
		res.Items = append(res.Items, it)
	}
	return res, p.resErr
}

func (p *fakePerms) ResetAll(ctx context.Context, l perms.Logger, bundlePath string, o perms.ResetOptions) (perms.ResetResult, error) {
	if o.Index != nil {
		_, _ = o.Index(ctx)
	}
	if o.DryRun {
		p.dryAll++
		if p.dryAnswer != nil {
			return p.dryAnswer()
		}
		return perms.ResetResult{State: perms.ResetDone, DryRun: true, Items: []perms.ResetItem{{Key: "All", Service: "All", State: perms.ResetDone,
			Would: "tccutil reset All x", Exit: -1}}}, nil
	}
	p.tr.add("resetall:%s", filepath.Base(bundlePath))
	p.allPaths = append(p.allPaths, bundlePath)
	p.allOpts = append(p.allOpts, o)
	p.allCalls++
	if p.allFn != nil {
		return p.allFn()
	}
	return perms.ResetResult{State: perms.ResetDone, Items: []perms.ResetItem{{Key: "All", Service: "All", State: perms.ResetDone,
		Ran: true, Verified: records.VerifiedUnknown, Reason: perms.ReasonUnverified}}}, nil
}

// ReadApp is the read of the app before its bundle moves. It records the path and
// answers with the id the test set (appID) or the path's file name.
func (p *fakePerms) ReadApp(_ context.Context, bundlePath string) (apps.App, error) {
	p.tr.add("readapp:%s", filepath.Base(bundlePath))
	p.readPaths = append(p.readPaths, bundlePath)
	if p.readErr != nil {
		return apps.App{}, p.readErr
	}
	id := p.appID
	if id == "" {
		id = "id." + strings.TrimSuffix(filepath.Base(bundlePath), ".app")
	}
	return apps.App{Name: strings.TrimSuffix(filepath.Base(bundlePath), ".app"), BundleID: id, Path: bundlePath}, nil
}

// fakeIndex is the index the reset is given after the bundle moved: the carried
// app and nothing else.
type fakeIndex struct{ app apps.App }

func (x fakeIndex) Apps() []apps.App { return []apps.App{x.app} }
func (x fakeIndex) ByID(id string) []apps.App {
	if strings.EqualFold(id, x.app.BundleID) {
		return []apps.App{x.app}
	}
	return nil
}
func (x fakeIndex) Installed(id string) bool             { return strings.EqualFold(id, x.app.BundleID) }
func (x fakeIndex) Complete() bool                       { return true }
func (x fakeIndex) Incomplete() []string                 { return nil }
func (x fakeIndex) HasPrefixOwner(string) (string, bool) { return "", false }
func (x fakeIndex) IsPrefixOfInstalled(string) bool      { return false }

func (p *fakePerms) IndexWith(_ context.Context, app apps.App) (perms.AppIndex, error) {
	p.indexed = append(p.indexed, app)
	return fakeIndex{app: app}, nil
}

// decider answers each question in turn and records them.
type decider struct {
	answers []Decision
	asked   []Pending
	block   bool // wait for the context to end
}

func (d *decider) Decide(ctx context.Context, p Pending) (Decision, error) {
	d.asked = append(d.asked, p)
	if d.block {
		<-ctx.Done()
		return DecisionForce, ctx.Err()
	}
	if len(d.asked) > len(d.answers) {
		return DecisionSkip, nil
	}
	return d.answers[len(d.asked)-1], nil
}

// traceMover records each move and delegates.
type traceMover struct {
	tr    *tracer
	inner trash.Mover
	fail  string // base name that fails
}

func (m traceMover) Move(p string) (string, error) {
	m.tr.add("trash:%s", filepath.Base(p))
	if m.fail != "" && filepath.Base(p) == m.fail {
		return "", errors.New("Finder says no")
	}
	return m.inner.Move(p)
}

// qfix is an appFix with an app that runs until it is quit.
type qfix struct {
	*appFix
	tr      *tracer
	led     *ledger
	apps    *fakeApps
	jobs    *fakeJobs
	perms   *fakePerms
	dec     *decider
	running bool
	reports []QuitReport
	setRep  []SettingsReport
	noApps  bool
	noJobs  bool
	noPerms bool
	noLedg  bool
	wait    time.Duration
}

func newQFix(t *testing.T) *qfix {
	t.Helper()
	f := &qfix{appFix: newAppFix(t), tr: &tracer{}, running: true}
	f.led = &ledger{tr: f.tr}
	f.apps = &fakeApps{tr: f.tr, quits: []memory.UninstallResult{{State: memory.StateQuit}}}
	f.jobs = &fakeJobs{tr: f.tr}
	f.perms = &fakePerms{tr: f.tr, snap: &perms.Snapshot{ID: "p-1"}}
	f.dec = &decider{}
	f.apps.onGone = func() { f.running = false }
	f.inside = func(string) (string, bool, error) { return "Foo", f.running, nil }
	f.h.mover = traceMover{tr: f.tr, inner: trash.Default()}
	inner := f.h.tweak
	f.h.tweak = func(d *Deps) {
		inner(d)
		// An executor with Apps needs the other seams too (see New): a test that
		// leaves one out leaves Apps out as well.
		if !f.noApps && !f.noJobs && !f.noPerms && !f.noLedg {
			d.Apps = f.apps
		}
		if !f.noJobs {
			d.Jobs = f.jobs
		}
		if !f.noPerms {
			d.Perms = f.perms
		}
		if !f.noLedg {
			d.Ledger = f.led
		}
		d.Decide = f.dec
		d.DecisionWait = f.wait
		d.ProtectedApp = func(string) bool { return false }
		d.OnQuit = func(q QuitReport) { f.reports = append(f.reports, q) }
		d.OnSettings = func(s SettingsReport) { f.setRep = append(f.setRep, s) }
	}
	f.h.ownerRun = map[string]bool{}
	prev := beforeRemove
	beforeRemove = func(p string) { f.tr.add("remove:%s", filepath.Base(p)) }
	t.Cleanup(func() { beforeRemove = prev })
	return f
}

// followOwners makes the harness's owner check follow the app.
func (f *qfix) followOwners(ids ...string) {
	f.h.tweak = func(inner func(*Deps)) func(*Deps) {
		return func(d *Deps) {
			inner(d)
			d.Owners = func(o []string) (bool, string, error) {
				for _, x := range o {
					for _, id := range ids {
						if x == id && f.running {
							return true, x, nil
						}
					}
				}
				return false, "", nil
			}
		}
	}(f.h.tweak)
}

func (f *qfix) member(name string, main bool) memory.SetMember {
	return memory.SetMember{PID: 100, Name: name, Exe: "/x/" + name, Kind: memory.MemberApplication, Main: main, Policy: memory.PolicyRegular}
}

// app makes the bundle and the named parts of an app and the plan's view of them.
func (f *qfix) app(name, key, id string, parts ...string) (plan.Accepted, []plan.Accepted, plan.QuitPlan) {
	b := f.bundle(name, key, id)
	var accepted []plan.Accepted
	var paths []string
	for _, pn := range parts {
		it := f.part(pn, key, id)
		accepted = append(accepted, plan.Accepted{Item: it, Action: plan.ActionTrash, NeedsQuit: true})
		paths = append(paths, it.Path)
	}
	ba := plan.Accepted{Item: b, Action: plan.ActionTrash, NeedsQuit: true}
	qp := plan.QuitPlan{AppKey: key, Name: name, BundleID: id, BundlePath: b.Path, BundleItem: b.ID, Identity: b.Identity,
		Parts: paths, Owners: []string{id}}
	return ba, accepted, qp
}

func (f *qfix) plan(quits []plan.QuitPlan, settings []plan.SettingsPlan, items ...plan.Accepted) *plan.Plan {
	p := &plan.Plan{ID: "plan-1", Accepted: plan.RunOrder(items), Quits: quits, Settings: settings}
	for _, q := range quits {
		p.QuitApps = append(p.QuitApps, q.AppKey)
	}
	for _, s := range settings {
		p.SettingsApps = append(p.SettingsApps, s.AppKey)
	}
	return p
}

func (f *qfix) run(dry bool, p *plan.Plan) ([]Result, Summary, error) {
	f.t.Helper()
	return f.h.run(p, dry)
}

func (f *qfix) mustRun(dry bool, p *plan.Plan) ([]Result, Summary) {
	f.t.Helper()
	res, sum, err := f.run(dry, p)
	if err != nil {
		f.t.Fatal(err)
	}
	return res, sum
}

func settingsOf(key, name, id, path string, reset ...string) plan.SettingsPlan {
	s := plan.SettingsPlan{AppKey: key, Name: name, BundleID: id, BundlePath: path}
	for _, k := range reset {
		s.Reset = append(s.Reset, plan.ResetEntry{Key: k, Short: strings.TrimPrefix(k, "kTCCService"), Plain: strings.TrimPrefix(k, "kTCCService")})
	}
	return s
}

// holds makes the permissions snapshot say that the app holds these services.
func (f *qfix) holds(path, id string, services ...string) {
	f.perms.snap = &perms.Snapshot{ID: "p-1", Apps: []perms.AppRef{{Key: "a1", Name: id, ID: id, Path: path}}}
	for _, s := range services {
		f.perms.snap.Rows = append(f.perms.snap.Rows, perms.Row{Source: perms.SourcePersonTCC, Service: s, Tie: perms.Tie{AppKey: "a1"}})
	}
}

func untouched(t *testing.T, f *qfix, paths ...string) {
	t.Helper()
	for _, p := range paths {
		if !exists(p) {
			t.Errorf("%s was removed", p)
		}
	}
	if n := f.tr.count("trash:") + f.tr.count("remove:"); n != 0 {
		t.Errorf("%d item(s) were touched: %v", n, f.tr.steps)
	}
}

// The whole flow in a Trash run: asked, quit, job stopped,
// re-check, what the permission reset needs is read, the bundle moves, then the
// parts, then the permission reset. Every line carries the plan, the app and the
// flow.
func TestQuitThenBundleThenPartsThenSettings(t *testing.T) {
	f := newQFix(t)
	f.perms.appID = "com.acme.foo"
	f.followOwners("com.acme.foo")
	b, parts, qp := f.app("Foo", "k1", "com.acme.foo", "com.acme.foo.data")
	f.apps.set = memory.QuitSet{Members: []memory.SetMember{f.member("Foo", true)}}
	qp.Jobs = []plan.JobFact{{Label: "com.acme.foo.agent", Loaded: startup.Yes}}
	f.jobs.rows = []startup.Row{{ID: "r1", Domain: "gui", Match: startup.MatchProgram, Label: "com.acme.foo.agent", App: "com.acme.foo",
		AppPath: b.Item.Path, Loaded: startup.Yes, LoadedFrom: b.Item.Path + "/Contents/Library/LaunchAgents/x.plist", Kind: startup.KindAgent, Scope: "user"}}
	sp := settingsOf("k1", "Foo", "com.acme.foo", b.Item.Path, "kTCCServiceCamera", "kTCCServiceMicrophone")
	sp.Stop = qp.Jobs
	sp.Left = []plan.LeftEntry{{Plain: "Location Services", Pane: "location"}}
	f.holds(b.Item.Path, "com.acme.foo", "kTCCServiceCamera", "kTCCServiceMicrophone", "kTCCServiceCalendar")
	p := f.plan([]plan.QuitPlan{qp}, []plan.SettingsPlan{sp}, append(parts, b)...)

	res, sum := f.mustRun(false, p)
	m := byID(res)
	want(t, m["Foo"], Trashed, "")
	want(t, m["com.acme.foo.data"], Trashed, "")
	if sum.Quits != 1 || sum.Settings != 1 || sum.Trashed != 2 {
		t.Errorf("summary %+v", sum)
	}
	// The order of the steps.
	order := []string{"ask:Foo", "stop:com.acme.foo.agent", "clear", "readapp:Foo.app", "trash:Foo.app", "trash:com.acme.foo.data", "reset:kTCCServiceCamera,kTCCServiceMicrophone"}
	last := -1
	for _, s := range order {
		i := f.tr.index(s)
		if i < 0 || i < last {
			t.Fatalf("%q out of order in %v", s, f.tr.steps)
		}
		last = i
	}
	// The job is stopped once: the settings phase does not stop it again.
	if f.tr.count("stop:") != 1 {
		t.Errorf("stopped %d times: %v", f.tr.count("stop:"), f.tr.steps)
	}
	// The permission that was not named is never reset.
	for _, r := range f.perms.resets {
		for _, s := range r {
			if s == "kTCCServiceCalendar" {
				t.Errorf("an unnamed service was reset")
			}
		}
	}
	if !reflect.DeepEqual(f.perms.plans, []string{"plan-1"}) || f.perms.appKeys[0] != "a1" {
		t.Errorf("plans %v keys %v", f.perms.plans, f.perms.appKeys)
	}
	// Lines.
	if len(f.led.quits) != 2 || f.led.quits[0].State != records.QuitAsked || f.led.quits[1].State != records.QuitDone {
		t.Fatalf("quit lines %+v", f.led.quits)
	}
	for _, q := range f.led.quits {
		if q.Plan != "plan-1" || q.AppKey != "k1" || q.Via != records.ViaUninstall {
			t.Errorf("quit line %+v", q)
		}
	}
	if len(f.led.startups) != 2 || f.led.startups[0].State != records.StartupAsked || f.led.startups[1].State != records.StartupDone ||
		f.led.startups[0].Plan != "plan-1" || f.led.startups[0].Action != startup.ActionStopJob || f.led.startups[0].Label != "com.acme.foo.agent" {
		t.Errorf("startup lines %+v", f.led.startups)
	}
	if len(f.led.startups[1].Runs) != 1 || strings.Contains(f.led.startups[1].Runs[0].Form, "KeepAlive") {
		t.Errorf("runs %+v", f.led.startups[1].Runs)
	}
	// Reports.
	if len(f.reports) != 1 || f.reports[0].State != "quit" || !reflect.DeepEqual(f.reports[0].Asked, []string{"Foo"}) ||
		len(f.reports[0].Jobs) != 1 || f.reports[0].Jobs[0].State != "done" {
		t.Errorf("quit reports %+v", f.reports)
	}
	if len(f.setRep) != 1 || len(f.setRep[0].Resets) != 2 || f.setRep[0].Resets[0].State != "gone" ||
		!reflect.DeepEqual(f.setRep[0].Left, sp.Left) {
		t.Errorf("settings reports %+v", f.setRep)
	}
	// The reset names the app after its bundle left: the app was read before the
	// move, and the index the reset asks was given that app, at its old path.
	if len(f.perms.readPaths) != 1 || f.perms.readPaths[0] != b.Item.Path {
		t.Errorf("read before the move: %v", f.perms.readPaths)
	}
	if len(f.perms.indexed) != 1 || f.perms.indexed[0].BundleID != "com.acme.foo" || f.perms.indexed[0].Path != b.Item.Path {
		t.Errorf("the carried app: %+v", f.perms.indexed)
	}
	if f.tr.count("readapp:") != 1 || f.tr.index("readapp:Foo.app") > f.tr.index("trash:Foo.app") {
		t.Errorf("the app was not read before its bundle moved: %v", f.tr.steps)
	}
}

// No item of any app is touched before the quit phase of all apps has ended.
func TestNoItemIsTouchedBeforeEveryQuitEnded(t *testing.T) {
	f := newQFix(t)
	f.followOwners("com.acme.foo", "com.acme.bar")
	b1, p1, q1 := f.app("Foo", "k1", "com.acme.foo", "foo.data")
	b2, p2, q2 := f.app("Bar", "k2", "com.acme.bar", "bar.data")
	f.apps.set = memory.QuitSet{Members: []memory.SetMember{f.member("Foo", true)}}
	p := f.plan([]plan.QuitPlan{q1, q2}, nil, append(append(p1, p2...), b1, b2)...)
	f.mustRun(false, p)
	firstRemove := f.tr.index("trash:")
	lastQuit := -1
	for i, s := range f.tr.steps {
		if strings.HasPrefix(s, "ask:") || s == "clear" {
			lastQuit = i
		}
	}
	if firstRemove < 0 || lastQuit < 0 || lastQuit > firstRemove {
		t.Errorf("steps %v", f.tr.steps)
	}
	if f.tr.count("ask:") != 2 {
		t.Errorf("asked %d apps: %v", f.tr.count("ask:"), f.tr.steps)
	}
}

// Nothing of the app runs: nothing is asked, no quit line is written, and the
// items go.
func TestAppThatDoesNotRunIsNotAsked(t *testing.T) {
	f := newQFix(t)
	f.running = false
	b, parts, qp := f.app("Foo", "k1", "com.acme.foo", "foo.data")
	f.apps.quits = []memory.UninstallResult{{State: memory.StateGone}}
	p := f.plan([]plan.QuitPlan{qp}, nil, append(parts, b)...)
	res, sum := f.mustRun(false, p)
	want(t, byID(res)["Foo"], Trashed, "")
	if f.tr.count("ask:") != 0 || len(f.led.quits) != 0 || sum.Quits != 0 {
		t.Errorf("asked: %v lines %+v quits %d", f.tr.steps, f.led.quits, sum.Quits)
	}
	if len(f.reports) != 1 || f.reports[0].State != "gone" {
		t.Errorf("%+v", f.reports)
	}
}

// Every rule that forbids the quit skips every item of the app, with the rule's
// reason, and nothing is asked or moved. The other app goes on.
func TestRefusedQuitSkipsTheWholeApp(t *testing.T) {
	for _, tc := range []struct {
		name string
		res  memory.UninstallResult
		err  error
		want string
	}{
		{"never rule", memory.UninstallResult{State: memory.StateRefused, Reason: memory.UninstallRefused, Detail: "it is a protected app"}, nil, ReasonQuitRefused},
		{"this session", memory.UninstallResult{State: memory.StateRefused, Reason: memory.UninstallThisSession, Detail: "it runs Preen"}, nil, ReasonThisSession},
		{"changed", memory.UninstallResult{State: memory.StateRefused, Reason: memory.ReasonChanged, Detail: "another pid"}, nil, ReasonChanged},
		{"busy", memory.UninstallResult{State: memory.StateRefused, Reason: memory.ReasonBusy, Detail: "under way"}, nil, ReasonOwnerRunning},
		{"request failed", memory.UninstallResult{State: memory.StateFailed, Reason: memory.ReasonNotSent, Detail: "no"}, nil, ReasonOwnerRunning},
		{"cannot be read", memory.UninstallResult{}, errors.New("process list"), ReasonOwnerUnknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newQFix(t)
			f.followOwners("com.acme.foo")
			b, parts, qp := f.app("Foo", "k1", "com.acme.foo", "foo.data")
			sh := f.shared("shared.data", "com.acme.shared", "k1", "k2")
			f.apps.quits, f.apps.quitErr = []memory.UninstallResult{tc.res}, tc.err
			sp := settingsOf("k1", "Foo", "com.acme.foo", b.Item.Path, "kTCCServiceCamera")
			p := f.plan([]plan.QuitPlan{qp}, []plan.SettingsPlan{sp},
				append(append(parts, plan.Accepted{Item: sh, Action: plan.ActionTrash}), b)...)
			res, sum := f.mustRun(false, p)
			m := byID(res)
			want(t, m["Foo"], Skipped, tc.want)
			want(t, m["foo.data"], Skipped, tc.want)
			want(t, m["shared.data"], Skipped, ReasonAppIncomplete)
			if !strings.Contains(m["Foo"].Detail, DetailNotQuit) {
				t.Errorf("detail %q", m["Foo"].Detail)
			}
			untouched(t, f, b.Item.Path, parts[0].Item.Path, sh.Path)
			if f.tr.count("stop:")+f.tr.count("reset:") != 0 || len(f.perms.resets) != 0 {
				t.Errorf("settings ran: %v", f.tr.steps)
			}
			if sum.Skipped != 3 || sum.Trashed != 0 || sum.Settings != 0 {
				t.Errorf("summary %+v", sum)
			}
			if len(f.reports) != 1 || f.reports[0].Reason != tc.want {
				t.Errorf("reports %+v", f.reports)
			}
		})
	}
}

// A refusal written in the plan is honoured without asking anything.
func TestAPlanThatRefusesTheQuitIsHonoured(t *testing.T) {
	f := newQFix(t)
	b, parts, qp := f.app("Foo", "k1", "com.acme.foo", "foo.data")
	qp.Refused = &plan.QuitRefusal{Reason: plan.ReasonThisSession, Detail: "above Preen"}
	res, _ := f.mustRun(false, f.plan([]plan.QuitPlan{qp}, nil, append(parts, b)...))
	want(t, byID(res)["Foo"], Skipped, ReasonThisSession)
	if f.apps.nQuit != 0 || f.apps.nSet != 0 {
		t.Error("something was asked")
	}
}

// An application of the set that the plan did not see and that is not inside
// the bundle is not asked: the whole app is skipped as changed.
func TestAnApplicationTheBundleDoesNotHoldIsNotQuit(t *testing.T) {
	f := newQFix(t)
	b, parts, qp := f.app("Foo", "k1", "com.acme.foo", "foo.data")
	stranger := f.member("Stranger", false)
	stranger.BundlePath = "/Applications/Stranger.app"
	inside := f.member("Helper", false)
	inside.BundlePath = b.Item.Path + "/Contents/Library/LoginItems/Helper.app"
	f.apps.members = []memory.SetMember{inside, stranger}
	res, _ := f.mustRun(false, f.plan([]plan.QuitPlan{qp}, nil, append(parts, b)...))
	want(t, byID(res)["Foo"], Skipped, ReasonChanged)
	if !reflect.DeepEqual(f.apps.accepted, []bool{true, false}) {
		t.Errorf("accepted %v", f.apps.accepted)
	}
	untouched(t, f, b.Item.Path)

	// The same member, seen by the plan, is accepted.
	f2 := newQFix(t)
	b, parts, qp = f2.app("Foo", "k1", "com.acme.foo", "foo.data")
	other := f2.member("Updater", false)
	other.BundlePath = filepath.Join(f2.home, "Library/Application Support/foo.data/Updater.app")
	other.PID, other.Start = 7, time.Unix(5, 0)
	qp.Running = []plan.RunFact{{PID: 7, Start: time.Unix(5, 0), Exe: other.Exe}}
	f2.apps.members = []memory.SetMember{other}
	f2.running = false
	f2.mustRun(false, f2.plan([]plan.QuitPlan{qp}, nil, append(parts, b)...))
	if !reflect.DeepEqual(f2.apps.accepted, []bool{true}) {
		t.Errorf("a member the plan saw was not accepted: %v %v", f2.apps.accepted, f2.apps.acceptWhy)
	}
}

// The bundle is not the one the plan saw: nothing is asked.
func TestAReplacedBundleIsNotQuit(t *testing.T) {
	f := newQFix(t)
	b, parts, qp := f.app("Foo", "k1", "com.acme.foo", "foo.data")
	mustRemoveAll(t, b.Item.Path)
	put(t, filepath.Join(b.Item.Path, "Contents", "Info.plist"), infoPlist("com.acme.foo"))
	res, _ := f.mustRun(false, f.plan([]plan.QuitPlan{qp}, nil, append(parts, b)...))
	want(t, byID(res)["Foo"], Skipped, ReasonChanged)
	if f.apps.nQuit != 0 || len(f.led.quits) != 0 {
		t.Error("something was asked of a bundle that is not the one the plan saw")
	}
}

// The app stays running: the person is asked, and a skip, no decider, a
// decider that fails, a timeout and an answer that is not one all leave every
// item where it is, with no job stopped and no permission reset.
func TestAnAppThatStaysIsSkippedUnlessThePersonDecides(t *testing.T) {
	still := memory.UninstallResult{State: memory.StateStillRunning, MainRunning: true, ForceOK: true,
		Remaining: []memory.SetMember{{Name: "Foo"}, {Name: "Foo Helper"}}}
	for name, set := range map[string]func(f *qfix){
		"skip":       func(f *qfix) { f.dec.answers = []Decision{DecisionSkip} },
		"no decider": func(f *qfix) {},
		"junk":       func(f *qfix) { f.dec.answers = []Decision{"maybe"} },
		"timeout": func(f *qfix) {
			f.dec.block = true
			f.wait = 30 * time.Millisecond
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newQFix(t)
			f.followOwners("com.acme.foo")
			b, parts, qp := f.app("Foo", "k1", "com.acme.foo", "foo.data")
			qp.Jobs = []plan.JobFact{{Label: "com.acme.foo.agent", Loaded: startup.Yes}}
			f.apps.quits = []memory.UninstallResult{still}
			sp := settingsOf("k1", "Foo", "com.acme.foo", b.Item.Path, "kTCCServiceCamera")
			set(f)
			if name == "no decider" {
				f.h.tweak = func(inner func(*Deps)) func(*Deps) {
					return func(d *Deps) { inner(d); d.Decide = nil }
				}(f.h.tweak)
			}
			res, sum := f.mustRun(false, f.plan([]plan.QuitPlan{qp}, []plan.SettingsPlan{sp}, append(parts, b)...))
			m := byID(res)
			want(t, m["Foo"], Skipped, ReasonOwnerRunning)
			want(t, m["foo.data"], Skipped, ReasonOwnerRunning)
			if !strings.Contains(m["Foo"].Detail, "Foo Helper") {
				t.Errorf("detail %q", m["Foo"].Detail)
			}
			untouched(t, f, b.Item.Path, parts[0].Item.Path)
			if f.tr.count("stop:") != 0 || len(f.perms.resets) != 0 || f.apps.nForce != 0 {
				t.Errorf("steps %v", f.tr.steps)
			}
			if sum.Quits != 1 || sum.Skipped != 2 {
				t.Errorf("summary %+v", sum)
			}
			if len(f.reports) != 1 || f.reports[0].State != "skipped" {
				t.Errorf("reports %+v", f.reports)
			}
			// What the person was shown.
			if name == "skip" || name == "junk" {
				want := Pending{Plan: "plan-1", AppKey: "k1", Name: "Foo", Running: []string{"Foo", "Foo Helper"}, MainRunning: true, ForceOK: true, TryAgainLeft: true}
				if len(f.dec.asked) != 1 {
					t.Fatalf("asked %+v", f.dec.asked)
				}
				got := f.dec.asked[0]
				if got.Deadline.IsZero() || time.Until(got.Deadline) > DecisionWindow {
					t.Errorf("the deadline of the wait is %v", got.Deadline)
				}
				got.Deadline = time.Time{}
				if !reflect.DeepEqual(got, want) {
					t.Errorf("asked %+v", f.dec.asked)
				}
			}
		})
	}
}

// Try Again asks once more. The second try is the last: a second Try Again is a
// skip.
func TestTryAgainAsksOnceMore(t *testing.T) {
	f := newQFix(t)
	f.followOwners("com.acme.foo")
	b, parts, qp := f.app("Foo", "k1", "com.acme.foo", "foo.data")
	still := memory.UninstallResult{State: memory.StateStillRunning, MainRunning: true, ForceOK: true, Remaining: []memory.SetMember{{Name: "Foo"}}}
	f.apps.quits = []memory.UninstallResult{still, {State: memory.StateQuit}}
	f.dec.answers = []Decision{DecisionTryAgain}
	res, sum := f.mustRun(false, f.plan([]plan.QuitPlan{qp}, nil, append(parts, b)...))
	want(t, byID(res)["Foo"], Trashed, "")
	if f.apps.nQuit != 2 || sum.Quits != 1 || len(f.dec.asked) != 1 {
		t.Errorf("asks %d quits %d questions %d", f.apps.nQuit, sum.Quits, len(f.dec.asked))
	}

	g := newQFix(t)
	g.followOwners("com.acme.foo")
	b, parts, qp = g.app("Foo", "k1", "com.acme.foo", "foo.data")
	g.apps.quits = []memory.UninstallResult{still}
	g.dec.answers = []Decision{DecisionTryAgain, DecisionTryAgain}
	res, _ = g.mustRun(false, g.plan([]plan.QuitPlan{qp}, nil, append(parts, b)...))
	want(t, byID(res)["Foo"], Skipped, ReasonOwnerRunning)
	if g.apps.nQuit != 2 || len(g.dec.asked) != 2 || g.dec.asked[1].TryAgainLeft {
		t.Errorf("asks %d questions %+v", g.apps.nQuit, g.dec.asked)
	}
	untouched(t, g, b.Item.Path)
}

// Force Quit happens only after the person said so for that app, only when the
// main program stayed, and is followed by the jobs and the re-check.
func TestForceQuitOnlyOnTheDecisionAndOnlyWhenAllowed(t *testing.T) {
	still := memory.UninstallResult{State: memory.StateStillRunning, MainRunning: true, ForceOK: true, Remaining: []memory.SetMember{{Name: "Foo"}}}
	t.Run("forced", func(t *testing.T) {
		f := newQFix(t)
		f.followOwners("com.acme.foo")
		b, parts, qp := f.app("Foo", "k1", "com.acme.foo", "foo.data")
		qp.Jobs = []plan.JobFact{{Label: "com.acme.foo.agent", Loaded: startup.Yes}}
		f.jobs.rows = []startup.Row{{ID: "r1", Domain: "gui", Match: startup.MatchID, Label: "com.acme.foo.agent", App: "com.acme.foo",
			Loaded: startup.Yes, LoadedFrom: b.Item.Path + "/x.plist"}}
		f.apps.quits = []memory.UninstallResult{still}
		f.apps.force = memory.Result{State: memory.StateQuit, Force: true}
		f.dec.answers = []Decision{DecisionForce}
		res, _ := f.mustRun(false, f.plan([]plan.QuitPlan{qp}, nil, append(parts, b)...))
		want(t, byID(res)["Foo"], Trashed, "")
		if f.apps.nForce != 1 || f.apps.forceLines != 1 {
			t.Fatalf("forced %d times", f.apps.nForce)
		}
		order := []string{"ask:Foo", "force:Foo", "stop:com.acme.foo.agent", "clear", "trash:"}
		last := -1
		for _, s := range order {
			i := f.tr.index(s)
			if i < 0 || i < last {
				t.Fatalf("%q out of order in %v", s, f.tr.steps)
			}
			last = i
		}
		if len(f.reports) != 1 || f.reports[0].State != "force-quit" || !f.reports[0].Forced {
			t.Errorf("%+v", f.reports)
		}
		// The line of the force carries the plan and the app.
		forced := false
		for _, q := range f.led.quits {
			if q.Force && (q.Plan != "plan-1" || q.AppKey != "k1" || q.Via != records.ViaUninstall) {
				t.Errorf("force line %+v", q)
			}
			forced = forced || q.Force
		}
		if !forced {
			t.Error("no line for the force")
		}
	})
	t.Run("not allowed", func(t *testing.T) {
		f := newQFix(t)
		f.followOwners("com.acme.foo")
		b, parts, qp := f.app("Foo", "k1", "com.acme.foo", "foo.data")
		// The main program ended; only a helper stays, so there is nothing to force.
		f.apps.quits = []memory.UninstallResult{{State: memory.StateQuit}}
		f.apps.clears = [][]memory.SetMember{{{Name: "Foo Helper"}}}
		f.dec.answers = []Decision{DecisionForce}
		res, _ := f.mustRun(false, f.plan([]plan.QuitPlan{qp}, nil, append(parts, b)...))
		want(t, byID(res)["Foo"], Skipped, ReasonOwnerRunning)
		if f.apps.nForce != 0 {
			t.Error("force was used though the main program had ended")
		}
		if len(f.dec.asked) != 1 || f.dec.asked[0].MainRunning || f.dec.asked[0].ForceOK {
			t.Errorf("asked %+v", f.dec.asked)
		}
		untouched(t, f, b.Item.Path)
	})
	t.Run("never without a decision", func(t *testing.T) {
		f := newQFix(t)
		f.followOwners("com.acme.foo")
		b, parts, qp := f.app("Foo", "k1", "com.acme.foo", "foo.data")
		f.apps.quits = []memory.UninstallResult{still}
		res, _ := f.mustRun(false, f.plan([]plan.QuitPlan{qp}, nil, append(parts, b)...))
		want(t, byID(res)["Foo"], Skipped, ReasonOwnerRunning)
		if f.apps.nForce != 0 {
			t.Error("force without a decision")
		}
	})
	t.Run("still running after the force", func(t *testing.T) {
		f := newQFix(t)
		f.followOwners("com.acme.foo")
		b, parts, qp := f.app("Foo", "k1", "com.acme.foo", "foo.data")
		f.apps.quits = []memory.UninstallResult{still}
		f.apps.force = memory.Result{State: memory.StateQuit}
		f.apps.clears = [][]memory.SetMember{{{Name: "Foo Helper"}}}
		f.dec.answers = []Decision{DecisionForce}
		res, _ := f.mustRun(false, f.plan([]plan.QuitPlan{qp}, nil, append(parts, b)...))
		want(t, byID(res)["Foo"], Skipped, ReasonOwnerRunning)
		untouched(t, f, b.Item.Path)
	})
	t.Run("force refused by memory", func(t *testing.T) {
		f := newQFix(t)
		f.followOwners("com.acme.foo")
		b, parts, qp := f.app("Foo", "k1", "com.acme.foo", "foo.data")
		f.apps.quits = []memory.UninstallResult{still}
		f.apps.force = memory.Result{State: memory.StateRefused, Reason: memory.ReasonForceNotAllowed, Detail: "ask normally first"}
		f.dec.answers = []Decision{DecisionForce}
		res, _ := f.mustRun(false, f.plan([]plan.QuitPlan{qp}, nil, append(parts, b)...))
		want(t, byID(res)["Foo"], Skipped, ReasonOwnerRunning)
		untouched(t, f, b.Item.Path)
	})
}

// A helper that stays after the polite quit goes to the person too, with no
// force offered; one app that stays does not stop the next.
func TestOneAppThatStaysDoesNotStopTheNext(t *testing.T) {
	f := newQFix(t)
	f.followOwners("com.acme.foo", "com.acme.bar")
	b1, p1, q1 := f.app("Foo", "k1", "com.acme.foo", "foo.data")
	b2, p2, q2 := f.app("Bar", "k2", "com.acme.bar", "bar.data")
	f.apps.quits = []memory.UninstallResult{
		{State: memory.StateStillRunning, MainRunning: true, ForceOK: true, Remaining: []memory.SetMember{{Name: "Foo"}}},
		{State: memory.StateQuit},
	}
	res, sum := f.mustRun(false, f.plan([]plan.QuitPlan{q1, q2}, nil, append(append(p1, p2...), b1, b2)...))
	m := byID(res)
	want(t, m["Foo"], Skipped, ReasonOwnerRunning)
	want(t, m["foo.data"], Skipped, ReasonOwnerRunning)
	want(t, m["Bar"], Trashed, "")
	want(t, m["bar.data"], Trashed, "")
	if sum.Quits != 2 {
		t.Errorf("summary %+v", sum)
	}
}

// A line that cannot be written stops the run: the log failure of the quit
// asks nothing and skips every item.
func TestALogFailureOfTheQuitStopsTheRun(t *testing.T) {
	f := newQFix(t)
	f.followOwners("com.acme.foo")
	b, parts, qp := f.app("Foo", "k1", "com.acme.foo", "foo.data")
	f.led.failOn = "quit-asked"
	res, _, err := f.run(false, f.plan([]plan.QuitPlan{qp}, nil, append(parts, b)...))
	if err == nil {
		t.Fatal("no error")
	}
	for _, r := range res {
		want(t, r, Skipped, ReasonLogFailed)
	}
	untouched(t, f, b.Item.Path)
	if f.running != true {
		t.Error("the app was quit")
	}
}

// Seams that are missing: an app in the plan's quits is refused as quit-refused.
func TestWithoutTheSeamsNothingIsQuit(t *testing.T) {
	for name, set := range map[string]func(f *qfix){
		"no apps":   func(f *qfix) { f.noApps = true },
		"no ledger": func(f *qfix) { f.noLedg = true },
		"no jobs":   func(f *qfix) { f.noJobs = true },
		"no perms":  func(f *qfix) { f.noPerms = true },
	} {
		t.Run(name, func(t *testing.T) {
			f := newQFix(t)
			f.followOwners("com.acme.foo")
			set(f)
			b, parts, qp := f.app("Foo", "k1", "com.acme.foo", "foo.data")
			res, _ := f.mustRun(false, f.plan([]plan.QuitPlan{qp}, nil, append(parts, b)...))
			want(t, byID(res)["Foo"], Skipped, ReasonQuitRefused)
			untouched(t, f, b.Item.Path)
		})
	}
}

// A dry run asks, stops and resets nothing, writes no line, and reports every
// item of the running app as it would be after the quit.
func TestDryRunQuitsNothing(t *testing.T) {
	f := newQFix(t)
	f.followOwners("com.acme.foo")
	b, parts, qp := f.app("Foo", "k1", "com.acme.foo", "foo.data")
	qp.Jobs = []plan.JobFact{{Label: "com.acme.foo.agent", Loaded: startup.Yes}}
	f.apps.set = memory.QuitSet{Members: []memory.SetMember{f.member("Foo", true), {PID: 2, Name: "Foo Helper", Kind: memory.MemberOther}}}
	sp := settingsOf("k1", "Foo", "com.acme.foo", b.Item.Path, "kTCCServiceCamera")
	sp.Stop = qp.Jobs
	f.holds(b.Item.Path, "com.acme.foo", "kTCCServiceCamera")
	p := f.plan([]plan.QuitPlan{qp}, []plan.SettingsPlan{sp}, append(parts, b)...)
	before := snap(t, f.home, true)
	res, sum := f.mustRun(true, p)
	assertSame(t, before, snap(t, f.home, true))
	m := byID(res)
	for _, id := range []string{"Foo", "foo.data"} {
		want(t, m[id], Trashed, "")
		if !m[id].DryRun || !strings.Contains(m[id].Detail, "would first ask Foo to quit") ||
			!strings.Contains(m[id].Detail, "Foo, Foo Helper") || !strings.Contains(m[id].Detail, "com.acme.foo.agent") {
			t.Errorf("%s: %+v", id, m[id])
		}
	}
	if !strings.Contains(m["Foo"].Detail, "would reset: Camera") {
		t.Errorf("bundle detail %q", m["Foo"].Detail)
	}
	if f.apps.nQuit+f.apps.nClear+f.apps.nForce != 0 || len(f.jobs.stops) != 0 || len(f.perms.resets) != 0 || f.jobs.nTake != 0 {
		t.Errorf("a dry run acted: %v", f.tr.steps)
	}
	if len(f.led.quits)+len(f.led.startups)+len(f.led.perms) != 0 {
		t.Error("a dry run wrote lines")
	}
	if sum.Quits != 0 || sum.Settings != 0 || !sum.DryRun {
		t.Errorf("summary %+v", sum)
	}
	if len(f.reports) != 1 || f.reports[0].State != "would-quit" || !f.reports[0].DryRun ||
		len(f.reports[0].Jobs) != 1 || f.reports[0].Jobs[0].State != "would-stop" {
		t.Errorf("reports %+v", f.reports)
	}
	if len(f.setRep) != 1 || !f.setRep[0].DryRun || f.setRep[0].Resets[0].State != "would-reset" {
		t.Errorf("settings %+v", f.setRep)
	}
	if len(f.perms.dryResets) != 1 {
		t.Errorf("the dry run did not ask perms: %v", f.perms.dryResets)
	}
}

// A dry run still says "refused" when the running set refuses the app.
func TestDryRunReportsARefusal(t *testing.T) {
	f := newQFix(t)
	f.followOwners("com.acme.foo")
	b, parts, qp := f.app("Foo", "k1", "com.acme.foo", "foo.data")
	f.apps.set = memory.QuitSet{Refusal: &memory.Refusal{Reason: memory.UninstallThisSession, Detail: "above Preen"}}
	res, _ := f.mustRun(true, f.plan([]plan.QuitPlan{qp}, nil, append(parts, b)...))
	want(t, byID(res)["Foo"], Skipped, ReasonThisSession)
}

// A dry run of an app that is not running says nothing about quitting.
func TestDryRunOfAnAppThatDoesNotRun(t *testing.T) {
	f := newQFix(t)
	f.running = false
	b, parts, qp := f.app("Foo", "k1", "com.acme.foo", "foo.data")
	res, _ := f.mustRun(true, f.plan([]plan.QuitPlan{qp}, nil, append(parts, b)...))
	want(t, byID(res)["Foo"], Trashed, "")
	if byID(res)["Foo"].Detail != "" {
		t.Errorf("detail %q", byID(res)["Foo"].Detail)
	}
}

// A part that does not go after the bundle moved is a leftover: it does not keep
// the settings from running. The bundle is in the Trash and
// its permissions are reset all the same.
func TestAFailedPartAfterTheBundleMovedDoesNotKeepTheSettings(t *testing.T) {
	f := newQFix(t)
	f.running = false
	b, parts, qp := f.app("Foo", "k1", "com.acme.foo", "foo.data")
	f.h.mover = traceMover{tr: f.tr, inner: trash.Default(), fail: "foo.data"}
	sp := settingsOf("k1", "Foo", "com.acme.foo", b.Item.Path, "kTCCServiceCamera")
	f.holds(b.Item.Path, "com.acme.foo", "kTCCServiceCamera")
	f.apps.quits = []memory.UninstallResult{{State: memory.StateGone}}
	res, sum := f.mustRun(false, f.plan([]plan.QuitPlan{qp}, []plan.SettingsPlan{sp}, append(parts, b)...))
	m := byID(res)
	want(t, m["Foo"], Trashed, "")
	want(t, m["foo.data"], Failed, ReasonTrashFailed)
	if len(f.perms.resets) != 1 || sum.Settings != 1 || len(f.setRep) != 1 {
		t.Errorf("settings did not run: %v %+v", f.tr.steps, sum)
	}
	if exists(b.Item.Path) || !exists(parts[0].Item.Path) {
		t.Error("the bundle stayed or the part moved")
	}
}

// The permissions of another installed copy, which only has the same id, are
// not touched, and the person is pointed to System Settings.
func TestAnotherCopyKeepsItsPermissions(t *testing.T) {
	for _, dry := range []bool{true, false} {
		f := newQFix(t)
		f.running = false
		b, parts, qp := f.app("Foo", "k1", "com.acme.foo", "foo.data")
		sp := settingsOf("k1", "Foo", "com.acme.foo", b.Item.Path, "kTCCServiceCamera")
		f.holds("/Applications/Other/Foo.app", "com.acme.foo", "kTCCServiceCamera")
		f.apps.quits = []memory.UninstallResult{{State: memory.StateGone}}
		f.mustRun(dry, f.plan([]plan.QuitPlan{qp}, []plan.SettingsPlan{sp}, append(parts, b)...))
		if len(f.perms.resets) != 0 {
			t.Errorf("dry=%v: the other copy was reset: %v", dry, f.perms.resets)
		}
		if len(f.setRep) != 1 || len(f.setRep[0].Resets) != 1 || f.setRep[0].Resets[0].State != "refused" || len(f.setRep[0].Left) == 0 {
			t.Errorf("dry=%v: settings reports %+v", dry, f.setRep)
		}
	}
}

// A bundle that does not move keeps its permissions: its
// jobs were stopped before the move, so the result says which and that they start
// again at the next login; the permissions are not reset, its parts are refused
// as app-stays, and the cause and what was done anyway are kept apart.
func TestABundleThatDoesNotMoveKeepsItsPermissions(t *testing.T) {
	f := newQFix(t)
	f.running = false
	b, parts, qp := f.app("Foo", "k1", "com.acme.foo", "foo.data")
	f.h.mover = traceMover{tr: f.tr, inner: trash.Default(), fail: "Foo.app"}
	f.jobs.rows = []startup.Row{{ID: "r1", Domain: "gui", Match: startup.MatchProgram, Label: "com.acme.foo.agent", App: "com.acme.foo",
		Loaded: startup.Yes, LoadedFrom: b.Item.Path + "/a.plist"}}
	sp := settingsOf("k1", "Foo", "com.acme.foo", b.Item.Path, "kTCCServiceCamera")
	sp.Stop = []plan.JobFact{{Label: "com.acme.foo.agent", Loaded: startup.Yes}}
	f.holds(b.Item.Path, "com.acme.foo", "kTCCServiceCamera")
	f.apps.quits = []memory.UninstallResult{{State: memory.StateGone}}
	res, sum := f.mustRun(false, f.plan([]plan.QuitPlan{qp}, []plan.SettingsPlan{sp}, append(parts, b)...))
	m := byID(res)
	want(t, m["Foo"], Failed, ReasonTrashFailed)
	want(t, m["foo.data"], Skipped, ReasonAppStays)
	if m["foo.data"].Detail != DetailAppStays {
		t.Errorf("part detail %q", m["foo.data"].Detail)
	}
	if !reflect.DeepEqual(m["Foo"].StoppedJobs, []string{"com.acme.foo.agent"}) || m["Foo"].StoppedText != JobsText([]string{"com.acme.foo.agent"}) ||
		!strings.Contains(m["Foo"].StoppedText, "start again at the next login") {
		t.Errorf("stopped %v %q", m["Foo"].StoppedJobs, m["Foo"].StoppedText)
	}
	if d := m["Foo"].Detail; strings.Contains(d, "stopped") || strings.Contains(d, "reset") || strings.Contains(d, "Trash") {
		t.Errorf("the detail holds more than the cause: %q", d)
	}
	if len(f.perms.resets) != 0 || f.tr.count("reset") != 0 || sum.Settings != 0 {
		t.Errorf("permissions were reset: %v, summary %+v", f.tr.steps, sum)
	}
	if len(f.setRep) != 1 || len(f.setRep[0].Resets) != 0 || f.setRep[0].Detail != DetailSettingsAppStays ||
		len(f.setRep[0].Stops) != 1 || f.setRep[0].Stops[0].State != "done" {
		t.Errorf("settings report %+v", f.setRep)
	}
	if !exists(b.Item.Path) || !exists(parts[0].Item.Path) {
		t.Error("something of the app was moved")
	}
	// The log keeps what was done with the cause.
	last := f.h.logged[len(f.h.logged)-1]
	for _, r := range f.h.logged {
		if r.Item == "Foo" {
			last = r
		}
	}
	if !strings.Contains(last.Detail, "start again at the next login") {
		t.Errorf("log line %+v", last)
	}
}

// A permanent run: the bundle goes first, then the parts, then the permission
// reset, which needs the app as it was read before the bundle went.
func TestPermanentRunMovesTheBundleThenThePartsThenResets(t *testing.T) {
	f := newQFix(t)
	f.running = false
	f.followOwners("com.acme.foo")
	b, parts, qp := f.app("Foo", "k1", "com.acme.foo", "foo.data")
	b.Action = plan.ActionDeletePermanently
	for i := range parts {
		parts[i].Action = plan.ActionDeletePermanently
	}
	f.h.mover = failingMover{t}
	f.apps.quits = []memory.UninstallResult{{State: memory.StateGone}}
	sp := settingsOf("k1", "Foo", "com.acme.foo", b.Item.Path, "kTCCServiceCamera")
	f.holds(b.Item.Path, "com.acme.foo", "kTCCServiceCamera")
	f.h.tweak = func(inner func(*Deps)) func(*Deps) {
		return func(d *Deps) {
			inner(d)
			d.IsRoot = func() bool { return false }
		}
	}(f.h.tweak)
	p := f.plan([]plan.QuitPlan{qp}, []plan.SettingsPlan{sp}, append(parts, b)...)
	p.Removal = plan.RemovalDeletePermanently
	res, _ := f.mustRun(false, p)
	m := byID(res)
	want(t, m["Foo"], Deleted, "")
	want(t, m["foo.data"], Deleted, "")
	i, j, k := f.tr.index("reset:"), f.tr.index("remove:Foo.app"), f.tr.index("remove:foo.data")
	if i < 0 || j < 0 || k < 0 || !(j < k && k < i) {
		t.Errorf("order %v", f.tr.steps)
	}
	if f.tr.index("readapp:Foo.app") > j {
		t.Errorf("the app was read after its bundle went: %v", f.tr.steps)
	}
}

// A permanent bundle that is refused leaves the settings alone and the parts in
// place.
func TestPermanentBundleThatIsNotRemovableKeepsTheSettings(t *testing.T) {
	f := newQFix(t)
	f.running = false
	b, parts, qp := f.app("Foo", "k1", "com.acme.foo", "foo.data")
	b.Action = plan.ActionDeletePermanently
	parts[0].Action = plan.ActionDeletePermanently
	f.h.mover = failingMover{t}
	f.apps.quits = []memory.UninstallResult{{State: memory.StateGone}}
	sp := settingsOf("k1", "Foo", "com.acme.foo", b.Item.Path, "kTCCServiceCamera")
	f.h.tweak = func(inner func(*Deps)) func(*Deps) {
		return func(d *Deps) {
			inner(d)
			d.IsRoot = func() bool { return false }
		}
	}(f.h.tweak)
	prev := checkRemovable
	checkRemovable = func(context.Context, *fsxDir, string, scanner.Item) error { return errors.New("locked") }
	defer func() { checkRemovable = prev }()
	p := f.plan([]plan.QuitPlan{qp}, []plan.SettingsPlan{sp}, append(parts, b)...)
	p.Removal = plan.RemovalDeletePermanently
	res, _ := f.mustRun(false, p)
	m := byID(res)
	want(t, m["Foo"], Skipped, ReasonNotRemovable)
	want(t, m["foo.data"], Skipped, ReasonAppStays)
	if len(f.perms.resets) != 0 {
		t.Error("permissions were reset though the bundle could not go")
	}
}

// Read back: gone, still there and unknown, and a service the app no longer
// holds. A service that the plan did not name is never in the reset.
func TestResetResultsAreReadBack(t *testing.T) {
	f := newQFix(t)
	f.running = false
	b, parts, qp := f.app("Foo", "k1", "com.acme.foo", "foo.data")
	f.apps.quits = []memory.UninstallResult{{State: memory.StateGone}}
	sp := settingsOf("k1", "Foo", "com.acme.foo", b.Item.Path,
		"kTCCServiceCamera", "kTCCServiceMicrophone", "kTCCServiceAccessibility", "kTCCServiceCalendar", "kTCCServicePhotos")
	f.holds(b.Item.Path, "com.acme.foo", "kTCCServiceCamera", "kTCCServiceMicrophone", "kTCCServiceAccessibility", "kTCCServicePhotos", "kTCCServiceReminders")
	f.perms.answer = func(key string) perms.ResetItem {
		it := perms.ResetItem{Key: key, Service: strings.TrimPrefix(key, "kTCCService"), State: perms.ResetDone, Ran: true, Verified: records.VerifiedGone}
		switch key {
		case "kTCCServiceMicrophone":
			it.State, it.Reason, it.Verified = perms.ResetFailed, perms.ReasonResetLeft, records.VerifiedStillThere
		case "kTCCServiceAccessibility":
			it.Verified = records.VerifiedUnknown
		case "kTCCServicePhotos":
			it.State, it.Reason = perms.ResetFailed, perms.ReasonResetFailed
		}
		return it
	}
	f.mustRun(false, f.plan([]plan.QuitPlan{qp}, []plan.SettingsPlan{sp}, append(parts, b)...))
	if len(f.setRep) != 1 {
		t.Fatalf("%+v", f.setRep)
	}
	got := map[string]string{}
	for _, r := range f.setRep[0].Resets {
		got[r.Key] = r.State
	}
	wantStates := map[string]string{"kTCCServiceCamera": "gone", "kTCCServiceMicrophone": "still-there", "kTCCServiceAccessibility": "unknown",
		"kTCCServicePhotos": "failed", "kTCCServiceCalendar": "not-held"}
	if !reflect.DeepEqual(got, wantStates) {
		t.Errorf("states %v, want %v", got, wantStates)
	}
	for _, s := range f.perms.resets[0] {
		if s == "kTCCServiceReminders" || s == "kTCCServiceCalendar" {
			t.Errorf("reset %s", s)
		}
	}
}

// A permissions snapshot that cannot be taken, a missing seam and a plan that
// could not read the permissions never stop the uninstall, and never claim a
// reset.
func TestSettingsThatCannotBeDoneDoNotStopTheUninstall(t *testing.T) {
	for name, set := range map[string]func(f *qfix, sp *plan.SettingsPlan){
		"snapshot fails": func(f *qfix, _ *plan.SettingsPlan) { f.perms.takeErr = errors.New("no access") },
		"no seam":        func(f *qfix, _ *plan.SettingsPlan) { f.noPerms = true },
		"reset all": func(f *qfix, sp *plan.SettingsPlan) {
			sp.Reset, sp.ResetAll = nil, true
			f.perms.allFn = func() (perms.ResetResult, error) {
				return perms.ResetResult{State: perms.ResetRefused, Reason: perms.ReasonIndexUnsure, Detail: "not complete"}, nil
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newQFix(t)
			f.running = false
			b, parts, qp := f.app("Foo", "k1", "com.acme.foo", "foo.data")
			f.apps.quits = []memory.UninstallResult{{State: memory.StateGone}}
			sp := settingsOf("k1", "Foo", "com.acme.foo", b.Item.Path, "kTCCServiceCamera")
			set(f, &sp)
			quits := []plan.QuitPlan{qp}
			if f.noPerms {
				quits = nil // an executor without Perms has no Apps either
			}
			res, _ := f.mustRun(false, f.plan(quits, []plan.SettingsPlan{sp}, append(parts, b)...))
			want(t, byID(res)["Foo"], Trashed, "")
			if len(f.perms.resets) != 0 || (f.perms.allCalls != 0 && name != "reset all") {
				t.Error("a reset ran")
			}
			if len(f.setRep) != 1 {
				t.Fatalf("%+v", f.setRep)
			}
			for _, r := range f.setRep[0].Resets {
				if r.State == "gone" || r.State == "unknown" {
					t.Errorf("claimed %+v", r)
				}
			}
			if name == "reset all" && f.setRep[0].Detail == "" {
				t.Error("no word about the permissions that could not be read")
			}
		})
	}
}

// A log failure of the reset ends the run with the error, after the bundle and its
// parts: the reset is the last step of the app now.
func TestALogFailureOfTheResetStopsTheRun(t *testing.T) {
	f := newQFix(t)
	f.running = false
	b, parts, qp := f.app("Foo", "k1", "com.acme.foo", "foo.data")
	f.apps.quits = []memory.UninstallResult{{State: memory.StateGone}}
	sp := settingsOf("k1", "Foo", "com.acme.foo", b.Item.Path, "kTCCServiceCamera")
	f.holds(b.Item.Path, "com.acme.foo", "kTCCServiceCamera")
	f.perms.resErr = fmt.Errorf("%w: disk full", perms.ErrLog)
	res, _, err := f.run(false, f.plan([]plan.QuitPlan{qp}, []plan.SettingsPlan{sp}, append(parts, b)...))
	if err == nil {
		t.Fatal("no error")
	}
	want(t, byID(res)["Foo"], Trashed, "")
	if exists(b.Item.Path) {
		t.Error("the bundle stayed")
	}
}

// Settings without a quit: the jobs of the app are stopped before the bundle.
func TestSettingsStopTheNamedJobsOnly(t *testing.T) {
	f := newQFix(t)
	f.running = false
	b, parts, _ := f.app("Foo", "k1", "com.acme.foo", "foo.data")
	f.jobs.rows = []startup.Row{
		{ID: "r1", Domain: "gui", Match: startup.MatchProgram, Label: "named", App: "com.acme.foo", Loaded: startup.Yes, LoadedFrom: b.Item.Path + "/a.plist"},
		{ID: "r2", Domain: "gui", Match: startup.MatchProgram, Label: "stranger", App: "com.acme.foo", Loaded: startup.Yes, LoadedFrom: b.Item.Path + "/b.plist"},
		{ID: "r3", Domain: "gui", Match: startup.MatchProgram, Label: "idle", App: "com.acme.foo", Loaded: startup.No},
	}
	sp := settingsOf("k1", "Foo", "com.acme.foo", b.Item.Path)
	sp.Stop = []plan.JobFact{{Label: "named", Loaded: startup.Yes}, {Label: "idle", Loaded: startup.Yes}}
	res, _ := f.mustRun(false, f.plan(nil, []plan.SettingsPlan{sp}, append(parts, b)...))
	want(t, byID(res)["Foo"], Trashed, "")
	if !reflect.DeepEqual(f.jobs.stops, []string{"named"}) {
		t.Errorf("stopped %v", f.jobs.stops)
	}
	if f.tr.index("stop:named") > f.tr.index("trash:Foo.app") {
		t.Errorf("order %v", f.tr.steps)
	}
}

// The launch-agent part: its job is stopped before the plist moves, for every
// uninstall, and a job that cannot be stopped keeps the plist in place.
func TestLaunchAgentJobIsStoppedBeforeThePlistMoves(t *testing.T) {
	mk := func(t *testing.T) (*qfix, plan.Accepted, plan.Accepted) {
		f := newQFix(t)
		f.running = false
		b := f.bundle("Foo", "k1", "com.acme.foo")
		it := f.part("com.acme.foo.plist", "k1", "com.acme.foo")
		it.Part = catalogue.PartLaunchAgent
		f.items[it.ID] = it
		f.jobs.rows = []startup.Row{{ID: "r1", Domain: "gui", Match: startup.MatchProgram, Label: "com.acme.foo.agent", App: "com.acme.foo", Kind: startup.KindAgent,
			Plist: it.Path, Loaded: startup.Yes, LoadedFrom: it.Path}}
		return f, plan.Accepted{Item: it, Action: plan.ActionTrash}, plan.Accepted{Item: b, Action: plan.ActionTrash}
	}
	t.Run("stopped first, with lines", func(t *testing.T) {
		f, agent, b := mk(t)
		res, sum := f.mustRun(false, f.plan(nil, nil, agent, b))
		want(t, byID(res)["com.acme.foo.plist"], Trashed, "")
		if f.tr.index("stop:com.acme.foo.agent") < 0 || f.tr.index("stop:com.acme.foo.agent") > f.tr.index("trash:com.acme.foo.plist") {
			t.Errorf("order %v", f.tr.steps)
		}
		if len(f.led.startups) != 2 || f.led.startups[0].Plan != "plan-1" || f.led.startups[0].Plist != agent.Item.Path {
			t.Errorf("lines %+v", f.led.startups)
		}
		// The bundle goes first, so the job is stopped before the bundle
		// moves too: afterwards launchd no longer ties it to the app.
		if f.tr.index("stop:com.acme.foo.agent") > f.tr.index("trash:Foo.app") || f.tr.count("stop:") != 1 {
			t.Errorf("the job was not stopped before the bundle moved, or twice: %v", f.tr.steps)
		}
		if sum.Settings != 0 || sum.Quits != 0 {
			t.Errorf("summary %+v", sum)
		}
	})
	t.Run("a failed stop moves nothing", func(t *testing.T) {
		f, agent, b := mk(t)
		f.jobs.stop = func(row startup.Row) startup.StopResult {
			return startup.StopResult{State: startup.ResultFailed, Reason: startup.ReasonStopFailed, Detail: "launchd still has the job loaded", Label: row.Label}
		}
		res, _ := f.mustRun(false, f.plan(nil, nil, agent, b))
		m := byID(res)
		want(t, m["com.acme.foo.plist"], Skipped, ReasonJobNotStopped)
		want(t, m["Foo"], Trashed, "") // the bundle went first; the plist is a leftover
		if !exists(agent.Item.Path) {
			t.Error("the plist moved")
		}
		if len(f.led.startups) != 1 || f.led.startups[0].State != records.StartupFailed {
			t.Errorf("lines %+v", f.led.startups)
		}
	})
	t.Run("not loaded", func(t *testing.T) {
		f, agent, b := mk(t)
		f.jobs.rows[0].Loaded = startup.No
		res, _ := f.mustRun(false, f.plan(nil, nil, agent, b))
		want(t, byID(res)["com.acme.foo.plist"], Trashed, "")
		if len(f.jobs.stops) != 0 {
			t.Error("stopped a job that is not loaded")
		}
	})
	t.Run("list cannot be read", func(t *testing.T) {
		f, agent, b := mk(t)
		f.jobs.takeErr = errors.New("launchctl")
		res, _ := f.mustRun(false, f.plan(nil, nil, agent, b))
		want(t, byID(res)["com.acme.foo.plist"], Skipped, ReasonJobNotStopped)
	})
	t.Run("log failure", func(t *testing.T) {
		f, agent, b := mk(t)
		f.led.failOn = "startup-asked"
		res, _, err := f.run(false, f.plan(nil, nil, agent, b))
		if err == nil {
			t.Fatal("no error")
		}
		want(t, byID(res)["com.acme.foo.plist"], Skipped, ReasonLogFailed)
		if !exists(agent.Item.Path) {
			t.Error("the plist moved")
		}
	})
	t.Run("no job control in an uninstall: not moved", func(t *testing.T) {
		f, agent, b := mk(t)
		f.noJobs = true
		res, _ := f.mustRun(false, f.plan(nil, nil, agent, b))
		m := byID(res)
		want(t, m["com.acme.foo.plist"], Skipped, ReasonJobNotStopped)
		want(t, m["Foo"], Trashed, "")
		if !strings.Contains(m["com.acme.foo.plist"].Detail, DetailNoJobControl) || !exists(agent.Item.Path) {
			t.Errorf("%+v", m["com.acme.foo.plist"])
		}
	})
	t.Run("no job control, no ledger: not moved", func(t *testing.T) {
		f, agent, b := mk(t)
		f.noLedg = true
		res, _ := f.mustRun(false, f.plan(nil, nil, agent, b))
		want(t, byID(res)["com.acme.foo.plist"], Skipped, ReasonJobNotStopped)
	})
	t.Run("no job control and no bundle in the plan: not moved either", func(t *testing.T) {
		f, agent, _ := mk(t)
		f.noJobs = true
		res, _ := f.mustRun(false, f.plan(nil, nil, agent))
		want(t, byID(res)["com.acme.foo.plist"], Skipped, ReasonJobNotStopped)
		if !exists(agent.Item.Path) {
			t.Error("the plist moved without job control")
		}
	})
	t.Run("loaded job the tie rules do not cover", func(t *testing.T) {
		f, agent, b := mk(t)
		f.jobs.rows[0].App = "" // tied to no app: JobsOfApp does not list it
		f.jobs.rows[0].Match = ""
		res, _ := f.mustRun(false, f.plan(nil, nil, agent, b))
		m := byID(res)
		want(t, m["com.acme.foo.plist"], Skipped, ReasonJobNotStopped)
		if !exists(agent.Item.Path) || len(f.jobs.stops) != 0 {
			t.Errorf("moved or stopped: %v", f.jobs.stops)
		}
		// Not loaded: moved.
		g, agent, b := mk(t)
		g.jobs.rows[0].App, g.jobs.rows[0].Match, g.jobs.rows[0].Loaded = "", "", startup.No
		res, _ = g.mustRun(false, g.plan(nil, nil, agent, b))
		want(t, byID(res)["com.acme.foo.plist"], Trashed, "")
	})
	t.Run("dry run", func(t *testing.T) {
		f, agent, b := mk(t)
		res, _ := f.mustRun(true, f.plan(nil, nil, agent, b))
		r := byID(res)["com.acme.foo.plist"]
		want(t, r, Trashed, "")
		if !strings.Contains(r.Detail, "would first stop its login item com.acme.foo.agent") || len(f.jobs.stops) != 0 || len(f.led.startups) != 0 {
			t.Errorf("%+v stops %v", r, f.jobs.stops)
		}
	})
}

// The restated fields must be the plan's.
func TestCheckRestated(t *testing.T) {
	p := &plan.Plan{QuitApps: []string{"k1", "k2"}, SettingsApps: []string{"k1"}}
	for _, c := range []struct {
		name string
		r    Restated
		err  error
	}{
		{"same", Restated{QuitApps: []string{"k2", "k1"}, SettingsApps: []string{"k1"}}, nil},
		{"quit differs", Restated{QuitApps: []string{"k1"}, SettingsApps: []string{"k1"}}, ErrQuitMismatch},
		{"quit absent", Restated{SettingsApps: []string{"k1"}}, ErrQuitMismatch},
		{"quit extra", Restated{QuitApps: []string{"k1", "k2", "k3"}, SettingsApps: []string{"k1"}}, ErrQuitMismatch},
		{"settings differ", Restated{QuitApps: []string{"k1", "k2"}, SettingsApps: []string{"k2"}}, ErrSettingsMismatch},
		{"settings absent", Restated{QuitApps: []string{"k1", "k2"}}, ErrSettingsMismatch},
	} {
		if err := CheckRestated(p, c.r); !errors.Is(err, c.err) {
			t.Errorf("%s: %v, want %v", c.name, err, c.err)
		}
	}
	// A plan without the fields accepts an absent restatement and nothing else.
	empty := &plan.Plan{}
	if err := CheckRestated(empty, Restated{}); err != nil {
		t.Errorf("empty: %v", err)
	}
	if err := CheckRestated(empty, Restated{QuitApps: []string{"k1"}}); !errors.Is(err, ErrQuitMismatch) {
		t.Errorf("a quit the plan does not hold: %v", err)
	}
	if err := CheckRestated(nil, Restated{}); err == nil {
		t.Error("nil plan")
	}
}

// A plan without quits and settings never touches any seam, even when they are
// all set.
func TestAPlanWithoutQuitsNeverUsesTheSeams(t *testing.T) {
	f := newQFix(t)
	f.running = false
	part := f.part("com.acme.foo.data", "k1", "com.acme.foo")
	res, sum := f.mustRun(false, f.plan(nil, nil, plan.Accepted{Item: part, Action: plan.ActionTrash}))
	want(t, byID(res)["com.acme.foo.data"], Trashed, "")
	if f.apps.nSet+f.apps.nQuit+f.apps.nClear+f.jobs.nTake != 0 || len(f.led.quits)+len(f.led.startups)+len(f.led.perms) != 0 {
		t.Errorf("seams used: %v", f.tr.steps)
	}
	if sum.Quits != 0 || sum.Settings != 0 {
		t.Errorf("summary %+v", sum)
	}
}

// The quit phase only looks at apps whose bundle is in the plan.
func TestAQuitEntryWithoutItsBundleIsIgnored(t *testing.T) {
	f := newQFix(t)
	_, parts, qp := f.app("Foo", "k1", "com.acme.foo", "foo.data")
	f.running = false
	res, _ := f.mustRun(false, f.plan([]plan.QuitPlan{qp}, nil, parts...))
	want(t, byID(res)["foo.data"], Trashed, "")
	if f.apps.nQuit != 0 || f.apps.nSet != 0 {
		t.Error("an app without its bundle was looked at")
	}
}

func mustRemoveAll(t *testing.T, p string) {
	t.Helper()
	if err := removeAll(p); err != nil {
		t.Fatal(err)
	}
}

type fsxDir = fsx.Dir

// settingsOnly makes a plan with the settings of one app and no quit.
func (f *qfix) settingsOnly(sp plan.SettingsPlan, items ...plan.Accepted) *plan.Plan {
	return f.plan(nil, []plan.SettingsPlan{sp}, items...)
}

// The settings report never says that a permission was reset unless tccutil
// really ran and took the request, and one that macOS took and Preen could not
// check is never called reset.
func TestTheReportNeverClaimsAResetThatDidNotRun(t *testing.T) {
	for name, setup := range map[string]func(f *qfix, sp *plan.SettingsPlan, b plan.Accepted){
		"only reset all, refused": func(f *qfix, sp *plan.SettingsPlan, b plan.Accepted) {
			sp.Reset, sp.ResetAll = nil, true
			f.holds(b.Item.Path, "com.acme.foo")
			f.perms.allFn = func() (perms.ResetResult, error) {
				return perms.ResetResult{State: perms.ResetRefused, Items: []perms.ResetItem{{Key: "All", Service: "All", State: perms.ResetRefused,
					Reason: perms.ReasonSeveralCopies}}}, nil
			}
		},
		"only reset all, tccutil failed": func(f *qfix, sp *plan.SettingsPlan, b plan.Accepted) {
			sp.Reset, sp.ResetAll = nil, true
			f.holds(b.Item.Path, "com.acme.foo")
			f.perms.allFn = func() (perms.ResetResult, error) {
				return perms.ResetResult{State: perms.ResetFailed, Items: []perms.ResetItem{{Key: "All", Service: "All", State: perms.ResetFailed,
					Ran: true, Exit: 1, Reason: perms.ReasonResetFailed}}}, nil
			}
		},
		"only the Local Network entry": func(f *qfix, sp *plan.SettingsPlan, b plan.Accepted) {
			sp.Reset = nil
			sp.Left = []plan.LeftEntry{{Plain: "Local Network", Pane: "local-network"}}
		},
		"no Perms": func(f *qfix, sp *plan.SettingsPlan, b plan.Accepted) { f.noPerms = true },
		"the snapshot fails": func(f *qfix, sp *plan.SettingsPlan, b plan.Accepted) {
			f.perms.takeErr = errors.New("no access")
		},
		"the app cannot be read before the move": func(f *qfix, sp *plan.SettingsPlan, b plan.Accepted) {
			f.perms.readErr = errors.New("no list")
		},
		"every service not held": func(f *qfix, sp *plan.SettingsPlan, b plan.Accepted) {
			f.holds(b.Item.Path, "com.acme.foo", "kTCCServiceReminders")
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newQFix(t)
			f.running = false
			b, parts, _ := f.app("Foo", "k1", "com.acme.foo", "foo.data")
			sp := settingsOf("k1", "Foo", "com.acme.foo", b.Item.Path, "kTCCServiceCamera")
			setup(f, &sp, b)
			res, _ := f.mustRun(false, f.settingsOnly(sp, append(parts, b)...))
			want(t, byID(res)["Foo"], Trashed, "")
			for _, rep := range f.setRep {
				for _, r := range rep.Resets {
					if r.State == "gone" || r.State == "unknown" {
						t.Errorf("the report claims a reset: %+v", r)
					}
				}
			}
		})
	}
}

// A reset that macOS took and that Preen could not read back is "unknown", and its
// words are "macOS took the reset; Preen could not check it". It is never in the
// list of what was reset.
func TestAResetThatCouldNotBeCheckedIsNeverCalledReset(t *testing.T) {
	f := newQFix(t)
	f.running = false
	b, parts, qp := f.app("Foo", "k1", "com.acme.foo", "foo.data")
	f.apps.quits = []memory.UninstallResult{{State: memory.StateGone}}
	sp := settingsOf("k1", "Foo", "com.acme.foo", b.Item.Path, "kTCCServiceCamera")
	f.holds(b.Item.Path, "com.acme.foo", "kTCCServiceCamera")
	f.perms.answer = func(k string) perms.ResetItem {
		return perms.ResetItem{Key: k, Service: "Camera", State: perms.ResetDone, Ran: true, Verified: records.VerifiedUnknown, Reason: perms.ReasonUnverified,
			Detail: "something long that perms says"}
	}
	f.mustRun(false, f.plan([]plan.QuitPlan{qp}, []plan.SettingsPlan{sp}, append(parts, b)...))
	if len(f.setRep) != 1 || len(f.setRep[0].Resets) != 1 {
		t.Fatalf("%+v", f.setRep)
	}
	r := f.setRep[0].Resets[0]
	if r.State != "unknown" || r.Detail != "macOS took the reset; Preen could not check it" {
		t.Errorf("%+v", r)
	}
	if ResetUncheckedText != "macOS took the reset; Preen could not check it" {
		t.Errorf("the words changed: %q", ResetUncheckedText)
	}
}

// The result of a bundle that stays says which jobs of its app were stopped and
// that they start again at the next login, apart from the cause. Nothing is said
// of resets or of the Trash: the permissions and the parts are left alone.
func TestTheResultOfABundleThatStaysSaysWhatWasDone(t *testing.T) {
	f := newQFix(t)
	f.running = false
	b, parts, _ := f.app("Foo", "k1", "com.acme.foo", "foo.data")
	f.h.mover = traceMover{tr: f.tr, inner: trash.Default(), fail: "Foo.app"}
	f.jobs.rows = []startup.Row{{ID: "r1", Domain: "gui", Match: startup.MatchProgram, Label: "com.acme.foo.agent", App: "com.acme.foo",
		Loaded: startup.Yes, LoadedFrom: b.Item.Path + "/a.plist"}}
	sp := settingsOf("k1", "Foo", "com.acme.foo", b.Item.Path, "kTCCServiceCamera")
	sp.Stop = []plan.JobFact{{Label: "com.acme.foo.agent", Loaded: startup.Yes}}
	f.holds(b.Item.Path, "com.acme.foo", "kTCCServiceCamera")
	res, _ := f.mustRun(false, f.settingsOnly(sp, append(parts, b)...))
	r := byID(res)["Foo"]
	if !reflect.DeepEqual(r.StoppedJobs, []string{"com.acme.foo.agent"}) ||
		r.StoppedText != "Preen stopped its jobs: com.acme.foo.agent. They start again at the next login." {
		t.Errorf("stopped %v %q", r.StoppedJobs, r.StoppedText)
	}
	if r.Detail != "Finder says no" {
		t.Errorf("the detail holds more than the cause: %q", r.Detail)
	}
	if len(f.perms.resets) != 0 {
		t.Error("a permission was reset")
	}
}

// A job that was stopped and a bundle that then stays: the stop is named, even
// with no permission to reset, and the app's part says the app stays.
func TestAStoppedJobIsNamedWhenTheAppStaysInstalled(t *testing.T) {
	f := newQFix(t)
	f.running = false
	b, parts, _ := f.app("Foo", "k1", "com.acme.foo", "foo.data")
	f.h.mover = traceMover{tr: f.tr, inner: trash.Default(), fail: "Foo.app"}
	f.jobs.rows = []startup.Row{{ID: "r1", Domain: "gui", Match: startup.MatchProgram, Label: "agent", App: "com.acme.foo", Loaded: startup.Yes, LoadedFrom: b.Item.Path + "/a"}}
	sp := settingsOf("k1", "Foo", "com.acme.foo", b.Item.Path)
	sp.Stop = []plan.JobFact{{Label: "agent"}}
	res, _ := f.mustRun(false, f.settingsOnly(sp, append(parts, b)...))
	r := byID(res)["Foo"]
	if !reflect.DeepEqual(r.StoppedJobs, []string{"agent"}) || !strings.Contains(r.StoppedText, "agent") || strings.Contains(r.Detail, "reset") {
		t.Errorf("%v %q %q", r.StoppedJobs, r.StoppedText, r.Detail)
	}
	want(t, byID(res)["foo.data"], Skipped, ReasonAppStays)
}

// A permanent bundle that fails leaves the permissions alone, and the result
// does not mention a reset or the Trash.
func TestAPermanentBundleThatFailsKeepsItsPermissions(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores folder modes")
	}
	f := newQFix(t)
	f.running = false
	b, parts, _ := f.app("Foo", "k1", "com.acme.foo", "foo.data")
	b.Action = plan.ActionDeletePermanently
	parts[0].Action = plan.ActionDeletePermanently
	f.h.mover = failingMover{t}
	f.h.tweak = func(inner func(*Deps)) func(*Deps) {
		return func(d *Deps) { inner(d); d.IsRoot = func() bool { return false } }
	}(f.h.tweak)
	sp := settingsOf("k1", "Foo", "com.acme.foo", b.Item.Path, "kTCCServiceCamera")
	f.holds(b.Item.Path, "com.acme.foo", "kTCCServiceCamera")
	// After the last look, the bundle is made impossible to delete: a folder inside
	// that cannot be read.
	locked := filepath.Join(b.Item.Path, "Contents", "locked")
	put(t, filepath.Join(locked, "f"), "x")
	factsNow(t, &b.Item)
	prev := beforeRemove
	beforeRemove = func(p string) {
		prev(p)
		if filepath.Base(p) == "Foo.app" {
			os.Chmod(locked, 0)
		}
	}
	t.Cleanup(func() { os.Chmod(locked, 0o755); beforeRemove = prev })
	p := f.settingsOnly(sp, append(parts, b)...)
	p.Removal = plan.RemovalDeletePermanently
	res, _ := f.mustRun(false, p)
	r := byID(res)["Foo"]
	if r.State != Failed || r.Reason != ReasonIncomplete {
		t.Fatalf("the bundle must fail part way: %+v", r)
	}
	if strings.Contains(r.Detail, "reset") || strings.Contains(r.Detail, "Trash") {
		t.Errorf("%q", r.Detail)
	}
	want(t, byID(res)["foo.data"], Skipped, ReasonAppStays)
	if len(f.perms.resets) != 0 {
		t.Errorf("resets %v", f.perms.resets)
	}
}

// Reset of everything for an app whose permissions could not be read: the real
// run does it, and the plan text, the dry run and the real run say the same.
func TestResetAllIsDoneAndSaidTheSameWayInDryAndRealRuns(t *testing.T) {
	mk := func() (*qfix, plan.SettingsPlan, []plan.Accepted) {
		f := newQFix(t)
		f.running = false
		b, parts, _ := f.app("Foo", "k1", "com.acme.foo", "foo.data")
		sp := settingsOf("k1", "Foo", "com.acme.foo", b.Item.Path)
		sp.ResetAll, sp.Why = true, "no Full Disk Access"
		f.holds(b.Item.Path, "com.acme.foo")
		return f, sp, append(parts, b)
	}
	f, sp, items := mk()
	text := sp.ResetAllText()
	if !strings.Contains(text, "all permissions macOS holds for com.acme.foo") {
		t.Fatalf("plan text %q", text)
	}
	res, _ := f.mustRun(true, f.settingsOnly(sp, items...))
	if d := byID(res)["Foo"].Detail; !strings.Contains(d, "would reset: "+text) {
		t.Errorf("dry run says %q", d)
	}
	if f.perms.allCalls != 0 || len(f.led.perms) != 0 {
		t.Error("a dry run reset something")
	}
	if len(f.setRep) != 1 || f.setRep[0].Resets[0].Plain != text || f.setRep[0].Resets[0].State != "would-reset" {
		t.Errorf("dry report %+v", f.setRep)
	}

	g, sp, items := mk()
	res, _ = g.mustRun(false, g.settingsOnly(sp, items...))
	want(t, byID(res)["Foo"], Trashed, "")
	if g.perms.allCalls != 1 || len(g.perms.resets) != 0 {
		t.Errorf("reset all %d, reset %v", g.perms.allCalls, g.perms.resets)
	}
	r0 := g.setRep[0].Resets[0]
	if r0.Plain != text || r0.State != "unknown" || !strings.Contains(g.setRep[0].Detail, text) {
		t.Errorf("real report %+v", g.setRep[0])
	}
}

// A refusal of the reset (another copy carries the id) is left for System
// Settings in the run.
func TestARefusedResetIsLeftForSystemSettings(t *testing.T) {
	f := newQFix(t)
	f.running = false
	b, parts, _ := f.app("Foo", "k1", "com.acme.foo", "foo.data")
	sp := settingsOf("k1", "Foo", "com.acme.foo", b.Item.Path, "kTCCServiceCamera")
	f.holds(b.Item.Path, "com.acme.foo", "kTCCServiceCamera")
	f.perms.answer = func(key string) perms.ResetItem {
		return perms.ResetItem{Key: key, Service: "Camera", State: perms.ResetRefused, Reason: perms.ReasonChangedApp, Pane: "camera"}
	}
	res, _ := f.mustRun(false, f.settingsOnly(sp, append(parts, b)...))
	want(t, byID(res)["Foo"], Trashed, "")
	rep := f.setRep[0]
	if rep.Resets[0].State != "refused" || len(rep.Left) != 1 || rep.Left[0].Pane != "camera" || !strings.Contains(rep.Left[0].Plain, "not reset") {
		t.Errorf("%+v", rep)
	}
}

// Nil job control while the plan lists jobs: each is reported as failed.
func TestJobsOfThePlanWithoutJobControlAreReportedAsFailed(t *testing.T) {
	f := newQFix(t)
	f.running = false
	f.noJobs = true
	b, parts, _ := f.app("Foo", "k1", "com.acme.foo", "foo.data")
	sp := settingsOf("k1", "Foo", "com.acme.foo", b.Item.Path)
	sp.Stop = []plan.JobFact{{Label: "a"}, {Label: "b"}}
	res, _ := f.mustRun(false, f.settingsOnly(sp, append(parts, b)...))
	want(t, byID(res)["Foo"], Trashed, "")
	if len(f.setRep[0].Stops) != 2 {
		t.Fatalf("%+v", f.setRep[0])
	}
	for _, s := range f.setRep[0].Stops {
		if s.State != "failed" || s.Reason != ReasonJobNotStopped || s.Detail != DetailNoJobControl {
			t.Errorf("%+v", s)
		}
	}
}

// A job that dropped out of the list is not said to be unloaded.
func TestAJobNoLongerListedIsSaidSo(t *testing.T) {
	f := newQFix(t)
	f.running = false
	b, parts, _ := f.app("Foo", "k1", "com.acme.foo", "foo.data")
	sp := settingsOf("k1", "Foo", "com.acme.foo", b.Item.Path)
	sp.Stop = []plan.JobFact{{Label: "gone"}}
	f.mustRun(false, f.settingsOnly(sp, append(parts, b)...))
	if d := f.setRep[0].Stops[0].Detail; !strings.Contains(d, "no longer listed") || strings.Contains(d, "not loaded") {
		t.Errorf("%q", d)
	}
}

// A job stop that fails in the quit phase does not leave the app counted as
// cleanly quit.
func TestAFailedJobStopInTheQuitPhaseIsReported(t *testing.T) {
	f := newQFix(t)
	f.followOwners("com.acme.foo")
	b, parts, qp := f.app("Foo", "k1", "com.acme.foo", "foo.data")
	qp.Jobs = []plan.JobFact{{Label: "agent", Loaded: startup.Yes}}
	f.jobs.rows = []startup.Row{{ID: "r1", Domain: "gui", Match: startup.MatchProgram, Label: "agent", App: "com.acme.foo", Loaded: startup.Yes, LoadedFrom: b.Item.Path + "/a"}}
	f.jobs.stop = func(row startup.Row) startup.StopResult {
		return startup.StopResult{State: startup.ResultFailed, Reason: startup.ReasonStopFailed, Detail: "still loaded", Label: row.Label}
	}
	f.mustRun(false, f.plan([]plan.QuitPlan{qp}, nil, append(parts, b)...))
	if len(f.reports) != 1 || f.reports[0].State != "quit-incomplete" || f.reports[0].Reason != ReasonJobNotStopped ||
		!strings.Contains(f.reports[0].Detail, "agent") || f.reports[0].Jobs[0].State != "failed" {
		t.Errorf("%+v", f.reports)
	}
}

// An app opened again after its quit is not half removed: nothing of it is
// touched. Opened during the settings phase, the bundle stays.
func TestAnAppOpenedAgainIsNotHalfRemoved(t *testing.T) {
	t.Run("after the quit", func(t *testing.T) {
		f := newQFix(t)
		f.followOwners("com.acme.foo")
		b, parts, qp := f.app("Foo", "k1", "com.acme.foo", "foo.data")
		f.apps.stillFn = func() []memory.SetMember { return []memory.SetMember{{Name: "Foo"}} }
		res, _ := f.mustRun(false, f.plan([]plan.QuitPlan{qp}, nil, append(parts, b)...))
		m := byID(res)
		want(t, m["foo.data"], Skipped, ReasonOwnerRunning)
		want(t, m["Foo"], Skipped, ReasonOwnerRunning)
		if !strings.Contains(m["Foo"].Detail, "running again") {
			t.Errorf("%q", m["Foo"].Detail)
		}
		untouched(t, f, b.Item.Path, parts[0].Item.Path)
	})
	t.Run("while its jobs are stopped, before the bundle moves", func(t *testing.T) {
		f := newQFix(t)
		f.followOwners("com.acme.foo")
		b, parts, qp := f.app("Foo", "k1", "com.acme.foo", "foo.data")
		sp := settingsOf("k1", "Foo", "com.acme.foo", b.Item.Path, "kTCCServiceCamera")
		sp.Stop = []plan.JobFact{{Label: "later", Loaded: startup.Yes}}
		f.jobs.rows = []startup.Row{{ID: "r1", Domain: "gui", Match: startup.MatchProgram, Label: "later", App: "com.acme.foo",
			Loaded: startup.Yes, LoadedFrom: b.Item.Path + "/a.plist"}}
		f.holds(b.Item.Path, "com.acme.foo", "kTCCServiceCamera")
		again := false
		f.apps.stillFn = func() []memory.SetMember {
			if again {
				return []memory.SetMember{{Name: "Foo"}}
			}
			return nil
		}
		f.jobs.stop = func(row startup.Row) startup.StopResult {
			again = true // the person opens the app while its jobs are stopped
			return startup.StopResult{State: startup.ResultDone, Label: row.Label, Ran: true, RunForm: "bootout"}
		}
		res, _ := f.mustRun(false, f.plan([]plan.QuitPlan{qp}, []plan.SettingsPlan{sp}, append(parts, b)...))
		m := byID(res)
		want(t, m["Foo"], Skipped, ReasonOwnerRunning)
		want(t, m["foo.data"], Skipped, ReasonAppStays)
		if !exists(b.Item.Path) || !exists(parts[0].Item.Path) {
			t.Error("something was removed from under a running app")
		}
		if !reflect.DeepEqual(m["Foo"].StoppedJobs, []string{"later"}) || len(f.perms.resets) != 0 {
			t.Errorf("stopped %v, resets %v", m["Foo"].StoppedJobs, f.perms.resets)
		}
	})
}

// The restated fields are checked by RunWith, before anything is quit; Run
// refuses a plan that has quits or settings.
func TestRunWithChecksWhatTheRequestRestates(t *testing.T) {
	f := newQFix(t)
	f.followOwners("com.acme.foo")
	b, parts, qp := f.app("Foo", "k1", "com.acme.foo", "foo.data")
	p := f.plan([]plan.QuitPlan{qp}, nil, append(parts, b)...)
	x := f.h.executor()
	if _, err := x.Run(context.Background(), p, false, nil); !errors.Is(err, ErrRestatedRequired) {
		t.Errorf("Run: %v", err)
	}
	for name, rs := range map[string]Restated{
		"absent":  {},
		"another": {QuitApps: []string{"k9"}},
		"extra":   {QuitApps: []string{"k1"}, SettingsApps: []string{"k1"}},
	} {
		_, err := x.RunWith(context.Background(), p, rs, false, nil)
		if !errors.Is(err, ErrQuitMismatch) && !errors.Is(err, ErrSettingsMismatch) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if f.apps.nSet+f.apps.nQuit+f.apps.nStill != 0 || f.tr.count("trash:") != 0 || !f.running {
		t.Errorf("something ran after a mismatch: %v", f.tr.steps)
	}
	if _, err := x.RunWith(context.Background(), p, Restated{QuitApps: []string{"k1"}}, true, nil); err != nil {
		t.Errorf("a matching dry run: %v", err)
	}
}

// An executor that can quit apps needs the other seams too.
func TestNewRequiresTheSeamsOfAnApp(t *testing.T) {
	base := func() Deps {
		return Deps{Trash: trash.Default(), Log: func(records.Record) error { return nil },
			Owners:  func([]string) (bool, string, error) { return false, "", nil },
			Ignored: func() ([]string, error) { return nil, nil }, NewChecker: nil, Now: time.Now}
	}
	tr := &tracer{}
	for name, mod := range map[string]func(d *Deps){
		"no jobs":   func(d *Deps) { d.Apps, d.Perms, d.Ledger = &fakeApps{tr: tr}, &fakePerms{tr: tr}, &ledger{} },
		"no perms":  func(d *Deps) { d.Apps, d.Jobs, d.Ledger = &fakeApps{tr: tr}, &fakeJobs{tr: tr}, &ledger{} },
		"no ledger": func(d *Deps) { d.Apps, d.Jobs, d.Perms = &fakeApps{tr: tr}, &fakeJobs{tr: tr}, &fakePerms{tr: tr} },
	} {
		d := base()
		d.NewChecker = paths.NewChecker
		mod(&d)
		if _, err := New(d); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	d := base()
	d.NewChecker = paths.NewChecker
	d.Apps, d.Jobs, d.Perms, d.Ledger = &fakeApps{tr: tr}, &fakeJobs{tr: tr}, &fakePerms{tr: tr}, &ledger{}
	if _, err := New(d); err != nil {
		t.Errorf("complete: %v", err)
	}
}

// A decider that ignores its context does not hold the run: the window ends the
// wait and the answer is a skip.
func TestADeciderThatIgnoresItsContextDoesNotHang(t *testing.T) {
	f := newQFix(t)
	f.followOwners("com.acme.foo")
	b, parts, qp := f.app("Foo", "k1", "com.acme.foo", "foo.data")
	f.apps.quits = []memory.UninstallResult{{State: memory.StateStillRunning, MainRunning: true, ForceOK: true, Remaining: []memory.SetMember{{Name: "Foo"}}}}
	f.wait = 30 * time.Millisecond
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	f.h.tweak = func(inner func(*Deps)) func(*Deps) {
		return func(d *Deps) { inner(d); d.Decide = stuckDecider(release) }
	}(f.h.tweak)
	done := make(chan struct{})
	var res []Result
	go func() {
		res, _ = f.mustRunNoFatal(false, f.plan([]plan.QuitPlan{qp}, nil, append(parts, b)...))
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the run hangs on a decider that ignores its context")
	}
	want(t, byID(res)["Foo"], Skipped, ReasonOwnerRunning)
}

type stuckDecider chan struct{}

func (s stuckDecider) Decide(context.Context, Pending) (Decision, error) {
	<-s
	return DecisionForce, nil
}

func (f *qfix) mustRunNoFatal(dry bool, p *plan.Plan) ([]Result, Summary) {
	res, sum, _ := f.run(dry, p)
	return res, sum
}

// A cancel during the wait for a decision, and during a quit, ends the app as
// cancelled and not as owner-running.
func TestACancelEndsAsCancelled(t *testing.T) {
	still := memory.UninstallResult{State: memory.StateStillRunning, MainRunning: true, ForceOK: true, Remaining: []memory.SetMember{{Name: "Foo"}}}
	t.Run("during the decision", func(t *testing.T) {
		f := newQFix(t)
		f.followOwners("com.acme.foo")
		b, parts, qp := f.app("Foo", "k1", "com.acme.foo", "foo.data")
		f.apps.quits = []memory.UninstallResult{still}
		ctx, cancel := context.WithCancel(context.Background())
		f.h.tweak = func(inner func(*Deps)) func(*Deps) {
			return func(d *Deps) { inner(d); d.Decide = cancelDecider{cancel} }
		}(f.h.tweak)
		res, _, _ := f.h.runCtx(ctx, f.plan([]plan.QuitPlan{qp}, nil, append(parts, b)...), false, nil)
		want(t, byID(res)["Foo"], Skipped, ReasonCancelled)
		if len(f.reports) != 1 || f.reports[0].Reason != ReasonCancelled {
			t.Errorf("%+v", f.reports)
		}
		untouched(t, f, b.Item.Path)
	})
	t.Run("during the quit", func(t *testing.T) {
		f := newQFix(t)
		f.followOwners("com.acme.foo")
		b, parts, qp := f.app("Foo", "k1", "com.acme.foo", "foo.data")
		ctx, cancel := context.WithCancel(context.Background())
		f.apps.quitErr = nil
		f.apps.quits = []memory.UninstallResult{{State: memory.StateFailed, Reason: memory.ReasonCancelled, Detail: "stopped"}}
		f.apps.members = nil
		f.apps.onCancel = cancel
		res, _, _ := f.h.runCtx(ctx, f.plan([]plan.QuitPlan{qp}, nil, append(parts, b)...), false, nil)
		want(t, byID(res)["Foo"], Skipped, ReasonCancelled)
		if len(f.reports) != 1 || f.reports[0].Reason != ReasonCancelled {
			t.Errorf("%+v", f.reports)
		}
	})
}

type cancelDecider struct{ cancel func() }

func (c cancelDecider) Decide(ctx context.Context, _ Pending) (Decision, error) {
	c.cancel()
	return DecisionForce, nil
}

// The check of the bundle gives its real reason.
func TestABundleThatNeedsAnAdministratorSaysSo(t *testing.T) {
	f := newQFix(t)
	f.followOwners("com.acme.foo")
	b, parts, qp := f.app("Foo", "k1", "com.acme.foo", "foo.data")
	f.h.tweak = func(inner func(*Deps)) func(*Deps) {
		return func(d *Deps) {
			inner(d)
			d.InspectBundle = func(path string) (apps.BundleFacts, error) {
				fa, err := apps.InspectBundle(path)
				fa.OwnedByUser, fa.ParentWritable = false, false
				return fa, err
			}
		}
	}(f.h.tweak)
	res, _ := f.mustRun(false, f.plan([]plan.QuitPlan{qp}, nil, append(parts, b)...))
	r := byID(res)["Foo"]
	want(t, r, Skipped, ReasonNeedsAdmin)
	if !strings.Contains(r.Detail, "administrator") || strings.Contains(r.Detail, "not the one the plan saw") {
		t.Errorf("%q", r.Detail)
	}
	if f.apps.nQuit != 0 {
		t.Error("the app was asked")
	}
}

// A bundle that root owns is never asked of the Finder. The
// check says needs-helper, with the sentence that names the helper; nothing is
// quit and no part of the app moves.
func TestABundleThatRootOwnsNeedsTheHelper(t *testing.T) {
	f := newQFix(t)
	f.followOwners("com.acme.foo")
	b, parts, qp := f.app("Foo", "k1", "com.acme.foo", "foo.data")
	f.bundleFacts(func(fa *apps.BundleFacts) { fa.OwnedByUser, fa.OwnerUID = false, 0 })
	res, _ := f.mustRun(false, f.plan([]plan.QuitPlan{qp}, nil, append(parts, b)...))
	m := byID(res)
	want(t, m["Foo"], Skipped, ReasonNeedsHelper)
	want(t, m["foo.data"], Skipped, ReasonNeedsHelper) // blocked with its app, as for every refusal of the quit phase
	if f.apps.nQuit != 0 || f.tr.count("trash:") != 0 {
		t.Errorf("something was asked or moved: %v", f.tr.steps)
	}
	if f.reports[0].Reason != ReasonNeedsHelper || !strings.Contains(f.reports[0].Detail, "switch on Preen's helper") {
		t.Errorf("quit report %+v", f.reports[0])
	}
}

// A pid that was reused with another start time is not the process the plan
// saw: it is not asked, and the app is skipped as changed.
func TestAReusedPidIsNotAccepted(t *testing.T) {
	f := newQFix(t)
	b, parts, qp := f.app("Foo", "k1", "com.acme.foo", "foo.data")
	other := f.member("Updater", false)
	other.BundlePath = filepath.Join(f.home, "Library/Application Support/foo.data/Updater.app")
	other.PID, other.Start = 7, time.Unix(99, 0)
	qp.Running = []plan.RunFact{{PID: 7, Start: time.Unix(5, 0), Exe: other.Exe}}
	f.apps.members = []memory.SetMember{other}
	res, _ := f.mustRun(false, f.plan([]plan.QuitPlan{qp}, nil, append(parts, b)...))
	want(t, byID(res)["Foo"], Skipped, ReasonChanged)
	if !reflect.DeepEqual(f.apps.accepted, []bool{false}) {
		t.Errorf("accepted %v", f.apps.accepted)
	}
}

// A menu bar app that stays: the main program runs but a force is not offered,
// and a force answer does nothing.
func TestNoForceForAMenuBarApp(t *testing.T) {
	f := newQFix(t)
	f.followOwners("com.acme.foo")
	b, parts, qp := f.app("Foo", "k1", "com.acme.foo", "foo.data")
	f.apps.quits = []memory.UninstallResult{{State: memory.StateStillRunning, MainRunning: true, ForceOK: false, Remaining: []memory.SetMember{{Name: "Foo"}}}}
	f.dec.answers = []Decision{DecisionForce}
	res, _ := f.mustRun(false, f.plan([]plan.QuitPlan{qp}, nil, append(parts, b)...))
	want(t, byID(res)["Foo"], Skipped, ReasonOwnerRunning)
	if f.apps.nForce != 0 || len(f.dec.asked) != 1 || !f.dec.asked[0].MainRunning || f.dec.asked[0].ForceOK {
		t.Errorf("forced %d asked %+v", f.apps.nForce, f.dec.asked)
	}
	untouched(t, f, b.Item.Path)
}

// A plan without quits that holds a launch agent asks the job control and none
// of the other seams.
func TestAPlanWithoutQuitsAndALaunchAgentUsesOnlyTheJobSeam(t *testing.T) {
	f := newQFix(t)
	f.running = false
	b := f.bundle("Foo", "k1", "com.acme.foo")
	it := f.part("com.acme.foo.plist", "k1", "com.acme.foo")
	it.Part = catalogue.PartLaunchAgent
	f.jobs.rows = []startup.Row{{ID: "r1", Domain: "gui", Match: startup.MatchProgram, Label: "agent", App: "com.acme.foo", Plist: it.Path, Loaded: startup.No}}
	res, _ := f.mustRun(false, f.plan(nil, nil, plan.Accepted{Item: it, Action: plan.ActionTrash}, plan.Accepted{Item: b, Action: plan.ActionTrash}))
	want(t, byID(res)["com.acme.foo.plist"], Trashed, "")
	if f.apps.nSet+f.apps.nQuit+f.apps.nClear+f.apps.nStill != 0 || f.jobs.nTake == 0 || len(f.perms.resets) != 0 || f.perms.allCalls != 0 {
		t.Errorf("seams used: %v", f.tr.steps)
	}
}

// tccHolds makes the snapshot say that the app holds these services, each as a
// row tccutil may reset.
func (f *qfix) tccHolds(path, id string, services ...string) {
	f.holds(path, id, services...)
	for i := range f.perms.snap.Rows {
		f.perms.snap.Rows[i].Remove = perms.RemoveTccutil
		f.perms.snap.Rows[i].Plain = strings.TrimPrefix(f.perms.snap.Rows[i].Service, "kTCCService")
	}
}

// Reset all finds the app by its folder: it needs no row of the permissions
// snapshot, which without Full Disk Access lists none. The plan's id goes along
// as ExpectID, and the result says that the helpers' permissions may remain.
func TestResetAllNeedsNoRowOfTheSnapshotAndPassesTheBundlePath(t *testing.T) {
	f := newQFix(t)
	f.running = false
	b, parts, _ := f.app("Foo", "k1", "com.acme.foo", "foo.data")
	sp := settingsOf("k1", "Foo", "com.acme.foo", b.Item.Path)
	sp.ResetAll, sp.Why = true, "no Full Disk Access"
	f.perms.snap = &perms.Snapshot{ID: "p-1"} // no app, no row
	res, _ := f.mustRun(false, f.settingsOnly(sp, append(parts, b)...))
	want(t, byID(res)["Foo"], Trashed, "")
	if f.perms.allCalls != 1 || f.perms.allPaths[0] != b.Item.Path || f.perms.allOpts[0].ExpectID != "com.acme.foo" || f.perms.allOpts[0].Plan != "plan-1" {
		t.Fatalf("calls %d paths %v opts %+v", f.perms.allCalls, f.perms.allPaths, f.perms.allOpts)
	}
	rep := f.setRep[0]
	if rep.Resets[0].State != "unknown" || !strings.Contains(rep.Detail, "permissions of its helpers may remain; see Privacy and Security") {
		t.Errorf("%+v", rep)
	}
	found := false
	for _, l := range rep.Left {
		found = found || strings.Contains(l.Plain, "helpers may remain")
	}
	if !found {
		t.Errorf("left %+v", rep.Left)
	}
}

// Full Disk Access was granted between the plan and the run: Reset all is
// refused, and the services the app holds now are reset one by one, a subset of
// what the person confirmed.
func TestResetAllFallsBackToTheServicesTheAppHolds(t *testing.T) {
	f := newQFix(t)
	f.running = false
	b, parts, _ := f.app("Foo", "k1", "com.acme.foo", "foo.data")
	sp := settingsOf("k1", "Foo", "com.acme.foo", b.Item.Path)
	sp.ResetAll, sp.Why = true, "no Full Disk Access"
	f.tccHolds(b.Item.Path, "com.acme.foo", "kTCCServiceCamera", "kTCCServiceMicrophone")
	f.perms.allFn = func() (perms.ResetResult, error) {
		return perms.ResetResult{State: perms.ResetRefused, Reason: perms.ReasonDatabasesReadable, Detail: "readable"}, nil
	}
	res, _ := f.mustRun(false, f.settingsOnly(sp, append(parts, b)...))
	want(t, byID(res)["Foo"], Trashed, "")
	if !reflect.DeepEqual(f.perms.resets, [][]string{{"kTCCServiceCamera", "kTCCServiceMicrophone"}}) || f.perms.allCalls != 1 {
		t.Fatalf("resets %v all %d", f.perms.resets, f.perms.allCalls)
	}
	rep := f.setRep[0]
	if len(rep.Resets) != 2 || rep.Resets[0].State != "gone" || rep.Resets[0].Plain != "Camera" || rep.Resets[1].State != "gone" {
		t.Errorf("%+v", rep.Resets)
	}
	if strings.Contains(rep.Detail, "helpers") || !strings.Contains(rep.Detail, "reset and checked on its own") {
		t.Errorf("detail %q", rep.Detail)
	}
}

// The dry run asks perms, with DryRun, and says what it answers: a normal app
// would be reset, a protected app and an app with a second installed copy would
// not.
func TestDryRunAsksPermsAndReportsItsRefusals(t *testing.T) {
	refusal := func(reason string) func(string) perms.ResetItem {
		return func(k string) perms.ResetItem {
			return perms.ResetItem{Key: k, Service: strings.TrimPrefix(k, "kTCCService"), State: perms.ResetRefused, Reason: reason, Pane: "camera"}
		}
	}
	for _, tc := range []struct {
		name   string
		setup  func(f *qfix)
		state  string
		reason string
	}{
		{"normal app", func(f *qfix) {}, "would-reset", ""},
		{"a second installed copy", func(f *qfix) { f.perms.dryItem = refusal(perms.ReasonChangedApp) }, "refused", perms.ReasonChangedApp},
		{"a protected app", func(f *qfix) { f.perms.dryItem = refusal(perms.ReasonProtected) }, "refused", perms.ReasonProtected},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newQFix(t)
			f.running = false
			b, parts, _ := f.app("Foo", "k1", "com.acme.foo", "foo.data")
			sp := settingsOf("k1", "Foo", "com.acme.foo", b.Item.Path, "kTCCServiceCamera")
			f.holds(b.Item.Path, "com.acme.foo", "kTCCServiceCamera")
			tc.setup(f)
			res, _ := f.mustRun(true, f.settingsOnly(sp, append(parts, b)...))
			rep := f.setRep[0]
			if len(f.perms.dryResets) != 1 || len(f.perms.resets) != 0 || len(rep.Resets) != 1 || rep.Resets[0].State != tc.state || rep.Resets[0].Reason != tc.reason {
				t.Fatalf("dry %v resets %v rep %+v", f.perms.dryResets, f.perms.resets, rep.Resets)
			}
			d := byID(res)["Foo"].Detail
			if tc.state == "would-reset" && !strings.Contains(d, "would reset: Camera") {
				t.Errorf("detail %q", d)
			}
			if tc.state == "refused" && (!strings.Contains(d, "would not reset: Camera ("+tc.reason+")") || strings.Contains(d, "would reset")) {
				t.Errorf("detail %q", d)
			}
			if tc.state == "refused" && len(rep.Left) != 1 {
				t.Errorf("left %+v", rep.Left)
			}
		})
	}
	t.Run("reset all", func(t *testing.T) {
		f := newQFix(t)
		f.running = false
		b, parts, _ := f.app("Foo", "k1", "com.acme.foo", "foo.data")
		sp := settingsOf("k1", "Foo", "com.acme.foo", b.Item.Path)
		sp.ResetAll = true
		f.perms.dryAnswer = func() (perms.ResetResult, error) {
			return perms.ResetResult{State: perms.ResetRefused, Reason: perms.ReasonSeveralCopies, Detail: "another copy"}, nil
		}
		res, _ := f.mustRun(true, f.settingsOnly(sp, append(parts, b)...))
		rep := f.setRep[0]
		if f.perms.dryAll != 1 || f.perms.allCalls != 0 || rep.Resets[0].State != "refused" || rep.Resets[0].Reason != perms.ReasonSeveralCopies {
			t.Fatalf("%+v", rep)
		}
		if d := byID(res)["Foo"].Detail; !strings.Contains(d, "would not reset: all permissions macOS holds for com.acme.foo (several-copies)") {
			t.Errorf("detail %q", d)
		}
	})
}

// A permission that is still listed after tccutil took the reset is not named
// among those that were reset, and the report says it is still there.
func TestAPermissionThatIsStillListedIsNotCalledReset(t *testing.T) {
	f := newQFix(t)
	f.running = false
	b, parts, _ := f.app("Foo", "k1", "com.acme.foo", "foo.data")
	sp := settingsOf("k1", "Foo", "com.acme.foo", b.Item.Path, "kTCCServiceCamera", "kTCCServiceMicrophone")
	f.holds(b.Item.Path, "com.acme.foo", "kTCCServiceCamera", "kTCCServiceMicrophone")
	f.perms.answer = func(k string) perms.ResetItem {
		it := perms.ResetItem{Key: k, Service: strings.TrimPrefix(k, "kTCCService"), State: perms.ResetDone, Verified: records.VerifiedGone, Ran: true}
		if k == "kTCCServiceMicrophone" {
			it.State, it.Reason, it.Verified = perms.ResetFailed, perms.ReasonResetLeft, records.VerifiedStillThere
		}
		return it
	}
	f.mustRun(false, f.settingsOnly(sp, append(parts, b)...))
	if len(f.setRep) != 1 {
		t.Fatalf("%+v", f.setRep)
	}
	got := map[string]string{}
	for _, r := range f.setRep[0].Resets {
		got[r.Plain] = r.State
	}
	if got["Camera"] != "gone" || got["Microphone"] != "still-there" {
		t.Errorf("%v", got)
	}
}

// A job loaded from the item's plist that is tied to no app by the rules is
// still a running job: the plist stays, found by the path launchd reports.
func TestAnUntiedJobLoadedFromThePlistKeepsItInPlace(t *testing.T) {
	f := newQFix(t)
	f.running = false
	b := f.bundle("Foo", "k1", "com.acme.foo")
	it := f.part("com.acme.foo.plist", "k1", "com.acme.foo")
	it.Part = catalogue.PartLaunchAgent
	f.items[it.ID] = it
	f.jobs.rows = []startup.Row{{ID: "r1", Domain: "gui", Label: "other.agent", Loaded: startup.Yes, LoadedFrom: it.Path}}
	res, _ := f.mustRun(false, f.plan(nil, nil, plan.Accepted{Item: it, Action: plan.ActionTrash}, plan.Accepted{Item: b, Action: plan.ActionTrash}))
	want(t, byID(res)["com.acme.foo.plist"], Skipped, ReasonJobNotStopped)
	if !exists(it.Path) {
		t.Error("the plist moved")
	}
}

// agentFix is an app with a bundle, a launch-agent part with a loaded job, and a
// settings plan that names no job.
func agentFix(t *testing.T) (*qfix, plan.Accepted, plan.Accepted, plan.QuitPlan) {
	t.Helper()
	f := newQFix(t)
	f.running = false
	b, _, qp := f.app("Foo", "k1", "com.acme.foo")
	it := f.part("com.acme.foo.plist", "k1", "com.acme.foo")
	it.Part = catalogue.PartLaunchAgent
	f.items[it.ID] = it
	f.jobs.rows = []startup.Row{{ID: "r1", Domain: "gui", Match: startup.MatchProgram, Label: "com.acme.foo.agent", App: "com.acme.foo", Kind: startup.KindAgent,
		Plist: it.Path, Loaded: startup.Yes, LoadedFrom: it.Path}}
	return f, plan.Accepted{Item: it, Action: plan.ActionTrash}, b, qp
}

// A part that its own turn would refuse has its job left
// alone: here the plist is on the ignore list.
func TestAJobOfAPartThatWouldBeRefusedIsNotStopped(t *testing.T) {
	f, agent, b, _ := agentFix(t)
	f.h.ignored = []string{agent.Item.Path}
	res, _ := f.mustRun(false, f.plan(nil, nil, agent, b))
	m := byID(res)
	want(t, m["Foo"], Trashed, "")
	want(t, m["com.acme.foo.plist"], Skipped, ReasonIgnored)
	if f.tr.count("stop:") != 0 {
		t.Errorf("a job was stopped: %v", f.tr.steps)
	}
}

// A stop of a job takes time, so the app is asked again
// whether it runs before its bundle moves.
func TestTheAppIsAskedAgainAfterAJobWasStopped(t *testing.T) {
	f, agent, b, qp := agentFix(t)
	f.followOwners("com.acme.foo")
	again := false
	f.apps.stillFn = func() []memory.SetMember {
		if again {
			return []memory.SetMember{{Name: "Foo"}}
		}
		return nil
	}
	f.jobs.stop = func(row startup.Row) startup.StopResult {
		again = true // the person opens the app while the job is stopped
		return startup.StopResult{State: startup.ResultDone, Label: row.Label, Ran: true, RunForm: "bootout"}
	}
	res, _ := f.mustRun(false, f.plan([]plan.QuitPlan{qp}, nil, agent, b))
	want(t, byID(res)["Foo"], Skipped, ReasonOwnerRunning)
	if !exists(b.Item.Path) {
		t.Error("the bundle moved from under a running app")
	}
}

// The parts of a bundle that was gone already, or that left
// its place and could not be checked, say so; the reason stays app-stays.
func TestThePartsSayWhyTheBundleDidNotMove(t *testing.T) {
	t.Run("gone already", func(t *testing.T) {
		f := newQFix(t)
		f.running = false
		b, parts, _ := f.app("Foo", "k1", "com.acme.foo", "foo.data")
		prev := beforeRemove
		beforeRemove = func(path string) {
			prev(path)
			if filepath.Base(path) == "Foo.app" {
				mustRemoveAll(t, b.Item.Path) // gone after every check, before the move
			}
		}
		t.Cleanup(func() { beforeRemove = prev })
		res, _ := f.mustRun(false, f.plan(nil, nil, append(parts, b)...))
		m := byID(res)
		want(t, m["Foo"], Skipped, ReasonGone)
		want(t, m["foo.data"], Skipped, ReasonAppStays)
		if m["foo.data"].Detail != DetailAppGone {
			t.Errorf("detail %q", m["foo.data"].Detail)
		}
	})
	t.Run("left its place", func(t *testing.T) {
		f := newQFix(t)
		f.running = false
		b, parts, _ := f.app("Foo", "k1", "com.acme.foo", "foo.data")
		lstatTrashed = func(p string, st *unix.Stat_t) error {
			err := unix.Lstat(p, st)
			st.Ino++
			return err
		}
		t.Cleanup(func() { lstatTrashed = unix.Lstat })
		res, _ := f.mustRun(false, f.plan(nil, nil, append(parts, b)...))
		m := byID(res)
		want(t, m["Foo"], Failed, ReasonChangedDuringTrash)
		want(t, m["foo.data"], Skipped, ReasonAppStays)
		if m["foo.data"].Detail != DetailAppLeftItsPlace {
			t.Errorf("detail %q", m["foo.data"].Detail)
		}
	})
}

// A part whose bundle the request named and the plan
// refused (the plan says so in BundlesRefused) never runs, though it is accepted.
func TestAPartOfARefusedBundleNeverRuns(t *testing.T) {
	f := newQFix(t)
	f.running = false
	_, parts, _ := f.app("Foo", "k1", "com.acme.foo", "foo.data")
	p := f.plan(nil, nil, parts...)
	p.BundlesRefused = []string{"k1"}
	res, _ := f.mustRun(false, p)
	want(t, byID(res)["foo.data"], Skipped, ReasonAppStays)
	if !exists(parts[0].Item.Path) || f.tr.count("trash:") != 0 {
		t.Errorf("the part moved: %v", f.tr.steps)
	}
}
