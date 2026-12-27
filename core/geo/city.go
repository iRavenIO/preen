package geo

import (
	"bytes"
	"encoding/binary"
	"net/netip"
	"sort"
	"sync"
	"sync/atomic"
	"unicode/utf8"
)

// Limits of a city table (data kind geocity). The real table holds about 180
// thousand cities and a few million entries per family.
const (
	maxCities      = 1_000_000
	maxCityEntries = 8_000_000
	// MaxCityName is the longest city name in bytes.
	MaxCityName = 64
	// MaxCityBody is the largest geocity body that is read.
	MaxCityBody = 128 << 20
)

const (
	cityMagic   = "PCTY"
	cityVersion = 1
	cityHead    = len(cityMagic) + 1 + monthLen + 16
	cityRecord  = 12
	// noPoint marks a city without a point, in both of its numbers.
	noPoint = -32768
)

// City is one city of the table. Lon and Lat are in degrees and mean something
// only when HasPoint is true.
type City struct {
	Country, Name string
	Lon, Lat      float64
	HasPoint      bool
}

// Cities is a parsed city table. It keeps slices of the body it was parsed
// from and copies nothing large: the body may be a read-only memory map. Every
// read checks its bounds again, so a body that changes after the parse gives
// wrong answers at worst, never a crash.
type Cities struct {
	// Month is the DB-IP month the table was made from, such as "2026-12".
	Month string
	n     int
	recs  []byte
	pool  []byte
	v4s   []byte
	v4c   []byte
	v6s   []byte
	v6c   []byte

	// The index of the entries by city and the folded names are built on first
	// use, once per parsed table.
	idxOnce  sync.Once
	idx4     cityIndex
	idx6     cityIndex
	foldOnce sync.Once
	foldBuf  []byte
	foldOffs []uint32

	// walked counts the table entries and names the lazy builds visited. Tests
	// read it to prove that a build runs once.
	walked atomic.Int64
}

// cityIndex lists the entries of one family by city: the entries of city k are
// at[from[k]:from[k+1]], in rising order.
type cityIndex struct {
	from []uint32
	at   []uint32
}

// ParseCity checks and reads a geocity body. Layout, all numbers big endian:
// "PCTY", version 1, 8 ASCII bytes with the month, u32 city count, u32 pool
// size, u32 IPv4 count, u32 IPv6 count; the cities, 12 bytes each (country,
// two letters; u32 offset of the name in the pool; longitude and latitude as
// i16 in hundredths of a degree, -32768 in both for none), sorted by country
// and then name, each pair once; the pool (a length byte and UTF-8 bytes per
// name, the empty name at offset 0); the IPv4 starts (u32, strictly rising, the
// first 0) and their city numbers (3 bytes each); the IPv6 starts (the top 64
// bits, u64) and their city numbers. City 0 is "unknown": country ZZ, the empty
// name and no point. The body has exactly the size the header gives.
func ParseCity(b []byte) (*Cities, error) {
	if len(b) > MaxCityBody {
		return nil, bad("the city table is too large")
	}
	if len(b) < cityHead {
		return nil, errShort
	}
	if string(b[:4]) != cityMagic {
		return nil, bad("not a city table")
	}
	if b[4] != cityVersion {
		return nil, bad("unknown city table version %d", b[4])
	}
	month, err := cleanMonth(b[5 : 5+monthLen])
	if err != nil {
		return nil, err
	}
	n := uint64(binary.BigEndian.Uint32(b[13:]))
	poolSize := uint64(binary.BigEndian.Uint32(b[17:]))
	c4 := uint64(binary.BigEndian.Uint32(b[21:]))
	c6 := uint64(binary.BigEndian.Uint32(b[25:]))
	if n < 1 || n > maxCities {
		return nil, bad("city count %d is not valid", n)
	}
	if c4 < 1 || c4 > maxCityEntries || c6 < 1 || c6 > maxCityEntries {
		return nil, bad("entry counts are not valid")
	}
	if poolSize < 1 || poolSize > MaxCityBody {
		return nil, bad("pool size %d is not valid", poolSize)
	}
	// Every term is below 2^30, so the sum cannot overflow.
	need := uint64(cityHead) + cityRecord*n + poolSize + 7*c4 + 11*c6
	if uint64(len(b)) != need {
		return nil, bad("the size does not match the header")
	}
	c := &Cities{Month: month, n: int(n)}
	off := cityHead
	cut := func(k uint64) []byte {
		s := b[off : off+int(k) : off+int(k)]
		off += int(k)
		return s
	}
	c.recs = cut(cityRecord * n)
	c.pool = cut(poolSize)
	c.v4s = cut(4 * c4)
	c.v4c = cut(3 * c4)
	c.v6s = cut(8 * c6)
	c.v6c = cut(3 * c6)
	if c.pool[0] != 0 {
		return nil, bad("the pool does not begin with the empty name")
	}
	if err := c.checkCities(); err != nil {
		return nil, err
	}
	if err := c.checkStarts(); err != nil {
		return nil, err
	}
	return c, nil
}

func (c *Cities) checkCities() error {
	code, off, lon, lat := c.rec(0)
	if string(code) != "ZZ" || off != 0 || lon != noPoint || lat != noPoint {
		return bad("city 0 must be ZZ with the empty name and no point")
	}
	var prevCode, prevName []byte
	for i := 1; i < c.n; i++ {
		code, off, lon, lat := c.rec(i)
		if !upper(code[0]) || !upper(code[1]) || string(code) == "ZZ" {
			return bad("city %d: the country is not two capital letters", i)
		}
		name, ok := c.str(off)
		if !ok {
			return bad("city %d: the name offset is past the pool", i)
		}
		if err := checkCityName(name); err != nil {
			return bad("city %d: %v", i, err)
		}
		if !pointOK(lon, lat) {
			return bad("city %d: the point is off the globe", i)
		}
		if i > 1 {
			if k := cmpCity(prevCode, prevName, code, name); k >= 0 {
				if k == 0 {
					return bad("city %d: the city is there twice", i)
				}
				return bad("city %d: the cities are not sorted", i)
			}
		}
		prevCode, prevName = code, name
	}
	return nil
}

// checkCityName refuses an empty name, one over 64 bytes, one that is not
// UTF-8 and one with a control character.
func checkCityName(name []byte) error {
	switch {
	case len(name) == 0:
		return errorString("the name is empty")
	case len(name) > MaxCityName:
		return errorString("the name is longer than 64 bytes")
	case !utf8.Valid(name) || containsControl(string(name)):
		return errorString("the name is not valid text")
	}
	return nil
}

type errorString string

func (e errorString) Error() string { return string(e) }

func pointOK(lon, lat int16) bool {
	if lon == noPoint && lat == noPoint {
		return true
	}
	return validPoint(Point{lon, lat})
}

func cmpCity(code1, name1, code2, name2 []byte) int {
	if k := bytes.Compare(code1, code2); k != 0 {
		return k
	}
	return bytes.Compare(name1, name2)
}

func (c *Cities) checkStarts() error {
	check := func(family string, n int, start func(int) uint64, num func(int) int) error {
		if start(0) != 0 {
			return bad("%s: the first start is not 0", family)
		}
		for i := 1; i < n; i++ {
			if start(i) <= start(i-1) {
				return bad("%s: the starts are not strictly rising at entry %d", family, i)
			}
		}
		for i := 0; i < n; i++ {
			if num(i) >= c.n {
				return bad("%s: entry %d names a city that does not exist", family, i)
			}
		}
		return nil
	}
	if err := check("IPv4", len(c.v4c)/3, c.v4start, c.v4num); err != nil {
		return err
	}
	return check("IPv6", len(c.v6c)/3, c.v6start, c.v6num)
}

func (c *Cities) rec(i int) (code []byte, off uint32, lon, lat int16) {
	r := c.recs[cityRecord*i : cityRecord*i+cityRecord]
	return r[0:2], binary.BigEndian.Uint32(r[2:]), int16(binary.BigEndian.Uint16(r[6:])), int16(binary.BigEndian.Uint16(r[8:]))
}

// str reads the string at off in the pool, with its bounds checked.
func (c *Cities) str(off uint32) ([]byte, bool) {
	if uint64(off) >= uint64(len(c.pool)) {
		return nil, false
	}
	l := int(c.pool[off])
	end := int(off) + 1 + l
	if end > len(c.pool) {
		return nil, false
	}
	return c.pool[int(off)+1 : end], true
}

func num3(b []byte, i int) int {
	return int(b[3*i])<<16 | int(b[3*i+1])<<8 | int(b[3*i+2])
}

func (c *Cities) v4start(i int) uint64 { return uint64(binary.BigEndian.Uint32(c.v4s[4*i:])) }
func (c *Cities) v6start(i int) uint64 { return binary.BigEndian.Uint64(c.v6s[8*i:]) }
func (c *Cities) v4num(i int) int      { return num3(c.v4c, i) }
func (c *Cities) v6num(i int) int      { return num3(c.v6c, i) }

// Count is the number of cities, city 0 included.
func (c *Cities) Count() int { return c.n }

// Entries is the number of IPv4 and IPv6 entries.
func (c *Cities) Entries() (v4, v6 int) { return len(c.v4c) / 3, len(c.v6c) / 3 }

// city gives city i, or false when it is 0, out of range or no longer valid.
func (c *Cities) city(i int) (City, bool) {
	if i <= 0 || i >= c.n {
		return City{}, false
	}
	code, off, lon, lat := c.rec(i)
	name, ok := c.str(off)
	if !ok || checkCityName(name) != nil || !upper(code[0]) || !upper(code[1]) || !pointOK(lon, lat) {
		return City{}, false
	}
	out := City{Country: string(code), Name: string(name)}
	if lon != noPoint {
		out.Lon, out.Lat, out.HasPoint = float64(lon)/100, float64(lat)/100, true
	}
	return out, true
}

// Lookup gives the city of an address. City 0 (unknown) and the addresses
// geo.Local refuses have none.
func (c *Cities) Lookup(a netip.Addr) (City, bool) {
	if c == nil || !a.IsValid() {
		return City{}, false
	}
	a = a.Unmap().WithZone("")
	if Local(a) {
		return City{}, false
	}
	var num int
	if a.Is4() {
		v := a.As4()
		x := uint64(binary.BigEndian.Uint32(v[:]))
		n := len(c.v4c) / 3
		i := sort.Search(n, func(i int) bool { return c.v4start(i) > x }) - 1
		if i < 0 {
			return City{}, false
		}
		num = c.v4num(i)
	} else {
		v := a.As16()
		x := binary.BigEndian.Uint64(v[:8])
		n := len(c.v6c) / 3
		i := sort.Search(n, func(i int) bool { return c.v6start(i) > x }) - 1
		if i < 0 {
			return City{}, false
		}
		num = c.v6num(i)
	}
	return c.city(num)
}

// Find gives the number of the city of a country (two capital letters) and a
// name, exactly as the table has them.
func (c *Cities) Find(country, name string) (int, bool) {
	if c == nil || len(country) != 2 || name == "" {
		return 0, false
	}
	cc, nn := []byte(country), []byte(name)
	lo, hi := 1, c.n
	for lo < hi {
		mid := int(uint(lo+hi) >> 1)
		code, off, _, _ := c.rec(mid)
		mn, _ := c.str(off)
		if cmpCity(code, mn, cc, nn) < 0 {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	if lo < c.n {
		code, off, _, _ := c.rec(lo)
		if mn, ok := c.str(off); ok && cmpCity(code, mn, cc, nn) == 0 {
			return lo, true
		}
	}
	return 0, false
}

// buildIndex groups the entries of both families by city number, in two passes
// of counting sort. The entries of a city stay in table order.
func (c *Cities) buildIndex() {
	build := func(num func(int) int, n int) cityIndex {
		from := make([]uint32, c.n+1)
		for i := 0; i < n; i++ {
			if k := num(i); k < c.n {
				from[k+1]++
			}
		}
		for k := 0; k < c.n; k++ {
			from[k+1] += from[k]
		}
		at := make([]uint32, from[c.n])
		fill := append([]uint32(nil), from[:c.n]...)
		for i := 0; i < n; i++ {
			if k := num(i); k < c.n {
				at[fill[k]] = uint32(i)
				fill[k]++
			}
		}
		c.walked.Add(int64(n))
		return cityIndex{from: from, at: at}
	}
	n4, n6 := c.Entries()
	c.idx4 = build(c.v4num, n4)
	c.idx6 = build(c.v6num, n6)
}

// rangesOf is ranges for the listed entries only. It gives what ranges gives
// when it is asked for exactly these entries.
func rangesOf(list []uint32, n int, start func(int) uint64, max uint64) [][2]uint64 {
	var out [][2]uint64
	for _, e := range list {
		i := int(e)
		s := start(i)
		end := max
		if i+1 < n {
			next := start(i + 1)
			if next <= s {
				continue
			}
			end = next - 1
		}
		if k := len(out); k > 0 && out[k-1][1]+1 == s && out[k-1][1] != max {
			out[k-1][1] = end
			continue
		}
		out = append(out, [2]uint64{s, end})
	}
	return out
}

// Prefixes gives every range of a city as CIDR prefixes, IPv4 first and then
// IPv6, as Table.Prefixes does for a country. An unknown city gives nil. The
// table is read once to index its entries by city; a city then costs only its
// own entries.
func (c *Cities) Prefixes(country, name string) []netip.Prefix {
	idx, ok := c.Find(country, name)
	if !ok {
		return nil
	}
	c.idxOnce.Do(c.buildIndex)
	n4, n6 := c.Entries()
	l4 := c.idx4.at[c.idx4.from[idx]:c.idx4.from[idx+1]]
	l6 := c.idx6.at[c.idx6.from[idx]:c.idx6.from[idx+1]]
	return toPrefixes(
		rangesOf(l4, n4, c.v4start, 1<<32-1),
		rangesOf(l6, n6, c.v6start, ^uint64(0)))
}

// buildFolded folds every city name once into one byte slice, with the offset
// of each name. A name that cannot be read has an empty folded name.
func (c *Cities) buildFolded() {
	offs := make([]uint32, c.n+1)
	var buf []byte
	for i := 1; i < c.n; i++ {
		_, off, _, _ := c.rec(i)
		if name, ok := c.str(off); ok {
			buf = append(buf, Fold(string(name))...)
		}
		offs[i+1] = uint32(len(buf))
	}
	c.walked.Add(int64(c.n))
	c.foldBuf, c.foldOffs = buf, offs
}

// Search gives up to limit cities whose name matches the query, with no case
// and no accents: first those whose name starts with the query, then those
// whose name only holds it, each group in the table's order. The names are
// folded once per table; a search folds only the query.
func (c *Cities) Search(query string, limit int) []City {
	q := Fold(query)
	if c == nil || q == "" || limit <= 0 {
		return nil
	}
	c.foldOnce.Do(c.buildFolded)
	qb := []byte(q)
	var starts, holds []City
	for i := 1; i < c.n && len(starts) < limit; i++ {
		f := c.foldBuf[c.foldOffs[i]:c.foldOffs[i+1]]
		switch {
		case bytes.HasPrefix(f, qb):
		case len(holds) < limit && bytes.Contains(f, qb):
		default:
			continue
		}
		city, ok := c.city(i)
		if !ok {
			continue
		}
		if bytes.HasPrefix(f, qb) {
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
