//go:build preentest

package main

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestScanPrivacyShowsRowsProfileAndNote(t *testing.T) {
	home := fakeHome(t)
	putText(t, filepath.Join(home, "Library/Application Support/Microsoft Edge/Profile 1/Cookies"), "c")
	res := runCmd(t, opts{}, "scan", "--module", "privacy")
	for _, want := range []string{"Browser cookies [browser-cookies]: 1 item", "profile: Profile 1", "You will be signed out of websites."} {
		if !strings.Contains(res.stdout, want) {
			t.Errorf("no %q in:\n%s\n%s", want, res.stdout, res.err)
		}
	}
	res = runCmd(t, opts{}, "scan", "--module", "privacy", "--json")
	if !strings.Contains(res.stdout, `"members"`) {
		t.Errorf("no members:\n%s", res.stdout)
	}
	if res = runCmd(t, opts{}, "scan"); strings.Contains(res.stdout, "browser-cookies") {
		t.Errorf("the default scan lists privacy:\n%s", res.stdout)
	}
	if res = runCmd(t, opts{}, "scan", "--module", "all"); !strings.Contains(res.stdout, "browser-cookies") {
		t.Errorf("all does not list privacy:\n%s\n%s", res.stdout, res.err)
	}
}
