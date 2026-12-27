package scanner

import "testing"

func TestShownTextKeepsTheMarksOfRealNames(t *testing.T) {
	for in, want := range map[string]string{
		"می\u200cشود":                "می\u200cشود",
		"\U0001F468\u200d\U0001F469": "\U0001F468\u200d\U0001F469",
		"a\u200e\u200f\u061cb":       "a\u200e\u200f\u061cb",
		"Invoice\u202egpj.exe":       "Invoice?gpj.exe",
		"a\u2066b\u200bc\nd":         "a?b?c?d",
		// Marks alone would be a blank row.
		"\u200e \u200c": "",
	} {
		if got := ShownText(in, 100); got != want {
			t.Errorf("ShownText(%q) = %q, want %q", in, got, want)
		}
	}
}
