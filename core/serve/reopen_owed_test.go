//go:build preentest

package serve

import (
	"context"
	"testing"
	"time"
)

type owingFake struct {
	*fakeEngine
	release chan struct{}
}

func (f owingFake) OpenOwed(context.Context) []string {
	<-f.release
	return []string{"Tool"}
}

// The opening goes on beside the other requests, and only the first one of an
// engine opens anything.
func TestReopenOwedDoesNotHoldTheOtherRequests(t *testing.T) {
	f := owingFake{fakeEngine: &fakeEngine{store: openStore(t)}, release: make(chan struct{})}
	s := testServer(f.fakeEngine)
	s.eng = f
	c := start(t, s)
	c.hello()
	c.send(`{"type":"reopen_owed","request_id":"a"}`)
	c.send(`{"type":"reopen_owed","request_id":"b"}`)
	// The second one is answered while the first one still opens.
	if e := c.next(); e.str("type") != "reopened" || e.str("request_id") != "b" || len(e["names"].([]any)) != 0 {
		t.Fatal(e)
	}
	close(f.release)
	if e := c.next(); e.str("request_id") != "a" || len(e["names"].([]any)) != 1 {
		t.Fatal(e)
	}
}

// Neither part of a combined run starts beside an update.
func TestNoCombinedRunDuringAnUpdate(t *testing.T) {
	f := heldFake{&fakeEngine{store: openStore(t)}}
	s := testServer(f.fakeEngine)
	s.eng = f
	s.now = func() time.Time { return relayT0 }
	s.storeCombined(&combinedPlan{id: "rp0", expires: relayT0.Add(time.Hour)})
	c := start(t, s)
	c.hello()
	c.send(`{"type":"execute","request_id":"x","plan":"rp0","dry_run":false}`)
	if e := c.next(); e.str("type") != "error" || e.str("code") != codeBusy {
		t.Fatal(e)
	}
}
