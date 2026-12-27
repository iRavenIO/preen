package rules

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"
)

func sum(s string) ([32]byte, string) {
	h := sha256.Sum256([]byte(s))
	return h, hex.EncodeToString(h[:])
}

func ids(ms []Match) string {
	var out []string
	for _, m := range ms {
		out = append(out, m.RuleID)
	}
	return strings.Join(out, ",")
}

func mustPreen(t *testing.T, es ...PreenEntry) *Set {
	t.Helper()
	s, err := FromPreen(es)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestPreenHashTeamCDHashName(t *testing.T) {
	h, hx := sum("evil")
	cd := strings.Repeat("ab", 20)
	s := mustPreen(t,
		PreenEntry{ID: "h", Family: "F1", Severity: "malware", Desc: "d", Hash: hx},
		PreenEntry{ID: "t", Family: "F2", Severity: "adware", Team: "ABCDE12345"},
		PreenEntry{ID: "c", Family: "F3", Severity: "pup", CDHash: cd},
		PreenEntry{ID: "n", Family: "F4", Severity: "malware", Name: "com.evil.agent"},
	)
	other, _ := sum("good")
	cases := []struct {
		name string
		f    Facts
		want string
	}{
		{"hash", Facts{SHA256: h}, "h"},
		{"other hash", Facts{SHA256: other}, ""},
		{"no hash", Facts{}, ""},
		{"team", Facts{TeamID: "ABCDE12345"}, "t"},
		{"other team", Facts{TeamID: "ZZZZZ99999"}, ""},
		{"cdhash", Facts{CDHash: strings.ToUpper(cd)}, "c"},
		{"other cdhash", Facts{CDHash: strings.Repeat("cd", 20)}, ""},
		{"bundle id", Facts{BundleID: "com.evil.agent"}, "n"},
		{"label", Facts{Label: "com.evil.agent"}, "n"},
		{"name is case sensitive", Facts{BundleID: "com.Evil.agent"}, ""},
		{"all", Facts{SHA256: h, TeamID: "ABCDE12345", CDHash: cd, Label: "com.evil.agent"}, "h,t,c,n"},
	}
	for _, c := range cases {
		if got := ids(s.MatchFile(c.f)); got != c.want {
			t.Errorf("%s: got %q want %q", c.name, got, c.want)
		}
	}
	m := s.MatchFile(Facts{SHA256: h})[0]
	if m.Family != "F1" || m.Severity != Malware || m.Source != SourcePreen || m.Desc != "d" {
		t.Errorf("match fields: %+v", m)
	}
	if got := s.MatchName("com.evil.agent", ""); len(got) != 1 || got[0].RuleID != "n" {
		t.Errorf("MatchName: %+v", got)
	}
	if got := s.MatchName("com.good", ""); len(got) != 0 {
		t.Errorf("MatchName other: %+v", got)
	}
}

func TestPreenPathGlob(t *testing.T) {
	s := mustPreen(t,
		PreenEntry{ID: "a", Family: "F", Severity: "malware", Path: "~/Library/LaunchAgents/*.evil.plist"},
		PreenEntry{ID: "b", Family: "F", Severity: "malware", Path: "/private/tmp/**/miner"},
		PreenEntry{ID: "c", Family: "F", Severity: "malware", Path: "~/**/.hidden-?iner"},
	)
	cases := []struct{ path, want string }{
		{"/Users/bob/Library/LaunchAgents/x.evil.plist", "a"},
		{"/Users/bob/Library/LaunchAgents/x.good.plist", ""},
		{"/Users/bob/Library/LaunchAgents/sub/x.evil.plist", ""}, // * stays in one segment
		{"/Library/LaunchAgents/x.evil.plist", ""},               // ~/ means a home only
		{"/private/tmp/miner", "b"},                              // ** matches no segment
		{"/private/tmp/a/b/c/miner", "b"},
		{"/private/tmp/a/miner2", ""},
		{"/Users/al/.hidden-miner", "c"},
		{"/Users/al/x/y/.hidden-miner", "c"},
		{"/Users/al/x/.hidden-xiner", "c"},
		{"/Users/al/x/.hidden-xxiner", ""},
		{"/Users/al/Library/../../../private/tmp/miner", "b"}, // cleaned
		{"", ""},
	}
	for _, c := range cases {
		if got := ids(s.MatchFile(Facts{Path: c.path})); got != c.want {
			t.Errorf("%q: got %q want %q", c.path, got, c.want)
		}
	}
}

func TestPreenBytesStopAtHeadMax(t *testing.T) {
	pat := "deadbeefcafe"
	pb, _ := hex.DecodeString(pat)
	pb2, _ := hex.DecodeString("0102030405")
	s := mustPreen(t, PreenEntry{ID: "b", Family: "F", Severity: "malware", Bytes: []string{pat, "0102030405"}})
	mk := func(at int) []byte {
		b := make([]byte, HeadMax+64)
		copy(b, "\xcf\xfa\xed\xfe")
		copy(b[at:], pb)
		copy(b[10:], pb2)
		return b
	}
	if got := ids(s.MatchFile(Facts{Head: mk(HeadMax - len(pb))})); got != "b" {
		t.Errorf("pattern ending at HeadMax: %q", got)
	}
	if got := ids(s.MatchFile(Facts{Head: mk(HeadMax)})); got != "" {
		t.Errorf("pattern after HeadMax must not be seen, got %q", got)
	}
	// every pattern is needed
	b := make([]byte, 100)
	copy(b, pb)
	if got := ids(s.MatchFile(Facts{Head: b})); got != "" {
		t.Errorf("one of two patterns matched: %q", got)
	}
}

func TestPreenRefusesBadEntries(t *testing.T) {
	_, hx := sum("x")
	bad := []PreenEntry{
		{ID: "", Family: "F", Severity: "malware", Name: "a"},
		{ID: "x", Family: "F", Severity: "evil", Name: "a"},
		{ID: "x", Family: "F", Severity: "malware"},
		{ID: "x", Family: "F", Severity: "malware", Name: "a", Team: "ABCDE12345"},
		{ID: "x", Family: "F", Severity: "malware", Hash: "zz"},
		{ID: "x", Family: "F", Severity: "malware", Hash: strings.ToUpper(hx)},
		{ID: "x", Family: "F", Severity: "malware", Team: "abc"},
		{ID: "x", Family: "F", Severity: "malware", CDHash: "ab"},
		{ID: "x", Family: "F", Severity: "malware", Path: "relative/path"},
		{ID: "x", Family: "F", Severity: "malware", Path: "/a/[b"},
		{ID: "x", Family: "F", Severity: "malware", Path: "/a/**/b/**/c/**/d"},
		{ID: "x", Family: "F", Severity: "malware", Bytes: []string{"abcd"}},
		{ID: "x", Family: "F", Severity: "malware", Bytes: []string{"a", "b", "c", "d", "e"}},
	}
	for i, e := range bad {
		if _, err := FromPreen([]PreenEntry{e}); err == nil {
			t.Errorf("bad entry %d accepted: %+v", i, e)
		}
	}
	dup := PreenEntry{ID: "x", Family: "F", Severity: "malware", Name: "a"}
	if _, err := FromPreen([]PreenEntry{dup, dup}); err == nil {
		t.Error("duplicate id accepted")
	}
}

func TestMerge(t *testing.T) {
	a := mustPreen(t, PreenEntry{ID: "a", Family: "F", Severity: "malware", Name: "n.a"})
	b := mustPreen(t, PreenEntry{ID: "b", Family: "F", Severity: "malware", Name: "n.b"})
	m := Merge(a, nil, b)
	if got := ids(m.MatchFile(Facts{BundleID: "n.a", Label: "n.b"})); got != "a,b" {
		t.Errorf("merged: %q", got)
	}
	if len(a.pre) != 1 || len(b.pre) != 1 {
		t.Error("merge changed its inputs")
	}
}

// A bytes rule reads a Mach-O or a script, not any file that holds the bytes.
func TestPreenBytesNeedAnExecutable(t *testing.T) {
	s := mustPreen(t, PreenEntry{ID: "b", Family: "F", Severity: "malware", Bytes: []string{"deadbeefcafe"}})
	body := "xx\xde\xad\xbe\xef\xca\xfe"
	for head, want := range map[string]string{"\xcf\xfa\xed\xfe" + body: "b", "#!/bin/sh\n" + body: "b",
		"plain text " + body: "", "PK\x03\x04" + body: ""} {
		if got := ids(s.MatchFile(Facts{Head: []byte(head)})); got != want {
			t.Errorf("%q: got %q want %q", head[:4], got, want)
		}
	}
}

func TestSignerRulesHoldOneSeverity(t *testing.T) {
	cd := func(c string) string { return strings.Repeat(c, 40) }
	s, err := FromPreen([]PreenEntry{
		{ID: "a", Family: "Bad", Severity: "malware", Team: "ABCDE12345"},
		{ID: "b", Family: "Ads", Severity: "adware", Team: "ZZZZZ99999"},
		{ID: "c", Family: "Worse", Severity: "malware", CDHash: cd("a")},
		{ID: "d", Family: "Toy", Severity: "pup", CDHash: cd("b")},
	})
	if err != nil {
		t.Fatal(err)
	}
	teams, cds := Merge(s).SignerRules(Malware)
	if len(teams) != 1 || teams["ABCDE12345"] != "Bad" || len(cds) != 1 || cds[cd("a")] != "Worse" {
		t.Fatalf("teams %v cdhashes %v", teams, cds)
	}
}
