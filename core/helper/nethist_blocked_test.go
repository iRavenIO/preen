//go:build preentest

package helper

import (
	"encoding/json"
	"fmt"
	"github.com/iRavenIO/preen/core/firewall"
	"net/netip"
	"strings"
	"sync"
	"testing"

	"github.com/iRavenIO/preen/core/netview"
)

// fakeBlocked answers for the addresses it holds, and records each question.
type fakeBlocked struct {
	mu   sync.Mutex
	by   map[netip.Addr]string
	list map[netip.Addr]string
	rule map[netip.Addr]string
	asks []string
}

func (f *fakeBlocked) blocked(a netip.Addr, port uint16, proto, dir string) (firewall.BlockedBy, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asks = append(f.asks, a.String()+" "+proto+" "+dir)
	by, ok := f.by[a]
	return firewall.BlockedBy{Text: by, List: f.list[a], Rule: f.rule[a]}, ok
}

// connRow is histRow in a TCP state, with a direction and a protocol.
func connRow(lport uint16, remote, state, dir, proto string) netview.FlowRow {
	r := histRow(lport, remote)
	r.State, r.Direction, r.Proto = state, dir, proto
	return r
}

// synRow is an outgoing TCP attempt still connecting.
func synRow(lport uint16, remote string) netview.FlowRow {
	return connRow(lport, remote, "syn-sent", "outgoing", "TCP")
}

func blockAll(addrs ...string) *fakeBlocked {
	f := &fakeBlocked{by: map[netip.Addr]string{}}
	for _, a := range addrs {
		f.by[netip.MustParseAddr(a)] = "malware"
	}
	return f
}

// ruleBlocked is a stand-in for the firewall's answer: it drops what its
// entries name, by address, protocol, direction and port, and records the
// port it was asked for.
type ruleBlocked struct {
	mu    sync.Mutex
	drops map[string]bool // "addr proto dir port"
	asked []string
}

func (f *ruleBlocked) set(key string, on bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.drops == nil {
		f.drops = map[string]bool{}
	}
	f.drops[key] = on
}

func (f *ruleBlocked) blocked(a netip.Addr, port uint16, proto, dir string) (firewall.BlockedBy, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	k := fmt.Sprintf("%s %s %s %d", a, proto, dir, port)
	f.asked = append(f.asked, k)
	return firewall.BlockedBy{Text: "rule"}, f.drops[k]
}

// An incoming flow is marked when the rules drop it, and only then: the
// answer is asked for the remote address and the port of this Mac.
func TestIncomingFlowMarkFollowsTheRules(t *testing.T) {
	r := newHistRig(t, nil)
	fb := &ruleBlocked{}
	// Row local ports are 50000 and 50001; the remote ports are 51000.
	fb.set("8.8.8.8 tcp in 50000", true)
	fb.set("9.9.9.9 udp in 50001", true)
	fb.set("1.1.1.1 tcp in 51002", true) // the remote port is never the key for in
	r.h.SetBlocked(fb.blocked)
	r.set(connRow(50000, "8.8.8.8:51000", "established", "incoming", "TCP"),
		connRow(50001, "9.9.9.9:51000", "", "incoming", "UDP"),
		connRow(50002, "1.1.1.1:51002", "established", "incoming", "TCP"),
		connRow(50003, "4.4.4.4:51000", "established", "incoming", "TCP"))
	r.tick()
	l := r.h.rec.Live(0)
	got := map[string]bool{}
	for _, e := range l.Events {
		got[e.IP] = e.Blocked
	}
	if len(l.Events) != 4 || !got["8.8.8.8"] || !got["9.9.9.9"] || got["1.1.1.1"] || got["4.4.4.4"] || len(l.Blocked) != 2 {
		t.Fatalf("marks %v blocked %d", got, len(l.Blocked))
	}
	// An outgoing flow to the same address is not marked by an incoming rule.
	r.set(connRow(50000, "8.8.8.8:51000", "established", "incoming", "TCP"),
		connRow(50004, "8.8.8.8:443", "established", "outgoing", "TCP"))
	r.tick()
	found := false
	for _, e := range r.h.rec.Live(0).Events {
		if e.IP == "8.8.8.8" && e.Port == 443 {
			found = true
			if e.Blocked {
				t.Errorf("an outgoing flow was marked by an incoming rule %+v", e)
			}
		}
	}
	if !found {
		t.Error("the outgoing flow is not in the list")
	}
}

// A TCP flow that is past connecting is marked when the rules drop it: pf
// drops every packet to a blocked address, not only the first.
func TestEstablishedFlowIsMarkedWhenDropped(t *testing.T) {
	r := newHistRig(t, nil)
	r.h.SetBlocked(blockAll("8.8.8.8").blocked)
	r.set(connRow(50000, "8.8.8.8:443", "established", "outgoing", "TCP"),
		connRow(50001, "1.1.1.1:443", "established", "outgoing", "TCP"))
	r.tick()
	l := r.h.rec.Live(0)
	if len(l.Blocked) != 1 || l.Blocked[0].IP != "8.8.8.8" || !l.Blocked[0].Blocked {
		t.Fatalf("established flow not marked: %+v", l.Blocked)
	}
	for _, e := range l.Events {
		if e.IP == "1.1.1.1" && e.Blocked {
			t.Errorf("a flow no rule drops was marked %+v", e)
		}
	}
}

// An open flow follows the rules: marked when a rule starts to drop it,
// unmarked when the rule goes.
func TestTickFollowsRuleChangeOfOpenFlow(t *testing.T) {
	r := newHistRig(t, nil)
	fb := &ruleBlocked{}
	r.h.SetBlocked(fb.blocked)
	r.set(connRow(50000, "8.8.8.8:443", "established", "outgoing", "TCP"))
	r.tick()
	if l := r.h.rec.Live(0); len(l.Blocked) != 0 {
		t.Fatalf("marked before a rule: %+v", l.Blocked)
	}
	fb.set("8.8.8.8 tcp out 443", true)
	r.tick()
	if l := r.h.rec.Live(0); len(l.Blocked) != 1 || !l.Events[0].Blocked {
		t.Fatalf("not marked after a rule: %+v", l)
	}
	fb.set("8.8.8.8 tcp out 443", false)
	r.tick()
	if l := r.h.rec.Live(0); len(l.Blocked) != 0 || l.Events[0].Blocked {
		t.Fatalf("still marked after the rule went: %+v", l)
	}
}

func TestTickMarksConnectingOutgoing(t *testing.T) {
	r := newHistRig(t, nil)
	r.h.SetBlocked(blockAll("8.8.8.8", "9.9.9.9").blocked)
	r.set(synRow(50000, "8.8.8.8:443"), connRow(50001, "9.9.9.9:53", "", "outgoing", "UDP"))
	r.tick()
	if l := r.h.rec.Live(0); len(l.Blocked) != 2 {
		t.Fatalf("blocked %+v", l.Blocked)
	}
	// Seen connected later, the record stays blocked.
	r.set(connRow(50000, "8.8.8.8:443", "established", "outgoing", "TCP"), connRow(50001, "9.9.9.9:53", "", "outgoing", "UDP"))
	r.tick()
	l := r.h.rec.Live(0)
	if len(l.Blocked) != 2 || !l.Blocked[0].Blocked || !l.Blocked[1].Blocked {
		t.Fatalf("after connect %+v", l.Blocked)
	}
}

func TestTickMarksBlockedFlows(t *testing.T) {
	r := newHistRig(t, nil)
	long := strings.Repeat("a", 254) + "é" // 256 bytes; the cut keeps 254
	fb := &fakeBlocked{by: map[netip.Addr]string{
		netip.MustParseAddr("8.8.8.8"): "example.com",
		netip.MustParseAddr("9.9.9.9"): long,
	}}
	r.h.SetBlocked(fb.blocked)
	r.set(synRow(50000, "8.8.8.8:443"), synRow(50001, "9.9.9.9:443"), synRow(50002, "1.1.1.1:443"))
	r.tick()
	l := r.h.rec.Live(0)
	if len(l.Blocked) != 2 {
		t.Fatalf("blocked %+v", l.Blocked)
	}
	got := map[string]string{}
	for _, b := range l.Blocked {
		if !b.Blocked {
			t.Errorf("not marked %+v", b)
		}
		got[b.IP] = b.BlockedBy
	}
	if got["8.8.8.8"] != "example.com" || got["9.9.9.9"] != strings.Repeat("a", 254) {
		t.Fatalf("labels %q", got)
	}
	for _, e := range l.Events {
		if e.IP == "1.1.1.1" && (e.Blocked || e.BlockedBy != "") {
			t.Errorf("an allowed flow was marked %+v", e)
		}
	}
	fb.mu.Lock()
	asks := strings.Join(fb.asks, ",")
	fb.mu.Unlock()
	if !strings.Contains(asks, "8.8.8.8 tcp out") {
		t.Errorf("asked %s", asks)
	}
}

func TestNetLiveCarriesBlocked(t *testing.T) {
	e, r := histEnv(t, nil)
	r.h.SetBlocked((&fakeBlocked{by: map[netip.Addr]string{netip.MustParseAddr("8.8.8.8"): "malware"}}).blocked)
	r.set(synRow(50000, "8.8.8.8:443"), synRow(50001, "1.1.1.1:443"))
	r.tick()
	b, _, err := e.dial(502).Call([]byte(`{"id":"l1","op":"net_live","after":0}`))
	if err != nil {
		t.Fatal(err)
	}
	var m struct {
		Blocked []netview.BlockedRequest `json:"blocked"`
		Events  []json.RawMessage        `json:"events"`
	}
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	if len(m.Blocked) != 1 {
		t.Fatalf("blocked %+v", m.Blocked)
	}
	x := m.Blocked[0]
	if !x.Blocked || x.BlockedBy != "malware" || x.IP != "8.8.8.8" || x.App != "com.apple.mail" || x.Name != "Mail" {
		t.Fatalf("blocked request %+v", x)
	}
	n := 0
	for _, ev := range m.Events {
		if strings.Contains(string(ev), `"blocked":true,"blocked_by":"malware"`) {
			n++
		}
	}
	if n != 1 || len(m.Events) != 2 {
		t.Fatalf("events %s", m.Events)
	}
}

func TestTickMarksBlockedListAndRule(t *testing.T) {
	r := newHistRig(t, nil)
	a, b, c, d := netip.MustParseAddr("8.8.8.8"), netip.MustParseAddr("9.9.9.9"), netip.MustParseAddr("4.4.4.4"), netip.MustParseAddr("5.5.5.5")
	fb := &fakeBlocked{
		by:   map[netip.Addr]string{a: "x (malware)", b: "y", c: "z", d: "w"},
		list: map[netip.Addr]string{a: "malware", c: "Bad/List", d: strings.Repeat("a", 17)},
		rule: map[netip.Addr]string{b: "0123456789abcdef"},
	}
	r.h.SetBlocked(fb.blocked)
	r.set(synRow(50000, "8.8.8.8:443"), synRow(50001, "9.9.9.9:443"), synRow(50002, "4.4.4.4:443"), synRow(50003, "5.5.5.5:443"))
	r.tick()
	l := r.h.rec.Live(0)
	if len(l.Blocked) != 4 {
		t.Fatalf("blocked %+v", l.Blocked)
	}
	for _, x := range l.Blocked {
		switch x.IP {
		case "8.8.8.8":
			if x.BlockedList != "malware" || x.BlockedRule != "" {
				t.Errorf("list %+v", x)
			}
		case "9.9.9.9":
			if x.BlockedRule != "0123456789abcdef" || x.BlockedList != "" {
				t.Errorf("rule %+v", x)
			}
		default:
			// An id that does not fit the record is left out, never cut.
			if x.BlockedList != "" || x.BlockedRule != "" || !x.Blocked {
				t.Errorf("bad id kept %+v", x)
			}
		}
	}
}
