//go:build preentest

package main

import (
	"path/filepath"
	"strings"
	"testing"
)

// A dry run of clean that names an item whose owner runs refuses it with
// "quit <app> to clean". The command line has no owner quit, so the text is the
// same as before the window learned to quit owners.
func TestCleanDryRunningOwnerGolden(t *testing.T) {
	home := buildHome(t)
	o := opts{running: map[string]string{"com.example.tool": "Example Tool"}}
	tool := filepath.Join(home, "Library/Caches/com.example.tool")
	r := runCmd(t, o, "clean", "--item", tool)
	if r.code != 0 || !strings.Contains(r.stdout, "quit Example Tool to clean") {
		t.Fatalf("exit %d\n%s", r.code, r.stdout)
	}
	golden(t, "clean-dry-owner-running.txt", normalise(r.stdout, home))
}
