//go:build preentest

package progpath

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"

	"gitlab.com/koushamad/preen/core/paths"
)

func world(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	t.Cleanup(paths.SetRootForTest(t.TempDir()))
	t.Cleanup(paths.SetSystemRootForTest(root))
	for _, d := range []string{"Library", "usr/bin", "Volumes/Ext"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "usr/bin/tool"), []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	return root
}

func look(p string, follow bool) Found {
	_, f := LookUp(p, follow, PlainVolume)
	return f
}

func TestLookUp(t *testing.T) {
	root := world(t)
	if err := os.Symlink("tool", filepath.Join(root, "usr/bin/alias")); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		path   string
		follow bool
		want   Found
	}{
		"present":            {"/usr/bin/tool", false, FoundYes},
		"folder":             {"/usr/bin", false, FoundYes},
		"missing":            {"/usr/bin/gone", false, FoundNot},
		"missing folder":     {"/opt/none/x", false, FoundNot},
		"file as folder":     {"/usr/bin/tool/x", false, FoundNot},
		"link unfollowed":    {"/usr/bin/alias", false, FoundUnsure},
		"link followed":      {"/usr/bin/alias", true, FoundYes},
		"dotdot":             {"/usr/bin/../bin/tool", false, FoundUnsure},
		"relative":           {"usr/bin/tool", false, FoundUnsure},
		"mount folder":       {"/Volumes/Ext/x", false, FoundElsewhere},
		"data volume alias":  {"/System/Volumes/Data/usr/bin/tool", false, FoundYes},
		"data alias missing": {"/System/Volumes/Data/usr/bin/gone", false, FoundNot},
	} {
		if got := look(c.path, c.follow); got != c.want {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
}

// A path on a volume other than the system's own is never looked into.
func TestLookUpOtherVolume(t *testing.T) {
	root := world(t)
	_ = root
	other := func(role string, st *unix.Stat_t) uint64 {
		if role == "program" {
			return 999
		}
		return PlainVolume(role, st)
	}
	if _, f := LookUp("/usr/bin/tool", false, other); f != FoundElsewhere {
		t.Errorf("got %v", f)
	}
}

// With no system root set a test build fails closed: no absolute path is
// found, and nothing is looked at.
func TestLookUpFailsClosedWithoutARoot(t *testing.T) {
	for _, p := range []string{"/usr/bin/tool", "/", "/Library/x"} {
		if f := look(p, false); f != FoundUnsure {
			t.Errorf("%s: %v", p, f)
		}
	}
	if look("", false) != FoundUnsure {
		t.Error("empty path")
	}
}

// LookUpPath names what a link leads to, with the links read by handle.
func TestLookUpPathFollowsLinks(t *testing.T) {
	root := world(t)
	if err := os.MkdirAll(filepath.Join(root, "opt/real/bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "opt/real/bin/preen"), []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	for l, target := range map[string]string{"opt/bin": "real/bin", "opt/preen": "/opt/real/bin/preen", "opt/loop": "loop"} {
		if err := os.Symlink(target, filepath.Join(root, l)); err != nil {
			t.Fatal(err)
		}
	}
	for in, want := range map[string]string{
		"/opt/bin/preen": "/opt/real/bin/preen",
		"/opt/preen":     "/opt/real/bin/preen",
		"/usr/bin/tool":  "/usr/bin/tool",
		"/usr/bin":       "/usr/bin",
	} {
		_, p, f := LookUpPath(in, true, PlainVolume)
		if f != FoundYes || p != want {
			t.Errorf("%s: %q %v, want %q", in, p, f, want)
		}
	}
	if _, p, f := LookUpPath("/opt/preen", false, PlainVolume); f != FoundUnsure || p != "" {
		t.Errorf("unfollowed: %q %v", p, f)
	}
	if _, _, f := LookUpPath("/opt/loop", true, PlainVolume); f != FoundUnsure {
		t.Errorf("a loop: %v", f)
	}
}
