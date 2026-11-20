//go:build preentest

package plan

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"gitlab.com/koushamad/preen/core/apps"
	"gitlab.com/koushamad/preen/core/catalogue"
	"gitlab.com/koushamad/preen/core/paths"
	"gitlab.com/koushamad/preen/core/scanner"
)

// The built-in catalogue: exactly the seven entries of design section 4 may be
// deleted permanently, and no other. A new entry is Trash only until someone
// sets the flag on purpose.
func TestPermanentAllowedEveryBuiltinEntry(t *testing.T) {
	t.Cleanup(paths.SetRootForTest(t.TempDir()))
	cat, err := catalogue.Builtin(catalogue.DefaultOptions())
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{
		"developer.xcode.module-cache": true, "developer.xcode.documentation-cache": true,
		"developer.packages.maven": true, "developer.packages.pnpm": true,
		"developer.packages.cocoapods": true, "developer.editors.playwright": true,
		"cleanup.installers": true,
	}
	var got []string
	for _, e := range cat.Entries() {
		it := scanner.Item{ID: "x", Path: "/x", RuleID: e.ID, Module: e.Module, Group: e.Group, Risk: e.Risk, Remove: e.Remove}
		ok := PermanentAllowed(it, cat.Entry)
		if ok != want[e.ID] {
			t.Errorf("%s (%s/%s): allowed = %v, want %v", e.ID, e.Risk, e.Remove, ok, want[e.ID])
		}
		if ok {
			got = append(got, e.ID)
		}
	}
	if len(got) != len(want) {
		sort.Strings(got)
		t.Errorf("allowed %v", got)
	}
	// An item whose own fields say something else is refused whatever the entry says.
	e, _ := cat.Entry("cleanup.installers")
	it := scanner.Item{ID: "x", Path: "/x", RuleID: e.ID, Module: e.Module, Risk: catalogue.RiskNeverAuto, Remove: catalogue.RemoveTrash}
	if PermanentAllowed(it, cat.Entry) {
		t.Error("a never-auto item")
	}
	it.Risk, it.Remove = catalogue.RiskReview, catalogue.RemoveDelete
	if PermanentAllowed(it, cat.Entry) {
		t.Error("an item that removes by delete already")
	}
	it.Remove, it.Module = catalogue.RemoveTrash, "files"
	if PermanentAllowed(it, cat.Entry) {
		t.Error("an item of the files module")
	}
	it.Module = e.Module
	if PermanentAllowed(it, nil) {
		t.Error("no entry lookup")
	}
	if PermanentAllowed(scanner.Item{RuleID: "nothing", Module: "cleanup", Risk: catalogue.RiskReview, Remove: catalogue.RemoveTrash}, cat.Entry) {
		t.Error("an unknown rule")
	}
}

func appItem(mod func(*scanner.Item)) scanner.Item {
	it := scanner.Item{
		ID: "i", Path: "/h/Library/Application Support/x", RuleID: scanner.RulePart, Module: "applications",
		Group: scanner.GroupInstalledApps, Risk: catalogue.RiskReview, Remove: catalogue.RemoveTrash,
		AppKey: "k", App: "com.acme.foo", AppName: "Foo", Part: "support", Match: "id",
	}
	if mod != nil {
		mod(&it)
	}
	return it
}

func TestPermanentAllowedApplicationCases(t *testing.T) {
	leftover := func(it *scanner.Item) {
		it.RuleID, it.Group, it.AppKey, it.Match = scanner.RuleLeftover, scanner.GroupLeftovers, "", ""
	}
	bundle := func(it *scanner.Item) {
		it.RuleID, it.Part, it.Match = RuleBundle, PartBundle, "bundle"
	}
	cases := []struct {
		name string
		mod  func(*scanner.Item)
		want bool
	}{
		{"support by id", nil, true},
		{"container by container", func(it *scanner.Item) { it.Part, it.Match = "container", "container" }, true},
		{"preferences", func(it *scanner.Item) { it.Part = PartPreferences }, true},
		{"caches", func(it *scanner.Item) { it.Part = "caches" }, true},
		{"logs", func(it *scanner.Item) { it.Part = "logs" }, true},
		{"saved state", func(it *scanner.Item) { it.Part = "saved-state" }, true},
		{"web data", func(it *scanner.Item) { it.Part = "web-data" }, true},
		{"scripts", func(it *scanner.Item) { it.Part = "scripts" }, true},
		{"launch agent is a startup plist", func(it *scanner.Item) { it.Part = "launch-agent" }, false},
		{"leftover launch agent", func(it *scanner.Item) { leftover(it); it.Part = "launch-agent" }, false},
		{"leftover container without documents", func(it *scanner.Item) { leftover(it); it.Part = "container" }, true},
		{"leftover container with documents", func(it *scanner.Item) { leftover(it); it.Part = "container"; it.Holds = "documents" }, false},
		{"unknown part kind", func(it *scanner.Item) { it.Part = "other" }, false},
		{"matched by name", func(it *scanner.Item) { it.Match = "name" }, false},
		{"no match", func(it *scanner.Item) { it.Match = "" }, false},
		{"shared", func(it *scanner.Item) { it.AppKey, it.AppKeys = "", []string{"a", "b"} }, false},
		{"holds documents", func(it *scanner.Item) { it.Holds = "documents" }, false},
		{"holds large", func(it *scanner.Item) { it.Holds = scanner.HoldsLarge }, false},
		{"holds another module's item", func(it *scanner.Item) { it.Holds = "Xcode archives" }, false},
		{"never-auto", func(it *scanner.Item) { it.Risk = catalogue.RiskNeverAuto }, false},
		{"safe", func(it *scanner.Item) { it.Risk = catalogue.RiskSafe }, false},
		{"remove by delete", func(it *scanner.Item) { it.Remove = catalogue.RemoveDelete }, false},
		{"system file", func(it *scanner.Item) { it.Part = PartSystem }, false},
		{"leftover", leftover, true},
		{"leftover that holds documents", func(it *scanner.Item) { leftover(it); it.Holds = "documents" }, false},
		{"leftover never-auto", func(it *scanner.Item) { leftover(it); it.Risk = catalogue.RiskNeverAuto }, false},
		{"bundle (may be)", bundle, true},
		{"bundle never-auto", func(it *scanner.Item) { bundle(it); it.Risk = catalogue.RiskNeverAuto }, false},
		{"bundle claiming another rule", func(it *scanner.Item) { bundle(it); it.RuleID = scanner.RulePart }, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			it := appItem(c.mod)
			if got := PermanentAllowed(it, nil); got != c.want {
				t.Errorf("allowed = %v, want %v", got, c.want)
			}
			// AppPolicy agrees for the permanent action, and still says Trash only
			// for everything else.
			if got := AppPolicy(it, ActionDeletePermanently) == ""; got && !c.want {
				t.Error("AppPolicy lets a permanent delete through")
			}
			if c.want && KindGuard(it) == "" && it.AppKey != "" && AppPolicy(it, ActionDeletePermanently) != "" {
				t.Errorf("AppPolicy refuses: %s", AppPolicy(it, ActionDeletePermanently))
			}
			if AppPolicy(it, ActionDelete) == "" {
				t.Error("AppPolicy lets a plain delete through")
			}
		})
	}
}

func TestRemovalChoiceIsCheckedForTheWholeRequest(t *testing.T) {
	e := newEnv(t, spec{name: "a"})
	for _, bad := range []Removal{"delete", "Trash", "permanent", " "} {
		_, err := e.p.Make(Request{Session: e.sess.ID(), Items: []string{e.id("a")}, Removal: bad})
		if !errors.Is(err, ErrUnknownRemoval) {
			t.Errorf("%q: err = %v", bad, err)
		}
	}
	// Both good values and the empty one are fine.
	for _, ok := range []Removal{"", RemovalTrash, RemovalDeletePermanently} {
		if _, err := e.p.Make(Request{Session: e.sess.ID(), Items: []string{e.id("a")}, Removal: ok}); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
	// As root a permanent request is refused before any item is looked at, an
	// unknown one is still refused as unknown, and a Trash request is not touched.
	e.p.d.IsRoot = func() bool { return true }
	_, err := e.p.Make(Request{Session: e.sess.ID(), Items: []string{"no-such-item"}, Removal: RemovalDeletePermanently})
	if !errors.Is(err, ErrPermanentAsRoot) {
		t.Errorf("root: err = %v", err)
	}
	if _, err := e.p.Make(Request{Session: e.sess.ID(), Items: []string{e.id("a")}, Removal: "x"}); !errors.Is(err, ErrUnknownRemoval) {
		t.Errorf("root, unknown: err = %v", err)
	}
	if _, err := e.p.Make(Request{Session: e.sess.ID(), Items: []string{e.id("a")}}); err != nil {
		t.Errorf("root, trash: %v", err)
	}
}

// permEnv is an env with four review or never-auto rules and one safe one, in
// which only "flag" carries the catalogue flag.
func permEnv(t *testing.T) *env {
	e := newEnv(t,
		spec{name: "safe"},
		spec{name: "flag", risk: "review"},
		spec{name: "plain", risk: "review"},
		spec{name: "never", risk: "never-auto"},
	)
	orig := e.p.d.Entry
	e.p.d.Entry = func(id string) (catalogue.Entry, bool) {
		en, ok := orig(id)
		if ok && id == "flag" {
			en.CanDeletePermanently = true
		}
		return en, ok
	}
	return e
}

func actions(pl *Plan) map[string]Action {
	out := map[string]Action{}
	for _, a := range pl.Accepted {
		out[a.Item.RuleID] = a.Action
	}
	return out
}

// A trash plan is exactly what it was: no new action and no new field but the
// word. A permanent plan accepts and rejects exactly the same items; only the
// flagged review item changes its action.
func TestPermanentPlanAcceptsTheSameItemsAndChangesOnlyAllowedOnes(t *testing.T) {
	e := permEnv(t)
	names := []string{"safe", "flag", "plain", "never"}
	ids := func() []string {
		var r []string
		for _, n := range names {
			r = append(r, e.id(n))
		}
		return r
	}()
	conf := map[string]bool{e.id("never"): true}
	mk := func(r Removal) *Plan {
		pl, err := e.p.Make(Request{Session: e.sess.ID(), Items: ids, Confirmed: conf, Removal: r})
		if err != nil {
			t.Fatal(err)
		}
		return pl
	}
	trash, none, perm := mk(RemovalTrash), mk(""), mk(RemovalDeletePermanently)

	wantTrash := map[string]Action{"safe": ActionDelete, "flag": ActionTrash, "plain": ActionTrash, "never": ActionTrash}
	for name, pl := range map[string]*Plan{"trash": trash, "empty": none} {
		if !reflect.DeepEqual(actions(pl), wantTrash) || pl.Removal != RemovalTrash || len(pl.Rejected) != 0 {
			t.Errorf("%s plan: %v removal %q rejected %+v", name, actions(pl), pl.Removal, pl.Rejected)
		}
		for _, a := range pl.Accepted {
			if a.Action == ActionDeletePermanently {
				t.Errorf("%s plan holds a permanent delete", name)
			}
		}
	}
	wantPerm := map[string]Action{"safe": ActionDelete, "flag": ActionDeletePermanently, "plain": ActionTrash, "never": ActionTrash}
	if !reflect.DeepEqual(actions(perm), wantPerm) || perm.Removal != RemovalDeletePermanently {
		t.Errorf("permanent plan: %v removal %q", actions(perm), perm.Removal)
	}
	if !reflect.DeepEqual(acceptedIDs(trash), acceptedIDs(perm)) || !reflect.DeepEqual(trash.Rejected, perm.Rejected) {
		t.Errorf("not the same items: %v / %v", acceptedIDs(trash), acceptedIDs(perm))
	}

	// The choice is kept by the stored plan, and cannot change after.
	got, err := e.p.Take(perm.ID)
	if err != nil || got.Removal != RemovalDeletePermanently {
		t.Fatalf("Take: %+v %v", got, err)
	}
	if got.Accepted[1].Action != ActionDeletePermanently && got.Accepted[0].Action != ActionDeletePermanently {
		t.Errorf("the stored plan lost the action: %+v", got.Accepted)
	}
}

// A permanent plan still refuses what a trash plan refuses, with the same reason.
func TestPermanentPlanKeepsEveryRefusal(t *testing.T) {
	e := permEnv(t)
	e.owner = func([]string) (bool, string, error) { return true, "com.x", nil }
	// Give the flagged rule an owner that runs, by hand-made item.
	it := fakeItem(e.home, catalogue.RiskReview, catalogue.RemoveTrash, "g")
	it.RuleID, it.Owners = "flag", []string{"com.x"}
	e.p.session = func(string) (source, bool) {
		return fakeSession{items: map[string]scanner.Item{"x": it}, state: scanner.Finished, ended: t0}, true
	}
	for _, r := range []Removal{RemovalTrash, RemovalDeletePermanently} {
		pl, err := e.p.Make(Request{Session: "s", Items: []string{"x"}, Removal: r})
		if err != nil {
			t.Fatal(err)
		}
		if got := wantRejected(t, pl, ReasonOwnerRunning); got.ItemID != "x" {
			t.Errorf("%q: %+v", r, got)
		}
	}
}

// bundle in the fake system applications folder, the walk answered by a seam.
func permBundle(t *testing.T) (*appEnv, scanner.Item) {
	a := newAppEnv(t)
	it := a.sysBundle("b", "Foo", "com.acme.foo")
	a.put(it)
	return a, it
}

func (a *appEnv) permPlan(confirmed []string, ids ...string) *Plan {
	a.t.Helper()
	c := map[string]bool{}
	for _, id := range confirmed {
		c[id] = true
	}
	pl, err := a.p.Make(Request{Session: "s", Items: ids, Confirmed: c, Removal: RemovalDeletePermanently})
	if err != nil {
		a.t.Fatal(err)
	}
	return pl
}

func TestPermanentUninstallDecidesEachKind(t *testing.T) {
	a, bundle := permBundle(t)
	var walked []string
	a.p.d.Removable = func(it scanner.Item) error { walked = append(walked, it.ID); return nil }
	a.part("p-id", bundle.AppKey, "com.acme.foo")
	byName := a.part("p-name", bundle.AppKey, "com.acme.foo")
	byName.Match = "name"
	a.put(byName)
	holds := a.part("p-holds", bundle.AppKey, "com.acme.foo")
	holds.Holds = "documents"
	a.put(holds)
	a.leftover("l1", "com.gone.app")
	a.shared("sh", "com.acme.foo", bundle.AppKey, "k-other")
	other := a.bundleAt("b2", filepath.Join(a.sysApps(), "Bar.app"), "com.acme.bar", "k-other")
	a.put(other)

	ids := []string{"p-id", "p-name", "p-holds", "l1", "sh", "b", "b2"}
	pl := a.permPlan(nil, ids...)
	if len(pl.Rejected) != 0 {
		t.Fatalf("rejected %+v", pl.Rejected)
	}
	got := actions2(pl)
	want := map[string]Action{
		"p-id": ActionDeletePermanently, "p-name": ActionTrash, "p-holds": ActionTrash,
		"l1": ActionDeletePermanently, "sh": ActionTrash,
		"b": ActionDeletePermanently, "b2": ActionDeletePermanently,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("actions\n got %v\nwant %v", got, want)
	}
	// The bundles run first, then the rest in the order of the request, the
	// shared part after the single-app parts.
	order := acceptedIDs(pl)
	if !reflect.DeepEqual(order[:2], []string{"b", "b2"}) || order[len(order)-1] != "sh" {
		t.Errorf("order %v", order)
	}
	sort.Strings(walked)
	if !reflect.DeepEqual(walked, []string{"b", "b2"}) {
		t.Errorf("the walk ran for %v, want the two bundles only", walked)
	}

	// The same selection as a trash plan: same items, all Trash, bundles first,
	// no walk.
	walked = nil
	tp, err := a.p.Make(Request{Session: "s", Items: ids})
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range tp.Accepted {
		if x.Action != ActionTrash {
			t.Errorf("trash plan: %s is %s", x.Item.ID, x.Action)
		}
	}
	if o := acceptedIDs(tp); o[0] != "b2" && o[0] != "b" || len(walked) != 0 {
		t.Errorf("trash plan order %v, walks %v", o, walked)
	}
}

func actions2(pl *Plan) map[string]Action {
	out := map[string]Action{}
	for _, a := range pl.Accepted {
		out[a.Item.ID] = a.Action
	}
	return out
}

// Any error of the walk, whatever it is, keeps the Trash for the bundle, and the
// bundle is still accepted.
func TestBundleThatTheWalkRefusesKeepsTheTrash(t *testing.T) {
	for name, err := range map[string]error{
		"not removable": errors.New("fsx: some entries cannot be removed by the person"),
		"unknown":       os.ErrPermission,
	} {
		t.Run(name, func(t *testing.T) {
			a, _ := permBundle(t)
			a.p.d.Removable = func(scanner.Item) error { return err }
			pl := a.permPlan(nil, "b")
			if len(pl.Rejected) != 0 || len(pl.Accepted) != 1 || pl.Accepted[0].Action != ActionTrash {
				t.Fatalf("%+v %+v", pl.Accepted, pl.Rejected)
			}
		})
	}
}

// A bundle only the Finder can move is never deleted, and it is not walked.
func TestFinderBundleStaysWithTheFinder(t *testing.T) {
	a, _ := permBundle(t)
	a.t.Cleanup(apps.SetUIDForTest(uint32(os.Getuid()) + 1))
	walked := false
	a.p.d.Removable = func(scanner.Item) error { walked = true; return nil }
	pl := a.permPlan([]string{"b"}, "b")
	if len(pl.Accepted) != 1 || pl.Accepted[0].Action != ActionRecycle || walked {
		t.Fatalf("%+v %+v walked %v", pl.Accepted, pl.Rejected, walked)
	}
	// Unconfirmed it is refused exactly as in a trash plan.
	pl = a.permPlan(nil, "b")
	if r := rejection(t, pl, "b"); r.Reason != ReasonNeedsConfirmation {
		t.Errorf("%+v", r)
	}
}

// The real walk, with nothing replaced: a bundle of the person passes, and one
// with a locked file inside keeps the Trash.
func TestRealWalkDecidesForABundle(t *testing.T) {
	a, bundle := permBundle(t)
	if pl := a.permPlan(nil, "b"); len(pl.Accepted) != 1 || pl.Accepted[0].Action != ActionDeletePermanently {
		t.Fatalf("plain bundle: %+v %+v", pl.Accepted, pl.Rejected)
	}
	locked := filepath.Join(bundle.Path, "Contents", "locked")
	if err := os.WriteFile(locked, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := unix.Chflags(locked, unix.UF_IMMUTABLE); err != nil {
		t.Skipf("cannot set a flag here: %v", err)
	}
	t.Cleanup(func() { unix.Chflags(locked, 0) })
	// The folder changed since the scan only in a file, so its identity holds.
	pl := a.permPlan(nil, "b")
	if len(pl.Accepted) != 1 || pl.Accepted[0].Action != ActionTrash {
		t.Fatalf("locked bundle: %+v %+v", pl.Accepted, pl.Rejected)
	}
	if err := RemovableBundle(bundle); err == nil || !strings.Contains(err.Error(), "locked") {
		t.Errorf("RemovableBundle = %v", err)
	}
}

func TestRemovableBundleRefusesWhatItCannotOpen(t *testing.T) {
	if RemovableBundle(scanner.Item{Path: "relative/Foo.app"}) == nil {
		t.Error("a relative path")
	}
	if RemovableBundle(scanner.Item{Path: "/nowhere/at/all/Foo.app"}) == nil {
		t.Error("a missing folder")
	}
}

func TestTotalsPerActionAndPerApp(t *testing.T) {
	a, bundle := permBundle(t)
	a.p.d.Removable = func(scanner.Item) error { return nil }
	p1 := a.part("p-id", bundle.AppKey, "com.acme.foo")
	p1.SizeOnDisk = 100
	a.put(p1)
	n := a.part("p-name", bundle.AppKey, "com.acme.foo")
	n.Match, n.SizeOnDisk = "name", 30
	a.put(n)
	l := a.leftover("l1", "com.gone.app")
	l.SizeOnDisk = 7
	a.put(l)
	bundle.SizeOnDisk = 1000
	a.put(bundle)
	pl := a.permPlan(nil, "p-id", "p-name", "l1", "b")
	tot := pl.Totals()
	if tot[ActionDeletePermanently] != (ActionTotal{3, 1107}) || tot[ActionTrash] != (ActionTotal{1, 30}) {
		t.Errorf("totals %+v", tot)
	}
	at := pl.AppTotals()
	if len(at) != 2 {
		t.Fatalf("apps %+v", at)
	}
	byName := map[string]AppTotal{}
	for _, x := range at {
		byName[x.Name] = x
	}
	foo := byName["com.acme.foo"]
	if foo.DeleteItems != 2 || foo.DeleteBytes != 1100 || foo.TrashItems != 1 || foo.TrashBytes != 30 {
		t.Errorf("foo %+v", foo)
	}
	gone := byName["com.gone.app"]
	if gone.DeleteItems != 1 || gone.DeleteBytes != 7 || gone.TrashItems != 0 {
		t.Errorf("gone %+v", gone)
	}
	// The per-app and the per-action numbers add up.
	var di, ti int
	for _, x := range at {
		di += x.DeleteItems
		ti += x.TrashItems
	}
	if di != tot[ActionDeletePermanently].Items || ti != tot[ActionTrash].Items {
		t.Errorf("per app %d/%d, per action %+v", di, ti, tot)
	}
}

// RunOrder: every bundle goes first, whichever way it goes (fixes 0.2.1, rule
// 10), in the plan's order, and a plain list is untouched.
func TestRunOrderPutsEveryBundleFirst(t *testing.T) {
	b := func(id string, act Action) Accepted {
		return Accepted{Item: appItem(func(it *scanner.Item) { it.ID = id; it.RuleID, it.Part = RuleBundle, PartBundle }), Action: act}
	}
	p := func(id string) Accepted {
		return Accepted{Item: appItem(func(it *scanner.Item) { it.ID = id }), Action: ActionDeletePermanently}
	}
	in := []Accepted{p("p1"), b("bt", ActionTrash), b("bp", ActionDeletePermanently), p("p2"), b("br", ActionRecycle)}
	var got []string
	for _, a := range RunOrder(in) {
		got = append(got, a.Item.ID)
	}
	if want := []string{"bt", "bp", "br", "p1", "p2"}; !reflect.DeepEqual(got, want) {
		t.Errorf("order %v, want %v", got, want)
	}
	plain := []Accepted{p("p1"), p("p2")}
	if !reflect.DeepEqual(RunOrder(plain), plain) {
		t.Error("a plain list changed")
	}
}

// The parts follow the bundle: when the request names an app's bundle and the
// bundle is not deleted permanently, every part of the app goes to the Trash.
func TestPartsFollowTheBundle(t *testing.T) {
	setup := func(t *testing.T) (*appEnv, scanner.Item) {
		a, b := permBundle(t)
		p := a.part("p1", b.AppKey, "com.acme.foo")
		p.SizeOnDisk = 10
		a.put(p)
		q := a.part("p2", b.AppKey, "com.acme.foo")
		q.Part, q.Match, q.SizeOnDisk = "container", "container", 20
		a.put(q)
		l := a.leftover("l1", "com.gone.app")
		l.SizeOnDisk = 5
		a.put(l)
		b.SizeOnDisk = 1000
		a.put(b)
		return a, b
	}
	check := func(t *testing.T, pl *Plan, bundle, parts Action, bundleAccepted bool) {
		t.Helper()
		got := actions2(pl)
		if bundleAccepted && got["b"] != bundle {
			t.Errorf("bundle %q, want %q", got["b"], bundle)
		}
		if !bundleAccepted {
			if _, ok := got["b"]; ok {
				t.Errorf("bundle accepted: %v", got)
			}
		}
		if got["p1"] != parts || got["p2"] != parts {
			t.Errorf("parts %q %q, want %q", got["p1"], got["p2"], parts)
		}
		if got["l1"] != ActionDeletePermanently {
			t.Errorf("leftover %q", got["l1"])
		}
	}
	ids := []string{"p1", "p2", "l1", "b"}

	t.Run("bundle deleted permanently: parts too", func(t *testing.T) {
		a, _ := setup(t)
		a.p.d.Removable = func(scanner.Item) error { return nil }
		pl := a.permPlan(nil, ids...)
		check(t, pl, ActionDeletePermanently, ActionDeletePermanently, true)
		tot := pl.Totals()
		if tot[ActionDeletePermanently] != (ActionTotal{4, 1035}) || tot[ActionTrash].Items != 0 {
			t.Errorf("totals %+v", tot)
		}
	})
	t.Run("walk error", func(t *testing.T) {
		a, _ := setup(t)
		a.p.d.Removable = func(scanner.Item) error { return errors.New("no") }
		pl := a.permPlan(nil, ids...)
		check(t, pl, ActionTrash, ActionTrash, true)
		// The truth for the app: nothing of it is deleted for good.
		for _, x := range pl.AppTotals() {
			if x.Name == "com.acme.foo" && (x.DeleteItems != 0 || x.TrashItems != 3 || x.TrashBytes != 1030) {
				t.Errorf("app totals %+v", x)
			}
		}
		if tot := pl.Totals(); tot[ActionDeletePermanently] != (ActionTotal{1, 5}) || tot[ActionTrash] != (ActionTotal{3, 1030}) {
			t.Errorf("totals %+v", tot)
		}
		// The order is the Trash order: the bundle first, then the parts.
		if o := acceptedIDs(pl); o[0] != "b" {
			t.Errorf("order %v", o)
		}
	})
	t.Run("through the Finder", func(t *testing.T) {
		a, _ := setup(t)
		a.t.Cleanup(apps.SetUIDForTest(uint32(os.Getuid()) + 1))
		a.p.d.Removable = func(scanner.Item) error { return nil }
		pl := a.permPlan([]string{"b"}, ids...)
		check(t, pl, ActionRecycle, ActionTrash, true)
	})
	t.Run("bundle refused", func(t *testing.T) {
		a, b := setup(t)
		a.p.d.Removable = func(scanner.Item) error { return nil }
		a.p.d.EngineExe = func() (string, error) { return filepath.Join(b.Path, "Contents", "MacOS", "preen"), nil }
		pl := a.permPlan(nil, ids...)
		rejection(t, pl, "b")
		// Fixes 0.2.1, rule 10: the app stays, so its parts are refused with it.
		for _, id := range []string{"p1", "p2"} {
			if r := rejection(t, pl, id); r.Reason != ReasonAppStays {
				t.Errorf("%s: %+v", id, r)
			}
		}
		if _, ok := actions2(pl)["l1"]; !ok {
			t.Error("the leftover of a gone app was refused with the app that stays")
		}
	})
	t.Run("bundle dropped because a part runs", func(t *testing.T) {
		a, _ := setup(t)
		a.p.d.Removable = func(scanner.Item) error { return nil }
		a.inside = func(dir string) (string, bool, error) {
			return "Foo", strings.HasSuffix(dir, "/p2"), nil
		}
		pl := a.permPlan(nil, ids...)
		rejection(t, pl, "b")
		rejection(t, pl, "p2")
		// The app stays (a part of it runs), so p1 is refused with it (rule 10).
		if r := rejection(t, pl, "p1"); r.Reason != ReasonAppStays {
			t.Errorf("p1 %+v", r)
		}
	})
	t.Run("bundle not named: a reset keeps the table", func(t *testing.T) {
		a, _ := setup(t)
		pl := a.permPlan(nil, "p1", "p2", "l1")
		for _, id := range []string{"p1", "p2", "l1"} {
			if got := actions2(pl)[id]; got != ActionDeletePermanently {
				t.Errorf("%s %q", id, got)
			}
		}
	})
}

// The per-app rows add up to the totals, the shared parts have a row of their
// own, and a part with one entry in AppKeys is that app's.
func TestAppTotalsAddUpWithSharedAndSingleKeys(t *testing.T) {
	a, bundle := permBundle(t)
	a.p.d.Removable = func(scanner.Item) error { return errors.New("no") }
	other := a.bundleAt("b2", filepath.Join(a.sysApps(), "Bar.app"), "com.acme.bar", "k-other")
	a.put(other)
	sh := a.shared("sh", "com.acme.foo", bundle.AppKey, "k-other")
	sh.SizeOnDisk = 40
	a.put(sh)
	one := a.part("one", "", "com.acme.foo")
	one.AppKeys, one.SizeOnDisk = []string{bundle.AppKey}, 6
	a.put(one)
	l := a.leftover("l1", "com.gone.app")
	l.SizeOnDisk = 5
	a.put(l)
	pl := a.permPlan(nil, "sh", "one", "l1", "b", "b2")
	tot := pl.Totals()
	var di, ti int
	var db, tb int64
	shared := 0
	for _, x := range pl.AppTotals() {
		di, ti, db, tb = di+x.DeleteItems, ti+x.TrashItems, db+x.DeleteBytes, tb+x.TrashBytes
		if x.Shared {
			shared++
			if x.TrashItems != 1 || x.TrashBytes != 40 || x.DeleteItems != 0 {
				t.Errorf("shared row %+v", x)
			}
		}
		if x.Key == bundle.AppKey && x.TrashItems != 2 { // the bundle and the single-key part
			t.Errorf("foo row %+v", x)
		}
	}
	if shared != 1 || !pl.AppTotals()[len(pl.AppTotals())-1].Shared {
		t.Errorf("shared rows %d, rows %+v", shared, pl.AppTotals())
	}
	if di != tot[ActionDeletePermanently].Items || ti != tot[ActionTrash].Items ||
		int64(db) != tot[ActionDeletePermanently].Bytes || tb != tot[ActionTrash].Bytes {
		t.Errorf("rows %d/%d %d/%d, totals %+v", di, ti, db, tb, tot)
	}
}

// A leftover that holds anything, documents included, stays on the Trash in a
// permanent plan; one that holds nothing may be deleted for good.
func TestLeftoverThatHoldsStaysOnTheTrash(t *testing.T) {
	a := newAppEnv(t)
	held := a.leftover("held", "com.gone.novel")
	held.Part, held.Holds = "container", "documents"
	a.put(held)
	clear := a.leftover("clear", "com.gone.plain")
	clear.Part = "container"
	a.put(clear)
	pl := a.permPlan(nil, "held", "clear")
	got := actions2(pl)
	if got["held"] != ActionTrash || got["clear"] != ActionDeletePermanently {
		t.Errorf("actions %v", got)
	}
}
