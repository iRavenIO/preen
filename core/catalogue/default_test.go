//go:build preentest

package catalogue

import (
	"errors"
	"testing"

	"gitlab.com/koushamad/preen/core/paths"
)

func TestDefaultLoadsBuiltin(t *testing.T) {
	t.Cleanup(paths.SetRootForTest(t.TempDir()))
	c, err := Default()
	if err != nil {
		t.Fatal(err)
	}
	if n := len(c.Entries()); n != len(fixtures) {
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
