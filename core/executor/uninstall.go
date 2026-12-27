package executor

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/iRavenIO/preen/core/apps"
	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/fsx"
	"github.com/iRavenIO/preen/core/memory"
	"github.com/iRavenIO/preen/core/perms"
	"github.com/iRavenIO/preen/core/plan"
	"github.com/iRavenIO/preen/core/records"
	"github.com/iRavenIO/preen/core/scanner"
	"github.com/iRavenIO/preen/core/startup"
)

// Quit to uninstall, the jobs of an app and its permissions. Everything that changes the Mac goes through one
// of the interfaces below, which the engine fills in with the System functions
// and a test fills in with a double. A plan without quits and settings reaches
// this code only for the launch-agent part of an app whose bundle is in the
// plan: without job control such a part is not moved (see
// launchAgent).

// Reasons of the quit phase, besides the plan's (ReasonOwnerRunning for an app
// that stayed running, ReasonChanged for one that is not the app the plan saw).
const (
	ReasonQuitRefused = "quit-refused"
	ReasonThisSession = "this-session"
	// ReasonJobNotStopped ends a launch agent whose job could not be stopped
	// before its plist was to move: nothing is moved.
	ReasonJobNotStopped = "job-not-stopped"
)

// DecisionWindow is how long a run waits for the person's decision about an
// app that stayed running, the time of memory's force rule.
const DecisionWindow = 2 * time.Minute

// Details of the uninstall flow.
const (
	// DetailNoJobControl is the detail of a job that could not be stopped because
	// the engine has no way to stop jobs.
	DetailNoJobControl = "this engine cannot stop jobs"
	// DetailNotQuit ends the detail of every item of an app that stayed.
	DetailNotQuit = "nothing of the app was removed"
)

// AppControl is what the quit phase asks of the system. System implementations
// are SystemApps; tests pass doubles.
type AppControl interface {
	// RunningSet works out what runs of the app and whether it may be quit
	// (memory.RunningSet). It reads only.
	RunningSet(ctx context.Context, app memory.UninstallApp) (memory.QuitSet, error)
	// Programs lists the program names of the app (memory.ProgramsOf).
	Programs(app memory.UninstallApp) ([]string, error)
	// Quit asks each application of the set to quit, writing the lines of the
	// quit through l (memory.QuitForUninstall).
	Quit(ctx context.Context, l memory.Logger, app memory.UninstallApp, opt memory.UninstallOptions) (memory.UninstallResult, error)
	// WaitClear waits until nothing of the app runs, and returns what still does
	// (memory.WaitClear).
	WaitClear(ctx context.Context, app memory.UninstallApp) ([]memory.SetMember, error)
	// StillRunning looks once, with no wait, at what runs of the app
	// (memory.StillRunning). The run asks it again before it touches the first
	// item of an app it quit, so that an app opened again is not half removed.
	StillRunning(ctx context.Context, app memory.UninstallApp) ([]memory.SetMember, error)
	// Force force-quits the app's own program, under the rules of the Memory
	// module (memory.Quit with force on the row of the app).
	Force(ctx context.Context, l memory.Logger, app memory.UninstallApp) (memory.Result, error)
}

// JobControl is what stopping a job asks of launchd (package startup).
type JobControl interface {
	Take(ctx context.Context) (*startup.Snapshot, error)
	Stop(ctx context.Context, snapshotID, rowID string, o startup.StopOptions) (startup.StopResult, error)
}

// PermControl is what resetting permissions asks of macOS (package perms).
type PermControl interface {
	Take(ctx context.Context) (*perms.Snapshot, error)
	Reset(ctx context.Context, l perms.Logger, snapshotID, appKey string, services []string, o perms.ResetOptions) (perms.ResetResult, error)
	// ResetAll resets all that macOS holds for the app's own id, for an app
	// whose privacy databases could not be read (perms.ResetAllApp). The bundle
	// path is only a lookup key: the app is read afresh.
	ResetAll(ctx context.Context, l perms.Logger, bundlePath string, o perms.ResetOptions) (perms.ResetResult, error)
	// ReadApp reads the installed app at bundlePath, before its bundle moves, so
	// that the reset can name the app after the bundle is in the Trash. It is
	// never read from the Trash.
	ReadApp(ctx context.Context, bundlePath string) (apps.App, error)
	// IndexWith reads the installed apps again and adds app, as ReadApp read it:
	// the index the reset asks (perms.ResetOptions.Index) once the bundle left.
	IndexWith(ctx context.Context, app apps.App) (perms.AppIndex, error)
}

// Ledger takes the lines of quits, job stops and permission resets, besides the
// lines of items that Deps.Log takes. *records.Store is one.
type Ledger interface {
	AppendQuit(records.QuitRecord) error
	AppendStartup(records.StartupRecord) error
	AppendPermission(records.PermissionRecord) error
}

// Decision is the person's answer about an app that stayed running.
type Decision string

const (
	// DecisionForce force-quits the app's own program. It is accepted only when
	// Pending.ForceOK is set.
	DecisionForce Decision = "force"
	// DecisionTryAgain asks the app to quit once more, after the person dealt
	// with a dialog of the app. It is accepted once per app.
	DecisionTryAgain Decision = "try-again"
	// DecisionSkip leaves the app alone: nothing of it is removed.
	DecisionSkip Decision = "skip"
)

// Pending is what an app that stayed running looks like to the person.
type Pending struct {
	Plan, AppKey, Name string
	// Running names what still runs (names, never pids).
	Running []string
	// MainRunning is true when the app's own program is still running after the
	// request; ForceOK that a Force Quit may follow, under Memory's rules.
	MainRunning bool
	ForceOK     bool
	// TryAgainLeft is true until the person has tried again once.
	TryAgainLeft bool
	// Deadline is when the wait for the person's decision about this app ends.
	// It carries on across a Try Again, so a second question has less time.
	Deadline time.Time
}

// Decider blocks until the person answers for one app. The context ends after
// DecisionWindow, and then Decide must return; any error, an answer that is not
// one of the three, no answer and a Decider that is missing are all Skip. The
// engine implements it by sending quit_pending and waiting for quit_decision;
// without a terminal the answer is DecisionSkip.
type Decider interface {
	Decide(ctx context.Context, p Pending) (Decision, error)
}

// JobReport is what became of one job.
type JobReport struct {
	Label string
	// State is done, failed, refused or would-stop; Ran says launchctl was
	// really run for it.
	State  string
	Ran    bool
	Reason string
	Detail string
}

// QuitReport is what became of the quit of one app, for the event quit_done.
type QuitReport struct {
	Plan, AppKey, Name string
	DryRun             bool
	// State is gone (nothing ran), quit, force-quit, skipped (the app stayed,
	// or the person skipped it), refused (a rule forbids it), or would-quit
	// (a dry run that found the app running). The ending -incomplete on gone, quit and force-quit
	// says that a job of the app could not be stopped.
	State  string
	Reason string
	Detail string
	// Asked names the applications that were asked, Running what runs at the
	// end (what runs now for a dry run), Jobs the jobs that were stopped.
	Asked   []string
	Running []string
	Jobs    []JobReport
	Forced  bool
}

// ResetReport is what became of one permission.
type ResetReport struct {
	Key, Service, Plain string
	// State is gone (reset and read back), still-there, unknown (reset, could
	// not be read back), failed, refused, not-held (the app no longer holds
	// it) or would-reset (a dry run).
	State  string
	Reason string
	Detail string
	Pane   string
}

// SettingsReport is what became of the permissions and settings of one app,
// for the event settings_done.
type SettingsReport struct {
	Plan, AppKey, Name string
	DryRun             bool
	Resets             []ResetReport
	Stops              []JobReport
	// Left are the rows macOS gives no way to remove, for the buttons of
	// System Settings.
	Left []plan.LeftEntry
	// ResetAll is set when the permissions of the app could not be read at plan
	// time, and Detail says what could and could not be done about it.
	ResetAll bool
	Detail   string
}

// Restated is what execute says it believes about the quits and settings of a
// plan, which must be the plan's own.
type Restated struct {
	QuitApps     []string
	SettingsApps []string
	QuitOwners   []string
}

// Errors of a run whose restated fields are not the plan's. The plan is spent.
var (
	ErrQuitMismatch     = errors.New("executor: the apps to quit of the request are not the apps to quit of the plan")
	ErrSettingsMismatch = errors.New("executor: the apps whose settings are handled in the request are not those of the plan")
	// ErrRestatedRequired is returned by Run for a plan that has quits or
	// settings: such a plan runs only through RunWith, which checks the restated
	// fields.
	ErrRestatedRequired = errors.New("executor: a plan with quits or settings must be run with RunWith, which checks what the request restates")
)

// CheckRestated compares what an execute request restated with the plan. The
// sets must be equal; an absent list is an empty one. The engine calls it after
// the plan was taken, as it does for the removal, so that a stale screen can
// never quit an app it did not show.
func CheckRestated(p *plan.Plan, r Restated) error {
	if p == nil {
		return errors.New("executor: no plan")
	}
	if !plan.SameKeys(p.QuitApps, r.QuitApps) {
		return fmt.Errorf("%w (request %v, plan %v)", ErrQuitMismatch, r.QuitApps, p.QuitApps)
	}
	if !plan.SameKeys(p.QuitOwners, r.QuitOwners) {
		return fmt.Errorf("%w (request %v, plan %v)", ErrQuitMismatch, r.QuitOwners, p.QuitOwners)
	}
	if !plan.SameKeys(p.SettingsApps, r.SettingsApps) {
		return fmt.Errorf("%w (request %v, plan %v)", ErrSettingsMismatch, r.SettingsApps, p.SettingsApps)
	}
	return nil
}

// blocked is why nothing of an app is removed.
type blocked struct{ reason, detail string }

// uninstall is the state of the quit, job and settings work of one run.
type uninstall struct {
	// blocked holds the apps whose items are all skipped, by app key.
	blocked map[string]blocked
	// assume holds, in a dry run, the apps found running whose quit is assumed.
	assume map[string]bool
	// notes are the detail of the items of an app in a dry run.
	notes map[string]string
	// settings are the settings plans by app key; done the apps whose phase ran.
	settings map[string]plan.SettingsPlan
	done     map[string]bool
	// stopped holds the jobs already stopped, by app key and label.
	stopped map[string]bool
	// quitApps holds the apps that were quit (or found gone) in this run, as
	// the quit phase built them, and rechecked those looked at again before
	// their first item.
	quitApps  map[string]memory.UninstallApp
	rechecked map[string]bool
	// jobsStopped and resetDone are what the run really did for an app, for the note on a bundle
	// that did not go: jobs really stopped and permissions really reset.
	jobsStopped map[string][]string
	resetDone   map[string][]string
	// resetUnchecked holds the permissions macOS took the reset of and that
	// Preen could not check.
	resetUnchecked map[string][]string
	// pending holds the report of the settings step of each app that reached it
	// before its bundle moved; the step ends in finishSettings. carried holds what
	// the permission reset needs of the app, read before its bundle moved.
	pending map[string]*SettingsReport
	carried map[string]*permCarry
	// agentSeen holds, by item id, the answer of launchAgent for a launch-agent
	// part: nil when its job was dealt with, the result that ends the part when not.
	agentSeen map[string]*Result
	// trashed and deleted say that a part of the app really went to the Trash,
	// or was deleted.
	trashed, deleted map[string]bool
	quits            int
	sets             int
	// deadline is when the person's decision about the app named by
	// deadlineKey runs out; it is set by the first question about that app.
	deadline    time.Time
	deadlineKey string
}

func (u *uninstall) noteJob(key, label string) {
	if key == "" {
		return
	}
	if u.jobsStopped == nil {
		u.jobsStopped = map[string][]string{}
	}
	u.jobsStopped[key] = append(u.jobsStopped[key], label)
}

func (u *uninstall) noteReset(key, plain string) {
	if key == "" {
		return
	}
	if u.resetDone == nil {
		u.resetDone = map[string][]string{}
	}
	u.resetDone[key] = append(u.resetDone[key], plain)
}

func (u *uninstall) noteResetUnchecked(key, plain string) {
	if key == "" {
		return
	}
	if u.resetUnchecked == nil {
		u.resetUnchecked = map[string][]string{}
	}
	u.resetUnchecked[key] = append(u.resetUnchecked[key], plain)
}

func (u *uninstall) notePart(key string, res Result) {
	if key == "" {
		return
	}
	switch res.State {
	case Trashed:
		if u.trashed == nil {
			u.trashed = map[string]bool{}
		}
		u.trashed[key] = true
	case Deleted:
		if u.deleted == nil {
			u.deleted = map[string]bool{}
		}
		u.deleted[key] = true
	}
}

// noteStopped says, on the result of a bundle that did not move, which jobs of
// its app this run stopped and that they start again at the next login. The cause
// of the failure stays in the result's detail.
func (u *uninstall) noteStopped(res *Result, key string) {
	jobs := u.jobsStopped[key]
	if len(jobs) == 0 {
		return
	}
	res.StoppedJobs = append([]string(nil), jobs...)
	res.StoppedText = JobsText(jobs)
}

// JobsText is the sentence that says which jobs of an app were stopped although
// the app stays: they start again at the next login. It is empty for no job.
func JobsText(jobs []string) string {
	if len(jobs) == 0 {
		return ""
	}
	return "Preen stopped its jobs: " + strings.Join(jobs, ", ") + ". They start again at the next login."
}

// ResetUncheckedText is the sentence for a permission that macOS took the reset
// of and that Preen could not read back. Such a reset is never called "reset".
const ResetUncheckedText = "macOS took the reset; Preen could not check it"

func (u *uninstall) block(key, reason, detail string) {
	if u.blocked == nil {
		u.blocked = map[string]blocked{}
	}
	if _, ok := u.blocked[key]; !ok {
		u.blocked[key] = blocked{reason, detail}
	}
}

func (r *run) jobsOn() bool { return r.e.d.Jobs != nil && r.e.d.Ledger != nil }

// quitLines adds the plan, the app and the flow to every line of a quit that
// package memory writes.
type quitLines struct {
	l      Ledger
	plan   string
	appKey string
	via    string
}

func (q quitLines) AppendQuit(r records.QuitRecord) error {
	r.Plan, r.AppKey, r.Via = q.plan, q.appKey, q.via
	return q.l.AppendQuit(r)
}

func (r *run) protected(id string) bool {
	if r.e.d.ProtectedApp != nil {
		return r.e.d.ProtectedApp(id)
	}
	cat, err := catalogue.Default()
	if err != nil {
		return true // not known: not quit
	}
	_, ok := cat.ProtectedApp(id)
	return ok
}

func (r *run) emitQuit(q QuitReport) {
	if r.e.d.OnQuit != nil {
		r.e.d.OnQuit(q)
	}
}

func (r *run) emitSettings(s SettingsReport) {
	if r.e.d.OnSettings != nil {
		r.e.d.OnSettings(s)
	}
}

func under(path, dir string) bool {
	path, dir = filepath.Clean(path), filepath.Clean(dir)
	return strings.EqualFold(path, dir) || strings.HasPrefix(strings.ToLower(path), strings.ToLower(dir)+"/")
}

func mapReason(code string) string {
	switch code {
	case memory.UninstallThisSession:
		return ReasonThisSession
	case memory.UninstallRefused:
		return ReasonQuitRefused
	case memory.ReasonChanged:
		return ReasonChanged
	case memory.ReasonCancelled:
		return ReasonCancelled
	}
	return ReasonQuitRefused
}

func names(ms []memory.SetMember) []string {
	var out []string
	seen := map[string]bool{}
	for _, m := range ms {
		if !seen[m.Name] {
			seen[m.Name] = true
			out = append(out, m.Name)
		}
	}
	return out
}

func stillText(name string, left []memory.SetMember) string {
	if len(left) == 0 {
		return name + " is still running"
	}
	return fmt.Sprintf("%s is still running (%s)", name, strings.Join(names(left), ", "))
}

// bundleItem finds the bundle of an app among the accepted items.
func bundleItem(p *plan.Plan, key string) (plan.Accepted, bool) {
	for _, a := range p.Accepted {
		if plan.IsBundle(a.Item) && a.Item.AppKey == key {
			return a, true
		}
	}
	// The bundle of an app that goes to root is not accepted here: the plan keeps
	// it as the bundle "by administrator". This engine reads from it and never
	// moves it.
	for _, ra := range p.RootApps {
		if ra.AppKey == key {
			return plan.Accepted{Item: ra.Item, Action: plan.ActionTrash}, true
		}
	}
	return plan.Accepted{}, false
}

// rootAppOf returns the plan's root app of an app key.
func rootAppOf(p *plan.Plan, key string) (plan.RootAppPlan, bool) {
	for _, ra := range p.RootApps {
		if ra.AppKey == key {
			return ra, true
		}
	}
	return plan.RootAppPlan{}, false
}

// uninstallApp builds the app the memory functions work with, from the plan and
// a fresh read of its programs. The parts are those of the plan that are still
// accepted.
func (r *run) uninstallApp(ctx context.Context, p *plan.Plan, qp plan.QuitPlan, b plan.Accepted) memory.UninstallApp {
	accepted := map[string]bool{}
	for _, a := range p.Accepted {
		accepted[a.Item.Path] = true
	}
	app := memory.UninstallApp{Name: qp.Name, BundleID: b.Item.App, BundlePath: b.Item.Path,
		Owners: append([]string(nil), qp.Owners...), Protected: r.protected}
	for _, part := range qp.Parts {
		if accepted[part] {
			app.Parts = append(app.Parts, part)
		}
	}
	if progs, err := r.e.d.Apps.Programs(app); err == nil {
		app.Programs = progs
	}
	// An app that goes to root: the programs of the jobs that the root engine
	// stops are not the person's to quit and do not hold the app back. launchd is
	// asked now for their pids; a read that fails passes nothing.
	if ra, ok := rootAppOf(p, qp.AppKey); ok && len(ra.Stops) > 0 && r.e.d.RootJobs != nil {
		if jobs, err := r.e.d.RootJobs(ctx, ra.Stops); err == nil {
			app.RootStops = append([]string(nil), ra.Stops...)
			app.RootJobs = jobs
		}
	}
	return app
}

// quitPhase runs before any item is touched: each app the plan quits
// is asked to quit, its jobs are stopped, and what runs is checked. An app that
// stays, or may not be quit, has every one of its items skipped. In a dry run
// nothing is asked, stopped or reset.
func (r *run) quitPhase(ctx context.Context, p *plan.Plan, dry bool) {
	for _, sp := range p.Settings {
		if r.u.settings == nil {
			r.u.settings = map[string]plan.SettingsPlan{}
		}
		r.u.settings[sp.AppKey] = sp
	}
	for _, qp := range p.Quits {
		b, ok := bundleItem(p, qp.AppKey)
		if !ok {
			continue // the bundle did not make the plan: nothing to quit
		}
		rep := QuitReport{Plan: p.ID, AppKey: qp.AppKey, Name: qp.Name, DryRun: dry}
		switch {
		case r.logErr != nil || ctx.Err() != nil:
			return // the items are skipped as log-failed or cancelled
		case qp.Refused != nil:
			r.u.block(qp.AppKey, string(qp.Refused.Reason), qp.Refused.Detail)
			rep.State, rep.Reason, rep.Detail = "refused", string(qp.Refused.Reason), qp.Refused.Detail
		case dry:
			r.dryQuit(ctx, p, qp, b, &rep)
		default:
			r.quitOne(ctx, p, qp, b, &rep)
		}
		r.emitQuit(rep)
	}
}

// refuseApp ends the quit of an app for a reason and says so in the report.
func (r *run) refuseApp(key string, rep *QuitReport, state, reason, detail string) {
	r.u.block(key, reason, detail)
	rep.State, rep.Reason, rep.Detail = state, reason, detail
}

// dryQuit says what the quit would do. It reads what runs and asks, stops and
// changes nothing.
func (r *run) dryQuit(ctx context.Context, p *plan.Plan, qp plan.QuitPlan, b plan.Accepted, rep *QuitReport) {
	var running []memory.SetMember
	var ask []string
	if r.e.d.Apps != nil {
		app := r.uninstallApp(ctx, p, qp, b)
		set, err := r.e.d.Apps.RunningSet(ctx, app)
		switch {
		case err != nil:
			r.refuseApp(qp.AppKey, rep, "refused", ReasonOwnerUnknown, "could not tell what runs of the app: "+err.Error())
			return
		case set.Refusal != nil:
			r.refuseApp(qp.AppKey, rep, "refused", mapReason(set.Refusal.Reason), set.Refusal.Detail)
			return
		}
		running = set.Members
		for _, m := range set.Applications() {
			ask = append(ask, m.Name)
		}
	} else {
		for _, f := range qp.Running {
			running = append(running, memory.SetMember{Name: f.Name})
		}
		ask = qp.Ask
	}
	rep.Running, rep.Asked = names(running), ask
	if len(running) == 0 {
		rep.State = "gone"
		return
	}
	rep.State = "would-quit"
	rep.Detail = fmt.Sprintf("would first ask %s to quit", qp.Name)
	note := rep.Detail + "; running now: " + strings.Join(rep.Running, ", ")
	for _, j := range qp.Jobs {
		rep.Jobs = append(rep.Jobs, JobReport{Label: j.Label, State: "would-stop"})
	}
	if len(qp.Jobs) > 0 {
		var labels []string
		for _, j := range qp.Jobs {
			labels = append(labels, j.Label)
		}
		note += "; would stop: " + strings.Join(labels, ", ")
	}
	if r.u.assume == nil {
		r.u.assume, r.u.notes = map[string]bool{}, map[string]string{}
	}
	r.u.assume[qp.AppKey], r.u.notes[qp.AppKey] = true, note
}

// bundleReasonText says in words why the check of the bundle refused it.
func bundleReasonText(reason string) string {
	switch reason {
	case ReasonNeedsAdmin:
		return "the app needs an administrator to be moved: move it to the Trash in Finder"
	case ReasonNeedsHelper:
		return plan.NeedsHelperDetail
	case ReasonChanged:
		return "the app is not the one the plan saw"
	case ReasonProtected:
		return "the app is one that is never moved"
	case ReasonSystemExtension:
		return "the app holds a system extension: remove it in Finder"
	case ReasonOtherDevice:
		return "the app is on another device than its folder"
	}
	return "the app was refused by the check of the bundle (" + reason + ")"
}

// quitOne is the quit of one app in a real run.
func (r *run) quitOne(ctx context.Context, p *plan.Plan, qp plan.QuitPlan, b plan.Accepted, rep *QuitReport) {
	key := qp.AppKey
	if r.e.d.Apps == nil || r.e.d.Ledger == nil {
		r.refuseApp(key, rep, "refused", ReasonQuitRefused, "this engine cannot quit apps")
		return
	}
	// The bundle is the one the plan saw, and nothing about it changed.
	act := b.Action
	if act == plan.ActionDeletePermanently {
		act = plan.ActionTrash
	}
	if ra, toRoot := rootAppOf(p, key); toRoot {
		// The root engine moves this bundle: only the needs-admin verdict and the
		// Finder route are lifted, every other doubt refuses before anything of the
		// app is asked.
		if reason, detail := r.rootRecheck(ra); reason != "" {
			r.refuseApp(key, rep, "refused", reason, detail)
			return
		}
	} else if reason := r.bundleRecheck(b.Item, act); reason != "" {
		r.refuseApp(key, rep, "refused", reason, bundleReasonText(reason))
		return
	}
	app := r.uninstallApp(ctx, p, qp, b)
	lines := quitLines{l: r.e.d.Ledger, plan: p.ID, appKey: key, via: records.ViaUninstall}
	seen := func(m memory.SetMember) bool {
		for _, f := range qp.Running {
			if f.PID == m.PID && f.Start.Equal(m.Start) && f.Exe == m.Exe {
				return true
			}
		}
		return false
	}
	opt := memory.UninstallOptions{Accept: func(m memory.SetMember) (bool, string) {
		if under(m.BundlePath, app.BundlePath) || seen(m) {
			return true, ""
		}
		return false, m.Name + " is not part of the app the plan saw"
	}}
	// stopAndClear stops the named jobs and waits for the app to clear. A job
	// that could not be stopped is reported, and the app is not counted as
	// cleanly quit.
	stopAndClear := func() (left []memory.SetMember, ok bool) {
		// Only the latest try counts: an earlier failure may have been made good.
		if rep.Reason == ReasonJobNotStopped {
			rep.Reason, rep.Detail = "", ""
		}
		jobs := r.stopJobs(ctx, p.ID, key, app, b.Item.Path, qp.Jobs)
		for _, j := range jobs {
			at := -1
			for i := range rep.Jobs {
				if rep.Jobs[i].Label == j.Label {
					at = i
				}
			}
			if at < 0 {
				rep.Jobs = append(rep.Jobs, j)
			} else {
				rep.Jobs[at] = j
			}
		}
		var failed []string
		for _, j := range jobs {
			if j.State == "failed" || j.State == "refused" {
				failed = append(failed, j.Label)
			}
		}
		if len(failed) > 0 {
			rep.Reason = ReasonJobNotStopped
			rep.Detail = "its jobs could not be stopped: " + strings.Join(failed, ", ")
		}
		left, werr := r.e.d.Apps.WaitClear(ctx, app)
		if werr != nil {
			r.refuseApp(key, rep, "skipped", ReasonOwnerUnknown, "could not tell whether the app still runs: "+werr.Error())
			return nil, false
		}
		return left, true
	}
	finish := func(state string) {
		rep.State, rep.Running = state, nil
		if rep.Reason == ReasonJobNotStopped {
			rep.State = state + "-incomplete"
		}
		if r.u.quitApps == nil {
			r.u.quitApps = map[string]memory.UninstallApp{}
		}
		r.u.quitApps[key] = app
	}

	tried := false
	asked := map[string]bool{}
	for attempt := 0; ; attempt++ {
		res, err := r.e.d.Apps.Quit(ctx, lines, app, opt)
		for _, a := range res.Applications {
			if !asked[a.Name] {
				asked[a.Name] = true
				rep.Asked = append(rep.Asked, a.Name)
			}
		}
		if len(res.Applications) > 0 && attempt == 0 {
			r.u.quits++
		}
		switch {
		case errors.Is(err, memory.ErrLog):
			r.logErr = fmt.Errorf("executor: log: %w", err)
			r.refuseApp(key, rep, "refused", ReasonLogFailed, err.Error())
			return
		case err != nil && ctx.Err() != nil:
			r.refuseApp(key, rep, "skipped", ReasonCancelled, "the run was stopped")
			return
		case err != nil:
			r.refuseApp(key, rep, "refused", ReasonOwnerUnknown, "could not tell what runs of the app: "+err.Error())
			return
		}
		switch res.State {
		case memory.StateGone:
			// An app that ended by itself still has its jobs loaded.
			if len(qp.Jobs) == 0 {
				finish("gone")
				return
			}
		case memory.StateRefused:
			reason := mapReason(res.Reason)
			if res.Reason == memory.ReasonBusy {
				reason = ReasonOwnerRunning
			}
			r.refuseApp(key, rep, "refused", reason, res.Detail)
			return
		case memory.StateFailed:
			if res.Reason == memory.ReasonLogFailed {
				r.logErr = fmt.Errorf("executor: log: %w", memory.ErrLog)
				r.refuseApp(key, rep, "refused", ReasonLogFailed, res.Detail)
				return
			}
			if res.Reason == memory.ReasonCancelled || ctx.Err() != nil {
				r.refuseApp(key, rep, "skipped", ReasonCancelled, res.Detail)
				return
			}
			r.refuseApp(key, rep, "skipped", ReasonOwnerRunning, qp.Name+" did not take the request to quit: "+res.Detail)
			return
		}
		// quit or still-running. Jobs stop only after the app itself ended: an app
		// that refused to quit keeps its helpers.
		left := res.Remaining
		mainRunning, forceOK := res.MainRunning, res.ForceOK
		if res.State == memory.StateQuit || res.State == memory.StateGone {
			var ok bool
			if left, ok = stopAndClear(); !ok {
				return
			}
			if len(left) == 0 {
				if res.State == memory.StateGone {
					finish("gone")
				} else {
					finish("quit")
				}
				return
			}
			mainRunning, forceOK = false, false
		}
		if r.logErr != nil {
			r.refuseApp(key, rep, "refused", ReasonLogFailed, "the operations log could not be written")
			return
		}

		// Something still runs: no item of the app is touched. The person decides.
		pend := Pending{Plan: p.ID, AppKey: key, Name: qp.Name, Running: names(left), MainRunning: mainRunning,
			ForceOK: forceOK, TryAgainLeft: !tried}
		rep.Running = pend.Running
		dec := r.decide(ctx, pend)
		if ctx.Err() != nil {
			r.refuseApp(key, rep, "skipped", ReasonCancelled, "the run was stopped while the person was asked")
			return
		}
		switch {
		case dec == DecisionTryAgain && !tried:
			tried = true
			continue
		case dec == DecisionForce && forceOK:
			fres, ferr := r.e.d.Apps.Force(ctx, lines, app)
			if errors.Is(ferr, memory.ErrLog) {
				r.logErr = fmt.Errorf("executor: log: %w", ferr)
				r.refuseApp(key, rep, "refused", ReasonLogFailed, ferr.Error())
				return
			}
			if ferr != nil || (fres.State != memory.StateQuit && fres.State != memory.StateGone) {
				detail := fres.Detail
				if ferr != nil {
					detail = ferr.Error()
				}
				r.refuseApp(key, rep, "skipped", ReasonOwnerRunning, qp.Name+" did not end after Force Quit: "+detail)
				return
			}
			rep.Forced = true
			after, ok := stopAndClear()
			switch {
			case !ok:
			case len(after) > 0:
				rep.Running = names(after)
				r.refuseApp(key, rep, "skipped", ReasonOwnerRunning, stillText(qp.Name, after)+" after Force Quit")
			default:
				finish("force-quit")
			}
			return
		}
		rep.Running = pend.Running
		r.refuseApp(key, rep, "skipped", ReasonOwnerRunning, stillText(qp.Name, left)+" and was left alone")
		return
	}
}

// decide asks the person, within the window. Anything but a clear answer is a
// skip. The Decider runs in one goroutine of its own, so that the window ends
// the wait even for a Decider that ignores its context; such a Decider keeps
// that one goroutine until it returns, and its answer is dropped (the channel
// holds it, so the goroutine never blocks). A caller checks ctx afterwards: a
// cancelled run is not a skip.
func (r *run) decide(ctx context.Context, p Pending) Decision {
	if r.e.d.Decide == nil {
		return DecisionSkip
	}
	wait := r.e.d.DecisionWait
	if wait <= 0 {
		wait = DecisionWindow
	}
	if r.u.deadline.IsZero() || r.u.deadlineKey != p.AppKey {
		r.u.deadline, r.u.deadlineKey = time.Now().Add(wait), p.AppKey
	}
	p.Deadline = r.u.deadline
	dctx, cancel := context.WithDeadline(ctx, r.u.deadline)
	defer cancel()
	type answer struct {
		dec Decision
		err error
	}
	ch := make(chan answer, 1)
	decider := r.e.d.Decide
	go func() {
		d, err := decider.Decide(dctx, p)
		ch <- answer{d, err}
	}()
	var a answer
	select {
	case a = <-ch:
	case <-dctx.Done():
		return DecisionSkip
	}
	if a.err != nil || dctx.Err() != nil {
		return DecisionSkip
	}
	switch a.dec {
	case DecisionForce, DecisionTryAgain:
		return a.dec
	}
	return DecisionSkip
}

// insideApp says whether a path lies inside the bundle of the app or is the
// plist of one of its launch-agent parts.
func (r *run) insideApp(bundle string, plists []string) func(string) bool {
	return func(path string) bool {
		if bundle != "" && under(path, bundle) {
			return true
		}
		for _, p := range plists {
			if strings.EqualFold(filepath.Clean(path), filepath.Clean(p)) {
				return true
			}
		}
		return false
	}
}

// stopJobs stops the named jobs of an app that launchd still has loaded, each
// with its own asked and outcome lines, once. A job that is not among the named
// is never stopped. Without job control no job is stopped, and each is reported
// as failed.
func (r *run) stopJobs(ctx context.Context, planID, key string, app memory.UninstallApp, bundlePath string, named []plan.JobFact) []JobReport {
	var out []JobReport
	var todo []plan.JobFact
	for _, j := range named {
		if !r.u.stopped[key+"\x00"+j.Label] {
			todo = append(todo, j)
		}
	}
	if len(todo) == 0 {
		return nil
	}
	if !r.jobsOn() {
		for _, j := range todo {
			out = append(out, JobReport{Label: j.Label, State: "failed", Reason: ReasonJobNotStopped, Detail: DetailNoJobControl})
		}
		return out
	}
	snap, err := r.e.d.Jobs.Take(ctx)
	if err != nil {
		for _, j := range todo {
			out = append(out, JobReport{Label: j.Label, State: "failed", Reason: startup.ReasonStateUnknown,
				Detail: "the list of jobs could not be read, so the job was not stopped"})
		}
		return out
	}
	byLabel := map[string]startup.AppJob{}
	for _, j := range startup.JobsOfApp(snap, app.BundleID, bundlePath) {
		if _, ok := byLabel[j.Label]; !ok {
			byLabel[j.Label] = j
		}
	}
	inside := r.insideApp(bundlePath, r.agentPlists(key))
	markStopped := func(label string) {
		if r.u.stopped == nil {
			r.u.stopped = map[string]bool{}
		}
		r.u.stopped[key+"\x00"+label] = true
	}
	for _, j := range todo {
		job, ok := byLabel[j.Label]
		switch {
		case !ok:
			markStopped(j.Label)
			out = append(out, JobReport{Label: j.Label, State: "done", Detail: "the job is no longer listed for this app"})
			continue
		case job.Loaded == startup.No:
			markStopped(j.Label)
			out = append(out, JobReport{Label: j.Label, State: "done", Detail: "the job is not loaded"})
			continue
		}
		rep := r.stopOne(ctx, planID, snap.ID, job, app.BundleID, inside)
		if rep.State == "done" {
			markStopped(j.Label)
			if rep.Ran {
				r.u.noteJob(key, j.Label)
			}
		}
		out = append(out, rep)
		if r.logErr != nil {
			break
		}
	}
	return out
}

// agentPlists are the plists of the launch-agent parts of an app, in both
// spellings of the home.
func (r *run) agentPlists(key string) []string {
	var out []string
	for _, a := range r.pl.Accepted {
		it := a.Item
		if plan.IsAppItem(it) && it.Part == catalogue.PartLaunchAgent && it.AppKey == key {
			out = append(out, it.Path)
			if strings.HasPrefix(it.Path, r.plain+"/") {
				out = append(out, filepath.Join(r.home, strings.TrimPrefix(it.Path, r.plain+"/")))
			}
		}
	}
	return out
}

// stopOne stops one job of the person's domain through startup.StopJob, with
// the line "asked" before launchctl is run and the outcome line after.
func (r *run) stopOne(ctx context.Context, planID, snapshotID string, job startup.AppJob, appID string, inside func(string) bool) JobReport {
	line := func(state records.StartupState, res startup.StopResult) records.StartupRecord {
		rec := records.StartupRecord{Action: startup.ActionStopJob, State: state, Label: job.Label, ItemKind: job.Kind,
			Scope: job.Scope, Plist: job.Plist, App: appID, Plan: planID, Reason: res.Reason, Detail: res.Detail}
		if res.Ran {
			rec.Runs = []records.StartupRun{{Form: res.RunForm, Exit: res.RunExit}}
		}
		return rec
	}
	res, err := r.e.d.Jobs.Stop(ctx, snapshotID, job.RowID, startup.StopOptions{
		Inside: inside,
		Asked: func([]string) error {
			return r.e.d.Ledger.AppendStartup(line(records.StartupAsked, startup.StopResult{}))
		},
	})
	switch {
	case errors.Is(err, startup.ErrLog):
		r.logErr = fmt.Errorf("executor: log: %w", err)
		return JobReport{Label: job.Label, State: "failed", Reason: ReasonLogFailed, Detail: res.Detail}
	case err != nil:
		return JobReport{Label: job.Label, State: "failed", Reason: ReasonJobNotStopped, Detail: "the job could not be stopped: " + err.Error()}
	}
	state := records.StartupState(res.State)
	if lerr := r.e.d.Ledger.AppendStartup(line(state, res)); lerr != nil {
		r.logErr = fmt.Errorf("executor: log: %w", lerr)
		res.Detail += "; the operations log could not be written: " + lerr.Error()
	}
	return JobReport{Label: job.Label, State: res.State, Ran: res.Ran, Reason: res.Reason, Detail: res.Detail}
}

// blockedResult is the skip of an item whose app stayed running or may not be
// quit, and false when the item is not blocked.
func (r *run) blockedResult(it scanner.Item) (Result, bool) {
	if len(r.u.blocked) == 0 || !plan.IsAppItem(it) || plan.IsLeftover(it) {
		return Result{}, false
	}
	if plan.IsShared(it) {
		for _, k := range it.AppKeys {
			if b, ok := r.u.blocked[k]; ok {
				res := r.skip(it, ReasonAppIncomplete)
				res.Detail = DetailNotQuit + " (" + b.detail + ")"
				return res, true
			}
		}
		return Result{}, false
	}
	b, ok := r.u.blocked[it.AppKey]
	if !ok {
		return Result{}, false
	}
	res := r.skip(it, b.reason)
	res.Detail = b.detail
	if !strings.Contains(res.Detail, DetailNotQuit) {
		res.Detail += "; " + DetailNotQuit
	}
	return res, true
}

// assumesQuit says whether, in a dry run, the item belongs to an app that is
// found running and would be quit first: its owner checks are then not held
// against it.
func (r *run) assumesQuit(it scanner.Item) bool {
	return r.dryRun && len(r.u.assume) > 0 && plan.IsAppItem(it) && !plan.IsLeftover(it) && !plan.IsShared(it) && r.u.assume[it.AppKey]
}

// dryNote is the detail of an item of an app that would be quit first.
func (r *run) dryNote(it scanner.Item) string {
	if !r.assumesQuit(it) {
		return ""
	}
	return r.u.notes[it.AppKey]
}

// launchAgent stops the job of a launch-agent part before its plist moves
// It returns the detail of a dry run, and a result when the item
// must not go on: the job is loaded and could not be stopped, or there is no way
// to tell or to stop it.
//
// Without job control a launch-agent part is never moved: it is skipped as
// job-not-stopped, since moving the plist of a loaded job leaves it running. The
// engine always wires job control, so this is the answer of an executor built
// without it, and the only one.
func (r *run) launchAgent(ctx context.Context, a plan.Accepted, resolved string) (string, *Result) {
	it := a.Item
	if !plan.IsAppItem(it) || it.Part != catalogue.PartLaunchAgent || plan.IsShared(it) {
		return "", nil
	}
	// The job is dealt with once. The stop is asked before the bundle of its app
	// moves (stopAgentJobs); the part's own turn comes after, and says the same.
	if !r.dryRun {
		if v, ok := r.u.agentSeen[it.ID]; ok {
			if v == nil {
				return "", nil
			}
			res := *v
			return "", &res
		}
		n, stop := r.launchAgentOnce(ctx, a, resolved)
		if r.u.agentSeen == nil {
			r.u.agentSeen = map[string]*Result{}
		}
		r.u.agentSeen[it.ID] = stop
		return n, stop
	}
	return r.launchAgentOnce(ctx, a, resolved)
}

// launchAgentOnce is launchAgent for the first time it is asked for an item.
func (r *run) launchAgentOnce(ctx context.Context, a plan.Accepted, resolved string) (string, *Result) {
	it := a.Item
	stop := func(reason, detail string) (string, *Result) {
		res := r.skip(it, reason)
		res.Detail = detail
		return "", &res
	}
	if !r.jobsOn() {
		return stop(ReasonJobNotStopped, DetailNoJobControl+", so the plist of its job was not moved")
	}
	snap, err := r.e.d.Jobs.Take(ctx)
	if err != nil {
		return stop(ReasonJobNotStopped, "the list of jobs could not be read, so it is not known whether its job runs")
	}
	bundlePath := ""
	if b, ok := bundleItem(r.pl, it.AppKey); ok && it.AppKey != "" {
		bundlePath = b.Item.Path
	}
	var job *startup.AppJob
	for _, j := range startup.JobsOfApp(snap, it.App, bundlePath) {
		if j.Plist != "" && (strings.EqualFold(j.Plist, it.Path) || strings.EqualFold(j.Plist, resolved)) {
			j := j
			job = &j
			break
		}
	}
	if job == nil {
		// A job of the person's domain that was loaded from this plist but is not
		// one of the app's by the tie rules is still a running job: the plist is
		// not moved from under it.
		for _, row := range snap.Rows {
			if row.Domain == "gui" && row.Loaded != startup.No && (isPlistOf(row.Plist, it.Path, resolved) || isPlistOf(row.LoadedFrom, it.Path, resolved)) {
				return stop(ReasonJobNotStopped, "its job "+row.Label+" is loaded and Preen cannot tell that it belongs to the app, so it was not moved: stop it first")
			}
		}
		return "", nil
	}
	if job.Loaded == startup.No {
		return "", nil
	}
	if r.dryRun {
		return "would first stop its login item " + job.Label, nil
	}
	rep := r.stopOne(ctx, r.planID, snap.ID, *job, it.App, r.insideApp(bundlePath, []string{it.Path, resolved}))
	if r.logErr != nil {
		return stop(ReasonLogFailed, rep.Detail)
	}
	if rep.State != "done" {
		return stop(ReasonJobNotStopped, "its job "+job.Label+" could not be stopped, so it was not moved: "+rep.Detail)
	}
	if rep.Ran {
		r.u.noteJob(it.AppKey, job.Label)
	}
	return "", nil
}

// stopAgentJobs stops, right before the bundle of an app moves, the loaded jobs of
// the launch-agent parts of the same app that are in the plan (see launchAgent).
// A part that its own turn would refuse (on an ignore list, protected, not what
// the scan saw) has its job left alone. A job that cannot be stopped is left to
// the turn of its part, which refuses to move its plist. It says whether it
// looked at any part (the stop can take long, so the caller asks its questions
// again), and returns a result only when the log failed, which ends the bundle.
func (r *run) stopAgentJobs(ctx context.Context, bundle scanner.Item) (*Result, bool) {
	asked := false
	for _, a := range r.pl.Accepted {
		it := a.Item
		if !plan.IsAppItem(it) || it.Part != catalogue.PartLaunchAgent || plan.IsShared(it) || it.AppKey == "" || it.AppKey != bundle.AppKey {
			continue
		}
		if !r.partFit(it) {
			continue
		}
		asked = true
		resolved := it.Path
		if rp, err := filepath.EvalSymlinks(it.Path); err == nil {
			resolved = rp
		}
		_, _ = r.launchAgent(ctx, a, resolved)
		if r.logErr != nil {
			res := r.skip(bundle, ReasonLogFailed)
			return &res, asked
		}
	}
	return nil, asked
}

// partFit says whether a part of an app would pass the checks of its own turn
// that do not need the app to be gone: its kind, its place in the home, the ignore
// lists, the protected paths, and its identity against the scan. A part that
// does not has its job left alone.
func (r *run) partFit(it scanner.Item) bool {
	if plan.KindGuard(it) != "" || plan.AppPolicy(it, plan.ActionTrash) != "" || r.e.d.RootMover != nil || r.checker == nil {
		return false
	}
	if !strings.HasPrefix(it.Path, r.plain+"/") || filepath.Clean(it.Path) != it.Path {
		return false
	}
	if _, _, hit := plan.IgnoredBy(it.Path, r.ignored); hit {
		return false
	}
	if !r.checker.Check(it.Path).Allowed {
		return false
	}
	resolved := filepath.Join(r.home, strings.TrimPrefix(it.Path, r.plain+"/"))
	dir, err := fsx.OpenRoot(filepath.Dir(resolved))
	if err != nil {
		return false
	}
	defer dir.Close()
	id, _, err := dir.Lstat(filepath.Base(resolved))
	return err == nil && sameIdentity(id, it.Identity)
}

// isPlistOf says whether a path the row names is one of the two paths of the item.
func isPlistOf(path string, itemPaths ...string) bool {
	if path == "" {
		return false
	}
	for _, p := range itemPaths {
		if strings.EqualFold(path, p) {
			return true
		}
	}
	return false
}

// permCarry is what the permission reset of an app needs, read before its bundle
// moves: the permissions snapshot and the app as the index of installed apps
// has it. The bundle path is gone once the bundle is in the Trash, and nothing is
// read from the Trash.
type permCarry struct {
	snap    *perms.Snapshot
	snapErr error
	app     apps.App
	appErr  error
}

// settingsBefore is the first half of the settings step of an app, right before
// its bundle goes: its remaining jobs are stopped and what the
// permission reset needs is read. The permissions are reset only after the bundle
// moved (finishSettings), so a bundle that stays keeps its permissions. A dry run
// says what the whole step would do. It never keeps the bundle from going unless
// the log fails. It returns the detail of a dry run and the result that ends the
// item.
func (r *run) settingsBefore(ctx context.Context, a plan.Accepted) (string, *Result) {
	it := a.Item
	sp, ok := r.u.settings[it.AppKey]
	if !ok || r.u.done[it.AppKey] {
		return "", nil
	}
	if r.u.done == nil {
		r.u.done = map[string]bool{}
	}
	r.u.done[it.AppKey] = true
	rep := SettingsReport{Plan: r.planID, AppKey: sp.AppKey, Name: sp.Name, DryRun: r.dryRun, Left: append([]plan.LeftEntry(nil), sp.Left...),
		ResetAll: sp.ResetAll}
	if r.dryRun {
		for _, j := range sp.Stop {
			rep.Stops = append(rep.Stops, JobReport{Label: j.Label, State: "would-stop"})
		}
		// The resets are asked of perms with DryRun, which only reads: what it
		// answers is what a real run would meet.
		r.resetPermissions(ctx, a, sp, &rep)
		var would, wouldNot []string
		for _, x := range rep.Resets {
			switch x.State {
			case "would-reset":
				would = append(would, x.Plain)
			case "not-held":
			default:
				why := x.Reason
				if why == "" {
					why = x.State
				}
				wouldNot = append(wouldNot, x.Plain+" ("+why+")")
			}
		}
		var parts []string
		if len(would) > 0 {
			parts = append(parts, "would reset: "+strings.Join(would, ", "))
		}
		if len(wouldNot) > 0 {
			parts = append(parts, "would not reset: "+strings.Join(wouldNot, ", "))
		}
		r.emitSettings(rep)
		return strings.Join(parts, "; "), nil
	}

	app := memory.UninstallApp{Name: sp.Name, BundleID: it.App, BundlePath: it.Path}
	rep.Stops = r.stopJobs(ctx, r.planID, it.AppKey, app, it.Path, sp.Stop)
	if r.logErr != nil {
		r.emitSettings(rep)
		res := r.skip(it, ReasonLogFailed)
		return "", &res
	}
	r.carryPerms(ctx, it, sp)
	if r.u.pending == nil {
		r.u.pending = map[string]*SettingsReport{}
	}
	r.u.pending[it.AppKey] = &rep
	return "", nil
}

// carryPerms reads, before the bundle moves, what the reset of the app's
// permissions needs later: a fresh permissions snapshot and the app as the index
// has it (its own id and its nested ids, with its path).
func (r *run) carryPerms(ctx context.Context, it scanner.Item, sp plan.SettingsPlan) {
	if len(sp.Reset) == 0 && !sp.ResetAll || r.e.d.Perms == nil || r.e.d.Ledger == nil {
		return
	}
	c := &permCarry{}
	c.snap, c.snapErr = r.e.d.Perms.Take(ctx)
	c.app, c.appErr = r.e.d.Perms.ReadApp(ctx, it.Path)
	if r.u.carried == nil {
		r.u.carried = map[string]*permCarry{}
	}
	r.u.carried[it.AppKey] = c
}

// Details of the settings step of an app whose bundle did not move, or whose run
// stopped before the permissions were reset.
const (
	DetailSettingsAppStays = "the app could not be removed, so its permissions were left alone"
	DetailSettingsStopped  = "the run stopped before the permissions of the app were reset"
)

// finishSettings is the second half of the settings step: for every app that
// reached it, in plan order, the permissions are reset when the bundle moved,
// after its parts. When the bundle did not move, the permissions and the other
// settings are left alone, and the report says so. A dry run did its step in
// settingsBefore.
func (r *run) finishSettings(ctx context.Context, p *plan.Plan) {
	if r.dryRun || len(r.u.pending) == 0 {
		return
	}
	for _, sp := range p.Settings {
		rep := r.u.pending[sp.AppKey]
		if rep == nil {
			continue
		}
		delete(r.u.pending, sp.AppKey)
		b, ok := bundleItem(p, sp.AppKey)
		switch {
		case !ok || r.bundleOf[sp.AppKey] != bundleDeleted:
			rep.Detail = DetailSettingsAppStays
		case r.logErr != nil || ctx.Err() != nil:
			rep.Detail = DetailSettingsStopped
		default:
			r.u.sets++ // counted when the step ran, not when it was only prepared
			r.resetPermissions(ctx, b, sp, rep)
		}
		r.emitSettings(*rep)
	}
}

// ReasonChangedApp is the refusal when the app that perms found at the bundle
// path is not the app of the plan.
const ReasonChangedApp = "changed-app"

// helpersText is said when everything macOS holds for the app's own id was reset
// (or would be): the ids of its helpers are not reset by that.
const helpersText = "permissions of its helpers may remain; see Privacy and Security"

// resetPermissions resets the services the plan names, through perms.ResetApp,
// on a fresh permissions snapshot, and, for an app whose permissions the plan
// could not read, everything macOS holds for its id through perms.ResetAllApp,
// which finds the app by its bundle path and refuses when both privacy
// databases can be read: then the services the app holds now (a subset of what
// the person confirmed) are reset one by one. A service the app no longer holds
// is reported as not held; a service the plan did not name is never reset,
// except in that fallback. Whatever Preen declines to reset (another installed
// copy carries the id, a rule forbids it) is listed as left for System
// Settings. A reset counts as reset only when tccutil really ran, took the
// request, and the permission is read back as gone; one that could not be read
// back is said as "macOS took the reset; Preen could not check it". In a dry run
// perms is asked with DryRun, so that what it refuses is said before the run.
func (r *run) resetPermissions(ctx context.Context, a plan.Accepted, sp plan.SettingsPlan, rep *SettingsReport) {
	it := a.Item
	if len(sp.Reset) == 0 && !sp.ResetAll {
		return
	}
	entries := append([]plan.ResetEntry(nil), sp.Reset...)
	if sp.ResetAll {
		rep.Detail = sp.ResetAllText()
		entries = append(entries, plan.ResetEntry{Key: perms.ServiceAll, Short: perms.ServiceAll, Plain: sp.ResetAllText()})
	}
	failAll := func(reason, detail string) {
		for _, e := range entries {
			rep.Resets = append(rep.Resets, ResetReport{Key: e.Key, Service: e.Short, Plain: e.Plain, State: "failed", Reason: reason, Detail: detail})
		}
		if sp.ResetAll {
			rep.Left = append(rep.Left, plan.LeftEntry{Plain: "Privacy and Security", Pane: perms.PanePrivacy})
		}
	}
	if r.e.d.Perms == nil || (!r.dryRun && r.e.d.Ledger == nil) {
		if r.dryRun {
			// Nothing to ask: say what the plan names.
			for _, e := range entries {
				rep.Resets = append(rep.Resets, ResetReport{Key: e.Key, Service: e.Short, Plain: e.Plain, State: "would-reset"})
			}
			return
		}
		failAll(perms.ReasonNotRun, "this engine cannot reset permissions")
		return
	}
	var logger perms.Logger
	if r.e.d.Ledger != nil {
		logger = r.e.d.Ledger
	}
	// A real run resets after the bundle moved: the snapshot and the app were read
	// before it moved (carryPerms), and the index of installed apps the reset asks
	// is given that app, which is not at its path any more.
	carried := r.u.carried[it.AppKey]
	if r.dryRun {
		carried = nil
	}
	var snap *perms.Snapshot
	var err error
	if carried != nil {
		snap, err = carried.snap, carried.snapErr
	} else {
		snap, err = r.e.d.Perms.Take(ctx)
	}
	if err != nil || snap == nil {
		failAll(perms.ReasonUnverified, "the permissions could not be read, so none was reset")
		return
	}
	if carried != nil && carried.appErr != nil {
		failAll(perms.ReasonNotRun, "the app could not be read before it was moved, so none of its permissions was reset")
		return
	}
	// The app is the one at its folder. One elsewhere with the same id is another
	// copy, which keeps its permissions.
	appKey, otherCopy := "", false
	for _, ap := range snap.Apps {
		if ap.Path != "" && strings.EqualFold(ap.Path, it.Path) {
			appKey = ap.Key
			break
		}
		otherCopy = otherCopy || ap.ID != "" && strings.EqualFold(ap.ID, it.App)
	}
	plain := map[string]string{}
	for _, e := range entries {
		plain[e.Key] = e.Plain
	}
	opts := perms.ResetOptions{Plan: r.planID, DryRun: r.dryRun, ExpectID: it.App}
	if carried != nil {
		app := carried.app
		opts.Index = func(ctx context.Context) (perms.AppIndex, error) { return r.e.d.Perms.IndexWith(ctx, app) }
	}
	add := func(res perms.ResetResult) {
		for _, x := range res.Items {
			rr := ResetReport{Key: x.Key, Service: x.Service, Plain: plain[x.Key], Reason: x.Reason, Detail: x.Detail, Pane: x.Pane}
			if x.BundleID != "" && it.App != "" && !strings.EqualFold(x.BundleID, it.App) && !x.Ran {
				x.State, x.Reason, x.Verified = perms.ResetRefused, ReasonChangedApp, ""
				rr.Reason, rr.Detail = ReasonChangedApp, "the app found for this folder is not the app of the plan"
			}
			switch {
			case x.State == perms.ResetDone && r.dryRun:
				rr.State = "would-reset"
			case x.State == perms.ResetDone && x.Verified == records.VerifiedGone:
				rr.State = "gone"
			case x.State == perms.ResetDone:
				rr.State = "unknown"
			case x.Reason == perms.ReasonResetLeft || x.Verified == records.VerifiedStillThere:
				rr.State = "still-there"
			case x.State == perms.ResetRefused:
				rr.State = "refused"
			default:
				rr.State = "failed"
			}
			// A permission that is still listed was not reset, whatever tccutil said. One
			// that could not be read back is never called reset.
			if x.Ran && x.Exit == 0 {
				switch rr.State {
				case "gone":
					r.u.noteReset(it.AppKey, rr.Plain)
				case "unknown":
					r.u.noteResetUnchecked(it.AppKey, rr.Plain)
					rr.Detail = ResetUncheckedText
				}
			}
			if x.State == perms.ResetRefused {
				pane := x.Pane
				if pane == "" {
					pane = perms.PanePrivacy
				}
				rep.Left = append(rep.Left, plan.LeftEntry{Plain: rr.Plain + " (not reset: " + rr.Reason + ")", Pane: pane})
			}
			rep.Resets = append(rep.Resets, rr)
		}
	}
	refusedAll := func(e plan.ResetEntry, res perms.ResetResult, err error) {
		state, reason, detail := "refused", res.Reason, res.Detail
		if err != nil {
			state, detail = "failed", "the permissions could not be reset: "+err.Error()
		}
		rep.Resets = append(rep.Resets, ResetReport{Key: e.Key, Service: e.Short, Plain: e.Plain, State: state, Reason: reason, Detail: detail})
		rep.Left = append(rep.Left, plan.LeftEntry{Plain: "Privacy and Security", Pane: perms.PanePrivacy})
	}
	// held lists the services the app holds now in the privacy databases, from
	// the fresh snapshot, in order, with the words the snapshot has for them.
	held := func() ([]string, map[string]string) {
		var keys []string
		words := map[string]string{}
		for _, row := range snap.Rows {
			if appKey == "" || row.AppKey != appKey || (row.Source != perms.SourcePersonTCC && row.Source != perms.SourceSystemTCC) {
				continue
			}
			if row.Remove != perms.RemoveTccutil || row.Role == perms.RoleControlledBy {
				continue
			}
			if _, ok := words[row.Service]; !ok {
				keys = append(keys, row.Service)
				words[row.Service] = row.Plain
			}
		}
		return keys, words
	}

	if appKey == "" && otherCopy && len(sp.Reset) > 0 {
		for _, e := range sp.Reset {
			rep.Resets = append(rep.Resets, ResetReport{Key: e.Key, Service: e.Short, Plain: e.Plain, State: "refused",
				Reason: perms.ReasonSeveralCopies, Detail: "the permissions belong to another installed copy"})
		}
		rep.Left = append(rep.Left, plan.LeftEntry{Plain: "Privacy and Security (another installed copy carries the same id)", Pane: perms.PanePrivacy})
	} else if len(sp.Reset) > 0 {
		heldNow := map[string]bool{}
		for _, row := range snap.Rows {
			if appKey != "" && row.AppKey == appKey && (row.Source == perms.SourcePersonTCC || row.Source == perms.SourceSystemTCC) {
				heldNow[row.Service] = true
			}
		}
		var services []string
		for _, e := range sp.Reset {
			if heldNow[e.Key] {
				services = append(services, e.Key)
			} else {
				rep.Resets = append(rep.Resets, ResetReport{Key: e.Key, Service: e.Short, Plain: e.Plain, State: "not-held",
					Detail: "the app holds no such permission now"})
			}
		}
		if len(services) > 0 {
			res, err := r.e.d.Perms.Reset(ctx, logger, snap.ID, appKey, services, opts)
			if errors.Is(err, perms.ErrLog) {
				r.logErr = fmt.Errorf("executor: log: %w", err)
			}
			if len(res.Items) == 0 {
				var keep []plan.ResetEntry
				for _, e := range sp.Reset {
					for _, svc := range services {
						if svc == e.Key {
							keep = append(keep, e)
						}
					}
				}
				for _, e := range keep {
					state, reason, detail := "failed", res.Reason, "the permissions could not be reset"
					if err != nil {
						detail += ": " + err.Error()
					} else if res.Detail != "" {
						detail = res.Detail
					}
					if res.State == perms.ResetRefused {
						state = "refused"
						rep.Left = append(rep.Left, plan.LeftEntry{Plain: e.Plain + " (not reset: " + reason + ")", Pane: perms.PanePrivacy})
					}
					rep.Resets = append(rep.Resets, ResetReport{Key: e.Key, Service: e.Short, Plain: e.Plain, State: state, Reason: reason, Detail: detail})
				}
			} else {
				add(res)
			}
		}
	}
	if sp.ResetAll && r.logErr != nil {
		all := entries[len(entries)-1]
		rep.Resets = append(rep.Resets, ResetReport{Key: all.Key, Service: all.Short, Plain: all.Plain, State: "failed",
			Reason: ReasonLogFailed, Detail: DetailSettingsStopped})
		rep.Left = append(rep.Left, plan.LeftEntry{Plain: "Privacy and Security", Pane: perms.PanePrivacy})
	}
	if sp.ResetAll && r.logErr == nil {
		all := entries[len(entries)-1]
		res, err := r.e.d.Perms.ResetAll(ctx, logger, it.Path, opts)
		if errors.Is(err, perms.ErrLog) {
			r.logErr = fmt.Errorf("executor: log: %w", err)
		}
		if len(res.Items) == 0 {
			if err == nil && res.State == perms.ResetRefused && res.Reason == perms.ReasonDatabasesReadable {
				// The databases can be read now (Full Disk Access was granted after
				// the plan): reset the services the app holds, one by one and checked.
				// That is a subset of what the person confirmed.
				done := map[string]bool{}
				for _, e := range sp.Reset {
					done[e.Key] = true // handled above
				}
				var keys []string
				allKeys, words := held()
				for _, k := range allKeys {
					if !done[k] {
						keys = append(keys, k)
					}
				}
				if len(keys) == 0 {
					rep.Resets = append(rep.Resets, ResetReport{Key: all.Key, Service: all.Short, Plain: all.Plain, State: "not-held",
						Detail: "the permissions can be read now and the app holds none"})
					return
				}
				for _, k := range keys {
					plain[k] = words[k]
				}
				rep.Detail = "the permissions can be read now, so each one the app holds was reset and checked on its own"
				fres, ferr := r.e.d.Perms.Reset(ctx, logger, snap.ID, appKey, keys, opts)
				if errors.Is(ferr, perms.ErrLog) {
					r.logErr = fmt.Errorf("executor: log: %w", ferr)
				}
				if len(fres.Items) == 0 {
					refusedAll(all, fres, ferr)
					return
				}
				add(fres)
				return
			}
			refusedAll(all, res, err)
			return
		}
		add(res)
		for _, x := range res.Items {
			if x.State == perms.ResetDone && (x.Ran || r.dryRun) {
				rep.Detail += "; " + helpersText
				rep.Left = append(rep.Left, plan.LeftEntry{Plain: "Privacy and Security (" + helpersText + ")", Pane: perms.PanePrivacy})
				break
			}
		}
	}
}

// quitRecheck looks again, right before the first item of an app that was quit,
// at what runs of it. An app that runs again is blocked as a whole: nothing of
// it is touched. It returns the skip of the item when the app is blocked. A
// shared part is checked for each of its apps that was quit.
func (r *run) quitRecheck(ctx context.Context, it scanner.Item) (Result, bool) {
	if r.dryRun || len(r.u.quitApps) == 0 || !plan.IsAppItem(it) || plan.IsLeftover(it) {
		return Result{}, false
	}
	keys := []string{it.AppKey}
	if plan.IsShared(it) {
		keys = it.AppKeys
	}
	for _, k := range keys {
		if r.u.rechecked[k] {
			continue
		}
		if r.u.rechecked == nil {
			r.u.rechecked = map[string]bool{}
		}
		r.u.rechecked[k] = true
		if reason, detail := r.recheckQuit(ctx, k); reason != "" {
			r.u.block(k, reason, detail)
		}
	}
	return r.blockedResult(it)
}

// recheckQuit asks whether anything of an app that was quit runs again. It
// returns the reason and detail of a block, or "".
func (r *run) recheckQuit(ctx context.Context, key string) (string, string) {
	app, ok := r.u.quitApps[key]
	if !ok {
		return "", ""
	}
	left, err := r.e.d.Apps.StillRunning(ctx, app)
	switch {
	case err != nil:
		return ReasonOwnerUnknown, "could not tell whether " + app.Name + " runs again: " + err.Error()
	case len(left) > 0:
		return ReasonOwnerRunning, app.Name + " is running again (" + strings.Join(names(left), ", ") + ") after it was quit"
	}
	return "", ""
}
