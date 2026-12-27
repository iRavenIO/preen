package executor

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/plan"
	"github.com/iRavenIO/preen/core/root"
	"github.com/iRavenIO/preen/core/scanner"
)

// DetailRootNeverDeletes is the detail of an item a root executor refuses
// because its action is not a move into the person's Trash.
const DetailRootNeverDeletes = "root never deletes: it only moves an item to the Trash of the person it acts for"

// rootItem is the whole of a root executor's work on one item. It has no way to
// delete: the only call that changes the Mac is RootMover.Move, which renames
// the item into the person's Trash through folder handles. An action other than
// a Trash move, an item of another kind than a plain catalogue entry's, and
// an item whose entry is not of scope root end as failed with the policy
// reason, before anything is looked at. An item of an app that the catalogue
// ties goes to rootApp. A plug-in goes to rootPlugin.
func (r *run) rootItem(ctx context.Context, a plan.Accepted) Result {
	it := a.Item
	refuse := func(detail string) Result {
		res := r.fail(it, ReasonPolicy)
		res.Detail = detail
		return res
	}
	if plan.IsPlugin(it) {
		return r.rootPlugin(ctx, a)
	}
	if plan.IsFileSet(it) {
		return refuse(rootRefusal(it))
	}
	if a.Action != plan.ActionTrash {
		return refuse(DetailRootNeverDeletes)
	}
	// An item of the applications module that the catalogue ties to an app is
	// part of an uninstall, with its own steps (rootapps.go).
	if it.Module == "applications" && r.e.d.Entry != nil {
		if ent, ok := r.e.d.Entry(it.RuleID); ok && ent.Scope == catalogue.ScopeRoot && ent.Tie != "" {
			return r.rootApp(ctx, a, ent)
		}
	}
	if plan.KindGuard(it) != "" || plan.IsBundle(it) || it.Remove != catalogue.RemoveTrash {
		return refuse("a root item is a plain entry of scope root that goes to the Trash")
	}
	if it.Risk != catalogue.RiskSafe && it.Risk != catalogue.RiskReview && it.Risk != catalogue.RiskNeverAuto {
		return refuse("unknown risk")
	}
	if r.e.d.Entry == nil {
		return refuse("no catalogue to look the entry up in")
	}
	ent, ok := r.e.d.Entry(it.RuleID)
	if !ok || ent.Scope != catalogue.ScopeRoot || len(ent.ExpectedOwners) == 0 {
		return refuse("the item's entry is not an entry of scope root")
	}
	if !filepath.IsAbs(it.Path) || filepath.Clean(it.Path) != it.Path {
		return r.skip(it, ReasonProtected)
	}
	if _, _, hit := plan.IgnoredBy(it.Path, r.ignored); hit {
		return r.skip(it, ReasonIgnored)
	}
	if len(it.Owners) > 0 {
		running, _, err := r.e.d.Owners(it.Owners)
		switch {
		case err != nil:
			return r.skip(it, ReasonOwnerUnknown)
		case running:
			return r.skip(it, ReasonOwnerRunning)
		}
	}
	mr, err := r.e.d.RootMover.Move(ctx, root.MoveRequest{
		Path: it.Path,
		Identity: root.Identity{Dev: it.Identity.Dev, Ino: it.Identity.Ino, Type: it.Identity.Type,
			Birth: it.Identity.Birth},
		ExpectedOwners: ent.ExpectedOwners,
		// The person said yes on the word of the plan's dry run: if it said
		// Restore would be available, the move happens only while that holds.
		NeedRestore: a.Restore != nil && a.Restore.Available,
		DryRun:      r.dryRun,
	})
	return r.rootOutcome(ctx, it, mr, err)
}

// rootPlugin checks one plug-in of /Library again and asks the root mover for
// the whole folder.
func (r *run) rootPlugin(ctx context.Context, a plan.Accepted) Result {
	it := a.Item
	var ent catalogue.Entry
	ok := false
	if r.e.d.Entry != nil {
		ent, ok = r.e.d.Entry(it.RuleID)
	}
	if a.Action != plan.ActionTrash || plan.RootPluginShape(it) != "" ||
		!ok || ent.Scope != catalogue.ScopeRoot || ent.Source != catalogue.SourcePlugins {
		res := r.fail(it, ReasonPolicy)
		res.Detail = "not a plug-in of the system that the root engine takes"
		return res
	}
	if _, _, hit := plan.IgnoredBy(it.Path, r.ignored); hit {
		return r.skip(it, ReasonIgnored)
	}
	mr, err := r.e.d.RootMover.Move(ctx, root.MoveRequest{
		Path: it.Path,
		Identity: root.Identity{Dev: it.Identity.Dev, Ino: it.Identity.Ino, Type: it.Identity.Type,
			Birth: it.Identity.Birth},
		Plugin:      true,
		NeedRestore: a.Restore != nil && a.Restore.Available,
		DryRun:      r.dryRun,
	})
	return r.rootOutcome(ctx, it, mr, err)
}

// rootOutcome turns what the root mover said about one item into its result.
func (r *run) rootOutcome(ctx context.Context, it scanner.Item, mr root.MoveResult, err error) Result {
	withFacts := func(res Result) Result {
		if res.State == Trashed && !r.dryRun && mr.ID != "" {
			res.MoveID = mr.ID
		}
		if mr.Entries > 0 {
			res.Restore = &plan.RestoreFacts{Available: mr.Restorable, Entries: mr.Entries, Bytes: mr.Bytes, Why: mr.Why, Attributes: mr.Attributes}
		}
		return res
	}
	if err != nil && errors.Is(err, root.ErrLog) {
		// Root's own log could not be written: the run stops, as it does for
		// the person's log. An item that was moved is reported as moved.
		r.logErr = fmt.Errorf("executor: root log: %w", err)
		if mr.TrashedTo == "" {
			return r.skip(it, ReasonLogFailed)
		}
		res := r.result(it, Trashed, "")
		res.Bytes, res.TrashedTo = it.SizeOnDisk, mr.TrashedTo
		res.Detail = "moved, but root's log could not be written: " + err.Error()
		return withFacts(res)
	}
	if err != nil {
		var me *root.MoveError
		switch {
		case errors.As(err, &me):
			st := Failed
			if me.State == root.StateRefused {
				st = Skipped
			}
			res := r.result(it, st, me.Reason)
			res.Detail = me.Detail
			if mr.TrashedTo != "" {
				res.TrashedTo = mr.TrashedTo
			}
			return withFacts(res)
		case ctx.Err() != nil:
			return r.skip(it, ReasonCancelled)
		}
		res := r.fail(it, ReasonTrashFailed)
		res.Detail = err.Error()
		return res
	}
	res := r.result(it, Trashed, "")
	res.Bytes = it.SizeOnDisk
	res.TrashedTo = mr.TrashedTo
	res.Detail = mr.Detail
	return withFacts(res)
}
