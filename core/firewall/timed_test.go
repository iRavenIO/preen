package firewall

import (
	"net/netip"
	"os"
	"slices"
	"strings"
	"testing"
)

// tableBlocks says whether pf blocks addr by this table: the most specific
// entry that holds addr decides, and a negated one does not match.
func tableBlocks(table []string, addr string) bool {
	a := netip.MustParseAddr(addr)
	best, blocked := -1, false
	for _, e := range table {
		neg := strings.HasPrefix(e, "!")
		e = strings.TrimPrefix(e, "!")
		p, err := netip.ParsePrefix(e)
		if err != nil {
			x := netip.MustParseAddr(e)
			p = netip.PrefixFrom(x, x.BitLen())
		}
		if p.Contains(a) && p.Bits() > best {
			best, blocked = p.Bits(), !neg
		}
	}
	return blocked
}

func timedAllow(k Kind, v string, until int64) Rule {
	r := rule(Allow, k, v, Both)
	r.Until = until
	return r
}

func TestRuleUntilOnlyOnAllowDomainOrAddress(t *testing.T) {
	const until = 2_000_000_000
	good := []Rule{timedAllow(KindDomain, "example.com", until), timedAllow(KindIP, "93.184.216.34", until)}
	for _, r := range good {
		if _, err := r.withID(idN(0)).Normalized(); err != nil {
			t.Errorf("%v: %v", r, err)
		}
	}
	withApp := timedAllow(KindDomain, "example.com", until)
	withApp.App = &App{BundleID: "com.example.a", Name: "A"}
	bad := []Rule{
		{Action: Block, Kind: KindDomain, Value: "example.com", Direction: Out, Until: until},
		{Action: Block, Kind: KindIP, Value: "93.184.216.34", Direction: Out, Until: until},
		timedAllow(KindHost, "a.example.com", until),
		timedAllow(KindRange, "93.184.216.0/24", until),
		timedAllow(KindPort, "tcp 443", until),
		timedAllow(KindCountry, "SE", until),
		timedAllow(KindCity, "SE/Stockholm", until),
		withApp,
	}
	for _, r := range bad {
		_, err := r.withID(idN(0)).Normalized()
		if err == nil || err.Error() != "firewall: "+TextUntilShape {
			t.Errorf("%v: %v", r, err)
		}
	}
	neg := timedAllow(KindDomain, "example.com", -5)
	if _, err := neg.withID(idN(0)).Normalized(); err == nil {
		t.Error("a negative end time was taken")
	}
	// A file that holds a timed block is refused as a whole.
	dir := t.TempDir()
	path := dir + "/firewall.json"
	body := `{"version":1,"enabled":true,"rules":[{"id":"` + idN(0) + `","action":"block","kind":"domain","value":"example.com","direction":"out","until":2000000000}],"lists":{}}`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil {
		t.Error("a timed block rule was loaded")
	}
}

func TestRuleSetSkipsExpiredRule(t *testing.T) {
	s := State{Version: 1, Enabled: true, Lists: listsOff(), Rules: []Rule{
		rule(Block, KindIP, "93.184.216.34", Both).withID(idN(0)),
		timedAllow(KindIP, "93.184.216.34", 1000).withID(idN(1)),
	}}
	in := goldenInputs()
	in.Now = 999
	o := Generate(s, in)
	if got := o.Tables[TableOut]; !slices.Equal(got, []string{"!93.184.216.34"}) {
		t.Fatalf("before the end: %v", got)
	}
	for _, now := range []int64{1000, 5000} {
		in.Now = now
		o = Generate(s, in)
		if got := o.Tables[TableOut]; !slices.Equal(got, []string{"93.184.216.34"}) {
			t.Errorf("at %d: %v", now, got)
		}
		if st := o.Status[1]; st.Enforced || st.Reason != reasonExpired {
			t.Errorf("at %d: status %+v", now, st)
		}
	}
	// With no Now the package's clock decides.
	defer setClock(func() int64 { return 1001 }, nil)()
	if got := Generate(s, goldenInputs()).Tables[TableOut]; !slices.Equal(got, []string{"93.184.216.34"}) {
		t.Errorf("by the clock: %v", got)
	}
}

func TestTimedAllowWinsOverBlockList(t *testing.T) {
	s := State{Version: 1, Enabled: true, Lists: map[string]bool{"trackers": true}, Rules: []Rule{
		timedAllow(KindDomain, "ads.example", 5000).withID(idN(0)),
	}}
	in := Inputs{Now: 100,
		Lists: map[string][]string{"trackers": {"ads.example", "other.example"}},
		Resolved: func(name string, _ bool) []netip.Addr {
			switch name {
			case "ads.example":
				return addrs("93.184.216.34")
			case "other.example":
				return addrs("93.184.216.35")
			}
			return nil
		}}
	o := Generate(s, in)
	if tableBlocks(o.Tables[TableOut], "93.184.216.34") {
		t.Errorf("the timed allow lost to the list: %v", o.Tables[TableOut])
	}
	if !tableBlocks(o.Tables[TableOut], "93.184.216.35") {
		t.Errorf("the rest of the list was opened: %v", o.Tables[TableOut])
	}
	in.Now = 5000
	if o := Generate(s, in); !tableBlocks(o.Tables[TableOut], "93.184.216.34") {
		t.Errorf("after the end the list does not block: %v", o.Tables[TableOut])
	}
}

func TestTimedAllowWinsOverBlockRule(t *testing.T) {
	for _, k := range []Kind{KindDomain, KindIP} {
		v := "example.com"
		if k == KindIP {
			v = "93.184.216.34"
		}
		s := State{Version: 1, Enabled: true, Lists: listsOff(), Rules: []Rule{
			rule(Block, k, v, Both).withID(idN(0)),
			timedAllow(k, v, 5000).withID(idN(1)),
		}}
		in := Inputs{Now: 100, Resolved: func(string, bool) []netip.Addr { return addrs("93.184.216.34") }}
		o := Generate(s, in)
		for _, name := range []string{TableOut, TableIn} {
			if tableBlocks(o.Tables[name], "93.184.216.34") {
				t.Errorf("%s %s: the block rule won: %v", k, name, o.Tables[name])
			}
		}
	}
}

func TestTimedAllowWinsOverCountry(t *testing.T) {
	s := State{Version: 1, Enabled: true, Lists: geoOff(), Rules: []Rule{
		rule(Block, KindCountry, "SE", Both).withID(idN(0)),
		cityRule(idN(1), "SE/Stockholm", Both),
		timedAllow(KindIP, "81.224.1.1", 5000).withID(idN(2)),
		timedAllow(KindDomain, "shop.example", 5000).withID(idN(3)),
	}}
	in := geoInputs()
	in.Now = 100
	in.Resolved = func(string, bool) []netip.Addr { return addrs("81.230.0.9") }
	o := Generate(s, in)
	for _, name := range []string{TableOut, TableIn} {
		for _, a := range []string{"81.224.1.1", "81.230.0.9"} {
			if tableBlocks(o.Tables[name], a) {
				t.Errorf("%s %s: the place won: %v", name, a, o.Tables[name])
			}
		}
		// Nothing else of the country or the city is opened.
		for _, a := range []string{"81.224.1.2", "81.230.0.10", "81.239.255.1"} {
			if !tableBlocks(o.Tables[name], a) {
				t.Errorf("%s %s was opened: %v", name, a, o.Tables[name])
			}
		}
	}
	if got := placeCodes(o.Places); !slices.Contains(got, "SE=") {
		t.Errorf("the country is no longer listed as blocked: %v", got)
	}
	// A geography list is the same as a country rule.
	s = State{Version: 1, Enabled: true, Lists: geoOff(), Rules: []Rule{timedAllow(KindIP, "175.45.176.9", 5000).withID(idN(0))}}
	s.Lists["geo-kp"] = true
	o = Generate(s, Inputs{Now: 100, Country: geoInputs().Country})
	if tableBlocks(o.Tables[TableOut], "175.45.176.9") || !tableBlocks(o.Tables[TableOut], "175.45.176.10") {
		t.Errorf("geography list: %v", o.Tables[TableOut])
	}
}

func TestReadDropsExpiredRule(t *testing.T) {
	path := t.TempDir() + "/firewall.json"
	defer setClock(func() int64 { return 1000 }, nil)()
	st := State{Version: 1, Enabled: true, Lists: map[string]bool{}, Rules: []Rule{
		timedAllow(KindIP, "93.184.216.34", 1100).withID(idN(0)),
		timedAllow(KindDomain, "example.com", 1500).withID(idN(1)),
		rule(Block, KindIP, "8.8.8.8", Out).withID(idN(2)),
	}}
	if err := Save(path, st); err != nil {
		t.Fatal(err)
	}
	got, err := Load(path)
	if err != nil || len(got.Rules) != 3 {
		t.Fatalf("before: %v %v", got.Rules, err)
	}
	setClock(func() int64 { return 1100 }, nil)
	got, err = Load(path)
	if err != nil || len(got.Rules) != 2 || got.Rules[0].ID != idN(1) || got.Rules[1].ID != idN(2) {
		t.Fatalf("after: %v %v", got.Rules, err)
	}
	// The file still holds it until the next write, which leaves it out.
	b, _ := os.ReadFile(path)
	if !strings.Contains(string(b), "93.184.216.34") {
		t.Fatal("the read wrote the file")
	}
	if _, err := Edit(path, func(s State) (State, error) { s.Enabled = false; return s, nil }); err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(path)
	if strings.Contains(string(b), "93.184.216.34") || !strings.Contains(string(b), `"until": 1500`) {
		t.Fatalf("the next write kept it:\n%s", b)
	}
}
