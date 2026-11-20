//go:build preentest

package plan

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"gitlab.com/koushamad/preen/core/apps"
	"gitlab.com/koushamad/preen/core/catalogue"
	"gitlab.com/koushamad/preen/core/paths"
	"gitlab.com/koushamad/preen/core/procs"
	"gitlab.com/koushamad/preen/core/scanner"
)

// appEnv is a planner over hand-built items of the applications module, with the
// two seams of the module replaced by recorded fakes. Nothing here asks the real
// process list or Launch Services.
type appEnv struct {
	*env
	items map[string]scanner.Item

	// inside answers RunningInside by path; nothing runs by default.
	inside      func(dir string) (string, bool, error)
	insideCalls []string
	// known answers AppKnown by id; nothing is known by default.
	known      func(id string) (bool, error)
	knownCalls []string
}

func newAppEnv(t *testing.T) *appEnv {
	t.Helper()
	// One ordinary cleanup item, so that the plan has a module that is not
	// the applications module to compare with.
	a := &appEnv{env: newEnv(t, spec{name: "a"}), items: map[string]scanner.Item{}}
	// Bundles are checked against the app folders: a fake system root beside the
	// fake home, and the real inspection of a bundle on it.
	t.Cleanup(paths.SetSystemRootForTest(t.TempDir()))
	a.p.d.InspectBundle = apps.InspectBundle
	a.p.d.EngineExe = func() (string, error) { return "/preen-test-engine/preen", nil }
	a.inside = func(string) (string, bool, error) { return "", false, nil }
	a.known = func(string) (bool, error) { return false, nil }
	a.p.d.RunningInside = func(dir string) (string, bool, error) {
		a.insideCalls = append(a.insideCalls, dir)
		return a.inside(dir)
	}
	a.p.d.AppKnown = func(id string) (bool, error) {
		a.knownCalls = append(a.knownCalls, id)
		return a.known(id)
	}
	for _, it := range a.sess.Items() {
		a.items[it.ID] = it
	}
	a.p.session = func(string) (source, bool) {
		return fakeSession{items: a.items, state: scanner.Finished, ended: t0}, true
	}
	return a
}

// part adds a part of an installed app.
func (a *appEnv) part(id, key, app string) scanner.Item {
	it := scanner.Item{
		ID: id, Path: filepath.Join(a.home, "Library", "Application Support", id),
		RuleID: scanner.RulePart, Module: "applications", Group: scanner.GroupInstalledApps,
		Risk: catalogue.RiskReview, Remove: catalogue.RemoveTrash,
		Owners: []string{app}, AppKey: key, App: app, AppName: app, Part: "support", Match: "id", AppDefault: true,
	}
	a.items[id] = it
	return it
}

// shared adds a part that several bundles claim.
func (a *appEnv) shared(id, app string, keys ...string) scanner.Item {
	it := a.part(id, "", app)
	it.AppKeys = keys
	a.items[id] = it
	return it
}

// leftover adds a leftover of an app that is gone.
func (a *appEnv) leftover(id, app string) scanner.Item {
	it := scanner.Item{
		ID: id, Path: filepath.Join(a.home, "Library", "Application Support", id),
		RuleID: scanner.RuleLeftover, Module: "applications", Group: scanner.GroupLeftovers,
		Risk: catalogue.RiskReview, Remove: catalogue.RemoveTrash,
		Owners: []string{app}, App: app, AppName: app, Part: "support",
	}
	a.items[id] = it
	return it
}

// infoPlist is the Info.plist of a bundle with an id.
func infoPlist(id string) string {
	return `<?xml version="1.0" encoding="UTF-8"?><plist version="1.0"><dict>` +
		`<key>CFBundleIdentifier</key><string>` + id + `</string></dict></plist>`
}

// bundle adds an app bundle in ~/Applications of the fake home, as a real folder
// with an Info.plist, and the item the scan would make for it. Nothing in this
// package executes it.
func (a *appEnv) bundle(id, key, app string) scanner.Item {
	path := filepath.Join(a.home, "Applications", id+".app")
	if err := os.MkdirAll(filepath.Join(path, "Contents"), 0o755); err != nil {
		a.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, "Contents", "Info.plist"), []byte(infoPlist(app)), 0o644); err != nil {
		a.t.Fatal(err)
	}
	facts, err := apps.InspectBundle(path)
	if err != nil {
		a.t.Fatal(err)
	}
	it := scanner.Item{
		ID: id, Path: path, Identity: facts.Identity,
		RuleID: RuleBundle, Module: "applications", Group: scanner.GroupInstalledApps,
		Risk: catalogue.RiskReview, Remove: catalogue.RemoveTrash,
		Owners: []string{app}, AppKey: key, App: app, AppName: app, Part: PartBundle, Match: "bundle",
	}
	a.items[id] = it
	return it
}

func (a *appEnv) put(it scanner.Item) { a.items[it.ID] = it }

func (a *appEnv) plan(confirmed []string, ids ...string) *Plan {
	a.t.Helper()
	c := map[string]bool{}
	for _, id := range confirmed {
		c[id] = true
	}
	pl, err := a.p.Make(Request{Session: "s", Items: ids, Confirmed: c})
	if err != nil {
		a.t.Fatal(err)
	}
	return pl
}

func acceptedIDs(pl *Plan) []string {
	var out []string
	for _, a := range pl.Accepted {
		out = append(out, a.Item.ID)
	}
	return out
}

func rejection(t *testing.T, pl *Plan, id string) Rejected {
	t.Helper()
	for _, r := range pl.Rejected {
		if r.ItemID == id {
			return r
		}
	}
	t.Fatalf("%s is not rejected: accepted %v rejected %+v", id, acceptedIDs(pl), pl.Rejected)
	return Rejected{}
}

// B3: a part of an app with nothing running and a leftover with no app are
// accepted, and go to the Trash.
func TestAppItemsAreAcceptedWhenEveryCheckPasses(t *testing.T) {
	a := newAppEnv(t)
	a.part("p1", "k1", "com.acme.foo")
	a.leftover("l1", "com.gone.app")
	pl := a.plan(nil, "p1", "l1")
	if len(pl.Rejected) != 0 || !reflect.DeepEqual(acceptedIDs(pl), []string{"p1", "l1"}) {
		t.Fatalf("accepted %v rejected %+v", acceptedIDs(pl), pl.Rejected)
	}
	for _, x := range pl.Accepted {
		if x.Action != ActionTrash {
			t.Errorf("%s: action %q, want trash", x.Item.ID, x.Action)
		}
	}
	// The path of each item was asked about, as the scan wrote it.
	want := []string{a.items["p1"].Path, a.items["l1"].Path}
	if !reflect.DeepEqual(a.insideCalls, want) {
		t.Errorf("RunningInside asked for %v, want %v", a.insideCalls, want)
	}
	// Only the leftover is asked about its app.
	if !reflect.DeepEqual(a.knownCalls, []string{"com.gone.app"}) {
		t.Errorf("AppKnown asked for %v, want only the leftover's id", a.knownCalls)
	}
}

// B3b: something that runs from inside the item refuses it, with the name.
func TestAppItemRefusedWhileSomethingRunsInsideIt(t *testing.T) {
	a := newAppEnv(t)
	a.part("p1", "k1", "com.acme.foo")
	a.part("p2", "k1", "com.acme.foo")
	a.inside = func(dir string) (string, bool, error) {
		if strings.HasSuffix(dir, "/p1") {
			return "FooUpdater", true, nil
		}
		return "", false, nil
	}
	pl := a.plan(nil, "p1", "p2")
	r := rejection(t, pl, "p1")
	if r.Reason != ReasonOwnerRunning || !strings.Contains(r.Detail, "FooUpdater") {
		t.Errorf("p1: %+v, want owner-running naming FooUpdater", r)
	}
	if !reflect.DeepEqual(acceptedIDs(pl), []string{"p2"}) {
		t.Errorf("accepted %v, want only p2", acceptedIDs(pl))
	}
}

// B3b: an error, an incomplete process list, a missing seam: owner-unknown.
func TestAppItemFailsClosedWhenTheProcessListCannotBeRead(t *testing.T) {
	for name, set := range map[string]func(a *appEnv){
		"error": func(a *appEnv) {
			a.inside = func(string) (string, bool, error) { return "", false, errors.New("boom") }
		},
		"incomplete": func(a *appEnv) {
			a.inside = func(string) (string, bool, error) { return "", false, procs.ErrIncomplete }
		},
		"missing seam":   func(a *appEnv) { a.p.d.RunningInside = nil },
		"error + no who": func(a *appEnv) { a.inside = func(string) (string, bool, error) { return "", false, errors.New("x") } },
	} {
		t.Run(name, func(t *testing.T) {
			a := newAppEnv(t)
			a.part("p1", "k1", "com.acme.foo")
			a.leftover("l1", "com.gone.app")
			set(a)
			pl := a.plan(nil, "p1", "l1")
			if len(pl.Accepted) != 0 {
				t.Fatalf("accepted %v", acceptedIDs(pl))
			}
			for _, id := range []string{"p1", "l1"} {
				if r := rejection(t, pl, id); r.Reason != ReasonOwnerUnknown {
					t.Errorf("%s: reason %q, want owner-unknown", id, r.Reason)
				}
			}
			// The leftover is never asked about its app once the item is refused.
			if len(a.knownCalls) != 0 {
				t.Errorf("AppKnown asked for %v after a refusal", a.knownCalls)
			}
		})
	}
}

// B3a, then b: the owners by id are asked first and refuse first; the check of
// the path is not reached.
func TestAppOwnersByIDComeBeforeOwnersByPath(t *testing.T) {
	a := newAppEnv(t)
	a.part("p1", "k1", "com.acme.foo")
	a.e().owner = func(o []string) (bool, string, error) { return true, o[0], nil }
	pl := a.plan(nil, "p1")
	if r := rejection(t, pl, "p1"); r.Reason != ReasonOwnerRunning || !strings.Contains(r.Detail, "com.acme.foo") {
		t.Errorf("%+v", r)
	}
	if len(a.insideCalls) != 0 {
		t.Errorf("the path check ran after an owner by id refused: %v", a.insideCalls)
	}
	// An owner check that fails refuses as owner-unknown, as for every module.
	a.e().owner = func([]string) (bool, string, error) { return false, "", errors.New("boom") }
	pl = a.plan(nil, "p1")
	if r := rejection(t, pl, "p1"); r.Reason != ReasonOwnerUnknown {
		t.Errorf("%+v", r)
	}
}

func (a *appEnv) e() *env { return a.env }

// B3: the ignore list is checked before anything of the module.
func TestAppIgnoreListComesFirst(t *testing.T) {
	a := newAppEnv(t)
	it := a.leftover("l1", "com.gone.app")
	if _, err := a.store.AddIgnore("applications", it.Path); err != nil {
		t.Fatal(err)
	}
	a.known = func(string) (bool, error) { return true, nil }
	a.inside = func(string) (string, bool, error) { return "x", true, nil }
	pl := a.plan(nil, "l1")
	if r := rejection(t, pl, "l1"); r.Reason != ReasonIgnored {
		t.Errorf("%+v, want ignored", r)
	}
	if len(a.insideCalls)+len(a.knownCalls) != 0 {
		t.Errorf("asked after the ignore list refused: %v %v", a.insideCalls, a.knownCalls)
	}
}

// B3c: a leftover whose app is installed now is refused; failing to ask, a
// missing seam and an item that names no app are app-unknown.
func TestLeftoverIsAskedAgainAtPlanTime(t *testing.T) {
	a := newAppEnv(t)
	a.leftover("l1", "com.gone.app")
	a.known = func(string) (bool, error) { return true, nil }
	pl := a.plan(nil, "l1")
	r := rejection(t, pl, "l1")
	if r.Reason != ReasonAppInstalled || !strings.Contains(r.Detail, "com.gone.app") {
		t.Errorf("known: %+v, want app-installed", r)
	}

	a.known = func(string) (bool, error) { return false, errors.New("Launch Services is down") }
	if r := rejection(t, a.plan(nil, "l1"), "l1"); r.Reason != ReasonAppUnknown {
		t.Errorf("error: %+v, want app-unknown", r)
	}
	// An error together with "known" is still not a pass.
	a.known = func(string) (bool, error) { return true, errors.New("both") }
	if r := rejection(t, a.plan(nil, "l1"), "l1"); r.Reason != ReasonAppUnknown {
		t.Errorf("known with error: %+v, want app-unknown", r)
	}

	a.p.d.AppKnown = nil
	if r := rejection(t, a.plan(nil, "l1"), "l1"); r.Reason != ReasonAppUnknown {
		t.Errorf("missing seam: %+v, want app-unknown", r)
	}

	// An item with no app id cannot be asked about.
	a.p.d.AppKnown = func(id string) (bool, error) { a.knownCalls = append(a.knownCalls, id); return false, nil }
	a.knownCalls = nil
	noApp := a.leftover("l2", "")
	noApp.Owners = nil
	a.put(noApp)
	if r := rejection(t, a.plan(nil, "l2"), "l2"); r.Reason != ReasonAppUnknown {
		t.Errorf("no app id: %+v, want app-unknown", r)
	}
	if len(a.knownCalls) != 0 {
		t.Errorf("asked about an empty id: %v", a.knownCalls)
	}
}

// The re-check is for leftovers: a part of an installed app is never asked
// about, and does not need the seam.
func TestPartsDoNotAskLaunchServices(t *testing.T) {
	a := newAppEnv(t)
	a.part("p1", "k1", "com.acme.foo")
	a.p.d.AppKnown = nil
	a.known = func(string) (bool, error) { t.Fatal("asked"); return false, nil }
	if pl := a.plan(nil, "p1"); len(pl.Accepted) != 1 {
		t.Fatalf("%+v", pl.Rejected)
	}
}

// B3d: a shared part is refused unless the bundle of every app that carries it
// is accepted in the same plan.
func TestSharedPartNeedsEveryBundleInThePlan(t *testing.T) {
	a := newAppEnv(t)
	a.shared("s1", "com.acme.shared", "k1", "k2")
	a.bundle("b1", "k1", "com.acme.one")
	a.bundle("b2", "k2", "com.acme.two")
	a.bundle("b3", "k3", "com.acme.three")

	// No bundle.
	pl := a.plan(nil, "s1")
	if r := rejection(t, pl, "s1"); r.Reason != ReasonShared {
		t.Errorf("no bundle: %+v", r)
	}
	if len(pl.Accepted) != 0 {
		t.Errorf("accepted %v", acceptedIDs(pl))
	}
	// One of two bundles.
	pl = a.plan(nil, "s1", "b1")
	if r := rejection(t, pl, "s1"); r.Reason != ReasonShared {
		t.Errorf("one of two: %+v", r)
	}
	if !reflect.DeepEqual(acceptedIDs(pl), []string{"b1"}) {
		t.Errorf("accepted %v, want only the bundle", acceptedIDs(pl))
	}
	// A bundle of another app does not count.
	pl = a.plan(nil, "s1", "b1", "b3")
	if r := rejection(t, pl, "s1"); r.Reason != ReasonShared {
		t.Errorf("a stranger's bundle: %+v", r)
	}
	// Both, the part named after its bundles: it is accepted, after them.
	pl = a.plan(nil, "b1", "b2", "s1")
	if len(pl.Rejected) != 0 || !reflect.DeepEqual(acceptedIDs(pl), []string{"b1", "b2", "s1"}) {
		t.Errorf("both: accepted %v rejected %+v", acceptedIDs(pl), pl.Rejected)
	}
}

// B3d: a bundle that the plan refused does not count as accepted.
func TestSharedPartIsRefusedWhenOneBundleWasRefused(t *testing.T) {
	a := newAppEnv(t)
	a.shared("s1", "com.acme.shared", "k1", "k2")
	a.bundle("b1", "k1", "com.acme.one")
	b2 := a.bundle("b2", "k2", "com.acme.two")
	b2.Risk = catalogue.RiskNeverAuto // refused: it is not confirmed
	a.put(b2)
	pl := a.plan(nil, "s1", "b1", "b2")
	if r := rejection(t, pl, "b2"); r.Reason != ReasonNeedsConfirmation {
		t.Errorf("b2: %+v", r)
	}
	if r := rejection(t, pl, "s1"); r.Reason != ReasonShared {
		t.Errorf("s1: %+v", r)
	}
	// Confirmed, it is accepted and the shared part follows.
	pl = a.plan([]string{"b2"}, "s1", "b1", "b2")
	if len(pl.Rejected) != 0 {
		t.Errorf("rejected %+v", pl.Rejected)
	}
}

// B3d: a shared part that another check refuses is rejected for that reason.
func TestSharedPartKeepsEarlierReasons(t *testing.T) {
	a := newAppEnv(t)
	a.shared("s1", "com.acme.shared", "k1", "k2")
	a.bundle("b1", "k1", "com.acme.one")
	a.bundle("b2", "k2", "com.acme.two")
	a.inside = func(dir string) (string, bool, error) {
		return "Helper", strings.HasSuffix(dir, "/s1"), nil
	}
	pl := a.plan(nil, "s1", "b1", "b2")
	if r := rejection(t, pl, "s1"); r.Reason != ReasonOwnerRunning {
		t.Errorf("%+v", r)
	}
}

// B3d: an item that carries one key is not shared.
func TestOneKeyIsNotShared(t *testing.T) {
	a := newAppEnv(t)
	it := a.part("p1", "k1", "com.acme.foo")
	it.AppKeys = []string{"k1"}
	a.put(it)
	if pl := a.plan(nil, "p1"); len(pl.Accepted) != 1 {
		t.Fatalf("rejected %+v", pl.Rejected)
	}
}

// B3e: a never-auto item needs its own confirmation, also in this module, and
// the confirmation of another item does not carry over.
func TestNeverAutoAppItemsNeedTheirOwnConfirmation(t *testing.T) {
	a := newAppEnv(t)
	n1 := a.part("n1", "k1", "com.acme.foo")
	n1.Risk = catalogue.RiskNeverAuto
	a.put(n1)
	n2 := a.leftover("n2", "com.gone.app")
	n2.Risk = catalogue.RiskNeverAuto
	a.put(n2)
	a.part("p1", "k1", "com.acme.foo")

	pl := a.plan(nil, "n1", "n2", "p1")
	for _, id := range []string{"n1", "n2"} {
		if r := rejection(t, pl, id); r.Reason != ReasonNeedsConfirmation {
			t.Errorf("%s: %+v", id, r)
		}
	}
	if !reflect.DeepEqual(acceptedIDs(pl), []string{"p1"}) {
		t.Errorf("accepted %v", acceptedIDs(pl))
	}
	pl = a.plan([]string{"n1", "p1"}, "n1", "n2", "p1")
	if r := rejection(t, pl, "n2"); r.Reason != ReasonNeedsConfirmation {
		t.Errorf("n2: %+v", r)
	}
	if !reflect.DeepEqual(acceptedIDs(pl), []string{"n1", "p1"}) {
		t.Errorf("accepted %v", acceptedIDs(pl))
	}
	// The seams are asked before the confirmation counts: a confirmed item that
	// runs is still refused.
	a.inside = func(string) (string, bool, error) { return "Foo", true, nil }
	pl = a.plan([]string{"n1"}, "n1")
	if r := rejection(t, pl, "n1"); r.Reason != ReasonOwnerRunning {
		t.Errorf("confirmed but running: %+v", r)
	}
}

// B4 (fixes 0.2.1, rule 10): every bundle first, in the request order, then
// every item that is not a bundle in theirs. Items of other modules keep their
// places among the parts.
func TestBundlesGoFirst(t *testing.T) {
	a := newAppEnv(t)
	a.part("p1", "k1", "com.acme.one")
	a.part("p2", "k2", "com.acme.two")
	a.part("p3", "k1", "com.acme.one")
	a.bundle("b1", "k1", "com.acme.one")
	a.bundle("b2", "k2", "com.acme.two")
	aid := a.id("a")

	pl := a.plan(nil, "b1", "p1", aid, "b2", "p2", "p3")
	want := []string{"b1", "b2", "p1", aid, "p2", "p3"}
	if !reflect.DeepEqual(acceptedIDs(pl), want) {
		t.Errorf("order %v, want %v", acceptedIDs(pl), want)
	}
	// The stored plan, as taken for execution, has the same order.
	got, err := a.p.Take(pl.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(acceptedIDs(got), want) {
		t.Errorf("taken order %v, want %v", acceptedIDs(got), want)
	}
}

// B4: with no bundle in it, the order of a plan is the request order, for
// every module.
func TestOrderWithoutBundlesIsTheRequestOrder(t *testing.T) {
	a := newAppEnv(t)
	a.part("p1", "k1", "com.acme.one")
	a.leftover("l1", "com.gone.app")
	aid := a.id("a")
	pl := a.plan(nil, "l1", aid, "p1")
	if want := []string{"l1", aid, "p1"}; !reflect.DeepEqual(acceptedIDs(pl), want) {
		t.Errorf("order %v, want %v", acceptedIDs(pl), want)
	}
}

// B2: other modules never reach the seams, and need neither.
func TestOtherModulesDoNotUseTheAppSeams(t *testing.T) {
	a := newAppEnv(t)
	a.p.d.RunningInside, a.p.d.AppKnown = nil, nil
	pl := a.plan(nil, a.id("a"))
	if len(pl.Accepted) != 1 || len(pl.Rejected) != 0 {
		t.Fatalf("%+v", pl)
	}
	a.p.d.RunningInside = func(string) (string, bool, error) { t.Fatal("asked"); return "", false, nil }
	a.p.d.AppKnown = func(string) (bool, error) { t.Fatal("asked"); return false, nil }
	if pl := a.plan(nil, a.id("a")); len(pl.Accepted) != 1 {
		t.Fatalf("%+v", pl)
	}
}

// B3: an item of the module is only ever moved to the Trash, and a bundle
// needs its key.
func TestAppItemsAreOnlyTrashed(t *testing.T) {
	a := newAppEnv(t)
	d := a.part("d1", "k1", "com.acme.foo")
	d.Risk, d.Remove = catalogue.RiskSafe, catalogue.RemoveDelete // would pass the generic rules
	a.put(d)
	c := a.part("c1", "k1", "com.acme.foo")
	c.Remove, c.Command = catalogue.RemoveCommand, []string{"x"}
	a.put(c)
	nk := a.bundle("b1", "", "com.acme.foo")
	a.put(nk)
	g := a.part("g1", "k1", "com.acme.foo")
	g.Group, g.Risk, g.Remove = catalogue.GroupTrash, catalogue.RiskReview, catalogue.RemoveDelete
	a.put(g)
	pl := a.plan(nil, "d1", "c1", "b1", "g1")
	for _, id := range []string{"d1", "c1", "b1", "g1"} {
		if r := rejection(t, pl, id); r.Reason != ReasonPolicy {
			t.Errorf("%s: %+v, want policy", id, r)
		}
	}
	if len(pl.Accepted) != 0 {
		t.Errorf("accepted %v", acceptedIDs(pl))
	}
}

// A partial part is still refused, as it is for every module.
func TestAppPartialIsStillRefused(t *testing.T) {
	a := newAppEnv(t)
	it := a.part("p1", "k1", "com.acme.foo")
	it.Partial = true
	a.put(it)
	if r := rejection(t, a.plan(nil, "p1"), "p1"); r.Reason != ReasonPartial {
		t.Errorf("%+v", r)
	}
}

// B1: the plan keeps the app keys of an item, in what Make returns and in what
// Take hands out, and a copy shares no memory with the stored plan.
func TestPlanCopiesAppKeys(t *testing.T) {
	a := newAppEnv(t)
	a.shared("s1", "com.acme.shared", "k1", "k2")
	a.bundle("b1", "k1", "com.acme.one")
	a.bundle("b2", "k2", "com.acme.two")
	pl := a.plan(nil, "s1", "b1", "b2")
	if len(pl.Accepted) != 3 {
		t.Fatalf("%+v", pl.Rejected)
	}
	// The bundles go first, so the shared part is the last accepted item.
	// Changing what Make returned must not change what is stored.
	pl.Accepted[2].Item.AppKeys[0] = "changed"
	got, err := a.p.Take(pl.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.Accepted[2].Item.AppKeys, []string{"k1", "k2"}) {
		t.Errorf("stored keys %v", got.Accepted[2].Item.AppKeys)
	}
	// An item with no keys has none after a copy, not an empty list.
	if got.Accepted[0].Item.AppKeys != nil {
		t.Errorf("keys of a bundle: %#v, want nil", got.Accepted[0].Item.AppKeys)
	}
	c := clonePlan(got)
	c.Accepted[2].Item.AppKeys[1] = "again"
	if got.Accepted[2].Item.AppKeys[1] != "k2" {
		t.Error("clonePlan shares the key list")
	}
}

// The predicates the executor uses.
func TestAppItemPredicates(t *testing.T) {
	cases := []struct {
		name                   string
		it                     scanner.Item
		isApp, isLeftover, isB bool
	}{
		{"part", scanner.Item{RuleID: scanner.RulePart}, true, false, false},
		{"leftover", scanner.Item{RuleID: scanner.RuleLeftover}, true, true, false},
		{"bundle by rule", scanner.Item{RuleID: scanner.RulePart, Part: PartBundle}, true, false, true},
		{"module only", scanner.Item{Module: "applications", Part: PartBundle}, true, false, true},
		{"leftover by group", scanner.Item{Module: "applications", Group: scanner.GroupLeftovers}, true, true, false},
		{"cleanup", scanner.Item{Module: "cleanup", RuleID: "x", Part: PartBundle}, false, false, false},
	}
	for _, c := range cases {
		if got := IsAppItem(c.it); got != c.isApp {
			t.Errorf("%s: IsAppItem = %v", c.name, got)
		}
		if got := IsLeftover(c.it); got != c.isLeftover {
			t.Errorf("%s: IsLeftover = %v", c.name, got)
		}
		if got := IsBundle(c.it); got != c.isB {
			t.Errorf("%s: IsBundle = %v", c.name, got)
		}
	}
}

// Run order (fixes 0.2.1, rule 10): the bundles first, then single-app items and
// items of other modules, then the parts that several apps share; each group in
// its request order.
func TestRunOrderIsBundlesThenSingleThenShared(t *testing.T) {
	a := newAppEnv(t)
	a.part("p1", "k1", "com.acme.one")
	a.part("p2", "k2", "com.acme.two")
	a.leftover("l1", "com.gone.app")
	a.shared("s1", "com.acme.s1", "k1", "k2")
	a.shared("s2", "com.acme.s2", "k1", "k2")
	a.bundle("b1", "k1", "com.acme.one")
	a.bundle("b2", "k2", "com.acme.two")
	aid := a.id("a")

	pl := a.plan(nil, "b1", "s2", "p1", "b2", "s1", aid, "l1", "p2")
	want := []string{"b1", "b2", "p1", aid, "l1", "p2", "s2", "s1"}
	if len(pl.Rejected) != 0 || !reflect.DeepEqual(acceptedIDs(pl), want) {
		t.Errorf("order %v (rejected %+v), want %v", acceptedIDs(pl), pl.Rejected, want)
	}
	got, err := a.p.Take(pl.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(acceptedIDs(got), want) {
		t.Errorf("taken order %v, want %v", acceptedIDs(got), want)
	}
	// RunOrder alone, on a list built by hand in another order.
	var hand []Accepted
	for _, id := range []string{"b2", "s1", "l1", "b1", "p1"} {
		hand = append(hand, Accepted{Item: a.items[id], Action: ActionTrash})
	}
	if got := acceptedIDs(&Plan{Accepted: RunOrder(hand)}); !reflect.DeepEqual(got, []string{"b2", "b1", "l1", "p1", "s1"}) {
		t.Errorf("RunOrder: %v", got)
	}
}

// Nothing in the module is risk safe, and a part (not a leftover) must carry a
// key. A leftover has none and is fine.
func TestAppPolicyRefusesSafeAndKeylessParts(t *testing.T) {
	a := newAppEnv(t)
	s := a.part("safe1", "k1", "com.acme.foo")
	s.Risk = catalogue.RiskSafe
	a.put(s)
	sl := a.leftover("safe2", "com.gone.app")
	sl.Risk = catalogue.RiskSafe
	a.put(sl)
	sb := a.bundle("safe3", "k1", "com.acme.foo")
	sb.Risk = catalogue.RiskSafe
	a.put(sb)
	a.part("nokey", "", "com.acme.foo")
	a.leftover("ok", "com.gone.ok")
	pl := a.plan(nil, "safe1", "safe2", "safe3", "nokey", "ok")
	for _, id := range []string{"safe1", "safe2", "safe3", "nokey"} {
		if r := rejection(t, pl, id); r.Reason != ReasonPolicy {
			t.Errorf("%s: %+v, want policy", id, r)
		}
	}
	if !reflect.DeepEqual(acceptedIDs(pl), []string{"ok"}) {
		t.Errorf("accepted %v", acceptedIDs(pl))
	}
}
