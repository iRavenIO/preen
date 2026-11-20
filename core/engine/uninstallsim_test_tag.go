//go:build preentest

package engine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"gitlab.com/koushamad/preen/core/apps"
	"gitlab.com/koushamad/preen/core/executor"
	"gitlab.com/koushamad/preen/core/memory"
	"gitlab.com/koushamad/preen/core/perms"
	"gitlab.com/koushamad/preen/core/records"
	"gitlab.com/koushamad/preen/core/startup"
)

// UninstallSimTB is the part of *testing.T the simulation needs.
type UninstallSimTB interface {
	Helper()
	Fatal(args ...any)
	Fatalf(format string, args ...any)
	Cleanup(func())
}

// SimApp is one app of the fake Mac.
type SimApp struct {
	Name, BundleID, Path string
	Running              bool
	// Stays is how many requests to quit the app ignores before it quits, the
	// way an app does that asks to save its work.
	Stays int
	// IgnoresForce keeps the app running after a Force Quit. NoForce says a Force
	// Quit is not allowed for the app (a menu bar app, for example).
	IgnoresForce bool
	NoForce      bool
	// Refuse, when set, is why the running set says the app may not be quit.
	Refuse *memory.Refusal
	// Programs are the file names of the app's programs.
	Programs []string

	pid int
}

// SimJob is one job of the person's launchd domain on the fake Mac.
type SimJob struct {
	Label, BundleID, BundlePath, Plist string
	Loaded                             bool
	// FailStop makes the stop of the job fail.
	FailStop bool
}

// UninstallSim is a fake Mac for the quit, the jobs and the permissions of an
// app. It is the AppControl, the JobControl and the PermControl of the engines
// built while it is installed, and it asks no process, no launchd and no
// tccutil: it only keeps state and a list of what it was asked, in order.
type UninstallSim struct {
	t  UninstallSimTB
	mu sync.Mutex

	Apps []*SimApp
	Jobs []*SimJob
	// Perms is the permissions snapshot the fake Mac answers with.
	Perms *perms.Snapshot
	// Asked lists, in order, what the system was asked to do: "quit NAME",
	// "force NAME", "stop LABEL", "reset SERVICE ID".
	Asked []string
	// FailReset makes every reset end with a failure.
	FailReset bool
	// Unreadable makes the permissions snapshot say that both privacy databases
	// could not be read.
	Unreadable bool

	seq int
}

// NewUninstallSim installs a fake Mac for every engine built from now on.
func NewUninstallSim(t UninstallSimTB) *UninstallSim {
	t.Helper()
	s := &UninstallSim{t: t}
	// The checks of owners read the state of the apps from the test hooks; they
	// are put back as they were when the test ends.
	t.Cleanup(SetRunningForTest(nil))
	t.Cleanup(SetRunningExesForTest(nil))
	t.Cleanup(SetAppControlForTest(simApps{s}))
	t.Cleanup(SetJobControlForTest(simJobs{s}))
	t.Cleanup(SetPermControlForTest(simPerms{s}))
	return s
}

// AddApp adds an app of the fake Mac. A running app also counts as running for
// the checks of owners, until it quits.
func (s *UninstallSim) AddApp(name, id, path string, running bool) *SimApp {
	s.mu.Lock()
	defer s.mu.Unlock()
	a := &SimApp{Name: name, BundleID: id, Path: path, Running: running, pid: 700 + len(s.Apps)}
	s.Apps = append(s.Apps, a)
	s.owner(a)
	return a
}

// owner makes the checks of owners agree with the state of the app.
func (s *UninstallSim) owner(a *SimApp) {
	hookMu.Lock()
	defer hookMu.Unlock()
	if hookRunning == nil {
		hookRunning = map[string]string{}
	}
	if a.Running {
		hookRunning[a.BundleID] = a.Name
		hookExes = append(hookExes, filepath.Join(a.Path, "Contents/MacOS", a.Name))
		return
	}
	delete(hookRunning, a.BundleID)
	prefix := strings.ToLower(a.Path) + "/"
	var kept []string
	for _, e := range hookExes {
		if !strings.HasPrefix(strings.ToLower(e), prefix) {
			kept = append(kept, e)
		}
	}
	hookExes = kept
}

// AddJob adds a job of the person's domain tied to an app.
func (s *UninstallSim) AddJob(app *SimApp, label string, loaded bool) *SimJob {
	s.mu.Lock()
	defer s.mu.Unlock()
	j := &SimJob{Label: label, BundleID: app.BundleID, BundlePath: app.Path, Loaded: loaded,
		Plist: filepath.Join(app.Path, "Contents/Library/LaunchAgents", label+".plist")}
	s.Jobs = append(s.Jobs, j)
	return j
}

// SetPerms sets the permissions snapshot the fake Mac answers with.
func (s *UninstallSim) SetPerms(snap *perms.Snapshot) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Perms = snap
}

// Log returns what the system was asked to do, in order.
func (s *UninstallSim) Log() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.Asked...)
}

func (s *UninstallSim) ask(format string, args ...any) {
	s.Asked = append(s.Asked, fmt.Sprintf(format, args...))
}

func (s *UninstallSim) app(path string) *SimApp {
	for _, a := range s.Apps {
		if strings.EqualFold(a.Path, path) {
			return a
		}
	}
	return nil
}

func (a *SimApp) member() memory.SetMember {
	return memory.SetMember{PID: a.pid, Start: time.Date(2026, 11, 15, 9, 0, 0, 0, time.UTC),
		Exe: filepath.Join(a.Path, "Contents/MacOS", a.Name), UID: uint32(os.Getuid()), Name: a.Name,
		Kind: memory.MemberApplication, Matched: memory.MatchBundle, BundlePath: a.Path, BundleID: a.BundleID,
		Main: true, Policy: memory.PolicyRegular}
}

func (a *SimApp) members() []memory.SetMember {
	if !a.Running {
		return nil
	}
	return []memory.SetMember{a.member()}
}

// simApps is the AppControl of the fake Mac.
type simApps struct{ s *UninstallSim }

func (c simApps) RunningSet(_ context.Context, app memory.UninstallApp) (memory.QuitSet, error) {
	c.s.mu.Lock()
	defer c.s.mu.Unlock()
	a := c.s.app(app.BundlePath)
	if a == nil {
		return memory.QuitSet{}, nil
	}
	return memory.QuitSet{Members: a.members(), Refusal: a.Refuse}, nil
}

func (c simApps) Programs(app memory.UninstallApp) ([]string, error) {
	c.s.mu.Lock()
	defer c.s.mu.Unlock()
	if a := c.s.app(app.BundlePath); a != nil {
		return append([]string(nil), a.Programs...), nil
	}
	return nil, nil
}

func (c simApps) WaitClear(_ context.Context, app memory.UninstallApp) ([]memory.SetMember, error) {
	return c.StillRunning(context.Background(), app)
}

func (c simApps) StillRunning(_ context.Context, app memory.UninstallApp) ([]memory.SetMember, error) {
	c.s.mu.Lock()
	defer c.s.mu.Unlock()
	if a := c.s.app(app.BundlePath); a != nil {
		return a.members(), nil
	}
	return nil, nil
}

func (c simApps) line(l memory.Logger, a *SimApp, state records.QuitState, force bool, reason, detail string) error {
	return l.AppendQuit(records.QuitRecord{Name: a.Name, BundleID: a.BundleID, PID: a.pid, Force: force, State: state,
		Reason: reason, Detail: detail})
}

func (c simApps) Quit(_ context.Context, l memory.Logger, app memory.UninstallApp, _ memory.UninstallOptions) (memory.UninstallResult, error) {
	c.s.mu.Lock()
	defer c.s.mu.Unlock()
	a := c.s.app(app.BundlePath)
	res := memory.UninstallResult{Name: app.Name}
	if a == nil || !a.Running {
		res.State, res.Detail = memory.StateGone, "nothing of the app was running"
		return res, nil
	}
	if a.Refuse != nil {
		res.State, res.Reason, res.Detail = memory.StateRefused, a.Refuse.Reason, a.Refuse.Detail
		return res, nil
	}
	c.s.ask("quit %s", a.Name)
	if err := c.line(l, a, records.QuitAsked, false, "", ""); err != nil {
		res.State, res.Reason = memory.StateFailed, memory.ReasonLogFailed
		return res, fmt.Errorf("%w: %v", memory.ErrLog, err)
	}
	if a.Stays > 0 {
		a.Stays--
		_ = c.line(l, a, records.QuitStillRunning, false, "", "still running")
		res.Applications = []memory.Result{{State: memory.StateStillRunning, Name: a.Name, BundleID: a.BundleID, PID: a.pid}}
		res.Remaining = a.members()
		res.State, res.MainRunning, res.ForceOK = memory.StateStillRunning, true, !a.NoForce
		res.Detail = "the app is still running; it may be asking to save"
		return res, nil
	}
	a.Running = false
	c.s.owner(a)
	_ = c.line(l, a, records.QuitDone, false, "", "")
	res.Applications = []memory.Result{{State: memory.StateQuit, Name: a.Name, BundleID: a.BundleID, PID: a.pid}}
	res.State = memory.StateQuit
	return res, nil
}

func (c simApps) Force(_ context.Context, l memory.Logger, app memory.UninstallApp) (memory.Result, error) {
	c.s.mu.Lock()
	defer c.s.mu.Unlock()
	a := c.s.app(app.BundlePath)
	if a == nil || !a.Running {
		return memory.Result{State: memory.StateGone, Name: app.Name}, nil
	}
	c.s.ask("force %s", a.Name)
	if err := c.line(l, a, records.QuitAsked, true, "", ""); err != nil {
		return memory.Result{State: memory.StateFailed, Reason: memory.ReasonLogFailed}, fmt.Errorf("%w: %v", memory.ErrLog, err)
	}
	if a.IgnoresForce {
		_ = c.line(l, a, records.QuitStillRunning, true, "", "still running")
		return memory.Result{State: memory.StateStillRunning, Name: a.Name, Force: true}, nil
	}
	a.Running = false
	c.s.owner(a)
	_ = c.line(l, a, records.QuitDone, true, "", "")
	return memory.Result{State: memory.StateQuit, Name: a.Name, BundleID: a.BundleID, PID: a.pid, Force: true}, nil
}

// simJobs is the JobControl of the fake Mac.
type simJobs struct{ s *UninstallSim }

func (c simJobs) Take(context.Context) (*startup.Snapshot, error) {
	c.s.mu.Lock()
	defer c.s.mu.Unlock()
	c.s.seq++
	snap := &startup.Snapshot{ID: fmt.Sprintf("sim-jobs-%d", c.s.seq), Taken: time.Date(2026, 11, 15, 9, 0, 0, 0, time.UTC)}
	for i, j := range c.s.Jobs {
		loaded := startup.No
		if j.Loaded {
			loaded = startup.Yes
		}
		snap.Rows = append(snap.Rows, startup.Row{ID: fmt.Sprintf("j%d", i+1), Kind: "launch-agent", Scope: "user", Label: j.Label,
			Plist: j.Plist, App: j.BundleID, AppPath: j.BundlePath, Match: startup.MatchProgram, Domain: "gui",
			Loaded: loaded, LoadedFrom: j.Plist, Running: startup.No})
	}
	return snap, nil
}

func (c simJobs) Stop(_ context.Context, _, rowID string, o startup.StopOptions) (startup.StopResult, error) {
	c.s.mu.Lock()
	defer c.s.mu.Unlock()
	var job *SimJob
	for i, j := range c.s.Jobs {
		if rowID == fmt.Sprintf("j%d", i+1) {
			job = j
		}
	}
	if job == nil {
		return startup.StopResult{State: "refused", Reason: startup.ReasonNoJob}, nil
	}
	res := startup.StopResult{Label: job.Label, DryRun: o.DryRun, Args: []string{"bootout", "gui/501/" + job.Label}}
	switch {
	case !job.Loaded:
		res.State = "done"
		return res, nil
	case o.Inside != nil && !o.Inside(job.Plist):
		res.State, res.Reason = "refused", startup.ReasonLoadedElsewhere
		return res, nil
	case o.DryRun:
		res.State = "done"
		return res, nil
	}
	if o.Asked != nil {
		if err := o.Asked(res.Args); err != nil {
			return res, err
		}
	}
	c.s.ask("stop %s", job.Label)
	if job.FailStop {
		res.State, res.Reason, res.Detail, res.Ran, res.RunExit = "failed", "stop-failed", "launchctl ended with status 5", true, 5
		return res, nil
	}
	job.Loaded = false
	res.State, res.Ran, res.RunForm = "done", true, "bootout"
	return res, nil
}

// simPerms is the PermControl of the fake Mac.
type simPerms struct{ s *UninstallSim }

func (c simPerms) Take(context.Context) (*perms.Snapshot, error) {
	c.s.mu.Lock()
	defer c.s.mu.Unlock()
	if c.s.Perms == nil {
		return nil, errors.New("sim: no permissions")
	}
	cp := *c.s.Perms
	cp.Rows = append([]perms.Row(nil), c.s.Perms.Rows...)
	cp.Sources = append([]perms.Source(nil), c.s.Perms.Sources...)
	cp.Apps = append([]perms.AppRef(nil), c.s.Perms.Apps...)
	if c.s.Unreadable {
		// What cannot be read gives no rows.
		kept := cp.Rows[:0:0]
		for _, r := range cp.Rows {
			if r.Source != perms.SourcePersonTCC && r.Source != perms.SourceSystemTCC {
				kept = append(kept, r)
			}
		}
		cp.Rows = kept
		for i := range cp.Sources {
			if cp.Sources[i].Name == perms.SourcePersonTCC || cp.Sources[i].Name == perms.SourceSystemTCC {
				cp.Sources[i].State, cp.Sources[i].Reason = perms.StateUnknown, perms.ReasonNoAccess
				cp.Sources[i].Detail = perms.ReasonText(perms.ReasonNoAccess)
			}
		}
	}
	return &cp, nil
}

// ReadApp reads the app of the fake Mac at bundlePath, before its bundle moves.
func (c simPerms) ReadApp(_ context.Context, bundlePath string) (apps.App, error) {
	c.s.mu.Lock()
	defer c.s.mu.Unlock()
	a := c.s.app(bundlePath)
	if a == nil {
		return apps.App{}, errors.New("sim: no app at this folder")
	}
	return apps.App{Name: a.Name, BundleID: a.BundleID, Path: a.Path}, nil
}

// simIndex is the one app the fake Mac carried across the move of its bundle.
type simIndex struct{ app apps.App }

func (x simIndex) Apps() []apps.App { return []apps.App{x.app} }
func (x simIndex) ByID(id string) []apps.App {
	if strings.EqualFold(id, x.app.BundleID) {
		return []apps.App{x.app}
	}
	return nil
}
func (x simIndex) Installed(id string) bool             { return strings.EqualFold(id, x.app.BundleID) }
func (x simIndex) Complete() bool                       { return true }
func (x simIndex) Incomplete() []string                 { return nil }
func (x simIndex) HasPrefixOwner(string) (string, bool) { return "", false }
func (x simIndex) IsPrefixOfInstalled(string) bool      { return false }

// IndexWith is the index of the fake Mac with the carried app in it.
func (c simPerms) IndexWith(_ context.Context, app apps.App) (perms.AppIndex, error) {
	return simIndex{app: app}, nil
}

func (c simPerms) line(l perms.Logger, app perms.AppRef, service, id string, state records.PermissionState, plan string, args []string, verified, detail string) error {
	return l.AppendPermission(records.PermissionRecord{Action: perms.ActionReset, State: state, Plan: plan, App: app.Name,
		AppKey: app.Key, BundleID: id, Service: service, Via: records.ViaPerson, Args: args, Verified: verified, Detail: detail})
}

func (c simPerms) Reset(_ context.Context, l perms.Logger, snapshotID, appKey string, services []string, o perms.ResetOptions) (perms.ResetResult, error) {
	c.s.mu.Lock()
	defer c.s.mu.Unlock()
	res := perms.ResetResult{DryRun: o.DryRun, AppKey: appKey}
	snap := c.s.Perms
	if snap == nil || snap.ID != snapshotID {
		res.State, res.Reason, res.Detail = perms.ResetRefused, perms.ReasonStale, "the list is unknown or out of date: look again"
		return res, nil
	}
	var app *perms.AppRef
	for i := range snap.Apps {
		if snap.Apps[i].Key == appKey {
			app = &snap.Apps[i]
		}
	}
	if app == nil {
		res.State, res.Reason, res.Detail = perms.ResetRefused, perms.ReasonNotInSnapshot, "this app is not in the list"
		return res, nil
	}
	res.App = app.Name
	if len(services) == 0 {
		res.State, res.Reason, res.Detail = perms.ResetRefused, perms.ReasonNoServices, "no permission was named"
		return res, nil
	}
	res.State = perms.ResetDone
	for _, key := range services {
		svc, _ := perms.ServiceByKey(key)
		idx := -1
		for i, r := range snap.Rows {
			if r.AppKey == appKey && r.Service == key && r.Remove == perms.RemoveTccutil {
				idx = i
			}
		}
		if idx < 0 {
			res.Items = append(res.Items, perms.ResetItem{Key: key, State: perms.ResetRefused, Reason: perms.ReasonNotInSnapshot,
				Detail: "the app has no such permission in this list"})
			continue
		}
		id := snap.Rows[idx].Client
		args := []string{"reset", svc.Short, id}
		item := perms.ResetItem{Key: key, Service: svc.Short, BundleID: id, Exit: -1, Pane: svc.PaneKey()}
		if o.DryRun {
			item.State, item.Would, item.Detail = perms.ResetDone, "tccutil "+strings.Join(args, " "), "dry run: nothing was run"
			res.Items = append(res.Items, item)
			continue
		}
		item.Args = args
		if err := c.line(l, *app, svc.Short, id, records.PermissionAsked, o.Plan, args, "", ""); err != nil {
			res.State, res.Reason, res.Detail = perms.ResetFailed, perms.ReasonLogFailed, err.Error()
			return res, fmt.Errorf("%w: %v", perms.ErrLog, err)
		}
		c.s.ask("reset %s %s", svc.Short, id)
		item.Ran = true
		if c.s.FailReset {
			item.State, item.Reason, item.Detail, item.Exit = perms.ResetFailed, perms.ReasonResetFailed, "No such bundle identifier", 70
			_ = c.line(l, *app, svc.Short, id, records.PermissionFailed, o.Plan, args, "", item.Detail)
			res.Items = append(res.Items, item)
			continue
		}
		item.State, item.Exit, item.Verified = perms.ResetDone, 0, records.VerifiedGone
		snap.Rows = append(snap.Rows[:idx], snap.Rows[idx+1:]...)
		_ = c.line(l, *app, svc.Short, id, records.PermissionDone, o.Plan, args, records.VerifiedGone, "")
		res.Items = append(res.Items, item)
	}
	return res, nil
}

func (c simPerms) ResetAll(_ context.Context, l perms.Logger, bundlePath string, o perms.ResetOptions) (perms.ResetResult, error) {
	c.s.mu.Lock()
	defer c.s.mu.Unlock()
	a := c.s.app(bundlePath)
	res := perms.ResetResult{DryRun: o.DryRun}
	if a == nil {
		res.State, res.Reason, res.Detail = perms.ResetRefused, perms.ReasonChangedApp, "no app at this folder"
		return res, nil
	}
	res.App, res.State = a.Name, perms.ResetDone
	args := []string{"reset", perms.ServiceAll, a.BundleID}
	item := perms.ResetItem{Key: perms.ServiceAll, Service: perms.ServiceAll, BundleID: a.BundleID, Exit: -1, Pane: perms.PanePrivacy}
	if o.DryRun {
		item.State, item.Would, item.Detail = perms.ResetDone, "tccutil "+strings.Join(args, " "), "dry run: nothing was run"
		res.Items = []perms.ResetItem{item}
		return res, nil
	}
	ref := perms.AppRef{Name: a.Name, ID: a.BundleID, Path: a.Path}
	if err := c.line(l, ref, perms.ServiceAll, a.BundleID, records.PermissionAsked, o.Plan, args, "", ""); err != nil {
		res.State, res.Reason = perms.ResetFailed, perms.ReasonLogFailed
		return res, fmt.Errorf("%w: %v", perms.ErrLog, err)
	}
	c.s.ask("reset %s %s", perms.ServiceAll, a.BundleID)
	item.State, item.Args, item.Ran, item.Exit, item.Verified = perms.ResetDone, args, true, 0, records.VerifiedUnknown
	_ = c.line(l, ref, perms.ServiceAll, a.BundleID, records.PermissionDone, o.Plan, args, records.VerifiedUnknown, "")
	res.Items = []perms.ResetItem{item}
	return res, nil
}

// SimGrant is one permission of the fake Mac. Service is the key of a privacy
// decision (kTCCServiceCamera), or location or notifications. With Gone set the
// app is not installed and only AppID names it.
type SimGrant struct {
	App     *SimApp
	AppID   string
	Gone    bool
	Service string
	State   string
	// Path makes the client a program path instead of a bundle id.
	Path string
	// Tool is the state of the program of a path client (present, missing or
	// unknown). With Orphan set the program belongs to no app.
	Tool   string
	Orphan bool
}

// SimPermissions builds the permissions snapshot of a fake Mac from grants. The
// two privacy databases and the lists are readable, version 37.
func SimPermissions(grants ...SimGrant) *perms.Snapshot {
	snap := &perms.Snapshot{ID: "sim-perms-1", Taken: time.Date(2026, 11, 15, 9, 0, 0, 0, time.UTC),
		Sources: []perms.Source{
			{Name: perms.SourcePersonTCC, State: perms.StateOK, Version: 37, Place: perms.PlaceContainer},
			{Name: perms.SourceSystemTCC, State: perms.StateOK, Version: 37},
			{Name: perms.SourceLocation, State: perms.StateOK},
			{Name: perms.SourceNotifications, State: perms.StateOK},
			{Name: perms.SourceStartup, State: perms.StateOK},
		}}
	keys := map[*SimApp]string{}
	for _, g := range grants {
		row := perms.Row{State: g.State, ClientKind: perms.KindBundle, ReadBy: perms.ReadByPerson, Tool: g.Tool}
		switch g.Service {
		case "location":
			row.Source, row.Service, row.Plain, row.Group, row.Remove, row.Pane = perms.SourceLocation, "location", "Location Services", "Location Services", perms.RemoveSettings, perms.PaneLocation
			row.DB = perms.DBLocation
		case "notifications":
			row.Source, row.Service, row.Plain, row.Group, row.Remove, row.Pane = perms.SourceNotifications, "notifications", "Notifications", "Notifications", perms.RemoveSettings, perms.PaneNotifications
			row.DB = perms.DBNotifications
		default:
			svc, _ := perms.ServiceByKey(g.Service)
			row.Source = perms.SourcePersonTCC
			row.DB = perms.DBPerson
			if svc.Where == perms.WhereSystem {
				row.Source, row.DB = perms.SourceSystemTCC, perms.DBSystem
			}
			row.Service, row.Plain, row.Group, row.Remove, row.Pane = g.Service, svc.Plain, svc.Group, perms.RemoveTccutil, svc.PaneKey()
			if g.Path != "" {
				row.ClientKind, row.Remove, row.Pane = perms.KindPath, perms.RemoveSettings, perms.PanePrivacy
			}
		}
		switch {
		case g.Gone:
			row.Client = g.AppID
			row.Tie = perms.Tie{Section: perms.SectionGone, AppID: g.AppID}
			row.Remove = perms.RemoveSettings
			row.Bucket = perms.BucketLeftover
		case g.Orphan:
			row.Client, row.ClientKind = g.Path, perms.KindPath
			row.Tie = perms.Tie{Section: perms.SectionUntie, Why: perms.WhyNoBundle}
			row.Remove, row.Pane = perms.RemoveSettings, perms.PanePrivacy
			switch g.Tool {
			case perms.ToolMissing:
				row.Bucket = perms.BucketLeftover
			case perms.ToolPresent:
				row.Bucket = perms.BucketTool
			}
		default:
			key, ok := keys[g.App]
			if !ok {
				key = fmt.Sprintf("a%d", len(keys)+1)
				keys[g.App] = key
				snap.Apps = append(snap.Apps, perms.AppRef{Key: key, Name: g.App.Name, ID: g.App.BundleID, Path: g.App.Path})
			}
			row.Client = g.App.BundleID
			match := perms.MatchID
			if g.Path != "" {
				row.Client, match = g.Path, perms.MatchPath
			}
			row.Tie = perms.Tie{Section: perms.SectionApp, AppKey: key, App: g.App.Name, AppID: g.App.BundleID, AppPath: g.App.Path, Match: match}
		}
		snap.Rows = append(snap.Rows, row)
	}
	for i := range snap.Rows {
		snap.Rows[i].ID = fmt.Sprintf("r%d", i+1)
		snap.Rows[i].Shown = snap.Rows[i].Client
	}
	snap.Notes = []string{"Local Network permissions cannot be read by Preen. Open System Settings, Privacy and Security, Local Network to see them."}
	return snap
}

var _ executor.AppControl = simApps{}
var _ executor.JobControl = simJobs{}
var _ executor.PermControl = simPerms{}
