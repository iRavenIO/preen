package engine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/apps"
	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/executor"
	"github.com/iRavenIO/preen/core/paths"
	"github.com/iRavenIO/preen/core/plan"
	"github.com/iRavenIO/preen/core/procs"
	"github.com/iRavenIO/preen/core/records"
	"github.com/iRavenIO/preen/core/root"
	"github.com/iRavenIO/preen/core/scanner"
	"github.com/iRavenIO/preen/core/wallclock"
)

// The root engine: the engine's scanner, planner
// and executor, built for the system's places, run as root, for one named
// person at a time. It is a separate type with a separate constructor. The
// person's Engine has no field, option or method that turns it into this one,
// and this one has no Trash mover, no recycler and no AppKit: its only way to
// remove is the root mover, which renames an item into the person's own Trash
// and gives it to them. It never deletes.
//
// Everything is for a Person that a constructor of package root made (FromSudo
// for the command line; the helper's own, from the peer's audit token, later).
// Each call names the person, who must be an administrator, and a session or a
// plan made for one person cannot be used by another. A dry run needs the same
// person as a real run, because it reads sizes and entries that only root can
// read.

// Errors of the root engine.
var (
	// ErrNotRoot means the engine does not run as root.
	ErrNotRoot = errors.New("engine: the root engine runs as root only")
	// ErrNotYours means the session, plan or move was made for another person.
	ErrNotYours = errors.New("engine: this belongs to another person")
	// ErrRootConfirmMismatch means a real run came without a confirmation of this
	// plan, or with the digest of another plan or of other items. The plan is
	// spent.
	ErrRootConfirmMismatch = errors.New("engine: the confirmation is not the one of this plan")
	// ErrUnknownMove means the move is not one that was made for the person.
	ErrUnknownMove = errors.New("engine: no such move for this person")
)

// maxRootRequestIDs is the most item ids one request of a root plan may name.
const maxRootRequestIDs = 2000

// RootConfirm is the caller's confirmation that it saw the plan it asks to run.
// It is not an authorization. Whether a caller may run anything at all is
// decided elsewhere: on the command line by sudo and the yes typed at a
// terminal; in the helper by who the client is and by the
// person being an administrator. What the confirmation does is tie one run to
// one plan as the person saw it: Digest is the one RootPlan.Digest gave (the
// SHA-256 over the accepted item ids with their recorded identities, in plan
// order), and a run whose accepted items give another digest is refused.
type RootConfirm struct {
	Digest string
}

// RootDigest is the digest of a plan's accepted items: SHA-256 over each item's
// id and recorded identity (device, inode, kind, creation time), in plan order,
// as lower-case hexadecimal. The same plan always gives the same digest, and a
// change of any accepted item, its identity or the order gives another.
func RootDigest(pl *plan.Plan) string {
	h := sha256.New()
	for _, a := range pl.Accepted {
		fmt.Fprintf(h, "%d:%s|%d|%d|%d|%d\n", len(a.Item.ID), a.Item.ID, a.Item.Identity.Dev, a.Item.Identity.Ino,
			a.Item.Identity.Type, a.Item.Identity.Birth.UnixNano())
	}
	return hex.EncodeToString(h.Sum(nil))
}

// rootSeams are the parts a test replaces. Zero values mean the real ones.
type rootSeams struct {
	cat   *catalogue.Catalogue
	store *records.Store
	now   func() time.Time
	// scanOwners and execOwners answer which programs of every user run.
	scanOwners func() (scanner.OwnerCheck, error)
	planOwners func() (scanner.OwnerCheck, error)
	execOwners func([]string) (bool, string, error)
	checker    func() (*paths.RootChecker, error)
	ownerOf    func(*unix.Stat_t) uint32
}

// RootEngine is safe for concurrent use. Build it with NewRoot.
type RootEngine struct {
	// version judges the oldest Preen of the malware data; "" takes any.
	version  string
	cat      *catalogue.Catalogue
	store    *records.Store
	scanner  *scanner.RootScanner
	sessions *scanner.Registry
	planner  *plan.Planner
	now      func() time.Time
	checker  func() (*paths.RootChecker, error)

	execOwners func([]string) (bool, string, error)
	planOwners func() (scanner.OwnerCheck, error)

	// planMu serialises Plan calls, each of which holds its own process snapshot.
	planMu     sync.Mutex
	snapOwners func([]string) (bool, string, error)
	snapName   func(string) string

	mu      sync.Mutex
	owners  map[string]uint32 // scan session id -> user id
	plans   map[string]*rootPlan
	movers  map[uint32]*root.Mover
	running bool // a run or a request that holds the root lock is going on

	// startup keeps the snapshots of the two system folders and makes the
	// changes of their rows (root.StartupKeeper).
	startup *root.StartupKeeper

	// protect holds the Protection scans and plans (rootprotect.go).
	protect *protectState
}

// dryItem is what the dry run said about one accepted item, kept with the plan.
type dryItem struct {
	state  executor.State
	reason string
	facts  *plan.RestoreFacts
}

func (d dryItem) equal(o dryItem) bool {
	if d.state != o.state || d.reason != o.reason || (d.facts == nil) != (o.facts == nil) {
		return false
	}
	return d.facts == nil || *d.facts == *o.facts
}

type rootPlan struct {
	person  uint32
	session string
	made    time.Time
	dry     map[string]dryItem
}

// NewRoot builds the root engine. It refuses when the engine does not run as
// root. It opens root's own log folder at its fixed place (root.OpenRootLog),
// loads the built-in catalogue, and settles the log of an engine that died
// (root.Reconcile). The person is not part of it: each call names one.
func NewRoot() (*RootEngine, error) { return newRootWith(rootSeams{}) }

// SetVersion sets the Preen version the root scan judges its data by. Call it
// before the first request.
func (e *RootEngine) SetVersion(v string) { e.version = v }

func newRootWith(s rootSeams) (*RootEngine, error) {
	if !root.IsRoot() {
		return nil, fmt.Errorf("%w: use sudo", ErrNotRoot)
	}
	rootHookSeams(&s)
	cat := s.cat
	if cat == nil {
		var err error
		if cat, err = catalogue.Default(); err != nil {
			return nil, fmt.Errorf("engine: catalogue: %w", err)
		}
	}
	store := s.store
	if store == nil {
		var err error
		if store, err = root.OpenRootLog(); err != nil {
			return nil, fmt.Errorf("engine: %w", err)
		}
	}
	if _, err := root.Reconcile(store); err != nil && !errors.Is(err, root.ErrBusy) {
		return nil, fmt.Errorf("engine: root's log: %w", err)
	}
	e := &RootEngine{cat: cat, store: store, sessions: &scanner.Registry{}, now: s.now, checker: s.checker,
		execOwners: s.execOwners, planOwners: s.planOwners,
		owners: map[string]uint32{}, plans: map[string]*rootPlan{}, movers: map[uint32]*root.Mover{}}
	keeper, kerr := root.NewStartupKeeper(store)
	if kerr != nil {
		return nil, fmt.Errorf("engine: %w", kerr)
	}
	e.startup = keeper
	if e.now == nil {
		e.now = time.Now
	}
	if e.checker == nil {
		e.checker = paths.NewRootChecker
	}
	if e.execOwners == nil {
		e.execOwners = rootRunning
	}
	if e.planOwners == nil {
		e.planOwners = rootOwners
	}
	scanOwners := s.scanOwners
	if scanOwners == nil {
		scanOwners = rootOwners
	}
	e.scanner = &scanner.RootScanner{Catalogue: cat, Now: e.now, Checker: e.checker,
		OwnerOf: s.ownerOf, Owners: scanOwners}
	pl, err := plan.New(plan.Deps{
		Sessions:   e.sessions,
		Ignored:    store.AllIgnored,
		Owners:     e.owners2,
		OwnerName:  e.ownerName,
		Now:        e.now,
		Entry:      cat.RootEntry,
		RootEngine: true,
		RootCheck: func(path string) paths.RootVerdict {
			c, err := e.checker()
			if err != nil || c == nil {
				return paths.RootVerdict{Reason: paths.RootReasonUnresolved}
			}
			return c.CheckAct(path)
		},
		IsRoot: func() bool { return true },
	})
	if err != nil {
		return nil, fmt.Errorf("engine: %w", err)
	}
	e.planner = pl
	return e, nil
}

// rootRunning answers which programs of every user run, from a fresh snapshot.
func rootRunning(owners []string) (bool, string, error) {
	snap, err := procs.SnapshotAll()
	if err != nil {
		return false, "", err
	}
	return procs.NewSet(snap).Running(owners)
}

// rootOwners takes one snapshot of the programs of every user and answers owner
// questions from it.
func rootOwners() (scanner.OwnerCheck, error) {
	snap, err := procs.SnapshotAll()
	if err != nil {
		return scanner.OwnerCheck{}, err
	}
	set := procs.NewSet(snap)
	return scanner.OwnerCheck{Running: set.Running, Name: set.Name, Background: set.IsBackground}, nil
}

// owners2 is the owner check of the planner: the snapshot Plan took.
func (e *RootEngine) owners2(o []string) (bool, string, error) {
	if e.snapOwners == nil {
		return false, "", errors.New("engine: no process snapshot")
	}
	return e.snapOwners(o)
}

func (e *RootEngine) ownerName(o string) string {
	if e.snapName == nil {
		return ""
	}
	return e.snapName(o)
}

// Catalogue returns the loaded catalogue.
func (e *RootEngine) Catalogue() *catalogue.Catalogue { return e.cat }

// Records returns root's log.
func (e *RootEngine) Records() *records.Store { return e.store }

// Modules lists the modules that have entries of scope root. With none, the
// built-in catalogue has no system entry yet (R5).
func (e *RootEngine) Modules() []string { return e.scanner.RootModules() }

// authorize is the check every call makes first: the engine is root, and the
// person was made by a constructor and is an administrator. It is the same for
// a dry run as for a real one.
func (e *RootEngine) authorize(p root.Person) error {
	if !root.IsRoot() {
		return ErrNotRoot
	}
	if !p.Valid() {
		return root.ErrNoPerson
	}
	ok, err := root.IsAdmin(p)
	if err != nil {
		return fmt.Errorf("%w: the group database could not be read: %v", root.ErrNotAdmin, err)
	}
	if !ok {
		return root.ErrNotAdmin
	}
	return nil
}

// moverFor is the root mover for the person: one per person, all sharing the
// system's lock of the one root run at a time.
func (e *RootEngine) moverFor(p root.Person) (*root.Mover, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if m, ok := e.movers[p.UID()]; ok {
		return m, nil
	}
	m, err := root.NewMoverFor(e.store, p)
	if err != nil {
		return nil, err
	}
	e.movers[p.UID()] = m
	return m, nil
}

// reserve marks the engine busy for one run or request that holds the lock of
// the root run. A second one at the same time is ErrBusy, before anything is
// looked at; the lock of the system, which the mover takes, is the second
// guard, and it also covers another process.
func (e *RootEngine) reserve() (release func(), err error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.running {
		return nil, ErrBusy
	}
	e.running = true
	return func() {
		e.mu.Lock()
		e.running = false
		e.mu.Unlock()
	}, nil
}

// Scan scans the named modules for the person: the entries of scope root only,
// through the root checker's CheckRead, with every item's owner checked against
// its entry's expected owners. The session is the person's: another person
// cannot plan from it.
func (e *RootEngine) Scan(ctx context.Context, p root.Person, modules []string, emit func(scanner.Item)) (*scanner.Session, error) {
	if err := e.authorize(p); err != nil {
		return nil, err
	}
	// The scan's rule for the owner of an item is the person's: the owners its
	// entry expects, or, for any, root, the accounts of the system and this
	// person, never another person's account.
	sc := *e.scanner
	sc.OwnerOK = func(expected []string, uid uint32) bool { return root.OwnerAllowed(expected, scanOwner(uid), p) }
	// An item of another person's account is never listed or measured.
	sc.PluginOwner = p.UID()
	sc.OtherPerson = func(uid uint32) bool { uid = scanOwner(uid); return uid >= 500 && uid != p.UID() }
	// The scan of the applications module is for this person: their home, user id
	// and every group they are in, never read from the process. Whether the person
	// can write an app's folder depends on all their groups (an administrator is in
	// the admin group only as a supplementary one). When the list cannot be read,
	// nothing is known about it and the module is left out of this scan: no app is
	// offered to the root route.
	groups, gerr := p.Groups()
	home, herr := paths.SystemPath(p.Home()) // the home as the file system has it
	if gerr != nil || herr != nil {
		modules = withoutModule(modules, "applications")
	} else {
		sc.Person = &apps.Subject{Home: home, UID: p.UID(), GIDs: groups}
	}
	sess, err := sc.Scan(ctx, modules, emit)
	if sess != nil {
		e.sessions.Add(sess)
		e.mu.Lock()
		e.owners[sess.ID()] = p.UID()
		e.mu.Unlock()
	}
	return sess, err
}

// Session returns a scan session the person made.
func (e *RootEngine) Session(p root.Person, id string) (*scanner.Session, error) {
	if err := e.authorize(p); err != nil {
		return nil, err
	}
	e.mu.Lock()
	uid, ok := e.owners[id]
	e.mu.Unlock()
	if !ok {
		return nil, plan.ErrUnknownSession
	}
	if uid != p.UID() {
		return nil, ErrNotYours
	}
	s, ok := e.sessions.Get(id)
	if !ok {
		return nil, plan.ErrUnknownSession
	}
	return s, nil
}

// RootPlan is a plan of the root engine, with its dry run.
type RootPlan struct {
	// Plan holds the accepted items, each with what the dry run said about Restore
	// (Accepted.Restore), and the rejected items, among them the ones the dry run
	// refused.
	Plan *plan.Plan
	// Dry is the lines of the dry run, in the order of the run.
	Dry []executor.Result
	// Items and Bytes are the figures the person is shown: the accepted items and
	// their size on disk. Digest is what the caller sends back in RootConfirm.
	Items   int
	Bytes   int64
	Digest  string
	Expires time.Time
}

// rootExecutor builds a root executor for the person: the root mover is its
// only way to move anything. log is where it writes the line of each item.
func (e *RootEngine) rootExecutor(m *root.Mover, log func(records.Record) error) (*executor.Executor, error) {
	return executor.New(executor.Deps{
		RootMover: m,
		Log:       log,
		Owners:    e.execOwners,
		Ignored:   e.store.AllIgnored,
		Now:       e.now,
		Entry:     e.cat.RootEntry,
	})
}

// Plan makes a plan from the items of a session the person made, with every
// check of the plan, the caps of 300 items and 64 GB (plan.ErrRootTooLarge), and
// then a dry run of it at once with the root executor: every check of the
// executor, nothing changed. The dry run is kept with the plan. An item the dry
// run refuses is moved to the rejected items. For each accepted item the plan
// says whether Restore will be available, how many entries and bytes, and
// whether extended attributes are not put back (plan.Accepted.Restore).
func (e *RootEngine) Plan(ctx context.Context, p root.Person, req plan.Request) (*RootPlan, error) {
	if err := e.authorize(p); err != nil {
		return nil, err
	}
	if _, err := e.Session(p, req.Session); err != nil {
		return nil, err
	}
	// A plan holds at most 300 items; a request that names far more is refused
	// before anything is looked at (the helper's protocol allows 2,000 ids).
	if len(req.Items) > maxRootRequestIDs {
		return nil, fmt.Errorf("%w (%d items named)", plan.ErrRootTooLarge, len(req.Items))
	}
	m, err := e.moverFor(p)
	if err != nil {
		return nil, err
	}
	e.planMu.Lock()
	oc, oerr := e.planOwners()
	check := oc.Running
	if oerr != nil || check == nil {
		if oerr == nil {
			oerr = errors.New("engine: no owner check")
		}
		check = func([]string) (bool, string, error) { return false, "", oerr }
	}
	e.snapOwners, e.snapName = check, oc.Name
	made, err := e.planner.Make(req)
	e.snapOwners, e.snapName = nil, nil
	e.planMu.Unlock()
	if err != nil {
		return nil, err
	}
	// The dry run, with the line of each item in root's log like any other run.
	x, err := e.rootExecutor(m, e.store.Append)
	if err != nil {
		return nil, err
	}
	var lines []executor.Result
	if _, err := x.Run(ctx, made, true, func(r executor.Result) { lines = append(lines, r) }); err != nil {
		return nil, fmt.Errorf("engine: the dry run of the plan: %w", err)
	}
	dry := map[string]dryItem{}
	for _, r := range lines {
		dry[r.ItemID] = dryItem{state: r.State, reason: r.Reason, facts: r.Restore}
	}
	settled, err := e.planner.Review(made.ID, func(a plan.Accepted) (*plan.RestoreFacts, *plan.Rejected) {
		d, ok := dry[a.Item.ID]
		if !ok || d.state != executor.Trashed {
			why, detail := d.reason, ""
			for _, r := range lines {
				if r.ItemID == a.Item.ID {
					detail = r.Detail
				}
			}
			if !ok {
				why, detail = "dry-run", "the dry run said nothing about it"
			}
			delete(dry, a.Item.ID)
			return nil, &plan.Rejected{ItemID: a.Item.ID, Path: a.Item.Path, Reason: plan.Reason(why), Detail: detail}
		}
		return d.facts, nil
	})
	if err != nil {
		return nil, err
	}
	e.mu.Lock()
	for id, old := range e.plans {
		// A plan that nobody ran is dead after its time; its record goes with it.
		if wallclock.Stale(e.now(), old.made, 2*plan.ScanTTL) {
			delete(e.plans, id)
		}
	}
	e.plans[settled.ID] = &rootPlan{person: p.UID(), session: req.Session, made: settled.Created, dry: dry}
	e.mu.Unlock()
	rp := &RootPlan{Plan: settled, Dry: lines, Expires: settled.Created.Add(plan.ScanTTL)}
	for _, a := range settled.Accepted {
		rp.Items++
		rp.Bytes += a.Item.SizeOnDisk
	}
	rp.Digest = RootDigest(settled)
	return rp, nil
}

// RootRun is what a run of a root plan reports: the summary, and every line in
// order, the items that were refused because they changed since the dry run
// included.
type RootRun struct {
	Summary executor.Summary
	Results []executor.Result
	// Changed counts the items skipped because their checks no longer said what
	// the dry run of the plan said.
	Changed int
}

// Execute runs a plan the person made, once: the plan is taken, so a second
// Execute of the same id fails, a dry run included. A real run needs the
// caller's confirmation (RootConfirm) of this plan's digest; a dry run needs none. Before
// anything is acted on, every item is checked again by a fresh dry run and
// compared with the dry run kept with the plan: an item whose checks now say
// something other than they did (another outcome, another answer about Restore)
// is skipped as changed and is not moved. Only one run or Restore goes on at a
// time: a second gets ErrBusy and the plan is not used up.
func (e *RootEngine) Execute(ctx context.Context, p root.Person, planID string, dryRun bool, conf *RootConfirm, emit func(executor.Result)) (RootRun, error) {
	if err := e.authorize(p); err != nil {
		return RootRun{}, err
	}
	e.mu.Lock()
	rec, ok := e.plans[planID]
	e.mu.Unlock()
	switch {
	case !ok:
		return RootRun{}, plan.ErrUnknownPlan
	case rec.person != p.UID():
		return RootRun{}, ErrNotYours
	}
	m, err := e.moverFor(p)
	if err != nil {
		return RootRun{}, err
	}
	release, err := e.reserve()
	if err != nil {
		return RootRun{}, err
	}
	defer release()
	pl, err := e.planner.Take(planID)
	if err != nil {
		return RootRun{}, err
	}
	e.mu.Lock()
	delete(e.plans, planID)
	e.mu.Unlock()
	// The plan is spent from here on, whatever the checks say.
	if !dryRun {
		if conf == nil || conf.Digest == "" || conf.Digest != RootDigest(pl) {
			return RootRun{}, fmt.Errorf("%w (the plan moves %d items)", ErrRootConfirmMismatch, len(pl.Accepted))
		}
	}
	var out RootRun
	collect := func(r executor.Result) {
		out.Results = append(out.Results, r)
		if emit != nil {
			emit(r)
		}
	}
	// The checks again, quietly: nothing is logged, and nothing is changed.
	quiet, err := e.rootExecutor(m, func(records.Record) error { return nil })
	if err != nil {
		return out, err
	}
	now := map[string]dryItem{}
	if _, err := quiet.Run(ctx, pl, true, func(r executor.Result) {
		now[r.ItemID] = dryItem{state: r.State, reason: r.Reason, facts: r.Restore}
	}); err != nil {
		return out, fmt.Errorf("engine: the checks before the run: %w", err)
	}
	kept := pl.Accepted[:0:0]
	for _, a := range pl.Accepted {
		was, seen := rec.dry[a.Item.ID]
		if seen && was.equal(now[a.Item.ID]) {
			kept = append(kept, a)
			continue
		}
		// The item is refused here, and the line of it is written like the others.
		res := executor.Result{ItemID: a.Item.ID, Path: a.Item.Path, RuleID: a.Item.RuleID, State: executor.Skipped,
			Reason: executor.ReasonChanged, DryRun: dryRun, Action: a.Action,
			Detail: "its checks now say something other than the dry run of the plan said"}
		if lerr := e.store.Append(records.Record{Time: e.now(), Session: a.Item.Session, Plan: pl.ID, Item: res.ItemID, Rule: res.RuleID,
			Path: res.Path, State: records.State(res.State), Reason: res.Reason, DryRun: dryRun, Detail: res.Detail}); lerr != nil {
			return out, fmt.Errorf("engine: log: %w", lerr)
		}
		out.Summary.Skipped++
		out.Changed++
		collect(res)
	}
	pl.Accepted = kept
	x, err := e.rootExecutor(m, e.store.Append)
	if err != nil {
		return out, err
	}
	sum, rerr := x.Run(ctx, pl, dryRun, collect)
	out.Summary.Deleted += sum.Deleted
	out.Summary.Trashed += sum.Trashed
	out.Summary.Skipped += sum.Skipped
	out.Summary.Failed += sum.Failed
	out.Summary.FreedBytes += sum.FreedBytes
	out.Summary.TrashedBytes += sum.TrashedBytes
	out.Summary.DryRun = dryRun
	if !dryRun {
		run := records.Run{Time: e.now(), Session: pl.Session, Plan: pl.ID, Deleted: out.Summary.Deleted, Trashed: out.Summary.Trashed,
			Skipped: out.Summary.Skipped, Failed: out.Summary.Failed, FreedBytes: out.Summary.FreedBytes, TrashedBytes: out.Summary.TrashedBytes}
		if lerr := e.store.AppendRun(run); lerr != nil && rerr == nil {
			rerr = fmt.Errorf("engine: log: %w", lerr)
		}
	}
	return out, rerr
}

// Moves lists what root moved into the person's Trash, from root's log, and
// what can be done with each: Restore, or finishing a hand-over that stopped.
func (e *RootEngine) Moves(p root.Person) ([]root.MoveInfo, error) {
	if err := e.authorize(p); err != nil {
		return nil, err
	}
	return root.ListMoves(e.store, p)
}

// Free empties the system's file cache with /usr/sbin/purge (root.FreeFor) for
// the person, who must be an administrator. It writes root's log like the other
// calls: an asked line and an outcome line that name the person, around the
// figures memory writes itself. It holds the lock of the one root run, so while
// a run, a Restore or a Finish goes on it is ErrBusy and nothing is run. A dry
// run runs nothing and says what would happen. The result's Free holds the
// figures around the command (nil when the command did not run).
func (e *RootEngine) Free(ctx context.Context, p root.Person, dryRun bool) (root.Result, error) {
	if err := e.authorize(p); err != nil {
		return root.Result{}, err
	}
	release, err := e.reserve()
	if err != nil {
		return root.Result{}, err
	}
	defer release()
	return root.FreeFor(ctx, e.store, p, root.Options{DryRun: dryRun})
}

// WifiForget forgets Wi-Fi networks (root.WifiForgetFor) for the person, who
// must be an administrator, under the lock of the one root run.
func (e *RootEngine) WifiForget(ctx context.Context, p root.Person, device string, names []string) (root.WifiResult, error) {
	if err := e.authorize(p); err != nil {
		return root.WifiResult{}, err
	}
	release, err := e.reserve()
	if err != nil {
		return root.WifiResult{}, err
	}
	defer release()
	return root.WifiForgetFor(ctx, e.store, p, device, names)
}

// MaintenanceRun runs a maintenance task (root.MaintenanceFor) for the person,
// who must be an administrator, under the lock of the one root run.
func (e *RootEngine) MaintenanceRun(ctx context.Context, p root.Person, task string) (root.MaintenanceResult, error) {
	if err := e.authorize(p); err != nil {
		return root.MaintenanceResult{}, err
	}
	release, err := e.reserve()
	if err != nil {
		return root.MaintenanceResult{}, err
	}
	defer release()
	return root.MaintenanceFor(ctx, e.store, p, task)
}

// SnapshotsDelete deletes local snapshots (root.SnapshotsDeleteFor) for the
// person, who must be an administrator, under the same lock.
func (e *RootEngine) SnapshotsDelete(ctx context.Context, p root.Person, dates []string) (root.SnapshotsResult, error) {
	if err := e.authorize(p); err != nil {
		return root.SnapshotsResult{}, err
	}
	release, err := e.reserve()
	if err != nil {
		return root.SnapshotsResult{}, err
	}
	defer release()
	return root.SnapshotsDeleteFor(ctx, e.store, p, dates)
}

// BTMReset resets macOS's background items list (root.BTMResetFor) for the
// person, who must be an administrator. It holds the lock of the one root run,
// so while a run, a Restore, a Finish or a change goes on it is ErrBusy and
// nothing runs. A dry run runs nothing and says what would run.
func (e *RootEngine) BTMReset(ctx context.Context, p root.Person, dryRun bool) (root.Result, error) {
	if err := e.authorize(p); err != nil {
		return root.Result{}, err
	}
	release, err := e.reserve()
	if err != nil {
		return root.Result{}, err
	}
	defer release()
	return root.BTMResetFor(ctx, e.store, p, root.Options{DryRun: dryRun})
}

// Prune drops the scan sessions, plans and records of who owns them that are
// past their time: a session that ended more than plan.ScanTTL ago (a running
// one is kept), a plan made more than plan.ScanTTL ago. Neither could be used
// any more: a plan is made only from a session that ended at most ScanTTL ago,
// and a plan is taken only within ScanTTL.
func (e *RootEngine) Prune() {
	now := e.now()
	old := func(t time.Time) bool { return wallclock.Stale(now, t, plan.ScanTTL) }
	gone := e.sessions.Prune(func(s *scanner.Session) bool {
		ended := s.EndedAt()
		return !ended.IsZero() && old(ended)
	})
	e.planner.Prune(now)
	e.mu.Lock()
	for _, id := range gone {
		delete(e.owners, id)
	}
	for id, rp := range e.plans {
		if old(rp.made) {
			delete(e.plans, id)
		}
	}
	e.pruneProtectLocked(now)
	e.mu.Unlock()
}

// StartupSnapshot reads /Library/LaunchDaemons and /Library/LaunchAgents for the
// person, who must be an administrator, and keeps the reading for them
// (root.StartupKeeper). It only reads, so it does not wait for a run.
func (e *RootEngine) StartupSnapshot(ctx context.Context, p root.Person) (root.StartupView, error) {
	if err := e.authorize(p); err != nil {
		return root.StartupView{}, err
	}
	return e.startup.Snapshot(ctx, p)
}

// StartupChange makes one change of a row of a snapshot of the person. It holds
// the lock of the one root run, as Restore does, so while a run goes on it is
// ErrBusy, and a run is busy while a change goes on. A dry run holds it too: it
// reads again what only root can read.
func (e *RootEngine) StartupChange(ctx context.Context, p root.Person, req root.StartupChangeRequest) (root.StartupResult, error) {
	if err := e.authorize(p); err != nil {
		return root.StartupResult{}, err
	}
	release, err := e.reserve()
	if err != nil {
		return root.StartupResult{}, err
	}
	defer release()
	return e.startup.Change(ctx, p, req)
}

// RestoreOptions say what is asked of Restore and Finish. A real one needs the
// caller's confirmation of this very move: Confirmed must be the id. Like
// RootConfirm it ties the request to what the caller saw; it is not an
// authorization.
type RestoreOptions struct {
	DryRun    bool
	Confirmed string
}

// Restore puts the move with this id (a root log line's id, never a path) back in
// its old place, as the root mover does. A dry Restore reads and hashes what is
// in the Trash as root, so it holds the lock like a real one: while another run
// goes on it is busy.
func (e *RootEngine) Restore(ctx context.Context, p root.Person, id string, o RestoreOptions) (root.Result, error) {
	return e.moveRequest(ctx, p, id, o, func(m *root.Mover) (root.Result, error) {
		return m.Restore(ctx, id, root.Options{DryRun: o.DryRun})
	})
}

// Finish completes the hand-over of a move that stopped after its rename into
// the Trash, as the root mover does (root.Mover.Finish).
func (e *RootEngine) Finish(ctx context.Context, p root.Person, id string, o RestoreOptions) (root.Result, error) {
	return e.moveRequest(ctx, p, id, o, func(m *root.Mover) (root.Result, error) {
		return m.Finish(ctx, id, root.Options{DryRun: o.DryRun})
	})
}

func (e *RootEngine) moveRequest(ctx context.Context, p root.Person, id string, o RestoreOptions, do func(*root.Mover) (root.Result, error)) (root.Result, error) {
	if err := e.authorize(p); err != nil {
		return root.Result{}, err
	}
	if !o.DryRun && o.Confirmed != id {
		return root.Result{}, fmt.Errorf("%w: a real run is confirmed by naming the move", ErrRootConfirmMismatch)
	}
	m, err := e.moverFor(p)
	if err != nil {
		return root.Result{}, err
	}
	release, err := e.reserve()
	if err != nil {
		return root.Result{}, err
	}
	defer release()
	return do(m)
}

// withoutModule returns the modules without the named one.
func withoutModule(modules []string, name string) []string {
	out := make([]string, 0, len(modules))
	for _, m := range modules {
		if m != name {
			out = append(out, m)
		}
	}
	return out
}
