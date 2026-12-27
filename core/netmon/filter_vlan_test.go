package netmon

import (
	"slices"
	"testing"
)

// vlanCase is one frame the filter tests run, written untagged. The tagged
// copy has one 0x8100 tag put in after the addresses.
type vlanCase struct {
	name string
	et   uint16
	l3   []byte
	want uint32 // what the filter gives for the untagged frame
}

func vlanCases() []vlanCase {
	q := queryMsg(0x0100, "example.com", 1)
	return []vlanCase{
		{"v4 udp query", 0x0800, ip4(17, udpSeg(50000, 53, q), 0, 0, 0), FilterSnapLen},
		{"v4 udp answer, options, DF", 0x0800, ip4(17, udpSeg(53, 50000, aResponse()), 2, 0x4000, 0), FilterSnapLen},
		{"v4 udp padded", 0x0800, ip4(17, udpSeg(53, 50000, aResponse()), 0, 0, 18), FilterSnapLen},
		{"v4 tcp dns", 0x0800, ip4(6, tcpSeg(50000, 53, []byte{0, 1, 2}, 0), 0, 0, 0), FilterSnapLen},
		{"v4 tls hello", 0x0800, ip4(6, tcpSeg(50443, 443, hello(sniExt("a.example")), 3), 0, 0, 0), FilterSnapLen},
		{"v6 tcp dns query", 0x86DD, ip6(6, tcpSeg(50000, 53, []byte{0, 1, 2}, 0)), FilterSnapLen},
		{"v6 tcp dns answer", 0x86DD, ip6(6, tcpSeg(53, 50000, []byte{0, 1, 2}, 0)), FilterSnapLen},
		{"v6 udp answer", 0x86DD, ip6(17, udpSeg(53, 50000, aResponse())), FilterSnapLen},
		{"v6 tls hello", 0x86DD, ip6(6, tcpSeg(50443, 443, hello(sniExt("a.example")), 0)), FilterSnapLen},
		{"v4 http", 0x0800, ip4(6, tcpSeg(50080, 80, []byte("GET / HTTP/1.1\r\n"), 0), 0, 0, 0), 0},
		{"v6 http", 0x86DD, ip6(6, tcpSeg(50080, 80, []byte("GET /"), 0)), 0},
		{"v4 udp to 443", 0x0800, ip4(17, udpSeg(50000, 443, []byte("quic")), 0, 0, 0), 0},
		{"v6 udp to 443", 0x86DD, ip6(17, udpSeg(50000, 443, []byte("quic"))), 0},
		{"v4 from 443", 0x0800, ip4(6, tcpSeg(443, 50443, []byte("server hello"), 0), 0, 0, 0), 0},
		{"v6 from 443", 0x86DD, ip6(6, tcpSeg(443, 50443, []byte("server hello"), 0)), 0},
		{"v4 fragment", 0x0800, ip4(17, udpSeg(50000, 53, q), 0, 0x0001, 0), 0},
		{"v4 last fragment", 0x0800, ip4(17, udpSeg(50000, 53, q), 0, 0x1FFF, 0), 0},
		{"v6 fragment header", 0x86DD, ip6(44, append(make([]byte, 8), udpSeg(50000, 53, q)...)), 0},
		{"arp", 0x0806, make([]byte, 28), 0},
		{"icmp", 0x0800, ip4(1, make([]byte, 8), 0, 0, 0), 0},
	}
}

func TestFilterPassesATaggedDNSAnswer(t *testing.T) {
	prog := mustFilter(t, DLT_EN10MB)
	n := 0
	for _, c := range vlanCases() {
		if c.want == 0 {
			continue
		}
		n++
		if got := runFilter(t, prog, eth(c.et, true, c.l3)); got != FilterSnapLen {
			t.Errorf("%s: tagged frame gave %d, want %d", c.name, got, FilterSnapLen)
		}
	}
	if n < 8 {
		t.Fatalf("only %d accepted cases", n)
	}
}

func TestFilterRefusesTaggedFramesItRefusesUntagged(t *testing.T) {
	prog := mustFilter(t, DLT_EN10MB)
	for _, c := range vlanCases() {
		if c.want != 0 {
			continue
		}
		if got := runFilter(t, prog, eth(c.et, false, c.l3)); got != 0 {
			t.Fatalf("%s: untagged frame gave %d", c.name, got)
		}
		if got := runFilter(t, prog, eth(c.et, true, c.l3)); got != 0 {
			t.Errorf("%s: tagged frame gave %d, want 0", c.name, got)
		}
	}
}

func TestFilterRefusesADoubleTaggedFrame(t *testing.T) {
	prog := mustFilter(t, DLT_EN10MB)
	q := queryMsg(0x0100, "example.com", 1)
	inner := ip4(17, udpSeg(50000, 53, q), 0, 0, 0)
	for _, outer := range []uint16{0x8100, 0x88a8} {
		for _, second := range []uint16{0x8100, 0x88a8} {
			f := make([]byte, 12)
			f = append(f, byte(outer>>8), byte(outer), 0x00, 0x05, byte(second>>8), byte(second), 0x00, 0x07, 0x08, 0x00)
			f = append(f, inner...)
			if got := runFilter(t, prog, f); got != 0 {
				t.Errorf("tags %#x then %#x: gave %d", outer, second, got)
			}
			if _, ok := ParseFrame(f, DLT_EN10MB); ok {
				t.Errorf("tags %#x then %#x: ParseFrame reads it", outer, second)
			}
		}
	}
	// A frame whose outer type is 0x88a8 is refused even with IP right behind.
	f := append([]byte{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0x88, 0xa8, 0, 5, 0x08, 0x00}, inner...)
	if got := runFilter(t, prog, f); got != 0 {
		t.Errorf("0x88a8 outer tag: gave %d", got)
	}
}

func TestFilterRefusesATaggedFrameCutShort(t *testing.T) {
	prog := mustFilter(t, DLT_EN10MB)
	for _, c := range vlanCases() {
		if c.want == 0 || len(c.l3) == 0 {
			continue
		}
		f := eth(c.et, true, c.l3)
		if c.name == "v4 udp padded" {
			continue // padding after the IP length may be cut
		}
		if runFilter(t, prog, f) != FilterSnapLen {
			t.Fatalf("%s: the whole frame is not accepted", c.name)
		}
		for cut := 0; cut < len(f); cut++ {
			if got := runFilter(t, prog, f[:cut:cut]); got != 0 {
				t.Errorf("%s cut at %d: %d", c.name, cut, got)
			}
		}
	}
	// Lengths 14 to 18 of a tag with an IPv4 type, and a cut inside the
	// inner IPv4 header.
	full := eth(0x0800, true, ip4(17, udpSeg(50000, 53, []byte("x")), 0, 0, 0))
	for n := 14; n <= 18+20; n++ {
		if got := runFilter(t, prog, slices.Clip(full[:n])); got != 0 {
			t.Errorf("length %d: %d", n, got)
		}
	}
}

func TestFilterRefusesATagWithAnotherEthertypeInside(t *testing.T) {
	prog := mustFilter(t, DLT_EN10MB)
	ipv4 := ip4(17, udpSeg(50000, 53, queryMsg(0x0100, "example.com", 1)), 0, 0, 0)
	for _, et := range []uint16{0x0806, 0x0000, 0x8847, 0x88CC, 0x0801, 0x86DE, 0x8100 ^ 0x0100} {
		if got := runFilter(t, prog, eth(et, true, ipv4)); got != 0 {
			t.Errorf("inner type %#x: gave %d", et, got)
		}
	}
	// The tag itself is not the type: 0x0800 at offset 12 and a tag-like
	// word at 14 is plain IPv4 and is judged as IPv4.
	if got := runFilter(t, prog, eth(0x0800, false, ipv4)); got != FilterSnapLen {
		t.Errorf("plain frame gave %d", got)
	}
}

func TestFilterAndParseFrameAgreeOnTaggedFrames(t *testing.T) {
	prog := mustFilter(t, DLT_EN10MB)
	// What the reader wants from a packet it has read: DNS on port 53 either
	// way, and TCP to 443.
	wanted := func(f []byte) bool {
		p, ok := ParseFrame(f, DLT_EN10MB)
		if !ok {
			return false
		}
		return p.SrcPort == 53 || p.DstPort == 53 || (p.Proto == "tcp" && p.DstPort == 443)
	}
	for _, c := range vlanCases() {
		for _, tagged := range []bool{false, true} {
			f := eth(c.et, tagged, c.l3)
			if got, want := runFilter(t, prog, f) != 0, wanted(f); got != want {
				t.Errorf("%s tagged=%v: filter passes %v, reader wants %v", c.name, tagged, got, want)
			}
		}
	}
	// A double tag is read by neither.
	f := append([]byte{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0x81, 0, 0, 5, 0x81, 0, 0, 7, 0x08, 0x00}, vlanCases()[0].l3...)
	if runFilter(t, prog, f) != 0 || wanted(f) {
		t.Error("a double-tagged frame is passed or read")
	}
}

// oldFilter is the program as it was before the tagged frames: the expected
// value for the links that must not change.
func oldFilter(linkType int) ([]FilterInsn, bool) {
	a := &asm{labels: map[int]int{}}
	var l uint32 // length of the link header
	const (
		v4 = iota + 1
		v4Head
		v4TCP
		v6
		v6Head
		v6TCP
	)
	switch linkType {
	case DLT_EN10MB:
		l = 14
		a.op(bpfLdHAbs, 12)
		a.jump(bpfJeqK, 0x0800, v4, labelNext)
		a.jump(bpfJeqK, 0x86DD, v6, labelDrop)
	case DLT_NULL:
		// The family is a word in host order: little-endian on every supported Mac.
		l = 4
		a.op(bpfLdWAbs, 0)
		a.jump(bpfJeqK, 0x02000000, v4, labelNext) // AF_INET
		a.jump(bpfJeqK, 0x18000000, v6, labelNext) // AF_INET6 on the BSDs
		a.jump(bpfJeqK, 0x1C000000, v6, labelNext)
		a.jump(bpfJeqK, 0x1E000000, v6, labelDrop) // AF_INET6 on macOS
	default:
		return nil, false
	}

	a.label(v4)
	a.op(bpfLdBAbs, l+9) // protocol
	a.jump(bpfJeqK, 17, v4Head, labelNext)
	a.jump(bpfJeqK, 6, v4Head, labelDrop)
	a.label(v4Head)
	a.op(bpfLdHAbs, l+6)
	a.jump(bpfJsetK, 0x1FFF, labelDrop, labelNext) // a later fragment
	a.op(bpfLdHAbs, l+2)                           // total length
	a.op(bpfAddK, l)
	a.op(bpfTax, 0)
	a.op(bpfLdLen, 0)
	a.jump(bpfJgeX, 0, labelNext, labelDrop) // the packet holds the whole IP length
	a.op(bpfLdxMsh, l)
	a.op(bpfLdHInd, l) // source port
	a.jump(bpfJeqK, portDNS, labelTake, labelNext)
	a.op(bpfLdHInd, l+2) // destination port
	a.jump(bpfJeqK, portDNS, labelTake, labelNext)
	a.jump(bpfJeqK, portHTTPS, v4TCP, labelDrop)
	a.label(v4TCP)
	a.op(bpfLdBAbs, l+9)
	a.jump(bpfJeqK, 6, labelTake, labelDrop)

	a.label(v6)
	a.op(bpfLdBAbs, l+6) // next header
	a.jump(bpfJeqK, 17, v6Head, labelNext)
	a.jump(bpfJeqK, 6, v6Head, labelDrop)
	a.label(v6Head)
	a.op(bpfLdHAbs, l+4) // payload length
	a.op(bpfAddK, l+40)
	a.op(bpfTax, 0)
	a.op(bpfLdLen, 0)
	a.jump(bpfJgeX, 0, labelNext, labelDrop)
	a.op(bpfLdHAbs, l+40)
	a.jump(bpfJeqK, portDNS, labelTake, labelNext)
	a.op(bpfLdHAbs, l+42)
	a.jump(bpfJeqK, portDNS, labelTake, labelNext)
	a.jump(bpfJeqK, portHTTPS, v6TCP, labelDrop)
	a.label(v6TCP)
	a.op(bpfLdBAbs, l+6)
	a.jump(bpfJeqK, 6, labelTake, labelDrop)
	return a.done()
}

func TestFilterOtherLinksAreUnchanged(t *testing.T) {
	got, ok := Filter(DLT_NULL)
	want, wok := oldFilter(DLT_NULL)
	if !ok || !wok || !slices.Equal(got, want) {
		t.Fatalf("the null link program changed:\n got %v\nwant %v", got, want)
	}
	for _, link := range []int{DLT_RAW, DLT_LOOP, 105, 127, -1} {
		if p, ok := Filter(link); ok || p != nil {
			t.Errorf("link %d: a filter", link)
		}
	}
}

func TestFilterProgramStaysWithinBPFLimits(t *testing.T) {
	for _, link := range []int{DLT_EN10MB, DLT_NULL} {
		p := mustFilter(t, link)
		if len(p) > 4096 {
			t.Errorf("link %d: %d instructions", link, len(p))
		}
	}
}
