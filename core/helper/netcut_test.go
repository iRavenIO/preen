//go:build preentest

package helper

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/procs"
)

// The processes of these tests are invented. Nothing is started and nothing is
// signalled.
type cutProc struct {
	ppid                 int
	start                int64
	uid, version         uint32
	unique, parentUnique uint64
	exe                  string
	pgid, sid            int
}

type cutWorld struct {
	t      *testing.T
	mu     sync.Mutex
	procs  map[int]cutProc
	next   uint64
	boot   string
	reads  int
	timers []func()
	hub    *FilterHub
	filter *filterPeer
	store  *memCuts
	idle   *Idle
	lines  []string
	// base is added to the start of each new process, and now is the clock of
	// the cutter.
	base int64
	now  time.Time
}

type memCuts struct {
	b     []byte
	saves int
}

func (m *memCuts) Load() ([]byte, error) { return m.b, nil }
func (m *memCuts) Save(b []byte) error {
	m.b, m.saves = append([]byte(nil), b...), m.saves+1
	return nil
}

const (
	cutUID   = 501
	cutSelf  = 900
	cutOther = 502
)

var label = CutLabel{Agent: "claude-code", Session: "s1"}

// add puts a process under ppid into the world.
func (w *cutWorld) add(pid, ppid int, uid uint32, exe string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.next++
	// A child stays in the group and session of its parent; a program that the
	// first process started leads its own.
	pgid, sid := pid, pid
	if p, ok := w.procs[ppid]; ok && ppid > 1 {
		pgid, sid = p.pgid, p.sid
	}
	w.procs[pid] = cutProc{ppid: ppid, start: w.base + int64(w.next)*1000, uid: uid, version: uint32(w.next),
		unique: w.next, parentUnique: w.procs[ppid].unique, exe: exe, pgid: pgid, sid: sid}
}

// group moves a process to another group and session.
func (w *cutWorld) group(pid, pgid, sid int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	p := w.procs[pid]
	p.pgid, p.sid = pgid, sid
	w.procs[pid] = p
}

// end ends a process; its children get the first process as parent.
func (w *cutWorld) end(pid int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	delete(w.procs, pid)
	for n, p := range w.procs {
		if p.ppid == pid {
			p.ppid = 1
			w.procs[n] = p
		}
	}
}

func (w *cutWorld) exec(pid int, exe string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.next++
	p := w.procs[pid]
	p.version, p.exe = uint32(w.next), exe
	w.procs[pid] = p
}

func (w *cutWorld) named(pids ...int) []CutProc {
	var out []CutProc
	for _, pid := range pids {
		out = append(out, CutProc{PID: pid, Start: w.procs[pid].start})
	}
	return out
}

var errNoProc = errors.New("no such process")

func (w *cutWorld) get(pid int) (cutProc, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.reads++
	p, ok := w.procs[pid]
	if !ok {
		return p, errNoProc
	}
	return p, nil
}

func (w *cutWorld) system() CutSystem {
	return CutSystem{
		Table: func() ([]procs.Row, error) {
			w.mu.Lock()
			defer w.mu.Unlock()
			w.reads++
			var out []procs.Row
			for pid, p := range w.procs {
				out = append(out, procs.Row{PID: pid, PPID: p.ppid, Start: p.start, UID: p.uid})
			}
			return out, nil
		},
		Ident: func(pid int) (procs.Identity, error) {
			p, err := w.get(pid)
			return procs.Identity{Start: p.start, UID: p.uid, IDVersion: p.version, Unique: p.unique, ParentUnique: p.parentUnique}, err
		},
		Parent: func(pid int) (int, int64, error) {
			p, err := w.get(pid)
			return p.ppid, p.start, err
		},
		Exe: func(pid int, start int64) (string, error) {
			p, err := w.get(pid)
			return p.exe, err
		},
		Group: func(pid int) (int, int, error) {
			w.mu.Lock()
			defer w.mu.Unlock()
			p, ok := w.procs[pid]
			if !ok {
				return 0, 0, errNoProc
			}
			return p.pgid, p.sid, nil
		},
		Boot: func() (string, error) { return w.boot, nil },
		Self: cutSelf,
	}
}

// newCutWorld has an agent (100), a shell under it (101), a program of the
// person (200), Preen (300 with its engine 301), a daemon of Apple's (400) and
// one program of another person (500).
func newCutWorld(t *testing.T) *cutWorld {
	w := &cutWorld{t: t, procs: map[int]cutProc{}, boot: "boot-1", store: &memCuts{}, now: time.Unix(1000, 0)}
	w.add(100, 1, cutUID, "/opt/homebrew/bin/claude")
	w.add(101, 100, cutUID, "/bin/zsh")
	w.add(200, 1, cutUID, "/Applications/Other.app/Contents/MacOS/Other")
	w.add(300, 1, cutUID, "/Applications/Preen.app/Contents/MacOS/Preen")
	w.add(301, 300, cutUID, "/Applications/Preen.app/Contents/MacOS/preen")
	w.add(400, 1, cutUID, "/usr/libexec/trustd")
	w.add(500, 1, cutOther, "/opt/homebrew/bin/claude")
	w.add(cutSelf, 1, 0, "/Applications/Preen.app/Contents/MacOS/preen-helper")
	return w
}

// cutter starts a helper's cutter on the world, with a filter that knows cuts.
func (w *cutWorld) cutter() *Cutter {
	w.t.Helper()
	w.hub = newFilterHub(w.t, func(c *FilterConfig) { c.After = func(time.Duration, func()) {} })
	c, err := NewCutter(CutterConfig{System: w.system(), Store: w.store, Filter: w.hub, Bundle: "/Applications/Preen.app",
		Log: func(s string) { w.lines = append(w.lines, s) }, Now: func() time.Time { return w.now },
		After: func(_ time.Duration, f func()) { w.timers = append(w.timers, f) }})
	if err != nil {
		w.t.Fatal(err)
	}
	w.filter = greeted(w.t, w.hub)
	w.filter.say(w.t, `{"op":"cuts_ready"}`)
	w.filter.line.take(w.t, 1)
	return c
}

// tick runs the looks that are due.
func (w *cutWorld) tick() {
	due := w.timers
	w.timers = nil
	for _, f := range due {
		f()
	}
}

// cutPIDs is the list the filter was sent last, by process number.
func (w *cutWorld) cutPIDs() []int {
	w.hub.mu.Lock()
	defer w.hub.mu.Unlock()
	out := []int{}
	for _, p := range w.hub.cutList {
		out = append(out, p.PID)
	}
	return out
}

func (w *cutWorld) want(pids ...int) {
	w.t.Helper()
	if got := w.cutPIDs(); !slices.Equal(got, append([]int{}, pids...)) {
		w.t.Errorf("cut %v, want %v", got, pids)
	}
}

func cut(t *testing.T, c *Cutter, list []CutProc) (int, int) {
	t.Helper()
	held, refused, code := c.Cut(cutUID, 301, label, list)
	if code != "" {
		t.Fatal(code)
	}
	return held, refused
}

func TestOnlyOwnProcessesAreCut(t *testing.T) {
	w := newCutWorld(t)
	c := w.cutter()
	stale := CutProc{PID: 200, Start: w.procs[200].start + 1}
	held, refused := cut(t, c, append(w.named(100, 500), stale, CutProc{PID: 999, Start: 1}))
	if held != 2 || refused != 3 {
		t.Fatalf("held %d, refused %d", held, refused)
	}
	w.want(100, 101)
}

func TestOtherUserSeesNoCut(t *testing.T) {
	w := newCutWorld(t)
	c := w.cutter()
	cut(t, c, w.named(100))
	if _, list := c.Cuts(cutOther); len(list) != 0 {
		t.Fatalf("another user sees %v", list)
	}
	c.Uncut(cutOther, label)
	filter, list := c.Cuts(cutUID)
	if !filter || len(list) != 1 || list[0].Processes != 2 || list[0].Since != 1000 {
		t.Fatalf("%v %+v", filter, list)
	}
	c.Uncut(cutUID, label)
	w.want()
}

func TestChildrenJoinAlsoAfterTheParentEnded(t *testing.T) {
	w := newCutWorld(t)
	c := w.cutter()
	cut(t, c, w.named(100))
	// A child, and then the parent ends before the helper looked.
	w.add(102, 101, cutUID, "/usr/bin/curl")
	w.end(101)
	w.tick()
	w.want(100, 102)
	// It stays, and what it starts joins, also under another user.
	w.end(100)
	w.add(103, 102, 0, "/usr/bin/nc")
	w.tick()
	w.want(102, 103)
}

func TestExecKeepsTheCut(t *testing.T) {
	w := newCutWorld(t)
	c := w.cutter()
	cut(t, c, w.named(100))
	old := w.procs[101].version
	w.exec(101, "/usr/bin/curl")
	w.tick()
	w.want(100, 101)
	// A connection opened before the exec stays with the process.
	if !c.Check(101, old) {
		t.Error("a cut program gets out by an exec")
	}
	if !c.Check(101, w.procs[101].version) {
		t.Error("the new version is not cut")
	}
}

func TestNumberUsedAgainIsNotCut(t *testing.T) {
	w := newCutWorld(t)
	c := w.cutter()
	cut(t, c, w.named(100))
	old := w.procs[101].version
	w.end(101)
	w.add(101, 1, cutUID, "/opt/homebrew/bin/other")
	if c.Check(101, w.procs[101].version) || c.Check(101, old) {
		t.Error("the new program under the old number is cut")
	}
	w.tick()
	w.want(100)
}

func TestLabelEndsWithItsProcesses(t *testing.T) {
	w := newCutWorld(t)
	c := w.cutter()
	cut(t, c, w.named(100))
	w.end(101)
	w.end(100)
	w.tick()
	if _, list := c.Cuts(cutUID); len(list) != 0 {
		t.Fatalf("%+v", list)
	}
	w.want()
	w.tick()
	if len(w.timers) != 0 {
		t.Error("it still looks")
	}
}

func TestCutsSurviveAHelperRestart(t *testing.T) {
	w := newCutWorld(t)
	cut(t, w.cutter(), w.named(100, 200))
	w.end(200)
	w.add(200, 1, cutUID, "/opt/homebrew/bin/other")
	c := w.cutter()
	w.want(100, 101)
	if _, list := c.Cuts(cutUID); len(list) != 1 || list[0].Processes != 2 || list[0].Since != 1000 {
		t.Fatalf("%+v", list)
	}
}

func TestAnotherBootDropsAll(t *testing.T) {
	w := newCutWorld(t)
	cut(t, w.cutter(), w.named(100))
	w.boot = "boot-2"
	c := w.cutter()
	if _, list := c.Cuts(cutUID); len(list) != 0 {
		t.Fatalf("cuts of another boot: %+v", list)
	}
	w.want()
}

func TestDamagedStateFile(t *testing.T) {
	w := newCutWorld(t)
	cut(t, w.cutter(), w.named(100))
	good := string(w.store.b)
	for name, b := range map[string]string{
		"not json": "{", "trailing": good + "{}", "unknown field": strings.Replace(good, `"boot"`, `"extra":1,"boot"`, 1),
		"version": strings.Replace(good, `"version":1`, `"version":2`, 1),
		"root":    strings.Replace(good, `"uid":501`, `"uid":0`, 1),
		"pid one": strings.Replace(good, `"pid":100`, `"pid":1`, 1),
		"label":   strings.Replace(good, `"session":"s1"`, `"session":""`, 1),
	} {
		if b == good {
			t.Fatalf("%s: nothing was damaged", name)
		}
		w.store.b = []byte(b)
		if _, list := w.cutter().Cuts(cutUID); len(list) != 0 {
			t.Errorf("%s: taken in part: %+v", name, list)
		}
	}
	// The real file is for its owner alone and follows no link.
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s, err := OpenCutStore(home)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Save([]byte("x")); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(home, heldDirRel, cutFileName)
	if fi, err := os.Stat(file); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatal(fi, err)
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/dev/null", file); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Load(); err == nil {
		t.Error("a link was read")
	}
}

func TestNothingIsReadWhenNothingIsCut(t *testing.T) {
	w := newCutWorld(t)
	c := w.cutter()
	w.tick()
	c.Check(100, w.procs[100].version)
	c.Cuts(cutUID)
	if w.reads != 0 || len(w.timers) != 0 {
		t.Fatalf("%d reads, %d timers", w.reads, len(w.timers))
	}
}

func TestNoFilterRefuses(t *testing.T) {
	w := newCutWorld(t)
	c := w.cutter()
	w.filter.c.Close()
	if _, _, code := c.Cut(cutUID, 301, label, w.named(100)); code != CodeNoFilter {
		t.Fatalf("a cut with no filter: %q", code)
	}
	// One that faults does not cut either.
	p := greeted(t, w.hub)
	p.say(t, `{"op":"cuts_ready"}`)
	p.state(t, "fault", 0)
	if _, _, code := c.Cut(cutUID, 301, label, w.named(100)); code != CodeNoFilter {
		t.Fatalf("a cut with a filter at fault: %q", code)
	}
	if filter, list := c.Cuts(cutUID); filter || len(list) != 0 {
		t.Fatal(filter, list)
	}
}

func TestOldFilterIsNotSentCuts(t *testing.T) {
	w := newCutWorld(t)
	c := w.cutter()
	cut(t, c, w.named(100))
	old := greeted(t, w.hub)
	w.add(102, 100, cutUID, "/usr/bin/curl")
	w.tick()
	// No "cuts" message: take fails on any line.
	old.line.take(t, 0)
	if filter, _ := c.Cuts(cutUID); filter {
		t.Error("an old filter is said to cut")
	}
	if _, _, code := c.Cut(cutUID, 301, label, w.named(200)); code != CodeNoFilter {
		t.Errorf("code %q", code)
	}
	// One that knows cuts gets the whole list at once.
	old.say(t, `{"op":"cuts_ready"}`)
	got := old.line.take(t, 1)[0]
	if got["type"] != "cuts" || len(got["procs"].([]any)) != 3 || got["last"] != true {
		t.Errorf("%v", got)
	}
}

func TestCutListGoesInParts(t *testing.T) {
	w := newCutWorld(t)
	c := w.cutter()
	for pid := 1000; pid < 2500; pid++ {
		w.add(pid, 100, cutUID, "/opt/homebrew/bin/node")
	}
	cut(t, c, w.named(100))
	got := w.filter.line.take(t, 2)
	if got[0]["last"] != false || got[1]["last"] != true || got[0]["revision"] != got[1]["revision"] ||
		len(got[0]["procs"].([]any))+len(got[1]["procs"].([]any)) != 1502 {
		t.Errorf("%v %v", got[0]["last"], got[1]["last"])
	}
}

func TestCutCheckOfAFreshChild(t *testing.T) {
	w := newCutWorld(t)
	c := w.cutter()
	cut(t, c, w.named(100))
	w.filter.line.take(t, 1)
	// Two generations the helper has not looked at.
	w.add(102, 101, cutUID, "/bin/sh")
	w.add(103, 102, cutUID, "/usr/bin/curl")
	v := w.procs[103].version
	w.filter.say(t, fmt.Sprintf(`{"op":"cut_check","id":7,"pid":103,"version":%d}`, v))
	got := w.filter.line.take(t, 2)
	i := slices.IndexFunc(got, func(m map[string]any) bool { return m["type"] == "cut_answer" })
	if i < 0 || got[i]["cut"] != true || got[i]["id"] != float64(7) || got[i]["pid"] != float64(103) {
		t.Fatalf("%v", got)
	}
	// Another version of a cut process is that process too.
	if !c.Check(103, v+1) {
		t.Error("103 is not cut under another version")
	}
	for _, q := range [][2]int{{200, int(w.procs[200].version)}, {999, 1}, {301, int(w.procs[301].version)}} {
		if c.Check(q[0], uint32(q[1])) {
			t.Errorf("%v is cut", q)
		}
	}
}

func TestCutCheckNeverHangs(t *testing.T) {
	w := newCutWorld(t)
	c := w.cutter()
	cut(t, c, w.named(100))
	// Parents in a circle, all of the same age.
	w.procs[600] = cutProc{ppid: 601, start: 5, uid: cutUID, version: 1, unique: 600, parentUnique: 601}
	w.procs[601] = cutProc{ppid: 600, start: 5, uid: cutUID, version: 1, unique: 601, parentUnique: 600}
	done := make(chan bool)
	go func() { done <- c.Check(600, 1) }()
	select {
	case got := <-done:
		if got {
			t.Error("cut")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("no answer")
	}
}

func TestFilterMayNotAskForMoreThanTheLimit(t *testing.T) {
	w := newCutWorld(t)
	w.cutter()
	now := time.Unix(1, 0)
	w.hub.cfg.Now = func() time.Time { return now }
	ask := `{"op":"cut_check","id":1,"pid":100,"version":1}`
	w.filter.say(t, ask)
	w.filter.line.take(t, 1)
	for i := 1; i < maxCutChecks; i++ {
		w.filter.say(t, ask)
	}
	waitFor(t, "answers", func() bool { return w.filter.line.count() > 0 })
	w.filter.say(t, `{"op":"cut_check","id":99,"pid":100,"version":1}`)
	waitFor(t, "the refusal", func() bool {
		w.filter.line.mu.Lock()
		defer w.filter.line.mu.Unlock()
		return slices.ContainsFunc(w.filter.line.msgs, func(b []byte) bool {
			return strings.Contains(string(b), `"code":"busy"`) && strings.Contains(string(b), `"check":99`)
		})
	})
}

func TestClientMayNotNamePreenOrSystem(t *testing.T) {
	w := newCutWorld(t)
	c := w.cutter()
	w.add(401, 1, cutUID, "/System/Library/CoreServices/Dock.app/Contents/MacOS/Dock")
	w.procs[1] = cutProc{ppid: 0, start: 1, uid: cutUID, unique: 1}
	// 300 runs the client 301; 302 is the client's own program elsewhere.
	w.add(302, 301, cutUID, "/opt/homebrew/bin/node")
	held, refused, code := c.Cut(cutUID, 302, label,
		append(w.named(300, 301, 302, 400, 401), CutProc{PID: 1, Start: 1}, w.named(cutSelf)[0]))
	if code != "" || held != 0 || refused != 7 {
		t.Fatalf("held %d, refused %d, %q", held, refused, code)
	}
	// Under an agent a system program counts; Preen never does.
	w.add(102, 101, cutUID, "/Applications/Preen.app/Contents/MacOS/preen")
	w.add(103, 101, cutUID, "/usr/libexec/tool")
	held, refused = cut(t, c, w.named(100, 103))
	w.want(100, 101, 103)
	if held != 3 || refused != 0 {
		t.Errorf("held %d, refused %d", held, refused)
	}
}

func TestIdleWaitsForCuts(t *testing.T) {
	w := newCutWorld(t)
	c := w.cutter()
	idle := NewIdle(nil, 0)
	c.setIdle(idle)
	if idle.Holding() != 0 {
		t.Fatal("held with nothing cut")
	}
	cut(t, c, w.named(100))
	cut(t, c, w.named(100))
	if idle.Holding() != 1 {
		t.Fatalf("holding %d", idle.Holding())
	}
	c.Uncut(cutUID, label)
	if idle.Holding() != 0 {
		t.Fatalf("holding %d after uncut", idle.Holding())
	}
}

func TestNetCutOverTheWire(t *testing.T) {
	w := newCutWorld(t)
	c := w.cutter()
	e := newEnv(t)
	e.start(func(cfg *Config) { cfg.Cuts = c })
	// 700 is no administrator, and may cut their own all the same.
	w.add(700, 1, 700, "/opt/homebrew/bin/claude")
	cl := e.dial(700)
	raw := fmt.Sprintf(`{"op":"net_cut","id":"a","procs":[{"pid":700,"start":%d},{"pid":100,"start":%d}],"label":{"agent":"claude-code","session":"s1"}}`,
		w.procs[700].start, w.procs[100].start)
	m := e.call(cl, raw)
	wantType(t, m, "net_cut_done")
	w.want(700)
	wantType(t, e.call(cl, `{"op":"net_cuts"}`), "net_cuts")
	wantType(t, e.call(cl, `{"op":"net_uncut","label":{"agent":"claude-code","session":"s1"}}`), "ok")
	w.want()
}

func TestHostileCutMessages(t *testing.T) {
	ok := `{"op":"net_cut","procs":[{"pid":2,"start":1}],"label":{"agent":"a","session":"b"}}`
	if _, err := Decode([]byte(ok)); err != nil {
		t.Fatal(err.Message)
	}
	big := strings.Repeat(`{"pid":2,"start":1},`, MaxCutProcsOfRequest) + `{"pid":2,"start":1}`
	for _, raw := range []string{
		`{"op":"net_cut","procs":[],"label":{"agent":"a","session":"b"}}`,
		`{"op":"net_cut","procs":[{"pid":2,"start":1,"uid":0}],"label":{"agent":"a","session":"b"}}`,
		`{"op":"net_cut","procs":[{"pid":0,"start":1}],"label":{"agent":"a","session":"b"}}`,
		`{"op":"net_cut","procs":[{"pid":2,"pid":3,"start":1}],"label":{"agent":"a","session":"b"}}`,
		`{"op":"net_cut","procs":[{"pid":2,"start":1}],"label":{"agent":"a\n","session":"b"}}`,
		`{"op":"net_cut","procs":[{"pid":2,"start":1}],"label":{"agent":"a","session":"` + strings.Repeat("s", 201) + `"}}`,
		`{"op":"net_cut","procs":[{"pid":2,"start":1}],"label":{"agent":"a","session":"b"},"uid":501}`,
		`{"op":"net_cut","procs":[` + big + `],"label":{"agent":"a","session":"b"}}`,
		`{"op":"net_uncut"}`, `{"op":"net_uncut","label":null}`, `{"op":"net_cuts","uid":0}`,
	} {
		if _, err := Decode([]byte(raw)); err == nil {
			t.Errorf("taken: %.120s", raw)
		}
	}
	for _, raw := range []string{
		`{"op":"cut_check","id":1,"pid":2}`, `{"op":"cut_check","id":1,"pid":-2,"version":1}`,
		`{"op":"cut_check","id":1,"pid":2,"version":4294967296}`, `{"op":"cuts_ready","uid":1}`,
	} {
		if _, err := decodeFilter([]byte(raw)); err == nil {
			t.Errorf("taken: %s", raw)
		}
	}
}

// after makes the processes added from now on younger than a cut made at the
// clock of the world, which orphans must be.
func (w *cutWorld) after(d time.Duration) { w.base = w.now.Add(d).UnixNano() }

// leftBehind starts pid under parent over a process that ends at once.
func (w *cutWorld) leftBehind(pid, parent int, uid uint32) {
	w.add(pid+5000, parent, uid, "/bin/sh")
	w.add(pid, pid+5000, uid, "/usr/bin/curl")
	w.end(pid + 5000)
}

func (w *cutWorld) checks(c *Cutter, pid int) bool { return c.Check(pid, w.procs[pid].version) }

func TestAnOrphanInTheGroupOfACutProcessIsCut(t *testing.T) {
	w := newCutWorld(t)
	c := w.cutter()
	cut(t, c, w.named(100))
	w.after(time.Second)
	w.leftBehind(111, 101, cutUID)
	// One with a group of its own that stays in the session.
	w.leftBehind(112, 101, cutUID)
	w.group(112, 112, 100)
	for _, pid := range []int{111, 112} {
		if !w.checks(c, pid) {
			t.Errorf("%d is not cut", pid)
		}
	}
	w.leftBehind(113, 101, cutUID)
	w.tick()
	w.want(100, 101, 111, 112, 113)
}

func TestAnOrphanInTheGroupOfAnEndedMemberIsCut(t *testing.T) {
	w := newCutWorld(t)
	w.group(101, 101, 101)
	c := w.cutter()
	cut(t, c, w.named(100))
	w.after(0)
	w.leftBehind(111, 101, cutUID)
	w.end(101)
	w.tick()
	w.want(100, 111)
}

func TestAnOrphanOfAGroupMadeSinceTheLastLookIsCut(t *testing.T) {
	w := newCutWorld(t)
	c := w.cutter()
	cut(t, c, w.named(100))
	w.after(time.Second)
	w.add(120, 101, cutUID, "/bin/sh")
	w.group(120, 120, 120)
	if !w.checks(c, 120) {
		t.Fatal("the child is not cut")
	}
	w.leftBehind(121, 120, cutUID)
	if !w.checks(c, 121) {
		t.Error("the orphan is not cut")
	}
}

func TestAStrangersOrphanIsNotCut(t *testing.T) {
	w := newCutWorld(t)
	c := w.cutter()
	cut(t, c, w.named(100))
	w.after(time.Second)
	// The person's own work: a group of its own, and another program's group.
	w.leftBehind(121, 200, cutUID)
	w.group(121, 121, 121)
	w.leftBehind(122, 200, cutUID)
	// Another person's process in the agent's group.
	w.leftBehind(123, 500, cutOther)
	w.group(123, 100, 100)
	for _, pid := range []int{121, 122, 123} {
		if w.checks(c, pid) {
			t.Errorf("%d is cut", pid)
		}
	}
	w.tick()
	w.want(100, 101)
}

func TestAGroupSharedWithAnOutsideProcessDoesNotCut(t *testing.T) {
	w := newCutWorld(t)
	w.group(200, 100, 100)
	c := w.cutter()
	cut(t, c, w.named(100))
	w.after(time.Second)
	w.leftBehind(111, 101, cutUID)
	if w.checks(c, 111) {
		t.Error("cut by a group that holds the person's program")
	}
	w.tick()
	w.want(100, 101)
}

func TestAReusedGroupNumberDoesNotCut(t *testing.T) {
	w := newCutWorld(t)
	w.group(101, 101, 101)
	c := w.cutter()
	cut(t, c, w.named(100))
	w.end(101)
	w.tick()
	w.want(100)
	// The number is given again two seconds later.
	w.after(2 * time.Second)
	w.now = w.now.Add(2 * time.Second)
	w.leftBehind(131, 200, cutUID)
	w.group(131, 101, 101)
	if w.checks(c, 131) {
		t.Error("cut by a used number")
	}
	w.tick()
	w.want(100)
}

func TestAnOrphanUnderACutRootInTheMonitorsTreeIsCut(t *testing.T) {
	r := newFollowRig(t, true)
	w := r.w
	c := w.cutter()
	c.setFollowed(r.m.follow.rootOf)
	cut(t, c, w.named(100))
	r.follow(cutUID, 100)
	w.after(time.Second)
	for _, pid := range []int{111, 112} {
		w.add(pid+5000, 101, cutUID, "/bin/sh")
		w.add(pid, pid+5000, cutUID, "/usr/bin/curl")
		w.group(pid, pid, pid)
		r.tell(r.execOf(pid+5000), r.execOf(pid))
		w.end(pid + 5000)
	}
	if !w.checks(c, 111) {
		t.Error("check: not cut")
	}
	w.tick()
	w.want(100, 101, 111, 112)
}

func TestTheHandlerGivesTheCutterTheMonitorsTree(t *testing.T) {
	r := newFollowRig(t, true)
	c := r.w.cutter()
	newEnv(t).start(func(cfg *Config) { cfg.Cuts, cfg.Monitor = c, r.m })
	if c.followed == nil {
		t.Fatal("the cutter does not see the tree")
	}
}

func TestACheckWritesNothingAndTheNextTickSaves(t *testing.T) {
	w := newCutWorld(t)
	c := w.cutter()
	cut(t, c, w.named(100))
	saves := w.store.saves
	w.add(102, 101, cutUID, "/usr/bin/curl")
	if !w.checks(c, 102) || w.store.saves != saves {
		t.Fatalf("%d saves, %d before", w.store.saves, saves)
	}
	w.want(100, 101, 102)
	w.tick()
	if w.store.saves != saves+1 {
		t.Fatalf("%d saves", w.store.saves)
	}
}

func TestARefusedCutTakesNothing(t *testing.T) {
	w := newCutWorld(t)
	c := w.cutter()
	for pid := 1000; pid < 1000+maxCutProcsOfLabel-3; pid++ {
		w.add(pid, 100, cutUID, "/opt/homebrew/bin/node")
	}
	cut(t, c, w.named(100))
	before := w.cutPIDs()
	for pid := 700; pid < 703; pid++ {
		w.add(pid, 1, cutUID, "/opt/homebrew/bin/node")
	}
	held, _, code := c.Cut(cutUID, 301, label, w.named(700, 701, 702))
	if code != CodeTooLarge || held != maxCutProcsOfLabel-1 || !slices.Equal(w.cutPIDs(), before) ||
		len(c.cuts[cutKey{cutUID, label}].members) != len(before) {
		t.Fatalf("%q, held %d, %d listed before, %d after", code, held, len(before), len(w.cutPIDs()))
	}
}

func TestTheLimitsOfOneUserLeaveRoomForAnother(t *testing.T) {
	w := newCutWorld(t)
	c := w.cutter()
	for i := range maxCutLabels {
		w.add(1000+i, 1, cutUID, "/opt/homebrew/bin/node")
		if _, _, code := c.Cut(cutUID, 301, CutLabel{"a", fmt.Sprint(i)}, w.named(1000+i)); code != "" {
			t.Fatal(i, code)
		}
	}
	if _, _, code := c.Cut(cutUID, 301, label, w.named(200)); code != CodeTooLarge {
		t.Errorf("label %d: %q", maxCutLabels+1, code)
	}
	// The other person has all of their own labels.
	if held, _, code := c.Cut(cutOther, 0, label, w.named(500)); code != "" || held != 1 {
		t.Errorf("%d %q", held, code)
	}
	// Processes: full labels up to what a user may have.
	for i := range maxCutProcsOfUser / maxCutProcsOfLabel {
		root := 10000 + i*maxCutProcsOfLabel
		for pid := root; pid < root+maxCutProcsOfLabel; pid++ {
			w.add(pid, 1, cutUID, "/opt/homebrew/bin/node")
			p := w.procs[pid]
			if pid != root {
				p.ppid, p.parentUnique = root, w.procs[root].unique
				w.procs[pid] = p
			}
		}
		c.Uncut(cutUID, CutLabel{"a", fmt.Sprint(i)})
		c.Cut(cutUID, 301, CutLabel{"a", fmt.Sprint(i)}, w.named(root))
	}
	all := 0
	for k, set := range c.cuts {
		if k.uid == cutUID {
			all += len(set.members)
		}
	}
	if all != maxCutProcsOfUser {
		t.Errorf("%d processes of one user", all)
	}
	if _, err := parseCuts(w.store.b); err != nil {
		t.Error(err)
	}
}

func TestAChildOfAnEndedMemberIsCutAfterARestart(t *testing.T) {
	w := newCutWorld(t)
	cut(t, w.cutter(), w.named(100))
	w.add(110, 101, cutUID, "/opt/homebrew/bin/node")
	w.end(101)
	w.end(100)
	w.cutter()
	w.want(110)
}

func TestTheWalkUpStopsAtPreensOwnProcess(t *testing.T) {
	w := newCutWorld(t)
	c := w.cutter()
	cut(t, c, w.named(100))
	w.add(130, 101, cutUID, "/Applications/Preen.app/Contents/MacOS/Preen")
	w.add(131, 130, cutUID, "/usr/bin/curl")
	if w.checks(c, 131) {
		t.Error("a program that Preen started is cut")
	}
	w.tick()
	w.want(100, 101)
}

func TestACutCheckDoesNotWaitBehindRecords(t *testing.T) {
	var l line
	conn := &FilterConn{}
	records := []byte(`{"op":"filter_records","batch":1,"dropped":0,"records":[]}`)
	check := []byte(`{"op":"cut_check","id":1,"pid":100,"version":1}`)
	if _, err := decodeFilter(records); err != nil {
		t.Fatal(err.Message)
	}
	first, _ := turn(&l, conn, records)
	second, done := turn(&l, conn, records)
	jumped, _ := turn(&l, conn, check)
	third, _ := turn(&l, conn, records)
	if first != nil || second == nil || jumped != nil || third == nil {
		t.Fatalf("%v %v %v %v", first, second, jumped, third)
	}
	// The third still waits for the second, not for the check.
	done()
	select {
	case <-third:
	default:
		t.Fatal("the line is broken")
	}
}

// Reads of this test's own process only.
func TestTheRealGroupAndSessionAreRead(t *testing.T) {
	pgid, sid, err := MacCutSystem().Group(os.Getpid())
	want, _ := unix.Getpgid(0)
	if err != nil || pgid != want || sid <= 0 {
		t.Fatalf("%d %d %v", pgid, sid, err)
	}
}
