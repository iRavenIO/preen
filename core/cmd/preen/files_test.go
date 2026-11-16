//go:build preentest

package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gitlab.com/koushamad/preen/core/engine"
	"gitlab.com/koushamad/preen/core/scanner"
)

// bigFile is a little over 10 MB, the least a scan may ask for, and a year old.
func bigFile(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, bytes.Repeat([]byte{5}, 10_004_096), 0o644); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-400 * 24 * time.Hour)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
}

// filesHome is a fake home with a few files, and the switches that let the module
// be scanned. The clock is a hundred days ahead of the real now, nothing is open,
// and Spotlight is never asked.
func filesHome(t *testing.T) string {
	t.Helper()
	home := fakeHome(t)
	// The folder of the engine's records, so that a run does not make it.
	if err := os.MkdirAll(filepath.Join(home, "Library", "Application Support"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(engine.SetAllowNotReadyForTest(true))
	t.Cleanup(engine.SetNowForTest(func() time.Time { return time.Now().Add(100 * 24 * time.Hour) }))
	t.Cleanup(scanner.SetLastUsedForTest(func(string) (time.Time, bool) { return time.Time{}, false }))
	bigFile(t, filepath.Join(home, "Movies", "film.mov"))
	bigFile(t, filepath.Join(home, "Movies", "clip.mov"))
	bigFile(t, filepath.Join(home, "Stuff", "Thing.app", "Contents", "big.bin"))
	bigFile(t, filepath.Join(home, "Parallels", "Win.pvm", "disk.hdd"))
	bigFile(t, filepath.Join(home, "projects", "app", "node_modules", "dep", "native.node"))
	put(t, filepath.Join(home, "projects", "app", "package.json"), 1)
	bigFile(t, filepath.Join(home, ".hidden", "h.bin"))
	put(t, filepath.Join(home, "small.bin"), 1)
	return home
}

func TestParseSize(t *testing.T) {
	for in, want := range map[string]int64{
		"10MB": 10_000_000, "10 MB": 10_000_000, "50mb": 50_000_000, "1.5GB": 1_500_000_000, "100GB": 100_000_000_000,
		"2048": 2048, "5k": 5000, "5kB": 5000, "1MiB": 1 << 20, "2GiB": 2 << 30, "0": 0, "7B": 7, "  3 gb ": 3_000_000_000,
	} {
		got, err := parseSize(in)
		if err != nil || got != want {
			t.Errorf("%q: %d, %v, want %d", in, got, err, want)
		}
	}
	for _, in := range []string{"", "MB", "-5MB", "5XB", "1e3", "5 5", "abc", "99999999TB", "."} {
		if got, err := parseSize(in); err == nil {
			t.Errorf("%q: %d, no error", in, got)
		}
	}
}

func TestScanFilesPrintsWhatItFoundAndSkipped(t *testing.T) {
	home := filesHome(t)
	r := runCmd(t, opts{}, "scan", "files", "--min-size", "10MB")
	if r.code != 0 {
		t.Fatalf("exit %d\n%s%s", r.code, r.stdout, r.err)
	}
	golden(t, "files-scan.txt", normalise(r.stdout, home))
	if exists(filepath.Join(home, ".Trash")) {
		t.Error("a scan made a Trash")
	}
	for _, line := range strings.Split(r.stdout, "\n") {
		if strings.Contains(line, "[x]") {
			t.Errorf("an item is ticked: %s", line)
		}
	}
}

func TestScanFilesJSON(t *testing.T) {
	home := filesHome(t)
	r := runCmd(t, opts{}, "scan", "files", "--in", filepath.Join(home, "Movies"), "--min-size", "10MB", "--recent-days", "30", "--json")
	if r.code != 0 {
		t.Fatalf("exit %d\n%s%s", r.code, r.stdout, r.err)
	}
	golden(t, "files-scan.json", normalise(r.stdout, home))
}

func TestScanFilesOptionErrors(t *testing.T) {
	home := filesHome(t)
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"scan", "files", "--in", "/etc"}, "not inside the home folder"},
		{[]string{"scan", "files", "--in", filepath.Join(home, ".hidden")}, "search folder refused"},
		{[]string{"scan", "files", "--in", filepath.Join(home, "Nowhere")}, "does not exist"},
		{[]string{"scan", "files", "--in", ""}, "--in needs a folder"},
		{[]string{"scan", "files", "--min-size", "5MB"}, "10 MB to 100 GB"},
		{[]string{"scan", "files", "--min-size", "101GB"}, "10 MB to 100 GB"},
		{[]string{"scan", "files", "--min-size", "lots"}, "--min-size"},
		{[]string{"scan", "files", "--recent-days", "91"}, "1 to 90 days"},
		{[]string{"scan", "files", "--recent-days", "-1"}, "1 to 90 days"},
		{[]string{"scan", "files", "--recent-days", "0"}, "--recent-days is from 1 to 90"},
		{[]string{"scan", "cleanup", "--in", home}, "options of the files module"},
		{[]string{"scan", "--min-size", "10MB"}, "options of the files module"},
		{[]string{"clean", "--recent-days", "5"}, "options of the files module"},
	} {
		r := runCmd(t, opts{}, c.args...)
		if r.code != exitUsage || !strings.Contains(r.err, c.want) || r.stdout != "" {
			t.Errorf("%v: exit %d, stdout %q, stderr %q, want a usage error with %q", c.args, r.code, r.stdout, r.err, c.want)
		}
	}
}

// Without the test switch the module is not ready, and the command says so as it
// does for any module that is not.
func TestScanFilesIsRefusedWhileNotReady(t *testing.T) {
	fakeHome(t)
	r := runCmd(t, opts{}, "scan", "files")
	if r.code != exitUsage || !strings.Contains(r.err, "not ready") {
		t.Errorf("exit %d: %s", r.code, r.err)
	}
}

func TestCleanFilesDryRunMovesNothing(t *testing.T) {
	home := filesHome(t)
	before := snapshot(t, home)
	a := filepath.Join(home, "Movies", "film.mov")
	b := filepath.Join(home, "Stuff", "Thing.app")
	r := runCmd(t, opts{}, "clean", "files", "--min-size", "10MB", "--item", a, "--item", b)
	if r.code != 0 {
		t.Fatalf("exit %d\n%s%s", r.code, r.stdout, r.err)
	}
	golden(t, "files-clean-dry.txt", normalise(r.stdout, home))
	if after := snapshot(t, home); !same(before, after) {
		t.Errorf("a dry run changed the home:\n%v\n%v", before, after)
	}
	j := runCmd(t, opts{}, "clean", "files", "--min-size", "10MB", "--item", a, "--json")
	golden(t, "files-clean-dry.json", normalise(j.stdout, home))
}

func TestCleanFilesHasNoSelectAll(t *testing.T) {
	home := filesHome(t)
	before := snapshot(t, home)
	for _, args := range [][]string{
		{"clean", "files", "--min-size", "10MB", "--all", "--apply"},
		{"clean", "files", "--min-size", "10MB", "--group", "large-old", "--apply"},
		{"clean", "files", "--min-size", "10MB", "--rule", "files.large-old", "--apply"},
		{"clean", "files", "--min-size", "10MB", "--all"},
	} {
		r := runCmd(t, opts{terminal: true}, args...)
		if r.code != exitUsage || !strings.Contains(r.err, "selects nothing of the files module") ||
			!strings.Contains(r.err, "--item") || !strings.Contains(r.err, "nothing was run") || r.stdout != "" {
			t.Errorf("%v: exit %d\nstdout %q\nstderr %q", args, r.code, r.stdout, r.err)
		}
	}
	if !same(before, snapshot(t, home)) {
		t.Error("a refused selector changed the home")
	}
	// Nothing is selected by default either.
	r := runCmd(t, opts{}, "clean", "files", "--min-size", "10MB")
	if r.code != 0 || !strings.Contains(r.stdout, "Nothing selected.") {
		t.Errorf("exit %d\n%s", r.code, r.stdout)
	}
	// A path that is not an item names nothing.
	r = runCmd(t, opts{}, "clean", "files", "--min-size", "10MB", "--item", filepath.Join(home, "Movies"))
	if r.code != exitUsage || !strings.Contains(r.err, "names no scanned item") {
		t.Errorf("a folder: exit %d: %s", r.code, r.err)
	}
}

func TestCleanFilesApplyMovesToTheTrash(t *testing.T) {
	home := filesHome(t)
	a := filepath.Join(home, "Movies", "film.mov")
	r := runCmd(t, opts{}, "clean", "files", "--min-size", "10MB", "--item", a, "--apply")
	if r.code != 0 {
		t.Fatalf("exit %d\n%s%s", r.code, r.stdout, r.err)
	}
	if exists(a) || !exists(filepath.Join(home, ".Trash", "film.mov")) || !exists(filepath.Join(home, "Movies", "clip.mov")) {
		t.Errorf("film moved %v, clip stays %v", !exists(a), exists(filepath.Join(home, "Movies", "clip.mov")))
	}
	if !strings.Contains(r.stdout, "Moved to the Trash: 1 item") || !strings.Contains(r.stdout, "Files: 1 item") {
		t.Errorf("%s", r.stdout)
	}
	// An item that was moved is gone for the next scan.
	r = runCmd(t, opts{}, "scan", "files", "--min-size", "10MB")
	if strings.Contains(r.stdout, "film.mov") {
		t.Errorf("film.mov is listed again:\n%s", r.stdout)
	}
}

// The permanent choice leaves a Files item in the Trash: no count is asked for
// it, and it is not deleted.
func TestCleanFilesNeverDeletesPermanently(t *testing.T) {
	home := filesHome(t)
	a := filepath.Join(home, "Movies", "film.mov")
	r := runCmd(t, opts{terminal: true, stderrTerminal: true}, "clean", "files", "--min-size", "10MB", "--item", a, "--delete-permanently", "--apply")
	if r.code != 0 {
		t.Fatalf("exit %d\n%s%s", r.code, r.stdout, r.err)
	}
	if exists(a) || !exists(filepath.Join(home, ".Trash", "film.mov")) {
		t.Error("the file is not in the Trash")
	}
	if strings.Contains(r.stdout, "Deleted permanently: 1") || !strings.Contains(r.stdout, "Moved to the Trash: 1 item") {
		t.Errorf("%s", r.stdout)
	}
}

// An item that needs its own yes is asked about on its own, at a terminal, and
// refused without one.
func TestCleanFilesNeverAutoNeedsItsOwnYes(t *testing.T) {
	home := filesHome(t)
	vm := filepath.Join(home, "Parallels", "Win.pvm")
	r := runCmd(t, opts{}, "clean", "files", "--min-size", "10MB", "--item", vm, "--apply")
	if !strings.Contains(r.stdout, "needs-confirmation") || !exists(vm) {
		t.Errorf("without a terminal:\n%s%s", r.stdout, r.err)
	}
	r = runCmd(t, opts{terminal: true, stdin: "n\n"}, "clean", "files", "--min-size", "10MB", "--item", vm, "--apply")
	if !exists(vm) || !strings.Contains(r.err, "Move") {
		t.Errorf("a no:\n%s%s", r.stdout, r.err)
	}
	r = runCmd(t, opts{terminal: true, stdin: "y\n"}, "clean", "files", "--min-size", "10MB", "--item", vm, "--apply")
	if r.code != 0 || exists(vm) || !exists(filepath.Join(home, ".Trash", "Win.pvm")) {
		t.Errorf("a yes: exit %d\n%s%s", r.code, r.stdout, r.err)
	}
}

// A file that an app has open, or that changed lately, is refused with its reason.
func TestCleanFilesRefusesWhatIsOpenOrRecent(t *testing.T) {
	home := filesHome(t)
	defer engine.SetOpenForTest(func(_ context.Context, ts []scanner.OpenTarget) []scanner.OpenState {
		out := make([]scanner.OpenState, len(ts))
		for i, tg := range ts {
			if strings.HasSuffix(tg.Paths[0], "film.mov") {
				out[i].By = "Preview"
			}
		}
		return out
	})()
	a, b := filepath.Join(home, "Movies", "film.mov"), filepath.Join(home, "Movies", "clip.mov")
	r := runCmd(t, opts{}, "clean", "files", "--min-size", "10MB", "--item", a, "--item", b, "--apply")
	if r.code != 0 || exists(b) || !exists(a) {
		t.Fatalf("exit %d\n%s%s", r.code, r.stdout, r.err)
	}
	if !strings.Contains(r.stdout, "file-open") || !strings.Contains(r.stdout, "Preview has it open") {
		t.Errorf("%s", r.stdout)
	}
	s := runCmd(t, opts{}, "scan", "files", "--min-size", "10MB")
	if !strings.Contains(s.stdout, "Preview has it open: not offered for removal") {
		t.Errorf("the scan does not say who has it open:\n%s", s.stdout)
	}
	// With a clock that is only an hour later, every file is recent.
	defer engine.SetNowForTest(func() time.Time { return time.Now().Add(time.Hour) })()
	c := filepath.Join(home, "Movies", "third.mov")
	bigFile(t, c)
	r = runCmd(t, opts{}, "clean", "files", "--min-size", "10MB", "--item", c, "--recent-days", "7", "--apply")
	if !strings.Contains(r.stdout, "recently-changed") || !strings.Contains(r.stdout, "changed within the last 7 days") || !exists(c) {
		t.Errorf("%s", r.stdout)
	}
}

// 25 items or more need the count: typed at a terminal, or --confirm-count. A
// wrong count stops the command before anything runs.
func TestCleanFilesLargePlanNeedsTheCount(t *testing.T) {
	home := filesHome(t)
	var args []string
	var paths []string
	for i := 0; i < 25; i++ {
		p := filepath.Join(home, "many", fmt.Sprintf("f%02d.bin", i))
		bigFile(t, p)
		paths = append(paths, p)
		args = append(args, "--item", p)
	}
	base := append([]string{"clean", "files", "--min-size", "10MB"}, args...)
	moved := func() int {
		n := 0
		for _, p := range paths {
			if !exists(p) {
				n++
			}
		}
		return n
	}
	with := func(extra ...string) []string { return append(append([]string(nil), base...), extra...) }

	// A dry run says what a real run will need, and moves nothing.
	r := runCmd(t, opts{}, base...)
	if r.code != 0 || !strings.Contains(r.stdout, "needs the number of items typed (25), or --confirm-count 25") || moved() != 0 {
		t.Fatalf("dry run: exit %d\n%s%s", r.code, r.stdout, r.err)
	}
	// No terminal and no flag.
	r = runCmd(t, opts{}, with("--apply")...)
	if r.code != exitUsage || !strings.Contains(r.err, "--confirm-count 25") || moved() != 0 {
		t.Errorf("no terminal: exit %d\n%s", r.code, r.err)
	}
	// A wrong flag.
	r = runCmd(t, opts{}, with("--apply", "--confirm-count", "24")...)
	if r.code != exitUsage || !strings.Contains(r.err, "is not the number of items the plan removes (25)") || moved() != 0 {
		t.Errorf("a wrong flag: exit %d\n%s", r.code, r.err)
	}
	// A wrong typed count, a plain Enter and a closed input.
	for _, in := range []string{"24\n", "\n", "", "25 items\n"} {
		r = runCmd(t, opts{terminal: true, stdin: in}, with("--apply")...)
		if r.code != exitDeclined || !strings.Contains(r.stdout, "Nothing was moved.") || moved() != 0 {
			t.Errorf("typed %q: exit %d\n%s", in, r.code, r.stdout)
		}
		if !strings.Contains(r.err, "Type 25 to move them") {
			t.Errorf("the question:\n%s", r.err)
		}
	}
	// --confirm-count with a dry run is a mistake.
	r = runCmd(t, opts{}, with("--confirm-count", "25")...)
	if r.code != exitUsage || !strings.Contains(r.err, "goes with --apply") {
		t.Errorf("exit %d\n%s", r.code, r.err)
	}
	// The right number typed.
	r = runCmd(t, opts{terminal: true, stdin: "25\n"}, with("--apply")...)
	if r.code != 0 || moved() != 25 {
		t.Fatalf("typed 25: exit %d, moved %d\n%s%s", r.code, moved(), r.stdout, r.err)
	}
	if !strings.Contains(r.stdout, "Moved to the Trash: 25 items") {
		t.Errorf("%s", r.stdout)
	}
}

func TestCleanFilesLargePlanRunsWithTheFlag(t *testing.T) {
	home := filesHome(t)
	var args []string
	for i := 0; i < 26; i++ {
		p := filepath.Join(home, "many", fmt.Sprintf("f%02d.bin", i))
		bigFile(t, p)
		args = append(args, "--item", p)
	}
	// One of the 26 is refused, so the plan removes 25 and 25 is the number.
	if err := os.WriteFile(filepath.Join(home, "many", "f00.bin"), []byte("edited"), 0o644); err != nil {
		t.Fatal(err)
	}
	base := append([]string{"clean", "files", "--min-size", "10MB"}, args...)
	r := runCmd(t, opts{}, append(base[:len(base):len(base)], "--apply", "--confirm-count", "25")...)
	// The edited file is no longer a large file, so the command line names an item
	// that is not in the scan.
	if r.code != exitUsage || !strings.Contains(r.err, "names no scanned item") {
		t.Errorf("exit %d\n%s%s", r.code, r.stdout, r.err)
	}
}
