package geo

import (
	"encoding/binary"
	"net/netip"
	"reflect"
	"strings"
	"testing"
)

type cityRec struct {
	code, name string
	lon, lat   int16
}

type citySpec struct {
	cities []cityRec
	v4s    []uint32
	v4c    []uint32
	v6s    []uint64
	v6c    []uint32
}

const none = -32768

// goodCities: 8.8.0.0/16 San Francisco (two entries), 9.0.0.0/24 Paris FR,
// 9.0.1.0/24 Berlin; 2001:4860::/32 San Francisco, 2a00::/16 München.
func goodCities() citySpec {
	return citySpec{
		cities: []cityRec{
			{"ZZ", "", none, none},
			{"BR", "São Paulo", -4663, -2355},
			{"DE", "Berlin", 1340, 5252},
			{"DE", "München", 1158, 4814},
			{"FR", "Paris", 235, 4886},
			{"FR", "Saint-Paris", 300, 4700},
			{"US", "Paris", none, none},
			{"US", "San Francisco", -12242, 3777},
		},
		v4s: []uint32{0, 0x08080000, 0x08088000, 0x08090000, 0x09000000, 0x09000100, 0x09000200},
		v4c: []uint32{0, 7, 7, 0, 4, 2, 0},
		v6s: []uint64{0, 0x2001486000000000, 0x2001486100000000, 0x2a00000000000000, 0x2a01000000000000},
		v6c: []uint32{0, 7, 0, 3, 0},
	}
}

// body writes the spec; recAt is where the cities begin.
func (s citySpec) body() []byte {
	pool := []byte{0}
	at := map[string]uint32{"": 0}
	for _, c := range s.cities {
		if _, ok := at[c.name]; !ok {
			at[c.name] = uint32(len(pool))
			pool = append(pool, byte(len(c.name)))
			pool = append(pool, c.name...)
		}
	}
	b := []byte("PCTY\x01" + "2026-12 ")
	b = binary.BigEndian.AppendUint32(b, uint32(len(s.cities)))
	b = binary.BigEndian.AppendUint32(b, uint32(len(pool)))
	b = binary.BigEndian.AppendUint32(b, uint32(len(s.v4s)))
	b = binary.BigEndian.AppendUint32(b, uint32(len(s.v6s)))
	for _, c := range s.cities {
		b = append(b, c.code...)
		b = binary.BigEndian.AppendUint32(b, at[c.name])
		b = binary.BigEndian.AppendUint16(b, uint16(c.lon))
		b = binary.BigEndian.AppendUint16(b, uint16(c.lat))
		b = append(b, 0, 0)
	}
	b = append(b, pool...)
	for _, v := range s.v4s {
		b = binary.BigEndian.AppendUint32(b, v)
	}
	b = appendNum3(b, s.v4c)
	for _, v := range s.v6s {
		b = binary.BigEndian.AppendUint64(b, v)
	}
	return appendNum3(b, s.v6c)
}

func mustCities(t *testing.T, s citySpec) *Cities {
	t.Helper()
	c, err := ParseCity(s.body())
	if err != nil {
		t.Fatalf("ParseCity: %v", err)
	}
	return c
}

func TestParseCityRoundTrip(t *testing.T) {
	c := mustCities(t, goodCities())
	if c.Month != "2026-12" || c.Count() != 8 {
		t.Fatalf("month %q, count %d", c.Month, c.Count())
	}
	if v4, v6 := c.Entries(); v4 != 7 || v6 != 5 {
		t.Errorf("entries = %d, %d", v4, v6)
	}
	for i, want := range goodCities().cities[1:] {
		got, ok := c.city(i + 1)
		if !ok || got.Country != want.code || got.Name != want.name || got.HasPoint != (want.lon != none) {
			t.Errorf("city %d = %+v, want %+v", i+1, got, want)
		}
		if got.HasPoint && (got.Lon != float64(want.lon)/100 || got.Lat != float64(want.lat)/100) {
			t.Errorf("city %d point = %v,%v", i+1, got.Lon, got.Lat)
		}
	}
}

func TestParseCityRefusesDamage(t *testing.T) {
	good := goodCities().body()
	recAt := cityHead
	poolAt := recAt + cityRecord*8
	set32 := func(b []byte, at int, v uint32) { binary.BigEndian.PutUint32(b[at:], v) }
	v4At := func() int { return len(good) - 11*5 - 7*7 }
	cases := []struct {
		name string
		edit func(citySpec) []byte
	}{
		{"short", func(citySpec) []byte { return good[:20] }},
		{"wrong size", func(citySpec) []byte { return append(append([]byte(nil), good...), 0) }},
		{"wrong magic", func(citySpec) []byte { b := append([]byte(nil), good...); b[0] = 'X'; return b }},
		{"offset past the pool", func(citySpec) []byte {
			b := append([]byte(nil), good...)
			set32(b, recAt+cityRecord*2+2, 5000)
			return b
		}},
		{"name runs past the pool", func(citySpec) []byte {
			b := append([]byte(nil), good...)
			b[v4At()-1] = 'x'                                       // last pool byte
			set32(b, recAt+cityRecord*7+2, uint32(v4At()-1-poolAt)) // point at it: length 'x' = 120
			return b
		}},
		{"starts not rising", func(s citySpec) []byte { s.v4s[2] = s.v4s[1]; return s.body() }},
		{"first start not 0", func(s citySpec) []byte { s.v6s[0] = 1; return s.body() }},
		{"city number too large", func(s citySpec) []byte { s.v4c[1] = 8; return s.body() }},
		{"bad point", func(s citySpec) []byte { s.cities[2].lat = 9001; return s.body() }},
		{"half a point", func(s citySpec) []byte { s.cities[2].lon = none; return s.body() }},
		{"control character in a name", func(s citySpec) []byte { s.cities[2].name = "Ber\nlin"; return s.body() }},
		{"name over 64 bytes", func(s citySpec) []byte { s.cities[7].name = "San Francisco" + strings.Repeat("o", 60); return s.body() }},
		{"empty name", func(s citySpec) []byte { s.cities[2].name = ""; return s.body() }},
		{"invalid UTF-8", func(s citySpec) []byte { s.cities[2].name = "Berl\xffn"; return s.body() }},
		{"unsorted cities", func(s citySpec) []byte { s.cities[2], s.cities[3] = s.cities[3], s.cities[2]; return s.body() }},
		{"a pair twice", func(s citySpec) []byte { s.cities[3] = s.cities[2]; return s.body() }},
		{"lower-case country", func(s citySpec) []byte { s.cities[2].code = "de"; return s.body() }},
		{"city 0 not unknown", func(s citySpec) []byte { s.cities[0].code = "AA"; return s.body() }},
		{"pool without the empty name", func(citySpec) []byte { b := append([]byte(nil), good...); b[poolAt] = 1; return b }},
		{"count over the limit", func(citySpec) []byte {
			b := append([]byte(nil), good...)
			set32(b, 13, maxCities+1)
			return b
		}},
		{"entries over the limit", func(citySpec) []byte {
			b := append([]byte(nil), good...)
			set32(b, 21, maxCityEntries+1)
			return b
		}},
		{"count zero", func(citySpec) []byte { b := append([]byte(nil), good...); set32(b, 13, 0); return b }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ParseCity(tc.edit(goodCities())); err == nil {
				t.Error("damaged table accepted")
			}
		})
	}
}

func TestCityLookupAndPrefixes(t *testing.T) {
	c := mustCities(t, goodCities())
	look := []struct {
		ip, country, name string
		point             bool
	}{
		{"8.8.8.8", "US", "San Francisco", true},
		{"8.8.200.1", "US", "San Francisco", true},
		{"9.0.0.5", "FR", "Paris", true},
		{"9.0.1.1", "DE", "Berlin", true},
		{"2001:4860::8888", "US", "San Francisco", true},
		{"2a00:1450::1", "DE", "München", true},
		{"::ffff:8.8.8.8", "US", "San Francisco", true},
	}
	for _, l := range look {
		got, ok := c.Lookup(netip.MustParseAddr(l.ip))
		if !ok || got.Country != l.country || got.Name != l.name || got.HasPoint != l.point {
			t.Errorf("Lookup(%s) = %+v, %v", l.ip, got, ok)
		}
	}
	for _, ip := range []string{"8.9.0.1", "10.0.0.1", "127.0.0.1", "192.168.1.1", "fe80::1", "9.0.2.1"} {
		if got, ok := c.Lookup(netip.MustParseAddr(ip)); ok {
			t.Errorf("Lookup(%s) = %+v, want none", ip, got)
		}
	}
	var nilC *Cities
	if _, ok := nilC.Lookup(netip.MustParseAddr("8.8.8.8")); ok {
		t.Error("nil table answered")
	}
	if i, ok := c.Find("US", "San Francisco"); !ok || i != 7 {
		t.Errorf("Find = %d, %v", i, ok)
	}
	for _, f := range [][2]string{{"US", "san francisco"}, {"GB", "Paris"}, {"ZZ", ""}, {"DE", "Bonn"}} {
		if _, ok := c.Find(f[0], f[1]); ok {
			t.Errorf("Find(%v) found", f)
		}
	}
	want := []netip.Prefix{netip.MustParsePrefix("8.8.0.0/16"), netip.MustParsePrefix("2001:4860::/32")}
	if got := c.Prefixes("US", "San Francisco"); !reflect.DeepEqual(got, want) {
		t.Errorf("Prefixes(SF) = %v, want %v", got, want)
	}
	if got := c.Prefixes("FR", "Paris"); !reflect.DeepEqual(got, []netip.Prefix{netip.MustParsePrefix("9.0.0.0/24")}) {
		t.Errorf("Prefixes(Paris) = %v", got)
	}
	if got := c.Prefixes("US", "Paris"); got != nil {
		t.Errorf("Prefixes of a city without ranges = %v", got)
	}
	if got := c.Prefixes("DE", "Bonn"); got != nil {
		t.Errorf("Prefixes of an unknown city = %v", got)
	}
}

func TestCitySearchOrderAndFold(t *testing.T) {
	c := mustCities(t, goodCities())
	names := func(cs []City) []string {
		var out []string
		for _, x := range cs {
			out = append(out, x.Country+"/"+x.Name)
		}
		return out
	}
	cases := []struct {
		q     string
		limit int
		want  []string
	}{
		{"paris", 20, []string{"FR/Paris", "US/Paris", "FR/Saint-Paris"}},
		{"PARIS", 2, []string{"FR/Paris", "US/Paris"}},
		{"munchen", 20, []string{"DE/München"}},
		{"MÜNCH", 20, []string{"DE/München"}},
		{"unch", 20, []string{"DE/München"}},
		{"SAO", 20, []string{"BR/São Paulo"}},
		{"sao paulo", 20, []string{"BR/São Paulo"}},
		{"S", 3, []string{"BR/São Paulo", "FR/Saint-Paris", "US/San Francisco"}},
		{"zzz", 20, nil},
		{"", 20, nil},
		{"paris", 0, nil},
	}
	for _, tc := range cases {
		if got := names(c.Search(tc.q, tc.limit)); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("Search(%q, %d) = %v, want %v", tc.q, tc.limit, got, tc.want)
		}
	}
	for in, want := range map[string]string{"Łódź": "lodz", "Đà Nẵng": "da nang", "Straße": "strasse", "Ålesund": "alesund", "Café": "cafe"} {
		if got := Fold(in); got != want {
			t.Errorf("Fold(%q) = %q, want %q", in, got, want)
		}
	}
}

// avgcSpec is a source table of the other app.
type avgcSpec struct {
	places []avgcRec
	v4s    []uint32
	v4p    []uint32
	v6s    []uint64
	v6p    []uint32
}

type avgcRec struct {
	code, region, city string
	lat, lon           int32
}

func (s avgcSpec) body() []byte {
	pool := []byte{0}
	at := map[string]uint32{"": 0}
	put := func(v string) {
		if _, ok := at[v]; !ok {
			at[v] = uint32(len(pool))
			pool = append(pool, byte(len(v)))
			pool = append(pool, v...)
		}
	}
	for _, p := range s.places {
		put(p.region)
		put(p.city)
	}
	b := []byte("AVGC\x01" + "2026-12 ")
	b = binary.BigEndian.AppendUint32(b, uint32(len(s.places)))
	b = binary.BigEndian.AppendUint32(b, uint32(len(pool)))
	b = binary.BigEndian.AppendUint32(b, uint32(len(s.v4s)))
	b = binary.BigEndian.AppendUint32(b, uint32(len(s.v6s)))
	for _, p := range s.places {
		b = append(b, p.code...)
		b = binary.BigEndian.AppendUint32(b, at[p.region])
		b = binary.BigEndian.AppendUint32(b, at[p.city])
		b = binary.BigEndian.AppendUint32(b, uint32(p.lat))
		b = binary.BigEndian.AppendUint32(b, uint32(p.lon))
	}
	b = append(b, pool...)
	for _, v := range s.v4s {
		b = binary.BigEndian.AppendUint32(b, v)
	}
	for _, v := range s.v4p {
		b = binary.BigEndian.AppendUint32(b, v)
	}
	for _, v := range s.v6s {
		b = binary.BigEndian.AppendUint64(b, v)
	}
	for _, v := range s.v6p {
		b = binary.BigEndian.AppendUint32(b, v)
	}
	return b
}

const avNone = -1 << 31

func goodAvgc() avgcSpec {
	return avgcSpec{
		places: []avgcRec{
			{"ZZ", "", "", avNone, avNone},
			{"US", "California", "San Francisco", 377000, -1224000}, // few addresses
			{"US", "Other", "San Francisco", 377749, -1224194},      // most addresses
			{"FR", "Ile", "", 488566, 23522},                        // no city name: city 0
			{"FR", "Ile", "Paris", avNone, avNone},                  // no point
			{"US", "Nowhere", "San Francisco", avNone, avNone},      // most of all, but no point
			{"DE", "Bayern", strings.Repeat("ü", 40), 481351, 115820},
		},
		v4s: []uint32{0, 0x08080000, 0x08080100, 0x08090000, 0x09000000, 0x09000100, 0x0a000000, 0x0b000000, 0x0c000000},
		v4p: []uint32{0, 1, 2, 0, 4, 3, 0, 5, 6},
		v6s: []uint64{0, 0x2a00000000000000, 0x2a01000000000000},
		v6p: []uint32{0, 4, 0},
	}
}

func TestBuildCityJoinsPlacesAndRanges(t *testing.T) {
	out, err := BuildCity(goodAvgc().body())
	if err != nil {
		t.Fatal(err)
	}
	c, err := ParseCity(out)
	if err != nil {
		t.Fatal(err)
	}
	// ZZ, DE long name, FR Paris, US San Francisco.
	if c.Count() != 4 || c.Month != "2026-12" {
		t.Fatalf("count %d month %q", c.Count(), c.Month)
	}
	// 0:0, 8.8.0.0 SF (two places joined), 8.9.0.0 none (city 0 joined with
	// 9.0.1.0 and 10.0.0.0? no: Paris lies between), 9.0.0.0 Paris, 9.0.1.0
	// none and 10.0.0.0 none joined, 11.0.0.0 SF, 12.0.0.0 DE.
	if v4, v6 := c.Entries(); v4 != 7 || v6 != 3 {
		t.Errorf("entries = %d, %d", v4, v6)
	}
	sf, ok := c.Lookup(netip.MustParseAddr("8.8.200.1"))
	if !ok || sf.Name != "San Francisco" || !sf.HasPoint || sf.Lon != -122.42 || sf.Lat != 37.77 {
		t.Errorf("SF = %+v, %v (want the point of the place with the most addresses that has one)", sf, ok)
	}
	if got, _ := c.Lookup(netip.MustParseAddr("11.1.1.1")); got.Name != "San Francisco" {
		t.Errorf("11.1.1.1 = %+v", got)
	}
	p, ok := c.Lookup(netip.MustParseAddr("9.0.0.1"))
	if !ok || p.Country != "FR" || p.Name != "Paris" || p.HasPoint {
		t.Errorf("Paris = %+v, %v", p, ok)
	}
	if _, ok := c.Lookup(netip.MustParseAddr("9.0.1.1")); ok {
		t.Error("a place without a city name got a city")
	}
	long, ok := c.Lookup(netip.MustParseAddr("12.0.0.1"))
	if !ok || len(long.Name) != 64 || long.Name != strings.Repeat("ü", 32) {
		t.Errorf("long name = %q (%d bytes)", long.Name, len(long.Name))
	}
	if got := c.Prefixes("US", "San Francisco"); len(got) != 2 || got[0] != netip.MustParsePrefix("8.8.0.0/16") || got[1] != netip.MustParsePrefix("11.0.0.0/8") {
		t.Errorf("SF prefixes = %v", got)
	}
	if got := c.Prefixes("FR", "Paris"); len(got) != 2 || got[1] != netip.MustParsePrefix("2a00::/16") {
		t.Errorf("Paris prefixes = %v", got)
	}
}

func TestBuildCityRefusesDamagedSource(t *testing.T) {
	good := goodAvgc().body()
	cases := []struct {
		name string
		edit func(avgcSpec) []byte
	}{
		{"short", func(avgcSpec) []byte { return good[:10] }},
		{"wrong magic", func(avgcSpec) []byte { b := append([]byte(nil), good...); b[3] = 'X'; return b }},
		{"wrong size", func(avgcSpec) []byte { return good[:len(good)-1] }},
		{"place number too large", func(s avgcSpec) []byte { s.v4p[2] = 7; return s.body() }},
		{"starts not rising", func(s avgcSpec) []byte { s.v4s[3] = s.v4s[2]; return s.body() }},
		{"first start not 0", func(s avgcSpec) []byte { s.v6s[0] = 5; return s.body() }},
		{"control character", func(s avgcSpec) []byte { s.places[4].city = "Pa\tris"; return s.body() }},
		{"invalid UTF-8", func(s avgcSpec) []byte { s.places[4].city = "Par\xc3"; return s.body() }},
		{"point off the globe", func(s avgcSpec) []byte { s.places[1].lat = 900001; return s.body() }},
		{"lower-case country", func(s avgcSpec) []byte { s.places[1].code = "us"; return s.body() }},
		{"name offset past the pool", func(avgcSpec) []byte {
			b := append([]byte(nil), good...)
			binary.BigEndian.PutUint32(b[avgcHead+avgcPlace*1+6:], 1<<20)
			return b
		}},
		{"place count over the limit", func(avgcSpec) []byte {
			b := append([]byte(nil), good...)
			binary.BigEndian.PutUint32(b[13:], maxSourcePlaces+1)
			return b
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := BuildCity(tc.edit(goodAvgc())); err == nil {
				t.Error("damaged source accepted")
			}
		})
	}
}

// bigCities has many cities, some with several entries in both families.
func bigCities() citySpec {
	s := citySpec{cities: []cityRec{{"ZZ", "", none, none}}}
	names := []string{"Alba", "Bonn", "Cairo", "Düsseldorf", "Paris", "Straße", "Évora", "Łódź"}
	for _, code := range []string{"AA", "BB", "CC"} {
		for _, n := range names {
			s.cities = append(s.cities, cityRec{code, n, 100, 200})
		}
	}
	// A city with no ranges is the last one of CC; the others rotate.
	cnt := len(s.cities) - 1
	var x uint32
	for i := 0; i < 60; i++ {
		s.v4s = append(s.v4s, x)
		x += 0x1000 + uint32(i)
		s.v4c = append(s.v4c, uint32(1+(i*7)%(cnt-1)))
	}
	s.v4c[0] = 0
	var y uint64
	for i := 0; i < 40; i++ {
		s.v6s = append(s.v6s, y)
		y += 0x0100000000000000
		s.v6c = append(s.v6c, uint32(1+(i*5)%(cnt-1)))
	}
	s.v6c[0] = 0
	return s
}

// plainPrefixes is the walk of the whole table per city.
func plainPrefixes(c *Cities, country, name string) []netip.Prefix {
	idx, ok := c.Find(country, name)
	if !ok {
		return nil
	}
	n4, n6 := c.Entries()
	return toPrefixes(
		ranges(n4, c.v4start, func(i int) bool { return c.v4num(i) == idx }, 1<<32-1),
		ranges(n6, c.v6start, func(i int) bool { return c.v6num(i) == idx }, ^uint64(0)))
}

func TestPrefixesDoesNotWalkTheTablePerCity(t *testing.T) {
	c := mustCities(t, bigCities())
	if c.walked.Load() != 0 {
		t.Fatal("the table was walked before any search")
	}
	c.Prefixes("AA", "Alba")
	first := c.walked.Load()
	n4, n6 := c.Entries()
	if first != int64(n4+n6) {
		t.Fatalf("the first city walked %d entries, want %d once", first, n4+n6)
	}
	for _, f := range [][2]string{{"BB", "Paris"}, {"CC", "Bonn"}, {"AA", "Alba"}, {"DE", "Nowhere"}} {
		c.Prefixes(f[0], f[1])
	}
	if got := c.walked.Load(); got != first {
		t.Errorf("more cities walked the table again: %d, want %d", got, first)
	}
}

func TestPrefixesGivesTheSameRangesAsBefore(t *testing.T) {
	for _, s := range []citySpec{goodCities(), bigCities()} {
		c := mustCities(t, s)
		for _, r := range s.cities {
			got, want := c.Prefixes(r.code, r.name), plainPrefixes(c, r.code, r.name)
			if !reflect.DeepEqual(got, want) {
				t.Errorf("Prefixes(%s, %s) = %v, want %v", r.code, r.name, got, want)
			}
		}
		for _, f := range [][2]string{{"DE", "Bonn"}, {"US", "san francisco"}, {"ZZ", ""}, {"X", "Y"}} {
			if got := c.Prefixes(f[0], f[1]); got != nil {
				t.Errorf("Prefixes(%v) = %v, want nil", f, got)
			}
		}
	}
	c := mustCities(t, goodCities())
	if got := c.Prefixes("US", "Paris"); got != nil {
		t.Errorf("a city with no ranges gave %v", got)
	}
	var nilC *Cities
	if got := nilC.Prefixes("US", "Paris"); got != nil {
		t.Errorf("nil table gave %v", got)
	}
}

// plainSearch is the search that folds every name on each call.
func plainSearch(c *Cities, query string, limit int) []City {
	q := Fold(query)
	if c == nil || q == "" || limit <= 0 {
		return nil
	}
	var starts, holds []City
	for i := 1; i < c.n && len(starts) < limit; i++ {
		_, off, _, _ := c.rec(i)
		name, ok := c.str(off)
		if !ok {
			continue
		}
		f := Fold(string(name))
		switch {
		case strings.HasPrefix(f, q):
		case len(holds) < limit && strings.Contains(f, q):
		default:
			continue
		}
		city, ok := c.city(i)
		if !ok {
			continue
		}
		if strings.HasPrefix(f, q) {
			starts = append(starts, city)
		} else {
			holds = append(holds, city)
		}
	}
	out := append(starts, holds...)
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

func TestCitySearchFoldsNamesOnce(t *testing.T) {
	c := mustCities(t, bigCities())
	c.Search("pa", 5)
	first := c.walked.Load()
	if first != int64(c.Count()) {
		t.Fatalf("the first search folded %d names, want %d", first, c.Count())
	}
	for _, q := range []string{"bonn", "ALBA", "x", "ss", "lodz"} {
		c.Search(q, 3)
	}
	if got := c.walked.Load(); got != first {
		t.Errorf("later searches folded names again: %d, want %d", got, first)
	}
}

func TestCitySearchGivesTheSameResultsAsBefore(t *testing.T) {
	for _, s := range []citySpec{goodCities(), bigCities()} {
		c := mustCities(t, s)
		for _, q := range []string{"paris", "PARIS", "munchen", "MÜNCH", "unch", "sao", "s", "a", "lodz", "strasse", "evora", "zzz", "", "  ", "-"} {
			for _, limit := range []int{-1, 0, 1, 2, 3, 7, 100} {
				got, want := c.Search(q, limit), plainSearch(c, q, limit)
				if !reflect.DeepEqual(got, want) {
					t.Errorf("Search(%q, %d) = %v, want %v", q, limit, got, want)
				}
			}
		}
	}
}

func TestCitySearchAndPrefixesAreSafeConcurrently(t *testing.T) {
	c := mustCities(t, bigCities())
	done := make(chan struct{})
	for i := 0; i < 8; i++ {
		go func() {
			c.Search("a", 5)
			c.Prefixes("BB", "Paris")
			done <- struct{}{}
		}()
	}
	for i := 0; i < 8; i++ {
		<-done
	}
}
