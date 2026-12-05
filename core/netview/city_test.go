package netview

import (
	"encoding/binary"
	"testing"

	"gitlab.com/koushamad/preen/core/geo"
)

// cityGeo is testGeo with country points (US -98.5,39.5; SE 15,62) and a city
// table: 8.8.0.0/16 is US "Mountain View" at -122.08,37.39; 2a00::/8 is SE
// "Nowhere", a city with no point.
func cityGeo(t *testing.T) Geo {
	t.Helper()
	g := testGeo(t)
	m := []byte("AVGM\x01")
	m = binary.BigEndian.AppendUint16(m, 2)
	m = append(m, "SE\x06Sweden"...)
	m = binary.BigEndian.AppendUint16(m, 1500)
	m = binary.BigEndian.AppendUint16(m, 6200)
	m = append(m, "US\x0dUnited States"...)
	m = binary.BigEndian.AppendUint16(m, uint16(0x10000-9850))
	m = binary.BigEndian.AppendUint16(m, 3950)
	m = binary.BigEndian.AppendUint32(m, 0)
	w, err := geo.ParseGeoMap(m)
	if err != nil {
		t.Fatal(err)
	}
	g.World = w

	pool := []byte{0, 7}
	pool = append(pool, "Nowhere"...)
	pool = append(pool, 13)
	pool = append(pool, "Mountain View"...)
	b := []byte("PCTY\x01" + "2026-12 ")
	for _, v := range []uint32{3, uint32(len(pool)), 3, 2} {
		b = binary.BigEndian.AppendUint32(b, v)
	}
	b = append(b, 'Z', 'Z', 0, 0, 0, 0, 0x80, 0, 0x80, 0, 0, 0)
	b = append(b, 'S', 'E', 0, 0, 0, 1, 0x80, 0, 0x80, 0, 0, 0)
	b = append(b, 'U', 'S', 0, 0, 0, 9)
	lon, lat := int16(-12208), int16(3739)
	b = binary.BigEndian.AppendUint16(b, uint16(lon))
	b = binary.BigEndian.AppendUint16(b, uint16(lat))
	b = append(b, 0, 0)
	b = append(b, pool...)
	for _, v := range []uint32{0, 0x08080000, 0x08090000} {
		b = binary.BigEndian.AppendUint32(b, v)
	}
	b = append(b, 0, 0, 0, 0, 0, 2, 0, 0, 0)
	for _, v := range []uint64{0, 0x2a00000000000000} {
		b = binary.BigEndian.AppendUint64(b, v)
	}
	b = append(b, 0, 0, 0, 0, 0, 1)
	c, err := geo.ParseCity(b)
	if err != nil {
		t.Fatal(err)
	}
	g.City = c
	return g
}

func TestRequestGetsCityPoint(t *testing.T) {
	g := cityGeo(t)
	got, _ := ToFlows([]FlowRow{flowRow("a", "", "", 501, "8.8.8.8:443")}, nil, g, nil)
	if len(got) != 1 {
		t.Fatalf("%+v", got)
	}
	us := got[0]
	if us.Country != "US" || us.CountryName != "United States" || us.Place != "Mountain View" ||
		us.Lon == nil || *us.Lon != -122.08 || *us.Lat != 37.39 {
		t.Errorf("us %+v", us)
	}
	if err := requestOf(us).Valid(); err != nil {
		t.Errorf("the recorder would refuse it: %v", err)
	}
	// The live rows get the city's name too; a listening row and a planted
	// place get none.
	rows := []Row{
		{App: "A", IP: "8.8.8.8", Direction: "outgoing"},
		{App: "A", IP: "8.8.8.8", Direction: "listening", Place: "Planted"},
		{App: "A", IP: "10.0.0.1", Direction: "outgoing", Place: "Planted"},
	}
	FillGeo(rows, g)
	for i, want := range []string{"Mountain View", "", ""} {
		if rows[i].Place != want {
			t.Errorf("row %d: place %q, want %q", i, rows[i].Place, want)
		}
	}
}

func TestRequestKeepsCountryPointWithoutCity(t *testing.T) {
	g := cityGeo(t)
	// The city table knows 2a00::1, but its city has no point: the country's
	// point and no place.
	got, _ := ToFlows([]FlowRow{flowRow("b", "", "", 501, "[2a00::1]:443")}, nil, g, nil)
	if se := got[0]; se.Country != "SE" || se.Place != "" || se.Lon == nil || *se.Lon != 15 || *se.Lat != 62 {
		t.Errorf("se %+v", se)
	}
	// Without the city table: the country's point and no place.
	g.City = nil
	got, _ = ToFlows([]FlowRow{flowRow("a", "", "", 501, "8.8.8.8:443")}, nil, g, nil)
	if us := got[0]; us.Place != "" || us.Lon == nil || *us.Lon != -98.5 || *us.Lat != 39.5 {
		t.Errorf("us %+v", us)
	}
	rows := []Row{{App: "A", IP: "8.8.8.8", Direction: "outgoing"}}
	FillGeo(rows, g)
	if rows[0].Place != "" || rows[0].Country != "US" {
		t.Errorf("row %+v", rows[0])
	}
}
