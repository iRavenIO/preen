//go:build preentest

package helper

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

const monHello = `{"id":"h1","op":"monitor_hello","protocol":1,"build":"200"}`

func newMonitorHub(t *testing.T, idle *Idle) *MonitorHub {
	t.Helper()
	m, err := NewMonitorHub(MonitorConfig{Build: fakeBuild, Team: fakeTeam, Idle: idle, Log: func(string) {}})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func dialMonitor(t *testing.T, m *MonitorHub) *MonitorConn {
	t.Helper()
	c, err := m.Connect(Peer{UID: 0, Trusted: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	return c
}

func monCall(t *testing.T, c *MonitorConn, raw string) msg {
	t.Helper()
	return parse(t, c.Handle([]byte(raw), nil))
}

func TestMonitorHubNeedsTeamAndBuild(t *testing.T) {
	for _, cfg := range []MonitorConfig{{Build: "1"}, {Build: "1", Team: "abcdefghij"}, {Team: fakeTeam}} {
		if _, err := NewMonitorHub(cfg); err == nil {
			t.Errorf("accepted %+v", cfg)
		}
	}
}

func TestMonitorConnectRefuses(t *testing.T) {
	idle := NewIdle(nil, 0)
	m := newMonitorHub(t, idle)
	if c, err := m.Connect(Peer{UID: 0}); c != nil || !errors.Is(err, ErrUntrusted) {
		t.Errorf("untrusted: %v %v", c, err)
	}
	if c, err := m.Connect(Peer{UID: 501, Trusted: true}); c != nil || !errors.Is(err, ErrNotRoot) {
		t.Errorf("uid 501: %v %v", c, err)
	}
	if idle.Holding() != 0 {
		t.Error("a refused peer holds the helper")
	}
}

func TestMonitorRefusesTheAppsOps(t *testing.T) {
	c := dialMonitor(t, newMonitorHub(t, nil))
	monCall(t, c, monHello)
	for _, op := range Ops() {
		if op == OpAgentEvents {
			continue // the monitor has a message of this name, with other fields
		}
		raw := fmt.Sprintf(`{"op":%q}`, op)
		wantErr(t, monCall(t, c, raw), CodeBadRequest)
		if _, e := decodeMonitor([]byte(raw)); e == nil || e.Message != codeUnknownOpMessage {
			t.Errorf("%s: the monitor's decoder knows it: %v", op, e)
		}
	}
}

func TestMonitorOpsAreNotInTheAppsDecode(t *testing.T) {
	for _, raw := range []string{monHello, `{"op":"monitor_hello"}`, `{"op":"monitor_state","state":"on","gaps":0}`, `{"op":"monitor_state"}`} {
		if _, e := Decode([]byte(raw)); e == nil || e.Code != CodeBadRequest {
			t.Errorf("%s: %v", raw, e)
		}
	}
}

func TestMonitorDecoderRefuses(t *testing.T) {
	long := strings.Repeat("a", MaxIDLen+1)
	hello := func(fields string) string { return `{"op":"monitor_hello",` + fields + `}` }
	state := func(fields string) string { return `{"op":"monitor_state",` + fields + `}` }
	cases := map[string]string{
		"empty":             ``,
		"over size":         monHello + strings.Repeat(" ", MaxMessage),
		"not an object":     `[]`,
		"two objects":       monHello + monHello,
		"duplicate key":     hello(`"protocol":1,"build":"1","build":"2"`),
		"unknown field":     hello(`"protocol":1,"build":"1","path":"/x"`),
		"other op's field":  hello(`"protocol":1,"build":"1","gaps":0`),
		"key in other case": hello(`"protocol":1,"Build":"1"`),
		"raw NUL":           monHello + "\x00",
		"bad UTF-8":         "{\"op\":\"monitor_hello\",\"id\":\"\xff\"}",
		"no op":             `{"protocol":1,"build":"1"}`,
		"null op":           `{"op":null}`,
		"no protocol":       hello(`"build":"1"`),
		"null protocol":     hello(`"protocol":null,"build":"1"`),
		"text protocol":     hello(`"protocol":"1","build":"1"`),
		"no build":          hello(`"protocol":1`),
		"null build":        hello(`"protocol":1,"build":null`),
		"empty build":       hello(`"protocol":1,"build":""`),
		"long build":        hello(`"protocol":1,"build":"` + strings.Repeat("1", 33) + `"`),
		"letters in build":  hello(`"protocol":1,"build":"1a"`),
		"NUL in build":      hello(`"protocol":1,"build":"1\u0000"`),
		"non-ASCII digit":   hello(`"protocol":1,"build":"١"`),
		"long id":           hello(`"protocol":1,"build":"1","id":"` + long + `"`),
		"bad id":            hello(`"protocol":1,"build":"1","id":"a b"`),
		"no state":          state(`"gaps":0`),
		"null state":        state(`"state":null,"gaps":0`),
		"unknown state":     state(`"state":"off","gaps":0`),
		"state case":        state(`"state":"On","gaps":0`),
		"no gaps":           state(`"state":"on"`),
		"null gaps":         state(`"state":"on","gaps":null`),
		"negative gaps":     state(`"state":"on","gaps":-1`),
		"fractional gaps":   state(`"state":"on","gaps":1.5`),
		"text gaps":         state(`"state":"on","gaps":"1"`),
	}
	c := dialMonitor(t, newMonitorHub(t, nil))
	monCall(t, c, monHello)
	for name, raw := range cases {
		if m := monCall(t, c, raw); m["type"] != "error" || m["code"] != CodeBadRequest {
			t.Errorf("%s: %v", name, m)
		}
	}
	m := monCall(t, c, hello(`"protocol":2,"build":"1"`))
	if m["code"] != CodeBadRequest || m["message"] != "this monitor speaks another protocol" {
		t.Errorf("protocol 2: %v", m)
	}
}

func TestMonitorHelloReply(t *testing.T) {
	c := dialMonitor(t, newMonitorHub(t, nil))
	got := monCall(t, c, monHello)
	want := msg{"type": "monitor_hello", "id": "h1", "protocol": float64(1), "build": fakeBuild, "team": fakeTeam,
		"identifiers": []any{"dev.koushamad.preen", "dev.koushamad.preen.engine", "dev.koushamad.preen.helper", "dev.koushamad.preen.monitor", "dev.koushamad.preen.network"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("hello %v", got)
	}
}

func TestMonitorStatusFollowsTheConnection(t *testing.T) {
	m := newMonitorHub(t, nil)
	c := dialMonitor(t, m)
	none := MonitorStatus{}
	if s := m.Status(); s != none {
		t.Errorf("before hello: %+v", s)
	}
	early := monCall(t, c, `{"op":"monitor_state","state":"on","gaps":0}`)
	if early["code"] != CodeBadRequest || early["message"] != "monitor_hello comes first" {
		t.Errorf("state before hello: %v", early)
	}
	if s := m.Status(); s != none {
		t.Errorf("after a refused state: %+v", s)
	}
	monCall(t, c, monHello)
	if s := m.Status(); s != (MonitorStatus{Connected: true, Build: "200"}) {
		t.Errorf("after hello: %+v", s)
	}
	for _, state := range []string{"needs-access", "fault", "on"} {
		r := monCall(t, c, fmt.Sprintf(`{"id":"s","op":"monitor_state","state":%q,"gaps":3}`, state))
		if !reflect.DeepEqual(r, msg{"type": "ok", "id": "s"}) {
			t.Errorf("reply %v", r)
		}
		if s := m.Status(); s != (MonitorStatus{Connected: true, Build: "200", State: state, Gaps: 3}) {
			t.Errorf("after state: %+v", s)
		}
	}
	c.Close()
	c.Close()
	if s := m.Status(); s != none {
		t.Errorf("after close: %+v", s)
	}
	if r := c.Handle([]byte(monHello), nil); r != nil {
		t.Errorf("a closed connection answered %s", r)
	}
	if s := m.Status(); s != none {
		t.Errorf("a closed connection changed the state: %+v", s)
	}
}

func TestMonitorNewerTakesThePlace(t *testing.T) {
	m := newMonitorHub(t, nil)
	old := dialMonitor(t, m)
	monCall(t, old, monHello)
	monCall(t, old, `{"op":"monitor_state","state":"on","gaps":1}`)
	newer := dialMonitor(t, m)
	if s := m.Status(); s != (MonitorStatus{}) {
		t.Errorf("the newer has not said hello: %+v", s)
	}
	monCall(t, newer, `{"op":"monitor_hello","protocol":1,"build":"300"}`)
	monCall(t, newer, `{"op":"monitor_state","state":"needs-access","gaps":2}`)
	want := MonitorStatus{Connected: true, Build: "300", State: "needs-access", Gaps: 2}
	for _, raw := range []string{monHello, `{"id":"o","op":"monitor_state","state":"fault","gaps":9}`, `junk`} {
		r := monCall(t, old, raw)
		if r["code"] != CodeReplaced || r["message"] != "a newer monitor is connected" {
			t.Errorf("%s: %v", raw, r)
		}
	}
	if s := m.Status(); s != want {
		t.Errorf("the replaced monitor changed the state: %+v", s)
	}
	old.Close()
	if s := m.Status(); s != want {
		t.Errorf("closing the replaced monitor: %+v", s)
	}
}

func TestMonitorHoldsTheHelper(t *testing.T) {
	clock := &fakeClock{t: time.Unix(5000, 0)}
	idle := NewIdle(clock.now, time.Second)
	c := dialMonitor(t, newMonitorHub(t, idle))
	other := dialMonitor(t, c.m)
	other.Close()
	other.Close()
	clock.advance(time.Hour)
	if idle.Holding() != 1 || idle.Expired() {
		t.Fatalf("holding %d", idle.Holding())
	}
	idle.Enter()
	c.Close()
	c.Close()
	if idle.Holding() != 1 {
		t.Fatalf("close twice left %d", idle.Holding())
	}
}

// statusHandler makes a handler without a listener.
func statusHandler(t *testing.T, hub *MonitorHub) (*Handler, func(uid uint32, raw string) msg) {
	t.Helper()
	e := newEnv(t)
	e.cfg.Monitor = hub
	h, err := New(e.cfg)
	if err != nil {
		t.Fatal(err)
	}
	return h, func(uid uint32, raw string) msg {
		c, err := h.Connect(Peer{UID: uid, Trusted: true})
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		return parse(t, c.Handle([]byte(raw), nil))
	}
}

func TestMonitorStatusOfTheApp(t *testing.T) {
	const ask = `{"id":"q","op":"monitor_status"}`
	hub := newMonitorHub(t, nil)
	_, call := statusHandler(t, hub)
	want := msg{"type": "monitor_status", "id": "q", "connected": false, "build": "", "state": "", "gaps": float64(0), "missed": float64(0), "found_seq": float64(0)}
	if got := call(502, ask); !reflect.DeepEqual(got, want) {
		t.Errorf("no monitor: %v", got)
	}
	c := dialMonitor(t, hub)
	monCall(t, c, monHello)
	monCall(t, c, `{"op":"monitor_state","state":"on","gaps":4}`)
	want = msg{"type": "monitor_status", "id": "q", "connected": true, "build": "200", "state": "on", "gaps": float64(4), "missed": float64(0), "found_seq": float64(0)}
	if got := call(502, ask); !reflect.DeepEqual(got, want) {
		t.Errorf("status %v", got)
	}
	wantErr(t, call(700, ask), CodeNotAdmin)
	wantErr(t, call(502, `{"op":"monitor_status","state":"on"}`), CodeBadRequest)
	if got := call(502, `{"op":"hello"}`); fmt.Sprint(got["capabilities"]) != "[protect monitor]" {
		t.Errorf("capabilities %v", got["capabilities"])
	}

	_, bare := statusHandler(t, nil)
	wantErr(t, bare(502, ask), CodeUnsupported)
	wantErr(t, bare(700, ask), CodeNotAdmin)
}

func TestMonitorConcurrent(t *testing.T) {
	idle := NewIdle(nil, 0)
	m := newMonitorHub(t, idle)
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c, err := m.Connect(Peer{UID: 0, Trusted: true})
			if err != nil {
				t.Error(err)
				return
			}
			var inner sync.WaitGroup
			for _, raw := range []string{monHello, `{"op":"monitor_state","state":"on","gaps":1}`} {
				inner.Add(1)
				go func() {
					defer inner.Done()
					c.Handle([]byte(raw), nil)
					m.Status()
				}()
			}
			inner.Add(1)
			go func() { defer inner.Done(); c.Close() }()
			c.Close()
			inner.Wait()
		}()
	}
	wg.Wait()
	if idle.Holding() != 0 || m.Status() != (MonitorStatus{}) {
		t.Errorf("holding %d, status %+v", idle.Holding(), m.Status())
	}
}
