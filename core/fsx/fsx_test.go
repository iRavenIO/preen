package fsx

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// realDir returns a temporary folder with links in its own path resolved.
func realDir(t *testing.T) string {
	t.Helper()
	d, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func write(t *testing.T, path string, n int) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, make([]byte, n), 0o644); err != nil {
		t.Fatal(err)
	}
}

func openRoot(t *testing.T, p string) *Dir {
	t.Helper()
	d, err := OpenRoot(p)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	return d
}

// both runs Measure with each walker, requires equal answers and returns one.
func both(t *testing.T, d *Dir, name string, refuse func(string) bool) Usage {
	t.Helper()
	a, errA := d.measure(context.Background(), name, refuse, true)
	b, errB := d.measure(context.Background(), name, refuse, false)
	if errA != nil || errB != nil {
		t.Fatalf("measure: bulk %v, plain %v", errA, errB)
	}
	if !reflect.DeepEqual(a, b) {
		t.Fatalf("walkers differ:\nbulk  %+v\nplain %+v", a, b)
	}
	return a
}

func TestSparseFileOnDiskBelowNominal(t *testing.T) {
	root := realDir(t)
	p := filepath.Join(root, "item", "sparse.img")
	write(t, p, 0)
	const size = 1 << 30
	if err := os.Truncate(p, size); err != nil {
		t.Fatal(err)
	}
	u := both(t, openRoot(t, root), "item", nil)
	if u.Nominal != size {
		t.Errorf("Nominal = %d, want %d", u.Nominal, size)
	}
	if u.OnDisk >= size/100 {
		t.Errorf("OnDisk = %d, want far below nominal", u.OnDisk)
	}
	if u.Partial {
		t.Error("Partial set")
	}
}

func TestFileSizes(t *testing.T) {
	root := realDir(t)
	write(t, filepath.Join(root, "item", "a"), 10000)
	write(t, filepath.Join(root, "item", "sub", "b"), 5000)
	u := both(t, openRoot(t, root), "item", nil)
	if u.Nominal != 15000 {
		t.Errorf("Nominal = %d, want 15000", u.Nominal)
	}
	if u.OnDisk < 15000 || u.OnDisk > 15000+3*65536 {
		t.Errorf("OnDisk = %d", u.OnDisk)
	}
	if u.Entries != 4 { // item, a, sub, b
		t.Errorf("Entries = %d, want 4", u.Entries)
	}
	if u.Newest.IsZero() {
		t.Error("Newest is zero")
	}
}

func TestHardLinksInsideCountOnce(t *testing.T) {
	root := realDir(t)
	write(t, filepath.Join(root, "item", "a"), 40000)
	if err := os.Link(filepath.Join(root, "item", "a"), filepath.Join(root, "item", "b")); err != nil {
		t.Fatal(err)
	}
	two := both(t, openRoot(t, root), "item", nil)

	solo := realDir(t)
	write(t, filepath.Join(solo, "item", "a"), 40000)
	one := both(t, openRoot(t, solo), "item", nil)
	if two.OnDisk != one.OnDisk || two.Nominal != one.Nominal {
		t.Errorf("two links: on disk %d nominal %d, one file: on disk %d nominal %d",
			two.OnDisk, two.Nominal, one.OnDisk, one.Nominal)
	}
	if one.OnDisk == 0 {
		t.Error("a plain file counts 0 on disk")
	}
	if two.Entries != 3 {
		t.Errorf("Entries = %d, want 3", two.Entries)
	}
}

func TestHardLinkWithOutsideLinkCountsZeroOnDisk(t *testing.T) {
	root := realDir(t)
	write(t, filepath.Join(root, "item", "a"), 40000)
	if err := os.Link(filepath.Join(root, "item", "a"), filepath.Join(root, "outside")); err != nil {
		t.Fatal(err)
	}
	u := both(t, openRoot(t, root), "item", nil)
	if u.OnDisk != 0 {
		t.Errorf("OnDisk = %d, want 0", u.OnDisk)
	}
	if u.Nominal != 40000 {
		t.Errorf("Nominal = %d, want 40000", u.Nominal)
	}
}

func TestHardLinkedFileAsItem(t *testing.T) {
	root := realDir(t)
	write(t, filepath.Join(root, "a"), 40000)
	if err := os.Link(filepath.Join(root, "a"), filepath.Join(root, "b")); err != nil {
		t.Fatal(err)
	}
	u := both(t, openRoot(t, root), "a", nil)
	if u.OnDisk != 0 || u.Nominal != 40000 {
		t.Errorf("got on disk %d nominal %d, want 0 and 40000", u.OnDisk, u.Nominal)
	}
}

func TestUnreadableSubfolderIsPartial(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads everything")
	}
	root := realDir(t)
	write(t, filepath.Join(root, "item", "ok", "f"), 3000)
	write(t, filepath.Join(root, "item", "locked", "g"), 9000)
	locked := filepath.Join(root, "item", "locked")
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(locked, 0o755) })
	u := both(t, openRoot(t, root), "item", nil)
	if !u.Partial {
		t.Error("Partial not set")
	}
	if u.Nominal != 3000 {
		t.Errorf("Nominal = %d, want 3000 (the readable part)", u.Nominal)
	}
}

func TestLinkInsideCountsAsLink(t *testing.T) {
	root := realDir(t)
	big := filepath.Join(root, "elsewhere")
	write(t, filepath.Join(big, "huge"), 500000)
	write(t, filepath.Join(root, "item", "f"), 1000)
	if err := os.Symlink(big, filepath.Join(root, "item", "dirlink")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(big, "huge"), filepath.Join(root, "item", "filelink")); err != nil {
		t.Fatal(err)
	}
	u := both(t, openRoot(t, root), "item", nil)
	if u.Nominal >= 100000 {
		t.Errorf("Nominal = %d: a link target was measured", u.Nominal)
	}
	if u.Entries != 4 {
		t.Errorf("Entries = %d, want 4", u.Entries)
	}
}

func TestItemThatIsALink(t *testing.T) {
	root := realDir(t)
	write(t, filepath.Join(root, "target", "huge"), 500000)
	if err := os.Symlink(filepath.Join(root, "target"), filepath.Join(root, "ln")); err != nil {
		t.Fatal(err)
	}
	u := both(t, openRoot(t, root), "ln", nil)
	if u.Nominal >= 4096 || u.OnDisk >= 4096 {
		t.Errorf("link measured as %+v, want a tiny size", u)
	}
	if u.Entries != 1 {
		t.Errorf("Entries = %d", u.Entries)
	}
}

func TestOtherDeviceIsSkipped(t *testing.T) {
	d := openRoot(t, "/")
	u, err := d.Measure(context.Background(), "dev", nil)
	if err != nil {
		t.Fatal(err)
	}
	if u != (Usage{}) {
		t.Errorf("a folder on another device was measured: %+v", u)
	}
}

func TestCancelledContext(t *testing.T) {
	root := realDir(t)
	write(t, filepath.Join(root, "item", "a"), 1)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := openRoot(t, root).Measure(ctx, "item", nil)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", err)
	}
}

func TestCancelDuringWalk(t *testing.T) {
	root := realDir(t)
	for i := 0; i < 50; i++ {
		write(t, filepath.Join(root, "item", string(rune('a'+i%26)), string(rune('A'+i/26)), "f"), 1)
	}
	d := openRoot(t, root)
	for _, bulk := range []bool{true, false} {
		ctx, cancel := context.WithCancel(context.Background())
		n := 0
		refuse := func(string) bool {
			n++
			if n == 10 {
				cancel()
			}
			return false
		}
		_, err := d.measure(ctx, "item", refuse, bulk)
		cancel()
		if !errors.Is(err, context.Canceled) {
			t.Errorf("bulk=%v: err = %v, want context.Canceled", bulk, err)
		}
	}
}

func TestRefuseStopsTheWalk(t *testing.T) {
	root := realDir(t)
	write(t, filepath.Join(root, "item", "a", "b", "c", "X.photoslibrary", "f"), 100)
	write(t, filepath.Join(root, "item", "other", "g"), 100)
	refuse := func(n string) bool { return n == "X.photoslibrary" }
	d := openRoot(t, root)
	for _, bulk := range []bool{true, false} {
		u, err := d.measure(context.Background(), "item", refuse, bulk)
		if err != nil {
			t.Fatal(err)
		}
		if !u.Refused {
			t.Errorf("bulk=%v: Refused not set", bulk)
		}
	}
	u, err := d.Measure(context.Background(), "item", func(n string) bool { return n == "item" })
	if err != nil || !u.Refused {
		t.Errorf("item's own name: %+v, %v", u, err)
	}
}

func TestWalkersAgreeOnMixedTree(t *testing.T) {
	root := realDir(t)
	item := filepath.Join(root, "item")
	write(t, filepath.Join(item, "plain"), 12345)
	write(t, filepath.Join(item, "empty"), 0)
	write(t, filepath.Join(item, ".hidden", "x"), 7)
	write(t, filepath.Join(item, "deep", "1", "2", "3", "4", "leaf"), 99999)
	write(t, filepath.Join(item, "naïve ünï", "ファイル"), 4321)
	write(t, filepath.Join(item, "sp ace", "tab\tname"), 10)
	sp := filepath.Join(item, "sparse")
	write(t, sp, 0)
	os.Truncate(sp, 50<<20)
	os.Link(filepath.Join(item, "plain"), filepath.Join(item, "deep", "plain2"))
	os.Link(filepath.Join(item, "deep", "1", "2", "3", "4", "leaf"), filepath.Join(root, "outside"))
	os.Symlink("plain", filepath.Join(item, "rel"))
	os.Symlink("/nonexistent/target", filepath.Join(item, "dangling"))
	os.Symlink(root, filepath.Join(item, "up"))
	os.Mkdir(filepath.Join(item, "emptydir"), 0o755)
	if err := unix.Mkfifo(filepath.Join(item, "fifo"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := time.Date(2020, 1, 2, 3, 4, 5, 6000, time.UTC)
	if err := os.Chtimes(filepath.Join(item, "plain"), old, old); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 700; i++ { // more than one batch
		write(t, filepath.Join(item, "many", string(rune('a'+i%26))+"_"+strconv.Itoa(i)), i)
	}
	u := both(t, openRoot(t, root), "item", nil)
	if u.Partial || u.Refused {
		t.Errorf("unexpected flags: %+v", u)
	}
	if u.Entries < 700 {
		t.Errorf("Entries = %d", u.Entries)
	}
	if u.OnDisk <= 0 || u.Nominal <= 50<<20 {
		t.Errorf("sizes look wrong: %+v", u)
	}
}

func TestNewestIsNewestModification(t *testing.T) {
	root := realDir(t)
	write(t, filepath.Join(root, "item", "old"), 1)
	write(t, filepath.Join(root, "item", "sub", "new"), 1)
	older := time.Date(2001, 2, 3, 4, 5, 6, 0, time.UTC)
	newer := time.Date(2030, 2, 3, 4, 5, 6, 0, time.UTC)
	os.Chtimes(filepath.Join(root, "item", "old"), older, older)
	os.Chtimes(filepath.Join(root, "item", "sub", "new"), newer, newer)
	// Folders last, so their own times do not mask the files.
	os.Chtimes(filepath.Join(root, "item", "sub"), older, older)
	os.Chtimes(filepath.Join(root, "item"), older, older)
	u := both(t, openRoot(t, root), "item", nil)
	if !u.Newest.Equal(newer) {
		t.Errorf("Newest = %v, want %v", u.Newest, newer)
	}
	f := both(t, openRoot(t, filepath.Join(root, "item")), "old", nil)
	if !f.Newest.Equal(older) {
		t.Errorf("file Newest = %v, want %v", f.Newest, older)
	}
}

func TestOpenRootRefusesLinks(t *testing.T) {
	root := realDir(t)
	write(t, filepath.Join(root, "real", "sub", "f"), 1)
	os.Symlink(filepath.Join(root, "real"), filepath.Join(root, "ln"))
	for _, p := range []string{filepath.Join(root, "ln"), filepath.Join(root, "ln", "sub")} {
		if _, err := OpenRoot(p); !errors.Is(err, ErrLink) {
			t.Errorf("OpenRoot(%s) = %v, want ErrLink", p, err)
		}
	}
	if _, err := OpenRoot(filepath.Join(root, "missing")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("missing: %v", err)
	}
	if _, err := OpenRoot("relative/path"); err == nil {
		t.Error("relative path accepted")
	}
	if _, err := OpenRoot(filepath.Join(root, "real", "sub", "f")); err == nil || errors.Is(err, ErrLink) {
		t.Errorf("a file: %v", err)
	}
	d, err := OpenRoot(filepath.Join(root, "real", "sub"))
	if err != nil {
		t.Fatal(err)
	}
	d.Close()
}

func TestOpenDirRefusesLinksAndBadNames(t *testing.T) {
	root := realDir(t)
	write(t, filepath.Join(root, "real", "f"), 1)
	os.Symlink(filepath.Join(root, "real"), filepath.Join(root, "ln"))
	d := openRoot(t, root)
	if _, err := d.OpenDir("ln"); !errors.Is(err, ErrLink) {
		t.Errorf("link: %v", err)
	}
	for _, n := range []string{"", ".", "..", "a/b", "a\x00b"} {
		if _, err := d.OpenDir(n); !errors.Is(err, ErrName) {
			t.Errorf("OpenDir(%q) = %v, want ErrName", n, err)
		}
		if _, _, err := d.Lstat(n); !errors.Is(err, ErrName) {
			t.Errorf("Lstat(%q) = %v, want ErrName", n, err)
		}
		if _, err := d.Measure(context.Background(), n, nil); !errors.Is(err, ErrName) {
			t.Errorf("Measure(%q) = %v, want ErrName", n, err)
		}
	}
	sub, err := d.OpenDir("real")
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Close()
	if _, err := d.OpenDir("missing"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("missing: %v", err)
	}
}

func TestLstatIdentityNamesAndPath(t *testing.T) {
	root := realDir(t)
	write(t, filepath.Join(root, "b"), 1)
	write(t, filepath.Join(root, "a", "f"), 1)
	os.Symlink("a", filepath.Join(root, "ln"))
	d := openRoot(t, root)

	names, err := d.Names()
	if err != nil || !reflect.DeepEqual(names, []string{"a", "b", "ln"}) {
		t.Errorf("Names = %v, %v", names, err)
	}
	names2, _ := d.Names()
	if !reflect.DeepEqual(names, names2) {
		t.Errorf("second listing differs: %v", names2)
	}

	id, st, err := d.Lstat("ln")
	if err != nil {
		t.Fatal(err)
	}
	if id.Type != unix.S_IFLNK {
		t.Errorf("link type = %#x", id.Type)
	}
	if st.Ino != id.Ino {
		t.Error("inode differs from stat")
	}
	if id.Birth.IsZero() {
		t.Error("birth time is zero")
	}
	idA, _, _ := d.Lstat("a")
	sub, err := d.OpenDir("a")
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Close()
	got, err := sub.Identity()
	if err != nil || got != idA {
		t.Errorf("handle identity %+v, lstat %+v, err %v", got, idA, err)
	}
	p, err := sub.Path()
	if err != nil || p != filepath.Join(root, "a") {
		t.Errorf("Path = %q, %v", p, err)
	}
}

func TestCloseTwiceAndUseAfterClose(t *testing.T) {
	root := realDir(t)
	d, err := OpenRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	if err := d.Close(); err != nil {
		t.Errorf("second Close: %v", err)
	}
	if _, err := d.Names(); err == nil {
		t.Error("Names on a closed handle succeeded")
	}
}

func TestParseRecordRejectsBadInput(t *testing.T) {
	for _, b := range [][]byte{nil, {1, 2}, make([]byte, 30), {255, 255, 255, 255, 0, 0, 0, 0}} {
		if _, _, ok := parseRecord(b); ok {
			t.Errorf("accepted %v", b)
		}
	}
	// A record cut short at every length must never panic or be trusted.
	root := realDir(t)
	write(t, filepath.Join(root, "item", "f"), 10)
	d := openRoot(t, root)
	fd, err := d.reopen()
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(fd)
	buf := make([]byte, 4096)
	n, err := bulkCall(fd, buf)
	if err != nil || n == 0 {
		t.Fatalf("bulkCall: %d, %v", n, err)
	}
	_, length, ok := parseRecord(buf)
	if !ok {
		t.Fatal("real record not parsed")
	}
	for cut := 0; cut < length; cut++ {
		if _, _, ok := parseRecord(buf[:cut]); ok {
			t.Errorf("accepted a record cut to %d of %d bytes", cut, length)
		}
	}
}

func TestBulkRecordMatchesStat(t *testing.T) {
	root := realDir(t)
	p := filepath.Join(root, "f")
	write(t, p, 9000)
	old := time.Date(2022, 5, 6, 7, 8, 9, 123456000, time.UTC)
	os.Chtimes(p, old, old)
	d := openRoot(t, root)
	fd, err := d.reopen()
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(fd)
	buf := make([]byte, 8192)
	if n, err := bulkCall(fd, buf); err != nil || n != 1 {
		t.Fatalf("bulkCall: %d, %v", n, err)
	}
	r, _, ok := parseRecord(buf)
	if !ok || r.errno != 0 {
		t.Fatalf("parse: %+v ok=%v", r, ok)
	}
	var st unix.Stat_t
	if err := unix.Stat(p, &st); err != nil {
		t.Fatal(err)
	}
	want := infoFromStat("f", &st)
	if !r.haveFile || !r.mtime.Equal(want.mtime) || r.info.name != "f" || r.dev != want.dev ||
		r.ino != want.ino || r.mode != want.mode || r.nlink != want.nlink || r.alloc != want.alloc || r.size != want.size {
		t.Errorf("bulk %+v\nstat %+v", r.info, want)
	}
}
