package serve

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"testing"
	"time"

	"gitlab.com/koushamad/preen/core/engine"
	"gitlab.com/koushamad/preen/core/records"
	"gitlab.com/koushamad/preen/core/startup"
)

func startupSnap() *startup.Snapshot {
	return &startup.Snapshot{
		ID: "snap1", Taken: time.Date(2026, 11, 15, 9, 30, 0, 0, time.UTC),
		Rows: []startup.Row{{
			ID: "r1", Kind: startup.KindAgent, Scope: startup.ScopeUser, Label: "com.example.a", Plist: "/Users/x/Library/LaunchAgents/com.example.a.plist",
			State: startup.StateOK, App: "com.example.app", AppName: "Example", AppPath: "/Applications/Example.app", Match: startup.MatchID,
			Program: "/bin/bash", Script: "/Users/x/a.sh", ProgramState: startup.ProgramPresent, Starts: []string{"at load"},
			Enabled: startup.On, Loaded: startup.Yes, Running: startup.Yes, PID: 5, Change: startup.ChangeYou,
			Identity: startup.Identity{Dev: 1, Ino: 2}, Owner: 501, Domain: "gui",
		}, {
			ID: "r2", Kind: startup.KindDaemon, Scope: startup.ScopeSystem, Label: "com.example.d", State: startup.StateOK,
			ProgramState: startup.Unknown, Enabled: startup.On, Loaded: startup.No, Running: startup.No,
			Change: startup.ChangeAdministrator, WhyNot: startup.ReasonApple, Locks: []string{startup.ReasonApple},
		}},
		Notes: startup.Notes{AppleJobs: 900, AppleJobsKnown: true, StaleOverrides: 3, StaleKnown: true, OpenAtLogin: "note", Lines: []string{"a line"}},
	}
}

// hello names the startup capability only when the engine says the module is
// shown.
func TestHelloOffersStartupOnlyWhenTheEngineSaysSo(t *testing.T) {
	for _, visible := range []bool{false, true} {
		c := start(t, testServer(&fakeEngine{store: openStore(t), startVisible: visible}))
		c.send(`{"type":"hello","request_id":"1","protocol":1}`)
		e := c.next()
		var caps []string
		for _, v := range e["capabilities"].([]any) {
			caps = append(caps, v.(string))
		}
		want := []string{"memory"}
		if visible {
			want = append(want, "startup")
		}
		if !reflect.DeepEqual(caps, want) {
			t.Errorf("visible %v: capabilities = %v, want %v", visible, caps, want)
		}
		if err := c.finish(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestStartupRequestAnswersWithTheRowsAndNotes(t *testing.T) {
	c := start(t, testServer(&fakeEngine{store: openStore(t), startVisible: true, startSnap: func(context.Context) (*startup.Snapshot, error) { return startupSnap(), nil }}))
	c.hello()
	c.send(`{"type":"startup","request_id":"s"}`)
	e := c.next()
	rows, _ := e["rows"].([]any)
	notes, _ := e["notes"].(map[string]any)
	if e.str("type") != "startup" || e.str("request_id") != "s" || e.str("snapshot") != "snap1" || e.str("taken") != "2026-11-15T09:30:00Z" ||
		len(rows) != 2 || notes["apple_jobs"] != float64(900) || notes["stale_overrides"] != float64(3) || notes["open_at_login"] != "note" {
		t.Fatalf("event = %v", e)
	}
	r0 := rows[0].(map[string]any)
	if r0["id"] != "r1" || r0["label"] != "com.example.a" || r0["program"] != "/bin/bash" || r0["script"] != "/Users/x/a.sh" ||
		r0["running"] != "yes" || r0["pid"] != float64(5) || r0["change"] != "you" || r0["app_name"] != "Example" {
		t.Errorf("row 0 = %v", r0)
	}
	r1 := rows[1].(map[string]any)
	if r1["why_not"] != "apple" || r1["change"] != "administrator" {
		t.Errorf("row 1 = %v", r1)
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

// A row carries the fields of design sections 3 and 7 and nothing else: not
// the identity, the owner or the domain the engine keeps for its checks, not
// the path of the app, and nothing of the job's arguments or environment.
func TestStartupRowFieldsAreExactlyTheListedOnes(t *testing.T) {
	c := start(t, testServer(&fakeEngine{store: openStore(t), startVisible: true, startSnap: func(context.Context) (*startup.Snapshot, error) { return startupSnap(), nil }}))
	c.hello()
	c.send(`{"type":"startup","request_id":"s"}`)
	e := c.next()
	var got []string
	for k := range e["rows"].([]any)[0].(map[string]any) {
		got = append(got, k)
	}
	sort.Strings(got)
	want := []string{"app", "app_name", "broken", "change", "enabled", "id", "kind", "label", "loaded", "match", "pid", "plist",
		"program", "program_state", "running", "scope", "script", "starts", "state"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("fields of a full row = %v\nwant %v", got, want)
	}
	row := e["rows"].([]any)[1].(map[string]any)
	for _, k := range []string{"identity", "owner", "domain", "app_path", "arguments", "environment", "env"} {
		if _, ok := row[k]; ok {
			t.Errorf("the row carries %q", k)
		}
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestStartupRequestFailure(t *testing.T) {
	c := start(t, testServer(&fakeEngine{store: openStore(t), startVisible: true, startSnap: func(context.Context) (*startup.Snapshot, error) { return nil, errors.New("no folders") }}))
	c.hello()
	c.send(`{"type":"startup","request_id":"s"}`)
	c.expectError("s", "startup-failed")
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

type changeCall struct {
	snap, row, action string
	dry               bool
}

// The request names a snapshot, a row and an action, and says whether it is a
// dry run. Nothing in it is a path, a label or a domain, and one that carries
// them has them ignored.
func TestStartupChangePassesTheNamesAndTheDryFlag(t *testing.T) {
	var got []changeCall
	f := &fakeEngine{store: openStore(t), startVisible: true, startChange: func(_ context.Context, snap, row, action string, dry bool) (startup.Result, error) {
		got = append(got, changeCall{snap, row, action, dry})
		return startup.Result{Action: startup.ActionOff, State: startup.ResultDone, DryRun: dry, Label: "com.example.a", Kind: "agent", Scope: "user",
			Detail: "switched off, and stopped now", Enabled: "off", Loaded: "no",
			Would: []string{"launchctl disable gui/501/com.example.a"},
			Runs:  []records.StartupRun{{Form: "disable gui/501/com.example.a", Exit: 0}}}, nil
	}}
	c := start(t, testServer(f))
	c.hello()
	c.send(`{"type":"startup_change","request_id":"a","snapshot":"s","row":"r1","action":"disable","dry_run":false,"label":"x","path":"/etc/passwd","domain":"system"}`)
	e := c.next()
	runs, _ := e["runs"].([]any)
	if e.str("type") != "startup_done" || e.str("state") != "done" || e.str("action") != "disable" || e["dry_run"] != false ||
		e.str("enabled") != "off" || e.str("loaded") != "no" || len(runs) != 1 || runs[0].(map[string]any)["form"] != "disable gui/501/com.example.a" {
		t.Fatalf("event = %v", e)
	}
	c.send(`{"type":"startup_change","request_id":"b","snapshot":"s","row":"r2","action":"remove","dry_run":true}`)
	c.next()
	if len(got) != 2 || got[0] != (changeCall{"s", "r1", "disable", false}) || got[1] != (changeCall{"s", "r2", "remove", true}) {
		t.Errorf("calls = %v", got)
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

// A request without dry_run, or with a field of the wrong type, never reaches
// the engine: a missing field must never mean a real change.
func TestStartupChangeNeedsDryRunSnapshotRowAndAction(t *testing.T) {
	called := false
	f := &fakeEngine{store: openStore(t), startVisible: true, startChange: func(context.Context, string, string, string, bool) (startup.Result, error) {
		called = true
		return startup.Result{}, nil
	}}
	c := start(t, testServer(f))
	c.hello()
	for i, line := range []string{
		`{"type":"startup_change","request_id":"a","snapshot":"s","row":"r","action":"disable"}`,
		`{"type":"startup_change","request_id":"b","snapshot":"s","row":"r","action":"disable","dry_run":null}`,
		`{"type":"startup_change","request_id":"c","snapshot":"s","row":"r","action":"disable","dry_run":"no"}`,
		`{"type":"startup_change","request_id":"d","row":"r","action":"disable","dry_run":true}`,
		`{"type":"startup_change","request_id":"e","snapshot":"s","action":"disable","dry_run":true}`,
		`{"type":"startup_change","request_id":"f","snapshot":"s","row":"r","dry_run":true}`,
		`{"type":"startup_change","request_id":"g","snapshot":"s","row":"r","action":"off","dry_run":true}`,
		`{"type":"startup_change","request_id":"h","snapshot":"s","row":"r","action":"delete","dry_run":true}`,
	} {
		c.send(line)
		c.expectError(string(rune('a'+i)), "bad-request")
	}
	if called {
		t.Error("a malformed startup_change reached the engine")
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestStartupChangeErrorsHaveTheirCodes(t *testing.T) {
	for _, tt := range []struct {
		err  error
		code string
	}{
		{engine.ErrUnknownSnapshot, "unknown-snapshot"},
		{fmt.Errorf("%w: %q", engine.ErrUnknownRow, "x"), "unknown-row"},
		{engine.ErrBadStartupAction, "bad-request"},
		{errors.New("boom"), "startup-change-failed"},
	} {
		f := &fakeEngine{store: openStore(t), startVisible: true, startChange: func(context.Context, string, string, string, bool) (startup.Result, error) {
			return startup.Result{}, tt.err
		}}
		c := start(t, testServer(f))
		c.hello()
		c.send(`{"type":"startup_change","request_id":"q","snapshot":"s","row":"r","action":"disable","dry_run":true}`)
		c.expectError("q", tt.code)
		if err := c.finish(); err != nil {
			t.Fatal(err)
		}
	}
}

// A refusal of the checks is an answer, not an error.
func TestStartupChangeRefusalIsAnAnswer(t *testing.T) {
	f := &fakeEngine{store: openStore(t), startVisible: true, startChange: func(context.Context, string, string, string, bool) (startup.Result, error) {
		return startup.Result{Action: startup.ActionOff, State: startup.ResultRefused, Reason: startup.ReasonApple, Detail: "locked: apple", Label: "com.apple.x"}, nil
	}}
	c := start(t, testServer(f))
	c.hello()
	c.send(`{"type":"startup_change","request_id":"q","snapshot":"s","row":"r","action":"disable","dry_run":false}`)
	e := c.next()
	if e.str("type") != "startup_done" || e.str("state") != "refused" || e.str("reason") != "apple" || e["runs"] != nil {
		t.Errorf("event = %v", e)
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

// A change whose line could not be written still reports what became of it.
func TestStartupChangeLogFailureStillReportsTheOutcome(t *testing.T) {
	f := &fakeEngine{store: openStore(t), startVisible: true, startChange: func(context.Context, string, string, string, bool) (startup.Result, error) {
		return startup.Result{State: startup.ResultDone, Label: "com.example.a", Detail: "the operations log could not be written: disk full"},
			fmt.Errorf("%w: disk full", startup.ErrLog)
	}}
	c := start(t, testServer(f))
	c.hello()
	c.send(`{"type":"startup_change","request_id":"q","snapshot":"s","row":"r","action":"enable","dry_run":false}`)
	if e := c.next(); e.str("type") != "startup_done" || e.str("state") != "done" || e.str("detail") == "" {
		t.Errorf("event = %v", e)
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestStartupRequestsNeedHello(t *testing.T) {
	c := start(t, testServer(&fakeEngine{store: openStore(t), startVisible: true}))
	for _, typ := range []string{"startup", "startup_change"} {
		c.send(`{"type":"` + typ + `","request_id":"r-` + typ + `"}`)
		c.expectError("r-"+typ, "hello-required")
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestStartupChangeCancelled(t *testing.T) {
	started := make(chan struct{})
	f := &fakeEngine{store: openStore(t), startVisible: true, startChange: func(ctx context.Context, _, _, _ string, _ bool) (startup.Result, error) {
		close(started)
		<-ctx.Done()
		return startup.Result{}, ctx.Err()
	}}
	c := start(t, testServer(f))
	c.hello()
	c.send(`{"type":"startup_change","request_id":"q","snapshot":"s","row":"r","action":"disable","dry_run":false}`)
	<-started
	c.send(`{"type":"cancel","request_id":"x","target":"q"}`)
	c.expectError("q", "cancelled")
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

// While the engine does not announce the module, both requests are answered as
// an unknown request type and reach nothing.
func TestStartupRequestsAreRefusedWhileTheModuleIsHidden(t *testing.T) {
	called := false
	f := &fakeEngine{store: openStore(t), startVisible: false,
		startSnap: func(context.Context) (*startup.Snapshot, error) { called = true; return startupSnap(), nil },
		startChange: func(context.Context, string, string, string, bool) (startup.Result, error) {
			called = true
			return startup.Result{}, nil
		}}
	c := start(t, testServer(f))
	c.hello()
	c.send(`{"type":"startup","request_id":"a"}`)
	c.expectError("a", "unknown-request")
	c.send(`{"type":"startup_change","request_id":"b","snapshot":"s","row":"r","action":"disable","dry_run":false}`)
	c.expectError("b", "unknown-request")
	if called {
		t.Error("a request reached the engine while the module is hidden")
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}
