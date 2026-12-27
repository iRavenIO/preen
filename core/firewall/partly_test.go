package firewall

import (
	"net/netip"
	"testing"
)

func TestCoversARange(t *testing.T) {
	for name, c := range map[string]struct {
		entries         []string
		p               string
		dropped, passed bool
	}{
		"whole":                     {[]string{"10.0.0.0/8"}, "10.1.0.0/16", true, false},
		"none":                      {nil, "10.0.0.0/8", false, true},
		"cancelled":                 {[]string{"!10.0.0.0/8"}, "10.0.0.0/8", false, true},
		"first address only passes": {[]string{"10.0.0.0/8", "!10.0.0.0/32"}, "10.0.0.0/8", true, true},
		"a part inside":             {[]string{"10.1.2.0/24"}, "10.0.0.0/8", true, true},
		"allow inside an allow":     {[]string{"!10.1.0.0/16"}, "10.0.0.0/8", false, true},
		"halves allowed":            {[]string{"10.0.0.0/8", "!10.0.0.0/9", "!10.128.0.0/9"}, "10.0.0.0/8", false, true},
		"halves blocked":            {[]string{"10.0.0.0/9", "10.128.0.0/9"}, "10.0.0.0/8", true, false},
		"v6":                        {[]string{"2001:db8::/32", "!2001:db8:ffff::/48"}, "2001:db8::/32", true, true},
	} {
		d, o := newTableIndex(c.entries).covers(netip.MustParsePrefix(c.p))
		if d != c.dropped || o != c.passed {
			t.Errorf("%s: dropped %v passed %v", name, d, o)
		}
	}
}

// An allow that takes out the first address of a country's range leaves the
// rest dropped: the place stays listed, as partly blocked.
func TestPlacePartlyBlocked(t *testing.T) {
	in := geoInputs()
	in.Country = func(code string) []netip.Prefix {
		if code == "SE" {
			return prefixes("81.224.0.0/16")
		}
		return nil
	}
	st := State{Version: 1, Enabled: true, Lists: geoOff(), Rules: []Rule{
		{ID: idN(0), Action: Block, Kind: KindCountry, Value: "SE", Direction: Out},
	}}
	got := Generate(st, in).Places
	if len(got) != 1 || got[0].Partly {
		t.Fatalf("all blocked: %+v", got)
	}
	st.Rules = append(st.Rules, Rule{ID: idN(1), Action: Allow, Kind: KindIP, Value: "81.224.0.0", Direction: Out})
	got = Generate(st, in).Places
	if len(got) != 1 || !got[0].Partly {
		t.Fatalf("one address allowed: %+v", got)
	}
}
