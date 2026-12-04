package netmon

import (
	"encoding/binary"
	"testing"
)

// runFilter runs a classic BPF program as the kernel does, for the
// instructions Filter uses. A load outside the frame returns 0, as in the
// kernel; it never reads out of range. An unknown instruction or a jump out of
// the program fails the test.
func runFilter(t *testing.T, prog []FilterInsn, frame []byte) uint32 {
	t.Helper()
	var a, x uint32
	n := uint32(len(frame))
	load := func(at uint32, size uint32) (uint32, bool) {
		if at > n || size > n-at {
			return 0, false
		}
		switch size {
		case 4:
			return binary.BigEndian.Uint32(frame[at:]), true
		case 2:
			return uint32(binary.BigEndian.Uint16(frame[at:])), true
		}
		return uint32(frame[at]), true
	}
	for pc := 0; pc < len(prog); pc++ {
		in := prog[pc]
		jump := func(cond bool) {
			if cond {
				pc += int(in.Jt)
			} else {
				pc += int(in.Jf)
			}
		}
		var ok bool
		switch in.Code {
		case bpfLdWAbs:
			if a, ok = load(in.K, 4); !ok {
				return 0
			}
		case bpfLdHAbs:
			if a, ok = load(in.K, 2); !ok {
				return 0
			}
		case bpfLdBAbs:
			if a, ok = load(in.K, 1); !ok {
				return 0
			}
		case bpfLdHInd:
			if a, ok = load(x+in.K, 2); !ok || x+in.K < x {
				return 0
			}
		case bpfLdLen:
			a = n
		case bpfLdxMsh:
			b, ok := load(in.K, 1)
			if !ok {
				return 0
			}
			x = 4 * (b & 0xf)
		case bpfAddK:
			a += in.K
		case bpfTax:
			x = a
		case bpfJeqK:
			jump(a == in.K)
		case bpfJgeX:
			jump(a >= x)
		case bpfJsetK:
			jump(a&in.K != 0)
		case bpfRetK:
			return in.K
		default:
			t.Fatalf("instruction %#x at %d is not known", in.Code, pc)
		}
	}
	t.Fatal("the program ran off its end")
	return 0
}

func mustFilter(t *testing.T, link int) []FilterInsn {
	t.Helper()
	p, ok := Filter(link)
	if !ok || len(p) == 0 {
		t.Fatalf("no filter for link %d", link)
	}
	for i, in := range p {
		if in.Code&0x07 == 0x05 && (i+1+int(in.Jt) >= len(p) || i+1+int(in.Jf) >= len(p)) {
			t.Fatalf("instruction %d jumps out of the program", i)
		}
	}
	if last := p[len(p)-1]; last.Code != bpfRetK {
		t.Fatal("the program does not end with a return")
	}
	return p
}

func nullLink(family uint32, l3 []byte) []byte {
	return append(binary.LittleEndian.AppendUint32(nil, family), l3...)
}

func wantFilter(t *testing.T, link int, frame []byte, want uint32, what string) {
	t.Helper()
	if got := runFilter(t, mustFilter(t, link), frame); got != want {
		t.Errorf("%s: filter gave %d, want %d", what, got, want)
	}
}

func TestFilterAcceptsDNSUDPv4(t *testing.T) {
	q := queryMsg(0x0100, "example.com", 1)
	wantFilter(t, DLT_EN10MB, eth(0x0800, false, ip4(17, udpSeg(50000, 53, q), 0, 0, 0)), FilterSnapLen, "query")
	wantFilter(t, DLT_EN10MB, eth(0x0800, false, ip4(17, udpSeg(53, 50000, aResponse()), 2, 0x4000, 0)), FilterSnapLen, "answer, options, DF")
	wantFilter(t, DLT_EN10MB, eth(0x0800, false, ip4(17, udpSeg(53, 50000, aResponse()), 0, 0, 18)), FilterSnapLen, "padded frame")
}

func TestFilterAcceptsDNSTCPv6(t *testing.T) {
	wantFilter(t, DLT_EN10MB, eth(0x86DD, false, ip6(6, tcpSeg(50000, 53, []byte{0, 1, 2}, 0))), FilterSnapLen, "query")
	wantFilter(t, DLT_EN10MB, eth(0x86DD, false, ip6(6, tcpSeg(53, 50000, []byte{0, 1, 2}, 0))), FilterSnapLen, "answer")
	wantFilter(t, DLT_EN10MB, eth(0x86DD, false, ip6(17, udpSeg(53, 50000, aResponse()))), FilterSnapLen, "udp answer")
}

func TestFilterAcceptsTLSv4(t *testing.T) {
	wantFilter(t, DLT_EN10MB, eth(0x0800, false, ip4(6, tcpSeg(50443, 443, hello(sniExt("a.example")), 3), 0, 0, 0)), FilterSnapLen, "hello")
}

func TestFilterAcceptsTLSv6(t *testing.T) {
	wantFilter(t, DLT_EN10MB, eth(0x86DD, false, ip6(6, tcpSeg(50443, 443, hello(sniExt("a.example")), 0))), FilterSnapLen, "hello")
}

func TestFilterAcceptsOnNullLink(t *testing.T) {
	q := queryMsg(0x0100, "example.com", 1)
	wantFilter(t, DLT_NULL, nullLink(2, ip4(17, udpSeg(50000, 53, q), 0, 0, 0)), FilterSnapLen, "v4")
	for _, fam := range []uint32{24, 28, 30} {
		wantFilter(t, DLT_NULL, nullLink(fam, ip6(17, udpSeg(50000, 53, q))), FilterSnapLen, "v6")
	}
	wantFilter(t, DLT_NULL, nullLink(7, ip4(17, udpSeg(50000, 53, q), 0, 0, 0)), 0, "another family")
}

func TestFilterDropsHTTP(t *testing.T) {
	wantFilter(t, DLT_EN10MB, eth(0x0800, false, ip4(6, tcpSeg(50080, 80, []byte("GET / HTTP/1.1\r\n"), 0), 0, 0, 0)), 0, "v4")
	wantFilter(t, DLT_EN10MB, eth(0x86DD, false, ip6(6, tcpSeg(50080, 80, []byte("GET /"), 0))), 0, "v6")
	wantFilter(t, DLT_EN10MB, eth(0x0800, false, ip4(17, udpSeg(50000, 443, []byte("quic")), 0, 0, 0)), 0, "udp to 443")
	wantFilter(t, DLT_EN10MB, eth(0x86DD, false, ip6(17, udpSeg(50000, 443, []byte("quic")))), 0, "v6 udp to 443")
}

func TestFilterDropsInboundFrom443(t *testing.T) {
	wantFilter(t, DLT_EN10MB, eth(0x0800, false, ip4(6, tcpSeg(443, 50443, []byte("server hello"), 0), 0, 0, 0)), 0, "v4")
	wantFilter(t, DLT_EN10MB, eth(0x86DD, false, ip6(6, tcpSeg(443, 50443, []byte("server hello"), 0))), 0, "v6")
}

func TestFilterDropsFragment(t *testing.T) {
	q := queryMsg(0x0100, "example.com", 1)
	wantFilter(t, DLT_EN10MB, eth(0x0800, false, ip4(17, udpSeg(50000, 53, q), 0, 0x0001, 0)), 0, "offset 8")
	wantFilter(t, DLT_EN10MB, eth(0x0800, false, ip4(17, udpSeg(50000, 53, q), 0, 0x1FFF, 0)), 0, "last offset")
	// IPv6 with a fragment header (44) is not read.
	wantFilter(t, DLT_EN10MB, eth(0x86DD, false, ip6(44, append(make([]byte, 8), udpSeg(50000, 53, q)...))), 0, "v6 fragment")
}

func TestFilterDropsARP(t *testing.T) {
	wantFilter(t, DLT_EN10MB, eth(0x0806, false, make([]byte, 28)), 0, "arp")
	wantFilter(t, DLT_EN10MB, eth(0x0800, true, ip4(17, udpSeg(50000, 53, nil), 0, 0, 0)), 0, "vlan tag")
	wantFilter(t, DLT_EN10MB, eth(0x0800, false, ip4(1, make([]byte, 8), 0, 0, 0)), 0, "icmp")
}

func TestFilterDropsShortFrames(t *testing.T) {
	q := queryMsg(0x0100, "example.com", 1)
	frames := []struct {
		link  int
		frame []byte
	}{
		{DLT_EN10MB, eth(0x0800, false, ip4(17, udpSeg(50000, 53, q), 0, 0, 0))},
		{DLT_EN10MB, eth(0x0800, false, ip4(6, tcpSeg(50443, 443, hello(sniExt("a.example")), 2), 1, 0, 0))},
		{DLT_EN10MB, eth(0x86DD, false, ip6(17, udpSeg(53, 50000, aResponse())))},
		{DLT_EN10MB, eth(0x86DD, false, ip6(6, tcpSeg(50443, 443, []byte{22}, 0)))},
		{DLT_NULL, nullLink(2, ip4(17, udpSeg(50000, 53, q), 0, 0, 0))},
		{DLT_NULL, nullLink(30, ip6(17, udpSeg(50000, 53, q)))},
	}
	for i, f := range frames {
		prog := mustFilter(t, f.link)
		if runFilter(t, prog, f.frame) != FilterSnapLen {
			t.Fatalf("frame %d: the whole frame is not accepted", i)
		}
		for cut := 0; cut < len(f.frame); cut++ {
			if got := runFilter(t, prog, f.frame[:cut:cut]); got != 0 {
				t.Errorf("frame %d cut at %d: %d", i, cut, got)
			}
		}
	}
}

func TestFilterUnknownLinkRefused(t *testing.T) {
	for _, link := range []int{DLT_RAW, DLT_LOOP, 105, 127, -1} {
		if p, ok := Filter(link); ok || p != nil {
			t.Errorf("link %d: a filter", link)
		}
	}
}
