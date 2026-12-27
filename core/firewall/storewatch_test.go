package firewall

import (
	"context"
	"net/netip"
	"os"
	"strings"
	"testing"
)

func storeRule(v string) Rule {
	return Rule{ID: NewID(), Action: Block, Kind: KindIP, Value: v, Direction: Out}
}

// startedOn is a service that started with the firewall on and one rule.
func startedOn(t *testing.T) (*Service, *svcRunner) {
	t.Helper()
	s, r := newService(t)
	saveState(t, s, State{Version: 1, Enabled: true, Rules: []Rule{storeRule("203.0.113.7")}})
	if err := s.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	return s, r
}

func outTable(t *testing.T, s *Service) string {
	t.Helper()
	b, err := os.ReadFile(s.PF.Dir + "/" + TableOut + tableExt)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// A rule file saved beside the helper (by the command line) is seen at the
// next tick from its size or modification time, and applied.
func TestHelperAppliesAChangedRuleStoreAtItsTick(t *testing.T) {
	s, _ := startedOn(t)
	ctx := context.Background()
	if applied, err := s.Refresh(ctx); applied || err != nil {
		t.Fatalf("nothing changed: %v %v", applied, err)
	}
	saveState(t, s, State{Version: 1, Enabled: true, Rules: []Rule{storeRule("203.0.113.7"), storeRule("203.0.113.99")}})
	applied, err := s.Refresh(ctx)
	if !applied || err != nil || !strings.Contains(outTable(t, s), "203.0.113.99") {
		t.Fatalf("applied %v err %v table %q", applied, err, outTable(t, s))
	}
	// The modification time alone is a change too: the same size, a new time.
	st, _ := Load(s.Path)
	st.Rules[1].Value = "203.0.113.98"
	saveState(t, s, st)
	if applied, err := s.Refresh(ctx); !applied || err != nil || !strings.Contains(outTable(t, s), "203.0.113.98") {
		t.Fatalf("same size: applied %v err %v", applied, err)
	}
}

// A file damaged under a running helper keeps the rules in force, applies
// nothing, and the view says so until the file is written anew.
func TestHelperKeepsRulesWhenTheChangedStoreIsUnreadable(t *testing.T) {
	s, r := startedOn(t)
	ctx := context.Background()
	before, calls := outTable(t, s), len(r.keys())
	good, err := os.ReadFile(s.Path)
	if err != nil {
		t.Fatal(err)
	}
	// Half of the file, as a write in progress would leave it.
	if err := os.WriteFile(s.Path, good[:len(good)/2], 0o600); err != nil {
		t.Fatal(err)
	}
	if applied, err := s.Refresh(ctx); applied || err != nil {
		t.Fatalf("applied %v err %v", applied, err)
	}
	if len(r.keys()) != calls || outTable(t, s) != before {
		t.Fatalf("a half-read store was applied: %v", r.keys()[calls:])
	}
	v, err := s.View()
	if err != nil || !v.State.Enabled || len(v.State.Rules) != 1 || !strings.Contains(v.ApplyError, TextStoreUnreadable) {
		t.Fatalf("view of an unreadable file: %+v %v", v, err)
	}
	if _, ok := s.Blocked(netip.MustParseAddr("203.0.113.7"), 443, "tcp", "out"); !ok {
		t.Fatal("the rules in force were dropped")
	}
	// The next tick writes the file anew and the text goes.
	if _, err := s.Refresh(ctx); err != nil || strings.Contains(s.applyError(), TextStoreUnreadable) {
		t.Fatalf("after the repair: %v %q", err, s.applyError())
	}
	if b, _ := os.ReadFile(s.Path); string(b) != string(good) {
		t.Fatalf("repaired file %q", b)
	}
}

// With the same size and modification time the file is not read again: the
// check is one stat.
func TestUnchangedRuleStoreIsNotReloaded(t *testing.T) {
	s, r := startedOn(t)
	ctx := context.Background()
	fi, err := os.Stat(s.Path)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(s.Path)
	swapped := strings.Replace(string(b), "203.0.113.7", "203.0.113.8", 1)
	if len(swapped) != len(b) || swapped == string(b) {
		t.Fatal("the swap changed the size")
	}
	if err := os.WriteFile(s.Path, []byte(swapped), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(s.Path, fi.ModTime(), fi.ModTime()); err != nil {
		t.Fatal(err)
	}
	calls := len(r.keys())
	for i := 0; i < 3; i++ {
		if applied, err := s.Refresh(ctx); applied || err != nil {
			t.Fatalf("round %d: %v %v", i, applied, err)
		}
	}
	if len(r.keys()) != calls || !strings.Contains(outTable(t, s), "203.0.113.7") {
		t.Fatal("an unchanged stamp caused a reload")
	}
}
