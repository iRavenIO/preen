package scan

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func folderWith(t *testing.T, files int) string {
	t.Helper()
	d, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for i := range files {
		if err := os.WriteFile(filepath.Join(d, fmt.Sprintf("f%d", i)), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return d
}

func TestFolderFilesUpToTheLimit(t *testing.T) {
	for n, short := range map[int]bool{0: false, 3: false, MaxFolderEntries: false, MaxFolderEntries + 1: true} {
		files, got := FolderFiles(context.Background(), folderWith(t, n))
		if len(files) != min(n, MaxFolderEntries) || got != short {
			t.Errorf("%d files: gave %d, short %v", n, len(files), got)
		}
	}
}

func TestFolderFilesFollowsNoLinkAndStopsAtTheDepth(t *testing.T) {
	outside, d := folderWith(t, 2), folderWith(t, 1)
	for name, target := range map[string]string{"file": filepath.Join(outside, "f0"), "dir": outside} {
		if err := os.Symlink(target, filepath.Join(d, name)); err != nil {
			t.Fatal(err)
		}
	}
	files, short := FolderFiles(context.Background(), d)
	if len(files) != 1 || files[0].Path != filepath.Join(d, "f0") || short {
		t.Errorf("files %v short %v", files, short)
	}
	if id, err := IdentityOf(files[0].Path); err != nil || id != files[0].ID {
		t.Errorf("identity %+v %v", id, err)
	}
	// The folder itself being a link, or gone, gives nothing.
	for _, p := range []string{filepath.Join(d, "dir"), filepath.Join(d, "gone")} {
		if files, short := FolderFiles(context.Background(), p); len(files) != 0 || short {
			t.Errorf("%s: %v %v", p, files, short)
		}
	}
	deep := d
	for range MaxDepth + 1 {
		deep = filepath.Join(deep, "d")
	}
	if err := os.MkdirAll(deep, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, short := FolderFiles(context.Background(), d); !short {
		t.Error("too deep and not short")
	}
}

func TestIdentityOfSaysWhatIsThere(t *testing.T) {
	d := folderWith(t, 1)
	if err := os.Symlink("f0", filepath.Join(d, "link")); err != nil {
		t.Fatal(err)
	}
	for p, want := range map[string]error{"gone": ErrGone, "f0/under": ErrGone, "gone/under": ErrGone, "link": ErrNotFile, ".": ErrFolder} {
		if _, err := IdentityOf(filepath.Join(d, p)); !errors.Is(err, want) {
			t.Errorf("%s: %v", p, err)
		}
	}
}

func TestQuarantineFoldersAreNoPlaces(t *testing.T) {
	mine := QuarantineDir("/Users/a")
	for p, want := range map[string]bool{
		mine: false, mine + "/1/x": false, QuarantineDir("/Users/b") + "/x": false,
		RootQuarantineDir: false, RootQuarantineDir + "/x": false,
		mine + "2/x": true, RootQuarantineDir + "2": true,
		"/Users/a/Downloads/Quarantine/x":                                   true,
		"/Users/a/Library/Application Support/Quarantine/x":                 true,
		"/Users/a/Library/Application Support/Preen/other/x":                true,
		"/Users/a/Downloads/Library/Application Support/Preen/Quarantine/x": true,
	} {
		if got := InPlace(p); got != want {
			t.Errorf("InPlace(%q) = %v", p, got)
		}
	}
}

func TestFullScanLeavesTheQuarantinesOut(t *testing.T) {
	x := newFx(t)
	bad := macho("kept away")
	out := []string{QuarantineDir(testHome) + "/1/bad", RootQuarantineDir + "/1/bad"}
	in := []string{QuarantineDir(testHome) + "2/bad", RootQuarantineDir + "2/bad", testHome + "/Downloads/Quarantine/bad"}
	for _, p := range append(append([]string{}, out...), in...) {
		x.put(p, bad, 0o755)
	}
	r := x.scan(x.opts(hashRule("1", string(bad))))
	for _, p := range out {
		if find(r, p) != nil {
			t.Errorf("found in the quarantine: %s", p)
		}
	}
	for _, p := range in {
		if find(r, p) == nil {
			t.Errorf("not found: %s", p)
		}
	}
}

// bundleWith makes root/Some.APP with n plain entries and one program.
func bundleWith(t *testing.T, root string, n int) string {
	t.Helper()
	macos := filepath.Join(root, "Some.APP", "Contents", "MacOS")
	if err := os.MkdirAll(macos, 0o755); err != nil {
		t.Fatal(err)
	}
	// Contents and MacOS are two entries, the program is the third.
	for i := range n - 3 {
		if err := os.WriteFile(filepath.Join(macos, fmt.Sprintf("r%d", i)), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(macos, "run"), []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	return macos
}

// Everything in the first MaxFolderEntries, and of the rest the programs.
func TestFolderFilesOfAnAppBundleHoldItsPrograms(t *testing.T) {
	for n, cut := range map[int]bool{1500: false, MaxBundleEntries: false, MaxBundleEntries + 1: true} {
		root := folderWith(t, 0)
		macos := bundleWith(t, root, n)
		// The bundle, a folder inside it, and a folder that holds it.
		for _, at := range []string{filepath.Join(root, "Some.APP"), macos, root} {
			if at == macos && cut {
				continue
			}
			files, short := FolderFiles(context.Background(), at)
			// Entries come in no promised order: over the limit the program may be missed.
			has := slices.ContainsFunc(files, func(f FileAt) bool { return f.Path == filepath.Join(macos, "run") })
			if short != cut || !cut && !has || len(files) > MaxFolderEntries+1 {
				t.Errorf("%d entries at %s: %d files, short %v", n, filepath.Base(at), len(files), short)
			}
		}
	}
}
