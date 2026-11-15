//go:build preentest

package perms

import (
	"context"
	"errors"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"gitlab.com/koushamad/preen/core/records"
)

// Nothing here runs a real tccutil: every run goes through SetResetForTest, and
// every read of a privacy database through a function of the test.

type permLog struct {
	mu     sync.Mutex
	lines  []records.PermissionRecord
	failOn map[records.PermissionState]bool
	events *[]string
}

func (l *permLog) AppendPermission(r records.PermissionRecord) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.events != nil {
		*l.events = append(*l.events, "log:"+string(r.State)+":"+r.Service)
	}
	if l.failOn[r.State] {
		return errors.New("disk full")
	}
	l.lines = append(l.lines, r)
	return nil
}

func (l *permLog) states() string {
	var s []string
	for _, r := range l.lines {
		s = append(s, string(r.State)+":"+r.Service)
	}
	return strings.Join(s, ",")
}

type tccutil struct {
	mu    sync.Mutex
	calls [][]string
	exit  int
	err   string
	fail  error
	hook  func(args []string)
}

func (c *tccutil) install(t *testing.T) {
	t.Cleanup(SetResetForTest(func(args []string) (int, string, error) {
		c.mu.Lock()
		c.calls = append(c.calls, args)
		hook := c.hook
		c.mu.Unlock()
		if hook != nil {
			hook(args)
		}
		return c.exit, c.err, c.fail
	}))
}

func (c *tccutil) ran() [][]string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([][]string(nil), c.calls...)
}

// camera and microphone of Alpha, held in the person's database; the id of the
// camera row is written in another case than the app's own.
func resetSnapshot(t *testing.T, rows ...TCCRow) (*Snapshot, *fakeIndex) {
	t.Helper()
	ix := resetIndex()
	in := quietInputs(ix)
	in.Person = tccOK(PersonDB, rows...)
	return take(t, in), ix
}

func alphaRows() []TCCRow {
	return []TCCRow{
		{Service: "kTCCServiceCamera", Client: "COM.Example.ALPHA", Kind: KindBundle, State: AuthAllowed},
		{Service: "kTCCServiceMicrophone", Client: "com.example.alpha", Kind: KindBundle, State: AuthDenied},
	}
}

func goneReaders(o *ResetOptions) {
	o.Person = tccOK(PersonDB)
	o.System = tccOK(SystemDB)
	o.Protected = func(string) bool { return false }
	o.Generic = func(string) bool { return false }
}

func newOpts(ix *fakeIndex) ResetOptions {
	o := ResetOptions{Index: func(context.Context) (AppIndex, error) { return ix, nil }}
	goneReaders(&o)
	return o
}

func keyOf(s *Snapshot, id string) string {
	for _, a := range s.Apps {
		if a.ID == id {
			return a.Key
		}
	}
	return ""
}

func TestVetResetAcceptsOnlyOneResetOfOneService(t *testing.T) {
	good := [][]string{
		{"reset", "Camera", "com.example.alpha"},
		{"reset", "ScreenCapture", "org.example.app"},
		{"reset", "All", "com.example.alpha"},
	}
	for _, a := range good {
		if err := vetReset(a); err != nil {
			t.Errorf("%v: %v", a, err)
		}
	}
	bad := map[string][]string{
		"All without an id":             {"reset", "All"},
		"no service":                    {"reset"},
		"nothing":                       nil,
		"another verb":                  {"remove", "Camera", "com.example.alpha"},
		"an option as the id":           {"reset", "Camera", "-h.x"},
		"a long option as the id":       {"reset", "Camera", "--all.x"},
		"an option as service":          {"reset", "-a", "com.example.alpha"},
		"a service by its key":          {"reset", "kTCCServiceCamera", "com.example.alpha"},
		"a service not on file":         {"reset", "MadeUp", "com.example.alpha"},
		"a service not on Apple's page": {"reset", "Willow", "com.example.alpha"},
		"Apple's id":                    {"reset", "Camera", "com.apple.Safari"},
		"Apple's id in capitals":        {"reset", "Camera", "COM.APPLE.Safari"},
		"Preen's id":                    {"reset", "Camera", "dev.koushamad.preen"},
		"under Preen's id":              {"reset", "Camera", "dev.koushamad.preen.helper"},
		"an id with a space":            {"reset", "Camera", "com.example.al pha"},
		"an id with a bidi mark":        {"reset", "Camera", "com.example.‮alpha"},
		"an id with a NUL":              {"reset", "Camera", "com.example.alpha\x00"},
		"an id of one part":             {"reset", "Camera", "alpha"},
		"an extra argument":             {"reset", "Camera", "com.example.alpha", "--all"},
		"two services":                  {"reset", "Camera,Microphone", "com.example.alpha"},
	}
	for name, a := range bad {
		if err := vetReset(a); err == nil {
			t.Errorf("%s: %v was accepted", name, a)
		}
	}
}

func TestRunResetStartsOnlyWhatPassesTheCheck(t *testing.T) {
	var got [][]string
	start := func(ctx context.Context, id cmdID, binary string, args []string) (runOutput, error) {
		got = append(got, append([]string{string(id), binary}, args...))
		return runOutput{}, nil
	}
	if _, err := runReset(context.Background(), "Camera", "com.example.alpha", start); err != nil {
		t.Fatal(err)
	}
	for _, c := range [][2]string{{"All", ""}, {"Camera", "com.apple.Safari"}, {"Camera", "-h.x"}, {"Camera", "--all.x"}, {"Nope", "com.example.alpha"}, {"Camera", "dev.koushamad.preen"}} {
		if _, err := runReset(context.Background(), c[0], c[1], start); err == nil {
			t.Errorf("%v ran", c)
		}
	}
	want := [][]string{{"tccutil", "/usr/bin/tccutil", "reset", "Camera", "com.example.alpha"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%v", got)
	}
}

func TestResetRunsExactlyTheListsAndTheIdIsTheRowsOwn(t *testing.T) {
	snap, ix := resetSnapshot(t, alphaRows()...)
	var tc tccutil
	tc.install(t)
	var events []string
	tc.hook = func([]string) { events = append(events, "run") }
	l := &permLog{events: &events}
	res, err := ResetApp(context.Background(), l, snap.ID, keyOf(snap, "com.example.alpha"),
		[]string{"kTCCServiceCamera", "kTCCServiceMicrophone", "kTCCServiceCamera"}, newOpts(ix))
	if err != nil {
		t.Fatal(err)
	}
	want := [][]string{{"reset", "Camera", "COM.Example.ALPHA"}, {"reset", "Microphone", "com.example.alpha"}}
	if !reflect.DeepEqual(tc.ran(), want) {
		t.Fatalf("ran %v", tc.ran())
	}
	if res.State != ResetDone || len(res.Items) != 2 || res.App != "Alpha" {
		t.Fatalf("%+v", res)
	}
	for _, it := range res.Items {
		if it.State != ResetDone || it.Verified != records.VerifiedGone || !it.Ran || it.Exit != 0 {
			t.Errorf("%+v", it)
		}
	}
	// An asked line before each run, the outcome lines after the read back.
	wantEvents := []string{"log:asked:Camera", "run", "log:asked:Microphone", "run", "log:done:Camera", "log:done:Microphone"}
	if !reflect.DeepEqual(events, wantEvents) {
		t.Errorf("events %v", events)
	}
	if l.states() != "asked:Camera,asked:Microphone,done:Camera,done:Microphone" {
		t.Errorf("lines %s", l.states())
	}
	r := l.lines[2]
	if r.Action != "reset" || r.Via != records.ViaPerson || r.Snapshot != snap.ID || r.App != "Alpha" || r.BundleID != "COM.Example.ALPHA" ||
		r.Exit == nil || *r.Exit != 0 || r.Verified != records.VerifiedGone || !reflect.DeepEqual(r.Args, want[0]) {
		t.Errorf("line %+v", r)
	}
	if l.lines[0].Exit != nil || l.lines[0].Verified != "" {
		t.Errorf("the asked line holds an outcome: %+v", l.lines[0])
	}
}

func TestResetDryRunRunsAndWritesNothing(t *testing.T) {
	snap, ix := resetSnapshot(t, alphaRows()...)
	var tc tccutil
	tc.install(t)
	o := newOpts(ix)
	o.DryRun = true
	for i := 0; i < 2; i++ { // a dry run does not use anything up
		res, err := ResetApp(context.Background(), nil, snap.ID, keyOf(snap, "com.example.alpha"), []string{"kTCCServiceCamera", "kTCCServiceMicrophone"}, o)
		if err != nil || res.State != ResetDone || !res.DryRun || len(res.Items) != 2 {
			t.Fatalf("%+v %v", res, err)
		}
		if res.Items[0].Would != "tccutil reset Camera COM.Example.ALPHA" || res.Items[1].Would != "tccutil reset Microphone com.example.alpha" || res.Items[0].Ran {
			t.Errorf("%+v", res.Items)
		}
	}
	if len(tc.ran()) != 0 {
		t.Error("a dry run ran tccutil")
	}
}

func TestResetOfRowsThatMayNeverBeReset(t *testing.T) {
	rows := []TCCRow{
		{Service: "kTCCServiceAudioCapture", Client: "com.apple.Safari", Kind: KindBundle, State: AuthAllowed},
		{Service: "kTCCServiceSystemPolicyDownloadsFolder", Client: "dev.koushamad.preen", Kind: KindBundle, State: AuthAllowed},
		{Service: "kTCCServiceMicrophone", Client: "com.example.twin", Kind: KindBundle, State: AuthAllowed},
		{Service: "kTCCServiceCamera", Client: "/opt/tool", Kind: KindPath, State: AuthAllowed},
		{Service: "kTCCServiceMadeUp", Client: "com.example.alpha", Kind: KindBundle, State: AuthAllowed},
		{Service: "kTCCServiceWillow", Client: "com.example.alpha", Kind: KindBundle, State: AuthAllowed},
		{Service: "kTCCServiceCamera", Client: "com.example.alpha", Kind: KindBundle, State: AuthAllowed},
		{Service: "kTCCServicePhotos", Client: "com.example.beta", Kind: KindBundle, State: AuthAllowed},
		{Service: "kTCCServiceAppleEvents", Client: "com.example.alpha", Kind: KindBundle, State: AuthAllowed, Target: "com.example.beta", Indirect: "com.example.beta"},
	}
	snap, ix := resetSnapshot(t, rows...)
	var tc tccutil
	tc.install(t)
	l := &permLog{}
	o := newOpts(ix)
	o.Protected = func(id string) bool { return id == "com.example.beta" }
	type attempt struct {
		name, app, key, reason string
	}
	alphaKey := keyOf(snap, "com.example.alpha")
	// These rows are not tied to an app by a real snapshot. Each is tied to Alpha
	// by hand, so that ResetApp itself has to refuse them.
	forgeTie(t, snap.ID, "kTCCServiceAudioCapture", "com.apple.Safari", alphaKey, MatchID)
	forgeTie(t, snap.ID, "kTCCServiceSystemPolicyDownloadsFolder", "dev.koushamad.preen", alphaKey, MatchID)
	forgeTie(t, snap.ID, "kTCCServiceMicrophone", "com.example.twin", alphaKey, MatchID)
	for _, a := range []attempt{
		{"apple", alphaKey, "kTCCServiceAudioCapture", WhyApple},
		{"preen", alphaKey, "kTCCServiceSystemPolicyDownloadsFolder", "preen"},
		{"several apps", alphaKey, "kTCCServiceMicrophone", ReasonChangedApp},
		{"not described", keyOf(snap, "com.example.alpha"), "kTCCServiceMadeUp", "service-not-described"},
		{"not documented", keyOf(snap, "com.example.alpha"), "kTCCServiceWillow", "service-not-documented"},
		{"protected", keyOf(snap, "com.example.beta"), "kTCCServicePhotos", ReasonProtected},
	} {
		if a.app == "" || a.reason == "" {
			t.Fatalf("%s: no app key or no expected reason", a.name)
		}
		res, err := ResetApp(context.Background(), l, snap.ID, a.app, []string{a.key}, o)
		if err != nil {
			t.Fatalf("%s: %v", a.name, err)
		}
		if len(res.Items) != 1 || res.Items[0].State != ResetRefused || res.Items[0].Reason != a.reason {
			t.Errorf("%s: %+v", a.name, res)
		}
	}
	// The controlled side of an Automation row is the other app's permission.
	beta := keyOf(snap, "com.example.beta")
	res, _ := ResetApp(context.Background(), l, snap.ID, beta, []string{"kTCCServiceAppleEvents"}, o)
	if len(res.Items) != 1 || res.Items[0].State != ResetRefused {
		t.Errorf("controlled-by: %+v", res)
	}
	// A path client and a row that is not in the snapshot.
	alpha := keyOf(snap, "com.example.alpha")
	res, _ = ResetApp(context.Background(), l, snap.ID, alpha, []string{"kTCCServiceScreenCapture", "kTCCServiceCamera"}, o)
	if res.Items[0].Reason != ReasonNotInSnapshot {
		t.Errorf("not in the snapshot: %+v", res.Items[0])
	}
	if len(tc.ran()) != 1 || strings.Join(tc.ran()[0], " ") != "reset Camera com.example.alpha" {
		t.Errorf("ran %v: only the one permission that may be reset was run", tc.ran())
	}
	for _, line := range l.lines {
		if line.Service != "Camera" && line.State != records.PermissionRefused {
			t.Errorf("a line for something that was not reset: %+v", line)
		}
	}
}

// forgeTie ties the kept row of a service and client to the app of a key, as a
// snapshot would never do, so that the checks of ResetApp are the ones tested.
func forgeTie(t *testing.T, snapID, service, client, appKey, match string) {
	t.Helper()
	keepMu.Lock()
	defer keepMu.Unlock()
	for _, k := range kept {
		if k.snap.ID != snapID {
			continue
		}
		var app *AppRef
		for i := range k.snap.Apps {
			if k.snap.Apps[i].Key == appKey {
				app = &k.snap.Apps[i]
			}
		}
		for i := range k.snap.Rows {
			r := &k.snap.Rows[i]
			if r.Service == service && r.Client == client && app != nil {
				r.Section, r.AppKey, r.App, r.AppID, r.AppPath, r.Match = SectionApp, app.Key, app.Name, app.ID, app.Path, match
				return
			}
		}
	}
	t.Fatalf("no kept row %s %s", service, client)
}

func TestResetRefusesWhenNothingMayBeAsked(t *testing.T) {
	snap, ix := resetSnapshot(t, alphaRows()...)
	var tc tccutil
	tc.install(t)
	l := &permLog{}
	o := newOpts(ix)
	key := keyOf(snap, "com.example.alpha")
	cases := map[string]struct {
		snap, app string
		svc       []string
		reason    string
	}{
		"unknown snapshot": {"nothing", key, []string{"kTCCServiceCamera"}, ReasonStale},
		"unknown app":      {snap.ID, "a99", []string{"kTCCServiceCamera"}, ReasonNotInSnapshot},
		"no services":      {snap.ID, key, nil, ReasonNoServices},
	}
	for name, c := range cases {
		res, err := ResetApp(context.Background(), l, c.snap, c.app, c.svc, o)
		if err != nil || res.State != ResetRefused || res.Reason != c.reason {
			t.Errorf("%s: %+v %v", name, res, err)
		}
	}
	// As root nothing is reset.
	defer SetEffectiveUIDForTest(0)()
	res, _ := ResetApp(context.Background(), l, snap.ID, key, []string{"kTCCServiceCamera"}, o)
	if res.State != ResetRefused || res.Reason != ReasonRoot {
		t.Errorf("root: %+v", res)
	}
	if len(tc.ran()) != 0 || len(l.lines) != 0 {
		t.Errorf("ran %v, lines %v", tc.ran(), l.lines)
	}
}

func TestResetOfAnOldSnapshotIsRefused(t *testing.T) {
	snap, ix := resetSnapshot(t, alphaRows()...)
	var tc tccutil
	tc.install(t)
	defer SetKeepClockForTest(func() time.Time { return time.Now().Add(16 * time.Minute) })()
	res, _ := ResetApp(context.Background(), &permLog{}, snap.ID, keyOf(snap, "com.example.alpha"), []string{"kTCCServiceCamera"}, newOpts(ix))
	if res.State != ResetRefused || res.Reason != ReasonStale || len(tc.ran()) != 0 {
		t.Errorf("%+v", res)
	}
}

// The second look reads the installed apps again: an id that now belongs to
// another app, to two apps, or that cannot be tied with a complete index, is not
// reset.
func TestResetSecondLookRefusesWhatChanged(t *testing.T) {
	for name, change := range map[string]func(ix *fakeIndex){
		"the app moved": func(ix *fakeIndex) { ix.list[0].Path = "/Applications/Elsewhere/Alpha.app" },
		"a second copy": func(ix *fakeIndex) {
			ix.list = append(ix.list, app("/Applications/Copy/Alpha.app", "com.example.alpha"))
		},
		"the app is gone": func(ix *fakeIndex) { ix.list = ix.list[1:] },
		"the id changed":  func(ix *fakeIndex) { ix.list[0].BundleID = "com.example.renamed" },
	} {
		t.Run(name, func(t *testing.T) {
			snap, ix := resetSnapshot(t, alphaRows()...)
			var tc tccutil
			tc.install(t)
			l := &permLog{}
			key := keyOf(snap, "com.example.alpha")
			change(ix)
			res, err := ResetApp(context.Background(), l, snap.ID, key, []string{"kTCCServiceCamera"}, newOpts(ix))
			if err != nil || len(res.Items) != 1 || res.Items[0].State != ResetRefused || len(tc.ran()) != 0 || len(l.lines) != 0 {
				t.Errorf("%+v %v ran %v", res, err, tc.ran())
			}
		})
	}
	t.Run("the list of apps cannot be read", func(t *testing.T) {
		snap, ix := resetSnapshot(t, alphaRows()...)
		var tc tccutil
		tc.install(t)
		o := newOpts(ix)
		o.Index = func(context.Context) (AppIndex, error) { return nil, errors.New("no apps") }
		res, _ := ResetApp(context.Background(), &permLog{}, snap.ID, keyOf(snap, "com.example.alpha"), []string{"kTCCServiceCamera"}, o)
		if res.State != ResetRefused || len(tc.ran()) != 0 {
			t.Errorf("%+v", res)
		}
	})
	t.Run("a nested id with an incomplete index", func(t *testing.T) {
		snap, ix := resetSnapshot(t, TCCRow{Service: "kTCCServiceCamera", Client: "com.example.alpha.helper", Kind: KindBundle, State: AuthAllowed})
		var tc tccutil
		tc.install(t)
		ix.incomplete = []string{"a folder could not be read"}
		res, _ := ResetApp(context.Background(), &permLog{}, snap.ID, keyOf(snap, "com.example.alpha"), []string{"kTCCServiceCamera"}, newOpts(ix))
		if len(res.Items) != 1 || res.Items[0].State != ResetRefused || len(tc.ran()) != 0 {
			t.Errorf("%+v", res)
		}
	})
}

func TestResetOfANestedIDUsesTheRowsOwnID(t *testing.T) {
	snap, ix := resetSnapshot(t, TCCRow{Service: "kTCCServiceCamera", Client: "com.example.alpha.helper", Kind: KindBundle, State: AuthAllowed})
	var tc tccutil
	tc.install(t)
	res, err := ResetApp(context.Background(), &permLog{}, snap.ID, keyOf(snap, "com.example.alpha"), []string{"kTCCServiceCamera"}, newOpts(ix))
	if err != nil || res.State != ResetDone || !reflect.DeepEqual(tc.ran(), [][]string{{"reset", "Camera", "com.example.alpha.helper"}}) {
		t.Errorf("%+v %v %v", res, err, tc.ran())
	}
}

func TestResetReadBack(t *testing.T) {
	still := func(w Which, service, client string) func(context.Context) TCCResult {
		return tccOK(w, TCCRow{Service: service, Client: client, Kind: KindBundle, State: AuthAllowed})
	}
	cases := map[string]struct {
		person, system func(context.Context) TCCResult
		service        string
		state, reason  string
		verified       string
		lineState      records.PermissionState
	}{
		"gone":             {tccOK(PersonDB), tccOK(SystemDB), "kTCCServiceCamera", ResetDone, "", records.VerifiedGone, records.PermissionDone},
		"still there":      {still(PersonDB, "kTCCServiceCamera", "COM.example.alpha"), tccOK(SystemDB), "kTCCServiceCamera", ResetFailed, ReasonResetLeft, records.VerifiedStillThere, records.PermissionFailed},
		"database unknown": {tccUnknown(PersonDB, ReasonNoAccess), tccOK(SystemDB), "kTCCServiceCamera", ResetDone, ReasonUnverified, records.VerifiedUnknown, records.PermissionDone},
		"may be behind": {func(context.Context) TCCResult {
			r := tccOK(PersonDB)(context.Background())
			r.MayBeBehind = true
			return r
		}, tccOK(SystemDB), "kTCCServiceCamera", ResetDone, ReasonUnverified, records.VerifiedUnknown, records.PermissionDone},
		"other database unknown does not matter":  {tccOK(PersonDB), tccUnknown(SystemDB, ReasonNoAccess), "kTCCServiceCamera", ResetDone, "", records.VerifiedGone, records.PermissionDone},
		"still there although another is unknown": {still(PersonDB, "kTCCServiceCamera", "com.example.alpha"), tccUnknown(SystemDB, ReasonNoAccess), "kTCCServiceCamera", ResetFailed, ReasonResetLeft, records.VerifiedStillThere, records.PermissionFailed},
		"a row of another id":                     {tccOK(PersonDB, TCCRow{Service: "kTCCServiceCamera", Client: "com.example.beta", Kind: KindBundle}), tccOK(SystemDB), "kTCCServiceCamera", ResetDone, "", records.VerifiedGone, records.PermissionDone},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			snap, ix := resetSnapshot(t, alphaRows()...)
			var tc tccutil
			tc.install(t)
			l := &permLog{}
			o := newOpts(ix)
			o.Person, o.System = c.person, c.system
			res, err := ResetApp(context.Background(), l, snap.ID, keyOf(snap, "com.example.alpha"), []string{c.service}, o)
			if err != nil || len(res.Items) != 1 {
				t.Fatalf("%+v %v", res, err)
			}
			it := res.Items[0]
			if it.State != c.state || it.Reason != c.reason || it.Verified != c.verified {
				t.Errorf("%+v", it)
			}
			if got := l.lines[len(l.lines)-1]; got.State != c.lineState || got.Verified != c.verified {
				t.Errorf("line %+v", got)
			}
			if c.verified == records.VerifiedUnknown && it.Detail != "macOS took the reset; Preen could not check it" {
				t.Errorf("detail %q", it.Detail)
			}
		})
	}
}

func TestVerifyGoneReadsBothDatabases(t *testing.T) {
	ctx := context.Background()
	screen, _ := ServiceByShort("ScreenCapture") // Where: system
	camera, _ := ServiceByShort("Camera")        // Where: person
	either, _ := ServiceByShort("SystemPolicyAppBundles")
	row := func(svc Service) TCCRow {
		return TCCRow{Service: svc.Key, Client: "com.example.alpha", Kind: KindBundle, State: AuthAllowed}
	}
	behind := func(w Which, rows ...TCCRow) TCCResult {
		r := tccOK(w, rows...)(ctx)
		r.MayBeBehind = true
		return r
	}
	cases := []struct {
		name           string
		svc            Service
		hp, hs         bool
		person, system TCCResult
		want           string
	}{
		{"a system service left in the person's database", screen, false, true, tccOK(PersonDB, row(screen))(ctx), tccOK(SystemDB)(ctx), records.VerifiedStillThere},
		{"a person service left in the system database", camera, true, false, tccOK(PersonDB)(ctx), tccOK(SystemDB, row(camera))(ctx), records.VerifiedStillThere},
		{"a system service left in the system database", screen, false, true, tccOK(PersonDB)(ctx), tccOK(SystemDB, row(screen))(ctx), records.VerifiedStillThere},
		{"the row was held by the database that cannot be read", screen, false, true, tccOK(PersonDB)(ctx), tccUnknown(SystemDB, ReasonNoAccess)(ctx), records.VerifiedUnknown},
		{"the other database cannot be read", screen, false, true, tccUnknown(PersonDB, ReasonNoAccess)(ctx), tccOK(SystemDB)(ctx), records.VerifiedGone},
		{"either database", either, true, false, tccOK(PersonDB)(ctx), tccUnknown(SystemDB, ReasonNoAccess)(ctx), records.VerifiedUnknown},
		{"a row in a database that may be behind", camera, true, false, behind(PersonDB, row(camera)), tccOK(SystemDB)(ctx), records.VerifiedUnknown},
		{"a row in a database that is not behind wins", camera, true, false, behind(PersonDB, row(camera)), tccOK(SystemDB, row(camera))(ctx), records.VerifiedStillThere},
		{"no row in a database that may be behind", camera, true, false, behind(PersonDB), tccOK(SystemDB)(ctx), records.VerifiedUnknown},
		{"gone everywhere", camera, true, false, tccOK(PersonDB)(ctx), tccOK(SystemDB)(ctx), records.VerifiedGone},
	}
	for _, c := range cases {
		if got := verifyGone(c.svc, "com.example.alpha", c.hp, c.hs, c.person, c.system); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
}

// A row that sits in the system database for a service the table lists under
// the person's is found through ResetApp, whatever Where says.
func TestResetReadsBothDatabasesWhateverWhereSays(t *testing.T) {
	snap, ix := resetSnapshot(t, alphaRows()...)
	var tc tccutil
	tc.install(t)
	o := newOpts(ix)
	o.System = tccOK(SystemDB, TCCRow{Service: "kTCCServiceCamera", Client: "com.example.alpha", Kind: KindBundle})
	res, _ := ResetApp(context.Background(), &permLog{}, snap.ID, keyOf(snap, "com.example.alpha"), []string{"kTCCServiceCamera"}, o)
	if len(res.Items) != 1 || res.Items[0].Verified != records.VerifiedStillThere || res.Items[0].Reason != ReasonResetLeft {
		t.Errorf("%+v", res)
	}
}

func TestResetOfAProtectedAppsHelperIDIsRefused(t *testing.T) {
	ix := resetIndex()
	ix.list = append(ix.list, app("/Applications/Sec.app", "com.vendor.sec", "com.vendor.sec.agent"))
	in := quietInputs(ix)
	in.Person = tccOK(PersonDB, TCCRow{Service: "kTCCServiceCamera", Client: "com.vendor.sec.agent", Kind: KindBundle, State: AuthAllowed})
	snap := take(t, in)
	var tc tccutil
	tc.install(t)
	o := newOpts(ix)
	o.Protected = func(id string) bool { return id == "com.vendor.sec" }
	l := &permLog{}
	res, _ := ResetApp(context.Background(), l, snap.ID, keyOf(snap, "com.vendor.sec"), []string{"kTCCServiceCamera"}, o)
	if len(res.Items) != 1 || res.Items[0].State != ResetRefused || res.Items[0].Reason != ReasonProtected || len(tc.ran()) != 0 || len(l.lines) != 0 {
		t.Errorf("%+v ran %v", res, tc.ran())
	}
}

func TestResetOfAGenericNestedIDIsRefused(t *testing.T) {
	snap, ix := resetSnapshot(t, TCCRow{Service: "kTCCServiceCamera", Client: "com.example.alpha.helper", Kind: KindBundle, State: AuthAllowed})
	var tc tccutil
	tc.install(t)
	o := newOpts(ix)
	o.Generic = func(id string) bool { return id == "com.example.alpha.helper" }
	res, _ := ResetApp(context.Background(), &permLog{}, snap.ID, keyOf(snap, "com.example.alpha"), []string{"kTCCServiceCamera"}, o)
	if len(res.Items) != 1 || res.Items[0].State != ResetRefused || res.Items[0].Reason != ReasonGeneric || len(tc.ran()) != 0 {
		t.Errorf("%+v", res)
	}
	// The app's own id is exact, so the list of generic ids does not apply to it.
	snap2, ix2 := resetSnapshot(t, alphaRows()...)
	o2 := newOpts(ix2)
	o2.Generic = func(string) bool { return true }
	res, _ = ResetApp(context.Background(), &permLog{}, snap2.ID, keyOf(snap2, "com.example.alpha"), []string{"kTCCServiceCamera"}, o2)
	if len(res.Items) != 1 || res.Items[0].State != ResetDone {
		t.Errorf("%+v", res)
	}
}

func TestEffectiveUIDDefaultsToTheEffectiveUser(t *testing.T) {
	if effectiveUID() != uint32(os.Geteuid()) {
		t.Error("the default is not the effective user")
	}
}

func TestResetFailures(t *testing.T) {
	t.Run("a status other than zero", func(t *testing.T) {
		snap, ix := resetSnapshot(t, alphaRows()...)
		tc := &tccutil{exit: 70, err: "tccutil: No such bundle identifier \"x\"\nsecond line"}
		tc.install(t)
		l := &permLog{}
		res, _ := ResetApp(context.Background(), l, snap.ID, keyOf(snap, "com.example.alpha"), []string{"kTCCServiceCamera"}, newOpts(ix))
		it := res.Items[0]
		if res.State != ResetFailed || it.State != ResetFailed || it.Reason != ReasonResetFailed || it.Exit != 70 || !it.Ran ||
			!strings.Contains(it.Detail, "No such bundle identifier") || strings.Contains(it.Detail, "second line") || it.Verified != "" {
			t.Errorf("%+v", res)
		}
		if got := l.lines[len(l.lines)-1]; got.State != records.PermissionFailed || got.Exit == nil || *got.Exit != 70 {
			t.Errorf("line %+v", got)
		}
	})
	t.Run("its text is escaped and short", func(t *testing.T) {
		snap, ix := resetSnapshot(t, alphaRows()...)
		tc := &tccutil{exit: 1, err: "bad ‮ text " + strings.Repeat("x", 500)}
		tc.install(t)
		res, _ := ResetApp(context.Background(), &permLog{}, snap.ID, keyOf(snap, "com.example.alpha"), []string{"kTCCServiceCamera"}, newOpts(ix))
		d := res.Items[0].Detail
		if len(d) > 260 || !cleanText(d) || !strings.Contains(d, `\u{202E}`) {
			t.Errorf("%q", d)
		}
	})
	t.Run("no program", func(t *testing.T) {
		snap, ix := resetSnapshot(t, alphaRows()...)
		tc := &tccutil{fail: errors.New("not vetted")}
		tc.install(t)
		res, _ := ResetApp(context.Background(), &permLog{}, snap.ID, keyOf(snap, "com.example.alpha"), []string{"kTCCServiceCamera"}, newOpts(ix))
		if it := res.Items[0]; it.State != ResetFailed || it.Reason != ReasonNoProgram || it.Ran || it.Exit != -1 {
			t.Errorf("%+v", it)
		}
	})
	t.Run("with no stub nothing can be reset", func(t *testing.T) {
		snap, ix := resetSnapshot(t, alphaRows()...)
		res, _ := ResetApp(context.Background(), &permLog{}, snap.ID, keyOf(snap, "com.example.alpha"), []string{"kTCCServiceCamera"}, newOpts(ix))
		if it := res.Items[0]; it.State != ResetFailed || it.Ran {
			t.Errorf("%+v", it)
		}
	})
}

func TestResetLogFailures(t *testing.T) {
	t.Run("the asked line", func(t *testing.T) {
		snap, ix := resetSnapshot(t, alphaRows()...)
		var tc tccutil
		tc.install(t)
		l := &permLog{failOn: map[records.PermissionState]bool{records.PermissionAsked: true}}
		res, err := ResetApp(context.Background(), l, snap.ID, keyOf(snap, "com.example.alpha"), []string{"kTCCServiceCamera", "kTCCServiceMicrophone"}, newOpts(ix))
		if !errors.Is(err, ErrLog) || res.State != ResetFailed || res.Reason != ReasonLogFailed || len(res.Items) != 2 {
			t.Fatalf("%+v %v", res, err)
		}
		if len(tc.ran()) != 0 {
			t.Errorf("something was run without its line: %v", tc.ran())
		}
		if res.Items[0].Reason != ReasonLogFailed || res.Items[1].Reason != ReasonNotRun || res.Items[0].Ran || res.Items[1].Ran {
			t.Errorf("%+v", res.Items)
		}
	})
	t.Run("the asked line of the second", func(t *testing.T) {
		snap, ix := resetSnapshot(t, alphaRows()...)
		var tc tccutil
		tc.install(t)
		l := &permLog{}
		count := 0
		fl := failingNth{l: l, n: 2, count: &count}
		res, err := ResetApp(context.Background(), fl, snap.ID, keyOf(snap, "com.example.alpha"), []string{"kTCCServiceCamera", "kTCCServiceMicrophone"}, newOpts(ix))
		if !errors.Is(err, ErrLog) || len(tc.ran()) != 1 || len(res.Items) != 2 || !res.Items[0].Ran || res.Items[1].Ran {
			t.Fatalf("%+v %v ran %v", res, err, tc.ran())
		}
	})
	t.Run("the outcome line", func(t *testing.T) {
		snap, ix := resetSnapshot(t, alphaRows()...)
		var tc tccutil
		tc.install(t)
		l := &permLog{failOn: map[records.PermissionState]bool{records.PermissionDone: true}}
		res, err := ResetApp(context.Background(), l, snap.ID, keyOf(snap, "com.example.alpha"), []string{"kTCCServiceCamera"}, newOpts(ix))
		if !errors.Is(err, ErrLog) || len(tc.ran()) != 1 || res.Items[0].Verified != records.VerifiedGone || !strings.Contains(res.Items[0].Detail, "could not be written") {
			t.Errorf("%+v %v", res, err)
		}
	})
	t.Run("no log, no real run", func(t *testing.T) {
		snap, ix := resetSnapshot(t, alphaRows()...)
		var tc tccutil
		tc.install(t)
		if _, err := ResetApp(context.Background(), nil, snap.ID, keyOf(snap, "com.example.alpha"), []string{"kTCCServiceCamera"}, newOpts(ix)); err == nil {
			t.Error("a real reset without a log")
		}
		if len(tc.ran()) != 0 {
			t.Error("ran")
		}
	})
}

// failingNth is a log whose nth asked line fails.
type failingNth struct {
	l     *permLog
	n     int
	count *int
}

func (f failingNth) AppendPermission(r records.PermissionRecord) error {
	if r.State == records.PermissionAsked {
		*f.count++
		if *f.count == f.n {
			return errors.New("disk full")
		}
	}
	return f.l.AppendPermission(r)
}

func TestResetCancelledBeforeAnything(t *testing.T) {
	snap, ix := resetSnapshot(t, alphaRows()...)
	var tc tccutil
	tc.install(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := ResetApp(ctx, &permLog{}, snap.ID, keyOf(snap, "com.example.alpha"), []string{"kTCCServiceCamera"}, newOpts(ix)); err == nil {
		t.Error("a cancelled context ran")
	}
	if len(tc.ran()) != 0 {
		t.Error("ran")
	}
}

// An item stopped by a cancelled context has no line "asked", so it gets no
// outcome line either.
func TestResetCancelledInTheMiddleWritesNoOutcomeWithoutAsked(t *testing.T) {
	snap, ix := resetSnapshot(t, alphaRows()...)
	var tc tccutil
	ctx, cancel := context.WithCancel(context.Background())
	tc.hook = func([]string) { cancel() }
	tc.install(t)
	l := &permLog{}
	res, err := ResetApp(ctx, l, snap.ID, keyOf(snap, "com.example.alpha"), []string{"kTCCServiceCamera", "kTCCServiceMicrophone"}, newOpts(ix))
	if err != nil || len(res.Items) != 2 || res.Items[1].Reason != ReasonNotRun || res.Items[1].Ran {
		t.Fatalf("%+v %v", res, err)
	}
	if got := l.states(); got != "asked:Camera,done:Camera" {
		t.Errorf("lines %s", got)
	}
	if len(tc.ran()) != 1 {
		t.Errorf("ran %v", tc.ran())
	}
}

func TestFirstLine(t *testing.T) {
	if firstLine("", "  \n") != "tccutil gave no text" || firstLine("a\nb") != "a" || firstLine("", "x\r\ny") != "x" {
		t.Error("firstLine")
	}
}

func TestResetWhyWords(t *testing.T) {
	ok := Row{Source: SourcePersonTCC, Service: "kTCCServiceCamera", ClientKind: KindBundle, Client: "com.example.alpha", Tie: Tie{Section: SectionApp, Match: MatchID}}
	if resetWhy(&ok) != "" || !resetEligible(&ok) {
		t.Fatal("a good row is refused")
	}
	for name, mod := range map[string]func(r *Row){
		"preen":         func(r *Row) { r.Client = "dev.koushamad.preen.x" },
		"apple":         func(r *Row) { r.Client = "com.apple.x" },
		"path":          func(r *Row) { r.ClientKind = KindPath },
		"not tied":      func(r *Row) { r.Section = SectionGone },
		"declared tie":  func(r *Row) { r.Match = MatchStartup },
		"startup row":   func(r *Row) { r.Source = SourceStartup },
		"controlled by": func(r *Row) { r.Role = RoleControlledBy },
		"an option":     func(r *Row) { r.Client = "-h.x" },
		"long option":   func(r *Row) { r.Client = "--all.x" },
	} {
		r := ok
		mod(&r)
		if resetWhy(&r) == "" {
			t.Errorf("%s was eligible", name)
		}
	}
}
