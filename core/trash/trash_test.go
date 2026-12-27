//go:build preentest

package trash

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iRavenIO/preen/core/paths"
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
	write(t, filepath.Join(home, "y"), "keep")
	if err := os.Mkdir(filepath.Join(home, "x"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{home, filepath.Join(home, ".Trash", "t")} {
		if _, err := Default().Move(p); err == nil {
			t.Errorf("Move(%q) succeeded", p)
		}
	}
	// filepath.Join would clean the second path, so it is put together by hand.
	for _, p := range []string{"relative/x", home + "/x/../y"} {
		if _, err := Default().Move(p); err == nil || !strings.Contains(err.Error(), "not a clean absolute path") {
			t.Errorf("Move(%q) = %v", p, err)
		}
	}
	if _, err := os.Stat(filepath.Join(home, "y")); err != nil {
		t.Error("y moved")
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

// The stand-in recycler moves an item of the fake system root into the fake
// home's Trash and records that it was asked.
func TestRecycleSucceedsInsideTheFakeRoots(t *testing.T) {
	home := fakeHome(t)
	sys := fakeSystem(t)
	defer SetRecycleForTest(RecycleSucceed, "")()
	src := filepath.Join(sys, "Applications", "Foo.app")
	write(t, filepath.Join(src, "Contents", "Info.plist"), "x")
	to, err := DefaultRecycler().Recycle(src)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(home, ".Trash", "Foo.app"); to != want {
		t.Errorf("trashedTo = %q, want %q", to, want)
	}
	if _, err := os.Lstat(src); err == nil {
		t.Error("item still in place")
	}
	if got := RecycledForTest(); len(got) != 1 || got[0] != src {
		t.Errorf("asked = %v, want [%s]", got, src)
	}
}

// A failure and a timeout move nothing and say why; both are recorded.
func TestRecycleFailAndTimeoutMoveNothing(t *testing.T) {
	fakeHome(t)
	sys := fakeSystem(t)
	src := filepath.Join(sys, "Applications", "Foo.app")
	write(t, filepath.Join(src, "f"), "keep")

	restore := SetRecycleForTest(RecycleFail, "the dialog was cancelled")
	if _, err := DefaultRecycler().Recycle(src); err == nil || err.Error() != "the dialog was cancelled" {
		t.Errorf("err = %v, want the message", err)
	}
	restore()

	defer SetRecycleForTest(RecycleTimeout, "")()
	if _, err := DefaultRecycler().Recycle(src); !errors.Is(err, ErrRecycleTimeout) {
		t.Errorf("err = %v, want a timeout", err)
	}
	if _, err := os.Stat(filepath.Join(src, "f")); err != nil {
		t.Error("item moved")
	}
	if got := RecycledForTest(); len(got) != 1 {
		t.Errorf("asked = %v, want one", got)
	}
}

// The stand-in recycler has the root limits of the stand-in mover.
func TestRecycleRefusesWhatTheMoverRefuses(t *testing.T) {
	home := fakeHome(t)
	sys := fakeSystem(t)
	defer SetRecycleForTest(RecycleSucceed, "")()
	outside, _ := filepath.EvalSymlinks(t.TempDir())
	victim := filepath.Join(outside, "victim")
	write(t, victim, "keep")
	for _, p := range []string{victim, sys, home, "relative/x"} {
		if _, err := DefaultRecycler().Recycle(p); err == nil {
			t.Errorf("Recycle(%q) succeeded", p)
		}
	}
	// Those end at the bundle check. An app outside both roots reaches the
	// root rules of the mover.
	app := filepath.Join(outside, "Applications", "Foo.app")
	write(t, filepath.Join(app, "f"), "keep")
	if _, err := fakeMove(app); err == nil || !strings.Contains(err.Error(), "outside the test roots") {
		t.Errorf("fakeMove outside the roots = %v", err)
	}
	if _, err := os.Stat(victim); err != nil {
		t.Error("outside item gone")
	}
}

func TestRecycleRefusesWithoutTestRoot(t *testing.T) {
	dir, _ := filepath.EvalSymlinks(t.TempDir())
	victim := filepath.Join(dir, "Applications", "Foo.app", "f")
	write(t, victim, "keep")
	app := filepath.Dir(victim)
	restore := paths.SetRootForTest(dir)
	restore()
	defer SetRecycleForTest(RecycleSucceed, "")()
	if _, err := DefaultRecycler().Recycle(app); err == nil {
		t.Fatal("recycled an item with no test root")
	}
	if _, err := fakeMove(app); err == nil || !strings.Contains(err.Error(), "no test root") {
		t.Errorf("fakeMove with no test root = %v", err)
	}
	if _, err := os.Stat(victim); err != nil {
		t.Error("item gone")
	}
}

// Recycle takes an app bundle and nothing else: a path that does not pass
// paths.CheckBundle is refused, inside the fake roots too.
func TestRecycleRefusesWhatIsNotABundle(t *testing.T) {
	home := fakeHome(t)
	sys := fakeSystem(t)
	defer SetRecycleForTest(RecycleSucceed, "")()
	for name, p := range map[string]string{
		"a cache folder":       filepath.Join(home, "Library", "Caches", "x"),
		"a file in an app":     filepath.Join(sys, "Applications", "Foo.app", "Contents", "Info.plist"),
		"a folder in the apps": filepath.Join(sys, "Applications", "Folder"),
		"too deep":             filepath.Join(sys, "Applications", "A", "B", "Foo.app"),
	} {
		write(t, filepath.Join(p, "f"), "keep")
		if _, err := DefaultRecycler().Recycle(p); err == nil {
			t.Errorf("%s: recycled", name)
		}
		if _, err := os.Stat(filepath.Join(p, "f")); err != nil {
			t.Errorf("%s: moved", name)
		}
	}
}

// The stand-in can answer every way the system can: an error after the move,
// a late answer after the move, and an answer with no place.
func TestRecycleMovesThenReports(t *testing.T) {
	home := fakeHome(t)
	sys := fakeSystem(t)
	for _, c := range []struct {
		mode RecycleMode
		want error
		text string
	}{
		{RecycleMoveThenFail, nil, "it broke"},
		{RecycleMoveThenTimeout, ErrRecycleTimeout, ""},
		{RecycleMoveNoPlace, ErrRecycleNoPlace, ""},
	} {
		restore := SetRecycleForTest(c.mode, "it broke")
		src := filepath.Join(sys, "Applications", "Foo.app")
		write(t, filepath.Join(src, "Contents", "Info.plist"), "x")
		to, err := DefaultRecycler().Recycle(src)
		if err == nil || to != "" || (c.want != nil && !errors.Is(err, c.want)) || (c.text != "" && err.Error() != c.text) {
			t.Errorf("mode %d: %q, %v", c.mode, to, err)
		}
		if _, err := os.Lstat(src); err == nil {
			t.Errorf("mode %d: not moved", c.mode)
		}
		if _, err := os.Lstat(filepath.Join(home, ".Trash", "Foo.app")); err != nil {
			t.Errorf("mode %d: not in the Trash", c.mode)
		}
		os.RemoveAll(filepath.Join(home, ".Trash"))
		restore()
	}
}
