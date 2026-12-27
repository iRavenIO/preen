package firewall

import (
	"slices"
	"strings"
	"testing"
)

func TestImportConvertsNamesOutsideASCII(t *testing.T) {
	got, err := ParseListFileDetail(strings.NewReader("0.0.0.0 bücher.de\nBücher.de.\n||münchen.example^\n" +
		"0.0.0.0 а\u200dpple.com\nü_x.example\nｌocalhost.localdomain\nё\n" + strings.Repeat("ü", 70) + ".de\n"))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"xn--bcher-kva.de", "xn--mnchen-3ya.example"}
	slices.Sort(got.Names)
	if !slices.Equal(got.Names, want) {
		t.Fatalf("names %q", got.Names)
	}
	if got.Unreadable != 5 {
		t.Errorf("unreadable %d %q", got.Unreadable, got.Examples)
	}
}

func TestOwnRuleByAReadableName(t *testing.T) {
	r, err := Rule{ID: "0123456789abcdef", Action: Block, Kind: KindDomain, Value: "Bücher.de", Direction: Out}.Normalized()
	if err != nil || r.Value != "xn--bcher-kva.de" {
		t.Fatalf("%q %v", r.Value, err)
	}
	for _, bad := range []string{"bü cher.de", "b\u202eü.de", "ü", "１.２.３.４"} {
		r.Value = bad
		if _, err := r.Normalized(); err == nil {
			t.Errorf("%q is taken", bad)
		}
	}
	if ReadableName("xn--bcher-kva.de") != "bücher.de" || ReadableName("a.de") != "a.de" {
		t.Error("readable form")
	}
}
