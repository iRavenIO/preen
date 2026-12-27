//go:build preentest

package helper

import (
	"context"
	"encoding/json"
	"fmt"
	"net/netip"
	"strings"
	"testing"

	"github.com/iRavenIO/preen/core/firewall"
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

// geoPlaces makes n cities named c000, c001, ..., each with the size given.
func geoPlaces(n int, size func(i int) float64) []firewall.GeoPlace {
	out := make([]firewall.GeoPlace, n)
	for i := range out {
		name := fmt.Sprintf("c%03d", i)
		out[i] = firewall.GeoPlace{Kind: firewall.KindCity, Value: "SE/" + name, Name: name, Country: "SE", Size: size(i)}
	}
	return out
}

func geoReply(t *testing.T, ps []firewall.GeoPlace) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(fwStateReply("r", firewall.View{GeoBlocked: ps}), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestGeoBlockedCutSetsMoreAndTotal(t *testing.T) {
	// Exactly at the limit: nothing is cut, and no flag is sent.
	m := geoReply(t, geoPlaces(maxGeoBlocked, func(int) float64 { return 1 }))
	if _, ok := m["geo_blocked_more"]; ok || m["geo_blocked_total"] != nil || len(m["geo_blocked"].([]any)) != maxGeoBlocked {
		t.Fatalf("at the limit: more %v total %v", m["geo_blocked_more"], m["geo_blocked_total"])
	}
	// One more: cut, said so, with the real count.
	m = geoReply(t, geoPlaces(maxGeoBlocked+1, func(int) float64 { return 1 }))
	if m["geo_blocked_more"] != true || m["geo_blocked_total"] != float64(maxGeoBlocked+1) ||
		len(m["geo_blocked"].([]any)) != maxGeoBlocked {
		t.Fatalf("over the limit: more %v total %v kept %d", m["geo_blocked_more"], m["geo_blocked_total"], len(m["geo_blocked"].([]any)))
	}
}

func TestGeoBlockedCutKeepsLargestPlaces(t *testing.T) {
	// The first five and the last place are the largest; the rest tie, so
	// the names decide: c005 and the following come first.
	size := func(i int) float64 {
		switch {
		case i < 5:
			return 1000
		case i == maxGeoBlocked+9:
			return 5000
		}
		return 10
	}
	ps := geoPlaces(maxGeoBlocked+10, size)
	// Shuffle the order the engine gives so only Size and name decide.
	ps[0], ps[len(ps)-1] = ps[len(ps)-1], ps[0]
	m := geoReply(t, ps)
	kept := map[string]bool{}
	var order []string
	for _, g := range m["geo_blocked"].([]any) {
		v := g.(map[string]any)["value"].(string)
		kept[v] = true
		order = append(order, v)
	}
	if len(kept) != maxGeoBlocked {
		t.Fatalf("kept %d", len(kept))
	}
	for _, want := range []string{"SE/c000", "SE/c004", fmt.Sprintf("SE/c%03d", maxGeoBlocked+9)} {
		if !kept[want] {
			t.Errorf("a large place was cut: %s", want)
		}
	}
	// 6 large places and 394 of the equal ones: c005 to c398 stay, the last
	// ones by name go.
	if !kept["SE/c005"] || !kept["SE/c398"] || kept["SE/c399"] || kept["SE/c408"] {
		t.Errorf("ties were not cut by name: c005 %v c398 %v c399 %v c408 %v", kept["SE/c005"], kept["SE/c398"], kept["SE/c399"], kept["SE/c408"])
	}
	// The kept places stay in the order the engine gave.
	want := []string{}
	for _, p := range ps {
		if kept[p.Value] {
			want = append(want, p.Value)
		}
	}
	if strings.Join(order, ",") != strings.Join(want, ",") {
		t.Error("the kept places changed order")
	}
}
