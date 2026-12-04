//go:build preentest

package main

import (
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"gitlab.com/koushamad/preen/core/scanner"
)

var groupRE = regexp.MustCompile(`\b[0-9a-f]{24}\b`)

// dupesHome is a files home with three copies of one file: Movies/film.mov, the
// oldest and the one suggested to stay, Movies/clip.mov and Documents/copy.mov.
func dupesHome(t *testing.T) string {
	t.Helper()
	home := filesHome(t)
	bigFile(t, filepath.Join(home, "Documents", "copy.mov"))
	return home
}

func normaliseDupes(s, home string) string {
	return groupRE.ReplaceAllString(normalise(s, home), "GROUP")
}

func TestScanFilesDuplicatesGolden(t *testing.T) {
	home := dupesHome(t)
	r := runCmd(t, opts{}, "scan", "files", "--duplicates", "--min-size", "10MB")
	if r.code != 0 {
		t.Fatalf("exit %d\n%s%s", r.code, r.stdout, r.err)
	}
	golden(t, "files-dupes-scan.txt", normaliseDupes(r.stdout, home))
	if strings.Count(r.stdout, "(suggested to keep)") != 1 {
		t.Errorf("want one suggested copy:\n%s", r.stdout)
	}
	// Without the option nothing is read and no group is listed.
	plain := runCmd(t, opts{}, "scan", "files", "--min-size", "10MB")
	if strings.Contains(plain.stdout, "Duplicate groups") || strings.Contains(plain.stdout, "suggested to keep") {
		t.Errorf("a scan without --duplicates listed groups:\n%s", plain.stdout)
	}
	j := runCmd(t, opts{}, "scan", "files", "--duplicates", "--min-size", "10MB", "--json")
	if !strings.Contains(j.stdout, `"dup_group"`) || !strings.Contains(j.stdout, `"dup_keep": true`) {
		t.Errorf("no dup_group and dup_keep in the JSON")
	}
}

func TestScanDuplicatesNeedsTheFilesModule(t *testing.T) {
	dupesHome(t)
	r := runCmd(t, opts{}, "scan", "cleanup", "--duplicates")
	if r.code != exitUsage || !strings.Contains(r.err, "--duplicates") {
		t.Errorf("exit %d: %s", r.code, r.err)
	}
}

func TestCleanFilesDupGroupDryRunGolden(t *testing.T) {
	home := dupesHome(t)
	keep := filepath.Join(home, "Movies", "film.mov")
	before := snapshot(t, home)
	r := runCmd(t, opts{}, "clean", "files", "--min-size", "10MB", "--dup-group", filepath.Join(home, "Documents", "copy.mov"), "--keep", keep)
	if r.code != 0 {
		t.Fatalf("exit %d\n%s%s", r.code, r.stdout, r.err)
	}
	golden(t, "files-dupes-clean-dry.txt", normaliseDupes(r.stdout, home))
	if !same(before, snapshot(t, home)) {
		t.Error("a dry run changed the home")
	}
	for _, p := range []string{"Movies/film.mov", "Movies/clip.mov", "Documents/copy.mov"} {
		if !exists(filepath.Join(home, p)) {
			t.Errorf("%s is gone after a dry run", p)
		}
	}
}

// A --keep and a --dup-group spelled in another case name the same copy, as
// they do on the Mac file system, and the line still names the copy that stays.
func TestCleanFilesDupGroupOtherCase(t *testing.T) {
	home := dupesHome(t)
	r := runCmd(t, opts{}, "clean", "files", "--min-size", "10MB",
		"--dup-group", filepath.Join(home, "documents", "COPY.mov"), "--keep", filepath.Join(home, "movies", "FILM.mov"))
	if r.code != 0 {
		t.Fatalf("exit %d\n%s%s", r.code, r.stdout, r.err)
	}
	if want := filepath.Join(home, "Movies", "film.mov") + " stays"; !strings.Contains(r.stdout, want) {
		t.Errorf("the line does not name the copy that stays (%q):\n%s", want, r.stdout)
	}
}

func TestCleanFilesDupGroupApplyMovesTheOthers(t *testing.T) {
	home := dupesHome(t)
	keep := filepath.Join(home, "Movies", "film.mov")
	r := runCmd(t, opts{}, "clean", "files", "--min-size", "10MB", "--dup-group", keep, "--keep", keep, "--apply")
	if r.code != 0 {
		t.Fatalf("exit %d\n%s%s", r.code, r.stdout, r.err)
	}
	if !exists(keep) {
		t.Error("the copy that stays was moved")
	}
	for _, n := range []string{"clip.mov", "copy.mov"} {
		if exists(filepath.Join(home, "Movies", n)) || exists(filepath.Join(home, "Documents", n)) {
			t.Errorf("%s stays", n)
		}
		if !exists(filepath.Join(home, ".Trash", n)) {
			t.Errorf("%s is not in the Trash", n)
		}
	}
}

func TestCleanFilesDupGroupUsageErrors(t *testing.T) {
	home := dupesHome(t)
	before := snapshot(t, home)
	keep := filepath.Join(home, "Movies", "film.mov")
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"--dup-group", keep}, "name the copy that stays"},
		{[]string{"--keep", keep}, "--keep goes with --dup-group"},
		{[]string{"--dup-group", "nosuchgroup", "--keep", keep}, "names no group of equal files"},
		{[]string{"--dup-group", filepath.Join(home, "Movies", "nosuch.mov"), "--keep", keep}, "names no group of equal files"},
		{[]string{"--dup-group", keep, "--keep", filepath.Join(home, "Stuff", "other.bin")}, "is not a copy in that group"},
		{[]string{"--dup-group", keep, "--keep", "film.mov"}, "is not a copy in that group"},
		{[]string{"--dup-group", "", "--keep", keep}, "needs a group id"},
	} {
		args := append([]string{"clean", "files", "--min-size", "10MB", "--apply"}, c.args...)
		r := runCmd(t, opts{}, args...)
		if r.code != exitUsage || !strings.Contains(r.err, c.want) {
			t.Errorf("%v: exit %d: %s", c.args, r.code, r.err)
		}
	}
	if !same(before, snapshot(t, home)) {
		t.Error("a refused selector changed the home")
	}
}

// Every note the duplicate scan can make has words, and none is printed raw.
func TestFilesNoteTextCoversTheDuplicateReasons(t *testing.T) {
	for _, reason := range []string{
		scanner.ReasonDupHardLinks, scanner.ReasonDupReadErrors, scanner.ReasonDupChanged, scanner.ReasonDupReadCap,
		scanner.ReasonDupClones, scanner.ReasonDupNotRun, scanner.ReasonDupGroupDropped, scanner.ReasonWalkCap,
		scanner.ReasonHidden, scanner.ReasonCloudFiles, scanner.ReasonOtherDevice,
	} {
		n := scanner.RuleNote{RuleID: scanner.RuleDuplicates, Path: "/h", Reason: reason, Detail: "some detail\x1b[2J", Bytes: 1000}
		text, ok := filesNoteText(n)
		if !ok || text == "" || strings.ContainsRune(text, 0x1b) || strings.Contains(text, reason) {
			t.Errorf("%s: %q, %v", reason, text, ok)
		}
	}
}
