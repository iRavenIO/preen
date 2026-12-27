package firewall

import (
	"flag"
	"fmt"
	"math/rand"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/iRavenIO/preen/core/geo"
)

var update = flag.Bool("update", false, "rewrite the golden files in testdata")

func addrs(ss ...string) []netip.Addr {
	var out []netip.Addr
	for _, s := range ss {
		out = append(out, netip.MustParseAddr(s))
	}
	return out
}

func prefixes(ss ...string) []netip.Prefix {
	var out []netip.Prefix
	for _, s := range ss {
		out = append(out, netip.MustParsePrefix(s))
	}
	return out
}

func goldenInputs() Inputs {
	names := map[string][]netip.Addr{
		"ads.example.com|true":       addrs("93.184.216.34", "2606:2800:220:1::1", "127.0.0.1"),
		"safe.ads.example.com|false": addrs("93.184.216.35"),
		"tracker.example.net|true":   addrs("104.16.0.1", "192.168.1.1", "::ffff:104.16.0.2"),
		"bad.example.org|true":       addrs("185.0.0.1"),
	}
	return Inputs{
		Country: func(code string) []netip.Prefix {
			if code == "XA" {
				return prefixes("8.8.0.0/16", "10.0.0.0/7", "2001:4860::/32")
			}
			if code == "XB" {
				return prefixes("8.8.4.0/24")
			}
			return nil
		},
		Resolved: func(name string, sub bool) []netip.Addr {
			k := name + "|false"
			if sub {
				k = name + "|true"
			}
			return names[k]
		},
		Lists: map[string][]string{
			"trackers": {"tracker.example.net", "BAD NAME", "localhost"},
			"malware":  {"bad.example.org"},
		},
	}
}

func goldenState() State {
	var rs []Rule
	n := 0
	addRule := func(a Action, k Kind, v string, d Direction, app *App) {
		r := rule(a, k, v, d).withID(idN(n))
		r.App = app
		r.Note = "rule " + v
		rs = append(rs, r)
		n++
	}
	addRule(Block, KindDomain, "ads.example.com", Out, nil)
	addRule(Allow, KindHost, "safe.ads.example.com", Out, nil)
	addRule(Block, KindIP, "203.0.113.7", Both, nil)
	addRule(Allow, KindIP, "9.9.9.9", In, nil)
	addRule(Block, KindRange, "45.33.0.0/16", Out, nil)
	addRule(Allow, KindRange, "45.33.32.0/24", Out, nil)
	addRule(Block, KindPort, "tcp 25", Out, nil)
	addRule(Block, KindPort, "udp 1900-1910", In, nil)
	addRule(Block, KindPort, "tcp 6667", Both, nil)
	addRule(Allow, KindPort, "tcp 6667", Out, nil)
	addRule(Allow, KindPort, "udp 53", Out, nil)
	addRule(Block, KindCountry, "XA", Both, nil)
	addRule(Allow, KindCountry, "XB", Out, nil)
	addRule(Block, KindCountry, "XC", Out, nil)
	addRule(Block, KindApp, "", Both, testApp())
	addRule(Block, KindDomain, "other.example.com", Out, testApp())
	addRule(Block, KindHost, "unseen.example.com", Out, nil)
	return State{Version: 1, Enabled: true, Rules: rs, Lists: map[string]bool{"trackers": true, "malware": false}}
}

func golden(t *testing.T, name, got string) {
	t.Helper()
	p := filepath.Join("testdata", name)
	if *update {
		if err := os.WriteFile(p, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Errorf("%s differs:\n--- got\n%s--- want\n%s", name, got, want)
	}
}

func TestGenerateGolden(t *testing.T) {
	o := Generate(goldenState(), goldenInputs())
	golden(t, "anchor.golden", o.Anchor)
	for _, name := range []string{TableOut, TableIn} {
		golden(t, name+".golden", strings.Join(o.Tables[name], "\n")+"\n")
	}
	if o.Cut || len(o.Tables) != 2 {
		t.Errorf("cut %v, tables %d", o.Cut, len(o.Tables))
	}
	want := []RuleStatus{
		{idN(0), true, reasonBlocksSeen},
		{idN(1), true, reasonAllowsSeen},
		{idN(2), true, ""},
		{idN(3), true, ""},
		{idN(4), true, reasonPartlyOpened},
		{idN(5), true, ""},
		{idN(6), true, ""},
		{idN(7), true, ""},
		{idN(8), true, reasonPartlyOpened},
		{idN(9), true, reasonCancels},
		{idN(10), false, reasonNeedsFilter},
		{idN(11), true, reasonPartlyOpened},
		{idN(12), true, ""},
		{idN(13), false, reasonNoRanges},
		{idN(14), false, reasonNeedsFilter},
		{idN(15), false, reasonNeedsFilter},
		{idN(16), false, reasonNoAddress},
	}
	if !reflect.DeepEqual(o.Status, want) {
		t.Errorf("status:\n%v\nwant\n%v", o.Status, want)
	}
}

func TestGenerateAllowWinsOverSameEntry(t *testing.T) {
	s := State{Version: 1, Enabled: true, Rules: []Rule{
		rule(Block, KindIP, "8.8.8.8", Both).withID(idN(0)),
		rule(Allow, KindIP, "8.8.8.8", Out).withID(idN(1)),
		rule(Block, KindCountry, "XB", Out).withID(idN(2)),
		rule(Allow, KindRange, "8.8.4.0/24", Out).withID(idN(3)),
	}, Lists: listsOff()}
	o := Generate(s, goldenInputs())
	if got, want := o.Tables[TableOut], []string{"!8.8.4.0/24", "!8.8.8.8"}; !slices.Equal(got, want) {
		t.Errorf("out = %v, want %v", got, want)
	}
	if got, want := o.Tables[TableIn], []string{"8.8.8.8"}; !slices.Equal(got, want) {
		t.Errorf("in = %v, want %v", got, want)
	}
	if st := o.Status[0]; !st.Enforced || st.Reason != reasonPartlyOpened {
		t.Errorf("status %+v", st)
	}
}

func TestGenerateNarrowAllowIsNegated(t *testing.T) {
	s := State{Version: 1, Enabled: true, Rules: []Rule{
		rule(Block, KindRange, "8.8.0.0/16", Out).withID(idN(0)),
		rule(Allow, KindIP, "8.8.8.8", Out).withID(idN(1)),
		rule(Allow, KindRange, "2001:4860:4860::/48", Both).withID(idN(2)),
		rule(Block, KindCountry, "XA", Out).withID(idN(3)),
	}, Lists: listsOff()}
	o := Generate(s, goldenInputs())
	want := []string{"8.8.0.0/16", "!8.8.8.8", "11.0.0.0/8", "2001:4860::/32", "!2001:4860:4860::/48"}
	if got := o.Tables[TableOut]; !slices.Equal(got, want) {
		t.Errorf("out = %v, want %v", got, want)
	}
	if got, want := o.Tables[TableIn], []string{"!2001:4860:4860::/48"}; !slices.Equal(got, want) {
		t.Errorf("in = %v, want %v", got, want)
	}
	if st := o.Status[0]; !st.Enforced || st.Reason != reasonPartlyOpened {
		t.Errorf("status %+v", st)
	}
}

func lastOf(p netip.Prefix) netip.Addr {
	b := p.Addr().AsSlice()
	for i := p.Bits(); i < len(b)*8; i++ {
		b[i/8] |= 1 << (7 - i%8)
	}
	a, _ := netip.AddrFromSlice(b)
	return a
}

func TestGenerateCountrySkipsLocal(t *testing.T) {
	// Every local net is local to geo, at both ends.
	for _, l := range localNets {
		if l == netip.MustParsePrefix("::ffff:0:0/96") {
			continue
		}
		if !geo.Local(l.Addr()) || !geo.Local(lastOf(l)) {
			t.Errorf("%v is not local to geo", l)
		}
	}
	in := Inputs{Country: func(string) []netip.Prefix { return prefixes("0.0.0.0/0", "::/0") }}
	s := State{Version: 1, Enabled: true, Rules: []Rule{rule(Block, KindCountry, "XA", Out).withID(idN(0))}}
	o := Generate(s, in)
	var ps []netip.Prefix
	for _, e := range o.Tables[TableOut] {
		p, err := netip.ParsePrefix(e)
		if err != nil {
			t.Fatalf("entry %q: %v", e, err)
		}
		ps = append(ps, p)
		if geo.Local(p.Addr()) || geo.Local(lastOf(p)) {
			t.Errorf("entry %v holds a local address", p)
		}
	}
	covered := func(a string) bool {
		for _, p := range ps {
			if p.Contains(netip.MustParseAddr(a)) {
				return true
			}
		}
		return false
	}
	for _, a := range []string{"8.8.8.8", "1.1.1.1", "223.255.255.255", "2001:4860::1", "2a00::1"} {
		if !covered(a) {
			t.Errorf("%s not blocked", a)
		}
	}
	for _, a := range []string{"127.0.0.1", "10.1.2.3", "192.168.1.1", "172.16.0.1", "169.254.1.1", "100.64.0.1",
		"224.0.0.1", "255.255.255.255", "0.0.0.0", "203.0.113.5", "::1", "::", "fe80::1", "fd00::1", "ff02::1", "2001:db8::1"} {
		if covered(a) {
			t.Errorf("%s is blocked", a)
		}
	}
	// A list entry that resolves to a local address adds nothing.
	ls := State{Version: 1, Enabled: true, Lists: map[string]bool{"trackers": true}}
	o = Generate(ls, Inputs{
		Lists:    map[string][]string{"trackers": {"t.example.com"}},
		Resolved: func(string, bool) []netip.Addr { return addrs("192.168.1.1", "127.0.0.1", "fe80::1", "::1") },
	})
	if len(o.Tables[TableOut]) != 0 {
		t.Errorf("list added %v", o.Tables[TableOut])
	}
}

func TestGenerateDomainWithoutAddress(t *testing.T) {
	s := State{Version: 1, Enabled: true, Rules: []Rule{
		rule(Block, KindDomain, "example.com", Out).withID(idN(0)),
		rule(Block, KindHost, "a.example.com", In).withID(idN(1)),
	}}
	for _, in := range []Inputs{{}, {Resolved: func(string, bool) []netip.Addr { return addrs("127.0.0.1", "::") }}} {
		o := Generate(s, in)
		for _, st := range o.Status {
			if st.Enforced || st.Reason != reasonNoAddress {
				t.Errorf("status %+v", st)
			}
		}
		if len(o.Tables[TableOut])+len(o.Tables[TableIn]) != 0 {
			t.Errorf("tables %v", o.Tables)
		}
	}
	var asked []string
	o := Generate(s, Inputs{Resolved: func(n string, sub bool) []netip.Addr {
		if isGuardName(n) {
			return nil // asked once for the guard, apart from the rules
		}
		asked = append(asked, n+map[bool]string{true: "+", false: ""}[sub])
		return addrs("93.184.216.34")
	}})
	if !slices.Equal(asked, []string{"example.com+", "a.example.com"}) {
		t.Errorf("asked %v", asked)
	}
	if !o.Status[0].Enforced || o.Status[0].Reason != reasonBlocksSeen {
		t.Errorf("status %+v", o.Status[0])
	}
}

func TestGenerateAppRuleNotEnforced(t *testing.T) {
	app := rule(Block, KindApp, "", Both).withID(idN(0))
	app.App = testApp()
	filtered := rule(Block, KindIP, "8.8.8.8", Out).withID(idN(1))
	filtered.App = testApp()
	port := rule(Block, KindPort, "tcp 25", Out).withID(idN(2))
	port.App = testApp()
	o := Generate(State{Version: 1, Enabled: true, Rules: []Rule{app, filtered, port}, Lists: listsOff()}, goldenInputs())
	for _, st := range o.Status {
		if st.Enforced || st.Reason != reasonNeedsFilter {
			t.Errorf("status %+v", st)
		}
	}
	if len(o.Tables[TableOut])+len(o.Tables[TableIn]) != 0 || o.Anchor != anchorHead {
		t.Errorf("app rules reached pf: %v\n%s", o.Tables, o.Anchor)
	}
}

func TestGenerateOffIsEmpty(t *testing.T) {
	s := goldenState()
	s.Enabled = false
	o := Generate(s, goldenInputs())
	if o.Anchor != "" || len(o.Tables) != 0 || o.Cut || len(o.Status) != len(s.Rules) {
		t.Fatalf("off: %+v", o)
	}
	for _, st := range o.Status {
		if st.Enforced || st.Reason != reasonOff {
			t.Errorf("status %+v", st)
		}
	}
}

func TestGenerateIsDeterministic(t *testing.T) {
	s := goldenState()
	in := goldenInputs()
	a, b := Generate(s, in), Generate(s, in)
	if !reflect.DeepEqual(a, b) {
		t.Fatal("two runs differ")
	}
	rng := rand.New(rand.NewSource(1))
	for i := 0; i < 20; i++ {
		sh := s
		sh.Rules = slices.Clone(s.Rules)
		rng.Shuffle(len(sh.Rules), func(i, j int) { sh.Rules[i], sh.Rules[j] = sh.Rules[j], sh.Rules[i] })
		c := Generate(sh, in)
		if c.Anchor != a.Anchor || !reflect.DeepEqual(c.Tables, a.Tables) {
			t.Fatalf("shuffled rules give other output:\n%s\n%v", c.Anchor, c.Tables)
		}
	}
}

func TestGenerateNoFreeTextInOutput(t *testing.T) {
	const evil = "\npass quick all"
	s := goldenState()
	for i := range s.Rules {
		s.Rules[i].Note = "pass quick all"
		if s.Rules[i].App != nil {
			a := *s.Rules[i].App
			a.Name = "pass quick all"
			s.Rules[i].App = &a
		}
	}
	// Rules that never went through Load: free text with a newline, and
	// values a client wrote by hand.
	bad := rule(Block, KindDomain, "example.com", Out).withID(idN(50))
	bad.Note = evil
	s.Rules = append(s.Rules, bad,
		rule(Block, KindPort, "tcp 25"+evil, Out).withID(idN(51)),
		rule(Block, KindRange, "8.8.8.0/24"+evil, Out).withID(idN(52)),
		rule(Block, KindCountry, "XA"+evil, Out).withID(idN(53)),
	)
	in := goldenInputs()
	in.Lists["trackers"] = append(in.Lists["trackers"], "x.example.com"+evil)
	o := Generate(s, in)
	all := o.Anchor + strings.Join(o.Tables[TableOut], "\n") + strings.Join(o.Tables[TableIn], "\n")
	if strings.Contains(all, "pass") || strings.Contains(all, "quick all") {
		t.Fatalf("free text reached the pf output:\n%s", all)
	}
	for _, st := range o.Status[len(o.Status)-4:] {
		if st.Enforced || st.Reason != reasonInvalid {
			t.Errorf("unchecked rule %+v", st)
		}
	}
}

func TestGenerateCutsAtCap(t *testing.T) {
	// Two countries of 100,001 ranges each pass the table together, though
	// neither passes it alone.
	psA, psB := hostRanges(11, 0, MaxTableEntries/2+1), hostRanges(12, 0, MaxTableEntries/2+1)
	s := State{Version: 1, Enabled: true, Rules: []Rule{
		rule(Block, KindCountry, "XA", Out).withID(idN(0)),
		rule(Block, KindCountry, "XB", Out).withID(idN(2)),
		rule(Allow, KindIP, "12.255.255.255", Out).withID(idN(1)),
	}}
	o := Generate(s, Inputs{Country: func(c string) []netip.Prefix {
		if c == "XA" {
			return psA
		}
		return psB
	}})
	got := o.Tables[TableOut]
	if !o.Cut || len(got) != MaxTableEntries {
		t.Fatalf("cut %v, %d entries", o.Cut, len(got))
	}
	if got[len(got)-1] != "!12.255.255.255" {
		t.Errorf("the allow entry was cut: last %q", got[len(got)-1])
	}
	if o2 := Generate(goldenState(), goldenInputs()); o2.Cut {
		t.Error("small state cut")
	}
}

// hostRanges gives n host ranges 'first.a.b.c/32', counting from from.
func hostRanges(first byte, from, n int) []netip.Prefix {
	out := make([]netip.Prefix, 0, n)
	for i := from; i < from+n; i++ {
		out = append(out, netip.PrefixFrom(netip.AddrFrom4([4]byte{first, byte(i >> 16), byte(i >> 8), byte(i)}), 32))
	}
	return out
}

// namedLists makes a list of n names and a Resolved that gives each name one
// address of the first.x.x.x range, with the starting offset from.
func namedLists(prefix string, first byte, from, n int) ([]string, map[string]netip.Addr) {
	names := make([]string, 0, n)
	addrs := make(map[string]netip.Addr, n)
	for i := 0; i < n; i++ {
		name := fmt.Sprintf("%s%d.example.com", prefix, i)
		names = append(names, name)
		j := from + i
		addrs[name] = netip.AddrFrom4([4]byte{first, byte(j >> 16), byte(j >> 8), byte(j)})
	}
	return names, addrs
}

// cutScenario makes a rule set with the person's own country rule of ownN
// ranges, the malware list of malN names and the trackers list of trkN names,
// all blocking outgoing traffic to distinct addresses.
func cutScenario(ownN, malN, trkN int) (State, Inputs, []netip.Prefix) {
	own := hostRanges(11, 0, ownN)
	mal, malA := namedLists("m", 13, 0, malN)
	trk, trkA := namedLists("t", 14, 0, trkN)
	for k, v := range trkA {
		malA[k] = v
	}
	s := State{Version: 1, Enabled: true, Rules: []Rule{rule(Block, KindCountry, "XA", Out).withID(idN(0))},
		Lists: map[string]bool{"malware": true, "trackers": true, "phishing": false, "cryptomining": false, "geo-kp": false, "geo-ir": false}}
	in := Inputs{
		Country:  func(string) []netip.Prefix { return own },
		Lists:    map[string][]string{"malware": mal, "trackers": trk},
		Resolved: func(name string, _ bool) []netip.Addr { return []netip.Addr{malA[name]} },
	}
	return s, in, own
}

func findCut(o Output, id string) (CutSource, bool) {
	for _, c := range o.CutSources {
		if c.ID == id {
			return c, true
		}
	}
	return CutSource{}, false
}

func TestTableCutIsReportedPerSource(t *testing.T) {
	// 90,000 own + 60,000 malware + 60,000 trackers: 20,000 over the table.
	s, in, _ := cutScenario(90000, 60000, 60000)
	o := Generate(s, in)
	if !o.Cut || len(o.Tables[TableOut]) != MaxTableEntries {
		t.Fatalf("cut %v, %d entries", o.Cut, len(o.Tables[TableOut]))
	}
	c, ok := findCut(o, "trackers")
	if !ok || c.Kept != 40000 || c.Dropped != 20000 || c.Reason != "" || c.Name == "" {
		t.Errorf("trackers: %+v, %v", c, ok)
	}
	if len(o.CutSources) != 1 {
		t.Errorf("sources cut: %+v", o.CutSources)
	}
}

func TestTableCutSparesOwnRulesAndSecurityListsLast(t *testing.T) {
	// 140,000 own + 60,000 malware + 30,000 trackers: 40,000 over. The
	// trackers go first and whole, then the malware list loses the rest.
	s, in, own := cutScenario(140000, 60000, 30000)
	o := Generate(s, in)
	if _, ok := findCut(o, idN(0)); ok {
		t.Error("the person's own rule lost addresses before a list")
	}
	trk, _ := findCut(o, "trackers")
	mal, ok := findCut(o, "malware")
	if trk.Kept != 0 || trk.Dropped != 30000 || !ok || mal.Dropped != 10000 || mal.Kept != 50000 {
		t.Errorf("trackers %+v, malware %+v", trk, mal)
	}
	if len(o.CutSources) != 2 || o.CutSources[0].ID != "trackers" {
		t.Errorf("the first cut is not the other list: %+v", o.CutSources)
	}
	in2 := map[string]bool{}
	for _, e := range o.Tables[TableOut] {
		in2[e] = true
	}
	for _, p := range own {
		if !in2[p.Addr().String()] {
			t.Fatalf("own range %v is not in the table", p)
		}
	}
}

func TestNoCutMeansNoCutField(t *testing.T) {
	o := Generate(goldenState(), goldenInputs())
	if o.Cut || len(o.CutSources) != 0 {
		t.Errorf("cut %v, %+v", o.Cut, o.CutSources)
	}
	s, in, _ := cutScenario(10, 10, 10)
	if o := Generate(s, in); o.Cut || len(o.CutSources) != 0 {
		t.Errorf("small scenario cut: %v, %+v", o.Cut, o.CutSources)
	}
}

func TestTooLargeGeoTableIsNotLoadedInPart(t *testing.T) {
	big := hostRanges(11, 0, MaxTableEntries+1)
	s := State{Version: 1, Enabled: true, Rules: []Rule{
		rule(Block, KindCountry, "XA", Both).withID(idN(0)),
		rule(Block, KindCity, "XA/Big", Out).withID(idN(1)),
	}, Lists: listsOff()}
	o := Generate(s, Inputs{
		Country: func(string) []netip.Prefix { return big },
		City:    func(string, string) []netip.Prefix { return big },
	})
	for _, name := range []string{TableOut, TableIn} {
		if n := len(o.Tables[name]); n != 0 {
			t.Errorf("%s holds %d entries of a table that is too large", name, n)
		}
	}
	for i, id := range []string{idN(0), idN(1)} {
		c, ok := findCut(o, id)
		if !ok || c.Dropped != MaxTableEntries+1 || c.Kept != 0 || c.Reason != "too-large" {
			t.Errorf("rule %d: %+v, %v", i, c, ok)
		}
		if st := o.Status[i]; st.Enforced || st.Reason != reasonTooLarge {
			t.Errorf("rule %d status %+v", i, st)
		}
	}
	if len(o.Places) != 0 || o.Cut {
		t.Errorf("places %v, cut %v", o.Places, o.Cut)
	}
	// A table of exactly the limit loads whole.
	exact := hostRanges(11, 0, MaxTableEntries)
	o = Generate(State{Version: 1, Enabled: true, Rules: []Rule{rule(Block, KindCountry, "XA", Out).withID(idN(0))}, Lists: listsOff()},
		Inputs{Country: func(string) []netip.Prefix { return exact }})
	if len(o.Tables[TableOut]) != MaxTableEntries || len(o.CutSources) != 0 || o.Cut {
		t.Errorf("exact table: %d entries, %+v", len(o.Tables[TableOut]), o.CutSources)
	}
}

func TestTooLargeGeoTableLeavesTheRestLoaded(t *testing.T) {
	big := hostRanges(11, 0, MaxTableEntries+5)
	small := prefixes("8.8.0.0/16")
	s := State{Version: 1, Enabled: true, Rules: []Rule{
		rule(Block, KindCountry, "XA", Out).withID(idN(0)),
		rule(Block, KindCountry, "XB", Out).withID(idN(1)),
		rule(Block, KindIP, "203.0.113.7", Out).withID(idN(2)),
		rule(Block, KindPort, "tcp 25", Out).withID(idN(3)),
	}, Lists: map[string]bool{"geo-kp": true, "geo-ir": false}}
	o := Generate(s, Inputs{Country: func(c string) []netip.Prefix {
		switch c {
		case "XA", "KP":
			return big
		}
		return small
	}})
	want := []string{"8.8.0.0/16", "203.0.113.7"}
	if got := o.Tables[TableOut]; !slices.Equal(got, want) {
		t.Errorf("table %v, want %v", got, want)
	}
	if !strings.Contains(o.Anchor, "port 25\n") {
		t.Error("the port line is missing")
	}
	if !o.Status[1].Enforced || !o.Status[2].Enforced || !o.Status[3].Enforced || o.Status[0].Enforced {
		t.Errorf("status %+v", o.Status)
	}
	if _, ok := findCut(o, "geo-kp"); !ok {
		t.Errorf("the geography list is not reported: %+v", o.CutSources)
	}
	if len(o.CutSources) != 2 {
		t.Errorf("cut %+v", o.CutSources)
	}
}

func portDropped(o Output, d Direction, proto string, n int) bool {
	for _, l := range o.Ports {
		if l.Dir == d && l.Proto == proto && n >= l.Low && n <= l.High {
			return true
		}
	}
	return false
}

func TestNarrowerAllowPortBeatsWiderBlock(t *testing.T) {
	s := State{Version: 1, Enabled: true, Rules: []Rule{
		rule(Block, KindPort, "tcp 20-30", Out).withID(idN(0)),
		rule(Allow, KindPort, "tcp 25", Out).withID(idN(1)),
		rule(Allow, KindPort, "tcp 28-29", Out).withID(idN(2)),
	}, Lists: listsOff()}
	o := Generate(s, Inputs{})
	for _, w := range []string{"port 20:24\n", "port 26:27\n", "port 30\n"} {
		if !strings.Contains(o.Anchor, w) {
			t.Errorf("anchor lacks %q:\n%s", w, o.Anchor)
		}
	}
	if strings.Contains(o.Anchor, "20:30") || strings.Contains(o.Anchor, "pass") {
		t.Errorf("the whole range is still dropped, or a pass line was written:\n%s", o.Anchor)
	}
	want := []RuleStatus{{idN(0), true, reasonPartlyOpened}, {idN(1), true, reasonCancels}, {idN(2), true, reasonCancels}}
	if !reflect.DeepEqual(o.Status, want) {
		t.Errorf("status %+v", o.Status)
	}
	// A wider allow opens a narrower block, and says so.
	s.Rules = []Rule{rule(Block, KindPort, "tcp 25", Out).withID(idN(0)), rule(Allow, KindPort, "tcp 20-30", Out).withID(idN(1))}
	o = Generate(s, Inputs{})
	if len(o.Ports) != 0 || o.Status[0].Enforced || o.Status[0].Reason != reasonCancelled || !o.Status[1].Enforced {
		t.Errorf("ports %v, status %+v", o.Ports, o.Status)
	}
}

func TestNarrowerAllowOpensOnlyWhatItNames(t *testing.T) {
	blockApp := rule(Allow, KindPort, "tcp 26", Out).withID(idN(5))
	blockApp.App = testApp()
	off := rule(Allow, KindPort, "tcp 27", Out).withID(idN(6))
	off.Off = true
	s := State{Version: 1, Enabled: true, Rules: []Rule{
		rule(Block, KindPort, "tcp 20-30", Both).withID(idN(0)),
		rule(Allow, KindPort, "tcp 25", Out).withID(idN(1)),
		rule(Allow, KindPort, "udp 22", Both).withID(idN(2)),
		rule(Allow, KindPort, "tcp 31", Both).withID(idN(3)),
		blockApp, off,
	}, Lists: listsOff()}
	o := Generate(s, Inputs{})
	for _, c := range []struct {
		d     Direction
		proto string
		port  int
		want  bool
	}{
		{Out, "tcp", 25, false}, // the one the allow names
		{Out, "tcp", 24, true},  // the neighbours stay blocked
		{Out, "tcp", 26, true},
		{Out, "tcp", 20, true},
		{Out, "tcp", 30, true},
		{In, "tcp", 25, true},   // the allow is for out only
		{Out, "udp", 25, false}, // no block names udp
		{Out, "tcp", 22, true},  // an allow of another protocol opens nothing
		{Out, "tcp", 31, false}, // outside the block, nothing to open
		{Out, "tcp", 27, true},  // an allow that is off opens nothing
	} {
		if got := portDropped(o, c.d, c.proto, c.port); got != c.want {
			t.Errorf("%s %s %d: dropped %v, want %v", c.d, c.proto, c.port, got, c.want)
		}
	}
	if o.Status[4].Enforced || o.Status[4].Reason != reasonNeedsFilter {
		t.Errorf("an app allow reads as enforced: %+v", o.Status[4])
	}
	// The same through the Service, which answers from the same lines.
	sv := startWith(t, State{Version: 1, Enabled: true, Rules: []Rule{
		portRule(Block, "tcp 20-30", Both), portRule(Allow, "tcp 25", Out)}, Lists: map[string]bool{}})
	a := netip.MustParseAddr("93.184.216.34")
	for _, c := range []struct {
		port uint16
		dir  string
		want bool
	}{{25, "out", false}, {24, "out", true}, {26, "out", true}, {25, "in", true}} {
		if _, ok := sv.Blocked(a, c.port, "tcp", c.dir); ok != c.want {
			t.Errorf("Blocked %d %s: %v, want %v", c.port, c.dir, ok, c.want)
		}
	}
}

func TestGenerateNeverWritesPass(t *testing.T) {
	line := regexp.MustCompile(`^(#.*|table <preen_block_(out|in)> persist|` +
		`block drop out quick on ! lo0 from any to <preen_block_out>|` +
		`block drop in quick on ! lo0 proto tcp from <preen_block_in> to any flags S/SA|` +
		`block drop in quick on ! lo0 proto \{ udp icmp icmp6 gre esp ah sctp ipv6 ipencap \} from <preen_block_in> to any|` +
		`block drop (out|in) quick on ! lo0 proto (tcp|udp) from any to any port [0-9]+(:[0-9]+)?( flags S/SA)?)$`)
	s := goldenState()
	// Every allow, in every direction, still gives no pass line.
	for _, d := range []Direction{Out, In, Both} {
		s.Rules = append(s.Rules, rule(Allow, KindPort, "tcp 25", d).withID(NewID()),
			rule(Allow, KindIP, "1.1.1.1", d).withID(NewID()))
	}
	o := Generate(s, goldenInputs())
	if !strings.HasSuffix(o.Anchor, "\n") {
		t.Error("anchor does not end in a newline")
	}
	for _, l := range strings.Split(strings.TrimSuffix(o.Anchor, "\n"), "\n") {
		if strings.HasPrefix(l, "pass") || !line.MatchString(l) {
			t.Errorf("anchor line %q", l)
		}
	}
	for name, es := range o.Tables {
		for _, e := range es {
			e = strings.TrimPrefix(e, "!")
			if _, err := netip.ParsePrefix(e); err != nil {
				if _, err := netip.ParseAddr(e); err != nil {
					t.Errorf("%s entry %q", name, e)
				}
			}
		}
	}
}

// A DNS answer is the word of whoever runs the blocked name: it may not point
// a block at the local network, a DNS server or the gateway.
func TestGenerateDomainBlockSkipsLocalAndKept(t *testing.T) {
	s := State{Version: 1, Enabled: true, Lists: map[string]bool{"trackers": true}, Rules: []Rule{
		rule(Block, KindDomain, "tracker.example", Both).withID(idN(0)),
		rule(Block, KindHost, "a.tracker.example", Out).withID(idN(1)),
	}}
	in := Inputs{
		Resolved: func(n string, _ bool) []netip.Addr {
			if isGuardName(n) {
				return nil
			}
			return addrs("192.168.1.1", "1.1.1.1", "2606:4700:4700::1111", "93.184.216.34")
		},
		Lists: map[string][]string{"trackers": {"list.example"}},
		Keep:  addrs("1.1.1.1", "2606:4700:4700::1111"),
	}
	o := Generate(s, in)
	for _, name := range []string{TableOut, TableIn} {
		if !slices.Equal(o.Tables[name], []string{"93.184.216.34"}) {
			t.Errorf("%s = %v", name, o.Tables[name])
		}
	}
	// An allow rule may name a local address: it only opens.
	s.Rules = []Rule{rule(Allow, KindHost, "nas.example", Out).withID(idN(2))}
	s.Lists = nil
	in.Resolved = func(string, bool) []netip.Addr { return addrs("192.168.1.9") }
	if o := Generate(s, in); !slices.Equal(o.Tables[TableOut], []string{"!192.168.1.9"}) {
		t.Errorf("allow: %v", o.Tables[TableOut])
	}
}

func timedAllowAddrs(t *testing.T, scope string) []string {
	t.Helper()
	r := rule(Allow, KindDomain, "a.example.com", Out).withID(idN(0))
	r.Until, r.Scope = 4102444800, scope
	var asked []bool
	o := Generate(State{Version: 1, Enabled: true, Rules: []Rule{r}}, Inputs{Resolved: func(n string, sub bool) []netip.Addr {
		if isGuardName(n) {
			return nil
		}
		asked = append(asked, sub)
		if sub {
			return addrs("93.184.216.34", "93.184.216.99") // the name and a subdomain
		}
		return addrs("93.184.216.34")
	}})
	if len(asked) != 1 {
		t.Fatalf("asked %v", asked)
	}
	return o.Tables[TableOut]
}

func TestHostAllowDoesNotOpenSubdomains(t *testing.T) {
	got := timedAllowAddrs(t, ScopeHost)
	if !slices.Equal(got, []string{"!93.184.216.34"}) {
		t.Fatalf("a host allow passes %v", got)
	}
}

func TestDomainAllowStillCoversSubdomains(t *testing.T) {
	for _, scope := range []string{ScopeDomain, ""} {
		got := timedAllowAddrs(t, scope)
		if len(got) != 2 {
			t.Fatalf("scope %q passes %v", scope, got)
		}
	}
}
