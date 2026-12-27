package serve

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/iRavenIO/preen/core/geo"
)

// placesNet has a map of Sweden and the United States, the outline of Sweden
// (one ring of three points) and two cities: SE "Östersund" with no point and
// US "Stockholm Falls" at -100.5,45.25.
func placesNet(t *testing.T) *fakeNet {
	t.Helper()
	sh := []byte("PGSH\x01")
	sh = binary.BigEndian.AppendUint16(sh, 1)
	sh = append(sh, "SE"...)
	sh = binary.BigEndian.AppendUint16(sh, 1)
	sh = binary.BigEndian.AppendUint16(sh, 3)
	for _, v := range []uint16{1100, 5500, 1100, 6000, 2400, 6900} {
		sh = binary.BigEndian.AppendUint16(sh, v)
	}
	shapes, err := geo.ParseShapes(sh)
	if err != nil {
		t.Fatal(err)
	}

	ost, falls := "Östersund", "Stockholm Falls"
	pool := append([]byte{0, byte(len(ost))}, ost...)
	pool = append(append(pool, byte(len(falls))), falls...)
	b := []byte("PCTY\x01" + "2026-12 ")
	for _, v := range []uint32{3, uint32(len(pool)), 1, 1} {
		b = binary.BigEndian.AppendUint32(b, v)
	}
	b = append(b, 'Z', 'Z', 0, 0, 0, 0, 0x80, 0, 0x80, 0, 0, 0)
	b = append(b, 'S', 'E', 0, 0, 0, 1, 0x80, 0, 0x80, 0, 0, 0)
	b = append(b, 'U', 'S', 0, 0, 0, byte(2+len(ost)))
	lon, lat := int16(-10050), int16(4525)
	b = binary.BigEndian.AppendUint16(b, uint16(lon))
	b = binary.BigEndian.AppendUint16(b, uint16(lat))
	b = append(b, 0, 0)
	b = append(b, pool...)
	b = binary.BigEndian.AppendUint32(b, 0)
	b = append(b, 0, 0, 0)
	b = binary.BigEndian.AppendUint64(b, 0)
	b = append(b, 0, 0, 0)
	cities, err := geo.ParseCity(b)
	if err != nil {
		t.Fatal(err)
	}
	return &fakeNet{
		world: &geo.Map{Countries: []geo.Country{
			{Code: "SE", Name: "Sweden", Dot: geo.Point{Lon: 1550, Lat: 6225}},
			{Code: "US", Name: "United States", Dot: geo.Point{Lon: -9900, Lat: 3950}},
		}},
		cities: cities,
		shapes: shapes,
	}
}

func TestNetShapesRequest(t *testing.T) {
	c := start(t, netServer(t, placesNet(t)))
	c.hello()
	c.send(`{"type":"net_shapes","request_id":"s","codes":["US","SE"]}`)
	e := c.next()
	b, _ := json.Marshal(e)
	// US has no shape and is left out.
	want := `{"available":true,"request_id":"s","shapes":[{"code":"SE","rings":[[11,55,11,60,24,69]]}],"type":"net_shapes"}`
	if string(b) != want {
		t.Errorf("event\n%s\nwant\n%s", b, want)
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}

	// Without the shapes data the list is empty, not null.
	c = start(t, netServer(t, &fakeNet{}))
	c.hello()
	c.send(`{"type":"net_shapes","request_id":"s","codes":["SE"]}`)
	if b, _ := json.Marshal(c.next()); string(b) != `{"available":false,"request_id":"s","shapes":[],"type":"net_shapes"}` {
		t.Errorf("no data: %s", b)
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestGeoSearchRequest(t *testing.T) {
	c := start(t, netServer(t, placesNet(t)))
	c.hello()
	// "stockholm" holds no country; "s" starts Sweden, is held in "United
	// States", starts "Stockholm Falls" and is held in "Östersund".
	c.send(`{"type":"geo_search","request_id":"g","query":"S"}`)
	b, _ := json.Marshal(c.next())
	want := `{"countries_available":true,"places":[` +
		`{"country":"SE","country_name":"Sweden","kind":"country","lat":62.25,"lon":15.5,"name":"Sweden","value":"SE"},` +
		`{"country":"US","country_name":"United States","kind":"country","lat":39.5,"lon":-99,"name":"United States","value":"US"},` +
		`{"country":"US","country_name":"United States","kind":"city","lat":45.25,"lon":-100.5,"name":"Stockholm Falls","value":"US/Stockholm Falls"},` +
		`{"country":"SE","country_name":"Sweden","kind":"city","name":"Östersund","value":"SE/Östersund"}` +
		`],"request_id":"g","type":"geo_places"}`
	if string(b) != want {
		t.Errorf("event\n%s\nwant\n%s", b, want)
	}
	// No case and no accents; the limit caps the list, countries first.
	c.send(`{"type":"geo_search","request_id":"h","query":"OSTER"}`)
	e := c.next()
	ps, _ := e["places"].([]any)
	if len(ps) != 1 || ps[0].(map[string]any)["value"] != "SE/Östersund" {
		t.Errorf("fold: %v", e)
	}
	c.send(`{"type":"geo_search","request_id":"i","query":"s","limit":1}`)
	e = c.next()
	ps, _ = e["places"].([]any)
	if len(ps) != 1 || ps[0].(map[string]any)["value"] != "SE" {
		t.Errorf("limit: %v", e)
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}

	// Without data the list is empty, not null.
	c = start(t, netServer(t, &fakeNet{}))
	c.hello()
	c.send(`{"type":"geo_search","request_id":"g","query":"s"}`)
	if b, _ := json.Marshal(c.next()); string(b) != `{"countries_available":false,"places":[],"request_id":"g","type":"geo_places"}` {
		t.Errorf("no data: %s", b)
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestNetShapesAndGeoSearchRefuse(t *testing.T) {
	many := make([]string, 301)
	for i := range many {
		many[i] = fmt.Sprintf(`"%c%c"`, 'A'+i/26%26, 'A'+i%26)
	}
	cases := []struct{ line, msg string }{
		{`"type":"net_shapes","codes":[]`, "1 to 300"},
		{`"type":"net_shapes"`, "1 to 300"},
		{`"type":"net_shapes","codes":[` + strings.Join(many, ",") + `]`, "1 to 300"},
		{`"type":"net_shapes","codes":["se"]`, "two capital letters"},
		{`"type":"net_shapes","codes":["SWE"]`, "two capital letters"},
		{`"type":"net_shapes","codes":["S1"]`, "two capital letters"},
		{`"type":"net_shapes","codes":["SE","US","SE"]`, "named twice"},
		{`"type":"net_shapes","codes":["SE"],"query":"x"`, "does not belong"},
		{`"type":"net_shapes","codes":["SE"],"path":"/etc"`, "does not belong"},
		{`"type":"net_shapes","codes":["SE"],"unknown":1`, "does not belong"},
		{`"type":"geo_search","query":""`, "1 to 64"},
		{`"type":"geo_search"`, "1 to 64"},
		{`"type":"geo_search","query":"` + strings.Repeat("a", 65) + `"`, "1 to 64"},
		{`"type":"geo_search","query":"a\u0007b"`, "control character"},
		{`"type":"geo_search","query":"a\nb"`, "control character"},
		{`"type":"geo_search","query":"a\u0085b"`, "control character"},
		{`"type":"geo_search","query":"s","limit":21`, "1 to 20"},
		{`"type":"geo_search","query":"s","limit":0`, "1 to 20"},
		{`"type":"geo_search","query":"s","limit":-1`, "1 to 20"},
		{`"type":"geo_search","query":"s","codes":["SE"]`, "does not belong"},
		{`"type":"geo_search","query":"s","path":"/etc"`, "does not belong"},
	}
	c := start(t, netServer(t, placesNet(t)))
	c.hello()
	for i, k := range cases {
		c.send(fmt.Sprintf(`{"request_id":"r%d",%s}`, i, k.line))
		e := c.next()
		if e.str("type") != "error" || e.str("code") != codeBadRequest || !strings.Contains(e.str("message"), k.msg) {
			t.Errorf("%s: %v", k.line, e)
		}
	}
	// A query of 64 bytes and limit 20 are taken; a field of a geo request is
	// refused in a firewall list request.
	c.send(`{"type":"geo_search","request_id":"ok","query":"` + strings.Repeat("é", 32) + `","limit":20}`)
	if e := c.next(); e.str("type") != "geo_places" {
		t.Errorf("64 bytes: %v", e)
	}
	if bad := fwListCheck(request{Type: opFwLog, Codes: []string{"SE"}}); bad != fwNotHereText {
		t.Errorf("fw_log with codes: %q", bad)
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
	if got := geoCheck(request{Type: netShapesType, Codes: []string{"SE"}}, nil); got != "" {
		t.Errorf("a good request was refused: %q", got)
	}
	// JSON turns bad UTF-8 into U+FFFD, so the check is called directly.
	bad := "a\xffb"
	if got := geoCheck(request{Type: geoSearchType, Query: &bad}, nil); !strings.Contains(got, "not valid text") {
		t.Errorf("bad UTF-8: %q", got)
	}
}

func TestGeoSearchFoldsNamesOnce(t *testing.T) {
	var folds atomic.Int64
	old := geoFold
	geoFold = func(s string) string { folds.Add(1); return old(s) }
	t.Cleanup(func() { geoFold = old })

	search := func(c *client, id, q string) {
		t.Helper()
		c.send(`{"type":"geo_search","request_id":"` + id + `","query":"` + q + `"}`)
		if e := c.next(); e.str("type") != geoPlacesType {
			t.Fatalf("answer = %v", e)
		}
	}
	net := placesNet(t)
	c := start(t, netServer(t, net))
	c.hello()
	// The first search folds the query and the two country names.
	search(c, "a", "S")
	if got := folds.Load(); got != 3 {
		t.Fatalf("first search folded %d times, want 3", got)
	}
	// The second one folds the query only.
	search(c, "b", "sw")
	if got := folds.Load(); got != 4 {
		t.Fatalf("second search folded %d times in all, want 4", got)
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}

	// A map that is loaded again is folded again.
	net2 := placesNet(t)
	c = start(t, netServer(t, net2))
	c.hello()
	search(c, "c", "sw")
	if got := folds.Load(); got != 7 {
		t.Fatalf("after a new map %d folds in all, want 7", got)
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}
