//go:build preentest

package executor

import (
	"context"
	"os"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/fsx"
	"github.com/iRavenIO/preen/core/plan"
	"github.com/iRavenIO/preen/core/scanner"
)

// picture makes the item of a listed picture, as the scan does.
func (f *filesRun) picture(rel string) scanner.Item {
	it := f.file(rel, "picture "+rel)
	var st unix.Stat_t
	if err := unix.Lstat(it.Path, &st); err != nil {
		f.t.Fatal(err)
	}
	it.Group, it.RuleID = scanner.GroupSimilarPhotos, scanner.RuleSimilarPhotos
	it.FileID = &scanner.FileID{Device: it.Identity.Dev, Inode: it.Identity.Ino, Size: st.Size, CtimeNs: st.Ctim.Nano()}
	return it
}

func kept(it scanner.Item) plan.StayCopy {
	k := stay(it)
	k.CtimeNs = it.FileID.CtimeNs
	return k
}

func pictures(group int, keep scanner.Item, remove ...scanner.Item) []plan.Accepted {
	var out []plan.Accepted
	for _, it := range remove {
		out = append(out, plan.Accepted{Item: it, Action: plan.ActionTrash, PictureGroup: group, Keeps: []plan.StayCopy{kept(keep)}})
	}
	return out
}

// spoil holds the ways a kept picture stops being the one that was compared.
func spoil(t *testing.T) map[string]func(f *filesRun, p scanner.Item) {
	must := func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	}
	return map[string]func(f *filesRun, p scanner.Item){
		"deleted": func(f *filesRun, p scanner.Item) { must(os.Remove(p.Path)) },
		"changed": func(f *filesRun, p scanner.Item) { must(os.WriteFile(p.Path, []byte("edited"), 0o644)) },
		"only the change time": func(f *filesRun, p scanner.Item) {
			time.Sleep(10 * time.Millisecond)
			must(os.Chmod(p.Path, 0o600))
		},
		"a link": func(f *filesRun, p scanner.Item) {
			must(os.Rename(p.Path, p.Path+".real"))
			must(os.Symlink(p.Path+".real", p.Path))
		},
		"another file of the name": func(f *filesRun, p scanner.Item) {
			content, err := os.ReadFile(p.Path)
			must(err)
			must(os.Rename(p.Path, p.Path+".old"))
			must(os.WriteFile(p.Path, content, 0o644))
			must(os.Chtimes(p.Path, p.Modified, p.Modified))
		},
		"moved": func(f *filesRun, p scanner.Item) { must(os.Rename(p.Path, p.Path+".moved")) },
		"got another name": func(f *filesRun, p scanner.Item) {
			time.Sleep(10 * time.Millisecond)
			must(os.Link(p.Path, p.Path+".second"))
		},
		"online only": func(f *filesRun, p scanner.Item) {
			real := lstatFiles
			t.Cleanup(func() { lstatFiles = real })
			lstatFiles = func(dir *fsx.Dir, name string) (fsx.Identity, unix.Stat_t, error) {
				id, st, err := real(dir, name)
				if id.Ino == p.Identity.Ino {
					st.Flags |= unix.SF_DATALESS
				}
				return id, st, err
			}
		},
	}
}

func TestSimilarNothingMovesWithoutAKeptPicture(t *testing.T) {
	for name, change := range spoil(t) {
		t.Run(name, func(t *testing.T) {
			f := newFilesRun(t)
			keep, a := f.picture("Pictures/keep.jpg"), f.picture("Pictures/a.jpg")
			change(f, keep)
			for _, dry := range []bool{true, false} {
				res, sum, err := f.runPlan(&plan.Plan{ID: "p", Accepted: pictures(1, keep, a)}, dry)
				if err != nil {
					t.Fatal(err)
				}
				r := only(t, res)
				want(t, r, Skipped, ReasonNoKeptPicture)
				if r.Detail != noKeptDetail || !exists(a.Path) || sum.Trashed != 0 {
					t.Fatalf("dry %v: %+v %+v", dry, r, sum)
				}
			}
		})
	}
}

// The kept picture is looked at before every removal of its group, and one group
// that lost its picture does not stop another.
func TestSimilarKeptPictureLostBetweenRemovals(t *testing.T) {
	for name, change := range spoil(t) {
		t.Run(name, func(t *testing.T) {
			f := newFilesRun(t)
			keep, a, b := f.picture("Pictures/keep.jpg"), f.picture("Pictures/a.jpg"), f.picture("Pictures/b.jpg")
			c := f.picture("Pictures/c.jpg")
			keep2, d := f.picture("Documents/keep2.jpg"), f.picture("Documents/d.jpg")
			acc := append(pictures(1, keep, a, b, c), pictures(2, keep2, d)...)
			done := false
			res, _, err := f.h.runCtx(context.Background(), &plan.Plan{ID: "p", Accepted: acc}, false, func(Result) {
				if !done {
					done = true
					change(f, keep)
				}
			})
			if err != nil || len(res) != 4 {
				t.Fatal(res, err)
			}
			want(t, res[0], Trashed, "")
			want(t, res[1], Skipped, ReasonNoKeptPicture)
			want(t, res[2], Skipped, ReasonNoKeptPicture)
			want(t, res[3], Trashed, "")
			if !exists(b.Path) || !exists(c.Path) || exists(a.Path) || exists(d.Path) || !exists(keep2.Path) {
				t.Error("the wrong files moved")
			}
		})
	}
}

func TestSimilarPictureToRemoveChanged(t *testing.T) {
	cases := map[string]func(t *testing.T, keep, p scanner.Item){
		"change time only": func(t *testing.T, _, p scanner.Item) {
			time.Sleep(10 * time.Millisecond)
			if err := os.Chmod(p.Path, 0o600); err != nil {
				t.Fatal(err)
			}
		},
		"now a hard link of the kept one": func(t *testing.T, keep, p scanner.Item) {
			if err := os.Remove(p.Path); err != nil {
				t.Fatal(err)
			}
			if err := os.Link(keep.Path, p.Path); err != nil {
				t.Fatal(err)
			}
		},
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFilesRun(t)
			keep, a := f.picture("Pictures/keep.jpg"), f.picture("Pictures/a.jpg")
			change(t, keep, a)
			res, _, err := f.runPlan(&plan.Plan{ID: "p", Accepted: pictures(1, keep, a)}, false)
			if err != nil {
				t.Fatal(err)
			}
			want(t, only(t, res), Skipped, ReasonChanged)
			if !exists(a.Path) || !exists(keep.Path) {
				t.Error("a file moved")
			}
		})
	}
}

// A plan that was not made as the planner makes it moves no picture.
func TestSimilarPictureNeedsAGroupAndAKeptFileOfItsOwn(t *testing.T) {
	f := newFilesRun(t)
	keep, a := f.picture("Pictures/keep.jpg"), f.picture("Pictures/a.jpg")
	for name, acc := range map[string][]plan.Accepted{
		"no group":          {{Item: a, Action: plan.ActionTrash}},
		"keeps itself":      pictures(1, a, a),
		"the kept goes too": append(pictures(1, keep, a), pictures(2, a, keep)...),
	} {
		res, _, err := f.runPlan(&plan.Plan{ID: "p", Accepted: acc}, false)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range res {
			want(t, r, Skipped, ReasonNoKeptPicture)
		}
		if !exists(a.Path) || !exists(keep.Path) {
			t.Fatal(name, "moved a file")
		}
	}
	acc := pictures(1, keep, a)
	acc[0].Action = plan.ActionDeletePermanently
	res, sum, err := f.runPlan(&plan.Plan{ID: "p", Removal: plan.RemovalDeletePermanently, Accepted: acc}, false)
	if err != nil {
		t.Fatal(err)
	}
	want(t, only(t, res), Failed, ReasonPolicy)
	if !exists(a.Path) || sum.Deleted != 0 {
		t.Error("a picture was deleted")
	}
}
