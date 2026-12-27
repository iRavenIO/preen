//go:build preentest

package control

import "testing"

func TestLivingListsAndSignalsNothing(t *testing.T) {
	w := newWorld(t)
	p := w.run(three())
	c := w.control()
	got := signals(t, nil)
	list, _, reason, _ := c.Living(ctx, key)
	if reason != "" || len(list) != 3 || list[0].PID != p["claude"] || list[0].Start == 0 {
		t.Fatal(list, reason)
	}
	if s := got(); len(s) != 0 {
		t.Errorf("signals: %v", s)
	}
	if list, _, reason, _ := c.Living(ctx, Key{Agent: key.Agent, Session: "no-such"}); reason == "" || len(list) != 0 {
		t.Error(list, reason)
	}
}
