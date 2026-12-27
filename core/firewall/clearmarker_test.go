package firewall

import (
	"context"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func markerPath(s *Service) string { return filepath.Join(s.PF.Dir, clearFailedFile) }

// restarted is a new service on the same files, as a helper that started again.
func restarted(s *Service, r *svcRunner) *Service {
	return &Service{Path: s.Path, PF: PF{Runner: r, Dir: s.PF.Dir}}
}

// failClear makes a turn off fail at its first pfctl call.
func failClear(t *testing.T) (*Service, *svcRunner) {
	t.Helper()
	s, r := newService(t)
	saveState(t, s, State{Version: 1, Enabled: true})
	r.fail["-a -F"] = answer{stderr: "pfctl: cannot flush\n", exit: 1}
	v, err := s.Enable(context.Background(), false)
	if err != nil || v.ApplyError == "" {
		t.Fatalf("the failed Clear is not reported: %+v %v", v, err)
	}
	return s, r
}

// A Clear that failed is not forgotten when the helper restarts: the file says
// off, and the start still runs the Clear before it applies anything.
func TestFailedClearIsRetriedAtStart(t *testing.T) {
	s, r := failClear(t)
	if !s.PF.ClearPending() {
		t.Fatal("no marker after a failed Clear")
	}
	delete(r.fail, "-a -F")
	n := len(r.keys())
	s2 := restarted(s, r)
	if err := s2.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if k := r.keys()[n:]; len(k) == 0 || k[0] != "-a -F" {
		t.Fatalf("the start did not retry the Clear: %v", k)
	}
	if s2.PF.ClearPending() {
		t.Error("the marker stays after a Clear that worked")
	}
	// With the firewall on, the Clear comes before the Apply.
	s3, r3 := failClear(t)
	saveState(t, s3, State{Version: 1, Enabled: true})
	delete(r3.fail, "-a -F")
	n = len(r3.keys())
	if err := restarted(s3, r3).Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	k := r3.keys()[n:]
	if len(k) < 2 || k[0] != "-a -F" || !has(k, "-a -f") {
		t.Fatalf("calls %v", k)
	}
	if slicesIndex(k, "-a -F") > slicesIndex(k, "-a -f") {
		t.Fatalf("the Apply came before the Clear: %v", k)
	}
}

// The marker is removed only after a Clear worked, never before and never when
// the retry fails too.
func TestClearMarkerGoesOnlyAfterSuccess(t *testing.T) {
	s, r := failClear(t)
	fi, err := os.Lstat(markerPath(s))
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("marker %v %v", fi, err)
	}
	// The retry fails as well: the marker stays, and so does a start after it.
	for i := 0; i < 2; i++ {
		if err := restarted(s, r).Start(context.Background()); err == nil {
			t.Fatal("a failed retry at start is not an error")
		}
		if !s.PF.ClearPending() {
			t.Fatalf("the marker was removed by a Clear that failed (round %d)", i)
		}
	}
	// A Refresh while the file says off retries too, and fails the same way.
	s2 := restarted(s, r)
	if _, err := s2.Refresh(context.Background()); err == nil || !s.PF.ClearPending() {
		t.Fatalf("refresh: %v pending %v", err, s.PF.ClearPending())
	}
	delete(r.fail, "-a -F")
	if _, err := s2.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	if s.PF.ClearPending() {
		t.Error("the marker stays after a Clear that worked")
	}
}

// While the marker is there the state says so, in these words.
func TestStateSaysRulesCouldNotBeRemoved(t *testing.T) {
	s, r := failClear(t)
	const want = "The firewall's rules could not be removed. Preen will try again."
	if TextClearPending != want {
		t.Fatalf("words %q", TextClearPending)
	}
	for _, sv := range []*Service{s, restarted(s, r)} {
		v, err := sv.View()
		if err != nil || !strings.Contains(v.ApplyError, want) {
			t.Fatalf("view %+v %v", v, err)
		}
	}
	delete(r.fail, "-a -F")
	s2 := restarted(s, r)
	if err := s2.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	v, err := s2.View()
	if err != nil || strings.Contains(v.ApplyError, want) {
		t.Fatalf("after the Clear worked: %+v %v", v, err)
	}
}

// A timed allow ends at the first tick after the Mac woke, read from the wall
// clock: a tick before the end changes nothing, and no tick sleeps long.
func TestTimedAllowEndsAfterSleepOverTheEnd(t *testing.T) {
	now := int64(2_000_000_000)
	var d time.Duration
	var fire func()
	defer setClock(func() int64 { return now }, func(dd time.Duration, f func()) *time.Timer {
		d, fire = dd, f
		return time.NewTimer(time.Hour)
	})()
	s, r := newService(t)
	ctx := context.Background()
	if _, err := s.Enable(ctx, true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Add(ctx, Rule{Action: Block, Kind: KindIP, Value: "203.0.113.7", Direction: Both}); err != nil {
		t.Fatal(err)
	}
	until := now + 3600
	if _, err := s.Add(ctx, Rule{Action: Allow, Kind: KindIP, Value: "203.0.113.7", Direction: Both, Until: until}); err != nil {
		t.Fatal(err)
	}
	out := func() bool {
		_, ok := s.Blocked(netip.MustParseAddr("203.0.113.7"), 443, "tcp", "out")
		return ok
	}
	if out() {
		t.Fatal("the allow does not open the address")
	}
	if d > maxTick || d <= 0 {
		t.Fatalf("a tick sleeps %v; the timer must not count one long sleep", d)
	}
	// A tick before the end only sets the timer again.
	calls := len(r.keys())
	now += 10
	first := fire
	first()
	if out() || len(r.keys()) != calls || s.TimerAt() != until {
		t.Fatalf("an early tick changed something: blocked %v calls %d timer %d", out(), len(r.keys())-calls, s.TimerAt())
	}
	// The Mac sleeps over the end; the first tick after the wake removes it.
	now = until + 5000
	fire()
	if !out() {
		t.Fatal("the allow outlived its end")
	}
	if s.TimerAt() != 0 {
		t.Fatalf("timer %d", s.TimerAt())
	}
}

// An allow whose end has passed is never applied at the start.
func TestExpiredAllowIsDroppedAtStart(t *testing.T) {
	now := int64(2_000_000_000)
	defer setClock(func() int64 { return now }, nil)()
	s, r := newService(t)
	saveState(t, s, State{Version: 1, Enabled: true, Rules: []Rule{
		{ID: NewID(), Action: Block, Kind: KindIP, Value: "203.0.113.7", Direction: Both},
		{ID: NewID(), Action: Allow, Kind: KindIP, Value: "203.0.113.7", Direction: Both, Until: now + 120},
	}})
	now += 4 * 3600 // the helper was not running over the end
	if err := s.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Blocked(netip.MustParseAddr("203.0.113.7"), 443, "tcp", "out"); !ok {
		t.Fatal("the expired allow was applied at start")
	}
	b, err := os.ReadFile(filepath.Join(s.PF.Dir, TableOut+tableExt))
	if err != nil || !strings.Contains(string(b), "203.0.113.7") || strings.Contains(string(b), "!203.0.113.7") {
		t.Fatalf("table %q %v", b, err)
	}
	if len(r.keys()) == 0 || s.TimerAt() != 0 {
		t.Fatalf("calls %v timer %d", r.keys(), s.TimerAt())
	}
}

// A stored end that is negative or more than 24 hours ahead is an expired end.
// A rule with an end that is not a number is dropped alone; the rest of the
// file loads and is applied.
func TestAllowWithBadOrFarEndIsExpired(t *testing.T) {
	now := int64(2_000_000_000)
	defer setClock(func() int64 { return now }, nil)()
	dir := t.TempDir()
	path := filepath.Join(dir, "firewall.json")
	rule := func(id, until string) string {
		return `{"id":"` + id + `","action":"allow","kind":"ip","value":"203.0.113.7","direction":"both","until":` + until + `}`
	}
	cases := map[string]string{
		"negative":     rule("0000000000000001", "-5"),
		"far":          rule("0000000000000002", "2000100000"),
		"just too far": rule("0000000000000003", "2000086401"),
		"huge":         rule("0000000000000004", "9223372036854775807"),
		"ended":        rule("0000000000000005", "1999999999"),
	}
	for name, r := range cases {
		body := `{"version":1,"enabled":true,"rules":[` + r + `],"lists":{}}`
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		st, err := Load(path)
		if err != nil || len(st.Rules) != 0 {
			t.Errorf("%s: rules %+v err %v", name, st.Rules, err)
		}
	}
	// The edge that is allowed: exactly 24 hours ahead.
	body := `{"version":1,"enabled":true,"rules":[` + rule("0000000000000006", "2000086400") + `],"lists":{}}`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if st, err := Load(path); err != nil || len(st.Rules) != 1 {
		t.Errorf("24 hours ahead: %+v %v", st.Rules, err)
	}
	// An end that cannot be read: that rule alone is dropped, the other rules
	// load, and a start applies them but not the dropped one.
	other := `{"id":"0000000000000008","action":"block","kind":"ip","value":"203.0.113.9","direction":"out"}`
	body = `{"version":1,"enabled":true,"rules":[` + rule("0000000000000007", `"soon"`) + `,` + other + `],"lists":{}}`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := Load(path)
	if err != nil {
		t.Fatalf("a file with one bad end was refused: %v", err)
	}
	if len(st.Rules) != 1 || st.Rules[0].ID != "0000000000000008" {
		t.Errorf("rules after load: %+v", st.Rules)
	}
	s, r := newService(t)
	s.Path = path
	if err := s.Start(context.Background()); err != nil || len(r.keys()) == 0 {
		t.Fatalf("start %v calls %v", err, r.keys())
	}
	for _, k := range r.keys() {
		if strings.Contains(k, "203.0.113.7") {
			t.Errorf("the rule with the bad end was applied: %s", k)
		}
	}
}

func slicesIndex(keys []string, k string) int {
	for i, x := range keys {
		if x == k {
			return i
		}
	}
	return -1
}
