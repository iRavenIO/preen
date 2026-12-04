//go:build preentest

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gitlab.com/koushamad/preen/core/scanner"
)

// downloadsHome is a files home whose Downloads holds entries of known sources.
func downloadsHome(t *testing.T) string {
	t.Helper()
	home := filesHome(t)
	from := map[string]string{
		"a.zip":       "0083;5f3e1a2b;Safari;U",
		"b.pdf":       "0083;5f3e1a2b;Safari;U",
		"unpacked":    "0083;5f3e1a2b;Safari;U",
		"Win.utm":     "0083;5f3e1a2b;Safari;U",
		"photo.heic":  "0081;5f3e1a2b;sharingd;",
		"mine.txt":    "",
		"escape.txt":  "0083;5f3e1a2b;\x1b[2Jevil;U",
		"other-app.z": "0083;5f3e1a2b;Safari Technology Preview;U",
	}
	t.Cleanup(scanner.SetQuarantineForTest(func(name string) ([]byte, bool) {
		v, ok := from[name]
		return []byte(v), ok && v != ""
	}))
	old := time.Now().Add(-400 * 24 * time.Hour)
	for name := range from {
		p := filepath.Join(home, "Downloads", name)
		switch name {
		case "unpacked":
			p = filepath.Join(p, "inside.bin")
		case "Win.utm":
			p = filepath.Join(p, "disk")
		}
		put(t, p, 100)
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(filepath.Join(home, "Downloads", name), old, old); err != nil {
			t.Fatal(err)
		}
	}
	return home
}

func TestScanFilesPrintsDownloadsBySource(t *testing.T) {
	home := downloadsHome(t)
	r := runCmd(t, opts{}, "scan", "files", "--min-size", "10MB")
	if r.code != 0 {
		t.Fatalf("exit %d\n%s%s", r.code, r.stdout, r.err)
	}
	for _, want := range []string{"downloads", "from Safari", "from AirDrop", "from Other", "folder, one item", "Downloads/a.zip"} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("no %q in\n%s", want, normalise(r.stdout, home))
		}
	}
	// What a file says about its source cannot move the cursor or clear the screen.
	if strings.ContainsRune(r.stdout, 0x1b) {
		t.Errorf("an escape character reached the terminal:\n%q", r.stdout)
	}
	j := runCmd(t, opts{}, "scan", "files", "--min-size", "10MB", "--json")
	if !strings.Contains(j.stdout, `"source": "Safari"`) && !strings.Contains(j.stdout, `"source":"Safari"`) {
		t.Errorf("no source in the JSON")
	}
}

func TestCleanFilesSourceDryRunAndApply(t *testing.T) {
	home := downloadsHome(t)
	dl := func(n string) string { return filepath.Join(home, "Downloads", n) }
	before := snapshot(t, home)
	r := runCmd(t, opts{}, "clean", "files", "--min-size", "10MB", "--source", "safari")
	if r.code != 0 {
		t.Fatalf("exit %d\n%s%s", r.code, r.stdout, r.err)
	}
	if !same(before, snapshot(t, home)) {
		t.Error("a dry run changed the home")
	}
	// The virtual machine needs its own yes, and is said to be left out.
	if !strings.Contains(r.stdout+r.err, "left out 1 item that needs its own yes") {
		t.Errorf("no word about the entry left out:\n%s%s", r.stdout, r.err)
	}
	r = runCmd(t, opts{}, "clean", "files", "--min-size", "10MB", "--source", "Safari", "--apply")
	if r.code != 0 {
		t.Fatalf("exit %d\n%s%s", r.code, r.stdout, r.err)
	}
	for _, gone := range []string{"a.zip", "b.pdf", "unpacked"} {
		if exists(dl(gone)) || !exists(filepath.Join(home, ".Trash", gone)) {
			t.Errorf("%s: stays %v, in the Trash %v", gone, exists(dl(gone)), exists(filepath.Join(home, ".Trash", gone)))
		}
	}
	for _, stays := range []string{"Win.utm", "photo.heic", "mine.txt", "other-app.z", "escape.txt"} {
		if !exists(dl(stays)) {
			t.Errorf("%s was moved by --source Safari", stays)
		}
	}
	if !exists(filepath.Join(home, "Movies", "film.mov")) {
		t.Error("a large file outside Downloads was moved")
	}
}

func TestCleanFilesSourceRefusals(t *testing.T) {
	home := downloadsHome(t)
	before := snapshot(t, home)
	r := runCmd(t, opts{}, "clean", "files", "--min-size", "10MB", "--source", "Nobody", "--apply")
	if r.code != exitUsage || !strings.Contains(r.err, "names no source") || !strings.Contains(r.err, "nothing was run") {
		t.Errorf("exit %d: %s", r.code, r.err)
	}
	// A source is a name, never a pattern or a path.
	for _, name := range []string{"*", "Saf", "../Safari", "/etc"} {
		r = runCmd(t, opts{}, "clean", "files", "--min-size", "10MB", "--source", name, "--apply")
		if r.code != exitUsage || !strings.Contains(r.err, "names no source") {
			t.Errorf("%q: exit %d: %s", name, r.code, r.err)
		}
	}
	// The whole group is still refused, now with a pointer to --source.
	r = runCmd(t, opts{terminal: true}, "clean", "files", "--min-size", "10MB", "--group", "downloads", "--apply")
	if r.code != exitUsage || !strings.Contains(r.err, "selects nothing of the files module") || !strings.Contains(r.err, "--source") {
		t.Errorf("exit %d: %s", r.code, r.err)
	}
	// --source on a scan that has no Downloads names nothing.
	r = runCmd(t, opts{}, "clean", "cleanup", "--source", "Safari")
	if r.code != exitUsage {
		t.Errorf("without the module: exit %d: %s", r.code, r.err)
	}
	if !same(before, snapshot(t, home)) {
		t.Error("a refused selector changed the home")
	}
}

// A source that reaches the printer unclean is made visible again there: the
// reader cleans it, and the words of a row do not trust that.
func TestFilesWordsShowASourceWithoutControlCharacters(t *testing.T) {
	w := strings.Join(filesWords(scanner.Item{FilesFields: scanner.FilesFields{Source: "\x1b[2Jevil\u202e", Folder: true, AlsoIn: []string{"large-old"}}}), "; ")
	if strings.ContainsAny(w, "\x1b\u202e") {
		t.Errorf("%q", w)
	}
	for _, want := range []string{"from ", "folder, one item", "also in large-old"} {
		if !strings.Contains(w, want) {
			t.Errorf("no %q in %q", want, w)
		}
	}
}

// The text list groups Downloads by source, oldest first in each, with Other last,
// and "Safari" and "safari" are one group. The JSON keeps the engine's order.
func TestDownloadsOrderGroupsBySourceAndDate(t *testing.T) {
	at := func(d int) time.Time { return time.Date(2026, 1, d, 0, 0, 0, 0, time.UTC) }
	mk := func(path, src string, d int) scanner.Item {
		return scanner.Item{Path: path, FilesFields: scanner.FilesFields{Source: src, Added: at(d)}}
	}
	got := downloadsOrder([]scanner.Item{
		mk("/h/z-new", "Safari", 9), mk("/h/none", "Other", 1), mk("/h/mail", "Mail", 5),
		mk("/h/a-old", "safari", 2), mk("/h/b-old", "Safari", 2), mk("/h/air", "AirDrop", 7),
	})
	var paths []string
	for _, it := range got {
		paths = append(paths, it.Path)
	}
	want := "/h/air /h/mail /h/a-old /h/b-old /h/z-new /h/none"
	if strings.Join(paths, " ") != want {
		t.Errorf("order %v, want %s", paths, want)
	}
}

func TestScanFilesTextHasOneHeaderPerSource(t *testing.T) {
	home := downloadsHome(t)
	r := runCmd(t, opts{}, "scan", "files", "--min-size", "10MB")
	for _, h := range []string{"  from Safari:", "  from AirDrop:", "  from Other:"} {
		if strings.Count(r.stdout, h+"\n") != 1 {
			t.Errorf("%q %d times in\n%s", h, strings.Count(r.stdout, h+"\n"), normalise(r.stdout, home))
		}
	}
	if strings.Index(r.stdout, "from Other:") < strings.Index(r.stdout, "from Safari:") {
		t.Error("Other is not last")
	}
}

// A folder that holds a virtual machine is left out of a source, with a note in
// the right grammar.
func TestCleanFilesSourceLeavesOutAFolderHoldingAVM(t *testing.T) {
	home := downloadsHome(t)
	put(t, filepath.Join(home, "Downloads", "stuff", "Win.utm", "disk"), 10)
	old := time.Now().Add(-400 * 24 * time.Hour)
	for _, p := range []string{filepath.Join("stuff", "Win.utm", "disk"), filepath.Join("stuff", "Win.utm"), "stuff"} {
		if err := os.Chtimes(filepath.Join(home, "Downloads", p), old, old); err != nil {
			t.Fatal(err)
		}
	}
	restore := scanner.SetQuarantineForTest(func(name string) ([]byte, bool) {
		if name == "stuff" {
			return []byte("0083;5f3e1a2b;Safari;U"), true
		}
		return nil, false
	})
	defer restore()
	r := runCmd(t, opts{}, "clean", "files", "--min-size", "10MB", "--source", "Safari", "--apply")
	if r.code != 0 {
		t.Fatalf("exit %d\n%s%s", r.code, r.stdout, r.err)
	}
	if !exists(filepath.Join(home, "Downloads", "stuff")) {
		t.Error("a folder holding a virtual machine was moved by --source")
	}
	j := runCmd(t, opts{}, "clean", "files", "--min-size", "10MB", "--source", "Safari", "--json")
	if !strings.Contains(j.stdout, "that needs its own yes") && !strings.Contains(j.stdout, "that need their own yes") {
		t.Errorf("no note: %s", j.stdout)
	}
	if strings.Contains(j.stdout, "1 items") {
		t.Errorf("grammar: %s", j.stdout)
	}
}
