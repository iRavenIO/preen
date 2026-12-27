package datafile

import (
	"bytes"
	"compress/gzip"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func testKey(t testing.TB) (ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return pub, priv
}

func hdr(kind string, version int64, count int) Header {
	return Header{Kind: kind, Version: version, Created: time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC), MinPreen: "0.3.0", Count: count}
}

// ents gives n valid malware entries.
func ents(n int) []json.RawMessage {
	var out []json.RawMessage
	for i := 0; i < n; i++ {
		out = append(out, json.RawMessage(`{"id":"e`+itoa(i)+`","family":"F","severity":"malware","desc":"d","hash":"`+strings.Repeat("ab", 32)+`"}`))
	}
	return out
}

func mustEncode(t testing.TB, h Header, e []json.RawMessage, key ed25519.PrivateKey) []byte {
	t.Helper()
	b, err := Encode(h, e, key)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// rawFile assembles a signed file from parts, so tests can sign what Encode
// would never write.
func rawFile(hdrJSON string, body []byte, key ed25519.PrivateKey) []byte {
	var out bytes.Buffer
	out.WriteString(magic)
	out.WriteByte(formatVersion)
	out.Write(binary.BigEndian.AppendUint32(nil, uint32(len(hdrJSON))))
	out.WriteString(hdrJSON)
	out.Write(binary.BigEndian.AppendUint64(nil, uint64(len(body))))
	out.Write(body)
	out.Write(ed25519.Sign(key, out.Bytes()))
	return out.Bytes()
}

func gz(s string) []byte {
	var b bytes.Buffer
	w := gzip.NewWriter(&b)
	w.Write([]byte(s))
	w.Close()
	return b.Bytes()
}

func hjson(count int) string {
	return `{"kind":"malware","version":1,"created":"2026-12-03T10:00:00Z","min_preen":"0.3.0","count":` + itoa(count) + `}`
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }

func wantKind(t *testing.T, err error, want error) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Fatalf("got %v, want %v", err, want)
	}
}

func TestRoundTrip(t *testing.T) {
	pub, priv := testKey(t)
	in := ents(3)
	raw := mustEncode(t, hdr("malware", 7, 3), in, priv)
	h, out, err := Decode(raw, "malware", pub, "v0.3.1")
	if err != nil {
		t.Fatal(err)
	}
	if h.Version != 7 || h.Kind != "malware" || h.Count != 3 || h.MinPreen != "0.3.0" || !h.Created.Equal(time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)) {
		t.Fatalf("header %+v", h)
	}
	if len(out) != 3 || string(out[1]) != string(in[1]) {
		t.Fatalf("entries %q", out)
	}
	// Zero entries are fine.
	raw = mustEncode(t, hdr("malware", 1, 0), nil, priv)
	if _, out, err = Decode(raw, "malware", pub, "dev"); err != nil || len(out) != 0 {
		t.Fatalf("empty: %v %v", out, err)
	}
}

func TestFlippedByteRefused(t *testing.T) {
	pub, priv := testKey(t)
	raw := mustEncode(t, hdr("malware", 7, 2), ents(2), priv)
	hl := int(binary.BigEndian.Uint32(raw[9:]))
	for name, at := range map[string]int{
		"header":    13 + hl/2,
		"body":      13 + hl + 8 + 5,
		"signature": len(raw) - 10,
	} {
		t.Run(name, func(t *testing.T) {
			bad := bytes.Clone(raw)
			bad[at] ^= 0x01
			_, _, err := Decode(bad, "malware", pub, "dev")
			wantKind(t, err, ErrBadSignature)
		})
	}
	// A signature of another key is refused too.
	other, _ := testKey(t)
	_, _, err := Decode(raw, "malware", other, "dev")
	wantKind(t, err, ErrBadSignature)
}

func TestWrongKindAndTooNew(t *testing.T) {
	pub, priv := testKey(t)
	raw := mustEncode(t, hdr("malware", 7, 1), ents(1), priv)
	_, _, err := Decode(raw, "geoip", pub, "dev")
	wantKind(t, err, ErrWrongKind)

	h := hdr("malware", 7, 1)
	h.MinPreen = "1.2.0"
	raw = mustEncode(t, h, ents(1), priv)
	for _, v := range []string{"v1.1.9", "1.1.99-3-gabc", "0.3.0"} {
		_, _, err = Decode(raw, "malware", pub, v)
		wantKind(t, err, ErrTooNew)
	}
	for _, v := range []string{"v1.2.0", "1.10.0", "2.0.0", "dev", ""} {
		if _, _, err = Decode(raw, "malware", pub, v); err != nil {
			t.Fatalf("%q: %v", v, err)
		}
	}
}

func TestShapeRefused(t *testing.T) {
	pub, priv := testKey(t)
	raw := mustEncode(t, hdr("malware", 7, 1), ents(1), priv)
	cases := map[string][]byte{
		"truncated by one": raw[:len(raw)-1],
		"truncated short":  raw[:20],
		"empty":            nil,
		"trailing byte":    append(bytes.Clone(raw), 0),
		"bad magic":        append([]byte("PREENDXT"), raw[8:]...),
	}
	v2 := bytes.Clone(raw)
	v2[8] = 2
	cases["format version 2"] = v2
	for name, b := range cases {
		t.Run(name, func(t *testing.T) {
			_, _, err := Decode(b, "malware", pub, "dev")
			wantKind(t, err, ErrBadFormat)
		})
	}
	for _, n := range []uint32{0, 65537, 0xffffffff} {
		b := bytes.Clone(raw)
		binary.BigEndian.PutUint32(b[9:], n)
		_, _, err := Decode(b, "malware", pub, "dev")
		wantKind(t, err, ErrBadFormat)
	}
	// Body length over the cap is refused as too large, before any signature work.
	hl := int(binary.BigEndian.Uint32(raw[9:]))
	b := bytes.Clone(raw)
	binary.BigEndian.PutUint64(b[13+hl:], maxBody+1)
	_, _, err := Decode(b, "malware", pub, "dev")
	wantKind(t, err, ErrTooLarge)
	// A body length that does not fill the file is a bad format.
	b = bytes.Clone(raw)
	binary.BigEndian.PutUint64(b[13+hl:], 3)
	_, _, err = Decode(b, "malware", pub, "dev")
	wantKind(t, err, ErrBadFormat)
}

func TestSignedButMalformed(t *testing.T) {
	pub, priv := testKey(t)
	good := gz(`{"a":1}` + "\n")
	cases := map[string][]byte{
		"unknown header field": rawFile(strings.Replace(hjson(1), `"count"`, `"extra":1,"count"`, 1), good, priv),
		"missing header field": rawFile(`{"kind":"malware","version":1,"created":"2026-12-03T10:00:00Z","min_preen":"0.3.0"}`, good, priv),
		"bad kind":             rawFile(strings.Replace(hjson(1), `"malware"`, `"Mal ware"`, 1), good, priv),
		"zero version":         rawFile(strings.Replace(hjson(1), `"version":1`, `"version":0`, 1), good, priv),
		"bad min_preen":        rawFile(strings.Replace(hjson(1), `0.3.0`, `0.3`, 1), good, priv),
		"bad created":          rawFile(strings.Replace(hjson(1), `2026-12-03T10:00:00Z`, `yesterday`, 1), good, priv),
		"negative count":       rawFile(hjson(-1), good, priv),
		"header trailing data": rawFile(hjson(1)+" {}", good, priv),
		"body not gzip":        rawFile(hjson(1), []byte("plain text, not gzip"), priv),
	}
	for name, b := range cases {
		t.Run(name, func(t *testing.T) {
			_, _, err := Decode(b, "malware", pub, "dev")
			wantKind(t, err, ErrBadFormat)
		})
	}
}

func TestBodyLines(t *testing.T) {
	pub, priv := testKey(t)
	cases := map[string][]byte{
		"fewer lines than count": rawFile(hjson(2), gz(`{"a":1}`+"\n"), priv),
		"more lines than count":  rawFile(hjson(1), gz(`{"a":1}`+"\n"+`{"a":2}`+"\n"), priv),
		"line is not JSON":       rawFile(hjson(1), gz("not json\n"), priv),
		"blank line":             rawFile(hjson(1), gz("\n"), priv),
		"no final newline":       rawFile(hjson(1), gz(`{"a":1}`), priv),
		"line over 1 MiB":        rawFile(hjson(1), gz(`"`+strings.Repeat("a", maxLine)+`"`+"\n"), priv),
	}
	for name, b := range cases {
		t.Run(name, func(t *testing.T) {
			_, _, err := Decode(b, "malware", pub, "dev")
			wantKind(t, err, ErrBadEntry)
		})
	}
	// A line just under the cap is fine.
	ok := rawFile(hjson(1), gz(`"`+strings.Repeat("a", maxLine-3)+`"`+"\n"), priv)
	if _, _, err := Decode(ok, "malware", pub, "dev"); err != nil {
		t.Fatal(err)
	}
}

func TestEncodeRefusals(t *testing.T) {
	_, priv := testKey(t)
	if _, err := Encode(hdr("malware", 1, 2), ents(1), priv); err == nil {
		t.Fatal("count mismatch accepted")
	}
	if _, err := Encode(hdr("Bad Kind", 1, 0), nil, priv); err == nil {
		t.Fatal("bad kind accepted")
	}
	if _, err := Encode(hdr("malware", 1, 1), []json.RawMessage{json.RawMessage("{")}, priv); err == nil {
		t.Fatal("invalid JSON accepted")
	}
	if _, err := Encode(hdr("malware", 1, 0), nil, ed25519.PrivateKey("short")); err == nil {
		t.Fatal("short key accepted")
	}
}

func TestTrustedKey(t *testing.T) {
	if len(TrustedKey()) != ed25519.PublicKeySize {
		t.Fatal("trusted key has the wrong size")
	}
}

func TestBinaryRoundTrip(t *testing.T) {
	pub, priv := testKey(t)
	body := bytes.Repeat([]byte{0, 1, 2, 255, '\n'}, 1000)
	raw, err := EncodeRaw(hdr("geoip", 3, 0), body, priv)
	if err != nil {
		t.Fatal(err)
	}
	h, out, err := DecodeRaw(raw, "geoip", pub, "dev")
	if err != nil || !bytes.Equal(out, body) || h.Count != len(body) || h.Encoding != EncodingBinary {
		t.Fatalf("%+v %v", h, err)
	}
	// An empty body is fine.
	raw, _ = EncodeRaw(hdr("geoip", 3, 0), nil, priv)
	if _, out, err = DecodeRaw(raw, "geoip", pub, "dev"); err != nil || len(out) != 0 {
		t.Fatalf("%v %v", out, err)
	}
	// A flipped byte is refused by the signature.
	raw, _ = EncodeRaw(hdr("geoip", 3, 0), body, priv)
	raw[len(raw)-70] ^= 1
	_, _, err = DecodeRaw(raw, "geoip", pub, "dev")
	wantKind(t, err, ErrBadSignature)
}

func TestBinaryWrongDecoderAndCount(t *testing.T) {
	pub, priv := testKey(t)
	bin, _ := EncodeRaw(hdr("geoip", 3, 0), []byte("abc"), priv)
	_, _, err := Decode(bin, "geoip", pub, "dev")
	wantKind(t, err, ErrBadFormat)
	jl := mustEncode(t, hdr("geoip", 3, 1), ents(1), priv)
	_, _, err = DecodeRaw(jl, "geoip", pub, "dev")
	wantKind(t, err, ErrBadFormat)
	if _, err := Encode(Header{Kind: "geoip", Version: 1, MinPreen: "0.3.0", Encoding: EncodingBinary}, nil, priv); err == nil {
		t.Fatal("Encode took a binary header")
	}

	bh := func(count int) string {
		return `{"kind":"geoip","version":1,"created":"2026-12-03T10:00:00Z","min_preen":"0.3.0","count":` + itoa(count) + `,"encoding":"binary"}`
	}
	if _, _, err := DecodeRaw(rawFile(bh(3), gz("abc"), priv), "geoip", pub, "dev"); err != nil {
		t.Fatal(err)
	}
	for name, b := range map[string][]byte{
		"count too big":    rawFile(bh(4), gz("abc"), priv),
		"count too small":  rawFile(bh(2), gz("abc"), priv),
		"unknown encoding": rawFile(strings.Replace(bh(3), "binary", "xml", 1), gz("abc"), priv),
	} {
		t.Run(name, func(t *testing.T) {
			_, _, err := DecodeRaw(b, "geoip", pub, "dev")
			wantKind(t, err, ErrBadFormat)
		})
	}
}
