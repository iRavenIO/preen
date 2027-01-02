package serve

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/engine"
	"github.com/iRavenIO/preen/core/executor"
	"github.com/iRavenIO/preen/core/memory"
	"github.com/iRavenIO/preen/core/plan"
	"github.com/iRavenIO/preen/core/records"
)

func TestRelayScanReady(t *testing.T) {
	gate := make(chan struct{})
	r := checkRelay(t, "scan-ready", relayFake(t, gate), gate)
	if it, ok := r.s.rootSessionOf(r.session).item("r1"); !ok || it.helperID != "h1" {
		t.Errorf("the map of root items: %+v %v", it, ok)
	}
	r.finishRelay()
}

func TestRelayScanWithoutAHelper(t *testing.T) {
	r := checkRelay(t, "scan-none", relayFake(t, nil), nil)
	r.finishRelay()
}

func TestRelayHelperGoneMidScan(t *testing.T) {
	gate := make(chan struct{})
	r := checkRelay(t, "scan-gone", relayFake(t, gate), gate)
	r.finishRelay()
}

func TestRelayHelperBusy(t *testing.T) {
	gate := make(chan struct{})
	r := checkRelay(t, "scan-busy", relayFake(t, gate), gate)
	r.finishRelay()
}

func TestRelayRefusesWhatItShould(t *testing.T) {
	gate := make(chan struct{})
	r := checkRelay(t, "calls", relayFake(t, gate), gate)
	r.finishRelay()
}

// gated scripts scan first, and the person's fake scan waits for the script.
func TestRelayScripts(t *testing.T) {
	for _, name := range []string{"plan", "run-real", "run-dry", "plan-too-large", "plan-refused", "plan-no-helper", "plan-bad-reply",
		"plan-ignored", "plan-only-root", "run-expired", "run-used", "run-unknown", "run-mismatch", "run-gone", "run-busy",
		"run-no-answer", "run-bad-event"} {
		t.Run(name, func(t *testing.T) {
			gate := make(chan struct{})
			r := checkRelay(t, name, relayFake(t, gate), gate)
			r.finishRelay()
		})
	}
}

func TestRelayScriptsWithoutAGate(t *testing.T) {
	for _, name := range []string{"free", "moves", "cancel"} {
		t.Run(name, func(t *testing.T) {
			r := checkRelay(t, name, relayFake(t, nil), nil)
			r.finishRelay()
		})
	}
}

// The tests below drive serve by hand, as the app would.

func readyRelay(t *testing.T, f *fakeEngine) (*client, *server) {
	t.Helper()
	s := testServer(f)
	s.now = func() time.Time { return relayT0 }
	c := start(t, s)
	c.hello()
	c.send(`{"type":"helper_state","request_id":"hs","state":"ready","build":"1"}`)
	if e := c.next(); e.str("type") != "helper_state" {
		t.Fatalf("helper_state answer = %v", e)
	}
	return c, s
}

func nextCall(t *testing.T, c *client, op string) event {
	t.Helper()
	for {
		e := c.next()
		switch e.str("type") {
		case "progress":
			continue
		case "result", "item":
			// The person's own results and items come around the helper's call.
			if e["by"] == nil {
				continue
			}
			t.Fatalf("got %v while waiting for a %s call", e, op)
		case "root_call":
			if e.str("op") != op {
				t.Fatalf("a %s call, want %s: %v", e.str("op"), op, e)
			}
			return e
		}
		t.Fatalf("got %v while waiting for a %s call", e, op)
	}
}

const (
	hItem1  = `{"type":"item","session":"R1","item":"h1","path":"/Library/Caches/a","rule":"cleanup.system-caches","module":"cleanup","group":"system-caches","title":"System caches","risk":"review","size":8192,"nominal_size":1,"preselected":false}`
	hDone1  = `{"type":"scan_done","session":"R1","items":1,"bytes":8192,"notes":[]}`
	hDigest = "ab"
)

func planReply(items ...string) string {
	acc, dry := "", ""
	for i, h := range items {
		if i > 0 {
			acc, dry = acc+",", dry+","
		}
		acc += `{"item":"` + h + `","path":"/Library/Caches/a","title":"System caches","size":8192}`
		dry += `{"item":"` + h + `","path":"/Library/Caches/a","state":"trashed","bytes":8192,"dry_run":true}`
	}
	return `{"type":"plan_ready","plan":"Q1","items":1,"bytes":8192,"digest":"` + strings.Repeat(hDigest, 32) +
		`","expires":"2026-11-17T09:10:00Z","accepted":[` + acc + `],"refused":[],"dry":[` + dry + `]}`
}

// scanOneRootItem runs a scan that finds one root item r1 and returns the session.
func scanOneRootItem(t *testing.T, c *client) string {
	t.Helper()
	c.send(`{"type":"scan","request_id":"s1","modules":["cleanup"]}`)
	call := nextCall(t, c, "scan")
	c.sendRelay(map[string]any{"type": "root_event", "request_id": "e1", "call": call.str("call"), "event": json.RawMessage(hItem1)})
	c.sendRelay(map[string]any{"type": "root_reply", "request_id": "r1", "call": call.str("call"), "reply": json.RawMessage(hDone1)})
	var sess string
	for _, e := range c.until("scan_done") {
		if e.str("type") == "scan_done" {
			sess = e.str("session")
		}
	}
	if sess == "" {
		t.Fatal("no session")
	}
	return sess
}

func TestRelayScanSilenceEndsTheCall(t *testing.T) {
	c, s := readyRelay(t, relayFake(t, nil))
	s.relay.scanSilence = 80 * time.Millisecond
	c.send(`{"type":"scan","request_id":"s1","modules":["cleanup"]}`)
	nextCall(t, c, "scan")
	evs := c.until("scan_done")
	done := evs[len(evs)-1]
	notes := done["notes"].([]any)
	if len(notes) != 1 || notes[0].(map[string]any)["reason"] != "no-answer" ||
		!strings.Contains(notes[0].(map[string]any)["detail"].(string), "The system places could not be scanned") {
		t.Errorf("notes = %v", notes)
	}
	// The person's part is usable: its item came.
	var items int
	for _, e := range evs {
		if e.str("type") == "item" {
			items++
		}
	}
	if items != 1 {
		t.Errorf("%d items of the person", items)
	}
	// A late answer is for a call that is over.
	c.send(`{"type":"root_reply","request_id":"late","call":"c1","error":"busy"}`)
	c.expectError("late", "unknown-call")
	c.finish()
}

// handTimer is the limit of one call on a clock that the test moves, so a slow Mac changes nothing.
type handTimer struct {
	mu     sync.Mutex
	left   time.Duration
	fire   func()
	resets chan struct{}
}

func (h *handTimer) Stop() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	was := h.fire != nil
	h.fire = nil
	return was
}

func (h *handTimer) Reset(d time.Duration) bool {
	h.mu.Lock()
	h.left = d
	h.mu.Unlock()
	h.resets <- struct{}{}
	return true
}

func (h *handTimer) advance(d time.Duration) {
	h.mu.Lock()
	h.left -= d
	f := h.fire
	if h.left > 0 {
		f = nil
	}
	h.mu.Unlock()
	if f != nil {
		f()
	}
}

func TestRelayEventsKeepAScanAlive(t *testing.T) {
	c, s := readyRelay(t, relayFake(t, nil))
	h := &handTimer{resets: make(chan struct{}, 10)}
	s.relay.after = func(d time.Duration, f func()) relayTimer {
		h.left, h.fire = d, f
		return h
	}
	s.relay.scanSilence = 8 * time.Second
	c.send(`{"type":"scan","request_id":"s1","modules":["cleanup"]}`)
	call := nextCall(t, c, "scan").str("call")
	// Each event comes inside the limit, and together they take longer than it.
	for i := 0; i < 4; i++ {
		h.advance(3 * time.Second)
		c.sendRelay(map[string]any{"type": "root_event", "request_id": fmt.Sprint("g", i), "call": call,
			"event": json.RawMessage(strings.Replace(hItem1, `"h1"`, fmt.Sprintf(`"h%d"`, i+1), 1))})
		select {
		case <-h.resets:
		case <-time.After(90 * time.Second):
			t.Fatalf("event %d did not renew the limit", i+1)
		}
	}
	c.sendRelay(map[string]any{"type": "root_reply", "request_id": "r", "call": call,
		"reply": json.RawMessage(`{"type":"scan_done","session":"R1","items":4,"bytes":32768,"notes":[]}`)})
	evs := c.until("scan_done")
	done := evs[len(evs)-1]
	if n := len(done["notes"].([]any)); n != 0 {
		t.Errorf("the scan did not live: %v", done["notes"])
	}
	c.finish()
}

func TestRelayShortLimitEndsAPlan(t *testing.T) {
	c, s := readyRelay(t, relayFake(t, nil))
	sess := scanOneRootItem(t, c)
	s.relay.planWait = 80 * time.Millisecond
	c.send(`{"type":"plan","request_id":"p","session":"` + sess + `","items":["r1"]}`)
	nextCall(t, c, "plan")
	e := c.until("plan_ready")
	ready := e[len(e)-1]
	rej := ready["rejected"].([]any)
	if len(rej) != 1 || rej[0].(map[string]any)["reason"] != "no-answer" || rej[0].(map[string]any)["item"] != "r1" {
		t.Errorf("rejected = %v", rej)
	}
	c.finish()
}

func TestRelayInputClosedEndsOpenCalls(t *testing.T) {
	c, _ := readyRelay(t, relayFake(t, nil))
	c.send(`{"type":"scan","request_id":"s1","modules":["cleanup"]}`)
	nextCall(t, c, "scan")
	// The app goes away with the call open: nothing waits for the limit.
	t0 := time.Now()
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(t0); d > time.Minute {
		t.Errorf("serve took %v to end", d)
	}
}

func TestRelayCancelOfARunIsRelayed(t *testing.T) {
	c, _ := readyRelay(t, relayFake(t, nil))
	sess := scanOneRootItem(t, c)
	c.send(`{"type":"plan","request_id":"p","session":"` + sess + `","items":["r1"]}`)
	call := nextCall(t, c, "plan").str("call")
	c.sendRelay(map[string]any{"type": "root_reply", "request_id": "pr", "call": call, "reply": json.RawMessage(planReply("h1"))})
	var plan string
	for _, e := range c.until("plan_ready") {
		plan = e.str("plan")
	}
	c.send(`{"type":"execute","request_id":"x","plan":"` + plan + `","dry_run":false}`)
	run := nextCall(t, c, "execute")
	if run["confirm"] != strings.Repeat(hDigest, 32) || run["dry_run"] != false || run["plan"] != "Q1" {
		t.Errorf("the run call = %v", run)
	}
	c.send(`{"type":"cancel","request_id":"k","target":"x"}`)
	cancel := nextCall(t, c, "cancel")
	if cancel["request"] != run.str("call") {
		t.Errorf("the cancel names %v, want %v", cancel["request"], run["call"])
	}
	c.sendRelay(map[string]any{"type": "root_reply", "request_id": "rr", "call": run.str("call"),
		"reply": json.RawMessage(`{"type":"run_done","plan":"Q1","dry_run":false,"trashed":0,"skipped":1,"failed":0,"trashed_bytes":0,"changed":0,"cancelled":true}`)})
	evs := c.until("run_done")
	var res event
	for _, e := range evs {
		if e.str("type") == "result" && e.str("item") == "r1" {
			res = e
		}
	}
	if res == nil || res["state"] != "skipped" || res["reason"] != "cancelled" {
		t.Errorf("result of r1 = %v", res)
	}
	c.finish()
}

func TestRelayRunWritesTheRecords(t *testing.T) {
	f := relayFake(t, nil)
	c, _ := readyRelay(t, f)
	sess := scanOneRootItem(t, c)
	c.send(`{"type":"plan","request_id":"p","session":"` + sess + `","items":["r1"]}`)
	call := nextCall(t, c, "plan").str("call")
	c.sendRelay(map[string]any{"type": "root_reply", "request_id": "pr", "call": call, "reply": json.RawMessage(planReply("h1"))})
	var plan string
	for _, e := range c.until("plan_ready") {
		plan = e.str("plan")
	}
	c.send(`{"type":"execute","request_id":"x","plan":"` + plan + `","dry_run":false}`)
	run := nextCall(t, c, "execute").str("call")
	c.sendRelay(map[string]any{"type": "root_event", "request_id": "e", "call": run, "event": json.RawMessage(
		`{"type":"result","item":"h1","path":"/Library/Caches/a","state":"trashed","bytes":8192,"dry_run":false,"trashed_to":"/Users/p/.Trash/a","record":"m-7"}`)})
	if e := c.next(); e.str("type") != "result" || e["record"] != "m-7" || e["by"] != "administrator" {
		t.Errorf("result = %v", e)
	}
	c.sendRelay(map[string]any{"type": "root_reply", "request_id": "rr", "call": run,
		"reply": json.RawMessage(`{"type":"run_done","plan":"Q1","dry_run":false,"trashed":1,"skipped":0,"failed":0,"trashed_bytes":8192,"changed":0}`)})
	c.until("run_done")

	var kinds []string
	err := f.store.ReadEntries(func(e records.Entry) error {
		switch {
		case e.Root != nil:
			kinds = append(kinds, "root:"+string(e.Root.State))
			if e.Root.Action != "administrator-run" || !strings.Contains(e.Root.Detail, "plan") && e.Root.State == records.RootAsked {
				t.Errorf("root line %+v", e.Root)
			}
		case e.Record.State != "":
			kinds = append(kinds, "item:"+string(e.Record.State))
			r := e.Record
			if r.By != "administrator" || r.RootLine != "m-7" || r.Item != "r1" || r.Path != "/Library/Caches/a" || r.TrashedTo == "" || r.Plan != plan {
				t.Errorf("item line %+v", r)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if want := "root:asked item:trashed root:done"; strings.Join(kinds, " ") != want {
		t.Errorf("log = %v, want %s", kinds, want)
	}
	c.finish()
}

func TestRelayADryRunWritesNoRecords(t *testing.T) {
	f := relayFake(t, nil)
	c, _ := readyRelay(t, f)
	sess := scanOneRootItem(t, c)
	c.send(`{"type":"plan","request_id":"p","session":"` + sess + `","items":["r1"]}`)
	call := nextCall(t, c, "plan").str("call")
	c.sendRelay(map[string]any{"type": "root_reply", "request_id": "pr", "call": call, "reply": json.RawMessage(planReply("h1"))})
	var plan string
	for _, e := range c.until("plan_ready") {
		plan = e.str("plan")
	}
	c.send(`{"type":"execute","request_id":"x","plan":"` + plan + `","dry_run":true}`)
	run := nextCall(t, c, "execute")
	if _, has := run["confirm"]; has || run["dry_run"] != true {
		t.Errorf("a dry run call = %v", run)
	}
	c.sendRelay(map[string]any{"type": "root_reply", "request_id": "rr", "call": run.str("call"), "error": "no-helper"})
	c.until("run_done")
	n := 0
	f.store.ReadEntries(func(records.Entry) error { n++; return nil })
	if n != 0 {
		t.Errorf("a dry run wrote %d lines", n)
	}
	c.finish()
}

func TestRelayAPlanTooOldIsRefusedWhole(t *testing.T) {
	f := relayFake(t, nil)
	// The person's engine does not know a plan that only serve named.
	f.execute = func(context.Context, string, bool, func(executor.Result)) (executor.Summary, error) {
		return executor.Summary{}, plan.ErrUnknownPlan
	}
	c, s := readyRelay(t, f)
	sess := scanOneRootItem(t, c)
	c.send(`{"type":"plan","request_id":"p","session":"` + sess + `","items":["r1"]}`)
	call := nextCall(t, c, "plan").str("call")
	c.sendRelay(map[string]any{"type": "root_reply", "request_id": "pr", "call": call, "reply": json.RawMessage(planReply("h1"))})
	var plan string
	for _, e := range c.until("plan_ready") {
		plan = e.str("plan")
	}
	// The helper's plan expires at 09:10; the clock is past it.
	s.now = func() time.Time { return relayT0.Add(11 * time.Minute) }
	c.send(`{"type":"execute","request_id":"x","plan":"` + plan + `","dry_run":false}`)
	c.expectError("x", "plan-expired")
	// It was spent by the try.
	c.send(`{"type":"execute","request_id":"y","plan":"` + plan + `","dry_run":false}`)
	c.expectError("y", "plan-used")
	c.finish()
}

func TestRelayThePersonsFailureStopsTheRootPart(t *testing.T) {
	f := relayFake(t, nil)
	f.execute = func(_ context.Context, _ string, dry bool, emit func(executor.Result)) (executor.Summary, error) {
		emit(executor.Result{ItemID: "i1", Path: "/fake/home/Library/Logs/f1", State: executor.Failed, DryRun: dry})
		return executor.Summary{Failed: 1}, errors.New("the log could not be written")
	}
	c, _ := readyRelay(t, f)
	sess := scanOneRootItem(t, c)
	c.send(`{"type":"plan","request_id":"p","session":"` + sess + `","items":["r1","i1"]}`)
	call := nextCall(t, c, "plan").str("call")
	c.sendRelay(map[string]any{"type": "root_reply", "request_id": "pr", "call": call, "reply": json.RawMessage(planReply("h1"))})
	var plan string
	for _, e := range c.until("plan_ready") {
		plan = e.str("plan")
	}
	c.send(`{"type":"execute","request_id":"x","plan":"` + plan + `","dry_run":false}`)
	evs := c.until("run_done")
	for _, e := range evs {
		if e.str("type") == "root_call" {
			t.Fatalf("the helper was asked to run: %v", e)
		}
	}
	var skipped bool
	for _, e := range evs {
		if e.str("type") == "result" && e.str("item") == "r1" && e["state"] == "skipped" && e["reason"] == "not-run" {
			skipped = true
		}
	}
	if !skipped {
		t.Errorf("r1 was not skipped as not-run: %v", evs)
	}
	c.finish()
}

func TestRelayFreeFallsBackWhenTheHelperCannot(t *testing.T) {
	f := relayFake(t, nil)
	f.memFree = func(context.Context) (memory.FreeResult, error) {
		return memory.FreeResult{State: "refused", Reason: "needs-root"}, nil
	}
	c, _ := readyRelay(t, f)
	c.send(`{"type":"free","request_id":"f"}`)
	call := nextCall(t, c, "free").str("call")
	c.sendRelay(map[string]any{"type": "root_reply", "request_id": "r", "call": call,
		"reply": json.RawMessage(`{"type":"error","code":"unsupported","message":"the root engine does not do this yet"}`)})
	e := c.next()
	if e.str("type") != "free_done" || e["state"] != "refused" || e["reason"] != "needs-root" {
		t.Errorf("free_done = %v", e)
	}
	c.finish()
}

func TestRelayWithoutAHelperFreeIsAsBefore(t *testing.T) {
	f := relayFake(t, nil)
	f.memFree = func(context.Context) (memory.FreeResult, error) {
		return memory.FreeResult{State: "refused", Reason: "needs-root"}, nil
	}
	c := start(t, testServer(f))
	c.hello()
	c.send(`{"type":"free","request_id":"f"}`)
	if e := c.next(); e.str("type") != "free_done" || e["reason"] != "needs-root" {
		t.Errorf("free_done = %v", e)
	}
	c.finish()
}

func TestRelayAnUnknownIdGoesToThePersonsEngine(t *testing.T) {
	var asked []string
	f := relayFake(t, nil)
	inner := f.plan
	f.plan = func(req plan.Request) (*plan.Plan, error) {
		asked = append(asked, req.Items...)
		return inner(req)
	}
	c, _ := readyRelay(t, f)
	sess := scanOneRootItem(t, c)
	// r9 was never made: it is left to the person's engine, and r1 goes to the helper.
	c.send(`{"type":"plan","request_id":"p","session":"` + sess + `","items":["r1","r9","i1"]}`)
	call := nextCall(t, c, "plan")
	if items := call["items"].([]any); len(items) != 1 || items[0] != "h1" {
		t.Errorf("the helper was sent %v", items)
	}
	// The person's plan is made after the helper's: answer it first.
	c.sendRelay(map[string]any{"type": "root_reply", "request_id": "pr", "call": call.str("call"), "reply": json.RawMessage(planReply("h1"))})
	c.until("plan_ready")
	if strings.Join(asked, ",") != "r9,i1" {
		t.Errorf("the person's engine was asked for %v", asked)
	}
	c.finish()
}

func TestRelayHelperStateErrors(t *testing.T) {
	c := start(t, testServer(&fakeEngine{}))
	c.hello()
	for _, l := range []string{
		`{"type":"helper_state","request_id":"a"}`,
		`{"type":"helper_state","request_id":"b","state":"READY"}`,
		`{"type":"helper_state","request_id":"c","state":"ready","build":"x\ny"}`,
	} {
		c.send(l)
		e := c.next()
		if e.str("type") != "error" || e.str("code") != "bad-request" {
			t.Errorf("%s -> %v", l, e)
		}
	}
	c.finish()
}

func TestHelperMessagesAreDecodedStrictly(t *testing.T) {
	long := strings.Repeat("a", maxHelperStr+1)
	for name, raw := range map[string]string{
		"not an object":         `"item"`,
		"no type":               `{"id":"c1"}`,
		"unknown type":          `{"type":"shell","cmd":"id"}`,
		"unknown field":         `{"type":"ok","extra":1}`,
		"two values":            `{"type":"ok"} {"type":"ok"}`,
		"wrong type":            `{"type":"run_done","plan":"Q","dry_run":"no"}`,
		"negative size":         strings.Replace(hItem1, `"size":8192`, `"size":-1`, 1),
		"long path":             strings.Replace(hItem1, `/Library/Caches/a`, long, 1),
		"NUL in a path":         strings.Replace(hItem1, `/Library/Caches/a`, `/Library/\u0000x`, 1),
		"bad risk":              strings.Replace(hItem1, `"review"`, `"harmless"`, 1),
		"bad id":                strings.Replace(hItem1, `"h1"`, `"h 1"`, 1),
		"bad state":             `{"type":"result","item":"h1","path":"/x","state":"deleted","bytes":0,"dry_run":false}`,
		"bad group state":       `{"type":"group","session":"R1","group":"g","items":0,"size":0,"state":"broken"}`,
		"short digest":          strings.Replace(planReply("h1"), strings.Repeat(hDigest, 32), "abcd", 1),
		"bad expiry":            strings.Replace(planReply("h1"), "2026-11-17T09:10:00Z", "tomorrow", 1),
		"oversize message":      `{"type":"ok","id":"` + strings.Repeat("a", maxHelperMsg) + `"}`,
		"free with a bad state": `{"type":"free_done","state":"maybe","exit":0}`,
		"bad part":              strings.Replace(hItem1, `"module":"cleanup"`, `"module":"applications","part":"daemon"`, 1),
		"bad match":             strings.Replace(hItem1, `"module":"cleanup"`, `"module":"applications","match":"guess"`, 1),
		"relative app path":     strings.Replace(hItem1, `"module":"cleanup"`, `"module":"applications","app_path":"Applications/a.app"`, 1),
		"unclean app path":      strings.Replace(hItem1, `"module":"cleanup"`, `"module":"applications","app_path":"/Applications/../a.app"`, 1),
		"stop with a space":     strings.Replace(hItem1, `"module":"cleanup"`, `"module":"applications","stops":["a b"]`, 1),
		"stop twice":            strings.Replace(hItem1, `"module":"cleanup"`, `"module":"applications","stops":["com.acme.d","com.acme.d"]`, 1),
		"51 stops":              strings.Replace(hItem1, `"module":"cleanup"`, `"module":"applications","stops":[`+strings.TrimSuffix(strings.Repeat(`"com.acme.d",`, 51), ",")+`]`, 1),
		"bad signature":         strings.Replace(hItem1, `"module":"cleanup"`, `"module":"applications","signature":"trusted"`, 1),
		"birth not a date":      strings.Replace(hItem1, `"module":"cleanup"`, `"module":"applications","birth":"yesterday"`, 1),
		"NUL in app path":       strings.Replace(hItem1, `"module":"cleanup"`, `"module":"applications","app_path":"/Applications/\u0000a.app"`, 1),
		"app field elsewhere":   strings.Replace(hItem1, `"preselected"`, `"part":"system","preselected"`, 1),
		"apps entry unknown":    strings.Replace(planReply("h1"), `"accepted"`, `"apps":[{"app":"a","item":"h1","path":"/A.app","dev":1,"ino":1,"stops":[],"shell":"x"}],"accepted"`, 1),
		"apps entry bad path":   strings.Replace(planReply("h1"), `"accepted"`, `"apps":[{"app":"a","item":"h1","path":"A.app","dev":1,"ino":1,"stops":[]}],"accepted"`, 1),
		"apps entry bad label":  strings.Replace(planReply("h1"), `"accepted"`, `"apps":[{"app":"a","item":"h1","path":"/A.app","dev":1,"ino":1,"stops":["a b"]}],"accepted"`, 1),
	} {
		if _, err := decodeHelper([]byte(raw)); err == nil {
			t.Errorf("%s: the message was taken", name)
		}
	}
	for name, raw := range map[string]string{
		"item":           hItem1,
		"app item":       strings.Replace(hItem1, `"module":"cleanup"`, `"module":"applications","app_path":"/Applications/a.app","part":"system","match":"id","stops":["com.acme.d"],"signature":"developer-id","dev":1,"ino":2,"birth":"2026-01-02T03:04:05.000000006Z"`, 1),
		"plan with apps": strings.Replace(planReply("h1"), `"accepted"`, `"apps":[{"app":"a","item":"h1","path":"/A.app","dev":1,"ino":1,"birth":"2026-01-02T03:04:05.5Z","stops":["com.acme.d"]}],"accepted"`, 1),
		"scan_done":      hDone1,
		"plan":           planReply("h1"),
		"free":           `{"type":"free_done","state":"done","exit":0}`,
		"error":          `{"type":"error","code":"busy","message":"x"}`,
		"ok":             `{"type":"ok"}`,
	} {
		if _, err := decodeHelper([]byte(raw)); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// sendRelay sends a root_event or root_reply the way the app does: the helper's
// own id in the message is the call.
func (c *client) sendRelay(m map[string]any) {
	c.t.Helper()
	call, _ := m["call"].(string)
	for _, k := range []string{"event", "reply"} {
		if raw, ok := m[k].(json.RawMessage); ok {
			m[k] = json.RawMessage(`{"id":"` + call + `",` + strings.TrimPrefix(string(raw), "{"))
		}
	}
	c.sendJSON(m)
}

// plannedBoth makes a plan of the person's item i1 and the helper's item r1 and
// returns its id. The helper's plan is Q1.
func plannedBoth(t *testing.T, c *client, sess string) string {
	t.Helper()
	c.send(`{"type":"plan","request_id":"p","session":"` + sess + `","items":["r1","i1"]}`)
	call := nextCall(t, c, "plan").str("call")
	c.sendRelay(map[string]any{"type": "root_reply", "request_id": "pr", "call": call, "reply": json.RawMessage(planReply("h1"))})
	var plan string
	for _, e := range c.until("plan_ready") {
		plan = e.str("plan")
	}
	if plan == "" {
		t.Fatal("no plan")
	}
	return plan
}

func runDoneOf(t *testing.T, c *client) (event, []event) {
	t.Helper()
	evs := c.until("run_done")
	return evs[len(evs)-1], evs
}

// counting wraps the fake's execute and counts the runs of the person's part.
func counting(f *fakeEngine) *int32 {
	var n int32
	inner := f.execute
	f.execute = func(ctx context.Context, id string, dry bool, emit func(executor.Result)) (executor.Summary, error) {
		atomic.AddInt32(&n, 1)
		return inner(ctx, id, dry, emit)
	}
	return &n
}

// Review of R9, point 1: a combined plan that was refused is spent, and the
// person's part cannot be run alone by a second execute.
func TestRelayARefusedCombinedPlanNeverRunsThePersonsPartAlone(t *testing.T) {
	for _, why := range []string{"expired", "busy"} {
		t.Run(why, func(t *testing.T) {
			f := relayFake(t, nil)
			runs := counting(f)
			c, s := readyRelay(t, f)
			sess := scanOneRootItem(t, c)
			plan := plannedBoth(t, c, sess)
			wantCode := "plan-expired"
			if why == "expired" {
				s.now = func() time.Time { return relayT0.Add(11 * time.Minute) }
			} else {
				wantCode = "busy"
				f.execute = func(context.Context, string, bool, func(executor.Result)) (executor.Summary, error) {
					return executor.Summary{}, engine.ErrBusy
				}
			}
			c.send(`{"type":"execute","request_id":"x","plan":"` + plan + `","dry_run":false}`)
			c.expectError("x", wantCode)
			s.now = func() time.Time { return relayT0 }
			f.execute = func(context.Context, string, bool, func(executor.Result)) (executor.Summary, error) {
				atomic.AddInt32(runs, 1)
				return executor.Summary{}, nil
			}
			before := atomic.LoadInt32(runs)
			c.send(`{"type":"execute","request_id":"y","plan":"` + plan + `","dry_run":false}`)
			c.expectError("y", "plan-used")
			if atomic.LoadInt32(runs) != before {
				t.Error("the person's part ran on the second execute")
			}
			c.finish()
		})
	}
}

// Point 2 of the missing tests: a dry run uses the plan, and two executes at
// once run it only once.
func TestRelayACombinedPlanRunsOnce(t *testing.T) {
	f := relayFake(t, nil)
	runs := counting(f)
	c, _ := readyRelay(t, f)
	sess := scanOneRootItem(t, c)
	plan := plannedBoth(t, c, sess)
	c.send(`{"type":"execute","request_id":"d","plan":"` + plan + `","dry_run":true}`)
	run := nextCall(t, c, "execute")
	// While the first is in flight, a second execute of the same id is refused.
	c.send(`{"type":"execute","request_id":"d2","plan":"` + plan + `","dry_run":false}`)
	c.expectError("d2", "plan-used")
	c.sendRelay(map[string]any{"type": "root_reply", "request_id": "rr", "call": run.str("call"),
		"reply": json.RawMessage(`{"type":"run_done","plan":"Q1","dry_run":true,"trashed":1,"skipped":0,"failed":0,"trashed_bytes":8192,"changed":0}`)})
	runDoneOf(t, c)
	c.send(`{"type":"execute","request_id":"r","plan":"` + plan + `","dry_run":false}`)
	c.expectError("r", "plan-used")
	if n := atomic.LoadInt32(runs); n != 1 {
		t.Errorf("the person's part ran %d times", n)
	}
	c.finish()
}

func logStates(t *testing.T, f *fakeEngine) []string {
	t.Helper()
	var out []string
	err := f.store.ReadEntries(func(e records.Entry) error {
		switch {
		case e.Root != nil:
			out = append(out, "root:"+string(e.Root.State))
		case e.Record.State != "":
			out = append(out, "item:"+string(e.Record.State)+":"+e.Record.Reason)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// scanRootItems runs a scan that finds n root items r1..rn (helper ids h1..hn).
func scanRootItems(t *testing.T, c *client, n int) string {
	t.Helper()
	c.send(`{"type":"scan","request_id":"s1","modules":["cleanup"]}`)
	call := nextCall(t, c, "scan").str("call")
	for i := 1; i <= n; i++ {
		raw := strings.Replace(hItem1, `"h1"`, fmt.Sprintf(`"h%d"`, i), 1)
		c.sendRelay(map[string]any{"type": "root_event", "request_id": fmt.Sprint("e", i), "call": call, "event": json.RawMessage(raw)})
	}
	c.sendRelay(map[string]any{"type": "root_reply", "request_id": "r1", "call": call,
		"reply": json.RawMessage(fmt.Sprintf(`{"type":"scan_done","session":"R1","items":%d,"bytes":1,"notes":[]}`, n))})
	var sess string
	for _, e := range c.until("scan_done") {
		sess = e.str("session")
	}
	return sess
}

// planRoot plans r1 and r2 and returns the plan id. The helper's plan is Q1.
func planRoot(t *testing.T, c *client, sess string) string {
	t.Helper()
	c.send(`{"type":"plan","request_id":"p","session":"` + sess + `","items":["r1","r2"]}`)
	call := nextCall(t, c, "plan").str("call")
	c.sendRelay(map[string]any{"type": "root_reply", "request_id": "pr", "call": call, "reply": json.RawMessage(planReply("h1", "h2"))})
	var plan string
	for _, e := range c.until("plan_ready") {
		plan = e.str("plan")
	}
	return plan
}

func resultsOf(evs []event) map[string]event {
	out := map[string]event{}
	for _, e := range evs {
		if e.str("type") == "result" {
			out[e.str("item")] = e
		}
	}
	return out
}

const hResult1 = `{"type":"result","item":"h1","path":"/Library/Caches/a","state":"trashed","bytes":8192,"dry_run":false}`

// Point 2 of the review: a call that was sent and did not end with run_done
// leaves the rest as failed, never skipped, and the log says so.
func TestRelayACallThatEndsBadlyAfterResultsLeavesTheRestFailed(t *testing.T) {
	for name, tc := range map[string]struct {
		end    map[string]any
		reason string
	}{
		"no-helper":   {map[string]any{"error": "no-helper"}, "no-helper"},
		"bad reply":   {map[string]any{"reply": json.RawMessage(`{"type":"run_done","plan":"Q1","bogus":1}`)}, "bad-reply"},
		"other error": {map[string]any{"reply": json.RawMessage(`{"type":"error","code":"failed","message":"x"}`)}, "failed"},
	} {
		t.Run(name, func(t *testing.T) {
			f := relayFake(t, nil)
			c, _ := readyRelay(t, f)
			plan := planRoot(t, c, scanRootItems(t, c, 2))
			c.send(`{"type":"execute","request_id":"x","plan":"` + plan + `","dry_run":false}`)
			run := nextCall(t, c, "execute").str("call")
			c.sendRelay(map[string]any{"type": "root_event", "request_id": "e", "call": run, "event": json.RawMessage(hResult1)})
			m := map[string]any{"type": "root_reply", "request_id": "rr", "call": run}
			for k, v := range tc.end {
				m[k] = v
			}
			c.sendRelay(m)
			done, evs := runDoneOf(t, c)
			res := resultsOf(evs)
			if res["r1"]["state"] != "trashed" || res["r2"]["state"] != "failed" || res["r2"]["reason"] != tc.reason ||
				!strings.Contains(res["r2"].str("detail"), "look in the log") {
				t.Errorf("results %v", res)
			}
			if s := done["summary"].(map[string]any); s["trashed"] != float64(1) || s["failed"] != float64(1) || s["skipped"] != float64(0) {
				t.Errorf("summary %v", s)
			}
			if got := strings.Join(logStates(t, f), " "); got != "root:asked item:trashed: item:failed:"+tc.reason+" root:failed" {
				t.Errorf("log %s", got)
			}
			c.finish()
		})
	}
}

// A no-helper for a call that never left serve is a refusal before the run: skipped.
func TestRelayNoHelperBeforeTheCallIsSkipped(t *testing.T) {
	f := relayFake(t, nil)
	c, _ := readyRelay(t, f)
	plan := planRoot(t, c, scanRootItems(t, c, 2))
	c.send(`{"type":"helper_state","request_id":"hs2","state":"none","build":""}`)
	c.next()
	c.send(`{"type":"execute","request_id":"x","plan":"` + plan + `","dry_run":false}`)
	_, evs := runDoneOf(t, c)
	res := resultsOf(evs)
	if res["r1"]["state"] != "skipped" || res["r2"]["state"] != "skipped" || res["r1"]["reason"] != "no-helper" {
		t.Errorf("results %v", res)
	}
	c.finish()
}

// Point 3: an ignore added between the plan and the run stops the whole root part.
func TestRelayAnIgnoreAddedAfterThePlanStopsTheRootPart(t *testing.T) {
	f := relayFake(t, nil)
	c, _ := readyRelay(t, f)
	plan := planRoot(t, c, scanRootItems(t, c, 2))
	c.send(`{"type":"ignore","request_id":"ig","op":"add","module":"cleanup","path":"/Library/Caches/a"}`)
	c.until("ignore")
	c.send(`{"type":"execute","request_id":"x","plan":"` + plan + `","dry_run":false}`)
	done, evs := runDoneOf(t, c)
	for _, e := range evs {
		if e.str("type") == "root_call" {
			t.Fatalf("the helper was asked: %v", e)
		}
	}
	res := resultsOf(evs)
	if res["r1"]["state"] != "skipped" || res["r1"]["reason"] != "ignored" || res["r2"]["reason"] != "ignored" {
		t.Errorf("results %v", res)
	}
	if e := done["error"].(map[string]any); e["code"] != "ignored" {
		t.Errorf("error %v", e)
	}
	if got := logStates(t, f); len(got) != 2 || got[0] != "item:skipped:ignored" {
		t.Errorf("log %v", got)
	}
	c.finish()
}

// Point 4 and 6 of the missing tests: a plan whose dry lines do not match what it
// accepts is refused whole, and a message with another id than the call is refused.
func TestRelayADryRunThatDoesNotMatchTheAcceptedItemsIsRefused(t *testing.T) {
	mk := func(edit func(m map[string]any)) string {
		var m map[string]any
		if err := json.Unmarshal([]byte(planReply("h1", "h2")), &m); err != nil {
			t.Fatal(err)
		}
		edit(m)
		b, _ := json.Marshal(m)
		return string(b)
	}
	line := func(h string) map[string]any {
		return map[string]any{"item": h, "path": "/Library/Caches/a", "state": "trashed", "bytes": 1, "dry_run": true}
	}
	for name, raw := range map[string]string{
		"a line is missing": mk(func(m map[string]any) { m["dry"] = []any{line("h1")} }),
		"a line twice":      mk(func(m map[string]any) { m["dry"] = []any{line("h1"), line("h1"), line("h2")} }),
		"a refused item": mk(func(m map[string]any) {
			m["accepted"] = m["accepted"].([]any)[:1]
			m["refused"] = []any{map[string]any{"item": "h2", "reason": "policy"}}
		}),
		"an unknown item": mk(func(m map[string]any) { m["dry"] = []any{line("h1"), line("h2"), line("h7")} }),
	} {
		t.Run(name, func(t *testing.T) {
			c, _ := readyRelay(t, relayFake(t, nil))
			sess := scanRootItems(t, c, 2)
			c.send(`{"type":"plan","request_id":"p","session":"` + sess + `","items":["r1","r2"]}`)
			call := nextCall(t, c, "plan").str("call")
			c.sendRelay(map[string]any{"type": "root_reply", "request_id": "pr", "call": call, "reply": json.RawMessage(raw)})
			evs := c.until("plan_ready")
			ready := evs[len(evs)-1]
			if len(ready["accepted"].([]any)) != 0 || len(ready["rejected"].([]any)) != 2 ||
				ready["rejected"].([]any)[0].(map[string]any)["reason"] != "bad-reply" {
				t.Errorf("plan_ready %v", ready)
			}
			c.finish()
		})
	}
}

// errorFor reads up to the error for a request, skipping the person's own events.
func errorFor(t *testing.T, c *client, id, code string) {
	t.Helper()
	for {
		e := c.next()
		switch e.str("type") {
		case "item", "progress":
			continue
		}
		if e.str("type") != "error" || e.str("request_id") != id || e.str("code") != code {
			t.Fatalf("got %v, want error %s for %s", e, code, id)
		}
		return
	}
}

func TestRelayAMessageWithAnotherIDThanTheCallIsRefused(t *testing.T) {
	c, _ := readyRelay(t, relayFake(t, nil))
	c.send(`{"type":"scan","request_id":"s1","modules":["cleanup"]}`)
	call := nextCall(t, c, "scan").str("call")
	c.sendJSON(map[string]any{"type": "root_event", "request_id": "e1", "call": call,
		"event": json.RawMessage(`{"id":"c9",` + strings.TrimPrefix(hItem1, "{"))})
	errorFor(t, c, "e1", "bad-event")
	c.sendJSON(map[string]any{"type": "root_event", "request_id": "e2", "call": call, "event": json.RawMessage(hItem1)})
	errorFor(t, c, "e2", "bad-event")
	c.sendJSON(map[string]any{"type": "root_reply", "request_id": "r1", "call": call,
		"reply": json.RawMessage(`{"id":"c9","type":"scan_done","session":"R1","items":0,"bytes":0,"notes":[]}`)})
	errorFor(t, c, "r1", "bad-reply")
	evs := c.until("scan_done")
	if n := evs[len(evs)-1]["notes"].([]any); len(n) != 1 || n[0].(map[string]any)["reason"] != "bad-reply" {
		t.Errorf("notes %v", n)
	}
	c.finish()
}

// Point 7: a restore call does not end with finish_done.
func TestRelayARestoreDoesNotEndWithFinishDone(t *testing.T) {
	c, _ := readyRelay(t, relayFake(t, nil))
	c.send(`{"type":"root_restore","request_id":"t","record":"m-1","dry_run":true}`)
	call := nextCall(t, c, "restore").str("call")
	c.sendRelay(map[string]any{"type": "root_reply", "request_id": "r", "call": call,
		"reply": json.RawMessage(`{"type":"finish_done","record":"m-1","dry_run":true,"state":"would-finish","entries":1,"restorable":false,"left":0,"steps":[]}`)})
	c.expectError("r", "bad-reply")
	c.expectError("t", "root-failed")
	c.finish()
}

// Point 5: the root scan fails after items were streamed; the groups show their counts.
func TestRelayAFailedRootScanListsItsGroupsAsIncomplete(t *testing.T) {
	c, _ := readyRelay(t, relayFake(t, nil))
	c.send(`{"type":"scan","request_id":"s1","modules":["cleanup"]}`)
	call := nextCall(t, c, "scan").str("call")
	c.sendRelay(map[string]any{"type": "root_event", "request_id": "e1", "call": call, "event": json.RawMessage(hItem1)})
	c.sendRelay(map[string]any{"type": "root_reply", "request_id": "r1", "call": call, "error": "no-answer"})
	evs := c.until("scan_done")
	done := evs[len(evs)-1]
	var caches map[string]any
	for _, g := range done["groups"].([]any) {
		if g.(map[string]any)["id"] == "system-caches" {
			caches = g.(map[string]any)
		}
	}
	if caches == nil || caches["state"] != "incomplete" || caches["items"] != float64(1) || caches["size"] != float64(8192) {
		t.Errorf("group %v in %v", caches, done["groups"])
	}
	if len(done["notes"].([]any)) != 1 {
		t.Errorf("notes %v", done["notes"])
	}
	c.finish()
}

// Point 8: an app that never sent helper_state sees no needs-helper group.
func TestRelayNeedsHelperOnlyAfterHelperState(t *testing.T) {
	c := start(t, testServer(relayFake(t, nil)))
	c.hello()
	groups := func() []any {
		c.send(`{"type":"scan","request_id":"s","modules":["cleanup"]}`)
		evs := c.until("scan_done")
		return evs[len(evs)-1]["groups"].([]any)
	}
	if g := groups(); len(g) != 0 {
		t.Errorf("an app that does not know the relay sees %v", g)
	}
	c.send(`{"type":"helper_state","request_id":"h","state":"none","build":""}`)
	c.next()
	if g := groups(); len(g) != 3 {
		t.Errorf("after helper_state: %v", g)
	}
	c.finish()
}

// The cancel during a plan call: a plan is no job, so the cancel is unknown, and
// the plan goes on.
func TestRelayACancelDuringAPlanCall(t *testing.T) {
	c, _ := readyRelay(t, relayFake(t, nil))
	sess := scanRootItems(t, c, 2)
	c.send(`{"type":"plan","request_id":"p","session":"` + sess + `","items":["r1","r2"]}`)
	call := nextCall(t, c, "plan").str("call")
	c.send(`{"type":"cancel","request_id":"k","target":"p"}`)
	c.expectError("k", "unknown-target")
	c.sendRelay(map[string]any{"type": "root_reply", "request_id": "pr", "call": call, "reply": json.RawMessage(planReply("h1", "h2"))})
	evs := c.until("plan_ready")
	if n := len(evs[len(evs)-1]["accepted"].([]any)); n != 2 {
		t.Errorf("accepted %d", n)
	}
	c.finish()
}

// A scan, a plan and an execute in flight together, answered from several
// goroutines at once. It is for the race detector, and for the order: nothing
// comes after the end of its own request.
func TestRelayScanPlanAndExecuteTogether(t *testing.T) {
	f := relayFake(t, nil)
	c, _ := readyRelay(t, f)
	sess := scanRootItems(t, c, 2)
	plan1 := planRoot(t, c, sess)

	c.send(`{"type":"execute","request_id":"x","plan":"` + plan1 + `","dry_run":false}`)
	run := nextCall(t, c, "execute").str("call")
	c.send(`{"type":"plan","request_id":"p2","session":"` + sess + `","items":["r1"]}`)
	pcall := nextCall(t, c, "plan").str("call")
	c.send(`{"type":"scan","request_id":"s2","modules":["cleanup"]}`)
	scall := nextCall(t, c, "scan").str("call")

	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		c.sendRelay(map[string]any{"type": "root_event", "request_id": "x1", "call": run, "event": json.RawMessage(hResult1)})
		c.sendRelay(map[string]any{"type": "root_event", "request_id": "x2", "call": run, "event": json.RawMessage(
			`{"type":"result","item":"h2","path":"/Library/Caches/a","state":"trashed","bytes":8192,"dry_run":false}`)})
		c.sendRelay(map[string]any{"type": "root_reply", "request_id": "x3", "call": run, "reply": json.RawMessage(
			`{"type":"run_done","plan":"Q1","dry_run":false,"trashed":2,"skipped":0,"failed":0,"trashed_bytes":16384,"changed":0}`)})
	}()
	go func() {
		defer wg.Done()
		c.sendRelay(map[string]any{"type": "root_reply", "request_id": "p3", "call": pcall, "reply": json.RawMessage(planReply("h1"))})
	}()
	go func() {
		defer wg.Done()
		for i := 1; i <= 20; i++ {
			c.sendRelay(map[string]any{"type": "root_event", "request_id": fmt.Sprint("s", i), "call": scall,
				"event": json.RawMessage(strings.Replace(strings.Replace(hItem1, `"h1"`, fmt.Sprintf(`"k%d"`, i), 1), "R1", "R2", 1))})
		}
		c.sendRelay(map[string]any{"type": "root_reply", "request_id": "s99", "call": scall, "reply": json.RawMessage(
			`{"type":"scan_done","session":"R2","items":20,"bytes":1,"notes":[]}`)})
	}()
	wg.Wait()

	need := map[string]bool{"run_done": true, "plan_ready": true, "scan_done": true}
	ended := map[string]bool{}
	for len(need) > 0 {
		e := c.next()
		typ := e.str("type")
		switch typ {
		case "run_done", "plan_ready", "scan_done":
			delete(need, typ)
			ended[e.str("request_id")] = true
		case "result":
			if ended["x"] {
				t.Errorf("a result after run_done: %v", e)
			}
		case "item":
			if ended["s2"] {
				t.Errorf("an item after scan_done: %v", e)
			}
		case "error":
			t.Errorf("error %v", e)
		}
	}
	c.finish()
}

// An event that arrives as the silence limit ends the call must not reach the
// window after the end. Run it under the race detector.
func TestRelayNothingComesAfterTheEndOfAScan(t *testing.T) {
	c, s := readyRelay(t, relayFake(t, nil))
	s.relay.scanSilence = 20 * time.Millisecond
	c.send(`{"type":"scan","request_id":"s1","modules":["cleanup"]}`)
	call := nextCall(t, c, "scan").str("call")
	for i := 1; i <= 30; i++ {
		time.Sleep(19 * time.Millisecond)
		c.sendRelay(map[string]any{"type": "root_event", "request_id": fmt.Sprint("e", i), "call": call,
			"event": json.RawMessage(strings.Replace(hItem1, `"h1"`, fmt.Sprintf(`"k%d"`, i), 1))})
	}
	c.finish()
	ended := false
	for _, e := range c.rest() {
		switch e.str("type") {
		case "scan_done":
			ended = true
		case "item":
			if e["item"].(map[string]any)["by"] == "administrator" && ended {
				t.Errorf("a root item after scan_done")
			}
		}
	}
	if !ended {
		t.Error("no scan_done")
	}
}
