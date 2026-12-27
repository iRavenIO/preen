package executor

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/fsx"
	"github.com/iRavenIO/preen/core/paths"
	"github.com/iRavenIO/preen/core/plan"
	"github.com/iRavenIO/preen/core/scanner"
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
	// ReasonLocked ends an item with the locked flag or another owner.
	ReasonLocked = "locked"
	// ReasonNoCopyLeft ends a copy in a group of equal files when none of the
	// copies that were to stay can be shown to be still there as hashed.
	ReasonNoCopyLeft = "no-copy-left"
)

// openRefresh is how long one look at the open files serves the items of a run.
// A look is one full pass over the person's processes, which takes seconds, so
// a run makes one for all its Files items and takes another only when the last
// is older than this. A file opened within the last few seconds before its move
// may therefore be missed; the move is a rename, and the app keeps its handle.
var openRefresh = 3 * time.Second

// openClock is the clock that openRefresh is measured on: the real one. A
// variable for tests.
var openClock = time.Now

// filesOpen is what a run keeps of its looks at the open files.
type filesOpen struct {
	at     time.Time
	states map[string]scanner.OpenState // by item id, from the last look
	done   map[string]bool              // items that have been rechecked
}

// addedFiles reads the date added of an item through its parent's handle. Tests
// replace it.
var addedFiles = func(dir *fsx.Dir, name string) (time.Time, bool, error) { return dir.AddedTime(name) }

// currentUID is the user the run acts for. A variable so that a test can make a
// file belong to someone else.
var currentUID = func() uint32 { return uint32(os.Geteuid()) }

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
	if scanner.LockedWhy(st.Flags, st.Uid, currentUID()) != "" {
		return end(r.skip(it, ReasonLocked))
	}
	// The date added is read again, through the parent's handle: a file that was
	// moved out and made again since the scan has a new one, and is not the file
	// the person saw.
	added, haveAdded, aerr := addedFiles(dir, name)
	switch {
	case aerr != nil && errors.Is(aerr, unix.ENOENT):
		return end(r.skip(it, ReasonGone))
	case aerr != nil:
		return end(r.skip(it, ReasonChanged))
	case haveAdded != !it.Added.IsZero() || haveAdded && !added.Equal(it.Added):
		return end(r.skip(it, ReasonChanged))
	}
	// A listed picture must also have its change time: it was compared as it
	// was then.
	if it.FileID != nil && st.Ctim.Nano() != it.FileID.CtimeNs {
		return end(r.skip(it, ReasonChanged))
	}
	mtime := time.Unix(int64(st.Mtim.Sec), int64(st.Mtim.Nsec))
	if it.Node {
		// A cloud turned on since the plan was made was not part of the yes.
		rel := strings.Split(strings.TrimPrefix(it.Path, r.plain+"/"), "/")
		synced, err := scanner.SyncedAt(ctx, r.home, rel[:len(rel)-1])
		if err != nil || synced != "" && synced != it.Synced {
			return end(r.skip(it, ReasonChanged))
		}
	}
	if it.Node && it.Identity.Type == unix.S_IFDIR {
		// A folder of Folder sizes is opened again: something of a kind that
		// never moves may have come in since the plan.
		at, err := dir.Path()
		if err != nil {
			return end(r.skip(it, ReasonChanged))
		}
		use, why, err := scanner.InspectNode(ctx, filepath.Join(at, name), r.e.d.Names)
		switch {
		case ctx.Err() != nil:
			return end(r.skip(it, ReasonCancelled))
		case why != "":
			return end(r.skip(it, why))
		case err != nil || use.Identity != it.Identity:
			return end(r.skip(it, ReasonChanged))
		case use.OnDisk != it.SizeOnDisk || use.Nominal != it.NominalSize || use.Entries != it.NodeEntries:
			return end(r.skip(it, ReasonChanged))
		}
		if mtime = use.Modified; !mtime.Equal(it.Modified) {
			return end(r.skip(it, ReasonChanged))
		}
	} else if it.Package {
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
	if !scanner.IsNodeFolder(it) && scanner.RecentWithin(newest, r.e.d.Now(), it.RecentDays) {
		return end(r.skip(it, ReasonRecentlyChanged))
	}
	if r.e.d.OpenBy == nil {
		return end(r.skip(it, ReasonOpenUnknown))
	}
	o := r.openState(ctx, it)
	switch {
	case o.By != "":
		res := r.skip(it, ReasonFileOpen)
		res.Detail = o.By + " has it open"
		return end(res)
	case o.Unknown:
		res := r.skip(it, ReasonOpenUnknown)
		res.Detail = o.Why
		return end(res)
	}
	return nil
}

// openState answers whether a process of the person has the item open. One look
// at the open files serves all the Files items of the run: the first call asks
// for every Files item of the plan that has not been rechecked yet, in one
// pass, and the answers are used until they are older than openRefresh. After
// that the next call takes a new pass, again for all the items still to go.
func (r *run) openState(ctx context.Context, it scanner.Item) scanner.OpenState {
	f := r.filesOpen
	if f == nil {
		f = &filesOpen{states: map[string]scanner.OpenState{}, done: map[string]bool{}}
		r.filesOpen = f
	}
	f.done[it.ID] = true
	if st, ok := f.states[it.ID]; ok && openClock().Sub(f.at) < openRefresh {
		return st
	}
	h := plan.Homes{Plain: r.plain, Resolved: r.home}
	ids := []string{it.ID}
	targets := []scanner.OpenTarget{plan.FilesOpenTarget(it, h)}
	if r.pl != nil {
		for _, a := range r.pl.Accepted {
			if a.Item.ID != it.ID && scanner.IsFiles(a.Item) && !f.done[a.Item.ID] {
				ids = append(ids, a.Item.ID)
				targets = append(targets, plan.FilesOpenTarget(a.Item, h))
			}
		}
	}
	got := r.e.d.OpenBy(ctx, targets)
	f.at = openClock()
	f.states = make(map[string]scanner.OpenState, len(ids))
	for i, id := range ids {
		if i < len(got) {
			f.states[id] = got[i]
		} else {
			f.states[id] = scanner.OpenState{Unknown: true}
		}
	}
	return f.states[it.ID]
}

// hasStayingCopy says whether at least one of the copies that the plan leaves in
// place is still there as it was when the group was made: reached by handle
// through its parent with no link followed, a regular file with the same device,
// inode and creation time, the same size and the same modification time. It is
// asked right before a copy of the group moves. It never reads a file's content,
// and a copy that is a link, another file under the old name, or a file that was
// resized or touched does not count. A copy that is the item itself does not
// count either.
func (r *run) hasStayingCopy(it scanner.Item, stays []plan.StayCopy) bool {
	var taken []string
	if r.pl != nil {
		for _, a := range r.pl.Accepted {
			taken = append(taken, a.Item.Path)
		}
	}
	h := plan.Homes{Plain: r.plain, Resolved: r.home}
	for _, s := range stays {
		if s.ItemID == it.ID || s.Path == it.Path {
			continue
		}
		// A copy that another item of this plan removes, or that lies inside one,
		// is not a copy that stays: the plan is not taken at its word.
		if plan.PathTakenBy(s.Path, taken, h) {
			continue
		}
		if r.stayHolds(s) {
			return true
		}
	}
	return false
}

// stayHolds is the look at one copy that stays.
func (r *run) stayHolds(s plan.StayCopy) bool {
	_, ok := r.stayLook(s)
	return ok
}

// stayLook looks at a file that stays, and gives what it saw.
func (r *run) stayLook(s plan.StayCopy) (st unix.Stat_t, ok bool) {
	if !strings.HasPrefix(s.Path, r.plain+"/") || filepath.Clean(s.Path) != s.Path || s.Ident.Type != unix.S_IFREG {
		return st, false
	}
	resolved := filepath.Join(r.home, strings.TrimPrefix(s.Path, r.plain+"/"))
	parent, name := filepath.Split(resolved)
	parent = filepath.Clean(parent)
	if name == "" || name == "." || name == ".." {
		return st, false
	}
	dir, err := fsx.OpenRoot(parent)
	if err != nil {
		return st, false
	}
	defer dir.Close()
	if got, err := dir.Path(); err != nil || got != parent {
		return st, false
	}
	id, st, err := lstatFiles(dir, name)
	if err != nil || id.Type != unix.S_IFREG || !sameIdentity(id, s.Ident) {
		return st, false
	}
	return st, st.Size == s.Size && time.Unix(int64(st.Mtim.Sec), int64(st.Mtim.Nsec)).Equal(s.Mtime)
}
