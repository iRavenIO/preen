package datafile

import (
	"bytes"
	"crypto/ed25519"
	"encoding/json"
	"io"
	"net/netip"
	"strings"
)

// The kinds of the firewall's built-in lists. Each holds one domain list as a
// JSON body. The two names stay for the first two lists; every list's kind is
// BlocklistKind(id).
const (
	BlocklistTrackersKind = "blocklist-trackers"
	BlocklistMalwareKind  = "blocklist-malware"
)

// blocklistIDs are the ids of the firewall's built-in lists, in the order of
// its catalogue. datafile does not import firewall: a firewall test holds this
// list equal to the catalogue.
var blocklistIDs = []string{"malware", "phishing", "cryptomining", "trackers", "social", "gambling", "adult", "fakenews"}

// BlocklistIDs gives the ids of the built-in lists, in catalogue order.
func BlocklistIDs() []string { return append([]string(nil), blocklistIDs...) }

// BlocklistKind gives the data kind of a built-in list id.
func BlocklistKind(id string) string { return "blocklist-" + id }

// BlocklistKinds gives the data kind of each built-in list, in catalogue order.
func BlocklistKinds() []string {
	out := make([]string, 0, len(blocklistIDs))
	for _, id := range blocklistIDs {
		out = append(out, BlocklistKind(id))
	}
	return out
}

// IsBlocklistKind says whether kind is the kind of a built-in list.
func IsBlocklistKind(kind string) bool {
	for _, id := range blocklistIDs {
		if kind == BlocklistKind(id) {
			return true
		}
	}
	return false
}

// The limits of a blocklist.
const (
	// MaxBlocklistDomains is the most domains one list holds.
	MaxBlocklistDomains = 300_000
	// MaxBlocklistBody is the most bytes of the JSON body.
	MaxBlocklistBody = 8 << 20
	// MaxBlocklistText is the most runes of the name, the source and the licence.
	MaxBlocklistText = 200

	maxDomainLen   = 253
	maxDomainLabel = 63
)

// Blocklist is the content of a blocklist file.
type Blocklist struct {
	Name    string   `json:"name"`
	Source  string   `json:"source"`
	Licence string   `json:"licence"`
	Domains []string `json:"domains"`
}

// wireBlocklist tells a missing field from an empty one.
type wireBlocklist struct {
	Name    *string   `json:"name"`
	Source  *string   `json:"source"`
	Licence *string   `json:"licence"`
	Domains *[]string `json:"domains"`
}

// BlocklistSpec is the spec of the blocklist kinds.
var BlocklistSpec = Spec{Encoding: EncodingBinary, Raw: BlocklistValidator}

// BlocklistValidator is the content check of the blocklist kinds.
func BlocklistValidator(body []byte) error {
	_, err := DecodeBlocklist(body)
	return err
}

// DecodeBlocklist parses and checks a blocklist body. It refuses unknown
// fields, a missing field, empty or long texts, texts with a control
// character, no domain, too many domains, a domain not in the firewall's
// canonical form, and domains that are not sorted or are given twice.
func DecodeBlocklist(body []byte) (Blocklist, error) {
	if len(body) > MaxBlocklistBody {
		return Blocklist{}, fail(KindTooLarge, "the list is larger than 8 MiB")
	}
	var w wireBlocklist
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&w); err != nil {
		return Blocklist{}, badEntry("the list is not a valid object")
	}
	if _, err := dec.Token(); err != io.EOF {
		return Blocklist{}, badEntry("the list has trailing data")
	}
	if w.Name == nil || w.Source == nil || w.Licence == nil || w.Domains == nil {
		return Blocklist{}, badEntry("the list misses name, source, licence or domains")
	}
	b := Blocklist{Name: *w.Name, Source: *w.Source, Licence: *w.Licence, Domains: *w.Domains}
	for _, f := range []struct{ name, v string }{{"name", b.Name}, {"source", b.Source}, {"licence", b.Licence}} {
		if !oneLine(f.v, MaxBlocklistText) {
			return Blocklist{}, badEntry("%s is empty, too long or holds a control character", f.name)
		}
	}
	if len(b.Domains) == 0 {
		return Blocklist{}, badEntry("the list holds no domain")
	}
	if len(b.Domains) > MaxBlocklistDomains {
		return Blocklist{}, badEntry("the list holds more than %d domains", MaxBlocklistDomains)
	}
	for i, d := range b.Domains {
		if c, ok := CanonicalDomain(d); !ok || c != d {
			return Blocklist{}, badEntry("domain %d is not a valid domain in canonical form", i)
		}
		if i > 0 && b.Domains[i-1] >= d {
			return Blocklist{}, badEntry("domain %d is not sorted or is given twice", i)
		}
	}
	return b, nil
}

// CanonicalDomain lowers a name, drops one trailing dot and checks it: at most
// 253 bytes, labels of 1 to 63 letters, digits, hyphens or underscores, at
// least one dot, not an IP address. It is the check the firewall makes of a
// domain rule; the firewall's tests hold the two to the same answers.
func CanonicalDomain(s string) (string, bool) {
	s = strings.TrimSuffix(s, ".")
	if s == "" || len(s) > maxDomainLen || !strings.Contains(s, ".") {
		return "", false
	}
	if _, err := netip.ParseAddr(s); err == nil {
		return "", false
	}
	b := []byte(s)
	run := 0
	for i, c := range b {
		switch {
		case c == '.':
			if run == 0 {
				return "", false
			}
			run = 0
			continue
		case c >= 'A' && c <= 'Z':
			b[i] = c + 'a' - 'A'
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9', c == '-', c == '_':
		default:
			return "", false
		}
		run++
		if run > maxDomainLabel {
			return "", false
		}
	}
	if run == 0 {
		return "", false
	}
	return string(b), true
}

// LoadBlocklist loads a blocklist kind from its places, with the signature
// checked before anything in the file is read. version is the data version of
// the file used.
func LoadBlocklist(p Places, kind, preenVersion string) (Blocklist, int64, error) {
	return loadBlocklist(p, kind, preenVersion, activeKey())
}

func loadBlocklist(p Places, kind, preenVersion string, pub ed25519.PublicKey) (Blocklist, int64, error) {
	if !IsBlocklistKind(kind) {
		return Blocklist{}, 0, fail(KindWrongKind, "not a blocklist kind: "+kind)
	}
	// The check decodes each body it sees. Keep those results, so the body
	// that was chosen is parsed once: the one whose bytes equal l.Raw.
	type seen struct {
		raw []byte
		b   Blocklist
	}
	var done []seen
	spec := Spec{Encoding: EncodingBinary, Raw: func(body []byte) error {
		b, err := DecodeBlocklist(body)
		if err == nil {
			done = append(done, seen{body, b})
		}
		return err
	}}
	l, err := load(p, kind, preenVersion, pub, spec)
	if err != nil {
		return Blocklist{}, 0, err
	}
	for _, d := range done {
		if bytes.Equal(d.raw, l.Raw) {
			return d.b, l.Header.Version, nil
		}
	}
	b, err := DecodeBlocklist(l.Raw)
	if err != nil {
		return Blocklist{}, 0, err
	}
	return b, l.Header.Version, nil
}
