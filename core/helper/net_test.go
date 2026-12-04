//go:build preentest

package helper

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"gitlab.com/koushamad/preen/core/netview"
	"gitlab.com/koushamad/preen/core/root"
	"gitlab.com/koushamad/preen/core/scanner"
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
	if err := json.Unmarshal(netSnapshotReply("x", rep), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Rows) != 2 || got.Rows[0].App != "process 4" || got.Rows[1].App != "bad name " {
		t.Fatalf("%+v", got.Rows)
	}
}
