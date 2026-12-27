//go:build preentest

package serve

import (
	"encoding/json"
	"testing"
	"time"
)

func alAnswer(id, model string, at time.Time) string {
	b, err := json.Marshal(map[string]any{"type": "assistant", "sessionId": "s1", "cwd": "/work/demo",
		"timestamp": at.UTC().Format("2006-01-02T15:04:05.000Z"),
		"message": map[string]any{"id": id, "model": model, "content": []any{},
			"usage": map[string]any{"input_tokens": 1_000_000, "output_tokens": 1_000_000}}})
	if err != nil {
		panic(err)
	}
	return string(b) + "\n"
}

func TestAgentLogUsage(t *testing.T) {
	e := alServer(t)
	e.write(alSessionFile, alAnswer("msg_1", "claude-sonnet-5-5", alT0.Add(-time.Minute))+
		alAnswer("msg_2", "unlisted-model", alT0))
	e.fill()
	ev := e.ask(`{"type":"agentlog_usage","request_id":"a","session":"s1","limit":200}`)
	list := alList(ev, "usages")
	if len(list) != 2 || list[0]["cost"] != float64(12) || ev.str("prices_read_on") == "" {
		t.Fatalf("usage: %v", ev)
	}
	if _, ok := list[1]["cost"]; ok {
		t.Fatalf("a model with no price got one: %v", list[1])
	}
	act := alList(e.ask(`{"type":"agentlog_activity","request_id":"b"}`), "agents")
	tok := act[0]["tokens"].(map[string]any)
	if act[0]["last"] != nil || tok["recorded"] != true || tok["calls"] != float64(2) || tok["unpriced"] != float64(1) || tok["cost"] != float64(12) {
		t.Fatalf("activity: %v", act)
	}
	ses := e.ask(`{"type":"agentlog_sessions","request_id":"c"}`)
	if s := alList(ses, "sessions"); len(s) != 1 || s[0]["tokens"].(map[string]any)["input"] != float64(2_000_000) || ses.str("tokens_since") == "" {
		t.Fatalf("sessions: %v", ses)
	}
	for _, bad := range []string{`"limit":200`, `"session":"s1"`, `"session":"s1","limit":201`,
		`"session":"s1","limit":1,"page":"x"`, `"session":"s1","limit":1,"path":"/x"`, `"session":"s1","limit":1,"agent":"nobody"`} {
		if ev := e.ask(`{"type":"agentlog_usage","request_id":"d",` + bad + `}`); ev.str("code") != codeBadRequest {
			t.Errorf("%s: %v", bad, ev)
		}
	}
	e.s.uid = func() uint32 { return 0 }
	if ev := e.ask(`{"type":"agentlog_usage","request_id":"e","session":"s1","limit":1}`); ev.str("code") != codeAgentLogAsRoot {
		t.Errorf("root: %v", ev)
	}
	e.done()
}
