package serve

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/protect/ignore"
)

// protect_root_plan with the finding of real-time protection in place of picks.

const rootFileAsk = `{"type":"protect_root_plan","request_id":"rp","finding":"m1"}`

// rootFileCall sends the request and returns the id of the helper call.
func rootFileCall(t *testing.T, c *client) string {
	t.Helper()
	c.send(rootFileAsk)
	call := nextCall(t, c, "monitor_session")
	if call.str("finding") != "m1" {
		t.Fatalf("call = %v", call)
	}
	for _, k := range []string{"session", "items", "plan", "confirm", "path", "keep"} {
		if _, ok := call[k]; ok {
			t.Errorf("the check call has %s: %v", k, call)
		}
	}
	return call.str("call")
}

func rootFileEvent(c *client, call, reqID, finding string) {
	c.sendRelay(map[string]any{"type": "root_event", "request_id": reqID, "call": call, "event": json.RawMessage(finding)})
}

func rootFileReply(c *client, call, reply string) {
	c.sendRelay(map[string]any{"type": "root_reply", "request_id": "rr", "call": call, "reply": json.RawMessage(reply)})
}

const rootFileDone = `{"type":"protect_scan_done","session":"RS1","verdict":"found","counts":{}}`

func rootFileEnd(t *testing.T, c *client) {
	t.Helper()
	c.noMore()
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestProtectRootFileGolden(t *testing.T) {
	r := checkRelay(t, "protect-file", &fakeEngine{store: openStore(t)}, nil)
	r.finishRelay()
}

func TestProtectRootFilePlanThenRuns(t *testing.T) {
	c, _ := readyRelay(t, &fakeEngine{store: openStore(t)})
	for _, dry := range []bool{true, false} {
		id := rootFileCall(t, c)
		rootFileEvent(c, id, "e1", protRootFinding("f1", "/Library/a"))
		rootFileReply(c, id, rootFileDone)
		plan := nextCall(t, c, "protect_plan")
		if plan.str("session") != "RS1" || fmt.Sprint(plan["items"]) != "[f1]" {
			t.Fatalf("plan call = %v", plan)
		}
		rootFileReply(c, plan.str("call"), protRootPlanReply(protRootPlanItem("f1", "/Library/a", "")))
		e := c.next()
		raw, _ := json.Marshal(e)
		if e.str("type") != "protect_root_plan_done" || e.str("plan") != "PP1" || strings.Contains(string(raw), rootProtDigest) {
			t.Fatalf("plan done = %s", raw)
		}
		call := protRootExecute(t, c, "x", dry)
		if confirm := call.str("confirm"); (dry && confirm != "") || (!dry && confirm != rootProtDigest) {
			t.Errorf("dry %v: confirm = %q", dry, confirm)
		}
	}
	rootFileEnd(t, c)
}

func TestProtectRootFileBadRequests(t *testing.T) {
	for name, fields := range map[string]string{
		"both": `"finding":"m1","picks":["f1"]`, "both with no picks": `"finding":"m1","picks":[]`,
		"neither": `"picks":null`, "null finding": `"finding":null`, "empty": `"finding":""`, "space": `"finding":"a b"`,
		"quote": `"finding":"a\"b"`, "long": `"finding":"` + strings.Repeat("a", maxHelperID+1) + `"`,
	} {
		t.Run(name, func(t *testing.T) {
			c, _ := readyRelay(t, &fakeEngine{store: openStore(t)})
			c.send(`{"type":"protect_root_plan","request_id":"rp",` + fields + `}`)
			c.expectError("rp", "bad-request")
			rootFileEnd(t, c)
		})
	}
}

func TestProtectRootFileNotFoundAgain(t *testing.T) {
	for name, finding := range map[string]string{"none": "", "unclean path": protRootFinding("f1", "/Library/a/../b")} {
		t.Run(name, func(t *testing.T) {
			c, _ := readyRelay(t, &fakeEngine{store: openStore(t)})
			id := rootFileCall(t, c)
			if finding != "" {
				rootFileEvent(c, id, "e1", finding)
				c.expectError("e1", "bad-event")
			}
			rootFileReply(c, id, rootFileDone)
			e := c.next()
			items, _ := e["items"].([]any)
			if e.str("type") != "protect_root_plan_done" || e.str("plan") != "" || len(items) != 1 {
				t.Fatalf("got %v", e)
			}
			it := event(items[0].(map[string]any))
			if it.str("finding_id") != "m1" || it.str("refused") != "changed" || it.str("line") != protectRootNotFoundLine || it.str("path") != "" {
				t.Errorf("item = %v", it)
			}
			rootFileEnd(t, c)
		})
	}
}

// A helper that answers with more than the one file gets no plan of any of them.
func TestProtectRootFileRefusesTwoFindings(t *testing.T) {
	c, _ := readyRelay(t, &fakeEngine{store: openStore(t)})
	id := rootFileCall(t, c)
	rootFileEvent(c, id, "e1", protRootFinding("f1", "/Library/a"))
	rootFileEvent(c, id, "e2", protRootFinding("f2", "/Library/b"))
	c.expectError("e2", "bad-event")
	rootFileReply(c, id, rootFileDone)
	c.expectError("rp", "bad-reply")
	// Nothing is kept and the busy mark is gone.
	c.send(`{"type":"protect_root_execute","request_id":"x","plan":"PP1","dry_run":true}`)
	c.expectError("x", "unknown-plan")
	rootFileCall(t, c)
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestProtectRootFileHelperErrors(t *testing.T) {
	for _, tc := range []struct{ name, code, want string }{
		{"unknown finding", "unknown-finding", protectRootUnlistedText},
		{"older helper", "unsupported", "the helper said: no such thing (unsupported)"},
		{"busy helper", "busy", "the helper is busy with another job (busy)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := readyRelay(t, &fakeEngine{store: openStore(t)})
			id := rootFileCall(t, c)
			rootFileReply(c, id, `{"type":"error","code":"`+tc.code+`","message":"no such thing"}`)
			if e := c.expectError("rp", "root-failed"); e.str("message") != tc.want {
				t.Errorf("message = %q", e.str("message"))
			}
			rootFileEnd(t, c)
		})
	}
}

func TestProtectRootFileBusy(t *testing.T) {
	c, _ := readyRelay(t, &fakeEngine{store: openStore(t)})
	rootFileCall(t, c)
	c.send(`{"type":"protect_root_plan","request_id":"rp2","finding":"m1"}`)
	c.expectError("rp2", "busy")
	c.send(`{"type":"protect_scan","request_id":"s"}`)
	c.expectError("s", "busy")
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestProtectRootFileCancel(t *testing.T) {
	c, _ := readyRelay(t, &fakeEngine{store: openStore(t)})
	id := rootFileCall(t, c)
	c.send(`{"type":"cancel","request_id":"k","target":"rp"}`)
	cancel := nextCall(t, c, "cancel")
	if cancel.str("request") != id {
		t.Fatalf("cancel = %v", cancel)
	}
	rootFileReply(c, cancel.str("call"), `{"type":"ok"}`)
	rootFileReply(c, id, `{"type":"error","code":"cancelled","message":"x"}`)
	c.expectError("rp", "cancelled")
	rootFileEnd(t, c)
}

func TestProtectRootFileLostConnection(t *testing.T) {
	t.Run("the app reports it", func(t *testing.T) {
		c, _ := readyRelay(t, &fakeEngine{store: openStore(t)})
		id := rootFileCall(t, c)
		c.sendRelay(map[string]any{"type": "root_reply", "request_id": "rr", "call": id, "error": "no-answer"})
		if e := c.expectError("rp", "root-failed"); !strings.Contains(e.str("message"), rcNoAnswer) {
			t.Errorf("message = %q", e.str("message"))
		}
		rootFileEnd(t, c)
	})
	t.Run("silence", func(t *testing.T) {
		c, s := readyRelay(t, &fakeEngine{store: openStore(t)})
		s.relay.scanSilence = 50 * time.Millisecond
		rootFileCall(t, c)
		if e := c.expectError("rp", "root-failed"); !strings.Contains(e.str("message"), rcNoAnswer) {
			t.Errorf("message = %q", e.str("message"))
		}
		rootFileEnd(t, c)
	})
}

// The person chose to act on this file, so the keep list does not stop it.
func TestProtectRootFileIsNotStoppedByTheKeepList(t *testing.T) {
	c, s := readyRelay(t, &fakeEngine{store: openStore(t)})
	home := protectHome(t)
	s.home = func() (string, error) { return home, nil }
	sha := strings.Repeat("ab", 32)
	keepStore(t, home, ignore.Entry{SHA256: sha, Path: "/Library/a"})
	id := rootFileCall(t, c)
	rootFileEvent(c, id, "e1", `{"type":"protect_finding","finding":{"id":"f1","path":"/Library/a","size":64,"sha256":"`+sha+`","group":"Malware","running":false}}`)
	rootFileReply(c, id, rootFileDone)
	if plan := nextCall(t, c, "protect_plan"); fmt.Sprint(plan["items"]) != "[f1]" {
		t.Fatalf("plan call = %v", plan)
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}
