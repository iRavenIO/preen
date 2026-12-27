// Package executor runs a plan. It is the code that removes things, so
// every doubt ends an item as skipped or failed. A delete goes only
// through the handle of the parent folder, with no link followed. A move to the
// Trash is made by path, because the system offers no other way: the parent
// folder and the item are checked again right before it, and the moved object
// right after it. A command item is removed by its own tool.
package executor

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/apps"
	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/fsx"
	"github.com/iRavenIO/preen/core/memory"
	"github.com/iRavenIO/preen/core/owner"
	"github.com/iRavenIO/preen/core/paths"
	"github.com/iRavenIO/preen/core/pkgdir"
	"github.com/iRavenIO/preen/core/plan"
	"github.com/iRavenIO/preen/core/records"
	"github.com/iRavenIO/preen/core/root"
	"github.com/iRavenIO/preen/core/scanner"
	"github.com/iRavenIO/preen/core/trash"
)

// State is how an item ended.
type State string

const (
	Deleted State = "deleted"
	Trashed State = "trashed"
	Skipped State = "skipped"
	Failed  State = "failed"
)

// Reason codes.
const (
	ReasonCancelled    = "cancelled"
	ReasonLink         = "link"
	ReasonGone         = "gone"
	ReasonProtected    = "protected"
	ReasonChanged      = "changed"
	ReasonOtherDevice  = "other-device"
	ReasonOwnerRunning = "owner-running"
	ReasonOwnerUnknown = "owner-unknown"
	ReasonPolicy       = "policy"
	ReasonTrashFailed  = "trash-failed"
	// ReasonRecycleFailed ends a bundle that the system was asked to move and
	// did not: it refused, the dialog was cancelled, no answer came, or the
	// bundle is still in its place. Detail holds the system's message.
	ReasonRecycleFailed      = "recycle-failed"
	ReasonChangedDuringTrash = "changed-during-trash"
	ReasonLogFailed          = "log-failed"
	ReasonOpenFailed         = "open-failed"
	ReasonPanic              = "panic"
	ReasonIgnored            = "ignored"
	ReasonUnverified         = "unverified"
	ReasonIncomplete         = "incomplete"
	// ReasonNotRemovable ends a bundle that the removability walk would not
	// let be deleted whole. Nothing of it was touched.
	ReasonNotRemovable = "not-removable"
	ReasonRemoveFailed = "remove-failed"
	// ReasonChangedToTrash is on an item that was to be deleted permanently
	// and went to the Trash instead, because it was no longer what the scan
	// measured, or because the bundle of its app was not.
	ReasonChangedToTrash = "changed-to-trash"
	// ReasonAppInstalled and ReasonAppUnknown end a leftover whose app is
	// installed now, or whose app Launch Services could not be asked about.
	// ReasonAppIncomplete ends a part that several apps share, when a part
	// of one of them did not go or one of them was not quit.
	ReasonAppInstalled  = "app-installed"
	ReasonAppUnknown    = "app-unknown"
	ReasonAppIncomplete = "app-incomplete"
	// ReasonAppStays ends a part of an app whose bundle did not move: nothing of
	// the app's data is touched before its bundle is in the Trash.
	ReasonAppStays = "app-stays"
	// ReasonStopFailed is the root engine's: a job of an app that is uninstalled
	// could not be stopped, so nothing of the app moves. ReasonAppManagement is
	// the root engine's too: macOS refused the move of a bundle (App Management).
	ReasonStopFailed    = "stop-failed"
	ReasonAppManagement = "app-management"
	// Reasons of bundles. They are the plan's, word for word, so that a
	// person sees one name for one cause: ReasonProtected, ReasonChanged and
	// ReasonOtherDevice above are used too.
	ReasonNeedsAdmin      = "needs-admin"
	ReasonNeedsHelper     = "needs-helper"
	ReasonSystemExtension = "system-extension"
	ReasonNoID            = "no-id"
	ReasonBundleUnknown   = "bundle-unknown"
)

// Details of permanent deletes.
const (
	DetailPermanentDryRun = "would delete permanently"
	// DetailAppStays is the Detail of a part skipped because the bundle of its
	// app, which goes first, did not move.
	DetailAppStays = "the app could not be removed, so its files were left alone"
	// DetailAppGone and DetailAppLeftItsPlace are the words for the parts of an app
	// whose bundle was gone already when its turn came, or left its place and could
	// not be checked in the Trash (it may be there: look in the Trash).
	DetailAppGone         = "the app was already gone, so its files were left alone"
	DetailAppLeftItsPlace = "the app left its place but could not be checked in the Trash, so its files were left alone; look in your Trash"
	// DetailBundleDamaged ends the Detail of a bundle that is partly deleted.
	DetailBundleDamaged = "the app is damaged; remove the rest in Finder"
)

// The details of an item that went to the Trash and was not deleted. The
// Would forms are those of a dry run.
const (
	DetailChangedToTrash      = "It changed after the scan, so it went to the Trash and was not deleted."
	DetailUnmeasuredToTrash   = "It could not be measured again, so it went to the Trash and was not deleted."
	DetailAppToTrash          = "Its app went to the Trash and was not deleted, so this went there too."
	DetailWouldChangedToTrash = "It changed after the scan, so it would go to the Trash and not be deleted."
	DetailWouldUnmeasured     = "It could not be measured again, so it would go to the Trash and not be deleted."
	DetailWouldAppToTrash     = "Its app would go to the Trash and not be deleted, so this would go there too."
)

// DetailRecycleDryRun is the Detail of a dry run of a bundle that the Finder
// would move.
const DetailRecycleDryRun = "would be moved by macOS, which asks for an administrator password"

// Result is the outcome of one item. Bytes is the space freed for a deleted
// item, what the item took on disk for a trashed one (freed when the Trash
// is emptied), and what a dry run says would be freed.
type Result struct {
	ItemID, Path, RuleID string
	State                State
	Reason               string
	Bytes                int64
	DryRun               bool
	TrashedTo            string
	// Action is the plan's action for the item.
	Action plan.Action

	// Fields of command items; empty for the others. Binary is the resolved
	// path that ran (or would run), Args the argument list, Exit the exit
	// status (-1 when signalled; nil when nothing ran), Stderr the end of its
	// stderr and Detail a plain word on why it failed.
	Binary string
	Args   []string
	Exit   *int
	Stderr string
	Detail string

	// Restore is what the root mover said about putting a root item back: in
	// a dry run, whether Restore would be available for it; in a real run,
	// whether it is. Nil for the person's items.
	Restore *plan.RestoreFacts

	// StoppedJobs are the labels of the jobs this run stopped for the app of a
	// bundle that did not move, and StoppedText the sentence that says so and says
	// that they start again at the next login. They are set on that bundle's
	// result only. They are kept apart from Detail, which holds the cause.
	StoppedJobs []string
	StoppedText string

	// MoveID is the id that names the move in root's log (the id Restore takes),
	// set only for a root item that was really moved. Empty otherwise.
	MoveID string

	// filesLogged says that the run wrote a line for each file of a set that
	// moved, so that the line of the item repeats no place and no size.
	filesLogged bool
}

// Summary totals a run. In a dry run the counts and bytes are those the
// run would have had, and DryRun is set.
type Summary struct {
	Deleted, Trashed, Skipped, Failed int
	FreedBytes, TrashedBytes          int64
	DryRun                            bool
	// DeletedPermanently and DeletedPermanentlyBytes are the part of Deleted
	// and FreedBytes that were permanent deletes.
	DeletedPermanently      int
	DeletedPermanentlyBytes int64
	// Quits counts the apps that were asked to quit in a real run, and Settings
	// the apps whose permissions and settings were handled. Both are 0 for a run
	// that has none, and for a dry run.
	Quits, Settings int
	// RootApps says, for each app of the plan that goes to root, in plan order,
	// whether it was ready for the root engine to take its bundle and its files
	// under /Library, and what the run did to it (see RootAppReport). Empty for a
	// plan with no such app.
	RootApps []RootAppReport
	// Note is a line about the run as a whole that the person must read, or "".
	Note string
}

// Deps are what an Executor needs. New refuses when a required one is missing;
// a field that may be nil says so.
type Deps struct {
	// EndListService ends the person's service that keeps the lists of recent
	// items in memory, and says false when it could not. Without one the run
	// says to log out and in again.
	EndListService func(ctx context.Context) bool
	// Trash is the person's Trash mover. RootMover is the other implementation of
	// the move: the root mover, which puts an item in the person's Trash by
	// handles and hands it over. An executor has exactly one of the two, and which
	// one is decided here, by how it is built, never by a request. With RootMover
	// the executor is a root executor: it moves, it never deletes, it recycles
	// nothing and it runs no command, whatever a plan says.
	Trash     trash.Mover
	RootMover RootMover
	// Recycler asks the system to recycle a bundle that the person cannot move
	// alone. It is optional: without it such a bundle ends as recycle-failed.
	Recycler trash.Recycler
	Log      func(records.Record) error
	// Owners must take a fresh process snapshot on every call.
	Owners func(owners []string) (bool, string, error)
	// Ignored returns the ignore paths of all modules. It is read once per run.
	Ignored    func() ([]string, error)
	NewChecker func() (*paths.Checker, error)
	Now        func() time.Time

	// Entry and Tool look up the catalogue entry of an item by rule id and a
	// tool by id. Without them no command item runs.
	Entry func(ruleID string) (catalogue.Entry, bool)
	Tool  func(id string) (catalogue.Tool, bool)
	// The seams of the command branch. Nil means the real function of
	// package owner (Resolve, Locate, Env, Run); tests replace them.
	Resolve func(catalogue.Tool) (owner.Binary, error)
	Locate  func(context.Context, catalogue.Tool) ([]string, error)
	Env     func(catalogue.Tool) ([]string, error)
	Start   func(ctx context.Context, b owner.Binary, args, env []string, timeout time.Duration, limit int) (owner.Output, error)

	// RunningInside and AppKnown are the seams of the applications module, as
	// in plan.Deps. RunningInside must take a fresh process snapshot on every
	// call. Both are optional for other modules; an application item is
	// skipped when its seam is missing or fails.
	RunningInside func(dir string) (who string, running bool, err error)
	AppKnown      func(id string) (known bool, err error)
	// InspectBundle and EngineExe are the seams of bundle items, as in
	// plan.Deps. A bundle is skipped when either is missing or fails.
	InspectBundle func(path string) (apps.BundleFacts, error)
	EngineExe     func() (string, error)
	// IsRoot says whether the engine runs as root. Nil means the real answer
	// (plan.RunsAsRoot). No bundle is moved when it does.
	IsRoot func() bool
	// InstalledNow is asked, for a leftover about to be deleted permanently,
	// whether an app with the id, or a leading part of it, is installed, or
	// whether the id is a leading part of an installed id. It must fail
	// closed: an error means "may be installed". Nil means a fresh app index
	// of this run (apps.BuildFor), which an incomplete index makes an error.
	InstalledNow func(id string) (bool, error)

	// OpenBy says which of the person's processes have a Files item open, from a
	// fresh look at their open files on every call (see scanner.OpenLookup). A
	// Files item is skipped when it is missing: nobody can say that nothing has
	// the item open.
	OpenBy scanner.OpenLookup
	// Owe notes a reopen before the app is quit; Settle takes it out. Nil keeps
	// no record.
	Owe    func(name, bundlePath, bundleID string) error
	Settle func(bundlePath, bundleID string) error
	// Names is what the second look at a folder of Folder sizes needs. Without
	// it no folder moves.
	Names pkgdir.Names

	// The seams of the quit to uninstall and of the settings of an app (see
	// uninstall.go). The engine fills them with SystemApps, SystemJobs and
	// SystemPerms, the operations log and its decision channel; a test fills
	// them with doubles. Every action that changes the Mac goes through them.
	//
	// Apps and Ledger make an app in the plan's quits quit-able: without them
	// that app is refused as quit-refused and nothing of it is removed. Jobs,
	// with Ledger, makes the stop of a launch agent's job before its plist moves
	// and of the jobs of an app; without either, a launch agent is
	// never moved (job-not-stopped). The engine always wires both. Perms, with
	// Ledger, resets permissions.
	Apps   AppControl
	Jobs   JobControl
	Perms  PermControl
	Ledger Ledger
	// ProtectedApp says whether an id belongs to a protected app; nil means the
	// catalogue, and an error there counts as protected.
	ProtectedApp func(id string) bool
	// Decide is asked about an app that stayed running; nil means skip.
	// DecisionWait is how long it is waited for, zero meaning DecisionWindow.
	Decide       Decider
	DecisionWait time.Duration
	// OnQuit and OnSettings are called once per app with what became of its
	// quit, and of its permissions and settings. They are for events and may be
	// nil.
	OnQuit     func(QuitReport)
	OnSettings func(SettingsReport)
	// OnOwner is called for each step of an owner quit. It may be nil.
	OnOwner func(OwnerReport)
	// Reopen opens an app the run quit again; nil means this engine cannot open
	// apps.
	Reopen func(ctx context.Context, bundlePath, id string) error
	// RootJobs reads, from launchd, the running program of each job of the system
	// domain in labels. It is asked, at run time, only for an app of the plan's
	// RootApps and only with the labels the plan names for it, so that the quit
	// phase and its re-check leave out exactly the programs of the jobs the root
	// engine stops. Nil, or an error, passes nothing.
	RootJobs func(ctx context.Context, labels []string) ([]memory.RootJob, error)
	// RootStep runs the root part of a plan that has root apps (see RootStep).
	// Nil means the root part does not run: no bundle of a root app moves, and
	// every part of those apps is refused as app-stays.
	RootStep RootStep
}

// RootMover is the root mover of package root, as an executor sees it. Begin
// takes the lock of the one root run at a time and returns the context the
// run's moves are made with and the function that ends the run.
type RootMover interface {
	Begin(ctx context.Context) (context.Context, func(), error)
	Move(ctx context.Context, req root.MoveRequest) (root.MoveResult, error)
}

// RootApps is what a root mover offers for the uninstall of an app: the stops of its jobs, the move of its bundle with every
// check made again as root, and the move of the files under /Library its id
// ties. *root.Mover is one. A root executor whose mover is none refuses every
// item of the applications module.
type RootApps interface {
	StopJobs(ctx context.Context, req root.StopRequest) (root.StopResult, error)
	MoveBundle(ctx context.Context, req root.BundleRequest) (root.MoveResult, error)
	MovePart(ctx context.Context, req root.PartRequest) (root.MoveResult, error)
}

// Executor runs plans. It holds no state between runs.
type Executor struct{ d Deps }

// effectiveUID is the user the process runs as. A variable so that a test can
// stand in for root; nothing outside the package can reach it.
var effectiveUID = os.Geteuid

// New returns an Executor. A missing dependency is an error. As root, an
// executor with the person's Trash mover or the recycler is refused: as root
// the system's Trash call fills root's own Trash and the Finder is root's. The
// only executor built as root is a root executor.
func New(d Deps) (*Executor, error) {
	switch {
	case effectiveUID() == 0 && (d.Trash != nil || d.Recycler != nil):
		return nil, errors.New("executor: the person's Trash mover and the recycler are never used as root; as root only the root mover moves items (sudo preen root)")
	case d.Trash == nil && d.RootMover == nil:
		return nil, errors.New("executor: no Trash mover")
	case d.RootMover != nil && (d.Trash != nil || d.Recycler != nil):
		return nil, errors.New("executor: a root executor has no Trash mover and no recycler: root never uses the Trash API")
	case d.RootMover != nil && (d.Apps != nil || d.Jobs != nil || d.Perms != nil || d.Ledger != nil):
		return nil, errors.New("executor: a root executor quits no app and resets no permission")
	case d.Log == nil:
		return nil, errors.New("executor: no log")
	case d.Owners == nil:
		return nil, errors.New("executor: no owner check")
	case d.Ignored == nil:
		return nil, errors.New("executor: no ignore list reader")
	case d.NewChecker == nil && d.RootMover == nil:
		return nil, errors.New("executor: no path checker constructor")
	case d.Now == nil:
		return nil, errors.New("executor: no clock")
	case d.Apps != nil && d.Jobs == nil:
		return nil, errors.New("executor: apps can be quit but no jobs can be stopped")
	case d.Apps != nil && d.Perms == nil:
		return nil, errors.New("executor: apps can be quit but no permissions can be reset")
	case d.Apps != nil && d.Ledger == nil:
		return nil, errors.New("executor: apps can be quit but no log of quits can be written")
	}
	return &Executor{d: d}, nil
}

// beforeRemove is called by tests only, after every check of an item has
// passed and before anything is removed. It is nil in normal use.
var beforeRemove func(path string)

// parentDevice says which device the parent folder is on. Tests replace it
// to stand in for a mount point, which a test cannot make.
var parentDevice = func(parent fsx.Identity) uint64 { return parent.Dev }

// bundleState is how far the bundle of an app is.
type bundleState int

const (
	bundlePending bundleState = iota + 1
	bundleDeleted
	bundleFailed
)

// run is the state of one Run.
type run struct {
	// turned holds the app keys of the bundles that went to the Trash in place
	// of being deleted.
	turned  map[string]bool
	e       *Executor
	plain   string // the home folder as the scan wrote item paths
	home    string // the home folder with links resolved
	checker *paths.Checker
	ignored []string
	dryRun  bool
	// incomplete holds the app keys of apps with a part that did not go. A part
	// that several apps share waits for them all.
	incomplete map[string]bool
	// planID names the plan in the lines the run writes itself.
	planID string
	// removal is the plan's removal choice.
	removal plan.Removal
	// bundleOf holds, for each app whose bundle is in the plan (a root app's too),
	// how that bundle ended. The bundle runs first, and no part of the app goes
	// unless the bundle did.
	bundleOf map[string]bundleState
	// bundleWhy holds, for a bundle that did not move, the true words for its
	// parts when the general ones would be wrong (the bundle was gone already, or
	// left its place and could not be checked).
	bundleWhy map[string]string
	// leftPaths holds, by app key, the paths of the parts of a root app that did
	// not go.
	leftPaths map[string][]string
	// rootKeys holds the app keys of the plan's root apps.
	rootKeys map[string]bool
	// listsMoved says that a list of recent items moved to the Trash.
	listsMoved bool
	// lostGroups holds the groups of similar photos in which no picture to
	// keep could be found once. Nothing more of them is removed.
	lostGroups map[int]bool
	// keepBundle holds the app keys of bundles in the plan that are not deleted
	// permanently: no part of those apps may be.
	keepBundle map[string]bool
	ix         *apps.Index
	ixErr      error
	// logErr is set when an asked line could not be written. The run stops at
	// once, as for a failed outcome line.
	logErr error
	// reopenLogErr is set when the line of a reopen could not be written. It
	// comes after the run has ended its other work, so it is added to the
	// error the run returns.
	reopenLogErr error
	// pl is the plan being run, and u the state of its quits and settings.
	pl *plan.Plan
	// o is the state of the owner quits.
	o ownerState
	u uninstall
	// filesOpen holds the last look at the open files, for the Files items.
	filesOpen *filesOpen
	// rootApps is what became of each app of a root plan, by app key: the files of
	// an app move only after its bundle did.
	rootApps map[string]*rootAppState
}

// Run executes the accepted items of p in the order of plan.RunOrder: bundles,
// then their parts, then shared parts. A cancelled ctx stops the
// run after the current item: the rest are skipped as "cancelled". One failed
// item never stops the others. Every result is logged before the next item
// starts and then passed to emit (which may be nil). If the log fails the run
// stops, the remaining items are skipped as "log-failed" and the error is
// returned: an unlogged removal must not go on.
func (e *Executor) Run(ctx context.Context, p *plan.Plan, dryRun bool, emit func(Result)) (Summary, error) {
	if p != nil && (len(p.QuitApps) > 0 || len(p.SettingsApps) > 0 || len(p.Quits) > 0 || len(p.Settings) > 0 || len(p.QuitOwners) > 0 || len(p.OwnerQuits) > 0) {
		return Summary{DryRun: dryRun}, ErrRestatedRequired
	}
	return e.run(ctx, p, dryRun, emit)
}

// RunWith runs a plan like Run, after checking that what the caller restates
// about the quits and the settings is the plan's own (CheckRestated). A
// mismatch runs nothing, quits nothing and returns ErrQuitMismatch or
// ErrSettingsMismatch. A plan that has quits or settings can only be run by
// RunWith; for one that has none the restated lists must be empty too.
func (e *Executor) RunWith(ctx context.Context, p *plan.Plan, restated Restated, dryRun bool, emit func(Result)) (Summary, error) {
	if err := CheckRestated(p, restated); err != nil {
		return Summary{DryRun: dryRun}, err
	}
	return e.run(ctx, p, dryRun, emit)
}

func (e *Executor) run(ctx context.Context, p *plan.Plan, dryRun bool, emit func(Result)) (sum Summary, runErr error) {
	sum = Summary{DryRun: dryRun}
	if p == nil {
		return sum, errors.New("executor: no plan")
	}
	// A plan that needs the person's count is not run for real without it, whatever
	// the engine asked before.
	if !dryRun {
		if err := plan.CheckCount(p); err != nil {
			return sum, fmt.Errorf("executor: %w", err)
		}
	}
	var plain, home string
	var checker *paths.Checker
	if e.d.RootMover != nil {
		// A root executor does not look at the person's home or lists: the root
		// mover checks every item against the root lists itself.
		if len(p.QuitApps) > 0 || len(p.SettingsApps) > 0 || len(p.Quits) > 0 || len(p.Settings) > 0 {
			return sum, errors.New("executor: a root executor takes no quits and no settings")
		}
		if len(p.OwnerQuits) > 0 {
			return sum, errors.New("executor: a root executor takes no owner quits")
		}
		if len(p.RootApps) > 0 {
			return sum, errors.New("executor: a root executor takes no root apps")
		}
		if !dryRun {
			runCtx, end, err := e.d.RootMover.Begin(ctx)
			if err != nil {
				return sum, fmt.Errorf("executor: %w", err)
			}
			defer end()
			ctx = runCtx
		}
	} else {
		var err error
		plain, err = paths.Expand("~")
		if err != nil {
			return sum, fmt.Errorf("executor: home folder: %w", err)
		}
		home, err = filepath.EvalSymlinks(plain)
		if err != nil {
			return sum, fmt.Errorf("executor: home folder: %w", err)
		}
		checker, err = e.d.NewChecker()
		if err != nil {
			return sum, fmt.Errorf("executor: path checker: %w", err)
		}
		if checker == nil {
			return sum, errors.New("executor: path checker: none returned")
		}
	}
	ignored, err := e.d.Ignored()
	if err != nil {
		return sum, fmt.Errorf("executor: ignore lists: %w", err)
	}
	r := &run{ignored: ignored, e: e, plain: plain, home: home, checker: checker, dryRun: dryRun, planID: p.ID, removal: p.Removal, pl: p}
	for _, ra := range p.RootApps {
		// The bundle of a root app does not go with its home parts, whatever the
		// plan says of the parts: a second guard beside the planner.
		if r.keepBundle == nil {
			r.keepBundle = map[string]bool{}
		}
		r.keepBundle[ra.AppKey] = true
		if r.rootKeys == nil {
			r.rootKeys = map[string]bool{}
		}
		r.rootKeys[ra.AppKey] = true
		r.setBundle(ra.AppKey, bundlePending)
	}
	// A bundle the request named and the plan did not accept: its app stays, and
	// so do its parts, whatever the plan holds.
	for _, k := range p.BundlesRefused {
		r.setBundle(k, bundleFailed)
	}
	for _, a := range p.Accepted {
		if plan.IsBundle(a.Item) && a.Item.AppKey != "" {
			r.setBundle(a.Item.AppKey, bundlePending)
		}
		if plan.IsBundle(a.Item) && a.Action != plan.ActionDeletePermanently && a.Item.AppKey != "" {
			if r.keepBundle == nil {
				r.keepBundle = map[string]bool{}
			}
			r.keepBundle[a.Item.AppKey] = true
		}
	}

	// The quit phase of every app comes before any item is touched.
	if len(p.Quits) > 0 || len(p.Settings) > 0 {
		r.quitPhase(ctx, p, dryRun)
	}
	if len(p.OwnerQuits) > 0 {
		// The reopen phase runs last: after the items, after a stop and after a panic.
		// It is registered first, so that a panic in the quit phase opens what was quit.
		defer func() {
			r.reopenOwners()
			if r.reopenLogErr != nil && runErr == nil {
				runErr = r.reopenLogErr
			}
		}()
		r.ownerQuitPhase(ctx, p, dryRun)
	}
	logErr := r.logErr
	order := plan.RunOrder(p.Accepted)
	if e.d.RootMover != nil {
		// A root plan is in its order already: per app its bundle, then
		// its files. The person's order is not used.
		order = p.Accepted
	}
	// Every bundle runs before the parts of its app. The parts of an app that goes
	// to root wait for the root part, which moves its bundle (see rootStep).
	var now, later []plan.Accepted
	for _, a := range order {
		if r.waitsForRoot(a.Item) {
			later = append(later, a)
		} else {
			now = append(now, a)
		}
	}
	process := func(a plan.Accepted) {
		var res Result
		var panicked bool
		var pv any
		switch {
		case logErr != nil:
			res = r.skip(a.Item, ReasonLogFailed)
		case ctx.Err() != nil:
			res = r.skip(a.Item, ReasonCancelled)
		default:
			res, panicked, pv = r.guarded(ctx, a)
			if r.logErr != nil {
				logErr = r.logErr
			}
		}
		// A bundle that stayed says which jobs of its app were stopped: they start
		// again at the next login. The cause stays in the detail.
		if plan.IsBundle(a.Item) && res.State != Trashed && res.State != Deleted {
			r.u.noteStopped(&res, a.Item.AppKey)
		}
		if plan.IsAppItem(a.Item) && !plan.IsBundle(a.Item) && !plan.IsShared(a.Item) {
			r.u.notePart(a.Item.AppKey, res)
		}
		// An item that was turned to the Trash says so itself.
		if res.Action == "" {
			res.Action = a.Action
		}
		sum.add(res)
		r.noteApp(a.Item, res)
		r.noteLeft(a.Item, res)
		r.noteBundle(a, res)
		// A set that moved whole has its line for each file already.
		if logErr == nil && !(res.filesLogged && res.State == Trashed && res.Reason == "") {
			detail := res.Detail
			if res.StoppedText != "" {
				detail = joinDetail(detail, res.StoppedText)
			}
			rec := records.Record{
				Time: e.d.Now(), Session: a.Item.Session, Plan: p.ID, Item: res.ItemID,
				Rule: res.RuleID, Path: res.Path, State: records.State(res.State),
				Reason: res.Reason, Bytes: res.Bytes, DryRun: res.DryRun, TrashedTo: res.TrashedTo,
				Binary: res.Binary, Args: res.Args, Exit: res.Exit, Stderr: res.Stderr, Detail: detail,
			}
			if res.filesLogged {
				rec.Bytes, rec.TrashedTo = 0, ""
			}
			if err := e.d.Log(rec); err != nil {
				logErr = fmt.Errorf("executor: log: %w", err)
				r.logErr = logErr
			}
		}
		if emit != nil {
			emit(res)
		}
		if panicked {
			// The result is logged and reported; the panic goes on.
			panic(pv)
		}
	}
	for _, a := range now {
		process(a)
	}
	if len(p.RootApps) > 0 {
		sum.RootApps = r.rootStep(ctx, p, logErr)
		if r.logErr != nil && logErr == nil {
			logErr = r.logErr
		}
	}
	for _, a := range later {
		process(a)
	}
	// The settings step of every app whose bundle moved: its permissions, after
	// its parts.
	r.finishSettings(ctx, p)
	r.endListService(ctx, &sum)
	if r.logErr != nil && logErr == nil {
		logErr = r.logErr
	}
	if len(p.RootApps) > 0 {
		r.refreshRootReports(sum.RootApps)
	}
	if !dryRun {
		sum.Quits, sum.Settings = r.u.quits, r.u.sets
	}
	return sum, logErr
}

// guarded runs one item. A panic inside it becomes a failed result, so that
// it can be logged, and is handed back to be raised again.
func (r *run) guarded(ctx context.Context, a plan.Accepted) (res Result, panicked bool, pv any) {
	defer func() {
		if v := recover(); v != nil {
			res, panicked, pv = r.fail(a.Item, ReasonPanic), true, v
		}
	}()
	return r.item(ctx, a), false, nil
}

func (s *Summary) add(r Result) {
	switch r.State {
	case Deleted:
		s.Deleted++
		s.FreedBytes += r.Bytes
		if r.Action == plan.ActionDeletePermanently {
			s.DeletedPermanently++
			s.DeletedPermanentlyBytes += r.Bytes
		}
	case Trashed:
		s.Trashed++
		s.TrashedBytes += r.Bytes
	case Skipped:
		s.Skipped++
	default:
		s.Failed++
	}
}

// asked writes the line that comes before a delete. It is written after every
// check has passed and right before the first entry is removed.
func (r *run) asked(a plan.Accepted) error {
	it := a.Item
	return r.e.d.Log(records.Record{
		Time: r.e.d.Now(), Session: it.Session, Plan: r.planID, Item: it.ID,
		Rule: it.RuleID, Path: it.Path, State: records.Asked,
		Bytes: it.SizeOnDisk, Action: string(a.Action),
	})
}

func (r *run) result(it scanner.Item, st State, reason string) Result {
	return Result{ItemID: it.ID, Path: it.Path, RuleID: it.RuleID, State: st, Reason: reason, DryRun: r.dryRun}
}

// refused ends an item that a path check did not allow. A path that is not
// there is gone, not protected.
func (r *run) refused(it scanner.Item, v paths.Verdict) Result {
	if v.Reason == paths.ReasonGone {
		return r.skip(it, ReasonGone)
	}
	return r.skip(it, ReasonProtected)
}

func (r *run) skip(it scanner.Item, reason string) Result { return r.result(it, Skipped, reason) }
func (r *run) fail(it scanner.Item, reason string) Result { return r.result(it, Failed, reason) }

// item runs the checks and the removal for one accepted item.
func (r *run) item(ctx context.Context, a plan.Accepted) Result {
	it := a.Item
	// A root executor has its own, short way: see root.go. Nothing below it is
	// reachable from there, in particular no delete.
	if r.e.d.RootMover != nil {
		return r.rootItem(ctx, a)
	}
	// A set of files has its own way: see browser.go. No other rule
	// is ever asked about such a set.
	if plan.IsPlugin(it) {
		return r.plugin(a)
	}
	if plan.IsFileSet(it) {
		return r.fileSet(ctx, a)
	}
	// No item claims to be a kind it may not be (a bundle under another rule,
	// a preference file that is not a part or a leftover).
	if plan.KindGuard(it) != "" {
		return r.fail(it, ReasonPolicy)
	}
	// An item of Files goes to the Trash and nowhere else, whatever the plan says.
	if scanner.IsFiles(it) && !filesGuard(a) {
		return r.fail(it, ReasonPolicy)
	}
	// An app that stayed running, or may not be quit, loses none of its items.
	if res, ok := r.blockedResult(it); ok {
		return res
	}
	// An app that was quit is looked at again before its first item: one that
	// was opened after the quit is not half removed.
	if res, ok := r.quitRecheck(ctx, it); ok {
		return res
	}
	// A permanent delete is accepted only when every condition holds
	// again here, whatever the plan says.
	if a.Action == plan.ActionDeletePermanently {
		if why := r.permanentPolicy(it); why != "" || r.partOfKeptApp(it) {
			if why == "" {
				why = "the bundle of its app does not go with it, so its data goes to the Trash"
			}
			res := r.fail(it, ReasonPolicy)
			res.Detail = why
			return res
		}
	}
	if a.Action == plan.ActionDeletePermanently && r.partOfTurnedApp(it) {
		return r.toTrash(ctx, a, DetailAppToTrash, DetailWouldAppToTrash)
	}
	// An app is never moved by root, by the Trash or through the system.
	if plan.IsBundle(it) {
		isRoot := r.e.d.IsRoot
		if isRoot == nil {
			isRoot = plan.RunsAsRoot
		}
		if isRoot() {
			res := r.fail(it, ReasonPolicy)
			res.Detail = plan.RootRefusal
			return res
		}
	}
	// Only a bundle is ever asked of the system.
	if a.Action == plan.ActionRecycle && (!plan.IsBundle(it) || plan.AppPolicy(it, a.Action) != "") {
		return r.fail(it, ReasonPolicy)
	}
	// A file of an app under /Library is never removed here, whatever the plan
	// says. This comes before every check that treats an item as one of the
	// home.
	if plan.IsSystem(it) {
		return r.skip(it, ReasonNeedsAdmin)
	}
	// An item of the applications module only ever goes to the Trash, and a
	// bundle goes only when every part of its app that was in the plan went.
	if plan.IsAppItem(it) {
		if it.Remove != catalogue.RemoveTrash || plan.AppPolicy(it, a.Action) != "" {
			return r.fail(it, ReasonPolicy)
		}
		// The bundle of an app goes first, whichever way it goes. Until it has
		// moved, nothing of its app is removed, whichever way the item would go: an
		// app that stays must keep its data.
		if !plan.IsBundle(it) && r.bundleBlocks(it) {
			res := r.skip(it, ReasonAppStays)
			res.Detail = r.stayDetail(it)
			return res
		}
		// A part that several apps share goes only when none of its apps has a
		// part that did not go: once it is in the Trash the other app is hurt.
		if plan.IsShared(it) {
			for _, k := range it.AppKeys {
				if r.incomplete[k] {
					return r.skip(it, ReasonAppIncomplete)
				}
			}
		}
		if plan.IsBundle(it) && it.AppKey == "" {
			return r.fail(it, ReasonPolicy)
		}
	}
	if a.Action == plan.ActionCommand {
		return r.command(ctx, a)
	}
	// An item that its tool removes never goes down the delete or the Trash
	// way, whatever the plan says.
	if it.Remove == catalogue.RemoveCommand {
		return r.fail(it, ReasonPolicy)
	}

	// The parent folder, opened through a resolved path with no link in it.
	// The scan wrote paths with the plain home; the resolved home replaces it.
	// A bundle may lie outside the home, in an app folder: for a bundle only,
	// the test "the path starts with the home" is replaced by the bundle check
	// of package paths, and its parent is resolved by itself. Every other item
	// keeps the home test.
	bundle, pref := plan.IsBundle(it), plan.IsPreference(it)
	// An item of a cleanup source is judged by the path function of its own
	// group, as a bundle is, and its parent is resolved by itself.
	src := plan.IsSource(it)
	var resolved string
	if bundle || src {
		if filepath.Clean(it.Path) != it.Path {
			return r.skip(it, ReasonProtected)
		}
		if bundle {
			if v := paths.CheckBundle(it.Path); !v.Allowed {
				return r.refused(it, v)
			}
		}
		if src {
			if v := plan.SourceVerdict(it); !v.Allowed {
				return r.refused(it, v)
			}
		}
		rp, err := filepath.EvalSymlinks(filepath.Dir(it.Path))
		switch {
		case errors.Is(err, unix.ENOENT):
			return r.skip(it, ReasonGone)
		case err != nil:
			return r.skip(it, ReasonChanged)
		}
		resolved = filepath.Join(rp, filepath.Base(it.Path))
	} else {
		if !strings.HasPrefix(it.Path, r.plain+"/") || filepath.Clean(it.Path) != it.Path {
			return r.skip(it, ReasonProtected)
		}
		resolved = filepath.Join(r.home, strings.TrimPrefix(it.Path, r.plain+"/"))
	}
	parent, name := filepath.Split(resolved)
	parent = filepath.Clean(parent)
	if name == "" || name == "." || name == ".." {
		return r.skip(it, ReasonProtected)
	}
	dir, err := fsx.OpenRoot(parent)
	if err != nil {
		switch {
		case errors.Is(err, fsx.ErrLink):
			return r.skip(it, ReasonLink)
		case errors.Is(err, unix.ENOENT):
			return r.skip(it, ReasonGone)
		case errors.Is(err, unix.ENOTDIR):
			return r.skip(it, ReasonChanged)
		}
		return r.fail(it, ReasonOpenFailed)
	}
	defer dir.Close()
	if got, err := dir.Path(); err != nil || got != parent {
		return r.skip(it, ReasonProtected)
	}
	switch {
	case bundle, src:
		// CheckBundle, or the path function of the source, allowed the path
		// above, which includes its parent.
	case pref:
		// The one file allowed inside a protected folder: the path is checked by
		// the preference check, and the parent must be exactly the resolved
		// home's Library/Preferences.
		if v := paths.CheckPreference(it.Path); !v.Allowed {
			return r.refused(it, v)
		}
		if plan.PreferenceShape(it, plan.Homes{Plain: r.plain, Resolved: r.home}) != "" ||
			parent != filepath.Join(r.home, "Library", "Preferences") {
			return r.skip(it, ReasonProtected)
		}
	default:
		if !r.checker.Check(it.Path).Allowed {
			return r.skip(it, ReasonProtected)
		}
		switch v := r.checker.CheckResolved(parent); {
		case v.Allowed:
		case v.Reason == paths.ReasonRootEqual, v.Reason == paths.ReasonRootContains, v.Reason == paths.ReasonSubtreeContains:
		default:
			return r.skip(it, ReasonProtected)
		}
	}

	// The ignore lists may have grown since the plan was made.
	if _, _, hit := plan.IgnoredBy(it.Path, r.ignored); hit {
		return r.skip(it, ReasonIgnored)
	}

	// Owners, asked now and not at plan time. The process snapshot is the
	// slow step, so it comes before the identity check and nothing slow sits
	// between that check and the removal.
	if len(it.Owners) > 0 {
		running, _, err := r.e.d.Owners(it.Owners)
		switch {
		case err != nil:
			return r.skip(it, ReasonOwnerUnknown)
		case running && !r.assumesQuit(it) && !r.assumesOwners(it):
			return r.skip(it, ReasonOwnerRunning)
		}
	}

	// Policy again, in case the plan was altered.
	switch a.Action {
	case plan.ActionDelete:
		if it.Risk != catalogue.RiskSafe && it.Group != catalogue.GroupTrash || it.Risk == catalogue.RiskNeverAuto ||
			it.Remove != catalogue.RemoveDelete {
			return r.fail(it, ReasonPolicy)
		}
	case plan.ActionTrash:
		if it.Risk != catalogue.RiskSafe && it.Risk != catalogue.RiskReview && it.Risk != catalogue.RiskNeverAuto {
			return r.fail(it, ReasonPolicy)
		}
	case plan.ActionDeletePermanently:
		if it.Risk != catalogue.RiskReview {
			return r.fail(it, ReasonPolicy)
		}
	case plan.ActionRecycle:
		if it.Risk != catalogue.RiskReview && it.Risk != catalogue.RiskNeverAuto {
			return r.fail(it, ReasonPolicy)
		}
	default:
		return r.fail(it, ReasonPolicy)
	}

	// Identity: still the object the scan saw, on the parent's device.
	id, _, err := dir.Lstat(name)
	if err != nil {
		if errors.Is(err, unix.ENOENT) {
			return r.skip(it, ReasonGone)
		}
		return r.fail(it, ReasonOpenFailed)
	}
	if !sameIdentity(id, it.Identity) {
		return r.skip(it, ReasonChanged)
	}
	self, err := dir.Identity()
	if err != nil {
		return r.fail(it, ReasonOpenFailed)
	}
	if id.Dev != parentDevice(self) {
		return r.skip(it, ReasonOtherDevice)
	}

	// An item of Files: unchanged since the scan, still local, not changed lately
	// and open in no process. The open files are the slow question, so it is
	// asked here and nothing slow follows.
	if scanner.IsFiles(it) {
		if res := r.filesRecheck(ctx, dir, name, it); res != nil {
			return *res
		}
		// A copy of a group of equal files moves only while one copy that stays
		// is still as it was hashed. This is the last look before the move.
		if it.DupGroup != "" && !r.hasStayingCopy(it, a.Stays) {
			return r.skip(it, ReasonNoCopyLeft)
		}
		// The same for a picture of similar photos and the pictures of its
		// group that stay.
		if scanner.IsSimilarPhoto(it) && !r.hasKeptPicture(a) {
			res := r.skip(it, ReasonNoKeptPicture)
			res.Detail = noKeptDetail
			return res
		}
	}

	// The slow checks come first, so that only the synced write of the asked
	// line sits between the fast questions below and the removal:
	//
	// - the removability walk of a bundle that is deleted permanently, which can
	//   take long on a large bundle;
	// - the leftover re-check of a permanent delete, which can build the app
	//   index.
	if bundle && a.Action == plan.ActionDeletePermanently {
		if err := checkRemovable(ctx, dir, name, it); err != nil {
			if errors.Is(err, fsx.ErrGone) {
				return r.skip(it, ReasonGone)
			}
			res := r.skip(it, ReasonNotRemovable)
			res.Detail = err.Error()
			return res
		}
	}
	if plan.IsAppItem(it) && a.Action == plan.ActionDeletePermanently && plan.IsLeftover(it) {
		if reason := r.leftoverRecheck(ctx, dir, name, it); reason != "" {
			return r.skip(it, reason)
		}
	}

	// A delete for good cannot be undone, and the yes named what the scan
	// measured. A folder that gained or grew anything since goes to the Trash
	// instead, with every check of that way. This walk can take long, so it is
	// with the slow checks.
	if a.Action == plan.ActionDeletePermanently && id.Type == unix.S_IFDIR {
		if change, onDisk := changedSinceScan(ctx, dir, name, it); change != unchanged {
			if bundle && it.AppKey != "" {
				if r.turned == nil {
					r.turned = map[string]bool{}
				}
				r.turned[it.AppKey] = true
			}
			// The sums count what moves now, when it could be measured.
			if change == changed {
				a.Item.SizeOnDisk = onDisk
				return r.toTrash(ctx, a, DetailChangedToTrash, DetailWouldChangedToTrash)
			}
			return r.toTrash(ctx, a, DetailUnmeasuredToTrash, DetailWouldUnmeasured)
		}
	}

	// Parts of apps and leftovers: asked again, and fresh, right before the
	// removal. After this and the bundle re-check below, only the log write sits
	// between these answers and the removal: for a delete, the synced write of
	// the asked line, which makes the answers up to one log write old when the
	// item is removed. RemoveItem checks identity, device and protected names
	// again itself. A Trash move opens the parent and checks the identity once
	// more.
	if plan.IsAppItem(it) {
		if reason := r.appRecheck(it, resolved); reason != "" {
			return r.skip(it, reason)
		}
	}

	// The last look at what is about to move, after the slow questions: a bundle
	// or a preference file must still pass the check of its own kind.
	var last paths.Verdict
	switch {
	case bundle:
		last = paths.CheckBundle(it.Path)
	case pref:
		last = paths.CheckPreference(it.Path)
	case src:
		last = plan.SourceVerdict(it)
	}
	if (bundle || pref || src) && !last.Allowed {
		return r.refused(it, last)
	}
	// What made a source item fit is looked at again: the account type, the
	// preference file, the signature of the app. They may have changed since the plan.
	if src && !sourceFactsHold(it, r.home, resolved) {
		return r.skip(it, ReasonChanged)
	}
	// A Photos daemon that holds a file of the item open refuses it.
	if src && it.RuleID == plan.RulePhotosCaches && scanner.PhotosBusy(resolved) {
		return r.skip(it, ReasonOwnerRunning)
	}

	// What a bundle is, looked at again through handles: its id, owner, folder,
	// daemon and extension folders, device and identity. It comes after every
	// slow question, including the removability walk and the leftover re-check,
	// so that between this look and the removal there is only the synced write
	// of the asked line (a delete) or the Trash move, which opens the parent and
	// checks the identity once more.
	if bundle {
		act := a.Action
		if act == plan.ActionDeletePermanently {
			act = plan.ActionTrash // the bundle must still be one a plain move can do
		}
		if reason := r.bundleRecheck(it, act); reason != "" {
			return r.skip(it, reason)
		}
	}

	// The job of a launch agent is stopped before its plist moves, and the
	// remaining jobs of an app are stopped right before its bundle goes. Its permissions are reset only after the bundle moved. A dry run
	// only says what would be done.
	var notes []string
	if n := r.dryNote(it); n != "" {
		notes = append(notes, n)
	}
	if n, stop := r.launchAgent(ctx, a, resolved); stop != nil {
		return *stop
	} else if n != "" {
		notes = append(notes, n)
	}
	agentsAsked := false
	if bundle && !r.dryRun {
		// The jobs of the app's launch-agent parts are stopped before its bundle
		// moves: once it is in the Trash, launchd's list no longer ties them to the
		// app, and the plist of a loaded job is never moved.
		var res *Result
		if res, agentsAsked = r.stopAgentJobs(ctx, it); res != nil {
			return *res
		}
	}
	if bundle {
		before := r.u.done[it.AppKey]
		if n, stop := r.settingsBefore(ctx, a); stop != nil {
			return *stop
		} else if n != "" {
			notes = append(notes, n)
		}
		// A stop of a job or the settings took time and changed things: what runs and
		// what the bundle is are asked once more, so that the answers are fresh
		// again right before the move.
		if (agentsAsked || !before && r.u.done[it.AppKey]) && !r.dryRun {
			if reason, detail := r.recheckQuit(ctx, it.AppKey); reason != "" {
				res := r.skip(it, reason)
				res.Detail = detail
				return res
			}
			if reason := r.appRecheck(it, resolved); reason != "" {
				return r.skip(it, reason)
			}
			act := a.Action
			if act == plan.ActionDeletePermanently {
				act = plan.ActionTrash
			}
			if reason := r.bundleRecheck(it, act); reason != "" {
				return r.skip(it, reason)
			}
		}
	}

	if r.dryRun {
		st := Deleted
		if a.Action == plan.ActionTrash || a.Action == plan.ActionRecycle {
			st = Trashed
		}
		res := r.result(it, st, "")
		res.Bytes = it.SizeOnDisk
		if a.Action == plan.ActionRecycle {
			res.Detail = DetailRecycleDryRun
		}
		if a.Action == plan.ActionDeletePermanently {
			res.Detail = DetailPermanentDryRun
		}
		if len(notes) > 0 {
			if res.Detail != "" {
				notes = append([]string{res.Detail}, notes...)
			}
			res.Detail = strings.Join(notes, "; ")
		}
		return res
	}

	if beforeRemove != nil {
		beforeRemove(it.Path)
	}
	if a.Action == plan.ActionDelete || a.Action == plan.ActionDeletePermanently {
		// The line goes down before the delete, so that an engine that stops
		// during it leaves a trace. If it cannot be written nothing is deleted.
		if err := r.asked(a); err != nil {
			r.logErr = fmt.Errorf("executor: log: %w", err)
			return r.skip(it, ReasonLogFailed)
		}
		return r.remove(ctx, dir, name, it, a.Action == plan.ActionDeletePermanently)
	}
	if a.Action == plan.ActionRecycle {
		return r.recycle(dir, parent, name, resolved, it)
	}
	return r.trash(dir, parent, name, resolved, it)
}

// bundleRecheck asks again what the plan asked about a bundle, through fresh
// handles, and applies the same rules. It returns the reason to skip, or "". A
// missing seam or a bundle that cannot be inspected skips. A bundle goes the
// way the plan chose only if the rules still choose it: one that now needs the
// Finder is skipped as needs-admin when the plan said Trash, and one that no
// longer needs it is skipped as changed when the plan said Finder.
func (r *run) bundleRecheck(it scanner.Item, act plan.Action) string {
	if r.e.d.InspectBundle == nil || r.e.d.EngineExe == nil {
		return ReasonBundleUnknown
	}
	f, err := r.e.d.InspectBundle(it.Path)
	if err != nil {
		return ReasonBundleUnknown
	}
	exe, err := r.e.d.EngineExe()
	if err != nil {
		return ReasonBundleUnknown
	}
	reason, _, viaFinder := plan.BundleVerdict(it, f, exe)
	switch {
	case reason != "":
		return string(reason)
	case viaFinder && act != plan.ActionRecycle:
		return ReasonNeedsAdmin
	case !viaFinder && act == plan.ActionRecycle:
		return ReasonChanged
	}
	return ""
}

// appRecheck asks again what the plan asked: does anything run from inside the
// item, and for a leftover is its app installed now. It returns the reason to
// skip, or "". A missing seam, an error and an incomplete process list all
// skip. The path is asked in both of its forms, with the home as the scan wrote
// it and with its links resolved, because a process lists the real path.
func (r *run) appRecheck(it scanner.Item, resolved string) string {
	if r.e.d.RunningInside == nil {
		return ReasonOwnerUnknown
	}
	forms := []string{resolved}
	if it.Path != resolved {
		forms = append(forms, it.Path)
	}
	for _, f := range forms {
		_, running, err := r.e.d.RunningInside(f)
		switch {
		case running && (r.assumesQuit(it) || r.assumesOwners(it)):
		case running:
			return ReasonOwnerRunning
		case err != nil:
			return ReasonOwnerUnknown
		}
	}
	if !plan.IsLeftover(it) {
		return ""
	}
	if r.e.d.AppKnown == nil || it.App == "" {
		return ReasonAppUnknown
	}
	known, err := r.e.d.AppKnown(it.App)
	switch {
	case err != nil:
		return ReasonAppUnknown
	case known:
		return ReasonAppInstalled
	}
	return ""
}

// noteApp records that an app has a part that did not go. A part counts as done
// when it was moved to the Trash and verified, or was already gone, or is on an
// ignore list (the person's own choice). Anything else, a part that could not be
// verified included, keeps a part that the app shares with another app in place.
// It does not hold back the bundle, which moves before its parts.
func (r *run) noteApp(it scanner.Item, res Result) {
	if !plan.IsAppItem(it) {
		return
	}
	done := wentAway(res) ||
		res.State == Skipped && (res.Reason == ReasonGone || res.Reason == ReasonIgnored)
	if done {
		return
	}
	if r.incomplete == nil {
		r.incomplete = map[string]bool{}
	}
	if it.AppKey != "" {
		r.incomplete[it.AppKey] = true
	}
	for _, k := range it.AppKeys {
		if k != "" {
			r.incomplete[k] = true
		}
	}
}

func sameIdentity(a, b fsx.Identity) bool { return apps.SameIdentity(a, b) }

func (r *run) remove(ctx context.Context, dir *fsx.Dir, name string, it scanner.Item, permanent bool) Result {
	st, err := dir.RemoveItem(ctx, name, it.Identity, paths.ProtectedName)
	switch {
	case err == nil:
		res := r.result(it, Deleted, "")
		res.Bytes = st.Freed
		return res
	case errors.Is(err, fsx.ErrChanged):
		return r.skip(it, ReasonChanged)
	case errors.Is(err, fsx.ErrGone):
		return r.skip(it, ReasonGone)
	case errors.Is(err, fsx.ErrOtherDevice):
		return r.skip(it, ReasonOtherDevice)
	}
	reason := ReasonRemoveFailed
	if errors.Is(err, fsx.ErrIncomplete) {
		reason = ReasonIncomplete
	}
	res := r.fail(it, reason)
	res.Bytes = st.Freed
	switch {
	case permanent && reason == ReasonIncomplete:
		// What was deleted stays deleted and is never put back by another way.
		if st.Removed > 0 {
			res.Detail = fmt.Sprintf("part of it was deleted and cannot be put back; %d entries are left at %s; %v", st.Left, it.Path, err)
			if plan.IsBundle(it) {
				res.Detail += "; " + DetailBundleDamaged
			}
		} else {
			res.Detail = fmt.Sprintf("nothing was deleted; %d entries are left at %s; %v", st.Left, it.Path, err)
		}
	case reason == ReasonIncomplete:
		res.Detail = fmt.Sprintf("%d entries are left at %s; %v", st.Left, it.Path, err)
	default:
		res.Detail = err.Error()
	}
	return res
}

// checkRemovable is the removability walk of a bundle, through the parent
// handle already held. Tests replace it. Any error means "not removable".
var checkRemovable = func(ctx context.Context, dir *fsx.Dir, name string, it scanner.Item) error {
	_, err := dir.CheckRemovable(ctx, name, it.Identity, uint32(os.Getuid()), paths.ProtectedName)
	return err
}

type change int

const (
	unchanged change = iota
	changed
	unmeasured
)

// changedSinceScan measures the folder again and says whether it is what the
// scan saw, and its size on disk now. Every doubt counts against deleting it.
// The scan keeps no newest time for an app bundle (its date is when the app was
// last opened), so a bundle is compared by size only.
func changedSinceScan(ctx context.Context, dir *fsx.Dir, name string, it scanner.Item) (change, int64) {
	use, err := dir.Measure(ctx, name, paths.ProtectedName)
	switch {
	case err != nil || ctx.Err() != nil || use.Partial || use.Refused:
		return unmeasured, 0
	case use.OnDisk > it.SizeOnDisk || use.Nominal > it.NominalSize,
		!plan.IsBundle(it) && use.Newest.After(it.LastUsed):
		return changed, use.OnDisk
	}
	return unchanged, use.OnDisk
}

// partOfTurnedApp says whether the item is a part of an app whose bundle was
// turned from a permanent delete to the Trash: if the app can come back, its
// data must be able to come back too.
func (r *run) partOfTurnedApp(it scanner.Item) bool {
	if len(r.turned) == 0 || !plan.IsAppItem(it) || plan.IsBundle(it) || plan.IsLeftover(it) {
		return false
	}
	for _, k := range append([]string{it.AppKey}, it.AppKeys...) {
		if k != "" && r.turned[k] {
			return true
		}
	}
	return false
}

// toTrash runs an item of a permanent delete the Trash way, with every check of
// that way, and says why. A move that fails or a check that skips the item ends
// it as it would for any item of the Trash.
func (r *run) toTrash(ctx context.Context, a plan.Accepted, detail, would string) Result {
	a.Action = plan.ActionTrash
	res := r.item(ctx, a)
	res.Action = a.Action
	if res.State != Trashed {
		return res
	}
	if res.Reason == "" {
		res.Reason = ReasonChangedToTrash
	}
	if r.dryRun {
		detail = would
	}
	if res.Detail != "" {
		detail += " " + res.Detail
	}
	res.Detail = detail
	return res
}

// wentAway says whether the item left its place as asked: deleted, or in the
// Trash, one that was turned there included.
func wentAway(res Result) bool {
	return (res.State == Trashed || res.State == Deleted) && (res.Reason == "" || res.Reason == ReasonChangedToTrash)
}

// permanentPolicy says why a permanent delete is not allowed for the item, or
// "". Every condition is checked again here: the plan may have been altered.
func (r *run) permanentPolicy(it scanner.Item) string {
	isRoot := r.e.d.IsRoot
	if isRoot == nil {
		isRoot = plan.RunsAsRoot
	}
	switch {
	case !r.removal.Permanent():
		return "the plan was not made for deleting permanently"
	case isRoot():
		return "deleting permanently is never done as root"
	case it.Risk != catalogue.RiskReview || it.Remove != catalogue.RemoveTrash:
		return "only a review item that goes to the Trash may be deleted permanently"
	case !plan.PermanentAllowed(it, r.e.d.Entry):
		return "this kind of item is never deleted permanently"
	}
	return ""
}

// partOfKeptApp says whether the item is a part of an app whose bundle is in
// the plan and is not deleted permanently.
func (r *run) partOfKeptApp(it scanner.Item) bool {
	if len(r.keepBundle) == 0 || !plan.IsAppItem(it) || plan.IsBundle(it) || plan.IsLeftover(it) {
		return false
	}
	for _, k := range append([]string{it.AppKey}, it.AppKeys...) {
		if k != "" && r.keepBundle[k] {
			return true
		}
	}
	return false
}

// bundleBlocks says whether the bundle of one of the item's apps is in the plan
// and has not moved: the item then waits for nothing and is skipped. A dry run
// counts a bundle that would move as moved.
func (r *run) bundleBlocks(it scanner.Item) bool {
	if len(r.bundleOf) == 0 {
		return false
	}
	for _, k := range append([]string{it.AppKey}, it.AppKeys...) {
		if st, ok := r.bundleOf[k]; ok && k != "" && st != bundleDeleted {
			return true
		}
	}
	return false
}

// stayDetail is the sentence for a part that waits for a bundle that did not
// move: the true reason when the bundle was gone already, or left its place and
// could not be checked in the Trash; the general one otherwise.
func (r *run) stayDetail(it scanner.Item) string {
	for _, k := range append([]string{it.AppKey}, it.AppKeys...) {
		if st, ok := r.bundleOf[k]; ok && k != "" && st != bundleDeleted {
			if d := r.bundleWhy[k]; d != "" {
				return d
			}
		}
	}
	return DetailAppStays
}

// setBundle records how the bundle of an app ended.
func (r *run) setBundle(key string, st bundleState) {
	if key == "" {
		return
	}
	if r.bundleOf == nil {
		r.bundleOf = map[string]bundleState{}
	}
	r.bundleOf[key] = st
}

// noteBundle records how a bundle ended. Only a bundle that moved (a dry run
// says it would) lets the rest of its app go. A bundle that moved but could not
// be verified in the Trash has moved all the same.
func (r *run) noteBundle(a plan.Accepted, res Result) {
	if !plan.IsBundle(a.Item) || a.Item.AppKey == "" {
		return
	}
	st := bundleFailed
	if wentAway(res) || (res.State == Deleted || res.State == Trashed) && res.Reason == ReasonUnverified {
		st = bundleDeleted
	}
	r.setBundle(a.Item.AppKey, st)
	delete(r.bundleWhy, a.Item.AppKey)
	switch {
	case st == bundleDeleted:
	case res.Reason == ReasonGone:
		r.setWhy(a.Item.AppKey, DetailAppGone)
	case res.Reason == ReasonChangedDuringTrash:
		r.setWhy(a.Item.AppKey, DetailAppLeftItsPlace)
	}
}

func (r *run) setWhy(key, why string) {
	if r.bundleWhy == nil {
		r.bundleWhy = map[string]string{}
	}
	r.bundleWhy[key] = why
}

// noteLeft records a part of a root app that did not go, for the report.
func (r *run) noteLeft(it scanner.Item, res Result) {
	if len(r.rootKeys) == 0 || !plan.IsAppItem(it) || plan.IsBundle(it) || plan.IsLeftover(it) || plan.IsShared(it) || !r.rootKeys[it.AppKey] {
		return
	}
	done := wentAway(res) ||
		res.State == Skipped && (res.Reason == ReasonGone || res.Reason == ReasonIgnored)
	if done {
		return
	}
	if r.leftPaths == nil {
		r.leftPaths = map[string][]string{}
	}
	r.leftPaths[it.AppKey] = append(r.leftPaths[it.AppKey], it.Path)
}

// waitsForRoot says whether the item is a part of an app that goes to root, or a
// part it shares: it runs after the root part moved the bundle of the app.
func (r *run) waitsForRoot(it scanner.Item) bool {
	if len(r.rootKeys) == 0 || !plan.IsAppItem(it) || plan.IsBundle(it) || plan.IsLeftover(it) {
		return false
	}
	for _, k := range append([]string{it.AppKey}, it.AppKeys...) {
		if k != "" && r.rootKeys[k] {
			return true
		}
	}
	return false
}

// leftoverRecheck asks about every id the scan tied a leftover to: the id of its
// name, the id its container's metadata names, and each of them against Launch
// Services and against the installed apps (the id, a leading part of it that is
// installed, and the id as a leading part of an installed id). Any doubt, an
// unreadable container included, skips the item.
func (r *run) leftoverRecheck(ctx context.Context, dir *fsx.Dir, name string, it scanner.Item) string {
	ids := []string{it.App}
	if it.Part == catalogue.PartContainer {
		cid, err := apps.ReadContainerID(dir, name)
		switch {
		case err == nil:
			if !strings.EqualFold(cid, it.App) {
				ids = append(ids, cid)
			}
		case errors.Is(err, apps.ErrNoContainerMetadata):
		default:
			return ReasonAppUnknown
		}
	}
	for _, id := range ids {
		if r.e.d.AppKnown == nil || id == "" {
			return ReasonAppUnknown
		}
		known, err := r.e.d.AppKnown(id)
		switch {
		case err != nil:
			return ReasonAppUnknown
		case known:
			return ReasonAppInstalled
		}
		installed, err := r.installedNow(ctx, id)
		switch {
		case err != nil:
			return ReasonAppUnknown
		case installed:
			return ReasonAppInstalled
		}
	}
	return ""
}

func (r *run) installedNow(ctx context.Context, id string) (bool, error) {
	if r.e.d.InstalledNow != nil {
		return r.e.d.InstalledNow(id)
	}
	if r.ix == nil && r.ixErr == nil {
		r.ix, r.ixErr = apps.BuildFor(ctx, r.plain)
	}
	if r.ixErr != nil {
		return false, r.ixErr
	}
	if !r.ix.Complete() {
		return false, errors.New("the app index is incomplete")
	}
	if r.ix.Installed(id) {
		return true, nil
	}
	if _, ok := r.ix.HasPrefixOwner(id); ok {
		return true, nil
	}
	return r.ix.IsPrefixOfInstalled(id), nil
}

// beforeTrashRecheck is called by tests only, right before a Trash move
// looks at its parent folder again. It is nil in normal use.
var beforeTrashRecheck func(path string)

// lstatTrashed looks at the place a Trash move reported. Tests replace it.
var lstatTrashed = unix.Lstat

// reopenParent opens the parent again, by a path with no link in any
// component, and checks that it is the folder already held and that the item in
// it is still the one the scan saw. It returns the new handle, or the result
// that ends the item. The caller closes the handle.
func (r *run) reopenParent(dir *fsx.Dir, parent, name string, it scanner.Item) (*fsx.Dir, *Result) {
	end := func(res Result) (*fsx.Dir, *Result) { return nil, &res }
	if beforeTrashRecheck != nil {
		beforeTrashRecheck(it.Path)
	}
	again, err := fsx.OpenRoot(parent)
	if err != nil {
		return end(r.skip(it, ReasonChanged))
	}
	held, err1 := dir.Identity()
	fresh, err2 := again.Identity()
	if err1 != nil || err2 != nil || held.Dev != fresh.Dev || held.Ino != fresh.Ino {
		again.Close()
		return end(r.skip(it, ReasonChanged))
	}
	id, _, err := again.Lstat(name)
	switch {
	case err != nil && errors.Is(err, unix.ENOENT):
		again.Close()
		return end(r.skip(it, ReasonGone))
	case err != nil || !sameIdentity(id, it.Identity):
		again.Close()
		return end(r.skip(it, ReasonChanged))
	}
	return again, nil
}

// trash moves the item to the Trash. The mover works by path, so right
// before the move the parent is opened again, by a path with no link in any
// component, and must be the folder already held; the item is then checked
// again through the new handle. This narrows the window in which a swapped
// parent could send the move to another folder's entry of the same name.
func (r *run) trash(dir *fsx.Dir, parent, name, resolved string, it scanner.Item) Result {
	again, skip := r.reopenParent(dir, parent, name, it)
	if skip != nil {
		return *skip
	}
	defer again.Close()

	to, err := r.e.d.Trash.Move(resolved)
	if err != nil {
		return r.moveFailed(again, name, it, err)
	}
	res := r.result(it, Trashed, "")
	res.Bytes = it.SizeOnDisk
	res.TrashedTo = to
	// Check that what was moved is what was scanned: device, inode, type and
	// creation time all survive a move on one volume. If not, the object is
	// in the Trash and can be put back. A location that cannot be looked at
	// for want of permission is reported as moved but unverified.
	verifyTrashed(&res, to, it)
	return res
}

// moveFailed is the result of a move that reported an error. The error can
// come after the move, so the place of the item is looked at before anything is
// said about it.
func (r *run) moveFailed(parent *fsx.Dir, name string, it scanner.Item, err error) Result {
	if _, _, lerr := parent.Lstat(name); errors.Is(lerr, unix.ENOENT) {
		res := r.fail(it, ReasonChangedDuringTrash)
		res.Detail = "the item left its place, so it may be in your Trash; look there. macOS said: " + err.Error()
		return res
	}
	res := r.fail(it, ReasonTrashFailed)
	res.Detail = err.Error()
	return res
}

// recycle asks the system to recycle a bundle that the person cannot move
// alone, after the same last look at the parent that a Trash move takes. It
// asks once and never tries another way. The bundle must then be gone from its
// place, and what the system reports in the Trash must be the object the scan
// saw; otherwise the item is failed.
func (r *run) recycle(dir *fsx.Dir, parent, name, resolved string, it scanner.Item) Result {
	again, skip := r.reopenParent(dir, parent, name, it)
	if skip != nil {
		return *skip
	}
	defer again.Close()

	failed := func(detail string) Result {
		res := r.fail(it, ReasonRecycleFailed)
		res.Detail = detail
		return res
	}
	if r.e.d.Recycler == nil {
		return failed("this build has no way to ask macOS")
	}
	to, err := r.e.d.Recycler.Recycle(resolved)
	// Whatever the system answered, look through the parent handle whether the
	// bundle is still in its place: a late answer to the dialog, or an error
	// after the move, can leave it gone.
	_, _, lerr := again.Lstat(name)
	inPlace := lerr == nil
	if lerr != nil && !errors.Is(lerr, unix.ENOENT) {
		if err != nil {
			return failed(err.Error())
		}
		return failed(fmt.Sprintf("could not check that the app left its place: %v", lerr))
	}
	if err != nil {
		if inPlace {
			return failed(err.Error())
		}
		if to != "" {
			res := r.result(it, Trashed, "")
			res.Bytes = it.SizeOnDisk
			res.TrashedTo = to
			verifyTrashed(&res, to, it)
			if res.State == Trashed {
				return res
			}
		}
		res := r.fail(it, ReasonChangedDuringTrash)
		res.TrashedTo = to
		res.Detail = "the app left its place, so it may be in your Trash; look there. macOS said: " + err.Error()
		return res
	}
	if inPlace {
		return failed("macOS said it moved the app, but the app is still in its place")
	}
	res := r.result(it, Trashed, "")
	res.Bytes = it.SizeOnDisk
	res.TrashedTo = to
	verifyTrashed(&res, to, it)
	return res
}

// verifyTrashed checks that what the Trash holds at to is what was scanned:
// device, inode, type and creation time all survive a move on one volume. If
// not, the result becomes failed (the object is in the Trash and can be put
// back). A location that cannot be looked at for want of permission is
// reported as moved but unverified.
func verifyTrashed(res *Result, to string, it scanner.Item) {
	var st unix.Stat_t
	switch err := lstatTrashed(to, &st); {
	case to == "":
		res.State, res.Reason, res.Bytes = Failed, ReasonChangedDuringTrash, 0
	case err == unix.EPERM || err == unix.EACCES:
		res.Reason = ReasonUnverified
	case err != nil,
		uint64(uint32(st.Dev)) != it.Identity.Dev, st.Ino != it.Identity.Ino,
		uint32(st.Mode)&unix.S_IFMT != it.Identity.Type,
		!time.Unix(int64(st.Btim.Sec), int64(st.Btim.Nsec)).Equal(it.Identity.Birth):
		res.State, res.Reason, res.Bytes = Failed, ReasonChangedDuringTrash, 0
	}
}

// sourceFactsHold looks again at the fact that made an item of a cleanup source
// fit, as the plan did: the account is an IMAP or Exchange account, the
// preference file is still broken, the app is still unsigned.
func sourceFactsHold(it scanner.Item, resolvedHome, resolvedPath string) bool {
	switch it.RuleID {
	case plan.RuleMailAttachments:
		return scanner.MailAccountOnServer(resolvedHome, resolvedPath)
	case plan.RuleBrokenPrefs:
		broken, known := scanner.PlistBroken(resolvedPath)
		return broken && known
	case plan.RuleLanguageFiles:
		return scanner.AppKeepsItsSignature(filepath.Dir(filepath.Dir(filepath.Dir(resolvedPath)))) == ""
	}
	return true
}
