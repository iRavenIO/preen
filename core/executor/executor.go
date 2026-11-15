// Package executor runs a plan. It is the code that removes things, so
// every doubt ends an item as skipped or failed. An item is removed only
// through the handle of its parent folder, never by a path string below it,
// and only if it is still the object the scan saw.
package executor

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"gitlab.com/koushamad/preen/core/apps"
	"gitlab.com/koushamad/preen/core/catalogue"
	"gitlab.com/koushamad/preen/core/fsx"
	"gitlab.com/koushamad/preen/core/owner"
	"gitlab.com/koushamad/preen/core/paths"
	"gitlab.com/koushamad/preen/core/plan"
	"gitlab.com/koushamad/preen/core/records"
	"gitlab.com/koushamad/preen/core/scanner"
	"gitlab.com/koushamad/preen/core/trash"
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
	ReasonRemoveFailed       = "remove-failed"
	// ReasonAppInstalled and ReasonAppUnknown end a leftover whose app is
	// installed now, or whose app Launch Services could not be asked about.
	// ReasonAppIncomplete ends a bundle when a part of its app did not go.
	ReasonAppInstalled  = "app-installed"
	ReasonAppUnknown    = "app-unknown"
	ReasonAppIncomplete = "app-incomplete"
	// Reasons of bundles. They are the plan's, word for word, so that a
	// person sees one name for one cause: ReasonProtected, ReasonChanged and
	// ReasonOtherDevice above are used too.
	ReasonNeedsAdmin      = "needs-admin"
	ReasonSystemExtension = "system-extension"
	ReasonNoID            = "no-id"
	ReasonBundleUnknown   = "bundle-unknown"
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

	// Fields of command items; empty for the others. Binary is the resolved
	// path that ran (or would run), Args the argument list, Exit the exit
	// status (-1 when signalled; nil when nothing ran), Stderr the end of its
	// stderr and Detail a plain word on why it failed.
	Binary string
	Args   []string
	Exit   *int
	Stderr string
	Detail string
}

// Summary totals a run. In a dry run the counts and bytes are those the
// run would have had, and DryRun is set.
type Summary struct {
	Deleted, Trashed, Skipped, Failed int
	FreedBytes, TrashedBytes          int64
	DryRun                            bool
}

// Deps are what an Executor needs. Every field is required.
type Deps struct {
	Trash trash.Mover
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
}

// Executor runs plans. It holds no state between runs.
type Executor struct{ d Deps }

// New returns an Executor. A missing dependency is an error.
func New(d Deps) (*Executor, error) {
	switch {
	case d.Trash == nil:
		return nil, errors.New("executor: no Trash mover")
	case d.Log == nil:
		return nil, errors.New("executor: no log")
	case d.Owners == nil:
		return nil, errors.New("executor: no owner check")
	case d.Ignored == nil:
		return nil, errors.New("executor: no ignore list reader")
	case d.NewChecker == nil:
		return nil, errors.New("executor: no path checker constructor")
	case d.Now == nil:
		return nil, errors.New("executor: no clock")
	}
	return &Executor{d: d}, nil
}

// beforeRemove is called by tests only, after every check of an item has
// passed and before anything is removed. It is nil in normal use.
var beforeRemove func(path string)

// parentDevice says which device the parent folder is on. Tests replace it
// to stand in for a mount point, which a test cannot make.
var parentDevice = func(parent fsx.Identity) uint64 { return parent.Dev }

// run is the state of one Run.
type run struct {
	e       *Executor
	plain   string // the home folder as the scan wrote item paths
	home    string // the home folder with links resolved
	checker *paths.Checker
	ignored []string
	dryRun  bool
	// incomplete holds the app keys of apps with a part that did not go, so
	// that their bundle is left in place.
	incomplete map[string]bool
	// planID names the plan in the lines the run writes itself.
	planID string
	// logErr is set when an asked line could not be written. The run stops at
	// once, as for a failed outcome line.
	logErr error
}

// Run executes the accepted items of p in order. A cancelled ctx stops the
// run after the current item: the rest are skipped as "cancelled". One failed
// item never stops the others. Every result is logged before the next item
// starts and then passed to emit (which may be nil). If the log fails the run
// stops, the remaining items are skipped as "log-failed" and the error is
// returned: an unlogged removal must not go on.
func (e *Executor) Run(ctx context.Context, p *plan.Plan, dryRun bool, emit func(Result)) (Summary, error) {
	sum := Summary{DryRun: dryRun}
	if p == nil {
		return sum, errors.New("executor: no plan")
	}
	plain, err := paths.Expand("~")
	if err != nil {
		return sum, fmt.Errorf("executor: home folder: %w", err)
	}
	home, err := filepath.EvalSymlinks(plain)
	if err != nil {
		return sum, fmt.Errorf("executor: home folder: %w", err)
	}
	checker, err := e.d.NewChecker()
	if err != nil {
		return sum, fmt.Errorf("executor: path checker: %w", err)
	}
	if checker == nil {
		return sum, errors.New("executor: path checker: none returned")
	}
	ignored, err := e.d.Ignored()
	if err != nil {
		return sum, fmt.Errorf("executor: ignore lists: %w", err)
	}
	r := &run{ignored: ignored, e: e, plain: plain, home: home, checker: checker, dryRun: dryRun, planID: p.ID}

	var logErr error
	for _, a := range plan.RunOrder(p.Accepted) {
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
		sum.add(res)
		r.noteApp(a.Item, res)
		if logErr == nil {
			rec := records.Record{
				Time: e.d.Now(), Session: a.Item.Session, Plan: p.ID, Item: res.ItemID,
				Rule: res.RuleID, Path: res.Path, State: records.State(res.State),
				Reason: res.Reason, Bytes: res.Bytes, DryRun: res.DryRun, TrashedTo: res.TrashedTo,
				Binary: res.Binary, Args: res.Args, Exit: res.Exit, Stderr: res.Stderr, Detail: res.Detail,
			}
			if err := e.d.Log(rec); err != nil {
				logErr = fmt.Errorf("executor: log: %w", err)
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

func (r *run) skip(it scanner.Item, reason string) Result { return r.result(it, Skipped, reason) }
func (r *run) fail(it scanner.Item, reason string) Result { return r.result(it, Failed, reason) }

// item runs the checks and the removal for one accepted item.
func (r *run) item(ctx context.Context, a plan.Accepted) Result {
	it := a.Item
	// No item claims to be a kind it may not be (a bundle under another rule,
	// a preference file that is not a part or a leftover).
	if plan.KindGuard(it) != "" {
		return r.fail(it, ReasonPolicy)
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
		// A part that several apps share goes only when none of its apps has a
		// part that did not go: once it is in the Trash the other app is hurt.
		if plan.IsShared(it) {
			for _, k := range it.AppKeys {
				if r.incomplete[k] {
					return r.skip(it, ReasonAppIncomplete)
				}
			}
		}
		if plan.IsBundle(it) {
			switch {
			case it.AppKey == "":
				return r.fail(it, ReasonPolicy)
			case r.incomplete[it.AppKey]:
				return r.skip(it, ReasonAppIncomplete)
			}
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
	var resolved string
	if bundle {
		if filepath.Clean(it.Path) != it.Path || !paths.CheckBundle(it.Path).Allowed {
			return r.skip(it, ReasonProtected)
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
	case bundle:
		// CheckBundle above allowed the path, which includes its parent.
	case pref:
		// The one file allowed inside a protected folder: the path is checked by
		// the preference check, and the parent must be exactly the resolved
		// home's Library/Preferences.
		if !paths.CheckPreference(it.Path).Allowed ||
			plan.PreferenceShape(it, plan.Homes{Plain: r.plain, Resolved: r.home}) != "" ||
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
		case running:
			return r.skip(it, ReasonOwnerRunning)
		}
	}

	// Policy again, in case the plan was altered.
	switch a.Action {
	case plan.ActionDelete:
		if it.Risk != catalogue.RiskSafe && it.Group != catalogue.GroupTrash || it.Risk == catalogue.RiskNeverAuto {
			return r.fail(it, ReasonPolicy)
		}
	case plan.ActionTrash:
		if it.Risk != catalogue.RiskSafe && it.Risk != catalogue.RiskReview && it.Risk != catalogue.RiskNeverAuto {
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

	// Parts of apps and leftovers: asked again, and fresh, right before the
	// removal. The answers can be up to one log write old when the item is
	// removed: for a delete, the synced write of the asked line is the one
	// slow thing between this check and RemoveItem, which checks identity,
	// device and protected names again itself. A Trash move opens the parent
	// and checks the identity once more.
	if plan.IsAppItem(it) {
		if reason := r.appRecheck(it, resolved); reason != "" {
			return r.skip(it, reason)
		}
	}

	// The last look at what is about to move, after the slow questions: a bundle
	// or a preference file must still pass the check of its own kind.
	if bundle && !paths.CheckBundle(it.Path).Allowed || pref && !paths.CheckPreference(it.Path).Allowed {
		return r.skip(it, ReasonProtected)
	}

	// What a bundle is, looked at again through handles: its id, owner, folder,
	// daemon and extension folders, device and identity. It comes after the
	// slow questions, so nothing slow sits between this look and the move.
	if bundle {
		if reason := r.bundleRecheck(it, a.Action); reason != "" {
			return r.skip(it, reason)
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
		return res
	}

	if beforeRemove != nil {
		beforeRemove(it.Path)
	}
	if a.Action == plan.ActionDelete {
		// The line goes down before the delete, so that an engine that stops
		// during it leaves a trace. If it cannot be written nothing is deleted.
		if err := r.asked(a); err != nil {
			r.logErr = fmt.Errorf("executor: log: %w", err)
			return r.skip(it, ReasonLogFailed)
		}
		return r.remove(ctx, dir, name, it)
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
// verified included, keeps the bundle of its app in place.
func (r *run) noteApp(it scanner.Item, res Result) {
	if !plan.IsAppItem(it) {
		return
	}
	done := res.State == Trashed && res.Reason == "" ||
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

func (r *run) remove(ctx context.Context, dir *fsx.Dir, name string, it scanner.Item) Result {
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
	return res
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
		return r.fail(it, ReasonTrashFailed)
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
