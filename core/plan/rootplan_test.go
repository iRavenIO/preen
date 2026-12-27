//go:build preentest

package plan

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/paths"
	"github.com/iRavenIO/preen/core/scanner"
)

// rootPlanner builds a planner for the root engine over fake items: the entry
// lookup finds the root rule, the root check allows paths under /Library/Caches,
// and the session holds the items.
func rootPlanner(t *testing.T, items map[string]scanner.Item, ignored []string) *Planner {
	t.Helper()
	d := Deps{
		Sessions: &scanner.Registry{},
		Ignored:  func() ([]string, error) { return ignored, nil },
		Owners:   func([]string) (bool, string, error) { return false, "", nil },
		Now:      func() time.Time { return t0 },
		Entry: func(id string) (catalogue.Entry, bool) {
			if id == "sys.caches" {
				return catalogue.Entry{ID: id, Scope: catalogue.ScopeRoot, ExpectedOwners: []string{"root"}}, true
			}
			return catalogue.Entry{}, false
		},
		RootEngine: true,
		RootCheck: func(p string) paths.RootVerdict {
			if strings.HasPrefix(p, "/Library/Caches/") {
				return paths.RootVerdict{Allowed: true}
			}
			return paths.RootVerdict{Reason: paths.RootReasonNotAllowed, Detail: "outside"}
		},
	}
	p, err := New(d)
	if err != nil {
		t.Fatal(err)
	}
	p.session = func(string) (source, bool) {
		return fakeSession{items: items, state: scanner.Finished, ended: t0}, true
	}
	return p
}

func sysItem(id string, size int64) scanner.Item {
	return scanner.Item{ID: id, Path: "/Library/Caches/" + id, RuleID: "sys.caches", Module: "cleanup", Group: "sysg",
		Risk: catalogue.RiskReview, Remove: catalogue.RemoveTrash, SizeOnDisk: size}
}

func many(n int, size int64) (map[string]scanner.Item, []string) {
	items := map[string]scanner.Item{}
	var ids []string
	for i := 0; i < n; i++ {
		id := fmt.Sprintf("i%03d", i)
		items[id] = sysItem(id, size)
		ids = append(ids, id)
	}
	return items, ids
}

// The caps are at their edges: 300 items and 64 GB are allowed, one more of
// either refuses the whole plan and stores none.
func TestRootPlanCapsAtTheirEdges(t *testing.T) {
	for _, tc := range []struct {
		name   string
		n      int
		size   int64
		tooBig bool
	}{
		{"300 items", 300, 1, false},
		{"301 items", 301, 1, true},
		{"64 GB in 2 items", 2, MaxRootBytes / 2, false},
		{"64 GB and one byte", 2, MaxRootBytes/2 + 1, true},
		{"one item of 64 GB", 1, MaxRootBytes, false},
		{"one item of 64 GB and a byte", 1, MaxRootBytes + 1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			items, ids := many(tc.n, tc.size)
			p := rootPlanner(t, items, nil)
			pl, err := p.Make(Request{Session: "s", Items: ids})
			if tc.tooBig {
				if !errors.Is(err, ErrRootTooLarge) || pl != nil {
					t.Fatalf("plan %v err %v", pl, err)
				}
				if len(p.plans) != 0 {
					t.Error("a plan that is too large was stored")
				}
				return
			}
			if err != nil || len(pl.Accepted) != tc.n {
				t.Fatalf("accepted %d err %v", len(pl.Accepted), err)
			}
		})
	}
	// An item that the plan refuses does not count against the caps.
	items, ids := many(301, 1)
	items["i300"] = scanner.Item{ID: "i300", Path: "/Library/Caches/i300", RuleID: "sys.caches", Module: "cleanup",
		Risk: catalogue.RiskReview, Remove: catalogue.RemoveDelete}
	p := rootPlanner(t, items, nil)
	pl, err := p.Make(Request{Session: "s", Items: ids})
	if err != nil || len(pl.Accepted) != 300 || len(pl.Rejected) != 1 {
		t.Errorf("accepted %d rejected %d err %v", len(pl.Accepted), len(pl.Rejected), err)
	}
}

// The root planner's own checks: the path must pass the root lists, the entry
// must be of scope root, a blocked item, an ignored one, a running owner and an
// unconfirmed never-auto item are refused, and nothing but a move to the Trash
// is ever accepted.
func TestRootPlanChecksEveryItem(t *testing.T) {
	ok := sysItem("ok", 10)
	outside := sysItem("outside", 10)
	outside.Path = "/Users/person/x"
	person := sysItem("person", 10)
	person.RuleID = "person.rule"
	unexpected := sysItem("unexpected", 10)
	unexpected.Blocked, unexpected.BlockedBy = scanner.BlockedOwnerUnexpected, "user 502"
	ignored := sysItem("ignored", 10)
	never := sysItem("never", 10)
	never.Risk = catalogue.RiskNeverAuto
	running := sysItem("running", 10)
	running.Owners = []string{"com.example.app"}
	partial := sysItem("partial", 10)
	partial.Partial = true
	app := sysItem("app", 10)
	app.Part = PartBundle
	app.AppKey = "k"
	items := map[string]scanner.Item{}
	for _, it := range []scanner.Item{ok, outside, person, unexpected, ignored, never, running, partial, app} {
		items[it.ID] = it
	}
	p := rootPlanner(t, items, []string{"/Library/Caches/ignored"})
	p.d.Owners = func(o []string) (bool, string, error) { return len(o) > 0 && o[0] == "com.example.app", o[0], nil }
	pl, err := p.Make(Request{Session: "s", Items: []string{"ok", "outside", "person", "unexpected", "ignored", "never", "running", "partial", "app"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(pl.Accepted) != 1 || pl.Accepted[0].Item.ID != "ok" || pl.Accepted[0].Action != ActionTrash {
		t.Fatalf("accepted %+v", pl.Accepted)
	}
	want := map[string]Reason{"outside": ReasonProtected, "person": ReasonPolicy, "unexpected": ReasonPolicy, "ignored": ReasonIgnored,
		"never": ReasonNeedsConfirmation, "running": ReasonOwnerRunning, "partial": ReasonPartial, "app": ReasonPolicy}
	for _, r := range pl.Rejected {
		if want[r.ItemID] != r.Reason {
			t.Errorf("%s: %s (%s), want %s", r.ItemID, r.Reason, r.Detail, want[r.ItemID])
		}
		delete(want, r.ItemID)
	}
	if len(want) != 0 {
		t.Errorf("not refused: %v", want)
	}
	// A confirmed never-auto item is accepted.
	pl, err = p.Make(Request{Session: "s", Items: []string{"never"}, Confirmed: map[string]bool{"never": true}})
	if err != nil || len(pl.Accepted) != 1 {
		t.Errorf("confirmed: %+v %v", pl, err)
	}
}

// A root plan takes no quit, settings, count or permanent delete; a root
// planner needs its path check.
func TestRootPlanTakesNothingOfThePersonsPlan(t *testing.T) {
	items, ids := many(1, 1)
	p := rootPlanner(t, items, nil)
	// With the bundle of the key in the request, only the root rule refuses a
	// quit or settings.
	apps := rootAppPlanner(t, itemMap(rootBundle("zb", "Zoom", "us.zoom.xos", "k1")), nil)
	n := 1
	for _, r := range []Request{
		{Session: "s", Items: []string{"zb"}, QuitApps: []string{"k1"}},
		{Session: "s", Items: []string{"zb"}, SettingsApps: []string{"k1"}},
		{Session: "s", Items: ids, ConfirmedCount: &n},
		{Session: "s", Items: ids, Removal: RemovalDeletePermanently},
	} {
		// The error of the root rule, not of a key without a bundle.
		want := "root plan takes no quits, settings or count"
		if r.Removal != "" {
			want = ErrPermanentAsRoot.Error()
		}
		by := p
		if len(r.QuitApps)+len(r.SettingsApps) > 0 {
			by = apps
		}
		if _, err := by.Make(r); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%+v: %v, want %q", r, err, want)
		}
	}
	d := p.d
	d.RootCheck = nil
	if _, err := New(d); err == nil {
		t.Error("a root planner without a root check")
	}
}

// Review settles a stored plan with the dry run: an item the dry run refuses
// moves to the rejected items, the facts about Restore stay with the item and
// are in the plan that Take hands out, and a plan that was taken is not reviewed.
func TestRootPlanReview(t *testing.T) {
	items, ids := many(3, 100)
	p := rootPlanner(t, items, nil)
	pl, err := p.Make(Request{Session: "s", Items: ids})
	if err != nil {
		t.Fatal(err)
	}
	out, err := p.Review(pl.ID, func(a Accepted) (*RestoreFacts, *Rejected) {
		switch a.Item.ID {
		case "i001":
			return nil, &Rejected{ItemID: a.Item.ID, Path: a.Item.Path, Reason: "owner-unexpected", Detail: "user 502"}
		case "i002":
			return &RestoreFacts{Available: false, Entries: 400000, Why: "too big", Attributes: true}, nil
		}
		return &RestoreFacts{Available: true, Entries: 2, Bytes: 5}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Accepted) != 2 || len(out.Rejected) != 1 || out.Rejected[0].ItemID != "i001" {
		t.Fatalf("settled %+v", out)
	}
	out.Accepted[0].Restore.Entries = 99 // a caller changing its copy changes nothing stored
	taken, err := p.Take(pl.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(taken.Accepted) != 2 || taken.Accepted[0].Restore == nil || taken.Accepted[0].Restore.Entries != 2 ||
		taken.Accepted[1].Restore.Why != "too big" || !taken.Accepted[1].Restore.Attributes {
		t.Errorf("taken %+v %+v", taken.Accepted[0].Restore, taken.Accepted[1].Restore)
	}
	if _, err := p.Review(pl.ID, func(Accepted) (*RestoreFacts, *Rejected) { return nil, nil }); !errors.Is(err, ErrPlanUsed) {
		t.Errorf("review of a taken plan: %v", err)
	}
	if _, err := p.Review("nope", func(Accepted) (*RestoreFacts, *Rejected) { return nil, nil }); !errors.Is(err, ErrUnknownPlan) {
		t.Errorf("review of an unknown plan: %v", err)
	}
	// The person's planner has no review.
	e := newEnv(t, spec{name: "a"})
	if _, err := e.p.Review("x", nil); err == nil {
		t.Error("the person's planner reviewed a plan")
	}
}
