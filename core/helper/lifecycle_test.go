//go:build preentest

package helper

import (
	"context"
	"testing"
	"time"

	"gitlab.com/koushamad/preen/core/engine"
	"gitlab.com/koushamad/preen/core/executor"
	"gitlab.com/koushamad/preen/core/root"
	"gitlab.com/koushamad/preen/core/scanner"
)

// Review point 1. A peer holds the helper only from its first message that
// reaches the handler. One that connects and sends nothing, and one that fails
// the requirement (its messages are dropped), hold nothing, so they cannot keep
// the helper alive. Mutation caught: the connection object (and its count) is
// made when the peer connects.
func TestAPeerThatSendsNothingHoldsNothing(t *testing.T) {
	e := newEnv(t)
	e.start()
	silent := e.dial(502)
	_ = silent
	bad, err := Dial(e.svc, PeerSpec{UID: 502, Meets: "anchor apple"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(bad.Close)
	if _, _, err := bad.Call([]byte(`{"op":"hello"}`)); err == nil {
		t.Error("a peer that fails the requirement was answered")
	}
	if n := e.h.Idle().Holding(); n != 0 {
		t.Errorf("%d things hold the helper", n)
	}
	e.clock.advance(IdleTime + time.Second)
	if !e.h.Idle().Expired() {
		t.Error("not idle with a silent peer and a failing one")
	}
	if e.fe.total() != 0 {
		t.Error("the engine was called")
	}
	// The first accepted message makes the peer hold it.
	wantType(t, e.call(silent, `{"op":"hello"}`), "hello")
	if n := e.h.Idle().Holding(); n != 1 {
		t.Errorf("holding %d after a message", n)
	}
	silent.Close()
	if n := e.h.Idle().Holding(); n != 0 {
		t.Errorf("holding %d after the peer went", n)
	}
}

// Review point 2: exit is busy while a job goes on, from any connection.
func TestExitIsBusyWhileAJobGoesOn(t *testing.T) {
	e := newEnv(t)
	release := make(chan struct{})
	e.fe.scan = func(ctx context.Context, p root.Person, m []string, emit func(scanner.Item)) (ScanOut, error) {
		select {
		case <-release:
		case <-ctx.Done():
		}
		return ScanOut{Session: hex32}, ctx.Err()
	}
	e.start()
	a, b := e.dial(502), e.dial(503)
	scan := a.Go([]byte(`{"op":"scan","modules":["cleanup"]}`))
	waitFor(t, "the scan", func() bool { return e.fe.count("scan") == 1 })
	wantErr(t, e.call(b, `{"op":"exit"}`), CodeBusy)
	wantErr(t, e.call(a, `{"op":"exit"}`), CodeBusy)
	select {
	case <-e.h.ExitRequested():
		t.Fatal("exit was honoured during a scan")
	default:
	}
	close(release)
	scan.Wait()
	wantType(t, e.call(b, `{"op":"exit"}`), "ok")
	select {
	case <-e.h.ExitRequested():
	case <-time.After(time.Second):
		t.Fatal("exit after the scan was not honoured")
	}
}

// Review point 3. TryClose refuses new jobs while it looks, and gives way when
// something holds the helper; Shutdown cancels the job and waits for it to end.
func TestTryCloseAndShutdown(t *testing.T) {
	e := newEnv(t)
	e.start()
	c := e.dial(502)
	wantType(t, e.call(c, `{"op":"hello"}`), "hello")
	if e.h.TryClose() {
		t.Error("TryClose with a connection that holds the helper")
	}
	// It gave the closing flag back: a job is taken.
	wantType(t, e.call(c, `{"op":"scan","modules":["cleanup"]}`), "scan_done")
	c.Close()
	if !e.h.TryClose() {
		t.Fatal("TryClose with nothing holding the helper")
	}
	// After a successful TryClose no job starts.
	c2 := e.dial(502)
	wantErr(t, e.call(c2, `{"op":"scan","modules":["cleanup"]}`), CodeBusy)
	wantErr(t, e.call(c2, `{"op":"free"}`), CodeBusy)
	if e.fe.count("scan") != 1 || e.fe.count("free") != 0 {
		t.Errorf("a job was started while closing: %v", e.fe.calls)
	}
}

func TestShutdownCancelsTheJobAndWaitsForIt(t *testing.T) {
	e := newEnv(t)
	started := make(chan struct{})
	endRun := make(chan struct{})
	e.fe.execute = func(ctx context.Context, p root.Person, id string, dry bool, digest string, emit func(executor.Result)) (engine.RootRun, error) {
		close(started)
		<-ctx.Done() // the run is cancelled ...
		<-endRun     // ... and ends the item it is on
		return engine.RootRun{}, nil
	}
	e.start()
	c := e.dial(502)
	wantType(t, e.call(c, `{"op":"scan","modules":["cleanup"]}`), "scan_done")
	wantType(t, e.call(c, `{"op":"plan","session":"`+hex32+`","items":["x"]}`), "plan_ready")
	run := c.Go([]byte(`{"op":"execute","plan":"plan1","dry_run":false,"confirm":"digest1"}`))
	<-started
	done := make(chan bool, 1)
	go func() { done <- e.h.Shutdown(5 * time.Second) }()
	select {
	case <-done:
		t.Fatal("Shutdown returned before the job ended")
	case <-time.After(30 * time.Millisecond):
	}
	// No new job while it waits.
	wantErr(t, e.call(e.dial(502), `{"op":"free"}`), CodeBusy)
	close(endRun)
	if ok := <-done; !ok {
		t.Error("Shutdown did not see the job end")
	}
	run.Wait()
}

func TestShutdownGivesUpAfterItsTime(t *testing.T) {
	e := newEnv(t)
	hold := make(chan struct{})
	started := make(chan struct{})
	e.fe.scan = func(ctx context.Context, p root.Person, m []string, emit func(scanner.Item)) (ScanOut, error) {
		close(started)
		<-hold
		return ScanOut{Session: hex32}, nil
	}
	e.start()
	c := e.dial(502)
	t.Cleanup(func() { close(hold) }) // runs before the client's Close
	c.Go([]byte(`{"op":"scan","modules":["cleanup"]}`))
	<-started
	if e.h.Shutdown(20 * time.Millisecond) {
		t.Error("Shutdown said the job ended")
	}
}

// scan_done counts what can be chosen, as the group events do: an item that is
// blocked for its owner or by the lists is sent as an item and left out of the
// totals.
func TestScanDoneTotalsLeaveOutBlockedItems(t *testing.T) {
	e := newEnv(t)
	e.fe.scan = func(ctx context.Context, p root.Person, m []string, emit func(scanner.Item)) (ScanOut, error) {
		a, b, c := item(hex32, "a"), item(hex32, "b"), item(hex32, "c")
		b.Blocked, b.BlockedBy, b.SizeOnDisk = scanner.BlockedOwnerUnexpected, "user 240", 320
		c.Blocked, c.SizeOnDisk = scanner.BlockedNotAllowed, 7
		emit(a)
		emit(b)
		emit(c)
		return ScanOut{Session: hex32, Groups: []scanner.GroupSummary{{ID: "g", Items: 1, Size: 10, Cannot: 2, CannotSize: 327}}}, nil
	}
	e.start()
	raw, events, err := e.dial(502).Call([]byte(`{"op":"scan","modules":["cleanup"]}`))
	if err != nil {
		t.Fatal(err)
	}
	done := parse(t, raw)
	if done["items"].(float64) != 1 || done["bytes"].(float64) != 10 {
		t.Errorf("scan_done %v", done)
	}
	n := 0
	for _, ev := range events {
		if m := parse(t, ev); m["type"] == "item" {
			n++
		} else if m["type"] == "group" && (m["items"].(float64) != 1 || m["size"].(float64) != 10) {
			t.Errorf("group %v", m)
		}
	}
	if n != 3 {
		t.Errorf("%d item events, want all 3 listed", n)
	}
}
