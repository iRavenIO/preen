// Package plan turns a selection of scanned items into a plan: the items the
// engine is willing to remove and the items it refused, with reasons. It is
// a safety package: every doubt rejects the item, and a rejected item only
// means that less is cleaned. The planner reads the disk to
// look at items again; it never changes or removes anything.
package plan

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/iRavenIO/preen/core/apps"
	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/memory"
	"github.com/iRavenIO/preen/core/owner"
	"github.com/iRavenIO/preen/core/paths"
	"github.com/iRavenIO/preen/core/pkgdir"
	"github.com/iRavenIO/preen/core/procs"
	"github.com/iRavenIO/preen/core/scanner"
	"github.com/iRavenIO/preen/core/startup"
)

// ScanTTL is how long after a scan ended a plan may still be made from it.
const ScanTTL = 15 * time.Minute

// SimilarScanTTL takes the place of ScanTTL for a plan of similar photos from a
// scan that listed pictures: comparing thousands of them and choosing takes
// longer. The executor checks both sides of a group again before each move.
const SimilarScanTTL = 2 * time.Hour

// Whole-request refusals. No plan is made.
var (
	ErrUnknownSession  = errors.New("plan: unknown scan session")
	ErrScanNotFinished = errors.New("plan: a plan can be made only from a finished scan")
	ErrScanExpired     = errors.New("plan: the scan is too old to make a plan from")
	ErrEmpty           = errors.New("plan: no items named")
	ErrUnknownPlan     = errors.New("plan: unknown plan")
	ErrPlanUsed        = errors.New("plan: this plan was already taken")
	ErrPlanExpired     = errors.New("plan: the plan is too old to run")
)

// Action is how an accepted item will be removed.
type Action string

const (
	ActionDelete Action = "delete"
	ActionTrash  Action = "trash"
	// ActionRecycle moves an app bundle that the person cannot move alone by
	// asking the system to recycle it, which shows the system's own password
	// dialog. Only a bundle gets it, and only with the person's yes for that
	// item.
	ActionRecycle Action = "recycle"
	// ActionCommand removes through the command of the tool that owns the
	// data. The engine itself touches nothing.
	ActionCommand Action = "command"
	// ActionDeletePermanently deletes the item for good, through the same
	// handle based delete as ActionDelete. It exists only in a plan made for
	// RemovalDeletePermanently, and only for what PermanentAllowed names.
	ActionDeletePermanently Action = "delete-permanently"
)

// The caps of one plan of the root engine: at most this
// many items and this many bytes on disk. Beyond either the whole plan is
// refused, so that one wrong rule cannot move more than this in one click.
const (
	MaxRootItems       = 300
	MaxRootBytes int64 = 64 << 30
)

// ErrRootTooLarge is the refusal of a root plan above the caps.
var ErrRootTooLarge = errors.New("plan: too-large: one clean can move at most 300 items or 64 GB as administrator")

// RootNeverDeletes is the detail of an item that a root engine refuses because
// the only way out of a root engine is a move into the person's Trash.
const RootNeverDeletes = "the root engine only moves an item to your Trash; it never deletes, runs a command or asks the Finder"

// Reason is the code for why an item was rejected.
type Reason string

const (
	ReasonUnknownItem       Reason = "unknown-item"
	ReasonPartial           Reason = "partial"
	ReasonPolicy            Reason = "policy"
	ReasonProtected         Reason = "protected"
	ReasonIgnored           Reason = "ignored"
	ReasonOwnerRunning      Reason = "owner-running"
	ReasonOwnerUnknown      Reason = "owner-unknown"
	ReasonNeedsConfirmation Reason = "needs-confirmation"
	// ReasonNotInScope: the request limits the plan to some modules (Scope)
	// and the item's module is not one of them.
	ReasonNotInScope Reason = "not-in-scope"

	// Reasons of items of the applications module.
	//
	// ReasonShared: the part is claimed by several apps and not every one of
	// their bundles is in the plan. ReasonAppInstalled: a leftover whose app
	// is installed now. ReasonAppUnknown: Launch Services could not be asked
	// about a leftover's app, or the engine has no way to ask.
	ReasonShared       Reason = "shared"
	ReasonAppInstalled Reason = "app-installed"
	ReasonAppUnknown   Reason = "app-unknown"

	// Reasons of command items.
	ReasonLocateMismatch  Reason = "locate-mismatch"
	ReasonOwnerNotRunning Reason = "owner-not-running"
	ReasonToolMissing     Reason = "tool-missing"
	ReasonCommandMismatch Reason = "command-mismatch"
)

// Accepted is an item the plan will remove, and how.
type Accepted struct {
	Item   scanner.Item
	Action Action
	// NeedsQuit marks an item of an app in quit_apps that was accepted although
	// something of the app runs: the run quits the app before it touches the
	// item.
	NeedsQuit bool
	// Restore is what the root mover's dry run said about putting a root item
	// back after it moved. The root engine sets it
	// from the dry run it makes at plan time; it is nil for the person's items.
	// When it says Restore is available, the run moves the item only if that
	// still holds.
	Restore *RestoreFacts
	// Stays are, for an item that is a copy in a group of equal files, the copies
	// of its group that the plan leaves in place, with what the scan saw of each
	// when it was hashed. The executor looks at one of them again right before it
	// moves the item. It is set by the plan from the session, never by a client,
	// and is empty for every other item.
	Stays []StayCopy
	// PictureGroup is the group, from 1, of a picture of similar photos, and
	// Keeps the pictures of that group that stay. The executor looks at them
	// again right before it moves the picture. Zero and empty for other items.
	PictureGroup int
	Keeps        []StayCopy
	// QuitOwners are the bundle ids of the running owners the run quits before
	// this item. Empty for every other item.
	QuitOwners []string
	// Notes are the sentences the confirmation must state for this item.
	Notes []string
}

// RestoreFacts says, before the person's yes, whether Restore will be
// available for a root item, and the size it was judged by: how many entries
// the item holds (itself included) and the size of its files. Why says why
// Restore is not available; it is empty when it is.
type RestoreFacts struct {
	Available bool
	Entries   int
	Bytes     int64
	Why       string
	// Attributes says that the item has extended attributes, which Restore
	// does not put back: the confirmation says so.
	Attributes bool
}

// Rejected is an item the plan refused. Path is empty for an unknown id.
type Rejected struct {
	ItemID string
	Path   string
	Reason Reason
	Detail string
}

// Plan is the engine's answer to a selection.
type Plan struct {
	ID, Session string
	Created     time.Time
	// Removal is the choice the plan was made for. It cannot change after.
	Removal  Removal
	Accepted []Accepted
	Rejected []Rejected
	// QuitApps and SettingsApps are the app keys the request named, in request
	// order and once each; execute must restate both. Quits and Settings are
	// what the plan saw and will do for them (see QuitPlan and SettingsPlan).
	// All four are empty for a request that named none.
	QuitApps     []string
	SettingsApps []string
	Quits        []QuitPlan
	Settings     []SettingsPlan
	// Files is set when the plan holds items of the Files module: their totals
	// and whether the person's count is needed.
	// ConfirmedCount is the count the plan request carried.
	Files          *FilesPlan
	ConfirmedCount *int
	// RootApps says, per app that goes to root, what the plan says of it: the
	// bundle is "by administrator" and not in Accepted. Empty for
	// a request that named none.
	RootApps []RootAppPlan
	// BundlesRefused are the app keys of the bundles the request named and that
	// the plan did not accept, and did not send to root either: those apps stay
	// installed, so none of their parts is accepted. The
	// executor checks it again.
	BundlesRefused []string
	// QuitOwners is the request's quit_owners, cleaned. OwnerQuits are the apps
	// the run quits and opens again, with what waits on each.
	QuitOwners []string
	OwnerQuits []OwnerQuit
}

// Request names the items to plan. Confirmed holds the per-item
// confirmation for never-auto items.
type Request struct {
	Session   string
	Items     []string
	Confirmed map[string]bool
	// Removal is "trash" (or empty) or "delete-permanently". Anything else
	// refuses the whole request.
	Removal Removal
	// Scope, when not empty, limits the plan to items of the named modules. An
	// item of another module that every other check accepts is refused with
	// ReasonNotInScope. Empty means no limit.
	Scope []string
	// QuitApps are the app keys the person agreed to quit for an uninstall, and
	// SettingsApps those whose permissions and settings are handled with it.
	// Each key needs the app's bundle among Items, or the request is refused.
	QuitApps     []string
	SettingsApps []string
	// RootApps names the apps whose bundle and files under /Library the root
	// engine moves. For such an app this plan holds the quit, the home parts and
	// the settings step only. Each needs the app's bundle among Items, with the
	// path and identity named here, or the request is refused (see RootApp).
	RootApps []RootApp
	// RootRefused names the apps whose bundle the root side refused for this
	// plan. Every item of such an app (the bundle, its parts, the parts it shares)
	// is refused here with the reason the root side gave, so that nothing of it
	// goes the person's way (the Finder included).
	RootRefused []RootRefused
	// ConfirmedCount is the number of Files items the person typed or was shown
	// as removed. A plan that needs it (25 or more Files items, or 10 GB or more
	// on disk) cannot be run for real without the number of its accepted items.
	ConfirmedCount *int
	// QuitOwners are bundle ids of running owners the person agreed to have quit
	// for this clean; set by the window only.
	QuitOwners []string
	// Similar are the groups of a plan of similar photos, for a scan that listed
	// pictures. It stands alone: the engine takes its items from the groups.
	Similar []SimilarGroup
	// Shown is what the question said of each item of Folder sizes, by id.
	// An item that now holds more, changed since or syncs differently does not
	// go.
	Shown map[string]Shown
}

// Deps are what a Planner needs. A field that may be nil says so and what then
// happens; New refuses when a required one is missing.
type Deps struct {
	Sessions   *scanner.Registry
	Ignored    func() ([]string, error) // the ignore lists of all modules
	Owners     func(owners []string) (running bool, who string, err error)
	NewChecker func() (*paths.Checker, error)
	Now        func() time.Time
	// OwnerName, when set, gives the name to show for a running owner. It
	// only words the rejection and never decides anything.
	OwnerName func(owner string) string
	// OwnerApp gives the application of a bundle id that runs for this user from
	// an Applications folder; ok is false when none does.
	OwnerApp func(owner string) (OwnerApp, bool, error)
	// Entry looks up the catalogue entry of an item by rule id and is
	// required: New refuses a planner without it. Tool looks up a tool by id;
	// without it no command item is accepted.
	Entry func(ruleID string) (catalogue.Entry, bool)
	Tool  func(id string) (catalogue.Tool, bool)
	// Resolve vets a tool's binary and Locate asks the tool where its data
	// is. Nil means owner.Resolve and owner.Locate; tests replace them.
	Resolve func(catalogue.Tool) (owner.Binary, error)
	Locate  func(context.Context, catalogue.Tool) ([]string, error)
	// RunningInside says whether a process of the user runs from an
	// executable inside dir, and what it is called. AppKnown asks Launch
	// Services whether an app with the bundle id is installed. Both are used
	// only for items of the applications module and are optional for every
	// other module; an application item is refused when its seam is missing or
	// fails, never passed.
	RunningInside func(dir string) (who string, running bool, err error)
	AppKnown      func(id string) (known bool, err error)
	// InspectBundle looks at an app bundle through handles (apps.InspectBundle),
	// and EngineExe says which executable runs the engine, resolved. A bundle
	// item is refused when either is missing or fails.
	InspectBundle func(path string) (apps.BundleFacts, error)
	EngineExe     func() (string, error)
	// IsRoot says whether the engine runs as root. Nil means the real answer
	// (RunsAsRoot). An app bundle is refused when it does.
	IsRoot func() bool
	// RootEngine marks a planner built for the root engine. It is a fact of how
	// the planner is built, never of a request: such a planner turns nothing into
	// a delete, a permanent delete, a command or a Finder recycle. Every root
	// item goes to the person's Trash by the root mover, and nothing else.
	RootEngine bool
	// RootCheck is the root engine's path check, required with RootEngine: it
	// answers whether the root engine may act on a path (paths.RootChecker.CheckAct).
	// A root planner never uses NewChecker, which is the person's.
	RootCheck func(path string) paths.RootVerdict
	// Removable is the removability walk of a bundle that may be deleted
	// permanently. Nil means RemovableBundle; tests replace it. Any error
	// means the bundle keeps the Trash.
	Removable func(it scanner.Item) error

	// OpenBy says which of the person's processes have a Files item open (see
	// scanner.OpenLookup). It is asked once for a plan. Without it no Files item
	// is accepted: nobody can say that nothing has it open. PackageName says
	// whether the folder called name, at the full path full, is a package, an app
	// library or a virtual machine (package pkgdir: by its name, its package bit
	// or the system); a Files item inside one is refused. Nil skips that test,
	// which only repeats what the scan does.
	OpenBy      scanner.OpenLookup
	PackageName func(name, full string) bool
	// Names tells app libraries and virtual machines by name, for the second
	// look at an item of the tree of folder sizes. Without it none is accepted.
	Names pkgdir.Names

	// The seams of quit_apps and settings_apps. All are optional and fail
	// closed: without QuitSet an app in quit_apps is refused, without Jobs no
	// job is listed (and none is stopped), without Settings the permissions of
	// an app are listed as unreadable.
	//
	// QuitSet works out the running set of an app from a fresh process
	// snapshot (memory.RunningSet) and reads only. Programs lists the program
	// names of an app, nil meaning memory.ProgramsOf. ProtectedApp says whether
	// an id belongs to a protected app, nil meaning the catalogue; an error
	// there counts as protected. Jobs lists the jobs of the person's domain
	// tied to the app (startup.JobsOfApp over a startup snapshot). Settings
	// reads the permissions of one app (SettingsOf over a permissions snapshot).
	QuitSet      func(app memory.UninstallApp) (memory.QuitSet, error)
	Programs     func(app memory.UninstallApp) ([]string, error)
	ProtectedApp func(id string) bool
	Jobs         func(appID, appPath string) ([]startup.AppJob, error)
	Settings     func(q SettingsQuery) (SettingsFacts, error)
	// RootJobs reads, from launchd, the running program of each job of the
	// system domain in labels (the pid and the program's path). It is asked only
	// for an app of RootApps, with the labels the caller named for it, and lets
	// the running program of such a job pass the quit check. Nil,
	// or an error, passes nothing.
	RootJobs func(labels []string) ([]memory.RootJob, error)
}

// SnapshotOwners takes one process snapshot and returns an owner check over
// it, so that all items of one plan see the same process list.
func SnapshotOwners() (func(owners []string) (bool, string, error), error) {
	snap, err := procs.Snapshot()
	if err != nil {
		return nil, err
	}
	return procs.NewSet(snap).Running, nil
}

// source is the part of a scan session that Make reads. It is a seam for
// tests that need an item the scanner would never offer.
type source interface {
	State() scanner.State
	EndedAt() time.Time
	Item(id string) (scanner.Item, bool)
	ListedPictures() bool
}

// Planner makes plans and hands each out once. It is safe for concurrent use.
type Planner struct {
	d       Deps
	session func(id string) (source, bool)

	mu    sync.Mutex
	plans map[string]*stored
}

type stored struct {
	plan    *Plan
	taken   bool
	expired bool
}

// age is how long ago t was by the wall clock. Round(0) strips the monotonic
// reading, which stands still while the Mac sleeps.
func age(now, t time.Time) time.Duration { return now.Round(0).Sub(t.Round(0)) }

// expire says whether the plan is too old to run at now. A plan made in the
// future means the clock was set back. Once expired it stays expired.
func (s *stored) expire(now time.Time) bool {
	if a := age(now, s.plan.Created); a < 0 || a > ScanTTL {
		s.expired = true
	}
	return s.expired
}

// New returns a Planner. A missing dependency is an error.
func New(d Deps) (*Planner, error) {
	switch {
	case d.Sessions == nil:
		return nil, errors.New("plan: no session registry")
	case d.Ignored == nil:
		return nil, errors.New("plan: no ignore list reader")
	case d.Owners == nil:
		return nil, errors.New("plan: no owner check")
	case d.RootEngine && d.RootCheck == nil:
		return nil, errors.New("plan: no root path check")
	case d.NewChecker == nil && !d.RootEngine:
		return nil, errors.New("plan: no path checker constructor")
	case d.Now == nil:
		return nil, errors.New("plan: no clock")
	case d.Entry == nil:
		// Without the entry lookup the path rules of found build folders
		// could not be applied.
		return nil, errors.New("plan: no entry lookup")
	}
	p := &Planner{d: d, plans: map[string]*stored{}}
	p.session = func(id string) (source, bool) {
		s, ok := d.Sessions.Get(id)
		if !ok || s == nil {
			return nil, false
		}
		return s, true
	}
	return p, nil
}

func newID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

// Make checks the requested items and stores the resulting plan.
func (p *Planner) Make(req Request) (*Plan, error) {
	if len(req.Items) == 0 && len(req.Similar) == 0 {
		return nil, ErrEmpty
	}
	if len(req.Similar) > 0 && !req.alone() {
		return nil, errSimilarNotAlone
	}
	if len(req.Similar) > 0 && p.d.RootEngine {
		return nil, &SimilarError{"similar photos are never removed as root"}
	}
	if !req.Removal.Valid() {
		return nil, fmt.Errorf("%w: %q", ErrUnknownRemoval, string(req.Removal))
	}
	if req.Removal.Permanent() {
		isRoot := p.d.IsRoot
		if isRoot == nil {
			isRoot = RunsAsRoot
		}
		if p.d.RootEngine || isRoot() {
			return nil, ErrPermanentAsRoot
		}
	}
	sess, ok := p.session(req.Session)
	if !ok {
		return nil, ErrUnknownSession
	}
	// A root scan that ran out of time holds only items measured to their end
	// that can be picked; each is checked here as every other.
	if st := sess.State(); st != scanner.Finished && st != scanner.OutOfTime {
		return nil, fmt.Errorf("%w (scan is %s)", ErrScanNotFinished, st)
	}
	now := p.d.Now()
	ttl := ScanTTL
	if len(req.Similar) > 0 && sess.ListedPictures() {
		ttl = SimilarScanTTL
	}
	if old := age(now, sess.EndedAt()); old < 0 || old > ttl {
		return nil, fmt.Errorf("%w (ended %s ago, limit %s; a negative age means the clock went back)", ErrScanExpired, old.Round(time.Second), ttl)
	}

	// The pictures to remove of a request of similar photos are its items.
	var picks *similarPicks
	if len(req.Similar) > 0 {
		var serr error
		if picks, serr = resolveSimilar(sess, req.Similar); serr != nil {
			return nil, serr
		}
		req.Items = picks.remove
	}

	// Look each id up once, in request order.
	type found struct {
		id   string
		item scanner.Item
		ok   bool
	}
	var list []found
	seen := map[string]bool{}
	for _, id := range req.Items {
		if seen[id] {
			continue
		}
		seen[id] = true
		it, ok := sess.Item(id)
		list = append(list, found{id, it, ok})
	}

	// The quit and settings fields are checked against the items of the request
	// before anything is read from the Mac.
	var items []scanner.Item
	for _, f := range list {
		if f.ok {
			items = append(items, f.item)
		}
	}
	if n := filesCount(items); n > MaxFilesItems {
		return nil, fmt.Errorf("%w (%d named)", ErrFilesTooMany, n)
	}
	rs, err := p.newRootState(req, items)
	if err != nil {
		return nil, err
	}
	qs, err := p.newQuitState(req, items, rs)
	if err != nil {
		return nil, err
	}
	if qs != nil && len(qs.settings) > 0 {
		if l, ok := sess.(interface{ Items() []scanner.Item }); ok {
			qs.all = l.Items()
		}
	}
	qowners, err := p.checkQuitOwners(req, items)
	if err != nil {
		return nil, err
	}

	// Anything that cannot be read stops the whole plan.
	var checker *paths.Checker
	if p.d.RootEngine {
		// The root engine takes no quit, no settings and no count: it only moves
		// plain items of scope root into the person's Trash.
		if len(req.QuitApps) > 0 || len(req.SettingsApps) > 0 || req.ConfirmedCount != nil {
			return nil, errors.New("plan: a root plan takes no quits, settings or count")
		}
	} else {
		checker, err = p.d.NewChecker()
		if err != nil {
			return nil, fmt.Errorf("plan: path checker: %w", err)
		}
		if checker == nil {
			return nil, errors.New("plan: path checker: none returned")
		}
	}
	// Every module's list counts: an ignore is about a path, not a module.
	ignored, err := p.d.Ignored()
	if err != nil {
		return nil, fmt.Errorf("plan: ignore lists: %w", err)
	}

	id, err := newID()
	if err != nil {
		return nil, fmt.Errorf("plan: id: %w", err)
	}
	removal := req.Removal
	if removal == "" {
		removal = RemovalTrash
	}
	pl := &Plan{ID: id, Session: req.Session, Created: now, Removal: removal}
	st := &makeState{quit: qs, root: rs, asked: lowerSet(qowners)}
	if picks != nil {
		st.pictures = picks.group
	}
	if len(req.RootRefused) > 0 {
		st.refused = map[string]RootRefused{}
		for _, r := range req.RootRefused {
			if r.AppKey != "" && r.Reason != "" {
				st.refused[r.AppKey] = r
			}
		}
	}
	if filesCount(items) > 0 {
		h, herr := st.homeForms()
		if herr != nil {
			return nil, fmt.Errorf("plan: home folder: %w", herr)
		}
		st.files = p.filesLookup(items, h)
	}
	stops := appStops{}
	selected := map[string]bool{} // app keys of the bundles the request names
	for _, f := range list {
		if f.ok && IsBundle(f.item) && f.item.AppKey != "" {
			selected[f.item.AppKey] = true
		}
		if !f.ok {
			pl.Rejected = append(pl.Rejected, Rejected{ItemID: f.id, Reason: ReasonUnknownItem,
				Detail: "no such item in this scan"})
			continue
		}
		st.needsQuit = false
		st.quitOwners = nil
		act, rej := Action(""), st.refusedByRoot(f.item)
		if rej == nil && f.item.Node {
			rej = p.nodeLook(&f.item, removal, st, req.Shown)
		}
		if rej == nil {
			act, rej = p.check(f.item, checker, ignored, req.Confirmed[f.id], st)
		}
		needsQuit := st.needsQuit && rej == nil
		if rej == nil {
			// Last, so that every other refusal wins and keeps its order.
			rej = scopeRefusal(f.item, req.Scope)
		}
		if rej != nil {
			pl.Rejected = append(pl.Rejected, *rej)
			stops.note(f.item, *rej)
			continue
		}
		act = p.permanentAction(f.item, act, removal)
		if _, toRoot := st.goesToRoot(f.item); toRoot {
			act = ActionTrash // the root engine moves it; nothing here is deleted
		}
		a := Accepted{Item: f.item, Action: act, NeedsQuit: needsQuit, QuitOwners: st.quitOwners}
		if IsPlugin(f.item) {
			a.Notes = PluginNotes(f.item.Path)
		}
		if IsFileSet(f.item) && !IsPlugin(f.item) {
			a.Notes = setNotes(f.item)
		}
		if picks != nil {
			a.PictureGroup = picks.group[f.id]
			a.Keeps = picks.keeps[a.PictureGroup]
		}
		pl.Accepted = append(pl.Accepted, a)
	}
	stops.dropBundles(pl)
	if qs != nil {
		qs.resolveAll(pl)
		qs.dropRefused(pl)
	}
	dropShared(pl)
	if removal.Permanent() {
		partsFollowBundle(pl, selected)
	}
	dropOrphanQuits(pl)
	if p.d.RootEngine {
		// The apps of the whole Mac: a file of an app only with its app's bundle, and
		// the order of a root plan (per app: the bundle, then its files).
		keepOnlyWithTheirApp(pl)
		pl.Accepted = rootOrder(pl.Accepted)
	} else {
		pl.Accepted = RunOrder(pl.Accepted)
	}
	if qs != nil {
		qs.fill(pl)
	}
	st.moveRootBundles(pl)
	if !p.d.RootEngine {
		pl.refuseStayingApps(selected)
	}
	dropInsideSelected(pl)
	// The members of a group of equal files come from the session. A source that
	// cannot list them leaves no copy that is known to stay.
	homes, _ := st.homeForms() // on an error the plain paths are compared
	dropLastCopies(pl, func() []scanner.Item {
		if l, ok := sess.(interface{ Items() []scanner.Item }); ok {
			return l.Items()
		}
		return nil
	}, homes)
	pl.filesPlan(req)
	pl.QuitOwners = qowners
	p.fillOwnerQuits(pl, st)
	if p.d.RootEngine {
		if err := rootCaps(pl); err != nil {
			return nil, err
		}
	}

	p.mu.Lock()
	p.plans[pl.ID] = &stored{plan: clonePlan(pl)}
	p.mu.Unlock()
	return pl, nil
}

// check runs the per-item checks in order. The first failure wins.
func (p *Planner) check(it scanner.Item, c *paths.Checker, ignored []string, confirmed bool, st *makeState) (Action, *Rejected) {
	rej := func(r Reason, format string, args ...any) (Action, *Rejected) {
		return "", &Rejected{ItemID: it.ID, Path: it.Path, Reason: r, Detail: fmt.Sprintf(format, args...)}
	}
	// A set of files has its own way. It stands before every other,
	// so that no other rule is ever asked about such a set.
	if IsPlugin(it) {
		if p.d.RootEngine {
			return p.checkRootPlugin(it, ignored, confirmed)
		}
		return p.checkPlugin(it, ignored, confirmed, st)
	}
	if IsFileSet(it) {
		return p.checkSet(it, ignored, confirmed, st)
	}

	// The root planner has its own, short way (rootplan.go): none of
	// the person's checks below is reachable from it.
	if p.d.RootEngine {
		return p.checkRoot(it, ignored, confirmed)
	}

	// A picture of Similar photos goes only as part of a group that keeps one.
	if scanner.IsSimilarPhoto(it) && (st == nil || st.pictures[it.ID] == 0) {
		return rej(ReasonPolicy, "%s", SimilarNotRemovable)
	}

	if r, detail := sourceRefusal(it); r != "" {
		return rej(r, "%s", detail)
	}

	// A file of an app under /Library is never removed by this program: the
	// plan refuses it before any other check and names the command that does.
	if KindGuard(it) == "" && IsSystem(it) {
		return rej(ReasonNeedsAdmin, "%s", systemRefusal(it))
	}

	// A command item that is partial could not be read in full, but the tool
	// removes it by its own index; every other item keeps the rule.
	if it.Partial && it.Remove != catalogue.RemoveCommand {
		return rej(ReasonPartial, "part of the item could not be read")
	}

	var act Action
	switch it.Remove {
	case catalogue.RemoveDelete:
		act = ActionDelete
	case catalogue.RemoveTrash:
		act = ActionTrash
	case catalogue.RemoveCommand:
		act = ActionCommand
	default:
		return rej(ReasonPolicy, "unknown remove method %q", it.Remove)
	}
	// An item of Files goes to the Trash and nowhere else, whatever else holds.
	if IsFilesItem(it) {
		if why := filesPolicy(it, act); why != "" {
			return rej(ReasonPolicy, "%s", why)
		}
	}
	switch {
	case act == ActionDelete && it.Risk != catalogue.RiskSafe && it.Group != catalogue.GroupTrash:
		return rej(ReasonPolicy, "delete is not allowed for risk %q in group %q", it.Risk, it.Group)
	case it.Risk == catalogue.RiskNeverAuto && act != ActionTrash && act != ActionCommand:
		return rej(ReasonPolicy, "a never-auto item must go to the Trash or be removed by its tool")
	case it.Risk != catalogue.RiskSafe && it.Risk != catalogue.RiskReview && it.Risk != catalogue.RiskNeverAuto:
		return rej(ReasonPolicy, "unknown risk %q", it.Risk)
	}

	// An item of the applications module only ever goes to the Trash, and no
	// item claims to be a kind it may not be.
	if why := KindGuard(it); why != "" {
		return rej(ReasonPolicy, "%s", why)
	}
	if IsAppItem(it) {
		if why := AppPolicy(it, act); why != "" {
			return rej(ReasonPolicy, "%s", why)
		}
	}

	var ent catalogue.Entry
	var tool catalogue.Tool
	switch {
	case IsBundle(it) && st != nil && func() bool { _, ok := st.goesToRoot(it); return ok }():
		// The root engine moves this bundle: this engine only checks that it is not
		// a bundle that is never moved.
		if r, detail := p.rootBundleChecks(it); r != "" {
			return rej(r, "%s", detail)
		}
	case IsBundle(it):
		// A bundle may lie outside the home, so the general check, which
		// refuses everything there, is replaced by the bundle's own.
		r, detail, viaFinder := p.bundleChecks(it)
		if r != "" {
			return rej(r, "%s", detail)
		}
		if viaFinder {
			act = ActionRecycle
			if why := AppPolicy(it, act); why != "" {
				return rej(ReasonPolicy, "%s", why)
			}
		}
	case IsPreference(it):
		// One preference file is allowed inside a folder the general check
		// protects as a whole.
		if r, detail := p.preferenceChecks(it, st); r != "" {
			return rej(r, "%s", detail)
		}
	case IsSource(it):
		if r, detail := p.sourceChecks(it, st); r != "" {
			return rej(r, "%s", detail)
		}
	case act == ActionCommand:
		if it.ToolRefuses {
			return rej(ReasonPolicy, "the tool says it cannot remove this")
		}
		var why string
		if ent, tool, why = Lookup(p.d.Entry, p.d.Tool, it); why != "" {
			return rej(ReasonPolicy, "%s", why)
		}
		h, err := st.homeForms()
		if err != nil {
			return rej(ReasonProtected, "home folder: %v", err)
		}
		if _, why := CommandPath(c, ent, it.Path, h); why != "" {
			return rej(ReasonProtected, "%s", why)
		}
	default:
		if v := c.Check(it.Path); !v.Allowed {
			return rej(ReasonProtected, "%s (%s)", v.Reason, v.Protected)
		}
	}

	// A build folder found by searching must pass the path rules of its entry
	// again, so that a path the scanner should not have offered is refused here.
	if p.d.Entry != nil {
		if fe, ok := p.d.Entry(it.RuleID); ok && fe.Found != nil {
			h, err := st.homeForms()
			if err != nil {
				return rej(ReasonProtected, "home folder: %v", err)
			}
			var rel []string
			for _, home := range []string{h.Plain, h.Resolved} {
				if len(it.Path) > len(home)+1 && it.Path[:len(home)+1] == home+"/" {
					rel = strings.Split(it.Path[len(home)+1:], "/")
					break
				}
			}
			if rel == nil || filepath.Clean(it.Path) != it.Path || !catalogue.FoundPathOK(rel) {
				return rej(ReasonProtected, "a project build folder is never in an app, a package folder, Library, Applications or a tool's hidden folder")
			}
		}
	}

	if ig, rel, hit := IgnoredBy(it.Path, ignored); hit {
		switch rel {
		case paths.Equal:
			return rej(ReasonIgnored, "the path is on the ignore list: %s", ig)
		case paths.Inside:
			return rej(ReasonIgnored, "the item is inside the ignored path %s", ig)
		default:
			return rej(ReasonIgnored, "the item contains the ignored path %s", ig)
		}
	}

	// Items of Files: not offered elsewhere, not changed lately, not open.
	if IsFilesItem(it) {
		if r, detail := p.filesChecks(it, st, st.files); r != "" {
			return rej(r, "%s", detail)
		}
	}

	// A command that needs its owner (the Ollama server) is the other way
	// round: the owner must run.
	needsRunning := act == ActionCommand && ent.NeedsRunning
	if needsRunning && len(it.Owners) == 0 {
		return rej(ReasonPolicy, "the command needs its owner to run, and the item names none")
	}
	// An item with no owners has nothing to ask about. For an item of an app that
	// the person agreed to quit, the owners that are the app's own are asked
	// apart: what runs for them may be quit; every other owner is checked as
	// before.
	owners := it.Owners
	var covered []string
	qa := st.quitFor(it)
	if qa != nil {
		owners, covered = qa.split(it.Owners)
	}
	runningRej := func(who string) (Action, *Rejected) {
		if p.d.OwnerName != nil {
			if name := p.d.OwnerName(who); name != "" {
				return rej(ReasonOwnerRunning, "quit %s to clean (%s is running)", name, who)
			}
		}
		return rej(ReasonOwnerRunning, "%s is running", who)
	}
	if len(owners) > 0 {
		running, who, err := p.d.Owners(owners)
		switch {
		case err != nil:
			return rej(ReasonOwnerUnknown, "could not tell whether the owners run: %v", err)
		case needsRunning && !running:
			name := it.Owners[0]
			if p.d.OwnerName != nil {
				if n := p.d.OwnerName(name); n != "" {
					name = n
				}
			}
			return rej(ReasonOwnerNotRunning, "start %s to remove it", name)
		case needsRunning:
		case running:
			if IsBundle(it) {
				return runningRej(who)
			}
			q, ok := p.quittableOwners(owners, st)
			if !ok {
				return runningRej(who)
			}
			st.quitOwners = q
		}
	}
	if len(covered) > 0 {
		running, who, err := p.d.Owners(covered)
		switch {
		case err != nil:
			return rej(ReasonOwnerUnknown, "could not tell whether the owners run: %v", err)
		case running:
			r, detail, ok := qa.accept(p)
			switch {
			case ok:
				st.needsQuit = true
			case r != "":
				return rej(r, "%s", detail)
			default:
				return runningRej(who)
			}
		}
	}

	// Parts of apps and leftovers: what runs from inside the item, and for a
	// leftover whether its app has been installed since the scan.
	if IsAppItem(it) {
		if r, detail := p.appChecks(it, st, qa); r != "" {
			return rej(r, "%s", detail)
		}
	}

	if act == ActionCommand {
		if r, detail := p.commandChecks(it, ent, tool, st); r != "" {
			return rej(r, "%s", detail)
		}
	}

	// A bundle that goes through the Finder needs its own yes whatever its
	// risk, because the system will ask for a password.
	if act == ActionRecycle && !confirmed {
		return rej(ReasonNeedsConfirmation, "moving this app asks for an administrator password; confirm it on its own")
	}
	if it.Risk == catalogue.RiskNeverAuto && !confirmed {
		return rej(ReasonNeedsConfirmation, "this item needs to be confirmed on its own")
	}
	return act, nil
}

// Take hands a plan out for execution. The first call gets the plan, every
// later call gets ErrPlanUsed, so a plan runs at most once.
func (p *Planner) Take(planID string) (*Plan, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	s, ok := p.plans[planID]
	if !ok {
		return nil, ErrUnknownPlan
	}
	if s.taken {
		return nil, ErrPlanUsed
	}
	// It stays in the store, untaken and dead.
	if s.expire(p.d.Now()) {
		return nil, ErrPlanExpired
	}
	s.taken = true
	return clonePlan(s.plan), nil
}

// Modules reports the modules of the accepted items of a stored plan,
// without taking it.
func (p *Planner) Modules(planID string) ([]string, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	s, ok := p.plans[planID]
	if !ok {
		return nil, false
	}
	seen := map[string]bool{}
	var out []string
	for _, a := range s.plan.Accepted {
		if !seen[a.Item.Module] {
			seen[a.Item.Module] = true
			out = append(out, a.Item.Module)
		}
	}
	return out, true
}

func clonePlan(p *Plan) *Plan {
	c := *p
	c.Accepted = make([]Accepted, len(p.Accepted))
	for i, a := range p.Accepted {
		a.Item.Owners = append([]string(nil), a.Item.Owners...)
		if a.Restore != nil {
			r := *a.Restore
			a.Restore = &r
		}
		a.Item.AppKeys = append([]string(nil), a.Item.AppKeys...)
		a.Stays = append([]StayCopy(nil), a.Stays...)
		a.Keeps = append([]StayCopy(nil), a.Keeps...)
		a.QuitOwners = append([]string(nil), a.QuitOwners...)
		a.Notes = append([]string(nil), a.Notes...)
		a.Item.Members = append([]scanner.Member(nil), a.Item.Members...)
		a.Item.Stops = append([]string(nil), a.Item.Stops...)
		if a.Item.Command != nil {
			a.Item.Command = append([]string{}, a.Item.Command...)
		}
		c.Accepted[i] = a
	}
	c.Rejected = append([]Rejected(nil), p.Rejected...)
	if p.Files != nil {
		f := *p.Files
		c.Files = &f
	}
	if p.ConfirmedCount != nil {
		n := *p.ConfirmedCount
		c.ConfirmedCount = &n
	}
	c.BundlesRefused = append([]string(nil), p.BundlesRefused...)
	cloneQuit(&c, p)
	cloneRoot(&c, p)
	return &c
}

// Prune drops every stored plan made more than ScanTTL before now, or after
// now (a clock that went back), and returns how many it dropped. Such a plan
// could not be taken any more.
func (p *Planner) Prune(now time.Time) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	n := 0
	for id, s := range p.plans {
		if a := age(now, s.plan.Created); a < 0 || a > ScanTTL {
			delete(p.plans, id)
			n++
		}
	}
	return n
}
