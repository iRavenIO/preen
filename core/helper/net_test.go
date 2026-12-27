//go:build preentest

package helper

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/netview"
	"github.com/iRavenIO/preen/core/root"
	"github.com/iRavenIO/preen/core/scanner"
)

func (f *fakeEngine) NetSnapshot(ctx context.Context, p root.Person) (netview.Report, error) {
	f.note("net_snapshot", p)
	if f.net != nil {
		return f.net(ctx, p)
	}
	return netview.Report{Rows: []netview.Row{
		{App: "Safari", BundleID: "com.apple.Safari", PID: 10, IP: "8.8.8.8", Port: 443, Service: "https", Proto: "TCP", Direction: "outgoing", State: "established"},
		{App: "mDNSResponder", PID: 1, IP: "0.0.0.0", Port: 5353, Proto: "UDP", Direction: "outgoing"},
	}, Unread: 2, Partial: 1, Notes: []string{}}, nil
}

func TestNetSnapshotAnswersRows(t *testing.T) {
	e := newEnv(t)
	e.start()
	m := e.call(e.dial(502), `{"id":"n1","op":"net_snapshot"}`)
	wantType(t, m, "net_snapshot")
	if m["id"] != "n1" || m["unread"].(float64) != 2 || m["partial"].(float64) != 1 || m["truncated"] != nil {
		t.Fatalf("%v", m)
	}
	rows := m["rows"].([]any)
	if len(rows) != 2 {
		t.Fatalf("rows %v", rows)
	}
	r := rows[0].(map[string]any)
	want := map[string]any{"app": "Safari", "bundle_id": "com.apple.Safari", "pid": 10.0, "ip": "8.8.8.8", "port": 443.0,
		"service": "https", "proto": "TCP", "direction": "outgoing", "state": "established"}
	if fmt.Sprint(r) != fmt.Sprint(want) {
		t.Errorf("row %v, want %v", r, want)
	}
	// Never a country or a host name, and never null rows.
	e.fe.net = func(context.Context, root.Person) (netview.Report, error) {
		return netview.Report{Rows: []netview.Row{{App: "A", PID: 3, IP: "8.8.8.8", Host: "dns.google", Country: "US", CountryName: "United States", Proto: "TCP", Direction: "outgoing"}}}, nil
	}
	m = e.call(e.dial(502), `{"op":"net_snapshot"}`)
	r = m["rows"].([]any)[0].(map[string]any)
	for _, k := range []string{"host", "country", "country_name"} {
		if _, ok := r[k]; ok {
			t.Errorf("the reply carries %s: %v", k, r)
		}
	}
	e.fe.net = func(context.Context, root.Person) (netview.Report, error) { return netview.Report{}, nil }
	b, _, err := e.dial(502).Call([]byte(`{"op":"net_snapshot"}`))
	if err != nil || !strings.Contains(string(b), `"rows":[]`) {
		t.Errorf("%v %s", err, b)
	}
}

func TestNetSnapshotRefusesExtraFields(t *testing.T) {
	e := newEnv(t)
	e.start()
	c := e.dial(502)
	for _, raw := range []string{
		`{"op":"net_snapshot","pid":1}`,
		`{"op":"net_snapshot","path":"/etc"}`,
		`{"op":"net_snapshot","modules":["cleanup"]}`,
		`{"op":"net_snapshot","dry_run":true}`,
		`{"op":"net_snapshot","session":"s"}`,
		`{"op":"net_snapshot","filter":"uid"}`,
	} {
		wantErr(t, e.call(c, raw), CodeBadRequest)
	}
	if e.fe.total() != 0 {
		t.Errorf("the engine was called: %v", e.fe.calls)
	}
}

func TestNetSnapshotNeedsAdmin(t *testing.T) {
	e := newEnv(t)
	e.start()
	wantErr(t, e.call(e.dial(700), `{"op":"net_snapshot"}`), CodeNotAdmin)
	if e.fe.total() != 0 {
		t.Errorf("the engine was called: %v", e.fe.calls)
	}
}

func TestNetSnapshotOlderBuildRefused(t *testing.T) {
	e := newEnv(t)
	e.start(func(c *Config) { c.Floor = FloorState{Floor: 300, Older: true} })
	wantErr(t, e.call(e.dial(502), `{"op":"net_snapshot"}`), CodeOlderThanBefore)
	if e.fe.total() != 0 {
		t.Error("the engine was called")
	}
}

func TestNetSnapshotAnswersWhileAScanRuns(t *testing.T) {
	e := newEnv(t)
	release := make(chan struct{})
	e.fe.scan = func(ctx context.Context, p root.Person, m []string, emit func(scanner.Item)) (ScanOut, error) {
		select {
		case <-release:
		case <-ctx.Done():
		}
		return ScanOut{Session: hex32}, ctx.Err()
	}
	e.start()
	a, b := e.dial(502), e.dial(502)
	first := a.Go([]byte(`{"id":"one","op":"scan","modules":["cleanup"]}`))
	waitFor(t, "the scan to start", func() bool { return e.fe.count("scan") == 1 })
	wantType(t, e.call(b, `{"op":"net_snapshot"}`), "net_snapshot")
	wantType(t, e.call(a, `{"op":"net_snapshot"}`), "net_snapshot")
	close(release)
	if _, _, err := first.Wait(); err != nil {
		t.Fatal(err)
	}
}

func TestNetSnapshotCutsAtMaxRows(t *testing.T) {
	e := newEnv(t)
	many := func(n int, name string) func(context.Context, root.Person) (netview.Report, error) {
		return func(context.Context, root.Person) (netview.Report, error) {
			rows := make([]netview.Row, n)
			for i := range rows {
				rows[i] = netview.Row{App: fmt.Sprintf("%s%05d", name, i), BundleID: name, PID: i + 1, IP: "8.8.8.8", Port: 443, Proto: "TCP", Direction: "outgoing", State: "established"}
			}
			return netview.Report{Rows: rows}, nil
		}
	}
	e.fe.net = many(MaxNetRows+1, "a")
	e.start()
	c := e.dial(502)
	m := e.call(c, `{"op":"net_snapshot"}`)
	rows := m["rows"].([]any)
	if len(rows) != MaxNetRows || m["truncated"] != true || rows[0].(map[string]any)["app"] != "a00000" {
		t.Fatalf("%d rows, truncated %v", len(rows), m["truncated"])
	}
	// Long names: the reply is over the byte cap at 4000 rows and is halved.
	e.fe.net = many(MaxNetRows, strings.Repeat("n", 300))
	b, _, err := c.Call([]byte(`{"op":"net_snapshot"}`))
	if err != nil {
		t.Fatal(err)
	}
	var got netSnapshotMsg
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	if len(b) > MaxNetReplyBytes || !got.Truncated || len(got.Rows) == 0 || len(got.Rows) >= MaxNetRows {
		t.Fatalf("%d bytes, %d rows, truncated %v", len(b), len(got.Rows), got.Truncated)
	}
	// Every connection that is not sent is counted.
	if got.LeftOut != MaxNetRows-len(got.Rows) {
		t.Errorf("%d left out of %d, %d sent", got.LeftOut, MaxNetRows, len(got.Rows))
	}
	if len(got.Rows[0].App) > 256 || len(got.Rows[0].BundleID) > 256 {
		t.Errorf("a name past 256 bytes: %d", len(got.Rows[0].App))
	}
}

func TestNetSnapshotFailureHidesError(t *testing.T) {
	e := newEnv(t)
	var logged []string
	e.fe.net = func(context.Context, root.Person) (netview.Report, error) {
		return netview.Report{}, errors.New("cannot read /Users/u502/Library/secret: denied")
	}
	e.start(func(c *Config) { c.Log = func(s string) { logged = append(logged, s) } })
	m := e.call(e.dial(502), `{"op":"net_snapshot"}`)
	wantErr(t, m, CodeFailed)
	if m["message"] != "the connections could not be read" {
		t.Errorf("message %v", m["message"])
	}
	if b, _ := json.Marshal(m); strings.Contains(string(b), "/Users") {
		t.Errorf("the path is in the reply: %s", b)
	}
	if len(logged) != 1 || !strings.Contains(logged[0], "/Users/u502/Library/secret") {
		t.Errorf("log %v", logged)
	}
}

func TestNetSnapshotRowsTheEngineWouldRefuseAreCleaned(t *testing.T) {
	rep := netview.Report{Rows: []netview.Row{
		{App: "", PID: 4, IP: "1.1.1.1", Proto: "TCP", Direction: "outgoing"},
		{App: "bad\u0085name\x01", PID: 5, IP: "1.1.1.1", Proto: "TCP", Direction: "outgoing"},
		{App: "noip", PID: 6, IP: "", Proto: "TCP", Direction: "outgoing"},
	}}
	var got netSnapshotMsg
	if err := json.Unmarshal(netSnapshotReply("x", rep, nil), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Rows) != 2 || got.Rows[0].App != "process 4" || got.Rows[1].App != "bad name " {
		t.Fatalf("%+v", got.Rows)
	}
}

// fakeNames is a NameSource that counts its calls.
type fakeNames struct {
	mu      sync.Mutex
	starts  int
	lookups [][]netip.Addr
	names   map[string]string
}

func (f *fakeNames) Start() { f.mu.Lock(); f.starts++; f.mu.Unlock() }

func (f *fakeNames) Lookup(ips []netip.Addr) map[netip.Addr]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lookups = append(f.lookups, ips)
	out := map[netip.Addr]string{}
	for _, a := range ips {
		if n, ok := f.names[a.String()]; ok {
			out[a] = n
		}
	}
	return out
}

func (f *fakeNames) counts() (int, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.starts, len(f.lookups)
}

func namesEnv(t *testing.T, fn *fakeNames) *env {
	e := newEnv(t)
	e.fe.net = func(context.Context, root.Person) (netview.Report, error) {
		return netview.Report{Rows: []netview.Row{
			{App: "Safari", PID: 10, IP: "93.184.216.34", Port: 443, Proto: "TCP", Direction: "outgoing", State: "established"},
			{App: "Mail", PID: 11, IP: "2001:db8::7", Port: 993, Proto: "TCP", Direction: "outgoing", State: "established"},
			{App: "sshd", PID: 12, IP: "0.0.0.0", Port: 22, Proto: "TCP", Direction: "listening", State: "listen"},
			{App: "httpd", PID: 13, IP: "10.0.0.1", Port: 80, Proto: "TCP", Direction: "listening", State: "listen"},
			{App: "Other", PID: 14, IP: "192.0.2.9", Port: 443, Proto: "TCP", Direction: "incoming", State: "established"},
		}}, nil
	}
	if fn != nil {
		e.start(func(c *Config) { c.Names = fn })
	} else {
		e.start()
	}
	return e
}

func hostsOf(t *testing.T, m msg) []string {
	t.Helper()
	var out []string
	for _, r := range m["rows"].([]any) {
		h, _ := r.(map[string]any)["host"].(string)
		out = append(out, h)
	}
	return out
}

func TestNetSnapshotNamesStartsReaderAndFillsHost(t *testing.T) {
	fn := &fakeNames{names: map[string]string{"93.184.216.34": "example.com", "2001:db8::7": "imap.example.org",
		"192.0.2.9": "Bad.Example", "10.0.0.1": "listen.example"}}
	e := namesEnv(t, fn)
	m := e.call(e.dial(502), `{"id":"n","op":"net_snapshot","names":true}`)
	wantType(t, m, "net_snapshot")
	if got := fmt.Sprint(hostsOf(t, m)); got != "[example.com imap.example.org   ]" {
		t.Errorf("hosts %s", got)
	}
	starts, lookups := fn.counts()
	if starts != 1 || lookups != 1 {
		t.Fatalf("starts %d, lookups %d", starts, lookups)
	}
	if got := fmt.Sprint(fn.lookups[0]); got != "[93.184.216.34 2001:db8::7 192.0.2.9]" {
		t.Errorf("looked up %s", got)
	}
	// names false is the same as no names.
	m = e.call(e.dial(502), `{"op":"net_snapshot","names":false}`)
	if got := fmt.Sprint(hostsOf(t, m)); got != "[    ]" {
		t.Errorf("hosts %s", got)
	}
	if s, l := fn.counts(); s != 1 || l != 1 {
		t.Errorf("starts %d, lookups %d after names false", s, l)
	}
}

func TestNetSnapshotWithoutNamesDoesNotStart(t *testing.T) {
	fn := &fakeNames{names: map[string]string{"93.184.216.34": "example.com"}}
	e := namesEnv(t, fn)
	m := e.call(e.dial(502), `{"op":"net_snapshot"}`)
	for i, r := range m["rows"].([]any) {
		if _, ok := r.(map[string]any)["host"]; ok {
			t.Errorf("row %d has a host: %v", i, r)
		}
	}
	if s, l := fn.counts(); s != 0 || l != 0 {
		t.Errorf("starts %d, lookups %d", s, l)
	}
}

func TestNetSnapshotNamesNeverOnListeningRow(t *testing.T) {
	fn := &fakeNames{names: map[string]string{"0.0.0.0": "any.example", "10.0.0.1": "me.example", "93.184.216.34": "example.com"}}
	e := namesEnv(t, fn)
	m := e.call(e.dial(502), `{"op":"net_snapshot","names":true}`)
	for _, r := range m["rows"].([]any) {
		row := r.(map[string]any)
		if row["direction"] == "listening" && row["host"] != nil {
			t.Errorf("a listening row has a host: %v", row)
		}
	}
	for _, a := range fn.lookups[0] {
		if a.String() == "0.0.0.0" || a.String() == "10.0.0.1" {
			t.Errorf("the address of a listening row was looked up: %v", fn.lookups[0])
		}
	}
}

func TestNamesFieldRefusedOnOtherOps(t *testing.T) {
	fn := &fakeNames{}
	e := namesEnv(t, fn)
	c := e.dial(502)
	for _, raw := range []string{
		`{"op":"hello","names":true}`,
		`{"op":"scan","modules":["cleanup"],"names":true}`,
		`{"op":"startup","names":true}`,
		`{"op":"protect_scan","names":true}`,
		`{"op":"read","read":"processes","names":true}`,
		`{"op":"net_snapshot","names":"yes"}`,
		`{"op":"net_snapshot","names":1}`,
		`{"op":"net_snapshot","names":true,"ips":["1.1.1.1"]}`,
		`{"op":"net_snapshot","names":true,"names":true}`,
	} {
		wantErr(t, e.call(c, raw), CodeBadRequest)
	}
	if s, l := fn.counts(); s != 0 || l != 0 || e.fe.total() != 0 {
		t.Errorf("starts %d, lookups %d, engine %v", s, l, e.fe.calls)
	}
}

func TestNetSnapshotNamesWithoutSourceGivesNoHost(t *testing.T) {
	e := namesEnv(t, nil)
	m := e.call(e.dial(502), `{"op":"net_snapshot","names":true}`)
	wantType(t, m, "net_snapshot")
	if got := fmt.Sprint(hostsOf(t, m)); got != "[    ]" {
		t.Errorf("hosts %s", got)
	}
}

func TestNetHostOK(t *testing.T) {
	for _, h := range []string{"example.com", "a-b_c.d1.example", strings.Repeat("a", 63) + ".com"} {
		if !netHostOK(h) {
			t.Errorf("%q refused", h)
		}
	}
	for _, h := range []string{"", "localhost", "Example.com", "1.2.3.4", "::1", "a..b", ".a.b", "a.b.", "a b.c",
		"\x01a.b", strings.Repeat("a", 64) + ".com", strings.Repeat("a.", 127) + "aa", "caf\u00e9.fr"} {
		if netHostOK(h) {
			t.Errorf("%q accepted", h)
		}
	}
}

// stoppingNames is a name source that can be stopped, as the real reader can.
type stoppingNames struct {
	fakeNames
	stopped chan struct{}
}

func (s *stoppingNames) Stop() { s.stopped <- struct{}{} }

func TestNetSnapshotWithoutNamesStopsReader(t *testing.T) {
	sn := &stoppingNames{stopped: make(chan struct{}, 4)}
	e := newEnv(t)
	e.fe.net = func(context.Context, root.Person) (netview.Report, error) { return netview.Report{}, nil }
	e.start(func(c *Config) { c.Names = sn })
	c := e.dial(502)
	e.call(c, `{"op":"net_snapshot","names":true}`)
	select {
	case <-sn.stopped:
		t.Fatal("stopped while names were asked")
	default:
	}
	e.call(c, `{"op":"net_snapshot"}`)
	select {
	case <-sn.stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("the reader was not stopped")
	}
}

func TestNetSnapshotWithoutNamesKeepsReaderForFirewall(t *testing.T) {
	sn := &stoppingNames{stopped: make(chan struct{}, 4)}
	var keep atomic.Bool
	keep.Store(true)
	e := newEnv(t)
	e.fe.net = func(context.Context, root.Person) (netview.Report, error) { return netview.Report{}, nil }
	e.start(func(c *Config) { c.Names = sn; c.KeepNames = keep.Load })
	c := e.dial(502)
	e.call(c, `{"op":"net_snapshot"}`)
	// Once the firewall no longer needs names, the switch stops it again.
	keep.Store(false)
	e.call(c, `{"op":"net_snapshot"}`)
	select {
	case <-sn.stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("the reader was not stopped")
	}
	// The request made while the firewall needed names stopped nothing.
	e.call(c, `{"op":"net_snapshot","names":true}`)
	if n := len(sn.stopped); n != 0 {
		t.Fatalf("the reader was stopped while the firewall needs names: %d more", n)
	}
}

func TestNetSnapshotWithoutNamesStillHasNoHost(t *testing.T) {
	fn := &fakeNames{names: map[string]string{"93.184.216.34": "example.com", "2001:db8::7": "imap.example.org"}}
	e := newEnv(t)
	e.fe.net = func(context.Context, root.Person) (netview.Report, error) {
		return netview.Report{Rows: []netview.Row{
			{App: "Safari", PID: 10, IP: "93.184.216.34", Port: 443, Proto: "TCP", Direction: "outgoing", State: "established"},
			{App: "Mail", PID: 11, IP: "2001:db8::7", Port: 993, Proto: "TCP", Direction: "outgoing", State: "established"},
		}}, nil
	}
	e.start(func(c *Config) { c.Names = fn; c.KeepNames = func() bool { return true } })
	m := e.call(e.dial(502), `{"op":"net_snapshot"}`)
	wantType(t, m, "net_snapshot")
	for i, r := range m["rows"].([]any) {
		if _, ok := r.(map[string]any)["host"]; ok {
			t.Errorf("row %d has a host: %v", i, r)
		}
	}
	if s, l := fn.counts(); s != 0 || l != 0 {
		t.Errorf("starts %d, lookups %d", s, l)
	}
}
