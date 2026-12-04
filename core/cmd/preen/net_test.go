package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"net"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"gitlab.com/koushamad/preen/core/geo"
	"gitlab.com/koushamad/preen/core/memory"
	"gitlab.com/koushamad/preen/core/netmon"
	"gitlab.com/koushamad/preen/core/netview"
)

// netTestRun runs `preen net` with the seams of the test and returns the
// output. It restores the seams afterwards.
func netTestRun(t *testing.T, ctx context.Context, args ...string) (int, string, string) {
	t.Helper()
	var out, errb bytes.Buffer
	a := newApp(strings.NewReader(""), &out, &errb)
	a.version = "v0.0.0-test"
	a.ctx = ctx
	code := a.execute(append([]string{"net"}, args...))
	return code, out.String(), errb.String()
}

// netTestSeams sets the process list, the sockets and the geo data for one test.
func netTestSeams(t *testing.T, rows []memory.Row, conns []netmon.Conn, g netview.Geo) {
	t.Helper()
	oldS, oldG, oldW, oldM := netSource, netGeoLoad, netWait, netMaxRounds
	t.Cleanup(func() {
		netSource, netGeoLoad, netWait, netMaxRounds = oldS, oldG, oldW, oldM
	})
	netSource.UID = func() uint32 { return 501 }
	netSource.Processes = func(context.Context) (*memory.Snapshot, error) { return &memory.Snapshot{Rows: rows}, nil }
	netSource.Sockets = func(pids []int) (netmon.Result, error) {
		var r netmon.Result
		for _, c := range conns {
			for _, p := range pids {
				if p == c.PID {
					r.Conns = append(r.Conns, c)
				}
			}
		}
		return r, nil
	}
	netGeoLoad = func(string) netview.Geo { return g }
}

func netTestRow(name, bundle string, pids ...int) memory.Row {
	r := memory.Row{Key: "k" + name, Name: name, BundleID: bundle}
	for _, p := range pids {
		r.PIDs = append(r.PIDs, memory.ProcRef{PID: p, UID: 501})
	}
	return r
}

func netTestGeo(t *testing.T) netview.Geo {
	t.Helper()
	b := []byte("AVGI\x01" + "2026-12 ")
	b = binary.BigEndian.AppendUint16(b, 3)
	b = append(b, "ZZUSSE"...)
	b = binary.BigEndian.AppendUint32(b, 3)
	b = binary.BigEndian.AppendUint32(b, 2)
	for _, v := range []uint32{0, 0x08080000, 0x08090000} {
		b = binary.BigEndian.AppendUint32(b, v)
	}
	b = append(b, 0, 1, 0)
	for _, v := range []uint64{0, 0x2a00000000000000} {
		b = binary.BigEndian.AppendUint64(b, v)
	}
	b = append(b, 0, 2)
	tb, err := geo.ParseGeoIP(b)
	if err != nil {
		t.Fatal(err)
	}
	m := []byte("AVGM\x01")
	m = binary.BigEndian.AppendUint16(m, 2)
	m = append(m, "SE\x06Sweden\x00\x00\x00\x00US\x0dUnited States\x00\x00\x00\x00"...)
	m = binary.BigEndian.AppendUint32(m, 0)
	w, err := geo.ParseGeoMap(m)
	if err != nil {
		t.Fatal(err)
	}
	return netview.Geo{Table: tb, World: w}
}

func netTestConn(pid int, proto, remote string, port uint16, state string) netmon.Conn {
	ip := netip.MustParseAddr(remote)
	fam := 4
	if ip.Is6() {
		fam = 6
	}
	return netmon.Conn{PID: pid, Proto: proto, Family: fam, RemoteIP: ip, RemotePort: port, LocalIP: netip.MustParseAddr("192.168.1.5"), LocalPort: 50000, State: state}
}

type netTestJSON struct {
	Rows    []netview.Row `json:"rows"`
	GeoData bool          `json:"geo_data"`
	Helper  bool          `json:"helper"`
	Notes   []string      `json:"notes"`
}

func TestNetShowsListenerAndConnection(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	accepted := make(chan net.Conn, 1)
	go func() {
		c, err := ln.Accept()
		if err == nil {
			accepted <- c
		}
	}()
	c, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	select {
	case s := <-accepted:
		defer s.Close()
	case <-time.After(5 * time.Second):
		t.Fatal("the connection was not accepted")
	}
	port := uint16(ln.Addr().(*net.TCPAddr).Port)
	// The real socket reader, with this test process as the only app.
	oldS := netSource
	defer func() { netSource = oldS }()
	netSource.Processes = func(context.Context) (*memory.Snapshot, error) {
		return &memory.Snapshot{Rows: []memory.Row{netTestRow("Test app", "org.example.t", os.Getpid())}}, nil
	}
	netSource.UID = func() uint32 { return 501 }
	code, out, errs := netTestRun(t, context.Background(), "--json")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errs)
	}
	var rep netTestJSON
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("%v: %q", err, out)
	}
	var listening, outgoing, incoming bool
	for _, r := range rep.Rows {
		if r.App != "Test app" || r.PID != os.Getpid() || r.Proto != "TCP" {
			continue
		}
		if r.Direction == "listening" && r.Port == port && r.State == "listen" {
			listening = true
		}
		if r.Direction == "outgoing" && r.Port == port && r.IP == "127.0.0.1" && r.State == "established" {
			outgoing = true
		}
		if r.Direction == "incoming" && r.Port == port && r.IP == "127.0.0.1" && r.State == "established" {
			incoming = true
		}
		if r.Country != "" {
			t.Errorf("a loopback row has a country: %+v", r)
		}
	}
	if !listening || !outgoing || !incoming {
		t.Fatalf("listening=%v outgoing=%v incoming=%v in %+v", listening, outgoing, incoming, rep.Rows)
	}
}

func TestNetRealProcessList(t *testing.T) {
	// The default process list and socket reader must run and print JSON.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	oldG := netGeoLoad
	defer func() { netGeoLoad = oldG }()
	netGeoLoad = func(string) netview.Geo { return netview.Geo{} }
	code, out, errs := netTestRun(t, context.Background(), "--json")
	if code != 0 && strings.Contains(errs, "test build") {
		t.Skip("the test build has no kernel figures")
	}
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errs)
	}
	var rep netTestJSON
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("%v: %q", err, out)
	}
	want := uint16(ln.Addr().(*net.TCPAddr).Port)
	for _, r := range rep.Rows {
		if r.Direction == "listening" && r.Port == want && r.PID == os.Getpid() {
			return
		}
	}
	t.Fatalf("the listener on port %d is not listed in %d rows", want, len(rep.Rows))
}

func TestNetWithGeoData(t *testing.T) {
	conns := []netmon.Conn{
		netTestConn(10, "tcp", "8.8.8.8", 443, "established"),
		netTestConn(10, "udp", "2a00::1", 443, ""),
		netTestConn(10, "tcp", "192.168.1.9", 22, "established"),
		netTestConn(10, "tcp", "9.9.9.9", 8443, "established"),
		{PID: 10, Proto: "tcp", Family: 4, LocalIP: netip.MustParseAddr("0.0.0.0"), LocalPort: 3000, State: "listen"},
		// A listener on a public address must still get no country.
		{PID: 10, Proto: "tcp", Family: 4, LocalIP: netip.MustParseAddr("8.8.8.8"), LocalPort: 3001, State: "listen"},
		// A visitor of the listener on port 3000, with a country.
		{PID: 10, Proto: "tcp", Family: 4, LocalIP: netip.MustParseAddr("192.168.1.5"), LocalPort: 3000,
			RemoteIP: netip.MustParseAddr("8.8.4.4"), RemotePort: 50123, State: "established"},
	}
	netTestSeams(t, []memory.Row{netTestRow("Browser", "org.example.b", 10)}, conns, netTestGeo(t))
	code, out, errs := netTestRun(t, context.Background(), "--json")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errs)
	}
	var rep netTestJSON
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatal(err)
	}
	if !rep.GeoData || rep.Helper || len(rep.Rows) != 7 {
		t.Fatalf("%+v", rep)
	}
	got := map[string]netview.Row{}
	for _, r := range rep.Rows {
		if r.Port == 3001 {
			continue
		}
		got[r.IP+"/"+r.Proto] = r
	}
	if r := got["8.8.8.8/TCP"]; r.Country != "US" || r.CountryName != "United States" || r.Port != 443 || r.Service != "HTTPS" || r.Direction != "outgoing" {
		t.Errorf("8.8.8.8: %+v", r)
	}
	if r := got["2a00::1/UDP"]; r.Country != "SE" || r.Service != "QUIC" || r.State != "" {
		t.Errorf("2a00::1: %+v", r)
	}
	if r := got["192.168.1.9/TCP"]; r.Country != "" || r.Service != "SSH" {
		t.Errorf("local: %+v", r)
	}
	if r := got["9.9.9.9/TCP"]; r.Country != "" || r.Service != "HTTPS alternate" {
		t.Errorf("9.9.9.9 (gap): %+v", r)
	}
	var pub netview.Row
	for _, r := range rep.Rows {
		if r.Direction == "listening" && r.Port == 3001 {
			pub = r
		}
		if r.IP == "8.8.4.4" {
			if r.Direction != "incoming" || r.Port != 3000 || r.Country != "US" || r.CountryName != "United States" {
				t.Errorf("visitor: %+v", r)
			}
		}
	}
	if pub.IP != "8.8.8.8" || pub.Country != "" {
		t.Errorf("public listener: %+v", pub)
	}
	if r := got["0.0.0.0/TCP"]; r.Direction != "listening" || r.Port != 3000 || r.Country != "" {
		t.Errorf("listener: %+v", r)
	}
	// Text output: the licence line and the helper line.
	code, out, _ = netTestRun(t, context.Background())
	if code != 0 || !strings.Contains(out, "IP geolocation by DB-IP (db-ip.com), CC BY 4.0.") ||
		!strings.Contains(out, "Install the helper to see every app and the names of the hosts.") ||
		!strings.Contains(out, "Browser (7 connections)") || !strings.Contains(out, "US United States") ||
		!strings.Contains(out, "443 HTTPS") || !strings.Contains(out, "no name") {
		t.Fatalf("%d\n%s", code, out)
	}
}

func TestNetWithoutGeoData(t *testing.T) {
	netTestSeams(t, []memory.Row{netTestRow("Browser", "", 10)}, []netmon.Conn{netTestConn(10, "tcp", "8.8.8.8", 443, "established")}, netview.Geo{})
	code, out, _ := netTestRun(t, context.Background())
	if code != 0 || strings.Contains(out, "DB-IP") || strings.Contains(out, "US") ||
		!strings.Contains(out, "No IP geolocation data is installed") ||
		!strings.Contains(out, "Install the helper") || !strings.Contains(out, "8.8.8.8") {
		t.Fatalf("%d\n%s", code, out)
	}
	_, out, _ = netTestRun(t, context.Background(), "--json")
	var rep netTestJSON
	if err := json.Unmarshal([]byte(out), &rep); err != nil || rep.GeoData || rep.Rows[0].Country != "" {
		t.Fatalf("%v %+v", err, rep)
	}
	for _, n := range rep.Notes {
		if strings.Contains(n, "DB-IP") {
			t.Errorf("licence line without geo data: %q", n)
		}
	}
}

func TestNetGroupsAndSorts(t *testing.T) {
	rows := []memory.Row{netTestRow("zed", "", 1), netTestRow("Alpha", "", 2, 3)}
	conns := []netmon.Conn{
		netTestConn(1, "tcp", "9.9.9.9", 443, "established"),
		netTestConn(3, "tcp", "8.8.8.8", 443, "established"),
		netTestConn(2, "tcp", "1.1.1.1", 80, "established"),
		netTestConn(2, "tcp", "1.1.1.1", 53, "established"),
		netTestConn(2, "tcp", "10.0.0.1", 80, "established"),
	}
	netTestSeams(t, rows, conns, netview.Geo{})
	_, out, _ := netTestRun(t, context.Background(), "--json")
	var rep netTestJSON
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatal(err)
	}
	var order []string
	for _, r := range rep.Rows {
		order = append(order, r.App+" "+r.IP+":"+strconv.Itoa(int(r.Port)))
	}
	want := "Alpha 1.1.1.1:53,Alpha 1.1.1.1:80,Alpha 8.8.8.8:443,Alpha 10.0.0.1:80,zed 9.9.9.9:443"
	if strings.Join(order, ",") != want {
		t.Fatalf("%v", order)
	}
	_, out, _ = netTestRun(t, context.Background())
	if !strings.Contains(out, "Alpha (4 connections)") || !strings.Contains(out, "zed (1 connection)") ||
		strings.Index(out, "Alpha") > strings.Index(out, "zed") {
		t.Fatalf("%s", out)
	}
}

func TestNetQuotesHostileNames(t *testing.T) {
	name := "Evil\x1b[31m‮App\x07\nline"
	netTestSeams(t, []memory.Row{netTestRow(name, "", 10)}, []netmon.Conn{netTestConn(10, "tcp", "8.8.8.8", 443, "established")}, netview.Geo{})
	_, out, _ := netTestRun(t, context.Background())
	for _, bad := range []string{"\x1b", "‮", "\x07"} {
		if strings.Contains(out, bad) {
			t.Errorf("output holds %q", bad)
		}
	}
	if !strings.Contains(out, "Evil?[31m?App??line (1 connection)") {
		t.Errorf("%q", out)
	}
	// JSON escapes control characters on its own.
	_, out, _ = netTestRun(t, context.Background(), "--json")
	if strings.ContainsAny(out, "\x1b\x07") {
		t.Errorf("raw control character in JSON")
	}
}

func TestNetWatchStopsAfterRounds(t *testing.T) {
	netTestSeams(t, []memory.Row{netTestRow("A", "", 10)}, []netmon.Conn{netTestConn(10, "tcp", "8.8.8.8", 443, "established")}, netview.Geo{})
	var waits []time.Duration
	netWait = func(_ context.Context, d time.Duration) bool { waits = append(waits, d); return true }
	netMaxRounds = 3
	code, out, errs := netTestRun(t, context.Background(), "--watch")
	if code != 0 || strings.Count(out, "A (1 connection)") != 3 {
		t.Fatalf("%d %q %q", code, out, errs)
	}
	if len(waits) != 2 || waits[0] != 2*time.Second {
		t.Fatalf("waits %v", waits)
	}
	// JSON with --watch is one line per round.
	waits = nil
	_, out, _ = netTestRun(t, context.Background(), "--watch", "--json")
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 3 {
		t.Fatalf("%d lines", len(lines))
	}
	for _, l := range lines {
		var rep netTestJSON
		if err := json.Unmarshal([]byte(l), &rep); err != nil || len(rep.Rows) != 1 {
			t.Fatalf("%v %q", err, l)
		}
	}
}

func TestNetWatchStopsWhenInterrupted(t *testing.T) {
	netTestSeams(t, []memory.Row{netTestRow("A", "", 10)}, nil, netview.Geo{})
	ctx, cancel := context.WithCancel(context.Background())
	rounds := 0
	netWait = func(ctx context.Context, _ time.Duration) bool {
		rounds++
		if rounds == 2 {
			cancel()
		}
		return ctx.Err() == nil
	}
	code, out, _ := netTestRun(t, ctx, "--watch")
	if code != 0 || rounds != 2 || strings.Count(out, "No connections were found.") != 2 {
		t.Fatalf("%d rounds %d\n%s", code, rounds, out)
	}
}

func TestNetRefusesArguments(t *testing.T) {
	if code, _, _ := netTestRun(t, context.Background(), "extra"); code == 0 {
		t.Fatal("an argument was accepted")
	}
}

func TestNetShowsOnlyOwnProcesses(t *testing.T) {
	own := netTestRow("Mine", "", 10)
	other := netTestRow("Theirs", "", 20)
	other.PIDs[0].UID = 0
	conns := []netmon.Conn{netTestConn(10, "tcp", "8.8.8.8", 443, "established"), netTestConn(20, "tcp", "9.9.9.9", 443, "established")}
	netTestSeams(t, []memory.Row{own, other}, conns, netview.Geo{})
	var asked []int
	inner := netSource.Sockets
	netSource.Sockets = func(pids []int) (netmon.Result, error) { asked = pids; return inner(pids) }
	netSource.Processes = func(context.Context) (*memory.Snapshot, error) {
		return &memory.Snapshot{Rows: []memory.Row{own, other}, Unread: 255}, nil
	}
	_, out, _ := netTestRun(t, context.Background(), "--json")
	var rep struct {
		Rows   []netview.Row `json:"rows"`
		Unread int           `json:"unread"`
	}
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatal(err)
	}
	if len(rep.Rows) != 1 || rep.Rows[0].App != "Mine" || len(asked) != 1 || asked[0] != 10 {
		t.Fatalf("rows %+v asked %v", rep.Rows, asked)
	}
	if rep.Unread != 0 {
		t.Errorf("other users' processes were counted as unread: %d", rep.Unread)
	}
}

func TestNetSaysWhenProcessesAreOnlyPartlyRead(t *testing.T) {
	netTestSeams(t, []memory.Row{netTestRow("A", "", 10)}, nil, netview.Geo{})
	netSource.Sockets = func([]int) (netmon.Result, error) {
		return netmon.Result{PartialPIDs: 2, Truncated: true, Unread: 1}, nil
	}
	_, out, _ := netTestRun(t, context.Background())
	if !strings.Contains(out, "2 processes have more open files than are read") || !strings.Contains(out, "1 process could not be read") {
		t.Fatalf("%s", out)
	}
}

func TestNetInterruptIsACleanStop(t *testing.T) {
	netTestSeams(t, []memory.Row{netTestRow("A", "", 10)}, nil, netview.Geo{})
	ctx, cancel := context.WithCancel(context.Background())
	netSource.Processes = func(context.Context) (*memory.Snapshot, error) { cancel(); return nil, ctx.Err() }
	if code, _, errs := netTestRun(t, ctx); code != 0 || errs != "" {
		t.Fatalf("%d %q", code, errs)
	}
}
