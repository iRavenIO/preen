//go:build preentest

package helper

import (
	"context"
	"errors"
	"testing"
)

// twoServices serves the app and the monitor side by side, as the program does.
func twoServices(t *testing.T) (e *env, hub *MonitorHub, svc, req string) {
	t.Helper()
	e = newEnv(t)
	hub = newMonitorHub(t, nil)
	e.start(func(c *Config) { c.Monitor = hub })
	req, err := MonitorRequirement(fakeTeam, e.cfg.Floor.Floor)
	if err != nil {
		t.Fatal(err)
	}
	svc = e.svc + ".monitor"
	l, err := NewListener(ListenConfig{Service: svc, Requirement: req, Accept: hub})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { l.Serve(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	waitFor(t, "the monitor service", func() bool {
		pipeMu.Lock()
		defer pipeMu.Unlock()
		return pipes[svc] != nil
	})
	return e, hub, svc, req
}

func dialAs(t *testing.T, svc string, uid uint32, meets string) *Client {
	t.Helper()
	c, err := Dial(svc, PeerSpec{UID: uid, Meets: meets})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	return c
}

func TestEachServiceDropsThePeerOfTheOther(t *testing.T) {
	e, hub, svc, req := twoServices(t)
	for name, c := range map[string]*Client{
		"the app on the monitor service": dialAs(t, svc, 0, e.req),
		"the monitor on the app service": dialAs(t, e.svc, 0, req),
	} {
		for _, raw := range []string{monHello, `{"op":"hello"}`} {
			if _, _, err := c.Call([]byte(raw)); !errors.Is(err, ErrDropped) {
				t.Errorf("%s, %s: %v", name, raw, err)
			}
		}
	}
	if hub.Status().Connected || e.h.Idle().Holding() != 0 {
		t.Errorf("a dropped peer counts: %v, holding %d", hub.Status(), e.h.Idle().Holding())
	}
}

func TestEachServiceRefusesTheOpsOfTheOther(t *testing.T) {
	e, hub, svc, req := twoServices(t)
	mon := dialAs(t, svc, 0, req)
	app := dialAs(t, e.svc, 502, e.req)
	for _, raw := range []string{`{"op":"hello"}`, `{"op":"exit"}`, `{"op":"monitor_status"}`} {
		wantErr(t, e.call(mon, raw), CodeBadRequest)
	}
	for _, raw := range []string{monHello, `{"op":"monitor_state","state":"on","gaps":0}`} {
		wantErr(t, e.call(app, raw), CodeBadRequest)
	}
	if hub.Status().Connected {
		t.Error("the app's peer became the monitor")
	}
	select {
	case <-e.h.ExitRequested():
		t.Error("the monitor's peer ended the helper")
	default:
	}
}

func TestMonitorServiceAnswersOnlyRoot(t *testing.T) {
	e, hub, svc, req := twoServices(t)
	c := dialAs(t, svc, 501, req)
	if r, _, err := c.Call([]byte(monHello)); !errors.Is(err, ErrDropped) {
		t.Errorf("uid 501 got %s %v", r, err)
	}
	if hub.Status().Connected || e.h.Idle().Holding() != 0 {
		t.Errorf("uid 501 counts: %v, holding %d", hub.Status(), e.h.Idle().Holding())
	}
}

func TestAcceptReturnsAnUntypedNil(t *testing.T) {
	e := newEnv(t)
	e.start()
	for name, a := range map[string]Acceptor{"handler": e.h, "hub": newMonitorHub(t, nil)} {
		if c, err := a.Accept(Peer{UID: 0}); err == nil || c != nil {
			t.Errorf("%s: %#v %v", name, c, err)
		}
	}
}

func TestNewGivesTheHubItsIdle(t *testing.T) {
	e, _, svc, req := twoServices(t)
	c := dialAs(t, svc, 0, req)
	e.call(c, monHello)
	if n := e.h.Idle().Holding(); n != 1 {
		t.Fatalf("a connected monitor holds %d", n)
	}
	c.Close()
	if n := e.h.Idle().Holding(); n != 0 {
		t.Errorf("after it left: %d", n)
	}
}
