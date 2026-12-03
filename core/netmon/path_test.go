package netmon

import (
	"fmt"
	"net/netip"
	"testing"
	"time"
)

// FuzzPath runs what the helper will run: split a BPF buffer, parse each frame,
// give its payload to the DNS and TLS parsers, and put what they find in a name
// map. Whatever the bytes are, nothing panics, every name is a valid host name,
// and the map and its queue stay inside their bounds.
func FuzzPath(f *testing.F) {
	dnsUDP := eth(0x0800, false, ip4(17, udpSeg(53, 40000, aResponse()), 0, 0, 0))
	dnsCN := eth(0x0800, false, ip4(17, udpSeg(53, 40000, cnameResponse()), 0, 0, 0))
	dnsQ := eth(0x0800, false, ip4(17, udpSeg(40000, 53, queryMsg(0x0100, "a.test", 1)), 0, 0, 0))
	msg := aResponse()
	dnsTCP := eth(0x0800, false, ip4(6, tcpSeg(53, 40000, append([]byte{byte(len(msg) >> 8), byte(len(msg))}, msg...), 0), 0, 0, 0))
	tls := eth(0x0800, false, ip4(6, tcpSeg(40000, 443, bigHello(true)[:1460], 0), 0, 0, 0))
	for _, fr := range [][]byte{dnsUDP, dnsCN, dnsQ, dnsTCP, tls} {
		f.Add(append(bpfRec(fr, len(fr)), bpfRec(fr, len(fr))...), DLT_EN10MB)
	}
	f.Add(bpfRec(append([]byte{2, 0, 0, 0}, ip4(17, udpSeg(53, 1, aResponse()), 0, 0, 0)...), 0), DLT_NULL)
	f.Add([]byte{}, DLT_RAW)
	f.Fuzz(func(t *testing.T, buf []byte, lt int) {
		var m NameMap
		var q Queries
		now := time.Unix(1000, 0)
		add := func(name string, a netip.Addr) {
			if !validHost(name) {
				t.Fatalf("bad name %q", name)
			}
			m.Add(name, a, now)
			now = now.Add(time.Millisecond)
		}
		for _, rec := range SplitBPF(buf) {
			if len(rec) < 14 {
				continue
			}
			// the bpf header says the link type of the reader, not the record
			p, ok := ParseFrame(rec, lt)
			if !ok {
				continue
			}
			if got, id, qn, qt, ok := ParseDNSAnswer(p.Payload); ok {
				if !q.Match(netip.AddrPortFrom(p.SrcIP, p.SrcPort), p.DstPort, id, qn, qt, now) {
					_ = got // not an answer to a query we saw: the helper drops it; the parser result is still checked
				}
				for _, a := range got {
					add(a.Name, a.Addr)
				}
			}
			if id, qn, qt, ok := ParseDNSQuery(p.Payload); ok {
				q.Sent(netip.AddrPortFrom(p.DstIP, p.DstPort), p.SrcPort, id, qn, qt, now)
			}
			if got, _, _, _, ok := ParseDNSTCP(p.Payload); ok {
				for _, a := range got {
					add(a.Name, a.Addr)
				}
			}
			if s, ok := ParseClientHelloSNI(p.Payload); ok {
				add(s, p.DstIP)
			}
		}
		if m.Len() > nameMapMax || len(m.queue) > 2*nameMapMax {
			t.Fatalf("map %d, queue %d", m.Len(), len(m.queue))
		}
		if q.Len() > queriesMax || len(q.queue) > 2*queriesMax+64 {
			t.Fatalf("queries %d, queue %d", q.Len(), len(q.queue))
		}
	})
}

// The bounds hold under a long run of the same kind of traffic the fuzz target
// feeds, which no single fuzz input can produce.
func TestPathBounds(t *testing.T) {
	var m NameMap
	now := time.Unix(1000, 0)
	for i := 0; i < 30000; i++ {
		d := newDNS(respOK, 1, 1).name(fmt.Sprintf("h%d.example", i%97)).question(1)
		d.ptr(12).rr(1, 60, 4).raw(10, byte(i>>16), byte(i>>8), byte(i))
		fr := eth(0x0800, false, ip4(17, udpSeg(53, 40000, d.b), 0, 0, 0))
		for _, rec := range SplitBPF(bpfRec(fr, len(fr))) {
			p, ok := ParseFrame(rec, DLT_EN10MB)
			if !ok {
				t.Fatal("frame refused")
			}
			got, _, _, _, ok := ParseDNSAnswer(p.Payload)
			if !ok {
				t.Fatal("answer refused")
			}
			for _, a := range got {
				m.Add(a.Name, a.Addr, now)
			}
		}
		now = now.Add(time.Millisecond)
	}
	if m.Len() != nameMapMax || len(m.queue) > 2*nameMapMax {
		t.Fatalf("map %d, queue %d", m.Len(), len(m.queue))
	}
}
