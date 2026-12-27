package serve

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/iRavenIO/preen/core/geo"
	"github.com/iRavenIO/preen/core/netview"
)

// fakeNet stands in for *realNet: no real sockets and no data files.
type fakeNet struct {
	take   func(ctx context.Context) (netview.Report, error)
	world  *geo.Map
	table  *geo.Table
	cities *geo.Cities
	shapes *geo.Shapes
}

func (f *fakeNet) Take(ctx context.Context) (netview.Report, error) { return f.take(ctx) }
func (f *fakeNet) Map() *geo.Map                                    { return f.world }
func (f *fakeNet) Geo() netview.Geo {
	return netview.Geo{Table: f.table, World: f.world, City: f.cities, Shapes: f.shapes}
}

func netServer(t *testing.T, f *fakeNet) *server {
	t.Helper()
	s := testServer(&fakeEngine{store: openStore(t)})
	s.net = f
	return s
}

func keysOf(m map[string]any) []string {
	var ks []string
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}

func TestNetSnapshotAnswersRows(t *testing.T) {
	f := &fakeNet{take: func(context.Context) (netview.Report, error) {
		return netview.Report{
			Rows: []netview.Row{
				{App: "Browser", BundleID: "org.example.b", PID: 10, Host: "example.org", IP: "8.8.8.8", Country: "US",
					CountryName: "United States", Port: 443, Service: "HTTPS", Proto: "TCP", Direction: "outgoing", State: "established"},
				{App: "Browser", PID: 11, IP: "0.0.0.0", Port: 3000, Proto: "TCP", Direction: "listening", State: "listen"},
			},
			GeoData: true, Unread: 2, Truncated: true, Partial: 1,
			Notes: []string{netview.LicenceLine, netview.HelperLine},
		}, nil
	}}
	c := start(t, netServer(t, f))
	c.hello()
	c.send(`{"type":"net_snapshot","request_id":"n1"}`)
	e := c.next()
	if e.str("type") != "net_snapshot" || e.str("request_id") != "n1" {
		t.Fatalf("event = %v", e)
	}
	want := []string{"geo_data", "helper", "notes", "partial", "request_id", "rows", "truncated", "type", "unread"}
	if got := keysOf(e); !reflect.DeepEqual(got, want) {
		t.Errorf("keys = %v, want %v", got, want)
	}
	if e["geo_data"] != true || e["helper"] != false || e["unread"] != float64(2) || e["truncated"] != true || e["partial"] != float64(1) {
		t.Errorf("event = %v", e)
	}
	rows, _ := e["rows"].([]any)
	if len(rows) != 2 {
		t.Fatalf("rows = %v", e["rows"])
	}
	r0 := rows[0].(map[string]any)
	full := []string{"app", "bundle_id", "country", "country_name", "direction", "host", "ip", "pid", "port", "proto", "service", "state"}
	if got := keysOf(r0); !reflect.DeepEqual(got, full) {
		t.Errorf("row keys = %v, want %v", got, full)
	}
	if r0["app"] != "Browser" || r0["bundle_id"] != "org.example.b" || r0["pid"] != float64(10) || r0["host"] != "example.org" ||
		r0["ip"] != "8.8.8.8" || r0["country"] != "US" || r0["country_name"] != "United States" || r0["port"] != float64(443) ||
		r0["service"] != "HTTPS" || r0["proto"] != "TCP" || r0["direction"] != "outgoing" || r0["state"] != "established" {
		t.Errorf("row 0 = %v", r0)
	}
	r1 := rows[1].(map[string]any)
	short := []string{"app", "direction", "ip", "pid", "port", "proto", "state"}
	if got := keysOf(r1); !reflect.DeepEqual(got, short) {
		t.Errorf("row 1 keys = %v, want %v", got, short)
	}
	notes, _ := e["notes"].([]any)
	if len(notes) != 2 || notes[0] != netview.LicenceLine || notes[1] != netview.HelperLine {
		t.Errorf("notes = %v", e["notes"])
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestNetSnapshotEmptyRowsIsArray(t *testing.T) {
	f := &fakeNet{take: func(context.Context) (netview.Report, error) { return netview.Report{}, nil }}
	c := start(t, netServer(t, f))
	c.hello()
	c.send(`{"type":"net_snapshot","request_id":"n"}`)
	e := c.next()
	b, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"rows":[]`) || !strings.Contains(string(b), `"notes":[]`) {
		t.Errorf("event = %s", b)
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestNetSnapshotFailureHidesError(t *testing.T) {
	f := &fakeNet{take: func(context.Context) (netview.Report, error) {
		return netview.Report{}, errors.New("cannot read the connections: open /Users/secret/x: denied")
	}}
	c := start(t, netServer(t, f))
	c.hello()
	c.send(`{"type":"net_snapshot","request_id":"n"}`)
	e := c.expectError("n", "net-failed")
	if e.str("message") != "the connections could not be read" {
		t.Errorf("message = %q", e.str("message"))
	}
	b, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "/Users/secret") {
		t.Errorf("the path reached the client: %s", b)
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(c.errw.String(), "/Users/secret") {
		t.Errorf("the raw error is not in the log: %q", c.errw.String())
	}
}

func TestNetSnapshotCancelled(t *testing.T) {
	started := make(chan struct{})
	f := &fakeNet{take: func(ctx context.Context) (netview.Report, error) {
		close(started)
		<-ctx.Done()
		return netview.Report{}, ctx.Err()
	}}
	c := start(t, netServer(t, f))
	c.hello()
	c.send(`{"type":"net_snapshot","request_id":"n"}`)
	<-started
	c.send(`{"type":"cancel","request_id":"x","target":"n"}`)
	e := c.expectError("n", "cancelled")
	if e.str("message") != "the request was cancelled" {
		t.Errorf("message = %q", e.str("message"))
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestNetMapAnswersCountriesAndLand(t *testing.T) {
	f := &fakeNet{world: &geo.Map{
		Countries: []geo.Country{
			{Code: "SE", Name: "Sweden", Dot: geo.Point{Lon: 1550, Lat: 6225}},
			{Code: "US", Name: "United States", Dot: geo.Point{Lon: -9900, Lat: 3950}},
		},
		Land: [][]geo.Point{{{Lon: 0, Lat: 0}, {Lon: 1000, Lat: 0}, {Lon: 1000, Lat: -1050}}},
	}}
	c := start(t, netServer(t, f))
	c.hello()
	c.send(`{"type":"net_map","request_id":"m"}`)
	e := c.next()
	if e.str("type") != "net_map" || e.str("request_id") != "m" || e["available"] != true {
		t.Fatalf("event = %v", e)
	}
	if got, want := keysOf(e), []string{"available", "countries", "geo_data", "land", "request_id", "type"}; !reflect.DeepEqual(got, want) {
		t.Errorf("keys = %v, want %v", got, want)
	}
	cs, _ := e["countries"].([]any)
	if len(cs) != 2 {
		t.Fatalf("countries = %v", e["countries"])
	}
	se, us := cs[0].(map[string]any), cs[1].(map[string]any)
	if se["code"] != "SE" || se["name"] != "Sweden" || se["lon"] != 15.5 || se["lat"] != 62.25 {
		t.Errorf("SE = %v", se)
	}
	if us["code"] != "US" || us["lon"] != -99.0 || us["lat"] != 39.5 {
		t.Errorf("US = %v", us)
	}
	land, _ := e["land"].([]any)
	if len(land) != 1 {
		t.Fatalf("land = %v", e["land"])
	}
	ring := land[0].([]any)
	if len(ring) != 3 || !reflect.DeepEqual(ring[1], []any{10.0, 0.0}) || !reflect.DeepEqual(ring[2], []any{10.0, -10.5}) {
		t.Errorf("ring = %v", ring)
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestNetMapWithoutData(t *testing.T) {
	c := start(t, netServer(t, &fakeNet{}))
	c.hello()
	c.send(`{"type":"net_map","request_id":"m"}`)
	e := c.next()
	b, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	if e.str("type") != "net_map" || e["available"] != false ||
		!strings.Contains(string(b), `"countries":[]`) || !strings.Contains(string(b), `"land":[]`) {
		t.Errorf("event = %s", b)
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestHelloListsNetwork(t *testing.T) {
	c := start(t, testServer(&fakeEngine{store: openStore(t)}))
	c.send(`{"type":"hello","request_id":"1","protocol":1}`)
	caps, _ := c.next()["capabilities"].([]any)
	if len(caps) < 3 || caps[len(caps)-3] != "network" || caps[len(caps)-2] != "network-history" || caps[len(caps)-1] != "geo-places" {
		t.Errorf("capabilities = %v, want network, network-history and geo-places last", caps)
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}
