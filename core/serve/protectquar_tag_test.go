//go:build preentest

package serve

import (
	"testing"

	"github.com/iRavenIO/preen/core/protect/scan"
)

// quarantined moves the files into the temp home's quarantine and returns the
// client, the paths and the ids of the entries.
func quarantined(t *testing.T, files ...protFile) (*client, map[string]string) {
	t.Helper()
	s, _, paths := protFixture(t, files...)
	c := protScanned(t, s)
	var picks []string
	for _, f := range files {
		picks = append(picks, f.id)
	}
	pid := protPlan(t, c, "p1", picks, nil, false).str("plan")
	protExec(c, "x", pid, ptrBool(false), nil)
	c.until("protect_execute_done")
	for _, p := range paths {
		if protExists(p) {
			t.Fatalf("%s was not quarantined", p)
		}
	}
	return c, paths
}

func quarList(t *testing.T, c *client) []any {
	t.Helper()
	c.send(`{"type":"protect_quarantine","request_id":"q"}`)
	e := c.next()
	if e.str("type") != "protect_quarantine" {
		t.Fatalf("list = %v", e)
	}
	list, _ := e["entries"].([]any)
	return list
}

func TestProtectQuarantineListsThePersonsEntries(t *testing.T) {
	c, paths := quarantined(t, protFile{"f1", "Downloads/a.bin", scan.GroupMalware})
	list := quarList(t, c)
	if len(list) != 1 {
		t.Fatalf("entries = %v", list)
	}
	m, _ := list[0].(map[string]any)
	id, _ := m["id"].(string)
	if !quarIDRE.MatchString(id) || m["path"] != paths["f1"] || m["family"] != "Test.Family" || m["group"] != string(scan.GroupMalware) ||
		m["root"] != false || m["size"] != float64(len("not a program: f1")) {
		t.Errorf("entry = %v", m)
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestProtectRestoreDryRunChangesNothing(t *testing.T) {
	c, paths := quarantined(t, protFile{"f1", "Downloads/a.bin", scan.GroupMalware})
	m, _ := quarList(t, c)[0].(map[string]any)
	id := m["id"].(string)
	c.sendJSON(map[string]any{"type": "protect_restore", "request_id": "r", "record": id, "dry_run": true})
	e := c.next()
	if e.str("type") != "protect_restore_done" || e.str("record") != id || e["dry_run"] != true || e["done"] == true {
		t.Fatalf("answer = %v", e)
	}
	for _, k := range []string{"restored", "left"} {
		if _, ok := e[k].([]any); !ok {
			t.Errorf("%s is not an array: %v", k, e[k])
		}
	}
	if protExists(paths["f1"]) {
		t.Error("a dry run put the file back")
	}
	if len(quarList(t, c)) != 1 {
		t.Error("a dry run changed the quarantine")
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestProtectRestorePutsAnEntryBack(t *testing.T) {
	c, paths := quarantined(t, protFile{"f1", "Downloads/a.bin", scan.GroupMalware})
	m, _ := quarList(t, c)[0].(map[string]any)
	id := m["id"].(string)
	c.sendJSON(map[string]any{"type": "protect_restore", "request_id": "r", "record": id, "dry_run": false})
	e := c.next()
	if e.str("type") != "protect_restore_done" || e["done"] != true || e["dry_run"] != false {
		t.Fatalf("answer = %v", e)
	}
	if !protExists(paths["f1"]) {
		t.Error("the file is not back")
	}
	if len(quarList(t, c)) != 0 {
		t.Error("the entry is still listed")
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestProtectQuarantineCleansBidiTextOfThePerson(t *testing.T) {
	name := "Downloads/evil\u202efdp.bin"
	c, _ := quarantined(t, protFile{"f1", name, scan.GroupMalware})
	c.send(`{"type":"protect_quarantine","request_id":"q"}`)
	e := c.next()
	if hasBidi(e) {
		t.Errorf("the list kept a bidi character: %v", e)
	}
	list, _ := e["entries"].([]any)
	if len(list) != 1 {
		t.Fatalf("entries = %v", e)
	}
	id := list[0].(map[string]any)["id"].(string)
	c.sendJSON(map[string]any{"type": "protect_restore", "request_id": "r", "record": id, "dry_run": true})
	if r := c.next(); r.str("type") != "protect_restore_done" || hasBidi(r) {
		t.Errorf("restore answer = %v", r)
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}
