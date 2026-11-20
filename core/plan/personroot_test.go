//go:build preentest

package plan

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"gitlab.com/koushamad/preen/core/apps"
	"gitlab.com/koushamad/preen/core/catalogue"
	"gitlab.com/koushamad/preen/core/memory"
	"gitlab.com/koushamad/preen/core/paths"
	"gitlab.com/koushamad/preen/core/procs"
	"gitlab.com/koushamad/preen/core/scanner"
)

// The person's side of an uninstall that root finishes (part 8, step C5).

func rootApp(it scanner.Item, stops ...string) RootApp {
	return RootApp{AppKey: it.AppKey, Path: it.Path, Identity: it.Identity, Stops: stops}
}

// asRootOwned makes every bundle look root-owned: the person's engine alone
// would refuse it as needs-admin.
func (q *quitEnv) asRootOwned() {
	prev := q.p.d.InspectBundle
	q.p.d.InspectBundle = func(p string) (apps.BundleFacts, error) {
		f, err := prev(p)
		f.OwnedByUser, f.OwnerUID, f.ParentWritable = false, 0, false
		return f, err
	}
}

func (q *quitEnv) requestRoot(roots []RootApp, quit []string, ids ...string) (*Plan, error) {
	return q.p.Make(Request{Session: "s", Items: ids, QuitApps: quit, SettingsApps: quit, RootApps: roots})
}

// An app that goes to root: its home parts are planned, its bundle is left out
// without a refusal, and the plan says it is by administrator. An app that is
// not named stays as it was: needs-admin.
func TestAnAppThatGoesToRootHasNoBundleInThePersonsPlan(t *testing.T) {
	q := newQuitEnv(t)
	q.part("p1", "k1", "com.acme.foo")
	b1 := q.bundle("b1", "k1", "com.acme.foo")
	q.part("p2", "k2", "com.acme.bar")
	q.bundle("b2", "k2", "com.acme.bar")
	q.asRootOwned()
	pl, err := q.requestRoot([]RootApp{rootApp(b1, "com.acme.foo.daemon")}, nil, "p1", "b1", "p2", "b2")
	if err != nil {
		t.Fatal(err)
	}
	// p2 is refused with its app: b2 is root-owned and not sent to root (rule 10).
	if got := acceptedIDs(pl); !reflect.DeepEqual(got, []string{"p1"}) {
		t.Fatalf("accepted %v rejected %+v", got, pl.Rejected)
	}
	if r := rejection(t, pl, "p2"); r.Reason != ReasonAppStays {
		t.Errorf("p2: %+v", r)
	}
	for _, r := range pl.Rejected {
		if r.ItemID == "b1" {
			t.Errorf("the bundle that goes to root was refused: %+v", r)
		}
	}
	// An app that is not named does not go to root: root owns its bundle here, so
	// the person's plan refuses it as needs-helper (fixes 0.2.1, rule 6) and never
	// offers it to the Finder.
	if r := rejection(t, pl, "b2"); r.Reason != ReasonNeedsHelper || r.Detail != NeedsHelperDetail {
		t.Errorf("the other app: %+v", r)
	}
	if len(pl.RootApps) != 1 {
		t.Fatalf("root apps %+v", pl.RootApps)
	}
	ra := pl.RootApps[0]
	if ra.AppKey != "k1" || ra.Bundle != BundleByAdministrator || ra.BundleItem != "b1" || ra.BundlePath != b1.Path ||
		ra.BundleID != "com.acme.foo" || !reflect.DeepEqual(ra.Stops, []string{"com.acme.foo.daemon"}) || ra.Identity != b1.Identity {
		t.Errorf("root app %+v", ra)
	}
}

// The tie is checked, not trusted.
func TestAWrongRootAppTieIsRefused(t *testing.T) {
	q := newQuitEnv(t)
	q.part("p1", "k1", "com.acme.foo")
	b1 := q.bundle("b1", "k1", "com.acme.foo")
	good := rootApp(b1)
	cases := map[string]struct {
		roots []RootApp
		err   error
		ids   []string
	}{
		"another path":       {[]RootApp{{AppKey: "k1", Path: b1.Path + "x", Identity: b1.Identity}}, ErrRootAppTie, []string{"p1", "b1"}},
		"another inode":      {[]RootApp{func() RootApp { r := good; r.Identity.Ino++; return r }()}, ErrRootAppTie, []string{"p1", "b1"}},
		"another device":     {[]RootApp{func() RootApp { r := good; r.Identity.Dev++; return r }()}, ErrRootAppTie, []string{"p1", "b1"}},
		"another creation":   {[]RootApp{func() RootApp { r := good; r.Identity.Birth = r.Identity.Birth.Add(1e9); return r }()}, ErrRootAppTie, []string{"p1", "b1"}},
		"no identity":        {[]RootApp{{AppKey: "k1", Path: b1.Path}}, ErrRootAppTie, []string{"p1", "b1"}},
		"no bundle in items": {[]RootApp{good}, ErrRootAppNeedsBundle, []string{"p1"}},
		"an unknown app":     {[]RootApp{{AppKey: "k9", Path: b1.Path, Identity: b1.Identity}}, ErrRootAppNeedsBundle, []string{"p1", "b1"}},
		"no app key":         {[]RootApp{{Path: b1.Path, Identity: b1.Identity}}, ErrRootAppNeedsBundle, []string{"p1", "b1"}},
		"the same app twice": {[]RootApp{good, good}, ErrRootAppTwice, []string{"p1", "b1"}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			pl, err := q.requestRoot(c.roots, nil, c.ids...)
			if !errors.Is(err, c.err) || pl != nil {
				t.Errorf("plan %v err %v, want %v", pl, err, c.err)
			}
		})
	}
}

// Every other rule of the person's planner stays for such an app.
func TestTheOtherRulesStayForAnAppThatGoesToRoot(t *testing.T) {
	t.Run("a system extension still refuses the bundle and with it the parts", func(t *testing.T) {
		q := newQuitEnv(t)
		q.part("p1", "k1", "com.acme.foo")
		b1 := q.bundle("b1", "k1", "com.acme.foo")
		q.asRootOwned()
		if err := os.MkdirAll(filepath.Join(b1.Path, "Contents", "Library", "SystemExtensions", "x.systemextension"), 0o755); err != nil {
			t.Fatal(err)
		}
		pl, err := q.requestRoot([]RootApp{rootApp(b1)}, nil, "p1", "b1")
		if err != nil {
			t.Fatal(err)
		}
		if len(pl.Accepted) != 0 || len(pl.RootApps) != 0 {
			t.Fatalf("accepted %v root apps %+v", acceptedIDs(pl), pl.RootApps)
		}
		if r := rejection(t, pl, "b1"); r.Reason != ReasonSystemExtension {
			t.Errorf("bundle %+v", r)
		}
		if r := rejection(t, pl, "p1"); r.Reason != ReasonSystemExtension || !strings.Contains(r.Detail, "none of the app is removed") {
			t.Errorf("part %+v", r)
		}
	})
	t.Run("an Apple app and Preen are never moved", func(t *testing.T) {
		for _, id := range []string{"com.apple.Safari", PreenID} {
			q := newQuitEnv(t)
			b := q.bundle("b1", "k1", id)
			q.asRootOwned()
			pl, err := q.requestRoot([]RootApp{rootApp(b)}, nil, "b1")
			if err != nil {
				t.Fatal(err)
			}
			if r := rejection(t, pl, "b1"); r.Reason != ReasonProtected || len(pl.RootApps) != 0 {
				t.Errorf("%s: %+v %+v", id, r, pl.RootApps)
			}
		}
	})
	t.Run("another identity of the bundle", func(t *testing.T) {
		q := newQuitEnv(t)
		q.part("p1", "k1", "com.acme.foo")
		b1 := q.bundle("b1", "k1", "com.acme.foo")
		q.asRootOwned()
		q.p.d.InspectBundle = func(p string) (apps.BundleFacts, error) {
			f, err := apps.InspectBundle(p)
			f.Identity.Ino++
			return f, err
		}
		pl, _ := q.requestRoot([]RootApp{rootApp(b1)}, nil, "p1", "b1")
		if r := rejection(t, pl, "b1"); r.Reason != ReasonChanged {
			t.Errorf("%+v", r)
		}
	})
	t.Run("another device", func(t *testing.T) {
		q := newQuitEnv(t)
		b1 := q.bundle("b1", "k1", "com.acme.foo")
		q.asRootOwned()
		q.p.d.InspectBundle = func(p string) (apps.BundleFacts, error) {
			f, err := apps.InspectBundle(p)
			f.ParentDev++
			return f, err
		}
		pl, _ := q.requestRoot([]RootApp{rootApp(b1)}, nil, "b1")
		if r := rejection(t, pl, "b1"); r.Reason != ReasonOtherDevice {
			t.Errorf("%+v", r)
		}
	})
	t.Run("a protected path", func(t *testing.T) {
		q := newQuitEnv(t)
		p1 := q.part("p1", "k1", "com.acme.foo")
		p1.Path = filepath.Join(q.home, "Library", "Keychains")
		q.put(p1)
		b1 := q.bundle("b1", "k1", "com.acme.foo")
		q.asRootOwned()
		pl, _ := q.requestRoot([]RootApp{rootApp(b1)}, nil, "p1", "b1")
		if r := rejection(t, pl, "p1"); r.Reason != ReasonProtected {
			t.Errorf("%+v", r)
		}
	})
	t.Run("a never-auto part needs its yes", func(t *testing.T) {
		q := newQuitEnv(t)
		p1 := q.part("p1", "k1", "com.acme.foo")
		p1.Risk = catalogue.RiskNeverAuto
		q.put(p1)
		b1 := q.bundle("b1", "k1", "com.acme.foo")
		q.asRootOwned()
		pl, _ := q.requestRoot([]RootApp{rootApp(b1)}, nil, "p1", "b1")
		if r := rejection(t, pl, "p1"); r.Reason != ReasonNeedsConfirmation {
			t.Errorf("%+v", r)
		}
		pl, err := q.p.Make(Request{Session: "s", Items: []string{"p1", "b1"}, Confirmed: map[string]bool{"p1": true}, RootApps: []RootApp{rootApp(b1)}})
		if err != nil || !reflect.DeepEqual(acceptedIDs(pl), []string{"p1"}) {
			t.Errorf("confirmed: %v %v", acceptedIDs(pl), err)
		}
	})
	t.Run("a running owner without a quit", func(t *testing.T) {
		q := newQuitEnv(t)
		q.part("p1", "k1", "com.acme.foo")
		b1 := q.bundle("b1", "k1", "com.acme.foo")
		q.asRootOwned()
		q.running()
		pl, _ := q.requestRoot([]RootApp{rootApp(b1)}, nil, "p1", "b1")
		if r := rejection(t, pl, "p1"); r.Reason != ReasonOwnerRunning {
			t.Errorf("%+v", r)
		}
		// The bundle that root moves is not accepted either, and nothing is half planned.
		if len(pl.RootApps) != 0 {
			t.Errorf("root apps %+v", pl.RootApps)
		}
	})
}

// The quit and the settings are planned for an app that goes to root, with the
// bundle still known to them.
func TestTheQuitAndTheSettingsOfAnAppThatGoesToRoot(t *testing.T) {
	q := newQuitEnv(t)
	q.part("p1", "k1", "com.acme.foo")
	b1 := q.bundle("b1", "k1", "com.acme.foo")
	q.asRootOwned()
	q.running()
	q.facts = SettingsFacts{Reset: []ResetEntry{{Key: "camera", Short: "Camera", Plain: "Camera"}}}
	pl, err := q.requestRoot([]RootApp{rootApp(b1, "com.acme.foo.daemon")}, []string{"k1"}, "p1", "b1")
	if err != nil {
		t.Fatal(err)
	}
	if len(pl.Quits) != 1 || pl.Quits[0].AppKey != "k1" || !reflect.DeepEqual(pl.Quits[0].RootStops, []string{"com.acme.foo.daemon"}) {
		t.Errorf("quits %+v", pl.Quits)
	}
	if len(pl.Settings) != 1 || len(pl.Settings[0].Reset) != 1 {
		t.Errorf("settings %+v", pl.Settings)
	}
	if got := acceptedIDs(pl); !reflect.DeepEqual(got, []string{"p1"}) || !accepted(t, pl, "p1").NeedsQuit {
		t.Errorf("accepted %v", got)
	}
}

// Design 6.5 in the plan: a daemon of the app that root stops does not hold the
// bundle or the parts back; the labels are given to the running set; another
// app gets none; a read of the jobs that fails passes nothing.
func TestARootDaemonThatRootStopsDoesNotHoldTheAppBack(t *testing.T) {
	setup := func(t *testing.T) (*quitEnv, scanner.Item) {
		q := newQuitEnv(t)
		q.part("p1", "k1", "com.acme.foo")
		b1 := q.bundle("b1", "k1", "com.acme.foo")
		q.part("p2", "k2", "com.acme.bar")
		q.bundle("b2", "k2", "com.acme.bar")
		q.asRootOwned()
		// Only a root daemon of the app runs from inside it.
		q.inside = func(dir string) (string, bool, error) { return "foo-daemon", true, nil }
		q.e().owner = func(o []string) (bool, string, error) { return false, "", nil }
		return q, b1
	}
	t.Run("it passes", func(t *testing.T) {
		q, b1 := setup(t)
		var asked [][]string
		q.p.d.RootJobs = func(labels []string) ([]memory.RootJob, error) {
			asked = append(asked, append([]string(nil), labels...))
			return []memory.RootJob{{Label: labels[0], PID: 55, Exe: "/Applications/Foo.app/Contents/Library/LaunchServices/d"}}, nil
		}
		q.p.d.QuitSet = func(app memory.UninstallApp) (memory.QuitSet, error) {
			q.setCalls = append(q.setCalls, app)
			if len(app.RootJobs) > 0 && app.RootStops[0] == app.RootJobs[0].Label {
				return memory.QuitSet{RootStopped: []memory.SetMember{{PID: 55, Name: "d", Exe: app.RootJobs[0].Exe}}}, nil
			}
			return memory.QuitSet{Members: []memory.SetMember{{PID: 56, Name: "x", Kind: memory.MemberOther}},
				Refusal: &memory.Refusal{Reason: memory.UninstallRefused, Detail: "d runs as another user"}}, nil
		}
		pl, err := q.requestRoot([]RootApp{rootApp(b1, "com.acme.foo.daemon")}, []string{"k1", "k2"}, "p1", "b1", "p2", "b2")
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(asked, [][]string{{"com.acme.foo.daemon"}}) {
			t.Errorf("jobs were read for %v: only the app that goes to root, with its own labels", asked)
		}
		// The app that goes to root is not refused; the other app keeps its refusal.
		if len(pl.RootApps) != 1 || !reflect.DeepEqual(acceptedIDs(pl), []string{"p1"}) {
			t.Fatalf("accepted %v root %+v rejected %+v", acceptedIDs(pl), pl.RootApps, pl.Rejected)
		}
		for _, c := range q.setCalls {
			if c.BundleID == "com.acme.bar" && (len(c.RootStops) > 0 || len(c.RootJobs) > 0) {
				t.Errorf("another app got root stops: %+v", c)
			}
		}
		if len(pl.Quits) != 2 {
			t.Fatalf("quits %+v", pl.Quits)
		}
		if got := pl.Quits[0]; got.AppKey != "k1" || got.Refused != nil || len(got.RootStopped) != 1 || got.RootStopped[0].PID != 55 {
			t.Errorf("quit of the app that goes to root: %+v", got)
		}
		if got := pl.Quits[1]; got.AppKey != "k2" || got.Refused == nil {
			t.Errorf("quit of the other app: %+v", got)
		}
	})
	t.Run("without the seam, or when it fails, nothing passes", func(t *testing.T) {
		for name, seam := range map[string]func([]string) ([]memory.RootJob, error){
			"no seam":       nil,
			"a failed read": func([]string) ([]memory.RootJob, error) { return nil, errors.New("launchd said no") },
		} {
			q, b1 := setup(t)
			q.p.d.RootJobs = seam
			q.p.d.QuitSet = func(app memory.UninstallApp) (memory.QuitSet, error) {
				if len(app.RootJobs) != 0 {
					t.Errorf("%s: jobs %+v", name, app.RootJobs)
				}
				return memory.QuitSet{Refusal: &memory.Refusal{Reason: memory.UninstallRefused, Detail: "runs as another user"}}, nil
			}
			pl, err := q.requestRoot([]RootApp{rootApp(b1, "com.acme.foo.daemon")}, []string{"k1"}, "p1", "b1")
			if err != nil {
				t.Fatal(err)
			}
			if len(pl.RootApps) != 0 || len(pl.Accepted) != 0 {
				t.Errorf("%s: accepted %v root %+v", name, acceptedIDs(pl), pl.RootApps)
			}
		}
	})
	t.Run("labels for an app that is not named go nowhere", func(t *testing.T) {
		q, _ := setup(t)
		called := false
		q.p.d.RootJobs = func([]string) ([]memory.RootJob, error) { called = true; return nil, nil }
		q.p.d.QuitSet = func(app memory.UninstallApp) (memory.QuitSet, error) {
			if len(app.RootStops) > 0 {
				t.Errorf("root stops for an app that does not go to root: %+v", app)
			}
			return memory.QuitSet{}, nil
		}
		if _, err := q.requestRoot(nil, []string{"k1"}, "p1", "b1"); err != nil {
			t.Fatal(err)
		}
		if called {
			t.Error("jobs were read for an app that does not go to root")
		}
	})
}

// A permanent run keeps the home parts of a root app in the Trash, as it keeps
// every part whose bundle does not go with it.
func TestAPermanentRunKeepsTheHomePartsOfARootAppInTheTrash(t *testing.T) {
	q := newQuitEnv(t)
	q.part("p1", "k1", "com.acme.foo")
	b1 := q.bundle("b1", "k1", "com.acme.foo")
	q.asRootOwned()
	pl, err := q.p.Make(Request{Session: "s", Items: []string{"p1", "b1"}, Removal: RemovalDeletePermanently, RootApps: []RootApp{rootApp(b1)}})
	if err != nil {
		t.Fatal(err)
	}
	if got := acceptedIDs(pl); !reflect.DeepEqual(got, []string{"p1"}) {
		t.Fatalf("accepted %v rejected %+v", got, pl.Rejected)
	}
	if a := accepted(t, pl, "p1"); a.Action != ActionTrash {
		t.Errorf("action %s", a.Action)
	}
}

// Take gives the root apps back as a copy, and a root planner takes none.
func TestRootAppsOfAPlanAreACopyAndARootPlannerTakesNone(t *testing.T) {
	q := newQuitEnv(t)
	q.part("p1", "k1", "com.acme.foo")
	b1 := q.bundle("b1", "k1", "com.acme.foo")
	q.asRootOwned()
	pl, err := q.requestRoot([]RootApp{rootApp(b1, "a.b.c")}, nil, "p1", "b1")
	if err != nil {
		t.Fatal(err)
	}
	pl.RootApps[0].Stops[0] = "changed"
	taken, err := q.p.Take(pl.ID)
	if err != nil || taken.RootApps[0].Stops[0] != "a.b.c" || taken.RootApps[0].Bundle != BundleByAdministrator {
		t.Errorf("taken %+v %v", taken.RootApps, err)
	}
}

// The needs-admin verdict is lifted for a bundle the person owns that holds a
// launch daemon (the zoom case of design 6.1): without root_apps it is refused,
// with it the bundle goes to root.
func TestANeedsAdminBundleWithADaemonGoesToRoot(t *testing.T) {
	q := newQuitEnv(t)
	q.part("p1", "k1", "com.acme.foo")
	b1 := q.bundle("b1", "k1", "com.acme.foo")
	if err := os.MkdirAll(filepath.Join(b1.Path, "Contents", "Library", "LaunchDaemons"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(b1.Path, "Contents", "Library", "LaunchDaemons", "d.plist"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	pl, err := q.p.Make(Request{Session: "s", Items: []string{"p1", "b1"}})
	if err != nil {
		t.Fatal(err)
	}
	if r := rejection(t, pl, "b1"); r.Reason != ReasonNeedsAdmin {
		t.Fatalf("without root_apps: %+v", r)
	}
	pl, err = q.requestRoot([]RootApp{rootApp(b1)}, nil, "p1", "b1")
	if err != nil || len(pl.RootApps) != 1 || !reflect.DeepEqual(acceptedIDs(pl), []string{"p1"}) {
		t.Fatalf("with root_apps: %v %+v %v", acceptedIDs(pl), pl.Rejected, err)
	}
}

// S1: another person's app and an app macOS keeps are refused for a root app too,
// before the person's side touches anything.
func TestAnotherPersonsAppAndAKeptAppAreRefusedForARootApp(t *testing.T) {
	t.Run("another person", func(t *testing.T) {
		q := newQuitEnv(t)
		q.part("p1", "k1", "com.acme.foo")
		b1 := q.bundle("b1", "k1", "com.acme.foo")
		prev := q.p.d.InspectBundle
		q.p.d.InspectBundle = func(p string) (apps.BundleFacts, error) {
			f, err := prev(p)
			f.OwnedByUser, f.OwnerUID = false, 503
			return f, err
		}
		pl, err := q.requestRoot([]RootApp{rootApp(b1)}, nil, "p1", "b1")
		if err != nil {
			t.Fatal(err)
		}
		if r := rejection(t, pl, "b1"); r.Reason != ReasonOtherPerson || len(pl.RootApps) != 0 || len(pl.Accepted) != 0 {
			t.Errorf("%+v accepted %v", r, acceptedIDs(pl))
		}
		// The same facts with an owner of 0 (root) pass.
		q.p.d.InspectBundle = func(p string) (apps.BundleFacts, error) {
			f, err := prev(p)
			f.OwnedByUser, f.OwnerUID = false, 0
			return f, err
		}
		pl, _ = q.requestRoot([]RootApp{rootApp(b1)}, nil, "p1", "b1")
		if len(pl.RootApps) != 1 {
			t.Errorf("root-owned: %+v", pl.Rejected)
		}
	})
	t.Run("a bundle in the app folder is judged from handles and passes when macOS does not keep it", func(t *testing.T) {
		q := newQuitEnv(t)
		q.part("p1", "k1", "com.acme.foo")
		root, err := paths.SystemRoot()
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(root, "Applications"), 0o755); err != nil {
			t.Fatal(err)
		}
		b1 := q.bundleAt("b1", filepath.Join(root, "Applications", "Zed.app"), "com.acme.foo", "k1")
		q.asRootOwned()
		pl, err := q.requestRoot([]RootApp{rootApp(b1)}, nil, "p1", "b1")
		if err != nil || len(pl.RootApps) != 1 {
			t.Errorf("%v %+v", err, pl.Rejected)
		}
		if kept, _ := keptByMacOS(b1.Path); kept {
			t.Error("a plain app is kept")
		}
		if kept, _ := keptByMacOS(filepath.Join(root, "Applications", "Nope.app")); !kept {
			t.Error("a bundle that cannot be judged is not kept")
		}
	})
}

// S3: the labels are checked for shape, repetition and emptiness.
func TestTheLabelsOfARootAppAreChecked(t *testing.T) {
	q := newQuitEnv(t)
	q.part("p1", "k1", "com.acme.foo")
	b1 := q.bundle("b1", "k1", "com.acme.foo")
	for name, stops := range map[string][]string{
		"empty": {""}, "a space": {"a b"}, "a slash": {"a/b"}, "a dash start is fine but repeats are not": {"a.b", "a.b"},
		"too long": {strings.Repeat("a", 256)}, "a quote": {`a"b`},
	} {
		pl, err := q.requestRoot([]RootApp{rootApp(b1, stops...)}, nil, "p1", "b1")
		if !errors.Is(err, ErrRootAppLabel) || pl != nil {
			t.Errorf("%s: %v %v", name, pl, err)
		}
	}
	if _, err := q.requestRoot([]RootApp{rootApp(b1, "com.acme.foo.daemon", "com.acme-x_y")}, nil, "p1", "b1"); err != nil {
		t.Errorf("good labels: %v", err)
	}
}

// 6.5 in the plan with the real running-set function of package memory: a root
// daemon inside the bundle that launchd names as the program of a stopped job
// passes; the same daemon refuses for an app that is not named, and for a job
// whose label is not among the stops.
func TestTheRealRunningSetLetsARootDaemonPass(t *testing.T) {
	q := newQuitEnv(t)
	q.part("p1", "k1", "com.acme.foo")
	b1 := q.bundle("b1", "k1", "com.acme.foo")
	q.asRootOwned()
	daemon := b1.Path + "/Contents/Library/LaunchServices/foo.daemon"
	t.Cleanup(memory.SetSelfForTest(10, 5, "/usr/local/bin/preen-engine"))
	t.Cleanup(memory.SetProcessesForTest(func() ([]memory.Process, int, error) { return nil, 0, nil }))
	t.Cleanup(memory.SetProcsForTest(func() (procs.Snap, error) {
		return procs.Snap{Procs: []procs.Process{{PID: 55, Exe: daemon}}}, nil
	}))
	q.p.d.QuitSet = func(app memory.UninstallApp) (memory.QuitSet, error) {
		return memory.RunningSet(context.Background(), app)
	}
	q.inside = func(string) (string, bool, error) { return "foo.daemon", true, nil }
	q.p.d.RootJobs = func(labels []string) ([]memory.RootJob, error) {
		return []memory.RootJob{{Label: "com.acme.foo.daemon", PID: 55, Exe: daemon}}, nil
	}
	pl, err := q.requestRoot([]RootApp{rootApp(b1, "com.acme.foo.daemon")}, []string{"k1"}, "p1", "b1")
	if err != nil {
		t.Fatal(err)
	}
	if len(pl.RootApps) != 1 || len(pl.Quits) != 1 || pl.Quits[0].Refused != nil || len(pl.Quits[0].RootStopped) != 1 || pl.Quits[0].RootStopped[0].PID != 55 {
		t.Fatalf("passes: root %+v quits %+v rejected %+v", pl.RootApps, pl.Quits, pl.Rejected)
	}
	// Another label among the stops: the daemon is not that job's program.
	pl, err = q.requestRoot([]RootApp{rootApp(b1, "com.acme.foo.other")}, []string{"k1"}, "p1", "b1")
	if err != nil {
		t.Fatal(err)
	}
	if len(pl.RootApps) != 0 {
		t.Errorf("a daemon of another label passed: %+v", pl.RootApps)
	}
	// An app that is not named gets none of it.
	pl, _ = q.p.Make(Request{Session: "s", Items: []string{"p1", "b1"}, QuitApps: []string{"k1"}})
	if len(pl.Quits) != 1 || pl.Quits[0].Refused == nil {
		t.Errorf("an app that does not go to root passed: %+v", pl.Quits)
	}
}
