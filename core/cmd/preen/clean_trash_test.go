//go:build preentest

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A plan that holds the Trash says so, with count and size, before anything
// runs, and says it cannot be undone. A plan without it says nothing of it.
// Mutation caught: the note is dropped or says "moved" for a real run.
func TestCleanSaysTheTrashWillBeEmptied(t *testing.T) {
	home := buildHome(t)
	withTrash(t, home)
	dry := runCmd(t, opts{}, "clean")
	if !strings.Contains(dry.stdout, "The Trash would be emptied: 2 items, 20.5 kB. This cannot be undone.") {
		t.Errorf("dry run:\n%s", dry.stdout)
	}
	if _, err := os.Stat(filepath.Join(home, ".Trash/junk.txt")); err != nil {
		t.Errorf("a dry run touched the Trash: %v", err)
	}
	j := runCmd(t, opts{}, "clean", "--json")
	if !strings.Contains(j.stdout, "The Trash would be emptied: 2 items, 20.5 kB. This cannot be undone.") {
		t.Errorf("json notes:\n%s", j.stdout)
	}
	real := runCmd(t, opts{}, "clean", "--apply")
	if !strings.Contains(real.stdout, "The Trash will be emptied: 2 items, 20.5 kB. This cannot be undone.") {
		t.Errorf("real run:\n%s", real.stdout)
	}
	if i, j := strings.Index(real.stdout, "will be emptied"), strings.Index(real.stdout, "  deleted"); i < 0 || j < 0 || i > j {
		t.Errorf("the note must come before the first result:\n%s", real.stdout)
	}
	none := runCmd(t, opts{}, "clean", "--except-group", "trash")
	if strings.Contains(none.stdout, "The Trash") {
		t.Errorf("the note shows without the Trash in the plan:\n%s", none.stdout)
	}
}
