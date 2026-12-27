//go:build preentest

package scanner

import (
	"slices"
	"strings"
	"testing"
)

// Uninstalling Edge, Brave or Arc gives the same offer as uninstalling Chrome:
// the profile folder is protected for all four.
func TestUninstallOfferOfBrowsersIsAlike(t *testing.T) {
	offer := func(name, id, profile string) []string {
		f := newAppsFix(t)
		f.app("", name, id)
		f.data("Library/Application Support/" + profile + "/Default")
		f.data("Library/Caches/" + id)
		f.pref(id + ".plist")
		var out []string
		for _, it := range f.scan("applications").Items() {
			if strings.Contains(it.Path, "Library/Application Support/") {
				t.Errorf("%s: the profile is offered: %s", name, it.Path)
			}
			_, rest, ok := strings.Cut(it.Path, "Library/")
			top, _, _ := strings.Cut(rest, "/")
			if !ok || strings.HasSuffix(it.Path, ".app") {
				top = "bundle"
			}
			out = append(out, top+" "+string(it.Risk)+" "+it.Blocked)
		}
		slices.Sort(out)
		return out
	}
	want := offer("Google Chrome", "com.google.Chrome", "Google/Chrome")
	if len(want) < 2 {
		t.Fatalf("Chrome's offer is too small to compare: %v", want)
	}
	for _, b := range [][3]string{
		{"Microsoft Edge", "com.microsoft.edgemac", "Microsoft Edge"},
		{"Brave Browser", "com.brave.Browser", "BraveSoftware/Brave-Browser"},
		{"Arc", "company.thebrowser.Browser", "Arc"},
	} {
		if got := offer(b[0], b[1], b[2]); !slices.Equal(got, want) {
			t.Errorf("%s: %v, Chrome: %v", b[0], got, want)
		}
	}
}
