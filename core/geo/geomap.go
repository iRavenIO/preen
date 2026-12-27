package geo

import (
	"encoding/binary"
	"unicode"
	"unicode/utf8"
)

// Limits of a geomap body.
const (
	maxMapCountries = 512
	maxRings        = 4096
	maxPoints       = 400_000
	// MaxGeoMapBody is the largest geomap body that is read.
	MaxGeoMapBody = 8 << 20
)

const (
	geomapMagic   = "AVGM"
	geomapVersion = 1
)

// Point is a place on the globe in hundredths of a degree.
type Point struct{ Lon, Lat int16 }

// Country is one country of the map. Dot is where its point is drawn: the
// label point of the country's main shape in Natural Earth.
type Country struct {
	Code string
	Name string
	Dot  Point
}

// Map is a parsed world map. Land holds the outline of the land as rings; fill
// them with the even-odd rule. The file does not tie a ring to a country.
type Map struct {
	Countries []Country
	Land      [][]Point
}

// Country finds a country by its code.
func (m *Map) Country(code string) (Country, bool) {
	lo, hi := 0, len(m.Countries)
	for lo < hi {
		mid := (lo + hi) / 2
		if m.Countries[mid].Code < code {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	if lo < len(m.Countries) && m.Countries[lo].Code == code {
		return m.Countries[lo], true
	}
	return Country{}, false
}

type reader struct {
	b   []byte
	off int
	err error
}

func (r *reader) take(n int) []byte {
	if r.err != nil {
		return nil
	}
	if n < 0 || len(r.b)-r.off < n {
		r.err = errShort
		return nil
	}
	s := r.b[r.off : r.off+n]
	r.off += n
	return s
}

func (r *reader) u8() int {
	if s := r.take(1); s != nil {
		return int(s[0])
	}
	return 0
}

func (r *reader) u16() int {
	if s := r.take(2); s != nil {
		return int(binary.BigEndian.Uint16(s))
	}
	return 0
}

func (r *reader) u32() uint32 {
	if s := r.take(4); s != nil {
		return binary.BigEndian.Uint32(s)
	}
	return 0
}

func (r *reader) point() Point {
	s := r.take(4)
	if s == nil {
		return Point{}
	}
	return Point{int16(binary.BigEndian.Uint16(s)), int16(binary.BigEndian.Uint16(s[2:]))}
}

func validPoint(p Point) bool {
	return p.Lon >= -18000 && p.Lon <= 18000 && p.Lat >= -9000 && p.Lat <= 9000
}

// ParseGeoMap checks and reads a geomap body. Layout, all numbers big endian:
// "AVGM", version 1, u16 country count, per country the code (2 bytes), a
// name length byte, the name (UTF-8), and the label point as two i16
// (longitude and latitude in hundredths of a degree); then u32 ring count and
// per ring a u16 point count and the points as two i16 each. Countries are in
// strictly rising order of code. Nothing may follow the last ring.
func ParseGeoMap(b []byte) (*Map, error) {
	if len(b) > MaxGeoMapBody {
		return nil, bad("the map is too large")
	}
	if len(b) < len(geomapMagic)+1 {
		return nil, errShort
	}
	if string(b[:4]) != geomapMagic {
		return nil, bad("not a geomap table")
	}
	if b[4] != geomapVersion {
		return nil, bad("unknown map version %d", b[4])
	}
	r := &reader{b: b, off: 5}
	n := r.u16()
	if r.err == nil && (n < 1 || n > maxMapCountries) {
		return nil, bad("country count %d is not valid", n)
	}
	m := &Map{}
	for i := 0; i < n && r.err == nil; i++ {
		code := r.take(2)
		nameLen := r.u8()
		name := r.take(nameLen)
		dot := r.point()
		if r.err != nil {
			break
		}
		if !upper(code[0]) || !upper(code[1]) {
			return nil, bad("country %d: the code is not two capital letters", i)
		}
		c := Country{Code: string(code), Name: string(name), Dot: dot}
		if c.Name == "" || !utf8.ValidString(c.Name) || containsControl(c.Name) {
			return nil, bad("country %s: the name is not valid", c.Code)
		}
		if !validPoint(dot) {
			return nil, bad("country %s: the label point is off the globe", c.Code)
		}
		if i > 0 && c.Code <= m.Countries[i-1].Code {
			return nil, bad("country %s: the codes are not strictly rising", c.Code)
		}
		m.Countries = append(m.Countries, c)
	}
	rings := r.u32()
	if r.err != nil {
		return nil, r.err
	}
	if rings > maxRings {
		return nil, bad("ring count %d is too large", rings)
	}
	total := 0
	for i := 0; i < int(rings); i++ {
		pts := r.u16()
		if r.err != nil {
			return nil, r.err
		}
		if pts < 3 {
			return nil, bad("ring %d has fewer than three points", i)
		}
		total += pts
		if total > maxPoints {
			return nil, bad("the rings hold too many points")
		}
		// Check the bytes are there before allocating for them.
		raw := r.take(4 * pts)
		if r.err != nil {
			return nil, r.err
		}
		ring := make([]Point, pts)
		for j := range ring {
			ring[j] = Point{int16(binary.BigEndian.Uint16(raw[4*j:])), int16(binary.BigEndian.Uint16(raw[4*j+2:]))}
			if !validPoint(ring[j]) {
				return nil, bad("ring %d: a point is off the globe", i)
			}
		}
		m.Land = append(m.Land, ring)
	}
	if r.off != len(b) {
		return nil, bad("%d bytes follow the last ring", len(b)-r.off)
	}
	return m, nil
}

func containsControl(s string) bool {
	for _, c := range s {
		if unicode.IsControl(c) || unicode.Is(unicode.Cf, c) || unicode.Is(unicode.Zl, c) || unicode.Is(unicode.Zp, c) {
			return true
		}
	}
	return false
}
