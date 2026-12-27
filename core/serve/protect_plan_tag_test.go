//go:build preentest

package serve

import (
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/paths"
	"github.com/iRavenIO/preen/core/protect/act"
	"github.com/iRavenIO/preen/core/protect/scan"
)

// protRoot makes the temp home the home that the protected-place check of the
// plan knows, so findings under it can be acted on. It exists only in a test
// build; in a release build every finding under a temp folder is refused as a
// protected place, so the tests that act on files are in this file.
func protRoot(t *testing.T, home string) {
	t.Helper()
	t.Cleanup(paths.SetRootForTest(home))
}

// The plan's clock can be moved only in a test build, so this test needs the
// preentest tag.
func TestProtectExecuteExpiredPlan(t *testing.T) {
	s, _, paths := protFixture(t, defaultProtFiles()...)
	c := protScanned(t, s)
	pid := protPlan(t, c, "p1", []string{"f1"}, nil, false).str("plan")
	later := time.Now().Add(act.PlanLife + time.Minute)
	t.Cleanup(act.SetNowForTest(func() time.Time { return later }))
	protExec(c, "r", pid, ptrBool(false), nil)
	if e := c.expectError("r", "plan-expired"); e.str("message") != act.ErrExpired.Error() {
		t.Errorf("message = %q", e.str("message"))
	}
	if !protExists(paths["f1"]) {
		t.Error("an expired plan moved the file")
	}
	protExec(c, "r2", pid, ptrBool(false), nil)
	c.expectError("r2", "unknown-plan")
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestProtectPlanCountsThePermanentDeletes(t *testing.T) {
	s, _, _ := protFixture(t, defaultProtFiles()...)
	c := protScanned(t, s)
	e := protPlan(t, c, "p1", []string{"f1", "f2"}, []string{"f3"}, true)
	if e["delete_permanently"] != true || num(e, "delete_count") != 2 {
		t.Errorf("answer = %v", e)
	}
	want := float64(len("not a program: f1") + len("not a program: f2"))
	if num(e, "delete_size") != want {
		t.Errorf("delete_size = %v, want %v", e["delete_size"], want)
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestProtectExecuteDefaultIsADryRun(t *testing.T) {
	s, _, paths := protFixture(t, defaultProtFiles()...)
	c := protScanned(t, s)
	pid := protPlan(t, c, "p1", []string{"f1"}, nil, false).str("plan")
	for i, dry := range []*bool{nil, ptrBool(true)} {
		protExec(c, "d", pid, dry, nil)
		evs := c.until("protect_execute_done")
		if len(evs) != 2 || evs[0].str("type") != "protect_result" || evs[0].str("state") != "dry-run" ||
			evs[0].str("finding_id") != "f1" {
			t.Fatalf("run %d = %v", i, evs)
		}
		if d := evs[1]; d["dry_run"] != true || num(d, "done") != 0 {
			t.Errorf("done = %v", d)
		}
		if !protExists(paths["f1"]) {
			t.Fatal("a dry run moved the file")
		}
	}
	protExec(c, "r", pid, ptrBool(false), nil)
	evs := c.until("protect_execute_done")
	if evs[0].str("state") != "done" || protExists(paths["f1"]) {
		t.Errorf("the plan did not run after the dry runs: %v", evs)
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestProtectExecuteQuarantinesTheFile(t *testing.T) {
	s, home, paths := protFixture(t, defaultProtFiles()...)
	c := protScanned(t, s)
	pid := protPlan(t, c, "p1", []string{"f1"}, nil, false).str("plan")
	protExec(c, "r", pid, ptrBool(false), nil)
	evs := c.until("protect_execute_done")
	if len(evs) != 2 {
		t.Fatalf("events = %v", evs)
	}
	r, d := evs[0], evs[1]
	if r.str("finding_id") != "f1" || r.str("state") != "done" || r.str("choice") != "quarantine" ||
		r.str("quarantine_id") == "" || r.str("path") != paths["f1"] {
		t.Errorf("result = %v", r)
	}
	if d["dry_run"] != false || num(d, "done") != 1 || num(d, "refused") != 0 || num(d, "failed") != 0 {
		t.Errorf("done = %v", d)
	}
	if protExists(paths["f1"]) {
		t.Error("the file is still in its place")
	}
	if !protExists(paths["f2"]) || !protExists(paths["f3"]) {
		t.Error("a finding that was not picked is gone")
	}
	if !protExists(filepath.Join(home, "Library", "Application Support", "Preen", "Quarantine")) {
		t.Error("no quarantine under the temp home")
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestProtectExecuteRunsOnce(t *testing.T) {
	s, _, _ := protFixture(t, defaultProtFiles()...)
	c := protScanned(t, s)
	pid := protPlan(t, c, "p1", []string{"f1"}, nil, false).str("plan")
	protExec(c, "r", pid, ptrBool(false), nil)
	c.until("protect_execute_done")
	protExec(c, "r2", pid, ptrBool(false), nil)
	c.expectError("r2", "unknown-plan")
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestProtectExecuteDeleteNeedsTheCount(t *testing.T) {
	s, _, paths := protFixture(t, defaultProtFiles()...)
	c := protScanned(t, s)
	e := protPlan(t, c, "p1", []string{"f1"}, nil, true)
	pid := e.str("plan")
	if num(e, "delete_count") != 1 {
		t.Fatalf("plan = %v", e)
	}
	protExec(c, "a", pid, ptrBool(false), nil)
	c.expectError("a", "count-mismatch")
	if !protExists(paths["f1"]) {
		t.Fatal("deleted without the count")
	}
	protExec(c, "b", pid, ptrBool(false), ptrInt(5))
	c.expectError("b", "count-mismatch")
	if !protExists(paths["f1"]) {
		t.Fatal("deleted with a wrong count")
	}
	// The wrong count used the plan up: the right count needs a new plan.
	protExec(c, "c0", pid, ptrBool(false), ptrInt(1))
	c.expectError("c0", "unknown-plan")
	pid = protPlan(t, c, "p1", []string{"f1"}, nil, true).str("plan")
	protExec(c, "c", pid, ptrBool(false), ptrInt(1))
	evs := c.until("protect_execute_done")
	if evs[0].str("state") != "done" || evs[0].str("choice") != "delete-permanently" || protExists(paths["f1"]) {
		t.Errorf("result = %v", evs)
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestProtectExecuteKeepWritesTheKeepList(t *testing.T) {
	s, home, paths := protFixture(t, protFile{"f3", "Downloads/c.bin", scan.GroupSuspicious})
	c := protScanned(t, s)
	pid := protPlan(t, c, "p1", nil, []string{"f3"}, false).str("plan")
	protExec(c, "r", pid, ptrBool(false), nil)
	evs := c.until("protect_execute_done")
	if evs[0].str("choice") != "keep" || evs[0].str("state") != "done" {
		t.Errorf("result = %v", evs)
	}
	if !protExists(paths["f3"]) {
		t.Error("a kept file is gone")
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
	es, err := keepStore(t, home).List()
	if err != nil {
		t.Fatal(err)
	}
	if len(es) != 1 || es[0].Path != paths["f3"] {
		t.Errorf("keep list = %v", es)
	}
}

func TestProtectExecuteClearsTheScan(t *testing.T) {
	s, _, _ := protFixture(t, defaultProtFiles()...)
	c := protScanned(t, s)
	pid := protPlan(t, c, "p1", []string{"f1"}, nil, false).str("plan")
	other := protPlan(t, c, "p1", []string{"f1"}, nil, false).str("plan")
	protExec(c, "r", pid, ptrBool(false), nil)
	c.until("protect_execute_done")
	c.send(`{"type":"protect_plan","request_id":"a","scan":"p1"}`)
	c.expectError("a", "unknown-session")
	protExec(c, "b", other, nil, nil)
	c.expectError("b", "unknown-plan")
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

// blockRun makes a real run wait inside its first move. started closes when
// the run is in the move; closing release lets it go on.
func blockRun(t *testing.T) (started <-chan struct{}, release func()) {
	t.Helper()
	st, rel := make(chan struct{}), make(chan struct{})
	var once sync.Once
	t.Cleanup(act.SetBeforeRenameForTest(func(string) {
		once.Do(func() { close(st) })
		<-rel
	}))
	var o sync.Once
	return st, func() { o.Do(func() { close(rel) }) }
}

// T058
func TestProtectPlanIsRefusedDuringAnAppliedRun(t *testing.T) {
	s, _, _ := protFixture(t, defaultProtFiles()...)
	c := protScanned(t, s)
	pid := protPlan(t, c, "p1", []string{"f1"}, nil, false).str("plan")
	started, release := blockRun(t)
	defer release()
	protExec(c, "r", pid, ptrBool(false), nil)
	<-started
	c.send(`{"type":"protect_plan","request_id":"a","scan":"p1","picks":["f2"]}`)
	if e := c.expectError("a", "busy"); e.str("message") != protectRunBusyText {
		t.Errorf("message = %q", e.str("message"))
	}
	release()
	c.until("protect_execute_done")
	// The run is over: its scan is gone, so no plan can come from it.
	c.send(`{"type":"protect_plan","request_id":"b","scan":"p1"}`)
	c.expectError("b", "unknown-session")
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

// T058: a plan that was being made when the run started is not kept.
func TestPlansAreDroppedWhenARunEnds(t *testing.T) {
	s, _, _ := protFixture(t, defaultProtFiles()...)
	c := protScanned(t, s)
	pid := protPlan(t, c, "p1", []string{"f1"}, nil, false).str("plan")
	other := protPlan(t, c, "p1", []string{"f1", "f2"}, nil, false).str("plan")
	// A run that ends in an error drops the other plans too.
	later := time.Now().Add(act.PlanLife + time.Minute)
	restore := act.SetNowForTest(func() time.Time { return later })
	protExec(c, "r", pid, ptrBool(false), nil)
	c.expectError("r", "plan-expired")
	restore()
	protExec(c, "b", other, ptrBool(false), nil)
	c.expectError("b", "unknown-plan")
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

// A dry run changes nothing, so it keeps the plans.
func TestDryRunKeepsThePlans(t *testing.T) {
	s, _, _ := protFixture(t, defaultProtFiles()...)
	c := protScanned(t, s)
	p := protPlan(t, c, "p1", []string{"f1"}, nil, false).str("plan")
	protExec(c, "d", p, ptrBool(true), nil)
	c.until("protect_execute_done")
	protExec(c, "d2", p, ptrBool(true), nil)
	c.until("protect_execute_done")
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

// T059
func TestFailedAppliedRunClearsItsScan(t *testing.T) {
	s, _, paths := protFixture(t, defaultProtFiles()...)
	c := protScanned(t, s)
	pid := protPlan(t, c, "p1", []string{"f1"}, nil, false).str("plan")
	later := time.Now().Add(act.PlanLife + time.Minute)
	t.Cleanup(act.SetNowForTest(func() time.Time { return later }))
	protExec(c, "r", pid, ptrBool(false), nil)
	c.expectError("r", "plan-expired")
	if !protExists(paths["f1"]) {
		t.Fatal("an expired plan moved the file")
	}
	c.send(`{"type":"protect_plan","request_id":"a","scan":"p1"}`)
	if e := c.expectError("a", "unknown-session"); e.str("message") != protectStaleText {
		t.Errorf("message = %q", e.str("message"))
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

// T060: a wrong count uses the plan up.
func TestWrongCountUsesThePlanUp(t *testing.T) {
	s, _, paths := protFixture(t, defaultProtFiles()...)
	c := protScanned(t, s)
	pid := protPlan(t, c, "p1", []string{"f1"}, nil, true).str("plan")
	protExec(c, "a", pid, ptrBool(false), ptrInt(7))
	e := c.expectError("a", "count-mismatch")
	if !strings.Contains(e.str("message"), "make the plan again") {
		t.Errorf("message = %q", e.str("message"))
	}
	// The right count on the same plan is not accepted.
	protExec(c, "b", pid, ptrBool(false), ptrInt(1))
	c.expectError("b", "unknown-plan")
	if !protExists(paths["f1"]) {
		t.Fatal("a used-up plan deleted the file")
	}
	// A missing count is not a try: the plan stays.
	pid = protPlan(t, c, "p1", []string{"f1"}, nil, true).str("plan")
	protExec(c, "c", pid, ptrBool(false), nil)
	c.expectError("c", "count-mismatch")
	protExec(c, "d", pid, ptrBool(false), ptrInt(1))
	c.until("protect_execute_done")
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

// T060: the refusal as root is for real runs only.
func TestRootRefusalAppliesToRealRunsOnly(t *testing.T) {
	s, _, paths := protFixture(t, defaultProtFiles()...)
	s.protIsRoot = func() bool { return true }
	c := protScanned(t, s)
	pid := protPlan(t, c, "p1", []string{"f1"}, nil, true).str("plan")
	protExec(c, "dry", pid, ptrBool(true), nil)
	evs := c.until("protect_execute_done")
	if d := evs[len(evs)-1]; d["dry_run"] != true || evs[0].str("state") != "dry-run" {
		t.Errorf("dry run = %v", evs)
	}
	protExec(c, "real", pid, ptrBool(false), ptrInt(1))
	c.expectError("real", "permanent-as-root")
	if !protExists(paths["f1"]) {
		t.Fatal("deleted as root")
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

// T082
func TestRootCallIsRefusedDuringAPersonsExecute(t *testing.T) {
	s, _, _ := protFixture(t, defaultProtFiles()...)
	c := protScanned(t, s)
	c.send(`{"type":"helper_state","request_id":"hs","state":"ready","build":"1"}`)
	c.next()
	pid := protPlan(t, c, "p1", []string{"f1"}, nil, false).str("plan")
	started, release := blockRun(t)
	defer release()
	protExec(c, "r", pid, ptrBool(false), nil)
	<-started
	c.send(`{"type":"protect_root_plan","request_id":"rp","picks":["f1"]}`)
	if e := c.expectError("rp", "busy"); e.str("message") != protectRunBusyText {
		t.Errorf("message = %q", e.str("message"))
	}
	release()
	c.until("protect_execute_done")
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}
