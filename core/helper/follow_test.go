//go:build preentest

package helper

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

type followRig struct {
	t      *testing.T
	w      *cutWorld
	m      *MonitorHub
	c      *MonitorConn
	p      *pushes
	now    time.Time
	timers []func()
	seq    int
	lines  []string
	kept   string
}

// newFollowRig is the world of the cuts with a monitor on the line.
func newFollowRig(t *testing.T, ready bool) *followRig {
	r := &followRig{t: t, w: newCutWorld(t), now: time.Unix(1000, 0), kept: t.TempDir()}
	home, _ := filepath.EvalSymlinks(r.kept)
	r.kept = home
	store, err := OpenHeldStore(home)
	if err != nil {
		t.Fatal(err)
	}
	r.m, r.c, r.p = heldHub(t, MonitorConfig{System: r.w.system(), Bundle: "/Applications/Preen.app", Saved: store,
		Now: func() time.Time { return r.now }, Later: func(_ time.Duration, f func()) { r.timers = append(r.timers, f) },
		Log: func(s string) { r.lines = append(r.lines, s) }})
	r.p.take()
	if ready {
		r.say(`{"op":"follow_ready"}`)
	}
	return r
}

func (r *followRig) say(raw string) msg {
	r.t.Helper()
	return parse(r.t, r.c.Handle([]byte(raw), r.p.event))
}

func (r *followRig) follow(uid uint32, pids ...int) (int, int) {
	held, refused, _ := r.m.follow.set(uid, 0, r.w.named(pids...))
	return held, refused
}

func (r *followRig) poll(uid uint32, after uint64) (out struct {
	Events  []followEvent
	Next    uint64
	Dropped uint64
	Monitor bool
	Since   int64
}) {
	r.t.Helper()
	if err := json.Unmarshal(r.m.follow.poll(context.Background(), "p", uid, after, 0), &out); err != nil {
		r.t.Fatal(err)
	}
	return out
}

func (r *followRig) execOf(pid int) string {
	p := r.w.procs[pid]
	q := r.w.procs[p.ppid]
	return fmt.Sprintf(`{"kind":"exec","pid":%d,"version":%d,"ppid":%d,"pversion":%d,"start":%d,"time":%d,"path":%q,"args":["a","secret-%d"],"args_cut":false}`,
		pid, p.version, p.ppid, q.version, p.start, p.start, p.exe, pid)
}

func (r *followRig) tell(events ...string) msg {
	r.t.Helper()
	r.seq++
	return r.say(fmt.Sprintf(`{"op":"agent_events","seq":%d,"dropped":0,"events":[%s]}`, r.seq, strings.Join(events, ",")))
}

func pidsOf(events []followEvent) []int {
	out := []int{}
	for _, e := range events {
		out = append(out, e.PID)
	}
	return out
}

func TestFollowTakesOnlyOwnProcesses(t *testing.T) {
	r := newFollowRig(t, true)
	stale := CutProc{PID: 200, Start: r.w.procs[200].start + 1}
	held, refused, on := r.m.follow.set(cutUID, 301, append(r.w.named(100, 500, 300, 400, cutSelf), stale))
	if held != 1 || refused != 5 || !on {
		t.Fatalf("held %d, refused %d, %v", held, refused, on)
	}
	sent := r.p.take()
	last, _ := json.Marshal(sent[len(sent)-1]["procs"])
	if want := fmt.Sprintf(`[{"pid":100,"version":%d},{"pid":101,"version":%d}]`,
		r.w.procs[100].version, r.w.procs[101].version); string(last) != want {
		t.Fatalf("the monitor was told %s", last)
	}
	// The ops of the client, for a person who is no administrator too.
	e := newEnv(t)
	e.start(func(c *Config) { c.Monitor = r.m })
	r.w.add(600, 1, 700, "/bin/agent")
	got := e.call(e.dial(700), fmt.Sprintf(`{"op":"agent_follow","procs":[{"pid":600,"start":%d},{"pid":100,"start":%d}]}`,
		r.w.procs[600].start, r.w.procs[100].start))
	if got["type"] != "agent_follow_done" || got["processes"] != 1.0 || got["refused"] != 1.0 {
		t.Fatalf("%v", got)
	}
	if got := e.call(e.dial(700), `{"op":"agent_events","after":0}`); got["type"] != "agent_events" || got["monitor"] != true {
		t.Fatalf("%v", got)
	}
	for _, raw := range []string{`{"op":"agent_events","after":0,"wait":21}`, `{"op":"agent_follow","procs":[{"pid":1,"start":0}]}`,
		`{"op":"agent_follow","procs":[],"uid":501}`,
		`{"op":"agent_follow","procs":[` + strings.Repeat(`{"pid":2,"start":1},`, 256) + `{"pid":2,"start":1}]}`} {
		wantErr(t, e.call(e.dial(700), raw), CodeBadRequest)
	}
}

func TestOtherUserHearsNothing(t *testing.T) {
	r := newFollowRig(t, true)
	r.follow(cutUID, 100)
	r.follow(cutOther, 500)
	r.w.add(110, 100, cutUID, "/bin/ls")
	r.w.add(510, 500, cutOther, "/bin/cat")
	r.tell(r.execOf(110), r.execOf(510))
	a, b := r.poll(cutUID, 0), r.poll(cutOther, 0)
	if !slices.Equal(pidsOf(a.Events), []int{110}) || !slices.Equal(pidsOf(b.Events), []int{510}) {
		t.Fatalf("one hears %v, the other %v", pidsOf(a.Events), pidsOf(b.Events))
	}
	if c := r.poll(503, 0); len(c.Events) != 0 || c.Since != 0 {
		t.Fatalf("a person with no set hears %v", c)
	}
}

func TestEventsOfStrangersAreDropped(t *testing.T) {
	r := newFollowRig(t, true)
	r.follow(cutUID, 100)
	r.w.add(210, 200, cutUID, "/bin/ls")
	// A claim of a parent that is not in the tree, and a file of a stranger.
	r.tell(r.execOf(210), `{"kind":"file","pid":200,"version":3,"time":5,"op":"create","path":"/tmp/x","count":1}`,
		`{"kind":"exit","pid":4000,"version":1,"time":5,"code":0}`)
	// With one person what fits nowhere is that person's loss.
	if got := r.poll(cutUID, 0); len(got.Events) != 0 || got.Dropped != 3 {
		t.Fatalf("%v", got)
	}
	// With two it could be either's, and neither is told.
	r.follow(cutOther, 500)
	r.tell(r.execOf(210))
	if a, b := r.poll(cutUID, 0), r.poll(cutOther, 0); a.Dropped != 3 || b.Dropped != 0 {
		t.Fatalf("%d %d", a.Dropped, b.Dropped)
	}
}

func TestAProgramUnderAnUntoldForkIsCountedAsLost(t *testing.T) {
	r := newFollowRig(t, true)
	r.follow(cutUID, 100)
	r.w.add(110, 100, cutUID, "/bin/sh")
	r.w.add(111, 110, cutUID, "/bin/date")
	exec := r.execOf(111)
	r.w.end(111)
	r.w.end(110)
	r.tell(exec)
	if got := r.poll(cutUID, 0); len(got.Events)+int(got.Dropped) != 1 {
		t.Fatalf("%+v", got)
	}
}

func TestWhatRanBeforeTheMonitorIsFollowed(t *testing.T) {
	r := newFollowRig(t, false)
	r.w.add(102, 101, cutUID, "/opt/homebrew/bin/node")
	// Another person's program below the agent is not.
	r.w.add(103, 101, cutOther, "/bin/ls")
	names := func() string {
		var pids []string
		for _, m := range r.p.take() {
			for _, p := range m["procs"].([]any) {
				pids = append(pids, fmt.Sprint(p.(map[string]any)["pid"]))
			}
		}
		return strings.Join(pids, " ")
	}
	r.follow(cutUID, 100)
	r.say(`{"op":"follow_ready"}`)
	if got := names(); got != "100 101 102" {
		t.Fatalf("after follow_ready: %q", got)
	}
	// An unchanged set reads and sends nothing.
	r.follow(cutUID, 100)
	if got := names(); got != "" {
		t.Fatalf("sent again: %q", got)
	}
	r.follow(cutUID, 100, 200)
	if got := names(); got != "100 101 102 200" {
		t.Fatalf("after a changed set: %q", got)
	}
	// What an older child starts is told, though both are gone by then.
	r.w.add(104, 102, cutUID, "/usr/bin/git")
	exec := r.execOf(104)
	r.w.end(104)
	r.w.end(102)
	r.tell(exec)
	if got := r.poll(cutUID, 0); !slices.Equal(pidsOf(got.Events), []int{104}) {
		t.Fatalf("%+v", got)
	}
}

func TestFollowReadyOffTakesItBack(t *testing.T) {
	r := newFollowRig(t, true)
	r.follow(cutUID, 100)
	r.p.take()
	if got := r.say(`{"id":"o","op":"follow_ready","on":false}`); got["type"] != "ok" {
		t.Fatalf("%v", got)
	}
	got := r.poll(cutUID, 0)
	if got.Monitor || got.Since != 0 || got.Dropped != 1 {
		t.Fatalf("%+v", got)
	}
	r.w.add(110, 100, cutUID, "/bin/ls")
	r.tell(r.execOf(110))
	r.follow(cutUID, 100, 200)
	if sent := r.p.take(); len(sent) != 0 || len(r.poll(cutUID, 0).Events) != 0 {
		t.Fatalf("still followed: %v", sent)
	}
	r.seq = 0
	r.now = r.now.Add(time.Second)
	r.say(`{"op":"follow_ready","on":true}`)
	if got := r.poll(cutUID, 0); !got.Monitor || got.Since != r.now.UnixNano() || len(r.p.take()) == 0 {
		t.Fatalf("%+v", got)
	}
	for _, raw := range []string{`{"op":"follow_ready","on":null}`, `{"op":"follow_ready","on":0}`, `{"op":"follow_ready","off":true}`} {
		if _, err := decodeMonitor([]byte(raw)); err == nil {
			t.Errorf("taken: %s", raw)
		}
	}
}

func TestAnotherUsersProgramIsNotToldAlsoWhenItEnded(t *testing.T) {
	r := newFollowRig(t, true)
	r.follow(cutUID, 100)
	r.w.add(110, 101, 0, "/usr/bin/sudo")
	r.w.add(111, 110, cutOther, "/bin/ls")
	with := func(pid int, uid uint32) string {
		return strings.TrimSuffix(r.execOf(pid), "}") + fmt.Sprintf(`,"uid":%d}`, uid)
	}
	root, other, version := with(110, 0), with(111, cutOther), r.w.procs[111].version
	r.w.end(111)
	r.tell(root, other, fmt.Sprintf(`{"kind":"exit","pid":111,"version":%d,"time":9,"code":0}`, version))
	got := r.poll(cutUID, 0)
	if !slices.Equal(pidsOf(got.Events), []int{110}) || got.Dropped != 0 {
		t.Fatalf("%+v", got)
	}
	if b, _ := json.Marshal(got.Events); strings.Contains(string(b), "uid") {
		t.Fatalf("the user is passed on: %s", b)
	}
}

func TestChildAfterItsParentEnded(t *testing.T) {
	r := newFollowRig(t, true)
	r.follow(cutUID, 100)
	r.w.add(110, 100, cutUID, "/bin/sh")
	r.w.add(111, 110, cutUID, "/bin/sleep")
	first, second := r.execOf(110), r.execOf(111)
	parent := r.w.procs[110]
	child := r.w.procs[111]
	r.w.end(111)
	r.w.end(110)
	r.tell(first, fmt.Sprintf(`{"kind":"exit","pid":110,"version":%d,"time":9,"code":3}`, parent.version), second,
		fmt.Sprintf(`{"kind":"file","pid":111,"version":%d,"time":9,"op":"delete","path":"/tmp/x","count":1}`, child.version))
	got := r.poll(cutUID, 0)
	if !slices.Equal(pidsOf(got.Events), []int{110, 110, 111, 111}) || got.Events[2].ParentStart != parent.start ||
		got.Events[1].Start != parent.start || got.Events[1].Code != 3 || got.Events[3].Start != child.start {
		t.Fatalf("%+v", got.Events)
	}
	// What was read is freed by the next poll.
	if again := r.poll(cutUID, got.Next); len(again.Events) != 0 || again.Next != got.Next {
		t.Fatalf("%+v", again)
	}
	// A child that forked without an exec and still lives is found by the system.
	r.w.add(120, 100, cutUID, "/bin/sh")
	p := r.w.procs[120]
	r.tell(fmt.Sprintf(`{"kind":"file","pid":120,"version":%d,"time":9,"op":"create","path":"/tmp/y","count":1}`, p.version))
	if got := r.poll(cutUID, got.Next); !slices.Equal(pidsOf(got.Events), []int{120}) {
		t.Fatalf("%+v", got.Events)
	}
}

func TestFollowEndsWithoutAPoll(t *testing.T) {
	idle := NewIdle(nil, time.Second)
	r := newFollowRig(t, true)
	r.m.cfg.Idle = idle
	r.follow(cutUID, 100)
	r.p.take()
	tick := func(d time.Duration) {
		r.now = r.now.Add(d)
		due := r.timers
		r.timers = nil
		for _, f := range due {
			f()
		}
	}
	tick(50 * time.Second)
	r.poll(cutUID, 0)
	tick(50 * time.Second)
	if idle.Holding() != 1 || r.poll(cutUID, 0).Since == 0 {
		t.Fatal("a set that is polled ended")
	}
	tick(61 * time.Second)
	if idle.Holding() != 0 || r.poll(cutUID, 0).Since != 0 || len(r.timers) != 0 {
		t.Fatal("the set did not end")
	}
	sent := r.p.take()
	if b, _ := json.Marshal(sent[len(sent)-1]["procs"]); string(b) != "[]" {
		t.Fatalf("the monitor still follows %s", b)
	}
	r.follow(cutUID, 100)
	r.follow(cutUID)
	if idle.Holding() != 0 {
		t.Fatal("an empty set holds the helper")
	}
}

func TestOldMonitorIsNotAsked(t *testing.T) {
	r := newFollowRig(t, false)
	_, _, on := r.m.follow.set(cutUID, 0, r.w.named(100))
	if sent := r.p.take(); on || len(sent) != 0 {
		t.Fatalf("on %v, sent %v", on, sent)
	}
	if got := r.poll(cutUID, 0); got.Monitor || got.Since != 0 {
		t.Fatalf("%+v", got)
	}
	// One that starts to follow gets the set at once, also when it is empty.
	r.say(`{"op":"follow_ready"}`)
	if sent := r.p.take(); len(sent) != 1 || sent[0]["type"] != "follow" || !r.poll(cutUID, 0).Monitor {
		t.Fatalf("%v", sent)
	}
	r.c.Close()
	if r.poll(cutUID, 0).Monitor {
		t.Fatal("a monitor that left still follows")
	}
}

func TestSequenceGapIsTold(t *testing.T) {
	r := newFollowRig(t, true)
	r.follow(cutUID, 100)
	r.tell()
	if got := r.poll(cutUID, 0); got.Dropped != 0 {
		t.Fatalf("%+v", got)
	}
	r.seq++ // one message is lost
	r.tell()
	if got := r.poll(cutUID, 0); got.Dropped != 1 {
		t.Fatalf("a gap was not told: %+v", got)
	}
	r.say(fmt.Sprintf(`{"op":"agent_events","seq":%d,"dropped":7,"events":[]}`, r.seq+1))
	if got := r.poll(cutUID, 0); got.Dropped != 8 {
		t.Fatalf("%+v", got)
	}
}

func TestLimitsAreCounted(t *testing.T) {
	r := newFollowRig(t, true)
	r.follow(cutUID, 100)
	exit := fmt.Sprintf(`{"kind":"file","pid":100,"version":%d,"time":9,"op":"modify","path":"/x","count":1}`, r.w.procs[100].version)
	batch := slices.Repeat([]string{exit}, 500)
	for range 5 {
		r.tell(batch...)
	}
	got := r.poll(cutUID, 0)
	if got.Dropped != 500 || len(got.Events) != maxFollowReply {
		t.Fatalf("dropped %d, %d events", got.Dropped, len(got.Events))
	}
	for range 30 {
		r.now = r.now.Add(time.Second)
		r.tell(batch...)
	}
	u := r.m.follow.users[cutUID]
	if len(u.queue) != maxFollowWaiting || u.dropped != 500+uint64(2000+15000-maxFollowWaiting) {
		t.Fatalf("%d wait, %d dropped", len(u.queue), u.dropped)
	}
}

var hostileEvents = []string{
	`{"op":"agent_events","seq":1,"dropped":0}`,
	`{"op":"agent_events","seq":1,"dropped":0,"events":null}`,
	`{"op":"agent_events","seq":1,"dropped":0,"events":[{"kind":"fork","pid":2,"version":1,"time":1}]}`,
	`{"op":"agent_events","seq":1,"dropped":0,"events":[{"kind":"exit","pid":1,"version":1,"time":1,"code":0}]}`,
	`{"op":"agent_events","seq":1,"dropped":0,"events":[{"kind":"exit","pid":2,"version":1,"time":1,"code":0,"uid":501}]}`,
	`{"op":"agent_events","seq":1,"dropped":0,"events":[{"kind":"exit","pid":2,"pid":3,"version":1,"time":1,"code":0}]}`,
	`{"op":"agent_events","seq":1,"dropped":0,"events":[{"kind":"file","pid":2,"version":1,"time":1,"op":"create","path":"rel","count":1}]}`,
	`{"op":"agent_events","seq":1,"dropped":0,"events":[{"kind":"file","pid":2,"version":1,"time":1,"op":"create","path":"/a/../b","count":1}]}`,
	`{"op":"agent_events","seq":1,"dropped":0,"events":[{"kind":"file","pid":2,"version":1,"time":1,"op":"open","path":"/a","count":1}]}`,
	`{"op":"agent_events","seq":1,"dropped":0,"events":[{"kind":"exec","pid":2,"version":1,"ppid":1,"pversion":1,"start":1,"time":1,"path":"/a","args":["\u0000"],"args_cut":false}]}`,
	`{"op":"agent_events","seq":1,"dropped":0,"events":[{"kind":"exec","pid":2,"version":1,"ppid":1,"pversion":1,"start":1,"time":1,"path":"/a","args":[` +
		strings.Repeat(`"a",`, 64) + `"a"],"args_cut":false}]}`,
}

func TestHostileMonitorMessages(t *testing.T) {
	for _, raw := range hostileEvents {
		r := newFollowRig(t, true)
		r.follow(cutUID, 100)
		if got := r.say(raw); got["code"] != CodeBadRequest {
			t.Errorf("%.120s: %v", raw, got)
		}
		// Following ends for that connection, also when it says it is ready again.
		r.say(`{"op":"follow_ready"}`)
		if got := r.poll(cutUID, 0); got.Monitor || len(got.Events) != 0 {
			t.Errorf("%.120s: still followed", raw)
		}
	}
}

// A monitor that told something wrong of the programs is not followed any more,
// and its connection goes on checking the programs that start.
func TestBadEventsKeepTheProgramCheck(t *testing.T) {
	r := newFollowRig(t, true)
	r.follow(cutUID, 100)
	if got := r.say(hostileEvents[2]); got["code"] != CodeBadRequest {
		t.Fatalf("%v", got)
	}
	got := r.say(`{"id":"c1","op":"monitor_check","path":"/bin/ls","dev":1,"ino":2,"size":3,"ctime_sec":4,"ctime_nsec":5}`)
	if got["type"] != "monitor_verdict" || got["id"] != "c1" || r.poll(cutUID, 0).Monitor {
		t.Fatalf("%v", got)
	}
}

func FuzzMonitorFollow(f *testing.F) {
	for _, s := range hostileEvents {
		f.Add([]byte(s))
	}
	f.Add([]byte(`{"op":"follow_ready"}`))
	f.Add([]byte(`{"op":"agent_events","seq":1,"dropped":0,"events":[{"kind":"exit","pid":2,"version":1,"time":1,"code":0}]}`))
	f.Fuzz(func(t *testing.T, raw []byte) {
		r, err := decodeMonitor(raw)
		if err != nil {
			if err.Code != CodeBadRequest || err.Message == "" {
				t.Fatalf("an error %q %q", err.Code, err.Message)
			}
			return
		}
		for _, e := range r.events {
			if e.PID <= 1 || len(e.Args) > maxFollowArgs || e.Path != "" && !followPath(e.Path) || len(r.events) > maxFollowBatch {
				t.Fatalf("over a limit: %+v", e)
			}
		}
	})
}

func TestNothingOnDiskOrInTheLogOfRoot(t *testing.T) {
	r := newFollowRig(t, true)
	r.follow(cutUID, 100)
	r.w.add(110, 100, cutUID, "/bin/secret-tool")
	r.tell(r.execOf(110))
	r.say(hostileEvents[3])
	r.m.Close()
	if s := strings.Join(r.lines, "\n"); strings.Contains(s, "secret") {
		t.Fatalf("in the log: %s", s)
	}
	filepath.WalkDir(r.kept, func(p string, d os.DirEntry, err error) error {
		if b, err := os.ReadFile(p); err == nil && strings.Contains(string(b), "secret") {
			t.Errorf("on disk: %s", p)
		}
		return nil
	})
}

// The files testdata/follow_*.jsonl tie both sides of the monitor's wire: this
// test makes the helper's file and reads the monitor's, and the tests of the
// monitor do the reverse.
func TestFollowSharedMessages(t *testing.T) {
	b, err := os.ReadFile("testdata/follow_from_monitor.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
	if len(lines) != 3 {
		t.Fatalf("%d lines", len(lines))
	}
	r := newFollowRig(t, false)
	var got []string
	say := func(line string) {
		reply := r.c.Handle([]byte(line), r.p.event)
		for _, push := range r.p.raw {
			got = append(got, string(push))
		}
		r.p.take()
		got = append(got, string(reply))
	}
	say(lines[0])
	// The shell of the shared lines has ended: the file of the helper names the
	// root alone.
	r.w.end(101)
	r.follow(cutUID, 100)
	for _, push := range r.p.raw {
		got = append(got, string(push))
	}
	r.p.take()
	say(lines[1])
	say(lines[2])
	want, err := os.ReadFile("testdata/follow_from_helper.jsonl")
	if err != nil || strings.Join(got, "\n")+"\n" != string(want) {
		t.Errorf("%v\n%s", err, strings.Join(got, "\n"))
	}
	heard := r.poll(cutUID, 0)
	if len(heard.Events) != 6 || heard.Events[3].To != "/Users/u/project/b" || heard.Dropped != 4 {
		t.Fatalf("%+v", heard)
	}
}
