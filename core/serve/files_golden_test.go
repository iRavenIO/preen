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

// The Downloads review: the top-level entries of ~/Downloads with their source,
// whatever folder the scan was given. An entry that is also a large file is one
// item, marked as also in large-old. A plan of two of them moves both to the Trash.
func TestGoldenFilesDownloads(t *testing.T) {
	home := runGolden(t, "files/downloads", func(home string) {
		filesSetup(t, 100*24*time.Hour)
		from := map[string]string{
			"a-first.zip": "0083;5f3e1a2b;Safari;U",
			"b-unpacked":  "0083;5f3e1a2b;Mail;U",
			"c-photo.jpg": "0081;5f3e1a2b;sharingd;",
			"e\x1b[2Jx":   "0083;5f3e1a2b;\x1b[2Jevil;U",
		}
		t.Cleanup(scanner.SetQuarantineForTest(func(name string) ([]byte, bool) {
			v, ok := from[name]
			return []byte(v), ok
		}))
		old := time.Now().Add(-400 * 24 * time.Hour)
		for _, p := range []string{"a-first.zip", filepath.Join("b-unpacked", "inside.txt"), "c-photo.jpg", "d-plain.txt", "e\x1b[2Jx"} {
			put(t, filepath.Join(home, "Downloads", p), "downloaded")
			if err := os.Chtimes(filepath.Join(home, "Downloads", p), old, old); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.Chtimes(filepath.Join(home, "Downloads", "b-unpacked"), old, old); err != nil {
			t.Fatal(err)
		}
		goldenFile(t, filepath.Join(home, "Downloads", "film.mov"))
		goldenFile(t, filepath.Join(home, "Movies", "clip.mov"))
	})
	for _, n := range []string{"a-first.zip", "b-unpacked"} {
		if exists(filepath.Join(home, "Downloads", n)) || !exists(filepath.Join(home, ".Trash", n)) {
			t.Errorf("%s was not moved to the Trash", n)
		}
	}
	for _, n := range []string{"c-photo.jpg", "d-plain.txt", "film.mov"} {
		if !exists(filepath.Join(home, "Downloads", n)) {
			t.Errorf("%s was moved", n)
		}
	}
}

// dupFiles makes the files of the duplicate streams: three copies of one file
// (one in Downloads), a file of the same size and other content, and a file
// that is unique.
func dupFiles(t *testing.T, home string) {
	t.Helper()
	filesSetup(t, 100*24*time.Hour)
	goldenFile(t, filepath.Join(home, "Documents", "a-copy.bin"))
	goldenFile(t, filepath.Join(home, "Movies", "b-copy.bin"))
	goldenFile(t, filepath.Join(home, "Pictures", "c-copy.bin"))
	other := filepath.Join(home, "Music", "other.bin")
	if err := os.MkdirAll(filepath.Dir(other), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(other, bytes.Repeat([]byte{7}, goldenBig), 0o644); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-400 * 24 * time.Hour)
	if err := os.Chtimes(other, old, old); err != nil {
		t.Fatal(err)
	}
}

// A scan with duplicates: each copy carries dup_group, and the suggested copy
// dup_keep. The group id changes with every scan, so it is written $GROUP[0].
func TestGoldenFilesDuplicatesScan(t *testing.T) {
	runGolden(t, "files/dupscan", func(home string) { dupFiles(t, home) })
}

// A plan with the selector: the other copies of the group, the copy named stays.
// A plan that names every copy is refused (last-copy) and nothing leaves the
// folders. The real run moves the two other copies to the Trash.
func TestGoldenFilesDuplicatesPlan(t *testing.T) {
	home := runGolden(t, "files/dupplan", func(home string) { dupFiles(t, home) })
	if !exists(filepath.Join(home, "Documents", "a-copy.bin")) {
		t.Error("the copy that stays was moved")
	}
	for _, p := range []string{filepath.Join("Movies", "b-copy.bin"), filepath.Join("Pictures", "c-copy.bin")} {
		if exists(filepath.Join(home, p)) {
			t.Errorf("%s was not moved to the Trash", p)
		}
	}
}

// The selector is checked: a group without keep, a keep without a group, an
// unknown group, a keep that is not in the group, and an unknown session.
func TestGoldenFilesDuplicatesErrors(t *testing.T) {
	runGolden(t, "files/duperrors", func(home string) { dupFiles(t, home) })
}

// sizesFiles makes the folder of the sizes stream: three files of different
// sizes, a hidden file, a package and a subfolder with one file, and one large
// old file that is an item, so that the nodes are seen to follow the items.
func sizesFiles(t *testing.T, home string) {
	t.Helper()
	filesSetup(t, 100*24*time.Hour)
	dir := filepath.Join(home, "Sizes")
	goldenFile(t, filepath.Join(dir, "film.mov"))
	for name, n := range map[string]int{
		"big.bin": 400_000, "mid.bin": 120_000, "small.bin": 30_000, ".hidden.bin": 60_000,
		filepath.Join("Thing.app", "Contents", "body.bin"): 200_000,
		filepath.Join("Sub", "inner.bin"):                  9_000,
	} {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, bytes.Repeat([]byte{3}, n), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// A scan with sizes streams the tree of its folder; one without does not; sizes
// is an option of the files module alone.
func TestGoldenFilesSizes(t *testing.T) {
	home := runGolden(t, "files/sizes", func(home string) { sizesFiles(t, home) })
	if !exists(filepath.Join(home, "Sizes", "Thing.app", "Contents", "body.bin")) || !exists(filepath.Join(home, "Sizes", ".hidden.bin")) {
		t.Error("the sizes walk changed the folder")
	}
}
