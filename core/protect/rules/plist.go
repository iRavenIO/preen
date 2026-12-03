package rules

import (
	"bytes"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"io"
	"strconv"
	"strings"
)

// ErrBinaryPlist is returned for a binary property list. Only the XML form is
// read; Apple ships XProtect's plists as XML.
var ErrBinaryPlist = errors.New("rules: binary property list: not read")

const plistMaxDepth = 48

// pval is one value of a property list.
type pval struct {
	kind byte // 'd' dict, 'a' array, 's' string, 'i' integer, 'r' real, 'b' bool, 'x' data, 't' date
	s    string
	n    int64
	arr  []*pval
	dict map[string]*pval
	data []byte
}

func (v *pval) str(key string) (string, bool) {
	if v == nil || v.kind != 'd' {
		return "", false
	}
	c := v.dict[key]
	if c == nil || c.kind != 's' {
		return "", false
	}
	return c.s, true
}

// parsePlist reads an XML property list. It never panics and bounds its depth.
func parsePlist(data []byte) (*pval, error) {
	if bytes.HasPrefix(data, []byte("bplist")) {
		return nil, ErrBinaryPlist
	}
	if len(data) > MaxRuleFile {
		return nil, errors.New("rules: plist: larger than 16 MiB")
	}
	dec := xml.NewDecoder(bytes.NewReader(data))
	dec.Strict = true
	dec.Entity = nil
	for {
		t, err := dec.Token()
		if err != nil {
			return nil, errors.New("rules: plist: no <plist> element")
		}
		if se, ok := t.(xml.StartElement); ok {
			if se.Name.Local != "plist" {
				return nil, errors.New("rules: plist: root is not <plist>")
			}
			break
		}
	}
	v, err := plistValue(dec, 0)
	if err != nil {
		return nil, err
	}
	// nothing but the end of <plist> may follow the root value
	if _, end, err := nextTok(dec); err != nil || end == nil || end.Name.Local != "plist" {
		return nil, errors.New("rules: plist: content after the root value")
	}
	return v, nil
}

// nextStart returns the next start element, or (nil, end element name) at an end.
func nextTok(dec *xml.Decoder) (*xml.StartElement, *xml.EndElement, error) {
	for {
		t, err := dec.Token()
		if err != nil {
			if err == io.EOF {
				return nil, nil, errors.New("rules: plist: unexpected end")
			}
			return nil, nil, errors.New("rules: plist: " + err.Error())
		}
		switch x := t.(type) {
		case xml.StartElement:
			return &x, nil, nil
		case xml.EndElement:
			return nil, &x, nil
		case xml.CharData:
			if len(bytes.TrimSpace(x)) > 0 {
				return nil, nil, errors.New("rules: plist: text where an element belongs")
			}
		}
	}
}

func plistText(dec *xml.Decoder) (string, error) {
	var sb strings.Builder
	for {
		t, err := dec.Token()
		if err != nil {
			return "", errors.New("rules: plist: unexpected end in text")
		}
		switch x := t.(type) {
		case xml.CharData:
			put(&sb, string(x))
		case xml.EndElement:
			return sb.String(), nil
		case xml.StartElement:
			return "", errors.New("rules: plist: element inside text")
		}
	}
}

func plistValue(dec *xml.Decoder, depth int) (*pval, error) {
	if depth > plistMaxDepth {
		return nil, errors.New("rules: plist: nested too deep")
	}
	se, _, err := nextTok(dec)
	if err != nil {
		return nil, err
	}
	if se == nil {
		return nil, errors.New("rules: plist: missing value")
	}
	return plistFrom(dec, *se, depth)
}

func plistFrom(dec *xml.Decoder, se xml.StartElement, depth int) (*pval, error) {
	if depth > plistMaxDepth {
		return nil, errors.New("rules: plist: nested too deep")
	}
	switch se.Name.Local {
	case "dict":
		d := &pval{kind: 'd', dict: map[string]*pval{}}
		for {
			k, end, err := nextTok(dec)
			if err != nil {
				return nil, err
			}
			if end != nil {
				return d, nil
			}
			if k.Name.Local != "key" {
				return nil, errors.New("rules: plist: dict child is not <key>")
			}
			name, err := plistText(dec)
			if err != nil {
				return nil, err
			}
			v, err := plistValue(dec, depth+1)
			if err != nil {
				return nil, err
			}
			if _, dup := d.dict[name]; dup {
				return nil, errors.New("rules: plist: duplicate key " + name)
			}
			d.dict[name] = v
		}
	case "array":
		a := &pval{kind: 'a'}
		for {
			c, end, err := nextTok(dec)
			if err != nil {
				return nil, err
			}
			if end != nil {
				return a, nil
			}
			v, err := plistFrom(dec, *c, depth+1)
			if err != nil {
				return nil, err
			}
			a.arr = append(a.arr, v)
		}
	case "string", "key":
		s, err := plistText(dec)
		return &pval{kind: 's', s: s}, err
	case "integer":
		s, err := plistText(dec)
		if err != nil {
			return nil, err
		}
		n, perr := strconv.ParseInt(strings.TrimSpace(s), 0, 64)
		if perr != nil {
			return nil, errors.New("rules: plist: bad integer")
		}
		return &pval{kind: 'i', n: n}, nil
	case "real":
		s, err := plistText(dec)
		return &pval{kind: 'r', s: strings.TrimSpace(s)}, err
	case "date":
		s, err := plistText(dec)
		return &pval{kind: 't', s: s}, err
	case "data":
		s, err := plistText(dec)
		if err != nil {
			return nil, err
		}
		b, derr := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(s), ""))
		if derr != nil {
			return nil, errors.New("rules: plist: bad base64 data")
		}
		return &pval{kind: 'x', data: b}, nil
	case "true", "false":
		if _, err := plistText(dec); err != nil {
			return nil, err
		}
		n := int64(0)
		if se.Name.Local == "true" {
			n = 1
		}
		return &pval{kind: 'b', n: n}, nil
	}
	return nil, errors.New("rules: plist: unknown element " + se.Name.Local)
}
