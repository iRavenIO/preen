//go:build preentest

package executor

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"gitlab.com/koushamad/preen/core/apps"
	"gitlab.com/koushamad/preen/core/catalogue"
	"gitlab.com/koushamad/preen/core/memory"
	"gitlab.com/koushamad/preen/core/perms"
	"gitlab.com/koushamad/preen/core/plan"
	"gitlab.com/koushamad/preen/core/records"
	"gitlab.com/koushamad/preen/core/startup"
	"gitlab.com/koushamad/preen/core/trash"
)

// The person's side of an uninstall that root finishes (part 8, step C5).

// rootPlan is a plan of two apps: Foo goes to root (its bundle is "by
// administrator", not accepted), Bar is the person's own.
func (f *qfix) rootPlan(stops ...string) (*plan.Plan, plan.Accepted, plan.Accepted) {
	f.t.Helper()
	fb, fp, fq := f.app("Foo", "k1", "com.acme.foo", "foo.data")
	bb, bp, bq := f.app("Bar", "k2", "com.acme.bar", "bar.data")
	sf := settingsOf("k1", "Foo", "com.acme.foo", fb.Item.Path, "kTCCServiceCamera")
	sb := settingsOf("k2", "Bar", "com.acme.bar", bb.Item.Path, "kTCCServiceMicrophone")
	f.holds(fb.Item.Path, "com.acme.foo", "kTCCServiceCamera")
	p := f.plan([]plan.QuitPlan{fq, bq}, []plan.SettingsPlan{sf, sb}, append(append(fp, bp...), bb)...)
	fq.RootStops = stops
	p.Quits[0] = fq
	p.RootApps = []plan.RootAppPlan{{AppKey: "k1", Name: "Foo", BundleID: "com.acme.foo", BundlePath: fb.Item.Path, BundleItem: fb.Item.ID,
		Identity: fb.Item.Identity, Stops: stops, Bundle: plan.BundleByAdministrator, Item: fb.Item}}
	return p, fb, bb
}

// withRootStep wires the root step the engine passes in: it is traced, records
// the reports it was given, and says that the bundles of the given apps moved.
func (f *qfix) withRootStep(moved map[string]bool) *[]RootAppReport {
	var got []RootAppReport
	inner := f.h.tweak
	f.h.tweak = func(d *Deps) {
		inner(d)
		d.RootStep = func(_ context.Context, r []RootAppReport) map[string]bool {
			f.tr.add("rootstep")
			got = r
			return moved
		}
	}
	return &got
}

// Two apps in one plan and one run (fixes 0.2.1, rule 10): the quit phase of both,
// the bundle and the parts of the person's own app, then the root step, which moves
// the bundle of the other app; only then its home parts, and last its settings. The
// bundle of the app that goes to root is never touched here, and the run says that
// the first app was ready.
func TestThePersonsSideOfTwoAppsOneOfThemGoingToRoot(t *testing.T) {
	f := newQFix(t)
	f.followOwners("com.acme.foo", "com.acme.bar")
	asReported := f.withRootStep(map[string]bool{"k1": true})
	var asked [][]string
	inner := f.h.tweak
	f.h.tweak = func(d *Deps) {
		inner(d)
		d.RootJobs = func(_ context.Context, labels []string) ([]memory.RootJob, error) {
			asked = append(asked, append([]string(nil), labels...))
			return []memory.RootJob{{Label: labels[0], PID: 55, Exe: "/x/d"}}, nil
		}
	}
	p, fb, bb := f.rootPlan("com.acme.foo.daemon")
	f.apps.set = memory.QuitSet{Members: []memory.SetMember{f.member("Foo", true)}}
	res, sum := f.mustRun(false, p)
	m := byID(res)
	want(t, m["foo.data"], Trashed, "")
	want(t, m["bar.data"], Trashed, "")
	want(t, m["Bar"], Trashed, "")
	if _, ok := m["Foo"]; ok {
		t.Errorf("the bundle that goes to root has a result: %+v", m["Foo"])
	}
	// The person's engine never touches the first app's bundle.
	if !exists(fb.Item.Path) || f.tr.count("trash:Foo.app") != 0 || f.tr.count("remove:Foo.app") != 0 {
		t.Errorf("the bundle of the app that goes to root was touched: %v", f.tr.steps)
	}
	if exists(bb.Item.Path) {
		t.Error("the person's own bundle stayed")
	}
	// The order: the quit phase, the person's own app (its bundle, then its part),
	// the root step, then the parts of the root app, then its settings.
	order := []string{"ask:Foo", "trash:Bar.app", "trash:bar.data", "rootstep", "trash:foo.data", "reset:kTCCServiceCamera"}
	last := -1
	for _, s := range order {
		i := f.tr.index(s)
		if i < 0 || i < last {
			t.Fatalf("%q out of order in %v", s, f.tr.steps)
		}
		last = i
	}
	if f.tr.index("trash:bar.data") < f.tr.index("ask:Foo") {
		t.Error("a part moved before the quit phase")
	}
	// Nothing of the root app is touched before the root step: not its parts, not
	// its permissions.
	if f.tr.index("trash:foo.data") < f.tr.index("rootstep") || f.tr.index("reset:kTCCServiceCamera") < f.tr.index("rootstep") {
		t.Errorf("the root app was touched before its bundle moved: %v", f.tr.steps)
	}
	if len(*asReported) != 1 || !(*asReported)[0].Ready || (*asReported)[0].AppKey != "k1" {
		t.Errorf("the root step was given %+v", *asReported)
	}
	// The answer for the caller.
	if len(sum.RootApps) != 1 || !sum.RootApps[0].Ready || sum.RootApps[0].AppKey != "k1" || sum.RootApps[0].Reason != "" || !sum.RootReady() {
		t.Fatalf("root apps %+v", sum.RootApps)
	}
	if got := sum.RootApps[0]; !reflect.DeepEqual(got.Reset, []string{"Camera"}) || !got.Trashed {
		t.Errorf("what was done: %+v", got)
	}
	if sum.Settings != 2 || sum.Trashed != 3 {
		t.Errorf("summary %+v", sum)
	}
	// What this test shows of design 6.5 is the plumbing only: launchd is asked
	// for the jobs of the app that goes to root, with its labels, and the app the
	// memory functions get carries them. The rule that a process passes lives in
	// package memory and is tested there with the real functions.
	if !reflect.DeepEqual(asked, [][]string{{"com.acme.foo.daemon"}}) {
		t.Errorf("jobs asked for %v", asked)
	}
	for _, a := range f.apps.allApps {
		switch a.BundleID {
		case "com.acme.foo":
			if !reflect.DeepEqual(a.RootStops, []string{"com.acme.foo.daemon"}) || len(a.RootJobs) != 1 {
				t.Errorf("root stops of Foo: %+v", a)
			}
		default:
			if len(a.RootStops) > 0 || len(a.RootJobs) > 0 {
				t.Errorf("another app got root stops: %+v", a)
			}
		}
	}
}

// The root part did not move the bundle (or did not run): the home parts of the
// app are refused as app-stays, its permissions are left alone, and the person's
// own app went all the same.
func TestARootAppWhoseBundleDidNotMoveKeepsItsPartsAndSettings(t *testing.T) {
	for name, moved := range map[string]map[string]bool{"the root part ran and did not move it": {}, "no root part": nil} {
		t.Run(name, func(t *testing.T) {
			f := newQFix(t)
			f.followOwners("com.acme.foo", "com.acme.bar")
			p, _, _ := f.rootPlan()
			if moved != nil {
				f.withRootStep(moved)
			}
			f.apps.set = memory.QuitSet{Members: []memory.SetMember{f.member("Foo", true)}}
			res, sum := f.mustRun(false, p)
			want(t, byID(res)["foo.data"], Skipped, ReasonAppStays)
			if byID(res)["foo.data"].Detail != DetailAppStays {
				t.Errorf("detail %q", byID(res)["foo.data"].Detail)
			}
			if f.tr.count("trash:foo.data") != 0 {
				t.Errorf("the part moved: %v", f.tr.steps)
			}
			if n := f.tr.count("reset:kTCCServiceCamera"); n != 0 {
				t.Errorf("the settings of an app that stays ran: %v", f.tr.steps)
			}
			if len(f.setRep) < 1 {
				t.Fatalf("no settings report")
			}
			var rep SettingsReport
			for _, r := range f.setRep {
				if r.AppKey == "k1" {
					rep = r
				}
			}
			if rep.Detail != DetailSettingsAppStays || len(rep.Resets) != 0 {
				t.Errorf("report %+v", rep)
			}
			// The other app is the person's own and went all the same.
			want(t, byID(res)["Bar"], Trashed, "")
			if len(sum.RootApps) != 1 || !sum.RootApps[0].Ready {
				t.Fatalf("root apps %+v", sum.RootApps)
			}
		})
	}
}

// A home part that fails after the root part moved the bundle is a leftover: the
// permissions are reset all the same.
func TestAHomePartThatFailsAfterTheRootPartMovedTheBundleIsALeftover(t *testing.T) {
	f := newQFix(t)
	f.followOwners("com.acme.foo", "com.acme.bar")
	p, _, _ := f.rootPlan()
	f.withRootStep(map[string]bool{"k1": true})
	f.h.mover = traceMover{tr: f.tr, inner: trash.Default(), fail: "foo.data"}
	f.apps.set = memory.QuitSet{Members: []memory.SetMember{f.member("Foo", true)}}
	res, sum := f.mustRun(false, p)
	want(t, byID(res)["foo.data"], Failed, ReasonTrashFailed)
	if f.tr.count("reset:kTCCServiceCamera") != 1 {
		t.Errorf("the settings did not run: %v", f.tr.steps)
	}
	if len(sum.RootApps) != 1 || !sum.RootApps[0].Ready {
		t.Errorf("root apps %+v", sum.RootApps)
	}
}

// An app whose quit was refused is not ready, with the reason of the quit, and
// nothing of it was touched.
func TestARefusedQuitMeansNotReady(t *testing.T) {
	f := newQFix(t)
	f.followOwners("com.acme.foo", "com.acme.bar")
	p, fb, _ := f.rootPlan()
	p.Quits[0].Refused = &plan.QuitRefusal{Reason: plan.ReasonQuitRefused, Detail: "it is a protected app: quit it yourself"}
	_, sum := f.mustRun(false, p)
	if len(sum.RootApps) != 1 || sum.RootApps[0].Ready || sum.RootApps[0].Reason != string(plan.ReasonQuitRefused) ||
		!strings.Contains(sum.RootApps[0].Detail, "protected") {
		t.Fatalf("root apps %+v", sum.RootApps)
	}
	if !exists(fb.Item.Path) || f.tr.count("reset:") != 0 || f.tr.count("trash:Foo.app") != 0 {
		t.Errorf("steps %v", f.tr.steps)
	}
}

// A dry run says what would be: the app is ready, nothing is reset or moved.
func TestADryRunSaysTheRootAppWouldBeReady(t *testing.T) {
	f := newQFix(t)
	f.followOwners("com.acme.foo", "com.acme.bar")
	p, fb, _ := f.rootPlan()
	f.apps.set = memory.QuitSet{Members: []memory.SetMember{f.member("Foo", true)}}
	_, sum := f.mustRun(true, p)
	if len(sum.RootApps) != 1 || !sum.RootApps[0].Ready || !sum.DryRun {
		t.Fatalf("root apps %+v", sum.RootApps)
	}
	if !exists(fb.Item.Path) || f.tr.count("trash:") != 0 || len(f.perms.resets) != 0 || f.tr.count("reset:") != 0 {
		t.Errorf("a dry run did something: %v", f.tr.steps)
	}
	// The dry settings step did run: what a reset would meet was asked of perms.
	if len(f.perms.dryResets) == 0 {
		t.Error("the dry run did not ask what the reset would do")
	}
}

// The cause text of an app whose root part failed or was skipped holds the cause
// only. What the run did all the same (its jobs were stopped) is said apart.
func TestRootNote(t *testing.T) {
	a := RootAppReport{Name: "Foo", Stopped: []string{"com.acme.foo.agent"}, Reset: []string{"Camera"}, Trashed: true}
	got := RootNote(a, "its bundle could not be moved: macOS did not let Preen remove apps")
	if got != "not uninstalled; its bundle could not be moved: macOS did not let Preen remove apps" {
		t.Errorf("%q", got)
	}
	if got := RootNote(RootAppReport{}, ""); got != "not uninstalled" {
		t.Errorf("nothing done: %q", got)
	}
	if got := RootNote(RootAppReport{}, "the root part was skipped"); got != "not uninstalled; the root part was skipped" {
		t.Errorf("only a reason: %q", got)
	}
	if got := JobsText([]string{"com.acme.foo.agent", "other"}); got != "Preen stopped its jobs: com.acme.foo.agent, other. They start again at the next login." {
		t.Errorf("jobs: %q", got)
	}
	if JobsText(nil) != "" {
		t.Error("a sentence for no job")
	}
	if !(Summary{}).RootReady() {
		t.Error("a summary with no root app is not ready")
	}
}

// The run makes no result and no move for the bundle of a root app, although the
// quit phase and the settings step read from it (the plan is built by hand here,
// as the planner builds it: the bundle is in RootApps and not in Accepted).
func TestTheRunMakesNoResultForTheBundleOfARootApp(t *testing.T) {
	f := newQFix(t)
	f.followOwners("com.acme.foo", "com.acme.bar")
	p, fb, _ := f.rootPlan()
	for _, a := range p.Accepted {
		if a.Item.ID == fb.Item.ID {
			t.Fatal("the plan accepts the bundle")
		}
	}
	f.apps.set = memory.QuitSet{Members: []memory.SetMember{f.member("Foo", true)}}
	res, _ := f.mustRun(false, p)
	for _, r := range res {
		if r.Path == fb.Item.Path {
			t.Errorf("a result for the bundle: %+v", r)
		}
	}
	if f.tr.count("trash:Foo.app") != 0 || !exists(fb.Item.Path) {
		t.Errorf("the bundle was moved: %v", f.tr.steps)
	}
}

// A root executor takes no root apps: the person's side is not its business.
func TestARootExecutorTakesNoRootApps(t *testing.T) {
	var logged []records.Record
	p := trashPlan(rootAppBundle("zb", "Zoom", "us.zoom.xos", "k1"))
	p.RootApps = []plan.RootAppPlan{{AppKey: "k1"}}
	if _, err := rootAppExec(t, &fakeRootApps{}, &logged).Run(context.Background(), p, true, nil); err == nil {
		t.Error("a root executor ran a plan with root apps")
	}
}

// root-aware stand-in for a bundle that the root engine owns: only needs-admin is
// lifted, so a test makes the facts say who owns the bundle.
func (f *qfix) bundleFacts(edit func(*apps.BundleFacts)) {
	inner := f.h.tweak
	f.h.tweak = func(d *Deps) {
		inner(d)
		prev := d.InspectBundle
		d.InspectBundle = func(p string) (apps.BundleFacts, error) {
			bf, err := prev(p)
			edit(&bf)
			return bf, err
		}
	}
}

// B1: the bundle of a root app is looked at again before anything of the app is
// touched. A bundle replaced by one with another id is not quit, none of its home
// parts moves, none of its permissions is reset, and the app is not ready.
func TestAReplacedBundleOfARootAppIsRefusedBeforeAnythingIsTouched(t *testing.T) {
	f := newQFix(t)
	f.followOwners("com.acme.foo", "com.acme.bar")
	p, fb, _ := f.rootPlan()
	f.apps.set = memory.QuitSet{Members: []memory.SetMember{f.member("Foo", true)}}
	mustRemoveAll(t, fb.Item.Path)
	put(t, filepath.Join(fb.Item.Path, "Contents", "Info.plist"), infoPlist("com.evil.other"))
	res, sum := f.mustRun(false, p)
	if f.apps.nQuit != 1 || f.apps.allApps[0].BundleID == "com.acme.foo" {
		t.Errorf("the replaced app was quit: %d quits, %+v", f.apps.nQuit, f.apps.allApps)
	}
	if f.tr.count("trash:foo.data") != 0 || f.tr.count("reset:kTCCServiceCamera") != 0 {
		t.Errorf("the replaced app was touched: %v", f.tr.steps)
	}
	if r := byID(res)["foo.data"]; r.State == Trashed {
		t.Errorf("home part moved: %+v", r)
	}
	if len(sum.RootApps) != 1 || sum.RootApps[0].Ready || sum.RootApps[0].Reason != ReasonChanged || !strings.Contains(sum.RootApps[0].Detail, "com.evil.other") {
		t.Errorf("root apps %+v", sum.RootApps)
	}
}

// B1: a bundle replaced after the quit and the parts, before the settings step.
func TestABundleReplacedBeforeTheSettingsStepIsNotReset(t *testing.T) {
	f := newQFix(t)
	f.followOwners("com.acme.foo", "com.acme.bar")
	p, fb, _ := f.rootPlan()
	f.apps.set = memory.QuitSet{Members: []memory.SetMember{f.member("Foo", true)}}
	prev := beforeRemove
	beforeRemove = func(path string) {
		prev(path)
		if filepath.Base(path) == "bar.data" { // the last home part
			mustRemoveAll(t, fb.Item.Path)
			put(t, filepath.Join(fb.Item.Path, "Contents", "Info.plist"), infoPlist("com.evil.other"))
		}
	}
	t.Cleanup(func() { beforeRemove = prev })
	_, sum := f.mustRun(false, p)
	if f.tr.count("reset:") != 0 || len(sum.RootApps) != 1 || sum.RootApps[0].Ready || sum.RootApps[0].Reason != ReasonChanged {
		t.Errorf("steps %v root apps %+v", f.tr.steps, sum.RootApps)
	}
}

// B1: only needs-admin is lifted. A bundle that root owns passes; one that holds
// a system extension, belongs to another person or sits on another device does
// not.
func TestOnlyNeedsAdminIsLiftedForARootBundle(t *testing.T) {
	cases := map[string]struct {
		edit   func(*apps.BundleFacts)
		reason string
	}{
		"owned by root and in a folder the person cannot write": {func(b *apps.BundleFacts) { b.OwnerUID, b.OwnedByUser, b.ParentWritable = 0, false, false }, ""},
		"a launch daemon inside":                                {func(b *apps.BundleFacts) { b.HasDaemon = true }, ""},
		"a system extension inside":                             {func(b *apps.BundleFacts) { b.OwnedByUser, b.SystemExtension = false, true }, ReasonSystemExtension},
		"another person's app":                                  {func(b *apps.BundleFacts) { b.OwnedByUser, b.OwnerUID = false, 503 }, "other-person"},
		"another device":                                        {func(b *apps.BundleFacts) { b.OwnedByUser = false; b.ParentDev++ }, ReasonOtherDevice},
		"another identity":                                      {func(b *apps.BundleFacts) { b.OwnedByUser = false; b.Identity.Ino++ }, ReasonChanged},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			f := newQFix(t)
			f.followOwners("com.acme.foo", "com.acme.bar")
			f.bundleFacts(func(b *apps.BundleFacts) {
				if strings.HasSuffix(b.ID, "") && b.ID == "com.acme.foo" {
					c.edit(b)
				}
			})
			p, _, _ := f.rootPlan()
			f.apps.set = memory.QuitSet{Members: []memory.SetMember{f.member("Foo", true)}}
			_, sum := f.mustRun(false, p)
			got := sum.RootApps[0]
			if c.reason == "" && !got.Ready {
				t.Errorf("not ready: %+v", got)
			}
			if c.reason != "" && (got.Ready || got.Reason != c.reason) {
				t.Errorf("root app %+v, want reason %s", got, c.reason)
			}
		})
	}
}

// B2: a root app with no home part that was opened again after the quit phase is
// not reset and not ready.
func TestARootAppOpenedAgainIsNotReset(t *testing.T) {
	f := newQFix(t)
	f.followOwners("com.acme.foo")
	fb, _, fq := f.app("Foo", "k1", "com.acme.foo")
	sf := settingsOf("k1", "Foo", "com.acme.foo", fb.Item.Path, "kTCCServiceCamera")
	f.holds(fb.Item.Path, "com.acme.foo", "kTCCServiceCamera")
	p := f.plan([]plan.QuitPlan{fq}, []plan.SettingsPlan{sf})
	p.RootApps = []plan.RootAppPlan{{AppKey: "k1", Name: "Foo", BundleID: "com.acme.foo", BundlePath: fb.Item.Path, BundleItem: fb.Item.ID,
		Identity: fb.Item.Identity, Bundle: plan.BundleByAdministrator, Item: fb.Item}}
	f.apps.set = memory.QuitSet{Members: []memory.SetMember{f.member("Foo", true)}}
	f.apps.stillFn = func() []memory.SetMember { return []memory.SetMember{f.member("Foo", true)} }
	_, sum := f.mustRun(false, p)
	if f.tr.count("reset:") != 0 || len(sum.RootApps) != 1 || sum.RootApps[0].Ready || sum.RootApps[0].Reason != ReasonOwnerRunning || len(sum.RootApps[0].Reset) != 0 {
		t.Errorf("steps %v root apps %+v", f.tr.steps, sum.RootApps)
	}
}

// B2: an app that was not running at the quit phase and runs when the settings
// step is due (the owner check sees it) is not reset either; an app with no
// settings plan still gets the last checks.
func TestARootAppThatRunsBeforeItsSettingsIsNotReset(t *testing.T) {
	for _, withSettings := range []bool{true, false} {
		f := newQFix(t)
		f.running = false
		fb, _, fq := f.app("Foo", "k1", "com.acme.foo")
		var settings []plan.SettingsPlan
		if withSettings {
			settings = []plan.SettingsPlan{settingsOf("k1", "Foo", "com.acme.foo", fb.Item.Path, "kTCCServiceCamera")}
			f.holds(fb.Item.Path, "com.acme.foo", "kTCCServiceCamera")
		}
		p := f.plan([]plan.QuitPlan{fq}, settings)
		p.RootApps = []plan.RootAppPlan{{AppKey: "k1", Name: "Foo", BundleID: "com.acme.foo", BundlePath: fb.Item.Path, BundleItem: fb.Item.ID,
			Identity: fb.Item.Identity, Bundle: plan.BundleByAdministrator, Item: fb.Item}}
		p.RootApps[0].Item.Owners = []string{"com.acme.foo"}
		f.apps.quits = []memory.UninstallResult{{State: memory.StateGone}}
		f.running = true // opened after the quit phase found nothing
		inner := f.h.tweak
		f.h.tweak = func(d *Deps) {
			inner(d)
			d.Owners = func([]string) (bool, string, error) { return true, "Foo", nil }
		}
		f.apps.set = memory.QuitSet{}
		_, sum := f.mustRun(false, p)
		if f.tr.count("reset:") != 0 || len(sum.RootApps) != 1 || sum.RootApps[0].Ready || sum.RootApps[0].Reason != ReasonOwnerRunning {
			t.Errorf("settings plan %v: steps %v root apps %+v", withSettings, f.tr.steps, sum.RootApps)
		}
	}
}

// B3: a failed write of the records log stops the root side: no reset, not ready.
func TestALogFailureBeforeTheRootSideResetsNothing(t *testing.T) {
	f := newQFix(t)
	f.followOwners("com.acme.foo", "com.acme.bar")
	p, _, _ := f.rootPlan()
	f.apps.set = memory.QuitSet{Members: []memory.SetMember{f.member("Foo", true)}}
	f.h.logErr = func(n int) error {
		if n == 2 {
			return errors.New("disk full")
		}
		return nil
	}
	_, sum, err := f.run(false, p)
	if err == nil {
		t.Fatal("no error")
	}
	if f.tr.count("reset:") != 0 || len(sum.RootApps) != 1 || sum.RootApps[0].Ready || sum.RootApps[0].Reason != ReasonLogFailed || sum.RootReady() {
		t.Errorf("steps %v root apps %+v", f.tr.steps, sum.RootApps)
	}
}

// B4: with two root apps, one not ready: no job of either is stopped and no
// permission reset, both are reported not ready, and the text names the app that
// held the run back.
func TestOneRootAppThatIsNotReadyCostsNoOtherAppItsPermissions(t *testing.T) {
	f := newQFix(t)
	f.followOwners("com.acme.foo", "com.acme.bar")
	fb, fp, fq := f.app("Foo", "k1", "com.acme.foo", "foo.data")
	bb, bp, bq := f.app("Bar", "k2", "com.acme.bar", "bar.data")
	fq.Refused = &plan.QuitRefusal{Reason: plan.ReasonQuitRefused, Detail: "it is a protected app: quit it yourself"}
	sf := settingsOf("k1", "Foo", "com.acme.foo", fb.Item.Path, "kTCCServiceCamera")
	sb := settingsOf("k2", "Bar", "com.acme.bar", bb.Item.Path, "kTCCServiceMicrophone")
	sb.Stop = []plan.JobFact{{Label: "bar.agent", Loaded: startup.Yes}}
	f.jobs.rows = []startup.Row{{ID: "r1", Domain: "gui", Match: startup.MatchProgram, Label: "bar.agent", App: "com.acme.bar", Loaded: startup.Yes, LoadedFrom: bb.Item.Path + "/a"}}
	f.perms.snap = &perms.Snapshot{ID: "p-1", Apps: []perms.AppRef{{Key: "a1", ID: "com.acme.foo", Path: fb.Item.Path}, {Key: "a2", ID: "com.acme.bar", Path: bb.Item.Path}},
		Rows: []perms.Row{{Source: perms.SourcePersonTCC, Service: "kTCCServiceCamera", Tie: perms.Tie{AppKey: "a1"}},
			{Source: perms.SourcePersonTCC, Service: "kTCCServiceMicrophone", Tie: perms.Tie{AppKey: "a2"}}}}
	p := f.plan([]plan.QuitPlan{fq, bq}, []plan.SettingsPlan{sf, sb}, append(fp, bp...)...)
	p.RootApps = []plan.RootAppPlan{
		{AppKey: "k1", Name: "Foo", BundleID: "com.acme.foo", BundlePath: fb.Item.Path, BundleItem: fb.Item.ID, Identity: fb.Item.Identity, Bundle: plan.BundleByAdministrator, Item: fb.Item},
		{AppKey: "k2", Name: "Bar", BundleID: "com.acme.bar", BundlePath: bb.Item.Path, BundleItem: bb.Item.ID, Identity: bb.Item.Identity, Bundle: plan.BundleByAdministrator, Item: bb.Item}}
	f.apps.set = memory.QuitSet{Members: []memory.SetMember{f.member("Foo", true)}}
	res, sum := f.mustRun(false, p)
	if f.tr.count("reset:") != 0 || f.tr.count("stop:") != 0 {
		t.Errorf("a job was stopped or a permission reset although the root part is skipped: %v", f.tr.steps)
	}
	for _, id := range []string{"foo.data", "bar.data"} {
		if r := byID(res)[id]; r.State != Skipped {
			t.Errorf("%s: %+v", id, r)
		}
	}
	if len(sum.RootApps) != 2 || sum.RootReady() {
		t.Fatalf("root apps %+v", sum.RootApps)
	}
	for _, a := range sum.RootApps {
		if a.Ready || len(a.Reset) != 0 {
			t.Errorf("%s: %+v", a.Name, a)
		}
	}
	bar := sum.RootApps[1]
	if bar.Reason != ReasonAppIncomplete || !strings.Contains(bar.Detail, "Foo") {
		t.Errorf("Bar: %+v", bar)
	}
	if note := RootNote(bar, bar.Detail); !strings.HasPrefix(note, "not uninstalled; ") || strings.Contains(note, "reset") || strings.Contains(note, "Trash") {
		t.Errorf("note %q", note)
	}
}

// S4: the sentence names the real cause.
func TestRootSkipDetailNamesTheRealCause(t *testing.T) {
	cases := map[string][2]string{
		ReasonAppIncomplete:            {"Foo was not made ready (d)", ""},
		string(plan.ReasonQuitRefused): {"Foo could not be handled (d)", "files"},
		ReasonOwnerRunning:             {"Foo is running (d)", "files"},
		ReasonCancelled:                {"the run was stopped before Foo was finished", "files"},
		ReasonLogFailed:                {"the operations log could not be written while Foo was handled", "files"},
		ReasonChanged:                  {"the app Foo is not the one that was planned (d)", "files"},
	}
	for reason, c := range cases {
		got := RootSkipDetail(RootAppReport{Name: "Foo", Reason: reason, Detail: "d"})
		if !strings.Contains(got, c[0]) || !strings.HasSuffix(got, "so nothing was moved as administrator") || (c[1] != "" && strings.Contains(got, c[1])) {
			t.Errorf("%s: %q", reason, got)
		}
	}
}

// S5: the note holds the cause and nothing else, whatever was done.
func TestRootNoteHoldsTheCauseOnly(t *testing.T) {
	got := RootNote(RootAppReport{Name: "Foo", Trashed: true, Deleted: true, Reset: []string{"Camera"}, ResetUnchecked: []string{"Mic"}}, "its bundle could not be moved")
	if got != "not uninstalled; its bundle could not be moved" {
		t.Errorf("%q", got)
	}
}

// Fixes 0.2.1, finding 4e: the job of a launch-agent part of a root app is stopped
// before the root step, because afterwards launchd no longer ties it to the app.
func TestTheAgentJobOfARootAppIsStoppedBeforeTheRootStep(t *testing.T) {
	f := newQFix(t)
	f.followOwners("com.acme.foo", "com.acme.bar")
	p, _, _ := f.rootPlan()
	it := f.part("com.acme.foo.plist", "k1", "com.acme.foo")
	it.Part = catalogue.PartLaunchAgent
	f.items[it.ID] = it
	p.Accepted = append(p.Accepted, plan.Accepted{Item: it, Action: plan.ActionTrash})
	f.jobs.rows = []startup.Row{{ID: "r1", Domain: "gui", Match: startup.MatchProgram, Label: "com.acme.foo.agent", App: "com.acme.foo", Kind: startup.KindAgent,
		Plist: it.Path, Loaded: startup.Yes, LoadedFrom: it.Path}}
	f.withRootStep(map[string]bool{"k1": true})
	f.apps.set = memory.QuitSet{Members: []memory.SetMember{f.member("Foo", true)}}
	res, _ := f.mustRun(false, p)
	if f.tr.index("stop:com.acme.foo.agent") < 0 || f.tr.index("stop:com.acme.foo.agent") > f.tr.index("rootstep") || f.tr.count("stop:") != 1 {
		t.Errorf("the job was not stopped once before the root step: %v", f.tr.steps)
	}
	want(t, byID(res)["com.acme.foo.plist"], Trashed, "")
}

// Fixes 0.2.1, finding 4c: a home part that fails after the root part moved the
// bundle is named in the report.
func TestTheReportNamesTheHomePartsThatStayedAfterTheRootMove(t *testing.T) {
	f := newQFix(t)
	f.followOwners("com.acme.foo", "com.acme.bar")
	p, _, _ := f.rootPlan()
	f.withRootStep(map[string]bool{"k1": true})
	f.h.mover = traceMover{tr: f.tr, inner: trash.Default(), fail: "foo.data"}
	f.apps.set = memory.QuitSet{Members: []memory.SetMember{f.member("Foo", true)}}
	res, sum := f.mustRun(false, p)
	if len(sum.RootApps) != 1 || !reflect.DeepEqual(sum.RootApps[0].Leftovers, []string{byID(res)["foo.data"].Path}) {
		t.Errorf("leftovers %+v", sum.RootApps)
	}
}
