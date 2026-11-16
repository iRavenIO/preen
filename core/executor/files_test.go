//go:build preentest

package executor

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"gitlab.com/koushamad/preen/core/catalogue"
	"gitlab.com/koushamad/preen/core/fsx"
	"gitlab.com/koushamad/preen/core/plan"
	"gitlab.com/koushamad/preen/core/scanner"
)

// filesRun is an executor over a fake home with Files items made from real
// files. The scan of Files has its own tests; here the item is built from what
// is on disk, the way the scan would, and the clock is a hundred days after the
// files were made.
type filesRun struct {
	t    *testing.T
	home string
	h    *harness
	open func([]scanner.OpenTarget) []scanner.OpenState
	asks [][]scanner.OpenTarget
}

func newFilesRun(t *testing.T) *filesRun {
	t.Helper()
	f := &filesRun{t: t, home: fakeHome(t), h: newHarness(t)}
	f.h.now = time.Now().Add(100 * 24 * time.Hour)
	f.open = func(ts []scanner.OpenTarget) []scanner.OpenState { return make([]scanner.OpenState, len(ts)) }
	f.h.tweak = func(d *Deps) {
		d.OpenBy = func(_ context.Context, ts []scanner.OpenTarget) []scanner.OpenState {
			f.asks = append(f.asks, ts)
			return f.open(ts)
		}
	}
	return f
}

// file writes a file a year old and returns the Files item the scan would make.
func (f *filesRun) file(rel, content string) scanner.Item {
	f.t.Helper()
	p := filepath.Join(f.home, filepath.FromSlash(rel))
	put(f.t, p, content)
	old := time.Now().Add(-365 * 24 * time.Hour)
	if err := os.Chtimes(p, old, old); err != nil {
		f.t.Fatal(err)
	}
	return f.itemFor(rel, false)
}

// itemFor reads the item from disk as the scan does.
func (f *filesRun) itemFor(rel string, pkg bool) scanner.Item {
	f.t.Helper()
	p := filepath.Join(f.home, filepath.FromSlash(rel))
	dir, err := fsx.OpenRoot(filepath.Dir(p))
	if err != nil {
		f.t.Fatal(err)
	}
	defer dir.Close()
	id, st, err := dir.Lstat(filepath.Base(p))
	if err != nil {
		f.t.Fatal(err)
	}
	mtime := time.Unix(int64(st.Mtim.Sec), int64(st.Mtim.Nsec))
	added, _, aerr := dir.AddedTime(filepath.Base(p))
	if aerr != nil {
		f.t.Fatal(aerr)
	}
	it := scanner.Item{
		ID: "id-" + rel, Path: p, Module: "files", Group: "large-old", RuleID: "files.large-old", Title: filepath.Base(p),
		Risk: catalogue.RiskReview, Remove: catalogue.RemoveTrash, Identity: id,
		SizeOnDisk: st.Blocks * 512, NominalSize: st.Size,
		FilesFields: scanner.FilesFields{Kind: "other", Modified: mtime, Added: added, Newest: mtime, RecentDays: 7, Package: pkg},
	}
	if pkg {
		u, err := dir.Measure(context.Background(), filepath.Base(p), nil)
		if err != nil {
			f.t.Fatal(err)
		}
		it.SizeOnDisk, it.NominalSize, it.Modified, it.Newest = u.OnDisk, u.Nominal, u.Newest, u.Newest
	}
	return it
}

func (f *filesRun) run(dry bool, items ...scanner.Item) ([]Result, Summary, error) {
	return f.h.run(accept(items...), dry)
}

func (f *filesRun) runPlan(p *plan.Plan, dry bool) ([]Result, Summary, error) { return f.h.run(p, dry) }

func TestFilesItemGoesToTheTrash(t *testing.T) {
	f := newFilesRun(t)
	it := f.file("Movies/film.mov", "film")
	res, sum, err := f.run(false, it)
	if err != nil {
		t.Fatal(err)
	}
	r := only(t, res)
	want(t, r, Trashed, "")
	if exists(it.Path) || r.TrashedTo == "" || !exists(r.TrashedTo) || sum.Trashed != 1 || sum.Deleted != 0 {
		t.Errorf("%+v %+v", r, sum)
	}
	if len(f.asks) != 1 || len(f.asks[0]) != 1 || f.asks[0][0].Ino != it.Identity.Ino || f.asks[0][0].Dev != it.Identity.Dev {
		t.Errorf("open lookups %+v", f.asks)
	}
}

// A dry run makes every check, the open files included, and moves nothing.
func TestFilesItemDryRunChecksAndMovesNothing(t *testing.T) {
	f := newFilesRun(t)
	it := f.file("a.bin", "x")
	res, sum, err := f.run(true, it)
	if err != nil {
		t.Fatal(err)
	}
	want(t, only(t, res), Trashed, "")
	if !exists(it.Path) || !sum.DryRun || len(f.asks) != 1 {
		t.Errorf("exists %v, asks %d", exists(it.Path), len(f.asks))
	}
	f.open = func(ts []scanner.OpenTarget) []scanner.OpenState {
		return []scanner.OpenState{{By: "Preview"}}
	}
	res, _, _ = f.run(true, it)
	want(t, only(t, res), Skipped, ReasonFileOpen)
}

// Nothing in Files goes any way but the Trash, whatever the plan says.
func TestFilesItemNeverDeletedWhateverThePlanSays(t *testing.T) {
	f := newFilesRun(t)
	for _, act := range []plan.Action{plan.ActionDelete, plan.ActionDeletePermanently, plan.ActionRecycle, plan.ActionCommand} {
		it := f.file("a.bin", "x")
		p := &plan.Plan{ID: "p", Removal: plan.RemovalDeletePermanently,
			Accepted: []plan.Accepted{{Item: it, Action: act}}}
		res, sum, err := f.runPlan(p, false)
		if err != nil {
			t.Fatal(err)
		}
		want(t, only(t, res), Failed, ReasonPolicy)
		if !exists(it.Path) || sum.Deleted != 0 || sum.Failed != 1 {
			t.Errorf("%s: %+v", act, sum)
		}
	}
	// An altered item: safe, deleting, preselected.
	for _, change := range []func(*scanner.Item){
		func(it *scanner.Item) { it.Risk = catalogue.RiskSafe },
		func(it *scanner.Item) { it.Remove = catalogue.RemoveDelete },
		func(it *scanner.Item) { it.Preselected = true },
	} {
		it := f.file("b.bin", "x")
		change(&it)
		res, _, _ := f.run(false, it)
		want(t, only(t, res), Failed, ReasonPolicy)
		if !exists(it.Path) {
			t.Error("an altered item was removed")
		}
	}
}

func TestFilesItemNeverAutoGoesToTheTrashWhenTheyPlanAcceptedIt(t *testing.T) {
	f := newFilesRun(t)
	it := f.file("Win.pvm/disk", "x")
	it.Risk = catalogue.RiskNeverAuto
	it.Path = filepath.Join(f.home, "Win.pvm", "disk")
	res, _, _ := f.run(false, it)
	want(t, only(t, res), Trashed, "")
}

// A document edited since the scan is refused as changed: size or modification time.
func TestFilesItemChangedSinceTheScanIsRefused(t *testing.T) {
	f := newFilesRun(t)
	edit := map[string]func(p string){
		"longer": func(p string) {
			if err := os.WriteFile(p, []byte("a longer content"), 0o644); err != nil {
				t.Fatal(err)
			}
			old := time.Now().Add(-365 * 24 * time.Hour)
			os.Chtimes(p, old, old) // the size alone differs
		},
		"touched": func(p string) {
			when := time.Now().Add(-300 * 24 * time.Hour)
			if err := os.Chtimes(p, when, when); err != nil { // the time alone differs
				t.Fatal(err)
			}
		},
		"same size and time to the second": func(p string) {
			st, _ := os.Stat(p)
			when := st.ModTime().Add(time.Nanosecond)
			if err := os.Chtimes(p, when, when); err != nil {
				t.Fatal(err)
			}
		},
	}
	for name, do := range edit {
		it := f.file(strings.ReplaceAll(name, " ", "_")+".txt", "short")
		do(it.Path)
		res, _, _ := f.run(false, it)
		want(t, only(t, res), Skipped, ReasonChanged)
		if !exists(it.Path) {
			t.Errorf("%s: the file was moved", name)
		}
	}
	// Replaced by another file of the same name: the identity changes.
	it := f.file("swap.txt", "one")
	os.Remove(it.Path)
	put(t, it.Path, "two")
	res, _, _ := f.run(false, it)
	want(t, only(t, res), Skipped, ReasonChanged)
	// Gone.
	it = f.file("gone.txt", "x")
	os.Remove(it.Path)
	res, _, _ = f.run(false, it)
	want(t, only(t, res), Skipped, ReasonGone)
}

// A file that became cloud-only since the scan is not moved.
func TestFilesItemThatBecameCloudOnlyIsRefused(t *testing.T) {
	f := newFilesRun(t)
	it := f.file("a.bin", "x")
	prev := lstatFiles
	lstatFiles = func(dir *fsx.Dir, name string) (fsx.Identity, unix.Stat_t, error) {
		id, st, err := dir.Lstat(name)
		st.Flags |= unix.SF_DATALESS
		return id, st, err
	}
	defer func() { lstatFiles = prev }()
	res, _, _ := f.run(false, it)
	want(t, only(t, res), Skipped, ReasonCloudOnly)
	if !exists(it.Path) || len(f.asks) != 0 {
		t.Errorf("exists %v, open lookups %d: the cloud check comes before the slow question", exists(it.Path), len(f.asks))
	}
}

// A file that changed within the window is refused, with the clock of the run and
// not the scan's, and with the window of the scan.
func TestFilesItemChangedLatelyIsRefused(t *testing.T) {
	f := newFilesRun(t)
	// A file just written: its modification time is now, and so is what the scan saw.
	p := filepath.Join(f.home, "fresh.bin")
	put(t, p, "x")
	it := f.itemFor("fresh.bin", false)
	f.h.now = time.Now().Add(3 * 24 * time.Hour)
	res, _, _ := f.run(false, it)
	want(t, only(t, res), Skipped, ReasonRecentlyChanged)
	if !exists(p) || len(f.asks) != 0 {
		t.Errorf("moved %v, open lookups %d: the slow question comes last", !exists(p), len(f.asks))
	}
	// The window of the scan: 2 days is over three days later, 7 is not.
	it.RecentDays = 2
	res, _, _ = f.run(false, it)
	want(t, only(t, res), Trashed, "")
	// The date added from the scan counts too.
	b := f.file("b.bin", "x")
	b.Added = f.h.now.Add(-time.Hour)
	prevAdded := addedFiles
	addedFiles = func(*fsx.Dir, string) (time.Time, bool, error) { return b.Added, true, nil } // the scan's date, as read now
	defer func() { addedFiles = prevAdded }()
	res, _, _ = f.run(false, b)
	want(t, only(t, res), Skipped, ReasonRecentlyChanged)
	// The window runs from the clock: the same file a month later is old.
	f.h.now = time.Now().Add(40 * 24 * time.Hour)
	b.Added = time.Now()
	res, _, _ = f.run(false, b)
	want(t, only(t, res), Trashed, "")
}

// The open files are asked at the run, in one pass for all its Files items, and
// an item that became open after the plan is refused.
func TestFilesItemOpenAfterThePlanIsRefused(t *testing.T) {
	f := newFilesRun(t)
	a, b := f.file("a.bin", "x"), f.file("b.bin", "y")
	f.open = func(ts []scanner.OpenTarget) []scanner.OpenState {
		out := make([]scanner.OpenState, len(ts))
		for i, t := range ts {
			if strings.HasSuffix(t.Paths[0], "b.bin") {
				out[i] = scanner.OpenState{By: "Pages"}
			}
		}
		return out
	}
	res, sum, _ := f.run(false, a, b)
	if len(f.asks) != 1 || len(f.asks[0]) != 2 || len(res) != 2 || sum.Trashed != 1 || sum.Skipped != 1 {
		t.Fatalf("asks %d, results %+v, summary %+v", len(f.asks), res, sum)
	}
	want(t, res[0], Trashed, "")
	want(t, res[1], Skipped, ReasonFileOpen)
	if res[1].Detail != "Pages has it open" || !exists(b.Path) || exists(a.Path) {
		t.Errorf("%+v", res[1])
	}
}

// One pass over the open files serves every Files item of a run, and a new one
// is taken only when the last is older than the refresh time, for the items still
// to go. Never one pass per item.
func TestFilesRunTakesOneLookForAllItemsAndRefreshesAtMostEveryFewSeconds(t *testing.T) {
	f := newFilesRun(t)
	var items []scanner.Item
	for i := 0; i < 30; i++ {
		items = append(items, f.file("many"+string(rune('a'+i%26))+string(rune('a'+i/26))+".bin", "x"))
	}
	res, sum, err := f.run(false, items...)
	if err != nil || sum.Trashed != 30 || len(res) != 30 {
		t.Fatalf("%v %+v", err, sum)
	}
	if len(f.asks) != 1 || len(f.asks[0]) != 30 {
		t.Fatalf("%d looks, the first for %d targets: want one look for all 30", len(f.asks), len(f.asks[0]))
	}

	// A clock that moves ten seconds with each item: the look is old by the next
	// item, so a new one is taken each time, for the items that are left.
	f.asks = nil
	now := time.Now()
	prevClock, prevRefresh := openClock, openRefresh
	openClock = func() time.Time { now = now.Add(10 * time.Second); return now }
	openRefresh = 15 * time.Second
	defer func() { openClock, openRefresh = prevClock, prevRefresh }()
	items = nil
	for i := 0; i < 6; i++ {
		items = append(items, f.file("slow"+string(rune('a'+i))+".bin", "x"))
	}
	f.run(false, items...)
	// The clock gives 10, 20, 30 ... seconds. The look of item 1 serves item 2
	// (10 s old), is renewed for item 3 (20 s old), serves item 4, is renewed for
	// item 5, serves item 6. Each look asks only about the items still to go.
	sizes := []int{}
	for _, ask := range f.asks {
		sizes = append(sizes, len(ask))
	}
	if len(sizes) != 3 || sizes[0] != 6 || sizes[1] != 4 || sizes[2] != 2 {
		t.Errorf("looks asked about %v items, want [6 4 2]", sizes)
	}
}

// The state of the first look is used for the items it covered, so an item's
// open state is not asked again within the refresh time.
func TestFilesRunUsesTheLookForEachItemOnce(t *testing.T) {
	f := newFilesRun(t)
	a, b := f.file("a.bin", "x"), f.file("b.bin", "y")
	f.run(true, a, b)
	if len(f.asks) != 1 {
		t.Errorf("%d looks for two items in one second", len(f.asks))
	}
}

// What could not be read is said in the detail, with the programs that refused.
func TestFilesItemOpenUnknownCarriesWhy(t *testing.T) {
	f := newFilesRun(t)
	it := f.file("a.bin", "x")
	f.open = func(ts []scanner.OpenTarget) []scanner.OpenState {
		return []scanner.OpenState{{Unknown: true, Why: "denied (refused by: Preview)"}}
	}
	res, _, _ := f.run(false, it)
	r := only(t, res)
	want(t, r, Skipped, ReasonOpenUnknown)
	if !strings.Contains(r.Detail, "Preview") {
		t.Errorf("detail %q", r.Detail)
	}
}

// A file that was moved out and made again since the scan has a new date added;
// it is refused as changed. The date is read through the parent's handle.
func TestFilesItemWithAnotherDateAddedIsRefused(t *testing.T) {
	f := newFilesRun(t)
	it := f.file("a.bin", "x")
	res, _, _ := f.run(true, it)
	want(t, only(t, res), Trashed, "")
	prev := addedFiles
	addedFiles = func(dir *fsx.Dir, name string) (time.Time, bool, error) {
		t, ok, err := dir.AddedTime(name)
		return t.Add(time.Second), ok, err
	}
	defer func() { addedFiles = prev }()
	res, _, _ = f.run(false, it)
	want(t, only(t, res), Skipped, ReasonChanged)
	if !exists(it.Path) {
		t.Error("the file was moved")
	}
	// A date that cannot be read is not the date seen: refused, never guessed.
	addedFiles = func(*fsx.Dir, string) (time.Time, bool, error) { return time.Time{}, false, unix.EIO }
	res, _, _ = f.run(false, it)
	want(t, only(t, res), Skipped, ReasonChanged)
}

// A file with the locked flag, or owned by another user, is not moved.
func TestFilesItemLockedOrOwnedByAnotherIsRefused(t *testing.T) {
	f := newFilesRun(t)
	it := f.file("locked.bin", "x")
	if err := unix.Chflags(it.Path, unix.UF_IMMUTABLE); err != nil {
		t.Skipf("cannot set the locked flag here: %v", err)
	}
	defer unix.Chflags(it.Path, 0)
	res, _, _ := f.run(false, it)
	want(t, only(t, res), Skipped, ReasonLocked)
	if !exists(it.Path) || len(f.asks) != 0 {
		t.Errorf("exists %v, lookups %d", exists(it.Path), len(f.asks))
	}
	unix.Chflags(it.Path, 0)

	other := f.file("other.bin", "x")
	prev := currentUID
	currentUID = func() uint32 { return uint32(os.Geteuid()) + 1 }
	defer func() { currentUID = prev }()
	res, _, _ = f.run(false, other)
	want(t, only(t, res), Skipped, ReasonLocked)
	if !exists(other.Path) {
		t.Error("the file of another user was moved")
	}
}

func TestFilesItemWhenNobodyCanSayItIsRefused(t *testing.T) {
	f := newFilesRun(t)
	it := f.file("a.bin", "x")
	f.open = func(ts []scanner.OpenTarget) []scanner.OpenState { return []scanner.OpenState{{Unknown: true}} }
	res, _, _ := f.run(false, it)
	want(t, only(t, res), Skipped, ReasonOpenUnknown)
	f.open = func(ts []scanner.OpenTarget) []scanner.OpenState { return nil }
	res, _, _ = f.run(false, it)
	want(t, only(t, res), Skipped, ReasonOpenUnknown)
	// No lookup wired: nobody can say.
	f.h.tweak = nil
	res, _, _ = f.run(false, it)
	want(t, only(t, res), Skipped, ReasonOpenUnknown)
	if !exists(it.Path) {
		t.Error("moved")
	}
}

// A package is looked at again as a whole: a file added or changed inside it
// since the scan makes it changed.
func TestFilesPackageChangedInsideIsRefused(t *testing.T) {
	f := newFilesRun(t)
	old := time.Now().Add(-365 * 24 * time.Hour)
	for _, rel := range []string{"Thing.app/Contents/a", "Thing.app/Contents/b"} {
		put(t, filepath.Join(f.home, rel), "content")
		os.Chtimes(filepath.Join(f.home, rel), old, old)
	}
	os.Chtimes(filepath.Join(f.home, "Thing.app/Contents"), old, old)
	os.Chtimes(filepath.Join(f.home, "Thing.app"), old, old)
	it := f.itemFor("Thing.app", true)
	if !it.Package || it.SizeOnDisk == 0 {
		t.Fatalf("%+v", it)
	}
	// Unchanged: it is moved, with one look at the open files, as a tree.
	res, _, _ := f.run(true, it)
	want(t, only(t, res), Trashed, "")
	if len(f.asks) != 1 || !f.asks[0][0].Tree {
		t.Errorf("asks %+v", f.asks)
	}
	// A file added.
	put(t, filepath.Join(f.home, "Thing.app/Contents/c"), "new")
	os.Chtimes(filepath.Join(f.home, "Thing.app/Contents/c"), old, old)
	os.Chtimes(filepath.Join(f.home, "Thing.app/Contents"), old, old)
	res, _, _ = f.run(false, it)
	want(t, only(t, res), Skipped, ReasonChanged)
	if !exists(it.Path) {
		t.Error("the package was moved")
	}
	// A file changed in place, folder times kept.
	it = f.itemFor("Thing.app", true)
	put(t, filepath.Join(f.home, "Thing.app/Contents/a"), "content!")
	os.Chtimes(filepath.Join(f.home, "Thing.app/Contents/a"), old.Add(time.Hour), old.Add(time.Hour))
	res, _, _ = f.run(false, it)
	want(t, only(t, res), Skipped, ReasonChanged)
	// Back as it was scanned, it goes.
	it = f.itemFor("Thing.app", true)
	res, _, _ = f.run(false, it)
	want(t, only(t, res), Trashed, "")
}

func TestFilesItemOfferedElsewhereIsSkipped(t *testing.T) {
	f := newFilesRun(t)
	it := f.file("setup.dmg", "x")
	it.Elsewhere = "cleanup"
	res, _, _ := f.run(false, it)
	want(t, only(t, res), Skipped, ReasonOfferedElsewhere)
	if !exists(it.Path) {
		t.Error("moved")
	}
}

// A plan that needs the person's count is not run for real without it. Nothing
// is moved, nothing is logged as run, and a dry run is not affected.
func TestFilesPlanThatNeedsTheCountDoesNotRunWithoutIt(t *testing.T) {
	f := newFilesRun(t)
	it := f.file("a.bin", "x")
	three := 3
	for _, c := range []struct {
		name  string
		count *int
		ok    bool
	}{{"missing", nil, false}, {"wrong", &three, false}} {
		f.h.logged = nil
		p := accept(it)
		p.Files = &plan.FilesPlan{Items: 1, CountRequired: true, CountNeeded: 1}
		p.ConfirmedCount = c.count
		_, sum, err := f.runPlan(p, false)
		if !errors.Is(err, plan.ErrCountMismatch) || sum.Trashed+sum.Skipped+sum.Failed != 0 || !exists(it.Path) || len(f.h.logged) != 0 {
			t.Errorf("%s: %v %+v", c.name, err, sum)
		}
		if _, _, err := f.runPlan(p, true); err != nil {
			t.Errorf("%s dry run: %v", c.name, err)
		}
	}
	one := 1
	p := accept(it)
	p.Files = &plan.FilesPlan{Items: 1, CountRequired: true, CountNeeded: 1}
	p.ConfirmedCount = &one
	res, _, err := f.runPlan(p, false)
	if err != nil {
		t.Fatal(err)
	}
	want(t, only(t, res), Trashed, "")
}
