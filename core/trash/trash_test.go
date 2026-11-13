//go:build cmmtest

package trash

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gitlab.com/koushamad/cmm/core/paths"
)

func fakeHome(t *testing.T) string {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(paths.SetRootForTest(home))
	return home
}

func write(t *testing.T, p, s string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestMovesInsideRoot(t *testing.T) {
	home := fakeHome(t)
	src := filepath.Join(home, "Library", "Caches", "x", "f.txt")
	write(t, src, "data")
	to, err := Default().Move(filepath.Join(home, "Library", "Caches", "x"))
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(home, ".Trash", "x"); to != want {
		t.Errorf("trashedTo = %q, want %q", to, want)
	}
	if _, err := os.Lstat(filepath.Dir(src)); err == nil {
		t.Error("item still in place")
	}
	if b, _ := os.ReadFile(filepath.Join(to, "f.txt")); string(b) != "data" {
		t.Error("content not moved")
	}
}

func TestUniqueNameOnCollision(t *testing.T) {
	home := fakeHome(t)
	write(t, filepath.Join(home, "a", "n"), "1")
	write(t, filepath.Join(home, "b", "n"), "2")
	m := Default()
	t1, err := m.Move(filepath.Join(home, "a", "n"))
	if err != nil {
		t.Fatal(err)
	}
	t2, err := m.Move(filepath.Join(home, "b", "n"))
	if err != nil {
		t.Fatal(err)
	}
	if t1 == t2 {
		t.Fatal("same destination twice")
	}
	if b, _ := os.ReadFile(t1); string(b) != "1" {
		t.Error("first item overwritten")
	}
	if b, _ := os.ReadFile(t2); string(b) != "2" {
		t.Error("second item wrong")
	}
}

func TestRefusesOutsideRoot(t *testing.T) {
	home := fakeHome(t)
	outside, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	victim := filepath.Join(outside, "victim.txt")
	write(t, victim, "keep")
	if _, err := Default().Move(victim); err == nil {
		t.Fatal("moved an item outside the root")
	}
	if _, err := os.Stat(victim); err != nil {
		t.Error("outside item gone")
	}
	if _, err := os.Lstat(filepath.Join(home, ".Trash")); err == nil {
		t.Error("Trash created for a refused item")
	}
}

func TestRefusesRootItselfAndRelativeAndTrash(t *testing.T) {
	home := fakeHome(t)
	write(t, filepath.Join(home, ".Trash", "t"), "x")
	for _, p := range []string{home, "relative/x", filepath.Join(home, ".Trash", "t"), filepath.Join(home, "x", "..", "y")} {
		if _, err := Default().Move(p); err == nil {
			t.Errorf("Move(%q) succeeded", p)
		}
	}
	if _, err := os.Stat(home); err != nil {
		t.Error("root gone")
	}
}

func TestRefusesLinkLeadingOutside(t *testing.T) {
	home := fakeHome(t)
	outside, _ := filepath.EvalSymlinks(t.TempDir())
	write(t, filepath.Join(outside, "v", "f"), "keep")
	if err := os.Symlink(outside, filepath.Join(home, "lnk")); err != nil {
		t.Fatal(err)
	}
	if _, err := Default().Move(filepath.Join(home, "lnk", "v")); err == nil {
		t.Fatal("moved an item reached through a link outside the root")
	}
	if _, err := os.Stat(filepath.Join(outside, "v", "f")); err != nil {
		t.Error("outside item gone")
	}
}

func TestLinkMovedAsLink(t *testing.T) {
	home := fakeHome(t)
	outside, _ := filepath.EvalSymlinks(t.TempDir())
	write(t, filepath.Join(outside, "f"), "keep")
	if err := os.Symlink(outside, filepath.Join(home, "lnk")); err != nil {
		t.Fatal(err)
	}
	to, err := Default().Move(filepath.Join(home, "lnk"))
	if err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Lstat(to); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Error("link was not moved as a link")
	}
	if _, err := os.Stat(filepath.Join(outside, "f")); err != nil {
		t.Error("target touched")
	}
}

func TestRefusesWithoutTestRoot(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	victim := filepath.Join(dir, "victim")
	write(t, victim, "keep")
	restore := paths.SetRootForTest(dir)
	restore() // no root in effect again
	if paths.TestRootSet() {
		t.Fatal("test root still set")
	}
	if _, err := Default().Move(victim); err == nil {
		t.Fatal("moved an item with no test root")
	}
	// A path that does not exist, in the folder the package falls back to
	// when no root is set. It names nothing real, and the refusal must come
	// from the missing root, not from the path.
	home, err := paths.Expand("~")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Default().Move(filepath.Join(home, "cmm-no-such-item-for-test")); err == nil ||
		!strings.Contains(err.Error(), "no test root") {
		t.Fatalf("err = %v, want the no-test-root refusal", err)
	}
	if _, err := os.Stat(victim); err != nil {
		t.Error("item gone")
	}
}
