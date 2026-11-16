//go:build preentest

package main

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gitlab.com/koushamad/preen/core/records"
)

// S8 of the R3 review: preen clean as root refuses with one sentence that points
// to sudo preen root, dry run or not, and touches nothing. Before, it ran as root
// with the system's Trash call, which fills root's Trash, and with root's home.
// Mutation caught: the refusal is dropped or comes after the scan.
func TestCleanIsNotRunAsRoot(t *testing.T) {
	home := buildHome(t)
	dmg := filepath.Join(home, "Downloads/old.dmg")
	for _, args := range [][]string{
		{"clean", "--none", "--item", dmg},
		{"clean", "--none", "--apply", "--item", dmg},
		{"clean", "--all", "--apply"},
	} {
		r := runCmd(t, opts{root: true}, args...)
		if r.code != exitUsage || !strings.Contains(r.err, "sudo preen root") || strings.Count(strings.TrimSpace(r.err), "\n") != 0 ||
			r.stdout != "" || !exists(dmg) {
			t.Errorf("%v: exit %d, stdout %q, stderr %q", args, r.code, r.stdout, r.err)
		}
	}
}

// S6 of the R3 review: the moved line of a move into the Trash is shown with
// where the item now is.
func TestLogShowsTheMovedLine(t *testing.T) {
	var b bytes.Buffer
	printRoot(&b, records.RootRecord{Time: time.Date(2026, 11, 16, 9, 0, 0, 0, time.UTC), Action: "move", State: records.RootMoved,
		Path: "/Library/Caches/x", TrashedTo: "/Users/p/.Trash/x"})
	if out := b.String(); !strings.Contains(out, "moved move /Library/Caches/x (now /Users/p/.Trash/x, being handed over to you)") {
		t.Errorf("line %q", out)
	}
}
