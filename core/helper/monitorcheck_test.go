//go:build preentest

package helper

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/datafile"
	"github.com/iRavenIO/preen/core/protect/scan"
)

const changedDir = "/Users/someone/Downloads/"

// fakeChecker answers by path. A path with a gate waits until the gate closes.
type fakeChecker struct {
	version uint64

	mu      sync.Mutex
	stale   bool
	answers map[string]scan.CheckResult
	gates   map[string]chan struct{}
	calls   []scan.CheckResult // path and identity of each call

	started chan string
}

func newFake(version uint64) *fakeChecker {
	return &fakeChecker{version: version, answers: map[string]scan.CheckResult{}, gates: map[string]chan struct{}{}, started: make(chan string, 8192)}
}

func (f *fakeChecker) Check(ctx context.Context, path string, want scan.FileID, program bool) scan.CheckResult {
	f.mu.Lock()
	gate := f.gates[path]
	res, ok := f.answers[path]
	f.calls = append(f.calls, scan.CheckResult{Path: path, ID: want})
	f.mu.Unlock()
	f.started <- path
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
		}
	}
	if !ok {
		res = scan.CheckResult{Verdict: scan.CheckClean}
	}
	return res
}

func (f *fakeChecker) RulesVersion() uint64 { return f.version }
func (f *fakeChecker) Stale() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.stale
}
func (f *fakeChecker) Teams() map[string]string    { return nil }
func (f *fakeChecker) CDHashes() map[string]string { return nil }

func (f *fakeChecker) gate(path string) func() {
	g := make(chan struct{})
	f.mu.Lock()
	f.gates[path] = g
	f.mu.Unlock()
	return sync.OnceFunc(func() { close(g) })
}

func (f *fakeChecker) answer(path string, v scan.CheckVerdict, family, why string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.answers[path] = scan.CheckResult{Verdict: v, Family: family, Why: why}
}

func (f *fakeChecker) seen() []scan.CheckResult {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]scan.CheckResult(nil), f.calls...)
}

// checkHub makes a hub with a monitor that has said hello.
func checkHub(t *testing.T, cfg MonitorConfig) (*MonitorHub, *MonitorConn) {
	t.Helper()
	cfg.Build, cfg.Team = fakeBuild, fakeTeam
	if cfg.Log == nil {
		cfg.Log = func(string) {}
	}
	m, err := NewMonitorHub(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	c := dialMonitor(t, m)
	monCall(t, c, monHello)
	return m, c
}

func loads(f FileChecker) func() (FileChecker, error) {
	return func() (FileChecker, error) { return f, nil }
}

func checkReq(path string, ino int) string {
	return fmt.Sprintf(`{"id":"c","op":"monitor_check","path":%q,"dev":1,"ino":%d,"size":10,"ctime_sec":5,"ctime_nsec":6}`, path, ino)
}

func changedReq(path string, ino int) string {
	return strings.Replace(checkReq(path, ino), "monitor_check", "monitor_changed", 1)
}

func recv[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(10 * time.Second):
		t.Fatal("nothing came")
		panic("unreachable")
	}
}

// later runs one request on its own, as the listener does.
func later(t *testing.T, c *MonitorConn, raw string) <-chan []byte {
	out := make(chan []byte, 1)
	go func() { out <- c.Handle([]byte(raw), nil) }()
	return out
}

// until waits for a state that only another goroutine can bring.
func until(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); !ok(); runtime.Gosched() {
		if time.Now().After(end) {
			t.Fatal("never: " + what)
		}
	}
}

func waitingPrograms(m *MonitorHub) int {
	m.checks.mu.Lock()
	defer m.checks.mu.Unlock()
	return len(m.checks.programs)
}

// drain sends one changed file after the rest and waits for its check.
func drain(t *testing.T, c *MonitorConn, f *fakeChecker) {
	t.Helper()
	monCall(t, c, changedReq(changedDir+"last", 999999))
	for recv(t, f.started) != changedDir+"last" {
	}
}

func TestMonitorCheckDecoder(t *testing.T) {
	_, c := checkHub(t, MonitorConfig{})
	good := map[string]string{"path": `"/a/b"`, "dev": `-1`, "ino": `18446744073709551615`, "size": `0`, "ctime_sec": `-1`, "ctime_nsec": `999999999`}
	build := func(op string, change map[string]string) string {
		parts := []string{`"op":"` + op + `"`}
		for k, v := range good {
			if n, ok := change[k]; ok {
				v = n
			}
			if v != "" {
				parts = append(parts, `"`+k+`":`+v)
			}
		}
		return "{" + strings.Join(parts, ",") + "}"
	}
	if r := monCall(t, c, build(OpMonitorCheck, nil)); r["type"] != "monitor_verdict" {
		t.Fatalf("good check: %v", r)
	}
	if r := monCall(t, c, build(OpMonitorChanged, nil)); r["type"] != "ok" {
		t.Fatalf("good changed: %v", r)
	}
	if r := monCall(t, c, `{"op":"monitor_changed","path":"/a"}`); r["type"] != "ok" {
		t.Fatalf("changed with no identity: %v", r)
	}
	long := `"/` + strings.Repeat("a", 1024) + `"`
	cases := []struct{ field, value string }{
		{"path", `"a/b"`}, {"path", `""`}, {"path", `"/a/../b"`}, {"path", `"/a/"`}, {"path", `"/a//b"`},
		{"path", `"/a\u0000b"`}, {"path", "\"/a\xff\""}, {"path", long}, {"path", `1`}, {"path", `null`},
		{"dev", `1.5`}, {"dev", `"1"`}, {"dev", `9223372036854775808`}, {"dev", `null`},
		{"ino", `-1`}, {"ino", `null`}, {"size", `-1`}, {"size", `null`},
		{"ctime_sec", `"1"`}, {"ctime_sec", `null`},
		{"ctime_nsec", `-1`}, {"ctime_nsec", `1000000000`}, {"ctime_nsec", `null`},
	}
	for f := range good {
		cases = append(cases, struct{ field, value string }{f, ""})
	}
	for _, op := range []string{OpMonitorCheck, OpMonitorChanged} {
		for _, k := range cases {
			// monitor_changed may leave the whole identity out, never a part.
			if r := monCall(t, c, build(op, map[string]string{k.field: k.value})); r["code"] != CodeBadRequest {
				t.Errorf("%s %s=%.20s: %v", op, k.field, k.value, r)
			}
		}
		if r := monCall(t, c, `{"op":"`+op+`","path":"/a","gaps":1}`); r["code"] != CodeBadRequest {
			t.Errorf("%s with another field: %v", op, r)
		}
	}
	// 1024 bytes is the longest path.
	if r := monCall(t, c, `{"op":"monitor_changed","path":"/`+strings.Repeat("a", 1023)+`"}`); r["type"] != "ok" {
		t.Errorf("1024 bytes: %v", r)
	}
}

func TestMonitorCheckNeedsHelloAndIsNotTheApps(t *testing.T) {
	called := make(chan struct{}, 1)
	m, err := NewMonitorHub(MonitorConfig{Build: fakeBuild, Team: fakeTeam, Load: func() (FileChecker, error) {
		called <- struct{}{}
		return newFake(1), nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	c := dialMonitor(t, m)
	for _, raw := range []string{checkReq("/a", 1), changedReq(changedDir+"a", 1)} {
		if r := monCall(t, c, raw); r["message"] != "monitor_hello comes first" {
			t.Errorf("%v", r)
		}
		if _, e := Decode([]byte(raw)); e == nil {
			t.Errorf("the app's decoder took %s", raw)
		}
	}
	m.checks.mu.Lock()
	started := m.checks.started
	m.checks.mu.Unlock()
	if started || len(called) != 0 {
		t.Error("the rules were loaded before hello")
	}
	monCall(t, c, monHello)
	recv(t, called)
	m.Close()
}

func TestMonitorCheckVerdictsAndMemory(t *testing.T) {
	f := newFake(0xabc)
	f.answer("/bad", scan.CheckMalware, "Evil", "")
	f.answer("/ads", scan.CheckUnwanted, "Ads", "")
	f.answer("/odd", scan.CheckUnknown, "Not shown", "cannot be read")
	m, c := checkHub(t, MonitorConfig{Load: loads(f)})
	for i, w := range []struct{ path, verdict, family string }{
		{"/fine", "clean", ""}, {"/bad", "malware", "Evil"}, {"/ads", "unwanted", "Ads"},
	} {
		want := msg{"type": "monitor_verdict", "id": "c", "verdict": w.verdict, "rules": "0000000000000abc"}
		if w.family != "" {
			want["family"] = w.family
		}
		for n := 0; n < 2; n++ {
			if r := monCall(t, c, checkReq(w.path, i+1)); fmt.Sprint(r) != fmt.Sprint(want) {
				t.Errorf("%s: %v", w.path, r)
			}
		}
	}
	if n := len(f.seen()); n != 3 {
		t.Errorf("%d checks for 3 files", n)
	}
	m.held.mu.Lock()
	if l := m.held.entries; len(l) != 2 || l[0].path != "/bad" || l[1].path != "/ads" {
		t.Errorf("%d listed", len(l))
	}
	m.held.mu.Unlock()
	for n := 1; n <= 2; n++ {
		r := monCall(t, c, checkReq("/odd", 9))
		if r["verdict"] != "unknown" || r["family"] != nil {
			t.Errorf("unknown: %v", r)
		}
		if got := len(f.seen()); got != 3+n {
			t.Errorf("unknown was remembered: %d checks", got)
		}
	}
	if s := m.Status(); s.Missed != 0 {
		t.Errorf("missed %d", s.Missed)
	}
	if seq := m.held.seqNow(); seq != 2 {
		t.Errorf("listed twice: %d changes", seq)
	}
	// Each part of the identity makes it another file.
	before := len(f.seen())
	base := checkReq("/fine", 1)
	for _, change := range [][2]string{{`"dev":1`, `"dev":2`}, {`"ino":1`, `"ino":50`}, {`"size":10`, `"size":11`},
		{`"ctime_sec":5`, `"ctime_sec":7`}, {`"ctime_nsec":6`, `"ctime_nsec":8`}} {
		monCall(t, c, strings.Replace(base, change[0], change[1], 1))
		before++
		if len(f.seen()) != before {
			t.Errorf("%s was answered from memory", change[1])
		}
	}
	// A new monitor counts from nothing.
	c2 := dialMonitor(t, m)
	monCall(t, c2, monHello)
	if s := m.Status(); s.Missed != 0 {
		t.Errorf("missed after a new monitor: %d", s.Missed)
	}
}

func TestMonitorCheckCleanChangedFileDoesNotClearAProgram(t *testing.T) {
	f := newFake(1)
	_, c := checkHub(t, MonitorConfig{Load: loads(f)})
	monCall(t, c, changedReq(changedDir+"a.zip", 4))
	drain(t, c, f)
	monCall(t, c, checkReq(changedDir+"a.zip", 4))
	n := 0
	for _, call := range f.seen() {
		if call.Path == changedDir+"a.zip" {
			n++
		}
	}
	if n != 2 {
		t.Errorf("the program was answered by the changed file's check: %d checks", n)
	}
}

func TestMonitorCheckSharedAndSlowFileDoesNotHoldPrograms(t *testing.T) {
	f := newFake(1)
	slow := f.gate(changedDir + "slow")
	held := f.gate("/held")
	m, c := checkHub(t, MonitorConfig{Load: loads(f)})
	defer slow()
	monCall(t, c, changedReq(changedDir+"slow", 1))
	recv(t, f.started)
	if r := monCall(t, c, checkReq("/quick", 2)); r["verdict"] != "clean" {
		t.Errorf("a program behind a slow file: %v", r)
	}
	recv(t, f.started)
	one := later(t, c, checkReq("/held", 3))
	recv(t, f.started)
	_, _, job := m.checks.program("/held", scan.FileID{Dev: 1, Ino: 3, Size: 10, CtimeSec: 5, CtimeNsec: 6})
	if waitingPrograms(m) != 0 {
		t.Error("the same file waits twice")
	}
	two := later(t, c, checkReq("/held", 3))
	held()
	recv(t, job.done)
	for _, ch := range []<-chan []byte{one, two} {
		if r := parse(t, recv(t, ch)); r["verdict"] != "clean" {
			t.Errorf("shared: %v", r)
		}
	}
	if n := len(f.seen()); n != 3 {
		t.Errorf("%d checks, want 3", n)
	}
}

func TestMonitorChangedQueue(t *testing.T) {
	f := newFake(1)
	open := f.gate(changedDir + "first")
	m, c := checkHub(t, MonitorConfig{Load: loads(f)})
	defer open()
	monCall(t, c, changedReq(changedDir+"first", 1))
	recv(t, f.started)
	monCall(t, c, changedReq(changedDir+"twice", 2))
	monCall(t, c, changedReq(changedDir+"twice", 3))
	for i := 1; i < maxChangedFiles; i++ {
		monCall(t, c, changedReq(fmt.Sprintf("%sf%d", changedDir, i), 100+i))
	}
	if s := m.Status(); s.Missed != 0 {
		t.Fatalf("missed %d with %d queued", s.Missed, maxChangedFiles)
	}
	monCall(t, c, changedReq(changedDir+"over", 5000))
	monCall(t, c, changedReq(changedDir+"twice", 4)) // in the queue already
	monCall(t, c, changedReq("/opt/elsewhere", 6000))
	if s := m.Status(); s.Missed != 1 {
		t.Errorf("missed %d, want 1", s.Missed)
	}
	open()
	for i := 0; i < maxChangedFiles; i++ {
		recv(t, f.started)
	}
	drain(t, c, f)
	calls := f.seen()
	if len(calls) != maxChangedFiles+2 || calls[1].Path != changedDir+"twice" || calls[1].ID.Ino != 4 {
		t.Errorf("%d checks, second %+v", len(calls), calls[1])
	}
}

func TestMonitorChangedWithoutIdentityAndWhatIsCounted(t *testing.T) {
	f := newFake(1)
	f.answer(changedDir+"moved", scan.CheckUnknown, "", "the file changed")
	f.answer(changedDir+"locked", scan.CheckUnknown, "", "cannot be read")
	open := f.gate(changedDir + "first")
	m, c := checkHub(t, MonitorConfig{Load: loads(f)})
	defer open()
	monCall(t, c, changedReq(changedDir+"first", 1))
	recv(t, f.started)
	m.checks.identity = func(p string) (scan.FileID, error) {
		if p == changedDir+"gone" {
			return scan.FileID{}, scan.ErrGone
		}
		return scan.FileID{Ino: 77}, nil
	}
	for _, n := range []string{"moved", "locked", "gone", "plain"} {
		monCall(t, c, `{"op":"monitor_changed","path":"`+changedDir+n+`"}`)
	}
	open()
	drain(t, c, f)
	if s := m.Status(); s.Missed != 2 {
		t.Errorf("missed %d, want locked and the one that keeps changing", s.Missed)
	}
	for _, call := range f.seen() {
		if call.Path == changedDir+"plain" && call.ID.Ino != 77 {
			t.Errorf("identity %+v", call.ID)
		}
	}
}

func TestMonitorProgramListIsBounded(t *testing.T) {
	f := newFake(1)
	var opens []func()
	for i := range programWorkers {
		opens = append(opens, f.gate(fmt.Sprintf("/p%d", i)))
	}
	open := func() {
		for _, o := range opens {
			o()
		}
	}
	m, c := checkHub(t, MonitorConfig{Load: loads(f)})
	defer open()
	var replies []<-chan []byte
	// Every worker is busy first, so that the rest wait.
	for i := range programWorkers {
		replies = append(replies, later(t, c, checkReq(fmt.Sprintf("/p%d", i), 1000+i)))
		recv(t, f.started)
	}
	for i := programWorkers; i < programWorkers+maxWaitingPrograms; i++ {
		replies = append(replies, later(t, c, checkReq(fmt.Sprintf("/p%d", i), 1000+i)))
	}
	until(t, "a full list", func() bool { return waitingPrograms(m) == maxWaitingPrograms })
	if r := monCall(t, c, checkReq("/over", 1)); r["verdict"] != "unknown" {
		t.Errorf("over the list: %v", r)
	}
	if s := m.Status(); s.Missed != 0 {
		t.Errorf("missed %d", s.Missed)
	}
	open()
	for _, r := range replies {
		recv(t, r)
	}
}

func TestMonitorRulesReload(t *testing.T) {
	old, next := newFake(1), newFake(2)
	old.answer("/a", scan.CheckMalware, "F", "")
	tick := make(chan time.Time)
	var mu sync.Mutex
	var loaded []error
	var logs []string
	results := []struct {
		f   *fakeChecker
		err error
	}{{nil, errors.New("no rules")}, {old, nil}, {nil, errors.New("broken")}, {nil, errors.New("broken")}, {next, nil}}
	m, c := checkHub(t, MonitorConfig{
		After: func(d time.Duration) <-chan time.Time {
			if d != 10*time.Minute {
				t.Errorf("waits %v", d)
			}
			return tick
		},
		Log: func(s string) { mu.Lock(); logs = append(logs, s); mu.Unlock() },
		Load: func() (FileChecker, error) {
			mu.Lock()
			defer mu.Unlock()
			r := results[len(loaded)]
			loaded = append(loaded, r.err)
			if r.err != nil {
				return nil, r.err
			}
			return r.f, nil
		},
	})
	count := func() (int, int) { mu.Lock(); defer mu.Unlock(); return len(loaded), len(logs) }
	// A send is taken only when the work of the one before it is done.
	ten := func() {
		tick <- time.Time{}
	}
	if r := monCall(t, c, checkReq("/a", 1)); r["verdict"] != "unknown" || r["rules"] != "0000000000000000" {
		t.Errorf("with no rules: %v", r)
	}
	if s := m.Status(); s.Missed != 0 {
		t.Errorf("missed %d", s.Missed)
	}
	ten() // loads old
	until(t, "the second load", func() bool { n, _ := count(); return n == 2 })
	until(t, "the old rules", func() bool { return monCall(t, c, checkReq("/a", 1))["verdict"] == "malware" })
	ten() // not stale: nothing is loaded
	ten()
	if n, _ := count(); n != 2 {
		t.Errorf("loaded %d times while fresh", n)
	}
	old.mu.Lock()
	old.stale = true
	old.mu.Unlock()
	ten() // the check of the last tick may not have run yet
	ten()
	ten()
	until(t, "the new rules", func() bool { n, _ := count(); return n == 5 })
	until(t, "new verdicts", func() bool {
		r := monCall(t, c, checkReq("/a", 1))
		return r["rules"] == "0000000000000002" && r["verdict"] == "clean"
	})
	if _, n := count(); n != 2 {
		t.Errorf("%d log lines, want one for each run of failures: %v", n, logs)
	}
}

func TestMonitorFailedReloadKeepsTheRules(t *testing.T) {
	f := newFake(3)
	f.stale = true
	tick := make(chan time.Time)
	calls := 0
	_, c := checkHub(t, MonitorConfig{
		After: func(time.Duration) <-chan time.Time { return tick },
		Load: func() (FileChecker, error) {
			if calls++; calls > 1 {
				return nil, errors.New("broken")
			}
			return f, nil
		},
	})
	tick <- time.Time{}
	tick <- time.Time{}
	if r := monCall(t, c, checkReq("/a", 1)); r["verdict"] != "clean" || r["rules"] != "0000000000000003" {
		t.Errorf("after a failed reload: %v", r)
	}
}

func TestMonitorVerdictsOldestOut(t *testing.T) {
	m, _ := checkHub(t, MonitorConfig{})
	k := m.checks
	k.mu.Lock()
	defer k.mu.Unlock()
	for i := 0; i <= maxVerdicts; i++ {
		k.rememberLocked(scan.CheckResult{Verdict: scan.CheckClean, ID: scan.FileID{Ino: uint64(i)}}, true)
	}
	_, first := k.verdicts[scan.FileID{Ino: 0}]
	_, second := k.verdicts[scan.FileID{Ino: 1}]
	if first || !second || len(k.verdicts) != maxVerdicts {
		t.Errorf("first %v second %v size %d", first, second, len(k.verdicts))
	}
}

func TestMonitorCheckWaiterIsFreed(t *testing.T) {
	for _, how := range []string{"close", "replace"} {
		f := newFake(1)
		var opens []func()
		for i := range programWorkers {
			opens = append(opens, f.gate(fmt.Sprintf("/held%d", i)))
		}
		open := func() {
			for _, o := range opens {
				o()
			}
		}
		m, c := checkHub(t, MonitorConfig{Load: loads(f)})
		var running []<-chan []byte
		for i := range programWorkers {
			running = append(running, later(t, c, checkReq(fmt.Sprintf("/held%d", i), 10+i)))
			recv(t, f.started)
		}
		waiting := later(t, c, checkReq("/next", 2))
		changed := changedDir + "queued"
		monCall(t, c, changedReq(changed, 3))
		recv(t, f.started) // the changed worker takes it at once
		until(t, "a waiting program", func() bool { return waitingPrograms(m) == 1 })
		if how == "close" {
			c.Close()
		} else {
			dialMonitor(t, m)
		}
		for _, ch := range append(running, waiting) {
			r := recv(t, ch)
			if how == "close" && r != nil {
				t.Errorf("close: %s", r)
			}
			if how == "replace" && parse(t, r)["code"] != CodeReplaced {
				t.Errorf("replace: %s", r)
			}
		}
		if how == "close" && waitingPrograms(m) != 0 {
			t.Error("the waiting program was not dropped")
		}
		open()
		m.Close()
	}
}

func TestMonitorCloseWaitsAndEmpties(t *testing.T) {
	f := newFake(1)
	open := f.gate(changedDir + "first")
	m, c := checkHub(t, MonitorConfig{Load: loads(f)})
	monCall(t, c, changedReq(changedDir+"first", 1))
	recv(t, f.started)
	monCall(t, c, changedReq(changedDir+"second", 2))
	c.Close()
	m.checks.mu.Lock()
	left := len(m.checks.changed) + len(m.checks.entries)
	m.checks.mu.Unlock()
	if left != 0 {
		t.Errorf("%d left in the queue with no monitor", left)
	}
	open()
	release := make(chan struct{})
	// A listing that does not return: Close must not pass it.
	g := newFake(1)
	g.answer("/bad", scan.CheckMalware, "F", "")
	in := make(chan struct{})
	m2, err := NewMonitorHub(MonitorConfig{Build: fakeBuild, Team: fakeTeam, Load: loads(g)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m2.Close)
	m2.checks.hold = func(scan.CheckResult) { close(in); <-release }
	c2 := dialMonitor(t, m2)
	monCall(t, c2, monHello)
	later(t, c2, checkReq("/bad", 1))
	recv(t, in)
	closed := make(chan struct{})
	go func() { m2.Close(); close(closed) }()
	waitFor(t, "Close to wait for the worker", func() bool {
		select {
		case <-closed:
			t.Fatal("Close did not wait for the worker")
		default:
		}
		buf := make([]byte, 1<<20)
		for _, g := range strings.Split(string(buf[:runtime.Stack(buf, true)]), "\n\n") {
			if strings.Contains(g, "sync.(*WaitGroup).Wait") && strings.Contains(g, "(*checks).close") {
				return true
			}
		}
		return false
	})
	close(release)
	recv(t, closed)
}

func TestMonitorCheckWithNoLoader(t *testing.T) {
	m, c := checkHub(t, MonitorConfig{})
	if r := monCall(t, c, checkReq("/a", 1)); r["verdict"] != "unknown" {
		t.Errorf("%v", r)
	}
	if s := m.Status(); s.Missed != 0 {
		t.Errorf("missed %d", s.Missed)
	}
}

func TestMonitorCheckWithTheRealChecker(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	bad := []byte("#!/bin/sh\necho not really harmful\n")
	pub, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	data, err := datafile.Encode(datafile.Header{Kind: datafile.MalwareKind, Version: 1, Created: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), MinPreen: "0.1.0", Count: 1},
		[]json.RawMessage{json.RawMessage(fmt.Sprintf(`{"id":"t","family":"TestFamily","severity":"malware","desc":"d","hash":"%x"}`, sha256.Sum256(bad)))}, key)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(datafile.SetForTest(pub, dir))
	for name, b := range map[string][]byte{datafile.MalwareKind + ".pdat": data, "bad": bad, "good": []byte("#!/bin/sh\ntrue\n")} {
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	_, c := checkHub(t, MonitorConfig{Load: func() (FileChecker, error) {
		k, err := scan.NewChecker("")
		if err != nil {
			return nil, err
		}
		return k, nil
	}})
	for name, want := range map[string]string{"bad": "malware", "good": "clean"} {
		p := filepath.Join(dir, name)
		id, err := scan.IdentityOf(p)
		if err != nil {
			t.Fatal(err)
		}
		r := monCall(t, c, fmt.Sprintf(`{"op":"monitor_check","path":%q,"dev":%d,"ino":%d,"size":%d,"ctime_sec":%d,"ctime_nsec":%d}`,
			p, int64(id.Dev), id.Ino, id.Size, id.CtimeSec, id.CtimeNsec))
		if r["verdict"] != want {
			t.Errorf("%s: %v", name, r)
		}
	}
}
