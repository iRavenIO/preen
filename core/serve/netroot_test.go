package serve

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"gitlab.com/koushamad/preen/core/geo"
	"gitlab.com/koushamad/preen/core/netview"
)

// netRootGeo is a country table where 8.8.0.0/16 is US and 2a00::/8 is SE.
func netRootGeo(t *testing.T) (*geo.Table, *geo.Map) {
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
	return tb, w
}

// ownNet is the person's own snapshot: one row of the app "Own". It counts
// its reads.
func ownNet(t *testing.T, withGeo bool) (*fakeNet, *atomic.Int32) {
	var n atomic.Int32
	f := &fakeNet{take: func(context.Context) (netview.Report, error) {
		n.Add(1)
		return netview.Report{Rows: []netview.Row{{App: "Own", PID: 9, IP: "8.8.8.8", Country: "US", Port: 443, Proto: "TCP", Direction: "outgoing"}},
			GeoData: withGeo, Notes: []string{netview.LicenceLine, netview.HelperLine}}, nil
	}}
	if withGeo {
		f.table, f.world = netRootGeo(t)
	}
	return f, &n
}

// netRelayServer is a server with the helper ready and f as its net.
func netRelayServer(t *testing.T, f *fakeNet) (*client, *server) {
	t.Helper()
	s := testServer(&fakeEngine{store: openStore(t)})
	s.net = f
	s.now = func() time.Time { return relayT0 }
	c := start(t, s)
	c.hello()
	c.send(`{"type":"helper_state","request_id":"hs","state":"ready","build":"1"}`)
	if e := c.next(); e.str("type") != "helper_state" {
		t.Fatalf("helper_state answer = %v", e)
	}
	return c, s
}

// netSnapshotOf waits for the net_snapshot answer of id, passing over the
// errors the relay sends for a refused root_reply.
func netSnapshotOf(t *testing.T, c *client, id string) event {
	t.Helper()
	for {
		e := c.next()
		if e.str("type") == "net_snapshot" && e.str("request_id") == id {
			return e
		}
		if e.str("type") == "error" && e.str("request_id") != id {
			continue
		}
		t.Fatalf("got %v while waiting for the snapshot %s", e, id)
	}
}

const netHelperRow = `{"app":"mDNSResponder","pid":120,"ip":"8.8.8.8","port":53,"service":"domain","proto":"UDP","direction":"outgoing"}`

func netHelperReply(rows ...string) json.RawMessage {
	return json.RawMessage(`{"type":"net_snapshot","rows":[` + strings.Join(rows, ",") + `],"unread":3,"partial":1}`)
}

// netAsk sends a net_snapshot and answers the helper's call with reply, or with
// the error code when reply is nil.
func netAsk(t *testing.T, c *client, reply json.RawMessage, code string) event {
	t.Helper()
	c.send(`{"type":"net_snapshot","request_id":"n1"}`)
	call := nextCall(t, c, "net_snapshot")
	if got := keysOf(call); fmt.Sprint(got) != "[call op request_id type]" {
		t.Errorf("the call carries more than the op: %v", call)
	}
	m := map[string]any{"type": "root_reply", "request_id": "r1", "call": call.str("call")}
	if reply != nil {
		m["reply"] = reply
	} else {
		m["error"] = code
		m["message"] = "cannot read /Users/secret"
	}
	c.sendRelay(m)
	return netSnapshotOf(t, c, "n1")
}

func wantOwn(t *testing.T, e event, n *atomic.Int32) {
	t.Helper()
	rows, _ := e["rows"].([]any)
	if e["helper"] != false || len(rows) != 1 || rows[0].(map[string]any)["app"] != "Own" || n.Load() != 1 {
		t.Fatalf("not the own snapshot (reads %d): %v", n.Load(), e)
	}
}

func TestNetSnapshotUsesHelperWhenReady(t *testing.T) {
	f, n := ownNet(t, true)
	c, _ := netRelayServer(t, f)
	e := netAsk(t, c, netHelperReply(netHelperRow,
		`{"app":"sshd","pid":1,"ip":"0.0.0.0","port":22,"service":"ssh","proto":"TCP","direction":"listening","state":"fin-wait-1"}`), "")
	if e["helper"] != true || e["geo_data"] != true || e["unread"] != float64(3) || e["partial"] != float64(1) || n.Load() != 0 {
		t.Fatalf("event = %v (own reads %d)", e, n.Load())
	}
	if fmt.Sprint(e["notes"]) != fmt.Sprint([]any{netview.LicenceLine}) {
		t.Errorf("notes = %v", e["notes"])
	}
	rows := e["rows"].([]any)
	r0, r1 := rows[0].(map[string]any), rows[1].(map[string]any)
	if r0["app"] != "mDNSResponder" || r0["country"] != "US" || r0["country_name"] != "United States" || r0["port"] != float64(53) {
		t.Errorf("row 0 = %v", r0)
	}
	if _, ok := r1["country"]; ok || r1["direction"] != "listening" {
		t.Errorf("a listening row has a country: %v", r1)
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestNetSnapshotHelperWithoutGeo(t *testing.T) {
	f, _ := ownNet(t, false)
	c, _ := netRelayServer(t, f)
	e := netAsk(t, c, netHelperReply(netHelperRow), "")
	if e["helper"] != true || e["geo_data"] != false || fmt.Sprint(e["notes"]) != fmt.Sprint([]any{netview.NoGeoLine}) {
		t.Fatalf("event = %v", e)
	}
	if _, ok := e["rows"].([]any)[0].(map[string]any)["country"]; ok {
		t.Error("a country without geo data")
	}
}

func TestNetSnapshotIgnoresCountryFromHelper(t *testing.T) {
	f, n := ownNet(t, true)
	c, _ := netRelayServer(t, f)
	// A row that says a country is not a row the helper sends: the reply is
	// refused and the engine's own snapshot, with its own lookup, is shown.
	e := netAsk(t, c, netHelperReply(`{"app":"x","pid":5,"ip":"8.8.8.8","port":1,"proto":"TCP","direction":"outgoing","country":"SE"}`), "")
	wantOwn(t, e, n)
	if r := e["rows"].([]any)[0].(map[string]any); r["country"] != "US" {
		t.Errorf("row = %v", r)
	}
	// The checked reply has no country field to take: the lookup decides.
	m := &hwNetSnapshot{Rows: []hwNetRow{{App: "x", PID: 5, IP: "2a00::1", Proto: "TCP", Direction: "outgoing"}}}
	s := &server{net: f}
	if r := s.netReportOf(m).Rows[0]; r.Country != "SE" || r.CountryName != "Sweden" {
		t.Errorf("row = %+v", r)
	}
}

func TestNetSnapshotFallsBackOnHelperError(t *testing.T) {
	f, n := ownNet(t, true)
	c, _ := netRelayServer(t, f)
	e := netAsk(t, c, nil, "failed")
	wantOwn(t, e, n)
	if strings.Contains(fmt.Sprint(e), "/Users/secret") {
		t.Errorf("the helper's message reached the window: %v", e)
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(c.errw.String(), "net_snapshot: the helper did not give the connections (failed)") {
		t.Errorf("diag = %q", c.errw.String())
	}
}

func TestNetSnapshotFallsBackOnTimeout(t *testing.T) {
	old := netRelayWait
	netRelayWait = 50 * time.Millisecond
	t.Cleanup(func() { netRelayWait = old })
	f, n := ownNet(t, true)
	c, _ := netRelayServer(t, f)
	c.send(`{"type":"net_snapshot","request_id":"n1"}`)
	nextCall(t, c, "net_snapshot")
	wantOwn(t, netSnapshotOf(t, c, "n1"), n)
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(c.errw.String(), "(no-answer)") {
		t.Errorf("diag = %q", c.errw.String())
	}
}

// Each bad field refuses the whole reply: the window gets the person's own.
func netRefused(t *testing.T, reply json.RawMessage) {
	t.Helper()
	f, n := ownNet(t, true)
	c, _ := netRelayServer(t, f)
	wantOwn(t, netAsk(t, c, reply, ""), n)
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(c.errw.String(), "net_snapshot: the helper did not give the connections (bad-reply)") {
		t.Errorf("diag = %q", c.errw.String())
	}
}

func netBadRow(field, value string) json.RawMessage {
	row := map[string]any{"app": "x", "pid": 5, "ip": "8.8.8.8", "port": 1, "proto": "TCP", "direction": "outgoing"}
	var v any
	if err := json.Unmarshal([]byte(value), &v); err != nil {
		panic(err)
	}
	row[field] = v
	b, _ := json.Marshal(row)
	return netHelperReply(netHelperRow, string(b))
}

func TestNetSnapshotRefusesBadIP(t *testing.T) {
	netRefused(t, netBadRow("ip", `"8.8.8"`))
	netRefused(t, netBadRow("ip", `""`))
	netRefused(t, netBadRow("ip", `"/etc/passwd"`))
}

func TestNetSnapshotRefusesBadProto(t *testing.T) {
	netRefused(t, netBadRow("proto", `"tcp"`))
	netRefused(t, netBadRow("proto", `"ICMP"`))
}

func TestNetSnapshotRefusesBadDirection(t *testing.T) {
	netRefused(t, netBadRow("direction", `"sideways"`))
}

func TestNetSnapshotRefusesControlCharInApp(t *testing.T) {
	netRefused(t, netBadRow("app", `"Safari\u001b[2J"`))
	netRefused(t, netBadRow("app", `"Safari\u0085"`))
	netRefused(t, netBadRow("app", `""`))
	netRefused(t, netBadRow("app", `"`+strings.Repeat("a", 257)+`"`))
	netRefused(t, netBadRow("bundle_id", `"com.x\n"`))
	netRefused(t, netBadRow("service", `"`+strings.Repeat("s", 33)+`"`))
	netRefused(t, netBadRow("state", `"ESTABLISHED"`))
}

func TestNetSnapshotRefusesTooManyRows(t *testing.T) {
	rows := make([]string, maxNetRows+1)
	for i := range rows {
		rows[i] = netHelperRow
	}
	netRefused(t, netHelperReply(rows...))
}

func TestNetSnapshotRefusesNegativePID(t *testing.T) {
	netRefused(t, netBadRow("pid", `-1`))
	netRefused(t, netBadRow("pid", `0`))
	netRefused(t, json.RawMessage(`{"type":"net_snapshot","rows":[],"unread":-1}`))
	netRefused(t, json.RawMessage(`{"type":"net_snapshot","rows":null,"unread":0}`))
}

func TestNetSnapshotCancelCancelsRelay(t *testing.T) {
	f, n := ownNet(t, true)
	// The relay's limits stay as they are (30 s after a cancel): the answer
	// must not wait for a silent helper.
	c, _ := netRelayServer(t, f)
	c.send(`{"type":"net_snapshot","request_id":"n1"}`)
	call := nextCall(t, c, "net_snapshot")
	c.send(`{"type":"cancel","request_id":"x","target":"n1"}`)
	cancel := nextCall(t, c, "cancel")
	if cancel.str("request") != call.str("call") {
		t.Fatalf("cancel = %v, call = %v", cancel, call)
	}
	c.expectError("n1", "cancelled")
	if n.Load() != 0 {
		t.Error("the own snapshot was read after a cancel")
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestNetSnapshotOneRelayedAtATime(t *testing.T) {
	f, n := ownNet(t, true)
	c, _ := netRelayServer(t, f)
	c.send(`{"type":"net_snapshot","request_id":"n1"}`)
	call := nextCall(t, c, "net_snapshot")
	c.send(`{"type":"net_snapshot","request_id":"n2"}`)
	wantOwn(t, netSnapshotOf(t, c, "n2"), n)
	c.sendRelay(map[string]any{"type": "root_reply", "request_id": "r1", "call": call.str("call"), "reply": netHelperReply(netHelperRow)})
	if e := netSnapshotOf(t, c, "n1"); e["helper"] != true {
		t.Fatalf("event = %v", e)
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestNetSnapshotWithoutHelperUnchanged(t *testing.T) {
	f, n := ownNet(t, true)
	c := start(t, netServer(t, f))
	c.hello()
	c.send(`{"type":"net_snapshot","request_id":"n1"}`)
	e := c.next()
	if e.str("type") != "net_snapshot" {
		t.Fatalf("event = %v (a root_call without a helper?)", e)
	}
	wantOwn(t, e, n)
	if fmt.Sprint(e["notes"]) != fmt.Sprint([]any{netview.LicenceLine, netview.HelperLine}) {
		t.Errorf("notes = %v", e["notes"])
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
	if c.errw.Len() != 0 {
		t.Errorf("diag without a helper: %q", c.errw.String())
	}
}

// netAskNames is netAsk for a request with names set as given.
func netAskNames(t *testing.T, c *client, names string, reply json.RawMessage) (event, event) {
	t.Helper()
	c.send(`{"type":"net_snapshot","request_id":"n1","names":` + names + `}`)
	call := nextCall(t, c, "net_snapshot")
	c.sendRelay(map[string]any{"type": "root_reply", "request_id": "r1", "call": call.str("call"), "reply": reply})
	return call, netSnapshotOf(t, c, "n1")
}

const netHostRow = `{"app":"Safari","pid":10,"ip":"93.184.216.34","port":443,"proto":"TCP","direction":"outgoing","host":"www.example.com"}`

func TestNetSnapshotNamesAsksHelperAndShowsHost(t *testing.T) {
	f, n := ownNet(t, true)
	c, _ := netRelayServer(t, f)
	call, e := netAskNames(t, c, "true", netHelperReply(netHostRow, netHelperRow))
	if got := keysOf(call); fmt.Sprint(got) != "[call names op request_id type]" || call["names"] != true {
		t.Errorf("call = %v", call)
	}
	if e["helper"] != true || n.Load() != 0 {
		t.Fatalf("event = %v", e)
	}
	rows := e["rows"].([]any)
	if h := rows[0].(map[string]any)["host"]; h != "www.example.com" {
		t.Errorf("host = %v", h)
	}
	if _, ok := rows[1].(map[string]any)["host"]; ok {
		t.Errorf("a host on a row without one: %v", rows[1])
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestNetSnapshotWithoutNamesSendsNoNamesField(t *testing.T) {
	f, _ := ownNet(t, true)
	c, _ := netRelayServer(t, f)
	call, e := netAskNames(t, c, "false", netHelperReply(netHelperRow))
	if got := keysOf(call); fmt.Sprint(got) != "[call op request_id type]" {
		t.Errorf("the call carries more than the op: %v", call)
	}
	if e["helper"] != true {
		t.Fatalf("event = %v", e)
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

// netRefusedNames is netRefused for a request that asked for names.
func netRefusedNames(t *testing.T, names string, reply json.RawMessage) {
	t.Helper()
	f, n := ownNet(t, true)
	c, _ := netRelayServer(t, f)
	_, e := netAskNames(t, c, names, reply)
	wantOwn(t, e, n)
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(c.errw.String(), "net_snapshot: the helper did not give the connections (bad-reply)") {
		t.Errorf("diag = %q", c.errw.String())
	}
}

func TestNetSnapshotRefusesBadHost(t *testing.T) {
	for _, host := range []string{
		`"WWW.example.com"`, `"www.example.com\u0001"`, `"www.exa\u0000mple.com"`, `"93.184.216.34"`, `"2001:db8::1"`,
		`"` + strings.Repeat("a", 60) + "." + strings.Repeat("b", 60) + "." + strings.Repeat("c", 60) + "." + strings.Repeat("d", 70) + `"`,
		`"` + strings.Repeat("a.", 126) + `aa"`, // 254 bytes
		`"localhost"`, `"a..b"`, `".a.b"`, `"a b.com"`, `"café.fr"`, `7`,
	} {
		netRefusedNames(t, "true", netBadRow("host", host))
	}
	// A listening row never has a host.
	netRefusedNames(t, "true", netHelperReply(netHelperRow,
		`{"app":"sshd","pid":1,"ip":"0.0.0.0","port":22,"proto":"TCP","direction":"listening","host":"ssh.example.com"}`))
}

func TestNetSnapshotRefusesHostWhenNotAsked(t *testing.T) {
	netRefusedNames(t, "false", netHelperReply(netHostRow))
	netRefused(t, netHelperReply(netHelperRow, netHostRow))
}

func TestNetHostCheck(t *testing.T) {
	ok := strings.Repeat("a.", 125) + "abc" // 253 bytes
	if len(ok) != 253 || !netHost(ok) || !netHost("a-b_c.d1.example") {
		t.Errorf("a good host refused")
	}
	if netHost(ok+"d") || netHost("") {
		t.Error("a bad host accepted")
	}
}
