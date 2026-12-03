package netmon

import (
	"bytes"
	"encoding/binary"
	"net/netip"
	"slices"
	"testing"
)

func udpSeg(src, dst uint16, payload []byte) []byte {
	b := append(u16b(int(src)), u16b(int(dst))...)
	b = append(b, u16b(8+len(payload))...)
	b = append(b, 0, 0)
	return append(b, payload...)
}

func tcpSeg(src, dst uint16, payload []byte, optWords int) []byte {
	b := append(u16b(int(src)), u16b(int(dst))...)
	b = append(b, make([]byte, 8)...) // seq, ack
	b = append(b, byte((5+optWords)<<4), 0x18)
	b = append(b, 0xFF, 0xFF, 0, 0, 0, 0)
	b = append(b, make([]byte, optWords*4)...)
	return append(b, payload...)
}

func ip4(proto byte, seg []byte, optWords int, fragField uint16, pad int) []byte {
	ihl := 5 + optWords
	b := make([]byte, ihl*4)
	b[0] = byte(0x40 | ihl)
	binary.BigEndian.PutUint16(b[2:], uint16(len(b)+len(seg)))
	binary.BigEndian.PutUint16(b[6:], fragField)
	b[8], b[9] = 64, proto
	copy(b[12:], []byte{10, 0, 0, 1})
	copy(b[16:], []byte{192, 0, 2, 7})
	return append(append(b, seg...), make([]byte, pad)...)
}

func ip6(next byte, body []byte) []byte {
	b := make([]byte, 40)
	b[0] = 0x60
	binary.BigEndian.PutUint16(b[4:], uint16(len(body)))
	b[6], b[7] = next, 64
	copy(b[8:], netip.MustParseAddr("2001:db8::1").AsSlice())
	copy(b[24:], netip.MustParseAddr("2001:db8::2").AsSlice())
	return append(b, body...)
}

func eth(et uint16, tagged bool, l3 []byte) []byte {
	b := make([]byte, 12)
	if tagged {
		b = append(b, 0x81, 0x00, 0x00, 0x05)
	}
	b = append(b, byte(et>>8), byte(et))
	return append(b, l3...)
}

func TestFrameEthernetUDP4(t *testing.T) {
	payload := []byte("dns-ish")
	for _, tagged := range []bool{false, true} {
		for _, pad := range []int{0, 6} { // Ethernet pads short frames
			f := eth(0x0800, tagged, ip4(17, udpSeg(53, 40000, payload), 0, 0, pad))
			p, ok := ParseFrame(f, DLT_EN10MB)
			if !ok {
				t.Fatalf("tagged=%v pad=%d refused", tagged, pad)
			}
			if p.Proto != "udp" || p.SrcPort != 53 || p.DstPort != 40000 || !bytes.Equal(p.Payload, payload) ||
				p.SrcIP != netip.MustParseAddr("10.0.0.1") || p.DstIP != netip.MustParseAddr("192.0.2.7") {
				t.Fatalf("%+v", p)
			}
		}
	}
}

func TestFrameEthernetTCP4WithOptions(t *testing.T) {
	payload := []byte("hello")
	f := eth(0x0800, false, ip4(6, tcpSeg(50000, 443, payload, 3), 2, 0x4000, 0)) // DF set is not a fragment
	p, ok := ParseFrame(f, DLT_EN10MB)
	if !ok || p.Proto != "tcp" || p.DstPort != 443 || !bytes.Equal(p.Payload, payload) {
		t.Fatalf("%+v %v", p, ok)
	}
}

func TestFrameIPv6(t *testing.T) {
	payload := []byte("v6 data")
	p, ok := ParseFrame(eth(0x86DD, false, ip6(17, udpSeg(53, 1234, payload))), DLT_EN10MB)
	if !ok || p.SrcIP != netip.MustParseAddr("2001:db8::1") || p.SrcPort != 53 || !bytes.Equal(p.Payload, payload) {
		t.Fatalf("%+v %v", p, ok)
	}
	// hop-by-hop then TCP
	hbh := append([]byte{6, 0, 1, 4, 0, 0, 0, 0}, tcpSeg(1, 2, payload, 0)...)
	p, ok = ParseFrame(eth(0x86DD, true, ip6(0, hbh)), DLT_EN10MB)
	if !ok || p.Proto != "tcp" || !bytes.Equal(p.Payload, payload) {
		t.Fatalf("%+v %v", p, ok)
	}
	// routing header is not accepted
	if _, ok := ParseFrame(eth(0x86DD, false, ip6(43, make([]byte, 40))), DLT_EN10MB); ok {
		t.Fatal("routing header accepted")
	}
	// hop-by-hop followed by another extension header is not accepted
	hbh = append([]byte{43, 0, 1, 4, 0, 0, 0, 0}, make([]byte, 40)...)
	if _, ok := ParseFrame(eth(0x86DD, false, ip6(0, hbh)), DLT_EN10MB); ok {
		t.Fatal("hop-by-hop then routing accepted")
	}
}

func TestFrameLoopbackAndRaw(t *testing.T) {
	l3 := ip4(17, udpSeg(1, 2, []byte("x")), 0, 0, 0)
	null := append([]byte{2, 0, 0, 0}, l3...)
	if p, ok := ParseFrame(null, DLT_NULL); !ok || string(p.Payload) != "x" {
		t.Fatalf("null v4: %+v %v", p, ok)
	}
	loop := append([]byte{0, 0, 0, 2}, l3...)
	if p, ok := ParseFrame(loop, DLT_LOOP); !ok || string(p.Payload) != "x" {
		t.Fatalf("loop v4: %+v %v", p, ok)
	}
	l6 := ip6(6, tcpSeg(1, 2, []byte("y"), 0))
	if p, ok := ParseFrame(append([]byte{30, 0, 0, 0}, l6...), DLT_NULL); !ok || string(p.Payload) != "y" {
		t.Fatalf("null v6: %+v %v", p, ok)
	}
	if p, ok := ParseFrame(append([]byte{0, 0, 0, 30}, l6...), DLT_LOOP); !ok || p.Proto != "tcp" {
		t.Fatalf("loop v6: %+v %v", p, ok)
	}
	if p, ok := ParseFrame(l3, DLT_RAW); !ok || p.Proto != "udp" {
		t.Fatalf("raw v4: %+v %v", p, ok)
	}
	if p, ok := ParseFrame(l6, DLT_RAW); !ok || p.Proto != "tcp" {
		t.Fatalf("raw v6: %+v %v", p, ok)
	}
	// a family that says IPv6 over an IPv4 header is refused
	if _, ok := ParseFrame(append([]byte{30, 0, 0, 0}, l3...), DLT_NULL); ok {
		t.Fatal("family and version disagree")
	}
}

func TestFrameRefusals(t *testing.T) {
	seg := udpSeg(1, 2, []byte("x"))
	cases := map[string][]byte{
		"fragment, more fragments": eth(0x0800, false, ip4(17, seg, 0, 0x2000, 0)),
		"fragment, offset":         eth(0x0800, false, ip4(17, seg, 0, 0x0010, 0)),
		"icmp":                     eth(0x0800, false, ip4(1, seg, 0, 0, 0)),
		"arp":                      eth(0x0806, false, ip4(17, seg, 0, 0, 0)),
		"double tag":               eth(0x8100, true, ip4(17, seg, 0, 0, 0)),
		"udp length below 8":       eth(0x0800, false, ip4(17, append(append(u16b(1), u16b(2)...), 0, 4, 0, 0), 0, 0, 0)),
	}
	badIHL := ip4(17, seg, 0, 0, 0)
	badIHL[0] = 0x44
	cases["ihl 4"] = eth(0x0800, false, badIHL)
	hugeIHL := ip4(17, seg, 0, 0, 0)
	hugeIHL[0] = 0x4F
	cases["ihl beyond frame"] = eth(0x0800, false, hugeIHL)
	shortTotal := ip4(17, seg, 0, 0, 0)
	binary.BigEndian.PutUint16(shortTotal[2:], 10)
	cases["total below header"] = eth(0x0800, false, shortTotal)
	badOff := ip4(6, tcpSeg(1, 2, nil, 0), 0, 0, 0)
	badOff[20+12] = 0x40 // data offset 16 bytes
	cases["tcp offset below 20"] = eth(0x0800, false, badOff)
	badOff[20+12] = 0xF0 // 60 bytes, beyond the segment
	cases["tcp offset beyond segment"] = eth(0x0800, false, badOff)
	for name, f := range cases {
		if p, ok := ParseFrame(f, DLT_EN10MB); ok {
			t.Errorf("%s: accepted %+v", name, p)
		}
	}
	if _, ok := ParseFrame(eth(0x0800, false, ip4(17, seg, 0, 0, 0)), 999); ok {
		t.Error("unknown link type accepted")
	}
}

func TestFrameUDPLengthBoundsPayload(t *testing.T) {
	seg := udpSeg(1, 2, []byte("abcdef"))
	binary.BigEndian.PutUint16(seg[4:], 8+3) // says 3 bytes
	p, ok := ParseFrame(eth(0x0800, false, ip4(17, seg, 0, 0, 0)), DLT_EN10MB)
	if !ok || string(p.Payload) != "abc" || cap(p.Payload) != 3 {
		t.Fatalf("%q cap %d %v", p.Payload, cap(p.Payload), ok)
	}
}

func TestFrameTruncatedAtEveryByte(t *testing.T) {
	frames := []struct {
		f  []byte
		lt int
	}{
		{eth(0x0800, true, ip4(6, tcpSeg(1, 2, []byte("data"), 1), 1, 0, 0)), DLT_EN10MB},
		{eth(0x86DD, false, ip6(17, udpSeg(1, 2, []byte("data")))), DLT_EN10MB},
		{append([]byte{2, 0, 0, 0}, ip4(17, udpSeg(1, 2, []byte("data")), 0, 0, 0)...), DLT_NULL},
	}
	for _, c := range frames {
		full, ok := ParseFrame(c.f, c.lt)
		if !ok {
			t.Fatal("good frame refused")
		}
		for i := 0; i < len(c.f); i++ {
			p, ok := ParseFrame(slices.Clip(c.f[:i]), c.lt)
			if ok && len(p.Payload) > 0 && !bytes.HasPrefix(full.Payload, p.Payload) {
				t.Fatalf("cut at %d gave payload %q", i, p.Payload)
			}
		}
	}
}

// bpfRec builds one bpf_hdr record (20 byte header) and aligns it.
func bpfRec(data []byte, caplen int) []byte {
	h := make([]byte, 20)
	binary.LittleEndian.PutUint32(h[8:], uint32(caplen))
	binary.LittleEndian.PutUint32(h[12:], uint32(len(data)))
	binary.LittleEndian.PutUint16(h[16:], 20)
	b := append(h, data...)
	for len(b)%4 != 0 {
		b = append(b, 0)
	}
	return b
}

func TestSplitBPF(t *testing.T) {
	a, b := []byte("first!"), []byte("second frame")
	buf := append(bpfRec(a, len(a)), bpfRec(b, len(b))...)
	got := SplitBPF(buf)
	if len(got) != 2 || !bytes.Equal(got[0], a) || !bytes.Equal(got[1], b) {
		t.Fatalf("%q", got)
	}
}

func TestSplitBPFBadCaplen(t *testing.T) {
	a := []byte("first!")
	good := bpfRec(a, len(a))
	for name, caplen := range map[string]int{"past the buffer": 1000, "huge": 0xFFFFFFF0, "just past": len(a) + 1 + 4} {
		buf := append(append([]byte(nil), good...), bpfRec([]byte("second"), caplen)...)
		got := SplitBPF(buf)
		if len(got) != 1 || !bytes.Equal(got[0], a) {
			t.Errorf("%s: %q", name, got)
		}
	}
	// a header length below the fixed part ends the walk, and a walk always advances
	bad := bpfRec(a, len(a))
	binary.LittleEndian.PutUint16(bad[16:], 0)
	if got := SplitBPF(bad); len(got) != 0 {
		t.Errorf("hdrlen 0: %q", got)
	}
	// a header length that runs past the buffer
	bad = bpfRec(a, len(a))
	binary.LittleEndian.PutUint16(bad[16:], 0xFFFF)
	if got := SplitBPF(bad); len(got) != 0 {
		t.Errorf("hdrlen huge: %q", got)
	}
	// truncated at every byte: never a record longer than what was cut in
	full := append(bpfRec(a, len(a)), bpfRec([]byte("second"), 6)...)
	for i := 0; i < len(full); i++ {
		for _, r := range SplitBPF(slices.Clip(full[:i])) {
			if !bytes.HasPrefix([]byte("first!"), r) && !bytes.HasPrefix([]byte("second"), r) {
				t.Fatalf("cut at %d gave %q", i, r)
			}
		}
	}
}

func FuzzFrame(f *testing.F) {
	f.Add(eth(0x0800, false, ip4(17, udpSeg(1, 2, []byte("x")), 0, 0, 0)), DLT_EN10MB)
	f.Add(eth(0x86DD, true, ip6(6, tcpSeg(1, 2, []byte("x"), 0))), DLT_EN10MB)
	l3 := ip4(17, udpSeg(1, 2, []byte("x")), 0, 0, 0)
	l6 := ip6(6, tcpSeg(1, 2, []byte("y"), 0))
	f.Add(append([]byte{2, 0, 0, 0}, l3...), DLT_NULL)
	f.Add(append([]byte{30, 0, 0, 0}, l6...), DLT_NULL)
	f.Add(append([]byte{0, 0, 0, 2}, l3...), DLT_LOOP)
	f.Add(append([]byte{0, 0, 0, 30}, l6...), DLT_LOOP)
	f.Add(l3, DLT_RAW)
	f.Add(l6, DLT_RAW)
	f.Fuzz(func(t *testing.T, b []byte, lt int) {
		p, ok := ParseFrame(b, lt)
		if !ok {
			return
		}
		if !p.SrcIP.IsValid() || !p.DstIP.IsValid() || (p.Proto != "tcp" && p.Proto != "udp") {
			t.Fatalf("%+v", p)
		}
		if len(p.Payload) > 0 && !within(b, p.Payload) {
			t.Fatal("payload outside the frame")
		}
	})
}

func FuzzBPF(f *testing.F) {
	f.Add(append(bpfRec([]byte("abc"), 3), bpfRec([]byte("defg"), 4)...))
	f.Fuzz(func(t *testing.T, b []byte) {
		recs := SplitBPF(b)
		if len(recs) > len(b)/bpfHdrMin {
			t.Fatal("too many records")
		}
		for _, r := range recs {
			if len(r) > 0 && !within(b, r) {
				t.Fatal("record outside the buffer")
			}
		}
	})
}

// within says whether the non-empty sub lies inside whole, by address.
func within(whole, sub []byte) bool {
	for i := range whole {
		if &whole[i] == &sub[0] {
			return i+len(sub) <= len(whole)
		}
	}
	return false
}
