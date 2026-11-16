//go:build preentest

package serve

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"gitlab.com/koushamad/preen/core/engine"
	"gitlab.com/koushamad/preen/core/scanner"
)

// The recorded streams of the files module. The module is not ready, so the
// tests reach it through the test switch of the engine. Files are a little over
// 10 MB, the least a scan may ask for; their dates are a year old, and the clock
// of the engine is a hundred days ahead of the real now, so that nothing is
// recent unless a stream wants it.

const goldenBig = 10_000_000 + 4096

func goldenFile(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, bytes.Repeat([]byte{9}, goldenBig), 0o644); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-400 * 24 * time.Hour)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
}

// filesSetup lets the module be scanned, sets the clock and says nothing is open.
func filesSetup(t *testing.T, ahead time.Duration) {
	t.Helper()
	t.Cleanup(engine.SetAllowNotReadyForTest(true))
	// No test asks the real Spotlight: the last-opened date is the modification time.
	t.Cleanup(scanner.SetLastUsedForTest(func(string) (time.Time, bool) { return time.Time{}, false }))
	t.Cleanup(engine.SetNowForTest(func() time.Time { return time.Now().Add(ahead) }))
}

func TestGoldenFilesScan(t *testing.T) {
	runGolden(t, "files/scan", func(home string) {
		filesSetup(t, 100*24*time.Hour)
		goldenFile(t, filepath.Join(home, "Movies", "film.mov"))
		goldenFile(t, filepath.Join(home, "Stuff", "Thing.app", "Contents", "big.bin"))
		goldenFile(t, filepath.Join(home, "Parallels", "Win.pvm", "disk.hdd"))
		goldenFile(t, filepath.Join(home, "projects", "app", "node_modules", "dep", "native.node"))
		put(t, filepath.Join(home, "projects", "app", "package.json"), "{}")
		goldenFile(t, filepath.Join(home, "Pictures", "Library.photoslibrary", "originals", "p.bin"))
		goldenFile(t, filepath.Join(home, ".hidden", "h.bin"))
		put(t, filepath.Join(home, "small.bin"), "small")
	})
}

func TestGoldenFilesPlanAndRun(t *testing.T) {
	home := runGolden(t, "files/plan", func(home string) {
		filesSetup(t, 100*24*time.Hour)
		goldenFile(t, filepath.Join(home, "Movies", "a.mov"))
		goldenFile(t, filepath.Join(home, "Movies", "b.mov"))
	})
	for _, n := range []string{"a.mov", "b.mov"} {
		if exists(filepath.Join(home, "Movies", n)) {
			t.Errorf("%s was not moved to the Trash", n)
		}
		if !exists(filepath.Join(home, ".Trash", n)) {
			t.Errorf("%s is not in the Trash", n)
		}
	}
}

func TestGoldenFilesRefusals(t *testing.T) {
	home := runGolden(t, "files/refusals", func(home string) {
		filesSetup(t, 100*24*time.Hour)
		t.Cleanup(engine.SetOpenForTest(func(_ context.Context, targets []scanner.OpenTarget) []scanner.OpenState {
			out := make([]scanner.OpenState, len(targets))
			for i, tg := range targets {
				switch filepath.Base(tg.Paths[0]) {
				case "held.mov":
					out[i].By = "Preview"
				case "unsure.mov":
					out[i].Unknown = true
				}
			}
			return out
		}))
		goldenFile(t, filepath.Join(home, "Movies", "held.mov"))
		goldenFile(t, filepath.Join(home, "Movies", "unsure.mov"))
		goldenFile(t, filepath.Join(home, "Movies", "plain.mov"))
		goldenFile(t, filepath.Join(home, "Downloads", "setup.dmg"))
	})
	if !exists(filepath.Join(home, "Movies", "held.mov")) || !exists(filepath.Join(home, "Movies", "unsure.mov")) {
		t.Error("a refused file was moved")
	}
	if exists(filepath.Join(home, "Movies", "plain.mov")) {
		t.Error("the free file was not moved")
	}
}

func TestGoldenFilesRecent(t *testing.T) {
	runGolden(t, "files/recent", func(home string) {
		// The clock is an hour after the real now: a file added just now is recent.
		filesSetup(t, time.Hour)
		goldenFile(t, filepath.Join(home, "Movies", "new.mov"))
	})
}

func TestGoldenFilesCount(t *testing.T) {
	home := runGolden(t, "files/count", func(home string) {
		filesSetup(t, 100*24*time.Hour)
		for i := 0; i < 25; i++ {
			goldenFile(t, filepath.Join(home, "many", fmt.Sprintf("f%02d.bin", i)))
		}
	})
	entries, _ := os.ReadDir(filepath.Join(home, "many"))
	if len(entries) != 0 {
		t.Errorf("%d files stayed", len(entries))
	}
	trashed, _ := os.ReadDir(filepath.Join(home, ".Trash"))
	if len(trashed) != 25 {
		t.Errorf("%d files in the Trash, want 25", len(trashed))
	}
}

func TestGoldenFilesOptionErrors(t *testing.T) {
	runGolden(t, "files/errors", func(home string) {
		filesSetup(t, 0)
		put(t, filepath.Join(home, ".hidden", "x"), "x")
	})
}
