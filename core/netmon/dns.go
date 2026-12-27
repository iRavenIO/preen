// Package netmon reads what the network monitor needs: the open sockets of
// processes, and, from packets the root helper hands it, the host names that
// DNS answers and TLS hellos carry. Every parser here treats its input as
// hostile: each length is checked against what remains, nothing allocates more
// than the input holds, and anything malformed is refused whole. No parser
// keeps or returns packet content other than a host name and an address.
package netmon

import (
	"encoding/binary"
	"net/netip"
)

// NameAddr is one answer: an address that a DNS server gave for a name.
type NameAddr struct {
	Name string
	Addr netip.Addr
	TTL  uint32
}

const (
	maxNameLen   = 253
	maxLabelLen  = 63
	maxDNSJumps  = 32
	dnsHeaderLen = 12
	maxCNAMEHops = 16

	dnsTypeA     = 1
	dnsTypeCNAME = 5
	dnsTypeAAAA  = 28
	dnsClassIN   = 1
)

// hostChar says whether b may appear in a name that Preen shows: a letter, a
// digit, a hyphen or an underscore (SRV and service names use it). Upper case
// letters are accepted here and folded to lower case by the caller.
func hostChar(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || b == '-' || b == '_'
}

func lower(b byte) byte {
	if b >= 'A' && b <= 'Z' {
		return b + 'a' - 'A'
	}
	return b
}

// decodeName reads the name at off into buf, lower-cased and without a
// trailing dot, and returns its length and the offset just after the name where
// it started (after the first compression pointer, if any). A pointer must
// point backwards, to before its own position and after the header, and at
// most maxDNSJumps pointers are followed. It allocates nothing.
func decodeName(pkt []byte, off int, buf *[maxNameLen]byte) (int, int, bool) {
	n := 0
	next := -1
	jumps := 0
	pos := off
	for {
		if pos < 0 || pos >= len(pkt) {
			return 0, 0, false
		}
		c := int(pkt[pos])
		switch c & 0xC0 {
		case 0x00:
			if c == 0 {
				if next < 0 {
					next = pos + 1
				}
				return n, next, true
			}
			if c > maxLabelLen || pos+1+c > len(pkt) {
				return 0, 0, false
			}
			add := c
			if n > 0 {
				add++
			}
			if n+add > maxNameLen {
				return 0, 0, false
			}
			if n > 0 {
				buf[n] = '.'
				n++
			}
			for i := 0; i < c; i++ {
				b := pkt[pos+1+i]
				if !hostChar(b) {
					return 0, 0, false
				}
				buf[n] = lower(b)
				n++
			}
			pos += 1 + c
		case 0xC0:
			if pos+2 > len(pkt) {
				return 0, 0, false
			}
			target := int(binary.BigEndian.Uint16(pkt[pos:]) & 0x3FFF)
			if target >= pos || target < dnsHeaderLen {
				return 0, 0, false
			}
			jumps++
			if jumps > maxDNSJumps {
				return 0, 0, false
			}
			if next < 0 {
				next = pos + 2
			}
			pos = target
		default:
			return 0, 0, false
		}
	}
}

// readName is decodeName that returns the name as a string.
func readName(pkt []byte, off int) (string, int, bool) {
	var buf [maxNameLen]byte
	n, next, ok := decodeName(pkt, off, &buf)
	if !ok {
		return "", 0, false
	}
	return string(buf[:n]), next, true
}

// rrAt is one resource record: where its data lies and what it says. Its owner
// name is left in the buffer that readRR was given.
type rrAt struct {
	ownerLen   int
	typ, class uint16
	ttl        uint32
	rd, end    int
}

// readRR reads the record at off. The owner name lands in buf.
func readRR(pkt []byte, off int, buf *[maxNameLen]byte) (rrAt, bool) {
	n, o, ok := decodeName(pkt, off, buf)
	if !ok || o+10 > len(pkt) {
		return rrAt{}, false
	}
	rdlen := int(binary.BigEndian.Uint16(pkt[o+8:]))
	if o+10+rdlen > len(pkt) {
		return rrAt{}, false
	}
	return rrAt{
		ownerLen: n,
		typ:      binary.BigEndian.Uint16(pkt[o:]),
		class:    binary.BigEndian.Uint16(pkt[o+2:]),
		ttl:      binary.BigEndian.Uint32(pkt[o+4:]),
		rd:       o + 10,
		end:      o + 10 + rdlen,
	}, true
}

// ParseDNSAnswer reads a DNS message (no UDP or IP header). It accepts only a
// response with one question, class IN, and RCODE 0. It returns the A and AAAA
// answers that the question's name leads to, directly or through a chain of
// CNAME records inside the message, each named by the question's name, and
// with them the transaction ID and the question's name and type, so that the
// caller can match the response to a query it saw (see Queries). A message that
// is malformed anywhere in its question or answer section is refused whole.
// Names are compared as bytes in buffers on the stack: no string is built per
// answer.
func ParseDNSAnswer(pkt []byte) (ans []NameAddr, txid uint16, qname string, qtype uint16, ok bool) {
	if len(pkt) < dnsHeaderLen {
		return nil, 0, "", 0, false
	}
	flags := binary.BigEndian.Uint16(pkt[2:])
	if flags&0x8000 == 0 || flags&0x7800 != 0 || flags&0x000F != 0 {
		return nil, 0, "", 0, false
	}
	if binary.BigEndian.Uint16(pkt[4:]) != 1 {
		return nil, 0, "", 0, false
	}
	an := int(binary.BigEndian.Uint16(pkt[6:]))
	var qbuf [maxNameLen]byte
	qn, off, good := decodeName(pkt, dnsHeaderLen, &qbuf)
	if !good || qn == 0 || off+4 > len(pkt) {
		return nil, 0, "", 0, false
	}
	qt := binary.BigEndian.Uint16(pkt[off:])
	if binary.BigEndian.Uint16(pkt[off+2:]) != dnsClassIN {
		return nil, 0, "", 0, false
	}
	off += 4
	// An answer takes at least 11 bytes, so the count is bounded by the packet.
	if an > (len(pkt)-off)/11 {
		return nil, 0, "", 0, false
	}
	first := off

	// Pass 1: every record must be well formed.
	var buf, tbuf [maxNameLen]byte
	for i := 0; i < an; i++ {
		r, good := readRR(pkt, off, &buf)
		if !good {
			return nil, 0, "", 0, false
		}
		off = r.end
		if r.class != dnsClassIN {
			continue
		}
		switch r.typ {
		case dnsTypeCNAME:
			tn, e, good := decodeName(pkt, r.rd, &tbuf)
			if !good || e != r.end || tn == 0 {
				return nil, 0, "", 0, false
			}
		case dnsTypeA:
			if r.end-r.rd != 4 {
				return nil, 0, "", 0, false
			}
		case dnsTypeAAAA:
			if r.end-r.rd != 16 {
				return nil, 0, "", 0, false
			}
		}
	}

	// Pass 2: the names the question leads to: itself and each CNAME target in
	// turn. The first CNAME of an owner counts.
	var reach [maxCNAMEHops + 1][maxNameLen]byte
	var reachLen [maxCNAMEHops + 1]int
	copy(reach[0][:], qbuf[:qn])
	reachLen[0] = qn
	count := 1
	cur := 0
chain:
	for hop := 0; hop < maxCNAMEHops; hop++ {
		off = first
		found := false
		for i := 0; i < an && !found; i++ {
			r, _ := readRR(pkt, off, &buf)
			off = r.end
			if r.class != dnsClassIN || r.typ != dnsTypeCNAME ||
				string(buf[:r.ownerLen]) != string(reach[cur][:reachLen[cur]]) {
				continue
			}
			tn, _, _ := decodeName(pkt, r.rd, &tbuf)
			for j := 0; j < count; j++ {
				if string(tbuf[:tn]) == string(reach[j][:reachLen[j]]) {
					break chain // a loop
				}
			}
			copy(reach[count][:], tbuf[:tn])
			reachLen[count] = tn
			cur = count
			count++
			found = true
		}
		if !found {
			break
		}
	}

	// Pass 3: the addresses whose owner the question leads to.
	qs := string(qbuf[:qn])
	off = first
	for i := 0; i < an; i++ {
		r, _ := readRR(pkt, off, &buf)
		off = r.end
		if r.class != dnsClassIN || (r.typ != dnsTypeA && r.typ != dnsTypeAAAA) {
			continue
		}
		on := false
		for j := 0; j < count; j++ {
			if string(buf[:r.ownerLen]) == string(reach[j][:reachLen[j]]) {
				on = true
				break
			}
		}
		if !on {
			continue
		}
		var a netip.Addr
		if r.typ == dnsTypeA {
			a = netip.AddrFrom4([4]byte(pkt[r.rd:r.end]))
		} else {
			a = netip.AddrFrom16([16]byte(pkt[r.rd:r.end]))
		}
		ans = append(ans, NameAddr{Name: qs, Addr: a, TTL: r.ttl})
	}
	return ans, binary.BigEndian.Uint16(pkt), qs, qt, true
}

// ParseDNSTCP reads a DNS message that starts with the 2-byte length that DNS
// over TCP puts in front. The whole message must lie inside the segment;
// anything after it is ignored. Then it is ParseDNSAnswer.
func ParseDNSTCP(payload []byte) ([]NameAddr, uint16, string, uint16, bool) {
	if len(payload) < 2 {
		return nil, 0, "", 0, false
	}
	l := int(binary.BigEndian.Uint16(payload))
	if l < dnsHeaderLen || l > len(payload)-2 {
		return nil, 0, "", 0, false
	}
	return ParseDNSAnswer(payload[2 : 2+l])
}

// ParseDNSQuery reads an outgoing query: QR 0, opcode 0, one question of class
// IN, no answers. It returns the transaction ID and the question's name (lower
// case) and type, for Queries.Sent.
func ParseDNSQuery(pkt []byte) (txid uint16, qname string, qtype uint16, ok bool) {
	if len(pkt) < dnsHeaderLen {
		return 0, "", 0, false
	}
	flags := binary.BigEndian.Uint16(pkt[2:])
	if flags&0x8000 != 0 || flags&0x7800 != 0 {
		return 0, "", 0, false
	}
	if binary.BigEndian.Uint16(pkt[4:]) != 1 || binary.BigEndian.Uint16(pkt[6:]) != 0 {
		return 0, "", 0, false
	}
	var buf [maxNameLen]byte
	n, off, good := decodeName(pkt, dnsHeaderLen, &buf)
	if !good || n == 0 || off+4 > len(pkt) || binary.BigEndian.Uint16(pkt[off+2:]) != dnsClassIN {
		return 0, "", 0, false
	}
	return binary.BigEndian.Uint16(pkt), string(buf[:n]), binary.BigEndian.Uint16(pkt[off:]), true
}
