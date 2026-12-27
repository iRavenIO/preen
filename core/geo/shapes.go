package geo

import (
	"encoding/binary"
	"encoding/json"
	"math"
	"sort"
)

// Limits of a geoshapes body.
const (
	maxShapeCountries = 300
	maxShapeRings     = 4096
	maxShapePoints    = 400_000
	// MaxShapesBody is the largest geoshapes body that is read.
	MaxShapesBody = 4 << 20
	// MaxShapesSource is the largest GeoJSON file BuildShapes reads.
	MaxShapesSource = 64 << 20
	// shapeTolerance is the Douglas-Peucker tolerance in degrees.
	shapeTolerance = 0.12
)

const (
	shapesMagic   = "PGSH"
	shapesVersion = 1
)

// Shapes is a parsed set of country outlines (data kind geoshapes).
type Shapes struct {
	codes []string
	rings [][][]Point
}

// ParseShapes checks and reads a geoshapes body. Layout, all numbers big
// endian: "PGSH", version 1, u16 country count; per country the code (two
// capital letters, strictly rising), u16 ring count (at least one), per ring
// a u16 point count (at least three) and the points as two i16 (longitude and
// latitude in hundredths of a degree). At most 300 countries, 4,096 rings and
// 400,000 points. Nothing may follow the last country.
func ParseShapes(b []byte) (*Shapes, error) {
	if len(b) > MaxShapesBody {
		return nil, bad("the shapes are too large")
	}
	if len(b) < len(shapesMagic)+1 {
		return nil, errShort
	}
	if string(b[:4]) != shapesMagic {
		return nil, bad("not a geoshapes table")
	}
	if b[4] != shapesVersion {
		return nil, bad("unknown shapes version %d", b[4])
	}
	r := &reader{b: b, off: 5}
	n := r.u16()
	if r.err != nil {
		return nil, r.err
	}
	if n < 1 || n > maxShapeCountries {
		return nil, bad("country count %d is not valid", n)
	}
	s := &Shapes{}
	rings, points := 0, 0
	for i := 0; i < n; i++ {
		code := r.take(2)
		k := r.u16()
		if r.err != nil {
			return nil, r.err
		}
		if !upper(code[0]) || !upper(code[1]) {
			return nil, bad("country %d: the code is not two capital letters", i)
		}
		c := string(code)
		if i > 0 && c <= s.codes[i-1] {
			return nil, bad("country %s: the codes are not strictly rising", c)
		}
		if k < 1 {
			return nil, bad("country %s has no ring", c)
		}
		rings += k
		if rings > maxShapeRings {
			return nil, bad("the shapes hold too many rings")
		}
		var cr [][]Point
		for j := 0; j < k; j++ {
			pts := r.u16()
			if r.err != nil {
				return nil, r.err
			}
			if pts < 3 {
				return nil, bad("country %s: ring %d has fewer than three points", c, j)
			}
			points += pts
			if points > maxShapePoints {
				return nil, bad("the shapes hold too many points")
			}
			raw := r.take(4 * pts)
			if r.err != nil {
				return nil, r.err
			}
			ring := make([]Point, pts)
			for p := range ring {
				ring[p] = Point{int16(binary.BigEndian.Uint16(raw[4*p:])), int16(binary.BigEndian.Uint16(raw[4*p+2:]))}
				if !validPoint(ring[p]) {
					return nil, bad("country %s: ring %d: a point is off the globe", c, j)
				}
			}
			cr = append(cr, ring)
		}
		s.codes = append(s.codes, c)
		s.rings = append(s.rings, cr)
	}
	if r.off != len(b) {
		return nil, bad("%d bytes follow the last country", len(b)-r.off)
	}
	return s, nil
}

// Codes gives the codes of the countries that have a shape, in rising order.
func (s *Shapes) Codes() []string {
	if s == nil {
		return nil
	}
	return append([]string(nil), s.codes...)
}

// Rings gives the outer rings of a country, or nil when it has no shape.
func (s *Shapes) Rings(code string) [][]Point {
	if s == nil {
		return nil
	}
	i := sort.SearchStrings(s.codes, code)
	if i < len(s.codes) && s.codes[i] == code {
		return s.rings[i]
	}
	return nil
}

type geoJSON struct {
	Type     string `json:"type"`
	Features []struct {
		Properties map[string]json.RawMessage `json:"properties"`
		Geometry   *struct {
			Type        string          `json:"type"`
			Coordinates json.RawMessage `json:"coordinates"`
		} `json:"geometry"`
	} `json:"features"`
}

// BuildShapes reads a Natural Earth admin_0_countries GeoJSON and writes a
// geoshapes body (ParseShapes). The code is ISO_A2_EH; a country whose code is
// -99 or not two capital letters is left out, and so is one without a
// geometry. Only the outer ring of each polygon is kept, simplified with
// Douglas-Peucker at 0.12 degrees; a ring of fewer than four points after that
// is dropped. Countries that share a code are joined. A geometry other than
// Polygon and MultiPolygon, and a point off the globe, are refused.
func BuildShapes(src []byte) ([]byte, error) {
	if len(src) > MaxShapesSource {
		return nil, bad("the GeoJSON file is too large")
	}
	var fc geoJSON
	if err := json.Unmarshal(src, &fc); err != nil {
		return nil, bad("the GeoJSON file is not valid: %v", err)
	}
	if fc.Type != "FeatureCollection" {
		return nil, bad("the GeoJSON file is not a FeatureCollection")
	}
	byCode := map[string][][]Point{}
	for i, f := range fc.Features {
		var code string
		if raw, ok := f.Properties["ISO_A2_EH"]; !ok || json.Unmarshal(raw, &code) != nil {
			continue
		}
		if len(code) != 2 || !upper(code[0]) || !upper(code[1]) || f.Geometry == nil {
			continue
		}
		var outers [][][]float64
		switch f.Geometry.Type {
		case "Polygon":
			var poly [][][]float64
			if err := json.Unmarshal(f.Geometry.Coordinates, &poly); err != nil {
				return nil, bad("feature %d: the polygon is not valid", i)
			}
			if len(poly) > 0 {
				outers = append(outers, poly[0])
			}
		case "MultiPolygon":
			var multi [][][][]float64
			if err := json.Unmarshal(f.Geometry.Coordinates, &multi); err != nil {
				return nil, bad("feature %d: the multipolygon is not valid", i)
			}
			for _, poly := range multi {
				if len(poly) > 0 {
					outers = append(outers, poly[0])
				}
			}
		default:
			return nil, bad("feature %d: geometry %q is not known", i, f.Geometry.Type)
		}
		for _, ring := range outers {
			pts := make([][2]float64, 0, len(ring))
			for _, c := range ring {
				if len(c) < 2 || math.IsNaN(c[0]) || math.IsNaN(c[1]) || c[0] < -180 || c[0] > 180 || c[1] < -90 || c[1] > 90 {
					return nil, bad("feature %d: a point is off the globe", i)
				}
				pts = append(pts, [2]float64{c[0], c[1]})
			}
			var out []Point
			for _, p := range simplify(pts, shapeTolerance) {
				q := Point{int16(math.Round(p[0] * 100)), int16(math.Round(p[1] * 100))}
				if k := len(out); k > 0 && out[k-1] == q {
					continue
				}
				out = append(out, q)
			}
			if len(out) < 4 {
				continue
			}
			byCode[code] = append(byCode[code], out)
		}
	}
	codes := make([]string, 0, len(byCode))
	for c := range byCode {
		codes = append(codes, c)
	}
	sort.Strings(codes)
	if len(codes) < 1 || len(codes) > maxShapeCountries {
		return nil, bad("%d countries have a shape", len(codes))
	}
	out := []byte(shapesMagic)
	out = append(out, shapesVersion)
	out = binary.BigEndian.AppendUint16(out, uint16(len(codes)))
	rings, points := 0, 0
	for _, c := range codes {
		rs := byCode[c]
		rings += len(rs)
		if rings > maxShapeRings {
			return nil, bad("the shapes hold too many rings")
		}
		out = append(out, c...)
		out = binary.BigEndian.AppendUint16(out, uint16(len(rs)))
		for _, r := range rs {
			points += len(r)
			if points > maxShapePoints || len(r) > math.MaxUint16 {
				return nil, bad("the shapes hold too many points")
			}
			out = binary.BigEndian.AppendUint16(out, uint16(len(r)))
			for _, p := range r {
				out = binary.BigEndian.AppendUint16(out, uint16(p.Lon))
				out = binary.BigEndian.AppendUint16(out, uint16(p.Lat))
			}
		}
	}
	if _, err := ParseShapes(out); err != nil {
		return nil, err
	}
	return out, nil
}

// simplify is Douglas-Peucker: it keeps the first and the last point and every
// point farther than tol from the line of the points kept around it.
func simplify(pts [][2]float64, tol float64) [][2]float64 {
	if len(pts) < 3 {
		return pts
	}
	keep := make([]bool, len(pts))
	keep[0], keep[len(pts)-1] = true, true
	stack := [][2]int{{0, len(pts) - 1}}
	for len(stack) > 0 {
		s := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		far, at := -1.0, -1
		for i := s[0] + 1; i < s[1]; i++ {
			if d := segDist(pts[i], pts[s[0]], pts[s[1]]); d > far {
				far, at = d, i
			}
		}
		if at >= 0 && far > tol {
			keep[at] = true
			stack = append(stack, [2]int{s[0], at}, [2]int{at, s[1]})
		}
	}
	out := make([][2]float64, 0, len(pts))
	for i, k := range keep {
		if k {
			out = append(out, pts[i])
		}
	}
	return out
}

// segDist is the distance from p to the segment a-b.
func segDist(p, a, b [2]float64) float64 {
	dx, dy := b[0]-a[0], b[1]-a[1]
	l := dx*dx + dy*dy
	t := 0.0
	if l > 0 {
		t = math.Max(0, math.Min(1, ((p[0]-a[0])*dx+(p[1]-a[1])*dy)/l))
	}
	x, y := a[0]+t*dx-p[0], a[1]+t*dy-p[1]
	return math.Hypot(x, y)
}
