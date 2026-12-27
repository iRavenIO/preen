//go:build preentest

package serve

// The processes are invented and the helper is played by the test. Nothing is
// signalled and no helper is talked to.

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/agentlog/control"
	"github.com/iRavenIO/preen/core/procs"
)

// fakeCutHelper answers the root_call of the cut ops.
type fakeCutHelper struct {
	t      *testing.T
	e      *alEnv
	filter bool
	// fail answers each call with this code; refused is in net_cut_done.
	fail    string
	refused int
	cuts    []map[string]any
	calls   []string
	procs   int
	held    int
	// busyFrom answers busy from this net_cut on, 0 for never.
	busyFrom, netCut int
}

func newCutHelper(t *testing.T, e *alEnv) *fakeCutHelper {
	t.Helper()
	e.c.send(`{"type":"helper_state","request_id":"hs","state":"ready","build":"1"}`)
	for e.c.next()["request_id"] != "hs" {
	}
	return &fakeCutHelper{t: t, e: e, filter: true}
}

func (h *fakeCutHelper) answer(call event) {
	h.t.Helper()
	op := call.str("op")
	h.calls = append(h.calls, op)
	m := map[string]any{"type": "root_reply", "request_id": "rr", "call": call.str("call")}
	var reply any
	label, _ := call["label"].(map[string]any)
	switch {
	case h.fail != "":
		m["error"] = h.fail
	case op == "net_cut" && h.counted() && h.busyFrom > 0 && h.netCut >= h.busyFrom:
		m["error"] = "busy"
	case op == "net_cut":
		list, _ := call["procs"].([]any)
		h.procs = len(list)
		h.held = len(list) - h.refused
		if h.held > 0 {
			h.cuts = []map[string]any{{"agent": label["agent"], "session": label["session"], "since": 100, "processes": h.held}}
		}
		reply = map[string]any{"type": "net_cut_done", "processes": h.held, "refused": h.refused}
	case op == "net_uncut":
		h.cuts = nil
		reply = map[string]any{"type": "ok"}
	default:
		reply = map[string]any{"type": "net_cuts", "filter": h.filter, "cuts": append([]map[string]any{}, h.cuts...)}
	}
	if reply != nil {
		raw, _ := json.Marshal(reply)
		m["reply"] = json.RawMessage(raw)
	}
	h.e.c.sendRelay(m)
}

func (h *fakeCutHelper) counted() bool {
	h.netCut++
	return true
}

// ask sends a request and answers the calls until its last event.
func (h *fakeCutHelper) ask(typ, extra string) (event, []event) {
	h.t.Helper()
	h.e.c.send(`{"type":"` + typ + `","request_id":"q"` + extra + `}`)
	var other []event
	for {
		ev := h.e.c.next()
		switch {
		case ev.str("type") == "root_call":
			h.answer(ev)
		case ev["request_id"] == "q" && ev["more"] != true:
			return ev, other
		default:
			other = append(other, ev)
		}
	}
}

const cutKeyFields = `,"agent":"Claude Code","session":"s1"`

func TestAgentLogCutAndUncut(t *testing.T) {
	e := alRunning(t, alAgentProc, alChild)
	e.freezable()
	h := newCutHelper(t, e)
	control := func() map[string]any {
		ev, _ := h.ask("agentlog_session", cutKeyFields)
		c, _ := ev["control"].(map[string]any)
		return c
	}
	if c := control(); c["cut"] != true || c["is_cut"] != false {
		t.Fatal(c)
	}
	e.s.alMu.Lock()
	e.s.alWatchID, e.s.alCutsKnown.told = "w", "[]"
	e.s.alMu.Unlock()
	r, other := h.ask("agentlog_cut", cutKeyFields)
	if r["type"] != "agentlog_control" || r["action"] != "cut" || r["state"] != "cut" || alCounts(r, "cut") != 2 || h.procs != 2 {
		t.Fatal(r)
	}
	if len(other) != 1 || other[0]["cut"] != true || other[0]["request_id"] != "w" {
		t.Errorf("events %v", other)
	}
	if c := control(); c["cut"] != false || c["is_cut"] != true {
		t.Error(c)
	}
	list, _ := h.ask("agentlog_cuts", "")
	l := alList(list, "cuts")
	if list["available"] != true || len(l) != 1 || l[0]["programs"] != float64(2) || l[0]["project"] != "/work/demo" || l[0]["since"] != "1970-01-01T00:01:40Z" {
		t.Fatal(list)
	}
	r, other = h.ask("agentlog_uncut", cutKeyFields)
	if r["action"] != "uncut" || r["state"] != "uncut" || len(other) != 1 {
		t.Fatal(r, other)
	}
	e.done()
}

func TestAgentLogCutReasons(t *testing.T) {
	want := func(h *fakeCutHelper, typ, extra, state, reason string) {
		t.Helper()
		r, _ := h.ask(typ, extra)
		if r["state"] != state || r.str("reason") != reason {
			t.Errorf("%s: %v, want %s %s", typ, r, state, reason)
		}
	}
	e := alRunning(t, alAgentProc, alChild)
	e.freezable()
	// Before the app says there is a helper.
	e.c.send(`{"type":"agentlog_cuts","request_id":"n"}`)
	if ev := e.c.next(); ev["available"] != false || ev["reason"] != "no_helper" {
		t.Error(ev)
	}
	h := newCutHelper(t, e)
	want(h, "agentlog_cut", `,"agent":"Claude Code","session":"nothing"`, "refused", "unknown")
	h.refused = 1
	want(h, "agentlog_cut", cutKeyFields, "partly", "")
	h.refused = 2
	want(h, "agentlog_cut", cutKeyFields, "refused", "not_running")
	for code, reason := range map[string]string{"no-filter": "no_filter", "busy": "busy", "too-large": "busy", "bad-request": "no_helper", "no-helper": "no_helper"} {
		h.fail = code
		want(h, "agentlog_cut", cutKeyFields, "refused", reason)
		want(h, "agentlog_uncut", cutKeyFields, "refused", reason)
	}
	h.fail, h.filter = "", false
	if ev, _ := h.ask("agentlog_cuts", ""); ev["available"] != false || ev["reason"] != "no_filter" {
		t.Error(ev)
	}

	e = alRunning(t)
	e.freezable()
	want(newCutHelper(t, e), "agentlog_cut", cutKeyFields, "refused", "not_running")

	second := alAgentProc
	second.pid = 200
	e = alRunning(t, alAgentProc, second)
	e.freezable()
	want(newCutHelper(t, e), "agentlog_cut", cutKeyFields, "refused", "shared")

	e = alRunning(t, alAgentProc)
	e.freezable()
	h = newCutHelper(t, e)
	h.ask("agentlog_set", `,"on":false,"keep":"everything"`)
	want(h, "agentlog_cut", cutKeyFields, "refused", "off")
}

func TestAgentLogCutIsSentAgain(t *testing.T) {
	e := alRunning(t, alAgentProc, alChild)
	e.freezable()
	h := newCutHelper(t, e)
	h.ask("agentlog_cut", cutKeyFields)
	st, _, err := e.s.agentLog(nil)
	if err != nil {
		t.Fatal(err)
	}
	// resend runs one look and answers its calls.
	resend := func() []string {
		h.calls = nil
		done := make(chan struct{})
		go func() { defer close(done); e.s.alResend(context.Background(), st, "w") }()
		for {
			select {
			case <-done:
				return h.calls
			case <-time.After(10 * time.Millisecond):
				for _, ev := range e.queued() {
					if ev.str("type") == "root_call" {
						h.answer(ev)
					}
				}
			}
		}
	}
	if got := resend(); len(got) != 1 {
		t.Fatal("nothing changed, and", got)
	}
	// A program that the helper was not given.
	e.s.alMu.Lock()
	for _, sent := range e.s.alCutsKnown.sent {
		for m := range sent {
			if len(sent) > 1 {
				delete(sent, m)
			}
		}
	}
	e.s.alMu.Unlock()
	if got := resend(); len(got) != 3 || got[2] != "net_cut" || h.procs != 2 {
		t.Fatal(got)
	}
	// Taken back while the programs are looked for: not cut again.
	e.s.alMu.Lock()
	for k := range e.s.alCutsKnown.sent {
		e.s.alCutsKnown.sent[k] = map[control.Member]bool{}
	}
	e.s.alMu.Unlock()
	table := e.s.alReads.Table
	e.s.alReads.Table = func() ([]procs.Row, error) {
		h.cuts = nil
		return table()
	}
	if got := resend(); slices.Contains(got, "net_cut") {
		t.Fatal("cut again:", got)
	}
	e.s.alReads.Table = table
	// Taken back elsewhere: forgotten, not cut again.
	h.cuts = nil
	if got := resend(); len(got) != 1 || len(e.s.alCutsKnown.sent) != 0 {
		t.Fatal(got)
	}
}

func TestAgentLogCutLooksNotTooOften(t *testing.T) {
	e := alRunning(t, alAgentProc)
	e.freezable()
	h := newCutHelper(t, e)
	st, _, err := e.s.agentLog(nil)
	if err != nil {
		t.Fatal(err)
	}
	old := alCutEvery
	alCutEvery = time.Hour
	defer func() { alCutEvery = old }()
	h.cuts = []map[string]any{{"agent": "Claude Code", "session": "gone", "since": 1, "processes": 1}}
	h.filter = false
	for range 3 {
		e.s.alKeepCuts(context.Background(), st, "w")
	}
	ev := e.c.next()
	if ev.str("type") != "root_call" {
		t.Fatal(ev)
	}
	h.answer(ev)
	time.Sleep(50 * time.Millisecond)
	e.s.alKeepCuts(context.Background(), st, "w")
	time.Sleep(50 * time.Millisecond)
	for _, ev := range e.queued() {
		if ev.str("type") == "root_call" {
			t.Fatal("asked again:", ev)
		}
	}
}

// The first part of a cut is taken and the second is not: the watch sends the
// rest.
func TestAgentLogCutThatFailedHalfWayIsKeptUp(t *testing.T) {
	was := cutChunk
	cutChunk = 1
	defer func() { cutChunk = was }()
	e := alRunning(t, alAgentProc, alChild)
	e.freezable()
	h := newCutHelper(t, e)
	h.busyFrom = 2
	if r, _ := h.ask("agentlog_cut", cutKeyFields); r["state"] != "partly" {
		t.Fatal(r)
	}
	st, _, err := e.s.agentLog(nil)
	if err != nil {
		t.Fatal(err)
	}
	h.busyFrom, h.calls = 0, nil
	done := make(chan struct{})
	go func() { defer close(done); e.s.alResend(context.Background(), st, "w") }()
	for waiting := true; waiting; {
		select {
		case <-done:
			waiting = false
		case <-time.After(10 * time.Millisecond):
			for _, ev := range e.queued() {
				if ev.str("type") == "root_call" {
					h.answer(ev)
				}
			}
		}
	}
	if !slices.Contains(h.calls, "net_cut") {
		t.Fatal("the rest was not sent:", h.calls)
	}
}
