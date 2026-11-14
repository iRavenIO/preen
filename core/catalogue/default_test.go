//go:build preentest

package catalogue

import (
	"errors"
	"io/fs"
	"testing"
	"testing/fstest"

	"gitlab.com/koushamad/preen/core/paths"
)

func TestDefaultLoadsBuiltin(t *testing.T) {
	t.Cleanup(paths.SetRootForTest(t.TempDir()))
	c, err := Default()
	if err != nil {
		t.Fatal(err)
	}
	if n := len(c.Module("cleanup")); n != len(fixtures) {
		t.Errorf("got %d entries, want %d", n, len(fixtures))
	}
}

func TestDefaultOptionsRefuseBadCatalogues(t *testing.T) {
	t.Cleanup(paths.SetRootForTest(t.TempDir()))
	for _, p := range []string{
		"~/Library/Mail/*",
		"~/Library/Mail/V10",
		"~/Library/Mail*/*",
		"~/.ssh/*",
		"~/.config/gh/hosts.yml",
		"~/Library/Application Support/AddressBook/*",
		"~/Library/Application Support/preen/*",
		"~/Library/*",
		"~/Library/Caches",
		"~/Library/Logs",
		"~/.local/share",
		"~/Desktop/*/x",
		"~/Pictures/*/x",
		"~/Pictures/Photos Library.photoslibrary/x",
		"~/Pictures/Photos Library.photoslibrary",
	} {
		t.Run(p, func(t *testing.T) {
			_, err := loadDefault(one(map[string]string{"a.yaml": entry("cleanup.bad", p)}))
			if !errors.Is(err, ErrProtected) {
				t.Fatalf("err = %v, want ErrProtected", err)
			}
		})
	}
}

func TestDefaultOptionsAllowGoodPatterns(t *testing.T) {
	t.Cleanup(paths.SetRootForTest(t.TempDir()))
	for _, p := range []string{
		"~/Library/Caches/*",
		"~/Library/Caches/Google/Chrome",
		"~/Downloads/*.dmg",
		"~/.Trash/*",
		"~/Pictures/*.png",
		"~/Library/Application Support/MobileSync/Backup/*",
	} {
		if _, err := loadDefault(one(map[string]string{"a.yaml": entry("cleanup.ok", p)})); err != nil {
			t.Errorf("%s: %v", p, err)
		}
	}
}

func TestCheckParentReasons(t *testing.T) {
	t.Cleanup(paths.SetRootForTest(t.TempDir()))
	o := DefaultOptions()
	for p, ok := range map[string]bool{
		"~/Library/Caches":   true,  // root-equal
		"~/Library":          true,  // root-equal
		"~/Library/Mail":     false, // subtree-equal
		"~/Library/Mail/V10": false, // subtree-inside
		"~/.ssh":             false,
		"~/Library/Application Support/MobileSync/Backup": true,
	} {
		abs, err := o.Expand(p)
		if err != nil {
			t.Fatal(err)
		}
		if got := o.CheckParent(abs) == nil; got != ok {
			t.Errorf("CheckParent(%s) ok = %v, want %v", p, got, ok)
		}
	}
	abs, _ := o.Expand("~/Library/Caches")
	if o.CheckItem(abs) == nil {
		t.Error("CheckItem accepted ~/Library/Caches")
	}
}

func TestDefaultStaticCheckAgainstLists(t *testing.T) {
	// Every built-in pattern must pass the static check on its own; this also
	// catches a list change in paths that would invalidate an entry.
	c := builtin(t)
	subtree, root := paths.Protected()
	if err := checkAgainstLists(c.entries, subtree, root); err != nil {
		t.Fatal(err)
	}
}

// A command entry in a module that is not ready is checked against the
// protected paths like any other.
func TestDefaultChecksCommandEntriesOfNotReadyModules(t *testing.T) {
	t.Cleanup(paths.SetRootForTest(t.TempDir()))
	mk := func(p string) fs.FS {
		text := "- id: x.go\n  module: dev\n  group: g\n  title: T\n  paths: [\"" + p + "\"]\n  risk: safe\n  remove: command\n  tool: t\n  args: [\"clean\"]\n"
		return fstest.MapFS{
			"e.yaml":  &fstest.MapFile{Data: []byte(text)},
			descFile:  &fstest.MapFile{Data: []byte(devDesc)},
			toolsFile: &fstest.MapFile{Data: []byte(readFile(t, "good-tools.yaml"))},
		}
	}
	for _, p := range []string{"~/.ssh/*", "~/Library/Mail/x", "~/Library/*", "~/Pictures/*/x"} {
		if _, err := loadDefault(mk(p)); !errors.Is(err, ErrProtected) {
			t.Errorf("%s: err = %v, want ErrProtected", p, err)
		}
	}
	if _, err := loadDefault(mk("~/go/pkg/mod")); err != nil {
		t.Errorf("good path: %v", err)
	}
}

func TestDefaultBuiltinPartThreeModules(t *testing.T) {
	t.Cleanup(paths.SetRootForTest(t.TempDir()))
	c, err := Default()
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"developer", "virtual-machines", "ai-models"} {
		if c.ModuleReady(id) || len(c.Module(id)) == 0 {
			t.Errorf("%s: not ready is expected and entries must load (%d)", id, len(c.Module(id)))
		}
	}
}
