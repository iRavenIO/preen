package firewall

import (
	"context"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
)

func TestEnsureDefaultCreatesOnce(t *testing.T) {
	s, r := newService(t)
	created, err := s.EnsureDefault()
	if !created || err != nil {
		t.Fatalf("first: %v %v", created, err)
	}
	st, err := Load(s.Path)
	if err != nil {
		t.Fatal(err)
	}
	if !st.Enabled || len(st.Rules) != 0 || len(st.Lists) != 0 || !st.ListOn("malware") || st.ListOn("trackers") {
		t.Fatalf("state %+v", st)
	}
	b1, _ := os.ReadFile(s.Path)
	created, err = s.EnsureDefault()
	if created || err != nil {
		t.Fatalf("second: %v %v", created, err)
	}
	b2, _ := os.ReadFile(s.Path)
	if string(b1) != string(b2) {
		t.Fatal("the second call changed the file")
	}
	if k := r.keys(); len(k) != 0 {
		t.Fatalf("pfctl ran: %v", k)
	}
}

func TestEnsureDefaultKeepsAnOffFile(t *testing.T) {
	s, _ := newService(t)
	saveState(t, s, State{Version: 1, Enabled: false, Rules: []Rule{}, Lists: map[string]bool{"malware": false}})
	before, _ := os.ReadFile(s.Path)
	created, err := s.EnsureDefault()
	if created || err != nil {
		t.Fatalf("%v %v", created, err)
	}
	after, _ := os.ReadFile(s.Path)
	if string(before) != string(after) {
		t.Fatal("an existing file was changed")
	}
}

func TestEnsureDefaultRefusesSymlink(t *testing.T) {
	s, _ := newService(t)
	target := filepath.Join(t.TempDir(), "elsewhere.json")
	if err := os.Symlink(target, s.Path); err != nil {
		t.Fatal(err)
	}
	created, err := s.EnsureDefault()
	if created || err == nil {
		t.Fatalf("a link: %v %v", created, err)
	}
	if _, err := os.Lstat(target); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("written through the link: %v", err)
	}
	if fi, err := os.Lstat(s.Path); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatal("the link was replaced")
	}
	// A folder in place of the file is refused too.
	s2, _ := newService(t)
	if err := os.Mkdir(s2.Path, 0o700); err != nil {
		t.Fatal(err)
	}
	if created, err := s2.EnsureDefault(); created || err == nil {
		t.Fatalf("a folder: %v %v", created, err)
	}
}

func blockedBy(t *testing.T, s *Service, addr, dir string) (string, bool) {
	t.Helper()
	by, ok := s.Blocked(netip.MustParseAddr(addr), 443, "tcp", dir)
	return by.Text, ok
}

func TestBlockedByDomainRule(t *testing.T) {
	s, _, live := namesService(t)
	live.set("www.example.com", "93.184.216.34")
	src := &listSource{data: map[string]ListData{"trackers": {Domains: []string{"www.example.com"}, Version: 1}}}
	s.Lists = src.get
	saveState(t, s, State{Version: 1, Enabled: true, Rules: []Rule{domainRule(KindDomain, "example.com")},
		Lists: map[string]bool{"trackers": true}})
	if err := s.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	// The name wins over the list that blocks the same address.
	if by, ok := blockedBy(t, s, "93.184.216.34", "out"); !ok || by != "example.com" {
		t.Fatalf("%q %v", by, ok)
	}
	if _, ok := blockedBy(t, s, "93.184.216.34", "in"); ok {
		t.Fatal("blocked in, but the rule is out only")
	}
	if _, ok := blockedBy(t, s, "93.184.216.99", "out"); ok {
		t.Fatal("an address no rule names")
	}
	if _, ok := blockedBy(t, s, "93.184.216.34", "sideways"); ok {
		t.Fatal("an unknown direction")
	}
}

func TestBlockedByList(t *testing.T) {
	s, _, live := namesService(t)
	src := &listSource{data: map[string]ListData{"malware": {Domains: []string{"bad.example"}, Version: 1}}}
	s.Lists = src.get
	saveState(t, s, State{Version: 1, Enabled: true, Lists: map[string]bool{"malware": true}})
	live.set("x.bad.example", "93.184.216.40", "x.bad.example", "2606:2800:220:1::1")
	if err := s.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, a := range []string{"93.184.216.40", "::ffff:93.184.216.40", "2606:2800:220:1::1"} {
		if by, ok := blockedBy(t, s, a, "out"); !ok || by != "bad.example (malware)" {
			t.Fatalf("%s: %q %v", a, by, ok)
		}
	}
}

func TestBlockedByAddressRule(t *testing.T) {
	s, _ := newService(t)
	saveState(t, s, State{Version: 1, Enabled: true, Rules: []Rule{
		withID(Rule{Action: Block, Kind: KindRange, Value: "198.51.0.0/16", Direction: Both}),
		withID(blockIP("8.8.4.4")),
	}})
	if err := s.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if by, ok := blockedBy(t, s, "8.8.4.4", "out"); !ok || by != "8.8.4.4" {
		t.Fatalf("ip: %q %v", by, ok)
	}
	for _, d := range []string{"out", "in"} {
		if by, ok := blockedBy(t, s, "198.51.7.9", d); !ok || by != "198.51.0.0/16" {
			t.Fatalf("range %s: %q %v", d, by, ok)
		}
	}
	// pf never filters on lo0, even for an entry that holds loopback.
	s.setIndex(&Output{Tables: map[string][]string{TableOut: {"127.0.0.0/8"}}})
	if _, ok := blockedBy(t, s, "127.0.0.1", "out"); ok {
		t.Fatal("loopback reported as blocked")
	}
}

func TestBlockedFalseWhenOff(t *testing.T) {
	s, _ := newService(t)
	saveState(t, s, State{Version: 1, Enabled: true, Rules: []Rule{withID(blockIP("8.8.4.4"))}})
	if _, ok := blockedBy(t, s, "8.8.4.4", "out"); ok {
		t.Fatal("blocked before anything was applied")
	}
	if err := s.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, ok := blockedBy(t, s, "8.8.4.4", "out"); !ok {
		t.Fatal("not blocked after Start")
	}
	if _, err := s.Enable(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if _, ok := blockedBy(t, s, "8.8.4.4", "out"); ok {
		t.Fatal("blocked while off")
	}
	// A rule file that says off at the start applies nothing.
	s2 := &Service{Path: s.Path, PF: s.PF}
	if err := s2.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, ok := blockedBy(t, s2, "8.8.4.4", "out"); ok {
		t.Fatal("blocked by a service that applied nothing")
	}
}

func TestBlockedFalseAfterFailedApply(t *testing.T) {
	s, r := newService(t)
	saveState(t, s, State{Version: 1, Enabled: true, Rules: []Rule{withID(blockIP("8.8.4.4"))}})
	if err := s.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	r.mu.Lock()
	r.fail["-a -f"] = answer{stderr: "pfctl: syntax error\n", exit: 1}
	r.mu.Unlock()
	if _, err := s.Add(context.Background(), blockIP("8.8.8.8")); err != nil {
		t.Fatal(err)
	}
	for _, a := range []string{"8.8.4.4", "8.8.8.8"} {
		if _, ok := blockedBy(t, s, a, "out"); ok {
			t.Fatalf("%s blocked after a failed apply", a)
		}
	}
}

func TestBlockedFalseForPassedAddress(t *testing.T) {
	s, _ := newService(t)
	saveState(t, s, State{Version: 1, Enabled: true, Rules: []Rule{
		withID(Rule{Action: Block, Kind: KindRange, Value: "198.51.0.0/16", Direction: Out}),
		withID(Rule{Action: Allow, Kind: KindIP, Value: "198.51.7.9", Direction: Out}),
		withID(Rule{Action: Allow, Kind: KindRange, Value: "198.51.8.0/24", Direction: Out}),
		withID(Rule{Action: Block, Kind: KindIP, Value: "198.51.8.7", Direction: Out}),
	}})
	if err := s.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, ok := blockedBy(t, s, "198.51.7.9", "out"); ok {
		t.Fatal("an allowed address reported as blocked")
	}
	if _, ok := blockedBy(t, s, "198.51.8.20", "out"); ok {
		t.Fatal("an address of an allowed range reported as blocked")
	}
	// A longer block inside the allowed range wins in pf's lookup.
	if by, ok := blockedBy(t, s, "198.51.8.7", "out"); !ok || by != "198.51.8.7" {
		t.Fatalf("longer block: %q %v", by, ok)
	}
	if by, ok := blockedBy(t, s, "198.51.9.1", "out"); !ok || by != "198.51.0.0/16" {
		t.Fatalf("range: %q %v", by, ok)
	}
}

func TestLabelsNeverCauseAnApply(t *testing.T) {
	s, r, live := namesService(t)
	src := &listSource{data: map[string]ListData{"trackers": {Domains: []string{"ads.example"}, Version: 1}}}
	s.Lists = src.get
	live.set("ads.example", "93.184.216.34")
	saveState(t, s, State{Version: 1, Enabled: true, Rules: []Rule{domainRule(KindHost, "ads.example")},
		Lists: map[string]bool{"trackers": true}})
	if err := s.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if by, _ := blockedBy(t, s, "93.184.216.34", "out"); by != "ads.example" {
		t.Fatalf("label %q", by)
	}
	// Two sets that differ only in their labels are the same set.
	a := Output{Anchor: "x", Tables: map[string][]string{TableOut: {"1.2.3.4"}},
		Labels: map[string]map[netip.Prefix]BlockedBy{TableOut: {netip.MustParsePrefix("1.2.3.4/32"): {Text: "a"}}}}
	b := a
	b.Labels = map[string]map[netip.Prefix]BlockedBy{TableOut: {netip.MustParsePrefix("1.2.3.4/32"): {Text: "b"}}}
	if !sameSet(a, b) {
		t.Fatal("labels count in sameSet")
	}
	n := len(r.keys())
	if applied, err := s.Refresh(context.Background()); applied || err != nil || len(r.keys()) != n {
		t.Fatalf("refresh: %v %v %v", applied, err, r.keys()[n:])
	}
}
