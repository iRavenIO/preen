package serve

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/engine"
	"github.com/iRavenIO/preen/core/memory"
)

func TestHelloOffersMemory(t *testing.T) {
	c := start(t, testServer(&fakeEngine{store: openStore(t)}))
	c.send(`{"type":"hello","request_id":"1","protocol":1}`)
	e := c.next()
	caps, _ := e["capabilities"].([]any)
	if e.str("type") != "hello" || len(caps) != 26 || caps[0] != "memory" || caps[1] != "startup" || caps[2] != "delete-permanently" || caps[3] != "root-helper" || caps[4] != "startup-root" || caps[5] != "uninstall-root" || caps[6] != "vitals" || caps[7] != "protect" || caps[8] != "protect-file" || caps[9] != "protect-root" || caps[10] != "protect-root-file" || caps[11] != "agents" || caps[12] != "agents-access" || caps[13] != "agentlog" || caps[14] != "wifi-networks" || caps[15] != "maintenance" || caps[16] != "extensions-list" || caps[17] != "updates-check" || caps[18] != "update-install" || caps[19] != "protect-check" || caps[20] != "self-update" || caps[21] != "firewall" || caps[22] != "firewall-lists" || caps[23] != "network" || caps[24] != "network-history" || caps[25] != "geo-places" {
		t.Errorf("hello = %v", e)
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func memorySnap() *memory.Snapshot {
	return &memory.Snapshot{
		ID: "abc123", Taken: time.Date(2026, 11, 14, 9, 30, 0, 0, time.UTC), Unread: 7,
		Stats: memory.Stats{Installed: 16, Used: 9, Free: 1, Pressure: memory.PressureNormal, PageSize: 16384},
		Rows: []memory.Row{{
			Key: "/Applications/A.app", Name: "A", BundleID: "org.a", BundlePath: "/Applications/A.app",
			PIDs: []memory.ProcRef{{PID: 5}, {PID: 6}}, Footprint: 1000, Share: 0.5, Quittable: true,
		}, {Key: "pid:9", Name: "lone", PIDs: []memory.ProcRef{{PID: 9}}, WhyNot: memory.WhyNotApp}},
	}
}

func TestMemoryRequestAnswersWithTheSnapshot(t *testing.T) {
	c := start(t, testServer(&fakeEngine{store: openStore(t), memSnap: func(context.Context) (*memory.Snapshot, error) { return memorySnap(), nil }}))
	c.hello()
	c.send(`{"type":"memory","request_id":"m"}`)
	e := c.next()
	rows, _ := e["rows"].([]any)
	st, _ := e["stats"].(map[string]any)
	if e.str("type") != "memory" || e.str("request_id") != "m" || e.str("snapshot") != "abc123" || e.str("taken") != "2026-11-14T09:30:00Z" ||
		e["unread"] != float64(7) || len(rows) != 2 || st["used"] != float64(9) || st["pressure"] != "normal" {
		t.Fatalf("event = %v", e)
	}
	r0 := rows[0].(map[string]any)
	pids, _ := r0["pids"].([]any)
	if r0["id"] != "/Applications/A.app" || r0["quittable"] != true || len(pids) != 2 || pids[1] != float64(6) {
		t.Errorf("row 0 = %v", r0)
	}
	if r1 := rows[1].(map[string]any); r1["why_not"] != "not-an-app" || r1["quittable"] != false {
		t.Errorf("row 1 = %v", r1)
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestMemoryRequestFailure(t *testing.T) {
	c := start(t, testServer(&fakeEngine{store: openStore(t), memSnap: func(context.Context) (*memory.Snapshot, error) { return nil, errors.New("no kernel") }}))
	c.hello()
	c.send(`{"type":"memory","request_id":"m"}`)
	c.expectError("m", "memory-failed")
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

type quitCall struct {
	snap, row string
	force     bool
}

func TestQuitPassesTheNamesAndNeverAPid(t *testing.T) {
	var got []quitCall
	f := &fakeEngine{store: openStore(t), memQuit: func(_ context.Context, snap, row string, force bool) (memory.Result, error) {
		got = append(got, quitCall{snap, row, force})
		return memory.Result{State: memory.StateQuit, Name: "A", BundleID: "org.a", PID: 5, Force: force,
			Before: &memory.Stats{Free: 1}, After: &memory.Stats{Free: 2}}, nil
	}}
	c := start(t, testServer(f))
	c.hello()
	// A pid in the request is not a field of it and is never used.
	c.send(`{"type":"quit","request_id":"q1","snapshot":"s","row":"r","pid":1234}`)
	e := c.next()
	if e.str("type") != "quit_done" || e.str("state") != "quit" || e.str("name") != "A" || e["force"] != false {
		t.Fatalf("event = %v", e)
	}
	if b, _ := e["before"].(map[string]any); b["free"] != float64(1) {
		t.Errorf("before = %v", e["before"])
	}
	if a, _ := e["after"].(map[string]any); a["free"] != float64(2) {
		t.Errorf("after = %v", e["after"])
	}
	if _, has := e["pid"]; has {
		t.Errorf("the answer carries a pid: %v", e)
	}
	c.send(`{"type":"quit","request_id":"q2","snapshot":"s","row":"r","force":true}`)
	c.next()
	if len(got) != 2 || got[0] != (quitCall{"s", "r", false}) || got[1] != (quitCall{"s", "r", true}) {
		t.Errorf("calls = %v", got)
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestQuitNeedsSnapshotAndRow(t *testing.T) {
	called := false
	f := &fakeEngine{store: openStore(t), memQuit: func(context.Context, string, string, bool) (memory.Result, error) {
		called = true
		return memory.Result{}, nil
	}}
	c := start(t, testServer(f))
	c.hello()
	for i, line := range []string{
		`{"type":"quit","request_id":"a"}`,
		`{"type":"quit","request_id":"b","snapshot":"s"}`,
		`{"type":"quit","request_id":"c","row":"r"}`,
		`{"type":"quit","request_id":"d","snapshot":"s","row":"r","force":"yes"}`,
	} {
		c.send(line)
		c.expectError(string(rune('a'+i)), "bad-request")
	}
	if called {
		t.Error("a malformed quit reached the engine")
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestQuitErrorsHaveTheirCodes(t *testing.T) {
	for _, tt := range []struct {
		err  error
		code string
	}{
		{memory.ErrNoSnapshot, "unknown-snapshot"},
		{fmt.Errorf("%w: %q", engine.ErrUnknownRow, "x"), "unknown-row"},
		{errors.New("boom"), "quit-failed"},
	} {
		f := &fakeEngine{store: openStore(t), memQuit: func(context.Context, string, string, bool) (memory.Result, error) {
			return memory.Result{}, tt.err
		}}
		c := start(t, testServer(f))
		c.hello()
		c.send(`{"type":"quit","request_id":"q","snapshot":"s","row":"r"}`)
		c.expectError("q", tt.code)
		if err := c.finish(); err != nil {
			t.Fatal(err)
		}
	}
}

// A refusal of the checks is an answer, not an error.
func TestQuitRefusalIsAnAnswer(t *testing.T) {
	f := &fakeEngine{store: openStore(t), memQuit: func(context.Context, string, string, bool) (memory.Result, error) {
		return memory.Result{State: memory.StateRefused, Reason: memory.ReasonChanged, Detail: "process 5 started at another time", Name: "A"}, nil
	}}
	c := start(t, testServer(f))
	c.hello()
	c.send(`{"type":"quit","request_id":"q","snapshot":"s","row":"r"}`)
	e := c.next()
	if e.str("type") != "quit_done" || e.str("state") != "refused" || e.str("reason") != "changed" || e["before"] != nil {
		t.Errorf("event = %v", e)
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

// A quit whose line could not be written still reports what became of it.
func TestQuitLogFailureStillReportsTheOutcome(t *testing.T) {
	f := &fakeEngine{store: openStore(t), memQuit: func(context.Context, string, string, bool) (memory.Result, error) {
		return memory.Result{State: memory.StateQuit, Name: "A", Detail: "the operations log could not be written: disk full"},
			fmt.Errorf("%w: disk full", memory.ErrLog)
	}}
	c := start(t, testServer(f))
	c.hello()
	c.send(`{"type":"quit","request_id":"q","snapshot":"s","row":"r"}`)
	if e := c.next(); e.str("type") != "quit_done" || e.str("state") != "quit" || e.str("detail") == "" {
		t.Errorf("event = %v", e)
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestFreeRequest(t *testing.T) {
	f := &fakeEngine{store: openStore(t), memFree: func(context.Context) (memory.FreeResult, error) {
		return memory.FreeResult{State: memory.StateRefused, Reason: memory.ReasonNeedsRoot, Exit: -1}, nil
	}}
	c := start(t, testServer(f))
	c.hello()
	c.send(`{"type":"free","request_id":"f"}`)
	e := c.next()
	if e.str("type") != "free_done" || e.str("state") != "refused" || e.str("reason") != "needs-root" || e["exit"] != float64(-1) || e["before"] != nil {
		t.Errorf("event = %v", e)
	}
	f.memFree = func(context.Context) (memory.FreeResult, error) {
		return memory.FreeResult{State: memory.StateDone, Before: &memory.Stats{Free: 1, Cached: 9}, After: &memory.Stats{Free: 5, Cached: 2}}, nil
	}
	c.send(`{"type":"free","request_id":"g"}`)
	e = c.next()
	b, _ := e["before"].(map[string]any)
	a, _ := e["after"].(map[string]any)
	if e.str("state") != "done" || b["cached"] != float64(9) || a["free"] != float64(5) {
		t.Errorf("event = %v", e)
	}
	f.memFree = func(context.Context) (memory.FreeResult, error) { return memory.FreeResult{}, errors.New("boom") }
	c.send(`{"type":"free","request_id":"h"}`)
	c.expectError("h", "free-failed")
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

// The new requests need hello first, like all others.
func TestMemoryRequestsNeedHello(t *testing.T) {
	c := start(t, testServer(&fakeEngine{store: openStore(t)}))
	for _, typ := range []string{"memory", "quit", "free"} {
		c.send(`{"type":"` + typ + `","request_id":"r-` + typ + `"}`)
		c.expectError("r-"+typ, "hello-required")
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

// A quit can be cancelled like any other job.
func TestQuitCancelled(t *testing.T) {
	started := make(chan struct{})
	f := &fakeEngine{store: openStore(t), memQuit: func(ctx context.Context, _, _ string, _ bool) (memory.Result, error) {
		close(started)
		<-ctx.Done()
		return memory.Result{}, ctx.Err()
	}}
	c := start(t, testServer(f))
	c.hello()
	c.send(`{"type":"quit","request_id":"q","snapshot":"s","row":"r"}`)
	<-started
	c.send(`{"type":"cancel","request_id":"x","target":"q"}`)
	c.expectError("q", "cancelled")
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}
