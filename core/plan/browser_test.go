//go:build preentest

package plan

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/scanner"
)

// browserEnv scans two Chrome sets and the line of Firefox history.
func browserEnv(t *testing.T) (*env, *scanner.Session, map[string]scanner.Item) {
	t.Helper()
	e := newEnv(t, spec{name: "a"})
	base := filepath.Join(e.home, "Library/Application Support")
	srcFile(t, filepath.Join(base, "Google/Chrome/Default/History"), "h")
	srcFile(t, filepath.Join(base, "Google/Chrome/Default/Cookies"), "c")
	srcFile(t, filepath.Join(base, "Firefox/Profiles/x.default/places.sqlite"), "p")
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
	items := map[string]scanner.Item{}
	for _, it := range sess.Items() {
		items[it.Title] = it
	}
	if len(items) != 3 {
		t.Fatalf("items = %v", items)
	}
	return e, sess, items
}

func browserPlan(t *testing.T, e *env, sess *scanner.Session, req Request) *Plan {
	t.Helper()
	req.Session = sess.ID()
	pl, err := e.p.Make(req)
	if err != nil {
		t.Fatal(err)
	}
	return pl
}

func TestBrowserSetNeedsItsYesAndGoesToTheTrash(t *testing.T) {
	e, sess, items := browserEnv(t)
	h, c := items["Chrome history"].ID, items["Chrome cookies"].ID
	ids := []string{h, c, items["Firefox history"].ID}
	for _, removal := range []Removal{"", RemovalDeletePermanently} {
		pl := browserPlan(t, e, sess, Request{Items: ids, Removal: removal})
		if len(pl.Accepted) != 0 {
			t.Errorf("accepted without a yes: %+v", pl.Accepted)
		}
		pl = browserPlan(t, e, sess, Request{Items: ids, Removal: removal,
			Confirmed: map[string]bool{h: true, c: true, ids[2]: true}})
		if len(pl.Accepted) != 2 || len(pl.Rejected) != 1 || pl.Rejected[0].Detail != scanner.TextFirefoxHistory {
			t.Fatalf("%q: %+v %+v", removal, pl.Accepted, pl.Rejected)
		}
		for _, a := range pl.Accepted {
			notes := []string{scanner.NoteBrowserHistory, NoteTrashKeeps}
			if a.Item.ID == c {
				notes = []string{"You will be signed out of websites.", NoteTrashKeeps}
			}
			if a.Action != ActionTrash || !slices.Equal(a.Notes, notes) {
				t.Errorf("%q: %+v", removal, a)
			}
		}
	}
}

func TestBrowserSetRefusedAsRootAndWhileItRuns(t *testing.T) {
	e, sess, items := browserEnv(t)
	h := items["Chrome history"].ID
	req := Request{Items: []string{h}, Confirmed: map[string]bool{h: true}}
	e.owner = func([]string) (bool, string, error) { return true, "com.google.Chrome", nil }
	e.p.d.OwnerName = func(string) string { return "Google Chrome" }
	pl := browserPlan(t, e, sess, req)
	if len(pl.Accepted) != 0 || !strings.HasPrefix(pl.Rejected[0].Detail, "quit Google Chrome to clean") {
		t.Errorf("running: %+v", pl)
	}
	req.QuitOwners = []string{"com.google.Chrome"}
	e.p.d.OwnerApp = func(string) (OwnerApp, bool, error) {
		return OwnerApp{Name: "Google Chrome", BundlePath: "/Applications/Google Chrome.app"}, true, nil
	}
	pl = browserPlan(t, e, sess, req)
	if len(pl.Accepted) != 1 || len(pl.OwnerQuits) != 1 {
		t.Errorf("quit named: %+v", pl)
	}
	req.QuitOwners = nil
	e.owner = func([]string) (bool, string, error) { return false, "", nil }
	e.p.d.IsRoot = func() bool { return true }
	pl = browserPlan(t, e, sess, req)
	if len(pl.Accepted) != 0 || pl.Rejected[0].Reason != ReasonPolicy {
		t.Errorf("root: %+v", pl)
	}
}

func TestBrowserSetOnceAndNotLate(t *testing.T) {
	e, sess, items := browserEnv(t)
	h := items["Chrome history"].ID
	req := Request{Items: []string{h}, Confirmed: map[string]bool{h: true}}
	pl := browserPlan(t, e, sess, req)
	if _, err := e.p.Take(pl.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.p.Take(pl.ID); err != ErrPlanUsed {
		t.Errorf("second take: %v", err)
	}
	pl = browserPlan(t, e, sess, req)
	e.now = e.now.Add(ScanTTL + time.Second)
	if _, err := e.p.Take(pl.ID); err != ErrPlanExpired {
		t.Errorf("late: %v", err)
	}
}

func TestSetOfFilesOutsideTheBrowserGroupsIsRefused(t *testing.T) {
	e := srcEnv(t)
	it := srcItem("cleanup.broken-preferences", srcFile(t, filepath.Join(e.home, "Library/Preferences/x.plist"), "bad"))
	it.Members = []scanner.Member{{Path: "x.plist"}}
	if pl := sourceMake(t, e, it); len(pl.Accepted) != 0 || pl.Rejected[0].Reason != ReasonPolicy {
		t.Errorf("members: %+v %+v", pl.Accepted, pl.Rejected)
	}
}
