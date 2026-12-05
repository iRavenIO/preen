//go:build preentest

package helper

import (
	"encoding/json"
	"gitlab.com/koushamad/preen/core/firewall"
	"net/netip"
	"strings"
	"sync"
	"testing"

	"gitlab.com/koushamad/preen/core/netview"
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

func TestTickNeverMarksIncoming(t *testing.T) {
	r := newHistRig(t, nil)
	r.h.SetBlocked(blockAll("8.8.8.8", "9.9.9.9").blocked)
	r.set(connRow(50000, "8.8.8.8:51000", "established", "incoming", "TCP"),
		connRow(50001, "9.9.9.9:51000", "", "incoming", "UDP"))
	r.tick()
	l := r.h.rec.Live(0)
	if len(l.Events) != 2 || len(l.Blocked) != 0 {
		t.Fatalf("events %d blocked %+v", len(l.Events), l.Blocked)
	}
	for _, e := range l.Events {
		if e.Blocked {
			t.Errorf("incoming marked %+v", e)
		}
	}
}

func TestTickNeverMarksEstablished(t *testing.T) {
	r := newHistRig(t, nil)
	r.h.SetBlocked(blockAll("8.8.8.8").blocked)
	// Open before the address was blocked: pf let it through.
	r.set(connRow(50000, "8.8.8.8:443", "established", "outgoing", "TCP"))
	r.tick()
	r.tick()
	if l := r.h.rec.Live(0); len(l.Blocked) != 0 || len(l.Events) != 1 || l.Events[0].Blocked {
		t.Fatalf("established marked %+v", l)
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
	t.Logf("net_live: %s", b)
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
