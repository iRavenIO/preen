//go:build preentest

package serve

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

func alOne(t string) string {
	return fmt.Sprintf(`"type":%q,"request_id":"q","agent":"Claude Code","session":"s1"`, t)
}

func TestAgentLogSessionRequests(t *testing.T) {
	e := alServer(t)
	e.seed()
	e.fill()
	ev := e.ask(`{` + alOne("agentlog_session") + `}`)
	figures, _ := ev["figures"].(map[string]any)
	if ev.str("title") != "please run make" || ev.str("state") != "working" || figures["actions"] != float64(3) ||
		len(alList(ev, "requests")) != 1 || ev["more"] != false {
		t.Fatalf("session: %v", ev)
	}
	ev = e.ask(`{` + alOne("agentlog_lanes") + `}`)
	lanes := alList(ev, "lanes")
	if len(lanes) != 8 || lanes[0]["lane"] != "requests" || len(alList(lanes[2], "marks")) != 2 {
		t.Fatalf("lanes: %v", ev)
	}
	// No word of the person, no command and no output in a mark.
	b, _ := json.Marshal(ev)
	for _, text := range []string{"make", "go.mod", "out of"} {
		if strings.Contains(string(b), text) {
			t.Fatalf("the lanes hold %q: %s", text, b)
		}
	}
	ev = e.ask(`{` + alOne("agentlog_steps") + `,"limit":2}`)
	rows, next := alList(ev, "steps"), ev.str("next")
	if len(rows) != 2 || next == "" || rows[0]["line"] != "/work/demo/go.mod" {
		t.Fatalf("steps: %v", ev)
	}
	ev = e.ask(`{` + alOne("agentlog_steps") + `,"limit":200,"page":"` + next + `"}`)
	if got := alList(ev, "steps"); len(got) != 2 || got[1]["kind"] != "request" {
		t.Fatalf("older steps: %v", ev)
	}
	ev = e.ask(`{` + alOne("agentlog_steps") + `,"limit":5,"text":"out of c2","in_output":true,"kinds":["command"],"failed":true}`)
	if got := alList(ev, "steps"); len(got) != 1 || got[0]["id"] != "claude-code:s1:c2" {
		t.Fatalf("search: %v", ev)
	}
	ev = e.ask(`{` + alOne("agentlog_step") + `,"id":"claude-code:s1:c2"}`)
	step, _ := ev["step"].(map[string]any)
	out, _ := step["output"].(map[string]any)
	if step["text"] != "make lint" || step["result"] != "failed" || out["text"] != "out of c2" {
		t.Fatalf("step: %v", ev)
	}
	e.done()
}

// Every number, name and time of these requests is bounded.
func TestAgentLogSessionRefusals(t *testing.T) {
	e := alServer(t)
	e.seed()
	e.fill()
	long := strings.Repeat("a", 201)
	name := strings.Repeat("a", maxAlName+1)
	base := `"agent":"Claude Code","session":"s1"`
	for _, c := range []struct{ op, rest string }{
		{"agentlog_session", `"session":"s1"`},
		{"agentlog_session", `"agent":"Claude Code"`},
		{"agentlog_session", `"agent":"Nobody","session":"s1"`},
		{"agentlog_session", `"agent":"Claude Code","session":"nope"`},
		{"agentlog_session", `"agent":"Codex","session":"s1"`},
		{"agentlog_session", `"agent":"Claude Code","session":"` + name + `"`},
		{"agentlog_session", `"agent":"Claude Code","session":"s1\u001b[2J"`},
		{"agentlog_session", base + `,"text":"a"`},
		{"agentlog_session", base + `,"from":"yesterday"`},
		{"agentlog_session", base + `,"from":"2026-12-24T10:00:00Z","to":"2026-12-24T09:00:00Z"`},
		{"agentlog_lanes", base + `,"from":"0001-01-02T00:00:00Z"`},
		{"agentlog_lanes", base + `,"to":"9999-01-01T00:00:00Z"`},
		{"agentlog_lanes", base + `,"limit":1`},
		{"agentlog_steps", base},
		{"agentlog_steps", base + `,"limit":0`},
		{"agentlog_steps", base + `,"limit":201`},
		{"agentlog_steps", base + `,"limit":2,"kinds":["sing"]`},
		{"agentlog_steps", base + `,"limit":2,"kinds":[` + strings.Repeat(`"web",`, 40) + `"web"]`},
		{"agentlog_steps", base + `,"limit":2,"text":"` + long + `"`},
		{"agentlog_steps", base + `,"limit":2,"page":"nonsense"`},
		{"agentlog_steps", base + `,"limit":2,"page":""  ,"path":"/` + strings.Repeat("a", maxAlProject) + `"`},
		{"agentlog_files", `"session":"s1"`},
		{"agentlog_files", `"agent":"Claude Code","session":"nope"`},
		{"agentlog_files", base + `,"limit":1`},
		{"agentlog_files", base + `,"path":"/a"`},
		{"agentlog_files", base + `,"from":"0001-01-02T00:00:00Z"`},
		{"agentlog_context", `"agent":"Claude Code"`},
		{"agentlog_context", `"agent":"Claude Code","session":"nope"`},
		{"agentlog_context", base + `,"page":"x"`},
		{"agentlog_context", base + `,"to":"soon"`},
		{"agentlog_step", base},
		{"agentlog_step", base + `,"id":"nope"`},
		{"agentlog_step", base + `,"id":"` + name + `"`},
		{"agentlog_step", base + `,"id":"a\u0000"`},
	} {
		e.c.send(`{"type":"` + c.op + `","request_id":"q",` + c.rest + `}`)
		e.c.expectError("q", codeBadRequest)
	}
	// And the engine goes on.
	if ev := e.ask(`{` + alOne("agentlog_session") + `}`); ev.str("title") == "" {
		t.Fatalf("%v", ev)
	}
	e.done()
}

// The watch names the sessions written to, also when only words came.
func TestAgentLogWatchNamesSessions(t *testing.T) {
	e := alServer(t)
	e.seed()
	e.fill()
	e.c.send(`{"type":"agentlog_watch","request_id":"w"}`)
	for ev := e.c.next(); ev.str("type") != "agentlog_activity"; ev = e.c.next() {
	}
	e.k.idle(t)
	e.write(alSessionFile, alLine("user", alT0.Add(-time.Minute), "one more thing"))
	e.k.add(e.k.pending.d)
	e.k.pending.fire <- e.k.Now()
	var ev event
	for ev = e.c.next(); ev.str("type") != "agentlog_changes"; ev = e.c.next() {
	}
	got := alList(ev, "sessions")
	if len(alList(ev, "actions")) != 0 || len(got) != 1 || got[0]["agent"] != "Claude Code" || got[0]["session"] != "s1" {
		t.Fatalf("changes: %v", ev)
	}
	e.c.send(`{"type":"cancel","request_id":"k","target":"w"}`)
	for ev = e.c.next(); ev.str("request_id") != "w" || ev.str("code") != codeCancelled; ev = e.c.next() {
	}
	e.c.send(`{"type":"agentlog_clear","request_id":"c"}`)
	for ev = e.c.next(); ev.str("request_id") != "c"; ev = e.c.next() {
	}
	e.c.send(`{` + alOne("agentlog_session") + `}`)
	e.c.expectError("q", codeBadRequest)
	e.done()
}

// The list with runs: one row with what it needs, by page, and every option of
// it bounded.
func TestAgentLogSessionRuns(t *testing.T) {
	e := alServer(t)
	e.seed()
	e.write(".claude/projects/-p/s2.jsonl", strings.ReplaceAll(
		alBash("d1", "ls", alT0.Add(-2*time.Hour))+alResult("d1", false, alT0.Add(-2*time.Hour)), `"s1"`, `"s2"`))
	e.fill()
	base := `{"type":"agentlog_sessions","request_id":"q","runs":true,`
	ev := e.ask(base + `"limit":1}`)
	rows, next := alList(ev, "sessions"), ev.str("next")
	if len(rows) != 1 || rows[0]["session"] != "s1" || rows[0]["title"] != "please run make" ||
		rows[0]["state"] != "working" || rows[0]["failed"] != float64(1) || rows[0]["helpers"] != float64(0) || next == "" {
		t.Fatalf("runs: %v", ev)
	}
	if shape, _ := rows[0]["shape"].(map[string]any); len(shape) != 4 || len(shape["commands"].(string)) != 40 {
		t.Fatalf("shape: %v", rows[0]["shape"])
	}
	ev = e.ask(base + `"limit":200,"page":"` + next + `"}`)
	if rows = alList(ev, "sessions"); len(rows) != 1 || rows[0]["session"] != "s2" || ev["next"] != nil {
		t.Fatalf("older: %v", ev)
	}
	ev = e.ask(base + `"limit":200,"text":"RUN MAKE"}`)
	if rows = alList(ev, "sessions"); len(rows) != 1 || rows[0]["session"] != "s1" {
		t.Fatalf("search: %v", ev)
	}
	for _, rest := range []string{
		base + `"text":"a"}`,
		base + `"limit":0}`,
		base + `"limit":-1}`,
		base + `"limit":201}`,
		base + `"limit":2,"page":"nonsense"}`,
		base + `"limit":2,"page":"` + strings.Repeat("A", maxAlToken+1) + `"}`,
		base + `"limit":2,"text":"` + strings.Repeat("a", 201) + `"}`,
		base + `"limit":2,"text":"a\u001b[2J"}`,
		base + `"limit":2,"in_entries":false}`,
		base + `"limit":2,"agent":"Nobody"}`,
		base + `"limit":2,"project":"` + strings.Repeat("a", maxAlProject+1) + `"}`,
		base + `"limit":2,"session":"a\u0000"}`,
		base + `"limit":2,"from":"yesterday"}`,
		base + `"limit":2,"path":"/etc"}`,
		`{"type":"agentlog_sessions","request_id":"q","limit":2}`,
		`{"type":"agentlog_sessions","request_id":"q","runs":false,"page":"` + next + `"}`,
	} {
		e.c.send(rest)
		e.c.expectError("q", codeBadRequest)
	}
	// Without runs the answer is the one of before.
	ev = e.ask(`{"type":"agentlog_sessions","request_id":"q"}`)
	if rows = alList(ev, "sessions"); len(rows) != 2 || rows[0]["title"] != nil || rows[0]["shape"] != nil {
		t.Fatalf("without runs: %v", ev)
	}
	e.done()
}

// A path is text of an agent: it reaches the client as the log keeps it, with
// nothing in it that could steer a terminal or a page.
func TestAgentLogSessionFilesAndContext(t *testing.T) {
	e := alServer(t)
	e.seed()
	at := alT0.Add(-30 * time.Minute)
	e.write(alSessionFile, alAnswer("msg_1", "claude-sonnet-5-5", at)+
		alCall("w1", "Write", at, map[string]any{"file_path": "/work/demo/a\n\x1b[2J\u202eb", "content": "one\ntwo\n"})+
		alResult("w1", false, at.Add(time.Second)))
	e.fill()
	ev := e.ask(`{` + alOne("agentlog_files") + `}`)
	files := alList(ev, "files")
	if len(files) != 2 || ev["more"] != false || files[1]["path"] != "go.mod" || files[0]["added"] != float64(2) {
		t.Fatalf("files: %v", ev)
	}
	name, _ := files[0]["path"].(string)
	if strings.ContainsAny(name, "\n\x1b\u202e") || !strings.HasPrefix(name, "a") {
		t.Fatalf("path: %q", name)
	}
	b, _ := json.Marshal("/work/demo/" + name)
	ev = e.ask(`{` + alOne("agentlog_steps") + `,"limit":9,"path":` + string(b) + `}`)
	if len(alList(ev, "steps")) != 1 {
		t.Fatalf("steps of the file: %v", ev)
	}
	ev = e.ask(`{` + alOne("agentlog_context") + `}`)
	if points := alList(ev, "points"); len(points) != 1 || ev["calls"] != float64(1) || ev["recorded"] != true ||
		points[0]["model"] != "claude-sonnet-5-5" || ev["more"] != false {
		t.Fatalf("context: %v", ev)
	}
	e.write(".claude/projects/-p/s1/subagents/agent-h.jsonl", alAnswer("msg_h", "claude-sonnet-5-5", at))
	e.fill()
	e.c.send(`{` + alOne("agentlog_session") + `}`)
	part, last := e.c.next(), e.c.next()
	if got := alList(part, "helper_list"); len(got) != 1 || got[0]["session"] != "agent-h" || part["more"] != true ||
		last["more"] != false || last.str("title") == "" {
		t.Fatalf("helpers: %v %v", part, last)
	}
	e.done()
}
