//go:build preentest

package helper

import (
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/firewall"
)

const (
	screenUID = uint32(502)
	otherUID  = uint32(503)
)

// askWorld is a hub with a clock, a screen and timers that the test moves.
type askWorld struct {
	h *FilterHub

	mu      sync.Mutex
	now     time.Time
	console uint32
	timers  []askTimer
	log     []string
}

type askTimer struct {
	at time.Time
	f  func()
}

func (w *askWorld) clock() time.Time {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.now
}

func (w *askWorld) screen(uid uint32) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.console = uid
}

// pass moves the clock in steps of a second and runs what is due.
func (w *askWorld) pass(d time.Duration) {
	for d > 0 {
		step := min(d, time.Second)
		d -= step
		w.mu.Lock()
		w.now = w.now.Add(step)
		var due []func()
		kept := w.timers[:0]
		for _, t := range w.timers {
			if t.at.After(w.now) {
				kept = append(kept, t)
			} else {
				due = append(due, t.f)
			}
		}
		w.timers = kept
		w.mu.Unlock()
		for _, f := range due {
			f()
		}
	}
}

func newAskWorld(t *testing.T) *askWorld {
	t.Helper()
	w := &askWorld{now: time.Unix(1000, 0), console: screenUID}
	w.h = newFilterHub(t, func(c *FilterConfig) {
		c.Now = w.clock
		c.Console = func() (uint32, bool) {
			w.mu.Lock()
			defer w.mu.Unlock()
			return w.console, w.console != 0
		}
		c.After = func(d time.Duration, f func()) {
			w.mu.Lock()
			defer w.mu.Unlock()
			w.timers = append(w.timers, askTimer{w.now.Add(d), f})
		}
		c.Log = func(line string) {
			w.mu.Lock()
			defer w.mu.Unlock()
			w.log = append(w.log, line)
		}
	})
	return w
}

func strictState(on, strict bool, rules ...firewall.Rule) firewall.State {
	s := stateOf(on, rules...)
	s.Strict = strict
	return s
}

// strictFilter is a greeted filter under strict mode that heard that somebody
// is there.
func (w *askWorld) strictFilter(t *testing.T) *filterPeer {
	t.Helper()
	w.h.Update(strictState(true, true))
	p := greeted(t, w.h)
	w.h.Asks(screenUID)
	wantPresent(t, p, true)
	return p
}

func wantPresent(t *testing.T, p *filterPeer, want ...bool) {
	t.Helper()
	m := p.line.take(t, len(want))
	for i, v := range want {
		if m[i]["type"] != "filter_present" || m[i]["present"] != v {
			t.Fatalf("message %d is %v, want present %v", i, m[i], v)
		}
	}
}

func askRaw(n int) string {
	return fmt.Sprintf(`{"op":"filter_ask","question":%d,"name":"App","bundle_id":"com.example.app","team":"ABCDE12345","host":"example.com","address":"192.0.2.1","port":443,"direction":"out","can_always":true}`, n)
}

func (w *askWorld) asks(uid uint32) []fwAsk {
	_, a := w.h.Asks(uid)
	return a
}

func TestAskTableCarriesStrictOnlyWhileTheFirewallIsOn(t *testing.T) {
	w := newAskWorld(t)
	p := greeted(t, w.h)
	for _, c := range []struct {
		on, strict, want bool
	}{{true, true, true}, {false, true, false}, {true, true, true}, {true, false, false}} {
		before := w.h.generation
		w.h.Update(strictState(c.on, c.strict))
		if w.h.generation != before+1 {
			t.Fatalf("%+v: no new generation", c)
		}
		m := p.line.take(t, 1)[0]
		if m["strict"] != c.want || m["ask"] != false {
			t.Errorf("%+v: %v", c, m)
		}
		w.h.Update(strictState(c.on, c.strict))
		p.line.take(t, 0)
	}
}

func TestAskPresenceFollowsTheWindow(t *testing.T) {
	w := newAskWorld(t)
	w.h.Update(strictState(true, true))
	p := greeted(t, w.h)
	w.h.Asks(screenUID)
	wantPresent(t, p, true)
	// While somebody is there the filter hears it again every 5 seconds.
	for range 3 {
		for range 2 {
			w.pass(2 * time.Second)
			w.h.Asks(screenUID)
		}
		p.line.take(t, 0)
		w.pass(time.Second)
		wantPresent(t, p, true)
		w.h.Asks(screenUID)
	}
	p.line.take(t, 0)
	w.pass(2900 * time.Millisecond)
	p.line.take(t, 0)
	w.pass(100 * time.Millisecond)
	wantPresent(t, p, false)
	w.pass(10 * time.Second)
	p.line.take(t, 0)
	w.h.Asks(screenUID)
	wantPresent(t, p, true)
}

// A table built while somebody is there says so, and then nothing says it again.
func TestAskTableSaysWhetherSomebodyIsThere(t *testing.T) {
	w := newAskWorld(t)
	w.h.Asks(screenUID)
	w.h.Update(strictState(true, true))
	p := connectFilter(t, w.h)
	p.say(t, filterHelloRaw)
	m := p.line.take(t, 2)
	if m[1]["strict"] != true || m[1]["ask"] != true {
		t.Fatalf("%v", m[1])
	}
	w.h.Asks(screenUID)
	p.line.take(t, 0)
}

func TestAskOnlyThePersonAtTheScreen(t *testing.T) {
	w := newAskWorld(t)
	w.h.Update(strictState(true, true))
	p := greeted(t, w.h)
	for _, c := range []struct{ screen, uid uint32 }{{screenUID, otherUID}, {0, screenUID}, {0, 0}} {
		w.screen(c.screen)
		if strict, a := w.h.Asks(c.uid); !strict || len(a) != 0 {
			t.Errorf("%+v: %v %v", c, strict, a)
		}
		p.line.take(t, 0)
		p.say(t, askRaw(1))
		if m := p.line.take(t, 1); m[0]["type"] != "error" || m[0]["code"] != CodeBusy {
			t.Errorf("%+v: %v", c, m)
		}
	}
	w.screen(screenUID)
	w.h.Asks(screenUID)
	wantPresent(t, p, true)
	p.say(t, askRaw(1))
	p.line.take(t, 0)
	got := w.asks(screenUID)
	if len(got) != 1 || got[0].Name != "App" || !got[0].CanAlways || got[0].SecondsLeft != 60 || got[0].Port != 443 {
		t.Fatalf("%+v", got)
	}
	// Another person reads nothing and answers nothing.
	if a := w.asks(otherUID); len(a) != 0 {
		t.Errorf("another person got %+v", a)
	}
	for _, uid := range []uint32{otherUID, 0} {
		if code := w.h.Answer(uid, got[0].ID, "allow"); code != CodeNotAtScreen {
			t.Errorf("answer of %d: %q", uid, code)
		}
	}
	p.line.take(t, 0)
	if code := w.h.Answer(screenUID, got[0].ID, "block"); code != "" {
		t.Fatal(code)
	}
	if m := p.line.take(t, 1)[0]; m["type"] != "filter_answer" || m["question"] != float64(1) || m["answer"] != "block" {
		t.Errorf("%v", m)
	}
}

func TestAskThePersonAtTheScreenChanges(t *testing.T) {
	for _, step := range []string{"timer", "answer", "asks"} {
		t.Run(step, func(t *testing.T) {
			w := newAskWorld(t)
			p := w.strictFilter(t)
			p.say(t, askRaw(1))
			id := w.asks(screenUID)[0].ID
			w.screen(otherUID)
			switch step {
			case "timer":
				w.pass(time.Second)
				wantPresent(t, p, false)
				w.h.Asks(otherUID)
				wantPresent(t, p, true)
			case "answer":
				if code := w.h.Answer(screenUID, id, "allow"); code != CodeNotAtScreen {
					t.Fatal(code)
				}
				wantPresent(t, p, false)
				if code := w.h.Answer(otherUID, id, "allow"); code != CodeGone {
					t.Fatal(code)
				}
			case "asks":
				if a := w.asks(otherUID); len(a) != 0 {
					t.Fatalf("the question of another person: %+v", a)
				}
				wantPresent(t, p, false, true)
			}
			if a := w.asks(otherUID); len(a) != 0 {
				t.Errorf("%+v", a)
			}
		})
	}
}

// A "no" that waits for a slow filter is not taken back by a later "yes".
func TestAskANoIsNotSwallowed(t *testing.T) {
	c := &FilterConn{wake: make(chan struct{}, 1)}
	for _, v := range []bool{true, false, true, false, true, true} {
		c.presentLocked(v)
	}
	if len(c.queue) != 2 || c.queue[0].present || !c.queue[1].present {
		t.Fatalf("%+v", c.queue)
	}
}

func TestAskAtMost256(t *testing.T) {
	w := newAskWorld(t)
	p := w.strictFilter(t)
	for i := 1; i <= maxAsks; i++ {
		p.say(t, askRaw(i))
	}
	p.line.take(t, 0)
	p.say(t, askRaw(maxAsks+1))
	if m := p.line.take(t, 1); m[0]["code"] != CodeBusy {
		t.Errorf("%v", m)
	}
	got := w.asks(screenUID)
	if len(got) != maxAsks {
		t.Fatalf("%d open", len(got))
	}
	for i := 1; i < len(got); i++ {
		if got[i].ID <= got[i-1].ID {
			t.Fatal("not oldest first")
		}
	}
	p.say(t, `{"op":"filter_ask_end","question":1}`)
	p.say(t, askRaw(maxAsks+1))
	p.line.take(t, 0)
	if len(w.asks(screenUID)) != maxAsks {
		t.Error("no room after an end")
	}
}

func TestAskAnswerCountsOnce(t *testing.T) {
	w := newAskWorld(t)
	p := w.strictFilter(t)
	p.say(t, askRaw(7))
	id := w.asks(screenUID)[0].ID
	if code := w.h.Answer(screenUID, id+1, "allow"); code != CodeGone {
		t.Errorf("unknown id: %q", code)
	}
	p.line.take(t, 0)
	if code := w.h.Answer(screenUID, id, "allow"); code != "" {
		t.Fatal(code)
	}
	if code := w.h.Answer(screenUID, id, "block"); code != CodeGone {
		t.Errorf("twice: %q", code)
	}
	if m := p.line.take(t, 1)[0]; m["question"] != float64(7) || m["answer"] != "allow" {
		t.Errorf("%v", m)
	}
}

func TestAskEndedQuestionsAreGone(t *testing.T) {
	ends := map[string]func(t *testing.T, w *askWorld, p *filterPeer){
		"ask_end": func(t *testing.T, w *askWorld, p *filterPeer) { p.say(t, `{"op":"filter_ask_end","question":1}`) },
		"old": func(t *testing.T, w *askWorld, p *filterPeer) {
			for range 29 {
				w.pass(2 * time.Second)
				w.h.Asks(screenUID)
			}
			w.pass(time.Second)
			if a := w.asks(screenUID); len(a) != 1 || a[0].SecondsLeft != 1 {
				t.Fatalf("at 59 seconds %+v", a)
			}
			w.pass(time.Second)
		},
		"filter lost": func(t *testing.T, w *askWorld, p *filterPeer) { p.c.Close() },
		"strict off": func(t *testing.T, w *askWorld, p *filterPeer) {
			w.h.Update(strictState(true, false))
			// The table says it; no filter_present follows.
			if m := p.line.take(t, 1)[0]; m["strict"] != false || m["ask"] != false {
				t.Errorf("%v", m)
			}
		},
		"firewall off":  func(t *testing.T, w *askWorld, p *filterPeer) { w.h.Update(strictState(false, true)) },
		"presence lost": func(t *testing.T, w *askWorld, p *filterPeer) { w.pass(3 * time.Second) },
	}
	for name, end := range ends {
		t.Run(name, func(t *testing.T) {
			w := newAskWorld(t)
			p := w.strictFilter(t)
			p.say(t, askRaw(1))
			id := w.asks(screenUID)[0].ID
			end(t, w, p)
			// Answered before anything else looks.
			if code := w.h.Answer(screenUID, id, "allow"); code != CodeGone {
				t.Errorf("answer: %q", code)
			}
			if a := w.asks(screenUID); len(a) != 0 {
				t.Errorf("%+v", a)
			}
		})
	}
}

func TestAskIDsAreNewOverAReconnect(t *testing.T) {
	w := newAskWorld(t)
	first := w.strictFilter(t)
	first.say(t, askRaw(1))
	old := w.asks(screenUID)[0].ID
	for _, closed := range []bool{false, true} {
		if closed {
			first.c.Close()
		}
		second := connectFilter(t, w.h)
		if a := w.asks(screenUID); len(a) != 0 {
			t.Fatalf("a question of the filter before: %+v", a)
		}
		second.say(t, filterHelloRaw)
		m := second.line.take(t, 2)
		if m[1]["ask"] != true {
			t.Fatalf("%v", m[1])
		}
		second.say(t, askRaw(1))
		now := w.asks(screenUID)
		if len(now) != 1 || now[0].ID <= old {
			t.Fatalf("id %+v after %d", now, old)
		}
		if code := w.h.Answer(screenUID, old, "allow"); code != CodeGone {
			t.Errorf("the old id: %q", code)
		}
		second.line.take(t, 0)
		old = now[0].ID
		first = second
	}
}

func TestAskRefusedWhileStrictIsOff(t *testing.T) {
	w := newAskWorld(t)
	p := greeted(t, w.h)
	w.h.Asks(screenUID)
	p.line.take(t, 0)
	p.say(t, askRaw(1))
	if m := p.line.take(t, 1); m[0]["type"] != "error" || m[0]["code"] != CodeUnsupported {
		t.Errorf("%v", m)
	}
	if strict, a := w.h.Asks(screenUID); strict || len(a) != 0 {
		t.Errorf("%v %+v", strict, a)
	}
}

func TestAskHostileNamesAndTheLog(t *testing.T) {
	w := newAskWorld(t)
	p := w.strictFilter(t)
	for _, name := range []string{`a\u202eb`, `a\nb`, `a\u0000b`, strings.Repeat("x", 256), ""} {
		p.say(t, `{"op":"filter_ask","question":1,"name":"`+name+`","address":"","port":1,"direction":"out","can_always":false}`)
		if m := p.line.take(t, 1); m[0]["code"] != CodeBadRequest || strings.Contains(fmt.Sprint(m[0]), "xxx") {
			t.Errorf("%q: %v", name, m)
		}
	}
	// No rule can be made without a bundle id and a team, whatever the filter says.
	p.say(t, `{"op":"filter_ask","question":2,"name":"<secretname>","host":"secret.example","address":"192.0.2.9","port":1,"direction":"out","can_always":true}`)
	got := w.asks(screenUID)
	if len(got) != 1 || got[0].CanAlways {
		t.Fatalf("%+v", got)
	}
	p.say(t, `{"op":"filter_ask","question":2,"name":"<secretname>","address":"","port":1,"direction":"out","can_always":false}`)
	p.line.take(t, 1)
	w.h.Answer(screenUID, got[0].ID, "allow")
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, l := range w.log {
		if strings.Contains(l, "secret") || strings.Contains(l, "192.0.2.9") {
			t.Errorf("the log names it: %s", l)
		}
	}
}

func TestAskCloseWhilePushing(t *testing.T) {
	w := newAskWorld(t)
	w.h.Update(strictState(true, true))
	var wg sync.WaitGroup
	for range 20 {
		p := connectFilter(t, w.h)
		var gone atomic.Bool
		p.c.Handle([]byte(filterHelloRaw), func(b []byte) {
			if gone.Load() {
				t.Errorf("a message after Close returned: %s", b)
			}
			p.line.event(b)
		})
		wg.Add(3)
		go func() {
			defer wg.Done()
			for i := range 20 {
				for _, a := range w.asks(screenUID) {
					w.h.Answer(screenUID, a.ID, "allow")
				}
				p.c.Handle([]byte(askRaw(i)), p.line.event)
			}
		}()
		go func() {
			defer wg.Done()
			w.pass(5 * time.Second)
		}()
		go func() {
			defer wg.Done()
			p.c.Close()
			gone.Store(true)
		}()
		wg.Wait()
	}
}

const askAnswerRaw = `{"op":"fw_answer","question":%d,"answer":"allow"}`

func askEnv(t *testing.T) (*env, *fakeFirewall, *askWorld) {
	t.Helper()
	e, f := fwEnv(t)
	w := newAskWorld(t)
	e.cfg.Filter = w.h
	e.start()
	return e, f, w
}

func TestFwAsksAndAnswerNeedNoAdministrator(t *testing.T) {
	e, f, w := askEnv(t)
	w.screen(700)
	p := w.strictFilterOf(t, 700)
	p.say(t, askRaw(1))
	c := e.dial(700)
	m := e.call(c, `{"id":"1","op":"fw_asks"}`)
	wantType(t, m, "fw_asks")
	asks, _ := m["asks"].([]any)
	if m["strict"] != true || len(asks) != 1 {
		t.Fatalf("%v", m)
	}
	id := uint64(asks[0].(map[string]any)["id"].(float64))
	// The rest of the firewall still needs an administrator.
	wantErr(t, e.call(c, `{"op":"fw_strict","on":false}`), CodeNotAdmin)
	wantErr(t, e.call(c, `{"op":"fw_enable","on":true}`), CodeNotAdmin)
	other := e.dial(502)
	wantErr(t, e.call(other, fmt.Sprintf(askAnswerRaw, id)), CodeNotAtScreen)
	if m := e.call(other, `{"op":"fw_asks"}`); len(m["asks"].([]any)) != 0 {
		t.Errorf("%v", m)
	}
	wantType(t, e.call(c, fmt.Sprintf(askAnswerRaw, id)), "ok")
	wantErr(t, e.call(c, fmt.Sprintf(askAnswerRaw, id)), CodeGone)
	// Two apps of one person: the one that leaves takes nothing with it.
	second := e.dial(700)
	p.line.take(t, 1)
	e.call(second, `{"op":"fw_asks"}`)
	c.Close()
	e.call(second, `{"op":"fw_asks"}`)
	p.line.take(t, 0)
	if f.count() != 0 {
		t.Errorf("%v", f.calls)
	}
}

// strictFilterOf is strictFilter for the person uid.
func (w *askWorld) strictFilterOf(t *testing.T, uid uint32) *filterPeer {
	t.Helper()
	w.h.Update(strictState(true, true))
	p := greeted(t, w.h)
	w.h.Asks(uid)
	wantPresent(t, p, true)
	return p
}

func TestFwAsksRefusals(t *testing.T) {
	e, _, w := askEnv(t)
	c := e.dial(502)
	for _, raw := range []string{`{"op":"fw_asks","on":true}`, `{"op":"fw_answer","question":0,"answer":"allow"}`,
		`{"op":"fw_answer","question":1,"answer":"always"}`, `{"op":"fw_answer","question":-1,"answer":"allow"}`,
		`{"op":"fw_answer","question":null,"answer":"allow"}`, `{"op":"fw_answer","question":1}`,
		`{"op":"fw_answer","id":"1","answer":"allow"}`, `{"op":"fw_strict"}`, `{"op":"fw_strict","on":true,"list":"malware"}`} {
		wantErr(t, e.call(c, raw), CodeBadRequest)
	}
	// Below 501 there is no person.
	for _, raw := range []string{`{"op":"fw_asks"}`, fmt.Sprintf(askAnswerRaw, 1)} {
		wantErr(t, e.call(e.dial(0), raw), CodeNoPerson)
	}
	p := w.strictFilter(t)
	p.line.take(t, 0)
}

func TestFwAsksOfAnOlderBuildAndWithoutAFilter(t *testing.T) {
	e := newEnv(t)
	e.start(func(c *Config) { c.Floor = FloorState{Floor: 200, Older: true}; c.Filter = newFilterHub(t) })
	wantErr(t, e.call(e.dial(502), `{"op":"fw_asks"}`), CodeOlderThanBefore)

	n := newEnv(t)
	n.svc += ".none"
	n.start()
	wantErr(t, n.call(n.dial(502), `{"op":"fw_asks"}`), CodeUnsupported)
}

func TestFwStrictNeedsTheFilterToTurnOn(t *testing.T) {
	e, f, w := askEnv(t)
	c := e.dial(502)
	const on, off = `{"op":"fw_strict","on":true}`, `{"op":"fw_strict","on":false}`
	refused := func(why string) {
		t.Helper()
		if m := e.call(c, on); m["code"] != CodeFilterOff {
			t.Errorf("%s: %v", why, m)
		}
		wantType(t, e.call(c, off), "fw_state")
	}
	refused("no filter")
	w.h.Update(stateOf(true))
	p := greeted(t, w.h)
	refused("the filter does not hold the rules")
	p.state(t, "fault", 1)
	refused("fault")
	p.state(t, "on", int(w.h.generation))
	wantType(t, e.call(c, on), "fw_state")
	p.c.Close()
	refused("the filter left")
	var ons int
	for _, call := range f.calls {
		if call == "strict true" {
			ons++
		}
	}
	if ons != 1 {
		t.Errorf("%v", f.calls)
	}
}

func TestFwStrictOfAHelperWithoutAHub(t *testing.T) {
	e, f := fwEnv(t)
	e.start()
	wantErr(t, e.call(e.dial(502), `{"op":"fw_strict","on":true}`), CodeFilterOff)
	if f.count() != 0 {
		t.Errorf("%v", f.calls)
	}
}

func TestAskDirectionGoesToTheWindow(t *testing.T) {
	w := newAskWorld(t)
	p := w.strictFilter(t)
	p.say(t, askRaw(1))
	p.say(t, strings.Replace(askRaw(2), `"port":443,"direction":"out"`, `"port":8080,"direction":"in"`, 1))
	a := w.asks(screenUID)
	if len(a) != 2 || a[0].Direction != "out" || a[1].Direction != "in" || a[1].Port != 8080 {
		t.Fatalf("%+v", a)
	}
	for name, raw := range map[string]string{
		"missing": strings.Replace(askRaw(3), `"direction":"out",`, "", 1),
		"both":    strings.Replace(askRaw(3), `"direction":"out"`, `"direction":"both"`, 1),
		"number":  strings.Replace(askRaw(3), `"direction":"out"`, `"direction":1`, 1),
	} {
		p.say(t, raw)
		if m := p.line.take(t, 1)[0]; m["code"] != CodeBadRequest || m["question"] != float64(3) {
			t.Errorf("%s: %v", name, m)
		}
	}
	if a := w.asks(screenUID); len(a) != 2 {
		t.Errorf("%+v", a)
	}
}

// Every refusal of a question says which one, and no other error does: the
// filter keeps its records for the one and drops a batch for the other.
func TestAskARefusalNamesItsQuestion(t *testing.T) {
	w := newAskWorld(t)
	w.h.Update(strictState(true, true))
	refused := func(p *filterPeer, n int, code string) {
		t.Helper()
		p.say(t, askRaw(n))
		if m := p.line.take(t, 1)[0]; m["type"] != "error" || m["code"] != code || m["question"] != float64(n) {
			t.Errorf("%v", m)
		}
	}
	early := connectFilter(t, w.h)
	refused(early, 4, CodeBadRequest)
	p := greeted(t, w.h)
	refused(early, 5, CodeReplaced)
	refused(p, 6, CodeBusy)
	w.h.Asks(screenUID)
	wantPresent(t, p, true)
	p.say(t, askRaw(7))
	p.line.take(t, 0)
	refused(p, 7, CodeFailed)
	w.h.Update(strictState(true, false))
	p.line.take(t, 1)
	refused(p, 8, CodeUnsupported)
	p.say(t, `{"op":"filter_records","batch":1,"dropped":0,"records":[{}]}`)
	m := p.line.take(t, 1)[0]
	if _, has := m["question"]; has || m["type"] != "error" {
		t.Errorf("%v", m)
	}
}

// A helper that started again must not give a number that a filter still holds.
func TestAskAHelperThatStartsAgain(t *testing.T) {
	var seen []uint64
	for range 3 {
		h, err := NewFilterHub(FilterConfig{Team: fakeTeam, Log: func(string) {}})
		if err != nil {
			t.Fatal(err)
		}
		start := h.generation
		h.Update(stateOf(true))
		h.Update(stateOf(true, appRule(1, firewall.KindApp, "")))
		if h.generation != start+2 || h.generation >= 1<<53 {
			t.Fatalf("from %d to %d", start, h.generation)
		}
		if slices.Contains(seen, start) {
			t.Fatalf("the same start twice: %d", start)
		}
		seen = append(seen, start)
	}
}
