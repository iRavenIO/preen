//go:build preentest

package executor

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gitlab.com/koushamad/preen/core/catalogue"
	"gitlab.com/koushamad/preen/core/fsx"
	"gitlab.com/koushamad/preen/core/scanner"
)

// identityAt is what the scan would record for the entry at path.
func identityAt(t *testing.T, path string) fsx.Identity {
	t.Helper()
	d, err := fsx.OpenRoot(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	id, _, err := d.Lstat(filepath.Base(path))
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// pref makes an app's preference file in the fake home and its item.
func (f *appFix) pref(name, app string) scanner.Item {
	f.t.Helper()
	path := filepath.Join(f.home, "Library", "Preferences", app+".plist")
	put(f.t, path, "prefs of "+app)
	it := f.part(name, "k1", app)
	it.Path, it.Part, it.Match, it.Identity = path, "preferences", "id", identityAt(f.t, path)
	f.items[name] = it
	return it
}

// C2: the allowed file goes to the fake Trash, its folder stays, and a dry run
// moves nothing.
func TestPreferenceFileGoesToTheFakeTrash(t *testing.T) {
	f := newAppFix(t)
	it := f.pref("f", "com.acme.foo")
	other := filepath.Join(f.home, "Library", "Preferences", "com.acme.other.plist")
	put(t, other, "keep")
	before := snap(t, f.home, true)
	res, _ := f.run(true, it)
	want(t, only(t, res), Trashed, "")
	assertSame(t, before, snap(t, f.home, true))

	res, sum := f.run(false, it)
	r := only(t, res)
	want(t, r, Trashed, "")
	if sum.Trashed != 1 || exists(it.Path) || !exists(r.TrashedTo) || !strings.HasPrefix(r.TrashedTo, f.path(".Trash")+"/") {
		t.Errorf("summary %+v, trashed to %q", sum, r.TrashedTo)
	}
	if b, _ := os.ReadFile(r.TrashedTo); string(b) != "prefs of com.acme.foo" {
		t.Errorf("content %q", b)
	}
	if !exists(other) || !exists(filepath.Dir(it.Path)) {
		t.Error("another preference file or the folder was taken")
	}
}

// C2, C3: the refusals, at execute time. The plan is built by hand.
func TestPreferenceRefusalsAtExecuteTime(t *testing.T) {
	type tc struct {
		name   string
		state  State
		reason string
		set    func(f *appFix, it *scanner.Item)
	}
	rename := func(f *appFix, it *scanner.Item, name, app string) {
		p := filepath.Join(filepath.Dir(it.Path), name)
		if err := os.Rename(it.Path, p); err != nil {
			f.t.Fatal(err)
		}
		it.Path, it.App = p, app
		it.Identity = identityAt(f.t, p)
	}
	cases := []tc{
		{"hard link", Skipped, ReasonProtected, func(f *appFix, it *scanner.Item) {
			if err := os.Link(it.Path, it.Path+".copy"); err != nil {
				f.t.Fatal(err)
			}
		}},
		{"link", Skipped, ReasonProtected, func(f *appFix, it *scanner.Item) {
			if err := os.Rename(it.Path, it.Path+".real"); err != nil {
				f.t.Fatal(err)
			}
			if err := os.Symlink(it.Path+".real", it.Path); err != nil {
				f.t.Fatal(err)
			}
		}},
		{"a folder in its place", Skipped, ReasonProtected, func(f *appFix, it *scanner.Item) {
			if err := os.Remove(it.Path); err != nil {
				f.t.Fatal(err)
			}
			put(f.t, filepath.Join(it.Path, "f"), "x")
		}},
		{"Apple's file", Skipped, ReasonProtected, func(f *appFix, it *scanner.Item) {
			rename(f, it, "com.apple.dock.plist", "com.apple.dock")
		}},
		{"a group file", Skipped, ReasonProtected, func(f *appFix, it *scanner.Item) {
			rename(f, it, "group.com.acme.foo.plist", "group.com.acme.foo")
		}},
		{"a name that is not the app's id", Skipped, ReasonProtected, func(f *appFix, it *scanner.Item) {
			rename(f, it, "com.acme.other.plist", it.App)
		}},
		{"a file elsewhere", Skipped, ReasonProtected, func(f *appFix, it *scanner.Item) {
			p := f.path("Library/Application Support/com.acme.foo.plist")
			put(f.t, p, "x")
			it.Path, it.Identity = p, identityAt(f.t, p)
		}},
		{"a file below Preferences", Skipped, ReasonProtected, func(f *appFix, it *scanner.Item) {
			p := f.path("Library/Preferences/ByHost/com.acme.foo.plist")
			put(f.t, p, "x")
			it.Path, it.Identity = p, identityAt(f.t, p)
		}},
		{"item names no app", Skipped, ReasonProtected, func(f *appFix, it *scanner.Item) { it.App = "" }},
		{"a rule of another module", Failed, ReasonPolicy, func(f *appFix, it *scanner.Item) {
			it.RuleID, it.Module = "t.review", "cleanup"
		}},
		{"the bundle rule", Failed, ReasonPolicy, func(f *appFix, it *scanner.Item) { it.RuleID = "apps.bundle" }},
		{"remove by delete", Failed, ReasonPolicy, func(f *appFix, it *scanner.Item) { it.Remove = catalogue.RemoveDelete }},
		{"the app runs", Skipped, ReasonOwnerRunning, func(f *appFix, it *scanner.Item) { f.h.ownerRun[it.App] = true }},
		{"something runs from inside", Skipped, ReasonOwnerRunning, func(f *appFix, it *scanner.Item) {
			f.inside = func(string) (string, bool, error) { return "x", true, nil }
		}},
		{"changed since the scan", Skipped, ReasonChanged, func(f *appFix, it *scanner.Item) {
			if err := os.Remove(it.Path); err != nil {
				f.t.Fatal(err)
			}
			put(f.t, it.Path, "another file")
		}},
	}
	for _, dry := range []bool{false, true} {
		for _, c := range cases {
			name := c.name
			if dry {
				name += " (dry run)"
			}
			t.Run(name, func(t *testing.T) {
				f := newAppFix(t)
				it := f.pref("f", "com.acme.foo")
				c.set(f, &it)
				before := snap(t, f.home, true)
				res, _ := f.run(dry, it)
				want(t, only(t, res), c.state, c.reason)
				assertSame(t, before, snap(t, f.home, true))
			})
		}
	}
}

// C3: an item that is not a preference file, inside ~/Library/Preferences, is
// refused as protected, as it always was.
func TestNonPreferenceInsidePreferencesIsStillProtected(t *testing.T) {
	f := newAppFix(t)
	dir := filepath.Join(f.home, "Library", "Preferences")
	mk := func(name string, tweak func(*scanner.Item)) scanner.Item {
		p := filepath.Join(dir, name+".plist")
		put(t, p, "x")
		it := scanner.Item{ID: name, Session: "s", Path: p, Identity: identityAt(t, p), SizeOnDisk: 10,
			Risk: catalogue.RiskReview, Remove: catalogue.RemoveTrash}
		tweak(&it)
		return it
	}
	items := []scanner.Item{
		mk("nopart", func(it *scanner.Item) {
			it.RuleID, it.Module, it.AppKey, it.App = scanner.RulePart, "applications", "k1", "com.acme.foo"
		}),
		mk("otherpart", func(it *scanner.Item) {
			it.RuleID, it.Module, it.AppKey, it.App, it.Part = scanner.RulePart, "applications", "k1", "com.acme.foo", "support"
		}),
		mk("leftover", func(it *scanner.Item) {
			it.RuleID, it.Module, it.App, it.Part = scanner.RuleLeftover, "applications", "com.gone", "support"
		}),
		mk("cleanup", func(it *scanner.Item) { it.RuleID, it.Module = "t.review", "cleanup" }),
	}
	before := snap(t, f.home, true)
	for _, it := range items {
		res, _ := f.run(false, it)
		want(t, only(t, res), Skipped, ReasonProtected)
	}
	assertSame(t, before, snap(t, f.home, true))
}

// The last look: a hard link made while the process list was read is caught.
func TestPreferenceLastLookCatchesAChangeDuringTheSlowQuestions(t *testing.T) {
	f := newAppFix(t)
	it := f.pref("f", "com.acme.foo")
	done := false
	f.inside = func(string) (string, bool, error) {
		if !done {
			done = true
			if err := os.Link(it.Path, it.Path+".copy"); err != nil {
				t.Fatal(err)
			}
		}
		return "", false, nil
	}
	res, _ := f.run(false, it)
	want(t, only(t, res), Skipped, ReasonProtected)
	if !exists(it.Path) {
		t.Error("the file was moved")
	}
}
