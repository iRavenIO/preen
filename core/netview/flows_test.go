package netview

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"net/netip"
	"strings"
	"testing"

	"gitlab.com/koushamad/preen/core/geo"
	"gitlab.com/koushamad/preen/core/memory"
	"gitlab.com/koushamad/preen/core/nethist"
	"gitlab.com/koushamad/preen/core/netmon"
)

func TestFlowsCarryAddressesAndPath(t *testing.T) {
	app := memory.Row{Key: "/Applications/Mail.app", Name: "Mail", BundleID: "com.apple.mail", BundlePath: "/Applications/Mail.app",
		PIDs: []memory.ProcRef{{PID: 10, UID: 501, Exe: "/Applications/Mail.app/Contents/MacOS/Mail"}}}
	tool := memory.Row{Key: "pid:20", Name: "curl", PIDs: []memory.ProcRef{{PID: 20, UID: 501, Exe: "/usr/bin/curl"}}}
	other := memory.Row{Key: "pid:30", Name: "rootd", PIDs: []memory.ProcRef{{PID: 30, UID: 0, Exe: "/usr/sbin/rootd"}}}
	listen := netmon.Conn{PID: 10, Proto: "tcp", Family: 4, LocalIP: netip.MustParseAddr("0.0.0.0"), LocalPort: 8080, State: "listen"}
	udpOpen := netmon.Conn{PID: 20, Proto: "udp", Family: 4, LocalIP: netip.MustParseAddr("0.0.0.0"), LocalPort: 5353}
	conns := []netmon.Conn{testConn(10, "8.8.8.8", 443), testConn(20, "9.9.9.9", 80), testConn(30, "1.1.1.1", 53), listen, udpOpen}
	src := testSource([]memory.Row{app, tool, other}, conns, nil)

	rows, err := Flows(context.Background(), src, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 {
		t.Fatalf("own rows %+v", rows)
	}
	m := rows[0]
	if m.App != "Mail" || m.PID != 10 || m.BundlePath != "/Applications/Mail.app" || m.UID != 501 ||
		m.Exe != "/Applications/Mail.app/Contents/MacOS/Mail" ||
		m.Local != netip.MustParseAddrPort("192.168.1.5:50000") || m.Remote != netip.MustParseAddrPort("8.8.8.8:443") {
		t.Errorf("mail %+v", m)
	}
	if c := rows[1]; c.App != "curl" || c.BundlePath != "" || c.Exe != "/usr/bin/curl" || c.Remote != netip.MustParseAddrPort("9.9.9.9:80") {
		t.Errorf("curl %+v", c)
	}
	all, err := Flows(context.Background(), src, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 3 || all[2].UID != 0 || all[2].App != "rootd" {
		t.Errorf("all %+v", all)
	}
}

func TestRowJSONUnchanged(t *testing.T) {
	r := Row{App: "Mail", BundleID: "com.apple.mail", PID: 10, Host: "imap.example.com", IP: "8.8.8.8", Country: "US",
		CountryName: "United States", Port: 993, Service: "imaps", Proto: "TCP", Direction: "outgoing", State: "established"}
	b, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"app":"Mail","bundle_id":"com.apple.mail","pid":10,"host":"imap.example.com","ip":"8.8.8.8","country":"US",` +
		`"country_name":"United States","port":993,"service":"imaps","proto":"TCP","direction":"outgoing","state":"established"}`
	if string(b) != want {
		t.Errorf("row\n%s\nwant\n%s", b, want)
	}
	// The flow row adds nothing to what a Row sends.
	rep, err := Take(context.Background(), testSource([]memory.Row{testRow("Mine", 501, 10)}, []netmon.Conn{testConn(10, "8.8.8.8", 443)}, nil), Geo{})
	if err != nil {
		t.Fatal(err)
	}
	b, _ = json.Marshal(rep.Rows[0])
	if string(b) != `{"app":"Mine","pid":10,"ip":"8.8.8.8","port":443,"service":"HTTPS","proto":"TCP","direction":"outgoing","state":"established"}` {
		t.Errorf("take row %s", b)
	}
}

func flowRow(app, bundleID, exe string, uid uint32, remote string) FlowRow {
	return FlowRow{Row: Row{App: app, BundleID: bundleID, PID: 10, Proto: "TCP", Direction: "outgoing"}, UID: uid, Exe: exe,
		Local: netip.MustParseAddrPort("192.168.1.5:50000"), Remote: netip.MustParseAddrPort(remote)}
}

func TestToFlowsAppKey(t *testing.T) {
	long := "/" + strings.Repeat("a", 300)
	cases := []struct {
		row  FlowRow
		want string
	}{
		{flowRow("Mail", "com.apple.mail", "/Applications/Mail.app/Contents/MacOS/Mail", 501, "8.8.8.8:443"), "com.apple.mail"},
		{flowRow("curl", "", "/usr/bin/curl", 501, "8.8.8.8:443"), "path:/usr/bin/curl"},
		{flowRow("thing", "", "", 501, "8.8.8.8:443"), "name:thing"},
		// A path too long for a key falls to the name.
		{flowRow("long", "", long, 501, "8.8.8.8:443"), "name:long"},
		// A bundle id that does not have the shape of one is no bundle id.
		{flowRow("odd", "path:/usr/bin/curl", "/usr/bin/odd", 501, "8.8.8.8:443"), "path:/usr/bin/odd"},
		{flowRow("", "", "", 501, "8.8.8.8:443"), "name:process 10"},
		{flowRow("bad\x01name", "", "", 501, "8.8.8.8:443"), "name:bad name"},
	}
	for _, c := range cases {
		got, _ := ToFlows([]FlowRow{c.row}, nil, Geo{}, nil)
		if len(got) != 1 || got[0].AppKey != c.want {
			t.Errorf("%q %q: %+v", c.row.App, c.row.BundleID, got)
			continue
		}
		if err := requestOf(got[0]).Valid(); err != nil {
			t.Errorf("%q: the recorder would refuse it: %v", c.want, err)
		}
	}
	// A listening row is no flow.
	l := flowRow("Mail", "", "", 501, "8.8.8.8:443")
	l.Direction = "listening"
	if got, _ := ToFlows([]FlowRow{l}, nil, Geo{}, nil); len(got) != 0 {
		t.Errorf("listening %+v", got)
	}
}

func TestToFlowsCountryPoint(t *testing.T) {
	g := testGeo(t)
	m := []byte("AVGM\x01")
	m = binary.BigEndian.AppendUint16(m, 2)
	m = append(m, "SE\x06Sweden"...)
	m = binary.BigEndian.AppendUint16(m, uint16(1500))
	m = binary.BigEndian.AppendUint16(m, uint16(6200))
	m = append(m, "US\x0dUnited States"...)
	m = binary.BigEndian.AppendUint16(m, uint16(0x10000-9850))
	m = binary.BigEndian.AppendUint16(m, uint16(3950))
	m = binary.BigEndian.AppendUint32(m, 0)
	w, err := geo.ParseGeoMap(m)
	if err != nil {
		t.Fatal(err)
	}
	g.World = w
	rows := []FlowRow{flowRow("a", "", "", 501, "8.8.8.8:443"), flowRow("b", "", "", 501, "[2a00::1]:443"), flowRow("c", "", "", 501, "1.1.1.1:443")}
	got, _ := ToFlows(rows, nil, g, func(ip string) string {
		if ip == "8.8.8.8" {
			return "dns.google"
		}
		return ""
	})
	if len(got) != 3 {
		t.Fatalf("%+v", got)
	}
	us := got[0]
	if us.Country != "US" || us.CountryName != "United States" || us.Place != "" || us.Lon == nil || *us.Lon != -98.5 || *us.Lat != 39.5 || us.Host != "dns.google" {
		t.Errorf("us %+v", us)
	}
	if se := got[1]; se.Country != "SE" || *se.Lon != 15 || *se.Lat != 62 || se.Host != "" {
		t.Errorf("se %+v", se)
	}
	// No country known: no point.
	if zz := got[2]; zz.Lon != nil || zz.Lat != nil || zz.CountryName != "" {
		t.Errorf("unknown %+v", zz)
	}
	// Without the map: the country, no point.
	g.World = nil
	got, _ = ToFlows(rows[:1], nil, g, nil)
	if got[0].Country != "US" || got[0].Lon != nil {
		t.Errorf("no map %+v", got[0])
	}
}

func TestToFlowsSizesFalseWithoutBytes(t *testing.T) {
	defer func(f func() uint32) { selfUID = f }(selfUID)
	selfUID = func() uint32 { return 0 }
	own := flowRow("rootd", "", "/usr/sbin/rootd", 0, "8.8.8.8:443")
	theirs := flowRow("Mail", "com.apple.mail", "", 501, "9.9.9.9:443")
	theirs.Local = netip.MustParseAddrPort("192.168.1.5:50001")
	key := func(r FlowRow) netmon.FlowKey { return netmon.FlowKey{Proto: "tcp", Local: r.Local, Remote: r.Remote} }
	both := map[netmon.FlowKey]netmon.Bytes{key(own): {In: 10, Out: 20}, key(theirs): {In: 30, Out: 40}}
	onlyOwn := map[netmon.FlowKey]netmon.Bytes{key(own): {In: 10, Out: 20}}

	if _, sizes := ToFlows([]FlowRow{own, theirs}, nil, Geo{}, nil); sizes {
		t.Error("no table, sizes true")
	}
	if _, sizes := ToFlows([]FlowRow{own, theirs}, map[netmon.FlowKey]netmon.Bytes{}, Geo{}, nil); sizes {
		t.Error("an empty table, sizes true")
	}
	if _, sizes := ToFlows([]FlowRow{own, theirs}, onlyOwn, Geo{}, nil); sizes {
		t.Error("nothing for another user's flows, sizes true")
	}
	got, sizes := ToFlows([]FlowRow{own, theirs}, both, Geo{}, nil)
	if !sizes || got[0].BytesIn != 10 || got[0].BytesOut != 20 || got[1].BytesIn != 30 || got[1].BytesOut != 40 {
		t.Errorf("both %v %+v", sizes, got)
	}
	// No flow at all: the table was read, sizes are true.
	if _, sizes := ToFlows(nil, map[netmon.FlowKey]netmon.Bytes{}, Geo{}, nil); !sizes {
		t.Error("no flows, sizes false")
	}
}

// requestOf is the request the recorder makes of a flow when it first sees it.
func requestOf(f nethist.Flow) nethist.Request {
	return nethist.Request{Seq: 1, At: 1000, AppKey: f.AppKey, App: f.App, BundleID: f.BundleID, Path: f.Path, Host: f.Host,
		IP: f.Remote.Addr().Unmap().String(), Port: f.Remote.Port(), Proto: f.Proto, Direction: f.Direction, Country: f.Country,
		CountryName: f.CountryName, Place: f.Place, Lon: f.Lon, Lat: f.Lat, BytesIn: f.BytesIn, BytesOut: f.BytesOut}
}

func TestToFlowsCarriesConnecting(t *testing.T) {
	rows := []FlowRow{
		flowRow("A", "com.example.a", "/a", selfUID(), "93.184.216.34:443"),
		flowRow("A", "com.example.a", "/a", selfUID(), "93.184.216.35:443"),
		flowRow("A", "com.example.a", "/a", selfUID(), "93.184.216.36:443"),
		flowRow("A", "com.example.a", "/a", selfUID(), "93.184.216.37:443"),
	}
	rows[0].State = "syn-sent"
	rows[1].State = "established"
	rows[2].State = "syn-sent"
	rows[2].Proto = "UDP"
	flows, _ := ToFlows(rows, nil, Geo{}, nil)
	want := []bool{true, false, false, false}
	if len(flows) != len(want) {
		t.Fatalf("flows %+v", flows)
	}
	for i, f := range flows {
		if f.Connecting != want[i] {
			t.Errorf("flow %d (%s %s): connecting %v", i, f.Proto, rows[i].State, f.Connecting)
		}
	}
	// Not stored: the request of a connecting flow has no such field.
	if b, _ := json.Marshal(requestOf(flows[0])); strings.Contains(string(b), "connect") {
		t.Errorf("%s", b)
	}
}
