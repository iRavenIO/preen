// Package firewall holds Preen's firewall rules: the rule type and its checks,
// the rule file the helper keeps, and the pf rule set made from it. The rule
// list comes from the window, a less trusted side, so every field is checked
// and the pf text is built only from checked values. The package runs no
// program and opens no socket.
package firewall

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/netip"
	"strconv"
	"strings"

	"github.com/iRavenIO/preen/core/datafile"
)

// Action is what a rule does: "block" or "allow".
type Action string

// Kind is what a rule targets.
type Kind string

// Direction is the way of the traffic a rule covers: "out", "in" or "both".
type Direction string

// Actions, kinds and directions.
const (
	Block Action = "block"
	Allow Action = "allow"

	KindDomain  Kind = "domain"
	KindHost    Kind = "host"
	KindIP      Kind = "ip"
	KindRange   Kind = "range"
	KindPort    Kind = "port"
	KindCountry Kind = "country"
	KindCity    Kind = "city"
	KindApp     Kind = "app"

	Out  Direction = "out"
	In   Direction = "in"
	Both Direction = "both"
)

// Limits of the free text and of names.
const (
	maxNote     = 200
	maxName     = 253
	maxLabel    = 63
	maxBundleID = 255
	maxAppName  = 255
	// maxCityName is the longest name of a city rule, in bytes.
	maxCityName = 64
)

// Rule is one firewall rule.
type Rule struct {
	ID        string    `json:"id"`
	Action    Action    `json:"action"`
	Kind      Kind      `json:"kind"`
	Value     string    `json:"value"`
	Direction Direction `json:"direction"`
	App       *App      `json:"app,omitempty"`
	Note      string    `json:"note,omitempty"`
	// Off keeps the rule in the list without enforcing it.
	Off bool `json:"off,omitempty"`
	// Until is the end of a timed allow, in seconds since 1970; 0 for none.
	// Only an allow rule for a domain or an address, with no app, has one.
	// From that time the rule is never enforced and the helper removes it.
	Until int64 `json:"until,omitempty"`
	// Scope says how far a timed allow for a name reaches: ScopeHost for that
	// exact name only, ScopeDomain for the name and its subdomains. Empty is
	// read as ScopeDomain. Only a domain rule has one.
	Scope string `json:"scope,omitempty"`
}

// The two scopes of a domain rule.
const (
	ScopeHost   = "host"
	ScopeDomain = "domain"
)

// TextScopeShape is the words of a refused scope.
const TextScopeShape = "Only a domain rule can have a scope of host or domain, and only a timed allow can be for the host alone."

// Subdomains says whether the rule reaches the subdomains of its name: a
// domain rule does, unless its scope is the host alone.
func (r Rule) Subdomains() bool { return r.Kind == KindDomain && r.Scope != ScopeHost }

// The words of a refused end time. TextUntilShape is also the words of the
// command line and of the engine.
const (
	TextUntilShape   = "Only an allow rule for a domain or an address can have an end time."
	TextUntilSoon    = "The end time is too soon."
	TextUntilFar     = "The end time is more than 24 hours ahead."
	TextUntilNoOff   = "A timed allow cannot be turned off. Remove it."
	TextUntilNoEdit  = "A timed allow cannot be changed. Remove it."
	textUntilInvalid = "The end time is not valid."
)

// The nearest and the farthest end time of a new timed allow, in seconds
// from now.
const (
	MinUntilAhead = 60
	MaxUntilAhead = 24 * 60 * 60
)

// Timed says whether the rule has an end time.
func (r Rule) Timed() bool { return r.Until != 0 }

// Expired says whether a timed rule has reached its end time at now.
func (r Rule) Expired(now int64) bool { return r.Until > 0 && r.Until <= now }

// CheckUntilAhead checks the end time of a new timed allow against now: at
// least MinUntilAhead and at most MaxUntilAhead seconds ahead.
func CheckUntilAhead(until, now int64) error {
	switch {
	case until < now+MinUntilAhead:
		return refuse(TextUntilSoon)
	case until > now+MaxUntilAhead:
		return refuse(TextUntilFar)
	}
	return nil
}

// App names an app a rule is about.
type App struct {
	BundleID string `json:"bundle_id"`
	TeamID   string `json:"team_id,omitempty"`
	Name     string `json:"name"`
}

// NewID gives a new rule id: 16 lower-case hex digits.
func NewID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic("firewall: no random bytes: " + err.Error())
	}
	return hex.EncodeToString(b[:])
}

func refuse(msg string) error { return errors.New("firewall: " + msg) }

// Normalized checks every field of a rule and gives it in canonical form.
func (r Rule) Normalized() (Rule, error) {
	if !validID(r.ID) {
		return Rule{}, refuse("the rule id is not 16 lower-case hex digits")
	}
	if r.Action != Block && r.Action != Allow {
		return Rule{}, refuse("the action is not block or allow")
	}
	if r.Direction != Out && r.Direction != In && r.Direction != Both {
		return Rule{}, refuse("the direction is not out, in or both")
	}
	if len(r.Note) > maxNote || !cleanText(r.Note) {
		return Rule{}, refuse("the note is longer than 200 bytes or holds a control character")
	}
	out := r
	if r.App != nil {
		a, err := checkApp(*r.App)
		if err != nil {
			return Rule{}, err
		}
		out.App = &a
	}
	v, err := canonicalValue(r.Kind, r.Value)
	if err != nil {
		return Rule{}, err
	}
	if r.Kind == KindApp && r.App == nil {
		return Rule{}, refuse("an app rule needs an app")
	}
	if r.Until < 0 {
		return Rule{}, refuse(textUntilInvalid)
	}
	if r.Until > 0 && (r.Action != Allow || (r.Kind != KindDomain && r.Kind != KindIP) || r.App != nil) {
		return Rule{}, refuse(TextUntilShape)
	}
	switch r.Scope {
	case "":
	case ScopeDomain:
		if r.Kind != KindDomain {
			return Rule{}, refuse(TextScopeShape)
		}
	case ScopeHost:
		if r.Kind != KindDomain || r.Until <= 0 {
			return Rule{}, refuse(TextScopeShape)
		}
	default:
		return Rule{}, refuse(TextScopeShape)
	}
	out.Value = v
	return out, nil
}

func canonicalValue(k Kind, v string) (string, error) {
	switch k {
	case KindDomain, KindHost:
		a, ok := asciiName(v)
		h := ""
		if ok {
			h, ok = canonicalHost(a)
		}
		if !ok {
			return "", refuse("the name is not a valid domain name")
		}
		return h, nil
	case KindIP:
		a, err := checkIP(v)
		if err != nil {
			return "", err
		}
		return a.String(), nil
	case KindRange:
		p, err := checkRange(v)
		if err != nil {
			return "", err
		}
		return p.String(), nil
	case KindPort:
		p, err := parsePort(v)
		if err != nil {
			return "", err
		}
		return p.String(), nil
	case KindCountry:
		if len(v) != 2 || !upperASCII(v[0]) || !upperASCII(v[1]) {
			return "", refuse("the country is not two upper-case letters")
		}
		return v, nil
	case KindCity:
		if _, _, ok := ParseCityValue(v); !ok {
			return "", refuse("the city is not written as CC/Name: two upper-case letters, a slash and a name of 1 to 64 bytes")
		}
		return v, nil
	case KindApp:
		if v != "" {
			return "", refuse("an app rule has no other target")
		}
		return "", nil
	}
	return "", refuse("the kind of rule is not known")
}

// ParseCityValue splits the value of a city rule, "CC/Name", at its first
// slash: two upper-case letters, then a name of 1 to 64 bytes of valid UTF-8
// with no control character. The name may hold a slash.
func ParseCityValue(v string) (country, name string, ok bool) {
	cc, n, found := strings.Cut(v, "/")
	if !found || len(cc) != 2 || !upperASCII(cc[0]) || !upperASCII(cc[1]) {
		return "", "", false
	}
	if len(n) < 1 || len(n) > maxCityName || !cleanText(n) {
		return "", "", false
	}
	return cc, n, true
}

// IsRuleID says whether s has the form of a rule id: 16 lower-case hex digits.
func IsRuleID(s string) bool { return validID(s) }

func validID(s string) bool {
	if len(s) != 16 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

func upperASCII(c byte) bool { return c >= 'A' && c <= 'Z' }

// cleanText says whether s is valid UTF-8 with no control character.
func cleanText(s string) bool {
	return datafile.IsCleanText(s)
}

func checkApp(a App) (App, error) {
	if len(a.BundleID) < 1 || len(a.BundleID) > maxBundleID {
		return App{}, refuse("the app's bundle id is empty or too long")
	}
	for i := 0; i < len(a.BundleID); i++ {
		c := a.BundleID[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '-' || c == '_') {
			return App{}, refuse("the app's bundle id holds a character that is not allowed")
		}
	}
	if a.TeamID != "" {
		if len(a.TeamID) != 10 {
			return App{}, refuse("the app's Team ID is not 10 characters")
		}
		for i := 0; i < len(a.TeamID); i++ {
			c := a.TeamID[i]
			if !(upperASCII(c) || c >= '0' && c <= '9') {
				return App{}, refuse("the app's Team ID holds a character that is not allowed")
			}
		}
	}
	if len(a.Name) < 1 || len(a.Name) > maxAppName || !cleanText(a.Name) {
		return App{}, refuse("the app's name is empty, too long or holds a control character")
	}
	return a, nil
}

// canonicalHost lowers a name, drops one trailing dot and checks it: at most
// 253 bytes, labels of 1 to 63 letters, digits, hyphens or underscores, at
// least one dot, not an IP address.
func canonicalHost(s string) (string, bool) {
	s = strings.TrimSuffix(s, ".")
	if s == "" || len(s) > maxName || !strings.Contains(s, ".") {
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
		if run > maxLabel {
			return "", false
		}
	}
	if run == 0 {
		return "", false
	}
	return string(b), true
}

var (
	loopback4   = netip.MustParsePrefix("127.0.0.0/8")
	thisNet4    = netip.MustParsePrefix("0.0.0.0/8")
	loopback6   = netip.MustParsePrefix("::1/128")
	unspecified = netip.MustParsePrefix("::/128")
)

func checkIP(s string) (netip.Addr, error) {
	a, err := netip.ParseAddr(s)
	if err != nil {
		return netip.Addr{}, refuse("the address is not an IP address")
	}
	if a.Zone() != "" {
		return netip.Addr{}, refuse("the address has a zone")
	}
	a = a.Unmap()
	if a.IsLoopback() || a.IsUnspecified() {
		return netip.Addr{}, refuse("the address is loopback or unspecified")
	}
	return a, nil
}

func checkRange(s string) (netip.Prefix, error) {
	p, err := netip.ParsePrefix(s)
	if err != nil {
		return netip.Prefix{}, refuse("the range is not an address range")
	}
	if p.Addr().Is4In6() {
		if p.Bits() < 96 {
			return netip.Prefix{}, refuse("the range is too wide")
		}
		p = netip.PrefixFrom(p.Addr().Unmap(), p.Bits()-96)
	}
	p = p.Masked()
	if p.Addr().Is4() {
		if p.Bits() < 8 || p.Bits() > 32 {
			return netip.Prefix{}, refuse("an IPv4 range must be /8 to /32")
		}
		if p.Overlaps(loopback4) || p.Overlaps(thisNet4) {
			return netip.Prefix{}, refuse("the range holds a loopback or unspecified address")
		}
	} else {
		if p.Bits() < 16 || p.Bits() > 128 {
			return netip.Prefix{}, refuse("an IPv6 range must be /16 to /128")
		}
		if p.Overlaps(loopback6) || p.Overlaps(unspecified) {
			return netip.Prefix{}, refuse("the range holds a loopback or unspecified address")
		}
	}
	return p, nil
}

// port is a checked port rule value.
type port struct {
	proto     string
	low, high int
}

func (p port) String() string {
	if p.low == p.high {
		return p.proto + " " + strconv.Itoa(p.low)
	}
	return p.proto + " " + strconv.Itoa(p.low) + "-" + strconv.Itoa(p.high)
}

// pf is the port part of a pf rule: "25" or "1900:1910".
func (p port) pf() string {
	if p.low == p.high {
		return strconv.Itoa(p.low)
	}
	return strconv.Itoa(p.low) + ":" + strconv.Itoa(p.high)
}

func parsePort(s string) (port, error) {
	proto, rest, ok := strings.Cut(s, " ")
	if !ok || (proto != "tcp" && proto != "udp") {
		return port{}, refuse(`the port is not written as "tcp 25" or "udp 1900-1910"`)
	}
	lo, hi, dash := strings.Cut(rest, "-")
	if !dash {
		hi = lo
	}
	l, okl := portNumber(lo)
	h, okh := portNumber(hi)
	if !okl || !okh {
		return port{}, refuse("a port is not a number from 1 to 65535")
	}
	if h < l {
		return port{}, refuse("the last port is lower than the first")
	}
	return port{proto, l, h}, nil
}

// portNumber reads 1 to 5 digits with no leading zero, from 1 to 65535.
func portNumber(s string) (int, bool) {
	if len(s) < 1 || len(s) > 5 || s[0] == '0' {
		return 0, false
	}
	n := 0
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
		n = n*10 + int(s[i]-'0')
	}
	return n, n >= 1 && n <= 65535
}
