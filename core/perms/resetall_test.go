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

const alphaPath = "/Applications/Alpha.app"

// allIndex is the index of the tests; no snapshot is taken, since a reset of all
// finds its app by the folder alone.
func allIndex(extra ...apps.App) *fakeIndex {
	ix := resetIndex()
	ix.list = append(ix.list, extra...)
	return ix
}

// allOpts are the options of a reset of all: no privacy database can be read.
func allOpts(ix *fakeIndex) ResetOptions {
	o := newOpts(ix)
	o.Person = tccUnknown(PersonDB, ReasonNoAccess)
	o.System = tccUnknown(SystemDB, ReasonNoAccess)
	return o
}

// The app is in no snapshot at all: a reset of all needs none.
func TestResetAllRunsExactlyOneListWithTheFreshId(t *testing.T) {
	ix := allIndex()
	var tc tccutil
	tc.install(t)
	var events []string
	tc.hook = func([]string) { events = append(events, "run") }
	l := &permLog{events: &events}
	o := allOpts(ix)
	o.Plan = "plan-9"
	o.ExpectID = "COM.example.alpha"
	res, err := ResetAllApp(context.Background(), l, alphaPath, o)
	if err != nil {
		t.Fatal(err)
	}
	if want := [][]string{{"reset", "All", "com.example.alpha"}}; !reflect.DeepEqual(tc.ran(), want) {
		t.Fatalf("ran %v", tc.ran())
	}
	if res.State != ResetDone || len(res.Items) != 1 || res.Items[0].Verified != records.VerifiedUnknown || !res.Items[0].Ran {
		t.Fatalf("%+v", res)
	}
	if !strings.Contains(res.Items[0].Detail, "permissions of its helpers may remain") {
		t.Errorf("detail %q", res.Items[0].Detail)
	}
	if want := []string{"log:asked:All", "run", "log:done:All"}; !reflect.DeepEqual(events, want) {
		t.Errorf("events %v", events)
	}
	r := l.lines[1]
	if r.Service != "All" || r.Plan != "plan-9" || r.Snapshot != "" || r.Verified != records.VerifiedUnknown || r.BundleID != "com.example.alpha" ||
		r.App != "Alpha" || r.Exit == nil || *r.Exit != 0 || r.Via != records.ViaPerson || l.lines[0].Verified != "" {
		t.Errorf("line %+v", r)
	}
}

func TestResetAllDryRunNamesTheCommandAndRunsNothing(t *testing.T) {
	ix := allIndex()
	var tc tccutil
	tc.install(t)
	o := allOpts(ix)
	o.DryRun = true
	res, err := ResetAllApp(context.Background(), nil, alphaPath, o)
	if err != nil || res.State != ResetDone || !res.DryRun || len(res.Items) != 1 || res.Items[0].Would != "tccutil reset All com.example.alpha" || res.Items[0].Ran {
		t.Fatalf("%+v %v", res, err)
	}
	if !strings.Contains(res.Items[0].Detail, "helpers may remain") {
		t.Errorf("detail %q", res.Items[0].Detail)
	}
	if len(tc.ran()) != 0 {
		t.Error("a dry run ran tccutil")
	}
}

func TestResetAllRefusals(t *testing.T) {
	preen := app("/Applications/Preen.app", "dev.koushamad.preen")
	deep := app("/Applications/Utilities/Deep.app", "com.example.deep")
	deep.Depth, deep.Offerable = 3, false
	system := app("/System/Applications/Sys.app", "com.example.sys")
	system.System = true
	linked := app("/Applications/Linked.app", "com.example.linked")
	linked.FromLink = true
	badID := app("/Applications/Bad.app", "-com.example.bad")
	shape := app("/Applications/Shape.app", "notanid")
	for _, tc := range []struct {
		name   string
		path   string
		extra  []apps.App
		mutate func(ix *fakeIndex, o *ResetOptions)
		reason string
	}{
		{"apple", "/Applications/Safari.app", nil, nil, WhyApple},
		{"preen", preen.Path, []apps.App{preen}, nil, "preen"},
		{"protected", alphaPath, nil, func(_ *fakeIndex, o *ResetOptions) { o.Protected = func(string) bool { return true } }, ReasonProtected},
		{"generic", alphaPath, nil, func(_ *fakeIndex, o *ResetOptions) { o.Generic = func(string) bool { return true } }, ReasonGeneric},
		{"not offerable", deep.Path, []apps.App{deep}, nil, ReasonNotTopLevel},
		{"system app", system.Path, []apps.App{system}, nil, ReasonNotTopLevel},
		{"reached through a link", linked.Path, []apps.App{linked}, nil, ReasonNotTopLevel},
		{"id starting with a dash", badID.Path, []apps.App{badID}, nil, ReasonBadID},
		{"id of no shape", shape.Path, []apps.App{shape}, nil, ReasonBadID},
		{"another copy by id", alphaPath, nil, func(ix *fakeIndex, _ *ResetOptions) {
			ix.list = append(ix.list, app("/Volumes/X/Alpha.app", "com.example.alpha"))
		}, ReasonSeveralCopies},
		{"nested in another bundle", alphaPath, nil, func(ix *fakeIndex, _ *ResetOptions) {
			ix.list = append(ix.list, app("/Applications/Gamma.app", "com.example.gamma", "com.example.alpha"))
		}, ReasonSeveralCopies},
		{"nothing at the path", "/Applications/Elsewhere/Alpha.app", nil, nil, ReasonChangedApp},
		{"the plan expected another id", alphaPath, nil, func(_ *fakeIndex, o *ResetOptions) { o.ExpectID = "com.example.other" }, ReasonChangedApp},
		{"index incomplete", alphaPath, nil, func(ix *fakeIndex, _ *ResetOptions) { ix.incomplete = []string{"/Applications"} }, ReasonIndexUnsure},
		{"relative path", "Applications/Alpha.app", nil, nil, ReasonBadPath},
		{"path not clean", "/Applications/../Applications/Alpha.app", nil, nil, ReasonBadPath},
		{"trailing slash", alphaPath + "/", nil, nil, ReasonBadPath},
		{"empty path", "", nil, nil, ReasonBadPath},
		{"both databases readable", alphaPath, nil, func(_ *fakeIndex, o *ResetOptions) {
			o.Person, o.System = tccOK(PersonDB), tccOK(SystemDB)
		}, ReasonDatabasesReadable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ix := allIndex(tc.extra...)
			var c tccutil
			c.install(t)
			o := allOpts(ix)
			if tc.mutate != nil {
				tc.mutate(ix, &o)
			}
			l := &permLog{}
			res, err := ResetAllApp(context.Background(), l, tc.path, o)
			if err != nil || res.State != ResetRefused || res.Reason != tc.reason {
				t.Fatalf("%+v %v, want refused %s", res, err, tc.reason)
			}
			if len(c.ran()) != 0 || len(l.lines) != 0 {
				t.Errorf("ran %v lines %v", c.ran(), l.lines)
			}
		})
	}
}

// One readable database is enough for a reset of all only when the other one is
// not: with exactly one unreadable it goes ahead.
func TestResetAllNeedsOnlyOneUnreadableDatabase(t *testing.T) {
	for name, set := range map[string]func(o *ResetOptions){
		"person unreadable": func(o *ResetOptions) { o.Person = tccUnknown(PersonDB, ReasonNoAccess); o.System = tccOK(SystemDB) },
		"system unreadable": func(o *ResetOptions) { o.System = tccUnknown(SystemDB, ReasonNoAccess); o.Person = tccOK(PersonDB) },
	} {
		t.Run(name, func(t *testing.T) {
			var tc tccutil
			tc.install(t)
			o := allOpts(allIndex())
			set(&o)
			res, err := ResetAllApp(context.Background(), &permLog{}, alphaPath, o)
			if err != nil || res.State != ResetDone || len(tc.ran()) != 1 {
				t.Fatalf("%+v %v %v", res, err, tc.ran())
			}
		})
	}
}

// A dry run asks the same questions, the databases included.
func TestResetAllDryRunRefusesWhenTheDatabasesAreReadable(t *testing.T) {
	o := allOpts(allIndex())
	o.Person, o.System = tccOK(PersonDB), tccOK(SystemDB)
	o.DryRun = true
	res, err := ResetAllApp(context.Background(), nil, alphaPath, o)
	if err != nil || res.State != ResetRefused || res.Reason != ReasonDatabasesReadable {
		t.Fatalf("%+v %v", res, err)
	}
}

func TestResetAllIsNeverRunAsRoot(t *testing.T) {
	ix := allIndex()
	var tc tccutil
	tc.install(t)
	t.Cleanup(SetEffectiveUIDForTest(0))
	res, _ := ResetAllApp(context.Background(), &permLog{}, alphaPath, allOpts(ix))
	if res.Reason != ReasonRoot || len(tc.ran()) != 0 {
		t.Errorf("%+v %v", res, tc.ran())
	}
}

func TestResetAllLogAndFailures(t *testing.T) {
	ix := allIndex()
	var tc tccutil
	tc.install(t)
	// The asked line fails: nothing runs.
	l := &permLog{failOn: map[records.PermissionState]bool{records.PermissionAsked: true}}
	res, err := ResetAllApp(context.Background(), l, alphaPath, allOpts(ix))
	if !errors.Is(err, ErrLog) || res.State != ResetFailed || len(tc.ran()) != 0 {
		t.Fatalf("%+v %v %v", res, err, tc.ran())
	}
	// tccutil fails.
	tc.exit, tc.err = 1, "No such bundle identifier\nmore"
	l = &permLog{}
	res, err = ResetAllApp(context.Background(), l, alphaPath, allOpts(ix))
	if err != nil || res.State != ResetFailed || res.Items[0].Detail != "No such bundle identifier" || res.Items[0].Exit != 1 {
		t.Fatalf("%+v %v", res, err)
	}
	if l.states() != "asked:All,failed:All" || l.lines[1].Verified != "" {
		t.Errorf("lines %s %+v", l.states(), l.lines[1])
	}
	// No log at all is refused unless it is a dry run.
	if _, err := ResetAllApp(context.Background(), nil, alphaPath, allOpts(ix)); err == nil {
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
