//go:build preentest

package helper

import (
	"encoding/json"
	"fmt"
	"net/netip"
	"testing"

	"github.com/iRavenIO/preen/core/firewall"
)

func appName(n int, kind firewall.Kind, value string, addrs ...string) firewall.AppName {
	a := firewall.AppName{ID: appRule(n, kind, value).ID, Kind: kind, Value: value}
	for _, s := range addrs {
		a.Addrs = append(a.Addrs, netip.MustParseAddr(s))
	}
	return a
}

func manyAddrs(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf("8.%d.%d.%d", i>>16&255, i>>8&255, i&255)
	}
	return out
}

func TestFilterTableTakesTheAddressesOfAName(t *testing.T) {
	named := appRule(1, firewall.KindDomain, "example.com")
	plain := appRule(2, firewall.KindPort, "tcp 25")
	got := filterTable(stateOf(true, named, plain), []firewall.AppName{appName(1, firewall.KindDomain, "example.com", "1.2.3.4", "2001:4860::1")})
	if len(got.rules) != 3 || len(got.missing) != 0 || len(got.parents) != 2 {
		t.Fatalf("%d rules, missing %v, parents %v", len(got.rules), got.missing, got.parents)
	}
	ids := map[string]bool{}
	for i, value := range []string{"tcp 25", "1.2.3.4", "2001:4860::1"} {
		var w filterRuleWire
		if err := json.Unmarshal(got.rules[i], &w); err != nil {
			t.Fatal(err)
		}
		if w.Value != value || w.BundleID != named.App.BundleID || w.Team != named.App.TeamID || !firewall.IsRuleID(w.ID) || ids[w.ID] {
			t.Errorf("rule %d: %+v", i, w)
		}
		ids[w.ID] = true
		if i > 0 && (w.Kind != "ip" || w.Action != string(named.Action) || w.Direction != string(named.Direction) || got.parents[w.ID] != named.ID) {
			t.Errorf("address %d: %+v", i, w)
		}
	}
}

func TestFilterTableOfANameThatCannotCount(t *testing.T) {
	for name, c := range map[string]struct {
		names []firewall.AppName
		want  string
	}{
		"nothing seen":                {nil, firewall.ReasonNoAddress},
		"no address":                  {[]firewall.AppName{appName(1, firewall.KindDomain, "example.com")}, firewall.ReasonNoAddress},
		"of an earlier value":         {[]firewall.AppName{appName(1, firewall.KindDomain, "old.example", "1.2.3.4")}, firewall.ReasonNoAddress},
		"of the other kind":           {[]firewall.AppName{appName(1, firewall.KindHost, "example.com", "1.2.3.4")}, firewall.ReasonNoAddress},
		"more than there is room for": {[]firewall.AppName{appName(1, firewall.KindDomain, "example.com", manyAddrs(maxNameAddresses+1)...)}, firewall.ReasonTooManyAddresses},
	} {
		rule := appRule(1, firewall.KindDomain, "example.com")
		got := filterTable(stateOf(true, rule), c.names)
		if len(got.rules) != 0 || got.table[rule.ID] != "" || got.missing[rule.ID] != c.want {
			t.Errorf("%s: %d rules, %q", name, len(got.rules), got.missing[rule.ID])
		}
	}
	off := appRule(1, firewall.KindDomain, "example.com")
	seen := []firewall.AppName{appName(1, firewall.KindDomain, "example.com", "1.2.3.4")}
	if got := filterTable(stateOf(false, off), seen); len(got.rules) != 0 {
		t.Error("a firewall that is off sends rules")
	}
	off.Off = true
	if got := filterTable(stateOf(true, off), seen); len(got.rules) != 0 || len(got.missing) != 0 {
		t.Error("a rule that is off is sent")
	}
}

// Security negative: a table over the limits is not sent at all, so names must
// never push out the rules that need none.
func TestFilterNamesNeverPushOutOtherRules(t *testing.T) {
	var rules []firewall.Rule
	for i := range maxFilterRules - 10 {
		rules = append(rules, appRule(i+1, firewall.KindApp, ""))
	}
	first, second := maxFilterRules+1, maxFilterRules+2
	rules = append(rules, appRule(first, firewall.KindDomain, "big.example"), appRule(second, firewall.KindDomain, "small.example"))
	got := filterTable(stateOf(true, rules...), []firewall.AppName{
		appName(first, firewall.KindDomain, "big.example", manyAddrs(11)...),
		appName(second, firewall.KindDomain, "small.example", manyAddrs(10)...)})
	if len(got.rules) != maxFilterRules || got.missing[rules[len(rules)-2].ID] != firewall.ReasonTooManyAddresses || got.table[rules[len(rules)-1].ID] == "" {
		t.Fatalf("%d rules, missing %v", len(got.rules), got.missing)
	}
	if _, err := filterParts(1, true, true, got.rules); err != nil {
		t.Fatal(err)
	}
}

func TestFilterWordsOfANameForOneApp(t *testing.T) {
	h := newFilterHub(t)
	rule := appRule(1, firewall.KindDomain, "example.com")
	check := func(name string, enforced bool, want string) {
		t.Helper()
		s := stateOf(true, rule)
		var m map[string]any
		if err := json.Unmarshal(fwStateReply("1", firewall.View{State: s, Status: firewall.Generate(s, firewall.Inputs{}).Status}, h), &m); err != nil {
			t.Fatal(err)
		}
		r := m["rules"].([]any)[0].(map[string]any)
		if reason, _ := r["reason"].(string); r["enforced"] != enforced || reason != want {
			t.Errorf("%s: %v", name, r)
		}
	}
	h.Update(stateOf(true, rule))
	check("no filter", false, firewall.ReasonNeedsFilter)
	p := greeted(t, h)
	p.state(t, "on", int(h.generation))
	check("nothing seen", false, firewall.ReasonNoAddress)
	h.Names([]firewall.AppName{appName(1, firewall.KindDomain, "example.com", "1.2.3.4")})
	waitFor(t, "the table", func() bool { return p.line.count() > 0 })
	check("the filter holds the older table", false, firewall.ReasonNeedsFilter)
	p.state(t, "on", int(h.generation))
	check("held", true, firewall.ReasonBlocksSeen)
	// The same names again are no new table.
	was := h.generation
	h.Names([]firewall.AppName{appName(1, firewall.KindDomain, "example.com", "1.2.3.4")})
	if h.generation != was {
		t.Error("the same names made a new table")
	}
	// A rule changed beside the helper is not in the table.
	rule.Value = "other.example"
	check("changed, not sent", false, firewall.ReasonNeedsFilter)
}

func TestFilterRecordNamesTheRuleOfTheName(t *testing.T) {
	sink := &fakeSink{}
	h := newFilterHub(t, func(c *FilterConfig) { c.Sink = sink })
	rule := appRule(1, firewall.KindDomain, "example.com")
	h.Names([]firewall.AppName{appName(1, firewall.KindDomain, "example.com", "1.2.3.4")})
	h.Update(stateOf(true, rule))
	// The rule is gone when the flow ends; its record still names it.
	h.Update(stateOf(true))
	p := greeted(t, h)
	id := filterAddrID(rule.ID, netip.MustParseAddr("1.2.3.4"))
	p.c.records(filterRequest{batch: 1, records: []FilterRecord{{Name: "App", By: id, Blocked: true}, {Name: "App", By: "cut", Blocked: true}}})
	sink.mu.Lock()
	defer sink.mu.Unlock()
	if len(sink.batches) != 1 || sink.batches[0][0].By != rule.ID || sink.batches[0][1].By != "cut" {
		t.Fatalf("%+v", sink.batches)
	}
}

func TestFilterTableTakesANameWithItsScope(t *testing.T) {
	rule := appRule(1, firewall.KindDomain, "example.com")
	rule.Scope = firewall.ScopeDomain
	got := filterTable(stateOf(true, rule), []firewall.AppName{appName(1, firewall.KindDomain, "example.com", "1.2.3.4")})
	if len(got.rules) != 1 || len(got.missing) != 0 {
		t.Fatalf("%d rules, missing %v", len(got.rules), got.missing)
	}
}

// The filter lets Preen's own code through before any rule, so such a block never reads as enforced.
func TestFilterWordsOfABlockOfPreenItself(t *testing.T) {
	h := newFilterHub(t)
	rule := appRule(1, firewall.KindApp, "")
	rule.App = &firewall.App{BundleID: "Dev.Koushamad.Preen", Name: "Preen"}
	s := stateOf(true, rule)
	h.Update(s)
	greeted(t, h).state(t, "on", int(h.generation))
	var m map[string]any
	if err := json.Unmarshal(fwStateReply("1", firewall.View{State: s, Status: firewall.Generate(s, firewall.Inputs{}).Status}, h), &m); err != nil {
		t.Fatal(err)
	}
	if r := m["rules"].([]any)[0].(map[string]any); r["enforced"] != false || r["reason"] != firewall.ReasonOwnApp {
		t.Fatalf("%v", r)
	}
}
