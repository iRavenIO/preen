//go:build preentest

package plan

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"gitlab.com/koushamad/preen/core/apps"
	"gitlab.com/koushamad/preen/core/catalogue"
	"gitlab.com/koushamad/preen/core/paths"
	"gitlab.com/koushamad/preen/core/scanner"
)

// sysApps is the fake /Applications.
func (a *appEnv) sysApps() string {
	p, err := paths.SystemPath("/Applications")
	if err != nil {
		a.t.Fatal(err)
	}
	if err := os.MkdirAll(p, 0o755); err != nil {
		a.t.Fatal(err)
	}
	return p
}

// bundleAt makes a bundle folder at path (which ends in .app) with an
// Info.plist that names id, and the item the scan would make for it.
func (a *appEnv) bundleAt(itemID, path, id, key string) scanner.Item {
	a.t.Helper()
	if err := os.MkdirAll(filepath.Join(path, "Contents"), 0o755); err != nil {
		a.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, "Contents", "Info.plist"), []byte(infoPlist(id)), 0o644); err != nil {
		a.t.Fatal(err)
	}
	facts, err := apps.InspectBundle(path)
	if err != nil {
		a.t.Fatal(err)
	}
	it := scanner.Item{
		ID: itemID, Path: path, Identity: facts.Identity,
		RuleID: RuleBundle, Module: "applications", Group: scanner.GroupInstalledApps,
		Risk: catalogue.RiskReview, Remove: catalogue.RemoveTrash,
		Owners: []string{id}, AppKey: key, App: id, AppName: id, Part: PartBundle, Match: "bundle",
	}
	a.items[itemID] = it
	return it
}

func (a *appEnv) sysBundle(itemID, name, id string) scanner.Item {
	return a.bundleAt(itemID, filepath.Join(a.sysApps(), name+".app"), id, "k-"+itemID)
}

// B2: a user-owned bundle in the fake /Applications and one in ~/Applications
// are planned. The general path check, which refuses everything outside the
// home, is not what decides for the first.
func TestBundlesInBothAppFoldersArePlanned(t *testing.T) {
	a := newAppEnv(t)
	sys := a.sysBundle("s1", "Sys One", "com.acme.sysone")
	usr := a.bundle("u1", "ku", "com.acme.userone")
	deep := a.bundleAt("d1", filepath.Join(a.sysApps(), "Folder", "Deep.app"), "com.acme.deep", "kd")
	if v := a.p.d.NewChecker; v == nil {
		t.Fatal("no checker")
	}
	if c, _ := paths.NewChecker(); c.Check(sys.Path).Allowed {
		t.Fatal("fixture: the general check allows a bundle outside the home")
	}
	pl := a.plan(nil, "s1", "u1", "d1")
	if len(pl.Rejected) != 0 || !reflect.DeepEqual(acceptedIDs(pl), []string{"s1", "u1", "d1"}) {
		t.Fatalf("accepted %v rejected %+v", acceptedIDs(pl), pl.Rejected)
	}
	for _, x := range pl.Accepted {
		if x.Action != ActionTrash {
			t.Errorf("%s: %q", x.Item.ID, x.Action)
		}
	}
	_, _, _ = sys, usr, deep
}

// The refusals of a bundle, each at plan time. A table: change the world after
// the scan, then plan.
func TestBundleRefusals(t *testing.T) {
	type tc struct {
		name   string
		reason Reason
		detail string // part of the detail
		set    func(a *appEnv, it *scanner.Item)
	}
	plistOf := func(a *appEnv, it scanner.Item, id string) {
		if err := os.WriteFile(filepath.Join(it.Path, "Contents", "Info.plist"), []byte(infoPlist(id)), 0o644); err != nil {
			a.t.Fatal(err)
		}
	}
	cases := []tc{
		{"another id in the plist", ReasonChanged, "com.other.id", func(a *appEnv, it *scanner.Item) { plistOf(a, *it, "com.other.id") }},
		{"id differs only in case", "", "", func(a *appEnv, it *scanner.Item) { plistOf(a, *it, strings.ToUpper(it.App)) }},
		{"no id in the plist", ReasonChanged, "no id", func(a *appEnv, it *scanner.Item) {
			if err := os.WriteFile(filepath.Join(it.Path, "Contents", "Info.plist"), []byte(`<?xml version="1.0"?><plist version="1.0"><dict></dict></plist>`), 0o644); err != nil {
				a.t.Fatal(err)
			}
		}},
		{"no plist", ReasonChanged, "no id", func(a *appEnv, it *scanner.Item) {
			if err := os.Remove(filepath.Join(it.Path, "Contents", "Info.plist")); err != nil {
				a.t.Fatal(err)
			}
		}},
		{"item names no id", ReasonNoID, "", func(a *appEnv, it *scanner.Item) { it.App = "" }},
		{"replaced by another folder", ReasonChanged, "scan saw", func(a *appEnv, it *scanner.Item) {
			if err := os.Rename(it.Path, it.Path+".old"); err != nil {
				a.t.Fatal(err)
			}
			a.bundleAt("tmp", it.Path, it.App, it.AppKey)
		}},
		{"Apple id", ReasonProtected, "Apple", func(a *appEnv, it *scanner.Item) {
			plistOf(a, *it, "com.apple.Safari")
			it.App = "com.apple.Safari"
		}},
		{"Apple id in upper case", ReasonProtected, "Apple", func(a *appEnv, it *scanner.Item) {
			plistOf(a, *it, "COM.APPLE.Notes")
			it.App = "com.apple.notes"
		}},
		{"Preen's own id", ReasonProtected, "Preen", func(a *appEnv, it *scanner.Item) {
			plistOf(a, *it, "dev.koushamad.Preen")
			it.App = "dev.koushamad.preen"
		}},
		{"holds the engine", ReasonProtected, "engine", func(a *appEnv, it *scanner.Item) {
			exe := filepath.Join(it.Path, "Contents", "MacOS", "preen")
			a.p.d.EngineExe = func() (string, error) { return exe, nil }
		}},
		{"is the engine", ReasonProtected, "engine", func(a *appEnv, it *scanner.Item) {
			a.p.d.EngineExe = func() (string, error) { return it.Path, nil }
		}},
		{"owned by another user", ReasonNeedsAdmin, "owned by", func(a *appEnv, it *scanner.Item) {
			t := a.t
			restore := apps.SetUIDForTest(uint32(os.Getuid()) + 1)
			t.Cleanup(restore)
		}},
		{"owned by another user in a folder you can write", ReasonNeedsAdmin, "owned by", func(a *appEnv, it *scanner.Item) {
			a.t.Cleanup(apps.SetUIDForTest(uint32(os.Getuid()) + 1))
			a.t.Cleanup(apps.SetWritableForTest(func(string) bool { return true }))
		}},
		{"folder not writable", ReasonNeedsAdmin, "cannot be written", func(a *appEnv, it *scanner.Item) {
			a.t.Cleanup(apps.SetWritableForTest(func(string) bool { return false }))
		}},
		{"launch daemon", ReasonNeedsAdmin, "daemon", func(a *appEnv, it *scanner.Item) {
			if err := os.MkdirAll(filepath.Join(it.Path, "Contents", "Library", "LaunchDaemons"), 0o755); err != nil {
				a.t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(it.Path, "Contents", "Library", "LaunchDaemons", "d.plist"), []byte("x"), 0o644); err != nil {
				a.t.Fatal(err)
			}
		}},
		{"system extension", ReasonSystemExtension, "extension", func(a *appEnv, it *scanner.Item) {
			if err := os.MkdirAll(filepath.Join(it.Path, "Contents", "Library", "SystemExtensions", "x.systemextension"), 0o755); err != nil {
				a.t.Fatal(err)
			}
		}},
		{"other device", ReasonOtherDevice, "device", func(a *appEnv, it *scanner.Item) {
			a.p.d.InspectBundle = func(p string) (apps.BundleFacts, error) {
				f, err := apps.InspectBundle(p)
				f.ParentDev++
				return f, err
			}
		}},
		{"cannot be inspected", ReasonBundleUnknown, "inspect", func(a *appEnv, it *scanner.Item) {
			a.p.d.InspectBundle = func(string) (apps.BundleFacts, error) { return apps.BundleFacts{}, os.ErrPermission }
		}},
		{"no inspect seam", ReasonBundleUnknown, "inspect", func(a *appEnv, it *scanner.Item) { a.p.d.InspectBundle = nil }},
		{"no engine seam", ReasonBundleUnknown, "inspect", func(a *appEnv, it *scanner.Item) { a.p.d.EngineExe = nil }},
		{"engine path unknown", ReasonBundleUnknown, "engine runs", func(a *appEnv, it *scanner.Item) {
			a.p.d.EngineExe = func() (string, error) { return "", os.ErrNotExist }
		}},
		{"link in place of the bundle", ReasonProtected, "link", func(a *appEnv, it *scanner.Item) {
			if err := os.Rename(it.Path, it.Path+".old"); err != nil {
				a.t.Fatal(err)
			}
			if err := os.Symlink(it.Path+".old", it.Path); err != nil {
				a.t.Fatal(err)
			}
		}},
		{"bundle gone", ReasonProtected, "gone", func(a *appEnv, it *scanner.Item) {
			if err := os.RemoveAll(it.Path); err != nil {
				a.t.Fatal(err)
			}
		}},
	}
	for _, where := range []string{"system", "user"} {
		for _, c := range cases {
			t.Run(where+"/"+c.name, func(t *testing.T) {
				a := newAppEnv(t)
				var it scanner.Item
				if where == "system" {
					it = a.sysBundle("b", "Foo", "com.acme.foo")
				} else {
					it = a.bundle("b", "kb", "com.acme.foo")
				}
				c.set(a, &it)
				a.put(it)
				pl := a.plan(nil, "b")
				if c.reason == "" {
					if len(pl.Accepted) != 1 {
						t.Fatalf("rejected %+v", pl.Rejected)
					}
					return
				}
				r := rejection(t, pl, "b")
				if r.Reason != c.reason || !strings.Contains(r.Detail, c.detail) {
					t.Errorf("%+v, want %s with %q", r, c.reason, c.detail)
				}
				if len(pl.Accepted) != 0 {
					t.Errorf("accepted %v", acceptedIDs(pl))
				}
			})
		}
	}
}

// Paths the bundle shape refuses, whatever the item says.
func TestBundleShapesAreRefused(t *testing.T) {
	mk := map[string]func(a *appEnv) string{
		"depth three": func(a *appEnv) string { return filepath.Join(a.sysApps(), "A", "B", "Foo.app") },
		"bundle inside a bundle": func(a *appEnv) string {
			a.sysBundle("outer", "Outer", "com.acme.outer")
			return filepath.Join(a.sysApps(), "Outer.app", "Contents", "Inner.app")
		},
		"folder that is a bundle": func(a *appEnv) string { return filepath.Join(a.sysApps(), "Pack.framework", "Foo.app") },
		"not an app name":         func(a *appEnv) string { return filepath.Join(a.sysApps(), "Foo.pkg") },
		"outside the app folders": func(a *appEnv) string { return filepath.Join(a.home, "Library", "Foo.app") },
		"under System":            func(a *appEnv) string { return filepath.Join(a.sysApps(), "..", "System", "Applications", "Foo.app") },
		"hidden":                  func(a *appEnv) string { return filepath.Join(a.sysApps(), ".Foo.app") },
	}
	for name, f := range mk {
		t.Run(name, func(t *testing.T) {
			a := newAppEnv(t)
			path := filepath.Clean(f(a))
			if err := os.MkdirAll(filepath.Join(path, "Contents"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(path, "Contents", "Info.plist"), []byte(infoPlist("com.acme.foo")), 0o644); err != nil {
				t.Fatal(err)
			}
			it := a.bundle("tmp", "k", "com.acme.foo")
			it.ID, it.Path = "b", path
			a.put(it)
			pl := a.plan(nil, "b")
			if r := rejection(t, pl, "b"); r.Reason != ReasonProtected {
				t.Errorf("%+v", r)
			}
		})
	}
}

// A bundle is a bundle only under the bundle rule, and the bundle rule offers
// only bundles. No other item takes the branch.
func TestOnlyTheBundleRuleMakesABundle(t *testing.T) {
	a := newAppEnv(t)
	good := a.sysBundle("b1", "Foo", "com.acme.foo")
	wrongRule := good
	wrongRule.ID, wrongRule.RuleID = "b2", scanner.RulePart
	a.put(wrongRule)
	wrongLeft := good
	wrongLeft.ID, wrongLeft.RuleID = "b3", scanner.RuleLeftover
	a.put(wrongLeft)
	other := good
	other.ID, other.RuleID, other.Module = "b4", "t.rule", "cleanup"
	a.put(other)
	notBundle := good
	notBundle.ID, notBundle.Part = "b5", "support"
	a.put(notBundle)
	pl := a.plan(nil, "b1", "b2", "b3", "b4", "b5")
	for _, id := range []string{"b2", "b3", "b4", "b5"} {
		if r := rejection(t, pl, id); r.Reason != ReasonPolicy {
			t.Errorf("%s: %+v", id, r)
		}
	}
	if !reflect.DeepEqual(acceptedIDs(pl), []string{"b1"}) {
		t.Errorf("accepted %v", acceptedIDs(pl))
	}
}

// A part (not a bundle) outside the home is still refused by the general check,
// under the fake system root too.
func TestNonBundleOutsideTheHomeIsStillProtected(t *testing.T) {
	a := newAppEnv(t)
	sys := a.sysApps()
	for id, path := range map[string]string{
		"p1": filepath.Join(sys, "Foo.app"),
		"p2": filepath.Join(sys, "Support", "x"),
		"p3": filepath.Join(a.home, "Applications", "Foo.app"), // in the home, but a part: the general check decides
	} {
		if err := os.MkdirAll(path, 0o755); err != nil {
			t.Fatal(err)
		}
		it := a.part(id, "k", "com.acme.foo")
		it.Path = path
		a.put(it)
	}
	pl := a.plan(nil, "p1", "p2", "p3")
	for _, id := range []string{"p1", "p2"} {
		if r := rejection(t, pl, id); r.Reason != ReasonProtected {
			t.Errorf("%s: %+v", id, r)
		}
	}
	// A leftover and a cleanup item outside the home the same.
	l := a.leftover("l1", "com.gone.app")
	l.Path = filepath.Join(sys, "Foo.app")
	a.put(l)
	if r := rejection(t, a.plan(nil, "l1"), "l1"); r.Reason != ReasonProtected {
		t.Errorf("leftover: %+v", r)
	}
}

// After the bundle checks, the rest holds for a bundle as for every item.
func TestBundleStillGetsTheOtherChecks(t *testing.T) {
	a := newAppEnv(t)
	b := a.sysBundle("b", "Foo", "com.acme.foo")
	// Ignore list.
	if _, err := a.store.AddIgnore("applications", b.Path); err != nil {
		t.Fatal(err)
	}
	if r := rejection(t, a.plan(nil, "b"), "b"); r.Reason != ReasonIgnored {
		t.Errorf("ignored: %+v", r)
	}
	if _, err := a.store.RemoveIgnore("applications", b.Path); err != nil {
		t.Fatal(err)
	}
	// Owner by id.
	a.e().owner = func(o []string) (bool, string, error) { return true, o[0], nil }
	if r := rejection(t, a.plan(nil, "b"), "b"); r.Reason != ReasonOwnerRunning {
		t.Errorf("owner by id: %+v", r)
	}
	a.e().owner = func([]string) (bool, string, error) { return false, "", nil }
	// Owner by path: something runs inside the bundle.
	a.inside = func(dir string) (string, bool, error) { return "Foo", dir == b.Path, nil }
	if r := rejection(t, a.plan(nil, "b"), "b"); r.Reason != ReasonOwnerRunning || !strings.Contains(r.Detail, "Foo") {
		t.Errorf("owner by path: %+v", r)
	}
	a.inside = func(string) (string, bool, error) { return "", false, nil }
	// Never-auto needs its own confirmation.
	n := b
	n.Risk = catalogue.RiskNeverAuto
	a.put(n)
	if r := rejection(t, a.plan(nil, "b"), "b"); r.Reason != ReasonNeedsConfirmation {
		t.Errorf("never-auto: %+v", r)
	}
	if pl := a.plan([]string{"b"}, "b"); len(pl.Accepted) != 1 {
		t.Errorf("confirmed: %+v", pl.Rejected)
	}
}

// The order of a plan with bundles from both roots: parts, shared, bundles.
func TestBundlesOfBothRootsGoLast(t *testing.T) {
	a := newAppEnv(t)
	a.sysBundle("bs", "Sys", "com.acme.sys")
	a.bundle("bu", "ku", "com.acme.usr")
	a.part("p1", "k-bs", "com.acme.sys")
	a.part("p2", "ku", "com.acme.usr")
	pl := a.plan(nil, "bs", "bu", "p1", "p2")
	if want := []string{"p1", "p2", "bs", "bu"}; !reflect.DeepEqual(acceptedIDs(pl), want) {
		t.Errorf("%v rejected %+v, want %v", acceptedIDs(pl), pl.Rejected, want)
	}
}

// ---- preference files ----

// pref makes a preference file in the fake home's Library/Preferences and the
// item the scan would make for it.
func (a *appEnv) pref(id, app string) scanner.Item {
	a.t.Helper()
	dir := filepath.Join(a.home, "Library", "Preferences")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		a.t.Fatal(err)
	}
	path := filepath.Join(dir, app+".plist")
	if err := os.WriteFile(path, []byte("prefs"), 0o644); err != nil {
		a.t.Fatal(err)
	}
	it := a.part(id, "k1", app)
	it.Path, it.Part, it.Match = path, "preferences", "id"
	a.put(it)
	return it
}

// C1: an app's own preference file is accepted, once the app's other checks
// pass; it is a part like any other.
func TestPreferenceFileIsPlanned(t *testing.T) {
	a := newAppEnv(t)
	a.pref("f1", "com.acme.foo")
	l := a.pref("f2", "com.acme.gone")
	l.RuleID, l.Group, l.AppKey = scanner.RuleLeftover, scanner.GroupLeftovers, ""
	a.put(l)
	pl := a.plan(nil, "f1", "f2")
	if len(pl.Rejected) != 0 || !reflect.DeepEqual(acceptedIDs(pl), []string{"f1", "f2"}) {
		t.Fatalf("accepted %v rejected %+v", acceptedIDs(pl), pl.Rejected)
	}
	// It still waits for its owner and its leftover check.
	a.inside = func(string) (string, bool, error) { return "Foo", true, nil }
	if r := rejection(t, a.plan(nil, "f1"), "f1"); r.Reason != ReasonOwnerRunning {
		t.Errorf("%+v", r)
	}
	a.inside = func(string) (string, bool, error) { return "", false, nil }
	a.known = func(string) (bool, error) { return true, nil }
	if r := rejection(t, a.plan(nil, "f2"), "f2"); r.Reason != ReasonAppInstalled {
		t.Errorf("%+v", r)
	}
}

// C1, C3: what a preference item may not be.
func TestPreferenceRefusals(t *testing.T) {
	type tc struct {
		name   string
		reason Reason
		set    func(a *appEnv, it *scanner.Item)
	}
	cases := []tc{
		{"hard link", ReasonProtected, func(a *appEnv, it *scanner.Item) {
			if err := os.Link(it.Path, it.Path+".copy"); err != nil {
				a.t.Fatal(err)
			}
		}},
		{"link", ReasonProtected, func(a *appEnv, it *scanner.Item) {
			if err := os.Rename(it.Path, it.Path+".real"); err != nil {
				a.t.Fatal(err)
			}
			if err := os.Symlink(it.Path+".real", it.Path); err != nil {
				a.t.Fatal(err)
			}
		}},
		{"a folder named like the file", ReasonProtected, func(a *appEnv, it *scanner.Item) {
			if err := os.Remove(it.Path); err != nil {
				a.t.Fatal(err)
			}
			if err := os.Mkdir(it.Path, 0o755); err != nil {
				a.t.Fatal(err)
			}
		}},
		{"gone", ReasonProtected, func(a *appEnv, it *scanner.Item) {
			if err := os.Remove(it.Path); err != nil {
				a.t.Fatal(err)
			}
		}},
		{"Apple's file", ReasonProtected, func(a *appEnv, it *scanner.Item) {
			p := filepath.Join(filepath.Dir(it.Path), "com.apple.dock.plist")
			if err := os.Rename(it.Path, p); err != nil {
				a.t.Fatal(err)
			}
			it.Path, it.App = p, "com.apple.dock"
		}},
		{"a group file", ReasonProtected, func(a *appEnv, it *scanner.Item) {
			p := filepath.Join(filepath.Dir(it.Path), "group.com.acme.foo.plist")
			if err := os.Rename(it.Path, p); err != nil {
				a.t.Fatal(err)
			}
			it.Path, it.App = p, "group.com.acme.foo"
		}},
		{"a name that is not the app's id", ReasonPolicy, func(a *appEnv, it *scanner.Item) {
			p := filepath.Join(filepath.Dir(it.Path), "com.acme.other.plist")
			if err := os.Rename(it.Path, p); err != nil {
				a.t.Fatal(err)
			}
			it.Path = p
		}},
		{"a name with more after the id", ReasonPolicy, func(a *appEnv, it *scanner.Item) {
			p := filepath.Join(filepath.Dir(it.Path), "com.acme.foo.helper.plist")
			if err := os.Rename(it.Path, p); err != nil {
				a.t.Fatal(err)
			}
			it.Path = p
		}},
		{"a file elsewhere", ReasonPolicy, func(a *appEnv, it *scanner.Item) {
			p := filepath.Join(a.home, "Library", "Application Support", "com.acme.foo.plist")
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				a.t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
				a.t.Fatal(err)
			}
			it.Path = p
		}},
		{"a file in a folder below Preferences", ReasonPolicy, func(a *appEnv, it *scanner.Item) {
			p := filepath.Join(a.home, "Library", "Preferences", "ByHost", "com.acme.foo.plist")
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				a.t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
				a.t.Fatal(err)
			}
			it.Path = p
		}},
		{"item names no app", ReasonPolicy, func(a *appEnv, it *scanner.Item) { it.App = "" }},
		{"a rule of another module", ReasonPolicy, func(a *appEnv, it *scanner.Item) {
			it.RuleID, it.Module = "t.safe", "cleanup"
		}},
		{"the bundle rule", ReasonPolicy, func(a *appEnv, it *scanner.Item) { it.RuleID = RuleBundle }},
		{"remove by delete", ReasonPolicy, func(a *appEnv, it *scanner.Item) {
			it.Remove, it.Risk = catalogue.RemoveDelete, catalogue.RiskSafe
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			a := newAppEnv(t)
			it := a.pref("f", "com.acme.foo")
			c.set(a, &it)
			a.put(it)
			pl := a.plan(nil, "f")
			r := rejection(t, pl, "f")
			if r.Reason != c.reason {
				t.Errorf("%+v, want %s", r, c.reason)
			}
			if len(pl.Accepted) != 0 {
				t.Errorf("accepted %v", acceptedIDs(pl))
			}
		})
	}
}

// C3: an item that is not a preference file, inside ~/Library/Preferences, is
// refused as protected by the general check, as it always was.
func TestNonPreferenceInsidePreferencesIsStillProtected(t *testing.T) {
	a := newAppEnv(t)
	dir := filepath.Join(a.home, "Library", "Preferences")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"p1", "p2", "l1"} {
		if err := os.WriteFile(filepath.Join(dir, id+".plist"), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"p1", "p2"} {
		it := a.part(id, "k", "com.acme.foo")
		it.Path = filepath.Join(dir, id+".plist")
		if id == "p2" {
			it.Part = "support" // a part of another kind
		}
		a.put(it)
	}
	// Part is empty: not a preference item at all.
	e := a.part("p1", "k", "com.acme.foo")
	e.Path, e.Part = filepath.Join(dir, "p1.plist"), ""
	a.put(e)
	l := a.leftover("l1", "com.acme.foo")
	l.Path = filepath.Join(dir, "l1.plist")
	a.put(l)
	cl := scanner.Item{ID: "c1", Path: filepath.Join(dir, "p1.plist"), Module: "cleanup", RuleID: "t.safe", Group: "g",
		Risk: catalogue.RiskSafe, Remove: catalogue.RemoveDelete}
	a.put(cl)
	pl := a.plan(nil, "p1", "p2", "l1", "c1")
	for _, id := range []string{"p1", "p2", "l1", "c1"} {
		if r := rejection(t, pl, id); r.Reason != ReasonProtected {
			t.Errorf("%s: %+v", id, r)
		}
	}
}

// A bundle reached through a link in its parent folder holds the engine whose
// path is given in the resolved spelling.
func TestHoldsEngineInTheResolvedSpelling(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	real := filepath.Join(root, "real")
	exe := filepath.Join(real, "Foo.app", "Contents", "MacOS", "preen")
	if err := os.MkdirAll(filepath.Dir(exe), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	written := filepath.Join(root, "link", "Foo.app")
	if !HoldsEngine(written, exe) {
		t.Error("the bundle written through a link does not hold the engine given resolved")
	}
	if !HoldsEngine(written, filepath.Join(real, "Foo.app")) {
		t.Error("the bundle written through a link is not the engine given resolved")
	}
	if HoldsEngine(written, filepath.Join(real, "Other.app", "Contents", "MacOS", "preen")) {
		t.Error("another bundle holds the engine")
	}
}

// ---- a bundle and the parts of its app ----

// A part of the app that is refused because something of the app runs stops the
// bundle with the same reason; the detail names the part and what runs.
func TestBundleRefusedWhenARequestedPartOfItsAppRuns(t *testing.T) {
	a := newAppEnv(t)
	a.bundle("b", "k1", "com.acme.foo")
	a.part("p1", "k1", "com.acme.foo")
	a.inside = func(dir string) (string, bool, error) {
		if strings.HasSuffix(dir, "/p1") {
			return "FooUpdater", true, nil
		}
		return "", false, nil
	}
	pl := a.plan(nil, "p1", "b")
	if r := rejection(t, pl, "p1"); r.Reason != ReasonOwnerRunning {
		t.Fatalf("part: %+v", r)
	}
	r := rejection(t, pl, "b")
	if r.Reason != ReasonOwnerRunning || !strings.Contains(r.Detail, "FooUpdater") || !strings.Contains(r.Detail, "p1") {
		t.Errorf("bundle: %+v", r)
	}
	if len(pl.Accepted) != 0 {
		t.Errorf("accepted %v", acceptedIDs(pl))
	}
}

// The same for a part whose owner cannot be told, and for a shared part that
// lists the app's key.
func TestBundleRefusedWhenAPartOfItsAppIsUnknownOrShared(t *testing.T) {
	a := newAppEnv(t)
	a.bundle("b", "k1", "com.acme.foo")
	a.bundle("c", "k2", "com.acme.bar")
	a.shared("sh", "com.acme.lib", "k1", "k2")
	a.inside = func(dir string) (string, bool, error) {
		if strings.HasSuffix(dir, "/sh") {
			return "", false, os.ErrPermission
		}
		return "", false, nil
	}
	pl := a.plan(nil, "sh", "b", "c")
	for _, id := range []string{"b", "c"} {
		if r := rejection(t, pl, id); r.Reason != ReasonOwnerUnknown || !strings.Contains(r.Detail, "sh") {
			t.Errorf("%s: %+v", id, r)
		}
	}
}

// A part of the app that was not asked for does not stop the bundle: the bundle
// follows its own checks.
func TestBundleNotStoppedByAPartThatWasNotRequested(t *testing.T) {
	a := newAppEnv(t)
	a.bundle("b", "k1", "com.acme.foo")
	a.part("p1", "k1", "com.acme.foo")
	a.inside = func(dir string) (string, bool, error) {
		return "FooUpdater", strings.HasSuffix(dir, "/p1"), nil
	}
	pl := a.plan(nil, "b")
	if !reflect.DeepEqual(acceptedIDs(pl), []string{"b"}) {
		t.Errorf("accepted %v rejected %+v", acceptedIDs(pl), pl.Rejected)
	}
}

// A part of the app refused for another reason does not stop the bundle.
func TestBundleNotStoppedByAnIgnoredPart(t *testing.T) {
	a := newAppEnv(t)
	a.bundle("b", "k1", "com.acme.foo")
	p := a.part("p1", "k1", "com.acme.foo")
	if _, err := a.store.AddIgnore("applications", p.Path); err != nil {
		t.Fatal(err)
	}
	pl := a.plan(nil, "p1", "b")
	if r := rejection(t, pl, "p1"); r.Reason != ReasonIgnored {
		t.Fatalf("part: %+v", r)
	}
	if !reflect.DeepEqual(acceptedIDs(pl), []string{"b"}) {
		t.Errorf("accepted %v rejected %+v", acceptedIDs(pl), pl.Rejected)
	}
}
