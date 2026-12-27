//go:build preentest

package serve

import (
	"context"
	"testing"

	"github.com/iRavenIO/preen/core/protect/scan"
)

func protFileScanned(t *testing.T, c *client, path string) event {
	t.Helper()
	c.sendJSON(map[string]any{"type": "protect_file", "request_id": "f", "path": path})
	e := c.next()
	if e.str("type") != "protect_scan_done" || e.str("scan") == "" {
		t.Fatalf("scan = %v", e)
	}
	return e
}

func TestProtectFileThenPlanAndRun(t *testing.T) {
	s, paths, _ := fileServer(t, defaultProtFiles()...)
	c := start(t, s)
	c.hello()
	first := protFileScanned(t, c, paths["f1"]).str("scan")
	protFileScanned(t, c, paths["f2"])
	// Only the last scan can be planned, as with protect_scan.
	c.sendJSON(map[string]any{"type": "protect_plan", "request_id": "old", "scan": first, "picks": []string{"f1"}, "keeps": []string{}, "delete_permanently": false})
	if e := c.next(); e.str("type") != "error" {
		t.Fatalf("a replaced scan was planned: %v", e)
	}
	protFileScanned(t, c, paths["f1"])
	if !protExists(paths["f1"]) {
		t.Fatal("protect_file moved the file")
	}
	for i, dry := range []bool{true, false} {
		c.sendJSON(map[string]any{"type": "protect_plan", "request_id": "pl", "scan": "p3", "picks": []string{"f1"}, "keeps": []string{}, "delete_permanently": false})
		pid := c.next().str("plan")
		protExec(c, "r", pid, ptrBool(dry), nil)
		evs := c.until("protect_execute_done")
		want := []string{"dry-run", "done"}[i]
		if len(evs) != 2 || evs[0].str("state") != want || protExists(paths["f1"]) != dry {
			t.Fatalf("run %d = %v", i, evs)
		}
		if !dry {
			break
		}
	}
	if !protExists(paths["f2"]) {
		t.Error("another file moved")
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

// A file of root is refused after protect_file as after protect_scan.
func TestProtectFileRefusesAFileOfRoot(t *testing.T) {
	s, _, _ := fileServer(t, defaultProtFiles()...)
	const path = "/private/etc/hosts"
	s.protFile = func(context.Context, scan.Options, string) (scan.Result, error) {
		return scan.Result{Verdict: scan.VerdictFound, Findings: []scan.Finding{{ID: "r1", Path: path, Group: scan.GroupMalware, Family: "F", RuleID: "r"}}}, nil
	}
	c := start(t, s)
	c.hello()
	id := protFileScanned(t, c, path).str("scan")
	c.sendJSON(map[string]any{"type": "protect_plan", "request_id": "pl", "scan": id, "picks": []string{"r1"}, "keeps": []string{}, "delete_permanently": false})
	e := c.next()
	items, _ := e["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["refused"] == nil {
		t.Fatalf("plan = %v", e)
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}
