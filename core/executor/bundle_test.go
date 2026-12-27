//go:build preentest

package executor

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iRavenIO/preen/core/apps"
	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/fsx"
	"github.com/iRavenIO/preen/core/paths"
	"github.com/iRavenIO/preen/core/plan"
	"github.com/iRavenIO/preen/core/scanner"
)

// sysRoot is the fake system root.
func (f *appFix) sysRoot() string {
	f.t.Helper()
	r, err := paths.SystemRoot()
	if err != nil {
		f.t.Fatal(err)
	}
	return r
}

// bundleAt makes a bundle folder at path with an Info.plist that names app, and
// the item the scan would make for it.
func (f *appFix) bundleAt(name, path, key, app string) scanner.Item {
	f.t.Helper()
	put(f.t, filepath.Join(path, "Contents", "Info.plist"), infoPlist(app))
	facts, err := apps.InspectBundle(path)
	if err != nil {
		f.t.Fatal(err)
	}
	it := scanner.Item{
		ID: name, Session: "s", Path: path, Identity: facts.Identity,
		RuleID: plan.RuleBundle, Module: "applications", Group: scanner.GroupInstalledApps,
		Risk: catalogue.RiskReview, Remove: catalogue.RemoveTrash,
		Owners: []string{app}, AppKey: key, App: app, AppName: app, Part: plan.PartBundle, Match: "bundle",
	}
	factsNow(f.t, &it)
	f.items[name] = it
	return it
}

// sysBundle makes a bundle in the fake /Applications.
func (f *appFix) sysBundle(name, key, app string) scanner.Item {
	f.t.Helper()
	p, err := paths.SystemPath("/Applications")
	if err != nil {
		f.t.Fatal(err)
	}
	return f.bundleAt(name, filepath.Join(p, name+".app"), key, app)
}

// both snapshots the fake home and the fake system root.
func (f *appFix) both() (map[string]string, map[string]string) {
	return snap(f.t, f.home, true), snap(f.t, f.sysRoot(), true)
}

func (f *appFix) sameBoth(h, s map[string]string) {
	f.t.Helper()
	assertSame(f.t, h, snap(f.t, f.home, true))
	assertSame(f.t, s, snap(f.t, f.sysRoot(), true))
}

// A user-owned bundle in the fake /Applications goes to the fake Trash, and
// so does one in ~/Applications. The moved object is the scanned one.
func TestBundlesInBothAppFoldersGoToTheFakeTrash(t *testing.T) {
	f := newAppFix(t)
	s := f.sysBundle("Sys", "ks", "com.acme.sys")
	u := f.bundle("Usr", "ku", "com.acme.usr")
	d := f.bundleAt("Deep", filepath.Join(f.sysRoot(), "Applications", "Folder", "Deep.app"), "kd", "com.acme.deep")
	res, sum := f.run(false, s, u, d)
	for _, r := range res {
		want(t, r, Trashed, "")
		if !strings.HasPrefix(r.TrashedTo, f.path(".Trash")+"/") || !exists(r.TrashedTo) {
			t.Errorf("%s: trashed to %q", r.ItemID, r.TrashedTo)
		}
		if exists(r.Path) {
			t.Errorf("%s was not moved", r.Path)
		}
	}
	if sum.Trashed != 3 || sum.Failed != 0 || sum.Skipped != 0 {
		t.Errorf("summary %+v", sum)
	}
	if !exists(filepath.Join(f.sysRoot(), "Applications", "Folder")) {
		t.Error("the folder around the bundle was taken with it")
	}
}

// A dry run does every check and moves nothing, in both roots.
func TestBundleDryRunMovesNothing(t *testing.T) {
	f := newAppFix(t)
	s := f.sysBundle("Sys", "ks", "com.acme.sys")
	u := f.bundle("Usr", "ku", "com.acme.usr")
	bad := f.sysBundle("Bad", "kb", "com.apple.Safari")
	h, sy := f.both()
	res, sum := f.run(true, s, u, bad)
	m := byID(res)
	want(t, m["Sys"], Trashed, "")
	want(t, m["Usr"], Trashed, "")
	want(t, m["Bad"], Skipped, ReasonProtected)
	for _, r := range res {
		if !r.DryRun {
			t.Errorf("%s not a dry result", r.ItemID)
		}
	}
	if !sum.DryRun || sum.Trashed != 2 || sum.Skipped != 1 {
		t.Errorf("summary %+v", sum)
	}
	f.sameBoth(h, sy)
}

// Every refusal at execute time. The plan here is built by hand, as if made
// while all was well; the world changes before the run.
func TestBundleRefusalsAtExecuteTime(t *testing.T) {
	type tc struct {
		name   string
		reason string
		set    func(f *appFix, it *scanner.Item)
	}
	plistOf := func(f *appFix, it scanner.Item, id string) {
		put(f.t, filepath.Join(it.Path, "Contents", "Info.plist"), infoPlist(id))
	}
	mustMkdir := func(f *appFix, p string) {
		if err := os.MkdirAll(p, 0o755); err != nil {
			f.t.Fatal(err)
		}
	}
	cases := []tc{
		{"another id in the plist", ReasonChanged, func(f *appFix, it *scanner.Item) { plistOf(f, *it, "com.other.id") }},
		{"no plist", ReasonChanged, func(f *appFix, it *scanner.Item) {
			if err := os.Remove(filepath.Join(it.Path, "Contents", "Info.plist")); err != nil {
				f.t.Fatal(err)
			}
		}},
		{"item names no id", ReasonNoID, func(f *appFix, it *scanner.Item) { it.App = "" }},
		{"replaced by another folder", ReasonChanged, func(f *appFix, it *scanner.Item) {
			if err := os.RemoveAll(it.Path); err != nil {
				f.t.Fatal(err)
			}
			put(f.t, filepath.Join(it.Path, "Contents", "Info.plist"), infoPlist(it.App))
		}},
		{"link put in its place", ReasonProtected, func(f *appFix, it *scanner.Item) {
			if err := os.Rename(it.Path, it.Path+".old"); err != nil {
				f.t.Fatal(err)
			}
			if err := os.Symlink(it.Path+".old", it.Path); err != nil {
				f.t.Fatal(err)
			}
		}},
		{"gone", ReasonGone, func(f *appFix, it *scanner.Item) {
			if err := os.RemoveAll(it.Path); err != nil {
				f.t.Fatal(err)
			}
		}},
		{"Apple id", ReasonProtected, func(f *appFix, it *scanner.Item) {
			plistOf(f, *it, "com.apple.Notes")
			it.App = "com.apple.Notes"
		}},
		{"Apple id in upper case", ReasonProtected, func(f *appFix, it *scanner.Item) {
			plistOf(f, *it, "COM.APPLE.Notes")
			it.App = "com.apple.notes"
		}},
		{"Preen's own id", ReasonProtected, func(f *appFix, it *scanner.Item) {
			plistOf(f, *it, "dev.koushamad.preen")
			it.App = "dev.koushamad.preen"
		}},
		{"holds the engine", ReasonProtected, func(f *appFix, it *scanner.Item) {
			exe := filepath.Join(it.Path, "Contents", "MacOS", "preen")
			f.h.tweak = wrapTweak(f.h.tweak, func(d *Deps) { d.EngineExe = func() (string, error) { return exe, nil } })
		}},
		{"owned by another user", ReasonNeedsAdmin, func(f *appFix, it *scanner.Item) {
			f.t.Cleanup(apps.SetUIDForTest(uint32(os.Getuid()) + 1))
		}},
		{"owned by another user in a folder you can write", ReasonNeedsAdmin, func(f *appFix, it *scanner.Item) {
			f.t.Cleanup(apps.SetUIDForTest(uint32(os.Getuid()) + 1))
			f.t.Cleanup(apps.SetWritableForTest(func(string) bool { return true }))
		}},
		{"folder not writable", ReasonNeedsAdmin, func(f *appFix, it *scanner.Item) {
			f.t.Cleanup(apps.SetWritableForTest(func(string) bool { return false }))
		}},
		{"a launch daemon appears", ReasonNeedsAdmin, func(f *appFix, it *scanner.Item) {
			put(f.t, filepath.Join(it.Path, "Contents", "Library", "LaunchDaemons", "d.plist"), "x")
		}},
		{"a privileged helper appears", ReasonNeedsAdmin, func(f *appFix, it *scanner.Item) {
			put(f.t, filepath.Join(it.Path, "Contents", "Library", "LaunchServices", "h"), "x")
		}},
		{"a system extension appears", ReasonSystemExtension, func(f *appFix, it *scanner.Item) {
			mustMkdir(f, filepath.Join(it.Path, "Contents", "Library", "SystemExtensions", "x.systemextension"))
		}},
		{"other device", ReasonOtherDevice, func(f *appFix, it *scanner.Item) {
			f.h.tweak = wrapTweak(f.h.tweak, func(d *Deps) {
				d.InspectBundle = func(p string) (apps.BundleFacts, error) {
					x, err := apps.InspectBundle(p)
					x.ParentDev++
					return x, err
				}
			})
		}},
		{"cannot be inspected", ReasonBundleUnknown, func(f *appFix, it *scanner.Item) {
			f.h.tweak = wrapTweak(f.h.tweak, func(d *Deps) {
				d.InspectBundle = func(string) (apps.BundleFacts, error) { return apps.BundleFacts{}, os.ErrPermission }
			})
		}},
		{"no inspect seam", ReasonBundleUnknown, func(f *appFix, it *scanner.Item) {
			f.h.tweak = wrapTweak(f.h.tweak, func(d *Deps) { d.InspectBundle = nil })
		}},
		{"no engine seam", ReasonBundleUnknown, func(f *appFix, it *scanner.Item) {
			f.h.tweak = wrapTweak(f.h.tweak, func(d *Deps) { d.EngineExe = nil })
		}},
		{"engine path unknown", ReasonBundleUnknown, func(f *appFix, it *scanner.Item) {
			f.h.tweak = wrapTweak(f.h.tweak, func(d *Deps) { d.EngineExe = func() (string, error) { return "", os.ErrNotExist } })
		}},
		{"the app starts", ReasonOwnerRunning, func(f *appFix, it *scanner.Item) {
			f.inside = func(dir string) (string, bool, error) {
				return "Foo", dir == it.Path || strings.HasSuffix(dir, "/"+filepath.Base(it.Path)), nil
			}
		}},
		{"the process list is unreadable", ReasonOwnerUnknown, func(f *appFix, it *scanner.Item) {
			f.inside = func(string) (string, bool, error) { return "", false, os.ErrPermission }
		}},
		{"owner by id runs", ReasonOwnerRunning, func(f *appFix, it *scanner.Item) { f.h.ownerRun[it.App] = true }},
		{"on the ignore list now", ReasonIgnored, func(f *appFix, it *scanner.Item) { f.h.ignored = []string{it.Path} }},
		{"the bundle rule with a path that is no bundle", ReasonProtected, func(f *appFix, it *scanner.Item) {
			p := f.path("Library/Caches/NotABundle")
			put(f.t, filepath.Join(p, "f"), "x")
			it.Path = p
		}},
		{"depth three", ReasonProtected, func(f *appFix, it *scanner.Item) {
			p := filepath.Join(f.sysRoot(), "Applications", "A", "B", "Deep.app")
			put(f.t, filepath.Join(p, "Contents", "Info.plist"), infoPlist(it.App))
			it.Path = p
		}},
		{"a bundle inside a bundle", ReasonProtected, func(f *appFix, it *scanner.Item) {
			p := filepath.Join(it.Path, "Contents", "Inner.app")
			put(f.t, filepath.Join(p, "Contents", "Info.plist"), infoPlist(it.App))
			it.Path = p
		}},
		{"a name that is not .app", ReasonProtected, func(f *appFix, it *scanner.Item) {
			p := filepath.Join(f.sysRoot(), "Applications", "Thing.pkg")
			put(f.t, filepath.Join(p, "f"), "x")
			it.Path = p
		}},
		{"under the fake System folder", ReasonProtected, func(f *appFix, it *scanner.Item) {
			p := filepath.Join(f.sysRoot(), "System", "Applications", "Foo.app")
			put(f.t, filepath.Join(p, "Contents", "Info.plist"), infoPlist(it.App))
			it.Path = p
		}},
	}
	for _, where := range []string{"system", "user"} {
		for _, dry := range []bool{false, true} {
			for _, c := range cases {
				name := where + "/" + c.name
				if dry {
					name += " (dry run)"
				}
				t.Run(name, func(t *testing.T) {
					f := newAppFix(t)
					var it scanner.Item
					if where == "system" {
						it = f.sysBundle("Foo", "k1", "com.acme.foo")
					} else {
						it = f.bundle("Foo", "k1", "com.acme.foo")
					}
					c.set(f, &it)
					h, s := f.both()
					res, _ := f.run(dry, it)
					r := only(t, res)
					want(t, r, Skipped, c.reason)
					f.sameBoth(h, s)
				})
			}
		}
	}
}

// wrapTweak runs the harness tweak and then one more.
func wrapTweak(first, second func(*Deps)) func(*Deps) {
	return func(d *Deps) {
		if first != nil {
			first(d)
		}
		second(d)
	}
}

// The bundle rule and the bundle part belong together; nothing else is a bundle.
func TestOnlyTheBundleRuleMakesABundle(t *testing.T) {
	f := newAppFix(t)
	good := f.sysBundle("Foo", "k1", "com.acme.foo")
	mk := func(name string, tweak func(*scanner.Item)) scanner.Item {
		it := good
		it.ID = name
		tweak(&it)
		return it
	}
	items := []scanner.Item{
		mk("wrongRule", func(it *scanner.Item) { it.RuleID = scanner.RulePart }),
		mk("leftover", func(it *scanner.Item) { it.RuleID = scanner.RuleLeftover }),
		mk("otherModule", func(it *scanner.Item) { it.RuleID, it.Module = "t.review", "cleanup" }),
		mk("notBundle", func(it *scanner.Item) { it.Part = "support" }),
	}
	h, s := f.both()
	for _, it := range items {
		res, _ := f.run(false, it)
		want(t, only(t, res), Failed, ReasonPolicy)
	}
	f.sameBoth(h, s)
}

// Every other item keeps the home test: an item outside the home is refused as
// before, under the fake system root too, whatever the item says it is.
func TestNonBundleOutsideTheHomeIsStillRefused(t *testing.T) {
	f := newAppFix(t)
	sys := filepath.Join(f.sysRoot(), "Applications")
	mk := func(name, path string, tweak func(*scanner.Item)) scanner.Item {
		put(t, filepath.Join(path, "f"), "x")
		facts, err := apps.InspectBundle(path)
		if err != nil {
			t.Fatal(err)
		}
		it := scanner.Item{ID: name, Session: "s", Path: path, Identity: facts.Identity, SizeOnDisk: 10,
			Risk: catalogue.RiskReview, Remove: catalogue.RemoveTrash}
		tweak(&it)
		return it
	}
	items := []scanner.Item{
		mk("part", filepath.Join(sys, "PartApp.app"), func(it *scanner.Item) {
			it.RuleID, it.Module, it.Part, it.AppKey, it.App = scanner.RulePart, "applications", "support", "k1", "com.acme.foo"
		}),
		mk("leftover", filepath.Join(sys, "Left.app"), func(it *scanner.Item) {
			it.RuleID, it.Module, it.Part, it.App = scanner.RuleLeftover, "applications", "support", "com.gone.app"
		}),
		mk("cleanup", filepath.Join(sys, "Clean.app"), func(it *scanner.Item) {
			it.RuleID, it.Module, it.Risk, it.Remove = "t.review", "cleanup", catalogue.RiskReview, catalogue.RemoveTrash
		}),
		mk("safe", filepath.Join(sys, "Safe.app"), func(it *scanner.Item) {
			it.RuleID, it.Module, it.Risk, it.Remove = "t.safe", "cleanup", catalogue.RiskSafe, catalogue.RemoveDelete
		}),
		mk("outside", filepath.Join(t.TempDir(), "Elsewhere.app"), func(it *scanner.Item) {
			it.RuleID, it.Module = "t.review", "cleanup"
		}),
	}
	h, s := f.both()
	for _, it := range items {
		pl := accept(it)
		res, _, err := f.h.run(pl, false)
		if err != nil {
			t.Fatal(err)
		}
		want(t, only(t, res), Skipped, ReasonProtected)
	}
	f.sameBoth(h, s)
}

// Bundles are moved first, before the parts and the shared
// parts, and when a bundle does not move the parts of its app stay, in the system
// root too.
func TestBundleOrderAndAppStaysInTheSystemRoot(t *testing.T) {
	f := newAppFix(t)
	pa := f.part("pa", "ka", "com.acme.a")
	pb := f.part("pb", "kb", "com.acme.b")
	sh := f.shared("sh", "com.acme.shared", "ka", "kb")
	ba := f.sysBundle("A", "ka", "com.acme.a")
	bb := f.sysBundle("B", "kb", "com.acme.b")
	res, _ := f.run(false, bb, sh, ba, pb, pa)
	if got := strings.Join(ids(res), ","); got != "B,A,pb,pa,sh" {
		t.Fatalf("order %s", got)
	}
	for _, r := range res {
		want(t, r, Trashed, "")
	}

	f2 := newAppFix(t)
	pa = f2.part("pa", "ka", "com.acme.a")
	pb = f2.part("pb", "kb", "com.acme.b")
	ba = f2.sysBundle("A", "ka", "com.acme.a")
	bb = f2.sysBundle("B", "kb", "com.acme.b")
	f2.h.mover = errMover{}
	f2.inside = func(string) (string, bool, error) { return "", false, nil }
	res, _ = f2.run(false, pa, pb, ba, bb)
	m := byID(res)
	want(t, m["A"], Failed, ReasonTrashFailed)
	want(t, m["B"], Failed, ReasonTrashFailed)
	want(t, m["pa"], Skipped, ReasonAppStays)
	want(t, m["pb"], Skipped, ReasonAppStays)
	if !exists(ba.Path) || !exists(bb.Path) || !exists(pa.Path) || !exists(pb.Path) {
		t.Error("something of an app that stays was moved")
	}
}

// The last look before the move: a link put in place of the bundle by the time
// the process list was read is caught.
func TestBundleLastLookCatchesASwapDuringTheSlowQuestions(t *testing.T) {
	f := newAppFix(t)
	it := f.sysBundle("Foo", "k1", "com.acme.foo")
	swapped := false
	f.inside = func(dir string) (string, bool, error) {
		if swapped {
			return "", false, nil
		}
		swapped = true
		if err := os.Rename(it.Path, it.Path+".old"); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(it.Path+".old", it.Path); err != nil {
			t.Fatal(err)
		}
		return "", false, nil
	}
	res, _ := f.run(false, it)
	r := only(t, res)
	want(t, r, Skipped, ReasonProtected)
	if fi, err := os.Lstat(it.Path); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Error("the link was moved or changed")
	}
	if !exists(it.Path + ".old") {
		t.Error("the real bundle is gone")
	}
}

// What a bundle is, looked at again, comes after the slow questions: a launch
// daemon that appears while the process list is read is caught.
func TestBundleRecheckComesAfterTheSlowQuestions(t *testing.T) {
	f := newAppFix(t)
	it := f.sysBundle("Foo", "k1", "com.acme.foo")
	added := false
	f.inside = func(dir string) (string, bool, error) {
		if !added {
			added = true
			put(t, filepath.Join(it.Path, "Contents", "Library", "LaunchDaemons", "d.plist"), "x")
		}
		return "", false, nil
	}
	res, _ := f.run(false, it)
	r := only(t, res)
	if !added {
		t.Fatal("the process question was never asked")
	}
	want(t, r, Skipped, ReasonNeedsAdmin)
	if !exists(it.Path) {
		t.Error("the bundle was moved")
	}
}

// factsNow gives the item the size and the newest time it has now, as a scan
// made at this moment would.
func factsNow(t *testing.T, it *scanner.Item) {
	t.Helper()
	parent, err := filepath.EvalSymlinks(filepath.Dir(it.Path))
	if err != nil {
		t.Fatal(err)
	}
	d, err := fsx.OpenRoot(parent)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	u, err := d.Measure(context.Background(), filepath.Base(it.Path), nil)
	if err != nil {
		t.Fatal(err)
	}
	it.SizeOnDisk, it.NominalSize = u.OnDisk, u.Nominal
	if !plan.IsBundle(*it) {
		it.LastUsed = u.Newest
	}
}
