package agentlog

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Every file here is written by the test, after the form of the agent. None is
// taken from a real session.

// marker stands for content: what a person, a model, a file or a command said.
const secretWords = "CONTENT-MARKER"

func readWith(t *testing.T, r Reader, home, rel string, from Cursor, keep Keep) Batch {
	t.Helper()
	b, err := r.Read(context.Background(), home, rel, from, keep)
	if err != nil {
		t.Fatal(err)
	}
	// The cursor survives being stored.
	stored, err := json.Marshal(b.Cursor)
	if err != nil {
		t.Fatal(err)
	}
	var cur Cursor
	if err := json.Unmarshal(stored, &cur); err != nil {
		t.Fatal(err)
	}
	b.Cursor = cur
	return b
}

// shownStrings is every string a batch gives out or stores.
func shownStrings(b Batch) string {
	var out []string
	add := func(actions []Action) {
		for _, a := range actions {
			out = append(out, a.Project, a.Target, a.Detail, a.Tool)
		}
	}
	add(b.New)
	add(b.Updates)
	for _, o := range b.Cursor.Open {
		add([]Action{o.Action})
	}
	for _, e := range b.Entries {
		out = append(out, e.Text, e.Path, e.Removed, e.Added)
	}
	return strings.Join(append(out, b.Cursor.Project), "\x00")
}

func byID(actions []Action) map[string]Action {
	out := map[string]Action{}
	for _, a := range actions {
		out[a.ID] = a
	}
	return out
}

func entriesOf(entries []Entry, kind EntryKind) (out []Entry) {
	for _, e := range entries {
		if e.Kind == kind {
			out = append(out, e)
		}
	}
	return out
}

// leaves checks that no marker is in an action and that ActionsOnly gives none.
func leaves(t *testing.T, r Reader, home, rel string) {
	t.Helper()
	all := readWith(t, r, home, rel, Cursor{}, Everything)
	all.Entries = nil
	if s := shownStrings(all); strings.Contains(s, secretWords) {
		t.Errorf("content in an action: %q", s)
	}
	least := readWith(t, r, home, rel, Cursor{}, ActionsOnly)
	stored, _ := json.Marshal(least)
	if len(least.Entries) != 0 || strings.Contains(string(stored), secretWords) {
		t.Errorf("content under ActionsOnly: %s", stored)
	}
}

// noSecret checks a file that holds every invented secret.
func noSecret(t *testing.T, r Reader, rel string, file func(text string) string) {
	t.Helper()
	for _, s := range secrets() {
		home := t.TempDir()
		write(t, home, rel, file(s.text))
		b := readWith(t, r, home, rel, Cursor{}, Everything)
		if len(b.New) == 0 || len(b.Entries) == 0 {
			t.Fatalf("nothing read for %q: %+v", s.text, b)
		}
		// The one-line fields do not take out colour codes before the masks,
		// for any agent; the texts of entries do.
		if strings.ContainsRune(s.text, 0x1b) {
			b.New, b.Updates, b.Cursor.Open = nil, nil, nil
		}
		if strings.Contains(shownStrings(b), s.secret) {
			t.Errorf("shown: %q in %q", s.secret, shownStrings(b))
		}
	}
}

// linked checks that a link in the place of a session file, or of a folder
// above it, is neither listed nor read.
func linked(t *testing.T, r Reader, rel, content string) {
	t.Helper()
	outside := t.TempDir()
	target := write(t, outside, rel, content)
	home := t.TempDir()
	p := filepath.Join(home, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, p); err != nil {
		t.Fatal(err)
	}
	found, err := r.Discover(context.Background(), home, time.Time{})
	if err != nil || len(found.Files) != 0 || len(found.Unreadable) != 1 {
		t.Errorf("%v %+v", err, found)
	}
	refusedRead(t, r, home, rel)

	home = t.TempDir()
	top, _, _ := strings.Cut(rel, "/")
	if err := os.Symlink(filepath.Join(outside, top), filepath.Join(home, top)); err != nil {
		t.Fatal(err)
	}
	found, err = r.Discover(context.Background(), home, time.Time{})
	if err != nil || len(found.Files) != 0 || len(found.Unreadable) != 1 {
		t.Errorf("linked folder: %v %+v", err, found)
	}
	refusedRead(t, r, home, rel)
}

func TestReadersWithNothingInstalled(t *testing.T) {
	names := map[string]bool{}
	for _, r := range Readers() {
		names[r.Agent()] = true
		found, err := r.Discover(context.Background(), t.TempDir(), time.Time{})
		if err != nil || len(found.Files)+len(found.Unreadable) != 0 {
			t.Errorf("%s: %v %+v", r.Agent(), err, found)
		}
		if _, err := r.Read(context.Background(), t.TempDir(), "../x.jsonl", Cursor{}, Everything); !errors.Is(err, ErrPath) {
			t.Errorf("%s: %v", r.Agent(), err)
		}
	}
	if len(names) != 5 {
		t.Errorf("%v", names)
	}
}

// Codex

const codexRel = ".codex/sessions/2026/03/01/rollout-2026-03-01T10-00-00-abc.jsonl"

func cx(typ string, payload m) string {
	return js(m{"timestamp": stamp, "type": typ, "payload": payload})
}

func item(payload m) string { return cx("response_item", payload) }

var codexHead = cx("session_meta", m{"id": "t1", "session_id": "t1", "cwd": "/work/demo", "cli_version": "0.9.0"})

func fn(call, tool string, args m) string {
	b, _ := json.Marshal(args)
	return item(m{"type": "function_call", "call_id": call, "name": tool, "arguments": string(b)})
}

func fnOut(call string, output any) string {
	return item(m{"type": "function_call_output", "call_id": call, "output": output})
}

func wrapped(out string, code int) string {
	b, _ := json.Marshal(m{"output": out, "metadata": m{"exit_code": code}})
	return string(b)
}

func cxMessage(role, words string) string {
	return item(m{"type": "message", "role": role, "content": []m{{"type": "input_text", "text": words}}})
}

const patch = "*** Begin Patch\n*** Update File: a.go\n*** Move to: b.go\n@@\n-old " + secretWords + "\n+new " + secretWords +
	"\n*** Add File: c.go\n+added\n*** Delete File: d.go\n*** End Patch"

func TestCodexEveryKind(t *testing.T) {
	home := t.TempDir()
	first := codexHead +
		cx("turn_context", m{"cwd": "/work/other"}) +
		cxMessage("developer", "rules "+secretWords) +
		cxMessage("user", "<environment_context> "+secretWords) +
		cxMessage("user", "# AGENTS.md "+secretWords) +
		cxMessage("user", "please "+secretWords) +
		cxMessage("assistant", "sure "+secretWords) +
		item(m{"type": "reasoning", "summary": []m{{"type": "summary_text", "text": "thinking"}},
			"encrypted_content": "ENCRYPTED", "content": []m{{"type": "reasoning_text", "text": "ENCRYPTED"}}}) +
		cx("event_msg", m{"type": "user_message", "message": "again"}) +
		cx("event_msg", m{"type": "turn_aborted"}) +
		cx("compacted", m{"message": "x"}) +
		fn("list", "shell", m{"command": []string{"bash", "-lc", "cat > f <<EOF\n" + secretWords + "\nEOF"}, "workdir": "/work/sub"}) +
		fn("str", "exec_command", m{"cmd": "go test ./...", "workdir": "/work/other"}) +
		fn("plain", "container.exec", m{"command": []string{"ls", "-l"}}) +
		fn("sc", "shell_command", m{"command": "pwd"}) +
		item(m{"type": "local_shell_call", "call_id": "local", "status": "in_progress",
			"action": m{"type": "exec", "command": []string{"whoami"}}}) +
		item(m{"type": "custom_tool_call", "call_id": "patch", "name": "apply_patch", "input": patch}) +
		fn("patchfn", "apply_patch", m{"input": patch}) +
		fn("patchsh", "shell", m{"command": []string{"apply_patch", patch}}) +
		fn("mcp", "mcp__docs__search", m{"q": secretWords}) +
		item(m{"type": "function_call", "call_id": "ns", "name": "find", "namespace": "mcp__wiki__", "arguments": "{}"}) +
		fn("view", "view_image", m{"path": "/work/p.png"}) +
		fn("plan", "update_plan", m{"plan": secretWords}) +
		item(m{"type": "web_search_call", "status": "completed", "action": m{"type": "search", "query": "go modules"}})
	p := write(t, home, codexRel, first)
	one := readWith(t, NewCodex(), home, codexRel, Cursor{}, Everything)
	if one.Unreadable != 0 || len(one.New) != 13 {
		t.Fatalf("%d unreadable, %d actions: %+v", one.Unreadable, len(one.New), one.New)
	}
	want := []struct {
		call   string
		kind   Kind
		target string
	}{
		{"list", KindCommand, "cat > f <<EOF …\nEOF"},
		{"str", KindCommand, "go test ./..."},
		{"plain", KindCommand, "ls -l"},
		{"sc", KindCommand, "pwd"},
		{"local", KindCommand, "whoami"},
		{"patch", KindFileChange, "a.go, b.go, c.go, d.go"},
		{"patchfn", KindFileChange, "a.go, b.go, c.go, d.go"},
		{"patchsh", KindFileChange, "a.go, b.go, c.go, d.go"},
		{"mcp", KindToolServer, "docs/search"},
		{"ns", KindToolServer, "wiki/find"},
		{"view", KindFileRead, "/work/p.png"},
		{"plan", KindOther, ""},
	}
	got := byID(one.New)
	for _, w := range want {
		a := got["codex:t1:"+w.call]
		target := w.target
		if w.call == "list" {
			target = strings.ReplaceAll("cat > f <<EOF\n…\nEOF", "\n", " ")
		}
		if a.Kind != w.kind || a.Target != target || a.Result != ResultOpen || a.Project != "/work/other" ||
			a.Version != "0.9.0" || a.Agent != "Codex" || a.Session != "t1" {
			t.Errorf("%s: %+v", w.call, a)
		}
	}
	if a := got["codex:t1:list"]; a.Detail != "in /work/sub" {
		t.Errorf("%+v", a)
	}
	if a := got["codex:t1:str"]; a.Detail != "" {
		t.Errorf("%+v", a)
	}
	if a := one.New[12]; a.Kind != KindWeb || a.Target != "go modules" || a.Result != ResultDone {
		t.Errorf("%+v", a)
	}
	var by []Asker
	for _, e := range entriesOf(one.Entries, EntryRequest) {
		by = append(by, e.By)
	}
	if len(by) != 4 || by[0] != ByProgram || by[1] != ByProgram || by[2] != ByProgram || by[3] != ByPerson {
		t.Errorf("%v", by)
	}
	if a, th := entriesOf(one.Entries, EntryAnswer), entriesOf(one.Entries, EntryThought); len(a) != 1 || len(th) != 1 || th[0].Text != "thinking" {
		t.Errorf("%+v %+v", a, th)
	}
	changes := entriesOf(one.Entries, EntryChange)
	if len(changes) != 9 || changes[0].Path != "a.go" || changes[0].Removed != "old "+secretWords+"\n" ||
		changes[0].Added != "new "+secretWords+"\n" || changes[1].Added != "added\n" || changes[0].ID != "codex:t1:patch:change:0" {
		t.Errorf("%+v", changes)
	}
	if c := entriesOf(one.Entries, EntryCommand); len(c) != 1 || !strings.Contains(c[0].Text, secretWords) {
		t.Errorf("%+v", c)
	}
	if stored, _ := json.Marshal(one); strings.Contains(string(stored), "ENCRYPTED") {
		t.Error("encrypted or raw reasoning was kept")
	}
	leaves(t, NewCodex(), home, codexRel)

	// The results come in a later read.
	appendTo(t, p, fnOut("list", wrapped("fine "+secretWords, 0))+
		fnOut("str", wrapped("broke", 2))+
		fnOut("plain", m{"content": "no", "success": false})+
		fnOut("sc", "Exit code: 1\nfailed, permission denied, rejected by user\nProcess exited with code 1")+
		fnOut("local", `{"exit_code":1}`)+
		item(m{"type": "custom_tool_call_output", "call_id": "patch", "output": wrapped("Success", 1)})+
		fnOut("mcp", []m{{"type": "input_text", "text": "found"}}))
	two := readWith(t, NewCodex(), home, codexRel, one.Cursor, Everything)
	results := map[string]Result{"list": ResultDone, "str": ResultFailed, "plain": ResultFailed, "sc": ResultDone,
		"local": ResultDone, "patch": ResultFailed, "mcp": ResultDone}
	if len(two.New) != 0 || len(two.Updates) != len(results) || two.Unreadable != 0 {
		t.Fatalf("%+v", two)
	}
	got = byID(two.Updates)
	for call, res := range results {
		if a := got["codex:t1:"+call]; a.Result != res || a.RefusedBy != "" || a.End.IsZero() {
			t.Errorf("%s: %+v", call, a)
		}
	}
	out := entriesOf(two.Entries, EntryOutput)
	if len(out) != 7 || out[0].Text != "fine "+secretWords || out[0].Action != "codex:t1:list" || out[1].Text != "broke" {
		t.Errorf("%+v", out)
	}

	// Archived: the file moves, the IDs stay.
	all := readWith(t, NewCodex(), home, codexRel, Cursor{}, Everything)
	archived := ".codex/archived_sessions/" + filepath.Base(codexRel)
	whole, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	write(t, home, archived, string(whole))
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	found, err := NewCodex().Discover(context.Background(), home, time.Time{})
	if err != nil || len(found.Files) != 1 || found.Files[0].Path != archived {
		t.Fatalf("%v %+v", err, found)
	}
	moved := readWith(t, NewCodex(), home, archived, Cursor{}, Everything)
	if len(moved.New) != len(all.New) || len(moved.Entries) != len(all.Entries) {
		t.Fatalf("%d/%d actions, %d/%d entries", len(moved.New), len(all.New), len(moved.Entries), len(all.Entries))
	}
	for i := range all.New {
		if all.New[i].ID != moved.New[i].ID {
			t.Errorf("%s became %s", all.New[i].ID, moved.New[i].ID)
		}
	}
	for i := range all.Entries {
		if all.Entries[i].ID != moved.Entries[i].ID {
			t.Errorf("%s became %s", all.Entries[i].ID, moved.Entries[i].ID)
		}
	}
}

func TestCodexSessionWithoutItsHead(t *testing.T) {
	home := t.TempDir()
	forked := cx("session_meta", m{"id": "new"}) + cx("session_meta", m{"id": "old"}) + fn("a", "shell", m{"command": "x"})
	write(t, home, codexRel, forked)
	if a := readWith(t, NewCodex(), home, codexRel, Cursor{}, ActionsOnly).New[0]; a.Session != "new" {
		t.Errorf("%+v", a)
	}
	write(t, home, codexRel, fn("a", "shell", m{"command": "x"}))
	if a := readWith(t, NewCodex(), home, codexRel, Cursor{}, ActionsOnly).New[0]; a.Session != "rollout-2026-03-01T10-00-00-abc" {
		t.Errorf("%+v", a)
	}
}

func TestCodexCutStrings(t *testing.T) {
	home := t.TempDir()
	long := strings.Repeat("x\\\"\n", MaxString)
	write(t, home, codexRel, codexHead+fn("a", "shell", m{"command": "echo " + long})+
		item(m{"type": "custom_tool_call", "call_id": "p", "name": "apply_patch",
			"input": "*** Begin Patch\n*** Add File: big\n+" + strings.Repeat("y", 2*MaxString)})+
		fnOut("a", wrapped(long, 1)))
	b := readWith(t, NewCodex(), home, codexRel, Cursor{}, Everything)
	if len(b.New) != 2 || b.Unreadable != 0 || !strings.HasPrefix(b.New[0].Target, "echo x") || b.New[1].Target != "big" {
		t.Fatalf("%d %+v", b.Unreadable, b.New)
	}
	for _, e := range b.Entries {
		if !e.Cut || e.Length < 2*MaxString || len(e.Text)+len(e.Added) > MaxText+8 {
			t.Errorf("%s: cut %v length %d", e.ID, e.Cut, e.Length)
		}
	}
}

func TestCodexSecretsAndLinks(t *testing.T) {
	noSecret(t, NewCodex(), codexRel, func(s string) string {
		return codexHead + cxMessage("user", s) + fn("a", "shell", m{"command": s}) + fnOut("a", wrapped(s, 0)) +
			item(m{"type": "custom_tool_call", "call_id": "p", "name": "apply_patch",
				"input": "*** Add File: f\n+" + strings.ReplaceAll(s, "\n", "\n+")})
	})
	linked(t, NewCodex(), codexRel, fn("a", "shell", m{"command": "outside"}))
	linked(t, NewCodex(), ".codex/archived_sessions/rollout-x.jsonl", "")
}

func TestCodexBrokenAndUnknown(t *testing.T) {
	home := t.TempDir()
	write(t, home, codexRel, "not json\n"+cx("something_new", m{"a": 1})+item(m{"type": "new_item"})+
		cx("response_item", nil)+item(m{"type": "function_call", "name": "x"})+
		item(m{"type": "function_call_output", "call_id": "a b"})+`{"type":"response_item","payload":5}`+"\n"+
		fn("a", "shell", m{"command": "ls"})+`{"type":"resp`)
	b := readWith(t, NewCodex(), home, codexRel, Cursor{}, Everything)
	if len(b.New) != 1 || b.Unreadable != 4 {
		t.Errorf("%d unreadable %+v", b.Unreadable, b.New)
	}
}

func TestCodexBatch(t *testing.T) {
	home := t.TempDir()
	content := codexHead
	for i := range MaxBatch + 20 {
		content += fn("c"+itoa(i), "shell", m{"command": "ls"})
	}
	write(t, home, codexRel, content)
	a := readWith(t, NewCodex(), home, codexRel, Cursor{}, ActionsOnly)
	b := readWith(t, NewCodex(), home, codexRel, a.Cursor, ActionsOnly)
	if !a.More || len(a.New) != MaxBatch || len(b.New) != 20 || b.More || b.New[0].Session != "t1" ||
		len(b.Cursor.Open) != MaxOpen {
		t.Errorf("%v %d %d", a.More, len(a.New), len(b.New))
	}
}

// Copilot CLI

const (
	copilotRel    = ".copilot/session-state/s9.jsonl"
	copilotNewRel = ".copilot/session-state/s9/events.jsonl"
)

func cp(id, typ string, data m) string {
	return js(m{"type": typ, "id": id, "timestamp": stamp, "parentId": nil, "data": data})
}

func start(id, tool string, args any) string {
	return cp("e"+id, "tool.execution_start", m{"toolCallId": id, "toolName": tool, "arguments": args})
}

func done(id string, data m) string {
	data["toolCallId"] = id
	return cp("d"+id, "tool.execution_complete", data)
}

var copilotHead = cp("h", "session.start", m{"sessionId": "s9", "copilotVersion": "1.2.3", "context": m{"cwd": "/work/demo"}})

func TestCopilotEveryKind(t *testing.T) {
	home := t.TempDir()
	first := copilotHead +
		cp("u1", "user.message", m{"content": "please " + secretWords}) +
		cp("u2", "user.message", m{"content": "added " + secretWords, "source": "skill-x"}) +
		cp("a1", "assistant.message", m{"content": "sure " + secretWords, "toolRequests": []m{
			{"toolCallId": "bash", "name": "bash", "arguments": m{"command": "make", "description": "Build"}}}}) +
		start("bash", "bash", m{"command": "make", "description": "Build"}) +
		start("view", "view", m{"path": "/work/a"}) +
		start("create", "create", m{"path": "/work/b", "file_text": secretWords}) +
		start("edit", "edit", m{"path": "/work/c", "old_str": "1" + secretWords, "new_str": "2" + secretWords}) +
		start("sre", "str_replace_editor", m{"command": "view", "path": "/work/d"}) +
		start("patch", "apply_patch", patch) +
		start("grep", "grep", m{"pattern": "func", "path": "/work"}) +
		start("fetch", "web_fetch", m{"url": "https://example.com"}) +
		start("search", "web_search", m{"query": "go"}) +
		start("task", "task", m{"agent_type": "explore", "description": "Look", "prompt": secretWords}) +
		start("ask", "ask_user", m{"question": secretWords}) +
		cp("m", "tool.execution_start", m{"toolCallId": "mcp", "toolName": "docs-find", "mcpServerName": "docs",
			"mcpToolName": "find", "arguments": m{"q": secretWords}}) +
		start("intent", "report_intent", m{"intent": secretWords}) +
		cp("i", "session.info", m{"message": "info"}) +
		cp("x", "session.error", m{"message": "oh"}) +
		cp("y", "abort", m{"reason": "user"}) +
		cp("z", "something.new", m{})
	p := write(t, home, copilotRel, first)
	one := readWith(t, NewCopilot(), home, copilotRel, Cursor{}, Everything)
	if one.Unreadable != 0 || len(one.New) != 13 {
		t.Fatalf("%d unreadable, %d actions", one.Unreadable, len(one.New))
	}
	got := byID(one.New)
	for call, w := range map[string][2]string{
		"bash": {"command", "make"}, "view": {"file_read", "/work/a"}, "create": {"file_change", "/work/b"},
		"edit": {"file_change", "/work/c"}, "sre": {"file_read", "/work/d"}, "patch": {"file_change", "a.go, b.go, c.go, d.go"},
		"grep": {"file_read", "func in /work"}, "fetch": {"web", "https://example.com"}, "search": {"web", "go"},
		"task": {"helper_agent", "explore"}, "ask": {"question", ""}, "mcp": {"tool_server", "docs/find"},
		"intent": {"other", ""},
	} {
		a := got["copilot-cli:s9:"+call]
		if string(a.Kind) != w[0] || a.Target != w[1] || a.Result != ResultOpen || a.Project != "/work/demo" || a.Version != "1.2.3" {
			t.Errorf("%s: %+v", call, a)
		}
	}
	if r := entriesOf(one.Entries, EntryRequest); len(r) != 2 || r[0].By != ByPerson || r[1].By != ByProgram {
		t.Errorf("%+v", r)
	}
	if a, c := entriesOf(one.Entries, EntryAnswer), entriesOf(one.Entries, EntryChange); len(a) != 1 || len(c) != 5 ||
		c[0].Added != secretWords || c[1].Removed != "1"+secretWords || c[1].Added != "2"+secretWords {
		t.Errorf("%+v %+v", a, c)
	}
	leaves(t, NewCopilot(), home, copilotRel)

	appendTo(t, p, done("bash", m{"success": true, "result": m{"content": "built " + secretWords + " <exited with exit code 1>"}})+
		done("view", m{"success": false, "error": m{"message": "no such file", "code": "failure"}})+
		done("create", m{"success": false, "error": m{"message": "no", "code": "rejected"}})+
		done("edit", m{"success": false, "error": m{"message": "no", "code": "denied"}})+
		done("grep", m{"success": false, "error": "rejected by the user"}))
	two := readWith(t, NewCopilot(), home, copilotRel, one.Cursor, Everything)
	got = byID(two.Updates)
	for call, w := range map[string]struct {
		res Result
		by  Refuser
	}{"bash": {ResultDone, ""}, "view": {ResultFailed, ""}, "create": {ResultRefused, RefusedByPerson},
		"edit": {ResultRefused, RefusedByRule}, "grep": {ResultFailed, ""}} {
		if a := got["copilot-cli:s9:"+call]; a.Result != w.res || a.RefusedBy != w.by || a.Session != "s9" {
			t.Errorf("%s: %+v", call, a)
		}
	}
	out := entriesOf(two.Entries, EntryOutput)
	if len(out) != 5 || !strings.HasPrefix(out[0].Text, "built ") || out[1].Text != "no such file" {
		t.Errorf("%+v", out)
	}

	// The later layout: the same session in a folder, with the same IDs.
	all := readWith(t, NewCopilot(), home, copilotRel, Cursor{}, Everything)
	whole, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	write(t, home, copilotNewRel, string(whole))
	moved := readWith(t, NewCopilot(), home, copilotNewRel, Cursor{}, Everything)
	for i := range all.New {
		if all.New[i].ID != moved.New[i].ID {
			t.Errorf("%s became %s", all.New[i].ID, moved.New[i].ID)
		}
	}
	found, err := NewCopilot().Discover(context.Background(), home, time.Time{})
	if err != nil || len(found.Files) != 2 {
		t.Errorf("%v %+v", err, found)
	}
}

func TestCopilotWithoutAProject(t *testing.T) {
	home := t.TempDir()
	write(t, home, copilotNewRel, cp("h", "session.start", m{"sessionId": "s9"})+start("a", "bash", m{"command": "ls"}))
	if a := readWith(t, NewCopilot(), home, copilotNewRel, Cursor{}, ActionsOnly).New[0]; a.Project != "" || a.Session != "s9" {
		t.Errorf("%+v", a)
	}
}

func TestCopilotSecretsLinksAndBrokenLines(t *testing.T) {
	noSecret(t, NewCopilot(), copilotRel, func(s string) string {
		return copilotHead + cp("u", "user.message", m{"content": s}) + start("a", "bash", m{"command": s}) +
			done("a", m{"success": true, "result": m{"content": s}}) + start("b", "create", m{"path": "/f", "file_text": s})
	})
	linked(t, NewCopilot(), copilotRel, start("a", "bash", m{"command": "outside"}))
	linked(t, NewCopilot(), copilotNewRel, "")

	home := t.TempDir()
	write(t, home, copilotRel, "not json\n"+`{"type":"user.message","data":5}`+"\n"+
		cp("a", "tool.execution_start", m{})+done("a b", m{})+
		cp("b", "assistant.message", m{"toolRequests": []any{5}})+start("a", "bash", m{"command": "ls"})+`{"type":`)
	b := readWith(t, NewCopilot(), home, copilotRel, Cursor{}, Everything)
	if len(b.New) != 1 || b.Unreadable != 5 {
		t.Errorf("%d unreadable %+v", b.Unreadable, b.New)
	}
}

func FuzzCodexLine(f *testing.F) {
	f.Add([]byte(codexHead))
	f.Add([]byte(fn("a", "shell", m{"command": []string{"bash", "-lc", "x <<E\ny\nE"}})))
	f.Add([]byte(item(m{"type": "custom_tool_call", "call_id": "p", "name": "apply_patch", "input": patch})))
	f.Add([]byte(fnOut("a", wrapped("x", 1))))
	f.Add([]byte(`{"type":"response_item","payload":{"type":"function_call","call_id":"a","name":"shell","arguments":"{\"command\":[\"a\\u00`))
	f.Fuzz(func(t *testing.T, line []byte) {
		var state Cursor
		events, _ := codexLine(line, "s", &state, Everything)
		checkEvents(t, events)
		closeCut(string(line))
	})
}

func FuzzCopilotLine(f *testing.F) {
	f.Add([]byte(copilotHead))
	f.Add([]byte(start("a", "bash", m{"command": "ls"})))
	f.Add([]byte(done("a", m{"success": false, "error": m{"code": "rejected"}})))
	f.Add([]byte(cp("a", "assistant.message", m{"content": "x", "toolRequests": []m{{"toolCallId": "c", "name": "apply_patch", "arguments": patch}}})))
	f.Fuzz(func(t *testing.T, line []byte) {
		var state Cursor
		events, _ := copilotLine(line, "s", &state, Everything)
		checkEvents(t, events)
	})
}

func checkEvents(t *testing.T, events []event) {
	for _, e := range events {
		if a := e.action; a != nil && (len(a.Target) > MaxTarget || len(a.Detail) > MaxDetail || strings.ContainsAny(a.Target, "\n\x1b")) {
			t.Errorf("%+v", a)
		}
		for _, x := range e.entries {
			if len(x.Text) > MaxText || len(x.Added) > MaxText || len(x.Removed) > MaxText {
				t.Errorf("%s is too long", x.ID)
			}
		}
	}
}
