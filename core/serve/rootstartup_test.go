package serve

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"gitlab.com/koushamad/preen/core/engine"
	"gitlab.com/koushamad/preen/core/startup"
)

// fakeStartup is a person's engine with a startup list, the join of grants and
// the lookup of Launch Services. It records every change that reached it.
type fakeStartup struct {
	*fakeEngine
	mu      sync.Mutex
	changes []string
	known   map[string]bool
	knownEr error
	rows    []startup.Row
}

var startupT0 = time.Date(2026, 11, 17, 9, 0, 0, 0, time.UTC)

func personRows() []startup.Row {
	return []startup.Row{
		{ID: "r1", Kind: "agent", Scope: "user", Label: "com.me.agent", Plist: "/Users/p/Library/LaunchAgents/com.me.agent.plist", State: "ok",
			ProgramState: "present", Enabled: "on", Loaded: "yes", Running: "yes", Change: "you"},
		{ID: "r2", Kind: "daemon", Scope: "system", Label: "com.example.app.helper", Plist: "/Library/LaunchDaemons/com.example.app.helper.plist", State: "ok",
			ProgramState: "present", Enabled: "on", Loaded: "yes", Running: "yes", Change: "administrator"},
		{ID: "r3", Kind: "agent", Scope: "all-users", Label: "com.example.agent", Plist: "/Library/LaunchAgents/com.example.agent.plist", State: "ok",
			App: "com.example.app", ProgramState: "present", Enabled: "on", Loaded: "yes", Running: "yes", PID: 2002, Change: "you"},
		{ID: "r4", Kind: "agent", Scope: "all-users", Label: "com.orphan.agent", Plist: "/Library/LaunchAgents/com.orphan.agent.plist", State: "ok",
			ProgramState: "present", Enabled: "on", Loaded: "no", Running: "no", Change: "you"},
		{ID: "r5", Kind: "agent", Scope: "all-users", Label: "com.dis.agent", Plist: "/Library/LaunchAgents/com.dis.agent.plist", State: "ok",
			ProgramState: "present", Enabled: "on", Loaded: "no", Running: "no", Change: "you"},
	}
}

// lockRows are the person's rows of the lock tests: a locked agent, and three that
// are not.
func lockRows() []startup.Row {
	mk := func(id, label string) startup.Row {
		return startup.Row{ID: id, Kind: "agent", Scope: "all-users", Label: label, Plist: "/Library/LaunchAgents/" + label + ".plist", State: "ok",
			ProgramState: "present", Enabled: "on", Loaded: "yes", Running: "yes", Change: "you"}
	}
	a := mk("r1", "com.apple.x")
	a.Locks, a.WhyNot = []string{"apple"}, "apple"
	return []startup.Row{a, mk("r2", "com.lock2"), mk("r3", "com.lock3"), mk("r4", "com.ok")}
}

func newFakeStartup(t *testing.T) *fakeStartup {
	f := &fakeStartup{fakeEngine: relayFake(t, nil), known: map[string]bool{}}
	f.startSnap = func(context.Context) (*startup.Snapshot, error) {
		rows := f.rows
		if rows == nil {
			rows = personRows()
		}
		return &startup.Snapshot{ID: "S1", Taken: startupT0, Rows: rows}, nil
	}
	f.startChange = func(_ context.Context, snap, row, action string, dry bool) (startup.Result, error) {
		f.mu.Lock()
		f.changes = append(f.changes, fmt.Sprintf("%s/%s %s dry=%v", snap, row, action, dry))
		f.mu.Unlock()
		return startup.Result{State: "done", DryRun: dry, Label: "com.example.agent", Kind: "agent", Scope: "all-users"}, nil
	}
	return f
}

func (f *fakeStartup) StartupGrants(_ context.Context, q []engine.GrantQuery) map[string]engine.RowGrants {
	out := map[string]engine.RowGrants{}
	for _, r := range q {
		g := engine.RowGrants{State: engine.GrantsOK}
		if r.Program == "/Library/PrivilegedHelperTools/com.example.app.helper" {
			g.Grants = append(g.Grants, engine.RowGrant{From: "program", Name: "Full Disk Access", State: "allowed"})
		}
		if r.App == "com.example.app" {
			g.Grants = append(g.Grants, engine.RowGrant{From: "app", Name: "Accessibility", State: "allowed"})
		}
		out[r.ID] = g
	}
	return out
}

func (f *fakeStartup) AppKnown(_ context.Context, id string) (bool, error) {
	return f.known[id], f.knownEr
}

func (f *fakeStartup) personChanges() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.changes...)
}

func startupRun(t *testing.T, f *fakeStartup) *relayRun {
	s := testServer(f.fakeEngine)
	s.eng = f
	return newRelayRunOn(t, s, nil)
}

func TestRelayStartupScripts(t *testing.T) {
	for _, name := range []string{"st-none", "st-rows", "st-disable", "st-remove", "st-refused", "st-bad-reply", "st-helper-fails",
		"st-agent-merge", "st-app-known", "st-app-unsure", "st-failures", "st-locks", "st-no-rows", "st-cut"} {
		t.Run(name, func(t *testing.T) {
			f := newFakeStartup(t)
			switch name {
			case "st-app-known":
				f.known["com.gone.app"] = true
			case "st-app-unsure":
				f.knownEr = fmt.Errorf("the index is not complete")
			case "st-locks":
				f.rows = lockRows()
			}
			r := checkRelayRun(t, name, startupRun(t, f))
			r.finishRelay()
			switch name {
			case "st-agent-merge":
				if got := strings.Join(f.personChanges(), ","); got != "S1/r3 disable dry=false,S1/r5 disable dry=true" {
					t.Errorf("the person's engine was asked %q", got)
				}
			case "st-none":
				if got := strings.Join(f.personChanges(), ","); got != "S1/r2 disable dry=true" {
					t.Errorf("the person's engine was asked %q", got)
				}
			case "st-locks":
				// Only the unlocked row's switch reaches the person's engine.
				if got := strings.Join(f.personChanges(), ","); got != "S1/r4 disable dry=false" {
					t.Errorf("the person's engine was asked %q", got)
				}
			case "st-app-known", "st-app-unsure":
				if got := f.personChanges(); len(got) != 0 {
					t.Errorf("the person's engine was asked %v", got)
				}
			}
		})
	}
}

func startupRowsReply(call string, n int, pad string) string {
	var rows []string
	for i := 1; i <= n; i++ {
		rows = append(rows, fmt.Sprintf(`{"id":"d%d","kind":"daemon","scope":"system","label":"com.example.d%d%s","plist":"/Library/LaunchDaemons/com.example.d%d.plist","state":"ok","program_state":"present","enabled":"on","loaded":"yes","running":"no","change":"administrator","actions":["disable"]}`, i, i, pad, i))
	}
	return `{"id":"` + call + `","type":"startup_rows","snapshot":"RS1","rows":[` + strings.Join(rows, ",") + `],"notes":[]}`
}

// A reply with more than 1,000 rows or more than 4 MiB is refused whole: the rows
// of the person's own list stay, and a note says why. A reply of 1,000 rows is taken.
func TestRelayStartupRowsBounds(t *testing.T) {
	for name, tc := range map[string]struct {
		reply  string
		reason string
		rows   int
	}{
		"1,001 rows": {startupRowsReply("c1", 1001, ""), "bad-reply", 5},
		"over 4 MiB": {startupRowsReply("c1", 1000, strings.Repeat("a", 4000)), "bad-reply", 5},
		"1,000 rows": {startupRowsReply("c1", 1000, ""), "", 1005},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFakeStartup(t)
			s := testServer(f.fakeEngine)
			s.eng = f
			c := start(t, s)
			c.hello()
			c.send(`{"type":"helper_state","request_id":"hs","state":"ready","build":"1"}`)
			c.next()
			c.send(`{"type":"startup","request_id":"s"}`)
			call := nextCall(t, c, "startup").str("call")
			b, _ := json.Marshal(map[string]any{"type": "root_reply", "request_id": "r", "call": call, "reply": json.RawMessage(tc.reply)})
			c.send(string(b))
			var ev event
			for ev.str("type") != "startup" {
				e := c.next()
				if e.str("type") == "error" && e.str("code") == "bad-reply" && tc.reason != "" {
					continue
				}
				ev = e
			}
			rows := ev["rows"].([]any)
			notes := ev["notes"].(map[string]any)
			if tc.reason == "" {
				if len(rows) != tc.rows || notes["root_reason"] != nil {
					t.Errorf("%d rows, notes %v", len(rows), notes)
				}
				c.finish()
				return
			}
			if notes["root_reason"] != tc.reason {
				t.Errorf("notes %v", notes)
			}
			// The person's own rows of the two folders are still there.
			var own int
			for _, r := range rows {
				if r.(map[string]any)["by"] == nil {
					own++
				}
			}
			if len(rows) != tc.rows || own != tc.rows {
				t.Errorf("%d rows, %d of them the person's", len(rows), own)
			}
			c.finish()
		})
	}
}

func startupRowJSON(plist, kind, extra string) string {
	return `{"id":"x1","kind":"` + kind + `","scope":"system","label":"com.example.x","plist":"` + plist + `","state":"ok","program_state":"present","enabled":"on","loaded":"yes","running":"no","change":"administrator","actions":["disable"]` + extra + `}`
}

func startupRowsOne(row string) string {
	return `{"id":"c1","type":"startup_rows","snapshot":"RS1","rows":[` + row + `],"notes":[]}`
}

// S4: the words of a row are checked against fixed lists, the plist must be in the
// folder of its kind by a clean path, and two rows with one plist refuse the reply.
func TestRelayStartupWordsAreChecked(t *testing.T) {
	good := startupRowJSON("/Library/LaunchDaemons/com.example.x.plist", "daemon", "")
	if _, err := decodeHelper([]byte(startupRowsOne(good))); err != nil {
		t.Fatalf("a good row: %v", err)
	}
	for name, raw := range map[string]string{
		"kind app-service":     startupRowJSON("/Library/LaunchDaemons/a.plist", "app-service", ""),
		"agent in the daemons": startupRowJSON("/Library/LaunchDaemons/a.plist", "agent", ""),
		"daemon in the agents": startupRowJSON("/Library/LaunchAgents/a.plist", "daemon", ""),
		"plist elsewhere":      startupRowJSON("/tmp/a.plist", "daemon", ""),
		"plist not clean":      startupRowJSON("/Library/LaunchDaemons/../LaunchDaemons/a.plist", "daemon", ""),
		"plist in a subfolder": startupRowJSON("/Library/LaunchDaemons/sub/a.plist", "daemon", ""),
		"plist relative":       startupRowJSON("a.plist", "daemon", ""),
		"signature word":       startupRowJSON("/Library/LaunchDaemons/a.plist", "daemon", `,"signature":"trusted"`),
		"lock word":            startupRowJSON("/Library/LaunchDaemons/a.plist", "daemon", `,"locks":["bogus"]`),
		"why_not word":         startupRowJSON("/Library/LaunchDaemons/a.plist", "daemon", `,"why_not":"bogus"`),
		"change word":          strings.Replace(good, `"change":"administrator"`, `"change":"you"`, 1),
		"scope word":           strings.Replace(good, `"scope":"system"`, `"scope":"user"`, 1),
		"state word":           strings.Replace(good, `"state":"ok"`, `"state":"fine"`, 1),
		"enabled word":         strings.Replace(good, `"enabled":"on"`, `"enabled":"maybe"`, 1),
		"action word":          strings.Replace(good, `"actions":["disable"]`, `"actions":["reboot"]`, 1),
		"two rows, one plist":  startupRowJSON("/Library/LaunchDaemons/a.plist", "daemon", "") + "," + strings.Replace(startupRowJSON("/Library/LaunchDaemons/a.plist", "daemon", ""), `"id":"x1"`, `"id":"x2"`, 1),
	} {
		if _, err := decodeHelper([]byte(startupRowsOne(raw))); err == nil {
			t.Errorf("%s: the reply was taken", name)
		}
	}
	done := `{"id":"c1","type":"startup_done","action":"disable","snapshot":"RS1","row_id":"d1","dry_run":false,"state":"maybe","row":{"enabled":"on","loaded":"no","running":"no"}}`
	if _, err := decodeHelper([]byte(done)); err == nil {
		t.Error("a startup_done with an unknown state was taken")
	}
}

// startupReady starts serve with the fake, the helper ready, and takes the list of
// OPEN of the scripts: the rows rt1 (daemon d1), rt2 (joined agent a1) and rt3
// (daemon d2 of a gone app).
func startupReady(t *testing.T, f *fakeStartup, e Engine) (*client, *server) {
	t.Helper()
	s := testServer(f.fakeEngine)
	if e != nil {
		s.eng = e
	} else {
		s.eng = f
	}
	s.now = func() time.Time { return startupT0 }
	c := start(t, s)
	c.hello()
	c.send(`{"type":"helper_state","request_id":"hs","state":"ready","build":"1"}`)
	c.next()
	c.send(`{"type":"startup","request_id":"s"}`)
	call := nextCall(t, c, "startup").str("call")
	rows := `{"type":"startup_rows","snapshot":"RS1","rows":[` + startupRowJSON("/Library/LaunchDaemons/com.example.app.helper.plist", "daemon", `,"gone_app":"com.gone.app"`) + `],"notes":[]}`
	rows = strings.Replace(rows, `"id":"x1"`, `"id":"d1"`, 1)
	rows = strings.Replace(rows, `"label":"com.example.x"`, `"label":"com.example.app.helper"`, 1)
	c.sendRelay(map[string]any{"type": "root_reply", "request_id": "r", "call": call, "reply": json.RawMessage(rows)})
	c.until("startup")
	return c, s
}

func startupDoneJSON(call, row string, extra string) json.RawMessage {
	return json.RawMessage(`{"type":"startup_done","action":"remove","snapshot":"RS1","row_id":"` + row + `","dry_run":false,"state":"done","row":{"enabled":"off","loaded":"no","running":"no"}` + extra + `}`)
}

// S1: ruling 18 does not fail open. An engine that cannot ask Launch Services
// refuses the Remove, dry or real, and nothing is sent.
func TestRelayStartupRemoveNeedsAnAnswerOfLaunchServices(t *testing.T) {
	f := newFakeStartup(t)
	c, _ := startupReady(t, f, struct{ Engine }{f})
	for _, dry := range []string{"true", "false"} {
		c.send(`{"type":"startup_change","request_id":"x` + dry + `","snapshot":"S1","row":"rt1","action":"remove","dry_run":` + dry + `}`)
		e := c.next()
		if e.str("type") != "startup_done" || e["state"] != "refused" || e["reason"] != "app-unsure" {
			t.Errorf("dry=%s: %v", dry, e)
		}
	}
	c.noMore()
	c.finish()
}

// S2: two real changes of one row at once: one is sent, the other is refused as busy.
func TestRelayStartupTwoChangesAtOnce(t *testing.T) {
	f := newFakeStartup(t)
	c, _ := startupReady(t, f, nil)
	c.send(`{"type":"startup_change","request_id":"x1","snapshot":"S1","row":"rt1","action":"remove","dry_run":false}`)
	call := nextCall(t, c, "startup_change").str("call")
	c.send(`{"type":"startup_change","request_id":"x2","snapshot":"S1","row":"rt1","action":"remove","dry_run":false}`)
	e := c.next()
	if e.str("request_id") != "x2" || e["state"] != "refused" || e["reason"] != "busy" {
		t.Fatalf("the second change: %v", e)
	}
	c.sendRelay(map[string]any{"type": "root_reply", "request_id": "r", "call": call, "reply": startupDoneJSON(call, "d1", "")})
	if e := c.next(); e.str("request_id") != "x1" || e["state"] != "done" {
		t.Errorf("the first change: %v", e)
	}
	c.finish()
}

// S3 and the review's tests of the helper's reply: another snapshot; the limit; a
// cancel after a real change was sent; a confirm mismatch does not use the row.
func TestRelayStartupChangeEnds(t *testing.T) {
	t.Run("another snapshot", func(t *testing.T) {
		c, _ := startupReady(t, newFakeStartup(t), nil)
		c.send(`{"type":"startup_change","request_id":"x","snapshot":"S1","row":"rt1","action":"remove","dry_run":false}`)
		call := nextCall(t, c, "startup_change").str("call")
		c.sendRelay(map[string]any{"type": "root_reply", "request_id": "r", "call": call,
			"reply": json.RawMessage(strings.Replace(string(startupDoneJSON(call, "d1", "")), `"RS1"`, `"RS9"`, 1))})
		if e := c.next(); e["state"] != "failed" || e["reason"] != "bad-reply" || e["refresh"] != true {
			t.Errorf("%v", e)
		}
		c.finish()
	})
	t.Run("the limit", func(t *testing.T) {
		c, s := startupReady(t, newFakeStartup(t), nil)
		s.relay.changeWait = 50 * time.Millisecond
		c.send(`{"type":"startup_change","request_id":"x","snapshot":"S1","row":"rt1","action":"remove","dry_run":false}`)
		nextCall(t, c, "startup_change")
		if e := c.next(); e["state"] != "failed" || e["reason"] != "no-answer" || e["refresh"] != true {
			t.Errorf("%v", e)
		}
		c.finish()
	})
	t.Run("a cancel after it was sent", func(t *testing.T) {
		c, _ := startupReady(t, newFakeStartup(t), nil)
		c.send(`{"type":"startup_change","request_id":"x","snapshot":"S1","row":"rt1","action":"remove","dry_run":false}`)
		call := nextCall(t, c, "startup_change").str("call")
		c.send(`{"type":"cancel","request_id":"k","target":"x"}`)
		nextCall(t, c, "cancel")
		c.sendRelay(map[string]any{"type": "root_reply", "request_id": "r", "call": call, "reply": json.RawMessage(`{"type":"error","code":"cancelled","message":"x"}`)})
		var done event
		for done == nil {
			if e := c.next(); e.str("type") == "startup_done" {
				done = e
			}
		}
		if done["state"] != "failed" || done["refresh"] != true {
			t.Errorf("%v", done)
		}
		c.finish()
	})
	t.Run("confirm mismatch", func(t *testing.T) {
		c, _ := startupReady(t, newFakeStartup(t), nil)
		c.send(`{"type":"startup_change","request_id":"x","snapshot":"S1","row":"rt1","action":"remove","dry_run":false}`)
		call := nextCall(t, c, "startup_change").str("call")
		c.sendRelay(map[string]any{"type": "root_reply", "request_id": "r", "call": call, "reply": json.RawMessage(`{"type":"error","code":"confirm-mismatch","message":"x"}`)})
		c.expectError("x", "confirm-mismatch")
		// The row was not used: the next change is sent.
		c.send(`{"type":"startup_change","request_id":"y","snapshot":"S1","row":"rt1","action":"remove","dry_run":false}`)
		nextCall(t, c, "startup_change")
		c.finish()
	})
	t.Run("a list that is too old", func(t *testing.T) {
		f := newFakeStartup(t)
		c, s := startupReady(t, f, nil)
		s.now = func() time.Time { return startupT0.Add(16 * time.Minute) }
		c.send(`{"type":"startup_change","request_id":"x","snapshot":"S1","row":"rt1","action":"remove","dry_run":true}`)
		c.next()
		// Not a row of serve's any more: nothing goes to the helper.
		c.noMore()
		c.finish()
	})
}

// S6: a cancel while serve waits for the helper's rows answers cancelled, and the
// late reply is dropped.
func TestRelayStartupCancelledWhileWaiting(t *testing.T) {
	f := newFakeStartup(t)
	s := testServer(f.fakeEngine)
	s.eng = f
	c := start(t, s)
	c.hello()
	c.send(`{"type":"helper_state","request_id":"hs","state":"ready","build":"1"}`)
	c.next()
	c.send(`{"type":"startup","request_id":"s"}`)
	call := nextCall(t, c, "startup").str("call")
	c.send(`{"type":"cancel","request_id":"k","target":"s"}`)
	nextCall(t, c, "cancel")
	c.expectError("s", "cancelled")
	c.sendRelay(map[string]any{"type": "root_reply", "request_id": "late", "call": call, "reply": json.RawMessage(startupRowsOne(`{"id":"d1"}`))})
	c.expectError("late", "unknown-call")
	c.finish()
}

// The whole 2 minute limit applies to the read too: no answer is a note.
func TestRelayStartupReadLimit(t *testing.T) {
	f := newFakeStartup(t)
	s := testServer(f.fakeEngine)
	s.eng = f
	s.relay.changeWait = 50 * time.Millisecond
	c := start(t, s)
	c.hello()
	c.send(`{"type":"helper_state","request_id":"hs","state":"ready","build":"1"}`)
	c.next()
	c.send(`{"type":"startup","request_id":"s"}`)
	nextCall(t, c, "startup")
	ev := c.until("startup")
	if n := last2(ev)["notes"].(map[string]any); n["root_reason"] != "no-answer" {
		t.Errorf("notes %v", n)
	}
	c.finish()
}

func last2(evs []event) event { return evs[len(evs)-1] }
