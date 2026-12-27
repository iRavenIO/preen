package geo

import (
	"bytes"
	"encoding/binary"
	"math"
	"sort"
	"unicode/utf8"
)

// Limits of the source of BuildCity.
const (
	maxSourcePlaces = 4_000_000
	// MaxCitySource is the largest AVGC table BuildCity reads.
	MaxCitySource = 256 << 20
)

const (
	avgcMagic   = "AVGC"
	avgcVersion = 1
	avgcHead    = len(avgcMagic) + 1 + monthLen + 16
	avgcPlace   = 18
	avgcNone    = math.MinInt32
)

type avgcPlaceRec struct {
	code     string
	name     string
	lon, lat int32
}

// BuildCity reads the city table of the owner's other app (AVGC) and writes a
// geocity body (ParseCity). AVGC, big endian: "AVGC", version 1, 8 ASCII
// bytes with the month, u32 place count, u32 pool size, u32 IPv4 count, u32
// IPv6 count; the places, 18 bytes each (country, 2 bytes; region and city,
// each a u32 pool offset; latitude then longitude, each i32 in ten-thousandths
// of a degree, -2^31 for none); the pool (a length byte and UTF-8 bytes per
// string, the empty string at offset 0); the IPv4 starts (u32) and place
// numbers (u32); the IPv6 starts (top 64 bits, u64) and place numbers (u32).
// Place 0 is unknown.
//
// Places of one country and one city name become one city (the region is
// dropped); a place with an empty city name, or of country ZZ, goes to city
// 0. A city's point is that of its place with the most addresses (IPv4 first,
// then IPv6) among those that have one. A name over 64 bytes is cut at a
// letter. Neighbouring ranges of one city are joined. The source is checked as
// strictly as a body, and the result is parsed before it is given back.
func BuildCity(src []byte) ([]byte, error) {
	if len(src) > MaxCitySource {
		return nil, bad("the source is too large")
	}
	if len(src) < avgcHead {
		return nil, errShort
	}
	if string(src[:4]) != avgcMagic {
		return nil, bad("not an AVGC table")
	}
	if src[4] != avgcVersion {
		return nil, bad("unknown AVGC version %d", src[4])
	}
	month := src[5 : 5+monthLen]
	if _, err := cleanMonth(month); err != nil {
		return nil, err
	}
	np := uint64(binary.BigEndian.Uint32(src[13:]))
	poolSize := uint64(binary.BigEndian.Uint32(src[17:]))
	c4 := uint64(binary.BigEndian.Uint32(src[21:]))
	c6 := uint64(binary.BigEndian.Uint32(src[25:]))
	if np < 1 || np > maxSourcePlaces {
		return nil, bad("place count %d is not valid", np)
	}
	if c4 < 1 || c4 > maxCityEntries || c6 < 1 || c6 > maxCityEntries {
		return nil, bad("entry counts are not valid")
	}
	if poolSize < 1 || poolSize > MaxCitySource {
		return nil, bad("pool size %d is not valid", poolSize)
	}
	if uint64(len(src)) != uint64(avgcHead)+avgcPlace*np+poolSize+8*c4+12*c6 {
		return nil, bad("the size does not match the header")
	}
	off := avgcHead
	cut := func(k uint64) []byte {
		s := src[off : off+int(k)]
		off += int(k)
		return s
	}
	recs := cut(avgcPlace * np)
	pool := cut(poolSize)
	v4s, v4p := cut(4*c4), cut(4*c4)
	v6s, v6p := cut(8*c6), cut(4*c6)
	if pool[0] != 0 {
		return nil, bad("the pool does not begin with the empty string")
	}
	str := func(o uint32) ([]byte, bool) {
		if uint64(o) >= poolSize {
			return nil, false
		}
		end := uint64(o) + 1 + uint64(pool[o])
		if end > poolSize {
			return nil, false
		}
		s := pool[o+1 : end]
		return s, utf8.Valid(s) && !containsControl(string(s))
	}
	places := make([]avgcPlaceRec, np)
	for i := range places {
		r := recs[avgcPlace*i : avgcPlace*i+avgcPlace]
		code := string(r[0:2])
		if i > 0 && (!upper(code[0]) || !upper(code[1])) {
			return nil, bad("place %d: the country is not two capital letters", i)
		}
		if _, ok := str(binary.BigEndian.Uint32(r[2:])); !ok {
			return nil, bad("place %d: the region is not valid", i)
		}
		name, ok := str(binary.BigEndian.Uint32(r[6:]))
		if !ok {
			return nil, bad("place %d: the city name is not valid", i)
		}
		lat, lon := int32(binary.BigEndian.Uint32(r[10:])), int32(binary.BigEndian.Uint32(r[14:]))
		if (lat != avgcNone && (lat < -900_000 || lat > 900_000)) || (lon != avgcNone && (lon < -1_800_000 || lon > 1_800_000)) {
			return nil, bad("place %d: the point is off the globe", i)
		}
		if i == 0 || code == "ZZ" {
			continue
		}
		places[i] = avgcPlaceRec{code: code, name: cutName(name), lon: lon, lat: lat}
	}
	v4start := func(i int) uint64 { return uint64(binary.BigEndian.Uint32(v4s[4*i:])) }
	v6start := func(i int) uint64 { return binary.BigEndian.Uint64(v6s[8*i:]) }
	v4place := func(i int) uint32 { return binary.BigEndian.Uint32(v4p[4*i:]) }
	v6place := func(i int) uint32 { return binary.BigEndian.Uint32(v6p[4*i:]) }
	w4 := make([]uint64, np)
	w6 := make([]uint64, np)
	weigh := func(family string, n int, start func(int) uint64, place func(int) uint32, max uint64, w []uint64) error {
		if start(0) != 0 {
			return bad("%s: the first start is not 0", family)
		}
		for i := 0; i < n; i++ {
			p := place(i)
			if uint64(p) >= np {
				return bad("%s: entry %d names a place that does not exist", family, i)
			}
			size := max - start(i) + 1 // 0 when the entry spans the whole space
			if i+1 < n {
				if start(i+1) <= start(i) {
					return bad("%s: the starts are not strictly rising at entry %d", family, i+1)
				}
				size = start(i+1) - start(i)
			}
			if size == 0 || w[p]+size < w[p] {
				w[p] = math.MaxUint64
			} else {
				w[p] += size
			}
		}
		return nil
	}
	if err := weigh("IPv4", int(c4), v4start, v4place, 1<<32-1, w4); err != nil {
		return nil, err
	}
	if err := weigh("IPv6", int(c6), v6start, v6place, math.MaxUint64, w6); err != nil {
		return nil, err
	}

	// Join the places into cities.
	type group struct {
		code, name   string
		lon, lat     int16
		has          bool
		best4, best6 uint64
	}
	groups := map[string]*group{}
	for i := 1; i < len(places); i++ {
		p := places[i]
		if p.name == "" {
			continue
		}
		k := p.code + "\x00" + p.name
		g := groups[k]
		if g == nil {
			g = &group{code: p.code, name: p.name, lon: noPoint, lat: noPoint}
			groups[k] = g
		}
		if p.lon == avgcNone || p.lat == avgcNone {
			continue
		}
		if !g.has || w4[i] > g.best4 || (w4[i] == g.best4 && w6[i] > g.best6) {
			g.has, g.best4, g.best6 = true, w4[i], w6[i]
			g.lon, g.lat = hundredths(p.lon), hundredths(p.lat)
		}
	}
	list := make([]*group, 0, len(groups))
	for _, g := range groups {
		list = append(list, g)
	}
	sort.Slice(list, func(i, j int) bool {
		return cmpCity([]byte(list[i].code), []byte(list[i].name), []byte(list[j].code), []byte(list[j].name)) < 0
	})
	if len(list)+1 > maxCities {
		return nil, bad("the source holds too many cities")
	}
	number := make(map[string]uint32, len(list))
	for i, g := range list {
		number[g.code+"\x00"+g.name] = uint32(i + 1)
	}
	placeCity := make([]uint32, np)
	for i := 1; i < len(places); i++ {
		if p := places[i]; p.name != "" {
			placeCity[i] = number[p.code+"\x00"+p.name]
		}
	}

	// The pool, each name once.
	poolOut := []byte{0}
	nameAt := map[string]uint32{}
	recOut := make([]byte, 0, cityRecord*(len(list)+1))
	recOut = append(recOut, 'Z', 'Z', 0, 0, 0, 0)
	recOut = binary.BigEndian.AppendUint16(recOut, uint16(0x8000))
	recOut = binary.BigEndian.AppendUint16(recOut, uint16(0x8000))
	recOut = append(recOut, 0, 0)
	for _, g := range list {
		at, ok := nameAt[g.name]
		if !ok {
			at = uint32(len(poolOut))
			nameAt[g.name] = at
			poolOut = append(poolOut, byte(len(g.name)))
			poolOut = append(poolOut, g.name...)
		}
		recOut = append(recOut, g.code...)
		recOut = binary.BigEndian.AppendUint32(recOut, at)
		recOut = binary.BigEndian.AppendUint16(recOut, uint16(g.lon))
		recOut = binary.BigEndian.AppendUint16(recOut, uint16(g.lat))
		recOut = append(recOut, 0, 0)
	}

	// Neighbouring entries of one city become one.
	join := func(n int, start func(int) uint64, place func(int) uint32) (starts []uint64, cities []uint32) {
		for i := 0; i < n; i++ {
			c := placeCity[place(i)]
			if k := len(cities); k > 0 && cities[k-1] == c {
				continue
			}
			starts = append(starts, start(i))
			cities = append(cities, c)
		}
		return starts, cities
	}
	s4, n4 := join(int(c4), v4start, v4place)
	s6, n6 := join(int(c6), v6start, v6place)

	size := cityHead + len(recOut) + len(poolOut) + 7*len(s4) + 11*len(s6)
	if size > MaxCityBody {
		return nil, bad("the city table would be too large")
	}
	out := make([]byte, 0, size)
	out = append(out, cityMagic...)
	out = append(out, cityVersion)
	out = append(out, month...)
	out = binary.BigEndian.AppendUint32(out, uint32(len(list)+1))
	out = binary.BigEndian.AppendUint32(out, uint32(len(poolOut)))
	out = binary.BigEndian.AppendUint32(out, uint32(len(s4)))
	out = binary.BigEndian.AppendUint32(out, uint32(len(s6)))
	out = append(out, recOut...)
	out = append(out, poolOut...)
	for _, s := range s4 {
		out = binary.BigEndian.AppendUint32(out, uint32(s))
	}
	out = appendNum3(out, n4)
	for _, s := range s6 {
		out = binary.BigEndian.AppendUint64(out, s)
	}
	out = appendNum3(out, n6)
	if _, err := ParseCity(out); err != nil {
		return nil, err
	}
	return out, nil
}

func appendNum3(b []byte, nums []uint32) []byte {
	for _, n := range nums {
		b = append(b, byte(n>>16), byte(n>>8), byte(n))
	}
	return b
}

// hundredths turns ten-thousandths of a degree into hundredths, rounded.
func hundredths(v int32) int16 {
	return int16(math.Round(float64(v) / 100))
}

// cutName cuts a name to at most 64 bytes, at the start of a letter, and
// drops the spaces that end it.
func cutName(b []byte) string {
	if len(b) > MaxCityName {
		end := MaxCityName
		for end > 0 && !utf8.RuneStart(b[end]) {
			end--
		}
		b = b[:end]
	}
	return string(bytes.TrimRight(b, " "))
}
