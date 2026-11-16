package executor

import (
	"context"
	"errors"
	"time"

	"golang.org/x/sys/unix"

	"gitlab.com/koushamad/preen/core/catalogue"
	"gitlab.com/koushamad/preen/core/fsx"
	"gitlab.com/koushamad/preen/core/paths"
	"gitlab.com/koushamad/preen/core/plan"
	"gitlab.com/koushamad/preen/core/scanner"
)

// Reasons of Files items. They are the plan's own words where the plan refuses
// the same thing, so that a person sees one name for one cause.
const (
	// ReasonFileOpen and ReasonOpenUnknown end an item that a process of the
	// person has open, or that nobody can say is not open.
	ReasonFileOpen    = "file-open"
	ReasonOpenUnknown = "open-unknown"
	// ReasonRecentlyChanged ends an item that changed within the window of the
	// scan, also when it changed after the plan was made.
	ReasonRecentlyChanged = "recently-changed"
	// ReasonCloudOnly ends a file that became cloud-only since the scan: reading
	// or moving it is the cloud's business.
	ReasonCloudOnly = "cloud-only"
	// ReasonOfferedElsewhere ends an item that another module offers.
	ReasonOfferedElsewhere = "offered-elsewhere"
)

// lstatFiles looks at the item through the handle of its parent. Tests replace it
// to stand in for a cloud-only flag, which a test cannot make.
var lstatFiles = func(dir *fsx.Dir, name string) (fsx.Identity, unix.Stat_t, error) { return dir.Lstat(name) }

// filesGuard refuses a Files item that is asked to go any way but the Trash.
// It is asked before anything else is looked at.
func filesGuard(a plan.Accepted) bool {
	it := a.Item
	return a.Action == plan.ActionTrash && it.Remove == catalogue.RemoveTrash &&
		(it.Risk == catalogue.RiskReview || it.Risk == catalogue.RiskNeverAuto) && !it.Preselected
}

// filesRecheck is the last look at a Files item, through the handle of its
// parent, after the identity has been checked and right before the move: the
// item must be as the scan saw it (size and modification time, which a document
// edited since the scan fails as changed), still local, not changed within the
// window of the scan, and open in no process of the person. It returns the
// result that ends the item, or nil. The open files are asked last, because
// that is the slow question.
func (r *run) filesRecheck(ctx context.Context, dir *fsx.Dir, name string, it scanner.Item) *Result {
	end := func(res Result) *Result { return &res }
	if it.Elsewhere != "" {
		res := r.skip(it, ReasonOfferedElsewhere)
		res.Detail = "offered in " + it.Elsewhere
		return end(res)
	}
	_, st, err := lstatFiles(dir, name)
	if err != nil {
		if errors.Is(err, unix.ENOENT) {
			return end(r.skip(it, ReasonGone))
		}
		return end(r.fail(it, ReasonOpenFailed))
	}
	if st.Flags&unix.SF_DATALESS != 0 {
		return end(r.skip(it, ReasonCloudOnly))
	}
	mtime := time.Unix(int64(st.Mtim.Sec), int64(st.Mtim.Nsec))
	if it.Package {
		use, err := dir.Measure(ctx, name, paths.ProtectedName)
		switch {
		case err != nil && ctx.Err() != nil:
			return end(r.skip(it, ReasonCancelled))
		case err != nil || use.Refused || use.Partial:
			return end(r.skip(it, ReasonChanged))
		case use.OnDisk != it.SizeOnDisk || use.Nominal != it.NominalSize:
			return end(r.skip(it, ReasonChanged))
		}
		if mtime = use.Newest; !mtime.Equal(it.Modified) {
			return end(r.skip(it, ReasonChanged))
		}
	} else if st.Size != it.NominalSize || !mtime.Equal(it.Modified) {
		return end(r.skip(it, ReasonChanged))
	}
	birth := time.Unix(int64(st.Btim.Sec), int64(st.Btim.Nsec))
	newest := mtime
	for _, t := range []time.Time{birth, it.Added} {
		if t.After(newest) {
			newest = t
		}
	}
	if scanner.RecentWithin(newest, r.e.d.Now(), it.RecentDays) {
		return end(r.skip(it, ReasonRecentlyChanged))
	}
	if r.e.d.OpenBy == nil {
		return end(r.skip(it, ReasonOpenUnknown))
	}
	got := r.e.d.OpenBy(ctx, []scanner.OpenTarget{plan.FilesOpenTarget(it, plan.Homes{Plain: r.plain, Resolved: r.home})})
	switch {
	case len(got) != 1:
		return end(r.skip(it, ReasonOpenUnknown))
	case got[0].By != "":
		res := r.skip(it, ReasonFileOpen)
		res.Detail = got[0].By + " has it open"
		return end(res)
	case got[0].Unknown:
		return end(r.skip(it, ReasonOpenUnknown))
	}
	return nil
}
