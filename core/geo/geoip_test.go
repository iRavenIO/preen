package geo

import (
	"encoding/binary"
	"os"
	"testing"
)

func mustTable(t *testing.T, s ipSpec) *Table {
	t.Helper()
	tb, err := ParseGeoIP(s.body())
	if err != nil {
		t.Fatal(err)
	}
	return tb
}

func TestLookupV4RangeStartsEndsGaps(t *testing.T) {
	tb := mustTable(t, goodIP())
	cases := []struct {
		ip   string
		want string
		ok   bool
	}{
		{"8.8.0.0", "US", true},        // range start
		{"8.8.8.8", "US", true},        // inside
		{"8.8.255.255", "US", true},    // range end
		{"8.9.0.0", "", false},         // gap (index 0)
		{"8.7.255.255", "", false},     // just before
		{"9.0.0.0", "SE", true},        // next range start
		{"9.255.255.255", "SE", true},  // next range end
		{"10.0.0.1", "", false},        // gap and private
		{"11.1.1.1", "", false},        // beyond the last start: index 0
		{"::ffff:8.8.8.8", "US", true}, // v4-mapped
	}
	for _, c := range cases {
		got, ok := tb.Lookup(addr(c.ip))
		if got != c.want || ok != c.ok {
			t.Errorf("%s: got %q,%v want %q,%v", c.ip, got, ok, c.want, c.ok)
		}
	}
}

func TestLookupV6(t *testing.T) {
	tb := mustTable(t, goodIP())
	cases := []struct {
		ip   string
		want string
		ok   bool
	}{
		{"2001:4860::", "US", true},
		{"2001:4860:0:ffff:ffff:ffff:ffff:ffff", "US", true},
		{"2001:4861::1", "", false},
		{"2a00::1", "SE", true},
		{"2a00:ffff:ffff:ffff:ffff:ffff:ffff:ffff", "SE", true},
		{"2a01::1", "", false},
		{"2001:4860::1%en0", "US", true},
	}
	for _, c := range cases {
		got, ok := tb.Lookup(addr(c.ip))
		if got != c.want || ok != c.ok {
			t.Errorf("%s: got %q,%v want %q,%v", c.ip, got, ok, c.want, c.ok)
		}
	}
}

// A table that covers everything must still give no country for local
// addresses.
func TestLookupLocalAddressesHaveNoCountry(t *testing.T) {
	s := ipSpec{codes: []string{"ZZ", "US"}, v4s: []uint32{0}, v4i: []uint8{1}, v6s: []uint64{0}, v6i: []uint8{1}}
	tb := mustTable(t, s)
	for _, ip := range []string{"127.0.0.1", "10.1.2.3", "172.16.0.1", "192.168.1.1", "169.254.1.1", "100.64.0.1",
		"0.0.0.0", "224.0.0.1", "255.255.255.255", "240.0.0.1", "198.18.0.1", "::1", "::", "fe80::1", "fc00::1", "fd12::1",
		"ff02::1", "192.0.2.1", "198.51.100.1", "203.0.113.1", "192.88.99.1", "2001:2::1", "100::1", "::ffff:192.168.0.1", "::ffff:127.0.0.1", "64:ff9b::808:808", "2001:db8::1"} {
		if c, ok := tb.Lookup(addr(ip)); ok {
			t.Errorf("%s: got country %q", ip, c)
		}
	}
	for _, ip := range []string{"8.8.8.8", "2001:4860::1", "1.1.1.1"} {
		if c, ok := tb.Lookup(addr(ip)); !ok || c != "US" {
			t.Errorf("%s: got %q,%v", ip, c, ok)
		}
	}
}

func TestLookupInvalidAndNil(t *testing.T) {
	var tb *Table
	if _, ok := tb.Lookup(addr("8.8.8.8")); ok {
		t.Error("nil table gave a country")
	}
	tb = mustTable(t, goodIP())
	if _, ok := tb.Lookup(netipAddr{}); ok {
		t.Error("zero address gave a country")
	}
}

func TestParseGeoIPFields(t *testing.T) {
	tb := mustTable(t, goodIP())
	if tb.Month != "2026-12" || tb.Countries() != 3 {
		t.Errorf("month %q countries %d", tb.Month, tb.Countries())
	}
	if a, b := tb.Entries(); a != 5 || b != 5 {
		t.Errorf("entries %d %d", a, b)
	}
}

func TestParseGeoIPRefusesDamage(t *testing.T) {
	good := goodIP().body()
	mut := func(f func(s *ipSpec)) []byte { s := goodIP(); f(&s); return s.body() }
	cases := map[string][]byte{
		"empty":            nil,
		"short header":     good[:10],
		"bad magic":        append([]byte("XXXX"), good[4:]...),
		"bad version":      append(append([]byte{}, good[:4]...), append([]byte{9}, good[5:]...)...),
		"truncated":        good[:len(good)-1],
		"trailing byte":    append(append([]byte{}, good...), 0),
		"cut in codes":     good[:17],
		"zero countries":   mut(func(s *ipSpec) { s.codes = nil; s.v4i = []uint8{0, 0, 0, 0, 0}; s.v6i = []uint8{0, 0, 0, 0, 0} }),
		"lowercase code":   mut(func(s *ipSpec) { s.codes[1] = "us" }),
		"first not ZZ":     mut(func(s *ipSpec) { s.codes[0] = "AA" }),
		"v4 unsorted":      mut(func(s *ipSpec) { s.v4s[2], s.v4s[3] = s.v4s[3], s.v4s[2] }),
		"v4 repeated":      mut(func(s *ipSpec) { s.v4s[2] = s.v4s[1] }),
		"v4 first not 0":   mut(func(s *ipSpec) { s.v4s[0] = 1 }),
		"v6 unsorted":      mut(func(s *ipSpec) { s.v6s[1], s.v6s[2] = s.v6s[2], s.v6s[1] }),
		"v6 repeated":      mut(func(s *ipSpec) { s.v6s[3] = s.v6s[2] }),
		"v6 first not 0":   mut(func(s *ipSpec) { s.v6s[0] = 5 }),
		"v4 index too big": mut(func(s *ipSpec) { s.v4i[1] = 3 }),
		"v6 index too big": mut(func(s *ipSpec) { s.v6i[1] = 200 }),
		"no v4 entries":    mut(func(s *ipSpec) { s.v4s, s.v4i = nil, nil }),
		"month control":    append(append(append([]byte{}, good[:5]...), []byte("2026\x00-12")...), good[13:]...),
	}
	for name, b := range cases {
		if tb, err := ParseGeoIP(b); err == nil || tb != nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestParseGeoIPCaps(t *testing.T) {
	// A header that claims far more entries than the body holds.
	b := goodIP().body()
	o := 15 + 2*3
	binary.BigEndian.PutUint32(b[o:], 0xffffffff)
	if _, err := ParseGeoIP(b); err == nil {
		t.Error("huge v4 count accepted")
	}
	b = goodIP().body()
	binary.BigEndian.PutUint32(b[o+4:], maxV6+1)
	if _, err := ParseGeoIP(b); err == nil {
		t.Error("v6 count above the cap accepted")
	}
	b = goodIP().body()
	binary.BigEndian.PutUint16(b[13:], 257)
	if _, err := ParseGeoIP(b); err == nil {
		t.Error("257 countries accepted")
	}
	if _, err := ParseGeoIP(make([]byte, MaxGeoIPBody+1)); err == nil {
		t.Error("oversized body accepted")
	}
}

// The real table, when the maker has it, parses and answers.
func TestRealTable(t *testing.T) {
	p := os.Getenv("PREEN_GEOIP_SAMPLE")
	if p == "" {
		t.Skip("PREEN_GEOIP_SAMPLE is not set")
	}
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	tb, err := ParseGeoIP(b)
	if err != nil {
		t.Fatal(err)
	}
	if c, ok := tb.Lookup(addr("8.8.8.8")); !ok || c != "US" {
		t.Errorf("8.8.8.8: %q %v", c, ok)
	}
}

func FuzzParseGeoIP(f *testing.F) {
	g := goodIP().body()
	f.Add(g)
	f.Add(g[:20])
	f.Add([]byte("AVGI\x01"))
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, b []byte) {
		tb, err := ParseGeoIP(b)
		if err != nil {
			return
		}
		tb.Lookup(addr("8.8.8.8"))
		tb.Lookup(addr("2001:4860::1"))
	})
}

func bigIP(v4, v6 int) []byte {
	s := ipSpec{codes: []string{"ZZ", "US"}}
	for i := 0; i < v4; i++ {
		s.v4s = append(s.v4s, uint32(i))
		s.v4i = append(s.v4i, uint8(i%2))
	}
	for i := 0; i < v6; i++ {
		s.v6s = append(s.v6s, uint64(i))
		s.v6i = append(s.v6i, uint8(i%2))
	}
	return s.body()
}

// The entry caps hold on bodies that really have that many entries.
func TestParseGeoIPCapsOnFullSizeBodies(t *testing.T) {
	if _, err := ParseGeoIP(bigIP(maxV4, 1)); err != nil {
		t.Errorf("IPv4 at the cap refused: %v", err)
	}
	if _, err := ParseGeoIP(bigIP(maxV4+1, 1)); err == nil {
		t.Error("IPv4 above the cap accepted")
	}
	if _, err := ParseGeoIP(bigIP(1, maxV6+1)); err == nil {
		t.Error("IPv6 above the cap accepted")
	}
}
