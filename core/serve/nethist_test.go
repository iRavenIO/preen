package serve

import (
	"context"
	"encoding/json"
	"errors"
	"net/netip"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"gitlab.com/koushamad/preen/core/nethist"
	"gitlab.com/koushamad/preen/core/netmon"
	"gitlab.com/koushamad/preen/core/netview"
)

const (
	histEv  = `{"seq":1,"at":1800000000,"host":"imap.example.com","ip":"8.8.8.8","port":993,"proto":"TCP","direction":"outgoing","bytes_in":100,"bytes_out":10}`
	histApp = `{"key":"com.apple.mail","name":"Mail","bundle_id":"com.apple.mail","path":"/Applications/Mail.app","last_at":1800000000,` +
		`"requests":0,"bytes_in":100,"bytes_out":10,"open":1,"recent":[` + histEv + `]}`
	histLive = `{"type":"net_live","epoch":"0123456789abcdef","seq":2,"since":1800000000,"total_in":100,"total_out":10,"recording":true,` +
		`"sizes":true,"unreadable":0,"apps":[` + histApp + `],"events":[` + histEv + `]}`
	histPage = `{"type":"net_history","requests":[` + histEv + `],"next":""}`
	// histBlk is one blocked request of net_live's list blocked.
	histBlk = `{"seq":2,"at":1800000000,"ip":"8.8.4.4","port":443,"proto":"TCP","direction":"outgoing","bytes_in":0,"bytes_out":0,` +
		`"blocked":true,"blocked_by":"malware","app":"com.apple.mail","name":"Mail"}`
)

// histWithBlocked is histLive with one blocked request in its list and its app.
func histWithBlocked(m map[string]any) {
	m["blocked"] = []any{histObj(histBlk)}
	histApp0(m)["requests"] = 1
	histApp0(m)["blocked"] = 1
}

func histBlk0(m map[string]any) map[string]any { return m["blocked"].([]any)[0].(map[string]any) }

// histFake makes the server's own recorder read a fake source into a test
// folder: no test reads the Mac's connections or writes in the home.
func histFake(t *testing.T, s *server) {
	t.Helper()
	dir := t.TempDir()
	s.histDir = func() (string, error) { return dir, nil }
	s.histSource = func(context.Context) ([]netview.FlowRow, error) {
		return []netview.FlowRow{{Row: netview.Row{App: "Own", BundleID: "com.example.own", PID: 9, Proto: "TCP", Direction: "outgoing"},
			UID: 501, Exe: "/Applications/Own.app/Contents/MacOS/Own",
			Local: netip.MustParseAddrPort("192.168.1.5:50000"), Remote: netip.MustParseAddrPort("8.8.8.8:443")}}, nil
	}
	s.histBytes = func() (map[netmon.FlowKey]netmon.Bytes, error) { return nil, errors.New("no table") }
	s.histEvery = 10 * time.Millisecond
}

// histServer is a server with the helper ready and a fake own recorder.
func histServer(t *testing.T) (*client, *server) {
	t.Helper()
	s := testServer(&fakeEngine{store: openStore(t)})
	histFake(t, s)
	s.now = func() time.Time { return relayT0 }
	c := start(t, s)
	c.hello()
	c.send(`{"type":"helper_state","request_id":"hs","state":"ready","build":"1"}`)
	if e := c.next(); e.str("type") != "helper_state" {
		t.Fatalf("helper_state answer = %v", e)
	}
	return c, s
}

// histAnswerOf waits for the answer of id, an event or an error.
func histAnswerOf(t *testing.T, c *client, id string) event {
	t.Helper()
	for {
		e := c.next()
		if e.str("request_id") == id {
			return e
		}
		if e.str("type") == "error" {
			continue
		}
		t.Fatalf("got %v while waiting for %s", e, id)
	}
}

// histAsk sends line, answers the helper's call op with reply (or with code
// when reply is nil) and gives the answer of id.
func histAsk(t *testing.T, c *client, line, op, id string, reply json.RawMessage, code string) (event, event) {
	t.Helper()
	c.send(line)
	call := nextCall(t, c, op)
	m := map[string]any{"type": "root_reply", "request_id": "r-" + id, "call": call.str("call")}
	if reply != nil {
		m["reply"] = reply
	} else {
		m["error"] = code
		m["message"] = "cannot read /var/root/secret"
	}
	c.sendRelay(m)
	return call, histAnswerOf(t, c, id)
}

// histMod is base with one change made to it.
func histMod(t *testing.T, base string, mod func(m map[string]any)) json.RawMessage {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(base), &m); err != nil {
		t.Fatal(err)
	}
	mod(m)
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func histObj(s string) map[string]any {
	var m map[string]any
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		panic(err)
	}
	return m
}

func histMany(s string, n int) []any {
	out := make([]any, n)
	for i := range out {
		out[i] = histObj(s)
	}
	return out
}

func histEvent(m map[string]any) map[string]any { return m["events"].([]any)[0].(map[string]any) }
func histApp0(m map[string]any) map[string]any  { return m["apps"].([]any)[0].(map[string]any) }

func wantCode(t *testing.T, name string, e event, code string) {
	t.Helper()
	if e.str("type") != "error" || e.str("code") != code {
		t.Errorf("%s: %v, want error %s", name, e, code)
	}
	if strings.Contains(e.str("message"), "/var/root") {
		t.Errorf("%s: the helper's words reached the window: %v", name, e)
	}
}

func TestNetLiveRelayCheck(t *testing.T) {
	cases := []struct {
		name string
		mod  func(m map[string]any)
	}{
		{"epoch short", func(m map[string]any) { m["epoch"] = "0123" }},
		{"epoch upper case", func(m map[string]any) { m["epoch"] = "0123456789ABCDEF" }},
		{"since negative", func(m map[string]any) { m["since"] = -1 }},
		{"unreadable negative", func(m map[string]any) { m["unreadable"] = -1 }},
		{"missed negative", func(m map[string]any) { m["missed"] = -1 }},
		{"apps missing", func(m map[string]any) { delete(m, "apps") }},
		{"events null", func(m map[string]any) { m["events"] = nil }},
		{"apps over 2000", func(m map[string]any) {
			m["apps"] = histMany(`{"key":"k","name":"a","last_at":1,"requests":0,"bytes_in":0,"bytes_out":0,"open":0,"recent":[]}`, maxLiveApps+1)
		}},
		{"recent over 5", func(m map[string]any) { histApp0(m)["recent"] = histMany(histEv, 6) }},
		{"events over 500", func(m map[string]any) { m["events"] = histMany(histEv, maxLiveEvents+1) }},
		{"private ip", func(m map[string]any) { histEvent(m)["ip"] = "192.168.1.1" }},
		{"loopback ip", func(m map[string]any) { histEvent(m)["ip"] = "127.0.0.1" }},
		{"multicast ip", func(m map[string]any) { histEvent(m)["ip"] = "224.0.0.251" }},
		{"unspecified ip", func(m map[string]any) { histEvent(m)["ip"] = "::" }},
		{"link-local ip", func(m map[string]any) { histEvent(m)["ip"] = "fe80::1" }},
		{"not an ip", func(m map[string]any) { histEvent(m)["ip"] = "/etc/passwd" }},
		{"private ip in recent", func(m map[string]any) {
			histApp0(m)["recent"].([]any)[0].(map[string]any)["ip"] = "10.0.0.1"
		}},
		{"port 0", func(m map[string]any) { histEvent(m)["port"] = 0 }},
		{"bad proto", func(m map[string]any) { histEvent(m)["proto"] = "ICMP" }},
		{"bad direction", func(m map[string]any) { histEvent(m)["direction"] = "listening" }},
		{"lon without lat", func(m map[string]any) { histEvent(m)["lon"] = 10.0 }},
		{"lon out of range", func(m map[string]any) { histEvent(m)["lon"] = 200.0; histEvent(m)["lat"] = 10.0 }},
		{"ended before at", func(m map[string]any) { histEvent(m)["ended"] = 1700000000 }},
		{"seq over the reply's", func(m map[string]any) { histEvent(m)["seq"] = 3 }},
		{"seq 0", func(m map[string]any) { histEvent(m)["seq"] = 0 }},
		{"bad host", func(m map[string]any) { histEvent(m)["host"] = "a b" }},
		{"control in name", func(m map[string]any) { histApp0(m)["name"] = "Mail\x1b[2J" }},
		{"control in path", func(m map[string]any) { histApp0(m)["path"] = "/Applications/\nMail.app" }},
		{"key missing", func(m map[string]any) { histApp0(m)["key"] = "" }},
		{"total past int64", func(m map[string]any) { m["total_in"] = json.Number("9223372036854775808") }},
		{"app bytes past int64", func(m map[string]any) { histApp0(m)["bytes_out"] = json.Number("9223372036854775808") }},
		{"event bytes past int64", func(m map[string]any) { histEvent(m)["bytes_in"] = json.Number("9223372036854775808") }},
		{"unknown field", func(m map[string]any) { m["command"] = "rm -rf /" }},
		{"unknown field in event", func(m map[string]any) { histEvent(m)["path"] = "/etc" }},
		{"blocked_by over 255", func(m map[string]any) {
			histEvent(m)["blocked"] = true
			histEvent(m)["blocked_by"] = strings.Repeat("a", 256)
		}},
		{"control in blocked_by", func(m map[string]any) {
			histEvent(m)["blocked"] = true
			histEvent(m)["blocked_by"] = "mal\x1b[2Jware"
		}},
		{"blocked_by without blocked", func(m map[string]any) { histEvent(m)["blocked_by"] = "malware" }},
		{"blocked_by without blocked in recent", func(m map[string]any) {
			histApp0(m)["recent"].([]any)[0].(map[string]any)["blocked_by"] = "malware"
		}},
		{"app blocked above requests", func(m map[string]any) { histApp0(m)["blocked"] = 1 }},
		{"app blocked past int64", func(m map[string]any) {
			histApp0(m)["requests"] = json.Number("9223372036854775808")
			histApp0(m)["blocked"] = json.Number("9223372036854775808")
		}},
		{"blocked over 200", func(m map[string]any) { m["blocked"] = histMany(histBlk, maxLiveBlocked+1) }},
		{"blocked entry not blocked", func(m map[string]any) { histWithBlocked(m); histBlk0(m)["blocked"] = false }},
		{"blocked entry without blocked", func(m map[string]any) { histWithBlocked(m); delete(histBlk0(m), "blocked") }},
		{"blocked entry blocked_by over 255", func(m map[string]any) {
			histWithBlocked(m)
			histBlk0(m)["blocked_by"] = strings.Repeat("a", 256)
		}},
		{"blocked entry control in blocked_by", func(m map[string]any) { histWithBlocked(m); histBlk0(m)["blocked_by"] = "a\nb" }},
		{"blocked entry private ip", func(m map[string]any) { histWithBlocked(m); histBlk0(m)["ip"] = "10.0.0.1" }},
		{"blocked entry app missing", func(m map[string]any) { histWithBlocked(m); histBlk0(m)["app"] = "" }},
		{"blocked entry control in name", func(m map[string]any) { histWithBlocked(m); histBlk0(m)["name"] = "Mail\x1b[2J" }},
		{"blocked entry seq over the reply's", func(m map[string]any) { histWithBlocked(m); histBlk0(m)["seq"] = 3 }},
		{"blocked entry unknown field", func(m map[string]any) { histWithBlocked(m); histBlk0(m)["path"] = "/etc" }},
	}
	c, s := histServer(t)
	for i, tc := range cases {
		id := "n" + string(rune('a'+i%26)) + string(rune('a'+i/26))
		_, e := histAsk(t, c, `{"type":"net_live","request_id":"`+id+`","after":0}`, opNetLive, id, histMod(t, histLive, tc.mod), "")
		wantCode(t, tc.name, e, codeBadReply)
	}
	// A refused reply never starts the engine's own recorder.
	s.histMu.Lock()
	own, answered := s.own, s.helperAnswered
	s.histMu.Unlock()
	if own != nil || answered {
		t.Errorf("after refused replies: own %v, helper answered %v", own != nil, answered)
	}
	// The good reply passes.
	call, e := histAsk(t, c, `{"type":"net_live","request_id":"ok","after":7}`, opNetLive, "ok", json.RawMessage(histLive), "")
	if e.str("type") != "net_live" || e.str("epoch") != "0123456789abcdef" {
		t.Errorf("good reply: %v", e)
	}
	if call["after"] != float64(7) {
		t.Errorf("the call does not carry after: %v", call)
	}
}

func TestNetHistoryRelayCheck(t *testing.T) {
	cases := []struct {
		name string
		mod  func(m map[string]any)
	}{
		{"requests missing", func(m map[string]any) { delete(m, "requests") }},
		{"requests over 200", func(m map[string]any) { m["requests"] = histMany(histEv, maxHistoryPage+1) }},
		{"more than the limit", func(m map[string]any) { m["requests"] = histMany(histEv, 2) }},
		{"next over 64", func(m map[string]any) { m["next"] = strings.Repeat("a", 65) }},
		{"control in next", func(m map[string]any) { m["next"] = "a\x00b" }},
		{"dropped_before negative", func(m map[string]any) { m["dropped_before"] = -1 }},
		{"private ip", func(m map[string]any) { m["requests"].([]any)[0].(map[string]any)["ip"] = "10.1.2.3" }},
		{"bad proto", func(m map[string]any) { m["requests"].([]any)[0].(map[string]any)["proto"] = "tcp" }},
		{"unknown field", func(m map[string]any) { m["files"] = []string{"/etc"} }},
	}
	c, _ := histServer(t)
	if _, e := histAsk(t, c, `{"type":"net_live","request_id":"l","after":0}`, opNetLive, "l", json.RawMessage(histLive), ""); e.str("type") != "net_live" {
		t.Fatalf("net_live: %v", e)
	}
	for i, tc := range cases {
		id := "h" + string(rune('a'+i))
		line := `{"type":"net_history","request_id":"` + id + `","app":"com.apple.mail","limit":1}`
		_, e := histAsk(t, c, line, opNetHistory, id, histMod(t, histPage, tc.mod), "")
		wantCode(t, tc.name, e, codeBadReply)
	}
	// The helper's refusal of the request stays bad-request; a failure keeps
	// the helper's words out.
	_, e := histAsk(t, c, `{"type":"net_history","request_id":"bc","app":"com.apple.mail","before":"zz","limit":1}`, opNetHistory, "bc", nil, codeBadRequest)
	if e.str("code") != codeBadRequest {
		t.Errorf("bad cursor: %v", e)
	}
	_, e = histAsk(t, c, `{"type":"net_history","request_id":"f","app":"com.apple.mail","limit":1}`, opNetHistory, "f", nil, "failed")
	wantCode(t, "failed", e, codeNetFailed)
}

func TestNetHistoryRefusesUnknownKey(t *testing.T) {
	c, _ := histServer(t)
	// Before any net_live no key is known; nothing goes to the helper.
	cases := []struct{ name, line string }{
		{"no list yet", `{"type":"net_history","request_id":"u0","app":"com.apple.mail","limit":1}`},
	}
	for _, tc := range cases {
		c.send(tc.line)
		wantCode(t, tc.name, histAnswerOf(t, c, "u0"), codeBadRequest)
	}
	if _, e := histAsk(t, c, `{"type":"net_live","request_id":"l","after":0}`, opNetLive, "l", json.RawMessage(histLive), ""); e.str("type") != "net_live" {
		t.Fatalf("net_live: %v", e)
	}
	bad := []struct{ name, id, line string }{
		{"unknown key", "u1", `{"type":"net_history","request_id":"u1","app":"com.other","limit":1}`},
		{"a path as key", "u2", `{"type":"net_history","request_id":"u2","app":"/etc/passwd","limit":1}`},
		{"no app", "u3", `{"type":"net_history","request_id":"u3","limit":1}`},
		{"control in app", "u4", `{"type":"net_history","request_id":"u4","app":"com.apple.mail\n","limit":1}`},
		{"app too long", "u5", `{"type":"net_history","request_id":"u5","app":"` + strings.Repeat("a", maxHistoryApp+1) + `","limit":1}`},
		{"limit 0", "u6", `{"type":"net_history","request_id":"u6","app":"com.apple.mail","limit":0}`},
		{"limit 201", "u7", `{"type":"net_history","request_id":"u7","app":"com.apple.mail","limit":201}`},
		{"no limit", "u8", `{"type":"net_history","request_id":"u8","app":"com.apple.mail"}`},
		{"cursor too long", "u9", `{"type":"net_history","request_id":"u9","app":"com.apple.mail","before":"` + strings.Repeat("a", 65) + `","limit":1}`},
	}
	for _, tc := range bad {
		c.send(tc.line)
		// The next line is the refusal itself, not a root_call.
		e := c.next()
		if e.str("request_id") != tc.id {
			t.Fatalf("%s: %v", tc.name, e)
		}
		wantCode(t, tc.name, e, codeBadRequest)
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestOwnRecorderWithoutHelper(t *testing.T) {
	s := testServer(&fakeEngine{store: openStore(t)})
	histFake(t, s)
	dir, _ := s.histDir()
	c := start(t, s)
	c.hello()
	var e event
	for i := 0; ; i++ {
		c.send(`{"type":"net_live","request_id":"l","after":0}`)
		e = histAnswerOf(t, c, "l")
		if apps, _ := e["apps"].([]any); len(apps) == 1 {
			break
		}
		if i > 200 {
			t.Fatalf("the own recorder records nothing: %v", e)
		}
		time.Sleep(10 * time.Millisecond)
	}
	app := e["apps"].([]any)[0].(map[string]any)
	if e.str("type") != "net_live" || e["recording"] != true || e["sizes"] != false || app["key"] != "com.example.own" || app["open"] != float64(1) {
		t.Errorf("own net_live: %v", e)
	}
	c.send(`{"type":"net_history","request_id":"h","app":"com.example.own","limit":10}`)
	if h := histAnswerOf(t, c, "h"); h.str("type") != "net_history" || h["requests"] == nil {
		t.Errorf("own net_history: %v", h)
	}
	c.send(`{"type":"net_history_clear","request_id":"x"}`)
	if x := histAnswerOf(t, c, "x"); x.str("type") != "net_live" || x["recording"] != true {
		t.Errorf("own clear: %v", x)
	}
	s.histMu.Lock()
	o := s.own
	s.histMu.Unlock()
	if o == nil {
		t.Fatal("no own recorder")
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
	// The engine closed its store when it ended.
	s.histMu.Lock()
	left := s.own
	s.histMu.Unlock()
	if left != nil {
		t.Error("the own recorder is still set")
	}
	if _, err := o.store.History("com.example.own", "", 1); !errors.Is(err, nethist.ErrClosed) {
		t.Errorf("the store is open after the end: %v", err)
	}
	if ents, err := os.ReadDir(dir); err != nil || len(ents) == 0 {
		t.Errorf("nothing kept in the test folder: %v %v", ents, err)
	}
}

func TestNeverBothRecorders(t *testing.T) {
	s := testServer(&fakeEngine{store: openStore(t)})
	histFake(t, s)
	s.now = func() time.Time { return relayT0 }
	c := start(t, s)
	c.hello()
	c.send(`{"type":"net_live","request_id":"own","after":0}`)
	if e := histAnswerOf(t, c, "own"); e.str("type") != "net_live" || e["recording"] != true || e.str("epoch") == "0123456789abcdef" {
		t.Fatalf("own net_live: %v", e)
	}
	c.send(`{"type":"helper_state","request_id":"hs","state":"ready","build":"1"}`)
	if e := c.next(); e.str("type") != "helper_state" {
		t.Fatalf("helper_state answer = %v", e)
	}
	// The helper answers: the own recorder stops.
	if _, e := histAsk(t, c, `{"type":"net_live","request_id":"l1","after":0}`, opNetLive, "l1", json.RawMessage(histLive), ""); e.str("epoch") != "0123456789abcdef" {
		t.Fatalf("helper net_live: %v", e)
	}
	own := func() bool {
		s.histMu.Lock()
		defer s.histMu.Unlock()
		return s.own != nil
	}
	if own() {
		t.Fatal("the own recorder runs beside the helper's")
	}
	// The helper fails later: an error, and no own recorder again.
	_, e := histAsk(t, c, `{"type":"net_live","request_id":"l2","after":0}`, opNetLive, "l2", nil, "failed")
	wantCode(t, "helper failed", e, codeNetFailed)
	if own() {
		t.Fatal("the own recorder started again after the helper answered")
	}
	// The history goes to the helper now.
	call, h := histAsk(t, c, `{"type":"net_history","request_id":"h","app":"com.apple.mail","limit":5}`, opNetHistory, "h", json.RawMessage(histPage), "")
	if call["app"] != "com.apple.mail" || call["limit"] != float64(5) || h.str("type") != "net_history" {
		t.Errorf("history call %v answer %v", call, h)
	}
	if own() {
		t.Fatal("the own recorder started for net_history")
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestHelloListsNetworkHistory(t *testing.T) {
	c := start(t, testServer(&fakeEngine{store: openStore(t)}))
	c.send(`{"type":"hello","request_id":"1","protocol":1}`)
	e := c.next()
	var caps []string
	for _, v := range e["capabilities"].([]any) {
		caps = append(caps, v.(string))
	}
	if !slices.Contains(caps, "network-history") {
		t.Errorf("capabilities = %v", caps)
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

// The three answers as the window gets them, relayed from the helper.
func TestNetHistoryAnswersGolden(t *testing.T) {
	c, _ := histServer(t)
	golden := func(name string, e event, want string) {
		t.Helper()
		b, _ := json.Marshal(e)
		if string(b) != want {
			t.Errorf("%s\n%s\nwant\n%s", name, b, want)
		}
	}
	// json.Marshal of a map sorts the keys.
	ev := `{"at":1800000000,"bytes_in":100,"bytes_out":10,"direction":"outgoing","host":"imap.example.com","ip":"8.8.8.8","port":993,"proto":"TCP","seq":1}`
	live := `{"apps":[{"bundle_id":"com.apple.mail","bytes_in":100,"bytes_out":10,"key":"com.apple.mail","last_at":1800000000,"name":"Mail",` +
		`"open":1,"path":"/Applications/Mail.app","recent":[` + ev + `],"requests":0}],"blocked":[],"epoch":"0123456789abcdef","events":[` + ev + `],` +
		`"recording":true,"request_id":"%s","seq":2,"since":1800000000,"sizes":true,"total_in":100,"total_out":10,"type":"net_live","unreadable":0}`
	_, e := histAsk(t, c, `{"type":"net_live","request_id":"g1","after":0}`, opNetLive, "g1", json.RawMessage(histLive), "")
	golden("net_live", e, strings.Replace(live, "%s", "g1", 1))
	_, e = histAsk(t, c, `{"type":"net_history","request_id":"g2","app":"com.apple.mail","limit":1}`, opNetHistory, "g2", json.RawMessage(histPage), "")
	golden("net_history", e, `{"next":"","request_id":"g2","requests":[`+ev+`],"type":"net_history"}`)
	_, e = histAsk(t, c, `{"type":"net_history_clear","request_id":"g3"}`, opNetHistoryClear, "g3", json.RawMessage(histLive), "")
	golden("net_history_clear", e, strings.Replace(live, "%s", "g3", 1))
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestNetLiveRelaysBlocked(t *testing.T) {
	c, _ := histServer(t)
	// A helper of an earlier build sends no list: the window gets an empty one.
	_, e := histAsk(t, c, `{"type":"net_live","request_id":"old","after":0}`, opNetLive, "old", json.RawMessage(histLive), "")
	if b, ok := e["blocked"].([]any); e.str("type") != "net_live" || !ok || len(b) != 0 {
		t.Fatalf("old helper: %v", e)
	}
	_, e = histAsk(t, c, `{"type":"net_live","request_id":"b","after":0}`, opNetLive, "b", histMod(t, histLive, histWithBlocked), "")
	if e.str("type") != "net_live" {
		t.Fatalf("blocked reply refused: %v", e)
	}
	bl, _ := e["blocked"].([]any)
	if len(bl) != 1 {
		t.Fatalf("blocked %v", e["blocked"])
	}
	x := bl[0].(map[string]any)
	if x["blocked"] != true || x["blocked_by"] != "malware" || x["ip"] != "8.8.4.4" || x["app"] != "com.apple.mail" || x["name"] != "Mail" {
		t.Errorf("blocked request %v", x)
	}
	if a := e["apps"].([]any)[0].(map[string]any); a["blocked"] != 1.0 {
		t.Errorf("app %v", a)
	}
	// net_history carries the two fields through.
	page := histMod(t, histPage, func(m map[string]any) {
		r := m["requests"].([]any)[0].(map[string]any)
		r["blocked"], r["blocked_by"] = true, "example.com"
	})
	_, e = histAsk(t, c, `{"type":"net_history","request_id":"h","app":"com.apple.mail","limit":1}`, opNetHistory, "h", page, "")
	rs, _ := e["requests"].([]any)
	if e.str("type") != "net_history" || len(rs) != 1 {
		t.Fatalf("net_history: %v", e)
	}
	if r := rs[0].(map[string]any); r["blocked"] != true || r["blocked_by"] != "example.com" {
		t.Errorf("history request %v", r)
	}
}
