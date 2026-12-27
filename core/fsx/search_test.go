package fsx

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func skipRoot(t *testing.T) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root ignores folder modes")
	}
}

// searchTree makes a/b/c/file, with the folders a, b and c closed for reading and
// open for search.
func searchTree(t *testing.T) string {
	t.Helper()
	root := realDir(t)
	write(t, filepath.Join(root, "a", "b", "c", "file"), 5)
	for _, p := range []string{"a/b/c", "a/b", "a"} {
		if err := os.Chmod(filepath.Join(root, p), 0o100); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		for _, p := range []string{"a", "a/b", "a/b/c"} {
			os.Chmod(filepath.Join(root, p), 0o700)
		}
	})
	return root
}

func TestSearchWalkOpensFoldersThatRefuseReading(t *testing.T) {
	skipRoot(t)
	root := searchTree(t)
	// The read variants cannot go in: that is what the search variant is for.
	if _, err := OpenRoot(filepath.Join(root, "a")); err == nil {
		t.Fatal("a folder closed for reading opened for reading")
	}
	cur, err := OpenRootSearch(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a", "b", "c"} {
		next, err := cur.OpenDirSearch(name)
		cur.Close()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if id, err := next.Identity(); err != nil || id.Type != unix.S_IFDIR {
			t.Fatalf("%s: %+v %v", name, id, err)
		}
		cur = next
	}
	defer cur.Close()
	id, st, err := cur.Lstat("file")
	if err != nil || id.Type != unix.S_IFREG || st.Size != 5 {
		t.Fatalf("lstat: %+v %+v %v", id, st, err)
	}
	f, err := cur.OpenFile("file")
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	// The handle was not opened for reading: asking the descriptor to list
	// fails, whatever the type offers.
	dup, err := unix.Dup(cur.fd)
	if err != nil {
		t.Fatal(err)
	}
	lf := os.NewFile(uintptr(dup), "dup")
	defer lf.Close()
	if _, err := lf.Readdirnames(1); err == nil {
		t.Error("a search handle listed its folder")
	}
}

func TestSearchRefusesLinks(t *testing.T) {
	root := realDir(t)
	write(t, filepath.Join(root, "real", "x"), 1)
	if err := os.Symlink(filepath.Join(root, "real"), filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	// A link as the root, and a link in the middle of a root path.
	if _, err := OpenRootSearch(filepath.Join(root, "link")); !errors.Is(err, ErrLink) {
		t.Errorf("root link: %v", err)
	}
	if _, err := OpenRootSearch(root + "/link/.."); err == nil {
		t.Error("a path through a link opened")
	}
	if _, err := OpenRootSearch(root + "/link/"); err == nil {
		t.Error("a link with a slash opened")
	}
	// A link as a child.
	d, err := OpenRootSearch(root)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if _, err := d.OpenDirSearch("link"); !errors.Is(err, ErrLink) {
		t.Errorf("child link: %v", err)
	}
	// A real folder opens.
	if _, err := d.OpenDirSearch("real"); err != nil {
		t.Errorf("real folder: %v", err)
	}
	write(t, filepath.Join(root, "plain"), 1)
	if _, err := d.OpenDirSearch("plain"); err == nil || errors.Is(err, ErrLink) {
		t.Errorf("plain file as a folder: %v", err)
	}
	for _, bad := range []string{"", ".", "..", "a/b"} {
		if _, err := d.OpenDirSearch(bad); !errors.Is(err, ErrName) {
			t.Errorf("%q: %v", bad, err)
		}
	}
	if _, err := OpenRootSearch("relative"); !errors.Is(err, ErrName) {
		t.Errorf("relative: %v", err)
	}
	// A link to the file itself is refused by OpenFile.
	if err := os.Symlink(filepath.Join(root, "real", "x"), filepath.Join(root, "flink")); err != nil {
		t.Fatal(err)
	}
	if _, err := d.OpenFile("flink"); !errors.Is(err, ErrLink) {
		t.Errorf("file link: %v", err)
	}
}

func TestSearchCloseTwice(t *testing.T) {
	d, err := OpenRootSearch(realDir(t))
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	if err := d.Close(); err != nil {
		t.Errorf("second close: %v", err)
	}
	var nilDir *SearchDir
	if err := nilDir.Close(); err != nil {
		t.Errorf("nil close: %v", err)
	}
}
