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
// JSON body.
const (
	BlocklistTrackersKind = "blocklist-trackers"
	BlocklistMalwareKind  = "blocklist-malware"
)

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

// BlocklistSpec is the spec of the two blocklist kinds.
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
	if kind != BlocklistTrackersKind && kind != BlocklistMalwareKind {
		return Blocklist{}, 0, fail(KindWrongKind, "not a blocklist kind: "+kind)
	}
	l, err := load(p, kind, preenVersion, pub, BlocklistSpec)
	if err != nil {
		return Blocklist{}, 0, err
	}
	b, err := DecodeBlocklist(l.Raw)
	if err != nil {
		return Blocklist{}, 0, err
	}
	return b, l.Header.Version, nil
}
