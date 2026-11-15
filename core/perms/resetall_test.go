//go:build preentest

package perms

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"gitlab.com/koushamad/preen/core/apps"
	"gitlab.com/koushamad/preen/core/records"
)

// Nothing here runs a real tccutil: every run goes through SetResetForTest.

func allSnapshot(t *testing.T, extra ...apps.App) (*Snapshot, *fakeIndex) {
	t.Helper()
	ix := resetIndex()
	ix.list = append(ix.list, extra...)
	in := quietInputs(ix)
	in.Person = tccUnknown(PersonDB, ReasonNoAccess)
	in.System = tccUnknown(SystemDB, ReasonNoAccess)
	rows := []TCCRow{}
	_ = rows
	s := take(t, in)
	// With no readable database no row ties an app, so the snapshot has no apps.
	// The test puts the apps in by hand, as a snapshot with rows would.
	keepMu.Lock()
	for _, k := range kept {
		if k.snap.ID == s.ID {
			for _, a := range ix.list {
				k.snap.Apps = append(k.snap.Apps, AppRef{Key: "x" + a.Name, Name: a.Name, ID: a.BundleID, Path: a.Path})
			}
		}
	}
	keepMu.Unlock()
	s2, _ := Find(s.ID)
	return s2, ix
}

func TestResetAllRunsExactlyOneListWithTheFreshId(t *testing.T) {
	snap, ix := allSnapshot(t)
	var tc tccutil
	tc.install(t)
	var events []string
	tc.hook = func([]string) { events = append(events, "run") }
	l := &permLog{events: &events}
	o := newOpts(ix)
	o.Plan = "plan-9"
	res, err := ResetAllApp(context.Background(), l, snap.ID, "xAlpha", o)
	if err != nil {
		t.Fatal(err)
	}
	if want := [][]string{{"reset", "All", "com.example.alpha"}}; !reflect.DeepEqual(tc.ran(), want) {
		t.Fatalf("ran %v", tc.ran())
	}
	if res.State != ResetDone || len(res.Items) != 1 || res.Items[0].Verified != records.VerifiedUnknown || !res.Items[0].Ran {
		t.Fatalf("%+v", res)
	}
	if want := []string{"log:asked:All", "run", "log:done:All"}; !reflect.DeepEqual(events, want) {
		t.Errorf("events %v", events)
	}
	r := l.lines[1]
	if r.Service != "All" || r.Plan != "plan-9" || r.Snapshot != "" || r.Verified != records.VerifiedUnknown || r.BundleID != "com.example.alpha" ||
		r.Exit == nil || *r.Exit != 0 || r.Via != records.ViaPerson || l.lines[0].Verified != "" {
		t.Errorf("line %+v", r)
	}
}

func TestResetAllDryRunNamesTheCommandAndRunsNothing(t *testing.T) {
	snap, ix := allSnapshot(t)
	var tc tccutil
	tc.install(t)
	o := newOpts(ix)
	o.DryRun = true
	res, err := ResetAllApp(context.Background(), nil, snap.ID, "xAlpha", o)
	if err != nil || res.State != ResetDone || !res.DryRun || len(res.Items) != 1 || res.Items[0].Would != "tccutil reset All com.example.alpha" || res.Items[0].Ran {
		t.Fatalf("%+v %v", res, err)
	}
	if len(tc.ran()) != 0 {
		t.Error("a dry run ran tccutil")
	}
}

func TestResetAllRefusals(t *testing.T) {
	preen := app("/Applications/Preen.app", "dev.koushamad.preen")
	deep := app("/Applications/Utilities/Deep.app", "com.example.deep")
	deep.Depth = 2
	for _, tc := range []struct {
		name   string
		key    string
		extra  []apps.App
		mutate func(ix *fakeIndex, o *ResetOptions)
		reason string
	}{
		{"apple", "xSafari", nil, nil, WhyApple},
		{"preen", "xPreen", []apps.App{preen}, nil, "preen"},
		{"protected", "xAlpha", nil, func(_ *fakeIndex, o *ResetOptions) { o.Protected = func(string) bool { return true } }, ReasonProtected},
		{"generic", "xAlpha", nil, func(_ *fakeIndex, o *ResetOptions) { o.Generic = func(string) bool { return true } }, ReasonGeneric},
		{"not top level", "xDeep", []apps.App{deep}, nil, ReasonNotTopLevel},
		{"another copy by id", "xAlpha", nil, func(ix *fakeIndex, _ *ResetOptions) {
			ix.list = append(ix.list, app("/Volumes/X/Alpha.app", "com.example.alpha"))
		}, ReasonSeveralCopies},
		{"nested in another bundle", "xAlpha", nil, func(ix *fakeIndex, _ *ResetOptions) {
			ix.list = append(ix.list, app("/Applications/Gamma.app", "com.example.gamma", "com.example.alpha"))
		}, ReasonSeveralCopies},
		{"moved", "xAlpha", nil, func(ix *fakeIndex, _ *ResetOptions) {
			for i := range ix.list {
				if ix.list[i].Name == "Alpha" {
					ix.list[i].Path = "/Applications/Elsewhere/Alpha.app"
				}
			}
		}, ReasonChangedApp},
		{"index incomplete", "xAlpha", nil, func(ix *fakeIndex, _ *ResetOptions) { ix.incomplete = []string{"/Applications"} }, ReasonIndexUnsure},
		{"unknown key", "nope", nil, nil, ReasonNotInSnapshot},
	} {
		t.Run(tc.name, func(t *testing.T) {
			snap, ix := allSnapshot(t, tc.extra...)
			var c tccutil
			c.install(t)
			o := newOpts(ix)
			if tc.mutate != nil {
				tc.mutate(ix, &o)
			}
			l := &permLog{}
			res, err := ResetAllApp(context.Background(), l, snap.ID, tc.key, o)
			if err != nil || res.State != ResetRefused || res.Reason != tc.reason {
				t.Fatalf("%+v %v, want refused %s", res, err, tc.reason)
			}
			if len(c.ran()) != 0 || len(l.lines) != 0 {
				t.Errorf("ran %v lines %v", c.ran(), l.lines)
			}
		})
	}
}

func TestResetAllIsNeverRunAsRoot(t *testing.T) {
	snap, ix := allSnapshot(t)
	var tc tccutil
	tc.install(t)
	t.Cleanup(SetEffectiveUIDForTest(0))
	res, _ := ResetAllApp(context.Background(), &permLog{}, snap.ID, "xAlpha", newOpts(ix))
	if res.Reason != ReasonRoot || len(tc.ran()) != 0 {
		t.Errorf("%+v %v", res, tc.ran())
	}
}

func TestResetAllLogAndFailures(t *testing.T) {
	snap, ix := allSnapshot(t)
	var tc tccutil
	tc.install(t)
	// The asked line fails: nothing runs.
	l := &permLog{failOn: map[records.PermissionState]bool{records.PermissionAsked: true}}
	res, err := ResetAllApp(context.Background(), l, snap.ID, "xAlpha", newOpts(ix))
	if !errors.Is(err, ErrLog) || res.State != ResetFailed || len(tc.ran()) != 0 {
		t.Fatalf("%+v %v %v", res, err, tc.ran())
	}
	// tccutil fails.
	tc.exit, tc.err = 1, "No such bundle identifier\nmore"
	l = &permLog{}
	res, err = ResetAllApp(context.Background(), l, snap.ID, "xAlpha", newOpts(ix))
	if err != nil || res.State != ResetFailed || res.Items[0].Detail != "No such bundle identifier" || res.Items[0].Exit != 1 {
		t.Fatalf("%+v %v", res, err)
	}
	if l.states() != "asked:All,failed:All" || l.lines[1].Verified != "" {
		t.Errorf("lines %s %+v", l.states(), l.lines[1])
	}
	// No log at all is refused unless it is a dry run.
	if _, err := ResetAllApp(context.Background(), nil, snap.ID, "xAlpha", newOpts(ix)); err == nil {
		t.Error("no log accepted")
	}
}

// All never goes through ResetApp: it is not a key of the service table.
func TestAllIsNotAServiceOfTheTable(t *testing.T) {
	if _, ok := ServiceByShort("All"); ok {
		t.Error("All is in the table")
	}
	if _, ok := ServiceByKey("kTCCServiceAll"); ok {
		t.Error("All is in the table")
	}
	snap, ix := resetSnapshot(t, alphaRows()...)
	var tc tccutil
	tc.install(t)
	res, _ := ResetApp(context.Background(), &permLog{}, snap.ID, keyOf(snap, "com.example.alpha"), []string{"All", "kTCCServiceAll"}, newOpts(ix))
	for _, it := range res.Items {
		if it.State != ResetRefused {
			t.Errorf("%+v", it)
		}
	}
	if len(tc.ran()) != 0 || strings.Contains(strings.Join(tcFlat(tc.ran()), " "), "All") {
		t.Errorf("ran %v", tc.ran())
	}
}

func tcFlat(c [][]string) []string {
	var out []string
	for _, a := range c {
		out = append(out, a...)
	}
	return out
}

// ResetApp, whose behaviour is unchanged, refuses a service of an app whose id
// another installed copy now carries.
func TestResetAppRefusesWhenAnotherCopyAppeared(t *testing.T) {
	snap, ix := resetSnapshot(t, alphaRows()...)
	var tc tccutil
	tc.install(t)
	ix.list = append(ix.list, app("/Volumes/X/Alpha.app", "com.example.alpha"))
	res, _ := ResetApp(context.Background(), &permLog{}, snap.ID, keyOf(snap, "com.example.alpha"), []string{"kTCCServiceCamera"}, newOpts(ix))
	if len(res.Items) != 1 || res.Items[0].State != ResetRefused || len(tc.ran()) != 0 {
		t.Errorf("%+v %v", res, tc.ran())
	}
}
