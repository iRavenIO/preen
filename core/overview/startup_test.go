package overview

import (
	"errors"
	"reflect"
	"testing"

	"github.com/iRavenIO/preen/core/scanner"
	"github.com/iRavenIO/preen/core/startup"
)

func outcomeOf(t *testing.T, r startup.Row) BrokenRow {
	t.Helper()
	o := summarizeStartup(Input{Startup: snap(r)})
	if len(o.Broken) != 1 {
		t.Fatalf("broken %+v", o.Broken)
	}
	return o.Broken[0]
}

func TestStartupRemovable(t *testing.T) {
	b := outcomeOf(t, srow("r7", nil))
	if b.Outcome != Removable || !b.Ticked || b.Snapshot != "s1" || b.Row != "r7" || b.Command != "" || b.CannotWhy != "" {
		t.Errorf("%+v", b)
	}
	// An app that is gone is removable too.
	g := outcomeOf(t, srow("r8", func(r *startup.Row) {
		r.BrokenWhy, r.GoneApp, r.ProgramState = "its app is gone", "com.gone", startup.ProgramPresent
	}))
	if g.Outcome != Removable || g.GoneApp != "com.gone" {
		t.Errorf("%+v", g)
	}
}

func TestStartupLockedIsNeverRemovable(t *testing.T) {
	for _, lock := range []string{startup.ReasonApple, startup.ReasonPreen, startup.ReasonProtected, startup.ReasonThisSession,
		startup.ReasonLoadedElsewhere, startup.ReasonLink, startup.ReasonStateUnknown, startup.ReasonIndexUnsure,
		startup.ReasonNoSession, startup.ReasonNotYours, "a-lock-this-package-does-not-know"} {
		// A lock in WhyNot, one in Locks only, and one on every kind that could be removed or sent to an administrator.
		shapes := []func(*startup.Row){
			func(r *startup.Row) { r.WhyNot, r.Locks = lock, []string{lock} },
			func(r *startup.Row) { r.Locks = []string{lock} },
			func(r *startup.Row) { r.WhyNot = lock },
			func(r *startup.Row) {
				r.Kind, r.Scope, r.Change, r.WhyNot = startup.KindDaemon, startup.ScopeSystem, startup.ChangeAdministrator, lock
			},
			func(r *startup.Row) { r.Scope, r.WhyNot = startup.ScopeAllUsers, lock },
		}
		for i, mod := range shapes {
			b := outcomeOf(t, srow("r1", mod))
			if b.Outcome != CannotRemove || b.Ticked || b.Snapshot != "" || b.Command != "" || b.CannotWhy == "" {
				t.Errorf("lock %q shape %d: %+v", lock, i, b)
			}
		}
	}
}

func TestStartupNeedsAdmin(t *testing.T) {
	d := outcomeOf(t, srow("r1", func(r *startup.Row) {
		r.Kind, r.Scope, r.Change, r.Plist = startup.KindDaemon, startup.ScopeSystem, startup.ChangeAdministrator, "/Library/LaunchDaemons/x.plist"
	}))
	if d.Outcome != NeedsAdmin || d.Command != AdminCommand || d.Ticked || d.Snapshot != "" {
		t.Errorf("daemon %+v", d)
	}
	a := outcomeOf(t, srow("r2", func(r *startup.Row) { r.Scope, r.Plist = startup.ScopeAllUsers, "/Library/LaunchAgents/x.plist" }))
	if a.Outcome != NeedsAdmin || a.Ticked || a.Snapshot != "" {
		t.Errorf("all-users agent %+v", a)
	}
	// Tied to an installed app: the root engine would refuse, so no command is offered.
	t1 := outcomeOf(t, srow("r3", func(r *startup.Row) {
		r.Kind, r.Scope, r.Change, r.App = startup.KindDaemon, startup.ScopeSystem, startup.ChangeAdministrator, "com.installed"
	}))
	if t1.Outcome != CannotRemove || t1.CannotWhy == "" {
		t.Errorf("daemon of an installed app %+v", t1)
	}
}

// An agent of the person that goes with an installed app is not for the batch:
// it is left to the Startup screen, one at a time.
func TestStartupAgentOfAnInstalledAppIsNotForTheBatch(t *testing.T) {
	for name, mod := range map[string]func(*startup.Row){
		"one app":      func(r *startup.Row) { r.App, r.AppName = "com.installed", "Installed" },
		"several apps": func(r *startup.Row) { r.Apps = []string{"com.a", "com.b"} },
	} {
		b := outcomeOf(t, srow("r1", mod))
		if b.Outcome != CannotRemove || b.CannotWhy != "it goes with its app, which is installed" || b.Ticked || b.Snapshot != "" {
			t.Errorf("%s: %+v", name, b)
		}
	}
	// Once the app is gone it is removable again.
	if b := outcomeOf(t, srow("r2", func(r *startup.Row) { r.GoneApp = "com.gone" })); b.Outcome != Removable {
		t.Errorf("gone app: %+v", b)
	}
}

func TestStartupCannotRemove(t *testing.T) {
	cases := map[string]func(*startup.Row){
		"login helper of a gone app": func(r *startup.Row) { r.Kind, r.Change, r.Plist = startup.KindLoginHelper, startup.ChangeNobody, "" },
		"app service":                func(r *startup.Row) { r.Kind, r.Change = startup.KindAppService, startup.ChangeSystemSettings },
		"login helper of an app":     func(r *startup.Row) { r.Kind, r.Change = startup.KindLoginHelper, startup.ChangeWithApp },
		"unknown kind":               func(r *startup.Row) { r.Kind = "cron" },
		"unknown kind, you":          func(r *startup.Row) { r.Kind, r.Change = "cron", startup.ChangeYou },
		"unknown scope":              func(r *startup.Row) { r.Scope = "other-user" },
		"unknown scope, system":      func(r *startup.Row) { r.Scope = "elsewhere"; r.Change = startup.ChangeAdministrator },
		"unknown change":             func(r *startup.Row) { r.Change = "somebody" },
		"unreadable plist":           func(r *startup.Row) { r.State = startup.StateUnreadable },
		"no plist":                   func(r *startup.Row) { r.Plist = "" },
		"agent of the user, admin":   func(r *startup.Row) { r.Change = startup.ChangeAdministrator },
		"daemon, user scope":         func(r *startup.Row) { r.Kind, r.Change = startup.KindDaemon, startup.ChangeAdministrator },
		"daemon, you":                func(r *startup.Row) { r.Kind, r.Scope = startup.KindDaemon, startup.ScopeSystem },
	}
	for name, mod := range cases {
		b := outcomeOf(t, srow("r1", mod))
		if b.Outcome != CannotRemove || b.CannotWhy == "" || b.Ticked || b.Snapshot != "" || b.Command != "" {
			t.Errorf("%s: %+v", name, b)
		}
	}
	// With no snapshot id nothing can be asked of the engine.
	o := summarizeStartup(Input{Startup: &startup.Snapshot{Rows: []startup.Row{srow("r1", nil)}}})
	if o.Broken[0].Outcome != CannotRemove {
		t.Errorf("no snapshot id: %+v", o.Broken[0])
	}
}

func TestStartupCountsAndOrder(t *testing.T) {
	rows := []startup.Row{
		srow("r1", func(r *startup.Row) { r.AppName = "Zed" }),
		srow("r2", func(r *startup.Row) {
			r.Kind, r.Change, r.Scope = startup.KindLoginHelper, startup.ChangeNobody, startup.ScopeUser
			r.GoneApp = "Alpha"
		}),
		srow("r3", func(r *startup.Row) {
			r.Kind, r.Scope, r.Change, r.AppName = startup.KindDaemon, startup.ScopeSystem, startup.ChangeAdministrator, "Beta"
		}),
		srow("r4", func(r *startup.Row) { r.AppName = "alpha" }),
		srow("r5", func(r *startup.Row) { r.Broken, r.Enabled = false, startup.Off }),
		srow("r6", func(r *startup.Row) { r.WhyNot, r.Locks = startup.ReasonProtected, []string{startup.ReasonProtected} }),
	}
	o := summarizeStartup(Input{Startup: snap(rows...)})
	var ids []string
	for _, b := range o.Broken {
		ids = append(ids, b.Row)
	}
	// you (by name: alpha, r6 has its label, Zed), then administrator, then the rest.
	if want := []string{"r4", "r6", "r1", "r3", "r2"}; !reflect.DeepEqual(ids, want) {
		t.Errorf("order %v", ids)
	}
	if o.Rows != 6 || o.On != 5 || o.BrokenCount != 5 {
		t.Errorf("counts %+v", o)
	}
	// Actionable: you or administrator, no lock: r1, r3, r4 (r6 is locked).
	if o.BrokenActionable != 3 || o.RemovableCount != 2 || o.NeedsAdminCount != 1 || o.CannotCount != 2 {
		t.Errorf("actionable %d removable %d admin %d cannot %d", o.BrokenActionable, o.RemovableCount, o.NeedsAdminCount, o.CannotCount)
	}
	if o.Snapshot != "s1" || o.State != scanner.StepDone {
		t.Errorf("%+v", o)
	}
}

func TestStartupFailedAndSkipped(t *testing.T) {
	o := summarizeStartup(Input{StartupErr: errors.New("launchctl gone")})
	if o.State != scanner.StepFailed || o.Error != "launchctl gone" || o.BrokenCount != 0 {
		t.Errorf("%+v", o)
	}
	o = summarizeStartup(Input{Steps: []scanner.StepRecord{{ID: "startup", State: scanner.StepSkipped}}})
	if o.State != scanner.StepSkipped {
		t.Errorf("%+v", o)
	}
}

func TestStepFigures(t *testing.T) {
	in := Input{
		Items:   []scanner.Item{item("cleanup", "g", 10, nil), item("developer", "g", 99, nil), bundle("U", "com.u", 80*mb, old, nil)},
		Memory:  memSnap(100*gb, "warn", 0, row("a", "A", 30*gb, true)),
		Startup: snap(srow("r1", nil), srow("r2", func(r *startup.Row) { r.Broken = false })),
	}
	if f := StepFigures(in, "cleanup"); f.Storage == nil || f.Storage.Ready != (Count{1, 10}) {
		t.Errorf("cleanup %+v", f)
	}
	if f := StepFigures(in, "applications"); f.Apps == nil || f.Apps.Installed != 1 || f.Apps.Unused != (Count{1, 80 * mb}) {
		t.Errorf("apps %+v", f.Apps)
	}
	if f := StepFigures(in, "memory"); f.Memory == nil || f.Memory.Apps != 1 || f.Memory.Estimate != 30*gb || f.Memory.Pressure != "warn" {
		t.Errorf("memory %+v", f.Memory)
	}
	if f := StepFigures(in, "startup"); f.Startup == nil || f.Startup.Rows != 2 || f.Startup.Broken != 1 || f.Startup.Removable != 1 {
		t.Errorf("startup %+v", f.Startup)
	}
	if f := StepFigures(in, "files"); f != (Figures{}) {
		t.Errorf("files %+v", f)
	}
	if s := Summarize(in); len(s.Steps) != 7 || s.Steps[5].ID != "memory" || s.Steps[6].State != scanner.StepDone {
		t.Errorf("steps %+v", s.Steps)
	}
}

func TestPurity(t *testing.T) {
	// The same input twice gives the same answer, and the input is not changed:
	// it is compared with one that was built in the same way and never used.
	build := func() Input {
		return Input{
			Items: []scanner.Item{
				item("cleanup", "g", 10, nil),
				item("cleanup", "g", 30, func(i *scanner.Item) { i.Preselected = false }),
				item("cleanup", "h", 20, func(i *scanner.Item) {
					i.Preselected, i.Blocked, i.BlockedBy = false, scanner.BlockedOwnerRunning, "Firefox"
				}),
			},
			GroupModules: map[string]string{"g": "cleanup"},
			Steps:        []scanner.StepRecord{{ID: "cleanup", State: scanner.StepDone}},
			Startup:      snap(srow("r2", nil), srow("r1", nil)),
		}
	}
	in, before := build(), build()
	if !reflect.DeepEqual(in, before) {
		t.Fatal("two inputs built in the same way differ")
	}
	a, b := Summarize(in), Summarize(in)
	if !reflect.DeepEqual(a, b) {
		t.Error("not repeatable")
	}
	if !reflect.DeepEqual(in, before) {
		t.Errorf("input changed: %+v, was %+v", in, before)
	}
}
