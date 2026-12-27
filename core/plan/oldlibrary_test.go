//go:build preentest

package plan

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/scanner"
)

// An old library of Photos is refused by its id, by its group and by all, for
// the Trash and for good, and so is a path inside it, marked or not.
func TestOldPhotoLibraryIsNeverPlanned(t *testing.T) {
	e := srcEnv(t)
	lib := e.home + "/Pictures/iPhoto.migratedphotolibrary"
	inside := srcFile(t, lib+"/Masters/a.jpg", "x")
	cat, err := catalogue.Default()
	if err != nil {
		t.Fatal(err)
	}
	sess, err := (&scanner.Scanner{Catalogue: cat}).Scan(context.Background(), []string{"cleanup"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var old scanner.Item
	for _, it := range sess.Items() {
		if it.Blocked == scanner.BlockedOldLibrary {
			old = it
		}
	}
	if old.ID == "" || filepath.Base(old.Path) != filepath.Base(lib) {
		t.Fatalf("not listed: %+v", sess.Items())
	}
	e.p.session = func(string) (source, bool) {
		return fakeSession{items: map[string]scanner.Item{old.ID: old}, state: scanner.Finished, ended: t0}, true
	}
	byGroup, _ := Select(sess, Selection{None: true, Groups: []string{"photos-caches"}})
	all, _ := Select(sess, Selection{All: true})
	if preset, _ := Select(sess, Selection{}); contains(preset, old.ID) {
		t.Error("preselected")
	}
	for name, ids := range map[string][]string{"id": {old.ID}, "group": byGroup, "all": all} {
		if !contains(ids, old.ID) {
			continue // not picked at all is as good
		}
		for _, removal := range []Removal{"", RemovalDeletePermanently} {
			e.p.d.IsRoot = func() bool { return false }
			pl, err := e.p.Make(Request{Session: "s", Items: []string{old.ID}, Removal: removal})
			if err != nil {
				t.Fatal(name, err)
			}
			if len(pl.Accepted) != 0 || len(pl.Rejected) != 1 || pl.Rejected[0].Reason != ReasonBlocked ||
				!strings.Contains(pl.Rejected[0].Detail, scanner.TextLeftFromIPhoto) {
				t.Errorf("%s %q: %+v %+v", name, removal, pl.Accepted, pl.Rejected)
			}
		}
	}
	// Without the mark, and for a path inside, the path rules still refuse.
	for _, p := range []string{lib, inside, filepath.Dir(inside)} {
		if pl := sourceMake(t, e, srcItem(RulePhotosCaches, p)); len(pl.Accepted) != 0 {
			t.Errorf("%s accepted", p)
		}
		it := srcItem("cleanup.user-caches", p)
		if pl := sourceMake(t, e, it); len(pl.Accepted) != 0 {
			t.Errorf("%s accepted for another rule", p)
		}
	}
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
