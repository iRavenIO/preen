//go:build preentest

package progpath

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/paths"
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
	for l, target := range map[string]string{
		"usr/up":      "../usr/bin/tool",
		"usr/outside": "/Volumes/Ext/x",
		"usr/chain32": "bin/tool",
	} {
		if err := os.Symlink(target, filepath.Join(root, l)); err != nil {
			t.Fatal(err)
		}
	}
	// chain0 leads to the program over 33 links, chain1 over 32.
	for i := range 32 {
		if err := os.Symlink(fmt.Sprintf("chain%d", i+1), filepath.Join(root, fmt.Sprintf("usr/chain%d", i))); err != nil {
			t.Fatal(err)
		}
	}
	for name, c := range map[string]struct {
		path   string
		follow bool
		want   Found
	}{
		"link with dotdot":   {"/usr/up", true, FoundYes},
		"link to a mount":    {"/usr/outside", true, FoundElsewhere},
		"32 links":           {"/usr/chain1", true, FoundYes},
		"33 links":           {"/usr/chain0", true, FoundUnsure},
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
	world(t)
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

// Every step of the way is in the list, in order, with what it is: the callers
// trust a program only when they have looked at each.
func TestLookUpHopsNamesEveryStep(t *testing.T) {
	root := world(t)
	if err := os.MkdirAll(filepath.Join(root, "a/real"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, "b"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "a/real/tool"), []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	for l, target := range map[string]string{"a/rel": "real", "b/abs": "/a/rel/tool"} {
		if err := os.Symlink(target, filepath.Join(root, l)); err != nil {
			t.Fatal(err)
		}
	}
	// A mode of its own for each, so that none can stand for another.
	for p, mode := range map[string]os.FileMode{".": 0o711, "b": 0o750, "a": 0o751, "a/real": 0o715, "a/real/tool": 0o555} {
		if err := os.Chmod(filepath.Join(root, p), mode); err != nil {
			t.Fatal(err)
		}
	}
	type step struct {
		path, target string
		mode         uint32
	}
	_, got, hops, f := LookUpHops("/b/abs", PlainVolume)
	if f != FoundYes || got != "/a/real/tool" {
		t.Fatalf("%q %v", got, f)
	}
	var steps []step
	for _, h := range hops {
		s := step{path: h.Path, mode: h.Mode & 0o777}
		if h.Link {
			target, err := os.Readlink(filepath.Join(root, h.Path))
			if err != nil {
				t.Errorf("%s is called a link: %v", h.Path, err)
			}
			s.target, s.mode = target, 0
		}
		if h.Uid != uint32(os.Getuid()) {
			t.Errorf("%s belongs to %d", h.Path, h.Uid)
		}
		steps = append(steps, s)
	}
	want := []step{
		{"/", "", 0o711}, {"/b", "", 0o750}, {"/b/abs", "/a/rel/tool", 0},
		{"/a", "", 0o751}, {"/a/rel", "real", 0}, // an absolute link starts at the root, which is in the list already
		{"/a/real", "", 0o715}, {"/a/real/tool", "", 0o555},
	}
	if !slices.Equal(steps, want) {
		t.Errorf("got  %v\nwant %v", steps, want)
	}
}
