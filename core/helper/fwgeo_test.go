//go:build preentest

package helper

import (
	"context"
	"net/netip"
	"strings"
	"testing"

	"gitlab.com/koushamad/preen/core/firewall"
)

func TestFwRuleSetNeedsAdministrator(t *testing.T) {
	e, f := fwEnv(t)
	e.start()
	raw := `{"op":"fw_rule_set","rule_id":"` + fwRuleID + `","on":false}`
	wantErr(t, e.call(e.dial(700), raw), CodeNotAdmin)
	if f.count() != 0 {
		t.Fatalf("the firewall was called: %v", f.calls)
	}
	a := e.dial(502)
	wantType(t, e.call(a, raw), "fw_state")
	if f.count() != 1 || f.calls[0] != "rule "+fwRuleID+" false" {
		t.Fatalf("calls %v", f.calls)
	}
	// Both fields are needed, and no other field is taken.
	for _, bad := range []string{
		`{"op":"fw_rule_set","rule_id":"` + fwRuleID + `"}`,
		`{"op":"fw_rule_set","on":true}`,
		`{"op":"fw_rule_set","id":"x","on":true}`,
		`{"op":"fw_rule_set","rule_id":"","on":true}`,
		`{"op":"fw_rule_set","rule_id":"` + fwRuleID + `","on":"yes"}`,
		`{"op":"fw_rule_set","rule_id":"` + fwRuleID + `","on":true,"list":"malware"}`,
		`{"op":"fw_rule_set","rule_id":"` + fwRuleID + `","on":true,"rule":{}}`,
	} {
		wantErr(t, e.call(a, bad), CodeBadRequest)
	}
	if f.count() != 1 {
		t.Fatalf("calls %v", f.calls)
	}
}

func TestFwRuleSetUnknownID(t *testing.T) {
	e, s, _ := listEnv(t)
	if _, err := s.Add(context.Background(), firewall.Rule{Action: firewall.Block, Kind: firewall.KindIP, Value: "203.0.113.7", Direction: firewall.Out}); err != nil {
		t.Fatal(err)
	}
	c := e.dial(502)
	m := e.call(c, `{"op":"fw_rule_set","rule_id":"`+fwRuleID+`","on":false}`)
	wantErr(t, m, CodeBadRequest)
	if m["message"] != "no such rule" {
		t.Fatalf("%v", m)
	}
	// A known id turns off, and the reply shows it.
	v, _ := s.View()
	m = e.call(c, `{"op":"fw_rule_set","rule_id":"`+v.State.Rules[0].ID+`","on":false}`)
	wantType(t, m, "fw_state")
	r := m["rules"].([]any)[0].(map[string]any)
	if r["off"] != true || r["enforced"] != false {
		t.Fatalf("%v", r)
	}
}

func TestBlockedByGeographyList(t *testing.T) {
	s, _ := realFirewall(t)
	s.Inputs = func() firewall.Inputs {
		return firewall.Inputs{Country: func(cc string) []netip.Prefix {
			if cc == "KP" {
				return []netip.Prefix{netip.MustParsePrefix("175.45.176.0/22")}
			}
			return nil
		}}
	}
	ctx := context.Background()
	if err := s.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Enable(ctx, true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetList(ctx, "geo-kp", true); err != nil {
		t.Fatal(err)
	}
	r := newHistRig(t, nil)
	r.h.SetBlocked(s.Blocked)
	r.set(synRow(50000, "175.45.177.1:443"), synRow(50001, "1.1.1.1:443"))
	r.tick()
	l := r.h.rec.Live(0)
	if len(l.Blocked) != 1 {
		t.Fatalf("blocked %+v", l.Blocked)
	}
	if x := l.Blocked[0]; x.BlockedList != "geo-kp" || x.BlockedRule != "" || x.BlockedBy != "North Korea (geo-kp)" {
		t.Fatalf("%+v", x)
	}
	// The reply names the list, its country, and the place it blocks.
	v, _ := s.View()
	b := fwStateReply("r", v)
	for _, want := range []string{
		`"id":"geo-kp","on":true,"available":true,"name":"North Korea","source":"","licence":"","domains":0,"version":0,"category":"geography","action":"block","builtin":true,"default":true,"country":"KP"`,
		`"geo_blocked":[{"kind":"country","code":"KP","name":"North Korea"}]`,
	} {
		if !strings.Contains(string(b), want) {
			t.Errorf("reply %s\nwant %s", b, want)
		}
	}
}

// TestFirstRunBlocksDefaultCountries: a helper that finds no rule file turns
// the firewall on with every default list, so the rule set and geo_blocked
// hold North Korea and Iran.
func TestFirstRunBlocksDefaultCountries(t *testing.T) {
	s, _ := realFirewall(t)
	s.Inputs = func() firewall.Inputs {
		return firewall.Inputs{Country: func(cc string) []netip.Prefix {
			switch cc {
			case "KP":
				return []netip.Prefix{netip.MustParsePrefix("175.45.176.0/22")}
			case "IR":
				return []netip.Prefix{netip.MustParsePrefix("5.22.0.0/17")}
			}
			return nil
		}}
	}
	created, err := s.EnsureDefault()
	if err != nil || !created {
		t.Fatalf("%v %v", created, err)
	}
	ctx := context.Background()
	if err := s.Start(ctx); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ addr, list string }{{"175.45.177.1", "geo-kp"}, {"5.22.0.1", "geo-ir"}} {
		for _, d := range []string{"out", "in"} {
			by, ok := s.Blocked(netip.MustParseAddr(tc.addr), 443, "tcp", d)
			if !ok || by.List != tc.list {
				t.Errorf("%s %s: %+v %v", tc.addr, d, by, ok)
			}
		}
	}
	v, err := s.View()
	if err != nil || !v.State.Enabled || len(v.State.Lists) != 0 {
		t.Fatalf("%v %+v", err, v.State)
	}
	b := string(fwStateReply("r", v))
	for _, want := range []string{
		`"geo_blocked":[{"kind":"country","code":"IR","name":"Iran"},{"kind":"country","code":"KP","name":"North Korea"}]`,
		`"id":"geo-kp","on":true,"available":true,"name":"North Korea","source":"","licence":"","domains":0,"version":0,"category":"geography","action":"block","builtin":true,"default":true,"country":"KP"`,
		`"id":"geo-ir","on":true,"available":true,"name":"Iran","source":"","licence":"","domains":0,"version":0,"category":"geography","action":"block","builtin":true,"default":true,"country":"IR"`,
	} {
		if !strings.Contains(b, want) {
			t.Errorf("reply %s\nwant %s", b, want)
		}
	}
	// A second start finds the file and keeps the person's later choice.
	if _, err := s.SetList(ctx, "geo-ir", false); err != nil {
		t.Fatal(err)
	}
	if created, err := s.EnsureDefault(); created || err != nil {
		t.Fatalf("rewritten: %v %v", created, err)
	}
	if _, ok := s.Blocked(netip.MustParseAddr("5.22.0.1"), 443, "tcp", "out"); ok {
		t.Error("Iran blocked after the person turned it off")
	}
}
