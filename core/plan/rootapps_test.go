//go:build preentest

package plan

import (
	"strings"
	"testing"
	"time"

	"gitlab.com/koushamad/preen/core/catalogue"
	"gitlab.com/koushamad/preen/core/fsx"
	"gitlab.com/koushamad/preen/core/paths"
	"gitlab.com/koushamad/preen/core/scanner"
)

// The root plan of the apps of the whole Mac (part 8, step C4): which items of
// the applications module it takes, and in which order.

var rootAppEntries = map[string]catalogue.Entry{
	"apps.system-bundle": {ID: "apps.system-bundle", Module: "applications", Scope: catalogue.ScopeRoot, Tie: catalogue.TieAppBundle,
		ExpectedOwners: []string{"any"}, Risk: catalogue.RiskReview},
	"apps.system-part.daemon": {ID: "apps.system-part.daemon", Module: "applications", Scope: catalogue.ScopeRoot, Tie: catalogue.TieAppID,
		ExpectedOwners: []string{"root"}, Risk: catalogue.RiskReview},
	"apps.system-part.helper": {ID: "apps.system-part.helper", Module: "applications", Scope: catalogue.ScopeRoot, Tie: catalogue.TieAppID,
		ExpectedOwners: []string{"root"}, Risk: catalogue.RiskReview},
	"apps.system-part.support": {ID: "apps.system-part.support", Module: "applications", Scope: catalogue.ScopeRoot, Tie: catalogue.TieAppID,
		ExpectedOwners: []string{"any"}, Risk: catalogue.RiskReview},
	"apps.system-leftover.support": {ID: "apps.system-leftover.support", Module: "applications", Scope: catalogue.ScopeRoot, Tie: catalogue.TieGoneID,
		ExpectedOwners: []string{"any"}, Risk: catalogue.RiskNeverAuto},
	"sys.caches": {ID: "sys.caches", Scope: catalogue.ScopeRoot, ExpectedOwners: []string{"root"}},
	// An entry of the module with no tie, which no root plan takes.
	"apps.notie": {ID: "apps.notie", Module: "applications", Scope: catalogue.ScopeRoot, ExpectedOwners: []string{"any"}, Risk: catalogue.RiskReview},
}

func rootAppPlanner(t *testing.T, items map[string]scanner.Item, ignored []string) *Planner {
	t.Helper()
	d := Deps{
		Sessions: &scanner.Registry{},
		Ignored:  func() ([]string, error) { return ignored, nil },
		// Something of the app runs: the plan does not ask, the root engine does.
		Owners:     func([]string) (bool, string, error) { return true, "Zoom", nil },
		Now:        func() time.Time { return t0 },
		Entry:      func(id string) (catalogue.Entry, bool) { e, ok := rootAppEntries[id]; return e, ok },
		RootEngine: true,
		RootCheck: func(p string) paths.RootVerdict {
			for _, ok := range []string{"/Applications/", "/Library/Caches/", "/Library/LaunchDaemons/", "/Library/PrivilegedHelperTools/", "/Library/Application Support/"} {
				if strings.HasPrefix(p, ok) {
					return paths.RootVerdict{Allowed: true}
				}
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

var zoomIdent = fsx.Identity{Dev: 1, Ino: 100, Type: 0o040000, Birth: time.Unix(10, 0)}

func rootBundle(id, name, appID, key string) scanner.Item {
	path := "/Applications/" + name + ".app"
	return scanner.Item{ID: id, Path: path, RuleID: "apps.system-bundle", Module: "applications", Group: "installed-apps",
		Risk: catalogue.RiskReview, Remove: catalogue.RemoveTrash, SizeOnDisk: 1000, Part: PartBundle, Match: "bundle",
		App: appID, AppKey: key, AppPath: path, AppIdentity: zoomIdent, Owners: []string{appID}, Identity: zoomIdent,
		Stops: []string{"us.zoom.ZoomDaemon"}}
}

func rootPart(id, rule, path, appID, key string) scanner.Item {
	return scanner.Item{ID: id, Path: path, RuleID: rule, Module: "applications", Group: "installed-apps",
		Risk: catalogue.RiskReview, Remove: catalogue.RemoveTrash, SizeOnDisk: 10, Part: PartSystem, Match: "id",
		App: appID, AppKey: key, AppPath: "/Applications/Zoom.app", AppIdentity: zoomIdent, Owners: []string{appID},
		Identity: fsx.Identity{Dev: 1, Ino: 5, Type: 0o100000, Birth: time.Unix(3, 0)}}
}

func rootLeftover(id, path, appID string) scanner.Item {
	return scanner.Item{ID: id, Path: path, RuleID: "apps.system-leftover.support", Module: "applications", Group: scanner.GroupLeftovers,
		Risk: catalogue.RiskNeverAuto, Remove: catalogue.RemoveTrash, SizeOnDisk: 10, Part: PartSystem, App: appID, Owners: []string{appID}}
}

func planIDs(pl *Plan) []string {
	var out []string
	for _, a := range pl.Accepted {
		out = append(out, a.Item.ID)
	}
	return out
}

func planReasons(pl *Plan) map[string]Reason {
	out := map[string]Reason{}
	for _, r := range pl.Rejected {
		out[r.ItemID] = r.Reason
	}
	return out
}

func itemMap(its ...scanner.Item) map[string]scanner.Item {
	m := map[string]scanner.Item{}
	for _, it := range its {
		m[it.ID] = it
	}
	return m
}

// An app is planned with its files, in the order of design 6.3: per app, the
// bundle first, then the plists, the tools, the support folders; the leftovers
// last; plain items first. Every item is a move to the Trash. Mutation caught:
// the person's order (bundles last) is used, or an item is added that was not
// asked for.
func TestRootPlanTakesAnAppWithItsFilesInTheOrderOfTheDesign(t *testing.T) {
	zoom := rootBundle("zb", "Zoom", "us.zoom.xos", "k1")
	other := rootBundle("ob", "Other", "com.other.app", "k2")
	other.AppPath, other.Path = "/Applications/Other.app", "/Applications/Other.app"
	other.AppIdentity = fsx.Identity{Dev: 1, Ino: 200, Type: 0o040000, Birth: time.Unix(20, 0)}
	zs := rootPart("zs", "apps.system-part.support", "/Library/Application Support/us.zoom.xos", "us.zoom.xos", "k1")
	zh := rootPart("zh", "apps.system-part.helper", "/Library/PrivilegedHelperTools/us.zoom.xos.helper", "us.zoom.xos", "k1")
	zd := rootPart("zd", "apps.system-part.daemon", "/Library/LaunchDaemons/us.zoom.xos.helper.plist", "us.zoom.xos", "k1")
	os1 := rootPart("os", "apps.system-part.support", "/Library/Application Support/com.other.app", "com.other.app", "k2")
	os1.AppPath, os1.AppIdentity = other.Path, other.AppIdentity
	left := rootLeftover("lf", "/Library/Application Support/com.gone.app", "com.gone.app")
	plain := sysItem("plain", 5)
	untouched := rootPart("extra", "apps.system-part.support", "/Library/Application Support/us.zoom.xos.cache", "us.zoom.xos", "k1")
	p := rootAppPlanner(t, itemMap(zoom, other, zs, zh, zd, os1, left, plain, untouched), nil)
	// The request names them in a mixed order; "extra" is not named.
	pl, err := p.Make(Request{Session: "s", Items: []string{"lf", "zs", "os", "ob", "zh", "plain", "zb", "zd"}, Confirmed: map[string]bool{"lf": true}})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"plain", "ob", "os", "zb", "zd", "zh", "zs", "lf"}
	if got := planIDs(pl); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("order %v, want %v (rejected %v)", got, want, planReasons(pl))
	}
	for _, a := range pl.Accepted {
		if a.Action != ActionTrash {
			t.Errorf("%s: action %s", a.Item.ID, a.Action)
		}
		if a.Item.ID == "extra" {
			t.Error("an item that was not named is in the plan")
		}
	}
	// The same, with the other order of the request, gives the same order of apps
	// by the order of their bundles.
	pl, err = p.Make(Request{Session: "s", Items: []string{"zb", "ob", "zs", "os"}})
	if err != nil {
		t.Fatal(err)
	}
	if got := planIDs(pl); strings.Join(got, ",") != "zb,zs,ob,os" {
		t.Errorf("order %v", got)
	}
}

// Mutation caught: a file of an app is planned without its bundle, or with
// another app's bundle, or with a bundle that is not the one it belongs to.
func TestRootPlanKeepsAFileOfAnAppOnlyWithItsBundle(t *testing.T) {
	zoom := rootBundle("zb", "Zoom", "us.zoom.xos", "k1")
	zs := rootPart("zs", "apps.system-part.support", "/Library/Application Support/us.zoom.xos", "us.zoom.xos", "k1")
	other := rootBundle("ob", "Other", "com.other.app", "k2")
	other.Path, other.AppPath = "/Applications/Other.app", "/Applications/Other.app"
	otherIdent := fsx.Identity{Dev: 1, Ino: 999, Type: 0o040000, Birth: time.Unix(10, 0)}
	other.AppIdentity = otherIdent
	cases := map[string]struct {
		items  []scanner.Item
		ask    []string
		reject Reason
	}{
		"no bundle at all":            {[]scanner.Item{zs}, []string{"zs"}, ReasonNeedsApp},
		"another app's bundle":        {[]scanner.Item{zs, other}, []string{"zs", "ob"}, ReasonNeedsApp},
		"the bundle is not asked for": {[]scanner.Item{zs, zoom}, []string{"zs"}, ReasonNeedsApp},
		"another identity": {func() []scanner.Item {
			b := zoom
			b.AppIdentity = otherIdent
			return []scanner.Item{zs, b}
		}(), []string{"zs", "zb"}, ReasonNeedsApp},
		"another id": {func() []scanner.Item {
			b := zoom
			b.App = "us.zoom.other"
			return []scanner.Item{zs, b}
		}(), []string{"zs", "zb"}, ReasonNeedsApp},
		"another path": {func() []scanner.Item {
			p := zs
			p.AppPath = "/Applications/Elsewhere.app"
			return []scanner.Item{p, zoom}
		}(), []string{"zs", "zb"}, ReasonNeedsApp},
		"another session's app key": {func() []scanner.Item {
			p := zs
			p.AppKey = "k9"
			return []scanner.Item{p, zoom}
		}(), []string{"zs", "zb"}, ReasonNeedsApp},
		"the bundle is blocked": {func() []scanner.Item {
			b := zoom
			b.Blocked, b.BlockedBy = scanner.BlockedMacOS, "macOS keeps this app"
			return []scanner.Item{zs, b}
		}(), []string{"zs", "zb"}, ReasonNeedsApp},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			p := rootAppPlanner(t, itemMap(c.items...), nil)
			pl, err := p.Make(Request{Session: "s", Items: c.ask})
			if err != nil {
				t.Fatal(err)
			}
			if got := planReasons(pl)["zs"]; got != c.reject {
				t.Errorf("the file: %q, want %q (accepted %v)", got, c.reject, planIDs(pl))
			}
		})
	}
	// With its own bundle it stays.
	p := rootAppPlanner(t, itemMap(zoom, zs), nil)
	pl, err := p.Make(Request{Session: "s", Items: []string{"zs", "zb"}})
	if err != nil || strings.Join(planIDs(pl), ",") != "zb,zs" {
		t.Errorf("%v %v", planIDs(pl), err)
	}
}

// A leftover stands alone, and needs the person's own yes. Mutation caught: a
// leftover needs a bundle, or goes without its confirmation.
func TestRootPlanTakesALeftoverAlone(t *testing.T) {
	left := rootLeftover("lf", "/Library/Application Support/com.gone.app", "com.gone.app")
	p := rootAppPlanner(t, itemMap(left), nil)
	pl, err := p.Make(Request{Session: "s", Items: []string{"lf"}})
	if err != nil {
		t.Fatal(err)
	}
	if planReasons(pl)["lf"] != ReasonNeedsConfirmation || len(pl.Accepted) != 0 {
		t.Errorf("without a yes: %v %v", planIDs(pl), planReasons(pl))
	}
	pl, err = p.Make(Request{Session: "s", Items: []string{"lf"}, Confirmed: map[string]bool{"lf": true}})
	if err != nil || strings.Join(planIDs(pl), ",") != "lf" {
		t.Errorf("with a yes: %v %v", planIDs(pl), err)
	}
	// A leftover that claims an app, or is not never-auto, is not one.
	bad := map[string]func(*scanner.Item){
		"an app key": func(it *scanner.Item) { it.AppKey = "k1" },
		"review":     func(it *scanner.Item) { it.Risk = catalogue.RiskReview },
		"no id":      func(it *scanner.Item) { it.Owners = nil },
		"a bundle":   func(it *scanner.Item) { it.Part = PartBundle },
		"not under /Library": func(it *scanner.Item) {
			it.Path = "/Applications/x"
		},
	}
	for name, f := range bad {
		l := left
		f(&l)
		p := rootAppPlanner(t, itemMap(l), nil)
		pl, err := p.Make(Request{Session: "s", Items: []string{"lf"}, Confirmed: map[string]bool{"lf": true}})
		if err != nil || len(pl.Accepted) != 0 {
			t.Errorf("%s: accepted %v", name, planIDs(pl))
		}
	}
}

// Every blocked item is refused with its own words, bundle or file.
func TestRootPlanRefusesABlockedItem(t *testing.T) {
	for _, blocked := range []string{scanner.BlockedMacOS, scanner.BlockedSystemExtension, scanner.BlockedStartupLocked, scanner.BlockedUnreadable,
		scanner.BlockedOwnerUnexpected, scanner.BlockedNotAllowed, scanner.BlockedOwnerRunning} {
		b := rootBundle("zb", "Zoom", "us.zoom.xos", "k1")
		b.Blocked, b.BlockedBy = blocked, "because"
		l := rootLeftover("lf", "/Library/Application Support/com.gone.app", "com.gone.app")
		l.Blocked, l.BlockedBy = blocked, "because"
		p := rootAppPlanner(t, itemMap(b, l), nil)
		pl, err := p.Make(Request{Session: "s", Items: []string{"zb", "lf"}, Confirmed: map[string]bool{"lf": true}})
		if err != nil || len(pl.Accepted) != 0 {
			t.Fatalf("%s: accepted %v %v", blocked, planIDs(pl), err)
		}
		for _, id := range []string{"zb", "lf"} {
			if r := planReasons(pl)[id]; r != ReasonBlocked {
				t.Errorf("%s %s: reason %q", blocked, id, r)
			}
		}
		for _, r := range pl.Rejected {
			if !strings.Contains(r.Detail, blocked) || !strings.Contains(r.Detail, "because") {
				t.Errorf("detail %q", r.Detail)
			}
		}
	}
}

// What a root plan still refuses of the module: an entry with no tie, an item that
// claims a kind its entry is not, a bundle with a label to stop that cannot be
// named, a path the lists refuse, an ignored path, a partial item, and anything
// that is not a move to the Trash.
func TestRootPlanRefusesWhatIsNotAnAppItemOfItsKind(t *testing.T) {
	good := rootBundle("zb", "Zoom", "us.zoom.xos", "k1")
	mut := map[string]func(*scanner.Item){
		"no tie":                    func(it *scanner.Item) { it.RuleID = "apps.notie" },
		"unknown entry":             func(it *scanner.Item) { it.RuleID = "apps.unknown" },
		"the part of a file":        func(it *scanner.Item) { it.Part = PartSystem },
		"no app key":                func(it *scanner.Item) { it.AppKey = "" },
		"no id":                     func(it *scanner.Item) { it.App = "" },
		"its path is not its app's": func(it *scanner.Item) { it.AppPath = "/Applications/Other.app" },
		"a label with a slash":      func(it *scanner.Item) { it.Stops = []string{"a/b"} },
		"a label with a space":      func(it *scanner.Item) { it.Stops = []string{"a b"} },
		"a path the lists refuse":   func(it *scanner.Item) { it.Path, it.AppPath = "/Users/x/Zoom.app", "/Users/x/Zoom.app" },
		"safe":                      func(it *scanner.Item) { it.Risk = catalogue.RiskSafe },
		"deleted":                   func(it *scanner.Item) { it.Remove = catalogue.RemoveDelete },
		"partial":                   func(it *scanner.Item) { it.Partial = true },
		"the module is another":     func(it *scanner.Item) { it.Module = "cleanup" },
	}
	for name, f := range mut {
		t.Run(name, func(t *testing.T) {
			it := good
			f(&it)
			p := rootAppPlanner(t, itemMap(it), nil)
			pl, err := p.Make(Request{Session: "s", Items: []string{"zb"}})
			if err != nil || len(pl.Accepted) != 0 || len(pl.Rejected) != 1 {
				t.Errorf("accepted %v rejected %v err %v", planIDs(pl), pl.Rejected, err)
			}
		})
	}
	// An ignored path is not planned.
	p := rootAppPlanner(t, itemMap(good), []string{"/Applications/Zoom.app"})
	pl, err := p.Make(Request{Session: "s", Items: []string{"zb"}})
	if err != nil || len(pl.Accepted) != 0 || planReasons(pl)["zb"] != ReasonIgnored {
		t.Errorf("ignored: %v %v", planReasons(pl), err)
	}
	// A plan for the root engine takes no quit and no settings, as before.
	p = rootAppPlanner(t, itemMap(good), nil)
	if _, err := p.Make(Request{Session: "s", Items: []string{"zb"}, QuitApps: []string{"k1"}}); err == nil {
		t.Error("a root plan took a quit")
	}
	// And a permanent run is not one for the root engine.
	if _, err := p.Make(Request{Session: "s", Items: []string{"zb"}, Removal: RemovalDeletePermanently}); err == nil {
		t.Error("a root plan took a permanent delete")
	}
}

// The caps stay: 300 items and 64 GB for the whole root plan, apps included.
func TestRootPlanCapsHoldForApps(t *testing.T) {
	items := map[string]scanner.Item{}
	var ids []string
	for i := 0; i < 301; i++ {
		l := rootLeftover(strings.Repeat("a", 1)+string(rune('A'+i/26))+string(rune('a'+i%26)), "/Library/Application Support/com.gone.app"+string(rune('A'+i/26))+string(rune('a'+i%26)), "com.gone.app")
		items[l.ID] = l
		ids = append(ids, l.ID)
	}
	conf := map[string]bool{}
	for _, id := range ids {
		conf[id] = true
	}
	p := rootAppPlanner(t, items, nil)
	if _, err := p.Make(Request{Session: "s", Items: ids, Confirmed: conf}); err == nil || !strings.Contains(err.Error(), "too-large") {
		t.Errorf("301 leftovers: %v", err)
	}
	if pl, err := p.Make(Request{Session: "s", Items: ids[:300], Confirmed: conf}); err != nil || len(pl.Accepted) != 300 {
		t.Errorf("300 leftovers: %v", err)
	}
	big := rootBundle("zb", "Zoom", "us.zoom.xos", "k1")
	big.SizeOnDisk = MaxRootBytes + 1
	p = rootAppPlanner(t, itemMap(big), nil)
	if _, err := p.Make(Request{Session: "s", Items: []string{"zb"}}); err == nil {
		t.Error("an app above 64 GB")
	}
	big.SizeOnDisk = MaxRootBytes
	p = rootAppPlanner(t, itemMap(big), nil)
	if _, err := p.Make(Request{Session: "s", Items: []string{"zb"}}); err != nil {
		t.Errorf("an app at 64 GB: %v", err)
	}
}

// The person's planner puts bundles first (fixes 0.2.1, rule 10), and the items
// of the module carry the person's rules. (The root planner's order is its own.)
func TestThePersonsPlannerKeepsItsOrder(t *testing.T) {
	in := []Accepted{{Item: scanner.Item{ID: "b", Module: "applications", Part: PartBundle, RuleID: RuleBundle, AppKey: "k"}},
		{Item: scanner.Item{ID: "p", Module: "applications", Part: "support", AppKey: "k"}}}
	got := RunOrder(in)
	if got[0].Item.ID != "b" || got[1].Item.ID != "p" {
		t.Errorf("order %v %v", got[0].Item.ID, got[1].Item.ID)
	}
}

// A bundle or a file of an app with no identity of the scan is refused: two zero
// identities would compare as the same object.
func TestRootPlanRefusesAnItemWithNoIdentity(t *testing.T) {
	zb := rootBundle("zb", "Zoom", "us.zoom.xos", "k1")
	zb.AppIdentity = fsx.Identity{}
	nb := rootBundle("nb", "NoId", "com.no.id", "k3")
	nb.Identity = fsx.Identity{}
	zs := rootPart("zs", "apps.system-part.support", "/Library/Application Support/us.zoom.xos", "us.zoom.xos", "k1")
	ps := rootPart("ps", "apps.system-part.support", "/Library/Application Support/com.no.id", "com.no.id", "k3")
	ps.Identity = fsx.Identity{}
	p := rootAppPlanner(t, itemMap(zb, nb, zs, ps), nil)
	pl, err := p.Make(Request{Session: "s", Items: []string{"zb", "nb", "zs", "ps"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(pl.Accepted) != 0 {
		t.Errorf("accepted %v", planIDs(pl))
	}
}

// Two bundles that carry one app key are both refused, with their files.
func TestRootPlanRefusesTwoBundlesWithOneAppKey(t *testing.T) {
	a := rootBundle("a", "Zoom", "us.zoom.xos", "k1")
	b := rootBundle("b", "Zoom2", "us.zoom.xos", "k1")
	b.Path, b.AppPath = "/Applications/Zoom2.app", "/Applications/Zoom2.app"
	zs := rootPart("zs", "apps.system-part.support", "/Library/Application Support/us.zoom.xos", "us.zoom.xos", "k1")
	p := rootAppPlanner(t, itemMap(a, b, zs), nil)
	pl, err := p.Make(Request{Session: "s", Items: []string{"a", "b", "zs"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(pl.Accepted) != 0 {
		t.Errorf("accepted %v, rejected %v", planIDs(pl), planReasons(pl))
	}
}

// rootSystemEntry is exactly one entry of one of the four folders.
func TestRootSystemEntryIsExactlyOneEntryOfAFolder(t *testing.T) {
	for p, ok := range map[string]bool{
		"/Library/LaunchDaemons/x.plist":                 true,
		"/Library/Application Support/us.zoom.xos":       true,
		"/library/launchdaemons/x":                       false,
		"/Library/LaunchDaemons/x/":                      false,
		"/Library/LaunchDaemons/x/y":                     false,
		"/System/Volumes/Data/Library/LaunchDaemons/x":   false,
		"/Library/LaunchDaemons":                         false,
		"/Library/LaunchDaemons/.":                       false,
		"/Library/LaunchDaemons/..":                      false,
		"Library/LaunchDaemons/x":                        false,
		"/Library/Caches/x":                              false,
		"/Library/LaunchDaemons/../LaunchAgents/x.plist": false,
	} {
		if got := rootSystemEntry(p); got != ok {
			t.Errorf("%q: %v, want %v", p, got, ok)
		}
	}
}
