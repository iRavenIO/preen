package firewall

import (
	"context"
	"testing"
)

// The network filter learns of the rules here, from every way they change.
func TestOnRulesHearsEveryLoadAndChange(t *testing.T) {
	s, _ := newService(t)
	var got []State
	s.OnRules = func(st State) { got = append(got, st) }
	saveState(t, s, State{Version: 1, Enabled: true})
	ctx := context.Background()
	want := func(name string, n, rules int, on bool) {
		t.Helper()
		if len(got) != n || len(got[n-1].Rules) != rules || got[n-1].Enabled != on {
			t.Fatalf("%s: %+v", name, got)
		}
	}
	if err := s.Start(ctx); err != nil {
		t.Fatal(err)
	}
	want("start", 1, 0, true)
	if _, err := s.Add(ctx, blockIP("1.2.3.4")); err != nil {
		t.Fatal(err)
	}
	want("add", 2, 1, true)
	if _, err := s.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	want("refresh with no change", 2, 1, true)
	// Saved beside the service, as the command line does.
	saveState(t, s, State{Version: 1})
	if _, err := s.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	want("a file changed beside", 3, 0, false)
}
