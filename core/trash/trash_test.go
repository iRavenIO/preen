//go:build preentest

package trash

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gitlab.com/koushamad/preen/core/paths"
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
	// A path that names nothing: the refusal must come from the missing
	// root, not from the path.
	if _, err := Default().Move("/preen-no-such-folder-for-test/item"); err == nil ||
		!strings.Contains(err.Error(), "no test root") {
		t.Fatalf("err = %v, want the no-test-root refusal", err)
	}
	if _, err := os.Stat(victim); err != nil {
		t.Error("item gone")
	}
}

// fakeSystem sets a fake system root beside the fake home and returns it.
func fakeSystem(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(paths.SetSystemRootForTest(dir))
	return dir
}

// An item in the fake system root goes to the fake home's Trash.
func TestMovesFromTheFakeSystemRootIntoTheFakeHomeTrash(t *testing.T) {
	home := fakeHome(t)
	sys := fakeSystem(t)
	src := filepath.Join(sys, "Applications", "Foo.app")
	write(t, filepath.Join(src, "Contents", "Info.plist"), "x")
	to, err := Default().Move(src)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(home, ".Trash", "Foo.app"); to != want {
		t.Errorf("trashedTo = %q, want %q", to, want)
	}
	if _, err := os.Lstat(src); err == nil {
		t.Error("item still in place")
	}
	if b, _ := os.ReadFile(filepath.Join(to, "Contents", "Info.plist")); string(b) != "x" {
		t.Error("content not moved")
	}
	// The fake system root has no Trash of its own.
	if _, err := os.Lstat(filepath.Join(sys, ".Trash")); err == nil {
		t.Error("a Trash was made in the fake system root")
	}
}

// With both roots set, a third folder is refused, a link out of the system
// root is refused, and so are the roots themselves.
func TestRefusesOutsideBothRoots(t *testing.T) {
	home := fakeHome(t)
	sys := fakeSystem(t)
	outside, _ := filepath.EvalSymlinks(t.TempDir())
	victim := filepath.Join(outside, "victim")
	write(t, victim, "keep")
	write(t, filepath.Join(sys, "Applications", "x"), "x")
	if err := os.Symlink(outside, filepath.Join(sys, "lnk")); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{victim, filepath.Join(sys, "lnk", "victim"), sys, home, "relative/x"} {
		if _, err := Default().Move(p); err == nil {
			t.Errorf("Move(%q) succeeded", p)
		}
	}
	if _, err := os.Stat(victim); err != nil {
		t.Error("outside item gone")
	}
	if _, err := os.Lstat(filepath.Join(home, ".Trash")); err == nil {
		t.Error("Trash created for refused items")
	}
}

// With no fake home nothing is moved, even from the fake system root.
func TestRefusesSystemRootItemsWithoutAFakeHome(t *testing.T) {
	dir, _ := filepath.EvalSymlinks(t.TempDir())
	restore := paths.SetRootForTest(dir)
	restore() // no home in effect again
	sys := fakeSystem(t)
	victim := filepath.Join(sys, "Applications", "Foo.app", "f")
	write(t, victim, "keep")
	if _, err := Default().Move(filepath.Join(sys, "Applications", "Foo.app")); err == nil {
		t.Fatal("moved an item with no fake home")
	}
	if _, err := os.Stat(victim); err != nil {
		t.Error("item gone")
	}
}

// With no fake system root, an item that would be in it is refused: only the
// fake home is accepted then.
func TestRefusesAFolderBesideTheHomeWhenNoSystemRootIsSet(t *testing.T) {
	fakeHome(t)
	other, _ := filepath.EvalSymlinks(t.TempDir())
	victim := filepath.Join(other, "Applications", "Foo.app", "f")
	write(t, victim, "keep")
	if paths.SystemRootSet() {
		t.Fatal("a system root is set")
	}
	if _, err := Default().Move(filepath.Join(other, "Applications", "Foo.app")); err == nil {
		t.Fatal("moved an item outside the fake home")
	}
	if _, err := os.Stat(victim); err != nil {
		t.Error("item gone")
	}
}
