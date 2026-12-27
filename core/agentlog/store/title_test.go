package store

import "testing"

func TestATitleIsTheTextOfThePersonAndNotTheMarkOfAPaste(t *testing.T) {
	for text, want := range map[string]string{
		"<pasted_content id=\"c25c\">\nBuild the page\nand test it\n</pasted_content id=\"c25c\">": "Build the page",
		"Look at this: <pasted_content id=\"1\">\nlog\n</pasted_content>":                          "Look at this:",
		"<pasted_content>":          "",
		"Explain <pasted_contents>": "Explain <pasted_contents>",
	} {
		if got := titleLine(text); got != want {
			t.Errorf("titleLine(%q) = %q, want %q", text, got, want)
		}
	}
}
