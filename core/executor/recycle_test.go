//go:build preentest

package executor

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gitlab.com/koushamad/preen/core/apps"
	"gitlab.com/koushamad/preen/core/catalogue"
	"gitlab.com/koushamad/preen/core/plan"
	"gitlab.com/koushamad/preen/core/scanner"
	"gitlab.com/koushamad/preen/core/trash"
)

// acceptRecycle is accept for a plan that sends every item through the Finder.
func acceptRecycle(items ...scanner.Item) *plan.Plan {
	p := &plan.Plan{ID: "plan-1"}
	for _, it := range items {
		p.Accepted = append(p.Accepted, plan.Accepted{Item: it, Action: plan.ActionRecycle})
	}
	return p
}

// recorder is a Recycler whose answer a test chooses. It logs every call into
// events, in the order things happen, and counts them.
type recorder struct {
	events *[]string
	calls  []string
	answer func(path string) (string, error)
}

func (r *recorder) Recycle(p string) (string, error) {
	r.calls = append(r.calls, p)
	if r.events != nil {
		*r.events = append(*r.events, "recycle")
	}
	return r.answer(p)
}

// countMover counts the asks of the Trash mover, which a bundle that goes
// through the Finder must never use.
type countMover struct {
	inner trash.Mover
	calls []string
}

func (m *countMover) Move(p string) (string, error) {
	m.calls = append(m.calls, p)
	return m.inner.Move(p)
}

// recycleFix is an app fixture whose bundles are owned by another user, with a
// recorder as the recycler and a counting Trash mover. The recorder moves with
// the stand-in unless a test changes its answer.
type recycleFix struct {
	*appFix
	rec    *recorder
	mover  *countMover
	events []string
}

func newRecycleFix(t *testing.T) *recycleFix {
	t.Helper()
	f := &recycleFix{appFix: newAppFix(t)}
	t.Cleanup(apps.SetUIDForTest(uint32(os.Getuid()) + 1))
	f.mover = &countMover{inner: trash.Default()}
	f.h.mover = f.mover
	f.rec = &recorder{events: &f.events, answer: trash.DefaultRecycler().Recycle}
	prev := f.h.tweak
	f.h.tweak = func(d *Deps) {
		prev(d)
		d.Recycler = f.rec
		inspect, inside, owners := d.InspectBundle, d.RunningInside, d.Owners
		d.InspectBundle = func(p string) (apps.BundleFacts, error) {
			f.events = append(f.events, "inspect")
			return inspect(p)
		}
		d.RunningInside = func(dir string) (string, bool, error) {
			f.events = append(f.events, "inside")
			return inside(dir)
		}
		d.Owners = func(o []string) (bool, string, error) {
			f.events = append(f.events, "owners")
			return owners(o)
		}
	}
	return f
}

func (f *recycleFix) run(dry bool, items ...scanner.Item) ([]Result, Summary) {
	f.t.Helper()
	res, sum, err := f.h.run(acceptRecycle(items...), dry)
	if err != nil {
		f.t.Fatal(err)
	}
	return res, sum
}

// neverAsked checks that nothing was handed to the system or to the Trash.
func (f *recycleFix) neverAsked() {
	f.t.Helper()
	if len(f.rec.calls) != 0 {
		f.t.Errorf("the Finder was asked: %v", f.rec.calls)
	}
	if len(f.mover.calls) != 0 {
		f.t.Errorf("the Trash mover was asked: %v", f.mover.calls)
	}
}

// The bundle goes through the recycler, once, and the Trash mover is not used.
// The moved object is the scanned one. Mutation caught: calling Trash.Move for
// ActionRecycle; asking twice.
func TestRecycleMovesTheBundleThroughTheRecycler(t *testing.T) {
	for _, where := range []string{"system", "user"} {
		t.Run(where, func(t *testing.T) {
			f := newRecycleFix(t)
			var it scanner.Item
			if where == "system" {
				it = f.sysBundle("Foo", "k1", "com.acme.foo")
			} else {
				it = f.bundle("Foo", "k1", "com.acme.foo")
			}
			res, sum := f.run(false, it)
			r := only(t, res)
			want(t, r, Trashed, "")
			if len(f.rec.calls) != 1 || f.rec.calls[0] != it.Path && !strings.HasSuffix(f.rec.calls[0], "/"+filepath.Base(it.Path)) {
				t.Errorf("recycler asked %v", f.rec.calls)
			}
			if len(f.mover.calls) != 0 {
				t.Errorf("the Trash mover was asked: %v", f.mover.calls)
			}
			if exists(it.Path) || !exists(r.TrashedTo) || !strings.HasPrefix(r.TrashedTo, f.path(".Trash")+"/") {
				t.Errorf("path %v, trashed to %q", exists(it.Path), r.TrashedTo)
			}
			if sum.Trashed != 1 || sum.Failed != 0 || sum.Skipped != 0 || r.Bytes != it.SizeOnDisk {
				t.Errorf("summary %+v bytes %d", sum, r.Bytes)
			}
			if len(f.h.logged) != 1 || f.h.logged[0].TrashedTo != r.TrashedTo {
				t.Errorf("log %+v", f.h.logged)
			}
		})
	}
}

// The request to the system comes after every look at the bundle: the owners,
// the process list, the bundle's facts. Mutation caught: moving the Recycle call
// before the rechecks.
func TestRecycleIsAskedAfterEveryRecheck(t *testing.T) {
	f := newRecycleFix(t)
	it := f.sysBundle("Foo", "k1", "com.acme.foo")
	if res, _ := f.run(false, it); only(t, res).State != Trashed {
		t.Fatalf("%+v", res)
	}
	last := -1
	for i, e := range f.events {
		if e == "recycle" {
			if last != -1 {
				t.Fatalf("asked twice: %v", f.events)
			}
			last = i
		}
	}
	if last != len(f.events)-1 {
		t.Fatalf("something came after the request: %v", f.events)
	}
	seen := map[string]bool{}
	for _, e := range f.events[:last] {
		seen[e] = true
	}
	for _, e := range []string{"owners", "inside", "inspect"} {
		if !seen[e] {
			t.Errorf("%s was not asked before the request: %v", e, f.events)
		}
	}
}

// Every check a bundle gets still stops a bundle that goes through the Finder,
// and the system is never asked. Mutation caught: an early Recycle for
// ActionRecycle that skips bundleRecheck, the owner or the running-inside
// question, the ignore list or the identity check.
func TestRecycleNeverAsksWhenARecheckFails(t *testing.T) {
	type tc struct {
		name   string
		reason string
		set    func(f *recycleFix, it *scanner.Item)
	}
	plistOf := func(f *recycleFix, it scanner.Item, id string) {
		put(f.t, filepath.Join(it.Path, "Contents", "Info.plist"), infoPlist(id))
	}
	cases := []tc{
		{"swapped for another folder", ReasonChanged, func(f *recycleFix, it *scanner.Item) {
			if err := os.RemoveAll(it.Path); err != nil {
				f.t.Fatal(err)
			}
			put(f.t, filepath.Join(it.Path, "Contents", "Info.plist"), infoPlist(it.App))
		}},
		{"link put in its place", ReasonProtected, func(f *recycleFix, it *scanner.Item) {
			if err := os.Rename(it.Path, it.Path+".old"); err != nil {
				f.t.Fatal(err)
			}
			if err := os.Symlink(it.Path+".old", it.Path); err != nil {
				f.t.Fatal(err)
			}
		}},
		{"gone", ReasonProtected, func(f *recycleFix, it *scanner.Item) {
			if err := os.RemoveAll(it.Path); err != nil {
				f.t.Fatal(err)
			}
		}},
		{"another id", ReasonChanged, func(f *recycleFix, it *scanner.Item) { plistOf(f, *it, "com.other.id") }},
		{"Apple id", ReasonProtected, func(f *recycleFix, it *scanner.Item) {
			plistOf(f, *it, "com.apple.Notes")
			it.App = "com.apple.Notes"
		}},
		{"a launch daemon appears", ReasonNeedsAdmin, func(f *recycleFix, it *scanner.Item) {
			put(f.t, filepath.Join(it.Path, "Contents", "Library", "LaunchDaemons", "d.plist"), "x")
		}},
		{"a privileged helper appears", ReasonNeedsAdmin, func(f *recycleFix, it *scanner.Item) {
			put(f.t, filepath.Join(it.Path, "Contents", "Library", "LaunchServices", "h"), "x")
		}},
		{"a system extension appears (ownership still comes first)", ReasonNeedsAdmin, func(f *recycleFix, it *scanner.Item) {
			if err := os.MkdirAll(filepath.Join(it.Path, "Contents", "Library", "SystemExtensions", "x.systemextension"), 0o755); err != nil {
				f.t.Fatal(err)
			}
		}},
		{"other device", ReasonNeedsAdmin, func(f *recycleFix, it *scanner.Item) {
			// Owned by another user as well: ownership comes first, as today.
			f.h.tweak = wrapTweak(f.h.tweak, func(d *Deps) {
				d.InspectBundle = func(p string) (apps.BundleFacts, error) {
					x, err := apps.InspectBundle(p)
					x.ParentDev++
					return x, err
				}
			})
		}},
		{"the app starts", ReasonOwnerRunning, func(f *recycleFix, it *scanner.Item) {
			f.inside = func(dir string) (string, bool, error) {
				return "Foo", dir == it.Path || strings.HasSuffix(dir, "/"+filepath.Base(it.Path)), nil
			}
		}},
		{"the process list is unreadable", ReasonOwnerUnknown, func(f *recycleFix, it *scanner.Item) {
			f.inside = func(string) (string, bool, error) { return "", false, os.ErrPermission }
		}},
		{"owner by id runs", ReasonOwnerRunning, func(f *recycleFix, it *scanner.Item) { f.h.ownerRun[it.App] = true }},
		{"on the ignore list now", ReasonIgnored, func(f *recycleFix, it *scanner.Item) { f.h.ignored = []string{it.Path} }},
		{"cannot be inspected", ReasonBundleUnknown, func(f *recycleFix, it *scanner.Item) {
			f.h.tweak = wrapTweak(f.h.tweak, func(d *Deps) {
				d.InspectBundle = func(string) (apps.BundleFacts, error) { return apps.BundleFacts{}, os.ErrPermission }
			})
		}},
		{"holds the engine", ReasonProtected, func(f *recycleFix, it *scanner.Item) {
			exe := filepath.Join(it.Path, "Contents", "MacOS", "preen")
			f.h.tweak = wrapTweak(f.h.tweak, func(d *Deps) { d.EngineExe = func() (string, error) { return exe, nil } })
		}},
		{"no longer needs the Finder", ReasonChanged, func(f *recycleFix, it *scanner.Item) {
			// The owner is the person again: a plain move would do, which is not
			// what the person said yes to.
			f.t.Cleanup(apps.SetUIDForTest(uint32(os.Getuid())))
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
					f := newRecycleFix(t)
					var it scanner.Item
					if where == "system" {
						it = f.sysBundle("Foo", "k1", "com.acme.foo")
					} else {
						it = f.bundle("Foo", "k1", "com.acme.foo")
					}
					c.set(f, &it)
					h, s := f.both()
					res, _ := f.run(dry, it)
					want(t, only(t, res), Skipped, c.reason)
					f.neverAsked()
					f.sameBoth(h, s)
				})
			}
		}
	}
}

// A bundle the plan sent to the Trash that now needs the Finder is not moved by
// either way: it is skipped as needs-admin. Mutation caught: dropping the
// "viaFinder && action is not recycle" case of bundleRecheck.
func TestPlanTrashButNowNeedsTheFinderIsSkipped(t *testing.T) {
	f := newRecycleFix(t)
	it := f.sysBundle("Foo", "k1", "com.acme.foo")
	h, s := f.both()
	res, _, err := f.h.run(accept(it), false)
	if err != nil {
		t.Fatal(err)
	}
	want(t, only(t, res), Skipped, ReasonNeedsAdmin)
	f.neverAsked()
	f.sameBoth(h, s)
}

// A system that says "done" while the bundle is still in its place is a
// failure. Mutation caught: dropping the "gone from its place" check.
func TestRecycleSuccessWithTheBundleInPlaceIsAFailure(t *testing.T) {
	f := newRecycleFix(t)
	it := f.sysBundle("Foo", "k1", "com.acme.foo")
	f.rec.answer = func(string) (string, error) { return f.path(".Trash/Foo.app"), nil }
	res, sum := f.run(false, it)
	r := only(t, res)
	want(t, r, Failed, ReasonRecycleFailed)
	if !strings.Contains(r.Detail, "still in its place") || sum.Failed != 1 || sum.Trashed != 0 || r.Bytes != 0 {
		t.Errorf("%+v %+v", r, sum)
	}
	if !exists(it.Path) {
		t.Error("the bundle is gone")
	}
}

// What the system reports in the Trash must be the scanned object: another
// object there, or a place with nothing at it, fails the item and names the
// place. Mutation caught: dropping the identity check of the place.
func TestRecycleSuccessWithAnotherObjectInTheTrashIsAFailure(t *testing.T) {
	cases := map[string]func(f *recycleFix, it scanner.Item) func(string) (string, error){
		"another object at the place": func(f *recycleFix, it scanner.Item) func(string) (string, error) {
			return func(p string) (string, error) {
				to := f.path(".Trash/Foo.app")
				if err := os.MkdirAll(f.path(".Trash"), 0o700); err != nil {
					return "", err
				}
				if err := os.Rename(p, f.path(".Trash/Foo.app.real")); err != nil {
					return "", err
				}
				put(f.t, filepath.Join(to, "Contents", "Info.plist"), "another")
				return to, nil
			}
		},
		"a place that is not there": func(f *recycleFix, it scanner.Item) func(string) (string, error) {
			return func(p string) (string, error) {
				if err := os.MkdirAll(f.path(".Trash"), 0o700); err != nil {
					return "", err
				}
				if err := os.Rename(p, f.path(".Trash/Foo.app")); err != nil {
					return "", err
				}
				return f.path(".Trash/Elsewhere.app"), nil
			}
		},
	}
	for name, mk := range cases {
		t.Run(name, func(t *testing.T) {
			f := newRecycleFix(t)
			it := f.sysBundle("Foo", "k1", "com.acme.foo")
			f.rec.answer = mk(f, it)
			res, sum := f.run(false, it)
			r := only(t, res)
			want(t, r, Failed, ReasonChangedDuringTrash)
			if sum.Failed != 1 || sum.Trashed != 0 || r.Bytes != 0 {
				t.Errorf("%+v %+v", r, sum)
			}
			if r.TrashedTo == "" {
				t.Errorf("the place is not named: %+v", r)
			}
		})
	}
}

// A refusal, a cancelled dialog and a timeout end as recycle-failed with the
// system's message, move nothing, and never fall back to the Trash mover. Run
// through the stand-in recycler of package trash. Mutation caught: a fallback
// to Trash.Move after an error; dropping the message.
func TestRecycleFailureAndTimeoutAreFailedAndNothingElseIsTried(t *testing.T) {
	cases := []struct {
		name   string
		mode   trash.RecycleMode
		msg    string
		detail string
	}{
		{"refused", trash.RecycleFail, "The operation was cancelled.", "The operation was cancelled."},
		{"timeout", trash.RecycleTimeout, "", trash.ErrRecycleTimeout.Error()},
	}
	for _, c := range cases {
		for _, where := range []string{"system", "user"} {
			t.Run(c.name+"/"+where, func(t *testing.T) {
				f := newRecycleFix(t)
				defer trash.SetRecycleForTest(c.mode, c.msg)()
				f.rec.answer = trash.DefaultRecycler().Recycle
				var it scanner.Item
				if where == "system" {
					it = f.sysBundle("Foo", "k1", "com.acme.foo")
				} else {
					it = f.bundle("Foo", "k1", "com.acme.foo")
				}
				h, s := f.both()
				res, sum := f.run(false, it)
				r := only(t, res)
				want(t, r, Failed, ReasonRecycleFailed)
				if r.Detail != c.detail || r.TrashedTo != "" || r.Bytes != 0 {
					t.Errorf("%+v", r)
				}
				if len(f.rec.calls) != 1 || len(f.mover.calls) != 0 {
					t.Errorf("recycler %v, mover %v", f.rec.calls, f.mover.calls)
				}
				if got := trash.RecycledForTest(); len(got) != 1 {
					t.Errorf("the stand-in was asked %v", got)
				}
				if sum.Failed != 1 || sum.Trashed != 0 {
					t.Errorf("summary %+v", sum)
				}
				f.sameBoth(h, s)
				if len(f.h.logged) != 1 || f.h.logged[0].Reason != ReasonRecycleFailed || f.h.logged[0].Detail != c.detail {
					t.Errorf("log %+v", f.h.logged)
				}
			})
		}
	}
}

// With no recycler wired, the item fails closed.
func TestRecycleWithNoRecyclerFails(t *testing.T) {
	f := newRecycleFix(t)
	f.h.tweak = wrapTweak(f.h.tweak, func(d *Deps) { d.Recycler = nil })
	it := f.sysBundle("Foo", "k1", "com.acme.foo")
	h, s := f.both()
	res, _ := f.run(false, it)
	want(t, only(t, res), Failed, ReasonRecycleFailed)
	f.neverAsked()
	f.sameBoth(h, s)
}

// A dry run asks nothing of the system and says what would happen. Mutation
// caught: moving the dry-run return after the Recycle call; dropping the words.
func TestRecycleDryRunAsksNothing(t *testing.T) {
	f := newRecycleFix(t)
	s1 := f.sysBundle("Sys", "ks", "com.acme.sys")
	u1 := f.bundle("Usr", "ku", "com.acme.usr")
	h, s := f.both()
	res, sum := f.run(true, s1, u1)
	for _, r := range res {
		want(t, r, Trashed, "")
		if !r.DryRun || r.Detail != DetailRecycleDryRun || r.TrashedTo != "" {
			t.Errorf("%+v", r)
		}
	}
	if !strings.Contains(DetailRecycleDryRun, "would be moved by macOS, which asks for an administrator password") {
		t.Errorf("the words changed: %q", DetailRecycleDryRun)
	}
	if !sum.DryRun || sum.Trashed != 2 {
		t.Errorf("summary %+v", sum)
	}
	f.neverAsked()
	f.sameBoth(h, s)
}

// The bundle goes first, through the Finder, and its parts after it (fixes 0.2.1,
// rule 10); when the Finder does not move the bundle, its parts stay and the
// Finder is asked once. Mutation caught: running the parts before the bundle;
// dropping the app-stays check for ActionRecycle.
func TestRecycleBundleFirstAndAFailedBundleKeepsTheParts(t *testing.T) {
	f := newRecycleFix(t)
	part := f.part("pa", "ka", "com.acme.a")
	b := f.sysBundle("A", "ka", "com.acme.a")
	p := &plan.Plan{ID: "p", Accepted: []plan.Accepted{
		{Item: part, Action: plan.ActionTrash}, {Item: b, Action: plan.ActionRecycle}}}
	res, _, err := f.h.run(p, false)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(ids(res), ","); got != "A,pa" {
		t.Fatalf("order %s", got)
	}
	want(t, res[0], Trashed, "")
	want(t, res[1], Trashed, "")
	if len(f.rec.calls) != 1 || len(f.mover.calls) != 1 {
		t.Errorf("recycler %v mover %v", f.rec.calls, f.mover.calls)
	}

	// The Finder does not move the bundle: the part is left alone.
	g := newRecycleFix(t)
	part = g.part("pa", "ka", "com.acme.a")
	b = g.sysBundle("A", "ka", "com.acme.a")
	g.rec.answer = func(string) (string, error) { return "", errors.New("no") }
	p = &plan.Plan{ID: "p", Accepted: []plan.Accepted{
		{Item: part, Action: plan.ActionTrash}, {Item: b, Action: plan.ActionRecycle}}}
	res, _, err = g.h.run(p, false)
	if err != nil {
		t.Fatal(err)
	}
	m := byID(res)
	want(t, m["A"], Failed, ReasonRecycleFailed)
	want(t, m["pa"], Skipped, ReasonAppStays)
	if m["pa"].Detail != DetailAppStays {
		t.Errorf("detail %q", m["pa"].Detail)
	}
	if len(g.rec.calls) != 1 || len(g.mover.calls) != 0 {
		t.Errorf("recycler %v mover %v", g.rec.calls, g.mover.calls)
	}
	if !exists(b.Path) || !exists(part.Path) {
		t.Error("something of the app moved")
	}
}

// A part that fails after the Finder moved the bundle is a leftover: the bundle
// stays in the Trash and the result names the part.
func TestRecycleAPartThatFailsAfterTheBundleMovedIsALeftover(t *testing.T) {
	f := newRecycleFix(t)
	part := f.part("pa", "ka", "com.acme.a")
	b := f.sysBundle("A", "ka", "com.acme.a")
	f.h.mover = errMover{}
	p := &plan.Plan{ID: "p", Accepted: []plan.Accepted{
		{Item: part, Action: plan.ActionTrash}, {Item: b, Action: plan.ActionRecycle}}}
	res, _, err := f.h.run(p, false)
	if err != nil {
		t.Fatal(err)
	}
	m := byID(res)
	want(t, m["A"], Trashed, "")
	want(t, m["pa"], Failed, ReasonTrashFailed)
	if exists(b.Path) || !exists(part.Path) {
		t.Error("the bundle did not move or the part did")
	}
}

// No other kind of item can be sent to macOS, whatever the plan says: it fails
// as policy and nothing is asked. A cache item (outside the applications
// module) is stopped by the guard at the top of item alone, so removing that
// guard fails the "cache" case. A part, a leftover and the malformed bundles are
// stopped by that guard and again by plan.AppPolicy, so each of those two
// alone keeps them out.
func TestOnlyABundleCanBeSentToTheFinder(t *testing.T) {
	f := newRecycleFix(t)
	bundle := f.sysBundle("Foo", "k1", "com.acme.foo")
	part := f.part("pa", "k1", "com.acme.foo")
	left := f.leftover("com.gone.app", "com.gone.app")
	cache := part
	cache.ID, cache.RuleID, cache.Module, cache.Part, cache.AppKey, cache.App = "cache", "t.review", "cleanup", "", "", ""
	cache.Path = f.path("Library/Caches/c1")
	put(t, filepath.Join(cache.Path, "f"), "x")
	notBundleRule := bundle
	notBundleRule.ID, notBundleRule.RuleID = "wrongRule", scanner.RulePart
	partAsBundle := part
	partAsBundle.ID, partAsBundle.Part = "partAsBundle", plan.PartBundle
	safeBundle := bundle
	safeBundle.ID, safeBundle.Risk = "safeBundle", catalogue.RiskSafe
	deleteBundle := bundle
	deleteBundle.ID, deleteBundle.Remove = "deleteBundle", catalogue.RemoveDelete
	noKey := bundle
	noKey.ID, noKey.AppKey = "noKey", ""
	h, s := f.both()
	for _, it := range []scanner.Item{part, left, cache, notBundleRule, partAsBundle, safeBundle, deleteBundle, noKey} {
		t.Run(it.ID, func(t *testing.T) {
			res, _ := f.run(false, it)
			want(t, only(t, res), Failed, ReasonPolicy)
		})
	}
	f.neverAsked()
	f.sameBoth(h, s)
}

// root: no bundle is moved by a process that runs as root, with either action,
// and no part or other item is affected. Mutation caught: removing the root
// guard in item; applying it to the Recycle action only.
func TestNoBundleIsMovedByRoot(t *testing.T) {
	for _, act := range []plan.Action{plan.ActionTrash, plan.ActionRecycle} {
		t.Run(string(act), func(t *testing.T) {
			f := newRecycleFix(t)
			f.h.tweak = wrapTweak(f.h.tweak, func(d *Deps) { d.IsRoot = func() bool { return true } })
			it := f.sysBundle("Foo", "k1", "com.acme.foo")
			part := f.part("pa", "k2", "com.acme.other")
			h, s := f.both()
			p := &plan.Plan{ID: "p", Accepted: []plan.Accepted{{Item: it, Action: act}}}
			res, _, err := f.h.run(p, false)
			if err != nil {
				t.Fatal(err)
			}
			r := only(t, res)
			want(t, r, Failed, ReasonPolicy)
			if r.Detail != "an app is never moved by root; run preen as yourself" {
				t.Errorf("detail %q", r.Detail)
			}
			f.neverAsked()
			f.sameBoth(h, s)
			// A part is not a bundle: root does not stop it here.
			res, _, err = f.h.run(accept(part), false)
			if err != nil {
				t.Fatal(err)
			}
			want(t, only(t, res), Trashed, "")
		})
	}
}

// F3: after an error the executor looks whether the bundle is still in its
// place. Gone is a failure that says where to look; still there stays
// recycle-failed. Mutation caught: returning at the error without looking.
func TestRecycleLooksAfterAnError(t *testing.T) {
	cases := []struct {
		name   string
		mode   trash.RecycleMode
		reason string
		detail string
	}{
		{"error after the move", trash.RecycleMoveThenFail, ReasonChangedDuringTrash, "look there. macOS said: it broke"},
		{"late answer after the move", trash.RecycleMoveThenTimeout, ReasonChangedDuringTrash, trash.ErrRecycleTimeout.Error()},
		{"answer with no place after the move", trash.RecycleMoveNoPlace, ReasonChangedDuringTrash, trash.ErrRecycleNoPlace.Error()},
		{"error with no move", trash.RecycleFail, ReasonRecycleFailed, "it broke"},
		{"timeout with no move", trash.RecycleTimeout, ReasonRecycleFailed, trash.ErrRecycleTimeout.Error()},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newRecycleFix(t)
			defer trash.SetRecycleForTest(c.mode, "it broke")()
			f.rec.answer = trash.DefaultRecycler().Recycle
			it := f.sysBundle("Foo", "k1", "com.acme.foo")
			res, sum := f.run(false, it)
			r := only(t, res)
			want(t, r, Failed, c.reason)
			if !strings.Contains(r.Detail, c.detail) || sum.Failed != 1 || sum.Trashed != 0 || r.Bytes != 0 {
				t.Errorf("%+v %+v", r, sum)
			}
			if c.reason == ReasonChangedDuringTrash && (exists(it.Path) || !strings.Contains(r.Detail, "left its place")) {
				t.Errorf("gone case: %+v", r)
			}
			if c.reason == ReasonRecycleFailed && !exists(it.Path) {
				t.Error("the bundle left its place")
			}
		})
	}
	t.Run("error after the move, with a place that holds the scanned object", func(t *testing.T) {
		f := newRecycleFix(t)
		it := f.sysBundle("Foo", "k1", "com.acme.foo")
		f.rec.answer = func(p string) (string, error) {
			to, err := trash.Default().Move(p)
			if err != nil {
				return "", err
			}
			return to, errors.New("it broke")
		}
		res, sum := f.run(false, it)
		r := only(t, res)
		want(t, r, Trashed, "")
		if sum.Trashed != 1 || !exists(r.TrashedTo) {
			t.Errorf("%+v %+v", r, sum)
		}
	})
}

// F5: the last look. The bundle, or its folder, is swapped after every recheck
// and before the call: nothing is asked. Mutation caught: recycle() without
// reopenParent.
func TestRecycleLastLookCatchesASwap(t *testing.T) {
	t.Run("the bundle is swapped", func(t *testing.T) {
		f := newRecycleFix(t)
		it := f.sysBundle("Foo", "k1", "com.acme.foo")
		beforeTrashRecheck = func(string) {
			os.RemoveAll(it.Path)
			put(t, filepath.Join(it.Path, "Contents", "Info.plist"), infoPlist(it.App))
		}
		t.Cleanup(func() { beforeTrashRecheck = nil })
		res, _ := f.run(false, it)
		want(t, only(t, res), Skipped, ReasonChanged)
		f.neverAsked()
		if !exists(it.Path) {
			t.Error("the replacement was moved")
		}
	})
	t.Run("the folder is swapped for a link", func(t *testing.T) {
		f := newRecycleFix(t)
		it := f.sysBundle("Foo", "k1", "com.acme.foo")
		dir := filepath.Dir(it.Path)
		other := filepath.Join(f.sysRoot(), "Other")
		put(t, filepath.Join(other, "Foo.app", "Contents", "Info.plist"), infoPlist(it.App))
		beforeTrashRecheck = func(string) {
			os.Rename(dir, dir+".moved")
			os.Symlink(other, dir)
		}
		t.Cleanup(func() { beforeTrashRecheck = nil })
		res, _ := f.run(false, it)
		want(t, only(t, res), Skipped, ReasonChanged)
		f.neverAsked()
		if !exists(filepath.Join(other, "Foo.app")) || !exists(dir+".moved") {
			t.Error("a bundle was moved")
		}
	})
}

// F9: the recycler is handed a clean app bundle path and nothing else.
func TestRecyclerIsHandedTheBundlePath(t *testing.T) {
	f := newRecycleFix(t)
	it := f.sysBundle("Foo", "k1", "com.acme.foo")
	f.run(false, it)
	if len(f.rec.calls) != 1 || !strings.HasSuffix(f.rec.calls[0], ".app") {
		t.Errorf("asked %v", f.rec.calls)
	}
}
