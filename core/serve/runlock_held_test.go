//go:build preentest

package serve

import (
	"context"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/runlock"
)

// heldFake and heldStartup are engines whose lock an update holds.
type heldFake struct{ *fakeEngine }

func (heldFake) Hold(bool) (func(), error) { return nil, runlock.ErrHeld }

type heldStartup struct{ *fakeStartup }

func (heldStartup) Hold(bool) (func(), error) { return nil, runlock.ErrHeld }

// freedEngine holds the lock for the first two asks.
type freedEngine struct {
	*fakeEngine
	asked int
}

func (f *freedEngine) Hold(bool) (func(), error) {
	if f.asked++; f.asked <= 2 {
		return nil, runlock.ErrHeld
	}
	return func() {}, nil
}

func TestNoRootStartupChangeDuringAnUpdate(t *testing.T) {
	f := newFakeStartup(t)
	c, _ := startupReady(t, f, heldStartup{f})
	c.send(`{"type":"startup_change","request_id":"x","snapshot":"S1","row":"rt1","action":"remove","dry_run":false}`)
	if e := c.next(); e["type"] != "error" || e["code"] != codeBusy {
		t.Fatalf("%v", e)
	}
}

func TestNoAgentHoldDuringAnUpdate(t *testing.T) {
	e, p := alHoldServer(t)
	defer e.done()
	files, plan := holdList(e)
	e.s.eng = heldFake{e.s.eng.(*fakeEngine)}
	ev := e.ask(holdLine(plan, files["run.sh"]["id"].(string), true))
	if ev["type"] != "error" || ev["code"] != codeBusy || !exists(p) {
		t.Fatalf("%v", ev)
	}
}

func TestUpdateWaitsForTheLock(t *testing.T) {
	was := lockWait
	lockWait = time.Millisecond
	defer func() { lockWait = was }()
	f := &freedEngine{fakeEngine: &fakeEngine{}}
	s := testServer(f.fakeEngine)
	s.eng = f
	unlock, err := s.waitLock(context.Background(), "u", "item")
	if err != nil || f.asked != 3 {
		t.Fatal(err, f.asked)
	}
	unlock()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	s.eng = heldFake{f.fakeEngine}
	if _, err := s.waitLock(ctx, "u", "item"); err == nil {
		t.Fatal("did not stop with the cancel")
	}
}
