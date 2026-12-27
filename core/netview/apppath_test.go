package netview

import (
	"strings"
	"testing"

	"github.com/iRavenIO/preen/core/memory"
	"github.com/iRavenIO/preen/core/netmon"
)

func TestAppPathOfARow(t *testing.T) {
	defer func(f func(string) bool) { bundleIsDir = f }(bundleIsDir)
	bundleIsDir = func(p string) bool { return p != "/Applications/Gone.app" }
	row := func(bundle string) string {
		return makeNetRow(netmon.Conn{Proto: "tcp", PID: 1}, &memory.Row{Name: "x", BundlePath: bundle}, false).AppPath
	}
	if got := row("/Applications/Mail.app"); got != "/Applications/Mail.app" {
		t.Errorf("a bundle gives %q", got)
	}
	for _, bad := range []string{"", "Mail.app", "/usr/sbin/cupsd", "/Applications/../tmp/x.app", "/Applications/a\nb.app",
		"/Applications/Gone.app", "/" + strings.Repeat("a", MaxAppPath) + ".app"} {
		if got := row(bad); got != "" {
			t.Errorf("%q gives %q", bad, got)
		}
	}
}

func TestToFlowsLeavesOutAnotherHome(t *testing.T) {
	defer func(f func() string) { ownHome = f }(ownHome)
	path := func(home, bundle string) string {
		ownHome = func() string { return home }
		r := flowRow("x", "com.x", "", 501, "8.8.8.8:443")
		r.BundlePath = bundle
		flows, _ := ToFlows([]FlowRow{r}, nil, Geo{}, nil)
		return flows[0].Path
	}
	for _, kept := range []string{"/Applications/A.app", "/Users/me/Applications/A.app", "/Users/Shared/A.app"} {
		if got := path("/Users/me", kept); got != kept {
			t.Errorf("%q is dropped", kept)
		}
	}
	for home, dropped := range map[string]string{
		"/Users/me":   "/Users/other/Applications/A.app",
		"/var/root":   "/Users/me/Applications/A.app",
		"":            "/System/Volumes/Data/Users/me/A.app",
		"/Users/meal": "/Users/me/A.app",
	} {
		if got := path(home, dropped); got != "" {
			t.Errorf("own %q: %q is written", home, got)
		}
	}
}

// The history file holds no path under another home, the key of an app without
// a bundle id included.
func TestToFlowsKeepsNoOtherHomeInTheKey(t *testing.T) {
	defer func(f func() string) { ownHome = f }(ownHome)
	ownHome = func() string { return "/Users/me" }
	r := flowRow("tool", "", "", 501, "8.8.8.8:443")
	r.Exe = "/Users/other/bin/tool"
	flows, _ := ToFlows([]FlowRow{r}, nil, Geo{}, nil)
	if strings.Contains(flows[0].AppKey, "other") || flows[0].AppKey == "" {
		t.Errorf("key %q", flows[0].AppKey)
	}
}
