//go:build preentest

package plan

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gitlab.com/koushamad/preen/core/catalogue"
	"gitlab.com/koushamad/preen/core/fsx"
	"gitlab.com/koushamad/preen/core/scanner"
)

// filesEnv is a planner over a session of hand-built Files items. The scan of
// Files has its own tests; here only the rules of the plan are looked at.
type filesEnv struct {
	*env
	items map[string]scanner.Item
	open  func(targets []scanner.OpenTarget) []scanner.OpenState
	asked [][]scanner.OpenTarget
}

func newFilesEnv(t *testing.T) *filesEnv {
	t.Helper()
	f := &filesEnv{env: newEnv(t, spec{name: "base"}), items: map[string]scanner.Item{}}
	f.open = func(ts []scanner.OpenTarget) []scanner.OpenState { return make([]scanner.OpenState, len(ts)) }
	f.p.d.OpenBy = func(_ context.Context, ts []scanner.OpenTarget) []scanner.OpenState {
		f.asked = append(f.asked, ts)
		return f.open(ts)
	}
	f.p.d.PackageName = func(name, _ string) bool { return strings.HasSuffix(name, ".app") || strings.HasSuffix(name, ".pvm") }
	f.p.session = func(string) (source, bool) {
		return fakeSession{items: f.items, state: scanner.Finished, ended: t0}, true
	}
	return f
}

// file adds a file item below the home that was last changed a year before the
// clock, and returns it. change adjusts it.
func (f *filesEnv) file(id, rel string, change ...func(*scanner.Item)) scanner.Item {
	it := scanner.Item{
		ID: id, Path: filepath.Join(f.home, filepath.FromSlash(rel)), Module: "files", Group: "large-old", RuleID: "files.large-old",
		Title: filepath.Base(rel), Risk: catalogue.RiskReview, Remove: catalogue.RemoveTrash,
		SizeOnDisk: 100 << 20, NominalSize: 100 << 20, Identity: fsx.Identity{Dev: 1, Ino: uint64(len(f.items) + 10)},
		FilesFields: scanner.FilesFields{
			Kind: "other", Newest: t0.Add(-365 * 24 * time.Hour), Modified: t0.Add(-365 * 24 * time.Hour), RecentDays: 7,
			Frees: 100 << 20, FreesKnown: true, FreesSolo: 100 << 20, FreesSoloKnown: true, SharesBlocks: scanner.SharesNone,
		},
	}
	for _, c := range change {
		c(&it)
	}
	f.items[id] = it
	return it
}

func (f *filesEnv) plan(req Request) (*Plan, error) {
	req.Session = "s"
	return f.p.Make(req)
}

func (f *filesEnv) one(t *testing.T, id string, confirmed ...bool) *Plan {
	t.Helper()
	req := Request{Items: []string{id}}
	if len(confirmed) > 0 && confirmed[0] {
		req.Confirmed = map[string]bool{id: true}
	}
	pl, err := f.plan(req)
	if err != nil {
		t.Fatal(err)
	}
	return pl
}

func TestFilesPlanAcceptsAReviewFileToTheTrash(t *testing.T) {
	f := newFilesEnv(t)
	f.file("a", "Movies/film.mov")
	pl := f.one(t, "a")
	if len(pl.Rejected) != 0 || len(pl.Accepted) != 1 || pl.Accepted[0].Action != ActionTrash {
		t.Fatalf("%+v", pl)
	}
	if pl.Files == nil || pl.Files.Items != 1 || pl.Files.OnDisk != 100<<20 || pl.Files.Frees != 100<<20 || pl.Files.CountRequired {
		t.Errorf("files part %+v", pl.Files)
	}
}

// Nothing in Files is deleted, whatever the request chose or the item says.
func TestFilesPlanNeverDeletes(t *testing.T) {
	f := newFilesEnv(t)
	f.file("a", "a.bin")
	// A run chosen as "delete permanently" still moves the Files item to the Trash.
	pl, err := f.plan(Request{Items: []string{"a"}, Removal: RemovalDeletePermanently})
	if err != nil || len(pl.Accepted) != 1 || pl.Accepted[0].Action != ActionTrash {
		t.Fatalf("%+v %v", pl, err)
	}
	for _, c := range []struct {
		name   string
		change func(*scanner.Item)
	}{
		{"delete", func(it *scanner.Item) { it.Remove = catalogue.RemoveDelete }},
		{"command", func(it *scanner.Item) { it.Remove = catalogue.RemoveCommand }},
		{"safe", func(it *scanner.Item) { it.Risk = catalogue.RiskSafe }},
		{"preselected", func(it *scanner.Item) { it.Preselected = true }},
	} {
		f.file("b", "b.bin", c.change)
		pl := f.one(t, "b")
		if len(pl.Accepted) != 0 || len(pl.Rejected) != 1 || pl.Rejected[0].Reason != ReasonPolicy {
			t.Errorf("%s: %+v", c.name, pl)
		}
	}
	// The one rule of the design says no, also for an entry that asks for it.
	entry := func(string) (catalogue.Entry, bool) {
		return catalogue.Entry{Module: "files", Risk: catalogue.RiskReview, Remove: catalogue.RemoveTrash, CanDeletePermanently: true}, true
	}
	if PermanentAllowed(f.items["a"], entry) {
		t.Error("PermanentAllowed says a Files item may be deleted")
	}
}

func TestFilesPlanNeverAutoNeedsItsOwnYes(t *testing.T) {
	f := newFilesEnv(t)
	f.file("vm", "Parallels/Win.pvm", func(it *scanner.Item) { it.Risk = catalogue.RiskNeverAuto; it.Package = true })
	pl := f.one(t, "vm")
	if len(pl.Rejected) != 1 || pl.Rejected[0].Reason != ReasonNeedsConfirmation {
		t.Fatalf("%+v", pl)
	}
	pl = f.one(t, "vm", true)
	if len(pl.Accepted) != 1 || pl.Accepted[0].Action != ActionTrash {
		t.Fatalf("%+v", pl)
	}
}

func TestFilesPlanRefusesAnOpenFile(t *testing.T) {
	f := newFilesEnv(t)
	f.file("held", "held.mov")
	f.file("free", "free.mov")
	f.open = func(ts []scanner.OpenTarget) []scanner.OpenState {
		out := make([]scanner.OpenState, len(ts))
		for i, tg := range ts {
			if strings.HasSuffix(tg.Paths[0], "held.mov") {
				out[i].By = "Final Cut Pro"
			}
		}
		return out
	}
	pl, err := f.plan(Request{Items: []string{"held", "free"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(pl.Accepted) != 1 || pl.Accepted[0].Item.ID != "free" || len(pl.Rejected) != 1 {
		t.Fatalf("%+v", pl)
	}
	r := pl.Rejected[0]
	if r.Reason != ReasonFileOpen || !strings.Contains(r.Detail, "Final Cut Pro has it open") {
		t.Errorf("%+v", r)
	}
	// One look at the open files for the whole plan, with both forms of the path
	// and the identity of each item.
	if len(f.asked) != 1 || len(f.asked[0]) != 2 {
		t.Fatalf("lookups %d", len(f.asked))
	}
	for _, tg := range f.asked[0] {
		if tg.Ino == 0 || tg.Dev != 1 || tg.Tree || len(tg.Paths) == 0 {
			t.Errorf("target %+v", tg)
		}
	}
}

func TestFilesPlanAsksForAPackageAsATree(t *testing.T) {
	f := newFilesEnv(t)
	f.file("pkg", "Stuff/Thing.app", func(it *scanner.Item) { it.Package = true })
	f.one(t, "pkg")
	if len(f.asked) != 1 || !f.asked[0][0].Tree {
		t.Errorf("targets %+v", f.asked)
	}
}

// Without a look that could be completed, nobody can say that nothing has the
// item open, and the item is refused.
func TestFilesPlanRefusesWhenNobodyCanSay(t *testing.T) {
	f := newFilesEnv(t)
	f.file("a", "a.bin")
	f.open = func(ts []scanner.OpenTarget) []scanner.OpenState {
		out := make([]scanner.OpenState, len(ts))
		out[0].Unknown = true
		return out
	}
	pl := f.one(t, "a")
	if len(pl.Rejected) != 1 || pl.Rejected[0].Reason != ReasonOpenUnknown {
		t.Fatalf("%+v", pl)
	}
	// A lookup that answers fewer states than asked, and no lookup at all.
	f.open = func(ts []scanner.OpenTarget) []scanner.OpenState { return nil }
	if pl := f.one(t, "a"); len(pl.Rejected) != 1 || pl.Rejected[0].Reason != ReasonOpenUnknown {
		t.Errorf("short answer: %+v", pl)
	}
	f.p.d.OpenBy = nil
	if pl := f.one(t, "a"); len(pl.Rejected) != 1 || pl.Rejected[0].Reason != ReasonOpenUnknown {
		t.Errorf("no lookup: %+v", pl)
	}
}

// The window of the recent rule runs from the clock of the plan and from the
// window of the scan: 1 to 90 days, 7 when the scan said none.
func TestFilesPlanRecentWindowEdges(t *testing.T) {
	day := 24 * time.Hour
	for _, c := range []struct {
		name   string
		days   int
		age    time.Duration
		recent bool
	}{
		{"just inside the default window", 0, 7*day - time.Second, true},
		{"exactly the default window", 0, 7 * day, false},
		{"just outside", 7, 7*day + time.Second, false},
		{"one day, inside", 1, day - time.Second, true},
		{"one day, outside", 1, day, false},
		{"ninety days, inside", 90, 90*day - time.Second, true},
		{"ninety days, outside", 90, 90 * day, false},
		{"more than ninety is held at ninety", 400, 91 * day, false},
		{"changed just now", 7, 0, true},
	} {
		f := newFilesEnv(t)
		f.file("a", "a.bin", func(it *scanner.Item) { it.Newest, it.RecentDays = t0.Add(-c.age), c.days })
		pl := f.one(t, "a")
		got := len(pl.Rejected) == 1 && pl.Rejected[0].Reason == ReasonRecentlyChanged
		if got != c.recent || !got && len(pl.Accepted) != 1 {
			t.Errorf("%s: recent %v, want %v (%+v)", c.name, got, c.recent, pl)
		}
	}
	// Today's clock decides, not the scan's: a file that was old at the scan and is
	// recent at the plan (the clock went back) is refused; a date that is not known
	// counts as recent.
	f := newFilesEnv(t)
	f.file("a", "a.bin", func(it *scanner.Item) { it.Newest = time.Time{} })
	if pl := f.one(t, "a"); len(pl.Rejected) != 1 || pl.Rejected[0].Reason != ReasonRecentlyChanged {
		t.Errorf("unknown date: %+v", pl)
	}
	f.file("b", "b.bin", func(it *scanner.Item) { it.Newest = t0.Add(time.Hour) })
	if pl := f.one(t, "b"); len(pl.Rejected) != 1 || pl.Rejected[0].Reason != ReasonRecentlyChanged {
		t.Errorf("future date: %+v", pl)
	}
}

func TestFilesPlanRefusesWhatAnotherModuleOffers(t *testing.T) {
	f := newFilesEnv(t)
	f.file("a", "Downloads/setup.dmg", func(it *scanner.Item) { it.Elsewhere = "cleanup" })
	pl := f.one(t, "a")
	if len(pl.Rejected) != 1 || pl.Rejected[0].Reason != ReasonOfferedElsewhere || !strings.Contains(pl.Rejected[0].Detail, "cleanup") {
		t.Errorf("%+v", pl)
	}
}

// One path is one item: a second id for the same path is left out.
func TestFilesPlanOnePathOneItem(t *testing.T) {
	f := newFilesEnv(t)
	f.file("a", "Movies/film.mov")
	f.file("b", "Movies/film.mov")
	f.file("c", "movies/FILM.mov") // the same file for a case-insensitive volume
	pl, err := f.plan(Request{Items: []string{"a", "b", "c"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(pl.Accepted) != 1 || pl.Accepted[0].Item.ID != "a" || len(pl.Rejected) != 2 {
		t.Fatalf("%+v", pl)
	}
	for _, r := range pl.Rejected {
		if r.Reason != ReasonDuplicatePath {
			t.Errorf("%+v", r)
		}
	}
}

func TestFilesPlanRefusesPathsOutsideWhatFilesOffers(t *testing.T) {
	f := newFilesEnv(t)
	for _, rel := range []string{
		"Library/Caches/x/big.bin", "Applications/Tool/big.bin", ".hidden/big.bin", "ok/.git/big.bin", "ok/.dot.bin",
		"Stuff/Thing.app/Contents/big.bin", "Parallels/Win.pvm/disk.bin", "app/node_modules/dep/native.node",
	} {
		f.file("x", rel)
		pl := f.one(t, "x")
		if len(pl.Accepted) != 0 || len(pl.Rejected) != 1 || pl.Rejected[0].Reason != ReasonProtected {
			t.Errorf("%s: %+v", rel, pl)
		}
	}
	// The package itself, and a folder named like Library deeper down, are fine.
	for _, rel := range []string{"Stuff/Thing.app", "Stuff/Library/big.bin", "Stuff/Applications/big.bin"} {
		f.file("y", rel)
		if pl := f.one(t, "y"); len(pl.Accepted) != 1 {
			t.Errorf("%s: %+v", rel, pl)
		}
	}
	// A path outside the home.
	f.file("z", "x")
	it := f.items["z"]
	it.Path = "/etc/big.bin"
	f.items["z"] = it
	if pl := f.one(t, "z"); len(pl.Accepted) != 0 {
		t.Errorf("outside the home: %+v", pl)
	}
}

func TestFilesPlanHoldsAtMost500Items(t *testing.T) {
	f := newFilesEnv(t)
	var ids []string
	for i := 0; i < 501; i++ {
		id := fmt.Sprintf("i%03d", i)
		f.file(id, fmt.Sprintf("many/f%03d.bin", i))
		ids = append(ids, id)
	}
	if pl, err := f.plan(Request{Items: ids}); !errors.Is(err, ErrFilesTooMany) || pl != nil {
		t.Errorf("501 items: %v %v", pl, err)
	}
	pl, err := f.plan(Request{Items: ids[:500]})
	if err != nil || len(pl.Accepted) != 500 {
		t.Fatalf("500 items: %v", err)
	}
	if len(f.asked) != 1 {
		t.Errorf("lookups of open files: %d", len(f.asked))
	}
}

// 25 accepted items, or 10 GB (decimal, as Preen prints sizes) on disk, need the
// person's count.
func TestFilesPlanNeedsTheCountAtTheEdges(t *testing.T) {
	make := func(n int, size int64) *Plan {
		f := newFilesEnv(t)
		var ids []string
		for i := 0; i < n; i++ {
			id := fmt.Sprintf("i%03d", i)
			f.file(id, fmt.Sprintf("many/f%03d.bin", i), func(it *scanner.Item) { it.SizeOnDisk = size })
			ids = append(ids, id)
		}
		pl, err := f.plan(Request{Items: ids})
		if err != nil {
			t.Fatal(err)
		}
		return pl
	}
	for _, c := range []struct {
		name string
		n    int
		size int64
		need bool
	}{
		{"24 small items", 24, 1 << 20, false},
		{"25 small items", 25, 1 << 20, true},
		{"one item just under 10 GB", 1, 10_000_000_000 - 1, false},
		{"one item of 10 GB", 1, 10_000_000_000, true},
		{"two items adding up to 10 GB", 2, 5_000_000_000, true},
		{"one item of 10 GiB is over 10 GB", 1, 10 << 30, true},
	} {
		pl := make(c.n, c.size)
		if pl.Files == nil || pl.Files.CountRequired != c.need {
			t.Errorf("%s: %+v", c.name, pl.Files)
			continue
		}
		err := CheckCount(pl)
		if c.need && !errors.Is(err, ErrCountMismatch) || !c.need && err != nil {
			t.Errorf("%s: CheckCount %v", c.name, err)
		}
		if c.need && pl.Files.CountNeeded != c.n {
			t.Errorf("%s: needs %d", c.name, pl.Files.CountNeeded)
		}
	}
}

func TestFilesPlanCountMustEqualTheAcceptedItems(t *testing.T) {
	f := newFilesEnv(t)
	var ids []string
	for i := 0; i < 26; i++ {
		id := fmt.Sprintf("i%03d", i)
		f.file(id, fmt.Sprintf("many/f%03d.bin", i))
		ids = append(ids, id)
	}
	// One of the 26 is refused, so the plan removes 25 and needs 25.
	f.file("i000", "many/f000.bin", func(it *scanner.Item) { it.Elsewhere = "cleanup" })
	for _, c := range []struct {
		name  string
		count *int
		ok    bool
	}{
		{"missing", nil, false}, {"zero", ptr(0), false}, {"the items asked for", ptr(26), false},
		{"one too few", ptr(24), false}, {"the accepted items", ptr(25), true},
	} {
		pl, err := f.plan(Request{Items: ids, ConfirmedCount: c.count})
		if err != nil {
			t.Fatal(err)
		}
		if len(pl.Accepted) != 25 || pl.Files == nil || !pl.Files.CountRequired {
			t.Fatalf("%s: %+v", c.name, pl)
		}
		if err := CheckCount(pl); (err == nil) != c.ok {
			t.Errorf("%s: CheckCount %v", c.name, err)
		}
		// The stored plan keeps the count too.
		taken, err := f.p.Take(pl.ID)
		if err != nil || CheckCount(taken) == nil != c.ok {
			t.Errorf("%s: taken %v", c.name, err)
		}
	}
	// A plan that needs no count passes whatever number it carries.
	g := newFilesEnv(t)
	g.file("a", "a.bin")
	pl, _ := g.plan(Request{Items: []string{"a"}, ConfirmedCount: ptr(99)})
	if err := CheckCount(pl); err != nil {
		t.Errorf("a small plan with a count: %v", err)
	}
	if err := CheckCount(nil); err != nil {
		t.Error(err)
	}
}

func ptr(n int) *int { return &n }

// Other modules' plans are untouched: no Files part, no count.
func TestPlanWithoutFilesItemsHasNoFilesPart(t *testing.T) {
	e := newEnv(t, spec{name: "a"})
	pl := e.mustMake([]string{"a"})
	if pl.Files != nil || pl.ConfirmedCount != nil {
		t.Errorf("%+v %v", pl.Files, pl.ConfirmedCount)
	}
}

// The totals of the plan are the ones of scanner.FilesTotals: two names of one
// file free the file once.
func TestFilesPlanTotalsCountHardLinkedNamesOnce(t *testing.T) {
	f := newFilesEnv(t)
	link := func(it *scanner.Item) {
		it.Identity.Ino = 77
		it.HardLinks, it.Frees = 1, 0
		it.SizeOnDisk = 4 << 20
		it.FreesSolo = 4 << 20
	}
	f.file("a", "linked/a.bin", link)
	f.file("b", "linked/b.bin", link)
	pl, err := f.plan(Request{Items: []string{"a", "b"}})
	if err != nil {
		t.Fatal(err)
	}
	if pl.Files == nil || pl.Files.Items != 2 || pl.Files.Files != 1 || pl.Files.OnDisk != 4<<20 || pl.Files.Frees != 4<<20 || pl.Files.FreesAtLeast {
		t.Errorf("%+v", pl.Files)
	}
}

// A partial package is refused as any partial item is.
func TestFilesPlanRefusesAPartialPackage(t *testing.T) {
	f := newFilesEnv(t)
	f.file("a", "Stuff/Thing.app", func(it *scanner.Item) { it.Package, it.Partial = true, true })
	if pl := f.one(t, "a"); len(pl.Rejected) != 1 || pl.Rejected[0].Reason != ReasonPartial {
		t.Errorf("%+v", pl)
	}
}

// Review finding 2: a folder with the package bit or one the system calls a
// package is refused as a parent, through the one function that says so, which
// is asked with the full path.
func TestFilesPlanRefusesAFileInsideAPackageTheNameDoesNotShow(t *testing.T) {
	f := newFilesEnv(t)
	var asked []string
	f.p.d.PackageName = func(name, full string) bool {
		asked = append(asked, full)
		return name == "Novel"
	}
	f.file("a", "Writing/Novel/part1.bin")
	pl := f.one(t, "a")
	if len(pl.Accepted) != 0 || len(pl.Rejected) != 1 || pl.Rejected[0].Reason != ReasonProtected {
		t.Fatalf("%+v", pl)
	}
	want := f.home + "/Writing/Novel"
	found := false
	for _, a := range asked {
		found = found || a == want
	}
	if !found {
		t.Errorf("asked about %v, want the full path %s among them", asked, want)
	}
	f.file("b", "Writing/Plain/part1.bin")
	if pl := f.one(t, "b"); len(pl.Accepted) != 1 {
		t.Errorf("a plain folder: %+v", pl)
	}
}

// Review note 9: the open-file target holds the data volume's form of the path.
func TestFilesPlanAsksWithTheDataVolumeForm(t *testing.T) {
	f := newFilesEnv(t)
	f.file("pkg", "Stuff/Thing.app", func(it *scanner.Item) { it.Package = true })
	f.one(t, "pkg")
	if len(f.asked) != 1 {
		t.Fatalf("%+v", f.asked)
	}
	var data bool
	for _, p := range f.asked[0][0].Paths {
		data = data || strings.HasPrefix(p, scanner.DataVolume+"/")
	}
	if !data {
		t.Errorf("paths %v", f.asked[0][0].Paths)
	}
}

// Review note 9: a locked file, or one owned by another user, is refused with the
// reason, and listed as a refusal rather than failing at the move.
func TestFilesPlanRefusesLockedAndForeignFiles(t *testing.T) {
	f := newFilesEnv(t)
	for locked, detail := range map[string]string{scanner.LockedFlag: "locked flag", scanner.LockedOwner: "another user"} {
		l := locked
		f.file("a", "a.bin", func(it *scanner.Item) { it.Locked = l })
		pl := f.one(t, "a")
		if len(pl.Accepted) != 0 || len(pl.Rejected) != 1 || pl.Rejected[0].Reason != ReasonLocked || !strings.Contains(pl.Rejected[0].Detail, detail) {
			t.Errorf("%s: %+v", locked, pl)
		}
	}
}

// Review finding 1: the reason that the look could not be completed names the
// programs that refused.
func TestFilesPlanOpenUnknownDetailCarriesWhy(t *testing.T) {
	f := newFilesEnv(t)
	f.file("a", "a.bin")
	f.open = func(ts []scanner.OpenTarget) []scanner.OpenState {
		out := make([]scanner.OpenState, len(ts))
		out[0] = scanner.OpenState{Unknown: true, Why: "denied (refused by: Preview)"}
		return out
	}
	pl := f.one(t, "a")
	if len(pl.Rejected) != 1 || !strings.Contains(pl.Rejected[0].Detail, "refused by: Preview") {
		t.Errorf("%+v", pl.Rejected)
	}
}

// Review finding 4: the plan says once that other users' and the system's
// programs cannot be seen, and when the space comes back.
func TestFilesPlanCarriesTheOpenNoteAndTheSpaceNote(t *testing.T) {
	f := newFilesEnv(t)
	f.file("a", "a.bin")
	pl := f.one(t, "a")
	if pl.Files == nil || pl.Files.OpenNote != OpenNote || !strings.Contains(OpenNote, "other users") || !strings.Contains(OpenNote, "system") {
		t.Errorf("%+v", pl.Files)
	}
	if !strings.Contains(pl.Files.SpaceNote, "snapshots") || !strings.Contains(pl.Files.SpaceNote, "Trash is emptied") {
		t.Errorf("space note %q", pl.Files.SpaceNote)
	}
}

// Review note 9: an item held by another module inside a package says so.
func TestFilesPlanRefusesAPackageThatHoldsAnotherModulesItem(t *testing.T) {
	f := newFilesEnv(t)
	f.file("a", "Stuff/Pack.bundle", func(it *scanner.Item) { it.Package, it.Elsewhere, it.ElsewhereInside = true, "cleanup", true })
	pl := f.one(t, "a")
	if len(pl.Rejected) != 1 || pl.Rejected[0].Reason != ReasonOfferedElsewhere || !strings.Contains(pl.Rejected[0].Detail, "holds an item that cleanup offers") {
		t.Errorf("%+v", pl.Rejected)
	}
}
