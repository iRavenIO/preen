//go:build preentest

package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/engine"
	"github.com/iRavenIO/preen/core/plan"
	"github.com/iRavenIO/preen/core/scanner"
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

// The refusal of another module names the flags that were typed.
func TestCleanDupGroupOutsideFilesNamesItsFlags(t *testing.T) {
	dupesHome(t)
	r := runCmd(t, opts{}, "clean", "cleanup", "--dup-group", "g", "--keep", "/tmp/x")
	if r.code == 0 || !strings.Contains(r.err, "--dup-group and --keep are options of the files module") || strings.Contains(r.err, "--min-size") {
		t.Errorf("code %d: %s", r.code, r.err)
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
	keep := filepath.Join(home, "Movies", "film.mov")
	// An item of the scan that is no copy.
	single := filepath.Join(home, "Movies", "single.mov")
	otherFile(t, single, 6)
	before := snapshot(t, home)
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"--dup-group", keep}, "name the copy that stays"},
		{[]string{"--keep", keep}, "--keep goes with --dup-group"},
		{[]string{"--dup-group", "nosuchgroup", "--keep", keep}, "names no group of equal files"},
		{[]string{"--dup-group", filepath.Join(home, "Movies", "nosuch.mov"), "--keep", keep}, "names no group of equal files"},
		{[]string{"--dup-group", single, "--keep", keep}, "names no group of equal files"},
		{[]string{"--dup-group", keep, "--keep", single}, "is not a copy in that group"},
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

// otherFile writes a file of the size of the copies with other bytes.
func otherFile(t *testing.T, path string, fill byte) {
	t.Helper()
	bigFile(t, path)
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, bytes.Repeat([]byte{fill}, int(st.Size())), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, st.ModTime(), st.ModTime()); err != nil {
		t.Fatal(err)
	}
}

// The id of a copy names its group, the id of another item does not.
func TestDupGroupByItemID(t *testing.T) {
	home := dupesHome(t)
	single := filepath.Join(home, "Movies", "single.mov")
	otherFile(t, single, 6)
	e, err := engine.New(engine.Options{RecordsDir: filepath.Join(home, "records")})
	if err != nil {
		t.Fatal(err)
	}
	sess, err := e.ScanWith(context.Background(), []string{scanner.FilesModule},
		scanner.ScanOptions{Files: scanner.FilesOptions{MinSize: 10_000_000, Duplicates: true}}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	copies, singles := 0, 0
	for _, it := range sess.Items() {
		got, err := dupGroupID(sess, it.ID)
		switch {
		case it.DupGroup != "":
			copies++
			if err != nil || got != it.DupGroup {
				t.Errorf("%s: %q, %v", it.Path, got, err)
			}
		case it.Path == single:
			singles++
			if err == nil || got != "" || !strings.Contains(err.Error(), "names no group of equal files that was found") {
				t.Errorf("an item that is no copy: %q, %v", got, err)
			}
		}
	}
	if copies != 3 || singles != 1 {
		t.Errorf("%d copies and %d other items", copies, singles)
	}
}

// The copy that stays is also named as an item: then none would stay, so none goes.
func TestCleanFilesDupGroupKeepAsItemMovesNothing(t *testing.T) {
	home := dupesHome(t)
	keep := filepath.Join(home, "Movies", "film.mov")
	before := snapshot(t, home)
	r := runCmd(t, opts{}, "clean", "files", "--min-size", "10MB", "--dup-group", keep, "--keep", keep, "--item", keep, "--apply")
	if n := strings.Count(r.stdout+r.err, string(plan.ReasonLastCopy)); n != 3 {
		t.Errorf("%d copies refused as the last, want 3; exit %d\n%s%s", n, r.code, r.stdout, r.err)
	}
	if !same(before, snapshot(t, home)) {
		t.Error("something was moved")
	}
}

// Copies that share their blocks give nothing back, and no line says they do.
func TestCopiesThatShareTheirSpacePromiseNothing(t *testing.T) {
	home := filesHome(t)
	film, clip := filepath.Join(home, "Movies", "film.mov"), filepath.Join(home, "Movies", "clip.mov")
	if err := os.Remove(clip); err != nil {
		t.Fatal(err)
	}
	if err := unix.Clonefile(film, clip, 0); err != nil {
		t.Skipf("clonefile: %v", err)
	}
	r := runCmd(t, opts{}, "scan", "files", "--duplicates", "--min-size", "10MB")
	if r.code != 0 || !strings.Contains(r.stdout, "these copies share their space, so removing the others frees nothing") ||
		!strings.Contains(r.stdout, "removing the other copies would free 0 B") {
		t.Errorf("scan, exit %d\n%s%s", r.code, r.stdout, r.err)
	}
	r = runCmd(t, opts{}, "clean", "files", "--min-size", "10MB", "--dup-group", film, "--keep", film)
	if r.code != 0 || !strings.Contains(r.stdout, "what they free once the Trash is emptied: not known") ||
		!strings.Contains(r.stdout, "Would move to the Trash: 1 item, 10.0 MB on disk\n") {
		t.Errorf("clean, exit %d\n%s%s", r.code, r.stdout, r.err)
	}
}

func TestTwoGroupsEachKeepTheirCopy(t *testing.T) {
	home := dupesHome(t)
	a, b := filepath.Join(home, "Movies", "film.mov"), filepath.Join(home, "Movies", "second.mov")
	gone := []string{filepath.Join(home, "Movies", "clip.mov"), filepath.Join(home, "Documents", "copy.mov"), filepath.Join(home, "Documents", "again.mov")}
	otherFile(t, b, 6)
	otherFile(t, gone[2], 6)
	for i, keep := range []string{a, b} {
		r := runCmd(t, opts{}, "clean", "files", "--min-size", "10MB", "--dup-group", keep, "--keep", keep, "--apply")
		if r.code != 0 {
			t.Fatalf("exit %d\n%s%s", r.code, r.stdout, r.err)
		}
		if !exists(a) || !exists(b) {
			t.Fatalf("after clean %d: first copy there %v, second %v", i+1, exists(a), exists(b))
		}
		if exists(gone[0]) || exists(gone[1]) || exists(gone[2]) != (i == 0) {
			t.Errorf("after clean %d: %v %v %v", i+1, exists(gone[0]), exists(gone[1]), exists(gone[2]))
		}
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

func TestDupGroupsUseTheScannersShareRule(t *testing.T) {
	cp := func(group string, keep, known bool, frees int64) scanner.Item {
		return scanner.Item{Module: scanner.FilesModule, DupGroup: group, DupKeep: keep, FreesKnown: known, Frees: frees,
			Path: "/h/" + group + "/" + map[bool]string{true: "a", false: "b"}[keep]}
	}
	shared := func(items ...scanner.Item) bool {
		t.Helper()
		got := dupGroupsOf(items)
		if len(got) != 1 {
			t.Fatalf("groups = %d", len(got))
		}
		if want := scanner.SharesSpace(got[0].copies); got[0].shared != want {
			t.Errorf("shared = %v, scanner says %v", got[0].shared, want)
		}
		return got[0].shared
	}
	if !shared(cp("g", true, true, 5), cp("g", false, true, 0), cp("g", false, true, 0)) {
		t.Error("copies that free 0 known bytes should be shared")
	}
	if shared(cp("g", true, true, 0), cp("g", false, false, 0)) {
		t.Error("a copy with unknown size is not shared")
	}
	if shared(cp("g", true, true, 0), cp("g", false, true, 7)) {
		t.Error("a copy that frees bytes is not shared")
	}
	shared(cp("g", true, true, 0))
}
