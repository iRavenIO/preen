package geo

import (
	"encoding/binary"
	"reflect"
	"strings"
	"testing"
)

type shapeSpec struct {
	code  string
	rings [][][2]int16
}

func shapesBody(cs []shapeSpec) []byte {
	b := []byte("PGSH\x01")
	b = binary.BigEndian.AppendUint16(b, uint16(len(cs)))
	for _, c := range cs {
		b = append(b, c.code...)
		b = binary.BigEndian.AppendUint16(b, uint16(len(c.rings)))
		for _, r := range c.rings {
			b = binary.BigEndian.AppendUint16(b, uint16(len(r)))
			for _, p := range r {
				b = binary.BigEndian.AppendUint16(b, uint16(p[0]))
				b = binary.BigEndian.AppendUint16(b, uint16(p[1]))
			}
		}
	}
	return b
}

func goodShapes() []shapeSpec {
	return []shapeSpec{
		{"NO", [][][2]int16{{{500, 5800}, {3000, 7100}, {1000, 6000}, {500, 5800}}}},
		{"SE", [][][2]int16{{{1100, 5500}, {2400, 6900}, {1800, 5900}, {1100, 5500}}, {{1800, 5700}, {1900, 5700}, {1850, 5750}}}},
	}
}

func TestParseShapesRefusesDamage(t *testing.T) {
	s, err := ParseShapes(shapesBody(goodShapes()))
	if err != nil {
		t.Fatal(err)
	}
	if got := s.Rings("SE"); len(got) != 2 || got[1][2] != (Point{1850, 5750}) {
		t.Errorf("SE rings = %v", got)
	}
	if s.Rings("DK") != nil || !reflect.DeepEqual(s.Codes(), []string{"NO", "SE"}) {
		t.Errorf("DK rings or codes wrong: %v", s.Codes())
	}
	many := shapeSpec{"AA", nil}
	for i := 0; i < maxShapeRings+1; i++ {
		many.rings = append(many.rings, [][2]int16{{0, 0}, {1, 0}, {0, 1}})
	}
	var countries []shapeSpec
	for i := 0; i < maxShapeCountries+1; i++ {
		countries = append(countries, shapeSpec{string(rune('A'+i/26)) + string(rune('A'+i%26)), [][][2]int16{{{0, 0}, {1, 0}, {0, 1}}}})
	}
	good := shapesBody(goodShapes())
	cases := map[string][]byte{
		"short":           good[:4],
		"cut":             good[:len(good)-2],
		"trailing bytes":  append(append([]byte(nil), good...), 0),
		"wrong magic":     append([]byte("PGSX"), good[4:]...),
		"wrong version":   append([]byte("PGSH\x02"), good[5:]...),
		"no countries":    shapesBody(nil),
		"301 countries":   shapesBody(countries),
		"unsorted":        shapesBody([]shapeSpec{goodShapes()[1], goodShapes()[0]}),
		"code twice":      shapesBody([]shapeSpec{goodShapes()[0], goodShapes()[0]}),
		"lower-case code": shapesBody([]shapeSpec{{"no", goodShapes()[0].rings}}),
		"no ring":         shapesBody([]shapeSpec{{"NO", nil}}),
		"two points":      shapesBody([]shapeSpec{{"NO", [][][2]int16{{{0, 0}, {1, 1}}}}}),
		"off the globe":   shapesBody([]shapeSpec{{"NO", [][][2]int16{{{0, 0}, {18001, 0}, {0, 1}}}}}),
		"too many rings":  shapesBody([]shapeSpec{many}),
	}
	for name, b := range cases {
		if _, err := ParseShapes(b); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

const tinyGeoJSON = `{"type":"FeatureCollection","features":[
 {"type":"Feature","properties":{"ISO_A2_EH":"SE","NAME":"Sweden"},
  "geometry":{"type":"Polygon","coordinates":[
   [[11,55],[11.05,57],[11,60],[24,69],[24,55],[11,55]],
   [[15,58],[16,58],[16,59],[15,58]]]}},
 {"type":"Feature","properties":{"ISO_A2_EH":"NO"},
  "geometry":{"type":"MultiPolygon","coordinates":[
   [[[5,58],[30,71],[10,60],[5,58]]],
   [[[15,78],[15.01,78.01],[15.02,78],[15,78]]],
   [[[20,79],[25,80],[22,77],[20,79]]]]}},
 {"type":"Feature","properties":{"ISO_A2_EH":"-99","NAME":"Somewhere"},
  "geometry":{"type":"Polygon","coordinates":[[[0,0],[1,0],[1,1],[0,0]]]}},
 {"type":"Feature","properties":{"ISO_A2_EH":"xx"},
  "geometry":{"type":"Polygon","coordinates":[[[0,0],[1,0],[1,1],[0,0]]]}}
]}`

func TestBuildShapesFromGeoJSON(t *testing.T) {
	b, err := BuildShapes([]byte(tinyGeoJSON))
	if err != nil {
		t.Fatal(err)
	}
	s, err := ParseShapes(b)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(s.Codes(), []string{"NO", "SE"}) {
		t.Fatalf("codes = %v, want NO and SE only", s.Codes())
	}
	// SE: the outer ring only, and the point at 11.05,57 is within 0.12 of
	// the line, so it goes.
	want := [][]Point{{{1100, 5500}, {1100, 6000}, {2400, 6900}, {2400, 5500}, {1100, 5500}}}
	if got := s.Rings("SE"); !reflect.DeepEqual(got, want) {
		t.Errorf("SE = %v, want %v", got, want)
	}
	// NO: two of three polygons; the tiny one falls under four points.
	if got := s.Rings("NO"); len(got) != 2 || got[1][0] != (Point{2000, 7900}) {
		t.Errorf("NO = %v", got)
	}
	for name, src := range map[string]string{
		"not JSON":         "{",
		"not a collection": `{"type":"Feature"}`,
		"point geometry":   `{"type":"FeatureCollection","features":[{"properties":{"ISO_A2_EH":"SE"},"geometry":{"type":"Point","coordinates":[1,2]}}]}`,
		"off the globe":    strings.Replace(tinyGeoJSON, "[24,69]", "[240,69]", 1),
		"no country":       `{"type":"FeatureCollection","features":[]}`,
	} {
		if _, err := BuildShapes([]byte(src)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
