//go:build preentest

package serve

import "testing"

func TestPlainNodeNameKeepsTheMarksOfRealNames(t *testing.T) {
	for in, want := range map[string]string{
		"می\u200cشود":                "می\u200cشود",
		"\U0001F468\u200d\U0001F469": "\U0001F468\u200d\U0001F469",
		"Invoice\u202egpj.exe":       "Invoice?gpj.exe",
		"a\u200bb\nc":                "a?b?c",
	} {
		if got := plainNodeName(in); got != want {
			t.Errorf("plainNodeName(%q) = %q, want %q", in, got, want)
		}
	}
}
