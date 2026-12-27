package netmon

import (
	"encoding/binary"
	"net/netip"
)

// BPF link types that ParseFrame reads.
const (
	DLT_NULL   = 0
	DLT_EN10MB = 1
	DLT_RAW    = 12
	DLT_LOOP   = 108
)

// Packet is the part of a frame that the monitor reads. Payload is a
// sub-slice of the frame, never longer than the transport payload.
type Packet struct {
	SrcIP, DstIP     netip.Addr
	Proto            string // "tcp" or "udp"
	SrcPort, DstPort uint16
	Payload          []byte
}

// ParseFrame reads one captured frame of the given BPF link type. It accepts
// IPv4 (not a fragment) and IPv6 (at most a hop-by-hop header) carrying TCP or
// UDP, and gives false for everything else and for any damaged header.
func ParseFrame(frame []byte, linkType int) (Packet, bool) {
	switch linkType {
	case DLT_EN10MB:
		if len(frame) < 14 {
			return Packet{}, false
		}
		et := binary.BigEndian.Uint16(frame[12:])
		rest := frame[14:]
		if et == 0x8100 {
			if len(rest) < 4 {
				return Packet{}, false
			}
			et = binary.BigEndian.Uint16(rest[2:])
			rest = rest[4:]
		}
		switch et {
		case 0x0800:
			return parseIPv4(rest)
		case 0x86DD:
			return parseIPv6(rest)
		}
		return Packet{}, false
	case DLT_NULL, DLT_LOOP:
		if len(frame) < 5 {
			return Packet{}, false
		}
		var fam uint32
		if linkType == DLT_NULL {
			fam = binary.LittleEndian.Uint32(frame) // host order; every supported Mac is little-endian
		} else {
			fam = binary.BigEndian.Uint32(frame)
		}
		rest := frame[4:]
		switch fam {
		case 2: // AF_INET
			return parseIPv4(rest)
		case 24, 28, 30: // AF_INET6 on the BSDs and macOS
			return parseIPv6(rest)
		}
		return Packet{}, false
	case DLT_RAW:
		if len(frame) < 1 {
			return Packet{}, false
		}
		switch frame[0] >> 4 {
		case 4:
			return parseIPv4(frame)
		case 6:
			return parseIPv6(frame)
		}
	}
	return Packet{}, false
}

func parseIPv4(b []byte) (Packet, bool) {
	if len(b) < 20 || b[0]>>4 != 4 {
		return Packet{}, false
	}
	ihl := int(b[0]&0x0F) * 4
	if ihl < 20 || ihl > len(b) {
		return Packet{}, false
	}
	total := int(binary.BigEndian.Uint16(b[2:]))
	if total < ihl {
		return Packet{}, false
	}
	if binary.BigEndian.Uint16(b[6:])&0x3FFF != 0 { // more fragments, or an offset
		return Packet{}, false
	}
	if total > len(b) {
		total = len(b) // a capture cut short
	}
	p := Packet{
		SrcIP: netip.AddrFrom4([4]byte(b[12:16])),
		DstIP: netip.AddrFrom4([4]byte(b[16:20])),
	}
	return transport(p, b[9], b[ihl:total])
}

func parseIPv6(b []byte) (Packet, bool) {
	if len(b) < 40 || b[0]>>4 != 6 {
		return Packet{}, false
	}
	plen := int(binary.BigEndian.Uint16(b[4:]))
	end := 40 + plen
	if end > len(b) {
		end = len(b)
	}
	next := b[6]
	body := b[40:end]
	if next == 0 { // hop-by-hop, the only extension header accepted
		if len(body) < 8 {
			return Packet{}, false
		}
		hl := (int(body[1]) + 1) * 8
		if hl > len(body) {
			return Packet{}, false
		}
		next = body[0]
		body = body[hl:]
	}
	p := Packet{
		SrcIP: netip.AddrFrom16([16]byte(b[8:24])),
		DstIP: netip.AddrFrom16([16]byte(b[24:40])),
	}
	return transport(p, next, body)
}

func transport(p Packet, proto byte, b []byte) (Packet, bool) {
	switch proto {
	case 17:
		if len(b) < 8 {
			return Packet{}, false
		}
		ul := int(binary.BigEndian.Uint16(b[4:]))
		if ul < 8 {
			return Packet{}, false
		}
		if ul > len(b) {
			ul = len(b)
		}
		p.Proto = "udp"
		p.SrcPort = binary.BigEndian.Uint16(b)
		p.DstPort = binary.BigEndian.Uint16(b[2:])
		p.Payload = b[8:ul:ul]
		return p, true
	case 6:
		if len(b) < 20 {
			return Packet{}, false
		}
		off := int(b[12]>>4) * 4
		if off < 20 || off > len(b) {
			return Packet{}, false
		}
		p.Proto = "tcp"
		p.SrcPort = binary.BigEndian.Uint16(b)
		p.DstPort = binary.BigEndian.Uint16(b[2:])
		p.Payload = b[off:len(b):len(b)]
		return p, true
	}
	return Packet{}, false
}

const bpfHdrMin = 18 // timeval32 (8), caplen (4), datalen (4), hdrlen (2)

func bpfWordAlign(n uint64) uint64 { return (n + 3) &^ 3 }

// SplitBPF walks the records of one read from a BPF device and returns the
// captured frame of each, as sub-slices of buf. A record whose header or
// length does not fit in what remains ends the walk; the records before it
// are returned.
func SplitBPF(buf []byte) [][]byte {
	var out [][]byte
	for _, r := range splitBPF(buf, false) {
		out = append(out, r.frame)
	}
	return out
}

// bpfRecord is one captured frame. sent is set only with the extended header.
type bpfRecord struct {
	frame []byte
	sent  bool
}

// splitBPF is SplitBPF; with ext each record has the extended header, and one
// too short to hold its flags ends the walk.
func splitBPF(buf []byte, ext bool) []bpfRecord {
	min := uint64(bpfHdrMin)
	if ext {
		min = bpfExtFlagsAt + 1
	}
	var out []bpfRecord
	pos := uint64(0)
	n := uint64(len(buf))
	for pos+min <= n {
		caplen := uint64(binary.LittleEndian.Uint32(buf[pos+8:]))
		hdrlen := uint64(binary.LittleEndian.Uint16(buf[pos+16:]))
		if hdrlen < min {
			break
		}
		start := pos + hdrlen
		end := start + caplen
		if start > n || end > n {
			break
		}
		r := bpfRecord{frame: buf[start:end:end]}
		if ext {
			r.sent = buf[pos+bpfExtFlagsAt]&bpfExtDirOut != 0
		}
		out = append(out, r)
		pos += bpfWordAlign(hdrlen + caplen)
	}
	return out
}
