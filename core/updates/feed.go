package updates

// The feed of Sparkle is RSS written by a stranger. It is read strictly: no
// DTD, so no entities of its own, and bounds on depth, items and the length of
// every text that is kept.

import (
	"bytes"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strconv"
	"strings"
	"unicode"
)

// sparkleNS names the elements of Sparkle. A feed chooses the prefix.
const sparkleNS = "http://www.andymatuschak.org/xml-namespaces/sparkle"

// Limits of the parser.
const (
	MaxItems     = 2000
	maxXMLDepth  = 32
	maxVersion   = 256
	maxSignature = 256
)

// ErrFeed is the error of a feed that cannot be read.
var ErrFeed = errors.New("updates: the feed cannot be read")

// Item is one release a feed offers.
type Item struct {
	// Build is sparkle:version, which is compared with CFBundleVersion, and
	// Short is the version a person reads.
	Build, Short string
	// Full says the item has a whole archive, not only deltas. Archive is its
	// address, empty when it is not one that could be fetched over HTTPS.
	Full      bool
	Archive   string
	Length    int64
	Type      string
	Signature string // EdDSA, base64 of 64 bytes, or empty
	MinOS     string
	MaxOS     string
	Hardware  string
	// Channel says the item is for a channel, such as beta.
	Channel bool
	// OtherSystem says the item is for another system than macOS.
	OtherSystem bool
	// MinFrom is the lowest installed version the item is an update for, and
	// MajorFrom the one below which it is a major upgrade.
	MinFrom, MajorFrom string
	// Info says the developer only wants a page shown: for every installed
	// version, or only for those of InfoVersions and those below InfoBelow.
	Info                    bool
	InfoVersions, InfoBelow []string
}

// maxInfoEntries bounds the versions an informational update names.
const maxInfoEntries = 100

func badFeed(why string) error { return fmt.Errorf("%w: %s", ErrFeed, why) }

type feedReader struct {
	d     *xml.Decoder
	depth int
}

// token is the next token, with the depth kept and a DTD refused.
func (r *feedReader) token() (xml.Token, error) {
	t, err := r.d.Token()
	if err != nil {
		if errors.Is(err, io.EOF) {
			return nil, io.EOF
		}
		return nil, badFeed("broken XML")
	}
	switch t.(type) {
	case xml.Directive:
		return nil, badFeed("a DTD")
	case xml.StartElement:
		if r.depth++; r.depth > maxXMLDepth {
			return nil, badFeed("nested too deeply")
		}
	case xml.EndElement:
		r.depth--
	}
	return t, nil
}

// children calls f for each element inside the one just opened, and returns at
// its end. f reads its element to the end.
func (r *feedReader) children(f func(xml.StartElement) error, text func([]byte) error) error {
	for {
		t, err := r.token()
		if err != nil {
			if err == io.EOF {
				return badFeed("ends early")
			}
			return err
		}
		switch x := t.(type) {
		case xml.StartElement:
			if err := f(x); err != nil {
				return err
			}
		case xml.CharData:
			if text != nil {
				if err := text(x); err != nil {
					return err
				}
			}
		case xml.EndElement:
			return nil
		}
	}
}

func (r *feedReader) skip(xml.StartElement) error { return r.children(r.skip, nil) }

// value is the text of the element just opened.
func (r *feedReader) value(limit int) (string, error) {
	var b []byte
	err := r.children(r.skip, func(c []byte) error {
		if len(b)+len(c) > limit {
			return badFeed("a text is too long")
		}
		b = append(b, c...)
		return nil
	})
	return strings.TrimSpace(string(b)), err
}

// ParseFeed reads a feed. base is its address: the address of an archive may
// be relative to it.
func ParseFeed(data []byte, base *url.URL) ([]Item, error) {
	if len(data) > MaxFeed {
		return nil, badFeed("too large")
	}
	d := xml.NewDecoder(bytes.NewReader(data))
	d.Strict = true
	r := &feedReader{d: d}
	var items []Item
	roots := 0
	channel := func(e xml.StartElement) error {
		if e.Name != (xml.Name{Local: "item"}) {
			return r.skip(e)
		}
		if len(items) == MaxItems {
			return badFeed("too many items")
		}
		it, err := r.item(base)
		items = append(items, it)
		return err
	}
	for {
		t, err := r.token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		switch x := t.(type) {
		case xml.StartElement:
			roots++
			if roots > 1 || x.Name != (xml.Name{Local: "rss"}) {
				return nil, badFeed("not one rss element")
			}
			err = r.children(func(e xml.StartElement) error {
				if e.Name != (xml.Name{Local: "channel"}) {
					return r.skip(e)
				}
				return r.children(channel, nil)
			}, nil)
			if err != nil {
				return nil, err
			}
		case xml.CharData:
			if len(bytes.TrimSpace(bytes.TrimPrefix(x, []byte("\ufeff")))) != 0 {
				return nil, badFeed("text outside the root")
			}
		}
	}
	if roots != 1 {
		return nil, badFeed("no rss element")
	}
	return items, nil
}

// item reads the item just opened. A value on the enclosure wins over the
// element of the item, as in Sparkle.
func (r *feedReader) item(base *url.URL) (Item, error) {
	var it, enc Item
	err := r.children(func(e xml.StartElement) error {
		if e.Name == (xml.Name{Local: "enclosure"}) {
			if !enc.Full {
				got, err := enclosure(e, base)
				if err != nil {
					return err
				}
				if got.Full {
					enc = got
				}
				it.OtherSystem = it.OtherSystem || got.OtherSystem
			}
			return r.skip(e)
		}
		// Deltas hold enclosures too; they are below another element and are
		// skipped here with it.
		if e.Name.Space != sparkleNS {
			return r.skip(e)
		}
		var into *string
		switch e.Name.Local {
		case "version":
			into = &it.Build
		case "shortVersionString":
			into = &it.Short
		case "minimumSystemVersion":
			into = &it.MinOS
		case "maximumSystemVersion":
			into = &it.MaxOS
		case "hardwareRequirements":
			into = &it.Hardware
		case "minimumUpdateVersion":
			into = &it.MinFrom
		case "minimumAutoupdateVersion":
			into = &it.MajorFrom
		case "informationalUpdate":
			it.Info = true
			return r.informational(&it)
		case "channel":
			it.Channel = true
			return r.skip(e)
		default:
			return r.skip(e)
		}
		v, err := r.value(maxVersion)
		if *into == "" {
			*into = v
		}
		return err
	}, nil)
	if enc.Build != "" {
		it.Build = enc.Build
	}
	if enc.Short != "" {
		it.Short = enc.Short
	}
	it.Full, it.Archive, it.Length, it.Type, it.Signature = enc.Full, enc.Archive, enc.Length, enc.Type, enc.Signature
	// An archive for macOS beside one for another system makes it ours.
	it.OtherSystem = it.OtherSystem && !enc.Full
	return it, err
}

// informational reads the versions an informational update names.
func (r *feedReader) informational(it *Item) error {
	return r.children(func(e xml.StartElement) error {
		var into *[]string
		switch e.Name {
		case xml.Name{Space: sparkleNS, Local: "version"}:
			into = &it.InfoVersions
		case xml.Name{Space: sparkleNS, Local: "belowVersion"}:
			into = &it.InfoBelow
		default:
			return r.skip(e)
		}
		if len(it.InfoVersions)+len(it.InfoBelow) >= maxInfoEntries {
			return badFeed("too many versions")
		}
		v, err := r.value(maxVersion)
		if v != "" {
			*into = append(*into, v)
		}
		return err
	}, nil)
}

func enclosure(e xml.StartElement, base *url.URL) (Item, error) {
	var it Item
	var raw string
	delta, other := false, false
	for _, a := range e.Attr {
		limit := maxVersion
		var into *string
		var length, system string
		switch a.Name {
		case xml.Name{Local: "url"}:
			into, limit = &raw, maxURL
		case xml.Name{Local: "length"}:
			into = &length
		case xml.Name{Local: "type"}:
			into = &it.Type
		case xml.Name{Space: sparkleNS, Local: "version"}:
			into = &it.Build
		case xml.Name{Space: sparkleNS, Local: "shortVersionString"}:
			into = &it.Short
		case xml.Name{Space: sparkleNS, Local: "edSignature"}:
			into, limit = &it.Signature, maxSignature
		case xml.Name{Space: sparkleNS, Local: "os"}:
			into = &system
		case xml.Name{Space: sparkleNS, Local: "deltaFrom"}:
			delta = true
			continue
		default:
			continue
		}
		if len(a.Value) > limit {
			return Item{}, badFeed("an attribute is too long")
		}
		*into = strings.TrimSpace(a.Value)
		if n, err := strconv.ParseInt(length, 10, 64); err == nil && n > 0 {
			it.Length = n
		}
		if system != "" && system != "macos" && system != "osx" {
			other = true
		}
	}
	if other {
		return Item{OtherSystem: true}, nil
	}
	if delta || raw == "" {
		return Item{}, nil
	}
	it.Full = true
	it.Archive = archive(raw, base)
	if sig, err := base64.StdEncoding.DecodeString(it.Signature); err != nil || len(sig) != 64 {
		it.Signature = ""
	}
	return it, nil
}

// archive resolves the address of an archive. Anything but a plain HTTPS
// address is dropped, so that no later step can be handed a file or another
// scheme.
func archive(raw string, base *url.URL) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	if base != nil {
		u = base.ResolveReference(u)
	}
	s := u.String()
	if u.Scheme != "https" || u.User != nil || u.Hostname() == "" || len(s) > maxURL || strings.ContainsFunc(s, unicode.IsControl) {
		return ""
	}
	return s
}
