package serve

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/agentlog/seen"
	"github.com/iRavenIO/preen/core/netmon"
	"github.com/iRavenIO/preen/core/procs"
)

// alProc is a process of the fake table.
type alProc struct {
	pid, ppid    int
	path, folder string
	args         []string
	stopped      bool
}

// alStart is when every invented process started.
var alStart = alT0.Add(-30 * time.Minute).UnixNano()

// alTable stands in for the list of processes.
type alTable struct {
	mu    sync.Mutex
	procs []alProc
	conns []netmon.Conn
	fail  error
	// hold, when set, makes the read of the table wait until it is closed.
	hold    chan struct{}
	entered chan struct{}
	tables  int
}

func (a *alTable) set(p ...alProc) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.procs = p
}

func (a *alTable) count() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.tables
}

func (a *alTable) of(pid int) alProc {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, p := range a.procs {
		if p.pid == pid {
			return p
		}
	}
	return alProc{}
}

func (a *alTable) reads() seen.Reads {
	return seen.Reads{
		Table: func() ([]procs.Row, error) {
			a.mu.Lock()
			a.tables++
			hold, entered, fail := a.hold, a.entered, a.fail
			var rows []procs.Row
			for _, p := range a.procs {
				rows = append(rows, procs.Row{PID: p.pid, PPID: p.ppid, Start: alStart,
					Stopped: p.stopped, Name: p.path[strings.LastIndex(p.path, "/")+1:]})
			}
			a.mu.Unlock()
			if hold != nil {
				entered <- struct{}{}
				<-hold
			}
			return rows, fail
		},
		Path: func(pid int, _ int64) (string, error) { return a.of(pid).path, nil },
		Args: func(pid int, _ int64) (procs.Program, error) {
			return procs.Program{Args: a.of(pid).args}, nil
		},
		Folder: func(pid int, _ int64) (string, error) { return a.of(pid).folder, nil },
		Conns: func([]int) ([]netmon.Conn, error) {
			a.mu.Lock()
			defer a.mu.Unlock()
			return slices.Clone(a.conns), nil
		},
	}
}

// tick lets the pending read of the processes happen and waits until it is
// over.
func (e *alEnv) tick() []event {
	e.t.Helper()
	for len(e.ticks.waits) > 0 {
		e.ticks.pending = <-e.ticks.waits
	}
	if e.ticks.pending.fire == nil {
		e.t.Fatal("no tick is due")
	}
	e.ticks.pending.fire <- e.k.Now()
	e.ticks.pending = alWait{}
	e.ticks.idle(e.t)
	return e.queued()
}

var (
	alAgentProc = alProc{pid: 100, ppid: 1, path: "/opt/bin/claude", folder: "/work/demo", args: []string{"claude"}}
	alChild     = alProc{pid: 101, ppid: 100, path: "/bin/sh", folder: "/work/demo", args: []string{"sh", "-c", "true"}}
)

// running is a log that is on, with the session s1, and a watch over it.
func alRunning(t *testing.T, p ...alProc) *alEnv {
	t.Helper()
	e := alServer(t)
	e.seed()
	e.write(alSessionFile, alBash("n1", "go vet", alT0.Add(-30*time.Minute)))
	e.ask(`{"type":"agentlog_set","request_id":"on","on":true,"keep":"everything"}`)
	e.procs.set(p...)
	e.watch()
	return e
}

func (e *alEnv) programs() []event {
	e.t.Helper()
	e.c.send(`{"type":"agentlog_programs","request_id":"p","agent":"Claude Code","session":"s1"}`)
	var out []event
	for {
		ev := e.c.next()
		out = append(out, ev)
		if ev["more"] != true {
			return out
		}
	}
}

func alIDs(evs []event) (out []string) {
	for _, ev := range evs {
		for _, p := range alList(ev, "programs") {
			s := p["name"].(string)
			if p["running"] == true {
				s += " running"
			}
			if p["unlogged"] == true {
				s += " unlogged"
			}
			if p["end_unknown"] == true {
				s += " unknown"
			}
			out = append(out, s)
		}
	}
	return out
}

func TestAgentLogProgramsRequest(t *testing.T) {
	e := alServer(t)
	e.seed()
	e.write(alSessionFile, alBash("n1", "go vet", alT0.Add(-30*time.Minute)))
	e.ask(`{"type":"agentlog_set","request_id":"on","on":true,"keep":"everything"}`)
	kids := []alProc{alAgentProc}
	long := strings.Repeat("echo ", 600)
	for i := range 600 {
		kids = append(kids, alProc{pid: 200 + i, ppid: 100, path: "/bin/sh", folder: "/work/demo",
			args: []string{"sh", "-c", long}})
	}
	e.procs.set(kids...)
	e.procs.conns = []netmon.Conn{{PID: 200, Proto: "tcp", RemoteIP: netip.MustParseAddr("192.0.2.7"), RemotePort: 443}}
	e.s.alLearn("192.0.2.7", "api.example")
	e.watch()
	got := e.programs()
	last := got[len(got)-1]
	if len(got) < 2 || len(alIDs(got)) != 601 || alIDs(got)[0] != "claude running" || last.str("source") != "list" ||
		last["more"] != false || got[0]["more"] != true {
		t.Fatalf("%d parts, %d programs", len(got), len(alIDs(got)))
	}
	var hosts []map[string]any
	for _, ev := range got {
		if b, _ := json.Marshal(ev); len(b) > alPartBytes+1<<14 {
			t.Fatalf("a part of %d bytes", len(b))
		}
		hosts = append(hosts, alList(ev, "hosts")...)
	}
	if len(hosts) != 1 || hosts[0]["host"] != "api.example" || hosts[0]["address"] != "192.0.2.7" || hosts[0]["programs"] != 1.0 {
		t.Fatalf("hosts: %v", hosts)
	}
	e.done()
}

func TestAgentLogProgramsBadRequests(t *testing.T) {
	e := alServer(t)
	e.seed()
	e.fill()
	for _, c := range []struct{ fields, want string }{
		{`"session":"s1"`, "agent is missing"},
		{`"agent":"Claude Code"`, "session is missing"},
		{`"agent":"nobody","session":"s1"`, "agent is one of"},
		{`"agent":"Claude Code","session":"none"`, alNoSessionText},
		{`"agent":"Claude Code","session":"s1","limit":5`, "does not take the field"},
		{`"agent":"Claude Code","session":"s1","from":"today"`, "RFC 3339"},
		{`"agent":"Claude Code","session":"s1","from":"0001-01-01T00:00:00Z"`, "out of range"},
		{`"agent":"Claude Code","session":"a\u001bb"`, "session"},
	} {
		ev := e.ask(`{"type":"agentlog_programs","request_id":"x",` + c.fields + `}`)
		if ev.str("code") != codeBadRequest || !strings.Contains(ev.str("message"), c.want) {
			t.Errorf("%s: %v", c.fields, ev)
		}
	}
	e.s.uid = func() uint32 { return 0 }
	if ev := e.ask(`{"type":"agentlog_programs","request_id":"r","agent":"Claude Code","session":"s1"}`); ev.str("code") != codeAgentLogAsRoot {
		t.Errorf("as root: %v", ev)
	}
	e.done()
}

func TestAgentLogWatchTicksOnlyWhileOn(t *testing.T) {
	e := alServer(t)
	e.seed()
	e.procs.set(alAgentProc)
	e.watch()
	for range 5 {
		e.k.pass(t)
	}
	if e.procs.count() != 0 || len(e.ticks.waits) != 0 {
		t.Fatalf("off: %d reads of the table", e.procs.count())
	}
	e.c.send(`{"type":"agentlog_set","request_id":"on","on":true,"keep":"everything"}`)
	e.k.idle(t)
	e.queued()
	if e.procs.count() != 1 {
		t.Fatalf("on: %d reads", e.procs.count())
	}
	// A tick every 2 seconds, also while the passes are slow.
	for e.k.pending.d != alSlow {
		e.k.pass(t)
	}
	e.queued()
	before := e.procs.count()
	e.procs.set(alAgentProc, alChild)
	got := e.tick()
	if e.procs.count() != before+1 || e.ticks.waits == nil || alTypes(got) != "changes" || got[0]["programs"] != true ||
		len(alList(got[0], "actions")) != 0 {
		t.Fatalf("a tick: %v", got)
	}
	if got = e.tick(); len(got) != 0 {
		t.Fatalf("a quiet tick sent %v", got)
	}
	// Turned off elsewhere: the next tick reads nothing.
	st, _, err := e.s.agentLog(nil)
	if err == nil {
		err = st.SetSetting(false, "everything")
	}
	if err != nil {
		t.Fatal(err)
	}
	before = e.procs.count()
	for len(e.ticks.waits) > 0 {
		e.ticks.pending = <-e.ticks.waits
	}
	e.ticks.pending.fire <- e.k.Now()
	e.k.pass(t)
	if e.procs.count() != before || e.s.alPrograms.Load() != nil {
		t.Fatalf("turned off: %d reads, %d before", e.procs.count(), before)
	}
	e.done()
}

func TestAgentLogWatchProgramsAfterClear(t *testing.T) {
	e := alRunning(t, alAgentProc, alChild)
	if got := alIDs(e.programs()); !slices.Equal(got, []string{"claude running", "sh running"}) {
		t.Fatalf("%v", got)
	}
	e.k.add(time.Second)
	st, _, err := e.s.agentLog(nil)
	if err == nil {
		err = st.Clear()
	}
	if err != nil {
		t.Fatal(err)
	}
	e.tick()
	day, err := os.ReadFile(filepath.Join(AgentLogDir(e.home), e.k.Now().Format("2006-01-02")+".jsonl"))
	if err != nil || !bytes.Contains(day, []byte(`"id":"100-`)) || !bytes.Contains(day, []byte(`"id":"101-`)) {
		t.Fatalf("recorded anew: %v %s", err, day)
	}
	e.done()
}

func TestAgentLogWatchNoTickWhileAnotherCollects(t *testing.T) {
	e := alServer(t)
	e.ask(`{"type":"agentlog_set","request_id":"on","on":true,"keep":"everything"}`)
	unlock := alHoldCollect(t, e)
	defer unlock()
	e.watch()
	for range 3 {
		e.k.pass(t)
	}
	if e.procs.count() != 0 || len(e.ticks.waits) != 0 {
		t.Fatalf("busy: %d reads", e.procs.count())
	}
	e.done()
}

func TestAgentLogWatchCancelDuringASlowTableRead(t *testing.T) {
	e := alServer(t)
	e.seed()
	e.ask(`{"type":"agentlog_set","request_id":"on","on":true,"keep":"everything"}`)
	hold := make(chan struct{})
	e.procs.hold, e.procs.entered = hold, make(chan struct{}, 1)
	e.c.send(`{"type":"agentlog_watch","request_id":"w"}`)
	select {
	case <-e.procs.entered:
	case <-time.After(30 * time.Second):
		t.Fatal("no read")
	}
	e.c.send(`{"type":"cancel","request_id":"k","target":"w"}`)
	for {
		ev := e.c.next()
		if ev.str("type") == "error" {
			if ev.str("code") != codeCancelled {
				t.Fatalf("%v", ev)
			}
			break
		}
	}
	// The read ends late; what it finds is dropped.
	close(hold)
	e.done()
}

func TestAgentLogWatchTellsAFailedTickOnce(t *testing.T) {
	e := alRunning(t, alAgentProc)
	e.procs.mu.Lock()
	e.procs.fail = errors.New("open /Users/secret: broken")
	e.procs.mu.Unlock()
	got := e.tick()
	got = append(got, e.tick()...)
	if alTypes(got) != "watch:on:error" || got[0].str("error") != alProgramsFault {
		t.Fatalf("%v", got)
	}
	e.procs.mu.Lock()
	e.procs.fail = nil
	e.procs.mu.Unlock()
	if got = e.tick(); len(got) == 0 || alTypes(got[:1]) != "watch:on" {
		t.Fatalf("the end of the error: %v", got)
	}
	e.done()
}

func TestAgentLogProgramsHostileName(t *testing.T) {
	bad := "x\n\x1b[2J\u202ey"
	e := alRunning(t, alAgentProc, alProc{pid: 101, ppid: 100, path: "/tmp/" + bad, folder: "/work/" + bad,
		args: []string{bad, "--password", "hunter2hunter2", bad}})
	got := e.programs()
	b, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	p := alList(got[0], "programs")
	if len(p) != 2 || strings.Contains(string(b), "hunter2") {
		t.Fatalf("%s", b)
	}
	for _, k := range []string{"name", "path", "args", "folder"} {
		if v, _ := p[1][k].(string); v == "" || strings.ContainsAny(v, "\n\x1b\u202e") {
			t.Errorf("%s: %q", k, v)
		}
	}
	e.done()
}

// alHoldCollect takes the collector's lock, as another engine would.
func alHoldCollect(t *testing.T, e *alEnv) func() {
	t.Helper()
	lock, err := os.OpenFile(filepath.Join(AgentLogDir(e.home), "collect.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	return func() { lock.Close() }
}
