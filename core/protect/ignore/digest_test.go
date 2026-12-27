package ignore

import (
	"strings"
	"testing"
)

func TestDigestsRoundTrip(t *testing.T) {
	sha := strings.Repeat("ab", 32)
	es := []Entry{{SHA256: sha, Path: "/Library/x/evil"}, {Key: "rule:ext"}, {SHA256: "bad", Path: "/x"}}
	lines, all := Digests(es)
	if !all || len(lines) != 2 {
		t.Fatalf("%v %v", lines, all)
	}
	m, err := NewDigestMatcher(lines)
	if err != nil {
		t.Fatal(err)
	}
	if !m.Has(sha, "/Library/x/evil") || !m.HasKey("rule:ext") {
		t.Fatal("kept entries are not found")
	}
	// Both the hash and the path must match; a copy elsewhere is raised again.
	if m.Has(sha, "/Library/x/other") || m.Has(strings.Repeat("cd", 32), "/Library/x/evil") || m.HasKey("rule:other") || m.HasKey("") {
		t.Fatal("something that was not kept matched")
	}
	for _, l := range lines {
		if strings.Contains(l, "/") || strings.Contains(l, "evil") {
			t.Fatalf("a line holds a path: %q", l)
		}
	}
}

func TestDigestMatcherRefusesBadLines(t *testing.T) {
	for _, l := range []string{"", "/etc/passwd", "k:xyz", strings.Repeat("a", 64), strings.Repeat("A", 64) + ":" + strings.Repeat("a", 64)} {
		if _, err := NewDigestMatcher([]string{l}); err == nil {
			t.Errorf("accepted %q", l)
		}
	}
	if _, err := NewDigestMatcher(make([]string, MaxDigests+1)); err == nil {
		t.Error("accepted too many lines")
	}
}

func TestDigestsAreBounded(t *testing.T) {
	var es []Entry
	for i := 0; i < MaxDigests+5; i++ {
		es = append(es, Entry{Key: "k" + strings.Repeat("x", i%7) + string(rune('a'+i%26)) + string(rune('a'+i/26%26))})
	}
	lines, all := Digests(es)
	if all || len(lines) != MaxDigests {
		t.Fatalf("%d %v", len(lines), all)
	}
}
