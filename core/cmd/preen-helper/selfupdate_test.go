package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/iRavenIO/preen/core/selfupdate"
)

func TestSelfUpdaterOnlyForTheInstalledPreen(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(home, selfUpdateDir)
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		t.Fatal(err)
	}
	team := func() (string, error) { return "ABCDE12345", nil }
	for name, d := range map[string]deps{
		"another place": {bundle: "/Users/x/Preen.app", version: "0.18.0", team: team},
		"no bundle":     {version: "0.18.0", team: team},
		"no version":    {bundle: selfupdate.AppPath, version: "dev", team: team},
	} {
		if selfUpdater(d, home) != nil {
			t.Error(name)
		}
	}
	good := deps{bundle: selfupdate.AppPath, version: "0.18.0", team: team}
	if selfUpdater(good, home) == nil {
		t.Fatal("the installed Preen is not updated")
	}
	// What an earlier update kept goes at the next start.
	if err := os.MkdirAll(filepath.Join(dir, "kept", "Preen.app"), 0o700); err != nil {
		t.Fatal(err)
	}
	if selfUpdater(good, home) == nil {
		t.Fatal("no updater")
	}
	if left, _ := os.ReadDir(dir); len(left) != 0 {
		t.Fatal(left)
	}
	// A folder that others can enter is not used.
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if selfUpdater(good, home) != nil {
		t.Fatal("an open folder was used")
	}
}
