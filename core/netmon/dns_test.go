package netmon

import (
	"encoding/binary"
	"net/netip"
	"strings"
	"testing"
)

type dnsb struct{ b []byte }

func newDNS(flags uint16, qd, an int) *dnsb {
	h := make([]byte, 12)
	binary.BigEndian.PutUint16(h[2:], flags)
	binary.BigEndian.PutUint16(h[4:], uint16(qd))
	binary.BigEndian.PutUint16(h[6:], uint16(an))
	return &dnsb{h}
}

func (d *dnsb) name(n string) *dnsb {
	for _, l := range strings.Split(n, ".") {
		d.b = append(d.b, byte(len(l)))
		d.b = append(d.b, l...)
	}
	d.b = append(d.b, 0)
	return d
}

func (d *dnsb) ptr(off int) *dnsb   { d.b = append(d.b, 0xC0|byte(off>>8), byte(off)); return d }
func (d *dnsb) raw(b ...byte) *dnsb { d.b = append(d.b, b...); return d }
func (d *dnsb) u16(v uint16) *dnsb  { d.b = binary.BigEndian.AppendUint16(d.b, v); return d }
func (d *dnsb) u32(v uint32) *dnsb  { d.b = binary.BigEndian.AppendUint32(d.b, v); return d }
func (d *dnsb) question(typ uint16) *dnsb {
	return d.u16(typ).u16(1)
}

// rr appends the fixed part of an answer after its name.
func (d *dnsb) rr(typ uint16, ttl uint32, rdlen int) *dnsb {
	return d.u16(typ).u16(1).u32(ttl).u16(uint16(rdlen))
}

const respOK = 0x8180

// aResponse: example.com A 93.184.216.34, the owner compressed to the question.
func aResponse() []byte {
	d := newDNS(respOK, 1, 1).name("Example.COM").question(1)
	d.ptr(12).rr(1, 300, 4).raw(93, 184, 216, 34)
	return d.b
}

func TestDNSA(t *testing.T) {
	got, _, _, _, ok := ParseDNSAnswer(aResponse())
	if !ok || len(got) != 1 {
		t.Fatalf("got %v %v", got, ok)
	}
	if got[0].Name != "example.com" || got[0].Addr != netip.MustParseAddr("93.184.216.34") || got[0].TTL != 300 {
		t.Fatalf("%+v", got[0])
	}
}

func TestDNSAAAA(t *testing.T) {
	d := newDNS(respOK, 1, 1).name("v6.example.org").question(28)
	d.ptr(12).rr(28, 60, 16).raw(netip.MustParseAddr("2001:db8::1").AsSlice()...)
	got, _, _, _, ok := ParseDNSAnswer(d.b)
	if !ok || len(got) != 1 || got[0].Addr != netip.MustParseAddr("2001:db8::1") || got[0].Name != "v6.example.org" {
		t.Fatalf("%v %v", got, ok)
	}
}

func TestDNSCNAMEChain(t *testing.T) {
	// www.a.com CNAME cdn.b.net CNAME edge.c.io ; edge.c.io A 1.2.3.4 ; other.x A 9.9.9.9 (not on the chain)
	d := newDNS(respOK, 1, 4).name("www.a.com").question(1)
	cn1 := len(d.b)
	d.ptr(12)
	d.rr(5, 10, 0)
	rdlenAt := len(d.b) - 2
	start := len(d.b)
	d.name("cdn.b.net")
	binary.BigEndian.PutUint16(d.b[rdlenAt:], uint16(len(d.b)-start))
	cdnOff := start
	_ = cn1
	d.ptr(cdnOff).rr(5, 20, 0)
	rdlenAt = len(d.b) - 2
	start = len(d.b)
	d.name("edge.c.io")
	binary.BigEndian.PutUint16(d.b[rdlenAt:], uint16(len(d.b)-start))
	edgeOff := start
	d.ptr(edgeOff).rr(1, 30, 4).raw(1, 2, 3, 4)
	d.name("other.x").rr(1, 40, 4).raw(9, 9, 9, 9)
	got, _, _, _, ok := ParseDNSAnswer(d.b)
	if !ok || len(got) != 1 {
		t.Fatalf("%v %v", got, ok)
	}
	if got[0].Name != "www.a.com" || got[0].Addr != netip.MustParseAddr("1.2.3.4") || got[0].TTL != 30 {
		t.Fatalf("%+v", got[0])
	}
}

func TestDNSCNAMELoopTerminates(t *testing.T) {
	// a CNAME b, b CNAME a, no address: ok, nothing found, and it returns.
	d := newDNS(respOK, 1, 2).name("a.test").question(1)
	d.ptr(12).rr(5, 1, 0)
	at := len(d.b) - 2
	s := len(d.b)
	d.name("b.test")
	binary.BigEndian.PutUint16(d.b[at:], uint16(len(d.b)-s))
	d.ptr(s).rr(5, 1, 2).ptr(12)
	got, _, _, _, ok := ParseDNSAnswer(d.b)
	if !ok || len(got) != 0 {
		t.Fatalf("%v %v", got, ok)
	}
}

func TestDNSRefusals(t *testing.T) {
	good := aResponse()
	mod := func(f func(b []byte)) []byte { b := append([]byte(nil), good...); f(b); return b }
	cases := map[string][]byte{
		"query not response": mod(func(b []byte) { b[2] = 0x01 }),
		"rcode nxdomain":     mod(func(b []byte) { b[3] = 0x83 }),
		"opcode not zero":    mod(func(b []byte) { b[2] = 0x89 }),
		"two questions":      mod(func(b []byte) { b[5] = 2 }),
		"answer count huge":  mod(func(b []byte) { b[6], b[7] = 0xFF, 0xFF }),
		"empty":              nil,
		"short header":       good[:11],
	}
	for name, p := range cases {
		if got, _, _, _, ok := ParseDNSAnswer(p); ok || got != nil {
			t.Errorf("%s: accepted %v", name, got)
		}
	}
}

func TestDNSPointerLoop(t *testing.T) {
	// the answer owner is a pointer to itself
	d := newDNS(respOK, 1, 1).name("a.test").question(1)
	self := len(d.b)
	d.ptr(self).rr(1, 1, 4).raw(1, 1, 1, 1)
	if _, _, _, _, ok := ParseDNSAnswer(d.b); ok {
		t.Fatal("self pointer accepted")
	}
	// two pointers that point at each other, the second one pointing forward
	d = newDNS(respOK, 1, 1).name("a.test").question(1)
	p1 := len(d.b)
	d.ptr(p1+2).ptr(p1).rr(1, 1, 4).raw(1, 1, 1, 1)
	if _, _, _, _, ok := ParseDNSAnswer(d.b); ok {
		t.Fatal("pointer loop accepted")
	}
}

func TestDNSForwardPointer(t *testing.T) {
	d := newDNS(respOK, 1, 1).name("a.test").question(1)
	at := len(d.b)
	// the owner points forward at "b.test", a whole name that follows the record
	d.ptr(at+2+10+4).rr(1, 1, 4).raw(1, 1, 1, 1).name("b.test")
	if d.b[at+2+10+4] != 1 || d.b[at+2+10+4+1] != 'b' {
		t.Fatal("the test does not point at the name")
	}
	if _, _, _, _, ok := ParseDNSAnswer(d.b); ok {
		t.Fatal("forward pointer accepted")
	}
}

// A label followed by a pointer back to the same label: a loop that grows the
// name by two bytes a turn. The jump limit stops it.
func TestDNSBackwardLabelPointerLoop(t *testing.T) {
	d := newDNS(respOK, 1, 1).name("a.test").question(1)
	at := len(d.b)
	d.raw(1, 'a').ptr(at).rr(1, 1, 4).raw(1, 1, 1, 1)
	if _, _, _, _, ok := ParseDNSAnswer(d.b); ok {
		t.Fatal("label and pointer loop accepted")
	}
	// the same loop as the question name
	d = newDNS(respOK, 1, 0)
	at = len(d.b)
	d.raw(1, 'a').ptr(at).question(1)
	if _, _, _, _, ok := ParseDNSAnswer(d.b); ok {
		t.Fatal("label and pointer loop accepted in the question")
	}
}

func TestDNSReturnsIDNameType(t *testing.T) {
	b := aResponse()
	b[0], b[1] = 0xAB, 0xCD
	got, txid, qname, qtype, ok := ParseDNSAnswer(b)
	if !ok || len(got) != 1 || txid != 0xABCD || qname != "example.com" || qtype != 1 {
		t.Fatalf("%v %#x %q %d %v", got, txid, qname, qtype, ok)
	}
	d := newDNS(respOK, 1, 1).name("v6.example.org").question(28)
	d.ptr(12).rr(28, 60, 16).raw(netip.MustParseAddr("2001:db8::1").AsSlice()...)
	if _, _, _, qt, _ := ParseDNSAnswer(d.b); qt != 28 {
		t.Fatalf("qtype %d", qt)
	}
}

// No string is built per answer: the allocations do not grow with the count.
func TestDNSNoAllocationPerAnswer(t *testing.T) {
	build := func(n int) []byte {
		d := newDNS(respOK, 1, n).name("www.example.com").question(1)
		for i := 0; i < n; i++ {
			d.ptr(12).rr(1, 60, 4).raw(10, 0, byte(i>>8), byte(i))
		}
		return d.b
	}
	small, big := build(2), build(600)
	if got, _, _, _, ok := ParseDNSAnswer(big); !ok || len(got) != 600 {
		t.Fatal("big message not read")
	}
	a := testing.AllocsPerRun(20, func() { ParseDNSAnswer(small) })
	b := testing.AllocsPerRun(20, func() { ParseDNSAnswer(big) })
	// the answer slice grows by doubling; nothing else may scale
	if b > a+14 {
		t.Fatalf("allocations grow with answers: %v for 2, %v for 600", a, b)
	}
}

func TestDNSTCP(t *testing.T) {
	msg := aResponse()
	frame := append(binary.BigEndian.AppendUint16(nil, uint16(len(msg))), msg...)
	got, _, qname, _, ok := ParseDNSTCP(frame)
	if !ok || len(got) != 1 || qname != "example.com" {
		t.Fatalf("%v %q %v", got, qname, ok)
	}
	// bytes after the message (the next one) are ignored
	if _, _, _, _, ok := ParseDNSTCP(append(append([]byte(nil), frame...), 1, 2, 3)); !ok {
		t.Fatal("trailing bytes refused")
	}
	// the message must lie whole inside the segment
	for i := 0; i < len(frame); i++ {
		if _, _, _, _, ok := ParseDNSTCP(frame[:i]); ok {
			t.Fatalf("cut at %d accepted", i)
		}
	}
	// a length that is too short for a header, or longer than the segment
	short := append(binary.BigEndian.AppendUint16(nil, 5), msg...)
	long := append(binary.BigEndian.AppendUint16(nil, uint16(len(msg)+1)), msg...)
	for name, p := range map[string][]byte{"short": short, "long": long, "empty": nil, "one byte": {0}} {
		if _, _, _, _, ok := ParseDNSTCP(p); ok {
			t.Errorf("%s accepted", name)
		}
	}
}

func queryMsg(flags uint16, name string, qtype uint16) []byte {
	d := newDNS(flags, 1, 0).name(name).question(qtype)
	d.b[0], d.b[1] = 0x12, 0x34
	return d.b
}

func TestDNSQuery(t *testing.T) {
	txid, name, qt, ok := ParseDNSQuery(queryMsg(0x0100, "WWW.Example.com", 28))
	if !ok || txid != 0x1234 || name != "www.example.com" || qt != 28 {
		t.Fatalf("%#x %q %d %v", txid, name, qt, ok)
	}
	good := queryMsg(0x0100, "a.test", 1)
	for name, p := range map[string][]byte{
		"a response":    queryMsg(0x8100, "a.test", 1),
		"opcode status": queryMsg(0x1100, "a.test", 1),
		"two questions": func() []byte { b := append([]byte(nil), good...); b[5] = 2; return b }(),
		"has answers":   func() []byte { b := append([]byte(nil), good...); b[7] = 1; return b }(),
		"class CH":      func() []byte { b := append([]byte(nil), good...); b[len(b)-1] = 3; return b }(),
		"empty":         nil,
		"short":         good[:11],
		"root name":     newDNS(0x0100, 1, 0).raw(0).question(1).b,
	} {
		if _, _, _, ok := ParseDNSQuery(p); ok {
			t.Errorf("%s accepted", name)
		}
	}
	for i := 0; i < len(good); i++ {
		if _, _, _, ok := ParseDNSQuery(good[:i]); ok {
			t.Fatalf("cut at %d accepted", i)
		}
	}
}

func cnameResponse() []byte {
	d := newDNS(respOK, 1, 2).name("w.a.com").question(1)
	d.ptr(12).rr(5, 1, 0)
	at := len(d.b) - 2
	s := len(d.b)
	d.name("e.b.net")
	binary.BigEndian.PutUint16(d.b[at:], uint16(len(d.b)-s))
	d.ptr(s).rr(1, 1, 4).raw(1, 2, 3, 4)
	return d.b
}

func TestDNSPointerIntoHeader(t *testing.T) {
	d := newDNS(respOK, 1, 1).name("a.test").question(1)
	d.ptr(4).rr(1, 1, 4).raw(1, 1, 1, 1)
	if _, _, _, _, ok := ParseDNSAnswer(d.b); ok {
		t.Fatal("pointer into the header accepted")
	}
}

// jumpChain builds a message whose second answer owner reaches the question
// name through n pointers. The pointers sit in the data of a TXT answer.
func jumpChain(n int) []byte {
	d := newDNS(respOK, 1, 2).name("a.test").question(1)
	d.ptr(12).rr(16, 1, 2*n)
	prev := 12
	for i := 0; i < n; i++ {
		here := len(d.b)
		d.ptr(prev)
		prev = here
	}
	d.ptr(prev).rr(1, 1, 4).raw(1, 1, 1, 1)
	return d.b
}

func TestDNSTooManyJumps(t *testing.T) {
	if got, _, _, _, ok := ParseDNSAnswer(jumpChain(20)); !ok || len(got) != 1 {
		t.Fatalf("21 jumps refused: %v %v", got, ok)
	}
	if _, _, _, _, ok := ParseDNSAnswer(jumpChain(40)); ok {
		t.Fatal("41 jumps accepted")
	}
}

func TestDNSNameLimits(t *testing.T) {
	label := strings.Repeat("a", 63)
	long := strings.Join([]string{label, label, label, label}, ".") // 255 bytes
	d := newDNS(respOK, 1, 0).name(long).question(1)
	if _, _, _, _, ok := ParseDNSAnswer(d.b); ok {
		t.Fatal("255 byte name accepted")
	}
	ok253 := strings.Join([]string{label, label, label, strings.Repeat("b", 61)}, ".") // 63*3+61+3 = 253
	if len(ok253) != 253 {
		t.Fatal(len(ok253))
	}
	d = newDNS(respOK, 1, 0).name(ok253).question(1)
	if _, _, _, _, ok := ParseDNSAnswer(d.b); !ok {
		t.Fatal("253 byte name refused")
	}
	d = newDNS(respOK, 1, 0).raw(64).raw([]byte(strings.Repeat("a", 64))...).raw(0).question(1)
	if _, _, _, _, ok := ParseDNSAnswer(d.b); ok {
		t.Fatal("64 byte label accepted")
	}
	d = newDNS(respOK, 1, 0).raw(0x40, 'a', 0).question(1) // reserved label type
	if _, _, _, _, ok := ParseDNSAnswer(d.b); ok {
		t.Fatal("reserved label type accepted")
	}
	d = newDNS(respOK, 1, 0).raw(3, 'a', 0x1b, 'b', 0).question(1) // control byte in a label
	if _, _, _, _, ok := ParseDNSAnswer(d.b); ok {
		t.Fatal("control byte in a name accepted")
	}
}

func TestDNSTruncatedAtEveryByte(t *testing.T) {
	good := aResponse()
	// the chain message too
	d := newDNS(respOK, 1, 2).name("w.a.com").question(1)
	d.ptr(12).rr(5, 1, 0)
	at := len(d.b) - 2
	s := len(d.b)
	d.name("e.b.net")
	binary.BigEndian.PutUint16(d.b[at:], uint16(len(d.b)-s))
	d.ptr(s).rr(1, 1, 4).raw(1, 2, 3, 4)
	for _, full := range [][]byte{good, d.b} {
		if _, _, _, _, ok := ParseDNSAnswer(full); !ok {
			t.Fatal("good packet refused")
		}
		for i := 0; i < len(full); i++ {
			if got, _, _, _, ok := ParseDNSAnswer(full[:i]); ok && len(got) > 0 {
				// a cut that leaves a whole question and fewer answers than
				// the header says is never accepted
				t.Fatalf("cut at %d accepted with %v", i, got)
			}
			if _, _, _, _, ok := ParseDNSAnswer(full[:i]); ok {
				t.Fatalf("cut at %d of %d accepted", i, len(full))
			}
		}
	}
}

func TestDNSClassNotIN(t *testing.T) {
	d := newDNS(respOK, 1, 1).name("a.test").u16(1).u16(3) // CH
	d.ptr(12).rr(1, 1, 4).raw(1, 1, 1, 1)
	if _, _, _, _, ok := ParseDNSAnswer(d.b); ok {
		t.Fatal("class CH accepted")
	}
}

func TestDNSBadRdlen(t *testing.T) {
	d := newDNS(respOK, 1, 1).name("a.test").question(1)
	d.ptr(12).rr(1, 1, 5).raw(1, 1, 1, 1, 1) // A with 5 bytes
	if _, _, _, _, ok := ParseDNSAnswer(d.b); ok {
		t.Fatal("5 byte A accepted")
	}
	d = newDNS(respOK, 1, 1).name("a.test").question(1)
	d.ptr(12).rr(1, 1, 4).raw(1, 1) // rdata runs past the end
	if _, _, _, _, ok := ParseDNSAnswer(d.b); ok {
		t.Fatal("rdata past the end accepted")
	}
}

func FuzzDNS(f *testing.F) {
	f.Add(aResponse())
	f.Add(cnameResponse())                                                  // CNAME chain with compression
	f.Add(jumpChain(20))                                                    // many pointers
	f.Add(newDNS(respOK, 1, 1).name("a.test").question(1).ptr(12).u16(1).b) // cut inside a record
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, p []byte) {
		got, _, _, _, ok := ParseDNSAnswer(p)
		if !ok && got != nil {
			t.Fatal("names with ok false")
		}
		if len(got) > len(p)/11 {
			t.Fatal("more answers than the packet can hold")
		}
		for _, a := range got {
			if !validHost(a.Name) || a.Name != strings.ToLower(a.Name) || !a.Addr.IsValid() {
				t.Fatalf("bad answer %+v", a)
			}
		}
	})
}
