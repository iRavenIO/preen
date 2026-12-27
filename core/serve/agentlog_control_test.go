//go:build preentest

package serve

// The processes here are invented and every signal is answered by the hook of
// the test seam, so nothing on this Mac is signalled.

import (
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/agentlog/control"
	"github.com/iRavenIO/preen/core/procs"
)

// freezable makes the invented processes of e freeze, go on and end.
func (e *alEnv) freezable() {
	e.t.Helper()
	e.s.alSystem.Parent = func(pid int) (int, int64, error) {
		if p := e.procs.of(pid); p.pid != 0 {
			return p.ppid, alStart, nil
		}
		return 1, 0, nil
	}
	e.s.alSystem.Look = func(pid int) (procs.Info, error) {
		if e.procs.of(pid).pid == 0 {
			return procs.Info{}, nil
		}
		return procs.Info{Exists: true, UID: 501, Start: alStart}, nil
	}
	e.t.Cleanup(control.HookSignalsForTest(func(pid int, _ int64, sig unix.Signal) (bool, error) {
		a := e.procs
		a.mu.Lock()
		defer a.mu.Unlock()
		for i := range a.procs {
			if a.procs[i].pid != pid {
				continue
			}
			switch sig {
			case unix.SIGSTOP:
				a.procs[i].stopped = true
			case unix.SIGCONT:
				a.procs[i].stopped = false
			default:
				a.procs = append(a.procs[:i], a.procs[i+1:]...)
			}
			return true, nil
		}
		return true, unix.ESRCH
	}))
}

// control sends one request and gives its answer and the other events that
// came before it.
func (e *alEnv) control(op, session string) (event, []event) {
	e.t.Helper()
	want := "agentlog_control"
	line := `{"type":"` + op + `","request_id":"c","agent":"Claude Code","session":"` + session + `"}`
	if op == "agentlog_held" {
		want, line = op, `{"type":"agentlog_held","request_id":"c"}`
	}
	e.c.send(line)
	var other []event
	for {
		ev := e.c.next()
		if ev["request_id"] == "c" {
			if ev["type"] != want {
				e.t.Fatalf("%s: %v", op, ev)
			}
			return ev, append(other, e.queued()...)
		}
		other = append(other, ev)
	}
}

func (e *alEnv) head() event {
	e.t.Helper()
	e.c.send(`{"type":"agentlog_session","request_id":"h","agent":"Claude Code","session":"s1"}`)
	for {
		if ev := e.c.next(); ev["request_id"] == "h" && ev["more"] != true {
			return ev
		}
	}
}

func alHeldEvents(evs []event) int {
	n := 0
	for _, ev := range evs {
		if ev["held"] == true && ev["request_id"] == "w" {
			n++
		}
	}
	return n
}

func alCounts(ev event, name string) float64 {
	c, _ := ev["counts"].(map[string]any)
	v, _ := c[name].(float64)
	return v
}

func TestAgentLogControlPauseContinueStop(t *testing.T) {
	e := alRunning(t, alAgentProc, alChild)
	e.freezable()
	if c, _ := e.head()["control"].(map[string]any); c["pause"] != true {
		t.Fatalf("control %v", e.head()["control"])
	}
	r, other := e.control("agentlog_pause", "s1")
	if r["state"] != "paused" || r["action"] != "pause" || alCounts(r, "paused") != 2 || len(alList(r, "names")) != 2 {
		t.Fatalf("%v", r)
	}
	if alHeldEvents(other) != 1 {
		t.Errorf("held events: %v", other)
	}
	held, _ := e.control("agentlog_held", "")
	if l := alList(held, "sessions"); len(l) != 1 || l[0]["session"] != "s1" || l[0]["alive"] != float64(2) || l[0]["project"] != "/work/demo" {
		t.Fatalf("%v", held)
	}
	if h := e.head(); h["state"] != "paused" {
		t.Errorf("session state %v", h["state"])
	}
	e.c.send(`{"type":"agentlog_sessions","request_id":"r","runs":true,"limit":10}`)
	for {
		if ev := e.c.next(); ev["request_id"] == "r" {
			if l := alList(ev, "sessions"); len(l) != 1 || l[0]["state"] != "paused" {
				t.Errorf("runs %v", ev)
			}
			break
		}
	}
	e.c.send(`{"type":"agentlog_activity","request_id":"a"}`)
	for {
		if ev := e.c.next(); ev["request_id"] == "a" {
			if l := alList(ev, "agents"); len(l) == 0 || l[0]["state"] != "paused" {
				t.Errorf("activity %v", ev)
			}
			break
		}
	}
	r, other = e.control("agentlog_continue", "s1")
	if r["state"] != "continued" || alCounts(r, "continued") != 2 || alHeldEvents(other) != 1 {
		t.Fatalf("%v %v", r, other)
	}
	if h := e.head(); h["state"] == "paused" {
		t.Error("still paused")
	}
	r, _ = e.control("agentlog_stop", "s1")
	if r["state"] != "stopped" || alCounts(r, "ended") != 2 {
		t.Fatalf("%v", r)
	}
	e.done()
}

func TestAgentLogControlReasons(t *testing.T) {
	refused := func(e *alEnv, op, session, reason string) event {
		t.Helper()
		r, _ := e.control(op, session)
		if r["state"] != "refused" || r["reason"] != reason {
			t.Errorf("%s %s: %v", op, reason, r)
		}
		return r
	}
	e := alRunning(t)
	e.freezable()
	refused(e, "agentlog_pause", "s1", "not_running")
	refused(e, "agentlog_stop", "nothing", "unknown")
	refused(e, "agentlog_continue", "s1", "not_running")
	if c, _ := e.head()["control"].(map[string]any); c["pause"] != false || c["reason"] != "not_running" {
		t.Errorf("control %v", c)
	}

	second := alAgentProc
	second.pid = 200
	e = alRunning(t, alAgentProc, second)
	e.freezable()
	if r := refused(e, "agentlog_pause", "s1", "shared"); r["sessions"] == nil {
		t.Errorf("no sessions: %v", r)
	}

	e = alRunning(t, alAgentProc)
	e.freezable()
	// Another engine holds the lock.
	dir := filepath.Dir(AgentLogDir(e.home))
	lock, err := os.OpenFile(filepath.Join(dir, "agents-paused.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	refused(e, "agentlog_pause", "s1", "busy")
	lock.Close()

	look, n := e.s.alSystem.Look, 0
	e.s.alSystem.Look = func(pid int) (procs.Info, error) {
		v, err := look(pid)
		if n++; n > 1 {
			v.UID = 0
		}
		return v, err
	}
	if r, _ := e.control("agentlog_pause", "s1"); r["state"] != "partly" || alCounts(r, "spared") != 1 {
		t.Errorf("other user: %v", r)
	}
	e.s.alSystem.Look = look

	// The program is another one between the list and the signal.
	reads, m := e.s.alReads.Path, 0
	e.s.alReads.Path = func(pid int, start int64) (string, error) {
		v, err := reads(pid, start)
		if m++; m > 1 {
			v += strconv.Itoa(m)
		}
		return v, err
	}
	refused(e, "agentlog_pause", "s1", "changed")
	e.s.alReads.Path = reads

	if err := os.WriteFile(filepath.Join(dir, "agents-paused.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if held, _ := e.control("agentlog_held", ""); held["damaged"] != true {
		t.Errorf("held %v", held)
	}
	if r := refused(e, "agentlog_continue", "s1", "unknown"); r["damaged"] != true {
		t.Errorf("%v", r)
	}

	e.ask(`{"type":"agentlog_set","request_id":"off","on":false,"keep":"everything"}`)
	e.queued()
	refused(e, "agentlog_pause", "s1", "off")
	refused(e, "agentlog_stop", "s1", "off")

	for _, bad := range []string{
		`{"type":"agentlog_pause","request_id":"x","agent":"Claude Code"}`,
		`{"type":"agentlog_stop","request_id":"x","session":"s1"}`,
		`{"type":"agentlog_stop","request_id":"x","agent":"Claude Code","session":"s1","pid":1}`,
		`{"type":"agentlog_continue","request_id":"x","agent":"other","session":"s1"}`,
		`{"type":"agentlog_held","request_id":"x","session":"s1"}`,
	} {
		e.c.send(bad)
		for {
			if ev := e.c.next(); ev["request_id"] == "x" {
				if ev["code"] != "bad-request" {
					t.Errorf("%s: %v", bad, ev)
				}
				break
			}
		}
	}
}
