// Package nethist keeps the network history: one record per request (one
// connection of one app to one remote address and port), in one file of JSON
// lines per day, and the totals per app. It keeps only metadata, never
// content. It writes only inside its own folder and changes nothing else on
// the Mac.
package nethist

import (
	"errors"
	"fmt"
	"net/netip"
	"unicode"
	"unicode/utf8"
)

// Request is one connection of one process to one remote address and port.
type Request struct {
	Seq         uint64   `json:"seq"`
	At          int64    `json:"at"`
	Ended       int64    `json:"ended,omitempty"`
	AppKey      string   `json:"app"`
	App         string   `json:"name"`
	BundleID    string   `json:"bundle_id,omitempty"`
	Path        string   `json:"path,omitempty"`
	Host        string   `json:"host,omitempty"`
	IP          string   `json:"ip"`
	Port        uint16   `json:"port"`
	Proto       string   `json:"proto"`
	Direction   string   `json:"direction"`
	Country     string   `json:"country,omitempty"`
	CountryName string   `json:"country_name,omitempty"`
	Place       string   `json:"place,omitempty"`
	Lon         *float64 `json:"lon,omitempty"`
	Lat         *float64 `json:"lat,omitempty"`
	BytesIn     uint64   `json:"bytes_in"`
	BytesOut    uint64   `json:"bytes_out"`
	// Blocked says the firewall dropped this request; BlockedBy says by what
	// (a domain, a list id or a rule's value), and is empty unless Blocked.
	Blocked   bool   `json:"blocked,omitempty"`
	BlockedBy string `json:"blocked_by,omitempty"`
	// BlockedList is the id of the list that blocked it, BlockedRule the id
	// of the rule; at most one of them, and only with Blocked. Older records
	// have neither.
	BlockedList string `json:"blocked_list,omitempty"`
	BlockedRule string `json:"blocked_rule,omitempty"`
	// BlockedAgent is the display name of the agent whose network cut blocked
	// it, kept so that it can be named after the cut ended.
	BlockedAgent string `json:"blocked_agent,omitempty"`
}

// MaxBlockedBy is the longest BlockedBy.
const MaxBlockedBy = maxText

// The longest BlockedList and BlockedRule.
const (
	MaxBlockedList = 16
	MaxBlockedRule = 64
)

const (
	maxText = 255
	maxPath = 1024
)

// ErrInvalid is wrapped by every refusal of Request.Valid.
var ErrInvalid = errors.New("nethist: invalid request")

func checkText(field, s string, max int, required bool) error {
	if s == "" {
		if required {
			return fmt.Errorf("%w: %s is empty", ErrInvalid, field)
		}
		return nil
	}
	if len(s) > max {
		return fmt.Errorf("%w: %s is longer than %d bytes", ErrInvalid, field, max)
	}
	if !utf8.ValidString(s) {
		return fmt.Errorf("%w: %s is not UTF-8", ErrInvalid, field)
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return fmt.Errorf("%w: %s holds a control character", ErrInvalid, field)
		}
	}
	return nil
}

var (
	// sharedSpace is the carrier-grade NAT range (RFC 6598).
	sharedSpace = netip.MustParsePrefix("100.64.0.0/10")
	// reservedSpace is the reserved IPv4 range, with the broadcast address
	// 255.255.255.255 (RFC 1112, RFC 919).
	reservedSpace = netip.MustParsePrefix("240.0.0.0/4")
)

// remoteAddr reports whether a is an address a request may go to: not
// loopback, private (the IPv6 unique local range fc00::/7 included),
// carrier-grade NAT, reserved or broadcast, link-local, unspecified or
// multicast.
func remoteAddr(a netip.Addr) bool {
	return a.IsValid() && !a.IsLoopback() && !a.IsPrivate() && !a.IsLinkLocalUnicast() &&
		!a.IsLinkLocalMulticast() && !a.IsInterfaceLocalMulticast() && !a.IsMulticast() &&
		!a.IsUnspecified() && !sharedSpace.Contains(a) && !reservedSpace.Contains(a)
}

// Valid refuses a request that must not be stored or shown.
func (r Request) Valid() error {
	for _, f := range []struct {
		name, v  string
		max      int
		required bool
	}{
		{"app", r.AppKey, maxText, true},
		{"name", r.App, maxText, true},
		{"bundle_id", r.BundleID, maxText, false},
		{"path", r.Path, maxPath, false},
		{"host", r.Host, maxText, false},
		{"place", r.Place, maxText, false},
		{"country_name", r.CountryName, maxText, false},
		{"blocked_by", r.BlockedBy, maxText, false},
		{"blocked_list", r.BlockedList, MaxBlockedList, false},
		{"blocked_rule", r.BlockedRule, MaxBlockedRule, false},
		{"blocked_agent", r.BlockedAgent, 4 * MaxBlockedAgent, false},
	} {
		if err := checkText(f.name, f.v, f.max, f.required); err != nil {
			return err
		}
	}
	if utf8.RuneCountInString(r.BlockedAgent) > MaxBlockedAgent || r.BlockedAgent != "" && !r.Blocked {
		return fmt.Errorf("%w: blocked_agent is too long or without blocked", ErrInvalid)
	}
	if r.BlockedBy != "" && !r.Blocked {
		return fmt.Errorf("%w: blocked_by without blocked", ErrInvalid)
	}
	if (r.BlockedList != "" || r.BlockedRule != "") && !r.Blocked {
		return fmt.Errorf("%w: blocked_list or blocked_rule without blocked", ErrInvalid)
	}
	if r.BlockedList != "" && r.BlockedRule != "" {
		return fmt.Errorf("%w: both blocked_list and blocked_rule", ErrInvalid)
	}
	if !plainID(r.BlockedList) || !plainID(r.BlockedRule) {
		return fmt.Errorf("%w: blocked_list or blocked_rule holds a character that is not allowed", ErrInvalid)
	}
	a, err := netip.ParseAddr(r.IP)
	if err != nil || a.Zone() != "" || a.Is4In6() || a.String() != r.IP {
		return fmt.Errorf("%w: ip %q is not a plain address", ErrInvalid, r.IP)
	}
	if !remoteAddr(a) {
		return fmt.Errorf("%w: ip %s is not a remote address", ErrInvalid, r.IP)
	}
	if r.Port == 0 {
		return fmt.Errorf("%w: port is 0", ErrInvalid)
	}
	if r.Proto != "TCP" && r.Proto != "UDP" {
		return fmt.Errorf("%w: proto %q", ErrInvalid, r.Proto)
	}
	if r.Direction != "outgoing" && r.Direction != "incoming" {
		return fmt.Errorf("%w: direction %q", ErrInvalid, r.Direction)
	}
	if r.Country != "" {
		if len(r.Country) != 2 || r.Country[0] < 'A' || r.Country[0] > 'Z' || r.Country[1] < 'A' || r.Country[1] > 'Z' {
			return fmt.Errorf("%w: country %q", ErrInvalid, r.Country)
		}
	}
	if (r.Lon == nil) != (r.Lat == nil) {
		return fmt.Errorf("%w: only one of lon and lat", ErrInvalid)
	}
	if r.Lon != nil {
		if !(*r.Lon >= -180 && *r.Lon <= 180) || !(*r.Lat >= -90 && *r.Lat <= 90) {
			return fmt.Errorf("%w: lon or lat out of range", ErrInvalid)
		}
	}
	if r.At <= 0 {
		return fmt.Errorf("%w: at is not set", ErrInvalid)
	}
	if r.Ended != 0 && r.Ended < r.At {
		return fmt.Errorf("%w: ended before it began", ErrInvalid)
	}
	return nil
}

// MaxBlockedAgent is the longest BlockedAgent, in characters.
const MaxBlockedAgent = 64

// BlockedIDOK says whether id fits blocked_list (max MaxBlockedList) or
// blocked_rule (max MaxBlockedRule): not empty, at most max bytes, and only
// lower-case letters, digits and hyphens.
func BlockedIDOK(id string, max int) bool {
	return id != "" && len(id) <= max && plainID(id)
}

// plainID says whether s holds only lower-case letters, digits and hyphens.
func plainID(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
			return false
		}
	}
	return true
}
