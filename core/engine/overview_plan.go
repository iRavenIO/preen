package engine

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/iRavenIO/preen/core/executor"
	"github.com/iRavenIO/preen/core/overview"
	"github.com/iRavenIO/preen/core/plan"
	"github.com/iRavenIO/preen/core/startup"
	"github.com/iRavenIO/preen/core/wallclock"
)

// Errors of the Overview's one plan.
var (
	// ErrNotOverviewSession means the session was not made by an Overview, or
	// the Overview did not finish.
	ErrNotOverviewSession = errors.New("engine: this scan was not made by the Overview")
	// ErrStartupSnapshot means the startup rows name another list than the one
	// the Overview took.
	ErrStartupSnapshot = errors.New("engine: the startup rows are from another list than the Overview's")
	// ErrStartupCount means the number of rows the person was shown is not the
	// number of rows named, or not the number the plan holds.
	ErrStartupCount = errors.New("engine: the number of startup rows is not the number the person confirmed")
	// ErrOverviewRemoval means the Overview was asked for a removal other than
	// the Trash: its one plan does not delete permanently.
	ErrOverviewRemoval = errors.New("engine: the Overview's plan always uses the Trash")
)

// Reasons a startup row is left out of the Overview's plan.
const (
	StartupUnknownRow   = "unknown-row"
	StartupNotBroken    = "not-broken"
	StartupNotRemovable = "not-removable"
)

// OverviewStartup names the broken startup rows the person ticked. The engine
// takes none of it on trust: each row must be one the summary of this very
// snapshot marks removable.
type OverviewStartup struct {
	Snapshot string
	Rows     []string
	// Count is the number of rows the person was shown. A different number of
	// Rows refuses the whole request.
	Count int
}

// OverviewPlanRequest asks for the Overview's one plan: the selected storage
// items and the broken startup rows.
type OverviewPlanRequest struct {
	Session   string
	Items     []string
	Confirmed map[string]bool
	Startup   *OverviewStartup
	// Removal is "trash" or empty. Anything else is ErrOverviewRemoval.
	Removal plan.Removal
	// QuitOwners are the bundle ids of running owners the person agreed to have
	// quit for the storage part (quit, clean, reopen design).
	QuitOwners []string
}

// StartupRowRef is a startup row of a plan.
type StartupRowRef struct {
	Snapshot string
	Row      string
	Label    string
	// Name is what the Startup list shows as the item's name: its app's name,
	// or the label when no app is tied to it. Program is the program it runs, as
	// the list shows it, never its arguments or environment.
	Name    string
	Program string
}

// StartupRefusal is a startup row the plan left out.
type StartupRefusal struct {
	Row    string
	Reason string
	Detail string
}

// OverviewPlan is the Overview's plan: the storage plan, which may be nil when
// no item was named, and the startup rows it accepted and refused.
type OverviewPlan struct {
	ID string
	// ExpiresIn is how long the plan can still be run, from the moment it was
	// made: the scan limit, or less when its startup list is kept for a shorter
	// time.
	ExpiresIn time.Duration
	Storage   *plan.Plan
	Startup   []StartupRowRef
	Refused   []StartupRefusal
}

// overviewPlan is the stored form.
type overviewPlan struct {
	id      string
	storage string // id of the storage plan in the planner, "" when none
	rows    []StartupRowRef
	created time.Time
	expires time.Time // the plan is refused as expired after this time
	taken   bool
}

// PlanOverview makes the Overview's one plan. The storage part goes through
// the ordinary planner with the scope of the four storage modules, so every
// check and refusal of a plan holds, and an item of Applications, Files or
// anything else is refused. The startup part takes only rows that the summary
// of the Overview's own startup snapshot marks removable: that is worked out
// again here from the snapshot, and nothing the request says about a row
// counts. Nothing is changed.
func (e *Engine) PlanOverview(req OverviewPlanRequest) (*OverviewPlan, error) {
	if req.Removal != "" && req.Removal != plan.RemovalTrash {
		return nil, ErrOverviewRemoval
	}
	var rows []string
	if req.Startup != nil {
		if req.Startup.Count != len(req.Startup.Rows) {
			return nil, fmt.Errorf("%w (%d named, %d confirmed)", ErrStartupCount, len(req.Startup.Rows), req.Startup.Count)
		}
		rows = req.Startup.Rows
	}
	if len(req.Items) == 0 && len(rows) == 0 {
		return nil, plan.ErrEmpty
	}
	// The same checks decide whether an Overview may carry parts of a session
	// (overviewBase).
	// An unknown session is refused before the prune, as it always was.
	_, ovs, err := e.overviewBase(req.Session)
	if !errors.Is(err, plan.ErrUnknownSession) {
		e.pruneOverview()
	}
	if err != nil {
		return nil, err
	}
	snapID := ovs.snapshot

	out := &OverviewPlan{}
	var accepted []StartupRowRef
	life := plan.ScanTTL
	if len(rows) > 0 {
		if req.Startup.Snapshot != snapID || snapID == "" {
			return nil, ErrStartupSnapshot
		}
		snap, ok := startup.Find(snapID)
		if !ok {
			return nil, ErrUnknownSnapshot
		}
		// The plan must not outlive the startup list its rows name.
		age := wallclock.Age(e.now(), snap.Taken)
		if left := startup.KeepFor() - age; left < life {
			life = left
		}
		if age < 0 {
			life = 0
		}
		if life <= 0 {
			return nil, ErrUnknownSnapshot
		}
		sum := overview.Summarize(overview.Input{Startup: snap, Now: e.now()}).Startup
		removable := map[string]overview.BrokenRow{}
		broken := map[string]overview.BrokenRow{}
		for _, b := range sum.Broken {
			broken[b.Row] = b
			if b.Outcome == overview.Removable && b.Snapshot == snap.ID {
				removable[b.Row] = b
			}
		}
		inSnap := map[string]bool{}
		for _, r := range snap.Rows {
			inSnap[r.ID] = true
		}
		seen := map[string]bool{}
		for _, id := range rows {
			if seen[id] {
				continue
			}
			seen[id] = true
			switch b, ok := broken[id]; {
			case removable[id].Row != "":
				accepted = append(accepted, StartupRowRef{Snapshot: snap.ID, Row: id, Label: removable[id].Label,
					Name: nameOf(removable[id]), Program: removable[id].Program})
			case ok:
				why := b.CannotWhy
				if why == "" {
					why = "this item needs an administrator"
				}
				out.Refused = append(out.Refused, StartupRefusal{Row: id, Reason: StartupNotRemovable, Detail: why})
			case inSnap[id]:
				out.Refused = append(out.Refused, StartupRefusal{Row: id, Reason: StartupNotBroken, Detail: "this item is not broken"})
			default:
				out.Refused = append(out.Refused, StartupRefusal{Row: id, Reason: StartupUnknownRow, Detail: "the list has no such item"})
			}
		}
	}
	out.Startup = accepted

	now := e.now()
	rec := &overviewPlan{rows: accepted, created: now, expires: now.Add(life)}
	out.ExpiresIn = life
	if len(req.Items) > 0 {
		p, err := e.Plan(plan.Request{Session: req.Session, Items: req.Items, Confirmed: req.Confirmed,
			Scope: overview.StorageModules, QuitOwners: req.QuitOwners})
		if err != nil {
			return nil, err
		}
		out.Storage = p
		rec.storage = p.ID
	} else {
		// With no storage item, no owner has an item to wait on.
		for _, o := range req.QuitOwners {
			if o = strings.TrimSpace(o); o != "" {
				return nil, fmt.Errorf("%w: %s", plan.ErrQuitOwnerUnknown, o)
			}
		}
	}
	// The Overview's plan has an id of its own, never the storage plan's, so
	// that no other caller of ExecuteWith can run the storage part alone under
	// the id the person was given.
	id, err := newPlanID()
	if err != nil {
		return nil, err
	}
	rec.id = id
	out.ID = rec.id
	e.ov.mu.Lock()
	if e.ov.plans == nil {
		e.ov.plans = map[string]*overviewPlan{}
	}
	e.ov.plans[rec.id] = rec
	e.ov.mu.Unlock()
	return out, nil
}

func nameOf(b overview.BrokenRow) string {
	if b.AppName != "" {
		return b.AppName
	}
	return b.Label
}

// IsOverviewPlan reports whether the plan id is one PlanOverview made. Such a
// plan is run by ExecuteOverview only.
func (e *Engine) IsOverviewPlan(id string) bool {
	e.ov.mu.Lock()
	defer e.ov.mu.Unlock()
	_, ok := e.ov.plans[id]
	return ok
}

// OverviewRunOptions say what the caller believes about the plan it runs.
type OverviewRunOptions struct {
	// Removal is the removal the caller showed: "trash" or empty.
	Removal plan.Removal
	// StartupCount is the number of startup rows the person was shown as
	// accepted. A real run needs it whenever the plan holds rows, and it must be
	// the plan's own count. A dry run needs none.
	StartupCount *int
	// QuitOwners restates the plan's owners to quit, and OnOwner is called for
	// each step of their quit and reopen. Both go to the storage part only.
	QuitOwners []string
	OnOwner    func(executor.OwnerReport)
}

// Reasons a startup row was not run.
const (
	// NotRunCancelled: the run was cancelled before the row.
	NotRunCancelled = "cancelled"
	// NotRunLogFailed: the operations log could not be written for an earlier
	// row, so no later row is run.
	NotRunLogFailed = "log-failed"
)

// StartupOutcome is what became of one startup row of a run.
type StartupOutcome struct {
	Ref    StartupRowRef
	Result startup.Result
	// NotRun is set, and nothing was asked of the row, when the run stopped
	// before it: NotRunCancelled or NotRunLogFailed.
	NotRun string
	// Err is set when no outcome was reached for the row: the list or the row
	// is unknown. An error that wraps startup.ErrLog comes with a Result.
	Err error
}

// OverviewOutcome is what a run of the Overview's plan reports.
type OverviewOutcome struct {
	// Storage is what the storage part did, zero when it had none.
	Storage Outcome
	Startup []StartupOutcome
}

// ExecuteOverview runs the Overview's plan, once. The storage part is taken and
// the engine marked busy for its modules first, so that it cannot expire or
// turn busy halfway: if that fails, nothing has run and the error is the
// answer. Then the startup rows go, one after another, each through the
// existing remove action of the startup list; then the storage part runs. The
// rows go first because the startup list a row names is kept for only 15
// minutes, and a long storage run could outlast it. The storage part is never
// held back by a row: a row that changed, is refused or fails is reported and
// the next row and the storage part still run.
//
// Each row is checked again by the remove action right before it moves
// anything, on a fresh read: the plist must be the file the list saw, with the
// same program (and the program must still be missing or its app gone, as the
// list saw), and no lock may hold. A row that is not as listed is refused as
// changed. Rows that the run never reached are reported as not run, with the
// reason: it was cancelled, or the log could not be written. Nothing else is
// ever removed on this path. With dryRun nothing changes and no log line is
// written for a row. The run log line names the Overview plan id.
//
// The plan is taken in one step under the lock, so two runs at once cannot both
// have it. A plan older than its life (the scan limit, or less when its startup
// list is kept for a shorter time) is refused whole as expired and spent. A busy
// engine gives the plan back. The count the person confirmed is checked after
// the plan is taken, so a refused request spends the plan, as the
// permanent-delete count does.
func (e *Engine) ExecuteOverview(ctx context.Context, planID string, dryRun bool, opts OverviewRunOptions,
	emit func(executor.Result), emitRow func(StartupOutcome)) (OverviewOutcome, error) {
	// Before the plan is taken, so that a held lock does not spend it.
	if !dryRun {
		unlock, err := e.Hold(false)
		if err != nil {
			return OverviewOutcome{}, err
		}
		defer unlock()
	}
	e.ov.mu.Lock()
	rec, ok := e.ov.plans[planID]
	if !ok {
		e.ov.mu.Unlock()
		return OverviewOutcome{}, plan.ErrUnknownPlan
	}
	if rec.taken {
		e.ov.mu.Unlock()
		return OverviewOutcome{}, plan.ErrPlanUsed
	}
	now := e.now()
	expired := wallclock.Age(now, rec.created) < 0 || wallclock.Age(now, rec.expires) > 0
	rec.taken = true // atomic with the checks above
	e.ov.mu.Unlock()

	var out OverviewOutcome
	if expired {
		// The whole plan is refused, and the storage plan is spent with it.
		e.spendStorage(rec)
		return out, plan.ErrPlanExpired
	}
	if err := e.checkOverviewRun(rec, dryRun, opts); err != nil {
		e.spendStorage(rec)
		return out, err
	}
	// The storage part is taken and the engine marked busy before the first row,
	// so that it cannot expire or turn busy halfway: if this fails, nothing has
	// run. A busy engine gives the plan back.
	var (
		sp      *plan.Plan
		release = func() {}
	)
	if rec.storage != "" {
		var err error
		sp, release, err = e.reserve(rec.storage, dryRun, ExecuteOptions{Removal: plan.RemovalTrash, QuitOwners: opts.QuitOwners})
		if err != nil {
			if errors.Is(err, ErrBusy) {
				e.ov.mu.Lock()
				rec.taken = false
				e.ov.mu.Unlock()
			}
			return out, err
		}
		defer release()
	}

	var runErr error
	stop := ""
	for _, ref := range rec.rows {
		so := StartupOutcome{Ref: ref}
		switch {
		case stop != "":
			so.NotRun = stop
		case ctx.Err() != nil:
			stop = NotRunCancelled
			so.NotRun = stop
			runErr = ctx.Err()
		default:
			so.Result, so.Err = e.StartupChange(ctx, ref.Snapshot, ref.Row, StartupRemove, dryRun)
			if errors.Is(so.Err, startup.ErrLog) {
				stop = NotRunLogFailed
				if runErr == nil {
					runErr = so.Err
				}
			}
		}
		out.Startup = append(out.Startup, so)
		if emitRow != nil {
			emitRow(so)
		}
	}
	if sp != nil {
		o, err := e.runPlan(ctx, sp, dryRun, rec.id, ExecuteOptions{QuitOwners: opts.QuitOwners, OnOwner: opts.OnOwner}, emit)
		out.Storage = o
		if err != nil {
			return out, err
		}
	}
	return out, runErr
}

// spendStorage uses up the storage plan of a refused Overview plan, so that
// nothing can run it later.
func (e *Engine) spendStorage(rec *overviewPlan) {
	if rec.storage != "" {
		_, _ = e.planner.Take(rec.storage)
	}
}

// checkOverviewRun compares what the caller says with the plan.
func (e *Engine) checkOverviewRun(rec *overviewPlan, dryRun bool, o OverviewRunOptions) error {
	if o.Removal != "" && o.Removal != plan.RemovalTrash {
		return fmt.Errorf("%w (request %q)", ErrRemovalMismatch, o.Removal)
	}
	if dryRun {
		return nil
	}
	n := len(rec.rows)
	switch {
	case n > 0 && (o.StartupCount == nil || *o.StartupCount != n):
		return fmt.Errorf("%w (the plan removes %d startup items)", ErrStartupCount, n)
	case n == 0 && o.StartupCount != nil && *o.StartupCount != 0:
		return fmt.Errorf("%w (the plan removes no startup items)", ErrStartupCount)
	}
	return nil
}

func newPlanID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", b[:]), nil
}
