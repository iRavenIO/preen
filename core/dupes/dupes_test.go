package dupes

import (
	"context"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

const (
	kib = 1024
	mib = 1 << 20
)

func run(t *testing.T, fs *fakeFS, o Options, names ...string) Result {
	t.Helper()
	res, err := Run(context.Background(), fs.cands(names...), o)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	return res
}

func TestEqualFilesGrouped(t *testing.T) {
	fs := newFS(t)
	fs.add("a", 1, 300*kib, body{seed: 1})
	fs.add("b", 2, 300*kib, body{seed: 1})
	fs.add("c", 3, 300*kib, body{seed: 2}) // same size, other content
	fs.add("d", 4, 301*kib, body{seed: 1}) // other size
	res := run(t, fs, testOpts(), "a", "b", "c", "d")
	if got := names(res); !reflect.DeepEqual(got, []string{"a,b,"}) {
		t.Fatalf("groups = %v", got)
	}
	if res.Groups[0].Size != 300*kib || res.Groups[0].ID == "" {
		t.Fatalf("group = %+v", res.Groups[0])
	}
}

func TestSizeSeenOnceIsNeverRead(t *testing.T) {
	fs := newFS(t)
	fs.add("a", 1, 300*kib, body{})
	fs.add("b", 2, 400*kib, body{})
	fs.add("c", 3, 500*kib, body{})
	res := run(t, fs, testOpts(), "a", "b", "c")
	if len(res.Groups) != 0 || fs.bytes != 0 || fs.opens != 0 {
		t.Fatalf("groups %d, bytes %d, opens %d; want none read", len(res.Groups), fs.bytes, fs.opens)
	}
}

// Files that differ in the head are told apart by the 64 KiB edges alone: no
// full read happens.
func TestHeadDifferenceStopsAtTheEdges(t *testing.T) {
	fs := newFS(t)
	size := int64(3 * mib)
	fs.add("a", 1, size, body{seed: 1})
	fs.add("b", 2, size, body{seed: 1, flips: map[int64]byte{10: 1}})
	res := run(t, fs, testOpts(), "a", "b")
	if len(res.Groups) != 0 {
		t.Fatalf("groups = %v", names(res))
	}
	if want := int64(2 * 2 * EdgeSize); fs.bytes != want {
		t.Fatalf("read %d bytes, want %d (edges only)", fs.bytes, want)
	}
}

// Equal edges and a different middle: only the full hash tells them apart.
func TestMiddleDifferenceNeedsTheFullHash(t *testing.T) {
	fs := newFS(t)
	size := int64(3 * mib)
	fs.add("a", 1, size, body{seed: 1})
	fs.add("b", 2, size, body{seed: 1, flips: map[int64]byte{size / 2: 1}})
	fs.add("c", 3, size, body{seed: 1})
	res := run(t, fs, testOpts(), "a", "b", "c")
	if got := names(res); !reflect.DeepEqual(got, []string{"a,c,"}) {
		t.Fatalf("groups = %v", got)
	}
}

func TestSmallFileIsReadOnceNotTwice(t *testing.T) {
	fs := newFS(t)
	fs.add("a", 1, 2*EdgeSize, body{seed: 3})
	fs.add("b", 2, 2*EdgeSize, body{seed: 3})
	run(t, fs, testOpts(), "a", "b")
	if want := int64(2 * 2 * EdgeSize); fs.bytes != want {
		t.Fatalf("read %d, want %d", fs.bytes, want)
	}
}

func TestHardLinksFoldedAndNeverDuplicates(t *testing.T) {
	fs := newFS(t)
	fs.add("a", 1, 300*kib, body{})
	fs.files["a-link"] = fs.files["a"]
	res := run(t, fs, testOpts(), "a", "a-link")
	if len(res.Groups) != 0 || res.Notes.HardLinks != 1 || fs.bytes != 0 {
		t.Fatalf("groups %d notes %+v bytes %d", len(res.Groups), res.Notes, fs.bytes)
	}
}

func TestCandidateRules(t *testing.T) {
	fs := newFS(t)
	for i, n := range []string{"ok1", "ok2", "small", "pkg", "hid", "dev", "cloud", "noflags", "dir"} {
		fs.add(n, uint64(i+1), 300*kib, body{})
	}
	fs.files["small"].st.Size = 999
	fs.files["cloud"].st.Flags = unix.SF_DATALESS
	cs := fs.cands("ok1", "ok2", "small", "pkg", "hid", "dev", "cloud", "noflags", "dir")
	cs[3].InPackage = true
	cs[4].Hidden = true
	cs[5].Dev = 99
	cs[6].Flags = unix.SF_DATALESS
	cs[7].HaveFlags = false
	cs[8].Type = unix.S_IFDIR
	res, err := Run(context.Background(), cs, testOpts())
	if err != nil {
		t.Fatal(err)
	}
	n := res.Notes
	if got := names(res); !reflect.DeepEqual(got, []string{"ok1,ok2,"}) {
		t.Fatalf("groups = %v", got)
	}
	if n.TooSmall != 1 || n.Package != 1 || n.Hidden != 1 || n.OtherDevice != 1 || n.Dataless != 2 || n.NotRegular != 1 || n.Compared != 2 {
		t.Fatalf("notes = %+v", n)
	}
}

// Reading rule: a file that is dataless at fstat is never read (the fake fails
// the test on any read of it).
func TestDatalessAtFstatIsNotRead(t *testing.T) {
	fs := newFS(t)
	fs.add("a", 1, 300*kib, body{})
	fs.add("b", 2, 300*kib, body{})
	cs := fs.cands("a", "b")
	fs.files["b"].st.Flags = unix.SF_DATALESS // evicted after the scan
	res, err := Run(context.Background(), cs, testOpts())
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Groups) != 0 || res.Notes.Dataless != 1 {
		t.Fatalf("groups %d notes %+v", len(res.Groups), res.Notes)
	}
	if fs.bytes > 2*EdgeSize*2 {
		t.Fatalf("read %d bytes", fs.bytes)
	}
}

// Reading rule: fstat must show the scanned identity before the first read.
func TestIdentityChecksBeforeFirstRead(t *testing.T) {
	cases := map[string]func(f *ffile){
		"inode":   func(f *ffile) { f.st.Ino = 999 },
		"device":  func(f *ffile) { f.st.Dev = 55 },
		"type":    func(f *ffile) { f.st.Type = unix.S_IFIFO },
		"size":    func(f *ffile) { f.st.Size++ },
		"mtime":   func(f *ffile) { f.st.Mtime = f.st.Mtime.Add(1) },
		"created": func(f *ffile) { f.st.Birth = f.st.Birth.Add(1) },
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			fs := newFS(t)
			fs.add("a", 1, 300*kib, body{})
			fs.add("b", 2, 300*kib, body{})
			cs := fs.cands("a", "b")
			change(fs.files["b"])
			res, err := Run(context.Background(), cs, testOpts())
			if err != nil {
				t.Fatal(err)
			}
			if len(res.Groups) != 0 || res.Notes.Changed != 1 {
				t.Fatalf("groups %d notes %+v", len(res.Groups), res.Notes)
			}
			// Only the good file was read at all (its edges, then nothing: the
			// other class was dropped, so no full read).
			if fs.bytes > 2*EdgeSize*2 {
				t.Fatalf("read %d bytes", fs.bytes)
			}
		})
	}
}

// A refused identity means the content of that file is never read.
func TestNothingReadWhenIdentityFails(t *testing.T) {
	fs := newFS(t)
	fs.add("a", 1, 300*kib, body{})
	fs.add("b", 2, 300*kib, body{})
	cs := fs.cands("a", "b")
	fs.files["a"].st.Ino = 50
	fs.files["b"].st.Ino = 51
	if _, err := Run(context.Background(), cs, testOpts()); err != nil {
		t.Fatal(err)
	}
	if fs.bytes != 0 || fs.reads != 0 {
		t.Fatalf("read %d bytes in %d reads, want none", fs.bytes, fs.reads)
	}
}

// Reading rule: F_NOCACHE is set before any read; a file that refuses it is
// dropped unread (the fake fails the test on a read without it).
func TestNoCacheRequired(t *testing.T) {
	fs := newFS(t)
	fs.add("a", 1, 300*kib, body{})
	fs.add("b", 2, 300*kib, body{})
	fs.files["a"].noCache = errors.New("EBADF")
	fs.files["b"].noCache = errors.New("EBADF")
	res := run(t, fs, testOpts(), "a", "b")
	if len(res.Groups) != 0 || res.Notes.ReadErrors != 2 || fs.bytes != 0 {
		t.Fatalf("groups %d notes %+v bytes %d", len(res.Groups), res.Notes, fs.bytes)
	}
}

// Reading rule: utility priority is set before the first read, held across the
// run, and put back after it. A failure to set it ends the run before a read.
func TestPriorityAroundTheRun(t *testing.T) {
	fs := newFS(t)
	fs.add("a", 1, 300*kib, body{})
	fs.add("b", 2, 300*kib, body{})
	var events []string
	o := testOpts()
	o.Priority = func() (func(), error) {
		events = append(events, "set")
		return func() { events = append(events, "restore") }, nil
	}
	o.Progress = func(Progress) { events = append(events, "read") }
	run(t, fs, o, "a", "b")
	if events[0] != "set" || events[len(events)-1] != "restore" || len(events) < 3 {
		t.Fatalf("events = %v", events)
	}

	fs2 := newFS(t)
	fs2.add("a", 1, 300*kib, body{})
	fs2.add("b", 2, 300*kib, body{})
	o.Priority = func() (func(), error) { return nil, errors.New("denied") }
	if _, err := Run(context.Background(), fs2.cands("a", "b"), o); err == nil || fs2.opens != 0 {
		t.Fatalf("err %v opens %d: must refuse before any open", err, fs2.opens)
	}
}

// Reading rule: the process policies (no materializing, no atime updates) are
// applied first; if they cannot be, nothing is read.
func TestProcessPoliciesRequired(t *testing.T) {
	fs := newFS(t)
	fs.add("a", 1, 300*kib, body{})
	fs.add("b", 2, 300*kib, body{})
	o := testOpts()
	o.Policies = func() error { return errors.New("policy did not take") }
	if _, err := Run(context.Background(), fs.cands("a", "b"), o); err == nil || fs.opens != 0 {
		t.Fatalf("err %v opens %d", err, fs.opens)
	}
}

// Reading rule: 1 MiB blocks, no more.
func TestBlockSize(t *testing.T) {
	fs := newFS(t)
	fs.add("a", 1, 5*mib+7, body{})
	fs.add("b", 2, 5*mib+7, body{})
	run(t, fs, testOpts(), "a", "b")
	if fs.maxN != mib {
		t.Fatalf("largest read = %d, want %d", fs.maxN, mib)
	}
}

func TestOneFileAtATime(t *testing.T) {
	fs := newFS(t)
	for i, n := range []string{"a", "b", "c"} {
		fs.add(n, uint64(i+1), 300*kib, body{})
	}
	open := 0
	max := 0
	o := testOpts()
	// OpenFile and Close are paired inside the runner; count live handles.
	wrap := &trackFolder{fs: fs, open: &open, max: &max}
	cs := fs.cands("a", "b", "c")
	for i := range cs {
		cs[i].Folder = wrap
	}
	if _, err := Run(context.Background(), cs, o); err != nil {
		t.Fatal(err)
	}
	if max != 1 {
		t.Fatalf("up to %d files open at once, want 1", max)
	}
}

type trackFolder struct {
	fs        *fakeFS
	open, max *int
}

func (f *trackFolder) OpenFile(name string) (File, error) {
	h, err := f.fs.OpenFile(name)
	if err != nil {
		return nil, err
	}
	*f.open++
	if *f.open > *f.max {
		*f.max = *f.open
	}
	return &trackFile{File: h, f: f}, nil
}

type trackFile struct {
	File
	f *trackFolder
}

func (t *trackFile) Close() error { *t.f.open--; return t.File.Close() }

func TestReadErrorDropsTheFile(t *testing.T) {
	fs := newFS(t)
	fs.add("a", 1, 300*kib, body{})
	fs.add("b", 2, 300*kib, body{})
	fs.add("c", 3, 300*kib, body{})
	fs.files["b"].readErr = errors.New("EIO")
	res := run(t, fs, testOpts(), "a", "b", "c")
	if got := names(res); !reflect.DeepEqual(got, []string{"a,c,"}) || res.Notes.ReadErrors != 1 {
		t.Fatalf("groups %v notes %+v", got, res.Notes)
	}
	fs.files["b"].openErr = errors.New("EACCES")
	fs.files["b"].readErr = nil
	res = run(t, fs, testOpts(), "a", "b", "c")
	if res.Notes.ReadErrors != 1 {
		t.Fatalf("notes %+v", res.Notes)
	}
}

// A file that changes while it is read is never reported equal. Each change
// fires on the first read that reaches offset at.
func TestChangeWhileReadingIsNeverEqual(t *testing.T) {
	type change func(f *ffile)
	changes := map[string]change{
		"content+mtime": func(f *ffile) {
			f.body = body{seed: 9}
			f.st.Mtime = f.st.Mtime.Add(5)
		},
		"mtime only": func(f *ffile) { f.st.Mtime = f.st.Mtime.Add(5) },
		"grows":      func(f *ffile) { f.st.Size += 10 },
		"shrinks":    func(f *ffile) { f.st.Size -= 10 },
		"truncated to nothing": func(f *ffile) {
			f.st.Size = 0
			f.st.Mtime = f.st.Mtime.Add(5)
		},
		"evicted":  func(f *ffile) { f.st.Flags |= unix.SF_DATALESS },
		"replaced": func(f *ffile) { f.st.Ino = 77 },
	}
	for name, ch := range changes {
		for _, at := range []int64{0, 1000, 100 * kib, 290 * kib} {
			t.Run(fmt.Sprintf("%s@%d", name, at), func(t *testing.T) {
				fs := newFS(t)
				fs.add("a", 1, 300*kib, body{seed: 1})
				fs.add("b", 2, 300*kib, body{seed: 1})
				fs.add("c", 3, 300*kib, body{seed: 1})
				fs.files["b"].onRead = func(f *ffile, off, n int64) {
					if !f.fired && off <= at && at < off+n {
						f.fired = true
						ch(f)
					}
				}
				res := run(t, fs, testOpts(), "a", "b", "c")
				if !fs.files["b"].fired {
					t.Fatal("change never fired")
				}
				if got := names(res); !reflect.DeepEqual(got, []string{"a,c,"}) {
					t.Fatalf("groups = %v: the changed file must be left out", got)
				}
			})
		}
	}
}

// The fake changes a file after the last byte: the closing fstat still sees it.
func TestChangeAfterLastBlockIsSeen(t *testing.T) {
	fs := newFS(t)
	fs.add("a", 1, 300*kib, body{})
	fs.add("b", 2, 300*kib, body{})
	// Fires on the last byte of the file, in the full read.
	fs.files["b"].onRead = func(f *ffile, off, n int64) {
		if off+n == f.st.Size && off > 0 {
			f.st.Mtime = f.st.Mtime.Add(1)
		}
	}
	res := run(t, fs, testOpts(), "a", "b")
	if len(res.Groups) != 0 {
		t.Fatalf("groups = %v", names(res))
	}
}

func TestCapStopsAndKeepsCompleteGroups(t *testing.T) {
	fs := newFS(t)
	// Big pair first (largest first), small pair second.
	fs.add("big1", 1, 2*mib, body{seed: 1})
	fs.add("big2", 2, 2*mib, body{seed: 1})
	fs.add("s1", 3, 300*kib, body{seed: 2})
	fs.add("s2", 4, 300*kib, body{seed: 2})
	o := testOpts()
	o.MaxBytes = 2*2*EdgeSize + 2*mib + mib // big pair: edges 256 KiB, then 1 file full: stops in the second
	res, err := Run(context.Background(), fs.cands("big1", "big2", "s1", "s2"), o)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Notes.CapReached {
		t.Fatalf("cap not reported: %+v", res.Notes)
	}
	if fs.bytes > o.MaxBytes || res.Notes.BytesRead > o.MaxBytes {
		t.Fatalf("read %d, cap %d", fs.bytes, o.MaxBytes)
	}
	if len(res.Groups) != 0 {
		t.Fatalf("an incomplete group was kept: %v", names(res))
	}

	// A cap that allows the large pair but not the small one keeps the large.
	fs = newFS(t)
	fs.add("big1", 1, 2*mib, body{seed: 1})
	fs.add("big2", 2, 2*mib, body{seed: 1})
	fs.add("s1", 3, 300*kib, body{seed: 2})
	fs.add("s2", 4, 300*kib, body{seed: 2})
	o.MaxBytes = 2*(2*EdgeSize+2*mib) + 100*kib
	res, err = Run(context.Background(), fs.cands("big1", "big2", "s1", "s2"), o)
	if err != nil {
		t.Fatal(err)
	}
	if got := names(res); !reflect.DeepEqual(got, []string{"big1,big2,"}) || !res.Notes.CapReached {
		t.Fatalf("groups %v notes %+v", got, res.Notes)
	}
	if fs.bytes > o.MaxBytes {
		t.Fatalf("read %d over cap %d", fs.bytes, o.MaxBytes)
	}
}

func TestDefaultCapIsOneTerabyte(t *testing.T) {
	if MaxBytes != 1_000_000_000_000 || MinSize != 100_000 {
		t.Fatalf("MaxBytes = %d, MinSize = %d: the limits are decimal", MaxBytes, MinSize)
	}
}

// Cancel between blocks: after the cancel no further byte is read, no groups
// are returned, and the error says so.
func TestCancelBetweenBlocks(t *testing.T) {
	fs := newFS(t)
	fs.add("a", 1, 8*mib, body{})
	fs.add("b", 2, 8*mib, body{})
	ctx, cancel := context.WithCancel(context.Background())
	var atCancel int64
	o := testOpts()
	o.Progress = func(p Progress) {
		if atCancel == 0 && p.Read >= 3*mib {
			atCancel = p.Read
			cancel()
		}
	}
	res, err := Run(ctx, fs.cands("a", "b"), o)
	if !errors.Is(err, context.Canceled) || len(res.Groups) != 0 || !res.Notes.Cancelled {
		t.Fatalf("err %v groups %d notes %+v", err, len(res.Groups), res.Notes)
	}
	if atCancel == 0 || fs.bytes != atCancel {
		t.Fatalf("read %d after cancel at %d", fs.bytes, atCancel)
	}
}

func TestCancelledBeforeStartReadsNothing(t *testing.T) {
	fs := newFS(t)
	fs.add("a", 1, 300*kib, body{})
	fs.add("b", 2, 300*kib, body{})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Run(ctx, fs.cands("a", "b"), testOpts()); !errors.Is(err, context.Canceled) || fs.bytes != 0 {
		t.Fatalf("err %v bytes %d", err, fs.bytes)
	}
}

func TestProgressReadsAndLeft(t *testing.T) {
	fs := newFS(t)
	fs.add("a", 1, 3*mib, body{})
	fs.add("b", 2, 3*mib, body{})
	var last Progress
	var seen int
	o := testOpts()
	o.Progress = func(p Progress) {
		if p.Left < 0 || p.Read < last.Read {
			t.Errorf("progress went wrong: %+v after %+v", p, last)
		}
		last = p
		seen++
	}
	res := run(t, fs, o, "a", "b")
	if last.Left != 0 || last.Read != fs.bytes || last.Read != res.Notes.BytesRead || seen < 4 {
		t.Fatalf("last %+v bytes %d seen %d", last, fs.bytes, seen)
	}
}

// Files that differ at once are not read on; the count still ends with nothing left.
func TestProgressEndsWithNothingLeft(t *testing.T) {
	fs := newFS(t)
	fs.add("a", 1, 3*mib, body{})
	fs.add("b", 2, 3*mib, body{})
	fs.add("other", 3, 3*mib, body{flips: map[int64]byte{0: 9}})
	left, calls := int64(-1), 0
	o := testOpts()
	o.Progress = func(p Progress) {
		if calls > 0 && p.Left > left {
			t.Errorf("left grew from %d to %d", left, p.Left)
		}
		left = p.Left
		calls++
	}
	res := run(t, fs, o, "a", "b", "other")
	if left != 0 || calls == 0 || len(res.Groups) != 1 {
		t.Errorf("left %d after %d calls, %d groups", left, calls, len(res.Groups))
	}
	calls = 0
	run(t, fs, o, "a")
	if calls != 0 {
		t.Errorf("%d calls and nothing was read", calls)
	}
}

// Clones: equal by construction, the content is read once for the class.
func TestClonesNotReadTwice(t *testing.T) {
	fs := newFS(t)
	for i, n := range []string{"orig", "clone1", "clone2", "other"} {
		fs.add(n, uint64(i+1), 3*mib, body{seed: 1})
	}
	fs.files["other"].body = body{seed: 2}
	fs.setClone(500, "orig", "clone1", "clone2")
	cs := fs.cands("orig", "clone1", "clone2", "other")
	res, err := Run(context.Background(), cs, testOpts())
	if err != nil {
		t.Fatal(err)
	}
	if got := names(res); !reflect.DeepEqual(got, []string{"orig,clone1,clone2,"}) {
		t.Fatalf("groups = %v", got)
	}
	for _, m := range res.Groups[0].Files {
		if m.CloneClass != 1 {
			t.Fatalf("clone class of %s = %d", m.Name, m.CloneClass)
		}
	}
	// One read of the class representative (edges) and one of "other" (edges):
	// the clone class has no other partner, so nothing is read in full.
	if want := int64(2 * 2 * EdgeSize); fs.bytes != want {
		t.Fatalf("read %d, want %d", fs.bytes, want)
	}
	if res.Notes.ClonesNotRead != 2 {
		t.Fatalf("notes %+v", res.Notes)
	}
}

// Clone files that only share a size with an unrelated file, but are equal to
// it too, end in one group with the clone class marked.
func TestCloneClassJoinsAnEqualFile(t *testing.T) {
	fs := newFS(t)
	for i, n := range []string{"a", "clone", "plain"} {
		fs.add(n, uint64(i+1), 3*mib, body{seed: 4})
	}
	fs.setClone(9, "a", "clone")
	cs := fs.cands("a", "clone", "plain")
	res, err := Run(context.Background(), cs, testOpts())
	if err != nil {
		t.Fatal(err)
	}
	if got := names(res); !reflect.DeepEqual(got, []string{"a,clone,plain,"}) {
		t.Fatalf("groups = %v", got)
	}
	f := res.Groups[0].Files
	if f[0].CloneClass != 1 || f[1].CloneClass != 1 || f[2].CloneClass != 0 {
		t.Fatalf("classes %d %d %d", f[0].CloneClass, f[1].CloneClass, f[2].CloneClass)
	}
	// Two classes read, each edges plus full.
	if want := int64(2 * (2*EdgeSize + 3*mib)); fs.bytes != want {
		t.Fatalf("read %d, want %d", fs.bytes, want)
	}
}

// A clone member that changed since the scan is left out, though it is not read.
func TestCloneMemberChangedIsLeftOut(t *testing.T) {
	fs := newFS(t)
	for i, n := range []string{"a", "b", "c"} {
		fs.add(n, uint64(i+1), 300*kib, body{})
	}
	fs.setClone(3, "a", "b", "c")
	cs := fs.cands("a", "b", "c")
	fs.files["c"].st.Mtime = fs.files["c"].st.Mtime.Add(1)
	res, err := Run(context.Background(), cs, testOpts())
	if err != nil {
		t.Fatal(err)
	}
	if got := names(res); !reflect.DeepEqual(got, []string{"a,b,"}) || res.Notes.Changed != 1 || fs.bytes != 0 {
		t.Fatalf("groups %v notes %+v bytes %d", got, res.Notes, fs.bytes)
	}
}

// A clone id with a different size is not taken as equal.
func TestCloneIDWithOtherSizeIsNotEqual(t *testing.T) {
	fs := newFS(t)
	fs.add("a", 1, 300*kib, body{})
	fs.add("b", 2, 301*kib, body{})
	fs.setClone(3, "a", "b")
	cs := fs.cands("a", "b")
	res, err := Run(context.Background(), cs, testOpts())
	if err != nil || len(res.Groups) != 0 {
		t.Fatalf("err %v groups %v", err, names(res))
	}
}

// Hashes stay in the engine: the id is salted and opaque, and differs between
// runs; the group carries no digest field.
func TestGroupIDIsOpaque(t *testing.T) {
	fs := newFS(t)
	fs.add("a", 1, 300*kib, body{seed: 1})
	fs.add("b", 2, 300*kib, body{seed: 1})
	r1 := run(t, fs, testOpts(), "a", "b")
	r2 := run(t, fs, testOpts(), "a", "b")
	id1, id2 := r1.Groups[0].ID, r2.Groups[0].ID
	if id1 == id2 {
		t.Fatal("the id repeats between runs")
	}
	sum := body{seed: 1}.sum(300 * kib)
	hexSum := fmt.Sprintf("%x", sum)
	if strings.Contains(id1, hexSum[:12]) || len(id1) != 24 {
		t.Fatalf("id %q", id1)
	}
	typ := reflect.TypeOf(Group{})
	for i := 0; i < typ.NumField(); i++ {
		if k := typ.Field(i).Type.Kind(); k == reflect.Array {
			t.Fatalf("Group field %s is an array: could hold a digest", typ.Field(i).Name)
		}
	}
}

func TestZeroRootDevLeavesEverythingOut(t *testing.T) {
	fs := newFS(t)
	fs.add("a", 1, 300*kib, body{})
	fs.add("b", 2, 300*kib, body{})
	o := testOpts()
	o.RootDev = 0
	res := run(t, fs, o, "a", "b")
	if len(res.Groups) != 0 || res.Notes.OtherDevice != 2 {
		t.Fatalf("notes %+v", res.Notes)
	}
}

func TestGroupOrderIsDeterministic(t *testing.T) {
	fs := newFS(t)
	fs.add("s1", 1, 300*kib, body{seed: 1})
	fs.add("s2", 2, 300*kib, body{seed: 1})
	fs.add("b1", 3, 400*kib, body{seed: 2})
	fs.add("b2", 4, 400*kib, body{seed: 2})
	for i := 0; i < 5; i++ {
		res := run(t, fs, testOpts(), "s1", "s2", "b1", "b2")
		if got := names(res); !reflect.DeepEqual(got, []string{"b1,b2,", "s1,s2,"}) {
			t.Fatalf("groups = %v", got)
		}
	}
}

// Data past the last byte that fstat promised means the file grew while it was
// read: the probe after the last block sees it even when fstat does not.
func TestGrowthNotShownByFstatIsSeen(t *testing.T) {
	fs := newFS(t)
	fs.add("a", 1, 300*kib, body{})
	fs.add("b", 2, 300*kib, body{})
	fs.files["b"].extra = 1
	res := run(t, fs, testOpts(), "a", "b")
	if len(res.Groups) != 0 || res.Notes.Changed != 1 {
		t.Fatalf("groups %v notes %+v", names(res), res.Notes)
	}
}

// The first member of a clone class that needs no read is
// rewritten and evicted after the scan. It is opened and checked, so it is left
// out and no group is made.
func TestCloneFirstMemberRewrittenAfterScan(t *testing.T) {
	fs := newFS(t)
	fs.add("a", 1, 300*kib, body{})
	fs.add("b", 2, 300*kib, body{})
	fs.setClone(5, "a", "b")
	cs := fs.cands("a", "b")
	fs.files["a"].body = body{seed: 9}
	fs.files["a"].st.Mtime = fs.files["a"].st.Mtime.Add(1)
	fs.files["a"].st.Flags = unix.SF_DATALESS
	res, err := Run(context.Background(), cs, testOpts())
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Groups) != 0 || res.Notes.Changed != 1 || res.Notes.ClonesNotRead != 0 {
		t.Fatalf("groups %v notes %+v", names(res), res.Notes)
	}
}

// The clone id is read again on the open handle: an id that changed (the file
// was written and got a new one), is missing, or is 0 is never trusted.
func TestCloneIDChecksOnTheHandle(t *testing.T) {
	cases := map[string]func(f *ffile){
		"new id":    func(f *ffile) { f.st.CloneID = 77 },
		"no id":     func(f *ffile) { f.st.HaveClone = false },
		"zero id":   func(f *ffile) { f.st.CloneID = 0 },
		"stat gone": func(f *ffile) { f.st.HaveClone, f.st.CloneID = false, 0 },
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			fs := newFS(t)
			fs.add("a", 1, 300*kib, body{})
			fs.add("b", 2, 300*kib, body{})
			fs.setClone(5, "a", "b")
			cs := fs.cands("a", "b")
			change(fs.files["b"])
			res, err := Run(context.Background(), cs, testOpts())
			if err != nil {
				t.Fatal(err)
			}
			if len(res.Groups) != 0 || res.Notes.Changed != 1 || res.Notes.ClonesNotRead != 0 {
				t.Fatalf("groups %v notes %+v", names(res), res.Notes)
			}
		})
	}
}

// A clone id of 0 is never trusted: the files are read like any others.
func TestCloneIDZeroIsReadLikeAnyOther(t *testing.T) {
	fs := newFS(t)
	fs.add("a", 1, 300*kib, body{seed: 1})
	fs.add("b", 2, 300*kib, body{seed: 2}) // different content, same size
	fs.setClone(0, "a", "b")
	res := run(t, fs, testOpts(), "a", "b")
	if len(res.Groups) != 0 || res.Notes.ClonesNotRead != 0 || fs.bytes == 0 {
		t.Fatalf("groups %v notes %+v bytes %d", names(res), res.Notes, fs.bytes)
	}
}

// A file that changes after its hash and before the
// group is made is left out.
func TestChangeAfterHashBeforeGroup(t *testing.T) {
	fs := newFS(t)
	fs.add("a", 1, 3*mib, body{seed: 1})
	fs.add("b", 2, 3*mib, body{seed: 1})
	// While b's last full block is read, a is rewritten.
	fs.files["b"].onRead = func(f *ffile, off, n int64) {
		if off+n == f.st.Size && n > EdgeSize { // the last full block, not the tail edge
			a := fs.files["a"]
			a.body = body{seed: 9}
			a.st.Mtime = a.st.Mtime.Add(1)
		}
	}
	res := run(t, fs, testOpts(), "a", "b")
	if len(res.Groups) != 0 || res.Notes.Changed != 1 {
		t.Fatalf("groups %v notes %+v", names(res), res.Notes)
	}
}

// when the representative of a clone class fails, the
// next member takes its place and only the failed file is counted.
func TestRepresentativeFailureFallsBackToNextClone(t *testing.T) {
	fs := newFS(t)
	fs.add("a", 1, 3*mib, body{seed: 1})
	fs.add("b", 2, 3*mib, body{seed: 1})
	fs.add("c", 3, 3*mib, body{seed: 1})
	fs.setClone(5, "a", "b")
	fs.files["a"].readErr = errors.New("EIO")
	res := run(t, fs, testOpts(), "a", "b", "c")
	if got := names(res); !reflect.DeepEqual(got, []string{"b,c,"}) {
		t.Fatalf("groups = %v notes %+v", got, res.Notes)
	}
	if res.Notes.ReadErrors != 1 || res.Notes.ClonesNotRead != 0 {
		t.Fatalf("notes %+v", res.Notes)
	}
}

// A file shorter than fstat says is Changed, not a read
// error.
func TestShortFileCountsAsChanged(t *testing.T) {
	fs := newFS(t)
	fs.add("a", 1, 300*kib, body{})
	fs.add("b", 2, 300*kib, body{})
	fs.add("c", 3, 300*kib, body{})
	fs.files["b"].short = 10
	res := run(t, fs, testOpts(), "a", "b", "c")
	if got := names(res); !reflect.DeepEqual(got, []string{"a,c,"}) || res.Notes.Changed != 1 || res.Notes.ReadErrors != 0 {
		t.Fatalf("groups %v notes %+v", got, res.Notes)
	}
}

// A name that is gone since the scan is "not the file scanned".
func TestVanishedFileCountsAsChanged(t *testing.T) {
	fs := newFS(t)
	fs.add("a", 1, 300*kib, body{})
	fs.add("b", 2, 300*kib, body{})
	fs.add("c", 3, 300*kib, body{})
	fs.files["b"].openErr = &os.PathError{Op: "openat", Path: "b", Err: unix.ENOENT}
	res := run(t, fs, testOpts(), "a", "b", "c")
	if res.Notes.Changed != 1 || res.Notes.ReadErrors != 0 {
		t.Fatalf("notes %+v", res.Notes)
	}
}

// The probe past the end counts as bytes read when it finds data.
func TestProbeByteIsCounted(t *testing.T) {
	fs := newFS(t)
	fs.add("a", 1, 300*kib, body{})
	fs.add("b", 2, 300*kib, body{})
	fs.files["b"].extra = 1
	res := run(t, fs, testOpts(), "a", "b")
	if res.Notes.BytesRead != fs.bytes || fs.bytes%2 == 0 {
		t.Fatalf("BytesRead %d, fake counted %d", res.Notes.BytesRead, fs.bytes)
	}
}
