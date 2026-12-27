package firewall

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"
)

const testID = "0123456789abcdef"

func rule(a Action, k Kind, v string, d Direction) Rule {
	return Rule{ID: testID, Action: a, Kind: k, Value: v, Direction: d}
}

func testApp() *App { return &App{BundleID: "com.example.App", TeamID: "ABCDE12345", Name: "Example"} }

func TestNormalizedEveryKind(t *testing.T) {
	cases := []struct {
		name string
		r    Rule
		want string
	}{
		{"domain", rule(Block, KindDomain, "Example.COM.", Out), "example.com"},
		{"host", rule(Allow, KindHost, "api_v2.example-1.com", In), "api_v2.example-1.com"},
		{"ip4", rule(Block, KindIP, "203.0.113.7", Both), "203.0.113.7"},
		{"ip6", rule(Block, KindIP, "2001:DB8:0::1", Out), "2001:db8::1"},
		{"ip mapped", rule(Block, KindIP, "::ffff:8.8.8.8", Out), "8.8.8.8"},
		{"range4", rule(Block, KindRange, "203.0.113.9/24", Out), "203.0.113.0/24"},
		{"range6", rule(Allow, KindRange, "2001:db8:1::/48", In), "2001:db8:1::/48"},
		{"range mapped", rule(Block, KindRange, "::ffff:8.8.8.0/120", Out), "8.8.8.0/24"},
		{"port", rule(Block, KindPort, "tcp 25", Out), "tcp 25"},
		{"port range", rule(Block, KindPort, "udp 1900-1910", In), "udp 1900-1910"},
		{"port same", rule(Block, KindPort, "udp 53-53", In), "udp 53"},
		{"country", rule(Block, KindCountry, "RU", Both), "RU"},
	}
	for _, c := range cases {
		n, err := c.r.Normalized()
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if n.Value != c.want {
			t.Errorf("%s: value %q, want %q", c.name, n.Value, c.want)
		}
	}
	app := rule(Block, KindApp, "", Both)
	app.App = testApp()
	if n, err := app.Normalized(); err != nil || n.Value != "" || n.App.BundleID != "com.example.App" {
		t.Errorf("app: %+v %v", n, err)
	}
	filtered := rule(Block, KindDomain, "example.com", Out)
	filtered.App = &App{BundleID: "com.example.App", Name: "Example"}
	if _, err := filtered.Normalized(); err != nil {
		t.Errorf("domain with app filter: %v", err)
	}
}

func TestNormalizedRefusals(t *testing.T) {
	withApp := func(r Rule, a *App) Rule { r.App = a; return r }
	withNote := func(r Rule, n string) Rule { r.Note = n; return r }
	withID := func(r Rule, id string) Rule { r.ID = id; return r }
	dom := rule(Block, KindDomain, "example.com", Out)
	cases := []struct {
		name string
		r    Rule
	}{
		{"bad label byte", rule(Block, KindDomain, "exa$mple.com", Out)},
		{"space in name", rule(Block, KindDomain, "exa mple.com", Out)},
		{"254 bytes", rule(Block, KindDomain, strings.Repeat("a.", 126)+"ab", Out)},
		{"label 64", rule(Block, KindHost, strings.Repeat("a", 64)+".com", Out)},
		{"empty label", rule(Block, KindDomain, "a..com", Out)},
		{"no dot", rule(Block, KindDomain, "localhost", Out)},
		{"IP as domain", rule(Block, KindDomain, "8.8.8.8", Out)},
		{"newline in name", rule(Block, KindHost, "a.com\npass", Out)},
		{"zone in ip", rule(Block, KindIP, "fe80::1%en0", Out)},
		{"not an ip", rule(Block, KindIP, "8.8.8", Out)},
		{"/7", rule(Block, KindRange, "8.0.0.0/7", Out)},
		{"v6 /15", rule(Block, KindRange, "2a00::/15", Out)},
		{"mapped too wide", rule(Block, KindRange, "::ffff:0:0/95", Out)},
		{"port 0", rule(Block, KindPort, "tcp 0", Out)},
		{"port 70000", rule(Block, KindPort, "tcp 70000", Out)},
		{"high < low", rule(Block, KindPort, "tcp 30-20", Out)},
		{"two spaces", rule(Block, KindPort, "tcp  25", Out)},
		{"icmp", rule(Block, KindPort, "icmp 1", Out)},
		{"leading zero", rule(Block, KindPort, "tcp 025", Out)},
		{"port trailing", rule(Block, KindPort, "tcp 25 ", Out)},
		{"country lower", rule(Block, KindCountry, "ru", Out)},
		{"country three", rule(Block, KindCountry, "RUS", Out)},
		{"app kind without App", rule(Block, KindApp, "", Out)},
		{"app kind with value", withApp(rule(Block, KindApp, "x.com", Out), testApp())},
		{"bundle id with space", withApp(dom, &App{BundleID: "com.example App", Name: "X"})},
		{"bundle id empty", withApp(dom, &App{BundleID: "", Name: "X"})},
		{"team id 9 long", withApp(dom, &App{BundleID: "com.x", TeamID: "ABCDE1234", Name: "X"})},
		{"team id lower", withApp(dom, &App{BundleID: "com.x", TeamID: "abcde12345", Name: "X"})},
		{"app name empty", withApp(dom, &App{BundleID: "com.x"})},
		{"app name newline", withApp(dom, &App{BundleID: "com.x", Name: "X\npass"})},
		{"note with a newline", withNote(dom, "hello\nworld")},
		{"note too long", withNote(dom, strings.Repeat("x", 201))},
		{"note bad utf8", withNote(dom, "\xff")},
		{"id 15 long", withID(dom, "0123456789abcde")},
		{"id upper", withID(dom, "0123456789ABCDEF")},
		{"unknown action", rule("pass", KindDomain, "example.com", Out)},
		{"unknown kind", rule(Block, "url", "example.com", Out)},
		{"unknown direction", rule(Block, KindDomain, "example.com", "any")},
		{"loopback ip", rule(Allow, KindIP, "127.0.0.1", Out)},
		{"mapped loopback", rule(Block, KindIP, "::ffff:127.0.0.1", Out)},
		{"127.0.0.0/8", rule(Block, KindRange, "127.0.0.0/8", Out)},
		{"range holds loopback", rule(Block, KindRange, "126.0.0.0/7", Out)},
		{"0.0.0.0/8", rule(Block, KindRange, "0.0.0.0/8", Out)},
		{"::1", rule(Block, KindIP, "::1", Out)},
		{"::1/128", rule(Block, KindRange, "::1/128", Out)},
		{"::/16", rule(Block, KindRange, "::/16", Out)},
		{"0.0.0.0", rule(Block, KindIP, "0.0.0.0", Out)},
		{"::", rule(Block, KindIP, "::", Out)},
	}
	for _, c := range cases {
		if n, err := c.r.Normalized(); err == nil {
			t.Errorf("%s: accepted as %+v", c.name, n)
		} else if !strings.HasPrefix(err.Error(), "firewall: ") {
			t.Errorf("%s: error %q", c.name, err)
		}
	}
	// Upper case is lowered, not refused.
	if n, err := rule(Block, KindDomain, "EXAMPLE.COM", Out).Normalized(); err != nil || n.Value != "example.com" {
		t.Errorf("upper-case domain: %q %v", n.Value, err)
	}
}

func TestNewIDShape(t *testing.T) {
	re := regexp.MustCompile(`^[0-9a-f]{16}$`)
	seen := map[string]bool{}
	for i := 0; i < 100; i++ {
		id := NewID()
		if !re.MatchString(id) || seen[id] {
			t.Fatalf("id %q", id)
		}
		seen[id] = true
		if _, err := rule(Block, KindDomain, "example.com", Out).withID(id).Normalized(); err != nil {
			t.Fatalf("NewID %q refused: %v", id, err)
		}
	}
}

func (r Rule) withID(id string) Rule { r.ID = id; return r }

func TestAllowWithoutScopeReadsAsDomain(t *testing.T) {
	r := rule(Allow, KindDomain, "example.com", Out).withID(idN(0))
	r.Until = 4102444800
	n, err := r.Normalized()
	if err != nil || n.Scope != "" || !n.Subdomains() {
		t.Fatalf("got %+v %v", n, err)
	}
	var d Rule
	if err := json.Unmarshal([]byte(`{"id":"`+idN(0)+`","action":"allow","kind":"domain","value":"example.com","direction":"out","until":4102444800}`), &d); err != nil || d.Scope != "" || !d.Subdomains() {
		t.Fatalf("stored rule: %+v %v", d, err)
	}
}

func TestScopeShapeIsRefused(t *testing.T) {
	mk := func(a Action, k Kind, v, scope string, until int64) Rule {
		r := rule(a, k, v, Out).withID(idN(0))
		r.Scope, r.Until = scope, until
		return r
	}
	for name, r := range map[string]Rule{
		"host scope without end time": mk(Allow, KindDomain, "example.com", ScopeHost, 0),
		"host scope on an ip":         mk(Allow, KindIP, "203.0.113.7", ScopeHost, 4102444800),
		"host scope on a host rule":   mk(Allow, KindHost, "a.example.com", ScopeHost, 0),
		"unknown scope":               mk(Allow, KindDomain, "example.com", "subtree", 4102444800),
		"domain scope on a port":      mk(Block, KindPort, "tcp 443", ScopeDomain, 0),
	} {
		if _, err := r.Normalized(); err == nil || err.Error() != "firewall: "+TextScopeShape {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := mk(Allow, KindDomain, "example.com", ScopeHost, 4102444800).Normalized(); err != nil {
		t.Errorf("a timed host allow was refused: %v", err)
	}
}
