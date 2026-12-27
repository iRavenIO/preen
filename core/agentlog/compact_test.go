package agentlog

import (
	"context"
	"encoding/json"
	"testing"
)

const claudeBoundary = `{"type":"system","subtype":"compact_boundary","sessionId":"s","compactMetadata":{"trigger":"auto"}}` + "\n"

func usageLine(message, more string) string {
	return `{"type":"assistant","sessionId":"s",` + more + `"message":{"id":"` + message +
		`","model":"m","usage":{"input_tokens":1,"output_tokens":2}}}` + "\n"
}

func marks(u []Usage) (out []bool) {
	for _, v := range u {
		out = append(out, v.Compacted)
	}
	return out
}

// stored is the cursor as it comes back from the store.
func stored(t *testing.T, c Cursor) (out Cursor) {
	t.Helper()
	b, err := json.Marshal(c)
	if err != nil || json.Unmarshal(b, &out) != nil {
		t.Fatal(err)
	}
	return out
}

func TestCompactedSurvivesTheCursor(t *testing.T) {
	home := t.TempDir()
	path := write(t, home, mainRel, usageLine("a", "")+claudeBoundary)
	first := read(t, home, mainRel, Cursor{})
	if len(first.Usages) != 1 || first.Usages[0].Compacted || first.Cursor.Compacted == "" {
		t.Fatalf("%+v %q", first.Usages, first.Cursor.Compacted)
	}
	// The call before is written again, then the next one.
	appendTo(t, path, usageLine("a", "")+usageLine("b", ""))
	next := read(t, home, mainRel, stored(t, first.Cursor))
	if got := marks(next.Usages); len(got) != 1 || !got[0] || next.Cursor.Compacted != "" {
		t.Fatalf("%v %+v", got, next.Usages)
	}
	// A later line of the same call keeps the mark.
	appendTo(t, path, `{"type":"assistant","sessionId":"s","message":{"id":"b","model":"m","usage":{"input_tokens":1,"output_tokens":9}}}`+"\n"+usageLine("c", ""))
	last := read(t, home, mainRel, stored(t, next.Cursor))
	if got := marks(last.Usages); len(got) != 2 || !got[0] || got[1] {
		t.Fatalf("%v %+v", got, last.Usages)
	}

	// Codex says it in two forms, and once is enough.
	for _, boundary := range []string{cx("compacted", m{"message": "x"}), cx("event_msg", m{"type": "context_compacted"}),
		cx("compacted", m{}) + cx("event_msg", m{"type": "context_compacted"})} {
		tokens := func(n int) string {
			return cx("event_msg", m{"type": "token_count", "info": m{"total_token_usage": m{"input_tokens": n, "output_tokens": n}}})
		}
		rel := ".codex/sessions/2026/12/20/rollout-c.jsonl"
		home := t.TempDir()
		write(t, home, rel, tokens(1)+boundary+tokens(2)+tokens(3))
		b, err := NewCodex().Read(context.Background(), home, rel, Cursor{}, ActionsOnly)
		if err != nil {
			t.Fatal(err)
		}
		if got := marks(b.Usages); len(got) != 3 || got[0] || !got[1] || got[2] {
			t.Fatalf("codex %v", got)
		}
	}
}

func TestCompactedOfAHelperStaysThere(t *testing.T) {
	side := `"isSidechain":true,`
	b := one(t, `{"type":"system","subtype":"compact_boundary","sessionId":"s","isSidechain":true}`+"\n"+usageLine("a", ""))
	if got := marks(b.Usages); len(got) != 1 || got[0] {
		t.Fatalf("a boundary of a sidechain: %v", got)
	}
	b = one(t, claudeBoundary+usageLine("a", side)+usageLine("b", ""))
	if got := marks(b.Usages); len(got) != 2 || got[0] || !got[1] {
		t.Fatalf("a call of a sidechain: %v", got)
	}
	// In the file of a helper every line is of its sidechain.
	home := t.TempDir()
	rel := ".claude/projects/-p/s/subagents/agent-h.jsonl"
	write(t, home, rel, `{"type":"system","subtype":"compact_boundary","sessionId":"s","isSidechain":true}`+"\n"+usageLine("a", side))
	got := read(t, home, rel, Cursor{})
	if len(got.Usages) != 1 || !got.Usages[0].Compacted || got.Usages[0].Session != "agent-h" {
		t.Fatalf("%+v", got.Usages)
	}
}
