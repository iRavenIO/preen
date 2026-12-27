//go:build preentest

package helper

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/firewall"
)

const filterHelloRaw = `{"op":"filter_hello","protocol":1,"build":"200"}`

type wireLine struct {
	mu   sync.Mutex
	msgs [][]byte
}

func (l *wireLine) event(b []byte) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.msgs = append(l.msgs, append([]byte(nil), b...))
}

func (l *wireLine) count() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.msgs)
}

// take waits for n messages, checks that no more follow and empties the line.
func (l *wireLine) take(t *testing.T, n int) []map[string]any {
	t.Helper()
	waitFor(t, fmt.Sprintf("%d messages", n), func() bool { return l.count() >= n })
	time.Sleep(20 * time.Millisecond)
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.msgs) != n {
		t.Fatalf("%d messages, want %d: %s", len(l.msgs), n, l.msgs)
	}
	var out []map[string]any
	for _, b := range l.msgs {
		var m map[string]any
		if err := json.Unmarshal(b, &m); err != nil {
			t.Fatal(err)
		}
		out = append(out, m)
	}
	l.msgs = nil
	return out
}

type fakeSink struct {
	mu      sync.Mutex
	batches [][]FilterRecord
	dropped uint64
	err     error
}

func (s *fakeSink) Feed(bool) {}

func (s *fakeSink) Take(r []FilterRecord, dropped uint64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return s.err
	}
	s.batches = append(s.batches, r)
	s.dropped += dropped
	return nil
}

func newFilterHub(t *testing.T, mod ...func(*FilterConfig)) *FilterHub {
	t.Helper()
	cfg := FilterConfig{Team: fakeTeam, Log: func(string) {}}
	for _, m := range mod {
		m(&cfg)
	}
	h, err := NewFilterHub(cfg)
	if err != nil {
		t.Fatal(err)
	}
	// The numbers of the tables are then the same in each run.
	h.generation, h.cutRevision = 0, 0
	return h
}

type filterPeer struct {
	c    *FilterConn
	line wireLine
}

func connectFilter(t *testing.T, h *FilterHub) *filterPeer {
	t.Helper()
	c, err := h.Connect(Peer{UID: 0, Trusted: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	return &filterPeer{c: c}
}

func (p *filterPeer) say(t *testing.T, raw string) {
	t.Helper()
	if r := p.c.Handle([]byte(raw), p.line.event); r != nil {
		t.Fatalf("a reply beside the event path: %s", r)
	}
}

func (p *filterPeer) state(t *testing.T, state string, rules int) {
	t.Helper()
	p.say(t, fmt.Sprintf(`{"op":"filter_state","state":%q,"rules":%d}`, state, rules))
}

func appRule(n int, kind firewall.Kind, value string) firewall.Rule {
	return firewall.Rule{ID: fmt.Sprintf("%016x", n), Action: firewall.Block, Kind: kind, Value: value,
		Direction: firewall.Both, App: &firewall.App{BundleID: "com.example.app", TeamID: "ABCDE12345", Name: "App"}}
}

func stateOf(on bool, rules ...firewall.Rule) firewall.State {
	return firewall.State{Version: 1, Enabled: on, Rules: rules}
}

// greeted gives a filter that said hello, took the hello, the table and the
// greeting state.
func greeted(t *testing.T, h *FilterHub) *filterPeer {
	t.Helper()
	if !h.updated {
		h.Update(stateOf(true))
	}
	p := connectFilter(t, h)
	p.say(t, filterHelloRaw)
	p.line.take(t, 1+len(h.parts))
	p.state(t, "on", 0)
	return p
}

func TestFilterHelloThenRules(t *testing.T) {
	h := newFilterHub(t)
	h.Update(stateOf(true, appRule(1, firewall.KindApp, "")))
	p := connectFilter(t, h)
	p.say(t, filterHelloRaw)
	m := p.line.take(t, 2)
	if m[0]["type"] != "filter_hello" || m[0]["team"] != fakeTeam ||
		fmt.Sprint(m[0]["identifiers"]) != "[dev.koushamad.preen dev.koushamad.preen.engine dev.koushamad.preen.helper dev.koushamad.preen.monitor dev.koushamad.preen.network]" {
		t.Errorf("hello %v", m[0])
	}
	if m[1]["type"] != "filter_rules" || m[1]["strict"] != false || m[1]["ask"] != false || m[1]["last"] != true {
		t.Errorf("rules %v", m[1])
	}
	// A second hello must not buy another push.
	p.say(t, filterHelloRaw)
	if m := p.line.take(t, 1); m[0]["type"] != "error" {
		t.Errorf("second hello %v", m)
	}
}

func TestFilterNothingBeforeHello(t *testing.T) {
	sink := &fakeSink{}
	h := newFilterHub(t, func(c *FilterConfig) { c.Sink = sink })
	h.Update(stateOf(true))
	p := connectFilter(t, h)
	for _, raw := range []string{`{"op":"filter_state","state":"on","rules":1}`, `{"op":"filter_records","batch":1,"records":[],"dropped":3}`,
		`{"op":"filter_ask_end","question":1}`} {
		p.say(t, raw)
		if m := p.line.take(t, 1); m[0]["code"] != CodeBadRequest {
			t.Errorf("%s: %v", raw, m)
		}
	}
	h.Update(stateOf(true, appRule(1, firewall.KindApp, "")))
	p.line.take(t, 0)
	if len(sink.batches) != 0 || h.Status().Connected {
		t.Error("taken before hello")
	}
}

func TestFilterServiceRefusesUnchecked(t *testing.T) {
	h := newFilterHub(t)
	if _, err := h.Connect(Peer{UID: 0}); !errors.Is(err, ErrUntrusted) {
		t.Errorf("untrusted: %v", err)
	}
	if _, err := h.Connect(Peer{UID: 501, Trusted: true}); !errors.Is(err, ErrFilterNotRoot) {
		t.Errorf("uid 501: %v", err)
	}
	if c, err := h.Accept(Peer{UID: 501, Trusted: true}); err == nil || c != nil {
		t.Errorf("accept: %#v %v", c, err)
	}
}

func TestNetworkRequirement(t *testing.T) {
	app, _ := AppRequirement(fakeTeam, 7)
	got, err := NetworkRequirement(fakeTeam, 7)
	if err != nil || got != strings.Replace(app, `"`+AppBundleID+`"`, `"dev.koushamad.preen.network"`, 1) {
		t.Errorf("%q %v", got, err)
	}
	if _, err := NetworkRequirement("short", 0); err == nil {
		t.Error("a bad team")
	}
}

func TestFilterDecoderRefuses(t *testing.T) {
	rec := `{"name":"n","address":"1.2.3.4","port":1,"proto":"tcp","direction":"out","bytes_in":0,"bytes_out":0,"blocked":false,"time":1}`
	batch := func(records ...string) string {
		return `{"op":"filter_records","batch":1,"dropped":0,"records":[` + strings.Join(records, ",") + `]}`
	}
	if _, e := decodeFilter([]byte(batch(rec))); e != nil {
		t.Fatalf("the good record: %v", e)
	}
	// A flow to a host whose address is not known yet.
	if _, e := decodeFilter([]byte(batch(strings.Replace(rec, "1.2.3.4", "", 1)))); e != nil {
		t.Fatalf("no address: %v", e)
	}
	bad := func(old, new string) string { return batch(strings.Replace(rec, old, new, 1)) }
	cases := map[string]string{
		"unknown op":       `{"op":"hello"}`,
		"monitor op":       monHello,
		"unknown field":    `{"op":"filter_ask_end","question":1,"x":1}`,
		"an id":            `{"id":"a","op":"filter_ask_end","question":1}`,
		"double key":       `{"op":"filter_ask_end","question":1,"question":2}`,
		"null":             `{"op":"filter_ask_end","question":null}`,
		"wrong type":       `{"op":"filter_ask_end","question":"1"}`,
		"negative":         `{"op":"filter_ask_end","question":-1}`,
		"fraction":         `{"op":"filter_ask_end","question":1.5}`,
		"two objects":      `{"op":"filter_ask_end","question":1}{}`,
		"not an object":    `[]`,
		"protocol":         `{"op":"filter_hello","protocol":2,"build":"1"}`,
		"long build":       `{"op":"filter_hello","protocol":1,"build":"` + strings.Repeat("1", 65) + `"}`,
		"state":            `{"op":"filter_state","state":"off","rules":0}`,
		"over 64 KiB":      `{"op":"filter_ask_end","question":1}` + strings.Repeat(" ", MaxMessage),
		"201 records":      batch(slices.Repeat([]string{rec}, 201)...),
		"record key twice": bad(`"port":1`, `"port":1,"port":2`),
		"record unknown":   bad(`"port":1`, `"port":1,"x":1`),
		"record missing":   bad(`"port":1,`, ``),
		"address":          bad(`1.2.3.4`, `1.2.3`),
		"zone":             bad(`1.2.3.4`, `fe80::1%en0`),
		"port":             bad(`"port":1`, `"port":65536`),
		"proto":            bad(`tcp`, `icmp`),
		"direction":        bad(`"out"`, `"both"`),
		"team":             bad(`"port"`, `"team":"abc","port"`),
		"bundle id":        bad(`"port"`, `"bundle_id":"a b","port"`),
		"by":               bad(`"port"`, `"by":"x","port"`),
		"control in name":  bad(`"n"`, `"a\u0007"`),
		"direction mark":   bad(`"n"`, `"a\u202e"`),
		"control in host":  bad(`"port"`, `"host":"a\n","port"`),
		"deep":             bad(`"n"`, `[["n"]]`),
	}
	for name, raw := range cases {
		if _, e := decodeFilter([]byte(raw)); e == nil {
			t.Errorf("%s was taken", name)
		}
	}
}

// Each side decodes its own messages only.
func TestFilterOpsExistNowhereElse(t *testing.T) {
	for _, raw := range []string{filterHelloRaw, `{"op":"filter_state","state":"on","rules":1}`} {
		if _, e := decodeMonitor([]byte(raw)); e == nil {
			t.Errorf("the monitor takes %s", raw)
		}
		if _, e := Decode([]byte(raw)); e == nil {
			t.Errorf("the app takes %s", raw)
		}
	}
	for _, raw := range []string{monHello, `{"op":"hello"}`, `{"op":"exit"}`, `{"op":"fw_list"}`} {
		if _, e := decodeFilter([]byte(raw)); e == nil {
			t.Errorf("the filter takes %s", raw)
		}
	}
}

func TestFilterAskIsNotTaken(t *testing.T) {
	h := newFilterHub(t)
	p := greeted(t, h)
	p.say(t, `{"op":"filter_ask","question":1,"name":"n","address":"::1","port":1,"direction":"out","can_always":true}`)
	if m := p.line.take(t, 1); m[0]["type"] != "error" {
		t.Errorf("%v", m)
	}
	p.say(t, `{"op":"filter_ask_end","question":1}`)
	p.line.take(t, 0)
}

func TestFilterRecordsOnce(t *testing.T) {
	sink := &fakeSink{}
	h := newFilterHub(t, func(c *FilterConfig) { c.Sink = sink })
	p := greeted(t, h)
	raw := `{"op":"filter_records","batch":4,"records":[],"dropped":3}`
	for range 2 {
		p.say(t, raw)
		if m := p.line.take(t, 1); m[0]["type"] != "filter_records_ok" || m[0]["batch"] != float64(4) {
			t.Fatalf("%v", m)
		}
	}
	if len(sink.batches) != 1 || sink.dropped != 3 {
		t.Errorf("handed over %d times, dropped %d", len(sink.batches), sink.dropped)
	}
	sink.err = errors.New("full")
	next := `{"op":"filter_records","batch":5,"records":[],"dropped":0}`
	p.say(t, next)
	if m := p.line.take(t, 1); m[0]["type"] != "error" {
		t.Fatalf("%v", m)
	}
	sink.err = nil
	p.say(t, next)
	if m := p.line.take(t, 1); m[0]["type"] != "filter_records_ok" || len(sink.batches) != 2 {
		t.Errorf("after the failure: %v", m)
	}
}

func TestFilterPushOnEachChange(t *testing.T) {
	h := newFilterHub(t)
	a, b := appRule(1, firewall.KindApp, ""), appRule(2, firewall.KindIP, "1.2.3.4")
	h.Update(stateOf(true))
	p := greeted(t, h)
	generation := 1
	step := func(name string, s firewall.State, rules int) {
		t.Helper()
		h.Update(s)
		generation++
		m := p.line.take(t, 1)
		if m[0]["generation"] != float64(generation) || len(m[0]["rules"].([]any)) != rules {
			t.Errorf("%s: %v", name, m)
		}
	}
	same := func(name string, s firewall.State) {
		t.Helper()
		h.Update(s)
		if n := p.line.count(); n != 0 {
			t.Errorf("%s pushed", name)
		}
		p.line.take(t, 0)
	}
	step("add", stateOf(true, a), 1)
	step("add a second", stateOf(true, a, b), 2)
	changed := a
	changed.Action = firewall.Allow
	step("change", stateOf(true, changed, b), 2)
	off := b
	off.Off = true
	step("rule off", stateOf(true, changed, off), 1)
	step("rule on", stateOf(true, changed, b), 2)
	step("remove", stateOf(true, b), 1)
	step("firewall off", stateOf(false, b), 0)
	same("a change while off", stateOf(false, a, b))
	step("firewall on", stateOf(true, b), 1)
	noted := b
	noted.Note, noted.App = "note", &firewall.App{BundleID: b.App.BundleID, TeamID: b.App.TeamID, Name: "Other"}
	same("a note and a name", stateOf(true, noted))
	domain := appRule(3, firewall.KindDomain, "example.com")
	plain := firewall.Rule{ID: "0000000000000004", Action: firewall.Block, Kind: firewall.KindIP, Value: "9.9.9.9", Direction: firewall.Out}
	same("rules the filter does not hold", stateOf(true, b, domain, plain))
}

func TestFilterPartsInOrder(t *testing.T) {
	h := newFilterHub(t)
	var rules []firewall.Rule
	for i := range 2000 {
		rules = append(rules, appRule(i, firewall.KindApp, ""))
	}
	h.Update(stateOf(true, rules...))
	if len(h.parts) < 2 {
		t.Fatalf("%d parts", len(h.parts))
	}
	p := connectFilter(t, h)
	p.say(t, filterHelloRaw)
	m := p.line.take(t, 1+len(h.parts))[1:]
	seen := 0
	for i, part := range m {
		if part["part"] != float64(i) || part["last"] != (i == len(m)-1) || part["generation"] != float64(1) {
			t.Errorf("part %d: %v %v", i, part["part"], part["last"])
		}
		for _, r := range part["rules"].([]any) {
			if r.(map[string]any)["id"] != rules[seen].ID {
				t.Fatalf("rule %d out of order", seen)
			}
			seen++
		}
		if len(h.parts[i]) > MaxMessage {
			t.Errorf("part %d has %d bytes", i, len(h.parts[i]))
		}
	}
	if seen != len(rules) {
		t.Errorf("%d rules", seen)
	}
}

func TestFilterTooLargeTableIsNotSent(t *testing.T) {
	var logged []string
	h := newFilterHub(t, func(c *FilterConfig) { c.Log = func(s string) { logged = append(logged, s) } })
	h.Update(stateOf(true))
	p := greeted(t, h)
	p.state(t, "on", 1)
	var rules []firewall.Rule
	for i := range maxFilterRules + 1 {
		rules = append(rules, appRule(i, firewall.KindApp, ""))
	}
	h.Update(stateOf(true, rules...))
	p.line.take(t, 0)
	p.state(t, "on", 1)
	p.line.take(t, 0)
	if s := h.Status(); s.State != FilterNoRules || s.Current || len(logged) != 1 {
		t.Errorf("%+v %v", s, logged)
	}
	if _, err := filterParts(1, false, false, slices.Repeat([][]byte{[]byte(`"` + strings.Repeat("a", 1000) + `"`)}, 5000)); err == nil {
		t.Error("over 4 MiB was split and not refused")
	}
}

func TestFilterResendIsBounded(t *testing.T) {
	clock := time.Unix(100, 0)
	var logged []string
	var waits []time.Duration
	var later []func()
	h := newFilterHub(t, func(c *FilterConfig) {
		c.Now = func() time.Time { return clock }
		c.Log = func(s string) { logged = append(logged, s) }
		c.After = func(d time.Duration, f func()) { waits, later = append(waits, d), append(later, f) }
	})
	h.Update(stateOf(true))
	p := greeted(t, h)
	p.state(t, "on", 9)
	p.line.take(t, 1)
	clock = clock.Add(4 * time.Second)
	// Too early: put off once, not dropped.
	p.state(t, "on", 9)
	p.state(t, "on", 9)
	p.line.take(t, 0)
	if len(waits) != 1 || waits[0] != time.Second {
		t.Fatalf("put off: %v", waits)
	}
	clock = clock.Add(time.Second)
	later[0]()
	p.line.take(t, 1)
	clock = clock.Add(5 * time.Second)
	p.state(t, "on", 9)
	p.line.take(t, 1)
	for range 20 {
		clock = clock.Add(time.Minute)
		p.state(t, "on", 9)
	}
	p.line.take(t, 0)
	if len(logged) != 1 {
		t.Errorf("logged %q", logged)
	}
	// A new generation has its own count.
	h.Update(stateOf(true, appRule(1, firewall.KindApp, "")))
	p.line.take(t, 1)
	p.state(t, "on", 1)
	p.line.take(t, 1)
}

// A resend that was put off is not sent when it is no longer asked for.
func TestFilterLateResendLooksAgain(t *testing.T) {
	for name, change := range map[string]func(*testing.T, *FilterHub, *filterPeer){
		"holds it now": func(t *testing.T, _ *FilterHub, p *filterPeer) { p.state(t, "on", 1) },
		"has a fault":  func(t *testing.T, _ *FilterHub, p *filterPeer) { p.state(t, "fault", 9) },
		"went away":    func(_ *testing.T, _ *FilterHub, p *filterPeer) { p.c.Close() },
	} {
		clock := time.Unix(100, 0)
		var later []func()
		h := newFilterHub(t, func(c *FilterConfig) {
			c.Now = func() time.Time { return clock }
			c.After = func(_ time.Duration, f func()) { later = append(later, f) }
		})
		h.Update(stateOf(true))
		p := greeted(t, h)
		p.state(t, "on", 9)
		p.line.take(t, 1)
		p.state(t, "on", 9)
		if len(later) != 1 {
			t.Fatal(name, len(later))
		}
		change(t, h, p)
		clock = clock.Add(time.Minute)
		later[0]()
		p.line.take(t, 0)
	}
}

// The transport asks for this, and hands messages over in the order they came.
func TestFilterMessagesKeepTheirOrder(t *testing.T) {
	if _, ok := any(&FilterConn{}).(inOrder); !ok {
		t.Fatal("the filter's connection is not handled in order")
	}
	var l line
	var mu sync.Mutex
	var got []int
	var wg sync.WaitGroup
	for i := range 200 {
		wait, done := l.next()
		wg.Go(func() {
			defer done()
			if wait != nil {
				<-wait
			}
			mu.Lock()
			got = append(got, i)
			mu.Unlock()
		})
	}
	wg.Wait()
	if len(got) != 200 || !slices.IsSorted(got) {
		t.Errorf("out of order: %v", got)
	}
}

func TestFilterFaultIsNotPushedAt(t *testing.T) {
	h := newFilterHub(t)
	h.Update(stateOf(true))
	p := greeted(t, h)
	p.state(t, "fault", 0)
	p.line.take(t, 0)
	if s := h.Status(); s.State != FilterFault || s.Current {
		t.Errorf("%+v", s)
	}
	h.Update(stateOf(true, appRule(1, firewall.KindApp, "")))
	p.line.take(t, 1)
}

func TestFilterStatus(t *testing.T) {
	h := newFilterHub(t)
	want := func(name, state string, connected, current bool) {
		t.Helper()
		if s := h.Status(); s != (FilterStatus{Connected: connected, State: state, Current: current}) {
			t.Errorf("%s: %+v", name, s)
		}
	}
	want("nobody", FilterOff, false, false)
	p := connectFilter(t, h)
	want("no hello", FilterOff, false, false)
	p.say(t, filterHelloRaw)
	want("no table", FilterNoRules, true, false)
	p.line.take(t, 1)
	h.Update(stateOf(true))
	p.line.take(t, 1)
	// The greeting can hold a number of an earlier helper: it claims nothing.
	p.state(t, "on", 1)
	want("greeting", FilterNoRules, true, false)
	p.state(t, "on", 1)
	want("holds them", FilterOn, true, true)
	h.Update(stateOf(true, appRule(1, firewall.KindApp, "")))
	want("old generation", FilterOn, true, false)
	p.c.Close()
	want("gone", FilterOff, false, false)
}

func TestFilterNewConnectionReplaces(t *testing.T) {
	sink := &fakeSink{}
	idle := NewIdle(nil, 0)
	h := newFilterHub(t, func(c *FilterConfig) { c.Sink, c.Idle = sink, idle })
	h.Update(stateOf(true))
	old := greeted(t, h)
	next := greeted(t, h)
	h.Update(stateOf(true, appRule(1, firewall.KindApp, "")))
	next.line.take(t, 1)
	old.line.take(t, 0)
	old.say(t, `{"op":"filter_records","batch":1,"records":[],"dropped":1}`)
	if m := old.line.take(t, 1); m[0]["code"] != CodeReplaced {
		t.Errorf("%v", m)
	}
	old.c.Close()
	old.c.Close()
	if len(sink.batches) != 0 || !h.Status().Connected || idle.Holding() != 1 {
		t.Errorf("batches %d, status %+v, holding %d", len(sink.batches), h.Status(), idle.Holding())
	}
}

func TestFilterThatNeverReadsHoldsUpNoOne(t *testing.T) {
	h := newFilterHub(t)
	h.Update(stateOf(true))
	c, err := h.Connect(Peer{Trusted: true})
	if err != nil {
		t.Fatal(err)
	}
	stuck, release := make(chan struct{}, 1), make(chan struct{})
	var mu sync.Mutex
	var after bool
	var closed bool
	event := func([]byte) {
		mu.Lock()
		after = after || closed
		mu.Unlock()
		select {
		case stuck <- struct{}{}:
		default:
		}
		<-release
	}
	c.Handle([]byte(filterHelloRaw), event)
	<-stuck
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := range 500 {
			h.Update(stateOf(true, appRule(i, firewall.KindApp, "")))
			c.Handle([]byte(`{"op":"filter_ask_end","question":1}`), event)
			c.Handle([]byte(`{}`), event)
			h.Status()
		}
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("a filter that does not read holds up the rules")
	}
	h.mu.Lock()
	waiting := len(c.queue)
	h.mu.Unlock()
	if waiting > maxFilterReplies+1 {
		t.Errorf("%d wait", waiting)
	}
	// Close waits for the push that goes on, and none starts after it.
	gone := make(chan struct{})
	go func() {
		c.Close()
		mu.Lock()
		closed = true
		mu.Unlock()
		close(gone)
	}()
	select {
	case <-gone:
		t.Fatal("Close returned while a push went on")
	case <-time.After(50 * time.Millisecond):
	}
	close(release)
	<-gone
	h.Update(stateOf(true))
	time.Sleep(20 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if after {
		t.Error("a push after Close")
	}
}

func TestFilterWordsInFwState(t *testing.T) {
	h := newFilterHub(t)
	rules := []firewall.Rule{appRule(1, firewall.KindApp, ""), appRule(2, firewall.KindCountry, "DE")}
	view := func() (map[string]any, []any) {
		t.Helper()
		s := stateOf(true, rules...)
		v := firewall.View{State: s, Status: firewall.Generate(s, firewall.Inputs{}).Status}
		var m map[string]any
		if err := json.Unmarshal(fwStateReply("1", v, h), &m); err != nil {
			t.Fatal(err)
		}
		return m["filter"].(map[string]any), m["rules"].([]any)
	}
	check := func(name, state string, enforced bool, first, second string) {
		t.Helper()
		f, r := view()
		a, b := r[0].(map[string]any), r[1].(map[string]any)
		reason := func(m map[string]any) string { s, _ := m["reason"].(string); return s }
		if f["state"] != state || a["enforced"] != enforced || b["enforced"] != false || reason(a) != first || reason(b) != second {
			t.Errorf("%s: %v %v", name, f, r)
		}
	}
	needs, cannot := firewall.ReasonNeedsFilter, "The network filter cannot do this kind of rule."
	check("off", FilterOff, false, needs, needs)
	h.Update(stateOf(true, rules...))
	p := greeted(t, h)
	check("greeting", FilterNoRules, false, needs, needs)
	p.state(t, "on", 1)
	check("current", FilterOn, true, "", cannot)
	p.state(t, "fault", 1)
	check("fault", FilterFault, false, needs, needs)
	p.state(t, "on", 1)
	// Security negative: an old generation blocks nothing that is new.
	h.Update(stateOf(true, rules[1]))
	h.Update(stateOf(true, rules...))
	// The first of the two tables may have left the queue before the second.
	waitFor(t, "the table", func() bool { return p.line.count() > 0 })
	check("old generation", FilterOn, false, needs, cannot)
	p.state(t, "on", 3)
	check("new generation", FilterOn, true, "", cannot)
	// A rule file changed beside the helper is not in the table yet.
	rules[0].Action = firewall.Allow
	check("changed, not sent", FilterOn, false, needs, cannot)

	// Without a team an allow rule counts for Apple's code only.
	for id, want := range map[string]string{"com.example.app": firewall.ReasonAllowNoTeam, "com.apple.Safari": ""} {
		rules[0].App = &firewall.App{BundleID: id, Name: "App"}
		h.Update(stateOf(true, rules...))
		waitFor(t, "the table", func() bool { return p.line.count() > 0 })
		p.line.mu.Lock()
		p.line.msgs = nil
		p.line.mu.Unlock()
		p.state(t, "on", int(h.generation))
		check(id, FilterOn, want == "", want, cannot)
	}

	var m map[string]any
	json.Unmarshal(fwStateReply("1", firewall.View{}), &m)
	if _, has := m["filter"]; has {
		t.Error("filter without a hub")
	}
}

func TestFilterTableTakesWhatCheckRuleNormalises(t *testing.T) {
	r := rand.New(rand.NewSource(7))
	pick := func(s ...string) string { return s[r.Intn(len(s))] }
	kept := 0
	for i := range 30000 {
		rule := firewall.Rule{ID: fmt.Sprintf("%016x", i), Action: firewall.Action(pick("block", "allow", "drop")),
			Kind: firewall.Kind(pick("app", "port", "ip", "range", "domain", "country")),
			Value: pick("", "tcp 25", "udp 1900-1910", "tcp 0", "1.2.3.4", "::ffff:1.2.3.4", "2001:DB8::1", "127.0.0.1",
				"10.0.0.0/8", "::ffff:10.0.0.0/104", "2001:db8::/32", "1.2.3.4/0", "example.com", "DE", "x"),
			Direction: firewall.Direction(pick("in", "out", "both", "up")),
			App:       &firewall.App{BundleID: pick("com.a", "A-b_c.1", "a b", ""), TeamID: pick("", "ABCDE12345", "abc"), Name: pick("App", "")}}
		n, err := rule.Normalized()
		b := filterRuleOf(rule)
		want := err == nil && filterDoes(n.Kind)
		if (b != nil) != want {
			t.Fatalf("%+v %+v: %s, %v", rule, rule.App, b, err)
		}
		if !want {
			continue
		}
		kept++
		var w filterRuleWire
		if err := json.Unmarshal(b, &w); err != nil || w.Value != n.Value || len(w.Value) > 64 {
			t.Fatalf("%s %v", b, err)
		}
	}
	if kept < 100 {
		t.Errorf("only %d kept", kept)
	}
}
