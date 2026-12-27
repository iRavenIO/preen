package serve

import (
	"testing"
	"time"
)

func TestAgentWatchLookingPace(t *testing.T) {
	for _, c := range []struct {
		looked, owed bool
		since, quiet time.Duration
		due          bool
	}{
		// Looked at: a change is told at once, else once a minute.
		{true, true, 2 * time.Second, 0, true},
		{true, false, 30 * time.Second, 30 * time.Second, false},
		{true, false, time.Minute, 2 * time.Minute, true},
		// Not looked at: after 15 s, and after 60 s once all is quiet.
		{false, true, 14 * time.Second, 0, false},
		{false, true, 15 * time.Second, 0, true},
		{false, true, 30 * time.Second, time.Minute, false},
		{false, true, time.Minute, time.Minute, true},
		{false, false, 30 * time.Second, 0, false},
	} {
		if got := alActivityDue(c.looked, c.owed, c.since, c.quiet); got != c.due {
			t.Errorf("looked %v owed %v since %v quiet %v: %v", c.looked, c.owed, c.since, c.quiet, got)
		}
	}
}

func TestAgentWatchLookingRunsOut(t *testing.T) {
	e := alServer(t)
	defer e.done()
	e.s.alMu.Lock()
	e.s.alLookUntil = time.Time{}
	e.s.alMu.Unlock()
	if e.s.alLooked() {
		t.Fatal("looked at before a window said so")
	}
	ev := e.ask(`{"type":"agent_watch_looking","request_id":"l","looking":true}`)
	if ev["type"] != "agent_watch_looking" || ev["looking"] != true || !e.s.alLooked() {
		t.Fatalf("%v", ev)
	}
	e.k.add(alLookFor)
	if e.s.alLooked() {
		t.Error("the yes did not run out")
	}
	e.ask(`{"type":"agent_watch_looking","request_id":"m","looking":true}`)
	if ev = e.ask(`{"type":"agent_watch_looking","request_id":"n","looking":false}`); e.s.alLooked() {
		t.Errorf("still looked at: %v", ev)
	}
	if ev = e.ask(`{"type":"agent_watch_looking","request_id":"o"}`); ev["type"] != "error" {
		t.Errorf("without looking: %v", ev)
	}
}
