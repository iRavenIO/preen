package datafile

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"crypto/ed25519"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	magic         = "PREENDAT"
	formatVersion = 1

	maxHeader  = 65536
	maxBody    = 256 << 20 // compressed body
	maxLine    = 1 << 20
	sigSize    = ed25519.SignatureSize
	minFileLen = len(magic) + 1 + 4 + 1 + 8 + sigSize
)

// maxCount is the most lines a jsonl file may hold.
const maxCount = 10_000_000

var (
	kindRE   = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)
	semverRE = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)
)

// Header describes a data file.
type Header struct {
	Kind     string
	Version  int64
	Created  time.Time
	MinPreen string
	// Count is the number of lines (jsonl) or the decompressed length in bytes
	// (binary).
	Count int
	// Encoding is "jsonl" or "binary". An empty value in Encode means jsonl.
	Encoding string
}

// Body encodings.
const (
	EncodingJSONL  = "jsonl"
	EncodingBinary = "binary"
	// EncodingPlain is a binary body stored as it is, not compressed, so that
	// a reader can map the file and use the body in place (LoadMapped).
	EncodingPlain = "plain"
)

type wireHeader struct {
	Kind     *string `json:"kind"`
	Version  *int64  `json:"version"`
	Created  *string `json:"created"`
	MinPreen *string `json:"min_preen"`
	Count    *int    `json:"count"`
	Encoding *string `json:"encoding"`
}

type outHeader struct {
	Kind     string `json:"kind"`
	Version  int64  `json:"version"`
	Created  string `json:"created"`
	MinPreen string `json:"min_preen"`
	Count    int    `json:"count"`
	Encoding string `json:"encoding,omitempty"`
}

const timeLayout = "2006-01-02T15:04:05Z"

func checkHeader(h Header) error {
	if !kindRE.MatchString(h.Kind) {
		return fail(KindBadFormat, "kind is not valid")
	}
	if h.Version <= 0 {
		return fail(KindBadFormat, "version must be above zero")
	}
	if !semverRE.MatchString(h.MinPreen) {
		return fail(KindBadFormat, "min_preen is not X.Y.Z")
	}
	if h.Count < 0 {
		return fail(KindBadFormat, "count is negative")
	}
	if h.Encoding != EncodingBinary && h.Encoding != EncodingPlain && h.Count > maxCount {
		return fail(KindBadFormat, "count is over the limit")
	}
	switch h.Encoding {
	case "", EncodingJSONL, EncodingBinary, EncodingPlain:
	default:
		return fail(KindBadFormat, "encoding is not known")
	}
	return nil
}

// Encode builds a signed file. The header's Count must equal len(entries).
func Encode(h Header, entries []json.RawMessage, key ed25519.PrivateKey) ([]byte, error) {
	if h.Encoding == EncodingBinary {
		return nil, fail(KindBadFormat, "use EncodeRaw for a binary body")
	}
	if len(key) != ed25519.PrivateKeySize {
		return nil, errors.New("datafile: bad private key")
	}
	if err := checkHeader(h); err != nil {
		return nil, err
	}
	if h.Count != len(entries) {
		return nil, fail(KindBadFormat, "count does not match the entries")
	}
	var body bytes.Buffer
	zw := gzip.NewWriter(&body)
	var inflated int64
	for i, e := range entries {
		var line bytes.Buffer
		if err := json.Compact(&line, e); err != nil {
			return nil, fail(KindBadEntry, fmt.Sprintf("entry %d is not JSON", i+1))
		}
		if line.Len() > maxLine {
			return nil, fail(KindBadEntry, fmt.Sprintf("entry %d is too long", i+1))
		}
		line.WriteByte('\n')
		inflated += int64(line.Len())
		if inflated > maxInflated {
			return nil, fail(KindTooLarge, "entries are too large")
		}
		if _, err := zw.Write(line.Bytes()); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return assemble(h, body.Bytes(), key)
}

// EncodeRaw builds a signed file with a binary body. The header's Count is
// set to len(body), the decompressed length.
func EncodeRaw(h Header, body []byte, key ed25519.PrivateKey) ([]byte, error) {
	if len(key) != ed25519.PrivateKeySize {
		return nil, errors.New("datafile: bad private key")
	}
	if int64(len(body)) > maxInflated {
		return nil, fail(KindTooLarge, "body is too large")
	}
	h.Encoding = EncodingBinary
	h.Count = len(body)
	if err := checkHeader(h); err != nil {
		return nil, err
	}
	var zb bytes.Buffer
	zw := gzip.NewWriter(&zb)
	if _, err := zw.Write(body); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return assemble(h, zb.Bytes(), key)
}

// EncodePlain builds a signed file whose binary body is stored as it is. The
// header's Count is set to len(body).
func EncodePlain(h Header, body []byte, key ed25519.PrivateKey) ([]byte, error) {
	if len(key) != ed25519.PrivateKeySize {
		return nil, errors.New("datafile: bad private key")
	}
	h.Encoding = EncodingPlain
	h.Count = len(body)
	if err := checkHeader(h); err != nil {
		return nil, err
	}
	return assemble(h, body, key)
}

func assemble(h Header, body []byte, key ed25519.PrivateKey) ([]byte, error) {
	if len(body) > maxBody {
		return nil, fail(KindTooLarge, "body is too large")
	}
	enc := h.Encoding
	if enc == EncodingJSONL {
		enc = ""
	}
	hj, err := json.Marshal(outHeader{h.Kind, h.Version, h.Created.UTC().Format(timeLayout), h.MinPreen, h.Count, enc})
	if err != nil {
		return nil, err
	}
	if len(hj) < 1 || len(hj) > maxHeader {
		return nil, fail(KindBadFormat, "header length")
	}
	var out bytes.Buffer
	out.WriteString(magic)
	out.WriteByte(formatVersion)
	out.Write(binary.BigEndian.AppendUint32(nil, uint32(len(hj))))
	out.Write(hj)
	out.Write(binary.BigEndian.AppendUint64(nil, uint64(len(body))))
	out.Write(body)
	out.Write(ed25519.Sign(key, out.Bytes()))
	return out.Bytes(), nil
}

// Decode checks and opens a file. Only after the signature is valid does it
// parse the header and unpack the body.
func Decode(raw []byte, wantKind string, pub ed25519.PublicKey, preenVersion string) (Header, []json.RawMessage, error) {
	h, entries, _, err := decode(raw, wantKind, pub, preenVersion, EncodingJSONL)
	return h, entries, err
}

// DecodeRaw is Decode for a file with a binary body. It refuses a jsonl file
// as bad-format, and Decode refuses a binary one.
func DecodeRaw(raw []byte, wantKind string, pub ed25519.PublicKey, preenVersion string) (Header, []byte, error) {
	h, _, body, err := decode(raw, wantKind, pub, preenVersion, EncodingBinary)
	return h, body, err
}

// DecodePlain is Decode for a file whose binary body is stored as it is. The
// body it gives is a slice of raw.
func DecodePlain(raw []byte, wantKind string, pub ed25519.PublicKey, preenVersion string) (Header, []byte, error) {
	h, _, body, err := decode(raw, wantKind, pub, preenVersion, EncodingPlain)
	return h, body, err
}

func decode(raw []byte, wantKind string, pub ed25519.PublicKey, preenVersion, wantEnc string) (Header, []json.RawMessage, []byte, error) {
	var zero Header
	if len(pub) != ed25519.PublicKeySize {
		return zero, nil, nil, errors.New("datafile: bad public key")
	}
	if len(raw) < minFileLen || string(raw[:len(magic)]) != magic {
		return zero, nil, nil, fail(KindBadFormat, "not a Preen data file")
	}
	if raw[len(magic)] != formatVersion {
		return zero, nil, nil, fail(KindBadFormat, "unknown format version")
	}
	off := len(magic) + 1
	hl := int64(binary.BigEndian.Uint32(raw[off:]))
	off += 4
	if hl < 1 || hl > maxHeader {
		return zero, nil, nil, fail(KindBadFormat, "header length out of range")
	}
	hdrEnd := int64(off) + hl
	if hdrEnd+8+sigSize > int64(len(raw)) {
		return zero, nil, nil, fail(KindBadFormat, "file is too short")
	}
	bl := binary.BigEndian.Uint64(raw[hdrEnd:])
	if bl > maxBody {
		return zero, nil, nil, fail(KindTooLarge, "body length over the limit")
	}
	bodyStart := hdrEnd + 8
	if bodyStart+int64(bl)+sigSize != int64(len(raw)) {
		return zero, nil, nil, fail(KindBadFormat, "lengths do not fill the file")
	}
	sigAt := len(raw) - sigSize
	if !ed25519.Verify(pub, raw[:sigAt], raw[sigAt:]) {
		return zero, nil, nil, fail(KindBadSignature, "signature does not match")
	}

	h, err := parseHeader(raw[off:hdrEnd])
	if err != nil {
		return zero, nil, nil, err
	}
	if h.Kind != wantKind {
		return zero, nil, nil, fail(KindWrongKind, "file is of kind "+h.Kind)
	}
	if newer(h.MinPreen, preenVersion) {
		return zero, nil, nil, fail(KindTooNew, "needs Preen "+h.MinPreen)
	}
	if h.Encoding != wantEnc {
		return zero, nil, nil, fail(KindBadFormat, "body encoding is "+h.Encoding+", not "+wantEnc)
	}
	if wantEnc == EncodingPlain {
		if int64(h.Count) != int64(bl) {
			return zero, nil, nil, fail(KindBadFormat, "body length does not match the count")
		}
		end := bodyStart + int64(bl)
		return h, nil, raw[bodyStart:end:end], nil
	}
	if wantEnc == EncodingBinary {
		body, err := readBinary(raw[bodyStart:bodyStart+int64(bl)], h.Count)
		if err != nil {
			return zero, nil, nil, err
		}
		return h, nil, body, nil
	}
	entries, err := readBody(raw[bodyStart:bodyStart+int64(bl)], h.Count)
	if err != nil {
		return zero, nil, nil, err
	}
	return h, entries, nil, nil
}

func parseHeader(b []byte) (Header, error) {
	var w wireHeader
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&w); err != nil {
		return Header{}, fail(KindBadFormat, "header is not valid")
	}
	if _, err := dec.Token(); err != io.EOF {
		return Header{}, fail(KindBadFormat, "header has trailing data")
	}
	if w.Kind == nil || w.Version == nil || w.Created == nil || w.MinPreen == nil || w.Count == nil {
		return Header{}, fail(KindBadFormat, "header misses a field")
	}
	t, err := time.Parse(time.RFC3339, *w.Created)
	if err != nil || !strings.HasSuffix(*w.Created, "Z") {
		return Header{}, fail(KindBadFormat, "created is not RFC 3339 UTC")
	}
	h := Header{Kind: *w.Kind, Version: *w.Version, Created: t.UTC(), MinPreen: *w.MinPreen, Count: *w.Count, Encoding: EncodingJSONL}
	if w.Encoding != nil {
		h.Encoding = *w.Encoding
	}
	if err := checkHeader(h); err != nil {
		return Header{}, err
	}
	return h, nil
}

// countReader refuses to deliver more than max bytes.
type countReader struct {
	r    io.Reader
	n    int64
	max  int64
	over bool
}

func (c *countReader) Read(p []byte) (int, error) {
	if c.over {
		return 0, errInflated
	}
	n, err := c.r.Read(p)
	c.n += int64(n)
	if c.n > c.max {
		c.over = true
		return 0, errInflated
	}
	return n, err
}

var errInflated = errors.New("decompressed body over the limit")

// readBinary unpacks a binary body of exactly want bytes.
func readBinary(body []byte, want int) ([]byte, error) {
	if int64(want) > maxInflated {
		return nil, fail(KindTooLarge, "decompressed body over the limit")
	}
	zr, err := gzip.NewReader(bytes.NewReader(body))
	if err != nil {
		return nil, fail(KindBadFormat, "body is not gzip")
	}
	cr := &countReader{r: zr, max: maxInflated}
	out, err := io.ReadAll(io.LimitReader(cr, int64(want)+1))
	if err != nil {
		if errors.Is(err, errInflated) {
			return nil, fail(KindTooLarge, "decompressed body over the limit")
		}
		return nil, fail(KindBadFormat, "body is damaged")
	}
	if len(out) != want {
		return nil, fail(KindBadFormat, "body length does not match the count")
	}
	return out, nil
}

func readBody(body []byte, count int) ([]json.RawMessage, error) {
	zr, err := gzip.NewReader(bytes.NewReader(body))
	if err != nil {
		return nil, fail(KindBadFormat, "body is not gzip")
	}
	cr := &countReader{r: zr, max: maxInflated}
	br := bufio.NewReaderSize(cr, 64<<10)
	var entries []json.RawMessage
	var acc []byte
	for {
		chunk, err := br.ReadSlice('\n')
		acc = append(acc, chunk...)
		if len(acc) > maxLine+1 {
			return nil, fail(KindBadEntry, "a line is too long")
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if err != nil {
			if errors.Is(err, errInflated) {
				return nil, fail(KindTooLarge, "decompressed body over the limit")
			}
			if err == io.EOF && len(acc) == 0 {
				break
			}
			if err == io.EOF {
				return nil, fail(KindBadEntry, "last line has no newline")
			}
			return nil, fail(KindBadFormat, "body is damaged")
		}
		line := acc[:len(acc)-1]
		if len(line) > maxLine {
			return nil, fail(KindBadEntry, "a line is too long")
		}
		if len(entries) >= count {
			return nil, fail(KindBadEntry, "more lines than the header's count")
		}
		if !json.Valid(line) {
			return nil, fail(KindBadEntry, "line "+strconv.Itoa(len(entries)+1)+" is not JSON")
		}
		entries = append(entries, json.RawMessage(bytes.Clone(line)))
		acc = acc[:0]
	}
	if len(entries) != count {
		return nil, fail(KindBadEntry, "fewer lines than the header's count")
	}
	return entries, nil
}

// parseVersion reads the leading X.Y.Z of a version such as "v0.3.0" or
// "0.3.0-2-gabc". ok is false when there is none.
func parseVersion(s string) (v [3]int, ok bool) {
	s = strings.TrimPrefix(s, "v")
	if i := strings.IndexAny(s, "-+ "); i >= 0 {
		s = s[:i]
	}
	parts := strings.Split(s, ".")
	if len(parts) != 3 {
		return v, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return v, false
		}
		v[i] = n
	}
	return v, true
}

// IsVersion says whether s begins with X.Y.Z, the form a data file's oldest
// Preen is compared with.
func IsVersion(s string) bool {
	_, ok := parseVersion(s)
	return ok
}

// newer reports whether min is greater than the running version. "dev", an
// empty string and anything that is not a version count as the newest Preen:
// min_preen is a compatibility hint, the signature is the security check.
func newer(min, running string) bool {
	m, ok := parseVersion(min)
	if !ok {
		return true
	}
	r, ok := parseVersion(running)
	if !ok {
		return false
	}
	for i := range m {
		if m[i] != r[i] {
			return m[i] > r[i]
		}
	}
	return false
}
