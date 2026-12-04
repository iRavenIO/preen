//go:build preentest

package executor

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"gitlab.com/koushamad/preen/core/plan"
	"gitlab.com/koushamad/preen/core/scanner"
)

// dupCopy makes the item of a copy in group g, as the scan does.
func (f *filesRun) dupCopy(rel, g string) scanner.Item {
	it := f.file(rel, "the same content")
	it.Group, it.RuleID, it.DupGroup = "duplicates", "files.duplicates", g
	return it
}

// stay is the copy that stays, as the plan carries it.
func stay(it scanner.Item) plan.StayCopy {
	return plan.StayCopy{ItemID: it.ID, Path: it.Path, Ident: it.Identity, Size: it.NominalSize, Mtime: it.Modified}
}

func dupPlan(it scanner.Item, stays ...plan.StayCopy) *plan.Plan {
	return &plan.Plan{ID: "p", Accepted: []plan.Accepted{{Item: it, Action: plan.ActionTrash, Stays: stays}}}
}

var yearAgo = func() time.Time { return time.Now().Add(-365 * 24 * time.Hour) }

// With a copy that stays as it was hashed, the copy goes to the Trash and the
// one that stays is not touched.
func TestDupMovesWhileACopyStays(t *testing.T) {
	f := newFilesRun(t)
	moved := f.dupCopy("Pictures/a.bin", "g")
	kept := f.dupCopy("Documents/a.bin", "g")
	res, sum, err := f.runPlan(dupPlan(moved, stay(kept)), false)
	if err != nil {
		t.Fatal(err)
	}
	r := only(t, res)
	want(t, r, Trashed, "")
	if exists(moved.Path) || !exists(kept.Path) || sum.Trashed != 1 || sum.Deleted != 0 {
		t.Errorf("moved exists %v, kept exists %v, %+v", exists(moved.Path), exists(kept.Path), sum)
	}
}

// The staying copy was removed, replaced by another file, resized, touched,
// turned into a link or moved: it does not count, and the copy is not moved.
func TestDupNoCopyLeftWhenTheStayingCopyIsNotAsHashed(t *testing.T) {
	cases := map[string]func(t *testing.T, kept scanner.Item){
		"removed": func(t *testing.T, kept scanner.Item) {
			if err := os.Remove(kept.Path); err != nil {
				t.Fatal(err)
			}
		},
		"replaced by a new file of the same size and time": func(t *testing.T, kept scanner.Item) {
			if err := os.Remove(kept.Path); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(kept.Path, []byte("the same content"), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.Chtimes(kept.Path, kept.Modified, kept.Modified); err != nil {
				t.Fatal(err)
			}
		},
		"resized": func(t *testing.T, kept scanner.Item) {
			if err := os.WriteFile(kept.Path, []byte("the same content, longer"), 0o644); err != nil {
				t.Fatal(err)
			}
			os.Chtimes(kept.Path, kept.Modified, kept.Modified)
		},
		"touched": func(t *testing.T, kept scanner.Item) {
			when := time.Now().Add(-100 * 24 * time.Hour)
			if err := os.Chtimes(kept.Path, when, when); err != nil {
				t.Fatal(err)
			}
		},
		"touched by a nanosecond": func(t *testing.T, kept scanner.Item) {
			if err := os.Chtimes(kept.Path, kept.Modified.Add(time.Nanosecond), kept.Modified.Add(time.Nanosecond)); err != nil {
				t.Fatal(err)
			}
		},
		"now a link to a real file with the same content": func(t *testing.T, kept scanner.Item) {
			other := filepath.Join(filepath.Dir(kept.Path), "elsewhere.bin")
			if err := os.WriteFile(other, []byte("the same content"), 0o644); err != nil {
				t.Fatal(err)
			}
			os.Chtimes(other, kept.Modified, kept.Modified)
			if err := os.Remove(kept.Path); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(other, kept.Path); err != nil {
				t.Fatal(err)
			}
		},
		"now a folder": func(t *testing.T, kept scanner.Item) {
			if err := os.Remove(kept.Path); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(kept.Path, 0o755); err != nil {
				t.Fatal(err)
			}
		},
		"renamed": func(t *testing.T, kept scanner.Item) {
			if err := os.Rename(kept.Path, kept.Path+".moved"); err != nil {
				t.Fatal(err)
			}
		},
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFilesRun(t)
			moved := f.dupCopy("Pictures/a.bin", "g")
			kept := f.dupCopy("Documents/a.bin", "g")
			change(t, kept)
			for _, dry := range []bool{true, false} {
				res, sum, err := f.runPlan(dupPlan(moved, stay(kept)), dry)
				if err != nil {
					t.Fatal(err)
				}
				want(t, only(t, res), Skipped, ReasonNoCopyLeft)
				if !exists(moved.Path) || sum.Trashed != 0 {
					t.Fatalf("dry %v: the copy was moved: %+v", dry, sum)
				}
			}
		})
	}
}

// A moved copy that changed since the scan ends as changed, before the copy that
// stays is asked about.
func TestDupChangedWhenTheMovedCopyChanged(t *testing.T) {
	f := newFilesRun(t)
	moved := f.dupCopy("Pictures/a.bin", "g")
	kept := f.dupCopy("Documents/a.bin", "g")
	if err := os.WriteFile(moved.Path, []byte("edited since the scan"), 0o644); err != nil {
		t.Fatal(err)
	}
	os.Chtimes(moved.Path, yearAgo(), yearAgo())
	res, _, err := f.runPlan(dupPlan(moved, stay(kept)), false)
	if err != nil {
		t.Fatal(err)
	}
	want(t, only(t, res), Skipped, ReasonChanged)
	if !exists(moved.Path) {
		t.Error("an edited copy was moved")
	}
}

// With two copies that stay and one of them gone, the other is enough.
func TestDupOneOfTwoStayingCopiesIsEnough(t *testing.T) {
	f := newFilesRun(t)
	moved := f.dupCopy("Pictures/a.bin", "g")
	k1 := f.dupCopy("Documents/a.bin", "g")
	k2 := f.dupCopy("Music/a.bin", "g")
	if err := os.Remove(k1.Path); err != nil {
		t.Fatal(err)
	}
	res, _, err := f.runPlan(dupPlan(moved, stay(k1), stay(k2)), false)
	if err != nil {
		t.Fatal(err)
	}
	want(t, only(t, res), Trashed, "")
	if !exists(k2.Path) {
		t.Error("the staying copy is gone")
	}
	// Both gone: no copy left.
	moved2 := f.dupCopy("Pictures/b.bin", "g2")
	m1 := f.dupCopy("Documents/b.bin", "g2")
	m2 := f.dupCopy("Music/b.bin", "g2")
	os.Remove(m1.Path)
	os.Remove(m2.Path)
	res, _, _ = f.runPlan(dupPlan(moved2, stay(m1), stay(m2)), false)
	want(t, only(t, res), Skipped, ReasonNoCopyLeft)
	if !exists(moved2.Path) {
		t.Error("the last copy was moved")
	}
}

// A plan that carries no copy that stays, or only the item itself, or a path
// outside the home, moves nothing: the executor does not take the plan's word
// that a copy exists.
func TestDupNoStayingCopyInThePlanMovesNothing(t *testing.T) {
	f := newFilesRun(t)
	moved := f.dupCopy("Pictures/a.bin", "g")
	outside := filepath.Join(t.TempDir(), "outside.bin")
	if err := os.WriteFile(outside, []byte("the same content"), 0o644); err != nil {
		t.Fatal(err)
	}
	ghost := stay(moved)
	ghost.ItemID, ghost.Path = "other-id", outside
	for name, p := range map[string]*plan.Plan{
		"none":             dupPlan(moved),
		"itself":           dupPlan(moved, stay(moved)),
		"outside the home": dupPlan(moved, ghost),
		"not a clean path": dupPlan(moved, func() plan.StayCopy {
			s := stay(moved)
			s.ItemID = "x"
			s.Path = f.home + "/Pictures/../Pictures/a.bin"
			return s
		}()),
	} {
		res, _, err := f.runPlan(p, false)
		if err != nil {
			t.Fatal(err)
		}
		want(t, only(t, res), Skipped, ReasonNoCopyLeft)
		if !exists(moved.Path) {
			t.Fatalf("%s: moved", name)
		}
	}
}

// The look at the copy that stays reads no content: a copy that cannot be read
// still counts, as long as it is the file that was hashed.
func TestDupStayingCopyIsNotRead(t *testing.T) {
	f := newFilesRun(t)
	moved := f.dupCopy("Pictures/a.bin", "g")
	kept := f.dupCopy("Documents/a.bin", "g")
	if err := os.Chmod(kept.Path, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(kept.Path, 0o644) })
	res, _, err := f.runPlan(dupPlan(moved, stay(kept)), false)
	if err != nil {
		t.Fatal(err)
	}
	want(t, only(t, res), Trashed, "")
}

// Two copies of a group go in one run while a third stays; when the third is gone
// neither goes.
func TestDupTwoCopiesOneStays(t *testing.T) {
	f := newFilesRun(t)
	a := f.dupCopy("Pictures/a.bin", "g")
	b := f.dupCopy("Music/a.bin", "g")
	kept := f.dupCopy("Documents/a.bin", "g")
	p := &plan.Plan{ID: "p", Accepted: []plan.Accepted{
		{Item: a, Action: plan.ActionTrash, Stays: []plan.StayCopy{stay(kept)}},
		{Item: b, Action: plan.ActionTrash, Stays: []plan.StayCopy{stay(kept)}},
	}}
	res, sum, err := f.runPlan(p, false)
	if err != nil || len(res) != 2 || sum.Trashed != 2 || !exists(kept.Path) {
		t.Fatalf("%+v %+v %v", res, sum, err)
	}
	f2 := newFilesRun(t)
	a = f2.dupCopy("Pictures/a.bin", "g")
	b = f2.dupCopy("Music/a.bin", "g")
	kept = f2.dupCopy("Documents/a.bin", "g")
	os.Remove(kept.Path)
	p = &plan.Plan{ID: "p", Accepted: []plan.Accepted{
		{Item: a, Action: plan.ActionTrash, Stays: []plan.StayCopy{stay(kept)}},
		{Item: b, Action: plan.ActionTrash, Stays: []plan.StayCopy{stay(kept)}},
	}}
	res, sum, _ = f2.runPlan(p, false)
	if len(res) != 2 || sum.Trashed != 0 || res[0].Reason != ReasonNoCopyLeft || res[1].Reason != ReasonNoCopyLeft || !exists(a.Path) || !exists(b.Path) {
		t.Fatalf("%+v %+v", res, sum)
	}
}

// A duplicate never goes any way but the Trash, whatever the plan says.
func TestDupNeverDeleted(t *testing.T) {
	f := newFilesRun(t)
	moved := f.dupCopy("Pictures/a.bin", "g")
	kept := f.dupCopy("Documents/a.bin", "g")
	for _, act := range []plan.Action{plan.ActionDelete, plan.ActionDeletePermanently} {
		p := &plan.Plan{ID: "p", Removal: plan.RemovalDeletePermanently,
			Accepted: []plan.Accepted{{Item: moved, Action: act, Stays: []plan.StayCopy{stay(kept)}}}}
		res, sum, err := f.runPlan(p, false)
		if err != nil {
			t.Fatal(err)
		}
		want(t, only(t, res), Failed, ReasonPolicy)
		if !exists(moved.Path) || sum.Deleted != 0 {
			t.Errorf("%s: %+v", act, sum)
		}
	}
}

// The only copy that stays lies inside a folder that the same plan removes: it
// does not count, whatever the plan says.
func TestDupStayInsideAnAcceptedFolderIsNoCopy(t *testing.T) {
	f := newFilesRun(t)
	moved := f.dupCopy("Pictures/a.bin", "g")
	kept := f.dupCopy("Documents/Foo/a.bin", "g")
	folder := f.itemFor("Documents/Foo", true)
	p := &plan.Plan{ID: "p", Accepted: []plan.Accepted{
		{Item: moved, Action: plan.ActionTrash, Stays: []plan.StayCopy{stay(kept)}},
		{Item: folder, Action: plan.ActionTrash},
	}}
	res, _, err := f.runPlan(p, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range res {
		if r.ItemID == moved.ID {
			want(t, r, Skipped, ReasonNoCopyLeft)
			return
		}
	}
	t.Fatalf("no result for the copy: %+v", res)
}

// A parent folder of the staying copy that is a link now: the copy does not count,
// though the file and its identity are unchanged.
func TestDupStayBehindALinkedParentIsNoCopy(t *testing.T) {
	f := newFilesRun(t)
	moved := f.dupCopy("Pictures/a.bin", "g")
	kept := f.dupCopy("Documents/sub/a.bin", "g")
	sub := filepath.Join(f.home, "Documents", "sub")
	real := filepath.Join(f.home, "Documents", "real")
	if err := os.Rename(sub, real); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, sub); err != nil {
		t.Fatal(err)
	}
	res, _, err := f.runPlan(dupPlan(moved, stay(kept)), false)
	if err != nil {
		t.Fatal(err)
	}
	want(t, only(t, res), Skipped, ReasonNoCopyLeft)
	if !exists(moved.Path) {
		t.Error("the copy was moved")
	}
}
