// Package engine is the one front door to the core: the command line,
// `preen serve` and the root helper call it and nothing else. It wires the real dependencies and
// keeps the rules about what may run at the same time. There is no method
// here that takes a path to remove: a plan is made from scanned items and
// run by its id.
package engine

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/iRavenIO/preen/core/apps"
	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/disk"
	"github.com/iRavenIO/preen/core/executor"
	"github.com/iRavenIO/preen/core/fsx"
	"github.com/iRavenIO/preen/core/memory"
	"github.com/iRavenIO/preen/core/owed"
	"github.com/iRavenIO/preen/core/owner"
	"github.com/iRavenIO/preen/core/paths"
	"github.com/iRavenIO/preen/core/pkgdir"
	"github.com/iRavenIO/preen/core/plan"
	"github.com/iRavenIO/preen/core/procs"
	"github.com/iRavenIO/preen/core/records"
	"github.com/iRavenIO/preen/core/scanner"
	"github.com/iRavenIO/preen/core/sharedlist"
	"github.com/iRavenIO/preen/core/sizes"
	"github.com/iRavenIO/preen/core/startup"
	"github.com/iRavenIO/preen/core/trash"
)

// ErrBusy means another run or scan on the same module is going on.
var ErrBusy = errors.New("engine: busy")

// Errors of a run that was asked for with the wrong removal or without the
// person's count. Both come after the plan was taken, so the plan is spent.
var (
	// ErrRemovalMismatch means the removal of the execute request is not the
	// removal the plan was made for. A missing removal means the Trash.
	ErrRemovalMismatch = errors.New("engine: the removal of the request is not the removal of the plan")
	// ErrConfirmMismatch means a real run of a plan that deletes permanently
	// came without the engine's own count of items to delete, or with another.
	ErrConfirmMismatch = errors.New("engine: the confirmed count is not the number of items the plan deletes permanently")
	// ErrQuitMismatch means the apps to quit that the request restates are not
	// the apps to quit of the plan. ErrSettingsMismatch is the same for the apps
	// whose permissions and settings are handled. Both come after the plan was
	// taken, so the plan is spent and nothing was quit.
	ErrQuitMismatch     = executor.ErrQuitMismatch
	ErrSettingsMismatch = executor.ErrSettingsMismatch
	// ErrCountMismatch means a real run of a plan of Files items that needs the
	// person's count came without it, or with another number than the plan's.
	// The plan is spent.
	ErrCountMismatch = plan.ErrCountMismatch
)

// ExecuteOptions say what the caller believes about the plan it runs.
type ExecuteOptions struct {
	// Removal is the removal the caller showed the person: "trash",
	// "delete-permanently" or empty, which means the Trash.
	Removal plan.Removal
	// ConfirmedPermanent is the number of items the person was shown as deleted
	// permanently. It is needed for a real run of a plan that has any, and must
	// equal the plan's own count. A dry run needs none.
	ConfirmedPermanent *int

	// QuitApps and SettingsApps restate the plan's own lists of app keys (the
	// apps the person agreed to quit, and the apps whose permissions and
	// settings are handled with their removal). An absent list is an empty one.
	// A list that is not the plan's own spends the plan and runs nothing.
	QuitApps     []string
	SettingsApps []string
	// QuitOwners restates the plan's list of running owner apps that the person
	// agreed to have quit, cleaned and opened again. OnOwner is called for each
	// step of an owner quit, from the run's goroutine. Both are optional.
	QuitOwners []string
	OnOwner    func(executor.OwnerReport)

	// OnQuit and OnSettings are called once per app with what became of its quit
	// and of its permissions and settings, during the run and from the run's
	// goroutine. OnPending is called when an app stayed running after the
	// request to quit: the caller then answers with AnswerQuit, within the
	// window of the PendingQuit. Decide is the synchronous way to answer, for a
	// caller that asks the person itself (the command line); when it is set,
	// OnPending is not used. With neither, an app that stays is skipped. All are
	// optional.
	OnQuit     func(executor.QuitReport)
	OnSettings func(executor.SettingsReport)
	OnPending  func(PendingQuit)
	Decide     func(ctx context.Context, p executor.Pending) executor.Decision
	// RootStep runs the root part of a plan that has root apps, in the middle of
	// the run: after the quit phase and the items of the apps that do not go to
	// root, before the parts and the settings step of the apps that do (see
	// executor.RootStep). Nil means the root part does not run.
	RootStep executor.RootStep
}

// Options configure an Engine.
type Options struct {
	// RecordsDir holds the ignore lists and the operations log. The default
	// is ~/Library/Application Support/preen.
	RecordsDir string
	// Recycler moves an app bundle that the person cannot move alone to the
	// Trash through the system (the Finder's way). The person's program passes
	// it in, so that the engine itself links no AppKit. Nil means none: a bundle
	// that needs it fails, as it does when the system cannot be asked.
	Recycler trash.Recycler
}

// seams are the parts a test replaces. Zero values mean the real ones.
type seams struct {
	trash      trash.Mover
	recycler   trash.Recycler
	now        func() time.Time
	scanOwners func() (scanner.OwnerCheck, error)
	planOwners func() (scanner.OwnerCheck, error)
	execOwners func([]string) (bool, string, error)
	// free returns the raw free space, in bytes, of the volume that holds the
	// home folder.
	free func() (int64, error)
	// list runs a tool's list for the scanner. Nil means the real one, which
	// is owner.List: a test build finds binaries only below the fake home.
	list scanner.ListFunc
	// The owner functions the plan and the executor use for command items.
	// Nil means the real ones of package owner: a test build finds binaries
	// only below the fake home.
	resolve func(catalogue.Tool) (owner.Binary, error)
	locate  func(context.Context, catalogue.Tool) ([]string, error)
	env     func(catalogue.Tool) ([]string, error)
	start   func(ctx context.Context, b owner.Binary, args, env []string, timeout time.Duration, limit int) (owner.Output, error)
	// installedNow answers the executor's question about a leftover's ids. Nil
	// means a fresh index of the apps of this run.
	installedNow func(id string) (bool, error)
	// openBy answers which of the person's processes have a Files item open.
	// Nil means the real lookup; a test build fills it (see hooks_test_tag.go),
	// so that no test reads the real process list.
	openBy scanner.OpenLookup
	// memTake and startTake read the memory and the startup list for the
	// Overview's two last steps. Nil means the real ones.
	memTake   func(ctx context.Context) (*memory.Snapshot, error)
	startTake func(ctx context.Context) (*startup.Snapshot, error)
	// apps, jobs and perms are what the quit, the job stops and the permission
	// resets ask of the system. Nil means the real ones of package executor. A
	// test build can replace them (see hooks_test_tag.go); a release build
	// never does.
	apps  executor.AppControl
	jobs  executor.JobControl
	perms executor.PermControl
	// decisionWait is how long a run waits for the person's decision about an app
	// that stayed running. Zero means executor.DecisionWindow.
	decisionWait time.Duration
}

// Engine is safe for concurrent use.
type Engine struct {
	cat      *catalogue.Catalogue
	store    *records.Store
	scanner  *scanner.Scanner
	sessions *scanner.Registry
	planner  *plan.Planner
	trash    trash.Mover
	recycler trash.Recycler
	now      func() time.Time
	free     func() (int64, error)

	execOwners func([]string) (bool, string, error)
	// lockDir holds the lock between updates and everything else.
	lockDir string
	// owed is the record of apps quit and not yet opened again.
	owed       owed.Record
	planOwners func() (scanner.OwnerCheck, error)
	seams      seams

	// planMu serialises Plan calls, because each one has its own process
	// snapshot, kept in snapOwners and snapName while Make runs.
	planMu     sync.Mutex
	snapOwners func([]string) (bool, string, error)
	snapName   func(string) string
	snapApp    func(string) (string, string, bool)

	mu       sync.Mutex
	scanning map[string]int  // module -> scans in progress
	running  map[string]bool // modules of the plan being executed, nil when idle
	busy     bool            // an Execute is running

	ov overviewState // the Overviews this engine ran and their plans

	// The system actions of an uninstall, always present, and the decisions that
	// runs wait for (see uninstall.go).
	apps         executor.AppControl
	jobs         executor.JobControl
	perms        executor.PermControl
	decisionWait time.Duration
	pend         pendingSet
	// policyErr is set when the process I/O policies could not be set at start.
	policyErr error
	// openBy is the lookup of open files that the Files scan, plan and run ask.
	openBy scanner.OpenLookup
	// planRead holds what the plan being made read once for all its apps. It is
	// used under planMu only.
	planRead planRead
}

// New loads the built-in catalogue and the records, and wires the real
// dependencies. A catalogue that fails its checks is an error. It also sets the
// process I/O policies that keep a scan from downloading cloud-only files or
// changing access times (once per process, see fsx.ApplyProcessPolicies). A
// policy that cannot be set does not stop the engine: every other module runs,
// and PolicyError reports the failure.
func New(o Options) (*Engine, error) { return newWith(o, seams{}) }

func newWith(o Options, s seams) (*Engine, error) {
	perr := fsx.ApplyProcessPolicies()
	e, err := build(o, s)
	if err != nil {
		return nil, err
	}
	e.policyErr = perr
	return e, nil
}

// PolicyError is the error of setting the process I/O policies when the engine
// started, or nil. The Files module reads file contents and walks cloud
// folders, so its scan and the folder-sizes walk must refuse to start with a
// clear note when this is set (the refusal is step 4's job in the scanner).
// Other modules do not depend on the policies.
func (e *Engine) PolicyError() error { return e.policyErr }

// realOwners takes one snapshot of the user's processes and answers owner
// questions from it.
func realOwners() (scanner.OwnerCheck, error) {
	snap, err := procs.Snapshot()
	if err != nil {
		return scanner.OwnerCheck{}, err
	}
	set := procs.NewSet(snap)
	return scanner.OwnerCheck{Running: set.Running, Name: set.Name, Background: set.IsBackground, App: set.AppOf}, nil
}

// realFree measures the volume that holds the home folder.
func realFree() (int64, error) {
	home, err := paths.Expand("~")
	if err != nil {
		return 0, err
	}
	raw, _, err := disk.Free(home)
	return raw, err
}

func build(o Options, s seams) (*Engine, error) {
	if s.recycler == nil {
		s.recycler = o.Recycler
	}
	hookSeams(&s)
	cat, err := catalogue.Default()
	if err != nil {
		return nil, fmt.Errorf("engine: catalogue: %w", err)
	}
	dir := o.RecordsDir
	if dir == "" {
		if dir, err = paths.Expand("~/Library/Application Support/preen"); err != nil {
			return nil, fmt.Errorf("engine: records folder: %w", err)
		}
	}
	store, err := records.Open(dir)
	if err != nil {
		return nil, fmt.Errorf("engine: %w", err)
	}
	e := &Engine{
		cat: cat, store: store, sessions: &scanner.Registry{},
		trash: s.trash, recycler: s.recycler, now: s.now, planOwners: s.planOwners, execOwners: s.execOwners, free: s.free,
		scanning: map[string]int{}, seams: s,
		lockDir: dir,
		owed:    owed.Record{Dir: filepath.Join(dir, "reopen")},
	}
	scanOwners := s.scanOwners
	if e.trash == nil {
		e.trash = trash.Default()
	}
	if e.now == nil {
		e.now = time.Now
	}
	if e.free == nil {
		e.free = realFree
	}
	if scanOwners == nil {
		scanOwners = realOwners
	}
	if e.planOwners == nil {
		e.planOwners = realOwners
	}
	if e.execOwners == nil {
		// A fresh process snapshot on every call.
		e.execOwners = procs.Running
	}
	e.apps, e.jobs, e.perms, e.decisionWait = s.apps, s.jobs, s.perms, s.decisionWait
	if e.apps == nil {
		e.apps = executor.SystemApps()
	}
	if e.jobs == nil {
		e.jobs = executor.SystemJobs()
	}
	if e.perms == nil {
		e.perms = executor.SystemPerms()
	}
	e.openBy = s.openBy
	if e.openBy == nil {
		e.openBy = procsOpen
	}
	e.scanner = &scanner.Scanner{Catalogue: cat, Now: e.now, Owners: scanOwners, List: s.list, Roots: store.Roots, Apps: apps.Build, EngineExe: engineExe,
		// The Files scan does not run when the process policies are not in force,
		// and asks the lookup of open files once for all its items.
		Policy: func() error { return e.policyErr },
		Open:   e.openBy}
	e.planner, err = plan.New(plan.Deps{
		Sessions:   e.sessions,
		Ignored:    store.AllIgnored,
		Owners:     e.owners,
		OwnerName:  e.ownerName,
		OwnerApp:   e.ownerApp,
		NewChecker: paths.NewChecker,
		Now:        e.now,
		Entry:      cat.Entry,
		Tool:       cat.Tool,
		Resolve:    s.resolve,
		Locate:     s.locate,
		// Both ask the real system in a release build, and the test hooks in a
		// test build. They are asked fresh on every call.
		RunningInside: runningInside,
		AppKnown:      appKnown,
		InspectBundle: apps.InspectBundle,
		EngineExe:     engineExe,
		IsRoot:        isRoot,
		// What runs of an app, its jobs, and its permissions are read through the
		// same controls the run uses (see uninstall.go).
		QuitSet:      e.planQuitSet,
		Programs:     e.planPrograms,
		ProtectedApp: e.protectedApp,
		Jobs:         e.planJobs,
		Settings:     e.planSettings,
		// The running program of each system job of an app that goes to root.
		RootJobs: func(labels []string) ([]memory.RootJob, error) {
			ctx, cancel := context.WithTimeout(context.Background(), rootJobsWait)
			defer cancel()
			return systemRootJobs(ctx, labels)
		},
		// Files: the open files are looked up once for a plan, and a Files item
		// inside a package, an app library or a virtual machine is refused.
		OpenBy:      e.openBy,
		PackageName: func(name, full string) bool { return pkgdir.Is(cat, name, full) },
		Names:       cat,
	})
	if err != nil {
		return nil, fmt.Errorf("engine: %w", err)
	}
	return e, nil
}

// owners is the owner check the planner uses. It answers from the snapshot
// that Plan took for the plan being made, so all its items see one process
// list. Outside a Plan call there is none, and the answer is an error.
func (e *Engine) owners(o []string) (bool, string, error) {
	if e.snapOwners == nil {
		return false, "", errors.New("engine: no process snapshot")
	}
	return e.snapOwners(o)
}

// ownerApp is the app of a running owner, from the same snapshot. No app
// function in the snapshot means the owner is not an app that can be quit.
func (e *Engine) ownerApp(o string) (plan.OwnerApp, bool, error) {
	if e.snapApp == nil {
		return plan.OwnerApp{}, false, nil
	}
	name, path, ok := e.snapApp(o)
	if !ok {
		return plan.OwnerApp{}, false, nil
	}
	return plan.OwnerApp{Name: name, BundlePath: path}, true, nil
}

// ownerName is the display name the planner uses, from the same snapshot.
func (e *Engine) ownerName(o string) string {
	if e.snapName == nil {
		return ""
	}
	return e.snapName(o)
}

// Catalogue returns the loaded catalogue.
func (e *Engine) Catalogue() *catalogue.Catalogue { return e.cat }

// Records returns the ignore lists and the operations log.
func (e *Engine) Records() *records.Store { return e.store }

// Session returns a scan session by id.
func (e *Engine) Session(id string) (*scanner.Session, bool) { return e.sessions.Get(id) }

// Scan scans the named modules and streams the items to emit. It returns
// ErrBusy if a plan that touches one of the modules is being executed.
func (e *Engine) Scan(ctx context.Context, modules []string, emit func(scanner.Item)) (*scanner.Session, error) {
	return e.ScanStaged(ctx, modules, emit, nil)
}

// ScanStaged is Scan with a hook that is told when a module reaches a stage of
// its scan (see scanner.Scanner.Stage). A nil hook is the same as Scan.
func (e *Engine) ScanStaged(ctx context.Context, modules []string, emit func(scanner.Item), stage func(module, stage string)) (*scanner.Session, error) {
	return e.ScanWith(ctx, modules, scanner.ScanOptions{}, emit, stage)
}

// ScanWith is ScanStaged with the options of the scan: the folder, the least
// size and the recent window of the Files module. A folder is vetted first, as a
// search folder is, with the stricter check of the Files module; one that is
// refused is an error that wraps scanner.ErrFilesOption, and nothing is scanned.
func (e *Engine) ScanWith(ctx context.Context, modules []string, opts scanner.ScanOptions, emit func(scanner.Item), stage func(module, stage string)) (*scanner.Session, error) {
	set := map[string]bool{}
	for _, m := range modules {
		if err := refuseNotReady(e.cat, m); err != nil {
			return nil, err
		}
		set[m] = true
	}
	if set[scanner.FilesModule] && opts.Files.Folder != "" {
		if err := records.CheckFilesFolder(opts.Files.Folder); err != nil {
			return nil, fmt.Errorf("%w: %v", scanner.ErrFilesOption, strings.TrimPrefix(err.Error(), "records: "))
		}
	}
	e.mu.Lock()
	if e.busy {
		for m := range set {
			if e.running[m] {
				e.mu.Unlock()
				return nil, ErrBusy
			}
		}
	}
	for m := range set {
		e.scanning[m]++
	}
	e.mu.Unlock()
	defer func() {
		e.mu.Lock()
		for m := range set {
			if e.scanning[m]--; e.scanning[m] <= 0 {
				delete(e.scanning, m)
			}
		}
		e.mu.Unlock()
	}()

	sess, err := e.scanner.ScanWith(ctx, modules, opts, emit, stage)
	if sess != nil {
		e.sessions.Add(sess)
	}
	return sess, err
}

// SizeItems decides for each node of the tree of folder whether it may go and
// adds the items of those that may to the session.
func (e *Engine) SizeItems(ctx context.Context, sess *scanner.Session, folder string, nodes []sizes.Node) ([]scanner.SizeRow, error) {
	return e.scanner.SizeItems(ctx, sess, folder, nodes)
}

// refuseNotReady refuses a module that is described but not ready, like an
// unknown one: its rules load and are checked, but nothing is offered yet. A
// module with no entries counts as described when the catalogue describes it,
// which is how the applications module is built. A test build may allow a
// module that is not ready (see allowNotReady); a release build never does.
// A module of the command line is scanned though it is not ready.
func refuseNotReady(cat *catalogue.Catalogue, module string) error {
	if cat.ModuleReady(module) || cat.CommandLineModule(module) || allowNotReady() {
		return nil
	}
	described := len(cat.Module(module)) > 0
	for _, m := range cat.AllModules() {
		described = described || m.ID == module
	}
	if described {
		return fmt.Errorf("%w: %q is not ready yet", scanner.ErrUnknownModule, module)
	}
	return nil
}

// Plan checks the requested items and makes a plan. The owners of all its
// items are looked up in one process snapshot.
func (e *Engine) Plan(req plan.Request) (*plan.Plan, error) {
	e.planMu.Lock()
	defer e.planMu.Unlock()
	oc, err := e.planOwners()
	check := oc.Running
	if err != nil || check == nil {
		if err == nil {
			err = errors.New("engine: no owner check")
		}
		// Without a snapshot no owner can be ruled out: every item that has
		// owners is rejected as owner-unknown.
		check = func([]string) (bool, string, error) { return false, "", err }
	}
	e.snapOwners, e.snapName, e.snapApp = check, oc.Name, oc.App
	e.planRead = planRead{}
	defer func() { e.snapOwners, e.snapName, e.snapApp = nil, nil, nil; e.planRead = planRead{} }()

	p, err := e.planner.Make(req)
	if err != nil {
		return nil, err
	}
	return p, nil
}

func modulesOf(p *plan.Plan) []string {
	seen := map[string]bool{}
	var out []string
	for _, a := range p.Accepted {
		if !seen[a.Item.Module] {
			seen[a.Item.Module] = true
			out = append(out, a.Item.Module)
		}
	}
	return out
}

// Execute runs a plan, once: the plan is taken from the planner, so a second
// Execute of the same id fails, a dry run included. Only one plan runs at a
// time, and none while a scan of a module it touches is going on. In both
// cases the answer is ErrBusy and the plan is not used up.
func (e *Engine) Execute(ctx context.Context, planID string, dryRun bool, emit func(executor.Result)) (executor.Summary, error) {
	o, err := e.ExecuteMeasured(ctx, planID, dryRun, emit)
	return o.Summary, err
}

// Outcome is what a run reports: the summary and, for a real run, the two free
// space measurements that the operations log line also holds. A value that
// could not be measured is nil, and a dry run measures nothing.
type Outcome struct {
	Summary    executor.Summary
	FreeBefore *int64
	FreeAfter  *int64
}

// ExecuteMeasured is Execute that also returns the free space measurements. The
// two it returns are the very values written to the log, so a front end that
// shows them agrees with the log.
func (e *Engine) ExecuteMeasured(ctx context.Context, planID string, dryRun bool, emit func(executor.Result)) (Outcome, error) {
	return e.ExecuteWith(ctx, planID, dryRun, ExecuteOptions{}, emit)
}

// ExecuteWith is ExecuteMeasured for a caller that states the removal it showed
// the person and, for a real permanent run, the count it showed. Both are
// checked after the plan is taken, so a refused plan is spent and cannot be
// run by a stale screen later. With no options the request means the Trash, so
// a plan that deletes permanently is refused.
func (e *Engine) ExecuteWith(ctx context.Context, planID string, dryRun bool, opts ExecuteOptions, emit func(executor.Result)) (Outcome, error) {
	// Before the plan is taken, so that a held lock does not spend it.
	if !dryRun {
		unlock, err := e.Hold(false)
		if err != nil {
			return Outcome{}, err
		}
		defer unlock()
	}
	p, release, err := e.reserve(planID, dryRun, opts)
	if err != nil {
		return Outcome{}, err
	}
	defer release()
	return e.runPlan(ctx, p, dryRun, "", opts, emit)
}

// reserve takes a plan and marks the engine busy for its modules. It is the
// first half of ExecuteWith: the plan is taken once, and a busy engine or a
// scan of a module the plan touches gives ErrBusy without using the plan up.
// The caller must call release when the run is over, and must call runPlan with
// the plan it got.
func (e *Engine) reserve(planID string, dryRun bool, opts ExecuteOptions) (*plan.Plan, func(), error) {
	e.mu.Lock()
	if e.busy {
		e.mu.Unlock()
		return nil, nil, ErrBusy
	}
	mods, _ := e.planner.Modules(planID)
	for _, m := range mods {
		if e.scanning[m] > 0 {
			e.mu.Unlock()
			return nil, nil, ErrBusy
		}
	}
	p, err := e.planner.Take(planID)
	if err != nil {
		e.mu.Unlock()
		return nil, nil, err
	}
	// The plan is spent from here on, whatever the checks say.
	if err := checkRemoval(p, dryRun, opts); err != nil {
		e.mu.Unlock()
		return nil, nil, err
	}
	// A plan of Files items that needs the person's count does not run for real
	// without it. A dry run needs none.
	if !dryRun {
		if err := plan.CheckCount(p); err != nil {
			e.mu.Unlock()
			return nil, nil, err
		}
	}
	if err := executor.CheckRestated(p, executor.Restated{QuitApps: opts.QuitApps, SettingsApps: opts.SettingsApps, QuitOwners: opts.QuitOwners}); err != nil {
		e.mu.Unlock()
		return nil, nil, err
	}
	e.busy = true
	e.running = map[string]bool{}
	for _, m := range modulesOf(p) {
		e.running[m] = true
	}
	e.mu.Unlock()
	return p, func() {
		e.mu.Lock()
		e.busy, e.running = false, nil
		e.mu.Unlock()
	}, nil
}

// runPlan is the second half of ExecuteWith. logPlan, when not empty, is the
// plan id the operations log line names instead of the plan's own.
func (e *Engine) runPlan(ctx context.Context, p *plan.Plan, dryRun bool, logPlan string, opts ExecuteOptions, emit func(executor.Result)) (Outcome, error) {
	// The controls and the log are required, without any condition: a launch
	// agent is never moved without a look at its job, and every quit, stop and
	// reset is written down. build always fills them.
	if e.apps == nil || e.jobs == nil || e.perms == nil || e.store == nil {
		return Outcome{}, errors.New("engine: the controls of a run are not wired")
	}
	x, err := executor.New(executor.Deps{
		Trash:      e.trash,
		Recycler:   e.recycler,
		Log:        e.store.Append,
		Owners:     e.execOwners,
		Ignored:    e.store.AllIgnored,
		NewChecker: paths.NewChecker,
		Now:        e.now,
		Entry:      e.cat.Entry,
		Tool:       e.cat.Tool,
		Resolve:    e.seams.resolve,
		Locate:     e.seams.locate,
		Env:        e.seams.env,
		Start:      e.seams.start,
		// A fresh process snapshot on every call, and Launch Services asked again.
		RunningInside: runningInside,
		AppKnown:      appKnown,
		InspectBundle: apps.InspectBundle,
		EngineExe:     engineExe,
		IsRoot:        isRoot,
		InstalledNow:  e.installedFunc(ctx),
		RootJobs:      systemRootJobs,
		// The quit, the stop of jobs and the reset of permissions are always
		// wired: a launch agent never moves without its job being looked at, and
		// every quit, stop and reset is written to the operations log.
		Apps:   e.apps,
		Jobs:   e.jobs,
		Perms:  e.perms,
		Ledger: e.store,
		OpenBy: e.openBy,
		Names:  e.cat,
		EndListService: func(ctx context.Context) bool {
			return sharedlist.End(ctx, sharedlist.Real())
		},
		ProtectedApp: e.protectedApp,
		Decide:       decider{e: e, opts: opts},
		DecisionWait: e.decisionWait,
		OnQuit:       opts.OnQuit,
		OnSettings:   opts.OnSettings,
		OnOwner:      opts.OnOwner,
		Reopen:       memory.ReopenApp,
		Owe:          e.Owe,
		Settle:       e.Settle,
		RootStep:     opts.RootStep,
	})
	if err != nil {
		return Outcome{}, err
	}
	restated := executor.Restated{QuitApps: opts.QuitApps, SettingsApps: opts.SettingsApps, QuitOwners: opts.QuitOwners}
	if dryRun {
		sum, err := x.RunWith(ctx, p, restated, dryRun, emit)
		return Outcome{Summary: sum}, err
	}
	// A real run ends with one line of its own, also when it stopped early
	// or was cancelled. A value that cannot be measured is left out.
	before := e.measure()
	sum, err := x.RunWith(ctx, p, restated, dryRun, emit)
	runLogPlan := p.ID
	if logPlan != "" {
		runLogPlan = logPlan
	}
	run := records.Run{
		Time: e.now(), Session: p.Session, Plan: runLogPlan,
		Deleted: sum.Deleted, Trashed: sum.Trashed, Skipped: sum.Skipped, Failed: sum.Failed,
		FreedBytes: sum.FreedBytes, TrashedBytes: sum.TrashedBytes,
		Quits: sum.Quits, Settings: sum.Settings,
		FreeBefore: before, FreeAfter: e.measure(),
	}
	if p.Removal.Permanent() {
		run.Removal = string(p.Removal)
	}
	if lerr := e.store.AppendRun(run); lerr != nil && err == nil {
		err = fmt.Errorf("engine: log: %w", lerr)
	}
	return Outcome{Summary: sum, FreeBefore: run.FreeBefore, FreeAfter: run.FreeAfter}, err
}

// measure returns the free space now, or nil when it cannot be read.
func (e *Engine) measure() *int64 {
	n, err := e.free()
	if err != nil {
		return nil
	}
	return &n
}

// checkRemoval compares what the caller says with the plan: the removal must be
// the plan's (a missing one is the Trash), and a real run that deletes
// permanently needs the plan's own count.
func checkRemoval(p *plan.Plan, dryRun bool, o ExecuteOptions) error {
	asked := o.Removal
	if asked == "" {
		asked = plan.RemovalTrash
	}
	made := p.Removal
	if made == "" {
		made = plan.RemovalTrash
	}
	if asked != made {
		return fmt.Errorf("%w (request %q, plan %q)", ErrRemovalMismatch, asked, made)
	}
	if dryRun {
		return nil
	}
	n := p.Totals()[plan.ActionDeletePermanently].Items
	switch {
	case n > 0 && (o.ConfirmedPermanent == nil || *o.ConfirmedPermanent != n):
		return fmt.Errorf("%w (the plan deletes %d)", ErrConfirmMismatch, n)
	case n == 0 && o.ConfirmedPermanent != nil && *o.ConfirmedPermanent != 0:
		return fmt.Errorf("%w (the plan deletes none)", ErrConfirmMismatch)
	}
	return nil
}

// installedFunc is the executor's answer to "is this leftover id installed now":
// the id, a leading part of it, or the id as a leading part of an installed id,
// by one app index built the first time it is needed in this run. An index that
// cannot be trusted is an error, which the executor treats as "may be installed".
func (e *Engine) installedFunc(ctx context.Context) func(id string) (bool, error) {
	if e.seams.installedNow != nil {
		return e.seams.installedNow
	}
	var once sync.Once
	var ix *apps.Index
	var ixErr error
	return func(id string) (bool, error) {
		once.Do(func() { ix, ixErr = apps.Build(ctx) })
		if ixErr != nil {
			return false, ixErr
		}
		if !ix.Complete() {
			return false, errors.New("the app index is incomplete")
		}
		if ix.Installed(id) {
			return true, nil
		}
		if _, ok := ix.HasPrefixOwner(id); ok {
			return true, nil
		}
		if ix.IsPrefixOfInstalled(id) {
			return true, nil
		}
		// Launch Services may have failed during these lookups.
		if !ix.Complete() {
			return false, errors.New("the app index is incomplete")
		}
		return false, nil
	}
}

// rootJobsWait bounds the planner's read of the system jobs.
const rootJobsWait = 20 * time.Second

// systemRootJobs reads from launchd, for each label, the job's pid and running
// program. A job that is not loaded or does not run has no pid, and a program
// launchd does not print stays empty: the memory package treats it as unknown.
func systemRootJobs(ctx context.Context, labels []string) ([]memory.RootJob, error) {
	if len(labels) > startup.MaxSystemJobLabels {
		return nil, fmt.Errorf("engine: more than %d system jobs", startup.MaxSystemJobLabels)
	}
	jobs, err := startup.SystemJobs(ctx, labels)
	if err != nil {
		return nil, err
	}
	out := make([]memory.RootJob, 0, len(jobs))
	for _, j := range jobs {
		out = append(out, memory.RootJob{Label: j.Label, PID: j.PID, Exe: j.Program})
	}
	return out, nil
}
