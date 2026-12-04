package netmon

import (
	"encoding/binary"
	"net/netip"
	"testing"
	"time"
)

var (
	lMe     = netip.MustParseAddr("10.0.0.1")
	lDNS    = netip.MustParseAddr("192.0.2.53")
	lOther  = netip.MustParseAddr("192.0.2.99")
	lServer = netip.MustParseAddr("93.184.216.34")
	lTLS    = netip.MustParseAddr("192.0.2.7")
	lLoop   = netip.MustParseAddr("127.0.0.1")
)

func lLocal(a netip.Addr) bool { return a == lMe }

func lQuery(src, dst netip.Addr, port uint16) Packet {
	return Packet{SrcIP: src, DstIP: dst, Proto: "udp", SrcPort: port, DstPort: 53, Payload: queryMsg(0x0100, "example.com", 1)}
}

// lAnswer is the answer to lQuery: example.com A 93.184.216.34, id 0x1234.
func lAnswer(src, dst netip.Addr, port uint16) Packet {
	resp := aResponse()
	resp[0], resp[1] = 0x12, 0x34
	return Packet{SrcIP: src, DstIP: dst, Proto: "udp", SrcPort: 53, DstPort: port, Payload: resp}
}

func lName(l *Learner, a netip.Addr, now time.Time) string {
	return l.Names.Lookup([]netip.Addr{a}, now)[a]
}

func TestLearnerMatchedAnswerLearns(t *testing.T) {
	l := NewLearner(lLocal)
	l.Handle(lQuery(lMe, lDNS, 50000), DirOut, t0)
	l.Handle(lAnswer(lDNS, lMe, 50000), DirIn, t0.Add(time.Second))
	if got := lName(l, lServer, t0.Add(time.Second)); got != "example.com" {
		t.Fatalf("name %q", got)
	}
}

func TestLearnerDNSOverTCPLearns(t *testing.T) {
	l := NewLearner(lLocal)
	q := queryMsg(0x0100, "example.com", 1)
	l.Handle(Packet{SrcIP: lMe, DstIP: lDNS, Proto: "tcp", SrcPort: 50001, DstPort: 53,
		Payload: append(binary.BigEndian.AppendUint16(nil, uint16(len(q))), q...)}, DirOut, t0)
	resp := aResponse()
	resp[0], resp[1] = 0x12, 0x34
	l.Handle(Packet{SrcIP: lDNS, DstIP: lMe, Proto: "tcp", SrcPort: 53, DstPort: 50001,
		Payload: append(binary.BigEndian.AppendUint16(nil, uint16(len(resp))), resp...)}, DirIn, t0)
	if got := lName(l, lServer, t0); got != "example.com" {
		t.Fatalf("name %q", got)
	}
	// A TCP query cut short is not held.
	l2 := NewLearner(lLocal)
	l2.Handle(Packet{SrcIP: lMe, DstIP: lDNS, Proto: "tcp", SrcPort: 50002, DstPort: 53,
		Payload: append(binary.BigEndian.AppendUint16(nil, uint16(len(q)+1)), q...)}, DirOut, t0)
	if l2.Queries.Len() != 0 {
		t.Error("a cut TCP query was held")
	}
}

func TestLearnerAnswerWithoutQueryLearnsNothing(t *testing.T) {
	l := NewLearner(lLocal)
	l.Handle(lAnswer(lDNS, lMe, 50000), DirIn, t0)
	if got := lName(l, lServer, t0); got != "" {
		t.Fatalf("name %q without a query", got)
	}
}

func TestLearnerAnswerRefusals(t *testing.T) {
	cases := map[string]func(l *Learner){
		"another server": func(l *Learner) { l.Handle(lAnswer(lOther, lMe, 50000), DirIn, t0) },
		"another port":   func(l *Learner) { l.Handle(lAnswer(lDNS, lMe, 50001), DirIn, t0) },
		"another id": func(l *Learner) {
			p := lAnswer(lDNS, lMe, 50000)
			p.Payload[1] = 0x35
			l.Handle(p, DirIn, t0)
		},
		"late":        func(l *Learner) { l.Handle(lAnswer(lDNS, lMe, 50000), DirIn, t0.Add(queryTTL)) },
		"not to me":   func(l *Learner) { l.Handle(lAnswer(lDNS, lOther, 50000), DirIn, t0) },
		"over tcp as": func(l *Learner) { p := lAnswer(lDNS, lMe, 50000); p.Proto = "tcp"; l.Handle(p, DirIn, t0) },
	}
	for name, answer := range cases {
		l := NewLearner(lLocal)
		l.Handle(lQuery(lMe, lDNS, 50000), DirOut, t0)
		answer(l)
		if got := lName(l, lServer, t0); got != "" {
			t.Errorf("%s: learned %q", name, got)
		}
	}
}

func TestLearnerAnswerCountsOnce(t *testing.T) {
	l := NewLearner(lLocal)
	l.Handle(lQuery(lMe, lDNS, 50000), DirOut, t0)
	l.Handle(lAnswer(lDNS, lMe, 50000), DirIn, t0)
	l.Names.Clear()
	l.Handle(lAnswer(lDNS, lMe, 50000), DirIn, t0) // a second answer to the same query
	if got := lName(l, lServer, t0); got != "" {
		t.Fatalf("a second answer learned %q", got)
	}
}

func TestLearnerQueryNotFromMeIsNotHeld(t *testing.T) {
	l := NewLearner(lLocal)
	l.Handle(lQuery(lOther, lDNS, 50000), DirOut, t0)
	if l.Queries.Len() != 0 {
		t.Fatal("a query of another host was held")
	}
}

func TestLearnerQuestionNameNotCNAMETarget(t *testing.T) {
	l := NewLearner(lLocal)
	q := queryMsg(0x0100, "w.a.com", 1)
	l.Handle(Packet{SrcIP: lMe, DstIP: lDNS, Proto: "udp", SrcPort: 50000, DstPort: 53, Payload: q}, DirOut, t0)
	resp := cnameResponse()
	resp[0], resp[1] = 0x12, 0x34
	l.Handle(Packet{SrcIP: lDNS, DstIP: lMe, Proto: "udp", SrcPort: 53, DstPort: 50000, Payload: resp}, DirIn, t0)
	a := netip.MustParseAddr("1.2.3.4")
	if got := lName(l, a, t0); got != "w.a.com" {
		t.Fatalf("name %q, want the question's", got)
	}
}

func TestLearnerLoopbackResolverLearns(t *testing.T) {
	l := NewLearner(lLocal)
	l.Handle(lQuery(lLoop, lLoop, 50000), DirLoop, t0)
	l.Handle(lAnswer(lLoop, lLoop, 50000), DirLoop, t0)
	if got := lName(l, lServer, t0); got != "example.com" {
		t.Fatalf("name %q", got)
	}
}

func tlsPacket(src, dst netip.Addr, dport uint16, payload []byte) Packet {
	return Packet{SrcIP: src, DstIP: dst, Proto: "tcp", SrcPort: 50443, DstPort: dport, Payload: payload}
}

func TestLearnerSNILearns(t *testing.T) {
	l := NewLearner(lLocal)
	l.Handle(tlsPacket(lMe, lTLS, 443, hello(sniExt("Www.Example.org"))), DirOut, t0)
	if got := lName(l, lTLS, t0); got != "www.example.org" {
		t.Fatalf("name %q", got)
	}
}

func TestLearnerSNIRefusals(t *testing.T) {
	l := NewLearner(lLocal)
	l.Handle(tlsPacket(lOther, lMe, 443, hello(sniExt("evil.example"))), DirOut, t0) // inbound
	l.Handle(tlsPacket(lMe, lTLS, 8443, hello(sniExt("evil.example"))), DirOut, t0)  // another port
	l.Handle(tlsPacket(lMe, lTLS, 443, nil), DirOut, t0)                             // empty
	p := tlsPacket(lMe, lTLS, 443, hello(sniExt("evil.example")))
	p.Proto = "udp" // QUIC is not read
	l.Handle(p, DirOut, t0)
	if n := l.Names.Len(); n != 0 {
		t.Fatalf("%d names learned", n)
	}
}

func TestLearnerKeepsNoPayload(t *testing.T) {
	l := NewLearner(lLocal)
	p := lQuery(lMe, lDNS, 50000)
	l.Handle(p, DirOut, t0)
	a := lAnswer(lDNS, lMe, 50000)
	l.Handle(a, DirIn, t0)
	for i := range p.Payload {
		p.Payload[i] = 0
	}
	for i := range a.Payload {
		a.Payload[i] = 0
	}
	if got := lName(l, lServer, t0); got != "example.com" {
		t.Fatalf("the name changed with the packet's bytes: %q", got)
	}
}

func TestLearnerLoopbackAddressNeedsLoopbackInterface(t *testing.T) {
	l := NewLearner(func(netip.Addr) bool { return true }) // even a Local that says yes
	l.Handle(lQuery(lLoop, lDNS, 50000), DirOut, t0)
	if l.Queries.Len() != 0 {
		t.Fatal("a query from a loopback address on another link was held")
	}
}

func TestLearnerIgnoresQueryOnInboundFrame(t *testing.T) {
	l := NewLearner(lLocal)
	l.Handle(lQuery(lMe, lDNS, 50000), DirIn, t0) // the Mac's address, but sent to the Mac
	l.Handle(lAnswer(lDNS, lMe, 50000), DirIn, t0)
	if l.Queries.Len() != 0 || l.Names.Len() != 0 {
		t.Fatalf("held %d queries, %d names", l.Queries.Len(), l.Names.Len())
	}
}

func TestLearnerIgnoresHelloOnInboundFrame(t *testing.T) {
	l := NewLearner(lLocal)
	l.Handle(tlsPacket(lMe, lTLS, 443, hello(sniExt("evil.example"))), DirIn, t0)
	if n := l.Names.Len(); n != 0 {
		t.Fatalf("%d names learned", n)
	}
}

func TestLearnerIgnoresAnswerOnOutboundFrame(t *testing.T) {
	l := NewLearner(lLocal)
	l.Handle(lQuery(lMe, lDNS, 50000), DirOut, t0)
	l.Handle(lAnswer(lDNS, lMe, 50000), DirOut, t0)
	if n := l.Names.Len(); n != 0 {
		t.Fatalf("%d names learned", n)
	}
}
