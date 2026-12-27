//go:build preentest

package executor

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/apps"
	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/fsx"
	"github.com/iRavenIO/preen/core/plan"
	"github.com/iRavenIO/preen/core/records"
	"github.com/iRavenIO/preen/core/scanner"
	"github.com/iRavenIO/preen/core/trash"
)

// pf is an appFix whose executor knows the permanent choice: not root, a
// catalogue entry t.review that carries the flag, no app installed, and a
// trash mover that fails the test if it is ever called.
type pf struct {
	*appFix
	root      bool
	installed func(id string) (bool, error)
	asked     []string // ids asked of InstalledNow
}

func newPF(t *testing.T) *pf {
	f := &pf{appFix: newAppFix(t)}
	f.installed = func(string) (bool, error) { return false, nil }
	f.h.mover = failingMover{t}
	inner := f.h.tweak
	c := cat(t)
	f.h.tweak = func(d *Deps) {
		inner(d)
		d.IsRoot = func() bool { return f.root }
		d.Entry = func(id string) (catalogue.Entry, bool) {
			e, ok := c.Entry(id)
			if ok && id == "t.review" {
				e.CanDeletePermanently = true
			}
			return e, ok
		}
		d.InstalledNow = func(id string) (bool, error) {
			f.asked = append(f.asked, id)
			return f.installed(id)
		}
	}
	return f
}

func acc(it scanner.Item, act plan.Action) plan.Accepted { return plan.Accepted{Item: it, Action: act} }

func perm(it scanner.Item) plan.Accepted { return acc(it, plan.ActionDeletePermanently) }

func (f *pf) runPlan(dry bool, removal plan.Removal, a ...plan.Accepted) ([]Result, Summary, error) {
	f.t.Helper()
	p := &plan.Plan{ID: "plan-1", Removal: removal, Accepted: a}
	return f.h.run(p, dry)
}

func (f *pf) mustRun(dry bool, a ...plan.Accepted) ([]Result, Summary) {
	f.t.Helper()
	res, sum, err := f.runPlan(dry, plan.RemovalDeletePermanently, a...)
	if err != nil {
		f.t.Fatal(err)
	}
	return res, sum
}

// reviewItem makes an item of the flagged rule t.review in Downloads.
func (f *pf) reviewItem(name string) scanner.Item {
	put(f.t, filepath.Join(f.home, "Downloads", name, "f"), name)
	return scanAll(f.t, f.home)["Downloads/"+name]
}

// A flagged review item is deleted through the handle: a link inside goes as a
// link and its target stays, the asked line comes first, the result and the
// summary say permanent.
func TestPermanentDeleteOfAFlaggedItem(t *testing.T) {
	f := newPF(t)
	it := f.reviewItem("old-installer")
	put(t, filepath.Join(f.home, "keep", "precious"), "p")
	if err := os.Symlink(filepath.Join(f.home, "keep"), filepath.Join(it.Path, "ln")); err != nil {
		t.Fatal(err)
	}
	factsNow(t, &it)
	// The link was made after the scan, so the folder's identity is unchanged.
	res, sum := f.mustRun(false, perm(it))
	r := only(t, res)
	want(t, r, Deleted, "")
	if r.Action != plan.ActionDeletePermanently || r.Bytes == 0 {
		t.Errorf("result %+v", r)
	}
	if exists(it.Path) || !exists(filepath.Join(f.home, "keep", "precious")) {
		t.Error("the item must be gone and the link's target kept")
	}
	if sum.Deleted != 1 || sum.DeletedPermanently != 1 || sum.DeletedPermanentlyBytes != r.Bytes || sum.FreedBytes != r.Bytes {
		t.Errorf("summary %+v", sum)
	}
	if len(f.h.logged) != 2 || f.h.logged[0].State != records.Asked || f.h.logged[0].Action != "delete-permanently" ||
		f.h.logged[1].State != records.Deleted {
		t.Errorf("log %+v", f.h.logged)
	}
}

func TestPermanentDryRunDeletesNothingAndSaysSo(t *testing.T) {
	f := newPF(t)
	it := f.reviewItem("x")
	before := snap(t, f.home, true)
	res, sum := f.mustRun(true, perm(it))
	r := only(t, res)
	want(t, r, Deleted, "")
	if !r.DryRun || r.Detail != DetailPermanentDryRun || r.Action != plan.ActionDeletePermanently {
		t.Errorf("result %+v", r)
	}
	assertSame(t, before, snap(t, f.home, true))
	if len(f.h.logged) != 1 || f.h.logged[0].State == records.Asked || !sum.DryRun || sum.DeletedPermanently != 1 {
		t.Errorf("log %+v summary %+v", f.h.logged, sum)
	}
}

// The plan may have been altered: a permanent action fails as policy, and
// nothing is deleted or moved, in every case below.
func TestPermanentActionOnAnythingNotAllowedFailsAsPolicy(t *testing.T) {
	f := newPF(t)
	flagged := f.reviewItem("flagged")
	never := f.reviewItem("never")
	never.Risk = catalogue.RiskNeverAuto
	safe := f.reviewItem("safe")
	safe.Risk = catalogue.RiskSafe
	unflagged := f.reviewItem("unflagged")
	unflagged.RuleID = "t.never" // an entry without the flag
	byDelete := f.reviewItem("bydelete")
	byDelete.Remove = catalogue.RemoveDelete
	nameMatch := f.part("name-part", "k1", "com.acme.foo")
	nameMatch.Match = "name"
	shared := f.shared("shared-part", "com.acme.foo", "k1", "k2")
	holds := f.part("holds-part", "k1", "com.acme.foo")
	holds.Holds = "documents"
	launch := f.part("launch-part", "k1", "com.acme.foo")
	launch.Part = "launch-agent"
	cmd := f.reviewItem("cmd")
	cmd.Remove = catalogue.RemoveCommand
	before := snap(t, f.home, true)

	var all []plan.Accepted
	for _, it := range []scanner.Item{never, safe, unflagged, byDelete, nameMatch, shared, holds, launch, cmd} {
		all = append(all, perm(it))
	}
	res, _ := f.mustRun(false, all...)
	for _, r := range res {
		want(t, r, Failed, ReasonPolicy)
	}
	assertSame(t, before, snap(t, f.home, true))

	// The same flagged item on a plan that was not made for it.
	res, _, err := f.runPlan(false, plan.RemovalTrash, perm(flagged))
	if err != nil {
		t.Fatal(err)
	}
	want(t, only(t, res), Failed, ReasonPolicy)
	res, _, err = f.runPlan(false, "", perm(flagged))
	if err != nil {
		t.Fatal(err)
	}
	want(t, only(t, res), Failed, ReasonPolicy)
	if !exists(flagged.Path) {
		t.Error("deleted on a plan that was not permanent")
	}

	// And never as root.
	f.root = true
	res, _ = f.mustRun(false, perm(flagged))
	want(t, only(t, res), Failed, ReasonPolicy)
	if !exists(flagged.Path) {
		t.Error("deleted as root")
	}
}

// A system file and a Finder bundle are never deleted, whatever the plan says.
func TestPermanentNeverForASystemFileOrAFinderBundle(t *testing.T) {
	f := newPF(t)
	sys := f.part("sysfile", "k1", "com.acme.foo")
	sys.Part = plan.PartSystem
	res, _ := f.mustRun(false, perm(sys))
	if r := only(t, res); r.State == Deleted || !exists(sys.Path) {
		t.Errorf("system file: %+v", r)
	}
	b := f.sysBundle("Foo", "k1", "com.acme.foo")
	res, _ = f.mustRun(false, acc(b, plan.ActionRecycle))
	if r := only(t, res); r.State == Deleted || !exists(b.Path) {
		t.Errorf("recycle bundle: %+v", r)
	}
}

// The bundle goes first and, once it has, so do the parts of its app.
func TestPermanentUninstallBundleFirstThenParts(t *testing.T) {
	f := newPF(t)
	b := f.sysBundle("Foo", "k1", "com.acme.foo")
	p1 := f.part("com.acme.foo", "k1", "com.acme.foo")
	p2 := f.part("foo-cache", "k1", "com.acme.foo")
	other := f.part("other-app", "k2", "com.acme.other")
	res, sum := f.mustRun(false, perm(b), perm(p1), perm(p2), perm(other))
	for _, r := range res {
		want(t, r, Deleted, "")
	}
	for _, it := range []scanner.Item{b, p1, p2, other} {
		if exists(it.Path) {
			t.Errorf("%s remains", it.Path)
		}
	}
	if sum.DeletedPermanently != 4 || sum.Failed != 0 || sum.Skipped != 0 {
		t.Errorf("summary %+v", sum)
	}
	if res[0].ItemID != "Foo" {
		t.Errorf("the bundle was not first: %v", res[0].ItemID)
	}
}

// A bundle that does not go leaves every item of its app alone: the permanent
// parts and the Trash parts are skipped as app-stays, with DetailAppStays as
// the detail. Another app is not affected.
func TestPermanentBundleThatDoesNotGoKeepsAllOfItsApp(t *testing.T) {
	cases := map[string]struct {
		prep   func(f *pf, b scanner.Item)
		reason string
	}{
		"not removable": {func(f *pf, b scanner.Item) {
			checkRemovable = func(context.Context, *fsx.Dir, string, scanner.Item) error {
				return errors.New("an entry is immutable")
			}
		}, ReasonNotRemovable},
		"now needs the Finder": {func(f *pf, b scanner.Item) {
			f.t.Cleanup(apps.SetUIDForTest(uint32(os.Getuid()) + 1))
		}, ReasonNeedsAdmin},
		"id changed": {func(f *pf, b scanner.Item) {
			put(f.t, filepath.Join(b.Path, "Contents", "Info.plist"), infoPlist("com.other.id"))
		}, ReasonChanged},
		"owner runs": {func(f *pf, b scanner.Item) {
			f.h.ownerRun["com.acme.foo"] = true
		}, ReasonOwnerRunning},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			real := checkRemovable
			t.Cleanup(func() { checkRemovable = real })
			f := newPF(t)
			b := f.sysBundle("Foo", "k1", "com.acme.foo")
			pp := f.part("foo-data", "k1", "com.acme.foo")
			tp := f.part("foo-trash", "k1", "com.acme.foo")
			other := f.part("other-app", "k2", "com.acme.other")
			c.prep(f, b)
			sysBefore := snap(t, f.sysRoot(), true)
			res, _ := f.mustRun(false, perm(b), perm(pp), acc(tp, plan.ActionTrash), perm(other))
			m := byID(res)
			want(t, m["Foo"], Skipped, c.reason)
			for _, id := range []string{"foo-data", "foo-trash"} {
				want(t, m[id], Skipped, ReasonAppStays)
				if m[id].Detail != DetailAppStays {
					t.Errorf("%s detail %q", id, m[id].Detail)
				}
			}
			// Another app is not touched by this one's failure.
			want(t, m["other-app"], Deleted, "")
			if !exists(b.Path) || !exists(pp.Path) || !exists(tp.Path) {
				t.Error("something of the app was removed")
			}
			assertSame(t, sysBefore, snap(t, f.sysRoot(), true))
		})
	}
}

// A permanent bundle runs first even when the plan lists it last, so a part
// never goes before its bundle has.
func TestPermanentBundleRunsFirstWhateverTheListedOrder(t *testing.T) {
	f := newPF(t)
	b := f.sysBundle("Foo", "k1", "com.acme.foo")
	p := f.part("foo-data", "k1", "com.acme.foo")
	res, _ := f.mustRun(false, perm(p), perm(b))
	if res[0].ItemID != "Foo" || res[1].ItemID != "foo-data" {
		t.Errorf("order %v %v", res[0].ItemID, res[1].ItemID)
	}
	want(t, res[0], Deleted, "")
	want(t, res[1], Deleted, "")
}

// A shared part of an app whose bundle did not go is skipped too.
func TestPermanentSharedPartWaitsForEveryBundle(t *testing.T) {
	f := newPF(t)
	b := f.sysBundle("Foo", "k1", "com.acme.foo")
	checkReal := checkRemovable
	checkRemovable = func(context.Context, *fsx.Dir, string, scanner.Item) error { return errors.New("no") }
	t.Cleanup(func() { checkRemovable = checkReal })
	sh := f.shared("shared", "com.acme.foo", "k1", "k2")
	res, _ := f.mustRun(false, perm(b), acc(sh, plan.ActionTrash))
	want(t, byID(res)["shared"], Skipped, ReasonAppStays)
	if !exists(sh.Path) {
		t.Error("removed")
	}
}

// A dry run does the walk and the bundle checks, and says what would happen.
func TestPermanentDryRunOfAnUninstallDoesEveryCheck(t *testing.T) {
	f := newPF(t)
	b := f.sysBundle("Foo", "k1", "com.acme.foo")
	p := f.part("foo-data", "k1", "com.acme.foo")
	h, s := f.both()
	res, sum := f.mustRun(true, perm(b), perm(p))
	for _, r := range res {
		want(t, r, Deleted, "")
		if r.Detail != DetailPermanentDryRun {
			t.Errorf("%s detail %q", r.ItemID, r.Detail)
		}
	}
	f.sameBoth(h, s)
	if sum.DeletedPermanently != 2 {
		t.Errorf("summary %+v", sum)
	}
	// With a bundle that would not go, the dry run says so and skips its app.
	real := checkRemovable
	checkRemovable = func(context.Context, *fsx.Dir, string, scanner.Item) error { return errors.New("no") }
	t.Cleanup(func() { checkRemovable = real })
	res, _ = f.mustRun(true, perm(b), perm(p))
	want(t, byID(res)["Foo"], Skipped, ReasonNotRemovable)
	want(t, byID(res)["foo-data"], Skipped, ReasonAppStays)
}

// The real walk, nothing replaced: a bundle with a locked file inside is not
// removable, and nothing of it or its app is touched.
func TestPermanentRealWalkStopsALockedBundle(t *testing.T) {
	f := newPF(t)
	b := f.sysBundle("Foo", "k1", "com.acme.foo")
	p := f.part("foo-data", "k1", "com.acme.foo")
	locked := filepath.Join(b.Path, "Contents", "locked")
	put(t, locked, "x")
	if err := chflagsImmutable(locked); err != nil {
		t.Skipf("cannot set a flag here: %v", err)
	}
	t.Cleanup(func() { chflagsClear(locked) })
	res, _ := f.mustRun(false, perm(b), perm(p))
	want(t, byID(res)["Foo"], Skipped, ReasonNotRemovable)
	want(t, byID(res)["foo-data"], Skipped, ReasonAppStays)
	if !exists(b.Path) || !exists(p.Path) {
		t.Error("removed")
	}
}

// A folder that cannot be emptied (a locked file stays) ends failed
// and incomplete, with what is left and the cause; what was deleted stays
// deleted, and nothing is moved to the Trash.
func TestPermanentIncompleteDeleteIsFailedWithWhatIsLeft(t *testing.T) {
	f := newPF(t)
	it := f.reviewItem("half")
	locked := filepath.Join(it.Path, "locked")
	put(t, locked, "x")
	put(t, filepath.Join(it.Path, "sub", "y"), "y")
	lock(t, locked)
	factsNow(t, &it)
	res, sum := f.mustRun(false, perm(it))
	r := only(t, res)
	want(t, r, Failed, ReasonIncomplete)
	for _, w := range []string{"cannot be put back", "2 entries are left", it.Path} {
		if !strings.Contains(r.Detail, w) {
			t.Errorf("detail %q lacks %q", r.Detail, w)
		}
	}
	if r.Bytes == 0 || sum.Failed != 1 || sum.Deleted != 0 {
		t.Errorf("result %+v summary %+v", r, sum)
	}
	if !exists(locked) || exists(filepath.Join(it.Path, "sub")) {
		t.Error("what was left or deleted is not as said")
	}
	// The asked line is there and the outcome follows it.
	if len(f.h.logged) != 2 || f.h.logged[0].State != records.Asked || f.h.logged[1].State != records.Failed {
		t.Errorf("log %+v", f.h.logged)
	}
}

// A bundle that is partly deleted says the app is damaged, and its app's parts
// are skipped.
func TestPermanentPartlyDeletedBundleIsDamagedAndItsPartsStay(t *testing.T) {
	f := newPF(t)
	b := f.sysBundle("Foo", "k1", "com.acme.foo")
	p := f.part("foo-data", "k1", "com.acme.foo")
	locked := filepath.Join(b.Path, "Contents", "locked")
	put(t, locked, "x")
	lock(t, locked)
	factsNow(t, &b)
	real := checkRemovable
	checkRemovable = func(context.Context, *fsx.Dir, string, scanner.Item) error { return nil }
	t.Cleanup(func() { checkRemovable = real })
	res, _ := f.mustRun(false, perm(b), perm(p))
	m := byID(res)
	want(t, m["Foo"], Failed, ReasonIncomplete)
	if !strings.Contains(m["Foo"].Detail, DetailBundleDamaged) || !strings.Contains(m["Foo"].Detail, "cannot be put back") {
		t.Errorf("detail %q", m["Foo"].Detail)
	}
	want(t, m["foo-data"], Skipped, ReasonAppStays)
	if !exists(p.Path) {
		t.Error("the part was deleted")
	}
}

// The asked line cannot be written: nothing is deleted and the run stops.
func TestPermanentFailingAskedWriteDeletesNothing(t *testing.T) {
	f := newPF(t)
	it := f.reviewItem("x")
	f.h.logErr = func(int) error { return errors.New("disk full") }
	res, _, err := f.runPlan(false, plan.RemovalDeletePermanently, perm(it))
	if err == nil {
		t.Fatal("no error")
	}
	want(t, only(t, res), Skipped, ReasonLogFailed)
	if !exists(it.Path) {
		t.Error("deleted without an asked line")
	}
}

// A leftover is asked about every id the scan tied it to; an app installed since
// the scan keeps its data.
func TestPermanentLeftoverIsAskedAboutEveryId(t *testing.T) {
	setup := func(t *testing.T) (*pf, scanner.Item) {
		f := newPF(t)
		l := f.leftover("com.gone.app", "com.gone.app")
		l.Part = "container"
		put(t, filepath.Join(l.Path, ".com.apple.containermanagerd.metadata.plist"),
			`<?xml version="1.0" encoding="UTF-8"?><plist version="1.0"><dict><key>MCMMetadataIdentifier</key><string>com.other.meta</string></dict></plist>`)
		factsNow(t, &l)
		return f, l
	}
	t.Run("clear: both ids are asked of both seams, then it goes", func(t *testing.T) {
		f, l := setup(t)
		res, _ := f.mustRun(false, perm(l))
		want(t, only(t, res), Deleted, "")
		if got := strings.Join(f.knownCalls, ","); got != "com.gone.app,com.other.meta,com.gone.app" {
			// once per id by the leftover re-check, then once by the plain recheck
			t.Errorf("AppKnown asked %v", f.knownCalls)
		}
		if got := strings.Join(f.asked, ","); got != "com.gone.app,com.other.meta" {
			t.Errorf("InstalledNow asked %v", f.asked)
		}
		if exists(l.Path) {
			t.Error("not deleted")
		}
	})
	for name, set := range map[string]func(f *pf) (reason string){
		"the container's metadata id is installed": func(f *pf) string {
			f.known = func(id string) (bool, error) { return id == "com.other.meta", nil }
			return ReasonAppInstalled
		},
		"the name's id is a leading part of an installed id": func(f *pf) string {
			f.installed = func(id string) (bool, error) { return id == "com.gone.app", nil }
			return ReasonAppInstalled
		},
		"the metadata id is a leading part of an installed id": func(f *pf) string {
			f.installed = func(id string) (bool, error) { return id == "com.other.meta", nil }
			return ReasonAppInstalled
		},
		"the index cannot be asked": func(f *pf) string {
			f.installed = func(string) (bool, error) { return false, errors.New("index incomplete") }
			return ReasonAppUnknown
		},
		"Launch Services cannot be asked for the metadata id": func(f *pf) string {
			f.known = func(id string) (bool, error) {
				if id == "com.other.meta" {
					return false, errors.New("boom")
				}
				return false, nil
			}
			return ReasonAppUnknown
		},
	} {
		t.Run(name, func(t *testing.T) {
			f, l := setup(t)
			reason := set(f)
			res, _ := f.mustRun(false, perm(l))
			want(t, only(t, res), Skipped, reason)
			if !exists(l.Path) {
				t.Error("deleted")
			}
		})
	}
	t.Run("an unreadable container metadata skips", func(t *testing.T) {
		f, l := setup(t)
		put(t, filepath.Join(l.Path, ".com.apple.containermanagerd.metadata.plist"), "not a plist")
		res, _ := f.mustRun(false, perm(l))
		want(t, only(t, res), Skipped, ReasonAppUnknown)
	})
	t.Run("without the seam the real index is asked and a missing one skips", func(t *testing.T) {
		f := newPF(t)
		l := f.leftover("com.gone.app", "com.gone.app")
		f.noKnown = true
		res, _ := f.mustRun(false, perm(l))
		want(t, only(t, res), Skipped, ReasonAppUnknown)
	})
}

// The Trash mode is what it was: the same items, the Trash action, no new line
// but the asked line of direct deletes, and the permanent code is not reached.
func TestTrashPlanOfTheSameItemsIsUnchanged(t *testing.T) {
	f := newPF(t)
	f.h.mover = trash.Default() // the mover of the fake home
	it := f.reviewItem("x")
	b := f.sysBundle("Foo", "k1", "com.acme.foo")
	p := f.part("foo-data", "k1", "com.acme.foo")
	res, sum, err := f.runPlan(false, plan.RemovalTrash, acc(p, plan.ActionTrash), acc(it, plan.ActionTrash), acc(b, plan.ActionTrash))
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range res {
		want(t, r, Trashed, "")
	}
	if sum.Trashed != 3 || sum.DeletedPermanently != 0 || sum.Deleted != 0 {
		t.Errorf("summary %+v", sum)
	}
	for _, l := range f.h.logged {
		if l.State == records.Asked {
			t.Errorf("an asked line in a Trash run: %+v", l)
		}
	}
}

// lock makes the file one that cannot be removed until the test ends.
func lock(t *testing.T, p string) {
	t.Helper()
	if err := chflagsImmutable(p); err != nil {
		t.Skipf("cannot set a flag here: %v", err)
	}
	t.Cleanup(func() { chflagsClear(p) })
}

func chflagsImmutable(p string) error { return unix.Chflags(p, unix.UF_IMMUTABLE) }
func chflagsClear(p string) error     { return unix.Chflags(p, 0) }

// events records the order of the slow questions, the log writes and the walk.
func (f *pf) record(events *[]string) {
	inner := f.h.tweak
	f.h.tweak = func(d *Deps) {
		inner(d)
		inside, inspect, log, installed := d.RunningInside, d.InspectBundle, d.Log, d.InstalledNow
		d.RunningInside = func(p string) (string, bool, error) {
			*events = append(*events, "inside")
			return inside(p)
		}
		d.InspectBundle = func(p string) (apps.BundleFacts, error) {
			*events = append(*events, "inspect")
			return inspect(p)
		}
		d.InstalledNow = func(id string) (bool, error) {
			*events = append(*events, "index")
			return installed(id)
		}
		d.Log = func(r records.Record) error {
			*events = append(*events, string(r.State))
			return log(r)
		}
	}
}

func indexOf(events []string, want string) int {
	for i, e := range events {
		if e == want {
			return i
		}
	}
	return -1
}

// The slow checks come first: the walk of a bundle and the index of a leftover
// come before "runs from inside" and the bundle re-check, so that only the asked
// line sits between those and the removal.
func TestPermanentSlowChecksComeBeforeTheFastOnes(t *testing.T) {
	var ev []string
	f := newPF(t)
	f.record(&ev)
	real := checkRemovable
	checkRemovable = func(context.Context, *fsx.Dir, string, scanner.Item) error {
		ev = append(ev, "walk")
		return nil
	}
	t.Cleanup(func() { checkRemovable = real })
	b := f.sysBundle("Foo", "k1", "com.acme.foo")
	f.mustRun(false, perm(b))
	w, in, ins, ask := indexOf(ev, "walk"), indexOf(ev, "inside"), indexOf(ev, "inspect"), indexOf(ev, "asked")
	if w < 0 || in < 0 || ins < 0 || ask < 0 || !(w < in && w < ins && ins < ask && in < ask) {
		t.Errorf("bundle order %v", ev)
	}
	if ask != len(ev)-2 || ev[len(ev)-1] != "deleted" {
		t.Errorf("something sits after the asked line: %v", ev)
	}

	ev = nil
	l := f.leftover("com.gone.app", "com.gone.app")
	f.mustRun(false, perm(l))
	ix, in, ask := indexOf(ev, "index"), indexOf(ev, "inside"), indexOf(ev, "asked")
	if ix < 0 || in < 0 || !(ix < in && in < ask) {
		t.Errorf("leftover order %v", ev)
	}
}

// With no InstalledNow seam the run builds a fresh index of the fake home.
func TestPermanentLeftoverWithTheRealIndex(t *testing.T) {
	stub := func(t *testing.T, complete bool) {
		t.Cleanup(apps.SetLaunchServicesForTest(func(id string) (bool, error) { return id == "com.apple.finder", nil }))
		t.Cleanup(apps.SetRunningIDsForTest(func() ([]string, bool, error) { return nil, complete, nil }))
	}
	noSeam := func(f *pf) {
		// The index needs both system app folders to exist.
		for _, d := range []string{"Applications", "System/Applications"} {
			if err := os.MkdirAll(filepath.Join(f.sysRoot(), d), 0o755); err != nil {
				f.t.Fatal(err)
			}
		}
		inner := f.h.tweak
		f.h.tweak = func(d *Deps) { inner(d); d.InstalledNow = nil }
	}
	t.Run("an installed app whose id the leftover's id is a prefix of", func(t *testing.T) {
		stub(t, true)
		f := newPF(t)
		noSeam(f)
		f.sysBundle("Helper", "kh", "com.gone.app.helper")
		l := f.leftover("com.gone.app", "com.gone.app")
		res, _ := f.mustRun(false, perm(l))
		want(t, only(t, res), Skipped, ReasonAppInstalled)
		if !exists(l.Path) {
			t.Error("deleted")
		}
	})
	t.Run("an installed app with the id", func(t *testing.T) {
		stub(t, true)
		f := newPF(t)
		noSeam(f)
		f.sysBundle("Same", "ks", "com.gone.app")
		l := f.leftover("com.gone.app", "com.gone.app")
		res, _ := f.mustRun(false, perm(l))
		want(t, only(t, res), Skipped, ReasonAppInstalled)
	})
	t.Run("an index that is incomplete", func(t *testing.T) {
		stub(t, false)
		f := newPF(t)
		noSeam(f)
		l := f.leftover("com.gone.app", "com.gone.app")
		res, _ := f.mustRun(false, perm(l))
		want(t, only(t, res), Skipped, ReasonAppUnknown)
		if !exists(l.Path) {
			t.Error("deleted")
		}
	})
	t.Run("nothing installed", func(t *testing.T) {
		stub(t, true)
		f := newPF(t)
		noSeam(f)
		f.sysBundle("Other", "ko", "com.other.app")
		l := f.leftover("com.gone.app", "com.gone.app")
		res, _ := f.mustRun(false, perm(l))
		want(t, only(t, res), Deleted, "")
		if exists(l.Path) {
			t.Error("not deleted")
		}
	})
}

// "Part of it was deleted" and "the app is damaged" are said only when something
// was removed; when nothing was, the detail says so.
func TestPermanentIncompleteDetailSaysWhatIsTrue(t *testing.T) {
	f := newPF(t)
	none := f.reviewItem("none")
	// Only a locked entry: nothing can be removed.
	lock(t, filepath.Join(none.Path, "f"))
	res, _ := f.mustRun(false, perm(none))
	r := only(t, res)
	want(t, r, Failed, ReasonIncomplete)
	if !strings.Contains(r.Detail, "nothing was deleted") || strings.Contains(r.Detail, "cannot be put back") ||
		strings.Contains(r.Detail, "damaged") {
		t.Errorf("detail %q", r.Detail)
	}

	// The case where something was removed says both phrases: see
	// TestPermanentIncompleteDeleteIsFailedWithWhatIsLeft and the partly deleted
	// bundle test, which also checks the damaged-app sentence.
}

// The run enforces "parts follow the bundle" itself: a part of an app whose
// bundle is in the plan on the Trash is not deleted, whatever the plan says,
// and nothing of the app is touched by it.
func TestPermanentPartOfAnAppWhoseBundleGoesToTheTrashFailsAsPolicy(t *testing.T) {
	for name, act := range map[string]plan.Action{"trash": plan.ActionTrash, "recycle": plan.ActionRecycle} {
		t.Run(name, func(t *testing.T) {
			f := newPF(t)
			b := f.sysBundle("Foo", "k1", "com.acme.foo")
			p := f.part("foo-data", "k1", "com.acme.foo")
			sh := f.shared("shared", "com.acme.foo", "k1", "k2")
			other := f.part("other-app", "k2", "com.acme.other")
			l := f.leftover("com.gone.app", "com.gone.app")
			res, _ := f.mustRun(true, acc(b, act), perm(p), perm(sh), perm(other), perm(l))
			m := byID(res)
			want(t, m["foo-data"], Failed, ReasonPolicy)
			want(t, m["shared"], Failed, ReasonPolicy)
			// Another app's part and a leftover are not tied to that bundle.
			want(t, m["other-app"], Deleted, "")
			want(t, m["com.gone.app"], Deleted, "")
			if !strings.Contains(m["foo-data"].Detail, "bundle of its app") {
				t.Errorf("detail %q", m["foo-data"].Detail)
			}
		})
	}
	// A real run: nothing of the part is removed.
	f := newPF(t)
	b := f.sysBundle("Foo", "k1", "com.acme.foo")
	p := f.part("foo-data", "k1", "com.acme.foo")
	f.h.mover = trash.Default()
	res, _ := f.mustRun(false, perm(p), acc(b, plan.ActionTrash))
	want(t, byID(res)["foo-data"], Failed, ReasonPolicy)
	if !exists(p.Path) {
		t.Error("the part was deleted")
	}
}

// What a folder gained or grew since the scan was in no size the person agreed
// to, so the folder goes to the Trash.
func TestPermanentDeleteTrashesAFolderThatChangedSinceTheScan(t *testing.T) {
	later := time.Now().Add(time.Hour)
	for name, change := range map[string]func(t *testing.T, path string){
		"a file was added": func(t *testing.T, p string) { put(t, filepath.Join(p, "new"), "new") },
		"a file grew": func(t *testing.T, p string) {
			put(t, filepath.Join(p, "f"), strings.Repeat("x", 1<<16))
		},
		"a file grew and kept its old time": func(t *testing.T, p string) {
			f := filepath.Join(p, "f")
			was, err := os.Stat(f)
			if err != nil {
				t.Fatal(err)
			}
			put(t, f, strings.Repeat("x", 1<<16))
			if err := os.Chtimes(f, was.ModTime(), was.ModTime()); err != nil {
				t.Fatal(err)
			}
		},
		"a file was written again": func(t *testing.T, p string) {
			if err := os.Chtimes(filepath.Join(p, "f"), later, later); err != nil {
				t.Fatal(err)
			}
		},
		"a protected folder appeared": func(t *testing.T, p string) {
			put(t, filepath.Join(p, "Pics.photoslibrary", "x"), "x")
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newPF(t)
			f.h.mover = trash.Default()
			it := f.reviewItem("changed")
			change(t, it.Path)
			before := snap(t, it.Path, true)
			res, sum := f.mustRun(false, perm(it))
			r := only(t, res)
			want(t, r, Trashed, ReasonChangedToTrash)
			detail := DetailChangedToTrash
			if name == "a protected folder appeared" {
				detail = DetailUnmeasuredToTrash
			}
			if r.Detail != detail || r.Action != plan.ActionTrash {
				t.Errorf("detail %q, action %q", r.Detail, r.Action)
			}
			if sum.Trashed != 1 || sum.Deleted != 0 || sum.DeletedPermanently != 0 || sum.FreedBytes != 0 ||
				sum.TrashedBytes != r.Bytes || r.Bytes == 0 {
				t.Errorf("summary %+v", sum)
			}
			assertSame(t, before, snap(t, r.TrashedTo, true))
			if exists(it.Path) {
				t.Error("still in place")
			}
			if got := f.h.outcomes(); len(got) != 1 || got[0].Reason != ReasonChangedToTrash || got[0].State != records.State(Trashed) {
				t.Errorf("log %+v", got)
			}
		})
	}
}

func TestPermanentDeleteTakesAnUnchangedFolder(t *testing.T) {
	f := newPF(t)
	it := f.reviewItem("same")
	res, _ := f.mustRun(false, perm(it))
	want(t, only(t, res), Deleted, "")
	if exists(it.Path) {
		t.Error("still there")
	}
}

// A bundle keeps no newest time from the scan, so its size is what counts. Its
// parts follow it to the Trash.
func TestPermanentDeleteTrashesABundleThatGrewAndItsParts(t *testing.T) {
	f := newPF(t)
	f.h.mover = trash.Default()
	b := f.sysBundle("Foo", "k1", "com.acme.foo")
	p := f.part("foo-data", "k1", "com.acme.foo")
	put(t, filepath.Join(b.Path, "Contents", "new"), "new")
	res, sum := f.mustRun(false, perm(b), perm(p))
	m := byID(res)
	want(t, m["Foo"], Trashed, ReasonChangedToTrash)
	want(t, m["foo-data"], Trashed, ReasonChangedToTrash)
	if m["foo-data"].Detail != DetailAppToTrash {
		t.Errorf("detail %q", m["foo-data"].Detail)
	}
	if !exists(filepath.Join(m["Foo"].TrashedTo, "Contents", "new")) || !exists(filepath.Join(m["foo-data"].TrashedTo, "f")) {
		t.Error("not in the Trash")
	}
	if sum.Trashed != 2 || sum.Deleted != 0 || sum.FreedBytes != 0 {
		t.Errorf("summary %+v", sum)
	}
}

// writesAsItQuits is what many apps do: they save into their own folder on the
// way out, after the scan.
func TestAFolderAnAppWroteToWhileItQuitGoesToTheTrash(t *testing.T) {
	f := newQFix(t)
	f.followOwners("com.acme.foo")
	f.h.mover = trash.Default()
	b, parts, qp := f.app("Foo", "k1", "com.acme.foo", "foo.data")
	b.Action, parts[0].Action = plan.ActionDeletePermanently, plan.ActionDeletePermanently
	saved := filepath.Join(parts[0].Item.Path, "state")
	f.apps.onGone = func() {
		f.running = false
		put(t, saved, "saved on the way out")
	}
	p := f.plan([]plan.QuitPlan{qp}, nil, append(parts, b)...)
	p.Removal = plan.RemovalDeletePermanently
	f.h.tweak = func(inner func(*Deps)) func(*Deps) {
		return func(d *Deps) { inner(d); d.IsRoot = func() bool { return false } }
	}(f.h.tweak)
	res, _ := f.mustRun(false, p)
	m := byID(res)
	want(t, m["Foo"], Deleted, "")
	want(t, m["foo.data"], Trashed, ReasonChangedToTrash)
	if exists(parts[0].Item.Path) || !exists(filepath.Join(m["foo.data"].TrashedTo, "state")) {
		t.Error("the folder is not in the Trash with what the app saved")
	}
}

func TestAChangedFolderStaysWhenTheTrashFails(t *testing.T) {
	f := newPF(t)
	f.h.mover = errMover{}
	it := f.reviewItem("changed")
	put(t, filepath.Join(it.Path, "new"), "new")
	res, sum := f.mustRun(false, perm(it))
	r := only(t, res)
	want(t, r, Failed, ReasonTrashFailed)
	if !exists(filepath.Join(it.Path, "new")) || !exists(filepath.Join(it.Path, "f")) || sum.Failed != 1 || sum.Deleted != 0 {
		t.Errorf("result %+v summary %+v", r, sum)
	}
}

// A measurement that is cut off or incomplete is a doubt.
func TestChangedSinceScanDoubts(t *testing.T) {
	f := newPF(t)
	it := f.reviewItem("doubt")
	d, err := fsx.OpenRoot(filepath.Join(f.home, "Downloads"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if got, _ := changedSinceScan(context.Background(), d, "doubt", it); got != unchanged {
		t.Fatalf("unchanged: %v", got)
	}
	done, cancel := context.WithCancel(context.Background())
	cancel()
	if got, _ := changedSinceScan(done, d, "doubt", it); got != unmeasured {
		t.Error("a cancelled measurement passed")
	}
	sub := filepath.Join(it.Path, "closed")
	if err := os.Mkdir(sub, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(sub, 0o700) })
	factsNow(t, &it)
	if got, _ := changedSinceScan(context.Background(), d, "doubt", it); os.Geteuid() != 0 && got != unmeasured {
		t.Error("an incomplete measurement passed")
	}
}
