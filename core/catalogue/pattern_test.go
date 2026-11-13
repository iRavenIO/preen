package catalogue

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestParseRefusals(t *testing.T) {
	bad := map[string]string{
		"empty":            "",
		"bare tilde":       "~",
		"no tilde":         "/Library/Logs/x",
		"relative":         "Library/Logs/x",
		"tilde user":       "~root/Library/x",
		"tilde slash only": "~/",
		"trailing slash":   "~/Library/Logs/",
		"empty component":  "~/Library//Logs",
		"dot dot":          "~/Library/../x",
		"dot":              "~/Library/./x",
		"double star":      "~/Library/**",
		"double star mid":  "~/Library/a**b/c",
		"question":         "~/Library/a?",
		"bracket":          "~/Library/[ab]",
		"brace":            "~/Library/{a,b}",
		"backslash":        "~/Library/a\\b",
		"one component":    "~/Library",
		"one wildcard":     "~/*",
		"wild first":       "~/*/Logs",
		"wild first mixed": "~/Lib*/Logs",
	}
	for name, s := range bad {
		t.Run(name, func(t *testing.T) {
			if _, err := Parse(s); !errors.Is(err, ErrPattern) {
				t.Fatalf("Parse(%q) = %v, want ErrPattern", s, err)
			}
		})
	}
}

func TestParseAndMatch(t *testing.T) {
	tests := []struct {
		pat  string
		rel  string
		want bool
	}{
		{"~/Library/Logs/*", "Library/Logs/foo", true},
		{"~/Library/Logs/*", "Library/Logs/.hidden", true},
		{"~/Library/Logs/*", "Library/Logs/foo/bar", false},
		{"~/Library/Logs/*", "Library/Logs", false},
		{"~/Library/Logs/*", "library/logs/FOO", true},
		{"~/Library/Caches/com.apple.*", "Library/Caches/com.apple.Safari", true},
		{"~/Library/Caches/com.apple.*", "Library/Caches/com.google.x", false},
		{"~/Downloads/*.dmg", "Downloads/App.DMG", true},
		{"~/Downloads/*.dmg", "Downloads/App.dmg.zip", false},
		{"~/Downloads/*.dmg", "Downloads/.dmg", true},
		{"~/a/*b*c*", "a/xbyc", true},
		{"~/a/*b*c*", "a/xcyb", false},
		{"~/a/b*", "a/b", true},
		{"~/Library/Caches/Google/Chrome", "library/caches/google/chrome", true},
		{"~/Library/Caches/Google/Chrome", "Library/Caches/Google", false},
		{"~/a/*/c", "a/x/c", true},
		{"~/a/*/c", "a/x/y/c", false},
	}
	for _, tt := range tests {
		p, err := Parse(tt.pat)
		if err != nil {
			t.Fatalf("Parse(%q): %v", tt.pat, err)
		}
		if got := p.Match(strings.Split(tt.rel, "/")); got != tt.want {
			t.Errorf("%q.Match(%q) = %v, want %v", tt.pat, tt.rel, got, tt.want)
		}
	}
}

func TestPatternAccessors(t *testing.T) {
	p, err := Parse("~/Library/Caches/*")
	if err != nil {
		t.Fatal(err)
	}
	if p.String() != "~/Library/Caches/*" {
		t.Errorf("String = %q", p.String())
	}
	if p.Literal() {
		t.Error("wildcard pattern reported literal")
	}
	want := []string{"Library", "Caches", "*"}
	if got := p.Components(); !reflect.DeepEqual(got, want) {
		t.Errorf("Components = %v, want %v", got, want)
	}
	p.Components()[0] = "changed"
	if p.Components()[0] != "Library" {
		t.Error("Components exposes internal state")
	}
	l, _ := Parse("~/Library/Caches/x")
	if !l.Literal() {
		t.Error("literal pattern reported wildcard")
	}
}

func TestCompIntersect(t *testing.T) {
	tests := []struct {
		a, b string
		want bool
	}{
		{"*", "foo", true},
		{"*", "*", true},
		{"a*", "*b", true},
		{"a*", "b*", false},
		{"*.dmg", "*.pkg", false},
		{"*.dmg", "app*", true},
		{"com.apple.*", "com.*.Safari", true},
		{"abc", "ABC", true},
		{"abc", "abd", false},
		{"a*c", "a*d", false},
	}
	for _, tt := range tests {
		if got := compIntersect(tt.a, tt.b); got != tt.want {
			t.Errorf("compIntersect(%q,%q) = %v, want %v", tt.a, tt.b, got, tt.want)
		}
		if got := compIntersect(tt.b, tt.a); got != tt.want {
			t.Errorf("compIntersect(%q,%q) = %v, want %v", tt.b, tt.a, got, tt.want)
		}
	}
}

func TestParseRefusesNonASCII(t *testing.T) {
	for _, s := range []string{"~/Library/Me\u00dfages/x", "~/.con\ufb01g/gh", "~/Library/Caf\u00e9/*", "~/a/b\tc"} {
		if _, err := Parse(s); !errors.Is(err, ErrPattern) {
			t.Errorf("Parse(%q) = %v, want ErrPattern", s, err)
		}
	}
}
