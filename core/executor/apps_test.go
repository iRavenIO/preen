//go:build preentest

package executor

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"gitlab.com/koushamad/preen/core/apps"
	"gitlab.com/koushamad/preen/core/catalogue"
	"gitlab.com/koushamad/preen/core/catalogue/cattest"
	"gitlab.com/koushamad/preen/core/paths"
	"gitlab.com/koushamad/preen/core/plan"
	"gitlab.com/koushamad/preen/core/procs"
	"gitlab.com/koushamad/preen/core/scanner"
	"gitlab.com/koushamad/preen/core/trash"
)

// appRule scans every entry of Application Support, so that a test can get
// items with a real identity and then give them the fields of the applications
// module. The items are hand-made after that: no app index is involved.
const appRule = `
- id: t.appfolder
  module: cleanup
  group: appdata
  title: App data
  paths: ["~/Library/Application Support/*"]
  risk: review
  remove: trash
- id: t.appbundle
  module: cleanup
  group: appbundles
  title: App bundles
  paths: ["~/Applications/*.app"]
  risk: review
  remove: trash
`

// appFix is a fake home, the two seams of the module as recorded fakes, and a
// harness whose executor uses them.
type appFix struct {
	t    *testing.T
	home string
	h    *harness
	// inside answers RunningInside by path; known answers AppKnown by id.
	inside      func(dir string) (string, bool, error)
	insideCalls []string
	known       func(id string) (bool, error)
	knownCalls  []string
	noInside    bool // leave RunningInside unset
	noKnown     bool // leave AppKnown unset

	items map[string]scanner.Item
}

func newAppFix(t *testing.T) *appFix {
	t.Helper()
	f := &appFix{t: t, home: fakeHome(t), h: newHarness(t), items: map[string]scanner.Item{}}
	// Bundles are checked against the app folders: a fake system root beside the
	// fake home, and the real inspection of a bundle on it.
	t.Cleanup(paths.SetSystemRootForTest(t.TempDir()))
	f.inside = func(string) (string, bool, error) { return "", false, nil }
	f.known = func(string) (bool, error) { return false, nil }
	f.h.tweak = func(d *Deps) {
		d.InspectBundle = apps.InspectBundle
		d.EngineExe = func() (string, error) { return "/preen-test-engine/preen", nil }
		if !f.noInside {
			d.RunningInside = func(dir string) (string, bool, error) {
				f.insideCalls = append(f.insideCalls, dir)
				return f.inside(dir)
			}
		}
		if !f.noKnown {
			d.AppKnown = func(id string) (bool, error) {
				f.knownCalls = append(f.knownCalls, id)
				return f.known(id)
			}
		}
	}
	return f
}

// scanApp scans the fake home with the app rules, once for all items.
func (f *appFix) scan() map[string]scanner.Item {
	f.t.Helper()
	c, err := catalogue.Load(cattest.FS(appRule), catalogue.DefaultOptions())
	if err != nil {
		f.t.Fatal(err)
	}
	sc := &scanner.Scanner{Catalogue: c}
	sess, err := sc.Scan(context.Background(), []string{"cleanup"}, nil)
	if err != nil {
		f.t.Fatal(err)
	}
	out := map[string]scanner.Item{}
	for _, it := range sess.Items() {
		rel, _ := filepath.Rel(f.home, it.Path)
		out[rel] = it
	}
	return out
}

// part makes a folder in Application Support and returns it as a part of an
// installed app.
func (f *appFix) part(name, key, app string) scanner.Item {
	f.t.Helper()
	put(f.t, filepath.Join(f.home, "Library/Application Support", name, "f"), name)
	it := f.scan()["Library/Application Support/"+name]
	it.ID = name
	it.RuleID, it.Module, it.Group = scanner.RulePart, "applications", scanner.GroupInstalledApps
	it.Risk, it.Remove = catalogue.RiskReview, catalogue.RemoveTrash
	it.AppKey, it.App, it.AppName, it.Part, it.Match = key, app, app, "support", "id"
	it.Owners = []string{app}
	f.items[name] = it
	return it
}

// shared makes a part that several bundles claim.
func (f *appFix) shared(name, app string, keys ...string) scanner.Item {
	it := f.part(name, "", app)
	it.AppKeys = keys
	f.items[name] = it
	return it
}

// leftover makes a folder in Application Support as the leftover of a gone app.
func (f *appFix) leftover(name, app string) scanner.Item {
	f.t.Helper()
	put(f.t, filepath.Join(f.home, "Library/Application Support", name, "f"), name)
	it := f.scan()["Library/Application Support/"+name]
	it.ID = name
	it.RuleID, it.Module, it.Group = scanner.RuleLeftover, "applications", scanner.GroupLeftovers
	it.Risk, it.Remove = catalogue.RiskReview, catalogue.RemoveTrash
	it.App, it.AppName, it.Part = app, app, "support"
	it.Owners = []string{app}
	f.items[name] = it
	return it
}

// infoPlist is the Info.plist of a bundle with an id.
func infoPlist(id string) string {
	return `<?xml version="1.0" encoding="UTF-8"?><plist version="1.0"><dict>` +
		`<key>CFBundleIdentifier</key><string>` + id + `</string></dict></plist>`
}

// bundle makes a bundle folder under ~/Applications with an Info.plist, and
// the item the scan would make for it.
func (f *appFix) bundle(name, key, app string) scanner.Item {
	f.t.Helper()
	put(f.t, filepath.Join(f.home, "Applications", name+".app", "Contents", "Info.plist"), infoPlist(app))
	it := f.scan()["Applications/"+name+".app"]
	it.ID = name
	it.RuleID, it.Module, it.Group = plan.RuleBundle, "applications", scanner.GroupInstalledApps
	it.Risk, it.Remove = catalogue.RiskReview, catalogue.RemoveTrash
	it.AppKey, it.App, it.AppName, it.Part, it.Match = key, app, app, plan.PartBundle, "bundle"
	it.Owners = []string{app}
	f.items[name] = it
	return it
}

func (f *appFix) run(dry bool, items ...scanner.Item) ([]Result, Summary) {
	f.t.Helper()
	res, sum, err := f.h.run(accept(items...), dry)
	if err != nil {
		f.t.Fatal(err)
	}
	return res, sum
}

func byID(rs []Result) map[string]Result {
	m := map[string]Result{}
	for _, r := range rs {
		m[r.ItemID] = r
	}
	return m
}

func (f *appFix) path(rel string) string { return filepath.Join(f.home, rel) }

// C1: with nothing running and the app gone, parts and leftovers go to the
// Trash, and both seams are asked fresh for each.
func TestAppPartsAndLeftoversAreTrashed(t *testing.T) {
	f := newAppFix(t)
	p := f.part("com.acme.foo", "k1", "com.acme.foo")
	l := f.leftover("com.gone.app", "com.gone.app")
	res, sum := f.run(false, p, l)
	m := byID(res)
	want(t, m["com.acme.foo"], Trashed, "")
	want(t, m["com.gone.app"], Trashed, "")
	if sum.Trashed != 2 || sum.Failed != 0 || sum.Skipped != 0 {
		t.Errorf("summary %+v", sum)
	}
	for _, r := range res {
		if !strings.HasPrefix(r.TrashedTo, f.path(".Trash")+"/") || !exists(r.TrashedTo) {
			t.Errorf("%s: trashed to %q", r.ItemID, r.TrashedTo)
		}
		if exists(r.Path) {
			t.Errorf("%s was not moved", r.Path)
		}
	}
	if len(f.insideCalls) != 2 || len(f.knownCalls) != 1 || f.knownCalls[0] != "com.gone.app" {
		t.Errorf("RunningInside %v, AppKnown %v", f.insideCalls, f.knownCalls)
	}
	// The path asked about is the one that is moved: the resolved path.
	if f.insideCalls[0] != p.Path {
		t.Errorf("asked about %q, want %q", f.insideCalls[0], p.Path)
	}
}

// C1: a process that starts between the plan and the run stops the item. The
// plan here is built by hand, as if it had been made while nothing ran.
func TestAppItemSkippedWhenSomethingRunsInsideNow(t *testing.T) {
	f := newAppFix(t)
	p1 := f.part("one", "k1", "com.acme.foo")
	p2 := f.part("two", "k1", "com.acme.foo")
	f.inside = func(dir string) (string, bool, error) {
		return "FooHelper", strings.HasSuffix(dir, "/one"), nil
	}
	before := snap(t, f.home, false)
	res, sum := f.run(false, p1, p2)
	m := byID(res)
	want(t, m["one"], Skipped, ReasonOwnerRunning)
	want(t, m["two"], Trashed, "")
	if !exists(p1.Path) || exists(p2.Path) {
		t.Error("the running part must stay and the other must go")
	}
	if sum.Skipped != 1 || sum.Trashed != 1 {
		t.Errorf("summary %+v", sum)
	}
	_ = before
}

// C1: an error, an incomplete process list and a missing seam all skip the
// item as owner-unknown, and nothing changes on disk.
func TestAppItemFailsClosedWhenTheProcessListCannotBeRead(t *testing.T) {
	for name, set := range map[string]func(f *appFix){
		"error": func(f *appFix) {
			f.inside = func(string) (string, bool, error) { return "", false, errors.New("boom") }
		},
		"incomplete": func(f *appFix) {
			f.inside = func(string) (string, bool, error) { return "", false, procs.ErrIncomplete }
		},
		"missing seam": func(f *appFix) { f.noInside = true },
	} {
		t.Run(name, func(t *testing.T) {
			f := newAppFix(t)
			p := f.part("one", "k1", "com.acme.foo")
			l := f.leftover("two", "com.gone.app")
			set(f)
			before := snap(t, f.home, true)
			res, _ := f.run(false, p, l)
			want(t, byID(res)["one"], Skipped, ReasonOwnerUnknown)
			want(t, byID(res)["two"], Skipped, ReasonOwnerUnknown)
			if len(f.knownCalls) != 0 {
				t.Errorf("AppKnown asked after a skip: %v", f.knownCalls)
			}
			assertSame(t, before, snap(t, f.home, true))
		})
	}
}

func assertSame(t *testing.T, before, after map[string]string) {
	t.Helper()
	if len(before) != len(after) {
		t.Fatalf("the disk changed: %d entries before, %d after", len(before), len(after))
	}
	for k, v := range before {
		if after[k] != v {
			t.Fatalf("the disk changed at %s", k)
		}
	}
}

// C1: a leftover whose app appeared after the plan is skipped; so is one whose
// app cannot be asked about.
func TestLeftoverIsAskedAgainBeforeTheMove(t *testing.T) {
	cases := map[string]struct {
		set    func(f *appFix)
		reason string
	}{
		"installed now":   {func(f *appFix) { f.known = func(string) (bool, error) { return true, nil } }, ReasonAppInstalled},
		"error":           {func(f *appFix) { f.known = func(string) (bool, error) { return false, errors.New("down") } }, ReasonAppUnknown},
		"known and error": {func(f *appFix) { f.known = func(string) (bool, error) { return true, errors.New("both") } }, ReasonAppUnknown},
		"missing seam":    {func(f *appFix) { f.noKnown = true }, ReasonAppUnknown},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			f := newAppFix(t)
			l := f.leftover("gone", "com.gone.app")
			c.set(f)
			before := snap(t, f.home, true)
			res, _ := f.run(false, l)
			want(t, only(t, res), Skipped, c.reason)
			assertSame(t, before, snap(t, f.home, true))
			if len(f.h.logged) != 1 || f.h.logged[0].Reason != c.reason {
				t.Errorf("log %+v", f.h.logged)
			}
		})
	}
	t.Run("no app id", func(t *testing.T) {
		f := newAppFix(t)
		l := f.leftover("gone", "")
		res, _ := f.run(false, l)
		want(t, only(t, res), Skipped, ReasonAppUnknown)
		if len(f.knownCalls) != 0 {
			t.Errorf("asked about an empty id: %v", f.knownCalls)
		}
	})
	t.Run("answer changes between runs", func(t *testing.T) {
		// Not installed at the first run, installed at the second: the
		// second does not move the item.
		f := newAppFix(t)
		a := f.leftover("a", "com.gone.a")
		b := f.leftover("b", "com.gone.b")
		installed := map[string]bool{"com.gone.b": true}
		f.known = func(id string) (bool, error) { return installed[id], nil }
		res, _ := f.run(false, a, b)
		want(t, byID(res)["a"], Trashed, "")
		want(t, byID(res)["b"], Skipped, ReasonAppInstalled)
	})
}

// C1: a part of an installed app never asks Launch Services and needs no seam.
func TestPartDoesNotAskLaunchServices(t *testing.T) {
	f := newAppFix(t)
	f.noKnown = true
	res, _ := f.run(false, f.part("one", "k1", "com.acme.foo"))
	want(t, only(t, res), Trashed, "")
}

// The same checks hold in a dry run, which changes nothing.
func TestAppChecksInADryRun(t *testing.T) {
	f := newAppFix(t)
	p := f.part("one", "k1", "com.acme.foo")
	r := f.part("two", "k1", "com.acme.foo")
	l := f.leftover("three", "com.gone.app")
	g := f.leftover("four", "com.gone.four")
	f.inside = func(dir string) (string, bool, error) { return "Foo", strings.HasSuffix(dir, "/two"), nil }
	f.known = func(id string) (bool, error) { return id == "com.gone.four", nil }
	before := snap(t, f.home, true)
	res, sum := f.run(true, p, r, l, g)
	m := byID(res)
	want(t, m["one"], Trashed, "")
	want(t, m["two"], Skipped, ReasonOwnerRunning)
	want(t, m["three"], Trashed, "")
	want(t, m["four"], Skipped, ReasonAppInstalled)
	for _, x := range res {
		if !x.DryRun {
			t.Errorf("%s is not marked as a dry run", x.ItemID)
		}
	}
	if !sum.DryRun || sum.Trashed != 2 || sum.Skipped != 2 {
		t.Errorf("summary %+v", sum)
	}
	assertSame(t, before, snap(t, f.home, true))
}

// C3: an item of the module goes to the Trash or it is not removed.
func TestAppItemsAreOnlyEverTrashed(t *testing.T) {
	for name, tweak := range map[string]func(a *plan.Accepted){
		"remove delete":  func(a *plan.Accepted) { a.Item.Remove = catalogue.RemoveDelete },
		"remove command": func(a *plan.Accepted) { a.Item.Remove = catalogue.RemoveCommand },
		"remove empty":   func(a *plan.Accepted) { a.Item.Remove = "" },
		"action delete": func(a *plan.Accepted) {
			a.Action = plan.ActionDelete
			a.Item.Risk = catalogue.RiskSafe // would pass the generic delete rule
		},
		"action command": func(a *plan.Accepted) { a.Action = plan.ActionCommand },
	} {
		for _, kind := range []string{"part", "leftover", "bundle"} {
			t.Run(name+"/"+kind, func(t *testing.T) {
				f := newAppFix(t)
				var it scanner.Item
				switch kind {
				case "part":
					it = f.part("one", "k1", "com.acme.foo")
				case "leftover":
					it = f.leftover("one", "com.gone.app")
				default:
					it = f.bundle("one", "k1", "com.acme.foo")
				}
				a := plan.Accepted{Item: it, Action: plan.ActionTrash}
				tweak(&a)
				before := snap(t, f.home, true)
				res, _, err := f.h.run(&plan.Plan{ID: "p", Accepted: []plan.Accepted{a}}, false)
				if err != nil {
					t.Fatal(err)
				}
				want(t, only(t, res), Failed, ReasonPolicy)
				assertSame(t, before, snap(t, f.home, true))
				if len(f.insideCalls)+len(f.knownCalls) != 0 {
					t.Error("a seam was asked for an item that fails on policy")
				}
			})
		}
	}
}

// C2: a bundle without its key cannot be tied to its parts and is not moved.
func TestBundleWithoutKeyFails(t *testing.T) {
	f := newAppFix(t)
	b := f.bundle("Foo", "", "com.acme.foo")
	res, _ := f.run(false, b)
	want(t, only(t, res), Failed, ReasonPolicy)
	if !exists(b.Path) {
		t.Error("the bundle was moved")
	}
}

// C2 (fixes 0.2.1, rule 10): the bundle goes first, whatever the order of the
// plan, and its parts go after it.
func TestBundleGoesBeforeItsParts(t *testing.T) {
	f := newAppFix(t)
	b := f.bundle("Foo", "k1", "com.acme.foo")
	p1 := f.part("one", "k1", "com.acme.foo")
	p2 := f.part("two", "k1", "com.acme.foo")
	// The plan names the parts first, as a plan built by other means might.
	res, sum := f.run(false, p1, p2, b)
	if len(res) != 3 || res[0].ItemID != "Foo" {
		t.Fatalf("order: %v", ids(res))
	}
	for _, r := range res {
		want(t, r, Trashed, "")
	}
	if sum.Trashed != 3 {
		t.Errorf("summary %+v", sum)
	}
	if exists(b.Path) || exists(p1.Path) || exists(p2.Path) {
		t.Error("something stayed")
	}
}

func ids(rs []Result) []string {
	var out []string
	for _, r := range rs {
		out = append(out, r.ItemID)
	}
	return out
}

// C2 (rule 10): a bundle that does not move leaves every part of its app alone,
// whatever the way it did not move. The parts are refused as app-stays and the
// detail says so; nothing of the app is touched.
func TestAppStaysWhenItsBundleDoesNotMove(t *testing.T) {
	type tc struct {
		name   string
		set    func(f *appFix, b *scanner.Item)
		state  State
		reason string
	}
	cases := []tc{
		{"owner by id runs", func(f *appFix, b *scanner.Item) {
			f.h.ownerRun["com.acme.foo"] = true
		}, Skipped, ReasonOwnerRunning},
		{"running inside the bundle", func(f *appFix, b *scanner.Item) {
			bp := b.Path
			f.inside = func(dir string) (string, bool, error) { return "Foo", dir == bp, nil }
		}, Skipped, ReasonOwnerRunning},
		{"cannot tell", func(f *appFix, b *scanner.Item) {
			f.inside = func(string) (string, bool, error) { return "", false, procs.ErrIncomplete }
		}, Skipped, ReasonOwnerUnknown},
		{"changed since the scan", func(f *appFix, b *scanner.Item) {
			if err := removeAll(b.Path); err != nil {
				f.t.Fatal(err)
			}
			put(f.t, filepath.Join(b.Path, "other"), "new folder")
		}, Skipped, ReasonChanged},
		{"trash failed", func(f *appFix, b *scanner.Item) { f.h.mover = errMover{} }, Failed, ReasonTrashFailed},
		{"moved to another object", func(f *appFix, b *scanner.Item) {
			lstatTrashed = func(p string, st *unix.Stat_t) error {
				err := unix.Lstat(p, st)
				st.Ino++
				return err
			}
			f.t.Cleanup(func() { lstatTrashed = unix.Lstat })
		}, Failed, ReasonChangedDuringTrash},
		{"policy", func(f *appFix, b *scanner.Item) { b.Remove = catalogue.RemoveDelete }, Failed, ReasonPolicy},
	}
	for _, c := range cases {
		for _, dry := range []bool{false, true} {
			name := c.name
			if dry {
				name += " (dry run)"
			}
			t.Run(name, func(t *testing.T) {
				if dry && (c.state == Failed && c.reason != ReasonPolicy || c.reason == ReasonChanged) {
					t.Skip("the real Trash move is not part of a dry run")
				}
				f := newAppFix(t)
				p := f.part("one", "k1", "com.acme.foo")
				ok := f.part("two", "k1", "com.acme.foo")
				b := f.bundle("Foo", "k1", "com.acme.foo")
				c.set(f, &b)
				res, sum := f.run(dry, p, ok, b)
				m := byID(res)
				want(t, m["Foo"], c.state, c.reason)
				for _, id := range []string{"one", "two"} {
					want(t, m[id], Skipped, ReasonAppStays)
					wantDetail := DetailAppStays
					if c.reason == ReasonChangedDuringTrash {
						wantDetail = DetailAppLeftItsPlace
					}
					if m[id].Detail != wantDetail {
						t.Errorf("%s: detail %q", id, m[id].Detail)
					}
				}
				if !exists(p.Path) || !exists(ok.Path) {
					t.Error("a part of an app that stays was moved")
				}
				if sum.Skipped < 2 {
					t.Errorf("summary %+v", sum)
				}
				// The log carries the reason of each part.
				last := f.h.logged[len(f.h.logged)-1]
				if last.Item != "two" || last.Reason != ReasonAppStays {
					t.Errorf("last log line %+v", last)
				}
			})
		}
	}
}

// C2 (rule 10): a part that does not go after the bundle moved is a leftover. The
// bundle stays in the Trash, where Put Back can undo it; the part says why it
// stayed, and the other parts go.
func TestAPartThatDidNotGoLeavesTheBundleInTheTrash(t *testing.T) {
	type tc struct {
		name   string
		set    func(f *appFix, part scanner.Item)
		state  State
		reason string
	}
	cases := []tc{
		{"running", func(f *appFix, p scanner.Item) {
			f.inside = func(dir string) (string, bool, error) { return "Foo", dir == p.Path, nil }
		}, Skipped, ReasonOwnerRunning},
		{"cannot tell", func(f *appFix, p scanner.Item) {
			f.inside = func(dir string) (string, bool, error) {
				if dir == p.Path {
					return "", false, procs.ErrIncomplete
				}
				return "", false, nil
			}
		}, Skipped, ReasonOwnerUnknown},
		{"changed since the scan", func(f *appFix, p scanner.Item) {
			if err := removeAll(p.Path); err != nil {
				f.t.Fatal(err)
			}
			put(f.t, filepath.Join(p.Path, "other"), "new folder")
		}, Skipped, ReasonChanged},
		{"policy", func(f *appFix, p scanner.Item) {}, Failed, ReasonPolicy},
	}
	for _, c := range cases {
		for _, dry := range []bool{false, true} {
			name := c.name
			if dry {
				name += " (dry run)"
			}
			t.Run(name, func(t *testing.T) {
				if dry && c.reason == ReasonChanged {
					t.Skip("the real Trash move is not part of a dry run")
				}
				f := newAppFix(t)
				p := f.part("one", "k1", "com.acme.foo")
				ok := f.part("two", "k1", "com.acme.foo")
				b := f.bundle("Foo", "k1", "com.acme.foo")
				c.set(f, p)
				if c.name == "policy" {
					p.Remove = catalogue.RemoveDelete
				}
				res, _ := f.run(dry, p, ok, b)
				m := byID(res)
				want(t, m["Foo"], Trashed, "")
				want(t, m["one"], c.state, c.reason)
				want(t, m["two"], Trashed, "")
				if !dry && exists(b.Path) {
					t.Error("the bundle did not move")
				}
				if dry && !exists(b.Path) {
					t.Error("a dry run moved the bundle")
				}
				if !exists(p.Path) {
					t.Error("the part that did not go is gone")
				}
			})
		}
	}
}

func removeAll(p string) error { return os.RemoveAll(p) }

// C2: a part that was already gone, or that the person put on the ignore list
// after the plan, does not keep the bundle.
func TestBundleGoesWhenPartsAreGoneOrIgnored(t *testing.T) {
	for _, dry := range []bool{false, true} {
		f := newAppFix(t)
		gone := f.part("gone", "k1", "com.acme.foo")
		ign := f.part("ign", "k1", "com.acme.foo")
		b := f.bundle("Foo", "k1", "com.acme.foo")
		if err := removeAll(gone.Path); err != nil {
			t.Fatal(err)
		}
		f.h.ignored = []string{ign.Path}
		res, _ := f.run(dry, gone, ign, b)
		m := byID(res)
		want(t, m["gone"], Skipped, ReasonGone)
		want(t, m["ign"], Skipped, ReasonIgnored)
		want(t, m["Foo"], Trashed, "")
		if !dry && (exists(b.Path) || !exists(ign.Path)) {
			t.Errorf("dry=%v: the bundle must go and the ignored part stay", dry)
		}
		if dry && !exists(b.Path) {
			t.Error("a dry run moved the bundle")
		}
	}
}

// C2 (rule 10): the bundles go first, so a part that does not go (a single-app
// part, a shared one) is a leftover and holds back no bundle.
func TestBundleRuleFollowsTheAppKey(t *testing.T) {
	f := newAppFix(t)
	a1 := f.part("a1", "ka", "com.acme.a")
	b1 := f.part("b1", "kb", "com.acme.b")
	sh := f.shared("sh", "com.acme.shared", "ka", "kc")
	ba := f.bundle("A", "ka", "com.acme.a")
	bb := f.bundle("B", "kb", "com.acme.b")
	bc := f.bundle("C", "kc", "com.acme.c")
	f.inside = func(dir string) (string, bool, error) { return "x", dir == b1.Path || dir == sh.Path, nil }
	res, _ := f.run(false, a1, b1, sh, ba, bb, bc)
	m := byID(res)
	want(t, m["a1"], Trashed, "")
	want(t, m["b1"], Skipped, ReasonOwnerRunning)
	want(t, m["sh"], Skipped, ReasonOwnerRunning)
	for _, id := range []string{"A", "B", "C"} {
		want(t, m[id], Trashed, "")
	}
	for _, it := range []scanner.Item{ba, bb, bc} {
		if exists(it.Path) {
			t.Errorf("%s stayed", it.Path)
		}
	}
	// A bundle that does not move holds back only the parts of its own app, and a
	// shared part that names it.
	f2 := newAppFix(t)
	a := f2.part("a1", "ka", "com.acme.a")
	b := f2.part("b1", "kb", "com.acme.b")
	s2 := f2.shared("sh", "com.acme.shared", "ka", "kb")
	bA := f2.bundle("A", "ka", "com.acme.a")
	bB := f2.bundle("B", "kb", "com.acme.b")
	f2.h.ownerRun["com.acme.b"] = true
	res, _ = f2.run(false, a, b, s2, bA, bB)
	m = byID(res)
	want(t, m["A"], Trashed, "")
	want(t, m["B"], Skipped, ReasonOwnerRunning)
	want(t, m["a1"], Trashed, "")
	want(t, m["b1"], Skipped, ReasonAppStays)
	want(t, m["sh"], Skipped, ReasonAppStays)
	if exists(bA.Path) || !exists(bB.Path) || exists(a.Path) || !exists(b.Path) || !exists(s2.Path) {
		t.Error("only the app whose bundle moved may lose its parts")
	}
}

// C2: a leftover has no key and holds no bundle back.
func TestLeftoverFailureDoesNotHoldABundle(t *testing.T) {
	f := newAppFix(t)
	l := f.leftover("left", "com.gone.app")
	b := f.bundle("Foo", "k1", "com.acme.foo")
	f.known = func(string) (bool, error) { return true, nil }
	res, _ := f.run(false, l, b)
	want(t, byID(res)["left"], Skipped, ReasonAppInstalled)
	want(t, byID(res)["Foo"], Trashed, "")
}

// C2: the bundle is checked with every rule of an item: it still waits for its
// owners.
func TestBundleStillNeedsItsOwnersToBeQuiet(t *testing.T) {
	f := newAppFix(t)
	b := f.bundle("Foo", "k1", "com.acme.foo")
	f.inside = func(dir string) (string, bool, error) { return "Foo", dir == b.Path, nil }
	res, _ := f.run(false, b)
	want(t, only(t, res), Skipped, ReasonOwnerRunning)
	if !exists(b.Path) {
		t.Error("the bundle was moved")
	}
}

// Other modules: the app rules do not touch their items, order or seams.
func TestOtherModulesAreUnchangedByTheAppRules(t *testing.T) {
	f := newAppFix(t)
	f.noInside, f.noKnown = true, true
	put(t, f.path("Library/Caches/c1/f"), "x")
	put(t, f.path("Downloads/d1"), "y")
	items := scanAll(t, f.home)
	res, _ := f.run(false, items["Library/Caches/c1"], items["Downloads/d1"])
	if len(res) != 2 || res[0].RuleID != "t.safe" || res[1].RuleID != "t.review" {
		t.Fatalf("results %+v", res)
	}
	want(t, res[0], Deleted, "")
	want(t, res[1], Trashed, "")
}

var _ trash.Mover = errMover{}

// C1: when the home is reached through a link, a process lists the real path,
// and the scan wrote the plain one. Both forms are asked about, and either
// answer stops the item.
func TestAppItemAsksBothFormsOfAPathWhenTheHomeIsALink(t *testing.T) {
	real, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "homelink")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(paths.SetRootForTest(link))
	for _, onlyForm := range []string{"plain", "resolved"} {
		t.Run(onlyForm, func(t *testing.T) {
			f := &appFix{t: t, home: link, h: newHarness(t), items: map[string]scanner.Item{}}
			var asked []string
			f.h.tweak = func(d *Deps) {
				d.RunningInside = func(dir string) (string, bool, error) {
					asked = append(asked, dir)
					isPlain := strings.HasPrefix(dir, link+"/")
					return "Foo", isPlain == (onlyForm == "plain"), nil
				}
			}
			p := f.part("one-"+onlyForm, "k1", "com.acme.foo")
			if !strings.HasPrefix(p.Path, link+"/") {
				t.Fatalf("the scan did not write the plain home: %s", p.Path)
			}
			res, _ := f.run(false, p)
			want(t, only(t, res), Skipped, ReasonOwnerRunning)
			if len(asked) < 1 {
				t.Fatal("nothing asked")
			}
			if !exists(p.Path) {
				t.Error("the item was moved")
			}
		})
	}
	// Nothing runs under either form: it goes, and both forms were asked.
	f := &appFix{t: t, home: link, h: newHarness(t), items: map[string]scanner.Item{}}
	var asked []string
	f.h.tweak = func(d *Deps) {
		d.RunningInside = func(dir string) (string, bool, error) { asked = append(asked, dir); return "", false, nil }
	}
	p := f.part("two", "k1", "com.acme.foo")
	res, _ := f.run(false, p)
	want(t, only(t, res), Trashed, "")
	if len(asked) != 2 || asked[0] == asked[1] {
		t.Errorf("asked %v, want the resolved and the plain form", asked)
	}
}

// A shared part goes only when no app that claims it has a part that did not
// go. The scenario: S is shared by A and B, a part of B has something running
// inside it. S stays, behind the bundles, which moved first.
func TestSharedPartStaysWhenAnotherPartOfOneOfItsAppsDidNotGo(t *testing.T) {
	for _, dry := range []bool{false, true} {
		f := newAppFix(t)
		pa := f.part("pa", "ka", "com.acme.a")
		pb := f.part("pb", "kb", "com.acme.b")
		s := f.shared("s", "com.acme.shared", "ka", "kb")
		ba := f.bundle("A", "ka", "com.acme.a")
		bb := f.bundle("B", "kb", "com.acme.b")
		f.inside = func(dir string) (string, bool, error) { return "x", dir == pb.Path, nil }
		// The plan is given in the worst order: shared part first, bundles before parts.
		res, _ := f.run(dry, s, bb, ba, pb, pa)
		// The bundles in plan order, then single-app parts, then the shared part.
		if got := strings.Join(ids(res), ","); got != "B,A,pb,pa,s" {
			t.Fatalf("order %s", got)
		}
		m := byID(res)
		want(t, m["B"], Trashed, "")
		want(t, m["A"], Trashed, "")
		want(t, m["pb"], Skipped, ReasonOwnerRunning)
		want(t, m["pa"], Trashed, "")
		want(t, m["s"], Skipped, ReasonAppIncomplete)
		if !exists(s.Path) || !exists(pb.Path) {
			t.Errorf("dry=%v: something that had to stay was moved", dry)
		}
		if exists(pa.Path) == !dry || exists(ba.Path) == !dry || exists(bb.Path) == !dry {
			t.Errorf("dry=%v: bundle or part of A or B: exists=%v %v %v", dry, exists(ba.Path), exists(bb.Path), exists(pa.Path))
		}
	}
}

// When both bundles moved and every single-app part went, the shared part goes
// last.
func TestSharedPartGoesAfterBundlesAndSingleAppParts(t *testing.T) {
	f := newAppFix(t)
	pa := f.part("pa", "ka", "com.acme.a")
	pb := f.part("pb", "kb", "com.acme.b")
	s := f.shared("s", "com.acme.shared", "ka", "kb")
	ba := f.bundle("A", "ka", "com.acme.a")
	bb := f.bundle("B", "kb", "com.acme.b")
	res, _ := f.run(false, ba, s, bb, pb, pa)
	if got := strings.Join(ids(res), ","); got != "A,B,pb,pa,s" {
		t.Fatalf("order %s", got)
	}
	for _, r := range res {
		want(t, r, Trashed, "")
	}
}

// A shared part waits for the bundle of every app that names it: when one of
// them does not move, the part stays, whatever the other did.
func TestSharedPartStaysWhenOneOfItsBundlesDidNotMove(t *testing.T) {
	f := newAppFix(t)
	pa := f.part("pa", "ka", "com.acme.a")
	s := f.shared("s", "com.acme.shared", "ka", "kb")
	ba := f.bundle("A", "ka", "com.acme.a")
	bb := f.bundle("B", "kb", "com.acme.b")
	f.h.ownerRun["com.acme.b"] = true
	res, _ := f.run(false, ba, bb, pa, s)
	m := byID(res)
	want(t, m["A"], Trashed, "")
	want(t, m["B"], Skipped, ReasonOwnerRunning)
	want(t, m["pa"], Trashed, "")
	want(t, m["s"], Skipped, ReasonAppStays)
	if !exists(s.Path) || !exists(bb.Path) {
		t.Error("the shared part or the bundle that stays was moved")
	}
}

// A shared part with a key already marked, from a leftover-free sibling that
// was skipped for another reason, is held back too: gone and ignored do not mark.
func TestSharedPartIgnoresPartsThatWereGoneOrIgnored(t *testing.T) {
	f := newAppFix(t)
	gone := f.part("gone", "ka", "com.acme.a")
	ign := f.part("ign", "kb", "com.acme.b")
	s := f.shared("s", "com.acme.shared", "ka", "kb")
	if err := os.RemoveAll(gone.Path); err != nil {
		t.Fatal(err)
	}
	f.h.ignored = []string{ign.Path}
	res, _ := f.run(false, gone, ign, s)
	want(t, byID(res)["s"], Trashed, "")
}

// C3: risk safe is never accepted for an item of the module, whatever the plan says.
func TestAppItemOfRiskSafeFailsOnPolicy(t *testing.T) {
	f := newAppFix(t)
	p := f.part("one", "k1", "com.acme.foo")
	p.Risk = catalogue.RiskSafe
	l := f.leftover("two", "com.gone.app")
	l.Risk = catalogue.RiskSafe
	b := f.bundle("Foo", "k1", "com.acme.foo")
	b.Risk = catalogue.RiskSafe
	before := snap(t, f.home, true)
	pl := &plan.Plan{ID: "p", Accepted: []plan.Accepted{
		{Item: p, Action: plan.ActionTrash}, {Item: l, Action: plan.ActionTrash}, {Item: b, Action: plan.ActionTrash}}}
	res, _, err := f.h.run(pl, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range res {
		want(t, r, Failed, ReasonPolicy)
	}
	assertSame(t, before, snap(t, f.home, true))
}
