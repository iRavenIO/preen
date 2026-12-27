package netmon

import (
	"encoding/binary"
	"net/netip"
)

// sizeError is an error of the byte counts. Every one is ErrNoSizes for
// errors.Is. The parser keeps to the package's short import list, so it does
// not use package errors or fmt.
type sizeError struct{ why string }

func (e *sizeError) Error() string {
	if e.why == "" {
		return "netmon: the socket byte counts cannot be read"
	}
	return "netmon: the socket byte counts cannot be read: " + e.why
}

// Is makes every sizeError match ErrNoSizes.
func (e *sizeError) Is(target error) bool { return target == ErrNoSizes }

// ErrNoSizes means the per-socket byte counts could not be read or parsed.
// The caller leaves sizes out and says so once.
var ErrNoSizes error = &sizeError{}

func noSizes(why string) error { return &sizeError{why: why} }

func itoa(n uint64) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

// FlowKey names one socket by its protocol ("tcp" or "udp", as in Conn) and
// its two ends. The addresses follow the same rules as Conn: an IPv6 socket
// that speaks IPv4 has IPv4 addresses.
type FlowKey struct {
	Proto         string
	Local, Remote netip.AddrPort
}

// Bytes is what one socket received and sent since it was made.
type Bytes struct {
	In, Out uint64
}

// KeyOf is the FlowKey of a Conn.
func KeyOf(c Conn) FlowKey {
	return FlowKey{
		Proto:  c.Proto,
		Local:  netip.AddrPortFrom(c.LocalIP, c.LocalPort),
		Remote: netip.AddrPortFrom(c.RemoteIP, c.RemotePort),
	}
}

// The layout of the records of net.inet.tcp.pcblist_n and
// net.inet.udp.pcblist_n. The structures are private in xnu
// (bsd/netinet/in_pcb.h, struct xinpcb_n, xsocket_n, xsockstat_n, and
// struct data_stats in bsd/sys/socketvar.h), so they are not in the SDK.
// netstat (network_cmds, inet.c, protopr) walks the list the same way: a
// struct xinpgen first, then records that each start with a 32-bit length and
// a 32-bit kind, each rounded up to 8 bytes, and a struct xinpgen last.
// Checked by a read-only read of this Mac (macOS 27.2.1): xinpcb_n is 104
// bytes and packed to 4, xsockstat_n is 136 bytes (4 traffic classes of 32).
const (
	xinpgenLen = 24

	xsoSocket = 0x001
	xsoRcvbuf = 0x002
	xsoSndbuf = 0x004
	xsoStats  = 0x008
	xsoInpcb  = 0x010
	xsoTcpcb  = 0x020

	// The kinds netstat waits for before it prints one socket.
	allKindsInp = xsoSocket | xsoRcvbuf | xsoSndbuf | xsoStats | xsoInpcb
	allKindsTCP = allKindsInp | xsoTcpcb

	// xinpcb_n: inp_fport at 16, inp_lport at 18 (network order), inp_vflag
	// at 44, the foreign address at 48 and the local one at 64 (16 bytes each;
	// an IPv4 address is the last 4 of them).
	inpFport   = 16
	inpLport   = 18
	inpVflag   = 44
	inpFaddr   = 48
	inpLaddr   = 64
	inpMinLen  = 80
	inpIPv4    = 0x1
	inpIPv6    = 0x2
	statsHead  = 8
	statsClass = 32 // rxpackets, rxbytes, txpackets, txbytes
	statsMaxTC = 16

	// maxPCBRecords bounds the work of one parse.
	maxPCBRecords = 1 << 20
)

func roundUp8(n uint64) uint64 { return (n + 7) &^ 7 }

type pcbGroup struct {
	kinds   uint32
	key     FlowKey
	keyOK   bool
	bytes   Bytes
	statsOK bool
}

// parsePCBList reads one pcblist_n buffer. proto is "tcp" or "udp". A socket
// is kept when its record set is complete, it has a remote address, and its
// byte counts were read. A key seen twice is dropped, as its counts cannot be
// told apart. A record whose length does not fit, a buffer cut short, or a
// buffer without its closing header is refused with ErrNoSizes. A record of
// an unknown kind is skipped.
func parsePCBList(b []byte, proto string) (map[FlowKey]Bytes, error) {
	var want uint32
	switch proto {
	case "tcp":
		want = allKindsTCP
	case "udp":
		want = allKindsInp
	default:
		return nil, noSizes("unknown protocol " + proto)
	}
	size := uint64(len(b))
	if size < xinpgenLen {
		return nil, noSizes("the list is cut short")
	}
	if l := binary.LittleEndian.Uint32(b); l != xinpgenLen {
		return nil, noSizes("the list header has length " + itoa(uint64(l)))
	}
	out := map[FlowKey]Bytes{}
	twice := map[FlowKey]bool{}
	var g pcbGroup
	off := uint64(xinpgenLen)
	for n := 0; ; n++ {
		if n > maxPCBRecords {
			return nil, noSizes("too many records")
		}
		if off+8 > size {
			return nil, noSizes("the list is cut short")
		}
		l := uint64(binary.LittleEndian.Uint32(b[off:]))
		kind := binary.LittleEndian.Uint32(b[off+4:])
		if l == xinpgenLen && off+l == size {
			break // the closing xinpgen
		}
		if l < 8 {
			return nil, noSizes("a record has length " + itoa(l))
		}
		if off+l > size {
			return nil, noSizes("a record runs past the end")
		}
		rec := b[off : off+l]
		switch kind {
		case xsoSocket, xsoRcvbuf, xsoSndbuf, xsoStats, xsoInpcb, xsoTcpcb:
			if g.kinds&kind != 0 {
				// A kind seen twice starts a new socket; the incomplete one is
				// dropped.
				g = pcbGroup{}
			}
			g.kinds |= kind
			if err := g.read(kind, rec, proto); err != nil {
				return nil, err
			}
			if g.kinds == want {
				if g.keyOK && g.statsOK {
					if _, dup := out[g.key]; dup || twice[g.key] {
						delete(out, g.key)
						twice[g.key] = true
					} else {
						out[g.key] = g.bytes
					}
				}
				g = pcbGroup{}
			}
		}
		next := off + roundUp8(l)
		if next > size {
			// The padding of the last record runs past the end.
			return nil, noSizes("the list is cut short")
		}
		off = next
	}
	return out, nil
}

func (g *pcbGroup) read(kind uint32, rec []byte, proto string) error {
	switch kind {
	case xsoInpcb:
		if len(rec) < inpMinLen {
			return noSizes("an address record has length " + itoa(uint64(len(rec))))
		}
		fport := binary.BigEndian.Uint16(rec[inpFport:])
		lport := binary.BigEndian.Uint16(rec[inpLport:])
		vflag := rec[inpVflag]
		var l, f [16]byte
		var v6 bool
		switch {
		case vflag&inpIPv6 != 0:
			copy(f[:], rec[inpFaddr:inpFaddr+16])
			copy(l[:], rec[inpLaddr:inpLaddr+16])
			v6 = true
		case vflag&inpIPv4 != 0:
			copy(f[:4], rec[inpFaddr+12:inpFaddr+16])
			copy(l[:4], rec[inpLaddr+12:inpLaddr+16])
		default:
			return nil
		}
		_, lip, rip := addrsOf(l, f, v6)
		if rip.IsUnspecified() || fport == 0 {
			return nil
		}
		g.key = FlowKey{
			Proto:  proto,
			Local:  netip.AddrPortFrom(lip, lport),
			Remote: netip.AddrPortFrom(rip, fport),
		}
		g.keyOK = true
	case xsoStats:
		if len(rec) < statsHead+statsClass || (len(rec)-statsHead)%statsClass != 0 {
			return noSizes("a count record has length " + itoa(uint64(len(rec))))
		}
		classes := (len(rec) - statsHead) / statsClass
		if classes > statsMaxTC {
			return noSizes("a count record has " + itoa(uint64(classes)) + " classes")
		}
		var in, out uint64
		for i := 0; i < classes; i++ {
			c := rec[statsHead+i*statsClass:]
			in += binary.LittleEndian.Uint64(c[8:])
			out += binary.LittleEndian.Uint64(c[24:])
		}
		g.bytes = Bytes{In: in, Out: out}
		g.statsOK = true
	}
	return nil
}
