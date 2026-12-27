//go:build preentest

package helper

import (
	"context"
	"encoding/json"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/nethist"
	"github.com/iRavenIO/preen/core/netmon"
	"github.com/iRavenIO/preen/core/netview"
)

// histRig is a history on a temporary folder with flows the test sets.
type histRig struct {
	mu    sync.Mutex
	rows  []netview.FlowRow
	bytes map[netmon.FlowKey]netmon.Bytes
	t     time.Time
	dir   string
	h     *History
}

func (r *histRig) now() time.Time { r.mu.Lock(); defer r.mu.Unlock(); return r.t }

func (r *histRig) set(rows ...netview.FlowRow) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.rows = rows
	r.bytes = map[netmon.FlowKey]netmon.Bytes{}
	for i, f := range rows {
		r.bytes[netmon.FlowKey{Proto: "tcp", Local: f.Local, Remote: f.Remote}] = netmon.Bytes{In: uint64(100 * (i + 1)), Out: uint64(10 * (i + 1))}
	}
}

// tick moves the clock on and ticks once.
func (r *histRig) tick() {
	r.mu.Lock()
	r.t = r.t.Add(HistoryTick)
	r.mu.Unlock()
	r.h.Tick(context.Background())
}

func newHistRig(t *testing.T, names NameSource) *histRig {
	t.Helper()
	r := &histRig{t: time.Unix(1_800_000_000, 0), dir: filepath.Join(t.TempDir(), "nethist")}
	h, err := OpenHistory(r.dir, HistorySource{
		Flows: func(context.Context) ([]netview.FlowRow, error) {
			r.mu.Lock()
			defer r.mu.Unlock()
			return append([]netview.FlowRow(nil), r.rows...), nil
		},
		Bytes: func() (map[netmon.FlowKey]netmon.Bytes, error) {
			r.mu.Lock()
			defer r.mu.Unlock()
			return r.bytes, nil
		},
		Names: names,
		Now:   r.now,
	})
	if err != nil {
		t.Fatal(err)
	}
	r.h = h
	t.Cleanup(func() { h.Close() })
	return r
}

// histRow is a connection of Mail (pid 10) from local port lport to remote.
func histRow(lport uint16, remote string) netview.FlowRow {
	return netview.FlowRow{Row: netview.Row{App: "Mail", BundleID: "com.apple.mail", PID: 10, Proto: "TCP", Direction: "outgoing"},
		UID: 501, Exe: "/Applications/Mail.app/Contents/MacOS/Mail", BundlePath: "/Applications/Mail.app",
		Local:  netip.AddrPortFrom(netip.MustParseAddr("192.168.1.5"), lport),
		Remote: netip.MustParseAddrPort(remote)}
}

func histEnv(t *testing.T, names NameSource) (*env, *histRig) {
	r := newHistRig(t, names)
	e := newEnv(t)
	e.start(func(c *Config) { c.History = r.h })
	return e, r
}

func TestNetLiveFields(t *testing.T) {
	names := &fakeNames{names: map[string]string{"8.8.8.8": "imap.example.com"}}
	e, r := histEnv(t, names)
	r.set(histRow(50000, "8.8.8.8:993"))
	r.tick()
	b, _, err := e.dial(502).Call([]byte(`{"id":"l1","op":"net_live","after":0}`))
	if err != nil {
		t.Fatal(err)
	}
	m := parse(t, b)
	wantType(t, m, "net_live")
	if !regexp.MustCompile(`^[0-9a-f]{16}$`).MatchString(fmt.Sprint(m["epoch"])) {
		t.Errorf("epoch %v", m["epoch"])
	}
	if m["id"] != "l1" || m["seq"] != 1.0 || m["recording"] != true || m["sizes"] != true || m["unreadable"] != 0.0 ||
		m["since"] != float64(r.t.Add(-HistoryTick).Unix()) && m["since"] != float64(r.t.Unix()) {
		t.Errorf("head %v", m)
	}
	for _, k := range []string{"total_in", "total_out", "apps", "events"} {
		if _, ok := m[k]; !ok {
			t.Errorf("no %s: %v", k, m)
		}
	}
	apps := m["apps"].([]any)
	if len(apps) != 1 {
		t.Fatalf("apps %v", apps)
	}
	a := apps[0].(map[string]any)
	if a["key"] != "com.apple.mail" || a["name"] != "Mail" || a["bundle_id"] != "com.apple.mail" || a["path"] != "/Applications/Mail.app" ||
		a["requests"] != 0.0 || a["open"] != 1.0 || a["recent"] == nil {
		// requests counts the ended ones; the open one is in open.
		t.Errorf("app %v", a)
	}
	ev := m["events"].([]any)
	if len(ev) != 1 {
		t.Fatalf("events %v", ev)
	}
	want := map[string]any{"seq": 1.0, "at": float64(r.t.Unix()), "host": "imap.example.com", "ip": "8.8.8.8", "port": 993.0,
		"proto": "TCP", "direction": "outgoing", "bytes_in": 100.0, "bytes_out": 10.0,
		"app": "com.apple.mail", "name": "Mail", "app_path": "/Applications/Mail.app"}
	if fmt.Sprint(ev[0]) != fmt.Sprint(want) {
		t.Errorf("event %v\nwant %v", ev[0], want)
	}
	// The names were looked up and the reader was never started.
	if starts, lookups := names.counts(); starts != 0 || lookups == 0 {
		t.Errorf("starts %d lookups %d", starts, lookups)
	}
	// net_live takes after and nothing else.
	c := e.dial(502)
	for _, raw := range []string{`{"op":"net_live"}`, `{"op":"net_live","after":-1}`, `{"op":"net_live","after":"1"}`,
		`{"op":"net_live","after":0,"path":"/etc"}`, `{"op":"net_live","after":0,"app":"x"}`} {
		wantErr(t, e.call(c, raw), CodeBadRequest)
	}
}

func TestNetLiveAfterSeq(t *testing.T) {
	e, r := histEnv(t, nil)
	r.set(histRow(50000, "8.8.8.8:443"), histRow(50001, "9.9.9.9:443"))
	r.tick()
	c := e.dial(502)
	seqs := func(after int) []float64 {
		m := e.call(c, fmt.Sprintf(`{"op":"net_live","after":%d}`, after))
		wantType(t, m, "net_live")
		if m["seq"] != 2.0 {
			t.Errorf("seq %v", m["seq"])
		}
		var out []float64
		for _, x := range m["events"].([]any) {
			out = append(out, x.(map[string]any)["seq"].(float64))
		}
		return out
	}
	if got := seqs(0); fmt.Sprint(got) != "[1 2]" {
		t.Errorf("after 0: %v", got)
	}
	if got := seqs(1); fmt.Sprint(got) != "[2]" {
		t.Errorf("after 1: %v", got)
	}
	if got := seqs(2); len(got) != 0 {
		t.Errorf("after 2: %v", got)
	}
	// An empty list is [], never null.
	b, _, _ := c.Call([]byte(`{"op":"net_live","after":2}`))
	if !strings.Contains(string(b), `"events":[]`) {
		t.Errorf("%s", b)
	}
}

func TestNetHistoryPaging(t *testing.T) {
	e, r := histEnv(t, nil)
	for i := 0; i < 5; i++ {
		r.set(histRow(uint16(50000+i), "8.8.8.8:443"))
		r.tick()
	}
	r.set()
	r.tick()
	c := e.dial(502)
	var got []float64
	before := ""
	for pages := 0; pages < 10; pages++ {
		m := e.call(c, fmt.Sprintf(`{"op":"net_history","app":"com.apple.mail","before":%q,"limit":2}`, before))
		wantType(t, m, "net_history")
		reqs := m["requests"].([]any)
		if len(reqs) > 2 {
			t.Fatalf("page of %d", len(reqs))
		}
		for _, x := range reqs {
			q := x.(map[string]any)
			if _, ok := q["app"]; ok {
				t.Errorf("a request carries the app: %v", q)
			}
			got = append(got, q["seq"].(float64))
		}
		next, ok := m["next"].(string)
		if !ok {
			t.Fatalf("no next: %v", m)
		}
		if next == "" {
			break
		}
		before = next
	}
	if fmt.Sprint(got) != "[5 4 3 2 1]" {
		t.Errorf("seqs %v", got)
	}
	// Another app's key gives an empty page.
	m := e.call(c, `{"op":"net_history","app":"com.example.none","before":"","limit":200}`)
	if wantType(t, m, "net_history"); len(m["requests"].([]any)) != 0 || m["next"] != "" {
		t.Errorf("%v", m)
	}
}

func TestNetHistoryBadCursorIsBadRequest(t *testing.T) {
	e, _ := histEnv(t, nil)
	c := e.dial(502)
	for _, before := range []string{"zzz", "2026-13-45:0", "2026-01-01:-1", "../../etc:0", strings.Repeat("1", 65), "2026-01-01:0\u0007"} {
		raw, _ := json.Marshal(map[string]any{"op": "net_history", "app": "com.apple.mail", "before": before, "limit": 10})
		wantErr(t, e.call(c, string(raw)), CodeBadRequest)
	}
	for _, raw := range []string{
		`{"op":"net_history","before":"","limit":10}`,
		`{"op":"net_history","app":"com.apple.mail","limit":10}`,
		`{"op":"net_history","app":"","before":"","limit":10}`,
		`{"op":"net_history","app":"a\u0001b","before":"","limit":10}`,
		`{"op":"net_history","app":"` + strings.Repeat("a", MaxHistoryApp+1) + `","before":"","limit":10}`,
		// A key the store does not keep (over 255 bytes) is refused too.
		`{"op":"net_history","app":"` + strings.Repeat("a", 300) + `","before":"","limit":10}`,
		`{"op":"net_history","app":"x","before":"","limit":10,"path":"/etc"}`,
	} {
		wantErr(t, e.call(c, raw), CodeBadRequest)
	}
}

func TestNetHistoryLimitBounds(t *testing.T) {
	e, _ := histEnv(t, nil)
	c := e.dial(502)
	for _, l := range []string{"0", "-1", "201", "1.5", `"10"`, "null", "100000000000000000000"} {
		wantErr(t, e.call(c, `{"op":"net_history","app":"com.apple.mail","before":"","limit":`+l+`}`), CodeBadRequest)
	}
	for _, l := range []string{"1", "200"} {
		wantType(t, e.call(c, `{"op":"net_history","app":"com.apple.mail","before":"","limit":`+l+`}`), "net_history")
	}
}

func TestNetHistoryClearLeavesOtherFiles(t *testing.T) {
	e, r := histEnv(t, nil)
	r.set(histRow(50000, "8.8.8.8:443"))
	r.tick()
	r.set()
	r.tick()
	other := filepath.Join(r.dir, "keep.txt")
	if err := os.WriteFile(other, []byte("not the store's"), 0o600); err != nil {
		t.Fatal(err)
	}
	c := e.dial(502)
	if m := e.call(c, `{"op":"net_history","app":"com.apple.mail","before":"","limit":10}`); len(m["requests"].([]any)) != 1 {
		t.Fatalf("before the clear %v", m)
	}
	m := e.call(c, `{"id":"c1","op":"net_history_clear"}`)
	wantType(t, m, "net_live")
	if m["id"] != "c1" || m["recording"] != true || len(m["apps"].([]any)) != 0 || len(m["events"].([]any)) != 0 || m["total_in"] != 0.0 {
		t.Errorf("clear %v", m)
	}
	if b, err := os.ReadFile(other); err != nil || string(b) != "not the store's" {
		t.Errorf("the other file: %v %q", err, b)
	}
	if m := e.call(c, `{"op":"net_history","app":"com.apple.mail","before":"","limit":10}`); len(m["requests"].([]any)) != 0 {
		t.Errorf("after the clear %v", m)
	}
	wantErr(t, e.call(c, `{"op":"net_history_clear","app":"x"}`), CodeBadRequest)
}

func TestNetLiveWithoutStoreSaysNotRecording(t *testing.T) {
	// A folder that cannot be a folder: a file is in its place.
	bad := filepath.Join(t.TempDir(), "nethist")
	if err := os.WriteFile(bad, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenHistory(bad, HistorySource{Flows: func(context.Context) ([]netview.FlowRow, error) { return nil, nil }}); err == nil {
		t.Fatal("a file opened as the store")
	}
	e := newEnv(t)
	e.start()
	c := e.dial(502)
	m := e.call(c, `{"op":"net_live","after":0}`)
	wantType(t, m, "net_live")
	if m["recording"] != false || m["seq"] != 0.0 || len(m["apps"].([]any)) != 0 || len(m["events"].([]any)) != 0 ||
		!regexp.MustCompile(`^[0-9a-f]{16}$`).MatchString(fmt.Sprint(m["epoch"])) {
		t.Errorf("%v", m)
	}
	// The same epoch each time, so the window does not start over.
	if m2 := e.call(c, `{"op":"net_live","after":0}`); m2["epoch"] != m["epoch"] {
		t.Errorf("epoch %v then %v", m["epoch"], m2["epoch"])
	}
	if m := e.call(c, `{"op":"net_history_clear"}`); m["type"] != "net_live" || m["recording"] != false {
		t.Errorf("clear %v", m)
	}
	if m := e.call(c, `{"op":"net_history","app":"com.apple.mail","before":"","limit":10}`); m["type"] != "net_history" || len(m["requests"].([]any)) != 0 {
		t.Errorf("history %v", m)
	}
}

func TestRecordingHoldsIdle(t *testing.T) {
	r := newHistRig(t, nil)
	e := newEnv(t)
	e.start(func(c *Config) { c.History = r.h })
	if e.h.Idle().Holding() != 1 {
		t.Fatalf("holding %d", e.h.Idle().Holding())
	}
	e.clock.advance(time.Hour)
	if e.h.Idle().Expired() {
		t.Error("the helper would idle out while it records")
	}
	plain := newEnv(t, func(o *env) { o.svc += ".plain" })
	plain.start()
	if plain.h.Idle().Holding() != 0 {
		t.Errorf("without a history: holding %d", plain.h.Idle().Holding())
	}
	plain.clock.advance(time.Hour)
	if !plain.h.Idle().Expired() {
		t.Error("without a history the helper does not idle out")
	}
}

func TestNetHistoryOpsNeedAdministrator(t *testing.T) {
	ops := []string{`{"op":"net_live","after":0}`, `{"op":"net_history","app":"com.apple.mail","before":"","limit":10}`, `{"op":"net_history_clear"}`, `{"op":"net_history_record","on":false}`}
	e, r := histEnv(t, nil)
	r.set(histRow(50000, "8.8.8.8:443"))
	r.tick()
	r.set()
	r.tick()
	for _, raw := range ops {
		wantErr(t, e.call(e.dial(700), raw), CodeNotAdmin)
	}
	// The refused clear removed nothing.
	if m := e.call(e.dial(502), ops[1]); len(m["requests"].([]any)) != 1 {
		t.Errorf("the history after refused clears: %v", m)
	}
	older := newEnv(t, func(o *env) { o.svc += ".older" })
	older.start(func(c *Config) { c.History = r.h; c.Floor = FloorState{Floor: 300, Older: true} })
	for _, raw := range ops {
		wantErr(t, older.call(older.dial(502), raw), CodeOlderThanBefore)
	}
}

func TestNetLiveReplyFitsAndSaysTruncated(t *testing.T) {
	l := netview.NotRecording("0123456789abcdef")
	l.Recording = true
	big := strings.Repeat("h", 250)
	for i := 0; i < 2000; i++ {
		a := netview.LiveApp{Key: fmt.Sprintf("app.%d", i), Name: big, Path: "/Applications/" + big + ".app"}
		for j := 0; j < 5; j++ {
			a.Recent = append(a.Recent, netview.LiveRequest{Seq: uint64(j + 1), Host: big, IP: "8.8.8.8", Port: 443, Proto: "TCP", Direction: "outgoing"})
		}
		l.Apps = append(l.Apps, a)
	}
	for i := 0; i < 500; i++ {
		l.Events = append(l.Events, netview.BlockedRequest{LiveRequest: netview.LiveRequest{Seq: uint64(i + 1), Host: big, IP: "8.8.8.8", Port: 443, Proto: "TCP", Direction: "outgoing"}})
	}
	out := liveReply("x", false, l)
	if len(out) > MaxNetReplyBytes {
		t.Fatalf("%d bytes", len(out))
	}
	var m netLiveMsg
	if err := json.Unmarshal(out, &m); err != nil || !m.Truncated || m.Type != OpNetLive {
		t.Errorf("%v type %q truncated %v", err, m.Type, m.Truncated)
	}
	small := liveReply("y", false, netview.NotRecording("0123456789abcdef"))
	if strings.Contains(string(small), "truncated") {
		t.Errorf("%s", small)
	}
}

// histFill records n requests of Mail and returns the rig.
func histFill(t *testing.T, n int) *histRig {
	t.Helper()
	r := newHistRig(t, nil)
	for i := 0; i < n; i++ {
		r.set(histRow(uint16(50000+i), "8.8.8.8:443"))
		r.tick()
	}
	r.set()
	r.tick()
	return r
}

func histSeqs(t *testing.T, out []byte) ([]uint64, string) {
	t.Helper()
	var m netHistoryMsg
	if err := json.Unmarshal(out, &m); err != nil {
		t.Fatal(err)
	}
	var s []uint64
	for _, q := range m.Requests {
		s = append(s, q.Seq)
	}
	return s, string(m.Next)
}

func TestNetHistoryReplyIsCutToTheLimit(t *testing.T) {
	r := histFill(t, 30)
	read := func(limit int) (nethist.Page, error) { return r.h.store.History("com.apple.mail", "", limit) }
	full, err := historyReply("x", false, 30, MaxNetReplyBytes, read)
	if err != nil {
		t.Fatal(err)
	}
	max := len(full) / 3
	out, err := historyReply("x", false, 30, max, read)
	if err != nil {
		t.Fatal(err)
	}
	seqs, next := histSeqs(t, out)
	if len(out) > max || len(seqs) == 0 || len(seqs) >= 30 || next == "" {
		t.Fatalf("%d bytes (max %d), %d requests, next %q", len(out), max, len(seqs), next)
	}
	// A limit no single request fits is the failed-read answer.
	if _, err := historyReply("x", false, 30, 10, read); err == nil {
		t.Fatal("a reply that cannot fit was sent")
	}
}

func TestNetHistoryCutPagesLoseAndRepeatNothing(t *testing.T) {
	r := histFill(t, 30)
	read := func(cur string) func(int) (nethist.Page, error) {
		return func(limit int) (nethist.Page, error) {
			return r.h.store.History("com.apple.mail", nethist.Cursor(cur), limit)
		}
	}
	all, err := historyReply("x", false, 200, MaxNetReplyBytes, read(""))
	if err != nil {
		t.Fatal(err)
	}
	want, _ := histSeqs(t, all)
	max := len(all) / 4
	var got []uint64
	cur := ""
	pages := 0
	for ; pages < 100; pages++ {
		out, err := historyReply("x", false, 200, max, read(cur))
		if err != nil {
			t.Fatal(err)
		}
		s, next := histSeqs(t, out)
		got = append(got, s...)
		if next == "" {
			break
		}
		cur = next
	}
	if pages < 2 || fmt.Sprint(got) != fmt.Sprint(want) || len(want) != 30 {
		t.Fatalf("pages %d\ngot  %v\nwant %v", pages, got, want)
	}
}

func TestNetHistoryReplyThatFitsIsUnchanged(t *testing.T) {
	r := histFill(t, 5)
	e := newEnv(t)
	e.start(func(c *Config) { c.History = r.h })
	c := e.dial(502)
	m := e.call(c, `{"op":"net_history","app":"com.apple.mail","before":"","limit":200}`)
	wantType(t, m, "net_history")
	if len(m["requests"].([]any)) != 5 || m["next"] != "" {
		t.Errorf("%v", m)
	}
	page, err := r.h.store.History("com.apple.mail", "", 200)
	if err != nil {
		t.Fatal(err)
	}
	want := marshal(netHistoryMsg{head: head{ID: "x", Type: OpNetHistory}, HistoryPage: netview.PageOf(page)})
	got, err := historyReply("x", false, 200, MaxNetReplyBytes, func(l int) (nethist.Page, error) { return r.h.store.History("com.apple.mail", "", l) })
	if err != nil || string(got) != string(want) {
		t.Errorf("%v\n%s\n%s", err, got, want)
	}
}

func TestNetHistoryRecordOp(t *testing.T) {
	e, r := histEnv(t, nil)
	r.set(histRow(50000, "8.8.8.8:443"))
	r.tick()
	// Not an administrator: refused, and recording goes on.
	wantErr(t, e.call(e.dial(700), `{"op":"net_history_record","on":false}`), CodeNotAdmin)
	if got := r.h.rec.Live(0).Record; got != "on" {
		t.Fatalf("a refused request changed the setting: %s", got)
	}
	wantErr(t, e.call(e.dial(502), `{"op":"net_history_record"}`), CodeBadRequest)
	m := e.call(e.dial(502), `{"op":"net_history_record","on":false}`)
	if m["type"] != "net_live" || m["record"] != "off" || m["record_chosen"] != true || m["recording"] != true {
		t.Fatalf("off: %v", m)
	}
	before := r.h.store.Totals()
	r.set(histRow(50001, "1.1.1.1:443"))
	r.tick()
	r.set()
	r.tick()
	if got := r.h.store.Totals(); got.Requests != before.Requests || got.BytesIn != before.BytesIn {
		t.Errorf("totals grew while off: %+v", got)
	}
	// Every person sees the same state.
	for _, uid := range []uint32{501, 502} {
		if m := e.call(e.dial(uid), `{"op":"net_live","after":0}`); m["record"] != "off" {
			t.Errorf("uid %d: %v", uid, m["record"])
		}
	}
	// A restart of the helper keeps it.
	r.h.Close()
	h, err := OpenHistory(r.dir, r.h.src)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	if got := h.rec.Live(0).Record; got != "off" {
		t.Errorf("after a restart: %s", got)
	}
}

// One request too big to be sent alone is left out and counted, and the page
// still leads on to the next one.
func TestNetHistoryLeavesOutARequestTooBigAlone(t *testing.T) {
	r := histFill(t, 3)
	read := func(limit int) (nethist.Page, error) { return r.h.store.History("com.apple.mail", "", limit) }
	one, err := historyReply("x", false, 1, MaxNetReplyBytes, read)
	if err != nil {
		t.Fatal(err)
	}
	out, err := historyReply("x", false, 3, len(one)-1, read)
	if err != nil {
		t.Fatal(err)
	}
	seqs, next := histSeqs(t, out)
	if len(seqs) != 0 || next == "" || !strings.Contains(string(out), `"unreadable":1`) {
		t.Errorf("%d requests, next %q: %s", len(seqs), next, out)
	}
}

// The country table is root's, whether or not a history could be opened.
func TestGeoDataWithoutAHistory(t *testing.T) {
	for _, has := range []bool{false, true} {
		t.Run(fmt.Sprint(has), func(t *testing.T) {
			e := newEnv(t)
			e.start(func(c *Config) { c.History, c.GeoData = nil, func() bool { return has } })
			m := e.call(e.dial(502), `{"op":"net_live","after":0}`)
			if m["type"] != "net_live" || m["geo_data"] != has {
				t.Errorf("%v", m)
			}
		})
	}
}
