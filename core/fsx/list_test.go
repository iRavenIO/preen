package fsx

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestListTypesAndOrder(t *testing.T) {
	root := realDir(t)
	write(t, filepath.Join(root, "b-file"), 10)
	write(t, filepath.Join(root, "a-dir", "inner"), 1)
	write(t, filepath.Join(root, ".hidden"), 1)
	if err := os.Symlink("a-dir", filepath.Join(root, "c-link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("nowhere", filepath.Join(root, "d-dangling")); err != nil {
		t.Fatal(err)
	}
	if err := unix.Mkfifo(filepath.Join(root, "e-fifo"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := openRoot(t, root).List()
	if err != nil {
		t.Fatal(err)
	}
	want := []Entry{
		{".hidden", unix.S_IFREG}, {"a-dir", unix.S_IFDIR}, {"b-file", unix.S_IFREG},
		{"c-link", unix.S_IFLNK}, {"d-dangling", unix.S_IFLNK}, {"e-fifo", unix.S_IFMT},
	}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("entry %d: got %v, want %v", i, got[i], want[i])
		}
	}
}

func TestListEmptyAndManyEntries(t *testing.T) {
	root := realDir(t)
	if got, err := openRoot(t, root).List(); err != nil || len(got) != 0 {
		t.Errorf("empty: %v %v", got, err)
	}
	for i := 0; i < 3000; i++ {
		write(t, filepath.Join(root, fmt.Sprintf("file-with-a-fairly-long-name-%05d.txt", i)), 0)
	}
	if err := os.Mkdir(filepath.Join(root, "zzz-dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	got, err := openRoot(t, root).List()
	if err != nil || len(got) != 3001 {
		t.Fatalf("%d entries, %v", len(got), err)
	}
	if last := got[len(got)-1]; last.Name != "zzz-dir" || last.Type != unix.S_IFDIR {
		t.Errorf("last: %v", last)
	}
}

// A listing works through the handle at any depth, past the path limit.
func TestListAndOpenFileBeyondThePathLimit(t *testing.T) {
	root := realDir(t)
	d := openRoot(t, root)
	name := strings.Repeat("x", 200)
	cur := d
	for i := 0; i < 7; i++ {
		if err := unix.Mkdirat(cur.fd, name, 0o755); err != nil {
			t.Fatal(err)
		}
		next, err := cur.OpenDir(name)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { next.Close() })
		cur = next
	}
	fd, err := unix.Openat(cur.fd, "Info.plist", unix.O_CREAT|unix.O_WRONLY|unix.O_EXCL, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	unix.Write(fd, []byte("hello"))
	unix.Close(fd)
	got, err := cur.List()
	if err != nil || len(got) != 1 || got[0].Name != "Info.plist" || got[0].Type != unix.S_IFREG {
		t.Fatalf("%v %v", got, err)
	}
	f, err := cur.OpenFile("Info.plist")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if b, _ := io.ReadAll(f); string(b) != "hello" {
		t.Errorf("read %q", b)
	}
}

func TestOpenFile(t *testing.T) {
	root := realDir(t)
	write(t, filepath.Join(root, "plain"), 5)
	write(t, filepath.Join(root, "dir", "x"), 0)
	if err := os.Symlink("plain", filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	if err := unix.Mkfifo(filepath.Join(root, "fifo"), 0o600); err != nil {
		t.Fatal(err)
	}
	d := openRoot(t, root)
	f, err := d.OpenFile("plain")
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := io.ReadAll(f); len(b) != 5 {
		t.Errorf("read %d bytes", len(b))
	}
	f.Close()
	if _, err := d.OpenFile("link"); !errors.Is(err, ErrLink) {
		t.Errorf("link: %v", err)
	}
	if _, err := d.OpenFile("dir"); err == nil {
		t.Error("a folder was opened as a file")
	}
	done := make(chan error, 1)
	go func() { _, err := d.OpenFile("fifo"); done <- err }()
	select {
	case err := <-done:
		if err == nil {
			t.Error("a fifo was opened as a file")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("opening a fifo blocked")
	}
	for _, bad := range []string{"", ".", "..", "a/b", "plain/"} {
		if _, err := d.OpenFile(bad); !errors.Is(err, ErrName) {
			t.Errorf("%q: %v", bad, err)
		}
	}
	if _, err := d.OpenFile("missing"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("missing: %v", err)
	}
}
