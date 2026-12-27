package progpath

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

// These tests work on a folder of their own and need no system root, so they
// run in a plain go test.

func tree(t *testing.T) string {
	t.Helper()
	d, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"a/b"} {
		if err := os.MkdirAll(filepath.Join(d, p), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(d, "a/file"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("a", filepath.Join(d, "link")); err != nil {
		t.Fatal(err)
	}
	return d
}

func TestLogicalForm(t *testing.T) {
	for in, want := range map[string]string{
		"/System/Volumes/Data/Library/x": "/Library/x",
		"/system/volumes/data/Library":   "/Library",
		"/System/Volumes/Data":           "/",
		"/System/Volumes/DataX/x":        "/System/Volumes/DataX/x",
		"/usr/bin":                       "/usr/bin",
	} {
		if got := LogicalForm(in); got != want {
			t.Errorf("%s: %s want %s", in, got, want)
		}
	}
}

func TestOpenFolderRefusesLinksAndBadPaths(t *testing.T) {
	d := tree(t)
	fd, err := OpenFolder(filepath.Join(d, "a"))
	if err != nil {
		t.Fatal(err)
	}
	unix.Close(fd)
	if _, err := OpenFolder(filepath.Join(d, "link")); !errors.Is(err, ErrLink) {
		t.Errorf("a link as the last component: %v", err)
	}
	if _, err := OpenFolder(filepath.Join(d, "link", "b")); err == nil {
		t.Error("a link in the middle of the path")
	}
	for _, p := range []string{"a/b", "", "/a\x00b"} {
		if _, err := OpenFolder(p); err == nil {
			t.Errorf("accepted %q", p)
		}
	}
	if _, err := OpenFolder(filepath.Join(d, "a", "file")); err == nil {
		t.Error("a file opened as a folder")
	}
}

func TestStatReadLinkAndChild(t *testing.T) {
	d := tree(t)
	fd, _ := OpenFolder(d)
	defer unix.Close(fd)
	st, err := StatEntry(fd, "a")
	if err != nil || KindOf(&st) != unix.S_IFDIR {
		t.Fatalf("%v %v", err, KindOf(&st))
	}
	if ls, _ := StatEntry(fd, "link"); KindOf(&ls) != unix.S_IFLNK {
		t.Error("a link is described by itself")
	}
	for _, n := range []string{"", ".", "..", "a/b", "a\x00"} {
		if _, err := StatEntry(fd, n); err == nil {
			t.Errorf("StatEntry accepted %q", n)
		}
		if _, err := ReadLink(fd, n); err == nil {
			t.Errorf("ReadLink accepted %q", n)
		}
		if _, err := OpenChildFolder(fd, n, st); err == nil {
			t.Errorf("OpenChildFolder accepted %q", n)
		}
	}
	if tgt, err := ReadLink(fd, "link"); err != nil || tgt != "a" {
		t.Errorf("%q %v", tgt, err)
	}
	if _, err := ReadLink(fd, "a"); err == nil {
		t.Error("ReadLink of a folder")
	}
	cfd, err := OpenChildFolder(fd, "a", st)
	if err != nil {
		t.Fatal(err)
	}
	unix.Close(cfd)
	// The folder that was opened must be the one that was described.
	other, _ := StatEntry(fd, "link")
	if _, err := OpenChildFolder(fd, "a", other); err == nil {
		t.Error("a folder that is not the one described was opened")
	}
	// A link is never opened as a child folder.
	if _, err := OpenChildFolder(fd, "link", st); err == nil {
		t.Error("a link was opened as a folder")
	}
	if got := PlainVolume("x", &st); got != uint64(uint32(st.Dev)) {
		t.Error("PlainVolume")
	}
}
