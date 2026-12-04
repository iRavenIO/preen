package netview

import (
	"context"
	"encoding/binary"
	"errors"
	"net/netip"
	"reflect"
	"strings"
	"testing"

	"gitlab.com/koushamad/preen/core/geo"
	"gitlab.com/koushamad/preen/core/memory"
	"gitlab.com/koushamad/preen/core/netmon"
)

func testRow(name string, uid uint32, pids ...int) memory.Row {
	r := memory.Row{Key: "k" + name, Name: name}
	for _, p := range pids {
		r.PIDs = append(r.PIDs, memory.ProcRef{PID: p, UID: uid})
	}
	return r
}

func testConn(pid int, remote string, port uint16) netmon.Conn {
	return netmon.Conn{PID: pid, Proto: "tcp", Family: 4, RemoteIP: netip.MustParseAddr(remote), RemotePort: port,
		LocalIP: netip.MustParseAddr("192.168.1.5"), LocalPort: 50000, State: "established"}
}

// testSource answers with the given rows and, for the asked PIDs, the given
// connections. It records the PIDs it was asked for.
func testSource(rows []memory.Row, conns []netmon.Conn, asked *[]int) Source {
	return Source{
		Processes: func(context.Context) (*memory.Snapshot, error) { return &memory.Snapshot{Rows: rows}, nil },
		Sockets: func(pids []int) (netmon.Result, error) {
			if asked != nil {
				*asked = append([]int(nil), pids...)
			}
			var r netmon.Result
			for _, c := range conns {
				for _, p := range pids {
					if p == c.PID {
						r.Conns = append(r.Conns, c)
					}
				}
			}
			return r, nil
		},
		UID: func() uint32 { return 501 },
	}
}

func testGeo(t *testing.T) Geo {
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
	return Geo{Table: tb, World: w}
}

func TestTakeUsesOnlyOwnUID(t *testing.T) {
	own := testRow("Mine", 501, 10)
	other := testRow("Theirs", 0, 20)
	conns := []netmon.Conn{testConn(10, "8.8.8.8", 443), testConn(20, "9.9.9.9", 443)}
	var asked []int
	rep, err := Take(context.Background(), testSource([]memory.Row{own, other}, conns, &asked), Geo{})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Rows) != 1 || rep.Rows[0].App != "Mine" || !reflect.DeepEqual(asked, []int{10}) {
		t.Fatalf("rows %+v asked %v", rep.Rows, asked)
	}
}

func TestTakeProcessError(t *testing.T) {
	src := testSource(nil, nil, nil)
	src.Processes = func(context.Context) (*memory.Snapshot, error) { return nil, errors.New("boom") }
	called := false
	src.Sockets = func([]int) (netmon.Result, error) { called = true; return netmon.Result{}, nil }
	_, err := Take(context.Background(), src, Geo{})
	if err == nil || !strings.Contains(err.Error(), "cannot read the process list") || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("err = %v", err)
	}
	if called {
		t.Error("the sockets were read after the process list failed")
	}
}

func TestTakeSocketError(t *testing.T) {
	src := testSource([]memory.Row{testRow("A", 501, 10)}, nil, nil)
	src.Sockets = func([]int) (netmon.Result, error) { return netmon.Result{}, errors.New("boom") }
	_, err := Take(context.Background(), src, Geo{})
	if err == nil || !strings.Contains(err.Error(), "cannot read the connections") || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("err = %v", err)
	}
}

func TestTakeNotesWithAndWithoutGeo(t *testing.T) {
	src := testSource([]memory.Row{testRow("A", 501, 10)}, []netmon.Conn{testConn(10, "8.8.8.8", 443)}, nil)
	rep, err := Take(context.Background(), src, testGeo(t))
	if err != nil {
		t.Fatal(err)
	}
	if !rep.GeoData || rep.Helper || !reflect.DeepEqual(rep.Notes, []string{LicenceLine, HelperLine}) {
		t.Fatalf("with geo: %+v", rep)
	}
	if r := rep.Rows[0]; r.Country != "US" || r.CountryName != "United States" {
		t.Errorf("row %+v", r)
	}
	rep, err = Take(context.Background(), src, Geo{})
	if err != nil {
		t.Fatal(err)
	}
	if rep.GeoData || rep.Helper || !reflect.DeepEqual(rep.Notes, []string{NoGeoLine, HelperLine}) {
		t.Fatalf("without geo: %+v", rep)
	}
	if rep.Rows[0].Country != "" {
		t.Errorf("a country without geo data: %+v", rep.Rows[0])
	}
	// No rows still gives arrays, never null.
	rep, err = Take(context.Background(), testSource(nil, nil, nil), Geo{})
	if err != nil || rep.Rows == nil || rep.Notes == nil {
		t.Fatalf("%v %+v", err, rep)
	}
}

func TestIsIncoming(t *testing.T) {
	visit := netmon.Conn{Proto: "tcp", LocalIP: netip.MustParseAddr("192.168.1.5"), LocalPort: 3000, State: "established"}
	wild := netmon.Conn{Proto: "tcp", LocalIP: netip.MustParseAddr("0.0.0.0"), LocalPort: 3000, State: "listen"}
	same := netmon.Conn{Proto: "tcp", LocalIP: netip.MustParseAddr("192.168.1.5"), LocalPort: 3000, State: "listen"}
	elsewhere := netmon.Conn{Proto: "tcp", LocalIP: netip.MustParseAddr("10.0.0.1"), LocalPort: 3000, State: "listen"}
	if !isIncoming(visit, []netmon.Conn{wild}) || !isIncoming(visit, []netmon.Conn{same}) {
		t.Error("a visitor of a listener is not incoming")
	}
	if isIncoming(visit, []netmon.Conn{elsewhere}) || isIncoming(visit, nil) {
		t.Error("a connection without a matching listener is incoming")
	}
	udp := visit
	udp.Proto, udp.State = "udp", ""
	if isIncoming(udp, []netmon.Conn{wild}) || isIncoming(wild, []netmon.Conn{wild}) {
		t.Error("UDP or a listener counts as incoming")
	}
}

func TestSortNetRowsAndCompareIP(t *testing.T) {
	rows := []Row{
		{App: "zed", IP: "9.9.9.9", Port: 443},
		{App: "Alpha", IP: "10.0.0.1", Port: 80},
		{App: "Alpha", IP: "1.1.1.1", Port: 80},
		{App: "Alpha", IP: "1.1.1.1", Port: 53},
	}
	sortNetRows(rows)
	var got []string
	for _, r := range rows {
		got = append(got, r.App+" "+r.IP)
	}
	if strings.Join(got, ",") != "Alpha 1.1.1.1,Alpha 1.1.1.1,Alpha 10.0.0.1,zed 9.9.9.9" || rows[0].Port != 53 {
		t.Fatalf("%v", rows)
	}
	if compareIP("10.0.0.1", "9.0.0.1") <= 0 || compareIP("", "1.1.1.1") >= 0 {
		t.Error("compareIP")
	}
}
