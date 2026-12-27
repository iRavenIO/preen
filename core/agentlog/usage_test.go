package agentlog

import (
	"os"
	"strings"
	"testing"
)

func answer(id, model string, usage m, blocks ...m) m {
	r := rec("assistant", stamp, blocks...)
	msg := r["message"].(m)
	msg["id"], msg["model"] = id, model
	if usage != nil {
		msg["usage"] = usage
	}
	return r
}

func took(in, read, write, out int) m {
	return m{"input_tokens": in, "cache_read_input_tokens": read, "cache_creation_input_tokens": write, "output_tokens": out}
}

func oneUsage(t *testing.T, b Batch) Usage {
	t.Helper()
	if len(b.Usages) != 1 {
		t.Fatalf("usages = %+v", b.Usages)
	}
	return b.Usages[0]
}

func parts(u Usage) [4]int64 { return [4]int64{u.Input, u.CacheRead, u.CacheWrite, u.Output} }

func TestClaudeUsageCountsOncePerMessage(t *testing.T) {
	home := t.TempDir()
	p := write(t, home, mainRel, js(answer("msg_1", "claude-sonnet-5-5", took(1, 2, 3, 4), m{"type": "text", "text": "a"}))+
		js(answer("msg_1", "claude-sonnet-5-5", took(1, 2, 3, 4), m{"type": "text", "text": "b"}))+
		js(answer("msg_1", "claude-sonnet-5-5", took(1, 2, 3, 9), use("c1", "Bash", m{"command": "ls"}))))
	b := read(t, home, mainRel, Cursor{}) // ActionsOnly
	u := oneUsage(t, b)
	if u.ID != "claude-code:s1:msg_1" || parts(u) != [4]int64{1, 2, 3, 9} || u.Model != "claude-sonnet-5-5" ||
		u.Project != "/work/demo" || !u.Start.IsZero() || u.End.IsZero() || len(b.Entries) != 0 {
		t.Fatalf("%+v", u)
	}
	// Two reads of one file give nothing again.
	again := read(t, home, mainRel, b.Cursor)
	if len(again.Usages) != 0 {
		t.Fatalf("again: %+v", again.Usages)
	}
	// A later line of the same answer: a growing usage replaces, in the day of the first.
	grown := answer("msg_1", "claude-sonnet-5-5", took(1, 2, 3, 20))
	grown["timestamp"] = "2026-03-02T10:00:00.000Z"
	appendTo(t, p, js(answer("msg_1", "claude-sonnet-5-5", took(1, 2, 3, 9)))+js(grown))
	next := read(t, home, mainRel, again.Cursor)
	if v := oneUsage(t, next); v.ID != u.ID || v.Output != 20 || !v.End.Equal(u.End) {
		t.Fatalf("grown: %+v", v)
	}
}

func TestClaudeTellsTheHourInTheCache(t *testing.T) {
	home := t.TempDir()
	for want, creation := range map[int64]any{
		7:  m{"ephemeral_5m_input_tokens": 3, "ephemeral_1h_input_tokens": 7},
		10: m{"ephemeral_1h_input_tokens": 99}, // never more than was written
		0:  m{"ephemeral_1h_input_tokens": -1},
	} {
		u := took(1, 2, 10, 4)
		u["cache_creation"] = creation
		write(t, home, mainRel, js(answer("msg_1", "claude-opus-5-6", u)))
		if got := oneUsage(t, read(t, home, mainRel, Cursor{})); got.CacheWriteHour != want || got.CacheWrite != 10 {
			t.Errorf("want %d: %+v", want, got)
		}
	}
}

func TestClaudeWithoutUsage(t *testing.T) {
	home := t.TempDir()
	write(t, home, mainRel, js(answer("msg_1", "claude-sonnet-5-5", nil))+
		js(answer("msg_2", "<synthetic>", took(1, 1, 1, 1)))+
		js(answer("msg_3", "claude-sonnet-5-5", m{"service_tier": "x"})))
	if b := read(t, home, mainRel, Cursor{}); len(b.Usages) != 0 || b.Unreadable != 0 {
		t.Fatalf("%+v %d", b.Usages, b.Unreadable)
	}
}

func TestClaudeHostileUsage(t *testing.T) {
	home := t.TempDir()
	var lines string
	for i, bad := range []any{-1, 100_000_001, 1.5, 1e300, "12", true} {
		u := took(1, 1, 1, 1)
		u["output_tokens"] = bad
		lines += js(answer("msg_"+string(rune('a'+i)), "claude-opus-5-5", u))
	}
	noID := answer("x", "claude-opus-5-5", took(1, 1, 1, 1))
	delete(noID["message"].(m), "id")
	lines += js(noID)
	lines += js(answer("msg_ok", "evil\x1b[31m\u202emodel\nname "+"ghp_"+strings.Repeat("a1B2", 9)+" "+strings.Repeat("x", 500), took(100_000_000, 0, 0, 0)))
	write(t, home, mainRel, lines)
	b := read(t, home, mainRel, Cursor{})
	u := oneUsage(t, b)
	if b.Unreadable != 7 || u.Input != 100_000_000 {
		t.Fatalf("unreadable %d, %+v", b.Unreadable, u)
	}
	if len(u.Model) > maxModel || strings.ContainsAny(u.Model, "\x1b\n\u202e") || strings.Contains(u.Model, "a1B2a1B2") {
		t.Fatalf("model %q", u.Model)
	}
}

func TestClaudeHelperUsage(t *testing.T) {
	home := t.TempDir()
	rel := ".claude/projects/-p/s1/subagents/agent-7.jsonl"
	write(t, home, rel, js(answer("msg_1", "claude-haiku-4-5", took(1, 0, 0, 1))))
	u := oneUsage(t, read(t, home, rel, Cursor{}))
	if u.Session != "agent-7" || u.ParentSession != "s1" || u.ID != "claude-code:agent-7:msg_1" {
		t.Fatalf("%+v", u)
	}
}

const cxRel = ".codex/sessions/2026/03/01/rollout-a.jsonl"

func cxLine(typ, at string, payload m) string {
	return js(m{"timestamp": at, "type": typ, "payload": payload})
}

func cxTotal(at string, in, cached, out, reasoning int) string {
	total := m{"input_tokens": in, "cached_input_tokens": cached, "output_tokens": out,
		"reasoning_output_tokens": reasoning, "total_tokens": in + out}
	return cxLine("event_msg", at, m{"type": "token_count", "info": m{"total_token_usage": total,
		"last_token_usage": total, "model_context_window": 272000}})
}

func TestCodexUsageFromTotals(t *testing.T) {
	home := t.TempDir()
	p := write(t, home, cxRel, cxLine("session_meta", stamp, m{"id": "cx1", "cwd": "/work/demo"})+
		cxLine("turn_context", stamp, m{"cwd": "/work/demo", "model": "gpt-9"})+
		cxLine("event_msg", stamp, m{"type": "token_count", "info": nil})+
		cxTotal(stamp, 100, 40, 10, 4)+
		cxTotal(later, 100, 40, 10, 4)+ // written again
		cxLine("event_msg", later, m{"type": "agent_message", "message": "x"}))
	b := readWith(t, NewCodex(), home, cxRel, Cursor{}, ActionsOnly)
	u := oneUsage(t, b)
	if parts(u) != [4]int64{60, 40, 0, 10} || u.Model != "gpt-9" || u.Window != 272000 || u.Session != "cx1" || b.Unreadable != 0 {
		t.Fatalf("%+v %d", u, b.Unreadable)
	}
	// The next read goes on from the total the cursor holds.
	appendTo(t, p, cxTotal(later, 150, 60, 15, 4))
	b = readWith(t, NewCodex(), home, cxRel, b.Cursor, ActionsOnly)
	if got := parts(oneUsage(t, b)); got != [4]int64{30, 20, 0, 5} {
		t.Fatal(got)
	}
	// A smaller total starts anew.
	appendTo(t, p, cxTotal("2026-03-01T11:00:00.000Z", 7, 0, 2, 0))
	b = readWith(t, NewCodex(), home, cxRel, b.Cursor, ActionsOnly)
	if got := parts(oneUsage(t, b)); got != [4]int64{7, 0, 0, 2} {
		t.Fatal(got)
	}
	// A running sum may pass 100 million; one call may not.
	appendTo(t, p, cxTotal(stamp, 200_000_000, 0, 2, 0)+cxTotal(later, 200_000_005, 0, 2, 0)+cxTotal(later, -1, 0, 2, 0))
	b = readWith(t, NewCodex(), home, cxRel, b.Cursor, ActionsOnly)
	if got := parts(oneUsage(t, b)); got != [4]int64{5, 0, 0, 0} || b.Unreadable != 2 {
		t.Fatal(got, b.Unreadable)
	}
}

func TestCodexSessionThatBeginsWithAnOldSum(t *testing.T) {
	home := t.TempDir()
	write(t, home, cxRel, cxLine("session_meta", stamp, m{"id": "cx1", "cwd": "/work/demo"})+
		cxLine("event_msg", stamp, m{"type": "token_count", "info": m{
			"total_token_usage": m{"input_tokens": 9000, "cached_input_tokens": 5000, "output_tokens": 700, "total_tokens": 9700},
			"last_token_usage":  m{"input_tokens": 50, "cached_input_tokens": 20, "output_tokens": 6, "total_tokens": 56}}}))
	if got := parts(oneUsage(t, readWith(t, NewCodex(), home, cxRel, Cursor{}, ActionsOnly))); got != [4]int64{30, 20, 0, 6} {
		t.Fatal(got)
	}
}

func TestGeminiUsage(t *testing.T) {
	tok := func(out int) m {
		return m{"model": "gemini-3", "tokens": m{"input": 100, "output": out, "cached": 30, "thoughts": 5, "tool": 2, "total": 137}}
	}
	for _, rel := range []string{".gemini/tmp/p/chats/session-a.json", ".gemini/tmp/p/chats/session-a.jsonl"} {
		t.Run(rel[len(rel)-5:], func(t *testing.T) {
			home := t.TempDir()
			lines := strings.HasSuffix(rel, "l")
			body := func(out int) string {
				msgs := []m{gmsg("u1", "user", "hi", nil), gmsg("g1", "gemini", "yes", tok(out)), gmsg("g2", "gemini", "no", nil)}
				if lines {
					return geminiHead + set(msgs...)
				}
				return wholeFile(msgs...)
			}
			p := write(t, home, rel, body(7))
			b := readWith(t, NewGemini(), home, rel, Cursor{}, ActionsOnly)
			u := oneUsage(t, b)
			if parts(u) != [4]int64{70, 30, 0, 12} || u.Model != "gemini-3" || u.ID != "gemini-cli:g1:g1" {
				t.Fatalf("%+v", u)
			}
			// Written again with the same numbers, then with larger ones.
			for _, step := range []struct{ out, want int }{{7, 0}, {9, 1}} {
				if lines {
					appendTo(t, p, set(gmsg("g1", "gemini", "yes", tok(step.out))))
				} else if err := os.WriteFile(p, []byte(body(step.out)+" "), 0o600); err != nil {
					t.Fatal(err)
				}
				b = readWith(t, NewGemini(), home, rel, b.Cursor, ActionsOnly)
				if len(b.Usages) != step.want {
					t.Fatalf("out %d: %+v", step.out, b.Usages)
				}
			}
			if v := b.Usages[0]; v.ID != u.ID || v.Output != 14 {
				t.Fatalf("%+v", v)
			}
		})
	}
}

func TestOpencodeUsageNewTables(t *testing.T) {
	data := func(done bool, out int) m {
		times := m{"created": ocT + 1}
		if done {
			times["completed"] = ocT + 9
		}
		return m{"time": times, "content": []m{}, "model": m{"id": "claude-sonnet-4-5", "providerID": "anthropic"}, "cost": 7,
			"tokens": m{"input": 10, "output": out, "reasoning": 2, "cache": m{"read": 30, "write": 4}}}
	}
	zero := m{"time": m{"created": ocT + 1}, "content": []m{}, "tokens": m{"input": 0, "output": 0, "reasoning": 0, "cache": m{"read": 0, "write": 0}}}
	home, db := ocHome(t, ocSchemaNew+ocSession("session_v2", "ses_1", "ses_0")+ocMsg("msg_1", "ses_1", "assistant", 1, zero))
	b := ocRead(t, home, "ses_1", Cursor{}, ActionsOnly)
	if len(b.Usages) != 0 {
		t.Fatalf("zeros: %+v", b.Usages)
	}
	ocRun(t, db, ocMsg("msg_1", "ses_1", "assistant", 1, data(false, 1)))
	b = ocRead(t, home, "ses_1", b.Cursor, ActionsOnly)
	u := oneUsage(t, b)
	if parts(u) != [4]int64{10, 30, 4, 3} || u.Model != "claude-sonnet-4-5" || u.ParentSession != "ses_0" || u.Start.IsZero() {
		t.Fatalf("%+v", u)
	}
	b = ocRead(t, home, "ses_1", b.Cursor, ActionsOnly)
	if len(b.Usages) != 0 {
		t.Fatalf("again: %+v", b.Usages)
	}
	ocRun(t, db, ocMsg("msg_1", "ses_1", "assistant", 1, data(true, 50)))
	b = ocRead(t, home, "ses_1", b.Cursor, ActionsOnly)
	if v := oneUsage(t, b); v.ID != u.ID || v.Output != 52 || !v.Start.Equal(u.Start) || v.End.IsZero() {
		t.Fatalf("%+v", v)
	}
}

func TestOpencodeUsageOldTables(t *testing.T) {
	msg := asJSON(m{"role": "assistant", "time": m{"created": ocT + 1, "completed": ocT + 5}, "modelID": "big-1", "providerID": "x",
		"tokens": m{"input": 8, "output": 3, "reasoning": 0, "cache": m{"read": 1, "write": 0}}})
	part := func(id string) string {
		return "INSERT INTO part VALUES ('" + id + "','msg_1','ses_1'," + "1,1," + asJSON(m{"type": "text", "text": "a"}) + ");\n"
	}
	home, _ := ocHome(t, ocSchemaOld+ocSession("session", "ses_1", "")+
		"INSERT INTO message VALUES ('msg_1','ses_1',1,1,"+msg+");\n"+part("prt_1")+part("prt_2"))
	b := ocRead(t, home, "ses_1", Cursor{}, ActionsOnly)
	u := oneUsage(t, b)
	if parts(u) != [4]int64{8, 1, 0, 3} || u.Model != "big-1" || u.ID != "opencode:ses_1:msg_1" {
		t.Fatalf("%+v", u)
	}
	if b = ocRead(t, home, "ses_1", b.Cursor, ActionsOnly); len(b.Usages) != 0 {
		t.Fatalf("again: %+v", b.Usages)
	}
}
