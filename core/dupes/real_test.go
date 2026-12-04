package dupes

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
	"unsafe"

	"golang.org/x/sys/unix"

	"gitlab.com/koushamad/preen/core/fsx"
)

// realDir makes a folder under t.TempDir, never the real home.
func realDir(t *testing.T) (string, *fsx.Dir, uint64) {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	d, err := fsx.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	id, err := d.Identity()
	if err != nil {
		t.Fatal(err)
	}
	return dir, d, id.Dev
}

func write(t *testing.T, path string, seed byte, size int, flip int) {
	t.Helper()
	b := make([]byte, size)
	for i := range b {
		b[i] = byte(i*7) + seed
	}
	if flip >= 0 {
		b[flip] ^= 0xff
	}
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
}

func realCands(t *testing.T, d *fsx.Dir) []Candidate {
	t.Helper()
	ds, err := d.ListDetail()
	if err != nil {
		t.Fatal(err)
	}
	var out []Candidate
	for _, e := range ds {
		c := FromDetail(NewFolder(d), e)
		c.Tag = e.Name
		out = append(out, c)
	}
	return out
}

func realOpts(dev uint64) Options {
	o := testOpts()
	o.RootDev = dev
	o.Policies = nil // the real process policies
	o.MinSize = 100 * 1024
	return o
}

func TestRealFilesEndToEnd(t *testing.T) {
	dir, d, dev := realDir(t)
	write(t, filepath.Join(dir, "a"), 1, 300<<10, -1)
	write(t, filepath.Join(dir, "b"), 1, 300<<10, -1)
	write(t, filepath.Join(dir, "c"), 1, 300<<10, 150<<10) // middle differs
	write(t, filepath.Join(dir, "d"), 2, 300<<10, -1)
	write(t, filepath.Join(dir, "small"), 1, 1000, -1)
	write(t, filepath.Join(dir, "small2"), 1, 1000, -1)
	if err := os.Link(filepath.Join(dir, "a"), filepath.Join(dir, "a-hard")); err != nil {
		t.Fatal(err)
	}
	res, err := Run(context.Background(), realCands(t, d), realOpts(dev))
	if err != nil {
		t.Fatal(err)
	}
	if got := names(res); !reflect.DeepEqual(got, []string{"a,b,"}) && !reflect.DeepEqual(got, []string{"a-hard,b,"}) {
		t.Fatalf("groups = %v", got)
	}
	if res.Notes.HardLinks != 1 || res.Notes.TooSmall != 2 {
		t.Fatalf("notes %+v", res.Notes)
	}
}

// The closing fstat catches a file touched between the scan and the read.
func TestRealFileEditedSinceScan(t *testing.T) {
	dir, d, dev := realDir(t)
	write(t, filepath.Join(dir, "a"), 1, 300<<10, -1)
	write(t, filepath.Join(dir, "b"), 1, 300<<10, -1)
	cs := realCands(t, d)
	write(t, filepath.Join(dir, "b"), 1, 300<<10, 5) // same size, changed bytes
	res, err := Run(context.Background(), cs, realOpts(dev))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Groups) != 0 || res.Notes.Changed != 1 {
		t.Fatalf("groups %v notes %+v", names(res), res.Notes)
	}
}

// Reading rule: no link is followed, whatever the check that follows. A file
// swapped for a link is dropped and the target is not read.
func TestRealLinkSwapIsRefused(t *testing.T) {
	dir, d, dev := realDir(t)
	write(t, filepath.Join(dir, "a"), 1, 300<<10, -1)
	write(t, filepath.Join(dir, "b"), 1, 300<<10, -1)
	cs := realCands(t, d)
	if err := os.Remove(filepath.Join(dir, "b")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "a"), filepath.Join(dir, "b")); err != nil {
		t.Fatal(err)
	}
	res, err := Run(context.Background(), cs, realOpts(dev))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Groups) != 0 || res.Notes.Changed != 1 {
		t.Fatalf("groups %v notes %+v", names(res), res.Notes)
	}
}

// The folder wrapper refuses a link by itself: this isolates O_NOFOLLOW from
// the identity check above.
func TestFolderOpenRefusesLinksAndNonRegular(t *testing.T) {
	dir, d, _ := realDir(t)
	write(t, filepath.Join(dir, "a"), 1, 2000, -1)
	if err := os.Symlink(filepath.Join(dir, "a"), filepath.Join(dir, "ln")); err != nil {
		t.Fatal(err)
	}
	if err := unix.Mkfifo(filepath.Join(dir, "fifo"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	f := NewFolder(d)
	if h, err := f.OpenFile("ln"); err == nil || !errors.Is(err, fsx.ErrLink) {
		if h != nil {
			h.Close()
		}
		t.Fatalf("link: err = %v", err)
	}
	for _, n := range []string{"fifo", "sub", "../a", "a/b", ""} {
		if h, err := f.OpenFile(n); err == nil {
			h.Close()
			t.Fatalf("%q opened", n)
		}
	}
	h, err := f.OpenFile("a")
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	st, err := h.Stat()
	if err != nil || st.Type != unix.S_IFREG || st.Size != 2000 || st.Dataless() {
		t.Fatalf("stat %+v err %v", st, err)
	}
	if err := h.NoCache(); err != nil {
		t.Fatalf("F_NOCACHE: %v", err)
	}
	p := make([]byte, 2000)
	if n, err := readFullAt(h, p, 0); err != nil || n != 2000 || !bytes.Equal(p[:4], []byte{0 + 1, 7 + 1, 14 + 1, 21 + 1}) {
		t.Fatalf("read %d %v", n, err)
	}
}

// A file replaced by another one with the same content is not the scanned
// file: the identity differs.
func TestRealReplacedFileIsRefused(t *testing.T) {
	dir, d, dev := realDir(t)
	write(t, filepath.Join(dir, "a"), 1, 300<<10, -1)
	write(t, filepath.Join(dir, "b"), 1, 300<<10, -1)
	write(t, filepath.Join(dir, "tmp"), 1, 300<<10, -1)
	cs := realCands(t, d)
	var kept []Candidate
	for _, c := range cs {
		if c.Name != "tmp" {
			kept = append(kept, c)
		}
	}
	if err := os.Rename(filepath.Join(dir, "tmp"), filepath.Join(dir, "b")); err != nil {
		t.Fatal(err)
	}
	res, err := Run(context.Background(), kept, realOpts(dev))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Groups) != 0 || res.Notes.Changed != 1 {
		t.Fatalf("groups %v notes %+v", names(res), res.Notes)
	}
}

// A real APFS clone shares its clone id and is not read twice. Skipped where
// clonefile or the clone id is not available.
func TestRealCloneSharesID(t *testing.T) {
	dir, d, dev := realDir(t)
	write(t, filepath.Join(dir, "a"), 1, 300<<10, -1)
	write(t, filepath.Join(dir, "plain"), 2, 300<<10, -1)
	if err := unix.Clonefile(filepath.Join(dir, "a"), filepath.Join(dir, "b"), 0); err != nil {
		t.Skipf("clonefile: %v", err)
	}
	cs := realCands(t, d)
	byName := map[string]Candidate{}
	for _, c := range cs {
		byName[c.Name] = c
	}
	if !byName["a"].HaveClone || !byName["b"].HaveClone {
		t.Skip("clone id not returned")
	}
	if byName["a"].CloneID != byName["b"].CloneID {
		t.Fatalf("clone ids differ: %d %d", byName["a"].CloneID, byName["b"].CloneID)
	}
	if byName["plain"].CloneID == byName["a"].CloneID {
		t.Fatal("unrelated file has the clone id")
	}
	res, err := Run(context.Background(), cs, realOpts(dev))
	if err != nil {
		t.Fatal(err)
	}
	if got := names(res); !reflect.DeepEqual(got, []string{"a,b,"}) || res.Notes.BytesRead >= 300<<10 || res.Notes.ClonesNotRead != 1 {
		t.Fatalf("groups %v notes %+v", got, res.Notes)
	}
}

// threadPolicy reads the disk I/O policy of the calling thread. The scope is
// written as the number in the SDK (sys/resource.h: IOPOL_SCOPE_THREAD is 1; 2
// is IOPOL_SCOPE_DARWIN_BG, a process-wide setting), not as the package
// constant, so a wrong constant in the package is seen here.
func threadPolicy(t *testing.T) int {
	t.Helper()
	p := iopolParam{scope: 1, iotype: 0, policy: 0}
	_, _, e := unix.Syscall(unix.SYS_IOPOLICYSYS, 1, uintptr(unsafe.Pointer(&p)), 0)
	if e != 0 {
		t.Fatalf("iopolicysys get: %v", e)
	}
	return int(p.policy)
}

func setThreadPolicy(t *testing.T, policy int) error {
	p := iopolParam{scope: 1, iotype: 0, policy: int32(policy)}
	_, _, e := unix.Syscall(unix.SYS_IOPOLICYSYS, 2, uintptr(unsafe.Pointer(&p)), 0)
	if e != 0 {
		return e
	}
	return nil
}

// The real thread policy: utility while it runs, the old one after it. The
// thread starts at throttle (3), so the test cannot pass on a process that
// already runs at utility, and the value found at the start is put back.
func TestRealUtilityPriority(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	orig := threadPolicy(t)
	if err := setThreadPolicy(t, 3); err != nil {
		t.Skipf("iopolicy: %v", err)
	}
	defer setThreadPolicy(t, orig)
	restore, err := utilityPriority()
	if err != nil {
		t.Fatal(err)
	}
	if got := threadPolicy(t); got != iopolUtility {
		t.Fatalf("thread policy %d while running, want utility (%d)", got, iopolUtility)
	}
	restore()
	if got := threadPolicy(t); got != 3 {
		t.Fatalf("thread policy %d after restore, want the old one (3)", got)
	}
}

// The clone id read on the real handle is the one the walk returned, and the
// real group counts one file as not read.
func TestRealHandleShowsCloneID(t *testing.T) {
	dir, d, _ := realDir(t)
	write(t, filepath.Join(dir, "a"), 1, 300<<10, -1)
	if err := unix.Clonefile(filepath.Join(dir, "a"), filepath.Join(dir, "b"), 0); err != nil {
		t.Skipf("clonefile: %v", err)
	}
	for _, c := range realCands(t, d) {
		if !c.HaveClone {
			t.Skip("clone id not returned")
		}
		h, err := c.Folder.OpenFile(c.Name)
		if err != nil {
			t.Fatal(err)
		}
		st, err := h.Stat()
		h.Close()
		if err != nil || !st.HaveClone || st.CloneID != c.CloneID || st.CloneID == 0 {
			t.Fatalf("%s: handle clone id %d (have %v) err %v, walk said %d", c.Name, st.CloneID, st.HaveClone, err, c.CloneID)
		}
	}
}
