//go:build preentest

package helper

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// threeServices serves the app, the monitor and the filter side by side.
func threeServices(t *testing.T) (e *env, hub *FilterHub, svc, req, monSvc, monReq string) {
	t.Helper()
	e, _, monSvc, monReq = twoServices(t)
	hub = newFilterHub(t)
	req, err := NetworkRequirement(fakeTeam, e.cfg.Floor.Floor)
	if err != nil {
		t.Fatal(err)
	}
	svc = e.svc + ".network"
	l, err := NewListener(ListenConfig{Service: svc, Requirement: req, Accept: hub})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { l.Serve(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	waitFor(t, "the filter service", func() bool {
		pipeMu.Lock()
		defer pipeMu.Unlock()
		return pipes[svc] != nil
	})
	return e, hub, svc, req, monSvc, monReq
}

func TestNetworkServiceDropsEveryOtherPeer(t *testing.T) {
	e, hub, svc, req, monSvc, monReq := threeServices(t)
	wrongTeam, err := NetworkRequirement("BBBBBBBBBB", e.cfg.Floor.Floor)
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]*Client{
		"the app":            dialAs(t, svc, 0, e.req),
		"the monitor":        dialAs(t, svc, 0, monReq),
		"another team":       dialAs(t, svc, 0, wrongTeam),
		"uid 501":            dialAs(t, svc, 501, req),
		"filter on monitor":  dialAs(t, monSvc, 0, req),
		"filter on the app":  dialAs(t, e.svc, 0, req),
		"another identifier": dialAs(t, svc, 0, strings.Replace(req, FilterBundleID, "com.example.x", 1)),
	} {
		for _, raw := range []string{filterHelloRaw, monHello, `{"op":"hello"}`} {
			var events [][]byte
			_, events, err := c.Call([]byte(raw))
			if !errors.Is(err, ErrDropped) || len(events) != 0 {
				t.Errorf("%s, %s: %s %v", name, raw, events, err)
			}
		}
	}
	if hub.Status().Connected || e.h.Idle().Holding() != 0 {
		t.Errorf("a dropped peer counts: %+v, holding %d", hub.Status(), e.h.Idle().Holding())
	}
}
