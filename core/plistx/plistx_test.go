package plistx

import (
	"bytes"
	"encoding/binary"
	"errors"
	"math"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
	"unicode/utf16"
)

// ---- a small writer of binary lists, for the tests ------------------------

type bw struct {
	objs [][]byte
}

func (w *bw) add(b []byte) int { w.objs = append(w.objs, b); return len(w.objs) - 1 }

func lenHead(hi byte, n int) []byte {
	if n < 15 {
		return []byte{hi<<4 | byte(n)}
	}
	return append([]byte{hi<<4 | 0x0F, 0x11}, byte(n>>8), byte(n))
}

// build lays the objects out; top is the index of the root. Refs are 2 bytes,
// offsets 4 bytes.
func (w *bw) build(top int) []byte {
	out := []byte("bplist00")
	var offs []int
	for _, o := range w.objs {
		offs = append(offs, len(out))
		out = append(out, o...)
	}
	tab := len(out)
	for _, o := range offs {
		out = binary.BigEndian.AppendUint32(out, uint32(o))
	}
	tr := make([]byte, 32)
	tr[6], tr[7] = 4, 2
	binary.BigEndian.PutUint64(tr[8:], uint64(len(w.objs)))
	binary.BigEndian.PutUint64(tr[16:], uint64(top))
	binary.BigEndian.PutUint64(tr[24:], uint64(tab))
	return append(out, tr...)
}

func ref(i int) []byte { return []byte{byte(i >> 8), byte(i)} }

func (w *bw) str(s string) int {
	return w.add(append(lenHead(5, len(s)), s...))
}
func (w *bw) u16(s string) int {
	u := utf16.Encode([]rune(s))
	b := lenHead(6, len(u))
	for _, c := range u {
		b = binary.BigEndian.AppendUint16(b, c)
	}
	return w.add(b)
}
func (w *bw) arr(refs ...int) int {
	b := lenHead(0xA, len(refs))
	for _, r := range refs {
		b = append(b, ref(r)...)
	}
	return w.add(b)
}
func (w *bw) dict(keys, vals []int) int {
	b := lenHead(0xD, len(keys))
	for _, r := range keys {
		b = append(b, ref(r)...)
	}
	for _, r := range vals {
		b = append(b, ref(r)...)
	}
	return w.add(b)
}

func TestBinaryEveryType(t *testing.T) {
	w := &bw{}
	k := func(s string) int { return w.str(s) }
	vInt1 := w.add([]byte{0x10, 7})
	vInt8 := w.add(append([]byte{0x13}, binary.BigEndian.AppendUint64(nil, uint64(1)<<40)...))
	vInt16 := w.add(append([]byte{0x14}, append(make([]byte, 8), binary.BigEndian.AppendUint64(nil, 99)...)...))
	vNeg := w.add(append([]byte{0x13}, binary.BigEndian.AppendUint64(nil, math.MaxUint64)...))
	vReal := w.add(append([]byte{0x23}, binary.BigEndian.AppendUint64(nil, math.Float64bits(1.5))...))
	vReal32 := w.add(append([]byte{0x22}, binary.BigEndian.AppendUint32(nil, math.Float32bits(2.5))...))
	vDate := w.add(append([]byte{0x33}, binary.BigEndian.AppendUint64(nil, math.Float64bits(86400))...))
	vData := w.add(append(lenHead(4, 3), 1, 2, 3))
	vTrue, vFalse, vNull := w.add([]byte{0x09}), w.add([]byte{0x08}), w.add([]byte{0x00})
	vUID := w.add([]byte{0x80, 5})
	vAscii := w.str("hello")
	vU16 := w.u16("héllo \U0001F600")
	long := strings.Repeat("a", 300)
	vLong := w.str(long)
	item := w.str("item")
	vArr := w.arr(item, vAscii)
	names := []string{"i1", "i8", "i16", "neg", "r", "r32", "d", "data", "t", "f", "n", "uid", "a", "u", "long", "arr"}
	vals := []int{vInt1, vInt8, vInt16, vNeg, vReal, vReal32, vDate, vData, vTrue, vFalse, vNull, vUID, vAscii, vU16, vLong, vArr}
	var keys []int
	for _, n := range names {
		keys = append(keys, k(n))
	}
	top := w.dict(keys, vals)
	got, err := Parse(w.build(top))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"i1": int64(7), "i8": int64(1) << 40, "i16": int64(99), "neg": int64(-1),
		"r": 1.5, "r32": 2.5, "d": time.Date(2001, 1, 2, 0, 0, 0, 0, time.UTC),
		"data": []byte{1, 2, 3}, "t": true, "f": false, "n": nil, "uid": UID(5),
		"a": "hello", "u": "héllo \U0001F600", "long": long, "arr": []any{"item", "hello"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v\nwant %#v", got, want)
	}
}

const xmlSample = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>s</key><string>a &amp; b</string>
	<key>i</key><integer>-12</integer>
	<key>r</key><real>2.5</real>
	<key>t</key><true/>
	<key>f</key><false/>
	<key>d</key><date>2001-01-02T00:00:00Z</date>
	<key>data</key><data>AQID</data>
	<key>arr</key><array><string>x</string><integer>1</integer></array>
	<key>sub</key><dict><key>k</key><string>v</string></dict>
</dict>
</plist>`

func TestXMLEveryType(t *testing.T) {
	got, err := Parse([]byte(xmlSample))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"s": "a & b", "i": int64(-12), "r": 2.5, "t": true, "f": false,
		"d": time.Date(2001, 1, 2, 0, 0, 0, 0, time.UTC), "data": []byte{1, 2, 3},
		"arr": []any{"x", int64(1)}, "sub": map[string]any{"k": "v"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v\nwant %#v", got, want)
	}
}

func mustFail(t *testing.T, name string, data []byte) {
	t.Helper()
	_, err := Parse(data)
	if err == nil {
		t.Fatalf("%s: accepted", name)
	}
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("%s: error %v does not wrap ErrInvalid", name, err)
	}
}

func TestTruncated(t *testing.T) {
	w := &bw{}
	a, b := w.str("a"), w.str("b")
	good := w.build(w.arr(a, b))
	if _, err := Parse(good); err != nil {
		t.Fatal(err)
	}
	for n := 0; n < len(good); n++ {
		if _, err := Parse(good[:n]); err == nil {
			t.Fatalf("a binary list cut to %d bytes was accepted", n)
		}
	}
	x := []byte(xmlSample)
	for _, n := range []int{0, 10, len(x) / 2, len(x) - 10} {
		mustFail(t, "xml cut", x[:n])
	}
}

func TestCycle(t *testing.T) {
	w := &bw{}
	// Object 0 is an array that holds itself.
	w.add(append(lenHead(0xA, 1), ref(0)...))
	mustFail(t, "self cycle", w.build(0))

	w = &bw{}
	// Two dictionaries that hold each other.
	k := w.str("k")
	w.add(append(append(lenHead(0xD, 1), ref(k)...), ref(2)...)) // 1 -> 2
	w.add(append(append(lenHead(0xD, 1), ref(k)...), ref(1)...)) // 2 -> 1
	mustFail(t, "two-object cycle", w.build(1))
}

func TestSharedObjectIsNotACycle(t *testing.T) {
	w := &bw{}
	s := w.str("shared")
	if _, err := Parse(w.build(w.arr(s, s, s))); err != nil {
		t.Fatalf("one object used three times is not a cycle: %v", err)
	}
}

func TestHugeCount(t *testing.T) {
	// An array that says it has a million entries in a file of a few bytes.
	w := &bw{}
	w.add(append([]byte{0xAF, 0x11}, 0x0F, 0x42)) // count 3906, no refs follow
	mustFail(t, "array count past the data", w.build(0))
	w = &bw{}
	w.add([]byte{0x5F, 0x14, 0xFF, 0xFF, 0xFF, 0xFF}) // string of 4 GiB
	mustFail(t, "string count past the data", w.build(0))
	w = &bw{}
	w.add([]byte{0xDF, 0x13, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF}) // 8-byte count
	mustFail(t, "dict count of 2^64-1", w.build(0))

	// The trailer says 2^63 objects.
	good := func() []byte { w := &bw{}; return w.build(w.str("x")) }()
	big := append([]byte(nil), good...)
	binary.BigEndian.PutUint64(big[len(big)-32+8:], 1<<63)
	mustFail(t, "object count 2^63", big)
	big = append([]byte(nil), good...)
	binary.BigEndian.PutUint64(big[len(big)-32+8:], MaxObjects+1)
	mustFail(t, "object count over the limit", big)
	// The offset table starts past the file.
	big = append([]byte(nil), good...)
	binary.BigEndian.PutUint64(big[len(big)-32+24:], math.MaxUint64-3)
	mustFail(t, "offset table past the file", big)
	// Top object outside the table.
	big = append([]byte(nil), good...)
	binary.BigEndian.PutUint64(big[len(big)-32+16:], 9)
	mustFail(t, "top object outside", big)
	// Sizes of 0 and 9.
	for _, sz := range []byte{0, 9} {
		big = append([]byte(nil), good...)
		big[len(big)-32+6] = sz
		mustFail(t, "offset size", big)
	}
}

func TestBadRefAndOffset(t *testing.T) {
	w := &bw{}
	w.add(append(lenHead(0xA, 1), ref(7)...)) // ref 7 of a 1 object file
	mustFail(t, "ref outside", w.build(0))

	w = &bw{}
	w.str("x")
	data := w.build(0)
	// Point object 0 into the header.
	tab := binary.BigEndian.Uint64(data[len(data)-32+24:])
	binary.BigEndian.PutUint32(data[tab:], 2)
	mustFail(t, "offset in the header", data)
}

func TestDeepNesting(t *testing.T) {
	build := func(depth int) []byte {
		w := &bw{}
		leaf := w.str("x")
		cur := leaf
		for i := 0; i < depth; i++ {
			cur = w.arr(cur)
		}
		return w.build(cur)
	}
	if _, err := Parse(build(MaxDepth)); err != nil {
		t.Fatalf("depth %d must pass: %v", MaxDepth, err)
	}
	mustFail(t, "binary depth 65+", build(MaxDepth+5))
	mustFail(t, "binary depth 5000", build(5000))
	deep := strings.Repeat("<array>", 5000) + strings.Repeat("</array>", 5000)
	mustFail(t, "xml depth", []byte(`<plist>`+deep+`</plist>`))
}

func TestSharedBlowupIsDecodedOnce(t *testing.T) {
	// 40 levels, each an array that holds the level below twice: 2^40 visits
	// without the memo. Each object is decoded once, so this is quick.
	w := &bw{}
	cur := w.str("x")
	for i := 0; i < 40; i++ {
		cur = w.arr(cur, cur)
	}
	if _, err := Parse(w.build(cur)); err != nil {
		t.Fatalf("a shared list must parse: %v", err)
	}
}

// M1: 4,000 references to one 250 KB data object must not copy it 4,000 times.
func TestAmplificationIsBounded(t *testing.T) {
	w := &bw{}
	big := w.add(append(lenHead(4, 250_000), make([]byte, 250_000)...))
	refs := make([]int, 4000)
	for i := range refs {
		refs[i] = big
	}
	data := w.build(w.arr(refs...))
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	if _, err := Parse(data); err != nil {
		t.Fatal(err)
	}
	runtime.ReadMemStats(&after)
	if d := after.TotalAlloc - before.TotalAlloc; d > 64<<20 {
		t.Fatalf("a %d byte list allocated %d bytes", len(data), d)
	}
	// The same with strings and UTF-16 strings.
	w = &bw{}
	long := strings.Repeat("a", 200_000)
	s1, s2 := w.str(long), w.u16(long[:100_000])
	for i := range refs {
		refs[i] = []int{s1, s2}[i%2]
	}
	data = w.build(w.arr(refs...))
	runtime.ReadMemStats(&before)
	if _, err := Parse(data); err != nil {
		t.Fatal(err)
	}
	runtime.ReadMemStats(&after)
	if d := after.TotalAlloc - before.TotalAlloc; d > 64<<20 {
		t.Fatalf("strings: allocated %d bytes", d)
	}
}

func TestDecodedCap(t *testing.T) {
	p := &binParser{}
	if err := p.charge(MaxDecoded - 10); err != nil {
		t.Fatal(err)
	}
	if err := p.charge(11); err == nil || !errors.Is(err, ErrInvalid) {
		t.Fatalf("past the cap: %v", err)
	}
}

func TestUint64AndWideIntegers(t *testing.T) {
	got, err := Parse([]byte(`<plist><integer>18446744073709551615</integer></plist>`))
	if err != nil || got != uint64(math.MaxUint64) {
		t.Fatalf("xml uint64: %v %v", got, err)
	}
	w := &bw{}
	hi := append([]byte{0x14}, append(make([]byte, 8), binary.BigEndian.AppendUint64(nil, math.MaxUint64)...)...)
	w.add(hi)
	if got, err := Parse(w.build(0)); err != nil || got != uint64(math.MaxUint64) {
		t.Fatalf("binary 16-byte above int64: %v %v", got, err)
	}
	w = &bw{}
	w.add(append([]byte{0x14}, append(bytes.Repeat([]byte{0xff}, 8), binary.BigEndian.AppendUint64(nil, math.MaxUint64)...)...))
	if got, err := Parse(w.build(0)); err != nil || got != int64(-1) {
		t.Fatalf("binary 16-byte -1: %v %v", got, err)
	}
}

func TestInputLimit(t *testing.T) {
	_, err := Parse(make([]byte, MaxInput+1))
	if !errors.Is(err, ErrTooLarge) || errors.Is(err, ErrInvalid) {
		t.Fatalf("17 MiB: %v, want ErrTooLarge and not ErrInvalid", err)
	}
	mustFail(t, "empty", nil)
}

func TestXMLRefusals(t *testing.T) {
	for name, s := range map[string]string{
		"not plist":       `<foo/>`,
		"no value":        `<plist></plist>`,
		"two values":      `<plist><string>a</string><string>b</string></plist>`,
		"key no value":    `<plist><dict><key>a</key></dict></plist>`,
		"value no key":    `<plist><dict><string>a</string></dict></plist>`,
		"bad integer":     `<plist><integer>zz</integer></plist>`,
		"bad base64":      `<plist><data>!!!</data></plist>`,
		"bad date":        `<plist><date>yesterday</date></plist>`,
		"unknown element": `<plist><blob/></plist>`,
		"text in dict":    `<plist><dict>junk</dict></plist>`,
		"unknown entity":  `<plist><string>&bomb;</string></plist>`,
		"not xml":         `hello`,
	} {
		mustFail(t, name, []byte(s))
	}
}

func TestBadBinaryValues(t *testing.T) {
	for name, obj := range map[string][]byte{
		"ascii above 7F":  append(lenHead(5, 1), 0xC3),
		"odd null":        {0x0E},
		"integer size 5":  {0x15, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0},
		"real size 1":     {0x21, 0},
		"date nan":        append([]byte{0x33}, binary.BigEndian.AppendUint64(nil, math.Float64bits(math.NaN()))...),
		"16-byte too big": append([]byte{0x14}, bytes.Repeat([]byte{1}, 16)...),
	} {
		w := &bw{}
		w.add(obj)
		mustFail(t, name, w.build(0))
	}
	// A dictionary whose key is a number.
	w := &bw{}
	n := w.add([]byte{0x10, 1})
	v := w.str("v")
	mustFail(t, "key not a string", w.build(w.dict([]int{n}, []int{v})))
}

func FuzzParse(f *testing.F) {
	f.Add([]byte(xmlSample))
	w := &bw{}
	k, v := w.str("k"), w.u16("v")
	f.Add(w.build(w.dict([]int{k}, []int{v})))
	f.Add([]byte("bplist00"))
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, data []byte) {
		v, err := Parse(data)
		if err != nil && !errors.Is(err, ErrInvalid) && !errors.Is(err, ErrTooLarge) {
			t.Fatalf("error does not wrap ErrInvalid: %v", err)
		}
		if err == nil {
			_ = v
		}
	})
}
