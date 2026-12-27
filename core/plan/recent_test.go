//go:build preentest

package plan

import (
	"context"
	"path/filepath"
	"slices"
	"testing"

	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/paths"
	"github.com/iRavenIO/preen/core/scanner"
)

func TestRecentItemsNeedTheirYesGoToTheTrashAndNeverAsRoot(t *testing.T) {
	e := newEnv(t, spec{name: "a"})
	srcFile(t, filepath.Join(e.home, paths.RecentAppFolder, "a.sfl3"), "x")
	cat, err := catalogue.Default()
	if err != nil {
		t.Fatal(err)
	}
	e.deps.Entry = cat.Entry
	sess, err := (&scanner.Scanner{Catalogue: cat, Now: e.deps.Now}).Scan(context.Background(), []string{scanner.PrivacyModule}, nil)
	if err != nil {
		t.Fatal(err)
	}
	e.reg.Add(sess)
	var id string
	for _, it := range sess.Items() {
		if it.Group == catalogue.SourceRecentItems {
			id = it.ID
		}
	}
	for _, removal := range []Removal{"", RemovalDeletePermanently} {
		req := Request{Items: []string{id}, Removal: removal}
		if pl := browserPlan(t, e, sess, req); len(pl.Accepted) != 0 {
			t.Errorf("accepted without a yes: %+v", pl.Accepted)
		}
		req.Confirmed = map[string]bool{id: true}
		pl := browserPlan(t, e, sess, req)
		if len(pl.Accepted) != 1 || pl.Accepted[0].Action != ActionTrash || !slices.Equal(pl.Accepted[0].Notes, []string{NoteTrashKeeps}) {
			t.Fatalf("%q: %+v %+v", removal, pl.Accepted, pl.Rejected)
		}
	}
	e.p.d.IsRoot = func() bool { return true }
	pl := browserPlan(t, e, sess, Request{Items: []string{id}, Confirmed: map[string]bool{id: true}})
	if len(pl.Accepted) != 0 || pl.Rejected[0].Reason != ReasonPolicy {
		t.Errorf("root: %+v %+v", pl.Accepted, pl.Rejected)
	}
}
