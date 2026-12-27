package serve

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/iRavenIO/preen/core/protect/scan"
)

// protFile is one file the test makes under the temp home and the finding the
// fake scan reports for it.
type protFile struct {
	id, rel string
	group   scan.Group
}

// protFixture makes the files under a new temp home and a server whose fake
// scan reports them. It never looks at the real home.
func protFixture(t *testing.T, files ...protFile) (*server, string, map[string]string) {
	t.Helper()
	home := protectHome(t)
	// A Mac's home always has this folder; the quarantine is made inside it.
	if err := os.MkdirAll(filepath.Join(home, "Library", "Application Support"), 0o755); err != nil {
		t.Fatal(err)
	}
	paths := map[string]string{}
	var fs []scan.Finding
	for _, f := range files {
		p := filepath.Join(home, f.rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		data := []byte("not a program: " + f.id)
		if err := os.WriteFile(p, data, 0o644); err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(data)
		fs = append(fs, scan.Finding{ID: f.id, Path: p, Size: int64(len(data)), SHA256: hex.EncodeToString(sum[:]),
			Group: f.group, Family: "Test.Family", RuleID: "test.rule"})
		paths[f.id] = p
	}
	fake := &fakeProtect{run: func(context.Context, scan.Options) (scan.Result, error) {
		return scan.Result{Verdict: scan.VerdictFound, Summary: "found", Findings: fs}, nil
	}}
	s := protectServer(t, fake, home)
	protRoot(t, home)
	s.protIsRoot = func() bool { return false }
	return s, home, paths
}

func defaultProtFiles() []protFile {
	return []protFile{
		{"f1", "Downloads/a.bin", scan.GroupMalware},
		{"f2", "Downloads/b.bin", scan.GroupSuspicious},
		{"f3", "Downloads/c.bin", scan.GroupSuspicious},
	}
}

// protScanned starts the server, says hello and runs one Protection scan.
func protScanned(t *testing.T, s *server) *client {
	t.Helper()
	c := start(t, s)
	c.hello()
	c.send(`{"type":"protect_scan","request_id":"s"}`)
	if e := c.next(); e.str("type") != "protect_scan_done" {
		t.Fatalf("scan = %v", e)
	}
	return c
}

// protPlan asks for a plan and returns its answer.
func protPlan(t *testing.T, c *client, scanID string, picks, keeps []string, del bool) event {
	t.Helper()
	c.sendJSON(map[string]any{"type": "protect_plan", "request_id": "pl", "scan": scanID, "picks": picks, "keeps": keeps,
		"delete_permanently": del})
	e := c.next()
	if e.str("type") != "protect_plan_done" || e.str("plan") == "" {
		t.Fatalf("plan = %v", e)
	}
	return e
}

func protExec(c *client, id, planID string, dry *bool, count *int) {
	m := map[string]any{"type": "protect_execute", "request_id": id, "plan": planID}
	if dry != nil {
		m["dry_run"] = *dry
	}
	if count != nil {
		m["confirmed_count"] = *count
	}
	c.sendJSON(m)
}

func ptrBool(b bool) *bool { return &b }
func ptrInt(n int) *int    { return &n }

func protExists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

func num(e event, k string) float64 { n, _ := e[k].(float64); return n }

func TestProtectPlanNeedsTheLastScan(t *testing.T) {
	s, _, _ := protFixture(t, defaultProtFiles()...)
	c := start(t, s)
	c.hello()
	c.send(`{"type":"protect_plan","request_id":"a","scan":"p1"}`)
	e := c.expectError("a", "unknown-session")
	if e.str("message") != "the Protection scan is not the last one; scan again" {
		t.Errorf("message = %q", e.str("message"))
	}
	c.send(`{"type":"protect_scan","request_id":"s1"}`)
	c.next()
	c.send(`{"type":"protect_scan","request_id":"s2"}`)
	c.next()
	c.send(`{"type":"protect_plan","request_id":"b","scan":"p1"}`)
	c.expectError("b", "unknown-session")
	c.send(`{"type":"protect_plan","request_id":"c","scan":""}`)
	c.expectError("c", "unknown-session")
	protPlan(t, c, "p2", nil, nil, false)
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestProtectPlanUnknownFindingIsRefused(t *testing.T) {
	s, _, _ := protFixture(t, defaultProtFiles()...)
	c := protScanned(t, s)
	c.send(`{"type":"protect_plan","request_id":"a","scan":"p1","picks":["f9"]}`)
	if e := c.expectError("a", "bad-request"); e.str("message") != "a finding is not in the scan" {
		t.Errorf("message = %q", e.str("message"))
	}
	c.send(`{"type":"protect_plan","request_id":"b","scan":"p1","keeps":["/etc/passwd"]}`)
	c.expectError("b", "bad-request")
	ids := make([]string, 10_001)
	for i := range ids {
		ids[i] = "f1"
	}
	c.sendJSON(map[string]any{"type": "protect_plan", "request_id": "c", "scan": "p1", "picks": ids})
	if e := c.expectError("c", "bad-request"); e.str("message") != "too many findings" {
		t.Errorf("message = %q", e.str("message"))
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
	s.protMu.Lock()
	defer s.protMu.Unlock()
	if len(s.protPlans) != 0 {
		t.Errorf("plans kept: %d", len(s.protPlans))
	}
}

func TestProtectPlanPickedAndKeptIsRefused(t *testing.T) {
	s, _, _ := protFixture(t, defaultProtFiles()...)
	c := protScanned(t, s)
	c.send(`{"type":"protect_plan","request_id":"a","scan":"p1","picks":["f2"],"keeps":["f2"]}`)
	if e := c.expectError("a", "bad-request"); e.str("message") != "a finding is both picked and kept" {
		t.Errorf("message = %q", e.str("message"))
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestProtectPlanAnswerHidesIdentsAndDigest(t *testing.T) {
	s, home, paths := protFixture(t, defaultProtFiles()...)
	c := protScanned(t, s)
	e := protPlan(t, c, "p1", []string{"f1", "f2"}, []string{"f3"}, false)
	raw, _ := json.Marshal(e)
	for _, bad := range []string{"digest", "item_id", "parent_id", "procs", "agent_id", `"home"`, "sha256"} {
		if strings.Contains(string(raw), bad) {
			t.Errorf("answer holds %s: %s", bad, raw)
		}
	}
	items, _ := e["items"].([]any)
	if len(items) != 3 {
		t.Fatalf("items = %v", e["items"])
	}
	want := map[string]string{"f1": "quarantine", "f2": "quarantine", "f3": "keep"}
	for _, x := range items {
		it, _ := x.(map[string]any)
		fid, _ := it["finding_id"].(string)
		if it["choice"] != want[fid] || it["path"] != paths[fid] || it["group"] == nil || it["offers"] == nil {
			t.Errorf("item = %v", it)
		}
		delete(it, "path")
		delete(it, "target")
	}
	rest, _ := json.Marshal(items)
	if strings.Contains(string(rest), home) {
		t.Errorf("the home is named outside path and target: %s", rest)
	}
	if n := num(e, "expires_in"); n < 590 || n > 600 {
		t.Errorf("expires_in = %v", n)
	}
	if e["delete_permanently"] != false || num(e, "delete_count") != 0 {
		t.Errorf("answer = %v", e)
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestProtectPlanWhileScanningIsBusy(t *testing.T) {
	s, _, _ := protFixture(t, defaultProtFiles()...)
	inner := s.protScan
	started, release := make(chan struct{}), make(chan struct{})
	var mu sync.Mutex
	calls := 0
	s.protScan = func(ctx context.Context, o scan.Options) (scan.Result, error) {
		mu.Lock()
		calls++
		n := calls
		mu.Unlock()
		if n == 2 {
			close(started)
			<-release
		}
		return inner(ctx, o)
	}
	c := protScanned(t, s)
	c.send(`{"type":"protect_scan","request_id":"s2"}`)
	<-started
	c.send(`{"type":"protect_plan","request_id":"a","scan":"p1"}`)
	c.expectError("a", "busy")
	close(release)
	if e := c.next(); e.str("type") != "protect_scan_done" {
		t.Fatalf("event = %v", e)
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestProtectPlansAreDroppedByANewScan(t *testing.T) {
	s, _, paths := protFixture(t, defaultProtFiles()...)
	c := protScanned(t, s)
	pid := protPlan(t, c, "p1", nil, nil, false).str("plan")
	c.send(`{"type":"protect_scan","request_id":"s2"}`)
	c.next()
	protExec(c, "x", pid, ptrBool(false), nil)
	c.expectError("x", "unknown-plan")
	if !protExists(paths["f1"]) {
		t.Error("the file is gone")
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
	s.protMu.Lock()
	defer s.protMu.Unlock()
	if len(s.protPlans) != 0 {
		t.Errorf("plans kept: %d", len(s.protPlans))
	}
}

func TestProtectPlansKeepAtMostEight(t *testing.T) {
	s, _, _ := protFixture(t, defaultProtFiles()...)
	c := protScanned(t, s)
	var ids []string
	for i := 0; i < 9; i++ {
		ids = append(ids, protPlan(t, c, "p1", nil, nil, false).str("plan"))
	}
	protExec(c, "x", ids[0], nil, nil)
	c.expectError("x", "unknown-plan")
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
	s.protMu.Lock()
	defer s.protMu.Unlock()
	if len(s.protPlans) != 8 || len(s.protOrder) != 8 {
		t.Errorf("plans kept: %d, %d", len(s.protPlans), len(s.protOrder))
	}
}

func TestProtectExecuteUnknownPlan(t *testing.T) {
	s, _, _ := protFixture(t, defaultProtFiles()...)
	c := protScanned(t, s)
	protExec(c, "x", "nope", ptrBool(false), nil)
	if e := c.expectError("x", "unknown-plan"); e.str("message") != "plan: unknown plan" {
		t.Errorf("message = %q", e.str("message"))
	}
	protExec(c, "y", "", nil, nil)
	c.expectError("y", "unknown-plan")
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestProtectExecuteDeleteAsRootIsRefused(t *testing.T) {
	s, _, paths := protFixture(t, defaultProtFiles()...)
	s.protIsRoot = func() bool { return true }
	c := protScanned(t, s)
	pid := protPlan(t, c, "p1", nil, nil, true).str("plan")
	protExec(c, "a", pid, ptrBool(false), ptrInt(1))
	c.expectError("a", "permanent-as-root")
	if !protExists(paths["f1"]) {
		t.Fatal("deleted as root")
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}
