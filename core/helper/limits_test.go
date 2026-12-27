//go:build preentest

package helper

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/plan"
	"github.com/iRavenIO/preen/core/records"
	"github.com/iRavenIO/preen/core/root"
	"github.com/iRavenIO/preen/core/scanner"
)

// btm_reset takes dry_run and nothing else: no verb, path, argument or
// command can be sent, and dry_run is required.
func TestBTMResetTakesNoArguments(t *testing.T) {
	if _, e := Decode([]byte(`{"op":"btm_reset","dry_run":false}`)); e != nil {
		t.Fatalf("plain request refused: %v", e)
	}
	for _, raw := range []string{
		`{"op":"btm_reset"}`,
		`{"op":"btm_reset","dry_run":null}`,
		`{"op":"btm_reset","dry_run":"yes"}`,
		`{"op":"btm_reset","dry_run":false,"action":"clear"}`,
		`{"op":"btm_reset","dry_run":false,"read":"resetlist"}`,
		`{"op":"btm_reset","dry_run":false,"args":["clear"]}`,
		`{"op":"btm_reset","dry_run":false,"command":"/bin/sh"}`,
		`{"op":"btm_reset","dry_run":false,"record":"x"}`,
		`{"op":"btm_reset","dry_run":false,"apps":["a.b.c"]}`,
	} {
		if _, e := Decode([]byte(raw)); e == nil || e.Code != CodeBadRequest {
			t.Errorf("%s: %v", raw, e)
		}
	}
}

func TestBTMResetOutcomesOnTheWire(t *testing.T) {
	cases := []struct {
		res     root.Result
		outcome string
		exit    float64
	}{
		{root.Result{State: root.StateDone, Runs: []records.StartupRun{{Form: "resetbtm", Exit: 0}}}, "done", 0},
		{root.Result{State: root.StateFailed, Reason: root.ReasonOutcomeUnknown, Detail: "sfltool ended with status 3: no",
			Runs: []records.StartupRun{{Form: "resetbtm", Exit: 3}}}, "unknown", 3},
		{root.Result{State: root.StateFailed, Reason: root.ReasonOutcomeUnknown, Detail: "stopped",
			Runs: []records.StartupRun{{Form: "resetbtm", Exit: 0}}}, "unknown", -1},
		{root.Result{State: root.StateFailed, Reason: root.ReasonResetRefused, Detail: "macOS did not allow the reset",
			Runs: []records.StartupRun{{Form: "resetbtm", Exit: 1}}}, "refused", 1},
		{root.Result{State: root.StateRefused, Reason: root.ReasonNeedsRoot, Detail: "not root"}, "failed", -1},
		{root.Result{State: root.StateWould, Steps: []string{"reset"}}, "would_run", -1},
	}
	e := newEnv(t)
	n := 0
	var dry []bool
	e.fe.btm = func(_ context.Context, _ root.Person, d bool) (root.Result, error) {
		dry = append(dry, d)
		r := cases[n].res
		n++
		return r, nil
	}
	e.start()
	c := e.dial(502)
	for i, k := range cases {
		m := e.call(c, fmt.Sprintf(`{"id":"b%d","op":"btm_reset","dry_run":%v}`, i, i == 5))
		wantType(t, m, "btm_reset_done")
		sameKeys(t, "btm_reset_done", m, "id", "type", "dry_run", "outcome", "exit_code", "message")
		if m["outcome"] != k.outcome || m["exit_code"].(float64) != k.exit {
			t.Errorf("case %d: %v", i, m)
		}
	}
	if len(dry) != 6 || dry[0] || !dry[5] {
		t.Errorf("dry runs %v", dry)
	}
}

// Not an administrator, or busy with a run: the engine is never asked.
func TestBTMResetGatedAndBusy(t *testing.T) {
	e := newEnv(t)
	release := make(chan struct{})
	e.fe.scan = func(ctx context.Context, p root.Person, m []string, emit func(scanner.Item)) (ScanOut, error) {
		<-release
		return ScanOut{Session: hex32}, nil
	}
	e.start()
	m := e.call(e.dial(700), `{"op":"btm_reset","dry_run":false}`)
	wantErr(t, m, CodeNotAdmin)
	if e.fe.count("btm_reset") != 0 {
		t.Fatal("asked the engine for a person who is not an administrator")
	}
	c := e.dial(502)
	done := make(chan msg, 1)
	go func() { done <- e.call(c, `{"id":"s","op":"scan","modules":["caches"]}`) }()
	for e.fe.count("scan") == 0 {
		time.Sleep(time.Millisecond)
	}
	m = e.call(e.dial(502), `{"op":"btm_reset","dry_run":false}`)
	wantErr(t, m, CodeBusy)
	close(release)
	<-done
	if e.fe.count("btm_reset") != 0 {
		t.Fatal("asked the engine while busy")
	}
}

func scanN(e *env) {
	n := 0
	e.fe.scan = func(context.Context, root.Person, []string, func(scanner.Item)) (ScanOut, error) {
		n++
		return ScanOut{Session: fmt.Sprintf("%032x", n)}, nil
	}
}

// Every request prunes: an entry past its time is dropped, the engine is told
// to prune, and a dropped plan answers plan-expired, not unknown-plan.
func TestPruneDropsOldEntriesAndExpiredPlansSayExpired(t *testing.T) {
	e := newEnv(t)
	e.start()
	c := e.dial(502)
	m := e.call(c, `{"op":"scan","modules":["caches"]}`)
	wantType(t, m, "scan_done")
	m = e.call(c, fmt.Sprintf(`{"op":"plan","session":%q,"items":[]}`, hex32))
	wantType(t, m, "plan_ready")
	e.clock.advance(plan.ScanTTL + time.Second)
	before := e.fe.prunes
	m = e.call(c, `{"op":"moves"}`)
	if e.fe.prunes != before+1 {
		t.Errorf("the engine was not pruned on a request")
	}
	e.h.mu.Lock()
	left := len(e.h.owned)
	e.h.mu.Unlock()
	if left != 0 {
		t.Errorf("%d entries left after their time", left)
	}
	m = e.call(c, `{"op":"execute","plan":"plan1","dry_run":true}`)
	wantErr(t, m, CodePlanExpired)
	// Another person does not learn of it.
	m = e.call(e.dial(503), `{"op":"execute","plan":"plan1","dry_run":true}`)
	wantErr(t, m, CodeUnknownPlan)
	m = e.call(c, fmt.Sprintf(`{"op":"plan","session":%q,"items":[]}`, hex32))
	wantErr(t, m, CodeUnknownSession)
	if e.fe.count("execute") != 0 {
		t.Error("an expired plan reached the engine")
	}
}

// The prune loop stops when told.
func TestPruneLoopStops(t *testing.T) {
	e := newEnv(t)
	e.start()
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() { e.h.PruneLoop(stop); close(done) }()
	close(stop)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the loop did not stop")
	}
}

// A user id holds at most 32 entries. Over the cap with nothing past its time
// the answer is busy; another user is not affected; once entries are past
// their time, that user's oldest are dropped to make room.
func TestCapPerUser(t *testing.T) {
	e := newEnv(t)
	scanN(e)
	e.start()
	a := e.dial(502)
	for i := 0; i < maxOwnedPerUser; i++ {
		wantType(t, e.call(a, `{"op":"scan","modules":["caches"]}`), "scan_done")
	}
	m := e.call(a, `{"op":"scan","modules":["caches"]}`)
	wantErr(t, m, CodeBusy)
	if !strings.Contains(fmt.Sprint(m["message"]), "Too many open scans. Close one and try again.") {
		t.Errorf("message %v", m["message"])
	}
	scans := e.fe.count("scan")
	// A plan is an entry too.
	m = e.call(a, fmt.Sprintf(`{"op":"plan","session":%q,"items":[]}`, fmt.Sprintf("%032x", 1)))
	wantErr(t, m, CodeBusy)
	if e.fe.count("scan") != scans || e.fe.count("plan") != 0 {
		t.Error("the engine was asked over the cap")
	}
	b := e.dial(503)
	wantType(t, e.call(b, `{"op":"scan","modules":["caches"]}`), "scan_done")
	// Ten of 502's entries get old; the request makes room by dropping them.
	e.h.mu.Lock()
	for i, id := range e.h.order {
		if o := e.h.owned[id]; o.uid == 502 && i < 10 {
			o.made = o.made.Add(-plan.ScanTTL - time.Second)
			e.h.owned[id] = o
		}
	}
	e.h.mu.Unlock()
	if !e.h.room(502) {
		t.Fatal("no room after entries got old")
	}
	e.h.mu.Lock()
	n502 := e.h.countLocked(502)
	n503 := e.h.countLocked(503)
	e.h.mu.Unlock()
	if n502 != maxOwnedPerUser-10 || n503 != 1 {
		t.Errorf("502 holds %d, 503 holds %d", n502, n503)
	}
}

// The reset runs on a context that no cancel and no closed connection can end:
// sfltool is never stopped part way by the window.
func TestBTMResetIsNotCancelledByTheClient(t *testing.T) {
	e := newEnv(t)
	var done <-chan struct{}
	asked := false
	e.fe.btm = func(ctx context.Context, _ root.Person, _ bool) (root.Result, error) {
		asked, done = true, ctx.Done()
		return root.Result{State: root.StateDone, Runs: []records.StartupRun{{Form: "resetbtm"}}}, nil
	}
	e.start()
	m := e.call(e.dial(502), `{"id":"b1","op":"btm_reset","dry_run":false}`)
	wantType(t, m, "btm_reset_done")
	if !asked || done != nil {
		t.Fatalf("the engine got a context that can be cancelled (asked %v)", asked)
	}
}

// A full table refuses a new entry and never pushes out another user's entry
// that can still be used; an entry past its time makes room.
func TestFullTableRefusesInsteadOfEvicting(t *testing.T) {
	e := newEnv(t)
	e.start()
	h := e.h
	n := 0
	for u := uint32(600); len(h.owned) < maxOwned; u++ {
		for i := 0; i < maxOwnedPerUser && len(h.owned) < maxOwned; i++ {
			if !h.own(fmt.Sprintf("%032x", n), ownedID{uid: u}) {
				t.Fatalf("entry %d refused", n)
			}
			n++
		}
	}
	if h.own(fmt.Sprintf("%032x", n), ownedID{uid: 900}) || h.room(900) {
		t.Fatal("a full table took one more entry")
	}
	if len(h.owned) != maxOwned {
		t.Fatalf("the table holds %d", len(h.owned))
	}
	if _, ok := h.owned[fmt.Sprintf("%032x", 0)]; !ok {
		t.Fatal("another user's live entry was pushed out")
	}
	h.mu.Lock()
	first := h.order[0]
	o := h.owned[first]
	o.made = o.made.Add(-plan.ScanTTL - time.Second)
	h.owned[first] = o
	h.mu.Unlock()
	if !h.own(fmt.Sprintf("%032x", n), ownedID{uid: 900}) {
		t.Fatal("an entry past its time did not make room")
	}
	if _, ok := h.owned[first]; ok || len(h.owned) != maxOwned {
		t.Fatalf("the old entry is still there, or the table holds %d", len(h.owned))
	}
}
