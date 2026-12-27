//go:build preentest

package main

import (
	"bytes"
	"context"
	"flag"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/engine"
	"github.com/iRavenIO/preen/core/paths"
	"github.com/iRavenIO/preen/core/protect/act"
)

var update = flag.Bool("update", false, "rewrite the recorded files in testdata")

const blk = 4096

// fakeHome points the engine at a temporary home and returns it.
func fakeHome(t *testing.T) string {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(paths.SetRootForTest(home))
	return home
}

// put writes a file of n whole blocks.
func put(t *testing.T, path string, blocks int) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, bytes.Repeat([]byte{'x'}, blocks*blk), 0o644); err != nil {
		t.Fatal(err)
	}
}

// oldFile makes the file look 100 days old, so the installers rule takes it.
func oldFile(t *testing.T, path string) {
	t.Helper()
	old := time.Now().Add(-100 * 24 * time.Hour)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
}

// buildHome makes a tree with safe, review and never-auto items, a partial
// item and a link note.
func buildHome(t *testing.T) string {
	t.Helper()
	home := fakeHome(t)
	put(t, filepath.Join(home, "Library/Caches/plaincache/a.bin"), 3)
	put(t, filepath.Join(home, "Library/Caches/plaincache/sub/b.bin"), 2)
	put(t, filepath.Join(home, "Library/Caches/com.example.tool/c.bin"), 1)
	put(t, filepath.Join(home, "Library/Logs/app.log"), 1)
	put(t, filepath.Join(home, "Downloads/old.dmg"), 5)
	oldFile(t, filepath.Join(home, "Downloads/old.dmg"))
	put(t, filepath.Join(home, "Library/Application Support/MobileSync/Backup/ABCD/Info.plist"), 4)

	// A folder that cannot be read makes its item partial.
	put(t, filepath.Join(home, "Library/Caches/partialcache/ok.bin"), 1)
	locked := filepath.Join(home, "Library/Caches/partialcache/locked")
	put(t, filepath.Join(locked, "x.bin"), 1)
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(locked, 0o755) })

	// A rule folder that is a link is noted and not followed.
	other := filepath.Join(home, "elsewhere")
	put(t, filepath.Join(other, "r.crash"), 1)
	if err := os.MkdirAll(filepath.Join(home, "Library/Logs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../../elsewhere", filepath.Join(home, "Library/Logs/DiagnosticReports")); err != nil {
		t.Fatal(err)
	}
	return home
}

// result is what one command run produced.
type result struct {
	code        int
	stdout, err string
}

// opts adjust the app before a run.
type opts struct {
	stdin    string
	terminal bool
	fda      string
	// running says which owners run, with the app's name. Nothing runs by default.
	running map[string]string
	// location replaces the folder probe of doctor. By default the real probe
	// looks at the fake home.
	location func(path string) string
	// stderrTerminal makes the app think stderr is a terminal.
	stderrTerminal bool
	// root makes the command line think it runs as root. The default is that
	// it does not, whoever runs the test.
	root bool
	// reader replaces the input; flush replaces the flush of pending input.
	reader io.Reader
	flush  func(io.Reader)
	// clock replaces the clock of the command. By default every reading of it
	// is two seconds after the one before, so that an answer that is already
	// waiting counts as typed after the question was shown.
	clock func() time.Time
	// window replaces the timer of a question about an app that did not quit.
	window func(time.Duration) <-chan time.Time
	// rootQuar and rootRestore replace the helper's quarantine list and restore.
	rootQuar    func(context.Context) ([]act.ListEntry, error)
	rootRestore func(context.Context, string, bool) (act.RestoreResult, error)
}

// steppingClock moves two seconds at each reading.
func steppingClock() func() time.Time {
	var mu sync.Mutex
	t := time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC)
	return func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		t = t.Add(2 * time.Second)
		return t
	}
}

// runCmd runs preen with a fake home already set, free space and the Full Disk
// Access probe replaced.
func runCmd(t *testing.T, o opts, args ...string) result {
	t.Helper()
	var out, errb bytes.Buffer
	var in io.Reader = strings.NewReader(o.stdin)
	if o.reader != nil {
		in = o.reader
	}
	a := newApp(in, &out, &errb)
	if o.flush != nil {
		a.flushInput = o.flush
	}
	a.version = "v0.0.0-test"
	a.clock = o.clock
	if a.clock == nil {
		a.clock = steppingClock()
	}
	a.isTerminal = func(io.Reader) bool { return o.terminal }
	a.windowTimer = o.window
	a.freeSpace = func(string) (int64, int64, error) { return 100_000_000_000, 120_000_000_000, nil }
	a.probeFDA = func() string { return o.fda }
	a.isRoot = func() bool { return o.root }
	a.rootQuarList, a.rootQuarRestore = o.rootQuar, o.rootRestore
	if o.stderrTerminal {
		a.isTerminalOut = func(io.Writer) bool { return true }
	}
	if o.location != nil {
		a.probeLocation = o.location
	}
	defer engine.SetRunningForTest(o.running)()
	// The engine measures around a run too; the fake volume has one value
	// before and another after, so the log shows a change.
	var calls int
	defer engine.SetFreeForTest(func() (int64, error) {
		calls++
		return 25_600_000_000 + int64(calls-1)*10_900_000_000, nil
	})()
	code := a.execute(args)
	return result{code, out.String(), errb.String()}
}

var (
	idRE   = regexp.MustCompile(`[0-9a-f]{32}`)
	dateRE = regexp.MustCompile(`\d{4}-\d{2}-\d{2}( \d{2}:\d{2}(:\d{2})?)?`)
	timeRE = regexp.MustCompile(`\d{4}-\d{2}-\d{2}T[0-9:.]+Z`)
)

// normalise replaces what varies between runs.
func normalise(s, home string) string {
	s = strings.ReplaceAll(s, home, "$HOME")
	s = timeRE.ReplaceAllString(s, "TIME")
	s = dateRE.ReplaceAllString(s, "DATE")
	s = idRE.ReplaceAllString(s, "ID")
	return s
}

// golden compares got with testdata/name, or rewrites it with -update.
func golden(t *testing.T, name, got string) {
	t.Helper()
	file := filepath.Join("testdata", name)
	if *update {
		if err := os.WriteFile(file, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("%v (run with -update to record it)", err)
	}
	if got != string(want) {
		t.Errorf("%s differs\n--- got ---\n%s\n--- want ---\n%s", name, got, want)
	}
}

// snapshot lists every path under home with its type, size and link target,
// leaving out the records folder, which a run may write to.
func snapshot(t *testing.T, home string) []string {
	t.Helper()
	skip := filepath.Join(home, "Library/Application Support/preen")
	var out []string
	err := filepath.WalkDir(home, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if p == skip {
			return filepath.SkipDir
		}
		fi, err := os.Lstat(p)
		if err != nil {
			return nil
		}
		line := p + " " + fi.Mode().String()
		if fi.Mode().IsRegular() {
			line += " " + strconv.FormatInt(fi.Size(), 10)
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			tgt, _ := os.Readlink(p)
			line += " -> " + tgt
		}
		out = append(out, line)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(out)
	return out
}

func same(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func exists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}
