package serve

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/protect/ignore"
	"github.com/iRavenIO/preen/core/protect/scan"
)

var rootProtDigest = strings.Repeat("d", 64)

func protRootFinding(id, path string) string {
	return `{"type":"protect_finding","finding":{"id":"` + id + `","path":"` + path + `","size":64,"group":"Malware","running":false}}`
}

func protRootPlanItem(id, target string, refused string) string {
	r := "false"
	if refused != "" {
		r = "true"
	}
	return `{"id":"` + id + `","target":"` + target + `","size":64,"bundle":false,"stops":["/Library/x/bin"],"turn_off":"","refused":` + r +
		`,"reason":"` + refused + `","line":"line of ` + id + `"}`
}

func protRootPlanReply(items ...string) string {
	return `{"type":"protect_plan","plan":"PP1","digest":"` + rootProtDigest + `","expires":"2026-11-17T09:10:00Z","items":[` +
		strings.Join(items, ",") + `]}`
}

// protRootScan answers the protect_scan call with one progress event, the findings
// and the done reply. It checks that the progress is relayed.
func protRootScan(t *testing.T, c *client, findings ...string) {
	t.Helper()
	call := nextCall(t, c, "protect_scan")
	for _, k := range []string{"session", "items", "plan", "confirm", "path", "finding"} {
		if _, ok := call[k]; ok {
			t.Errorf("the scan call has %s: %v", k, call)
		}
	}
	id := call.str("call")
	c.sendRelay(map[string]any{"type": "root_event", "request_id": "e0", "call": id,
		"event": json.RawMessage(`{"type":"protect_progress","place":"/Library","files":3,"read":2,"bytes":10,"findings":1}`)})
	if e := c.next(); e.str("type") != "protect_progress" || e.str("place") != "/Library" || e["files"] != float64(3) {
		t.Fatalf("progress = %v", e)
	}
	for i, f := range findings {
		c.sendRelay(map[string]any{"type": "root_event", "request_id": fmt.Sprintf("e%d", i+1), "call": id, "event": json.RawMessage(f)})
	}
	c.sendRelay(map[string]any{"type": "root_reply", "request_id": "r0", "call": id,
		"reply": json.RawMessage(`{"type":"protect_scan_done","session":"RS1","verdict":"found","counts":{"files":3,"read":2,"bytes":10,"processes":0,"launch_items":0,"unreadable_files":0,"too_large":0,"partly_read":0,"signature_checks":0,"cloud_only_files":0,"extensions":0,"login_items":0}}`)})
}

// protRootPlanned makes the root plan PP1 of f1 at /Library/a.
func protRootPlanned(t *testing.T, c *client) {
	t.Helper()
	c.send(`{"type":"protect_root_plan","request_id":"rp","picks":["f1"]}`)
	protRootScan(t, c, protRootFinding("f1", "/Library/a"))
	call := nextCall(t, c, "protect_plan")
	c.sendRelay(map[string]any{"type": "root_reply", "request_id": "rr", "call": call.str("call"),
		"reply": json.RawMessage(protRootPlanReply(protRootPlanItem("f1", "/Library/a", "")))})
	if e := c.next(); e.str("type") != "protect_root_plan_done" || e.str("plan") != "PP1" {
		t.Fatalf("plan done = %v", e)
	}
}

// protRootExecute runs PP1 and answers it with one result and the done reply. It
// returns the call the helper got.
func protRootExecute(t *testing.T, c *client, reqID string, dry bool) event {
	t.Helper()
	c.send(fmt.Sprintf(`{"type":"protect_root_execute","request_id":%q,"plan":"PP1","dry_run":%v}`, reqID, dry))
	call := nextCall(t, c, "protect_execute")
	state := "done"
	if dry {
		state = "dry-run"
	}
	c.sendRelay(map[string]any{"type": "root_event", "request_id": "x1", "call": call.str("call"),
		"event": json.RawMessage(`{"type":"protect_result","finding_id":"f1","path":"/elsewhere","choice":"quarantine","state":"` + state +
			`","line":"Moved to the Trash","steps":["moved"],"quarantine_id":"m1"}`)})
	res := c.next()
	if res.str("type") != "protect_root_result" || res.str("finding_id") != "f1" || res.str("path") != "/Library/a" ||
		res.str("state") != state || res.str("record") != "m1" {
		t.Fatalf("result = %v", res)
	}
	if _, ok := res["quarantine_id"]; ok {
		t.Errorf("result has quarantine_id: %v", res)
	}
	c.sendRelay(map[string]any{"type": "root_reply", "request_id": "x2", "call": call.str("call"),
		"reply": json.RawMessage(fmt.Sprintf(`{"type":"protect_execute_done","plan":"PP1","dry_run":%v,"done":1,"refused":0,"failed":0}`, dry))})
	if e := c.next(); e.str("type") != "protect_root_execute_done" || e["dry_run"] != dry || e["done"] != float64(1) {
		t.Fatalf("execute done = %v", e)
	}
	return call
}

func TestProtectRootPlanRelaysScanThenPlan(t *testing.T) {
	c, _ := readyRelay(t, &fakeEngine{store: openStore(t)})
	c.send(`{"type":"protect_root_plan","request_id":"rp","picks":["f2","f1"]}`)
	protRootScan(t, c, protRootFinding("f1", "/Library/a"), protRootFinding("f2", "/Library/b"))
	call := nextCall(t, c, "protect_plan")
	if call.str("session") != "RS1" || fmt.Sprint(call["items"]) != "[f2 f1]" {
		t.Fatalf("plan call = %v", call)
	}
	c.sendRelay(map[string]any{"type": "root_reply", "request_id": "rr", "call": call.str("call"),
		"reply": json.RawMessage(protRootPlanReply(protRootPlanItem("f1", "/Library/a", ""), protRootPlanItem("f2", "/Library/b", "apple")))})
	var raw []byte
	select {
	case raw = <-c.sink.lines:
	case <-time.After(10 * time.Second):
		t.Fatal("no answer")
	}
	if strings.Contains(string(raw), "digest") || strings.Contains(string(raw), rootProtDigest) {
		t.Errorf("the answer holds the digest: %s", raw)
	}
	var e event
	if err := json.Unmarshal(raw, &e); err != nil {
		t.Fatal(err)
	}
	if e.str("type") != "protect_root_plan_done" || e.str("plan") != "PP1" || e["expires_in"] != float64(600) {
		t.Fatalf("plan done = %v", e)
	}
	items, _ := e["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("items = %v", items)
	}
	a, b := event(items[0].(map[string]any)), event(items[1].(map[string]any))
	if a.str("finding_id") != "f2" || a.str("refused") != "apple" || a.str("path") != "/Library/b" {
		t.Errorf("first item = %v", a)
	}
	if b.str("finding_id") != "f1" || b.str("target") != "/Library/a" || b.str("line") != "line of f1" {
		t.Errorf("second item = %v", b)
	}
	if _, ok := b["refused"]; ok {
		t.Errorf("a planned item has refused: %v", b)
	}
	if fmt.Sprint(b["stops"]) != "[/Library/x/bin]" {
		t.Errorf("stops = %v", b["stops"])
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestProtectRootPlanPickNotFoundIsRefusedChanged(t *testing.T) {
	c, _ := readyRelay(t, &fakeEngine{store: openStore(t)})
	c.send(`{"type":"protect_root_plan","request_id":"rp","picks":["f1","gone"]}`)
	protRootScan(t, c, protRootFinding("f1", "/Library/a"))
	call := nextCall(t, c, "protect_plan")
	if fmt.Sprint(call["items"]) != "[f1]" {
		t.Fatalf("the helper was asked for %v, want only f1", call["items"])
	}
	c.sendRelay(map[string]any{"type": "root_reply", "request_id": "rr", "call": call.str("call"),
		"reply": json.RawMessage(protRootPlanReply(protRootPlanItem("f1", "/Library/a", "")))})
	e := c.next()
	items, _ := e["items"].([]any)
	if e.str("type") != "protect_root_plan_done" || len(items) != 2 {
		t.Fatalf("plan done = %v", e)
	}
	g := event(items[1].(map[string]any))
	if g.str("finding_id") != "gone" || g.str("refused") != "changed" || g.str("line") != protectRootNotFoundLine ||
		g.str("path") != "" || g.str("target") != "" || fmt.Sprint(g["stops"]) != "[]" {
		t.Errorf("the item not found = %v", g)
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestProtectRootPlanNothingFoundAsksNoPlan(t *testing.T) {
	c, _ := readyRelay(t, &fakeEngine{store: openStore(t)})
	c.send(`{"type":"protect_root_plan","request_id":"rp","picks":["f9"]}`)
	protRootScan(t, c, protRootFinding("f1", "/Library/a"))
	e := c.next()
	if e.str("type") != "protect_root_plan_done" || e.str("plan") != "" || e["expires_in"] != float64(0) {
		t.Fatalf("got %v, want a plan_done with no plan and no protect_plan call", e)
	}
	c.noMore()
	// The plan of nothing cannot be run.
	c.send(`{"type":"protect_root_execute","request_id":"x","plan":"","dry_run":true}`)
	c.expectError("x", "unknown-plan")
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestProtectRootPlanEveryItemRefusedHasNoPlan(t *testing.T) {
	c, _ := readyRelay(t, &fakeEngine{store: openStore(t)})
	c.send(`{"type":"protect_root_plan","request_id":"rp","picks":["f1"]}`)
	protRootScan(t, c, protRootFinding("f1", "/Library/a"))
	call := nextCall(t, c, "protect_plan")
	c.sendRelay(map[string]any{"type": "root_reply", "request_id": "rr", "call": call.str("call"),
		"reply": json.RawMessage(protRootPlanReply(protRootPlanItem("f1", "/Library/a", "apple")))})
	if e := c.next(); e.str("type") != "protect_root_plan_done" || e.str("plan") != "" || e["expires_in"] != float64(0) {
		t.Fatalf("plan done = %v", e)
	}
	c.send(`{"type":"protect_root_execute","request_id":"x","plan":"PP1","dry_run":true}`)
	c.expectError("x", "unknown-plan")
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestProtectRootPlanBadPicks(t *testing.T) {
	many := make([]string, maxProtectIDs+1)
	for i := range many {
		many[i] = fmt.Sprintf("f%d", i)
	}
	manyJSON, _ := json.Marshal(many)
	for name, picks := range map[string]string{
		"none": `[]`, "missing": `null`, "too many": string(manyJSON), "slash": `["f1","../etc/x"]`, "space": `["a b"]`,
		"empty id": `[""]`, "twice": `["f1","f1"]`,
	} {
		t.Run(name, func(t *testing.T) {
			c, _ := readyRelay(t, &fakeEngine{store: openStore(t)})
			c.send(`{"type":"protect_root_plan","request_id":"rp","picks":` + picks + `}`)
			c.expectError("rp", "bad-request")
			c.noMore()
			if err := c.finish(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestProtectRootExecuteSendsTheDigestOnlyForARealRun(t *testing.T) {
	c, _ := readyRelay(t, &fakeEngine{store: openStore(t)})
	protRootPlanned(t, c)
	dry := protRootExecute(t, c, "x1", true)
	if _, ok := dry["confirm"]; ok || dry["dry_run"] != true || dry.str("plan") != "PP1" {
		t.Errorf("dry run call = %v", dry)
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
	c, _ = readyRelay(t, &fakeEngine{store: openStore(t)})
	protRootPlanned(t, c)
	real := protRootExecute(t, c, "x2", false)
	if real.str("confirm") != rootProtDigest || real["dry_run"] != false || real.str("plan") != "PP1" {
		t.Errorf("real run call = %v", real)
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

// A confirm the client sends is not a field of the request: serve sends only
// its own digest.
func TestProtectRootExecuteIgnoresAConfirmFromTheClient(t *testing.T) {
	c, _ := readyRelay(t, &fakeEngine{store: openStore(t)})
	protRootPlanned(t, c)
	c.send(`{"type":"protect_root_execute","request_id":"x","plan":"PP1","dry_run":true,"confirm":"evil"}`)
	call := nextCall(t, c, "protect_execute")
	if _, ok := call["confirm"]; ok {
		t.Fatalf("a dry run carries a confirm: %v", call)
	}
	c.sendRelay(map[string]any{"type": "root_reply", "request_id": "x2", "call": call.str("call"), "error": "cancelled"})
	c.expectError("x", "cancelled")
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestProtectRootExecuteUnknownPlan(t *testing.T) {
	c, s := readyRelay(t, &fakeEngine{store: openStore(t)})
	c.send(`{"type":"protect_root_execute","request_id":"x","plan":"PP9","dry_run":true}`)
	if e := c.expectError("x", "unknown-plan"); e.str("message") == "" {
		t.Errorf("no message: %v", e)
	}
	c.send(`{"type":"protect_root_execute","request_id":"y","plan":"PP1"}`)
	c.expectError("y", "bad-request")
	protRootPlanned(t, c)
	// Past its time, the plan is unknown too, and nothing goes to the helper.
	s.protMu.Lock()
	s.protRootPlans["PP1"].expires = relayT0
	s.protMu.Unlock()
	c.send(`{"type":"protect_root_execute","request_id":"z","plan":"PP1","dry_run":false}`)
	c.expectError("z", "unknown-plan")
	c.noMore()
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestProtectRootExecuteAnyRunDropsThePlan(t *testing.T) {
	c, _ := readyRelay(t, &fakeEngine{store: openStore(t)})
	protRootPlanned(t, c)
	protRootExecute(t, c, "x1", true)
	c.send(`{"type":"protect_root_execute","request_id":"x4","plan":"PP1","dry_run":false}`)
	c.expectError("x4", "unknown-plan")
	c.noMore()
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestProtectRootExecuteRefusesAResultOfAnotherFinding(t *testing.T) {
	c, _ := readyRelay(t, &fakeEngine{store: openStore(t)})
	protRootPlanned(t, c)
	c.send(`{"type":"protect_root_execute","request_id":"x","plan":"PP1","dry_run":true}`)
	call := nextCall(t, c, "protect_execute").str("call")
	c.sendRelay(map[string]any{"type": "root_event", "request_id": "ev", "call": call,
		"event": json.RawMessage(`{"type":"protect_result","finding_id":"other","path":"/etc/x","choice":"quarantine","state":"dry-run","line":"x"}`)})
	c.expectError("ev", "bad-event")
	c.sendRelay(map[string]any{"type": "root_reply", "request_id": "rr", "call": call,
		"reply": json.RawMessage(`{"type":"protect_execute_done","plan":"PP2","dry_run":true,"done":0,"refused":0,"failed":0}`)})
	c.expectError("x", "bad-reply")
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestProtectRootBusyWhilePersonScanRuns(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	s := testServer(&fakeEngine{store: openStore(t)})
	s.now = func() time.Time { return relayT0 }
	s.home = func() (string, error) { return protectHome(t), nil }
	s.protScan = func(ctx context.Context, o scan.Options) (scan.Result, error) {
		close(started)
		<-release
		return protDefault(ctx, o)
	}
	c := start(t, s)
	c.hello()
	c.send(`{"type":"helper_state","request_id":"hs","state":"ready","build":"1"}`)
	c.next()
	c.send(`{"type":"protect_scan","request_id":"1"}`)
	<-started
	c.send(`{"type":"protect_root_plan","request_id":"rp","picks":["f1"]}`)
	if e := c.expectError("rp", "busy"); e.str("message") != protectBusyText {
		t.Errorf("message = %q", e.str("message"))
	}
	close(release)
	if e := c.next(); e.str("type") != "protect_scan_done" {
		t.Fatalf("event = %v", e)
	}
	// While a root plan runs, a second root call is busy too.
	c.send(`{"type":"protect_root_plan","request_id":"rp2","picks":["f1"]}`)
	nextCall(t, c, "protect_scan")
	c.send(`{"type":"protect_root_plan","request_id":"rp3","picks":["f1"]}`)
	c.expectError("rp3", "busy")
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestProtectRootHelperNotReady(t *testing.T) {
	c := start(t, testServer(&fakeEngine{store: openStore(t)}))
	c.hello()
	c.send(`{"type":"protect_root_plan","request_id":"rp","picks":["f1"]}`)
	e := c.expectError("rp", "root-failed")
	if !strings.Contains(e.str("message"), "the helper is not available (no-helper)") {
		t.Errorf("message = %q", e.str("message"))
	}
	// The busy flag is cleared: the next call fails the same way, not busy.
	c.send(`{"type":"protect_root_plan","request_id":"rp2","picks":["f1"]}`)
	c.expectError("rp2", "root-failed")
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestProtectRootHelperMessagesAreStrict(t *testing.T) {
	for _, raw := range []string{
		`{"type":"protect_finding","finding":{"id":"f1","path":"rel/a","size":1,"group":"Malware","running":false}}`,
		`{"type":"protect_finding","finding":{"id":"f1","path":"/a","size":-1,"group":"Malware","running":false}}`,
		`{"type":"protect_finding","finding":{"id":"f1","path":"/a","size":1,"group":"Malware","running":false,"extra":1}}`,
		`{"type":"protect_plan","plan":"P","digest":"d","expires":"2026-11-17T09:10:00Z","items":[{"id":"f1","target":"/a","size":1,"bundle":false,"stops":[],"turn_off":"","refused":true,"reason":"","line":""}]}`,
		`{"type":"protect_plan","plan":"P","digest":"d","expires":"2026-11-17T09:10:00Z","items":[{"id":"f1","target":"/a/../b","size":1,"bundle":false,"stops":[],"turn_off":"","refused":false,"reason":"","line":""}]}`,
		`{"type":"protect_result","finding_id":"f1","path":"/a","choice":"delete-permanently","state":"done","line":""}`,
		`{"type":"protect_result","finding_id":"f1","path":"/a","choice":"quarantine","state":"gone","line":""}`,
		`{"type":"protect_scan_done","session":"S","verdict":"maybe","counts":{}}`,
	} {
		if _, err := decodeHelper([]byte(raw)); err == nil {
			t.Errorf("accepted %s", raw)
		}
	}
}

func TestProtectRootScanGetsTheKeepListAsDataAndDropsKeptFindings(t *testing.T) {
	c, s := readyRelay(t, &fakeEngine{store: openStore(t)})
	home := protectHome(t)
	s.home = func() (string, error) { return home, nil }
	sha := strings.Repeat("ab", 32)
	keepStore(t, home, ignore.Entry{SHA256: sha, Path: "/Library/kept/evil"}, ignore.Entry{Key: "rule-x|ext-y"})
	c.send(`{"type":"protect_root_plan","request_id":"rp","picks":["f1","f2"]}`)
	call := nextCall(t, c, "protect_scan")
	raw, _ := json.Marshal(call)
	lines, _ := call["keep"].([]any)
	if len(lines) != 2 || strings.Contains(string(raw), "/Library/kept") || strings.Contains(string(raw), "rule-x") {
		t.Fatalf("the call must carry two digest lines and no path or key text: %s", raw)
	}
	for _, l := range lines {
		if err := ignore.CheckDigest(l.(string)); err != nil {
			t.Fatalf("%v: %v", l, err)
		}
	}
	id := call.str("call")
	kept := `{"type":"protect_finding","finding":{"id":"f1","path":"/Library/kept/evil","size":64,"sha256":"` + sha + `","group":"Malware","running":false}}`
	other := `{"type":"protect_finding","finding":{"id":"f2","path":"/Library/other/evil","size":64,"sha256":"` + sha + `","group":"Malware","running":false}}`
	for i, f := range []string{kept, other} {
		c.sendRelay(map[string]any{"type": "root_event", "request_id": fmt.Sprintf("e%d", i), "call": id, "event": json.RawMessage(f)})
	}
	c.sendRelay(map[string]any{"type": "root_reply", "request_id": "r0", "call": id,
		"reply": json.RawMessage(`{"type":"protect_scan_done","session":"RS1","verdict":"found","data_version":1734567890,"ignored":1,"counts":{}}`)})
	// Even if the helper had sent the kept finding, it is not planned: only f2 is asked.
	plan := nextCall(t, c, "protect_plan")
	if fmt.Sprint(plan["items"]) != "[f2]" {
		t.Fatalf("the kept finding was planned: %v", plan)
	}
}

func TestProtectRootScanDoneRefusesANegativeDataVersion(t *testing.T) {
	var m hwProtectScanDone
	if err := json.Unmarshal([]byte(`{"type":"protect_scan_done","session":"RS1","verdict":"clean","data_version":-1}`), &m); err != nil {
		t.Fatal(err)
	}
	if m.check() == nil {
		t.Fatal("a negative data version was accepted")
	}
}

// T082: the person's scan and run are refused while a root Protection call runs.
func TestProtectCallsAreRefusedDuringARootCall(t *testing.T) {
	s := testServer(&fakeEngine{store: openStore(t)})
	s.now = func() time.Time { return relayT0 }
	s.home = func() (string, error) { return protectHome(t), nil }
	s.protScan = protDefault
	c := start(t, s)
	c.hello()
	c.send(`{"type":"helper_state","request_id":"hs","state":"ready","build":"1"}`)
	c.next()
	c.send(`{"type":"protect_root_plan","request_id":"rp","picks":["f1"]}`)
	nextCall(t, c, "protect_scan")
	c.send(`{"type":"protect_scan","request_id":"s"}`)
	if e := c.expectError("s", "busy"); e.str("message") != protectRunBusyText {
		t.Errorf("message = %q", e.str("message"))
	}
	c.send(`{"type":"protect_execute","request_id":"x","plan":"nope"}`)
	if e := c.expectError("x", "busy"); e.str("message") != protectRunBusyText {
		t.Errorf("message = %q", e.str("message"))
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}
