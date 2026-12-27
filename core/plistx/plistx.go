// Package plistx reads property lists, XML and binary (bplist00), from memory.
// It is pure: it opens no file, and it bounds its input, its object count, its
// nesting and every allocation, so a hostile file can only fail.
package plistx

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
)

// Limits.
const (
	MaxInput   = 16 << 20
	MaxObjects = 1_000_000
	MaxDepth   = 64
	// MaxDecoded caps the bytes a parse decodes in all: each object is decoded
	// once, and its size counts here, so a file cannot make the reader hold
	// more than this however its references are laid out.
	MaxDecoded = 4 * MaxInput
)

// ErrInvalid wraps the error of a list that is not valid.
var ErrInvalid = errors.New("plistx: invalid property list")

// ErrTooLarge is the error of an input over MaxInput. It is not ErrInvalid:
// a list that is too large to read is unknown, not broken.
var ErrTooLarge = errors.New("plistx: property list is too large to read")

// UID is a binary property list uid object.
type UID uint64

func bad(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, args...))
}

// Parse reads an XML or binary property list. Values are map[string]any,
// []any, string, int64, uint64 (an integer above the int64 range), float64, bool,
// time.Time, []byte and UID. A binary null is nil. A key that a dictionary
// holds twice has its first value in a binary list and its last in an XML one,
// as in macOS. Parts of the result may be shared: a binary list can name one
// object many times. XML may be UTF-8, UTF-16 with a byte order mark or
// ISO-8859-1. The old text format is not read.
func Parse(data []byte) (any, error) {
	if len(data) > MaxInput {
		return nil, fmt.Errorf("%w: %d bytes, limit %d", ErrTooLarge, len(data), MaxInput)
	}
	if len(data) == 0 {
		return nil, bad("empty input")
	}
	if bytes.HasPrefix(data, []byte("bplist")) {
		return parseBinary(data)
	}
	return parseXML(data)
}

// ---- binary ---------------------------------------------------------------

type binParser struct {
	data    []byte // the whole input
	objEnd  uint64 // end of the object area: the start of the offset table
	offs    []uint64
	refSize uint64
	visits  int
	onPath  map[uint64]bool
	// done holds each object once decoded, by index; decoded counts its bytes.
	done    map[uint64]any
	decoded int
	// height is how many levels of values lie below each decoded object.
	height map[uint64]int
}

// charge adds n bytes to the decoded total and fails past MaxDecoded.
func (p *binParser) charge(n uint64) error {
	if n > uint64(MaxDecoded-p.decoded) {
		return bad("decoded data is larger than %d bytes", MaxDecoded)
	}
	p.decoded += int(n)
	return nil
}

func parseBinary(data []byte) (any, error) {
	if len(data) < 8+32 || string(data[:8]) != "bplist00" {
		return nil, bad("not a bplist00 file")
	}
	tr := data[len(data)-32:]
	offSize := uint64(tr[6])
	refSize := uint64(tr[7])
	numObjs := binary.BigEndian.Uint64(tr[8:16])
	top := binary.BigEndian.Uint64(tr[16:24])
	tableOff := binary.BigEndian.Uint64(tr[24:32])
	if offSize < 1 || offSize > 8 || refSize < 1 || refSize > 8 {
		return nil, bad("bad integer sizes in the trailer")
	}
	if numObjs == 0 || numObjs > MaxObjects {
		return nil, bad("object count %d is out of range", numObjs)
	}
	if top >= numObjs {
		return nil, bad("top object is outside the table")
	}
	trailerAt := uint64(len(data) - 32)
	if tableOff < 8 || tableOff > trailerAt || (trailerAt-tableOff)/offSize < numObjs {
		return nil, bad("offset table is outside the file")
	}
	// A reference of refSize bytes must be able to name every object.
	if refSize < 8 && numObjs > (uint64(1)<<(8*refSize)) {
		return nil, bad("reference size is too small for the object count")
	}
	p := &binParser{data: data, objEnd: tableOff, refSize: refSize, onPath: map[uint64]bool{}, done: map[uint64]any{}, height: map[uint64]int{}}
	p.offs = make([]uint64, numObjs) // numObjs <= MaxObjects and the table holds it
	for i := uint64(0); i < numObjs; i++ {
		o := readUint(data[tableOff+i*offSize : tableOff+(i+1)*offSize])
		if o < 8 || o >= tableOff {
			return nil, bad("object %d starts outside the object area", i)
		}
		p.offs[i] = o
	}
	return p.object(top, 0)
}

func readUint(b []byte) uint64 {
	var v uint64
	for _, c := range b {
		v = v<<8 | uint64(c)
	}
	return v
}

// need reports whether n bytes are inside the object area from pos.
func (p *binParser) need(pos, n uint64) bool {
	return pos <= p.objEnd && n <= p.objEnd-pos
}

func (p *binParser) object(idx uint64, depth int) (any, error) {
	if v, ok := p.done[idx]; ok {
		if depth+p.height[idx] > MaxDepth {
			return nil, bad("nesting is deeper than %d", MaxDepth)
		}
		return v, nil
	}
	v, err := p.decode(idx, depth)
	if err != nil {
		return nil, err
	}
	p.done[idx] = v
	return v, nil
}

func (p *binParser) decode(idx uint64, depth int) (any, error) {
	if depth > MaxDepth {
		return nil, bad("nesting is deeper than %d", MaxDepth)
	}
	if idx >= uint64(len(p.offs)) {
		return nil, bad("reference %d is outside the table", idx)
	}
	p.visits++
	if p.visits > MaxObjects {
		return nil, bad("more than %d objects", MaxObjects)
	}
	if p.onPath[idx] {
		return nil, bad("object %d contains itself", idx)
	}
	p.onPath[idx] = true
	defer delete(p.onPath, idx)

	pos := p.offs[idx]
	if !p.need(pos, 1) {
		return nil, bad("object %d is cut off", idx)
	}
	m := p.data[pos]
	pos++
	hi, lo := m>>4, uint64(m&0x0F)
	switch hi {
	case 0x0:
		switch m {
		case 0x00:
			return nil, nil
		case 0x08:
			return false, nil
		case 0x09:
			return true, nil
		}
		return nil, bad("unknown simple object %#x", m)
	case 0x1:
		if lo > 4 {
			return nil, bad("integer size %d", lo)
		}
		n := uint64(1) << lo
		if !p.need(pos, n) {
			return nil, bad("integer is cut off")
		}
		b := p.data[pos : pos+n]
		if n == 16 {
			hiPart, loPart := binary.BigEndian.Uint64(b[:8]), binary.BigEndian.Uint64(b[8:])
			switch {
			case hiPart == 0 && int64(loPart) < 0:
				return loPart, nil // above int64: a uint64
			case hiPart == 0 || hiPart == math.MaxUint64 && int64(loPart) < 0:
				return int64(loPart), nil
			}
			return nil, bad("integer does not fit 64 bits")
		}
		if n == 8 {
			return int64(binary.BigEndian.Uint64(b)), nil
		}
		return int64(readUint(b)), nil
	case 0x2:
		switch lo {
		case 2:
			if !p.need(pos, 4) {
				return nil, bad("real is cut off")
			}
			return float64(math.Float32frombits(binary.BigEndian.Uint32(p.data[pos:]))), nil
		case 3:
			if !p.need(pos, 8) {
				return nil, bad("real is cut off")
			}
			return math.Float64frombits(binary.BigEndian.Uint64(p.data[pos:])), nil
		}
		return nil, bad("real size %d", lo)
	case 0x3:
		if m != 0x33 || !p.need(pos, 8) {
			return nil, bad("bad date")
		}
		f := math.Float64frombits(binary.BigEndian.Uint64(p.data[pos:]))
		return appleTime(f)
	case 0x8:
		n := lo + 1
		if n > 8 || !p.need(pos, n) {
			return nil, bad("bad uid")
		}
		return UID(readUint(p.data[pos : pos+n])), nil
	case 0x4, 0x5, 0x6, 0xA, 0xD:
		count, next, err := p.count(lo, pos)
		if err != nil {
			return nil, err
		}
		pos = next
		return p.sized(hi, idx, count, pos, depth)
	}
	return nil, bad("unknown object marker %#x", m)
}

func appleTime(f float64) (any, error) {
	if math.IsNaN(f) || math.IsInf(f, 0) || math.Abs(f) > 1e12 {
		return nil, bad("date is out of range")
	}
	sec := math.Floor(f)
	return time.Unix(978307200+int64(sec), int64((f-sec)*1e9)).UTC(), nil
}

// count reads the length nibble, and the integer object after it when the
// nibble is 0xF. It returns the position after the length.
func (p *binParser) count(lo, pos uint64) (uint64, uint64, error) {
	if lo != 0x0F {
		return lo, pos, nil
	}
	if !p.need(pos, 1) {
		return 0, 0, bad("length is cut off")
	}
	m := p.data[pos]
	pos++
	if m>>4 != 0x1 || m&0x0F > 3 {
		return 0, 0, bad("length is not an integer of 1 to 8 bytes")
	}
	n := uint64(1) << (m & 0x0F)
	if !p.need(pos, n) {
		return 0, 0, bad("length is cut off")
	}
	v := readUint(p.data[pos : pos+n])
	if v > uint64(MaxInput) {
		return 0, 0, bad("length %d is too large", v)
	}
	return v, pos + n, nil
}

func (p *binParser) sized(hi byte, idx, count, pos uint64, depth int) (any, error) {
	switch hi {
	case 0x4:
		if !p.need(pos, count) {
			return nil, bad("data is cut off")
		}
		if err := p.charge(count + 16); err != nil {
			return nil, err
		}
		return append([]byte(nil), p.data[pos:pos+count]...), nil
	case 0x5:
		if !p.need(pos, count) {
			return nil, bad("string is cut off")
		}
		if err := p.charge(count + 16); err != nil {
			return nil, err
		}
		b := p.data[pos : pos+count]
		for _, c := range b {
			if c >= 0x80 {
				return nil, bad("ASCII string holds a byte above 0x7F")
			}
		}
		return string(b), nil
	case 0x6:
		if count > uint64(MaxInput)/2 || !p.need(pos, count*2) {
			return nil, bad("UTF-16 string is cut off")
		}
		if err := p.charge(count*4 + 16); err != nil {
			return nil, err
		}
		u := make([]uint16, count)
		for i := range u {
			u[i] = binary.BigEndian.Uint16(p.data[pos+uint64(i)*2:])
		}
		return string(utf16.Decode(u)), nil
	case 0xA:
		if count > MaxObjects || !p.need(pos, count*p.refSize) {
			return nil, bad("array is cut off")
		}
		if err := p.charge(count*16 + 16); err != nil {
			return nil, err
		}
		out := make([]any, 0, count)
		for i := uint64(0); i < count; i++ {
			ref := readUint(p.data[pos+i*p.refSize : pos+(i+1)*p.refSize])
			v, err := p.object(ref, depth+1)
			if err != nil {
				return nil, err
			}
			out = append(out, v)
			p.height[idx] = max(p.height[idx], p.height[ref]+1)
		}
		return out, nil
	case 0xD:
		if count > MaxObjects || !p.need(pos, count*2*p.refSize) {
			return nil, bad("dictionary is cut off")
		}
		if err := p.charge(count*64 + 16); err != nil {
			return nil, err
		}
		out := make(map[string]any, count)
		for i := uint64(0); i < count; i++ {
			kref := readUint(p.data[pos+i*p.refSize : pos+(i+1)*p.refSize])
			vref := readUint(p.data[pos+(count+i)*p.refSize : pos+(count+i+1)*p.refSize])
			k, err := p.object(kref, depth+1)
			if err != nil {
				return nil, err
			}
			ks, ok := k.(string)
			if !ok {
				return nil, bad("dictionary key is not a string")
			}
			v, err := p.object(vref, depth+1)
			if err != nil {
				return nil, err
			}
			p.height[idx] = max(p.height[idx], p.height[vref]+1)
			// A key that comes twice keeps its first value, as macOS does.
			if _, seen := out[ks]; !seen {
				out[ks] = v
			}
		}
		return out, nil
	}
	return nil, bad("unknown marker")
}

// ---- XML ------------------------------------------------------------------

type xmlParser struct {
	d      *xml.Decoder
	visits int
}

func parseXML(data []byte) (any, error) {
	data, wide := fromUTF16(data)
	d := xml.NewDecoder(bytes.NewReader(data))
	d.Strict = true
	d.CharsetReader = func(charset string, in io.Reader) (io.Reader, error) {
		switch strings.ToLower(charset) {
		case "utf-16", "utf-16le", "utf-16be":
			if wide { // already decoded
				return in, nil
			}
		case "iso-8859-1":
			return fromLatin1(in)
		}
		return nil, fmt.Errorf("character set %q is not read", charset)
	}
	p := &xmlParser{d: d}
	// Find <plist>, then read exactly one value inside it.
	for {
		tok, err := d.Token()
		if err != nil {
			return nil, bad("no plist element: %v", err)
		}
		if se, ok := tok.(xml.StartElement); ok {
			if se.Name.Local != "plist" {
				return nil, bad("root element is %q, not plist", se.Name.Local)
			}
			break
		}
	}
	start, done, err := p.nextStart()
	if err != nil {
		return nil, err
	}
	if done {
		return nil, bad("plist holds no value")
	}
	v, err := p.value(start, 0)
	if err != nil {
		return nil, err
	}
	// Only the end of plist may follow. What comes after it is not looked at.
	_, done, err = p.nextStart()
	if err != nil {
		return nil, err
	}
	if !done {
		return nil, bad("more than one value in plist")
	}
	return v, nil
}

// fromUTF16 turns input that starts with a UTF-16 byte order mark into UTF-8.
// Other input is returned as it is, with false.
func fromUTF16(data []byte) ([]byte, bool) {
	var order binary.ByteOrder
	switch {
	case len(data) >= 2 && data[0] == 0xFE && data[1] == 0xFF:
		order = binary.BigEndian
	case len(data) >= 2 && data[0] == 0xFF && data[1] == 0xFE:
		order = binary.LittleEndian
	default:
		return data, false
	}
	units := make([]uint16, (len(data)-2)/2)
	for i := range units {
		units[i] = order.Uint16(data[2+2*i:])
	}
	return []byte(string(utf16.Decode(units))), true
}

// fromLatin1 reads ISO-8859-1 as UTF-8. The input is bounded by MaxInput.
func fromLatin1(in io.Reader) (io.Reader, error) {
	b, err := io.ReadAll(in)
	if err != nil {
		return nil, err
	}
	out := make([]rune, len(b))
	for i, c := range b {
		out[i] = rune(c)
	}
	return strings.NewReader(string(out)), nil
}

// integer reads the text of an XML integer as macOS does: base 16 after 0x,
// else base 10, so that a leading zero means nothing. The result is an int64,
// or a uint64 above its range.
func integer(s string) (any, bool) {
	sign, digits := "", s
	if digits != "" && (digits[0] == '+' || digits[0] == '-') {
		sign, digits = digits[:1], digits[1:]
	}
	base := 10
	if len(digits) > 2 && (digits[:2] == "0x" || digits[:2] == "0X") {
		base, digits = 16, digits[2:]
		if digits[0] == '+' || digits[0] == '-' {
			return nil, false
		}
		s = sign + digits
	}
	if v, err := strconv.ParseInt(s, base, 64); err == nil {
		return v, true
	}
	if v, err := strconv.ParseUint(s, base, 64); err == nil {
		return v, true
	}
	return nil, false
}

// nextStart returns the next start element, or done at the end of the element
// that holds it.
func (p *xmlParser) nextStart() (xml.StartElement, bool, error) {
	for {
		tok, err := p.d.Token()
		if err != nil {
			if errors.Is(err, io.EOF) {
				return xml.StartElement{}, true, nil
			}
			return xml.StartElement{}, false, bad("%v", err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			return t, false, nil
		case xml.EndElement:
			return xml.StartElement{}, true, nil
		case xml.CharData:
			if len(bytes.TrimSpace(t)) != 0 {
				return xml.StartElement{}, false, bad("text between elements")
			}
		}
	}
}

func (p *xmlParser) text() (string, error) {
	var buf []byte
	for {
		tok, err := p.d.Token()
		if err != nil {
			return "", bad("%v", err)
		}
		switch t := tok.(type) {
		case xml.CharData:
			buf = append(buf, t...)
		case xml.EndElement:
			return string(buf), nil
		case xml.StartElement:
			return "", bad("element %q inside a text element", t.Name.Local)
		}
	}
}

func (p *xmlParser) value(se xml.StartElement, depth int) (any, error) {
	if depth > MaxDepth {
		return nil, bad("nesting is deeper than %d", MaxDepth)
	}
	p.visits++
	if p.visits > MaxObjects {
		return nil, bad("more than %d objects", MaxObjects)
	}
	switch se.Name.Local {
	case "true", "false":
		if _, done, err := p.nextStart(); err != nil || !done {
			return nil, bad("%s is not empty", se.Name.Local)
		}
		return se.Name.Local == "true", nil
	case "string":
		return p.text()
	case "integer":
		s, err := p.text()
		if err != nil {
			return nil, err
		}
		s = strings.TrimSpace(s)
		if v, ok := integer(s); ok {
			return v, nil
		}
		return nil, bad("integer %q", s)
	case "real":
		s, err := p.text()
		if err != nil {
			return nil, err
		}
		f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
		if err != nil {
			return nil, bad("real %q", s)
		}
		return f, nil
	case "date":
		s, err := p.text()
		if err != nil {
			return nil, err
		}
		t, err := time.Parse(time.RFC3339, strings.TrimSpace(s))
		if err != nil {
			return nil, bad("date %q", s)
		}
		return t.UTC(), nil
	case "data":
		s, err := p.text()
		if err != nil {
			return nil, err
		}
		b, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(s), ""))
		if err != nil {
			return nil, bad("data is not base64")
		}
		return b, nil
	case "array":
		out := []any{}
		for {
			s, done, err := p.nextStart()
			if err != nil {
				return nil, err
			}
			if done {
				return out, nil
			}
			v, err := p.value(s, depth+1)
			if err != nil {
				return nil, err
			}
			out = append(out, v)
		}
	case "dict":
		out := map[string]any{}
		for {
			s, done, err := p.nextStart()
			if err != nil {
				return nil, err
			}
			if done {
				return out, nil
			}
			if s.Name.Local != "key" {
				return nil, bad("dictionary holds %q where a key is due", s.Name.Local)
			}
			k, err := p.text()
			if err != nil {
				return nil, err
			}
			vs, done, err := p.nextStart()
			if err != nil {
				return nil, err
			}
			if done {
				return nil, bad("key %q has no value", k)
			}
			v, err := p.value(vs, depth+1)
			if err != nil {
				return nil, err
			}
			out[k] = v
		}
	}
	return nil, bad("unknown element %q", se.Name.Local)
}
