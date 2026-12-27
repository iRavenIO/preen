package updates

// The limits a developer writes in a feed, and when an app counts as current.

import (
	"net/http"
	"testing"

	"github.com/iRavenIO/preen/core/codesig"
)

func TestChooseKeepsTheDevelopersLimits(t *testing.T) {
	ver := func(v, extra string) string { return plain(v, extra) }
	link := func(v, extra string) string {
		return `<item><sparkle:version>` + v + `</sparkle:version><link>https://example.com/</link>` + extra + `</item>`
	}
	major := `<sparkle:minimumAutoupdateVersion>300</sparkle:minimumAutoupdateVersion>`
	from := `<sparkle:minimumUpdateVersion>250</sparkle:minimumUpdateVersion>`
	info := func(inner string) string {
		return `<sparkle:informationalUpdate>` + inner + `</sparkle:informationalUpdate>`
	}
	old := ver("100", "")
	for name, c := range map[string]struct {
		items, installed string
		state            State
		build            string
		major            bool
	}{
		"a link only, higher":       {link("200", "") + old, "100", StateNewerInApp, "200", false},
		"a link only, not higher":   {link("100", "") + old, "100", StateCurrent, "", false},
		"a link below an update":    {link("300", "") + ver("200", ""), "100", StateNewer, "200", false},
		"no version on an item":     {`<item><enclosure url="https://e.com/App_2.0.zip" length="5"/></item>` + old, "100", StateFailed, "", false},
		"no version, but newer":     {`<item/>` + ver("200", ""), "100", StateNewer, "200", false},
		"major after the smaller":   {ver("300", major) + ver("210", ""), "200", StateNewer, "210", false},
		"only the major one":        {ver("300", major), "200", StateNewer, "300", true},
		"not major from here":       {ver("310", major) + ver("210", ""), "300", StateNewer, "310", false},
		"minimum update version":    {ver("300", from) + ver("210", ""), "200", StateNewer, "210", false},
		"only past the minimum":     {ver("300", from), "200", StateNewerInApp, "300", false},
		"minimum reached":           {ver("300", from), "250", StateNewer, "300", false},
		"informational for all":     {ver("300", info("")), "200", StateNewerInApp, "300", false},
		"informational below":       {ver("300", info(`<sparkle:belowVersion>250</sparkle:belowVersion>`)), "200", StateNewerInApp, "300", false},
		"not below":                 {ver("300", info(`<sparkle:belowVersion>250</sparkle:belowVersion>`)), "250", StateNewer, "300", false},
		"informational for one":     {ver("300", info(`<sparkle:version>200</sparkle:version>`)), "200", StateNewerInApp, "300", false},
		"for another one":           {ver("300", info(`<sparkle:version>200</sparkle:version>`)), "201", StateNewer, "300", false},
		"newest macOS passed":       {ver("300", `<sparkle:maximumSystemVersion>13</sparkle:maximumSystemVersion>`) + old, "100", StateNotForThisMac, "300", false},
		"other processor":           {ver("300", `<sparkle:hardwareRequirements>x86_64</sparkle:hardwareRequirements>`) + old, "100", StateNotForThisMac, "300", false},
		"hardware cut at spaces":    {ver("300", `<sparkle:hardwareRequirements>ARM64 arm64, Arm64</sparkle:hardwareRequirements>`), "100", StateNewer, "300", false},
		"another system is nothing": {`<item><enclosure url="a.exe" sparkle:version="900" sparkle:os="windows"/></item>` + old, "100", StateCurrent, "", false},
	} {
		state, rel := choose(parse(t, feedOf(c.items)), c.installed, "14.2.0", true)
		if state != c.state || (rel == nil) != (c.build == "") || rel != nil && (rel.Build != c.build || rel.Major != c.major) {
			t.Errorf("%s: %s %+v", name, state, rel)
		}
		if state != StateNewer && rel != nil && (rel.Archive != "" || rel.Signature != "") {
			t.Errorf("%s: an archive to install is left", name)
		}
	}
	if fits("arm64 quantum", true) || fits("arm64", false) {
		t.Error("a requirement that is not met fits")
	}
}

func TestCheckNamesTheDeveloper(t *testing.T) {
	c, _ := newTest(t, func(w http.ResponseWriter, _ *http.Request) { w.Write(feedOf(plain("10", ""))) })
	m := newMac(t)
	m.sparkle("new", "9", base+"/feed")
	m.sparkle("cur", "10", base+"/feed")
	sys := m.system()
	sys.signer = namedSigner{}
	list, err := check(t.Context(), c, sys, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range list.Apps {
		want := ""
		if r.State == StateNewer {
			want = "Example? Ltd"
		}
		if r.Developer != want {
			t.Errorf("%s: %q", r.Name, r.Developer)
		}
	}
}

type namedSigner struct{}

func (namedSigner) Bundle(string) (codesig.Facts, error) {
	return codesig.Facts{Kind: codesig.DeveloperID, Valid: true, SignedBy: "Example\u202e Ltd\n"}, nil
}
