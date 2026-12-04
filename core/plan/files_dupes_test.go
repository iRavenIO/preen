//go:build preentest

package plan

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"gitlab.com/koushamad/preen/core/catalogue"
	"gitlab.com/koushamad/preen/core/fsx"
	"gitlab.com/koushamad/preen/core/paths"
	"gitlab.com/koushamad/preen/core/scanner"
)

// dupItem adds a copy of a group of equal files.
func (f *filesEnv) dupItem(id, rel, group string, keep bool, change ...func(*scanner.Item)) scanner.Item {
	all := append([]func(*scanner.Item){func(it *scanner.Item) {
		it.Group, it.RuleID, it.DupGroup, it.DupKeep = "duplicates", "files.duplicates", group, keep
		it.NominalSize = 200_000
		it.Modified = t0.Add(-300 * 24 * time.Hour)
		it.Identity = fsx.Identity{Dev: 1, Ino: uint64(len(f.items) + 100), Type: 0x8000, Birth: t0.Add(-400 * 24 * time.Hour)}
	}}, change...)
	return f.file(id, rel, all...)
}

func rejectedWith(pl *Plan, r Reason) []string {
	var ids []string
	for _, x := range pl.Rejected {
		if x.Reason == r {
			ids = append(ids, x.ItemID)
		}
	}
	return ids
}

// A plan that leaves one copy of the group in place accepts the others, and each
// carries the copy that stays as the scan saw it.
func TestDupPlanLeavesACopyAndCarriesIt(t *testing.T) {
	f := newFilesEnv(t)
	f.dupItem("a", "Documents/a.bin", "g1", true)
	f.dupItem("b", "Pictures/b.bin", "g1", false)
	c := f.dupItem("c", "Music/c.bin", "g1", false)
	pl, err := f.plan(Request{Items: []string{"b", "c"}})
	if err != nil {
		t.Fatal(err)
	}
	if got := acceptedIDs(pl); !reflect.DeepEqual(got, []string{"b", "c"}) || len(pl.Rejected) != 0 {
		t.Fatalf("accepted %v rejected %+v", got, pl.Rejected)
	}
	a := f.items["a"]
	want := []StayCopy{{ItemID: "a", Path: a.Path, Ident: a.Identity, Size: a.NominalSize, Mtime: a.Modified}}
	for _, acc := range pl.Accepted {
		if !reflect.DeepEqual(acc.Stays, want) {
			t.Errorf("%s: stays %+v, want %+v", acc.Item.ID, acc.Stays, want)
		}
		if acc.Action != ActionTrash {
			t.Errorf("%s: action %q", acc.Item.ID, acc.Action)
		}
	}
	// The stored plan, which is the one the executor takes, carries them too.
	got, err := f.p.Take(pl.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Accepted) != 2 || !reflect.DeepEqual(got.Accepted[1].Stays, want) {
		t.Errorf("taken plan: %+v", got.Accepted)
	}
	_ = c
}

// The kept copy comes first among the copies that stay.
func TestDupPlanStaysListTheKeptCopyFirst(t *testing.T) {
	f := newFilesEnv(t)
	f.dupItem("a", "Documents/a.bin", "g1", false)
	f.dupItem("k", "Zebra/k.bin", "g1", true)
	f.dupItem("m", "Music/m.bin", "g1", false)
	pl, err := f.plan(Request{Items: []string{"m"}})
	if err != nil || len(pl.Accepted) != 1 {
		t.Fatalf("%+v %v", pl, err)
	}
	var ids []string
	for _, s := range pl.Accepted[0].Stays {
		ids = append(ids, s.ItemID)
	}
	if !reflect.DeepEqual(ids, []string{"k", "a"}) {
		t.Errorf("stays %v", ids)
	}
}

// Last copy: a plan that would remove every copy of the group refuses every
// accepted copy of it, not one of them.
func TestDupPlanRefusesTheWholeGroupWhenNoCopyStays(t *testing.T) {
	f := newFilesEnv(t)
	f.dupItem("a", "Documents/a.bin", "g1", true)
	f.dupItem("b", "Pictures/b.bin", "g1", false)
	f.dupItem("c", "Music/c.bin", "g1", false)
	f.dupItem("x", "Documents/x.bin", "g2", true)
	f.dupItem("y", "Pictures/y.bin", "g2", false)
	f.file("p", "Documents/plain.bin")
	pl, err := f.plan(Request{Items: []string{"a", "b", "c", "x", "p"}})
	if err != nil {
		t.Fatal(err)
	}
	if got := rejectedWith(pl, ReasonLastCopy); !reflect.DeepEqual(got, []string{"a", "b", "c"}) {
		t.Errorf("refused as last-copy: %v (all: %+v)", got, pl.Rejected)
	}
	// The other group has a copy that stays, and the plain file is not a copy.
	if got := acceptedIDs(pl); !reflect.DeepEqual(got, []string{"x", "p"}) {
		t.Errorf("accepted %v", got)
	}
	// Two copies, both asked for: both go, as last-copy.
	pl, err = f.plan(Request{Items: []string{"x", "y"}})
	if err != nil || len(pl.Accepted) != 0 || len(rejectedWith(pl, ReasonLastCopy)) != 2 {
		t.Fatalf("%+v %v", pl, err)
	}
}

// A copy that another rule refused is not removed, so it stays: it counts as the
// copy that stays, and the others are accepted.
func TestDupPlanARefusedCopyStays(t *testing.T) {
	f := newFilesEnv(t)
	f.dupItem("a", "Documents/a.bin", "g1", true, func(it *scanner.Item) { it.Locked = scanner.LockedFlag })
	f.dupItem("b", "Pictures/b.bin", "g1", false)
	pl, err := f.plan(Request{Items: []string{"a", "b"}})
	if err != nil {
		t.Fatal(err)
	}
	if got := acceptedIDs(pl); !reflect.DeepEqual(got, []string{"b"}) || len(pl.Accepted[0].Stays) != 1 || pl.Accepted[0].Stays[0].ItemID != "a" {
		t.Fatalf("accepted %v, rejected %+v", got, pl.Rejected)
	}
}

// A session that cannot list the members of a group leaves no copy known to stay.
type noListSession struct{ fakeSession }

func (noListSession) Items() {}

func TestDupPlanWithoutTheMembersRefuses(t *testing.T) {
	f := newFilesEnv(t)
	f.dupItem("a", "Documents/a.bin", "g1", true)
	f.dupItem("b", "Pictures/b.bin", "g1", false)
	f.p.session = func(string) (source, bool) {
		return noListSession{fakeSession{items: f.items, state: scanner.Finished, ended: t0}}, true
	}
	pl, err := f.plan(Request{Items: []string{"b"}})
	if err != nil || len(pl.Accepted) != 0 || len(rejectedWith(pl, ReasonLastCopy)) != 1 {
		t.Fatalf("%+v %v", pl, err)
	}
}

// The copies that stay come from the session, not from the request: an item that
// is in no group carries none.
func TestDupPlanPlainItemsCarryNoStays(t *testing.T) {
	f := newFilesEnv(t)
	f.file("p", "Documents/plain.bin")
	pl := f.one(t, "p")
	if len(pl.Accepted) != 1 || pl.Accepted[0].Stays != nil {
		t.Fatalf("%+v", pl.Accepted)
	}
}

// A duplicate is never permanently deleted: a run chosen as "delete permanently"
// still moves it to the Trash, and the kind is not on the permanent list.
func TestDupPlanGoesToTheTrashEvenWhenPermanentIsChosen(t *testing.T) {
	f := newFilesEnv(t)
	f.dupItem("a", "Documents/a.bin", "g1", true)
	f.dupItem("b", "Pictures/b.bin", "g1", false)
	pl, err := f.plan(Request{Items: []string{"b"}, Removal: RemovalDeletePermanently})
	if err != nil || len(pl.Accepted) != 1 || pl.Accepted[0].Action != ActionTrash {
		t.Fatalf("%+v %v", pl, err)
	}
	entry := func(string) (catalogue.Entry, bool) {
		return catalogue.Entry{Module: "files", Risk: catalogue.RiskReview, Remove: catalogue.RemoveTrash, CanDeletePermanently: true}, true
	}
	if PermanentAllowed(f.items["b"], entry) {
		t.Error("PermanentAllowed says a duplicate may be deleted")
	}
}

// The plan's totals count a clone family once, as for any Files items; two
// copies that share their blocks with a third that stays free nothing.
func TestDupPlanTotalsPerCloneFamily(t *testing.T) {
	f := newFilesEnv(t)
	clone := func(it *scanner.Item) {
		it.CloneID, it.CloneRefs, it.SharesBlocks = 77, 3, scanner.SharesAll
		it.Frees, it.FreesKnown, it.FreesSolo, it.FreesSoloKnown = 0, true, 0, true
		it.SizeOnDisk = 1000
	}
	f.dupItem("a", "Documents/a.bin", "g1", true, clone)
	f.dupItem("b", "Pictures/b.bin", "g1", false, clone)
	f.dupItem("c", "Music/c.bin", "g1", false, clone)
	pl, err := f.plan(Request{Items: []string{"b", "c"}})
	if err != nil || pl.Files == nil {
		t.Fatalf("%+v %v", pl, err)
	}
	if pl.Files.Frees != 0 || pl.Files.FreesAtLeast || pl.Files.OnDisk != 2000 {
		t.Errorf("totals %+v", pl.Files)
	}
}

// dupSession scans a fake home with three copies and one other file.
func dupSession(t *testing.T) (*scanner.Session, map[string]scanner.Item) {
	t.Helper()
	home := t.TempDir()
	t.Cleanup(paths.SetRootForTest(home))
	t.Cleanup(scanner.SetLastUsedForTest(func(string) (time.Time, bool) { return time.Time{}, false }))
	write := func(rel string, seed byte) {
		p := filepath.Join(home, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		b := make([]byte, 150_000)
		for i := range b {
			b[i] = byte(i*3) + seed
		}
		if err := os.WriteFile(p, b, 0o644); err != nil {
			t.Fatal(err)
		}
		old := time.Now().Add(-400 * 24 * time.Hour)
		os.Chtimes(p, old, old)
	}
	write("Documents/a.bin", 1)
	write("Pictures/b.bin", 1)
	write("Music/c.bin", 1)
	write("Documents/other.bin", 2)
	write("Documents/other2.bin", 2)
	cat, err := catalogue.Default()
	if err != nil {
		t.Fatal(err)
	}
	sc := &scanner.Scanner{Catalogue: cat, Now: func() time.Time { return time.Now().Add(100 * 24 * time.Hour) },
		Policy: func() error { return nil },
		Open: func(_ context.Context, ts []scanner.OpenTarget) []scanner.OpenState {
			return make([]scanner.OpenState, len(ts))
		}}
	sess, err := sc.ScanWith(context.Background(), []string{"files"},
		scanner.ScanOptions{Files: scanner.FilesOptions{MinSize: 50_000_000, Duplicates: true}}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	items := map[string]scanner.Item{}
	for _, it := range sess.Items() {
		items[filepath.Base(it.Path)] = it
	}
	return sess, items
}

// --dup-group with --keep selects the other copies of that group and nothing else.
func TestSelectDupGroupKeepSelectsTheOthers(t *testing.T) {
	sess, items := dupSession(t)
	if len(items) != 5 {
		t.Fatalf("%d items", len(items))
	}
	g := items["a.bin"].DupGroup
	ids := func(names ...string) []string {
		var out []string
		for _, n := range names {
			out = append(out, items[n].ID)
		}
		return out
	}
	sameSet := func(got, want []string) bool {
		m := map[string]int{}
		for _, x := range got {
			m[x]++
		}
		for _, x := range want {
			m[x]--
		}
		for _, n := range m {
			if n != 0 {
				return false
			}
		}
		return true
	}
	// By item id.
	res := SelectResult(sess, Selection{DupGroup: g, Keep: items["a.bin"].ID})
	if !sameSet(res.IDs, ids("b.bin", "c.bin")) || len(res.Unmatched) != 0 || res.DupNoKeep != "" {
		t.Errorf("by id: %+v", res)
	}
	// By exact path.
	res = SelectResult(sess, Selection{DupGroup: g, Keep: items["c.bin"].Path})
	if !sameSet(res.IDs, ids("a.bin", "b.bin")) || len(res.Unmatched) != 0 {
		t.Errorf("by path: %+v", res)
	}
	// The other group is not touched.
	for _, id := range res.IDs {
		if it, _ := sess.Item(id); it.DupGroup != g {
			t.Errorf("%s is not in the group", it.Path)
		}
	}
	// No Keep: nothing is selected, and the result says so.
	res = SelectResult(sess, Selection{DupGroup: g})
	if len(res.IDs) != 0 || res.DupNoKeep != g {
		t.Errorf("no keep: %+v", res)
	}
	if ids, unmatched := Select(sess, Selection{DupGroup: g}); len(ids) != 0 || len(unmatched) != 1 || unmatched[0].Kind != "keep" {
		t.Errorf("Select without keep: %v %v", ids, unmatched)
	}
	// A keep that is not a copy of the group, or an unknown group, names nothing.
	for name, sel := range map[string]Selection{
		"keep in another group": {DupGroup: g, Keep: items["other.bin"].ID},
		"keep path elsewhere":   {DupGroup: g, Keep: items["other.bin"].Path},
		"keep unknown":          {DupGroup: g, Keep: "nope"},
		"keep relative path":    {DupGroup: g, Keep: "Documents/a.bin"},
		"unknown group":         {DupGroup: "nope", Keep: items["a.bin"].ID},
		"keep without group":    {Keep: items["a.bin"].ID},
	} {
		res := SelectResult(sess, sel)
		if len(res.IDs) != 0 || len(res.Unmatched) != 1 {
			t.Errorf("%s: %+v", name, res)
		}
	}
	// The whole-module selectors still pick nothing in this module.
	if res := SelectResult(sess, Selection{Groups: []string{"duplicates"}}); len(res.IDs) != 0 || len(res.Refused) != 1 {
		t.Errorf("group duplicates: %+v", res)
	}
}

// The selection of the others, made into a plan, leaves the kept copy; selecting
// the whole group gets last-copy.
func TestSelectDupGroupThenPlan(t *testing.T) {
	sess, items := dupSession(t)
	g := items["a.bin"].DupGroup
	// The planner of the fake environment reads the same fake home as the scan.
	f := newFilesEnv(t)
	f.items = map[string]scanner.Item{}
	for _, it := range sess.Items() {
		it.Path = filepath.Join(f.home, filepath.Base(filepath.Dir(it.Path)), filepath.Base(it.Path))
		it.Newest, it.Modified, it.Added = t0.Add(-365*24*time.Hour), t0.Add(-365*24*time.Hour), time.Time{}
		f.items[it.ID] = it
	}
	sel := SelectResult(sess, Selection{DupGroup: g, Keep: items["a.bin"].ID})
	pl, err := f.plan(Request{Items: sel.IDs})
	if err != nil || len(pl.Accepted) != 2 || len(pl.Rejected) != 0 {
		t.Fatalf("%+v %v", pl, err)
	}
	all := SelectResult(sess, Selection{Named: []string{items["a.bin"].ID, items["b.bin"].ID, items["c.bin"].ID}})
	pl, err = f.plan(Request{Items: all.IDs})
	if err != nil || len(pl.Accepted) != 0 || len(rejectedWith(pl, ReasonLastCopy)) != 3 {
		t.Fatalf("%+v %v", pl, err)
	}
}

// Case A: the only other copy lies inside a Downloads folder that the plan also
// removes. It goes with the folder, so it is no copy that stays.
func TestDupPlanStayInsideASelectedFolderIsNoCopy(t *testing.T) {
	f := newFilesEnv(t)
	f.dupItem("in", "Downloads/Foo/a.bin", "g1", true)
	f.dupItem("doc", "Documents/a.bin", "g1", false)
	f.file("F", "Downloads/Foo", func(it *scanner.Item) {
		it.Package, it.Folder, it.Group, it.RuleID = true, true, "downloads", "files.downloads"
	})
	pl, err := f.plan(Request{Items: []string{"doc", "F"}})
	if err != nil {
		t.Fatal(err)
	}
	if got := rejectedWith(pl, ReasonLastCopy); !reflect.DeepEqual(got, []string{"doc"}) {
		t.Fatalf("last-copy %v; accepted %v; rejected %+v", got, acceptedIDs(pl), pl.Rejected)
	}
	// The same through the copy inside the folder being accepted too.
	pl, err = f.plan(Request{Items: []string{"doc", "in", "F"}})
	if err != nil || len(rejectedWith(pl, ReasonLastCopy)) == 0 {
		t.Fatalf("%v %+v", err, pl)
	}
	for _, a := range pl.Accepted {
		if a.Item.ID == "doc" {
			t.Error("the last copy was accepted")
		}
	}
}

// Case B: another item of the plan has the path of the only staying copy (another
// module's item for the same path), so it is removed too.
func TestDupPlanStayThatAnotherItemRemovesIsNoCopy(t *testing.T) {
	f := newFilesEnv(t)
	f.dupItem("m", "Downloads/setup.dmg", "g1", true)
	f.dupItem("c", "Documents/setup.dmg", "g1", false)
	f.file("other", "Downloads/setup.dmg") // the same path, offered by another list
	pl, err := f.plan(Request{Items: []string{"c", "other"}})
	if err != nil {
		t.Fatal(err)
	}
	if got := rejectedWith(pl, ReasonLastCopy); !reflect.DeepEqual(got, []string{"c"}) {
		t.Fatalf("last-copy %v; accepted %v; rejected %+v", got, acceptedIDs(pl), pl.Rejected)
	}
	// A stay whose other module's item is in the plan does not count either.
	f2 := newFilesEnv(t)
	f2.dupItem("m", "Downloads/setup.dmg", "g1", true, func(it *scanner.Item) { it.Elsewhere = "files" })
	f2.dupItem("c", "Documents/setup.dmg", "g1", false)
	f2.file("o", "Pictures/o.bin")
	pl, err = f2.plan(Request{Items: []string{"c", "o"}})
	if err != nil || len(rejectedWith(pl, ReasonLastCopy)) != 1 {
		t.Fatalf("%v %+v", err, pl)
	}
}
