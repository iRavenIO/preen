//go:build preentest

package engine

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gitlab.com/koushamad/preen/core/records"
	"gitlab.com/koushamad/preen/core/startup"
)

// startupEngine is an engine on a fake home and a fake Mac with three agents
// of the person, an Apple agent and a daemon.
func startupEngine(t *testing.T) (*Engine, *StartupSim) {
	t.Helper()
	home := fakeHome(t)
	sim := NewStartupSim(t, home)
	sim.Agent("com.example.alpha", true, 812, false)
	sim.Agent("com.example.beta", false, 0, true)
	sim.Agent("com.example.gamma", true, 900, false)
	sim.Agent("com.apple.thing", true, 901, false)
	sim.Daemon("com.example.daemon")
	e, err := build(Options{RecordsDir: filepath.Join(home, "records")}, newFakes().seams())
	if err != nil {
		t.Fatal(err)
	}
	return e, sim
}

func rowOf(t *testing.T, s *startup.Snapshot, label string) startup.Row {
	t.Helper()
	for _, r := range s.Rows {
		if r.Label == label {
			return r
		}
	}
	t.Fatalf("no row %q", label)
	return startup.Row{}
}

func logLines(t *testing.T, e *Engine) []records.StartupRecord {
	t.Helper()
	var out []records.StartupRecord
	err := e.Records().ReadEntries(func(en records.Entry) error {
		if en.Startup != nil {
			out = append(out, *en.Startup)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// Point 1: the snapshot is the list of package startup, taken once, with the
// rows an action can name and none of the job's arguments.
func TestStartupSnapshotListsTheRowsAndKeepsSecretsOut(t *testing.T) {
	e, sim := startupEngine(t)
	snap, err := e.StartupSnapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if snap.ID == "" || len(snap.Rows) != 5 {
		t.Fatalf("snapshot = %+v", snap)
	}
	if r := rowOf(t, snap, "com.example.daemon"); r.Kind != startup.KindDaemon || r.Change != startup.ChangeAdministrator {
		t.Errorf("daemon row = %+v", r)
	}
	if r := rowOf(t, snap, "com.apple.thing"); r.WhyNot != startup.ReasonApple {
		t.Errorf("apple row = %+v", r)
	}
	b, _ := json.Marshal(snap)
	if strings.Contains(string(b), SimSecret) {
		t.Errorf("the token is in the snapshot: %s", b)
	}
	if got := sim.Changes(); len(got) != 0 {
		t.Errorf("reading the list changed launchd: %v", got)
	}
}

// Point 1: an unknown snapshot, an unknown row and an unknown action are
// errors of their own, nothing is run and nothing is logged.
func TestStartupChangeUnknownThingsAskNothingAndLogNothing(t *testing.T) {
	e, sim := startupEngine(t)
	ctx := context.Background()
	if _, err := e.StartupChange(ctx, "nosuchsnapshot", "r1", StartupDisable, false); !errors.Is(err, ErrUnknownSnapshot) {
		t.Errorf("unknown snapshot: %v", err)
	}
	snap, err := e.StartupSnapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.StartupChange(ctx, snap.ID, "r99", StartupDisable, false); !errors.Is(err, ErrUnknownRow) {
		t.Errorf("unknown row: %v", err)
	}
	if _, err := e.StartupChange(ctx, snap.ID, snap.Rows[0].ID, "delete", false); !errors.Is(err, ErrBadStartupAction) {
		t.Errorf("unknown action: %v", err)
	}
	if got := sim.Changes(); len(got) != 0 {
		t.Errorf("launchctl changed: %v", got)
	}
	if got := logLines(t, e); len(got) != 0 {
		t.Errorf("lines were written: %+v", got)
	}
}

// Point 1: a dry run makes the checks, runs nothing and writes no line.
func TestStartupChangeDryRunRunsAndLogsNothing(t *testing.T) {
	e, sim := startupEngine(t)
	ctx := context.Background()
	snap, _ := e.StartupSnapshot(ctx)
	for _, c := range []struct{ label, action string }{
		{"com.example.alpha", StartupDisable}, {"com.example.beta", StartupEnable}, {"com.example.gamma", StartupRemove},
	} {
		res, err := e.StartupChange(ctx, snap.ID, rowOf(t, snap, c.label).ID, c.action, true)
		if err != nil || res.State != startup.ResultDone || !res.DryRun || len(res.Would) == 0 {
			t.Errorf("%s %s: res = %+v, err = %v", c.action, c.label, res, err)
		}
	}
	if got := sim.Changes(); len(got) != 0 {
		t.Errorf("a dry run changed launchd: %v", got)
	}
	if got := logLines(t, e); len(got) != 0 {
		t.Errorf("a dry run wrote lines: %+v", got)
	}
	if _, err := os.Lstat(filepath.Join(sim.AgentDir(), "com.example.gamma.plist")); err != nil {
		t.Errorf("a dry run moved the plist: %v", err)
	}
}

// Point 1: each action is wired to its function of package startup, with
// asked and outcome lines in the log.
func TestStartupChangeDoesEachActionAndLogsAskedThenOutcome(t *testing.T) {
	e, sim := startupEngine(t)
	ctx := context.Background()
	snap, _ := e.StartupSnapshot(ctx)
	off, err := e.StartupChange(ctx, snap.ID, rowOf(t, snap, "com.example.alpha").ID, StartupDisable, false)
	if err != nil || off.State != startup.ResultDone || off.Enabled != startup.Off || off.Loaded != startup.No {
		t.Fatalf("disable: %+v, %v", off, err)
	}
	on, err := e.StartupChange(ctx, snap.ID, rowOf(t, snap, "com.example.beta").ID, StartupEnable, false)
	if err != nil || on.State != startup.ResultDone || on.Enabled != startup.On || on.Loaded != startup.Yes {
		t.Fatalf("enable: %+v, %v", on, err)
	}
	gone, err := e.StartupChange(ctx, snap.ID, rowOf(t, snap, "com.example.gamma").ID, StartupRemove, false)
	if err != nil || gone.State != startup.ResultDone || gone.MovedTo == "" {
		t.Fatalf("remove: %+v, %v", gone, err)
	}
	if _, err := os.Lstat(filepath.Join(sim.AgentDir(), "com.example.gamma.plist")); !os.IsNotExist(err) {
		t.Errorf("the plist is still there: %v", err)
	}
	want := []string{
		"disable gui/" + sim.uid() + "/com.example.alpha", "bootout gui/" + sim.uid() + "/com.example.alpha",
		"enable gui/" + sim.uid() + "/com.example.beta", "bootstrap gui/" + sim.uid() + " " + filepath.Join(sim.AgentDir(), "com.example.beta.plist"),
		"bootout gui/" + sim.uid() + "/com.example.gamma",
	}
	if got := sim.Changes(); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("forms = %v\nwant    %v", got, want)
	}
	lines := logLines(t, e)
	if len(lines) != 6 {
		t.Fatalf("%d lines: %+v", len(lines), lines)
	}
	for i := 0; i < 6; i += 2 {
		if lines[i].State != records.StartupAsked || lines[i+1].State != records.StartupDone || lines[i].Label != lines[i+1].Label {
			t.Errorf("lines %d and %d: %+v / %+v", i, i+1, lines[i], lines[i+1])
		}
	}
	b, _ := json.Marshal(lines)
	if strings.Contains(string(b), SimSecret) {
		t.Errorf("the token is in the log: %s", b)
	}
}

// Point 1: a lock is an answer, not an error, and runs nothing. A row acted on
// once is refused as changed the second time.
func TestStartupChangeLockAndSecondActionAreRefusals(t *testing.T) {
	e, sim := startupEngine(t)
	ctx := context.Background()
	snap, _ := e.StartupSnapshot(ctx)
	res, err := e.StartupChange(ctx, snap.ID, rowOf(t, snap, "com.apple.thing").ID, StartupDisable, false)
	if err != nil || res.State != startup.ResultRefused || res.Reason != startup.ReasonApple {
		t.Errorf("apple: %+v, %v", res, err)
	}
	id := rowOf(t, snap, "com.example.alpha").ID
	if r, err := e.StartupChange(ctx, snap.ID, id, StartupDisable, false); err != nil || r.State != startup.ResultDone {
		t.Fatalf("first: %+v, %v", r, err)
	}
	res, err = e.StartupChange(ctx, snap.ID, id, StartupDisable, false)
	if err != nil || res.State != startup.ResultRefused || res.Reason != startup.ReasonChanged {
		t.Errorf("second: %+v, %v", res, err)
	}
	if got := sim.Changes(); len(got) != 2 {
		t.Errorf("forms = %v", got)
	}
}

func TestStartupVisibleOnlyWhenATestSaysSo(t *testing.T) {
	e := &Engine{}
	if e.StartupVisible() {
		t.Error("visible by default in a test build")
	}
	defer SetStartupVisibleForTest(true)()
	if !e.StartupVisible() {
		t.Error("not visible after the test said so")
	}
}
