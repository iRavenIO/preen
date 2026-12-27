package netmon

import (
	"encoding/binary"
	"slices"
	"strings"
	"testing"
)

func u16b(v int) []byte { return binary.BigEndian.AppendUint16(nil, uint16(v)) }

func ext(typ int, data []byte) []byte {
	return append(append(u16b(typ), u16b(len(data))...), data...)
}

func sniExt(names ...string) []byte {
	var list []byte
	for _, n := range names {
		list = append(list, 0)
		list = append(list, u16b(len(n))...)
		list = append(list, n...)
	}
	return ext(0, append(u16b(len(list)), list...))
}

// hello builds one TLS record with a ClientHello that holds the extensions.
func hello(extensions ...[]byte) []byte {
	var body []byte
	body = append(body, 3, 3)
	body = append(body, make([]byte, 32)...)
	body = append(body, 4, 1, 2, 3, 4)          // session id
	body = append(body, u16b(4)...)             // cipher suites
	body = append(body, 0x13, 0x01, 0x13, 0x02) //
	body = append(body, 1, 0)                   // compression
	var ex []byte
	for _, e := range extensions {
		ex = append(ex, e...)
	}
	body = append(body, u16b(len(ex))...)
	body = append(body, ex...)
	hs := append([]byte{1, byte(len(body) >> 16), byte(len(body) >> 8), byte(len(body))}, body...)
	return append(append([]byte{22, 3, 1}, u16b(len(hs))...), hs...)
}

func TestSNI(t *testing.T) {
	p := hello(ext(10, []byte{0, 2, 0, 29}), sniExt("WWW.Example.COM"), ext(43, []byte{2, 3, 4}))
	got, ok := ParseClientHelloSNI(p)
	if !ok || got != "www.example.com" {
		t.Fatalf("%q %v", got, ok)
	}
	for _, v := range []byte{1, 2, 3, 4} {
		q := append([]byte(nil), p...)
		q[2] = v
		if _, ok := ParseClientHelloSNI(q); !ok {
			t.Errorf("record version 3.%d refused", v)
		}
	}
}

func TestSNIFirstHostNameWins(t *testing.T) {
	// a list with a name of an unknown type first, then two host names
	list := []byte{7, 0, 1, 'x'}
	for _, n := range []string{"first.example", "second.example"} {
		list = append(list, 0)
		list = append(list, u16b(len(n))...)
		list = append(list, n...)
	}
	p := hello(ext(0, append(u16b(len(list)), list...)))
	if got, ok := ParseClientHelloSNI(p); !ok || got != "first.example" {
		t.Fatalf("%q %v", got, ok)
	}
}

func TestSNIAbsent(t *testing.T) {
	if _, ok := ParseClientHelloSNI(hello(ext(10, []byte{0, 2, 0, 29}))); ok {
		t.Fatal("found a name without the extension")
	}
	if _, ok := ParseClientHelloSNI(hello()); ok {
		t.Fatal("found a name without extensions")
	}
}

func TestSNIRefusals(t *testing.T) {
	good := hello(sniExt("a.example"))
	mod := func(f func(b []byte) []byte) []byte { return f(append([]byte(nil), good...)) }
	cases := map[string][]byte{
		"not a handshake":      mod(func(b []byte) []byte { b[0] = 23; return b }),
		"version 3.0":          mod(func(b []byte) []byte { b[2] = 0; return b }),
		"version 3.5":          mod(func(b []byte) []byte { b[2] = 5; return b }),
		"version 2.x":          mod(func(b []byte) []byte { b[1] = 2; return b }),
		"not a client hello":   mod(func(b []byte) []byte { b[5] = 2; return b }),
		"record length big":    mod(func(b []byte) []byte { b[3], b[4] = 0xFF, 0xFF; return b }),
		"record split":         good[:len(good)-1],
		"handshake length big": mod(func(b []byte) []byte { b[6] = 0x7F; return b }),
		"name with a space":    hello(sniExt("a b.example")),
		"name with control":    hello(sniExt("a\x00.example")),
		"empty name":           hello(sniExt("")),
		"trailing dot":         hello(sniExt("a.example.")),
		"empty label":          hello(sniExt("a..example")),
		"long label":           hello(sniExt(strings.Repeat("a", 64) + ".example")),
		"long name":            hello(sniExt(strings.Repeat("a.", 130) + "ab")),
		"list length wrong":    hello(ext(0, []byte{0, 99, 0, 0, 1, 'a'})),
	}
	for name, p := range cases {
		if s, ok := ParseClientHelloSNI(p); ok {
			t.Errorf("%s: accepted %q", name, s)
		}
	}
}

func TestSNIOversizeLengthFields(t *testing.T) {
	// every length field in turn set to its maximum
	good := hello(sniExt("a.example"))
	for i := 3; i < len(good)-1; i++ {
		q := append([]byte(nil), good...)
		q[i], q[i+1] = 0xFF, 0xFF
		if s, ok := ParseClientHelloSNI(q); ok && s != "a.example" {
			t.Errorf("0xFFFF at %d gave %q", i, s)
		}
	}
	// a record longer than 16384 is refused even when the bytes are there
	big := hello(ext(21, make([]byte, 17000)), sniExt("a.example"))
	if _, ok := ParseClientHelloSNI(big); ok {
		t.Fatal("record over 16384 accepted")
	}
}

func TestSNITruncatedAtEveryByte(t *testing.T) {
	for _, full := range [][]byte{hello(sniExt("a.example")), hello(ext(10, []byte{0, 2, 0, 29}))} {
		for i := 0; i < len(full); i++ {
			if s, ok := ParseClientHelloSNI(full[:i]); ok {
				t.Fatalf("cut at %d of %d gave %q", i, len(full), s)
			}
		}
	}
}

func FuzzSNI(f *testing.F) {
	f.Add(hello(sniExt("a.example")))
	f.Add(bigHello(true)[:1460])
	f.Add(bigHello(false)[:1700])
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, p []byte) {
		s, ok := ParseClientHelloSNI(p)
		if ok && (!validHost(s) || s != strings.ToLower(s)) {
			t.Fatalf("bad name %q", s)
		}
		if !ok && s != "" {
			t.Fatal("name with ok false")
		}
	})
}

// A hello whose record and handshake lengths are right but whose body ends
// early, cut at every byte: the walk itself must check each length.
func TestSNIShortBodyWithConsistentLengths(t *testing.T) {
	full := hello(sniExt("a.example"))
	body := full[9:] // after the record header and the handshake header
	for i := 0; i < len(body); i++ {
		b := body[:i]
		hs := append([]byte{1, byte(len(b) >> 16), byte(len(b) >> 8), byte(len(b))}, b...)
		rec := append(append([]byte{22, 3, 3}, u16b(len(hs))...), hs...)
		if s, ok := ParseClientHelloSNI(slices.Clip(rec)); ok {
			t.Fatalf("body cut at %d gave %q", i, s)
		}
	}
}

// A 1,800 byte hello, as a hybrid post-quantum key share makes, cut at the
// 1,460 bytes of the first segment.
func bigHello(sniFirst bool) []byte {
	pad := ext(21, make([]byte, 1700))
	if sniFirst {
		return hello(sniExt("Big.Example.COM"), pad)
	}
	return hello(pad, sniExt("big.example.com"))
}

func TestSNILongerThanPayload(t *testing.T) {
	full := bigHello(true)
	if len(full) < 1780 {
		t.Fatalf("the test hello is only %d bytes", len(full))
	}
	if s, ok := ParseClientHelloSNI(full); !ok || s != "big.example.com" {
		t.Fatalf("whole hello: %q %v", s, ok)
	}
	if s, ok := ParseClientHelloSNI(full[:1460]); !ok || s != "big.example.com" {
		t.Fatalf("hello cut at 1460: %q %v", s, ok)
	}
}

func TestSNICutInsideTheNameExtension(t *testing.T) {
	// the name extension follows the padding, so the cut falls inside it
	full := bigHello(false)
	at := len(full) - len(sniExt("big.example.com"))
	for _, cut := range []int{at + 2, at + 4, at + 8, len(full) - 1} {
		if s, ok := ParseClientHelloSNI(full[:cut]); ok {
			t.Fatalf("cut at %d inside the name extension gave %q", cut, s)
		}
	}
	// cut before the extension, and the name never appears
	if _, ok := ParseClientHelloSNI(full[:1460]); ok {
		t.Fatal("name found in a segment that does not hold it")
	}
	if s, ok := ParseClientHelloSNI(full); !ok || s != "big.example.com" {
		t.Fatalf("whole hello: %q %v", s, ok)
	}
}

// Every cut of a long hello gives a name only when the whole name extension is
// present, and then the right one.
func TestSNIEveryCutOfALongHello(t *testing.T) {
	full := bigHello(true)
	named := 0
	for i := 0; i <= len(full); i++ {
		if s, ok := ParseClientHelloSNI(full[:i]); ok {
			named++
			if s != "big.example.com" {
				t.Fatalf("cut at %d gave %q", i, s)
			}
		}
	}
	if named == 0 {
		t.Fatal("no cut gave a name")
	}
}

// A cut hello still gets every check on the part that is present.
func TestSNICutHelloStillChecked(t *testing.T) {
	full := bigHello(true)
	bad := append([]byte(nil), full[:1460]...)
	bad[5] = 2 // not a ClientHello
	if _, ok := ParseClientHelloSNI(bad); ok {
		t.Fatal("not a ClientHello accepted")
	}
	// a name with a bad byte inside a cut hello
	bad = append([]byte(nil), full[:1460]...)
	i := len(bad)
	for j := 0; j+3 < len(bad); j++ {
		if string(bad[j:j+3]) == "Big" {
			i = j
			break
		}
	}
	bad[i] = 0x01
	if _, ok := ParseClientHelloSNI(bad); ok {
		t.Fatal("control byte in the name accepted")
	}
	// the record may not claim more than 16 KB
	big := append([]byte(nil), full[:1460]...)
	big[3], big[4] = 0x40, 0x01
	if _, ok := ParseClientHelloSNI(big); ok {
		t.Fatal("record over 16 KB accepted")
	}
}
