//go:build preentest

package serve

import (
	"path/filepath"
	"testing"
	"time"

	"gitlab.com/koushamad/preen/core/paths"
	"gitlab.com/koushamad/preen/core/protect/act"
	"gitlab.com/koushamad/preen/core/protect/scan"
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
	pid := protPlan(t, c, "p1", nil, nil, false).str("plan")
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
	e := protPlan(t, c, "p1", []string{"f2"}, []string{"f3"}, true)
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
	pid := protPlan(t, c, "p1", nil, nil, false).str("plan")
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
	pid := protPlan(t, c, "p1", nil, nil, false).str("plan")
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
	pid := protPlan(t, c, "p1", nil, nil, false).str("plan")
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
	e := protPlan(t, c, "p1", nil, nil, true)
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
	pid := protPlan(t, c, "p1", nil, nil, false).str("plan")
	other := protPlan(t, c, "p1", nil, nil, false).str("plan")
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
