package agentlog

import (
	"slices"
	"testing"
)

// createdOf maps the call of each action that the batch gives to what it says
// was made new; a later line of an action counts.
func createdOf(b Batch) map[string][]string {
	out := map[string][]string{}
	for _, a := range append(slices.Clone(b.New), b.Updates...) {
		out[a.Target] = a.Created
	}
	return out
}

func checkCreated(t *testing.T, got map[string][]string, made, not []string) {
	t.Helper()
	for _, p := range made {
		if !slices.Equal(got[p], []string{p}) {
			t.Errorf("%s: created %v", p, got[p])
		}
	}
	for _, p := range not {
		if c, ok := got[p]; !ok || len(c) != 0 {
			t.Errorf("%s: read %v, created %v", p, ok, c)
		}
	}
}

func TestClaudeCreated(t *testing.T) {
	said := func(id string, isError bool, kind string) string {
		r := rec("user", later, result(id, isError, "done"))
		if kind != "" {
			r["toolUseResult"] = m{"type": kind, "content": secretWords}
		}
		return js(r)
	}
	text := calls(use("new", "Write", m{"file_path": "/w/new"})) + said("new", false, "create") +
		calls(use("old", "Write", m{"file_path": "/w/old"})) + said("old", false, "update") +
		calls(use("none", "Write", m{"file_path": "/w/none"})) + said("none", false, "") +
		calls(use("bad", "Write", m{"file_path": "/w/bad"})) + said("bad", true, "create")
	const rel = ".claude/projects/-p/s1.jsonl"
	home := t.TempDir()
	write(t, home, rel, text)
	checkCreated(t, createdOf(readWith(t, NewClaude(), home, rel, Cursor{}, ActionsOnly)),
		[]string{"/w/new"}, []string{"/w/old", "/w/none", "/w/bad"})
}

func TestCodexCreated(t *testing.T) {
	patch := func(call, body string, code int) string {
		return item(m{"type": "custom_tool_call", "call_id": call, "name": "apply_patch", "input": "*** Begin Patch\n" + body + "*** End Patch"}) +
			item(m{"type": "custom_tool_call_output", "call_id": call, "output": wrapped("ok", code)})
	}
	home := t.TempDir()
	write(t, home, codexRel, codexHead+patch("a", "*** Add File: new\n+x\n", 0)+
		patch("b", "*** Update File: old\n@@\n+x\n", 0)+patch("c", "*** Add File: failed\n+x\n", 1))
	checkCreated(t, createdOf(readWith(t, NewCodex(), home, codexRel, Cursor{}, ActionsOnly)),
		[]string{"new"}, []string{"old", "failed"})
}

func TestCopilotCreated(t *testing.T) {
	home := t.TempDir()
	write(t, home, copilotRel, copilotHead+
		start("a", "create", m{"path": "/w/new", "file_text": "x"})+done("a", m{"success": true})+
		start("b", "edit", m{"path": "/w/old", "old_str": "a", "new_str": "b"})+done("b", m{"success": true})+
		start("c", "create", m{"path": "/w/failed", "file_text": "x"})+done("c", m{"success": false}))
	checkCreated(t, createdOf(readWith(t, NewCopilot(), home, copilotRel, Cursor{}, ActionsOnly)),
		[]string{"/w/new"}, []string{"/w/old", "/w/failed"})
}

func TestGeminiCreated(t *testing.T) {
	call := func(id, path, output string) m {
		return gcall(id, "write_file", "success", m{"file_path": path, "content": "x"}, output)
	}
	home, _ := geminiHome(t, geminiRel, wholeFile(gmsg("m1", "gemini", "done", m{"toolCalls": []m{
		call("a", "/w/new", "Successfully created and wrote to new file: /w/new."),
		call("b", "/w/old", "Successfully overwrote file: /w/old."),
		call("c", "/w/none", ""),
	}})))
	checkCreated(t, createdOf(readWith(t, NewGemini(), home, geminiRel, Cursor{}, ActionsOnly)),
		[]string{"/w/new"}, []string{"/w/old", "/w/none"})
}

func TestOpencodeCreated(t *testing.T) {
	call := func(id, path string, more m) m {
		return ocTool(id, "write", "completed", m{"filePath": path, "content": "x"}, more)
	}
	home, _ := ocHome(t, ocSchemaNew, ocSession("session_v2", "ses_1", ""),
		ocAssistant("msg_1", "ses_1", 1, true,
			call("a", "/w/new", m{"metadata": m{"exists": false}}),
			call("b", "/w/old", m{"metadata": m{"exists": true}}),
			call("c", "/w/none", nil)))
	checkCreated(t, createdOf(ocRead(t, home, "ses_1", Cursor{}, ActionsOnly)),
		[]string{"/w/new"}, []string{"/w/old", "/w/none"})
}
