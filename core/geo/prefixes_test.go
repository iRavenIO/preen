package geo

import (
	"net/netip"
	"slices"
	"testing"
)

// splitTable: US 8.8.0.0-8.8.255.255 in two entries; SE 9.0.0.0-9.0.2.255;
// US 2001:4860::/32; SE 2a00::-2a00:2:ffff:ffff:ffff:ffff:ffff:ffff.
func splitTable(t *testing.T) *Table {
	t.Helper()
	tb, err := ParseGeoIP(ipSpec{
		codes: []string{"ZZ", "US", "SE"},
		v4s:   []uint32{0, 0x08080000, 0x08088000, 0x08090000, 0x09000000, 0x09000300},
		v4i:   []uint8{0, 1, 1, 0, 2, 0},
		v6s:   []uint64{0, 0x2001486000000000, 0x2001486100000000, 0x2a00000000000000, 0x2a00000300000000},
		v6i:   []uint8{0, 1, 0, 2, 0},
	}.body())
	if err != nil {
		t.Fatal(err)
	}
	return tb
}

func prefixStrings(ps []netip.Prefix) []string {
	var out []string
	for _, p := range ps {
		out = append(out, p.String())
	}
	return out
}

func TestPrefixesSplitsRange(t *testing.T) {
	tb := splitTable(t)
	if got, want := prefixStrings(tb.Prefixes("SE")), []string{"9.0.0.0/23", "9.0.2.0/24", "2a00::/31", "2a00:2::/32"}; !slices.Equal(got, want) {
		t.Fatalf("SE = %v, want %v", got, want)
	}
	if got, want := prefixStrings(tb.Prefixes("US")), []string{"8.8.0.0/16", "2001:4860::/32"}; !slices.Equal(got, want) {
		t.Fatalf("US = %v, want %v", got, want)
	}
	// The whole space in one entry is one prefix each.
	whole, err := ParseGeoIP(ipSpec{codes: []string{"ZZ", "US"}, v4s: []uint32{0}, v4i: []uint8{1}, v6s: []uint64{0}, v6i: []uint8{1}}.body())
	if err != nil {
		t.Fatal(err)
	}
	if got, want := prefixStrings(whole.Prefixes("US")), []string{"0.0.0.0/0", "::/0"}; !slices.Equal(got, want) {
		t.Fatalf("whole = %v, want %v", got, want)
	}
	// An odd range: 1.0.0.1 to 1.0.0.6 is 1.0.0.1/32, 1.0.0.2/31, 1.0.0.4/31, 1.0.0.6/32.
	odd, err := ParseGeoIP(ipSpec{codes: []string{"ZZ", "SE"}, v4s: []uint32{0, 0x01000001, 0x01000007}, v4i: []uint8{0, 1, 0}, v6s: []uint64{0}, v6i: []uint8{0}}.body())
	if err != nil {
		t.Fatal(err)
	}
	if got, want := prefixStrings(odd.Prefixes("SE")), []string{"1.0.0.1/32", "1.0.0.2/31", "1.0.0.4/31", "1.0.0.6/32"}; !slices.Equal(got, want) {
		t.Fatalf("odd = %v, want %v", got, want)
	}
}

func TestPrefixesUnknownCode(t *testing.T) {
	tb := splitTable(t)
	for _, c := range []string{"FR", "ZZ", "se", "S", "SEE", ""} {
		if got := tb.Prefixes(c); got != nil {
			t.Errorf("Prefixes(%q) = %v, want nil", c, got)
		}
	}
	var nilTable *Table
	if got := nilTable.Prefixes("SE"); got != nil {
		t.Errorf("nil table = %v", got)
	}
}

func lastAddr(p netip.Prefix) netip.Addr {
	b := p.Addr().AsSlice()
	for i := p.Bits(); i < len(b)*8; i++ {
		b[i/8] |= 1 << (7 - i%8)
	}
	a, _ := netip.AddrFromSlice(b)
	return a
}

func TestPrefixesCoverExactlyTheRanges(t *testing.T) {
	tb := splitTable(t)
	for _, code := range []string{"US", "SE"} {
		ps := tb.Prefixes(code)
		for _, p := range ps {
			for _, a := range []netip.Addr{p.Addr(), lastAddr(p)} {
				if got, _ := tb.Lookup(a); got != code {
					t.Errorf("%s: %v looks up to %q", code, a, got)
				}
			}
		}
		// The address before the first prefix of each family and after the
		// last does not belong to the country, and the prefixes join up.
		for i, p := range ps {
			before, after := p.Addr().Prev(), lastAddr(p).Next()
			if i == 0 || ps[i-1].Addr().Is4() != p.Addr().Is4() {
				if got, _ := tb.Lookup(before); got == code {
					t.Errorf("%s: %v before %v looks up to the code", code, before, p)
				}
			} else if lastAddr(ps[i-1]).Next() != p.Addr() {
				t.Errorf("%s: gap between %v and %v", code, ps[i-1], p)
			}
			if i == len(ps)-1 || ps[i+1].Addr().Is4() != p.Addr().Is4() {
				if got, _ := tb.Lookup(after); got == code {
					t.Errorf("%s: %v after %v looks up to the code", code, after, p)
				}
			}
		}
	}
}
