//go:build preentest

package main

import (
	"context"
	"encoding/json"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/agentlog/seen"
	"github.com/iRavenIO/preen/core/agentlog/store"
	"github.com/iRavenIO/preen/core/serve"
)

func TestAgentLogSessionCommand(t *testing.T) {
	home, at := alHome(t)
	alPut(t, home, alSession, alUse("c3", "printf '\x1b[2J\u202e'; rm -rf /tmp/x", at.Add(6*time.Second)))
	alRun(t, opts{}, 0, "log", "on")
	got := alRun(t, opts{}, 0, "session", "s1", "--steps", "2").stdout
	for _, want := range []string{"Claude Code  s1  please run make", "figures: 3 actions, 1 failed", "requests:", "make lint", "tokens not recorded"} {
		if !strings.Contains(got, want) {
			t.Fatalf("no %q in:\n%s", want, got)
		}
	}
	// Two steps only, and nothing an agent wrote reaches the terminal raw.
	if strings.Contains(got, "  make test  done") || strings.ContainsAny(got, "\x1b\u202e") {
		t.Fatalf("output:\n%q", got)
	}
	lines := strings.Split(strings.TrimSpace(alRun(t, opts{}, 0, "session", "s1", "--json", "--agent", "claude-code").stdout), "\n")
	var head struct {
		Title    string
		Requests []map[string]any
	}
	if len(lines) != 5 || json.Unmarshal([]byte(lines[0]), &head) != nil || head.Title != "please run make" || len(head.Requests) != 1 {
		t.Fatalf("%d %s", len(lines), lines[0])
	}
	for _, args := range [][]string{{"session"}, {"session", "a", "b"}, {"session", "s1", "--steps", "-1"},
		{"session", "s1", "--steps", "1001"}, {"session", "s1", "--agent", "nobody"}} {
		alRun(t, opts{}, 2, args...)
	}
	alRun(t, opts{}, 1, "session", "nope")
	// Two agents with a session of one name: none is picked for the person.
	alPut(t, home, ".codex/sessions/2026/12/20/rollout-x.jsonl", codexSession(at))
	r := alRun(t, opts{}, 2, "session", "s1")
	if !strings.Contains(r.err, "claude-code") || !strings.Contains(r.err, "codex") {
		t.Fatalf("%s", r.err)
	}
	alRun(t, opts{}, 0, "session", "s1", "--agent", "codex")
}

// codexSession is a session of Codex with the same id as that of alHome.
func codexSession(at time.Time) string {
	stamp := at.UTC().Format("2006-01-02T15:04:05.000Z")
	line := func(typ string, payload map[string]any) string {
		b, err := json.Marshal(map[string]any{"timestamp": stamp, "type": typ, "payload": payload})
		if err != nil {
			panic(err)
		}
		return string(b) + "\n"
	}
	return line("session_meta", map[string]any{"id": "s1", "session_id": "s1", "cwd": "/work/demo"}) +
		line("response_item", map[string]any{"type": "function_call", "call_id": "k1", "name": "shell", "arguments": `{"command":["ls"]}`})
}

func TestAgentLogSessionFilesCommand(t *testing.T) {
	home, at := alHome(t)
	alPut(t, home, alSession, alRec("assistant", at.Add(6*time.Second), []any{map[string]any{"type": "tool_use", "id": "f1",
		"name": "Write", "input": map[string]any{"file_path": "/work/demo/a\x1b[2J\u202e.go", "content": "x\ny\n"}}})+
		alEnd("f1", false, at.Add(7*time.Second))+
		alRec("assistant", at.Add(8*time.Second), []any{map[string]any{"type": "tool_use", "id": "f2",
			"name": "Read", "input": map[string]any{"file_path": "/etc/hosts"}}}))
	alRun(t, opts{}, 0, "log", "on")
	got := alRun(t, opts{}, 0, "session", "s1", "--files").stdout
	for _, want := range []string{"  0 reads, 1 changes, 0 failed, +2 -0\n", "/etc/hosts (outside the project)  1 reads"} {
		if !strings.Contains(got, want) {
			t.Fatalf("no %q in:\n%q", want, got)
		}
	}
	if strings.ContainsAny(got, "\x1b\u202e") || strings.Contains(got, "requests:") {
		t.Fatalf("output:\n%q", got)
	}
	lines := strings.Split(strings.TrimSpace(alRun(t, opts{}, 0, "session", "s1", "--files", "--json").stdout), "\n")
	var first struct {
		Path  string
		Added int
	}
	if len(lines) != 3 || json.Unmarshal([]byte(lines[0]), &first) != nil || first.Added != 2 ||
		lines[2] != `{"cut":false,"helpers_cut":false}` {
		t.Fatalf("%q", lines)
	}
}

func TestAgentLogSessionProgramsCommand(t *testing.T) {
	home, at := alHome(t)
	alRun(t, opts{}, 0, "log", "on")
	alRun(t, opts{}, 0, "session", "s1")
	st, err := serve.OpenAgentLog(home, store.Options{})
	if err != nil {
		t.Fatal(err)
	}
	proc := func(id, parent, name, args string, from time.Duration) seen.Program {
		g := seen.Program{ID: id, Parent: parent, PID: 7, Path: "/bin/" + name, Folder: "/work/demo", Args: args,
			Start: at.Add(from), End: at.Add(from + time.Second)}
		if parent == "" {
			g.Agent = "Claude Code"
		}
		return g
	}
	child := proc("2", "1", "sh", "sh -c '\u202ex'", time.Second)
	child.Conns = []seen.Conn{{Proto: "tcp", Addr: netip.MustParseAddr("192.0.2.7"), Port: 443, First: at, Last: at}}
	err = st.PutPrograms(context.Background(), seen.Changes{New: []seen.Program{proc("1", "", "claude", "claude", 0), child,
		proc("3", "2", "make", "make", time.Second), proc("4", "1", "curl", "curl", 30*time.Second)}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := alRun(t, opts{}, 0, "session", "s1", "--programs").stdout
	lines := strings.Split(got, "\n")
	for i, want := range []string{"  claude 7  claude", "  sh 7  ", "    to 192.0.2.7 port 443 tcp", "  make 7  make", "  curl 7  curl  not in the agent's own log"} {
		if !strings.Contains(lines[i], want) {
			t.Fatalf("line %d has no %q:\n%s", i, want, got)
		}
	}
	if !strings.HasPrefix(lines[3], "    ") || strings.ContainsAny(got, "\x1b\u202e") {
		t.Fatalf("output:\n%q", got)
	}
	out := strings.Split(strings.TrimSpace(alRun(t, opts{}, 0, "session", "s1", "--programs", "--json").stdout), "\n")
	var first, last map[string]any
	if len(out) != 5 || json.Unmarshal([]byte(out[0]), &first) != nil || json.Unmarshal([]byte(out[4]), &last) != nil ||
		first["name"] != "claude" || last["source"] != "list" || len(last["hosts"].([]any)) != 1 {
		t.Fatalf("%v", out)
	}
	alRun(t, opts{}, 2, "session", "s1", "--programs", "--files")
}
