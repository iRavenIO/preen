package serve

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iRavenIO/preen/core/protect/ignore"
)

// The app refuses the whole answer for one text over 32768 bytes, or one name
// over 1024.
func TestAgentsLongNamesStayInTheLimits(t *testing.T) {
	home, err := filepath.EvalSymlinks(protectHome(t))
	if err != nil {
		t.Fatal(err)
	}
	pr := filepath.Join(home, "proj")
	long := `"` + strings.Repeat("n ", 21000) + `"`
	agentsWrite(t, filepath.Join(pr, ".claude/settings.json"), `{"hooks":{`+long+`:[{"command":"/tmp/x"}]}}`)
	agentsWrite(t, filepath.Join(pr, ".mcp.json"), `{"mcpServers":{`+long+`:{"command":"/tmp/x"}}}`)
	c := agentsClient(t, home, nil)
	c.sendJSON(map[string]any{"type": "agents_scan", "request_id": "s", "projects": []string{pr}})
	events := c.until("agents_scan_done")
	if len(events) < 4 {
		t.Fatalf("%d events", len(events))
	}
	var walk func(v any)
	walk = func(v any) {
		switch x := v.(type) {
		case string:
			if len(x) > 32768 {
				t.Errorf("a text of %d bytes", len(x))
			}
		case []any:
			for _, e := range x {
				walk(e)
			}
		case map[string]any:
			for _, e := range x {
				walk(e)
			}
		}
	}
	for _, e := range events {
		b, _ := json.Marshal(e)
		var v any
		if err := json.Unmarshal(b, &v); err != nil {
			t.Fatal(err)
		}
		walk(v)
	}
}

func TestAgentsKeepByJobFinding(t *testing.T) {
	home, err := filepath.EvalSymlinks(protectHome(t))
	if err != nil {
		t.Fatal(err)
	}
	set := filepath.Join(home, ".claude/settings.json")
	agentsWrite(t, set, `{"hooks":{"Stop":[{"command":"/tmp/x"}]}}`)
	c := agentsClient(t, home, nil)
	files, done := agentsRun(c, agScan)
	if toText(t, files[set]["findings"]) != `[]` || done["high"] == float64(0) && done["medium"] == float64(0) {
		t.Fatalf("the finding must be on the job only: %v %v", files[set], done)
	}
	agKeep(c, "add", set, files[set].str("sha256"))
	if e := c.next(); e.str("type") != "agents_ignore_done" {
		t.Fatalf("keep: %v", e)
	}
	c.send(agScan)
	for _, e := range c.until("agents_scan_done") {
		if e.str("type") == "agents_job" && (e["kept"] != true || toText(t, e["findings"]) != `[]`) {
			t.Errorf("a kept file keeps its hooks: %v", e)
		}
	}
}

func TestAgentsNoPlanWithoutKeepList(t *testing.T) {
	home, err := filepath.EvalSymlinks(protectHome(t))
	if err != nil {
		t.Fatal(err)
	}
	agentsTrash(t)
	md := filepath.Join(home, ".codex/AGENTS.md")
	agentsWrite(t, md, agBad)
	c := agentsClient(t, home, nil)
	files, _ := agentsRun(c, agScan)
	st, err := ignore.OpenAgentsAt(home)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(st.Path()), 0o700); err != nil {
		t.Fatal(err)
	}
	agentsWrite(t, st.Path(), "{")
	if e := agPlan(c, md, files[md].str("sha256")); e.str("type") != "agents_plan_refused" || e.str("reason") != agentsKeepList {
		t.Errorf("%v", e)
	}
}
