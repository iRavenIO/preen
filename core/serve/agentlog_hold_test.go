//go:build preentest

package serve

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/paths"
)

// alHoldServer is a server over a temporary home with one session, s1, that
// made work/run.sh and work/main.go.
func alHoldServer(t *testing.T) (*alEnv, string) {
	t.Helper()
	e := alServer(t)
	// A short name: the name of the test in a path looks like a key to the log.
	dir, err := os.MkdirTemp("", "h")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	if e.home, err = filepath.EvalSymlinks(dir); err != nil {
		t.Fatal(err)
	}
	home := e.home
	e.s.home = func() (string, error) { return home, nil }
	t.Cleanup(paths.SetRootForTest(home))
	// The files are born now, so the log and the watch are at the real time.
	e.k.now = time.Now()
	e.ask(`{"type":"agentlog_set","request_id":"on","on":true,"keep":"everything"}`)
	if err := os.MkdirAll(filepath.Join(home, "work"), 0o755); err != nil {
		t.Fatal(err)
	}
	text := ""
	for i, name := range []string{"run.sh", "main.go"} {
		p := filepath.Join(home, "work", name)
		at := time.Now().Add(-100 * time.Millisecond)
		if err := os.WriteFile(p, []byte("#!x"[:3-i*2]), 0o644); err != nil {
			t.Fatal(err)
		}
		id := "w" + name
		text += alCall(id, "Write", at, map[string]any{"file_path": p})
		done := alResult(id, false, time.Now())
		text += strings.Replace(done, `{`, `{"toolUseResult":{"type":"create"},`, 1)
	}
	e.write(alSessionFile, text)
	return e, filepath.Join(home, "work", "run.sh")
}

// holdList asks for the list and gives the files by name and the plan.
func holdList(e *alEnv) (map[string]map[string]any, string) {
	e.t.Helper()
	ev := e.ask(`{"type":"agentlog_hold_list","request_id":"l","agent":"Claude Code","session":"s1"}`)
	if ev["type"] != "agentlog_hold_list" || ev["more"] != false || ev["expires"] == nil {
		e.t.Fatalf("%v", ev)
	}
	out := map[string]map[string]any{}
	for _, f := range ev["files"].([]any) {
		m := f.(map[string]any)
		out[m["name"].(string)] = m
	}
	return out, ev["plan"].(string)
}

func holdLine(plan, id string, apply bool) string {
	b, _ := json.Marshal(map[string]any{"type": "agentlog_hold", "request_id": "h", "plan": plan, "ids": []string{id}, "apply": apply})
	return string(b)
}

func TestAgentLogHoldRequests(t *testing.T) {
	e, p := alHoldServer(t)
	defer e.done()
	files, plan := holdList(e)
	run := files["run.sh"]
	if run == nil || run["state"] != "made" || run["kind"] != "script" || run["can"] != true || run["ticked"] != true || run["path"] != p {
		t.Fatalf("%v", files)
	}
	if files["main.go"]["ticked"] != false || files["main.go"]["can"] != true {
		t.Errorf("%v", files["main.go"])
	}
	ev := e.ask(holdLine(plan, run["id"].(string), false))
	if ev["type"] != "agentlog_hold" || ev["dry_run"] != true || len(ev["moved"].([]any)) != 1 || len(ev["failed"].([]any)) != 0 {
		t.Fatalf("%v", ev)
	}
	if _, err := os.Lstat(p); err != nil {
		t.Fatal("a dry run moved it")
	}
	ev = e.ask(holdLine(plan, run["id"].(string), true))
	moved, _ := ev["moved"].([]any)
	if len(moved) != 1 || moved[0].(map[string]any)["quarantine_id"] == nil {
		t.Fatalf("%v", ev)
	}
	if _, err := os.Lstat(p); !os.IsNotExist(err) {
		t.Fatal("the file stayed")
	}
	q := e.ask(`{"type":"protect_quarantine","request_id":"q"}`)
	entries, _ := q["entries"].([]any)
	if len(entries) != 1 {
		t.Fatalf("%v", q)
	}
	origin, _ := entries[0].(map[string]any)["origin"].(map[string]any)
	if origin["kind"] != "agent" || origin["agent"] != "Claude Code" || origin["session"] != "s1" {
		t.Errorf("%v", origin)
	}
	ev = e.ask(holdLine(plan, run["id"].(string), true))
	if ev["type"] != "error" || ev["code"] != codeBadRequest {
		t.Errorf("a second run: %v", ev)
	}
}

func TestClientCannotNameAPath(t *testing.T) {
	e, p := alHoldServer(t)
	defer e.done()
	files, plan := holdList(e)
	id := files["run.sh"]["id"].(string)
	other := filepath.Join(e.home, "work", "other")
	for _, line := range []string{
		`{"type":"agentlog_hold_list","request_id":"x","agent":"Claude Code","session":"s1","path":"` + other + `"}`,
		`{"type":"agentlog_hold","request_id":"x","plan":"` + plan + `","ids":["` + id + `"],"apply":true,"path":"` + p + `"}`,
		holdLine(plan, p, true),
		holdLine("0000000000000000", id, true),
		`{"type":"agentlog_hold","request_id":"x","plan":"` + plan + `","ids":["` + id + `"]}`,
		`{"type":"agentlog_hold","request_id":"x","plan":"` + plan + `","ids":[],"apply":true}`,
	} {
		if ev := e.ask(line); ev["type"] != "error" || ev["code"] != codeBadRequest {
			t.Errorf("%s: %v", line, ev)
		}
	}
	if _, err := os.Lstat(p); err != nil {
		t.Fatal("a refused request moved it")
	}
}

func TestAgentLogHoldAfterClear(t *testing.T) {
	e, p := alHoldServer(t)
	defer e.done()
	files, plan := holdList(e)
	e.ask(`{"type":"agentlog_clear","request_id":"c"}`)
	ev := e.ask(holdLine(plan, files["run.sh"]["id"].(string), true))
	if ev["type"] != "error" || !strings.Contains(ev["message"].(string), "cleared") {
		t.Errorf("%v", ev)
	}
	if _, err := os.Lstat(p); err != nil {
		t.Fatal("moved after a clear")
	}
}
