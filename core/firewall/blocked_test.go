package firewall

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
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

// portRule is a port rule with a fresh id.
func portRule(a Action, v string, d Direction) Rule {
	return withID(Rule{Action: a, Kind: KindPort, Value: v, Direction: d})
}

// startWith saves st and starts the service, with no own address.
func startWith(t *testing.T, st State, own ...string) *Service {
	t.Helper()
	s, _ := newService(t)
	s.Own = func() []netip.Addr {
		var out []netip.Addr
		for _, a := range own {
			out = append(out, netip.MustParseAddr(a))
		}
		return out
	}
	saveState(t, s, st)
	if err := s.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	return s
}

func fwState(rules ...Rule) State {
	return State{Version: 1, Enabled: true, Rules: rules, Lists: map[string]bool{}}
}

func TestBlockedByPortRuleOnly(t *testing.T) {
	r := portRule(Block, "tcp 25", Out)
	rng := portRule(Block, "udp 1900-1910", Both)
	in := portRule(Block, "tcp 22", In)
	s := startWith(t, fwState(r, rng, in))
	a := netip.MustParseAddr("93.184.216.34")
	by, ok := s.Blocked(a, 25, "tcp", "out")
	if !ok || by.Text != "tcp 25" || by.Rule != r.ID || by.List != "" {
		t.Fatalf("port 25: %+v %v", by, ok)
	}
	for _, c := range []struct {
		port  uint16
		proto string
		dir   string
		want  bool
	}{
		{25, "TCP", "out", true},   // the protocol is not case sensitive
		{26, "tcp", "out", false},  // another port
		{25, "udp", "out", false},  // another protocol
		{25, "tcp", "in", false},   // the rule is outgoing only
		{1900, "udp", "out", true}, // both ends of a range
		{1910, "udp", "in", true},
		{1899, "udp", "out", false},
		{1911, "udp", "out", false},
		{22, "tcp", "in", true},
		{22, "tcp", "out", false},
	} {
		if _, ok := s.Blocked(a, c.port, c.proto, c.dir); ok != c.want {
			t.Errorf("%d %s %s: %v, want %v", c.port, c.proto, c.dir, ok, c.want)
		}
	}
	// pf does not filter on lo0, so a port rule never blocks loopback.
	if _, ok := s.Blocked(netip.MustParseAddr("127.0.0.1"), 25, "tcp", "out"); ok {
		t.Error("a port rule blocks loopback")
	}
}

func TestBlockedPortRuleLosesToAllowAsInPF(t *testing.T) {
	// An allow port rule cancels the same block port line, per direction.
	s := startWith(t, fwState(portRule(Block, "tcp 25", Both), portRule(Allow, "tcp 25", Out)))
	a := netip.MustParseAddr("93.184.216.34")
	if _, ok := s.Blocked(a, 25, "tcp", "out"); ok {
		t.Error("blocked out, though the allow cancels the line")
	}
	if _, ok := s.Blocked(a, 25, "tcp", "in"); !ok {
		t.Error("the allow for out hid the block for in")
	}
}

// An allow port rule takes its ports out of a block line; an allowed address
// never hides a port block.
func TestBlockedPortRuleNotHiddenByOtherAllows(t *testing.T) {
	s := startWith(t, fwState(
		portRule(Block, "tcp 20-30", Out),
		portRule(Allow, "tcp 25", Out),
		withID(Rule{Action: Allow, Kind: KindIP, Value: "93.184.216.34", Direction: Out}),
	))
	a := netip.MustParseAddr("93.184.216.34")
	// A narrower allow port opens only its own port.
	if _, ok := s.Blocked(a, 25, "tcp", "out"); ok {
		t.Error("a narrower allow port did not open its port")
	}
	if _, ok := s.Blocked(a, 26, "tcp", "out"); !ok {
		t.Error("a narrower allow port opened its neighbour")
	}
	// An allowed address does not cancel a port line either.
	if _, ok := s.Blocked(a, 21, "tcp", "out"); !ok {
		t.Error("an allowed address hid a port block")
	}
	// The allowed address is still open on a port no rule blocks.
	if _, ok := s.Blocked(a, 443, "tcp", "out"); ok {
		t.Error("an allowed address reads as blocked")
	}
}

// Blocked answers as the anchor it applied: for every port, the answer is the
// same as the one worked out from the rules, and the same as the one read
// from the "block drop" lines that Generate wrote.
func TestBlockedAgreesWithGeneratedPortRules(t *testing.T) {
	rules := []Rule{
		portRule(Block, "tcp 20-30", Both),
		portRule(Block, "udp 100-200", Out),
		portRule(Block, "tcp 5000", In),
		portRule(Allow, "tcp 25", Out),
		portRule(Allow, "tcp 28-40", Both),
		portRule(Allow, "udp 150-151", Out),
		portRule(Allow, "udp 1", In),
	}
	st := fwState(rules...)
	s := startWith(t, st)
	o := Generate(st, Inputs{})
	re := regexp.MustCompile(`(?m)^block drop (out|in) quick on ! lo0 proto (tcp|udp) from any to any port (\d+)(?::(\d+))?(?: flags S/SA)?$`)
	type key struct {
		d     string
		proto string
		port  int
	}
	dropped := map[key]bool{}
	for _, m := range re.FindAllStringSubmatch(o.Anchor, -1) {
		lo, _ := strconv.Atoi(m[3])
		hi := lo
		if m[4] != "" {
			hi, _ = strconv.Atoi(m[4])
		}
		for p := lo; p <= hi; p++ {
			dropped[key{m[1], m[2], p}] = true
		}
	}
	// What the rules say, worked out without the generator.
	within := func(v string, p int) bool {
		var lo, hi int
		if _, err := fmt.Sscanf(strings.SplitN(v, " ", 2)[1], "%d-%d", &lo, &hi); err != nil {
			fmt.Sscanf(strings.SplitN(v, " ", 2)[1], "%d", &lo)
			hi = lo
		}
		return p >= lo && p <= hi
	}
	a := netip.MustParseAddr("93.184.216.34")
	for _, d := range []string{"out", "in"} {
		for _, proto := range []string{"tcp", "udp"} {
			for p := 1; p <= 6000; p++ {
				want := false
				for _, r := range rules {
					if r.Action == Block && strings.HasPrefix(r.Value, proto+" ") && (r.Direction == Both || string(r.Direction) == d) && within(r.Value, p) {
						want = true
					}
				}
				for _, r := range rules {
					if r.Action == Allow && strings.HasPrefix(r.Value, proto+" ") && (r.Direction == Both || string(r.Direction) == d) && within(r.Value, p) {
						want = false
					}
				}
				if got := dropped[key{d, proto, p}]; got != want {
					t.Fatalf("anchor %s %s %d: dropped %v, want %v", d, proto, p, got, want)
				}
				if _, got := s.Blocked(a, uint16(p), proto, d); got != want {
					t.Fatalf("Blocked %s %s %d: %v, want %v", d, proto, p, got, want)
				}
			}
		}
	}
}

func TestBlockedWithoutPortKeepsAddressAnswer(t *testing.T) {
	s := startWith(t, fwState(portRule(Block, "tcp 25", Out),
		withID(Rule{Action: Block, Kind: KindIP, Value: "8.8.4.4", Direction: Out})))
	a := netip.MustParseAddr("93.184.216.34")
	// No port, or no protocol: the port rule is not asked.
	if _, ok := s.Blocked(a, 0, "", "out"); ok {
		t.Error("a port rule answered with no port")
	}
	if _, ok := s.Blocked(a, 0, "tcp", "out"); ok {
		t.Error("a port rule answered with port 0")
	}
	if _, ok := s.Blocked(a, 25, "", "out"); ok {
		t.Error("a port rule answered with no protocol")
	}
	if _, ok := s.Blocked(a, 25, "icmp", "out"); ok {
		t.Error("a port rule answered for another protocol")
	}
	// The address answer is the same with and without a port.
	b := netip.MustParseAddr("8.8.4.4")
	for _, p := range []uint16{0, 25, 443} {
		if by, ok := s.Blocked(b, p, "tcp", "out"); !ok || by.Text != "8.8.4.4" {
			t.Errorf("port %d: %+v %v", p, by, ok)
		}
	}
}

func TestOwnAddressNeverReadsBlocked(t *testing.T) {
	block := withID(Rule{Action: Block, Kind: KindRange, Value: "198.51.0.0/16", Direction: Both})
	s := startWith(t, fwState(block, portRule(Block, "tcp 25", Both)), "198.51.7.9")
	for _, a := range []string{"198.51.7.9", "::ffff:198.51.7.9"} {
		for _, d := range []string{"out", "in"} {
			if _, ok := s.Blocked(netip.MustParseAddr(a), 0, "", d); ok {
				t.Errorf("own address %s reads as blocked %s", a, d)
			}
			// A port rule does not block an own address either.
			if _, ok := s.Blocked(netip.MustParseAddr(a), 25, "tcp", d); ok {
				t.Errorf("own address %s reads as blocked by a port rule %s", a, d)
			}
		}
	}
	// Only the own address is spared, not its neighbours.
	if _, ok := s.Blocked(netip.MustParseAddr("198.51.7.10"), 0, "", "out"); !ok {
		t.Error("a neighbour of an own address reads as not blocked")
	}
	// An own address that is not one of ours is blocked as before.
	s2 := startWith(t, fwState(block), "203.0.113.5")
	if _, ok := s2.Blocked(netip.MustParseAddr("198.51.7.9"), 0, "", "out"); !ok {
		t.Error("another address was spared")
	}
}

func TestLoopbackNeverReadsBlocked(t *testing.T) {
	s := startWith(t, fwState(portRule(Block, "tcp 25", Both)))
	// A set that holds loopback, as a hand-made index.
	s.setIndex(&Output{
		Tables: map[string][]string{TableOut: {"127.0.0.0/8", "::1"}, TableIn: {"127.0.0.0/8", "::1"}},
		Ports:  []PortLine{{Dir: Out, Proto: "tcp", Low: 25, High: 25}, {Dir: In, Proto: "tcp", Low: 25, High: 25}},
	})
	for _, a := range []string{"127.0.0.1", "127.9.9.9", "::1", "::ffff:127.0.0.1"} {
		for _, d := range []string{"out", "in"} {
			if _, ok := s.Blocked(netip.MustParseAddr(a), 25, "tcp", d); ok {
				t.Errorf("%s %s reads as blocked", a, d)
			}
			if _, ok := s.Blocked(netip.MustParseAddr(a), 0, "", d); ok {
				t.Errorf("%s %s reads as blocked without a port", a, d)
			}
		}
	}
}

// The answer follows the rules in force: when a timed allow ends, the address
// it opened reads as blocked again.
func TestMarksAreRecomputedWhenATimedAllowEnds(t *testing.T) {
	now := int64(1_000_000)
	defer setClock(func() int64 { return now }, func(time.Duration, func()) *time.Timer { return time.NewTimer(time.Hour) })()
	block := withID(Rule{Action: Block, Kind: KindRange, Value: "198.51.0.0/16", Direction: Out})
	allow := withID(Rule{Action: Allow, Kind: KindIP, Value: "198.51.7.9", Direction: Out, Until: now + 60})
	s := startWith(t, fwState(block, allow))
	a := netip.MustParseAddr("198.51.7.9")
	if _, ok := s.Blocked(a, 443, "tcp", "out"); ok {
		t.Fatal("blocked while the timed allow holds")
	}
	now += 61
	s.expire()
	if _, ok := s.Blocked(a, 443, "tcp", "out"); !ok {
		t.Fatal("not blocked after the timed allow ended")
	}
}
