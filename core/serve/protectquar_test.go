package serve

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

const quarID1 = "0123456789abcdef"

func quarRelayEntry(id, path string) string {
	return `{"id":"` + id + `","time":"2026-12-01T10:00:00Z","family":"Fam","group":"Malware","path":"` + path +
		`","size":64,"damaged":"","note":"","root":true}`
}

func quarRelayList(entries ...string) string {
	return `{"type":"protect_quarantine","entries":[` + strings.Join(entries, ",") + `]}`
}

func quarRestoreReply(record string, dry bool, extra string) string {
	return fmt.Sprintf(`{"type":"protect_restore_done","record":%q,"dry_run":%v,"done":%v,"line":"Put back.","restored":["/Library/a"],"left":[]%s}`,
		record, dry, !dry, extra)
}

// quarReply answers the open call with the reply.
func quarReply(c *client, call event, reply string) {
	c.sendRelay(map[string]any{"type": "root_reply", "request_id": "rr", "call": call.str("call"), "reply": json.RawMessage(reply)})
}

func hasBidi(e event) bool {
	b, _ := json.Marshal(e)
	return strings.ContainsRune(string(b), '\u202e') || strings.Contains(string(b), `\u202e`)
}

func TestProtectQuarantineEmptyIsAnEmptyArray(t *testing.T) {
	s := protectServer(t, nil, protectHome(t))
	c := start(t, s)
	c.hello()
	c.send(`{"type":"protect_quarantine","request_id":"q"}`)
	e := c.next()
	list, ok := e["entries"].([]any)
	if e.str("type") != "protect_quarantine" || e.str("request_id") != "q" || !ok || len(list) != 0 {
		t.Fatalf("answer = %v", e)
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestProtectQuarantineFailsWithTheFixedWords(t *testing.T) {
	s := protectServer(t, nil, "")
	s.home = func() (string, error) { return "", fmt.Errorf("no home /secret/place") }
	c := start(t, s)
	c.hello()
	c.send(`{"type":"protect_quarantine","request_id":"q"}`)
	e := c.expectError("q", codeProtectFailed)
	if e.str("message") != "the quarantine could not be read" {
		t.Errorf("message = %q", e.str("message"))
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestProtectRestoreRefusesABadRecord(t *testing.T) {
	s := protectServer(t, nil, protectHome(t))
	c := start(t, s)
	c.hello()
	for i, rec := range []string{"", "/etc/passwd", "0123456789abcde", "0123456789abcdef0", "0123456789ABCDEF", "../0123456789abcdef", "0123456789abcdeg", "0123456789abcdef\n"} {
		for _, name := range []string{"protect_restore", "protect_root_restore"} {
			id := fmt.Sprintf("b%d", i)
			c.sendJSON(map[string]any{"type": name, "request_id": id, "record": rec, "dry_run": true})
			e := c.expectError(id, codeBadRequest)
			if want := name + " needs a record: the id of a quarantine entry"; e.str("message") != want {
				t.Errorf("%q: message = %q", rec, e.str("message"))
			}
		}
	}
	c.noMore()
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestProtectRestoreNeedsDryRun(t *testing.T) {
	s := protectServer(t, nil, protectHome(t))
	c := start(t, s)
	c.hello()
	for _, name := range []string{"protect_restore", "protect_root_restore"} {
		c.sendJSON(map[string]any{"type": name, "request_id": "d", "record": quarID1})
		e := c.expectError("d", codeBadRequest)
		if e.str("message") != name+" needs dry_run" {
			t.Errorf("message = %q", e.str("message"))
		}
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestProtectRestoreIsRefusedDuringAScanAndARun(t *testing.T) {
	s := protectServer(t, nil, protectHome(t))
	c := start(t, s)
	c.hello()
	s.protMu.Lock()
	s.protRunning = true
	s.protMu.Unlock()
	for _, name := range []string{"protect_restore", "protect_root_restore"} {
		c.sendJSON(map[string]any{"type": name, "request_id": "a", "record": quarID1, "dry_run": true})
		if e := c.expectError("a", codeBusy); e.str("message") != protectBusyText {
			t.Errorf("scan: message = %q", e.str("message"))
		}
	}
	s.protMu.Lock()
	s.protRunning, s.protExecuting = false, true
	s.protMu.Unlock()
	for _, name := range []string{"protect_restore", "protect_root_restore"} {
		c.sendJSON(map[string]any{"type": name, "request_id": "b", "record": quarID1, "dry_run": true})
		if e := c.expectError("b", codeBusy); e.str("message") != protectRunBusyText {
			t.Errorf("run: message = %q", e.str("message"))
		}
	}
	s.protMu.Lock()
	s.protExecuting, s.protRootBusy = false, true
	s.protMu.Unlock()
	c.sendJSON(map[string]any{"type": "protect_restore", "request_id": "c", "record": quarID1, "dry_run": true})
	if e := c.expectError("c", codeBusy); e.str("message") != protectRunBusyText {
		t.Errorf("root run: message = %q", e.str("message"))
	}
	// The list only reads, so it is allowed at any time.
	c.send(`{"type":"protect_quarantine","request_id":"q"}`)
	if e := c.next(); e.str("type") != "protect_quarantine" {
		t.Errorf("list during a run = %v", e)
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestProtectRootQuarantineMarksEveryEntryRoot(t *testing.T) {
	c, _ := readyRelay(t, &fakeEngine{store: openStore(t)})
	c.send(`{"type":"protect_root_quarantine","request_id":"q"}`)
	call := nextCall(t, c, "protect_quarantine")
	for _, k := range []string{"record", "dry_run", "confirm", "items", "path"} {
		if _, ok := call[k]; ok {
			t.Errorf("the call has %s: %v", k, call)
		}
	}
	// The helper says root:false for one entry; serve does not trust it.
	other := strings.Replace(quarRelayEntry("fedcba9876543210", "/Library/b"), `"root":true`, `"root":false`, 1)
	quarReply(c, call, quarRelayList(quarRelayEntry(quarID1, "/Library/a"), other))
	e := c.next()
	list, _ := e["entries"].([]any)
	if e.str("type") != "protect_root_quarantine" || e.str("request_id") != "q" || len(list) != 2 {
		t.Fatalf("answer = %v", e)
	}
	for _, x := range list {
		if m, _ := x.(map[string]any); m["root"] != true {
			t.Errorf("entry %v is not root", m)
		}
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestProtectRootQuarantineSaysWhatIsLeftOut(t *testing.T) {
	c, _ := readyRelay(t, &fakeEngine{store: openStore(t)})
	c.send(`{"type":"protect_root_quarantine","request_id":"q"}`)
	call := nextCall(t, c, "protect_quarantine")
	quarReply(c, call, strings.Replace(quarRelayList(quarRelayEntry(quarID1, "/Library/a")), `"entries":`, `"more":3,"entries":`, 1))
	if e := c.next(); e.str("type") != "protect_root_quarantine" || e["more"] != float64(3) {
		t.Fatalf("answer = %v", e)
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestProtectRootRestoreSendsRecordAndDryRunOnly(t *testing.T) {
	for _, dry := range []bool{true, false} {
		c, _ := readyRelay(t, &fakeEngine{store: openStore(t)})
		c.sendJSON(map[string]any{"type": "protect_root_restore", "request_id": "r", "record": quarID1, "dry_run": dry})
		call := nextCall(t, c, "protect_restore")
		keys := map[string]bool{}
		for k := range call {
			keys[k] = true
		}
		for k := range keys {
			switch k {
			case "type", "request_id", "call", "op", "record", "dry_run":
			default:
				t.Errorf("dry=%v: the call has the field %s: %v", dry, k, call)
			}
		}
		if call.str("record") != quarID1 || call["dry_run"] != dry {
			t.Errorf("call = %v", call)
		}
		quarReply(c, call, quarRestoreReply(quarID1, dry, ""))
		e := c.next()
		if e.str("type") != "protect_root_restore_done" || e.str("record") != quarID1 || e["dry_run"] != dry || e["done"] != !dry {
			t.Errorf("answer = %v", e)
		}
		if l, ok := e["left"].([]any); !ok || len(l) != 0 {
			t.Errorf("left = %v", e["left"])
		}
		if err := c.finish(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestProtectRootQuarantineRefusesABadReply(t *testing.T) {
	good := quarRelayEntry(quarID1, "/Library/a")
	many := make([]string, 10001)
	for i := range many {
		many[i] = `{"id":"` + quarID1 + `","time":"","family":"","group":"","path":"","size":0,"damaged":"","note":"","root":true}`
	}
	cases := map[string]string{
		"bad id":         quarRelayList(quarRelayEntry("NOT-AN-ID", "/Library/a")),
		"upper id":       quarRelayList(quarRelayEntry("0123456789ABCDEF", "/Library/a")),
		"negative size":  quarRelayList(strings.Replace(good, `"size":64`, `"size":-1`, 1)),
		"negative more":  strings.Replace(quarRelayList(good), `"entries":`, `"more":-1,"entries":`, 1),
		"relative path":  quarRelayList(quarRelayEntry(quarID1, "Library/a")),
		"unclean path":   quarRelayList(quarRelayEntry(quarID1, "/Library/../a")),
		"10001 entries":  quarRelayList(many...),
		"long note":      quarRelayList(strings.Replace(good, `"note":""`, `"note":"`+strings.Repeat("x", 5000)+`"`, 1)),
		"unknown field":  quarRelayList(strings.Replace(good, `"root":true`, `"root":true,"extra":1`, 1)),
		"wrong type":     `{"type":"moves","moves":[]}`,
		"restore reply":  quarRestoreReply(quarID1, true, ""),
		"unknown reply":  `{"type":"protect_quarantine_x","entries":[]}`,
		"entries is not": `{"type":"protect_quarantine","entries":"none"}`,
	}
	for name, reply := range cases {
		t.Run(name, func(t *testing.T) {
			c, _ := readyRelay(t, &fakeEngine{store: openStore(t)})
			c.send(`{"type":"protect_root_quarantine","request_id":"q"}`)
			call := nextCall(t, c, "protect_quarantine")
			quarReply(c, call, reply)
			c.expectError("rr", codeBadReply)
			e := c.expectError("q", codeRootFailed)
			if !strings.Contains(e.str("message"), rcBadReply) {
				t.Errorf("message = %q", e.str("message"))
			}
			c.noMore()
			if err := c.finish(); err != nil {
				t.Fatal(err)
			}
		})
	}
	// The count check itself, apart from the size limit of a message.
	ok := &hwProtectQuarantine{Entries: make([]hwQuarEntry, 10000)}
	bad := &hwProtectQuarantine{Entries: make([]hwQuarEntry, 10001)}
	for i := range ok.Entries {
		ok.Entries[i].ID = quarID1
	}
	for i := range bad.Entries {
		bad.Entries[i].ID = quarID1
	}
	if err := ok.check(); err != nil {
		t.Errorf("10000 entries: %v", err)
	}
	if err := bad.check(); err == nil {
		t.Error("10001 entries were accepted")
	}
}

func TestProtectRootRestoreRefusesAReplyForAnotherRecord(t *testing.T) {
	other := "fedcba9876543210"
	for name, c := range map[string]struct {
		reply string
		dry   bool
	}{
		"other record":  {quarRestoreReply(other, true, ""), true},
		"other dry_run": {quarRestoreReply(quarID1, false, ""), true},
		"real vs dry":   {quarRestoreReply(quarID1, true, ""), false},
	} {
		t.Run(name, func(t *testing.T) {
			cl, _ := readyRelay(t, &fakeEngine{store: openStore(t)})
			cl.sendJSON(map[string]any{"type": "protect_root_restore", "request_id": "r", "record": quarID1, "dry_run": c.dry})
			call := nextCall(t, cl, "protect_restore")
			quarReply(cl, call, c.reply)
			e := cl.expectError("r", codeBadReply)
			if e.str("message") != "the helper's reply is not for this restore" {
				t.Errorf("message = %q", e.str("message"))
			}
			cl.noMore()
			if err := cl.finish(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestProtectRootRestoreRefusesABadReply(t *testing.T) {
	for name, reply := range map[string]string{
		"bad record": strings.Replace(quarRestoreReply(quarID1, true, ""), quarID1, "../../x", 1),
		"long line":  strings.Replace(quarRestoreReply(quarID1, true, ""), "Put back.", strings.Repeat("x", 5000), 1),
		"extra":      quarRestoreReply(quarID1, true, `,"confirm":"x"`),
	} {
		t.Run(name, func(t *testing.T) {
			c, _ := readyRelay(t, &fakeEngine{store: openStore(t)})
			c.sendJSON(map[string]any{"type": "protect_root_restore", "request_id": "r", "record": quarID1, "dry_run": true})
			call := nextCall(t, c, "protect_restore")
			quarReply(c, call, reply)
			c.expectError("rr", codeBadReply)
			c.expectError("r", codeRootFailed)
			if err := c.finish(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestProtectQuarantineCleansBidiText(t *testing.T) {
	c, _ := readyRelay(t, &fakeEngine{store: openStore(t)})
	c.send(`{"type":"protect_root_quarantine","request_id":"q"}`)
	call := nextCall(t, c, "protect_quarantine")
	dirty := strings.Replace(quarRelayEntry(quarID1, "/Library/evil\u202efdp.app"), `"note":""`, `"note":"n\u202ex"`, 1)
	quarReply(c, call, quarRelayList(dirty))
	e := c.next()
	if hasBidi(e) {
		t.Errorf("the entry kept a bidi character: %v", e)
	}
	list, _ := e["entries"].([]any)
	if m, _ := list[0].(map[string]any); len(list) != 1 || m["path"] != "/Library/evilfdp.app" {
		t.Errorf("entries = %v", list)
	}
	c.sendJSON(map[string]any{"type": "protect_root_restore", "request_id": "r", "record": quarID1, "dry_run": true})
	call = nextCall(t, c, "protect_restore")
	reply := `{"type":"protect_restore_done","record":"` + quarID1 + `","dry_run":true,"done":false,"reason":"re\u202eason","line":"a\u202eb","restored":["/x\u202ey"],"left":["/l\u202em"]}`
	quarReply(c, call, reply)
	e = c.next()
	if e.str("type") != "protect_root_restore_done" || hasBidi(e) || e.str("line") != "ab" {
		t.Errorf("restore answer = %v", e)
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestProtectRootRequestsFailWithoutAHelper(t *testing.T) {
	s := protectServer(t, nil, protectHome(t))
	c := start(t, s)
	c.hello()
	c.send(`{"type":"protect_root_quarantine","request_id":"q"}`)
	if e := c.expectError("q", codeRootFailed); !strings.Contains(e.str("message"), rcNoHelper) {
		t.Errorf("message = %q", e.str("message"))
	}
	c.sendJSON(map[string]any{"type": "protect_root_restore", "request_id": "r", "record": quarID1, "dry_run": true})
	if e := c.expectError("r", codeRootFailed); !strings.Contains(e.str("message"), rcNoHelper) {
		t.Errorf("message = %q", e.str("message"))
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}
