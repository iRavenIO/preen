//go:build preentest

package plan

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/iRavenIO/preen/core/memory"
	"github.com/iRavenIO/preen/core/perms"
	"github.com/iRavenIO/preen/core/scanner"
	"github.com/iRavenIO/preen/core/startup"
)

// quitEnv is an appEnv whose seams for quitting are recorded fakes. Nothing
// here asks the real process list, launchd or the privacy databases.
type quitEnv struct {
	*appEnv
	set      memory.QuitSet
	setErr   error
	setCalls []memory.UninstallApp
	jobs     []startup.AppJob
	facts    SettingsFacts
	factsErr error
}

func newQuitEnv(t *testing.T) *quitEnv {
	t.Helper()
	q := &quitEnv{appEnv: newAppEnv(t)}
	q.p.d.QuitSet = func(app memory.UninstallApp) (memory.QuitSet, error) {
		q.setCalls = append(q.setCalls, app)
		return q.set, q.setErr
	}
	q.p.d.Programs = func(memory.UninstallApp) ([]string, error) { return []string{"Foo"}, nil }
	q.p.d.ProtectedApp = func(string) bool { return false }
	q.p.d.Jobs = func(string, string) ([]startup.AppJob, error) { return q.jobs, nil }
	q.p.d.Settings = func(SettingsQuery) (SettingsFacts, error) { return q.facts, q.factsErr }
	return q
}

// running makes the app com.acme.foo run: its main program and a helper.
func (q *quitEnv) running() {
	q.set = memory.QuitSet{Members: []memory.SetMember{
		{PID: 10, Name: "Foo", Exe: "/Applications/Foo.app/Contents/MacOS/Foo", Kind: memory.MemberApplication, Main: true},
		{PID: 11, Name: "Foo Helper", Exe: "/Applications/Foo.app/Contents/Frameworks/H", Kind: memory.MemberOther},
	}}
	q.inside = func(dir string) (string, bool, error) { return "Foo", true, nil }
	q.e().owner = func(o []string) (bool, string, error) { return true, o[0], nil }
}

func (q *quitEnv) request(quit, settings []string, ids ...string) (*Plan, error) {
	return q.p.Make(Request{Session: "s", Items: ids, QuitApps: quit, SettingsApps: settings})
}

func (q *quitEnv) mustRequest(quit, settings []string, ids ...string) *Plan {
	q.t.Helper()
	pl, err := q.request(quit, settings, ids...)
	if err != nil {
		q.t.Fatal(err)
	}
	return pl
}

func accepted(t *testing.T, pl *Plan, id string) Accepted {
	t.Helper()
	for _, a := range pl.Accepted {
		if a.Item.ID == id {
			return a
		}
	}
	t.Fatalf("%s is not accepted: accepted %v rejected %+v", id, acceptedIDs(pl), pl.Rejected)
	return Accepted{}
}

// A running app that is in quit_apps is accepted, every item that was blocked
// by it is marked needs_quit, and the plan says what runs and what is asked.
func TestRunningAppInQuitAppsIsAcceptedWithTheMark(t *testing.T) {
	q := newQuitEnv(t)
	q.part("p1", "k1", "com.acme.foo")
	q.bundle("b1", "k1", "com.acme.foo")
	q.running()
	q.jobs = []startup.AppJob{
		{Label: "com.acme.foo.agent", Kind: "agent", Scope: "user", Match: "program", Loaded: startup.Yes, LoadedFrom: "/x"},
		{Label: "com.acme.foo.idle", Loaded: startup.No},
	}
	pl := q.mustRequest([]string{"k1"}, nil, "p1", "b1")
	if len(pl.Rejected) != 0 {
		t.Fatalf("rejected %+v", pl.Rejected)
	}
	for _, id := range []string{"p1", "b1"} {
		if !accepted(t, pl, id).NeedsQuit {
			t.Errorf("%s: no needs_quit mark", id)
		}
	}
	if !reflect.DeepEqual(pl.QuitApps, []string{"k1"}) || len(pl.Quits) != 1 {
		t.Fatalf("quit_apps %v quits %+v", pl.QuitApps, pl.Quits)
	}
	qp := pl.Quits[0]
	if qp.AppKey != "k1" || qp.Name != "com.acme.foo" || qp.BundleID != "com.acme.foo" || qp.Refused != nil {
		t.Errorf("%+v", qp)
	}
	if !reflect.DeepEqual(qp.Ask, []string{"Foo"}) || len(qp.Running) != 2 || qp.Running[0].PID != 10 || !qp.Running[0].Main {
		t.Errorf("ask %v running %+v", qp.Ask, qp.Running)
	}
	if len(qp.Jobs) != 1 || qp.Jobs[0].Label != "com.acme.foo.agent" {
		t.Errorf("only the loaded job is listed: %+v", qp.Jobs)
	}
	if qp.BundleItem != "b1" || qp.BundlePath != q.items["b1"].Path || len(qp.Parts) != 1 || qp.Parts[0] != q.items["p1"].Path {
		t.Errorf("what the plan saw: %+v", qp)
	}
	if !reflect.DeepEqual(qp.Programs, []string{"Foo"}) || !containsFold(qp.Owners, "com.acme.foo") {
		t.Errorf("programs %v owners %v", qp.Programs, qp.Owners)
	}
	// The set was asked for with the app's own facts and the protected-apps rule.
	if len(q.setCalls) != 1 {
		t.Fatalf("running set asked %d times, want once", len(q.setCalls))
	}
	app := q.setCalls[0]
	if app.BundlePath != q.items["b1"].Path || app.BundleID != "com.acme.foo" || !reflect.DeepEqual(app.Parts, []string{q.items["p1"].Path}) ||
		!reflect.DeepEqual(app.Programs, []string{"Foo"}) || app.Protected == nil {
		t.Errorf("%+v", app)
	}
}

// The mark is only for what the running app blocked: a part with nothing
// running in it is accepted without it.
func TestOnlyBlockedItemsCarryTheMark(t *testing.T) {
	q := newQuitEnv(t)
	q.part("p1", "k1", "com.acme.foo")
	q.part("p2", "k1", "com.acme.foo")
	q.bundle("b1", "k1", "com.acme.foo")
	q.running()
	q.e().owner = func([]string) (bool, string, error) { return false, "", nil }
	q.inside = func(dir string) (string, bool, error) { return "Foo", strings.HasSuffix(dir, "/p1"), nil }
	pl := q.mustRequest([]string{"k1"}, nil, "p1", "p2", "b1")
	if !accepted(t, pl, "p1").NeedsQuit || accepted(t, pl, "p2").NeedsQuit || accepted(t, pl, "b1").NeedsQuit {
		t.Errorf("marks: %+v", pl.Accepted)
	}
}

// Nothing of the app runs: no mark, and the plan still lists the app so that
// the run looks again before it removes anything.
func TestQuitAppsThatDoesNotRunHasNoMark(t *testing.T) {
	q := newQuitEnv(t)
	q.part("p1", "k1", "com.acme.foo")
	q.bundle("b1", "k1", "com.acme.foo")
	pl := q.mustRequest([]string{"k1"}, nil, "p1", "b1")
	for _, a := range pl.Accepted {
		if a.NeedsQuit {
			t.Errorf("%s is marked", a.Item.ID)
		}
	}
	if len(pl.Quits) != 1 || len(pl.Quits[0].Running) != 0 || pl.Quits[0].Refused != nil {
		t.Errorf("%+v", pl.Quits)
	}
}

// A running app that is not in quit_apps is refused, with or
// without other apps in quit_apps.
func TestRunningAppNotInQuitAppsIsRefused(t *testing.T) {
	q := newQuitEnv(t)
	q.part("p1", "k1", "com.acme.foo")
	q.bundle("b1", "k1", "com.acme.foo")
	q.part("p2", "k2", "com.acme.bar")
	q.bundle("b2", "k2", "com.acme.bar")
	q.running()
	pl := q.mustRequest([]string{"k2"}, nil, "p1", "b1", "p2", "b2")
	if r := rejection(t, pl, "p1"); r.Reason != ReasonOwnerRunning {
		t.Errorf("p1: %+v", r)
	}
	if r := rejection(t, pl, "b1"); r.Reason != ReasonOwnerRunning {
		t.Errorf("b1: %+v", r)
	}
	// k2's items run through the same fakes, so they are accepted with the mark.
	if !accepted(t, pl, "b2").NeedsQuit {
		t.Error("b2 is not marked")
	}
}

// A shared part whose other app runs is refused: quitting never
// reaches another app.
func TestSharedPartOfARunningAppIsStillRefused(t *testing.T) {
	q := newQuitEnv(t)
	q.shared("s1", "com.acme.shared", "k1", "k2")
	q.bundle("b1", "k1", "com.acme.foo")
	q.bundle("b2", "k2", "com.acme.bar")
	q.running()
	pl := q.mustRequest([]string{"k1", "k2"}, nil, "s1", "b1", "b2")
	if r := rejection(t, pl, "s1"); r.Reason != ReasonOwnerRunning {
		t.Errorf("s1: %+v", r)
	}
}

// A leftover is never covered by a quit.
func TestLeftoverIsNotCoveredByAQuit(t *testing.T) {
	q := newQuitEnv(t)
	q.bundle("b1", "k1", "com.acme.foo")
	q.leftover("l1", "com.gone.app")
	q.running()
	q.e().owner = func(o []string) (bool, string, error) { return false, "", nil }
	pl := q.mustRequest([]string{"k1"}, nil, "b1", "l1")
	if r := rejection(t, pl, "l1"); r.Reason != ReasonOwnerRunning {
		t.Errorf("l1: %+v", r)
	}
}

// An owner that is not the app's own is checked on its own: when it runs the
// item is refused, whatever the running set says.
func TestAnOwnerThatIsNotTheAppsIsNotCovered(t *testing.T) {
	q := newQuitEnv(t)
	q.bundle("b1", "k1", "com.acme.foo")
	p := q.part("p1", "k1", "com.acme.foo")
	p.Owners = []string{"com.acme.foo", "com.other.tool"}
	q.put(p)
	q.running()
	q.inside = func(string) (string, bool, error) { return "", false, nil }
	q.e().owner = func(o []string) (bool, string, error) {
		for _, x := range o {
			if x == "com.other.tool" {
				return true, x, nil
			}
		}
		return false, "", nil
	}
	pl := q.mustRequest([]string{"k1"}, nil, "p1", "b1")
	if r := rejection(t, pl, "p1"); r.Reason != ReasonOwnerRunning || !strings.Contains(r.Detail, "com.other.tool") {
		t.Errorf("p1: %+v", r)
	}
	// The bundle is dropped with the part, as for any running app.
	if r := rejection(t, pl, "b1"); r.Reason != ReasonOwnerRunning {
		t.Errorf("b1: %+v", r)
	}
}

// Something runs but the running set holds nothing: it is not accounted for,
// so the item is refused as owner-running.
func TestARunningSetThatAccountsForNothingIsRefused(t *testing.T) {
	q := newQuitEnv(t)
	q.part("p1", "k1", "com.acme.foo")
	q.bundle("b1", "k1", "com.acme.foo")
	q.running()
	q.set = memory.QuitSet{}
	pl := q.mustRequest([]string{"k1"}, nil, "p1", "b1")
	if r := rejection(t, pl, "p1"); r.Reason != ReasonOwnerRunning {
		t.Errorf("p1: %+v", r)
	}
}

// A refusal of the running set refuses the whole app: the items that were
// blocked say why, every other item of the app goes with them, and the plan's
// quits entry says refused. Another app of the request is not touched.
func TestARefusedAppLeavesNothingInThePlan(t *testing.T) {
	for _, tc := range []struct {
		code   string
		reason Reason
	}{
		{memory.UninstallRefused, ReasonQuitRefused},
		{memory.UninstallThisSession, ReasonThisSession},
	} {
		t.Run(tc.code, func(t *testing.T) {
			q := newQuitEnv(t)
			q.part("p1", "k1", "com.acme.foo")
			q.part("p2", "k1", "com.acme.foo")
			q.bundle("b1", "k1", "com.acme.foo")
			q.part("p3", "k2", "com.acme.bar")
			q.bundle("b2", "k2", "com.acme.bar")
			q.running()
			q.set.Refusal = &memory.Refusal{Reason: tc.code, Detail: "it is a thing"}
			q.inside = func(dir string) (string, bool, error) { return "Foo", strings.HasSuffix(dir, "/p1"), nil }
			q.e().owner = func([]string) (bool, string, error) { return false, "", nil }
			pl := q.mustRequest([]string{"k1"}, nil, "p1", "p2", "b1", "p3", "b2")
			for _, id := range []string{"p1", "p2", "b1"} {
				r := rejection(t, pl, id)
				if r.Reason != tc.reason || !strings.Contains(r.Detail, "it is a thing") {
					t.Errorf("%s: %+v", id, r)
				}
			}
			if got := acceptedIDs(pl); !reflect.DeepEqual(got, []string{"b2", "p3"}) {
				t.Errorf("accepted %v, want only the other app's items", got)
			}
			if len(pl.Quits) != 1 || pl.Quits[0].Refused == nil || pl.Quits[0].Refused.Reason != tc.reason {
				t.Errorf("quits %+v", pl.Quits)
			}
		})
	}
}

// The running set cannot be worked out: the app is refused as owner-unknown.
func TestARunningSetThatFailsRefusesTheApp(t *testing.T) {
	for name, set := range map[string]func(q *quitEnv){
		"error":        func(q *quitEnv) { q.setErr = errors.New("boom") },
		"missing seam": func(q *quitEnv) { q.p.d.QuitSet = nil },
	} {
		t.Run(name, func(t *testing.T) {
			q := newQuitEnv(t)
			q.part("p1", "k1", "com.acme.foo")
			q.bundle("b1", "k1", "com.acme.foo")
			q.running()
			set(q)
			pl := q.mustRequest([]string{"k1"}, nil, "p1", "b1")
			if len(pl.Accepted) != 0 {
				t.Fatalf("accepted %v", acceptedIDs(pl))
			}
			if r := rejection(t, pl, "p1"); r.Reason != ReasonOwnerUnknown {
				t.Errorf("p1: %+v", r)
			}
			if len(pl.Quits) != 1 || pl.Quits[0].Refused == nil {
				t.Errorf("quits %+v", pl.Quits)
			}
		})
	}
}

// quit_apps and settings_apps need the app's bundle among the items.
func TestQuitAndSettingsNeedTheBundle(t *testing.T) {
	q := newQuitEnv(t)
	q.part("p1", "k1", "com.acme.foo")
	q.bundle("b1", "k1", "com.acme.foo")
	q.bundle("b2", "k2", "com.acme.bar")
	if _, err := q.request([]string{"k1"}, nil, "p1"); !errors.Is(err, ErrQuitNeedsBundle) {
		t.Errorf("part only: %v", err)
	}
	if _, err := q.request([]string{"k9"}, nil, "p1", "b1"); !errors.Is(err, ErrQuitNeedsBundle) {
		t.Errorf("unknown key: %v", err)
	}
	if _, err := q.request([]string{""}, nil, "b1"); !errors.Is(err, ErrQuitNeedsBundle) {
		t.Errorf("empty key: %v", err)
	}
	if _, err := q.request([]string{"k2"}, nil, "p1", "b1"); !errors.Is(err, ErrQuitNeedsBundle) {
		t.Errorf("another app's bundle: %v", err)
	}
	if _, err := q.request(nil, []string{"k1"}, "p1"); !errors.Is(err, ErrSettingsNeedsBundle) {
		t.Errorf("settings: %v", err)
	}
	if len(q.setCalls) != 0 {
		t.Errorf("the Mac was asked before the request was checked: %v", q.setCalls)
	}
}

// A key named twice in quit_apps is kept once, and the keys keep the order of
// the request.
func TestKeysAreKeptOnceAndInRequestOrder(t *testing.T) {
	q := newQuitEnv(t)
	q.bundle("b1", "k1", "com.acme.foo")
	q.bundle("b2", "k2", "com.acme.bar")
	pl := q.mustRequest([]string{"k2", "k1", "k2"}, []string{"k1", "k1"}, "b1", "b2")
	if !reflect.DeepEqual(pl.QuitApps, []string{"k2", "k1"}) || !reflect.DeepEqual(pl.SettingsApps, []string{"k1"}) {
		t.Errorf("quit %v settings %v", pl.QuitApps, pl.SettingsApps)
	}
	if len(pl.Quits) != 2 || pl.Quits[0].AppKey != "k2" || pl.Quits[1].AppKey != "k1" || len(pl.Settings) != 1 {
		t.Errorf("quits %+v settings %+v", pl.Quits, pl.Settings)
	}
}

// An app whose bundle the plan refused for another reason has nothing to quit.
func TestNoQuitEntryForARefusedBundle(t *testing.T) {
	q := newQuitEnv(t)
	b := q.bundle("b1", "k1", "com.acme.foo")
	b.App = "com.apple.Safari" // the item no longer matches the bundle: refused
	q.put(b)
	pl := q.mustRequest([]string{"k1"}, []string{"k1"}, "b1")
	if len(pl.Accepted) != 0 || len(pl.Quits) != 0 || len(pl.Settings) != 0 {
		t.Errorf("accepted %v quits %+v settings %+v", acceptedIDs(pl), pl.Quits, pl.Settings)
	}
	if len(q.setCalls) != 0 {
		t.Errorf("the running set was asked for a refused bundle")
	}
}

// settings_apps: the facts of the seam and the jobs go into the plan.
func TestSettingsOfTheAppGoIntoThePlan(t *testing.T) {
	q := newQuitEnv(t)
	q.bundle("b1", "k1", "com.acme.foo")
	q.bundle("b2", "k2", "com.acme.bar")
	q.facts = SettingsFacts{
		Reset: []ResetEntry{{Key: "kTCCServiceCamera", Short: "Camera", Plain: "Camera"}},
		Left:  []LeftEntry{{Plain: "Location Services", Pane: "location"}},
	}
	q.jobs = []startup.AppJob{{Label: "com.acme.foo.agent", Loaded: startup.Yes}}
	pl := q.mustRequest(nil, []string{"k1"}, "b1", "b2")
	if len(pl.Settings) != 1 {
		t.Fatalf("%+v", pl.Settings)
	}
	s := pl.Settings[0]
	if s.AppKey != "k1" || s.BundleID != "com.acme.foo" || s.ResetAll ||
		!reflect.DeepEqual(s.Reset, q.facts.Reset) || !reflect.DeepEqual(s.Left, q.facts.Left) ||
		len(s.Stop) != 1 || s.Stop[0].Label != "com.acme.foo.agent" {
		t.Errorf("%+v", s)
	}
	if len(pl.Quits) != 0 {
		t.Errorf("settings alone must not ask what runs: %+v", pl.Quits)
	}
}

// Permissions that cannot be read are said so: the plan holds ResetAll and the
// reason, never an empty list that reads as "nothing to reset".
func TestUnreadablePermissionsAreNotListedAsNone(t *testing.T) {
	for name, set := range map[string]func(q *quitEnv){
		"error":      func(q *quitEnv) { q.factsErr = errors.New("no Full Disk Access") },
		"unreadable": func(q *quitEnv) { q.facts = SettingsFacts{Unreadable: true, Why: "no access"} },
	} {
		t.Run(name, func(t *testing.T) {
			q := newQuitEnv(t)
			q.bundle("b1", "k1", "com.acme.foo")
			set(q)
			pl := q.mustRequest(nil, []string{"k1"}, "b1")
			if len(pl.Settings) != 1 || !pl.Settings[0].ResetAll || pl.Settings[0].Why == "" || len(pl.Settings[0].Reset) != 0 {
				t.Errorf("%+v", pl.Settings)
			}
		})
	}
}

// A plan that has no Settings seam never resets anything: no ResetAll, no
// Reset, and one Left entry that points to Privacy and Security.
func TestAMissingSettingsSeamPlansNoReset(t *testing.T) {
	q := newQuitEnv(t)
	q.bundle("b1", "k1", "com.acme.foo")
	q.p.d.Settings = nil
	pl := q.mustRequest(nil, []string{"k1"}, "b1")
	if len(pl.Settings) != 1 {
		t.Fatalf("%+v", pl.Settings)
	}
	s := pl.Settings[0]
	if s.ResetAll || len(s.Reset) != 0 || s.Why == "" ||
		!reflect.DeepEqual(s.Left, []LeftEntry{{Plain: "Privacy and Security", Pane: perms.PanePrivacy}}) {
		t.Errorf("%+v", s)
	}
}

// SettingsOf reads a permissions snapshot: services tccutil may reset, what is
// left for System Settings, and an unreadable database.
func TestSettingsOfASnapshot(t *testing.T) {
	snap := &perms.Snapshot{
		Sources: []perms.Source{{Name: perms.SourcePersonTCC, State: perms.StateOK},
			{Name: perms.SourceSystemTCC, State: perms.StateUnknown, Detail: "needs Full Disk Access"}},
		Apps: []perms.AppRef{{Key: "a1", Name: "Foo", ID: "com.acme.foo", Path: "/Applications/Foo.app"},
			{Key: "a2", Name: "Bar", ID: "com.acme.bar", Path: "/Applications/Bar.app"}},
		Rows: []perms.Row{
			{Source: perms.SourcePersonTCC, Service: "kTCCServiceCamera", Plain: "Camera", Remove: perms.RemoveTccutil, Tie: perms.Tie{AppKey: "a1"}},
			{Source: perms.SourcePersonTCC, Service: "kTCCServiceCamera", Plain: "Camera", Remove: perms.RemoveTccutil, Tie: perms.Tie{AppKey: "a1"}},
			{Source: perms.SourcePersonTCC, Service: "kTCCServiceAppleEvents", Plain: "Automation", Role: perms.RoleControlledBy, Remove: perms.RemoveTccutil, Tie: perms.Tie{AppKey: "a1"}},
			{Source: perms.SourceLocation, Service: "location", Plain: "Location Services", Remove: perms.RemoveSettings, Pane: perms.PaneLocation, Tie: perms.Tie{AppKey: "a1"}},
			{Source: perms.SourceStartup, Service: "startup-agent", Plain: "Login item: launch agent", Remove: perms.RemoveWithApp, Tie: perms.Tie{AppKey: "a1"}},
			{Source: perms.SourcePersonTCC, Service: "kTCCServiceMicrophone", Plain: "Microphone", Remove: perms.RemoveTccutil, Tie: perms.Tie{AppKey: "a2"}},
		},
	}
	f := SettingsOf(snap, SettingsQuery{BundleID: "com.acme.foo", BundlePath: "/Applications/Foo.app"})
	if want := []ResetEntry{{Key: "kTCCServiceCamera", Short: "Camera", Plain: "Camera"}}; !reflect.DeepEqual(f.Reset, want) {
		t.Errorf("reset %+v, want %+v", f.Reset, want)
	}
	wantLeft := []LeftEntry{{Plain: "Location Services", Pane: "location"}, {Plain: "Local Network", Pane: "local-network"}}
	if !reflect.DeepEqual(f.Left, wantLeft) {
		t.Errorf("left %+v, want %+v", f.Left, wantLeft)
	}
	if !f.Unreadable || f.Why != "needs Full Disk Access" {
		t.Errorf("unreadable %v %q", f.Unreadable, f.Why)
	}
	// An app the snapshot does not know is left to System Settings.
	g := SettingsOf(snap, SettingsQuery{BundleID: "com.nobody", BundlePath: "/Applications/Nobody.app"})
	if len(g.Reset) != 0 || len(g.Left) != 2 || g.Left[0].Plain != "Privacy and Security" || g.Left[1].Plain != "Local Network" {
		t.Errorf("%+v", g)
	}
	if h := SettingsOf(nil, SettingsQuery{}); !h.Unreadable {
		t.Errorf("a missing snapshot must be unreadable: %+v", h)
	}
}

// A plan taken out of the store is a copy: changing it changes nothing in the
// store, and it carries the quit and settings parts.
func TestTakeReturnsTheQuitPartsAsACopy(t *testing.T) {
	q := newQuitEnv(t)
	q.part("p1", "k1", "com.acme.foo")
	q.bundle("b1", "k1", "com.acme.foo")
	q.running()
	pl := q.mustRequest([]string{"k1"}, []string{"k1"}, "p1", "b1")
	pl.Quits[0].Ask[0] = "changed"
	pl.QuitApps[0] = "changed"
	taken, err := q.p.Take(pl.ID)
	if err != nil {
		t.Fatal(err)
	}
	if taken.QuitApps[0] != "k1" || taken.Quits[0].Ask[0] != "Foo" || len(taken.Settings) != 1 || !accepted(t, taken, "b1").NeedsQuit {
		t.Errorf("%+v", taken)
	}
}

func TestSameKeys(t *testing.T) {
	for _, c := range []struct {
		a, b []string
		same bool
	}{
		{nil, nil, true}, {nil, []string{}, true}, {[]string{"a", "b"}, []string{"b", "a"}, true},
		{[]string{"a", "a"}, []string{"a"}, true}, {[]string{"a"}, nil, false}, {[]string{"a"}, []string{"b"}, false},
		{[]string{"a", "b"}, []string{"a"}, false},
	} {
		if got := SameKeys(c.a, c.b); got != c.same {
			t.Errorf("SameKeys(%v, %v) = %v", c.a, c.b, got)
		}
	}
}

// With a permanent request the quit marks are the same, and the parts follow
// the bundle.
func TestPermanentPlanKeepsTheQuitMarks(t *testing.T) {
	q := newQuitEnv(t)
	q.part("p1", "k1", "com.acme.foo")
	q.bundle("b1", "k1", "com.acme.foo")
	q.running()
	q.p.d.Removable = func(scanner.Item) error { return nil }
	pl, err := q.p.Make(Request{Session: "s", Items: []string{"p1", "b1"}, QuitApps: []string{"k1"}, Removal: RemovalDeletePermanently})
	if err != nil {
		t.Fatal(err)
	}
	if !accepted(t, pl, "b1").NeedsQuit || accepted(t, pl, "b1").Action != ActionDeletePermanently {
		t.Errorf("%+v", pl.Accepted)
	}
	if acceptedIDs(pl)[0] != "b1" {
		t.Errorf("the bundle runs first in a permanent plan: %v", acceptedIDs(pl))
	}
}

// An item marked needs_quit whose app has no bundle in the plan is refused: no
// quit entry would exist, and nothing would quit the app.
func TestNeedsQuitWithoutAnAcceptedBundleIsRefused(t *testing.T) {
	q := newQuitEnv(t)
	q.part("p1", "k1", "com.acme.foo")
	b := q.bundle("b1", "k1", "com.acme.foo")
	b.Risk = "never-auto" // refused: it is not confirmed
	q.put(b)
	q.running()
	pl := q.mustRequest([]string{"k1"}, nil, "p1", "b1")
	if r := rejection(t, pl, "b1"); r.Reason != ReasonNeedsConfirmation {
		t.Errorf("b1: %+v", r)
	}
	r := rejection(t, pl, "p1")
	if r.Reason != ReasonOwnerRunning || !strings.Contains(r.Detail, "bundle is not in this plan") {
		t.Errorf("p1: %+v", r)
	}
	for _, a := range pl.Accepted {
		if a.NeedsQuit {
			t.Errorf("%s is marked and has no quit entry", a.Item.ID)
		}
	}
	if len(pl.Quits) != 0 {
		t.Errorf("quits %+v", pl.Quits)
	}
}

// Rows whose id another installed copy carries too are left to the person, not
// reset.
func TestAnotherCopyOfTheAppLeavesItsPermissionsForSystemSettings(t *testing.T) {
	snap := &perms.Snapshot{
		Apps: []perms.AppRef{{Key: "a1", Name: "Foo", ID: "com.acme.foo", Path: "/Applications/Foo.app"}},
		Rows: []perms.Row{
			{Source: perms.SourcePersonTCC, Service: "kTCCServiceCamera", Plain: "Camera", Pane: "camera", Client: "com.acme.foo",
				Remove: perms.RemoveSettings, Tie: perms.Tie{Section: perms.SectionUntie, Why: perms.WhySeveralApps}},
			{Source: perms.SourcePersonTCC, Service: "kTCCServiceMicrophone", Plain: "Microphone", Client: "com.acme.other",
				Remove: perms.RemoveSettings, Tie: perms.Tie{Section: perms.SectionUntie, Why: perms.WhySeveralApps}},
		},
	}
	f := SettingsOf(snap, SettingsQuery{BundleID: "COM.acme.Foo", BundlePath: "/Applications/Foo.app"})
	if len(f.Reset) != 0 {
		t.Errorf("reset %+v", f.Reset)
	}
	if len(f.Left) != 2 || !strings.Contains(f.Left[0].Plain, "Camera (another installed copy") || f.Left[0].Pane != "camera" {
		t.Errorf("left %+v", f.Left)
	}
}

func TestResetAllTextNamesTheId(t *testing.T) {
	if got := (SettingsPlan{BundleID: "com.acme.foo"}).ResetAllText(); got != "all permissions macOS holds for com.acme.foo" {
		t.Errorf("%q", got)
	}
}

// An id that another installed bundle carries is not reset: a reset works by id.
func TestASharedIDResetsNothing(t *testing.T) {
	q := newQuitEnv(t)
	q.bundle("b1", "k1", "com.acme.foo")
	q.facts = SettingsFacts{SharedID: true, Reset: []ResetEntry{{Key: "kTCCServiceCamera", Short: "Camera", Plain: "Camera"}}}
	pl := q.mustRequest(nil, []string{"k1"}, "b1")
	if len(pl.Settings) != 1 || len(pl.Settings[0].Reset) != 0 || pl.Settings[0].ResetAll || len(pl.Settings[0].Left) != 1 {
		t.Fatalf("%+v", pl.Settings)
	}
}
