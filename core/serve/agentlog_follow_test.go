//go:build preentest

package serve

// The processes are invented and the test plays the helper. No helper and no
// monitor is talked to.

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/agentlog/seen"
)

type followPlay struct {
	t    *testing.T
	e    *alEnv
	seen []event
	next uint64
}

// newFollowPlay is a watch over one agent with a helper that is ready.
func newFollowPlay(t *testing.T) *followPlay {
	t.Helper()
	p := &followPlay{t: t, e: alRunning(t, alAgentProc)}
	p.helper("ready")
	return p
}

func (p *followPlay) helper(state string) {
	p.t.Helper()
	p.e.c.send(`{"type":"helper_state","request_id":"hs","state":"` + state + `","build":"1"}`)
	for {
		ev := p.e.c.next()
		if ev["request_id"] == "hs" {
			return
		}
		p.seen = append(p.seen, ev)
	}
}

func (p *followPlay) tick() {
	p.t.Helper()
	p.seen = append(p.seen, p.e.tick()...)
}

// call gives the next root_call of the op; what comes before it stays in seen.
func (p *followPlay) call(op string) event {
	p.t.Helper()
	for i, ev := range p.seen {
		if ev["type"] == "root_call" && ev["op"] == op {
			p.seen = slices.Delete(p.seen, i, i+1)
			return ev
		}
	}
	for {
		ev := p.e.c.next()
		if ev["type"] == "root_call" && ev["op"] == op {
			return ev
		}
		p.seen = append(p.seen, ev)
	}
}

// quiet fails when the helper is asked something.
func (p *followPlay) quiet() {
	p.t.Helper()
	wait := time.After(200 * time.Millisecond)
	for {
		for _, ev := range p.seen {
			if op := ev.str("op"); op == opAgentFollow || op == opAgentEvents {
				p.t.Fatalf("the helper is asked: %v", ev)
			}
		}
		select {
		case l := <-p.e.c.sink.lines:
			var ev event
			_ = json.Unmarshal(l, &ev)
			p.seen = append(p.seen, ev)
		case <-wait:
			return
		}
	}
}

// until reads until an event fits.
func (p *followPlay) until(fits func(event) bool) event {
	p.t.Helper()
	for i, ev := range p.seen {
		if fits(ev) {
			p.seen = p.seen[i+1:]
			return ev
		}
	}
	for {
		if ev := p.e.c.next(); fits(ev) {
			p.seen = nil
			return ev
		}
	}
}

func monitorIs(state string) func(event) bool {
	return func(ev event) bool { return ev["type"] == opAgentLogWatch && ev["monitor"] == state }
}

func (p *followPlay) reply(call event, reply string, fail string) {
	p.t.Helper()
	m := map[string]any{"type": "root_reply", "request_id": "rr", "call": call.str("call")}
	if fail != "" {
		m["error"] = fail
	} else {
		m["reply"] = json.RawMessage(reply)
	}
	p.e.c.sendRelay(m)
}

func (p *followPlay) followed(call event) {
	p.t.Helper()
	p.reply(call, `{"type":"agent_follow_done","processes":1,"refused":0,"monitor":true}`, "")
}

// events answers a poll.
func (p *followPlay) events(call event, monitor bool, events ...map[string]any) {
	p.t.Helper()
	p.next += uint64(len(events))
	since := int64(0)
	if monitor {
		since = alStart
	}
	b, err := json.Marshal(map[string]any{"type": "agent_events", "events": append([]map[string]any{}, events...),
		"next": p.next, "dropped": 0, "monitor": monitor, "since": since})
	if err != nil {
		p.t.Fatal(err)
	}
	p.reply(call, string(b), "")
}

func started(pid int, path string) map[string]any {
	return map[string]any{"kind": "exec", "pid": pid, "ppid": 100, "start": alStart + 5e6, "parent_start": alStart,
		"time": alStart + 5e6, "path": path, "args": []string{path}, "args_cut": false}
}

// start follows the agent and leaves a poll open.
func (p *followPlay) start() event {
	p.t.Helper()
	p.tick()
	p.followed(p.call(opAgentFollow))
	return p.call(opAgentEvents)
}

func (p *followPlay) names() []string {
	p.t.Helper()
	p.seen = nil
	return alIDs(p.e.programs())
}

func followedProcs(call event) int {
	list, _ := call["procs"].([]any)
	return len(list)
}

func TestFollowLoop(t *testing.T) {
	p := newFollowPlay(t)
	poll := p.start()
	if poll["after"] != 0.0 || poll["wait"] != 20.0 {
		t.Fatalf("%v", poll)
	}
	p.events(poll, true, started(102, "/bin/ls"), map[string]any{"kind": "exit", "pid": 102, "start": alStart + 5e6,
		"time": alStart + 9e6, "code": 2})
	// The next poll comes at once and acknowledges what was taken.
	poll = p.call(opAgentEvents)
	if poll["after"] != 2.0 {
		t.Fatalf("%v", poll)
	}
	if got := p.names(); !slices.ContainsFunc(got, func(s string) bool { return strings.HasPrefix(s, "ls") }) {
		t.Fatalf("not stored: %v", got)
	}
	// The monitor leaves and comes back.
	p.events(poll, false)
	p.until(monitorIs(alMonitorLost))
	p.tick()
	p.quiet()
	p.e.k.add(followAgain)
	p.tick()
	p.followed(p.call(opAgentFollow))
	p.events(p.call(opAgentEvents), true)
	p.until(monitorIs(alMonitorOn))
	poll = p.call(opAgentEvents)
	// An agent that starts is named at the next look, while the poll waits.
	second := alAgentProc
	second.pid = 200
	p.e.procs.set(alAgentProc, second)
	p.tick()
	next := p.call(opAgentFollow)
	if followedProcs(next) != 2 {
		t.Fatalf("%v", next)
	}
	p.followed(next)
	// The helper leaves: the open call ends and nothing is asked.
	p.helper("none")
	p.tick()
	p.quiet()
	p.helper("ready")
	p.tick()
	p.followed(p.call(opAgentFollow))
	p.call(opAgentEvents)
	// The engine ends with a poll open.
	p.e.done()
}

// The answer to a poll that comes after its set was given up is not taken as
// an answer of the next set.
func TestFollowLateAnswerStaysWithItsSet(t *testing.T) {
	p := newFollowPlay(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	f, w := newAlFollow(), seen.New(p.e.s.alReads)
	f.named = []cutProc{{PID: alAgentProc.pid, Start: alStart}}
	given := f.done
	p.e.s.followStep(ctx, f, w, "late")
	p.call(opAgentEvents)
	p.e.s.followRest(f, w, alMonitorLost)
	cancel()
	select {
	case <-given:
	case <-f.done:
		t.Fatal("the late answer reached the next set")
	case <-time.After(time.Minute):
		t.Fatal("the call did not end")
	}
	p.e.done()
}

func TestFollowLoopWaitsAfterAnError(t *testing.T) {
	p := newFollowPlay(t)
	p.tick()
	p.reply(p.call(opAgentFollow), "", "busy")
	for _, wait := range []time.Duration{followAgain, 2 * followAgain, 4 * followAgain} {
		p.tick()
		p.quiet()
		p.e.k.add(wait - time.Second)
		p.tick()
		p.quiet()
		p.e.k.add(time.Second)
		p.tick()
		p.reply(p.call(opAgentFollow), "", "busy")
		p.quiet()
	}
	p.e.done()
}

func TestBadEventsReplyKeepsTheList(t *testing.T) {
	p := newFollowPlay(t)
	poll := p.start()
	// A reply that is not as the helper sends them.
	p.reply(poll, `{"type":"agent_events","events":[{"kind":"fork","pid":2}],"next":1,"dropped":0,"monitor":true,"since":1}`, "")
	p.until(func(ev event) bool { return ev["type"] == "error" && ev["code"] == codeBadReply })
	p.e.procs.set(alAgentProc, alChild)
	p.tick()
	if got := p.names(); !slices.Equal(got, []string{"claude running", "sh running"}) {
		t.Fatalf("the list did not go on: %v", got)
	}
	p.e.done()
}

func TestClearAndOffStopFollowing(t *testing.T) {
	p := newFollowPlay(t)
	old := p.start()
	st, _, err := p.e.s.agentLog(nil)
	if err == nil {
		err = st.Clear()
	}
	if err != nil {
		t.Fatal(err)
	}
	p.tick()
	stop := p.call(opAgentFollow)
	if followedProcs(stop) != 0 {
		t.Fatalf("after Clear: %v", stop)
	}
	p.followed(stop)
	again := p.call(opAgentFollow)
	if followedProcs(again) != 1 {
		t.Fatalf("%v", again)
	}
	p.followed(again)
	fresh := p.call(opAgentEvents)
	if fresh["after"] != 0.0 {
		t.Fatalf("%v", fresh)
	}
	// What the old poll brings is dropped.
	p.events(old, true, started(103, "/bin/waited"))
	p.quiet()
	if got := p.names(); slices.ContainsFunc(got, func(s string) bool { return strings.HasPrefix(s, "waited") }) {
		t.Fatalf("stored: %v", got)
	}
	p.e.c.send(`{"type":"agentlog_set","request_id":"off","on":false,"keep":"everything"}`)
	if stop = p.call(opAgentFollow); followedProcs(stop) != 0 {
		t.Fatalf("after Off: %v", stop)
	}
	p.followed(stop)
	p.events(fresh, true, started(104, "/bin/late"))
	p.quiet()
	days, _ := os.ReadDir(AgentLogDir(p.e.home))
	for _, d := range days {
		if b, _ := os.ReadFile(AgentLogDir(p.e.home) + "/" + d.Name()); strings.Contains(string(b), "/bin/late") {
			t.Fatal("stored after Off")
		}
	}
	p.e.done()
}

func TestFileChangesAreToldAsPrograms(t *testing.T) {
	p := newFollowPlay(t)
	p.tick()
	p.followed(p.call(opAgentFollow))
	poll := p.call(opAgentEvents)
	p.events(poll, true, started(102, "/bin/ls"))
	poll = p.call(opAgentEvents)
	told := func(ev event) bool { return ev["type"] == alChangesType && ev["programs"] == true }
	file := func(name string) map[string]any {
		return map[string]any{"kind": "file", "pid": 102, "start": alStart + 5e6, "time": p.e.k.Now().UnixNano(),
			"op": "create", "path": "/work/demo/" + name, "count": 1}
	}
	p.e.k.add(time.Second)
	p.seen = nil
	p.events(poll, true, file("a"))
	poll = p.call(opAgentEvents)
	p.quiet()
	if slices.ContainsFunc(p.seen, told) {
		t.Fatal("told twice within 2 seconds")
	}
	p.e.k.add(2 * time.Second)
	p.events(poll, true, file("b"))
	p.until(told)
	p.e.done()
}
