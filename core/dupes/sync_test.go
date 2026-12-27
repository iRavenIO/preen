package dupes

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

// A clone changed through a shared memory map keeps its clone id until the
// change is written out. It must not be called equal to the other.
func TestRealCloneChangedByMapIsNotEqual(t *testing.T) {
	dir, d, dev := realDir(t)
	write(t, filepath.Join(dir, "a"), 1, 300<<10, -1)
	if err := unix.Clonefile(filepath.Join(dir, "a"), filepath.Join(dir, "b"), 0); err != nil {
		t.Skipf("clonefile: %v", err)
	}
	fd, err := unix.Open(filepath.Join(dir, "b"), unix.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(fd)
	m, err := unix.Mmap(fd, 0, 300<<10, unix.PROT_READ|unix.PROT_WRITE, unix.MAP_SHARED)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Munmap(m)
	m[150<<10] ^= 0xff
	res, err := Run(context.Background(), realCands(t, d), realOpts(dev))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Groups) != 0 {
		t.Fatalf("groups %v notes %+v", names(res), res.Notes)
	}
}

func TestRealResourceForkIsLeftOut(t *testing.T) {
	dir, d, dev := realDir(t)
	for _, n := range []string{"a", "b", "c"} {
		write(t, filepath.Join(dir, n), 1, 300<<10, -1)
	}
	if err := unix.Setxattr(filepath.Join(dir, "c"), "com.apple.ResourceFork", []byte("fork"), 0); err != nil {
		t.Skipf("setxattr: %v", err)
	}
	res, err := Run(context.Background(), realCands(t, d), realOpts(dev))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Groups) != 1 || len(res.Groups[0].Files) != 2 || res.Notes.ResourceFork != 1 {
		t.Fatalf("groups %v notes %+v", names(res), res.Notes)
	}
}

func TestAFailedSyncMeansTheCloneIsRead(t *testing.T) {
	fs := newFS(t)
	fs.add("a", 1, 300*kib, body{})
	fs.add("b", 2, 300*kib, body{})
	fs.setClone(7, "a", "b")
	for _, f := range fs.files {
		f.syncErr = errors.New("no sync")
	}
	res, err := Run(context.Background(), fs.cands("a", "b"), testOpts())
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Groups) != 1 || res.Notes.ClonesNotRead != 0 || res.Notes.BytesRead < 600*kib {
		t.Fatalf("groups %v notes %+v", names(res), res.Notes)
	}
}
