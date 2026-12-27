//go:build preentest

package helper

import (
	"context"
	"fmt"
	"net/netip"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/firewall"
)

// fwClock is the firewall package's clock for a test: the time is set by
// the test, and a timer only records what it was set to, until the test
// fires it.
type fwClock struct {
	now   atomic.Int64
	mu    sync.Mutex
	d     time.Duration
	f     func()
	count int
}

const clockStart = int64(1_900_000_000)

func newFwClock(t *testing.T) *fwClock {
	t.Helper()
	c := &fwClock{}
	c.now.Store(clockStart)
	t.Cleanup(firewall.SetClockForTest(c.now.Load, c.after))
	return c
}

func (c *fwClock) after(d time.Duration, f func()) *time.Timer {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.d, c.f = d, f
	c.count++
	// A real timer that never fires in a test, so that Stop works.
	return time.AfterFunc(time.Hour, func() {})
}

// last is the duration and the function of the timer set last.
func (c *fwClock) last() (time.Duration, func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.d, c.f
}

func timedReq(kind, value string, until int64) string {
	return fmt.Sprintf(`{"op":"fw_change","change":"add","rule":{"action":"allow","kind":%q,"value":%q,"direction":"both","until":%d}}`,
		kind, value, until)
}

func wantRefused(t *testing.T, m msg, words string) {
	t.Helper()
	wantErr(t, m, CodeBadRequest)
	if m["message"] != words {
		t.Fatalf("want %q, got %v", words, m)
	}
}

const timedAddr = "93.184.216.34"

func blocksOut(s *firewall.Service, a string) bool {
	_, ok := s.Blocked(netip.MustParseAddr(a), 443, "tcp", "out")
	return ok
}

// timedEnv is a helper with a real firewall that is on and blocks timedAddr.
func timedEnv(t *testing.T) (*env, *firewall.Service, *fwClock) {
	t.Helper()
	c := newFwClock(t)
	e, s, _ := listEnv(t)
	ctx := context.Background()
	if _, err := s.Enable(ctx, true); err != nil {
		t.Fatal(err)
	}
	for _, id := range firewall.ListIDs() {
		if _, err := s.SetList(ctx, id, false); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Add(ctx, firewall.Rule{Action: firewall.Block, Kind: firewall.KindIP, Value: timedAddr, Direction: firewall.Both}); err != nil {
		t.Fatal(err)
	}
	if !blocksOut(s, timedAddr) {
		t.Fatal("the block rule does not block")
	}
	return e, s, c
}

func timedRuleID(t *testing.T, s *firewall.Service) string {
	t.Helper()
	v, err := s.View()
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range v.State.Rules {
		if r.Timed() {
			return r.ID
		}
	}
	t.Fatal("no timed rule")
	return ""
}

func TestAddTimedAllowRefusesTooSoonAndTooFar(t *testing.T) {
	e, s, _ := timedEnv(t)
	c := e.dial(502)
	wantRefused(t, e.call(c, timedReq("ip", timedAddr, clockStart+59)), firewall.TextUntilSoon)
	wantRefused(t, e.call(c, timedReq("ip", timedAddr, clockStart-3600)), firewall.TextUntilSoon)
	wantRefused(t, e.call(c, timedReq("ip", timedAddr, clockStart+24*3600+1)), firewall.TextUntilFar)
	wantRefused(t, e.call(c, `{"op":"fw_change","change":"add","rule":{"action":"block","kind":"domain","value":"example.com","direction":"out","until":`+
		fmt.Sprint(clockStart+600)+`}}`), firewall.TextUntilShape)
	wantRefused(t, e.call(c, timedReq("range", "93.184.216.0/24", clockStart+600)), firewall.TextUntilShape)
	if blocksOut(s, timedAddr) == false {
		t.Fatal("a refused allow opened the address")
	}
	// The edges are taken.
	m := e.call(c, timedReq("ip", timedAddr, clockStart+60))
	wantType(t, m, "fw_state")
	m = e.call(c, timedReq("domain", "example.com", clockStart+24*3600))
	wantType(t, m, "fw_state")
	if blocksOut(s, timedAddr) {
		t.Fatal("the timed allow does not open the address")
	}
}

func TestTimerSetToEarliestUntil(t *testing.T) {
	e, s, clk := timedEnv(t)
	c := e.dial(502)
	if s.TimerAt() != 0 {
		t.Fatalf("a timer with no timed rule: %d", s.TimerAt())
	}
	wantType(t, e.call(c, timedReq("domain", "late.example", clockStart+3600)), "fw_state")
	if d, _ := clk.last(); s.TimerAt() != clockStart+3600 || d != 30*time.Second {
		t.Fatalf("one rule: %d %v", s.TimerAt(), d)
	}
	wantType(t, e.call(c, timedReq("ip", timedAddr, clockStart+600)), "fw_state")
	if d, _ := clk.last(); s.TimerAt() != clockStart+600 || d != 30*time.Second {
		t.Fatalf("two rules: %d %v", s.TimerAt(), d)
	}
	// Removing the earliest sets it for the next.
	id := ""
	v, _ := s.View()
	for _, r := range v.State.Rules {
		if r.Until == clockStart+600 {
			id = r.ID
		}
	}
	clk.now.Store(clockStart + 100)
	wantType(t, e.call(c, `{"op":"fw_change","change":"remove","rule_id":"`+id+`"}`), "fw_state")
	if d, _ := clk.last(); s.TimerAt() != clockStart+3600 || d != 30*time.Second {
		t.Fatalf("after the removal: %d %v", s.TimerAt(), d)
	}
	// It stops with the helper.
	s.Close()
	if s.TimerAt() != 0 {
		t.Fatalf("after Close: %d", s.TimerAt())
	}
}

func TestTimerRemovesExpiredRuleAndAppliesAgain(t *testing.T) {
	e, s, clk := timedEnv(t)
	c := e.dial(502)
	wantType(t, e.call(c, timedReq("ip", timedAddr, clockStart+120)), "fw_state")
	if blocksOut(s, timedAddr) {
		t.Fatal("the timed allow does not open the address")
	}
	_, fire := clk.last()
	clk.now.Store(clockStart + 120)
	fire()
	if !blocksOut(s, timedAddr) {
		t.Fatal("after its end the address is still open")
	}
	b, err := firewall.Load(s.Path)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range b.Rules {
		if r.Timed() {
			t.Fatalf("the rule file still holds %+v", r)
		}
	}
	if len(b.Rules) != 1 || s.TimerAt() != 0 {
		t.Fatalf("rules %+v, timer %d", b.Rules, s.TimerAt())
	}
	// The window sees it gone.
	m := e.call(c, `{"op":"fw_list"}`)
	if rs := m["rules"].([]any); len(rs) != 1 {
		t.Fatalf("%v", rs)
	}
}

func TestRestartAfterExpiryEnforcesNothingOfIt(t *testing.T) {
	_, s, clk := timedEnv(t)
	ctx := context.Background()
	if _, err := s.Add(ctx, firewall.Rule{Action: firewall.Allow, Kind: firewall.KindIP, Value: timedAddr, Direction: firewall.Both,
		Until: clockStart + 300}); err != nil {
		t.Fatal(err)
	}
	if blocksOut(s, timedAddr) {
		t.Fatal("the timed allow does not open the address")
	}
	// The helper stops before the end time and starts after it.
	s.Close()
	clk.now.Store(clockStart + 301)
	s2 := &firewall.Service{Path: s.Path, PF: s.PF, ListsDir: s.ListsDir}
	t.Cleanup(s2.Close)
	if err := s2.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if !blocksOut(s2, timedAddr) {
		t.Fatal("the expired allow is enforced after a restart")
	}
	v, err := s2.View()
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range v.State.Rules {
		if r.Timed() {
			t.Fatalf("the view holds %+v", r)
		}
	}
	if s2.TimerAt() != 0 {
		t.Fatalf("timer %d", s2.TimerAt())
	}
}

func TestRuleSetRefusedOnTimedRule(t *testing.T) {
	e, s, _ := timedEnv(t)
	c := e.dial(502)
	wantType(t, e.call(c, timedReq("ip", timedAddr, clockStart+600)), "fw_state")
	id := timedRuleID(t, s)
	for _, on := range []string{"false", "true"} {
		wantRefused(t, e.call(c, `{"op":"fw_rule_set","rule_id":"`+id+`","on":`+on+`}`), firewall.TextUntilNoOff)
	}
	if blocksOut(s, timedAddr) {
		t.Fatal("the refused change closed the address")
	}
}

func TestClientCannotBackdateOrExtend(t *testing.T) {
	e, s, _ := timedEnv(t)
	c := e.dial(502)
	wantType(t, e.call(c, timedReq("ip", timedAddr, clockStart+600)), "fw_state")
	id := timedRuleID(t, s)
	// A second add with the same id, or of the same rule with a far time.
	wantErr(t, e.call(c, fmt.Sprintf(`{"op":"fw_change","change":"add","rule":{"id":%q,"action":"allow","kind":"ip","value":%q,"direction":"both","until":%d}}`,
		id, timedAddr, clockStart+3600)), CodeBadRequest)
	wantErr(t, e.call(c, timedReq("ip", timedAddr, clockStart+3600)), CodeBadRequest)
	wantRefused(t, e.call(c, timedReq("ip", timedAddr, clockStart+30*24*3600)), firewall.TextUntilFar)
	// A replace may neither move the end time nor give one to a rule.
	for _, until := range []int64{clockStart + 3600, clockStart + 30*24*3600, clockStart - 10} {
		wantRefused(t, e.call(c, fmt.Sprintf(`{"op":"fw_change","change":"replace","rule":{"id":%q,"action":"allow","kind":"ip","value":%q,"direction":"both","until":%d}}`,
			id, timedAddr, until)), firewall.TextUntilNoEdit)
	}
	wantRefused(t, e.call(c, fmt.Sprintf(`{"op":"fw_change","change":"replace","rule":{"id":%q,"action":"allow","kind":"ip","value":%q,"direction":"both"}}`,
		id, timedAddr)), firewall.TextUntilNoEdit)
	v, _ := s.View()
	var block string
	for _, r := range v.State.Rules {
		if !r.Timed() {
			block = r.ID
		}
	}
	wantRefused(t, e.call(c, fmt.Sprintf(`{"op":"fw_change","change":"replace","rule":{"id":%q,"action":"allow","kind":"ip","value":"93.184.216.35","direction":"both","until":%d}}`,
		block, clockStart+600)), firewall.TextUntilNoEdit)
	v, _ = s.View()
	if len(v.State.Rules) != 2 || s.TimerAt() != clockStart+600 {
		t.Fatalf("rules %+v timer %d", v.State.Rules, s.TimerAt())
	}
	for _, r := range v.State.Rules {
		if r.Timed() && r.Until != clockStart+600 {
			t.Fatalf("the end time moved: %+v", r)
		}
	}
}
