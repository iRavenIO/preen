//go:build preentest

package main

import (
	"os"
	"strings"
	"testing"
)

// The command line shows an old library with its words and leaves it alone,
// also with every way to pick everything.
func TestCleanNeverTakesAnOldPhotoLibrary(t *testing.T) {
	home := fakeHome(t)
	withTrash(t, home)
	lib := home + "/Pictures/iPhoto.migratedphotolibrary"
	put(t, lib+"/Masters/a.jpg", 5)

	scan := runCmd(t, opts{}, "scan", "cleanup")
	if !strings.Contains(scan.stdout, "[-]") || !strings.Contains(scan.stdout, "Left from iPhoto. Check that Photos has everything, then remove it in the Finder.") ||
		!strings.Contains(scan.stdout, "may free little") {
		t.Errorf("scan:\n%s%s", scan.stdout, scan.err)
	}
	for _, args := range [][]string{
		{"clean", "--apply"},
		{"clean", "--all", "--apply"},
		{"clean", "--group", "photos-caches", "--apply"},
		{"clean", "--all", "--apply", "--delete-permanently"},
		{"clean", "--item", lib, "--apply"},
	} {
		r := runCmd(t, opts{}, args...)
		if _, err := os.Stat(lib + "/Masters/a.jpg"); err != nil {
			t.Fatalf("%v took the library:\n%s%s", args, r.stdout, r.err)
		}
	}
}
