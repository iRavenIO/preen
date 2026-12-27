package serve

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/nethist"
)

// The setting "Record network history" and the two recorders: after the
// person turned it off, the engine never records in the helper's place.

func recordDir(s *server) string { d, _ := s.histDir(); return d }

// ownRequests counts what the engine's own store holds.
func ownRequests(t *testing.T, s *server) uint64 {
	t.Helper()
	st, err := nethist.Open(recordDir(s), nethist.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	return st.Totals().Requests
}

func helperLive(t *testing.T, record string, chosen, recording bool) json.RawMessage {
	t.Helper()
	return histMod(t, histLive, func(m map[string]any) {
		m["record"], m["record_chosen"], m["recording"] = record, chosen, recording
	})
}

func noOwn(t *testing.T, s *server) {
	t.Helper()
	s.histMu.Lock()
	defer s.histMu.Unlock()
	if s.own != nil {
		t.Fatal("the own recorder runs")
	}
}

// The helper says it was turned off: the engine does not record, also when the
// helper says it records nothing at all, stops, or the engine starts again
// without it.
func TestEngineDoesNotRecordWhenTheHelperWasTurnedOff(t *testing.T) {
	for _, recording := range []bool{true, false} {
		c, s := histServer(t)
		_, e := histAsk(t, c, `{"type":"net_live","request_id":"a","after":0}`, opNetLive, "a", helperLive(t, "off", true, recording), "")
		if e["record"] != "off" || e.str("epoch") != "0123456789abcdef" {
			t.Fatalf("recording %v: %v", recording, e)
		}
		noOwn(t, s)
		_, f := histAsk(t, c, `{"type":"net_live","request_id":"b","after":0}`, opNetLive, "b", nil, "failed")
		wantCode(t, "helper stopped", f, codeNetFailed)
		noOwn(t, s)
		if err := c.finish(); err != nil {
			t.Fatal(err)
		}
		// A new engine with no helper finds the choice in its own file.
		dir := recordDir(s)
		s2 := testServer(&fakeEngine{store: openStore(t)})
		histFake(t, s2)
		s2.histDir = func() (string, error) { return dir, nil }
		c2 := start(t, s2)
		c2.hello()
		c2.send(`{"type":"net_live","request_id":"l","after":0}`)
		if e := histAnswerOf(t, c2, "l"); e["record"] != "off" {
			t.Fatalf("new engine: %v", e)
		}
		time.Sleep(50 * time.Millisecond)
		if err := c2.finish(); err != nil {
			t.Fatal(err)
		}
		if n := ownRequests(t, s2); n != 0 {
			t.Fatalf("the engine recorded %d requests in the helper's place", n)
		}
	}
}

// Turned off without a helper, then the helper is installed: a helper that was
// never told takes the choice; one that was told keeps its own.
func TestHelperInstalledAfterTheChoice(t *testing.T) {
	for _, chosen := range []bool{false, true} {
		s := testServer(&fakeEngine{store: openStore(t)})
		histFake(t, s)
		s.now = func() time.Time { return relayT0 }
		c := start(t, s)
		c.hello()
		c.send(`{"type":"net_history_record","request_id":"off","on":false}`)
		if e := histAnswerOf(t, c, "off"); e.str("type") != "net_live" || e["record"] != "off" {
			t.Fatalf("own off: %v", e)
		}
		c.send(`{"type":"helper_state","request_id":"hs","state":"ready","build":"1"}`)
		c.next()
		c.send(`{"type":"net_live","request_id":"a","after":0}`)
		call := nextCall(t, c, opNetLive)
		c.sendRelay(map[string]any{"type": "root_reply", "request_id": "r1", "call": call.str("call"), "reply": helperLive(t, "on", chosen, true)})
		want := "on"
		if !chosen {
			call = nextCall(t, c, opNetHistoryRecord)
			if call["on"] != false {
				t.Fatalf("call %v", call)
			}
			c.sendRelay(map[string]any{"type": "root_reply", "request_id": "r2", "call": call.str("call"), "reply": helperLive(t, "off", true, true)})
			want = "off"
		}
		if e := histAnswerOf(t, c, "a"); e["record"] != want {
			t.Fatalf("chosen %v: %v", chosen, e)
		}
		noOwn(t, s)
		if got := nethist.ReadSetting(recordDir(s)); got.On != chosen {
			t.Errorf("chosen %v: own file %+v", chosen, got)
		}
		if err := c.finish(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestNetHistoryRecordThroughTheHelper(t *testing.T) {
	c, s := histServer(t)
	histAsk(t, c, `{"type":"net_live","request_id":"a","after":0}`, opNetLive, "a", helperLive(t, "on", false, true), "")
	call, e := histAsk(t, c, `{"type":"net_history_record","request_id":"o","on":false}`, opNetHistoryRecord, "o", helperLive(t, "off", true, true), "")
	if call["on"] != false || e.str("type") != "net_live" || e["record"] != "off" {
		t.Fatalf("call %v answer %v", call, e)
	}
	if got := nethist.ReadSetting(recordDir(s)); got.On {
		t.Error("the engine did not keep the choice")
	}
	// A refusal of the helper changes nothing here.
	_, f := histAsk(t, c, `{"type":"net_history_record","request_id":"n","on":true}`, opNetHistoryRecord, "n", nil, "not-admin")
	wantCode(t, "refused", f, codeNetFailed)
	if got := nethist.ReadSetting(recordDir(s)); got.On {
		t.Error("a refused change was kept")
	}
	noOwn(t, s)
	c.send(`{"type":"net_history_record","request_id":"m"}`)
	wantCode(t, "no on", histAnswerOf(t, c, "m"), codeBadRequest)
	_, b := histAsk(t, c, `{"type":"net_live","request_id":"b","after":0}`, opNetLive, "b", helperLive(t, "maybe", true, true), "")
	wantCode(t, "bad record", b, codeBadReply)
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

// An older helper does not know the request and says nothing of the setting.
func TestNetHistoryRecordWithAnOlderHelper(t *testing.T) {
	c, s := histServer(t)
	_, a := histAsk(t, c, `{"type":"net_live","request_id":"a","after":0}`, opNetLive, "a", json.RawMessage(histLive), "")
	if _, has := a["record"]; has {
		t.Fatalf("answer %v", a)
	}
	c.send(`{"type":"net_history_record","request_id":"o","on":false}`)
	call := nextCall(t, c, opNetHistoryRecord)
	c.sendRelay(map[string]any{"type": "root_reply", "request_id": "r1", "call": call.str("call"),
		"reply": json.RawMessage(`{"type":"error","code":"bad-request","message":"unknown op"}`)})
	e := histAnswerOf(t, c, "o")
	if e.str("type") != "error" || e.str("message") != histOldHelperText {
		t.Fatalf("older helper: %v", e)
	}
	noOwn(t, s)
	if got := nethist.ReadSetting(recordDir(s)); got.Chosen {
		t.Errorf("kept though nothing changed: %+v", got)
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

// An engine that does not know a field of a newer helper refuses the reply and
// never records in its place. This is what an engine older than the setting
// does with a helper that has it.
func TestEngineThatCannotReadTheHelperDoesNotRecord(t *testing.T) {
	c, s := histServer(t)
	_, e := histAsk(t, c, `{"type":"net_live","request_id":"a","after":0}`, opNetLive, "a",
		histMod(t, histLive, func(m map[string]any) { m["newer_field"] = "x" }), "")
	wantCode(t, "newer helper", e, codeBadReply)
	noOwn(t, s)
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}
