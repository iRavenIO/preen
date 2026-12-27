package geo

import (
	"encoding/binary"
	"os"
	"testing"
)

func TestParseGeoMap(t *testing.T) {
	m, err := ParseGeoMap(goodMap().body())
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Countries) != 2 || len(m.Land) != 2 || len(m.Land[1]) != 4 {
		t.Fatalf("%+v", m)
	}
	c, ok := m.Country("US")
	if !ok || c.Name != "United States" || c.Dot != (Point{-9800, 3900}) {
		t.Errorf("US: %+v %v", c, ok)
	}
	if _, ok := m.Country("FR"); ok {
		t.Error("FR found")
	}
	if _, ok := m.Country(""); ok {
		t.Error("empty code found")
	}
}

func TestParseGeoMapRefusesDamage(t *testing.T) {
	good := goodMap().body()
	mut := func(f func(s *mapSpec)) []byte { s := goodMap(); f(&s); return s.body() }
	cases := map[string][]byte{
		"empty":               nil,
		"bad magic":           append([]byte("XXXX"), good[4:]...),
		"bad version":         append(append([]byte{}, good[:4]...), append([]byte{2}, good[5:]...)...),
		"truncated":           good[:len(good)-1],
		"cut in names":        good[:12],
		"trailing byte":       append(append([]byte{}, good...), 7),
		"zero countries":      mut(func(s *mapSpec) { s.countries = nil }),
		"lowercase code":      mut(func(s *mapSpec) { s.countries[0].code = "se" }),
		"codes unsorted":      mut(func(s *mapSpec) { s.countries[0], s.countries[1] = s.countries[1], s.countries[0] }),
		"codes repeated":      mut(func(s *mapSpec) { s.countries[1].code = "SE" }),
		"empty name":          mut(func(s *mapSpec) { s.countries[0].name = "" }),
		"control in name":     mut(func(s *mapSpec) { s.countries[0].name = "Sw\x07eden" }),
		"format char in name": mut(func(s *mapSpec) { s.countries[0].name = "Sw\u202eeden" }),
		"bad utf8 name":       mut(func(s *mapSpec) { s.countries[0].name = "Sw\xffeden" }),
		"dot off globe":       mut(func(s *mapSpec) { s.countries[0].lon = 18001 }),
		"dot lat off":         mut(func(s *mapSpec) { s.countries[0].lat = -9001 }),
		"two-point ring":      mut(func(s *mapSpec) { s.rings[0] = s.rings[0][:2] }),
		"ring point off":      mut(func(s *mapSpec) { s.rings[0][1][0] = 30000 }),
	}
	for name, b := range cases {
		if m, err := ParseGeoMap(b); err == nil || m != nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestParseGeoMapCaps(t *testing.T) {
	s := goodMap()
	b := s.body()
	// The ring count sits after the countries.
	o := len(b)
	for _, r := range s.rings {
		o -= 2 + 4*len(r)
	}
	o -= 4
	big := append([]byte{}, b...)
	binary.BigEndian.PutUint32(big[o:], 0xffffffff)
	if _, err := ParseGeoMap(big); err == nil {
		t.Error("huge ring count accepted")
	}
	big = append([]byte{}, b...)
	binary.BigEndian.PutUint32(big[o:], maxRings+1)
	if _, err := ParseGeoMap(big); err == nil {
		t.Error("ring count over the cap accepted")
	}
	// A ring that claims 65535 points but ends early.
	short := append([]byte{}, b[:o]...)
	short = binary.BigEndian.AppendUint32(short, 1)
	short = binary.BigEndian.AppendUint16(short, 65535)
	short = append(short, 0, 0, 0, 0)
	if _, err := ParseGeoMap(short); err == nil {
		t.Error("ring longer than the body accepted")
	}
	// Total points above the cap.
	var many []byte
	many = append(many, b[:o]...)
	many = binary.BigEndian.AppendUint32(many, 7)
	for i := 0; i < 7; i++ { // 420000 points, over maxPoints
		many = binary.BigEndian.AppendUint16(many, 60000)
		many = append(many, make([]byte, 4*60000)...)
	}
	if _, err := ParseGeoMap(many); err == nil {
		t.Error("point total over the cap accepted")
	}
	if _, err := ParseGeoMap(make([]byte, MaxGeoMapBody+1)); err == nil {
		t.Error("oversized body accepted")
	}
}

func TestRealMap(t *testing.T) {
	p := os.Getenv("PREEN_GEOMAP_SAMPLE")
	if p == "" {
		t.Skip("PREEN_GEOMAP_SAMPLE is not set")
	}
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	m, err := ParseGeoMap(b)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := m.Country("SE"); !ok || len(m.Land) == 0 {
		t.Errorf("%d countries, %d rings", len(m.Countries), len(m.Land))
	}
}

func FuzzParseGeoMap(f *testing.F) {
	g := goodMap().body()
	f.Add(g)
	f.Add(g[:15])
	f.Add([]byte("AVGM\x01\x00\x01"))
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, b []byte) {
		m, err := ParseGeoMap(b)
		if err != nil {
			return
		}
		m.Country("SE")
	})
}

// The caps hold on bodies that are really that big, so a size check alone
// would not stop them.
func TestParseGeoMapCapsOnFullSizeBodies(t *testing.T) {
	s := goodMap()
	s.rings = nil
	for i := 0; i < maxRings+1; i++ {
		s.rings = append(s.rings, [][2]int16{{0, 0}, {1, 0}, {0, 1}})
	}
	if _, err := ParseGeoMap(s.body()); err == nil {
		t.Error("more rings than the cap accepted")
	}
	s.rings = s.rings[:maxRings]
	if _, err := ParseGeoMap(s.body()); err != nil {
		t.Errorf("rings at the cap refused: %v", err)
	}
	s = goodMap()
	s.countries = nil
	for i := 0; i < maxMapCountries+1; i++ {
		s.countries = append(s.countries, mapCountry{string([]byte{'A' + byte(i/26), 'A' + byte(i%26)}), "N", 0, 0})
	}
	if _, err := ParseGeoMap(s.body()); err == nil {
		t.Error("more countries than the cap accepted")
	}
}
