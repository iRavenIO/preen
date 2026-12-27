package serve

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iRavenIO/preen/core/records"
)

// startup_reset needs dry_run; nothing is relayed without it.
func TestStartupResetNeedsDryRun(t *testing.T) {
	c, _ := readyRelay(t, relayFake(t, nil))
	for i, raw := range []string{
		`{"type":"startup_reset","request_id":"a"}`,
		`{"type":"startup_reset","request_id":"b","dry_run":null}`,
	} {
		c.send(raw)
		c.expectError(string(rune('a'+i)), "bad-request")
	}
	c.finish()
}

// The engine relays a reset to the helper as btm_reset with dry_run alone, and
// answers startup_reset_done with the helper's outcome.
func TestStartupResetIsRelayed(t *testing.T) {
	c, _ := readyRelay(t, relayFake(t, nil))
	c.send(`{"type":"startup_reset","request_id":"r","dry_run":false}`)
	ev := nextCall(t, c, "btm_reset")
	for k := range ev {
		switch k {
		case "type", "request_id", "call", "op", "dry_run":
		default:
			t.Errorf("the call carries %q: %v", k, ev)
		}
	}
	if ev["dry_run"] != false {
		t.Errorf("call %v", ev)
	}
	c.sendRelay(map[string]any{"type": "root_reply", "request_id": "rr", "call": ev.str("call"),
		"reply": json.RawMessage(`{"type":"btm_reset_done","dry_run":false,"outcome":"unknown","exit_code":3,"message":"sfltool ended with status 3"}`)})
	done := c.until("startup_reset_done")
	last := done[len(done)-1]
	if last["outcome"] != "unknown" || last["exit_code"] != float64(3) || last["request_id"] != "r" || last["dry_run"] != false {
		t.Errorf("done %v", last)
	}
	c.finish()
}

// A reset macOS refused is relayed as refused, with its status and message,
// and the person's log line says outcome-refused.
func TestStartupResetRefusedOutcome(t *testing.T) {
	c, _ := readyRelay(t, relayFake(t, nil))
	c.send(`{"type":"startup_reset","request_id":"r","dry_run":false}`)
	ev := nextCall(t, c, "btm_reset")
	c.sendRelay(map[string]any{"type": "root_reply", "request_id": "rr", "call": ev.str("call"),
		"reply": json.RawMessage(`{"type":"btm_reset_done","dry_run":false,"outcome":"refused","exit_code":1,"message":"macOS did not allow the reset"}`)})
	done := c.until("startup_reset_done")
	last := done[len(done)-1]
	if last["outcome"] != "refused" || last["exit_code"] != float64(1) || last["message"] != "macOS did not allow the reset" {
		t.Errorf("done %v", last)
	}
	c.finish()
}

// A reply that is not a btm_reset_done, has an outcome outside the list, an
// exit code that does not go with its outcome, or does not go with the
// request, is refused. As the reset was sent, its outcome is unknown.
func TestStartupResetRefusesABadReply(t *testing.T) {
	for _, reply := range []string{
		`{"type":"btm_reset_done","dry_run":false,"outcome":"cleared","exit_code":0,"message":""}`,
		`{"type":"btm_reset_done","dry_run":false,"outcome":"would_run","exit_code":0,"message":""}`,
		`{"type":"btm_reset_done","dry_run":false,"outcome":"done","exit_code":999,"message":""}`,
		`{"type":"btm_reset_done","dry_run":false,"outcome":"done","exit_code":1,"message":""}`,
		`{"type":"btm_reset_done","dry_run":false,"outcome":"failed","exit_code":3,"message":""}`,
		`{"type":"btm_reset_done","dry_run":false,"outcome":"unknown","exit_code":0,"message":""}`,
		`{"type":"btm_reset_done","dry_run":false,"outcome":"refused","exit_code":0,"message":""}`,
		`{"type":"btm_reset_done","dry_run":false,"outcome":"done","exit_code":0,"message":"","args":["clear"]}`,
		`{"type":"free_done","state":"done","exit":0}`,
	} {
		c, _ := readyRelay(t, relayFake(t, nil))
		c.send(`{"type":"startup_reset","request_id":"r","dry_run":false}`)
		ev := nextCall(t, c, "btm_reset")
		c.sendRelay(map[string]any{"type": "root_reply", "request_id": "rr", "call": ev.str("call"), "reply": json.RawMessage(reply)})
		c.expectError("rr", "bad-reply")
		done := c.until("startup_reset_done")
		if last := done[len(done)-1]; last["outcome"] != "unknown" || last["exit_code"] != float64(-1) {
			t.Errorf("%s: done %v", reply, last)
		}
		c.finish()
	}
}

// resetLines reads the person's log lines of resets.
func resetLines(t *testing.T, st *records.Store) []records.RootRecord {
	t.Helper()
	var out []records.RootRecord
	if err := st.ReadEntries(func(e records.Entry) error {
		if e.Root != nil && e.Root.Action == startupResetAction {
			out = append(out, *e.Root)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return out
}

// Once a real reset was sent, a lost answer (the connection broke, no answer
// in time, a refused answer) is "unknown", and the person's log says so. A
// refusal by the helper itself ran nothing: the usual error, and no line.
func TestStartupResetLostAnswerIsUnknown(t *testing.T) {
	for _, code := range []string{"no-helper", "no-answer", "bad-reply", "busy", "not-admin"} {
		f := relayFake(t, nil)
		c, _ := readyRelay(t, f)
		c.send(`{"type":"startup_reset","request_id":"r","dry_run":false}`)
		ev := nextCall(t, c, "btm_reset")
		c.sendRelay(map[string]any{"type": "root_reply", "request_id": "rr", "call": ev.str("call"), "error": code})
		if code == "busy" || code == "not-admin" {
			c.expectError("r", "root-failed")
			if lines := resetLines(t, f.store); len(lines) != 0 {
				t.Errorf("%s: lines %+v", code, lines)
			}
			c.finish()
			continue
		}
		done := c.until("startup_reset_done")
		last := done[len(done)-1]
		if last["outcome"] != "unknown" || last["exit_code"] != float64(-1) || !strings.Contains(last.str("message"), "may be partly done") {
			t.Errorf("%s: done %v", code, last)
		}
		lines := resetLines(t, f.store)
		if len(lines) != 1 || lines[0].State != records.RootFailed || lines[0].Reason != "outcome-unknown" {
			t.Errorf("%s: lines %+v", code, lines)
		}
		c.finish()
	}
}

// A cancel from the window does not stop a real reset: no cancel goes to the
// helper, and the answer is the helper's own.
func TestStartupResetIsNotCancelled(t *testing.T) {
	c, _ := readyRelay(t, relayFake(t, nil))
	c.send(`{"type":"startup_reset","request_id":"r","dry_run":false}`)
	ev := nextCall(t, c, "btm_reset")
	c.send(`{"type":"cancel","request_id":"k","target":"r"}`)
	c.sendRelay(map[string]any{"type": "root_reply", "request_id": "rr", "call": ev.str("call"),
		"reply": json.RawMessage(`{"type":"btm_reset_done","dry_run":false,"outcome":"done","exit_code":0,"message":""}`)})
	done := c.until("startup_reset_done")
	for _, e := range done {
		if e.str("type") == "root_call" && e.str("op") == "cancel" {
			t.Errorf("a cancel was sent to the helper: %v", e)
		}
	}
	if last := done[len(done)-1]; last["outcome"] != "done" {
		t.Errorf("done %v", last)
	}
	c.finish()
}

// A person's log line that cannot be written is said in the message; the
// outcome stays.
func TestStartupResetSaysWhenItsLineIsLost(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes through the file mode")
	}
	dir := filepath.Join(t.TempDir(), "records")
	st, err := records.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	f := relayFake(t, nil)
	f.store = st
	c, _ := readyRelay(t, f)
	ents, _ := os.ReadDir(dir)
	for _, e := range ents {
		os.Chmod(filepath.Join(dir, e.Name()), 0o400)
	}
	os.Chmod(dir, 0o500)
	t.Cleanup(func() { os.Chmod(dir, 0o700) })
	c.send(`{"type":"startup_reset","request_id":"r","dry_run":false}`)
	ev := nextCall(t, c, "btm_reset")
	c.sendRelay(map[string]any{"type": "root_reply", "request_id": "rr", "call": ev.str("call"),
		"reply": json.RawMessage(`{"type":"btm_reset_done","dry_run":false,"outcome":"done","exit_code":0,"message":""}`)})
	done := c.until("startup_reset_done")
	last := done[len(done)-1]
	if last["outcome"] != "done" || !strings.Contains(last.str("message"), "the record of this reset could not be written") {
		t.Errorf("done %v", last)
	}
	c.finish()
}

// With no helper the usual error comes back, and the engine runs nothing.
func TestStartupResetWithNoHelper(t *testing.T) {
	c, _ := readyRelay(t, relayFake(t, nil))
	c.send(`{"type":"helper_state","request_id":"hs2","state":"none","build":""}`)
	c.next()
	c.send(`{"type":"startup_reset","request_id":"r","dry_run":false}`)
	e := c.expectError("r", "root-failed")
	if !strings.Contains(e.str("message"), "no-helper") {
		t.Errorf("error %v", e)
	}
	c.finish()
}
