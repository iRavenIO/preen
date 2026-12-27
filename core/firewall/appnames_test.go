package firewall

import (
	"context"
	"net/netip"
	"testing"
)

func appNameRule(id string, kind Kind, value string, action Action) Rule {
	return Rule{ID: id, Action: action, Kind: kind, Value: value, Direction: Out, App: &App{BundleID: "com.example.app", Name: "App"}}
}

func TestGenerateGivesTheAddressesOfAnAppsNames(t *testing.T) {
	one, two, three := "0000000000000001", "0000000000000002", "0000000000000003"
	off := appNameRule("0000000000000004", KindDomain, "example.com", Block)
	off.Off = true
	s := State{Version: 1, Enabled: true, Rules: []Rule{
		appNameRule(one, KindDomain, "example.com", Block), appNameRule(two, KindHost, "unseen.example", Block),
		appNameRule(three, KindIP, "1.1.1.1", Block), off}}
	in := Inputs{Resolved: func(name string, sub bool) []netip.Addr {
		if name != "example.com" || !sub {
			return nil
		}
		// The local network and an address that is kept are never blocked by a name.
		return []netip.Addr{netip.MustParseAddr("9.9.9.9"), netip.MustParseAddr("8.8.4.4"), netip.MustParseAddr("::ffff:8.8.4.4"),
			netip.MustParseAddr("192.168.1.1"), netip.MustParseAddr("127.0.0.1"), netip.MustParseAddr("5.5.5.5")}
	}, Keep: []netip.Addr{netip.MustParseAddr("5.5.5.5")}}
	out := Generate(s, in)
	if len(out.AppNames) != 2 || out.AppNames[0].ID != one || out.AppNames[1].ID != two || len(out.AppNames[1].Addrs) != 0 {
		t.Fatalf("%+v", out.AppNames)
	}
	if a := out.AppNames[0].Addrs; len(a) != 2 || a[0].String() != "8.8.4.4" || a[1].String() != "9.9.9.9" {
		t.Fatalf("%v", a)
	}
	// pf would block the name for every app.
	for name, table := range out.Tables {
		if len(table) != 0 {
			t.Errorf("%s: %v", name, table)
		}
	}
	for i, st := range out.Status[:3] {
		if st.Enforced || st.Reason != ReasonNeedsFilter {
			t.Errorf("rule %d: %+v", i, st)
		}
	}
	s.Enabled = false
	if out := Generate(s, in); len(out.AppNames) != 0 {
		t.Error("a firewall that is off has names")
	}
}

// The network filter hears of a new address at a refresh, though pf changes nothing.
func TestOnNamesHearsOfANewAddress(t *testing.T) {
	s, _ := newService(t)
	addrs := []netip.Addr{netip.MustParseAddr("9.9.9.9")}
	s.Inputs = func() Inputs {
		return Inputs{Resolved: func(string, bool) []netip.Addr { return addrs }}
	}
	var got [][]AppName
	s.OnNames = func(n []AppName) { got = append(got, n) }
	saveState(t, s, State{Version: 1, Enabled: true})
	ctx := context.Background()
	if err := s.Start(ctx); err != nil {
		t.Fatal(err)
	}
	last := func(name string, want int) {
		t.Helper()
		if len(got) == 0 {
			t.Fatalf("%s: nothing heard", name)
		}
		n := 0
		for _, a := range got[len(got)-1] {
			n += len(a.Addrs)
		}
		if n != want {
			t.Fatalf("%s: %+v", name, got[len(got)-1])
		}
	}
	last("start", 0)
	if _, err := s.Add(ctx, appNameRule("", KindDomain, "example.com", Block)); err != nil {
		t.Fatal(err)
	}
	last("add", 1)
	addrs = append(addrs, netip.MustParseAddr("8.8.4.4"))
	if applied, err := s.Refresh(ctx); err != nil || applied {
		t.Fatalf("applied %v, %v", applied, err)
	}
	last("refresh", 2)
	if _, err := s.Enable(ctx, false); err != nil {
		t.Fatal(err)
	}
	last("off", 0)
}
