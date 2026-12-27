package executor

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/iRavenIO/preen/core/memory"
	"github.com/iRavenIO/preen/core/plan"
	"github.com/iRavenIO/preen/core/records"
	"github.com/iRavenIO/preen/core/scanner"
)

// OwnerReport is one step of an owner quit: Phase "quit" or "reopen".
// States for quit: quit, gone, still-open, not-sent, would-quit.
// States for reopen: opened, failed.
type OwnerReport struct {
	BundleID, Name, Phase, State, Detail string
}

// ownerState is what a run keeps of its owner quits.
type ownerState struct {
	// assumed holds, in a dry run, the lower-case bundle ids that would be quit.
	assumed map[string]bool
	// itemOwners holds the QuitOwners of each accepted item, by item id.
	itemOwners map[string][]string
	// quit holds the owners that were quit, in order, to be opened again.
	quit []plan.OwnerQuit
}

func (r *run) emitOwner(o OwnerReport) {
	if r.e.d.OnOwner != nil {
		r.e.d.OnOwner(o)
	}
}

// ownerQuitPhase asks each owner of the plan to quit, once, before any item is
// touched. It never forces and never asks a question. An app that stays keeps
// its items: the owner check at apply time skips them.
func (r *run) ownerQuitPhase(ctx context.Context, p *plan.Plan, dry bool) {
	if dry {
		r.o.itemOwners = map[string][]string{}
		for _, a := range p.Accepted {
			if len(a.QuitOwners) > 0 {
				r.o.itemOwners[a.Item.ID] = a.QuitOwners
			}
		}
	}
	for _, q := range p.OwnerQuits {
		rep := OwnerReport{BundleID: q.BundleID, Name: q.Name, Phase: "quit"}
		switch {
		case dry:
			if r.o.assumed == nil {
				r.o.assumed = map[string]bool{}
			}
			r.o.assumed[strings.ToLower(q.BundleID)] = true
			rep.State = "would-quit"
		case ctx.Err() != nil:
			rep.State, rep.Detail = "not-sent", "the clean was stopped"
		case r.logErr != nil:
			rep.State, rep.Detail = "not-sent", "the operations log could not be written"
		default:
			r.quitOwner(ctx, p, q, &rep)
		}
		r.emitOwner(rep)
	}
}

func (r *run) quitOwner(ctx context.Context, p *plan.Plan, q plan.OwnerQuit, rep *OwnerReport) {
	if r.e.d.Apps == nil || r.e.d.Ledger == nil {
		rep.State, rep.Detail = "not-sent", "this engine cannot quit apps"
		return
	}
	app := memory.UninstallApp{Name: q.Name, BundleID: q.BundleID, BundlePath: q.BundlePath, Owners: []string{q.BundleID}}
	if progs, err := r.e.d.Apps.Programs(app); err == nil {
		app.Programs = progs
	}
	lines := quitLines{l: r.e.d.Ledger, plan: p.ID, via: records.ViaClean}
	opt := memory.UninstallOptions{Accept: func(m memory.SetMember) (bool, string) {
		if !insideBundle(m.BundlePath, q.BundlePath) {
			return false, "another copy of the app runs"
		}
		return true, ""
	}}
	// The reopen is noted before the quit is sent. A note that cannot be written,
	// as on a full disk, does not stop the clean: the report says so.
	var noteErr error
	if r.e.d.Owe != nil {
		noteErr = r.e.d.Owe(q.Name, q.BundlePath, q.BundleID)
	}
	defer func() {
		if noteErr != nil && len(r.o.quit) > 0 && r.o.quit[len(r.o.quit)-1].BundleID == q.BundleID {
			rep.Detail = strings.TrimPrefix(rep.Detail+"; "+NotNoted, "; ")
		}
	}()
	res, err := r.e.d.Apps.Quit(ctx, lines, app, opt)
	if errors.Is(err, memory.ErrLog) {
		r.logErr = fmt.Errorf("executor: log: %w", err)
	}
	// The app's own program is the first application asked, when it ran. When
	// it ended at our request the app is opened again, whatever else is left.
	// A login item that was asked alone never makes the app open again.
	asked := len(res.Applications) > 0
	mainQuit := asked && res.Applications[0].State == memory.StateQuit &&
		strings.EqualFold(res.Applications[0].BundleID, q.BundleID)
	if mainQuit {
		r.o.quit = append(r.o.quit, q)
	} else {
		r.settle(q)
	}
	clear := func() {
		left, werr := r.e.d.Apps.WaitClear(ctx, app)
		if werr == nil && len(left) == 0 {
			rep.State = "quit"
		} else {
			rep.State = "still-open"
		}
	}
	switch {
	case err != nil && asked:
		rep.State, rep.Detail = "still-open", err.Error()
	case err != nil:
		rep.State, rep.Detail = "not-sent", err.Error()
	case res.State == memory.StateGone:
		rep.State = "gone"
	case res.State == memory.StateQuit:
		clear()
	case res.State == memory.StateStillRunning && !res.MainRunning:
		// The program ended; helpers may still be ending.
		clear()
	case res.State == memory.StateStillRunning:
		rep.State = "still-open"
	case asked && mainQuit:
		// Stopped or unverified after the program ended.
		rep.State = "quit"
	case asked:
		rep.State = "still-open"
	default:
		rep.State, rep.Detail = "not-sent", res.Detail
	}
}

// insideBundle says whether path is the bundle or a member inside it.
func insideBundle(path, bundle string) bool {
	path, bundle = filepath.Clean(path), filepath.Clean(bundle)
	return path == bundle || strings.HasPrefix(path, bundle+string(filepath.Separator))
}

// NotNoted is what a report says when a reopen could not be noted.
const NotNoted = "Preen could not remember to open it again if it stops"

// settle takes the note of a reopen out again. A note that stays is harmless:
// a later start opens an app only when it does not run.
func (r *run) settle(q plan.OwnerQuit) {
	if r.e.d.Settle != nil {
		_ = r.e.d.Settle(q.BundlePath, q.BundleID)
	}
}

// reopenOwners opens again each app the run quit. It runs when the run ends,
// whatever became of the items, with a context of its own.
func (r *run) reopenOwners() {
	for _, q := range r.o.quit {
		rep := OwnerReport{BundleID: q.BundleID, Name: q.Name, Phase: "reopen"}
		r.reopenOne(q, &rep)
		r.settle(q)
		r.logReopen(q, rep)
		r.emitOwner(rep)
	}
	r.o.quit = nil
}

func (r *run) reopenOne(q plan.OwnerQuit, rep *OwnerReport) {
	if r.e.d.Reopen == nil {
		rep.State, rep.Detail = "failed", "this engine cannot open apps"
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	switch err := r.e.d.Reopen(ctx, q.BundlePath, q.BundleID); {
	case err == nil:
		rep.State = "opened"
	case errors.Is(err, memory.ErrReopenNotSame):
		rep.State, rep.Detail = "failed", "the app at that place is not the one that was quit"
	default:
		rep.State, rep.Detail = "failed", err.Error()
	}
}

// logReopen writes the line of one reopen. A failure to write it is kept in
// reopenLogErr, and the other reopens go on.
func (r *run) logReopen(q plan.OwnerQuit, rep OwnerReport) {
	if r.e.d.Ledger == nil {
		return
	}
	rec := records.QuitRecord{Name: q.Name, BundleID: q.BundleID, Plan: r.planID, Via: records.ViaReopen, Detail: rep.Detail}
	if rep.State == "opened" {
		rec.State = records.QuitOpened
	} else {
		rec.State = records.QuitFailed
	}
	if err := r.e.d.Ledger.AppendQuit(rec); err != nil && r.reopenLogErr == nil {
		r.reopenLogErr = fmt.Errorf("executor: log: %w", err)
	}
}

// assumesOwners says whether, in a dry run, every owner the item waits on would
// be quit first: its owner checks are then not held against it.
func (r *run) assumesOwners(it scanner.Item) bool {
	if !r.dryRun || len(r.o.assumed) == 0 {
		return false
	}
	owners := r.o.itemOwners[it.ID]
	if len(owners) == 0 {
		return false
	}
	for _, o := range owners {
		if !r.o.assumed[strings.ToLower(o)] {
			return false
		}
	}
	return true
}
