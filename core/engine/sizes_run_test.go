//go:build preentest

package engine

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/executor"
	"github.com/iRavenIO/preen/core/plan"
	"github.com/iRavenIO/preen/core/scanner"
	"github.com/iRavenIO/preen/core/sizes"
)

type sizeTree struct {
	e    *Engine
	sess *scanner.Session
	home string
	rows map[string]scanner.SizeRow // by path below the home
}

func sizesOf(t *testing.T, make func(home string)) sizeTree {
	t.Helper()
	return sizesAt(t, func() *Engine { return newFilesEngine(t) }, make)
}

func sizesAt(t *testing.T, engine func() *Engine, make func(home string)) sizeTree {
	t.Helper()
	t.Cleanup(SetAllowNotReadyForTest(true))
	noSpotlight(t)
	home := fakeHome(t)
	make(home)
	e := engine()
	sess, _ := scanFilesItems(t, e)
	resolved, err := filepath.EvalSymlinks(home)
	if err != nil {
		t.Fatal(err)
	}
	res, err := sizes.Walk(context.Background(), sizes.NewSource(resolved, e.Catalogue()), sizes.Options{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := e.SizeItems(context.Background(), sess, home, res.Nodes)
	if err != nil {
		t.Fatal(err)
	}
	st := sizeTree{e: e, sess: sess, home: home, rows: map[string]scanner.SizeRow{}}
	at := map[int]string{}
	for i, n := range res.Nodes {
		if n.Parent != 0 {
			at[n.ID] = filepath.Join(at[n.Parent], n.Name)
		}
		st.rows[at[n.ID]] = rows[i]
	}
	return st
}

func (s sizeTree) id(t *testing.T, rel string) string {
	t.Helper()
	r, ok := s.rows[rel]
	if !ok || r.ID == "" {
		t.Fatalf("%s has no item: %+v", rel, r)
	}
	return r.ID
}

func (s sizeTree) plan(t *testing.T, rels ...string) *plan.Plan {
	t.Helper()
	req := plan.Request{Session: s.sess.ID(), Confirmed: map[string]bool{}}
	for _, r := range rels {
		id := s.id(t, r)
		req.Items = append(req.Items, id)
		req.Confirmed[id] = true
	}
	p, err := s.e.Plan(req)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func (s sizeTree) run(t *testing.T, p *plan.Plan) []executor.Result {
	t.Helper()
	var got []executor.Result
	if _, err := s.e.ExecuteWith(context.Background(), p.ID, false, ExecuteOptions{}, func(r executor.Result) { got = append(got, r) }); err != nil {
		t.Fatal(err)
	}
	return got
}

func plainFolder(t *testing.T) func(string) {
	return func(home string) {
		bigFile(t, filepath.Join(home, "Work", "old", "a.bin"))
		bigFile(t, filepath.Join(home, "Work", "old", "deep", "b.bin"))
	}
}

func TestSizeNodesSayWhyTheyMayNotGo(t *testing.T) {
	s := sizesOf(t, func(home string) {
		for _, p := range []string{
			"Work/old/a", "Documents/x/a", "Library/Caches/a", "Applications/a", ".hid/a", "proj/node_modules/m/a",
			"Stuff/Photos Library.photoslibrary/a", "part/shut/a",
		} {
			bigFile(t, filepath.Join(home, p))
		}
		shut := filepath.Join(home, "part", "shut")
		if err := os.Chmod(shut, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.Chmod(shut, 0o700) })
	})
	for rel, why := range map[string]string{
		"":                  scanner.NodeRoot,
		"Documents":         scanner.NodeProtected,
		"Library":           scanner.NodeAppData,
		"Library/Caches":    scanner.NodeAppData,
		"Applications":      scanner.NodeAppData,
		".hid":              scanner.NodeHidden,
		"proj/node_modules": scanner.NodeBuild,
		"Stuff":             scanner.NodeHoldsProtected,
		"part":              scanner.NodePartial,
	} {
		if r := s.rows[rel]; r.ID != "" || r.Why != why {
			t.Errorf("%q: %+v, want %s", rel, r, why)
		}
	}
	s.id(t, "Work/old")
}

func TestSizeFolderGoesToTheTrashOnlyWithItsOwnYes(t *testing.T) {
	s := sizesOf(t, plainFolder(t))
	id := s.id(t, "Work/old")
	for _, it := range s.sess.Items() {
		if it.Node {
			t.Fatal("a node is listed with the items, so a whole selection could reach it")
		}
	}
	p, err := s.e.Plan(plan.Request{Session: s.sess.ID(), Items: []string{id}})
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Accepted) != 0 {
		t.Fatalf("accepted without a yes: %+v", p.Accepted)
	}
	p, err = s.e.Plan(plan.Request{Session: s.sess.ID(), Items: []string{id}, Confirmed: map[string]bool{id: true}, Removal: plan.RemovalDeletePermanently})
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Accepted) != 0 {
		t.Fatalf("accepted for a permanent delete: %+v", p.Accepted)
	}
	got := s.run(t, s.plan(t, "Work/old"))
	if len(got) != 1 || got[0].State != executor.Trashed || exists(got[0].Path) || !exists(filepath.Join(got[0].TrashedTo, "deep", "b.bin")) {
		t.Fatalf("%+v", got)
	}
}

func TestSizeNodeInsideAnotherChosenNodeIsRefused(t *testing.T) {
	s := sizesOf(t, plainFolder(t))
	p := s.plan(t, "Work/old", "Work/old/deep")
	if len(p.Accepted) != 1 || len(p.Rejected) != 1 || p.Rejected[0].Reason != plan.ReasonInsideSelected {
		t.Fatalf("%+v %+v", p.Accepted, p.Rejected)
	}
}

// What changes between the scan and the plan, and between the plan and the run,
// is seen: the folder stays where it is.
func TestSizeFolderIsLookedAtAgain(t *testing.T) {
	changes := map[string]func(t *testing.T, old string){
		"a protected place came in": func(t *testing.T, old string) {
			bigFile(t, filepath.Join(old, "deep", "Photos Library.photoslibrary", "a"))
		},
		"the folder was replaced": func(t *testing.T, old string) {
			if err := os.Rename(old, old+".was"); err != nil {
				t.Fatal(err)
			}
			bigFile(t, filepath.Join(old, "a.bin"))
		},
		"a link was swapped in": func(t *testing.T, old string) {
			if err := os.Rename(old, old+".was"); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(old+".was", old); err != nil {
				t.Fatal(err)
			}
		},
		"permission was lost inside": func(t *testing.T, old string) {
			deep := filepath.Join(old, "deep")
			if err := os.Chmod(deep, 0); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { os.Chmod(deep, 0o700) })
		},
	}
	for name, change := range changes {
		t.Run(name+" before the plan", func(t *testing.T) {
			s := sizesOf(t, plainFolder(t))
			s.id(t, "Work/old")
			change(t, filepath.Join(s.home, "Work", "old"))
			if p := s.plan(t, "Work/old"); len(p.Accepted) != 0 || len(p.Rejected) != 1 {
				t.Fatalf("accepted %+v", p.Accepted)
			}
		})
		t.Run(name+" before the run", func(t *testing.T) {
			s := sizesOf(t, plainFolder(t))
			p := s.plan(t, "Work/old")
			if len(p.Accepted) != 1 {
				t.Fatalf("%+v", p.Rejected)
			}
			old := filepath.Join(s.home, "Work", "old")
			change(t, old)
			got := s.run(t, p)
			if len(got) != 1 || got[0].State == executor.Trashed || !exists(old) {
				t.Fatalf("%+v", got)
			}
		})
	}
}

// A folder changed this week is taken, with its own yes; a file is still refused.
func TestSizeFolderChangedThisWeekIsTaken(t *testing.T) {
	s := sizesAt(t, func() *Engine { return newEngine(t, newFakes()) }, plainFolder(t))
	p := s.plan(t, "Work/old")
	if len(p.Accepted) != 1 || scanner.ChangedWords(p.Accepted[0].Item.Newest, time.Now()) != "Changed today" {
		t.Fatalf("%+v %+v", p.Accepted, p.Rejected)
	}
	if got := s.run(t, p); len(got) != 1 || got[0].State != executor.Trashed {
		t.Fatalf("%+v", got)
	}
	s = sizesAt(t, func() *Engine { return newEngine(t, newFakes()) }, plainFolder(t))
	if p := s.plan(t, "Work/old/a.bin"); len(p.Accepted) != 0 || p.Rejected[0].Reason != plan.ReasonRecentlyChanged {
		t.Fatalf("%+v %+v", p.Accepted, p.Rejected)
	}
}
