package sizes

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func TestRealTempTree(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	write := func(rel string, n int) {
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, make([]byte, n), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("a/one", 10000)
	write("a/b/two", 70000)
	write(".hidden/three", 1)
	write("four", 5000)
	if err := os.Symlink(filepath.Join(dir, "a"), filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(filepath.Join(dir, "four"), filepath.Join(dir, "a", "four-again")); err != nil {
		t.Fatal(err)
	}

	var st unix.Statfs_t
	if err := unix.Statfs(dir, &st); err != nil {
		t.Fatal(err)
	}
	block := int64(st.Bsize)

	r, err := Walk(context.Background(), NewSource(dir, nil), Options{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	checkSums(t, r, nil)
	root := r.Nodes[0]
	if root.Name != filepath.Base(dir) || root.Partial {
		t.Errorf("root %+v", root)
	}
	// Root, a, one, b, two, four-again, .hidden, three, four, link.
	if root.Entries != 10 {
		t.Errorf("entries %d, want 10", root.Entries)
	}
	if want := int64(10000 + 70000 + 1 + 5000); root.Logical < want {
		t.Errorf("logical %d, want at least %d", root.Logical, want)
	}
	for _, n := range r.Nodes {
		if n.Kind == KindFile && n.OnDisk%block != 0 {
			t.Errorf("%q: %d is not a multiple of %d", n.Name, n.OnDisk, block)
		}
	}
	// The link is a file of its own size; the hard link counts once.
	for _, n := range r.Nodes {
		if n.Name == "link" && (n.Kind != KindFile || n.Logical >= 10000) {
			t.Errorf("link %+v", n)
		}
	}
	four, again := int64(-1), int64(-1)
	for _, n := range r.Nodes {
		switch n.Name {
		case "four":
			four = n.OnDisk
		case "four-again":
			again = n.OnDisk
		}
	}
	if (four == 0) == (again == 0) || four+again == 0 {
		t.Errorf("hard link counted %d and %d", four, again)
	}
}

func TestRealRootLinkRefused(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "real"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "real"), filepath.Join(dir, "ln")); err != nil {
		t.Fatal(err)
	}
	if _, err := Walk(context.Background(), NewSource(filepath.Join(dir, "ln"), nil), Options{}, nil); err == nil {
		t.Fatal("a link as root was walked")
	}
}
