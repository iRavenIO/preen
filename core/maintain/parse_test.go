package maintain

import (
	"slices"
	"strings"
	"testing"
)

func TestParseSpotlight(t *testing.T) {
	for text, want := range map[string]string{
		"/:\n\tIndexing enabled. \n":               SpotlightOn,
		"/:\n\tIndexing enabled.\n":                SpotlightOn,
		"/:\n\tIndexing disabled.\n":               SpotlightOff,
		"/:\n\tIndexing and searching disabled.\n": SpotlightOff,
		"/:\n\tIndexing and searching disabled because of \".metadata_never_index\" file at root of volume.\n": SpotlightOff,
		"":                                          SpotlightUnknown,
		"/:\n":                                      SpotlightUnknown,
		"/:\n\tIndexing enabled.":                   SpotlightUnknown,
		"/:\n\tIndexing enab\n":                     SpotlightUnknown,
		"/:\nIndexing enabled.\n":                   SpotlightUnknown,
		"/Volumes/x:\n\tIndexing enabled.\n":        SpotlightUnknown,
		"/:\n\tIndexing enabled.\n\tmore\n":         SpotlightUnknown,
		"/:\n\tError: unknown indexing state.\n":    SpotlightUnknown,
		"Indexing enabled.\n":                       SpotlightUnknown,
		"/:\n\tIndexing enabled. (not really)\n":    SpotlightUnknown,
		"Spotlight server is disabled.\nanything\n": SpotlightUnknown,
	} {
		got, err := parseSpotlight([]byte(text))
		if got != want || (err != nil) != (want == SpotlightUnknown) {
			t.Errorf("%q = %s, %v; want %s", text, got, err, want)
		}
	}
}

func TestParseSnapshots(t *testing.T) {
	const h = snapshotHeading + "\n"
	got, err := parseSnapshots([]byte(h + "2026-01-02-030405\n2024-02-29-235959\n"))
	if err != nil || !slices.Equal(got, []string{"2026-01-02-030405", "2024-02-29-235959"}) {
		t.Fatalf("%q %v", got, err)
	}
	if got, err := parseSnapshots([]byte(h)); err != nil || len(got) != 0 {
		t.Fatalf("an empty list: %q %v", got, err)
	}
	for name, text := range map[string]string{
		"nothing":     "",
		"foreign":     "tmutil: command not found\n",
		"old heading": "Snapshot dates for all disks:\n2026-01-02-030405\n",
		"cut heading": "Snapshot dates for disk /:",
		"cut date":    h + "2026-01-02-03\n",
		"no newline":  h + "2026-01-02-030405",
		"month 13":    h + "2026-13-02-030405\n",
		"30 February": h + "2026-02-30-030405\n",
		"hour 24":     h + "2026-02-03-240000\n",
		"trailing":    h + "2026-01-02-030405.local\n",
		"space":       h + "2026-01-02-030405 \n",
		"empty line":  h + "\n",
		"doubled":     h + "2026-01-02-030405\n2026-01-02-030405\n",
		"too many":    h + strings.Repeat("2026-01-02-030405\n", maxSnapshots+1),
	} {
		if got, err := parseSnapshots([]byte(text)); err == nil {
			t.Errorf("%s: read as %q", name, got)
		}
	}
}
