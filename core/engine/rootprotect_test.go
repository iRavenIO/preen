//go:build preentest

package engine

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iRavenIO/preen/core/plan"
	"github.com/iRavenIO/preen/core/protect/act"
	"github.com/iRavenIO/preen/core/protect/scan"
	"github.com/iRavenIO/preen/core/root"
)

// payloadSum is the SHA-256 of "payload", the content of the flagged file, as a
// scan records it.
const payloadSum = "239f59ed55e737c77147cf55ad0c1b030b6d7ee748a7426952f9b852d5a935e5"

// protectWorld is a root world whose Protection scan finds one file in the
// fake system folders.
func protectWorld(t *testing.T) (*rworld, string) {
	t.Helper()
	w := newRWorld(t, rootYAML)
	f := filepath.Join(w.sys, "Library", "Application Support", "evil")
	if err := os.WriteFile(f, []byte("payload"), 0o644); err != nil {
		t.Fatal(err)
	}
	was := protectScan
	protectScan = func(context.Context, scan.Options) (scan.Result, error) {
		return scan.Result{Findings: []scan.Finding{{ID: "0123456789abcdef", Path: f, Group: scan.GroupMalware, Family: "Fam", RuleID: "r1", SHA256: payloadSum}}}, nil
	}
	t.Cleanup(func() { protectScan = was })
	return w, f
}

func TestRootProtectPlanOfAnotherPersonIsUnknown(t *testing.T) {
	w, f := protectWorld(t)
	ctx := context.Background()
	// A second person needs a home of their own, which a test cannot chown, so
	// the scan and the plan are handed to another user id instead.
	other := w.uid + 1
	give := func(id string, plan bool) {
		w.e.mu.Lock()
		defer w.e.mu.Unlock()
		if plan {
			w.e.protect.plans[id].uid = other
		} else {
			w.e.protect.sessions[id].uid = other
		}
	}
	session, _, err := w.e.ProtectScan(ctx, w.person, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	give(session, false)
	if _, err := w.e.ProtectPlan(ctx, w.person, session, []string{"0123456789abcdef"}); !errors.Is(err, plan.ErrUnknownSession) {
		t.Fatalf("session of another person: %v", err)
	}
	session, _, err = w.e.ProtectScan(ctx, w.person, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.e.ProtectPlan(ctx, w.person, session, []string{"ffffffffffffffff"}); !errors.Is(err, act.ErrUnknownFinding) {
		t.Fatalf("unknown finding: %v", err)
	}
	p, err := w.e.ProtectPlan(ctx, w.person, session, []string{"0123456789abcdef"})
	if err != nil {
		t.Fatal(err)
	}
	give(p.ID, true)
	if _, err := w.e.ProtectExecute(ctx, w.person, p.ID, true, ""); !errors.Is(err, plan.ErrUnknownPlan) {
		t.Fatalf("plan of another person: %v", err)
	}
	if _, err := w.e.ProtectExecute(ctx, w.person, p.ID, false, p.Digest); !errors.Is(err, plan.ErrUnknownPlan) {
		t.Fatalf("plan of another person, real: %v", err)
	}
	if _, err := os.Lstat(f); err != nil {
		t.Fatal("the file moved")
	}
	// The person's own plan runs once.
	p, err = w.e.ProtectPlan(ctx, w.person, session, []string{"0123456789abcdef"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.e.ProtectExecute(ctx, w.person, p.ID, true, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := w.e.ProtectExecute(ctx, w.person, p.ID, true, ""); !errors.Is(err, plan.ErrUnknownPlan) {
		t.Fatalf("second run: %v", err)
	}
}

func TestRootProtectExecuteNeedsTheDigest(t *testing.T) {
	w, f := protectWorld(t)
	ctx := context.Background()
	session, _, err := w.e.ProtectScan(ctx, w.person, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	p, err := w.e.ProtectPlan(ctx, w.person, session, []string{"0123456789abcdef"})
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"", "nope", p.Digest + "x"} {
		if _, err := w.e.ProtectExecute(ctx, w.person, p.ID, false, d); !errors.Is(err, ErrRootConfirmMismatch) {
			t.Fatalf("digest %q: %v", d, err)
		}
	}
	if _, err := os.Lstat(f); err != nil {
		t.Fatal("the file moved")
	}
	// A wrong digest did not spend the plan.
	if _, err := w.e.ProtectExecute(ctx, w.person, p.ID, true, ""); err != nil {
		t.Fatalf("dry run after the refusals: %v", err)
	}
}

func TestRootProtectKeepsTwoScansPerPerson(t *testing.T) {
	w, _ := protectWorld(t)
	ctx := context.Background()
	var ids []string
	for i := 0; i < 3; i++ {
		id, _, err := w.e.ProtectScan(ctx, w.person, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	if _, err := w.e.ProtectPlan(ctx, w.person, ids[0], []string{"0123456789abcdef"}); !errors.Is(err, plan.ErrUnknownSession) {
		t.Fatalf("oldest session: %v", err)
	}
	if _, err := w.e.ProtectPlan(ctx, w.person, ids[2], []string{"0123456789abcdef"}); err != nil {
		t.Fatal(err)
	}
}

// keepAll is a keep list that holds one path.
type keepOne struct{ path string }

func (k keepOne) Has(_, path string) bool { return path == k.path }

func TestRootProtectScanPassesTheKeepListToTheScan(t *testing.T) {
	w, f := protectWorld(t)
	var got scan.Ignorer
	was := protectScan
	protectScan = func(ctx context.Context, o scan.Options) (scan.Result, error) {
		got = o.Ignore
		return was(ctx, o)
	}
	t.Cleanup(func() { protectScan = was })
	if _, _, err := w.e.ProtectScan(context.Background(), w.person, keepOne{f}, nil); err != nil {
		t.Fatal(err)
	}
	if got == nil || !got.Has("", f) {
		t.Fatalf("the scan did not get the keep list: %v", got)
	}
	got = keepOne{"x"}
	if _, _, err := w.e.ProtectScan(context.Background(), w.person, nil, nil); err != nil {
		t.Fatal(err)
	}
	if got != nil {
		t.Fatalf("a keep list came from nowhere: %v", got)
	}
}

// startupFake stands in for the Startup module: each reading gives its own
// snapshot and row ids, as a real one does, and every change is noted.
type startupFake struct {
	reads   int
	rows    func(n int) []root.StartupRow
	changes []root.StartupChangeRequest
}

func (f *startupFake) snapshot(context.Context, root.Person) (root.StartupView, error) {
	f.reads++
	return root.StartupView{ID: "snap" + string(rune('0'+f.reads)), Rows: f.rows(f.reads)}, nil
}

func (f *startupFake) change(_ context.Context, _ root.Person, req root.StartupChangeRequest) (root.StartupResult, error) {
	f.changes = append(f.changes, req)
	return root.StartupResult{State: root.StateDone}, nil
}

func jobRow(id, label, plist string) root.StartupRow {
	return root.StartupRow{ID: id, Label: label, Plist: plist, Enabled: "on", Loaded: "yes", Actions: []string{root.StartupDisable}}
}

func TestTurnOffConfirmsFromAFreshReading(t *testing.T) {
	const plist, label = "/Library/LaunchDaemons/com.x.evild.plist", "com.x.evild"
	fk := &startupFake{rows: func(n int) []root.StartupRow {
		// Another row first, and the job at another position and id each time.
		if n == 1 {
			return []root.StartupRow{jobRow("r1", "com.other", "/Library/LaunchDaemons/com.other.plist"), jobRow("r2", label, plist)}
		}
		return []root.StartupRow{jobRow("r7", label, plist), jobRow("r1", "com.other", "/Library/LaunchDaemons/com.other.plist")}
	}}
	ident := act.Ident{Dev: 1, Ino: 2}
	var asked []string
	o := &rootProtectOps{snapshot: fk.snapshot, change: fk.change, same: func(path string, id act.Ident) bool {
		asked = append(asked, path)
		return id == ident
	}}
	for i, want := range []root.StartupChangeRequest{
		{Snapshot: "snap1", Row: "r2", Action: root.StartupDisable, Confirm: "snap1/r2"},
		{Snapshot: "snap2", Row: "r7", Action: root.StartupDisable, Confirm: "snap2/r7"},
	} {
		if err := o.TurnOff(context.Background(), label, plist, ident, false); err != nil {
			t.Fatal(err)
		}
		if got := fk.changes[i]; got != want {
			t.Fatalf("change %d: %+v, want %+v", i, got, want)
		}
	}
	if fk.reads != 2 || len(asked) != 2 || asked[0] != plist {
		t.Fatalf("reads %d, identity asked %v", fk.reads, asked)
	}
}

func TestTurnOffRefusesAChangedItem(t *testing.T) {
	const plist, label = "/Library/LaunchDaemons/com.x.evild.plist", "com.x.evild"
	ident := act.Ident{Dev: 1, Ino: 2}
	cases := map[string]struct {
		rows []root.StartupRow
		same bool
	}{
		"the plist is another object": {[]root.StartupRow{jobRow("r1", label, plist)}, false},
		"the job is gone":             {[]root.StartupRow{jobRow("r1", "com.other", "/Library/LaunchDaemons/com.other.plist")}, true},
		"the label is another":        {[]root.StartupRow{jobRow("r1", "com.y.other", plist)}, true},
		"the plist is another":        {[]root.StartupRow{jobRow("r1", label, "/Library/LaunchAgents/com.x.evild.plist")}, true},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			fk := &startupFake{rows: func(int) []root.StartupRow { return c.rows }}
			o := &rootProtectOps{snapshot: fk.snapshot, change: fk.change, same: func(string, act.Ident) bool { return c.same }}
			for _, dry := range []bool{true, false} {
				err := o.TurnOff(context.Background(), label, plist, ident, dry)
				if !errors.Is(err, act.ErrChangedSinceScan) || len(fk.changes) != 0 {
					t.Fatalf("dry=%v: %v, changes %v", dry, err, fk.changes)
				}
			}
		})
	}
}

// agentTurnOff runs TurnOff over one row and says what was asked of the Startup
// module: the stops of an agent and the switches.
func agentTurnOff(t *testing.T, kind, plist string, same bool, answer root.StartupResult) (err error, stops []string, switches int) {
	t.Helper()
	const label = "com.x.evil"
	fk := &startupFake{rows: func(int) []root.StartupRow {
		r := jobRow("r1", label, plist)
		r.Kind = kind
		if kind == "agent" {
			r.Actions = nil
		}
		return []root.StartupRow{r}
	}}
	o := &rootProtectOps{snapshot: fk.snapshot, change: fk.change, same: func(string, act.Ident) bool { return same },
		stop: func(_ context.Context, _ root.Person, snapshot, row string, dry bool) (root.StartupResult, error) {
			stops = append(stops, snapshot+"/"+row)
			return answer, nil
		}}
	err = o.TurnOff(context.Background(), label, plist, act.Ident{}, false)
	return err, stops, len(fk.changes)
}

func TestTurnOffStopsAnAgentAndDoesNotSwitchIt(t *testing.T) {
	err, stops, switches := agentTurnOff(t, "agent", "/Library/LaunchAgents/com.x.evil.plist", true, root.StartupResult{State: root.StateDone})
	if err != nil || len(stops) != 1 || stops[0] != "snap1/r1" || switches != 0 {
		t.Fatalf("%v %v %d", err, stops, switches)
	}
}

func TestTurnOffOfAnAgentRefuses(t *testing.T) {
	const plist = "/Library/LaunchAgents/com.x.evil.plist"
	err, stops, _ := agentTurnOff(t, "agent", plist, false, root.StartupResult{State: root.StateDone})
	if !errors.Is(err, act.ErrChangedSinceScan) || len(stops) != 0 {
		t.Fatalf("a changed plist: %v %v", err, stops)
	}
	for _, state := range []string{root.StateRefused, root.StateFailed} {
		if err, _, _ := agentTurnOff(t, "agent", plist, true, root.StartupResult{State: state, Detail: "why"}); err == nil {
			t.Fatalf("%s was taken for stopped", state)
		}
	}
}

func TestTurnOffTreatsNoDaemonAsAnAgent(t *testing.T) {
	err, stops, switches := agentTurnOff(t, "daemon", "/Library/LaunchDaemons/com.x.evil.plist", true, root.StartupResult{State: root.StateDone})
	if err != nil || len(stops) != 0 || switches != 1 {
		t.Fatalf("%v %v %d", err, stops, switches)
	}
}

// Root stops no agent of a person's own Library.
func TestTurnOffStopsNoAgentOfThePerson(t *testing.T) {
	err, stops, _ := agentTurnOff(t, "agent", "/Users/someone/Library/LaunchAgents/com.x.evil.plist", true, root.StartupResult{State: root.StateDone})
	if err == nil || len(stops) != 0 {
		t.Fatalf("%v %v", err, stops)
	}
}

// An agent that runs as an Apple program is not stopped. The line says what the
// person can do, and nothing else is tried.
func TestTurnOffOfALockedAppleAgentSaysWhatToDo(t *testing.T) {
	const plist = "/Library/LaunchAgents/com.x.evil.plist"
	err, stops, switches := agentTurnOff(t, "agent", plist, true,
		root.StartupResult{State: root.StateRefused, Reason: root.ReasonApple, Detail: "the row is locked: nothing is done to it"})
	if err == nil || len(stops) != 1 || switches != 0 {
		t.Fatalf("%v %v %d", err, stops, switches)
	}
	for _, want := range []string{"Login Items", plist, "scan again"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("%q is not in %q", want, err)
		}
	}
}
