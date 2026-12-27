package executor

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/plan"
	"github.com/iRavenIO/preen/core/root"
	"github.com/iRavenIO/preen/core/scanner"
)

// The uninstall of an app by the root engine.
// The plan holds each app as its bundle followed by its files, in that order, and
// the leftovers on their own. For each app, in plan order:
//
//	step 1  the jobs tied to the app are stopped (StopJobs: compared with a fresh
//	        read, never run on the plan's word);
//	step 2  the bundle is moved (MoveBundle: every check of a bundle, made again
//	        as root);
//	step 3  its files under /Library are moved (MovePart: the evidence that ties
//	        a file to the app is read again, which holds because the bundle is
//	        gone).
//
// A failed stop skips the rest of the app (stop-failed): nothing of it moves. A
// bundle that did not move leaves its files where they are (app-incomplete).
// Nothing is deleted: the only way an item leaves is the root mover's rename into
// the person's Trash.

// rootAppState is what became of one app of a root plan.
type rootAppState struct {
	// moved says that the bundle moved (in a dry run: would move).
	moved bool
	// why is the reason the rest of the app is skipped with.
	why string
	// siblings are the logical paths of the files of the app in this plan.
	siblings []string
	// app is the id of the app, bundle its logical path and stops the labels
	// stopped for it.
	app, bundle string
	stops       []string
	// unfinished says that the bundle went to the Trash but its move did not
	// end well.
	unfinished bool
}

// bundleStopTimeout bounds the move of a bundle after its jobs were stopped, which
// the connection cannot cancel: the jobs would be left stopped for nothing.
const bundleStopTimeout = 2 * time.Minute

// rootApp runs one item of the applications module in a root plan.
func (r *run) rootApp(ctx context.Context, a plan.Accepted, ent catalogue.Entry) Result {
	it := a.Item
	refuse := func(detail string) Result {
		res := r.fail(it, ReasonPolicy)
		res.Detail = detail
		return res
	}
	if it.Remove != catalogue.RemoveTrash || (it.Risk != catalogue.RiskReview && it.Risk != catalogue.RiskNeverAuto) || len(ent.ExpectedOwners) == 0 {
		return refuse("an item of the applications module is moved to the Trash, for review, by an entry that names its owners")
	}
	if !filepath.IsAbs(it.Path) || filepath.Clean(it.Path) != it.Path {
		return r.skip(it, ReasonProtected)
	}
	if _, _, hit := plan.IgnoredBy(it.Path, r.ignored); hit {
		return r.skip(it, ReasonIgnored)
	}
	ra, ok := r.e.d.RootMover.(RootApps)
	if !ok {
		return refuse("this root mover cannot uninstall apps")
	}
	need := a.Restore != nil && a.Restore.Available
	switch plan.RootAppKind(ent) {
	case plan.RootAppBundle:
		return r.rootBundle(ctx, a, ent, ra, need)
	case plan.RootAppPart:
		st := r.rootApps[it.AppKey]
		if st == nil || !st.moved {
			why := ReasonAppIncomplete
			detail := "the bundle of its app was not moved, so the app is not gone"
			switch {
			case st != nil && st.why != "":
				why = st.why
				detail = "a job of its app could not be stopped, so nothing of the app was moved"
			case st != nil && st.unfinished:
				detail = "the move of the bundle did not finish and something may be in your Trash, so its files stay"
			}
			res := r.skip(it, why)
			res.Detail = detail
			return res
		}
		if len(it.Owners) != 1 {
			return refuse("a file of an app names the id its name carries")
		}
		if it.App != st.app {
			return refuse("a file of an app names the app whose bundle was moved")
		}
		mr, err := ra.MovePart(ctx, root.PartRequest{Path: it.Path, Identity: rootIdentity(it), ID: it.Owners[0], App: it.App,
			Siblings: st.siblings, AppPath: st.bundle, Stops: st.stops, ExpectedOwners: ent.ExpectedOwners, NeedRestore: need, DryRun: r.dryRun})
		return r.rootOutcome(ctx, it, mr, err)
	case plan.RootAppLeftover:
		if len(it.Owners) != 1 {
			return refuse("a leftover names the id its name carries")
		}
		mr, err := ra.MovePart(ctx, root.PartRequest{Path: it.Path, Identity: rootIdentity(it), ID: it.Owners[0], Leftover: true,
			ExpectedOwners: ent.ExpectedOwners, NeedRestore: need, DryRun: r.dryRun})
		return r.rootOutcome(ctx, it, mr, err)
	}
	return refuse("the entry of the item has no tie")
}

func rootIdentity(it scanner.Item) root.Identity {
	return root.Identity{Dev: it.Identity.Dev, Ino: it.Identity.Ino, Type: it.Identity.Type, Birth: it.Identity.Birth}
}

// rootBundle stops the jobs of one app and moves its bundle.
func (r *run) rootBundle(ctx context.Context, a plan.Accepted, ent catalogue.Entry, ra RootApps, need bool) Result {
	it := a.Item
	if it.AppKey == "" || it.App == "" {
		res := r.fail(it, ReasonPolicy)
		res.Detail = "a bundle of a root plan carries its app key and its id"
		return res
	}
	st := &rootAppState{app: it.App, bundle: it.Path, stops: it.Stops}
	if r.rootApps == nil {
		r.rootApps = map[string]*rootAppState{}
	}
	r.rootApps[it.AppKey] = st
	for _, other := range r.pl.Accepted {
		if other.Item.AppKey == it.AppKey && other.Item.Path != it.Path && other.Item.Module == "applications" && other.Item.Part == plan.PartSystem {
			st.siblings = append(st.siblings, other.Item.Path)
		}
	}
	// The stops.
	sres, err := ra.StopJobs(ctx, root.StopRequest{App: it.App, AppPath: it.Path, Labels: it.Stops, DryRun: r.dryRun})
	if err != nil {
		var me *root.MoveError
		switch {
		case errors.As(err, &me):
			if me.Reason == root.ReasonStopFailed || me.Reason == root.ReasonLogFailed {
				st.why = ReasonStopFailed
				res := r.fail(it, ReasonStopFailed)
				res.Detail = joinDetail(me.Detail, stoppedText(sres, r.dryRun))
				return res
			}
			res := r.result(it, Skipped, me.Reason)
			if me.State == root.StateFailed {
				res = r.result(it, Failed, me.Reason)
			}
			res.Detail = joinDetail(me.Detail, stoppedText(sres, r.dryRun))
			return res
		case ctx.Err() != nil:
			res := r.skip(it, ReasonCancelled)
			res.Detail = stoppedText(sres, r.dryRun)
			return res
		}
		res := r.fail(it, ReasonStopFailed)
		res.Detail = joinDetail(err.Error(), stoppedText(sres, r.dryRun))
		st.why = ReasonStopFailed
		return res
	}
	// The bundle. After a real stop the move cannot be cancelled by the
	// connection, or the jobs would stay stopped with nothing moved.
	bctx := ctx
	if !r.dryRun && len(sres.Stopped) > 0 {
		var cancel context.CancelFunc
		bctx, cancel = context.WithTimeout(context.WithoutCancel(ctx), bundleStopTimeout)
		defer cancel()
	}
	mr, err := ra.MoveBundle(bctx, root.BundleRequest{Path: it.Path, Identity: rootIdentity(it), App: it.App,
		AppIdentity:    root.Identity{Dev: it.AppIdentity.Dev, Ino: it.AppIdentity.Ino, Type: it.AppIdentity.Type, Birth: it.AppIdentity.Birth},
		ExpectedOwners: ent.ExpectedOwners, NeedRestore: need, DryRun: r.dryRun})
	res := r.rootOutcome(bctx, it, mr, err)
	st.moved = res.State == Trashed
	st.unfinished = !st.moved && mr.TrashedTo != ""
	res.Detail = joinDetail(res.Detail, stoppedText(sres, r.dryRun))
	if r.dryRun {
		res.Detail = joinDetail(res.Detail, strings.Join(mr.Steps, "; "))
	}
	if !st.moved {
		res.Detail = joinDetail(res.Detail, fmt.Sprintf("nothing of %s was moved after the bundle", it.App))
	}
	return res
}

// stoppedText says what the stops did, or in a dry run will do.
func stoppedText(s root.StopResult, dry bool) string {
	var parts []string
	if len(s.Stopped) > 0 {
		parts = append(parts, "stopped as administrator: "+strings.Join(s.Stopped, ", ")+"; they start again at the next restart")
	}
	if dry {
		parts = append(parts, s.Steps...)
	}
	return strings.Join(parts, "; ")
}

func joinDetail(a, b string) string {
	if a == "" {
		return b
	}
	if b == "" {
		return a
	}
	return a + "; " + b
}
