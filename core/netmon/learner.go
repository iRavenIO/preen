package netmon

import (
	"encoding/binary"
	"net/netip"
	"time"
)

const (
	portDNS   = 53
	portHTTPS = 443
)

// Learner turns packets into names (phase 3, section 10). It keeps the queries
// the Mac sent and the names it learned; it never keeps a payload. Safe for
// several goroutines.
type Learner struct {
	Queries *Queries
	Names   *NameMap
	// Local says whether an address is the Mac's own.
	Local func(netip.Addr) bool
}

// NewLearner makes a learner with empty queries and names.
func NewLearner(local func(netip.Addr) bool) *Learner {
	return &Learner{Queries: &Queries{}, Names: &NameMap{}, Local: local}
}

// Dir is the direction of a frame, worked out from the link, never from the
// addresses inside the packet alone.
type Dir int

const (
	// DirOut is a frame the Mac sent.
	DirOut Dir = iota + 1
	// DirIn is a frame sent to the Mac.
	DirIn
	// DirLoop is a frame on a loopback interface: the Mac to itself.
	DirLoop
)

// local says whether a is the Mac's own address. A loopback address counts
// only on a loopback interface.
func (l *Learner) local(a netip.Addr, dir Dir) bool {
	if !a.IsValid() {
		return false
	}
	a = a.Unmap()
	if a.IsLoopback() {
		return dir == DirLoop
	}
	return l.Local != nil && l.Local(a)
}

// Handle reads one packet, in this order: an outgoing DNS query is held; a
// DNS answer to the Mac counts only when it matches a held query, and then
// each of its addresses gets the question's name; the server name of an
// outgoing TLS hello to port 443 is the name of its destination. Anything else
// is dropped. A query and a hello count only on a frame the Mac sent (dir
// DirOut or DirLoop), an answer only on a frame sent to it (DirIn or DirLoop);
// the address checks apply as well.
func (l *Learner) Handle(p Packet, dir Dir, now time.Time) {
	if p.Proto != "udp" && p.Proto != "tcp" {
		return
	}
	out := dir == DirOut || dir == DirLoop
	in := dir == DirIn || dir == DirLoop
	switch {
	case out && p.DstPort == portDNS && l.local(p.SrcIP, dir):
		msg, ok := dnsMessage(p)
		if !ok {
			return
		}
		txid, qname, qtype, ok := ParseDNSQuery(msg)
		if !ok {
			return
		}
		l.Queries.Sent(netip.AddrPortFrom(p.DstIP, portDNS), p.SrcPort, txid, qname, qtype, now)
	case in && p.SrcPort == portDNS && l.local(p.DstIP, dir):
		var (
			ans   []NameAddr
			txid  uint16
			qname string
			qtype uint16
			ok    bool
		)
		if p.Proto == "tcp" {
			ans, txid, qname, qtype, ok = ParseDNSTCP(p.Payload)
		} else {
			ans, txid, qname, qtype, ok = ParseDNSAnswer(p.Payload)
		}
		if !ok || !l.Queries.Match(netip.AddrPortFrom(p.SrcIP, portDNS), p.DstPort, txid, qname, qtype, now) {
			return
		}
		for _, a := range ans {
			l.Names.Add(qname, a.Addr, now) // the question's name, never a CNAME target
		}
	case out && p.Proto == "tcp" && p.DstPort == portHTTPS && len(p.Payload) > 0 && l.local(p.SrcIP, dir):
		if name, ok := ParseClientHelloSNI(p.Payload); ok {
			l.Names.Add(name, p.DstIP, now)
		}
	}
}

// dnsMessage is the DNS message of a query packet: the UDP payload, or the
// one whole message after the 2-byte length of DNS over TCP.
func dnsMessage(p Packet) ([]byte, bool) {
	if p.Proto == "udp" {
		return p.Payload, true
	}
	if len(p.Payload) < 2 {
		return nil, false
	}
	n := int(binary.BigEndian.Uint16(p.Payload))
	if n > len(p.Payload)-2 {
		return nil, false
	}
	return p.Payload[2 : 2+n], true
}
