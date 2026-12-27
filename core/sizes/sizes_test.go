package sizes

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func walkFake(t *testing.T, root *fent, opts Options) (Result, *fakeSrc) {
	t.Helper()
	src := &fakeSrc{name: "home", root: root}
	r, err := Walk(context.Background(), src, opts, nil)
	if err != nil {
		t.Fatal(err)
	}
	checkSums(t, r, src)
	return r, src
}

// byPath finds a node by its names from the root, root excluded.
func byPath(t *testing.T, r Result, names ...string) Node {
	t.Helper()
	cur := r.Nodes[0]
	for _, name := range names {
		found := false
		for _, n := range r.Nodes {
			if n.Parent == cur.ID && n.Name == name {
				cur, found = n, true
				break
			}
		}
		if !found {
			t.Fatalf("no node %q below %q", name, cur.Name)
		}
	}
	return cur
}

func childCount(r Result, id int) int {
	n := 0
	for _, x := range r.Nodes {
		if x.Parent == id {
			n++
		}
	}
	return n
}

func TestTotalsAddUp(t *testing.T) {
	b := &builder{}
	root := b.dir("home",
		b.dir("a", b.file("x", 4096, 100), b.dir("b", b.file("y", 8192, 5000), b.dir("empty"))),
		b.file("z", 12288, 9000),
	)
	r, _ := walkFake(t, root, Options{})
	top := r.Nodes[0]
	if top.Name != "home" || top.Kind != KindFolder || top.OnDisk != 4096+8192+12288 || top.Logical != 14100 {
		t.Errorf("root %+v", top)
	}
	if top.Entries != 7 {
		t.Errorf("root entries %d, want 7", top.Entries)
	}
	if a := byPath(t, r, "a"); a.Entries != 5 || a.OnDisk != 12288 {
		t.Errorf("a %+v", a)
	}
	if len(r.Nodes) != 7 || r.Capped {
		t.Errorf("nodes %d capped %v", len(r.Nodes), r.Capped)
	}
}

func TestHiddenAndLibraryCounted(t *testing.T) {
	b := &builder{}
	root := b.dir("home",
		b.dir("Library", b.dir("Caches", b.file("c", 4096, 10))),
		b.dir(".hidden", b.file(".x", 8192, 10)),
		b.file(".dot", 4096, 1),
	)
	r, _ := walkFake(t, root, Options{})
	if r.Nodes[0].OnDisk != 16384 {
		t.Errorf("root %d", r.Nodes[0].OnDisk)
	}
	byPath(t, r, "Library", "Caches", "c")
	byPath(t, r, ".hidden", ".x")
	byPath(t, r, ".dot")
}

func TestPackageIsALeaf(t *testing.T) {
	b := &builder{}
	root := b.dir("home",
		b.pkg("A.app", b.dir("Contents", b.file("bin", 40960, 40000), b.pkg("Inner.bundle", b.file("i", 4096, 1)))),
	)
	r, _ := walkFake(t, root, Options{})
	p := byPath(t, r, "A.app")
	if p.Kind != KindPackage || p.OnDisk != 45056 || p.Entries != 5 {
		t.Errorf("package %+v", p)
	}
	if childCount(r, p.ID) != 0 || len(r.Nodes) != 2 {
		t.Errorf("nodes made inside the package: %+v", r.Nodes)
	}
}

func TestSymlinkNotFollowed(t *testing.T) {
	b := &builder{}
	big := b.dir("big", b.file("f", 1<<20, 1<<20))
	root := b.dir("home", big, b.link("to-big", 4096, 3))
	r, _ := walkFake(t, root, Options{})
	l := byPath(t, r, "to-big")
	if l.Kind != KindFile || l.OnDisk != 4096 || l.Logical != 3 || l.Entries != 1 {
		t.Errorf("link %+v", l)
	}
	if r.Nodes[0].OnDisk != 1<<20+4096 {
		t.Errorf("root %d", r.Nodes[0].OnDisk)
	}
}

func TestHardLinkCountedOnce(t *testing.T) {
	b := &builder{}
	ino := b.next()
	root := b.dir("home",
		b.dir("a", hardlink("one", ino, 2, 8192, 8000)),
		b.dir("b", hardlink("two", ino, 2, 8192, 8000)),
	)
	r, _ := walkFake(t, root, Options{})
	if r.Nodes[0].OnDisk != 8192 || r.Nodes[0].Logical != 8000 {
		t.Errorf("root %+v", r.Nodes[0])
	}
	if a := byPath(t, r, "a", "one"); a.OnDisk != 8192 {
		t.Errorf("first place %+v", a)
	}
	if two := byPath(t, r, "b", "two"); two.OnDisk != 0 || two.Entries != 1 {
		t.Errorf("second place %+v", two)
	}
}

func TestDatalessGoesToCloud(t *testing.T) {
	b := &builder{}
	cloud := b.file("remote", 0, 1<<30)
	cloud.d.Flags = unix.SF_DATALESS
	root := b.dir("home", b.dir("Drive", cloud, b.file("local", 4096, 4000)))
	r, _ := walkFake(t, root, Options{})
	c := byPath(t, r, "Drive", "remote")
	if c.Cloud != 1<<30 || c.OnDisk != 0 || c.Logical != 0 {
		t.Errorf("dataless %+v", c)
	}
	if top := r.Nodes[0]; top.Cloud != 1<<30 || top.OnDisk != 4096 || top.Logical != 4000 {
		t.Errorf("root %+v", top)
	}
}

func TestUnreadableFolderMarksPartialUpToRoot(t *testing.T) {
	b := &builder{}
	locked := b.dir("locked", b.file("secret", 4096, 1))
	locked.listErr = errFake
	shut := b.dir("shut")
	shut.openErr = errFake
	swapped := b.dir("swapped", b.file("s", 4096, 1))
	swapped.swap = true
	root := b.dir("home",
		b.dir("a", b.dir("b", locked)),
		b.dir("c", shut),
		b.dir("d", swapped),
		b.dir("ok", b.file("f", 4096, 1)),
		b.file("after", 4096, 1),
	)
	r, _ := walkFake(t, root, Options{})
	for _, p := range [][]string{{"a"}, {"a", "b"}, {"a", "b", "locked"}, {"c"}, {"c", "shut"}, {"d", "swapped"}} {
		if n := byPath(t, r, p...); !n.Partial {
			t.Errorf("%v not partial", p)
		}
	}
	if !r.Nodes[0].Partial {
		t.Error("root not partial")
	}
	if n := byPath(t, r, "ok"); n.Partial {
		t.Error("ok is partial")
	}
	if r.Nodes[0].OnDisk != 8192 {
		t.Errorf("walk did not go on: root %d", r.Nodes[0].OnDisk)
	}
}

func TestOtherDeviceIsALeaf(t *testing.T) {
	b := &builder{}
	mnt := b.dir("Volume", b.file("huge", 1<<40, 1<<40))
	mnt.d.Dev = testDev + 1
	root := b.dir("home", b.dir("mnt", mnt), b.file("f", 4096, 1))
	r, _ := walkFake(t, root, Options{})
	v := byPath(t, r, "mnt", "Volume")
	if v.OnDisk != 0 || v.Entries != 1 || childCount(r, v.ID) != 0 {
		t.Errorf("other device %+v", v)
	}
	if !byPath(t, r, "mnt").Partial {
		t.Error("parent not partial")
	}
	if r.Nodes[0].OnDisk != 4096 {
		t.Errorf("root %d", r.Nodes[0].OnDisk)
	}
}

func TestSmallerNodeFoldsTheRest(t *testing.T) {
	b := &builder{}
	var kids []*fent
	for i := 0; i < 201; i++ {
		kids = append(kids, b.dir(fmt.Sprintf("d%03d", i), b.file("f", 4096, 1)))
	}
	r, _ := walkFake(t, b.dir("home", kids...), Options{MaxChildren: 200})
	if got := childCount(r, 1); got != 201 {
		t.Fatalf("root has %d children, want 201", got)
	}
	var smaller []Node
	for _, n := range r.Nodes {
		if n.Kind == KindSmaller {
			smaller = append(smaller, n)
		}
	}
	if len(smaller) != 1 || smaller[0].Name != "" || smaller[0].Entries != 1 || smaller[0].OnDisk != 4096 || smaller[0].Parent != 1 {
		t.Fatalf("smaller %+v", smaller)
	}
	// d200 is last by name among equals: it is the one folded, with its file.
	for _, n := range r.Nodes {
		if n.Name == "d200" {
			t.Error("folded child still has a node")
		}
	}
	if len(r.Nodes) != 1+201+200 {
		t.Errorf("nodes %d", len(r.Nodes))
	}

	// Nothing left over: no smaller node.
	r2, _ := walkFake(t, b.dir("home", kids[:200]...), Options{MaxChildren: 200})
	for _, n := range r2.Nodes {
		if n.Kind == KindSmaller {
			t.Error("smaller node with nothing left over")
		}
	}
}

func TestMinShareKeepsBigChildren(t *testing.T) {
	b := &builder{}
	root := b.dir("home",
		b.file("a", 50000, 1), b.file("b", 30000, 1), b.file("c", 15000, 1),
		b.file("d", 4000, 1), b.file("e", 1000, 1), b.file("zero", 0, 0),
	)
	// Total 100000: MinShare 0.1 keeps a, b and c beyond the one largest.
	r, _ := walkFake(t, root, Options{MaxChildren: 1, MinShare: 0.1})
	for _, name := range []string{"a", "b", "c"} {
		byPath(t, r, name)
	}
	var s *Node
	for i, n := range r.Nodes {
		if n.Kind == KindSmaller {
			s = &r.Nodes[i]
		}
	}
	if s == nil || s.Entries != 3 || s.OnDisk != 5000 {
		t.Fatalf("smaller %+v", s)
	}
	if childCount(r, 1) != 4 {
		t.Errorf("root children %d", childCount(r, 1))
	}
}

func TestNodeCapMakesDeepFoldersLeaves(t *testing.T) {
	b := &builder{}
	deep := func(name string) *fent {
		return b.dir(name, b.dir("x", b.file("f1", 4096, 1), b.file("f2", 4096, 1)), b.file("g", 4096, 1))
	}
	root := b.dir("home", deep("a"), deep("b"))
	// Full tree: 1 + 2 + 4 + 4 = 11 nodes. A cap of 8 drops the last level.
	full, _ := walkFake(t, root, Options{})
	if len(full.Nodes) != 11 || full.Capped {
		t.Fatalf("full %d %v", len(full.Nodes), full.Capped)
	}
	r, _ := walkFake(t, root, Options{MaxNodes: 8})
	if !r.Capped || len(r.Nodes) != 7 {
		t.Fatalf("capped %v nodes %d", r.Capped, len(r.Nodes))
	}
	x := byPath(t, r, "a", "x")
	if childCount(r, x.ID) != 0 || x.OnDisk != 8192 || x.Entries != 3 {
		t.Errorf("leaf folder %+v", x)
	}
	if r.Nodes[0].OnDisk != full.Nodes[0].OnDisk {
		t.Error("root total changed by the cap")
	}
}

func TestChildrenSortedBySizeThenName(t *testing.T) {
	b := &builder{}
	root := b.dir("home",
		b.file("b", 4096, 1), b.file("a", 4096, 1), b.file("big", 8192, 1), b.dir("c", b.file("x", 4096, 1)),
	)
	r, _ := walkFake(t, root, Options{})
	var got []string
	for _, n := range r.Nodes {
		if n.Parent == 1 {
			got = append(got, n.Name)
		}
	}
	want := []string{"big", "a", "b", "c"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("order %v, want %v", got, want)
	}
}

func TestCancelReturnsNoResult(t *testing.T) {
	b := &builder{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	mid := b.dir("mid", b.file("f", 4096, 1))
	mid.onOpen = cancel
	root := b.dir("home", b.dir("a", b.file("f", 4096, 1)), b.dir("m", mid), b.dir("z"))
	src := &fakeSrc{name: "home", root: root}
	r, err := Walk(ctx, src, Options{}, nil)
	if !errors.Is(err, context.Canceled) || r.Nodes != nil || r.Capped {
		t.Fatalf("got %+v, %v", r, err)
	}
	if src.open != 0 {
		t.Errorf("%d folders left open", src.open)
	}
	r, err = Walk(ctx, src, Options{}, nil)
	if !errors.Is(err, context.Canceled) || r.Nodes != nil {
		t.Fatalf("cancelled before: %+v, %v", r, err)
	}
}

func TestProgressAtMostEvery250ms(t *testing.T) {
	b := &builder{}
	var kids []*fent
	for i := 0; i < 20; i++ {
		kids = append(kids, b.dir(fmt.Sprintf("d%02d", i), b.file("f", 4096, 1)))
	}
	clock := time.Unix(0, 0)
	old := now
	now = func() time.Time { clock = clock.Add(100 * time.Millisecond); return clock }
	defer func() { now = old }()
	var calls []time.Time
	var lastEntries int64
	src := &fakeSrc{name: "home", root: b.dir("home", kids...)}
	_, err := Walk(context.Background(), src, Options{}, func(e, _ int64) {
		calls = append(calls, clock)
		if e < lastEntries {
			t.Error("entries went back")
		}
		lastEntries = e
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(calls) == 0 {
		t.Fatal("no progress")
	}
	for i := 1; i < len(calls); i++ {
		if calls[i].Sub(calls[i-1]) < 250*time.Millisecond {
			t.Errorf("progress calls %v apart", calls[i].Sub(calls[i-1]))
		}
	}
}

// walkNoSums walks without checkSums: a folder's own entry is in its total, so
// the total is more than the sum of its children.
func walkNoSums(t *testing.T, root *fent) (Result, *fakeSrc) {
	t.Helper()
	src := &fakeSrc{name: "home", root: root}
	r, err := Walk(context.Background(), src, Options{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if src.open != 0 {
		t.Errorf("%d folders left open", src.open)
	}
	return r, src
}

func TestAFoldersOwnBlocksAreInItsOnDiskSize(t *testing.T) {
	b := &builder{}
	root := b.dir("home",
		b.dir("a", b.file("x", 4096, 100)).withOwn(4096),
		b.pkg("p", b.file("y", 8192, 10)).withOwn(4096),
		b.dir("locked").withOwn(4096),
	)
	root.kids[2].listErr = errFake
	root.own = 8192
	r, _ := walkNoSums(t, root)
	if a := byPath(t, r, "a"); a.OnDisk != 8192 || a.Logical != 100 || a.Entries != 2 {
		t.Errorf("a %+v", a)
	}
	if p := byPath(t, r, "p"); p.Kind != KindPackage || p.OnDisk != 12288 {
		t.Errorf("p %+v", p)
	}
	if l := byPath(t, r, "locked"); l.OnDisk != 4096 || !l.Partial {
		t.Errorf("locked %+v", l)
	}
}

func TestAFoldersOwnBlocksReachEveryTotalAboveIt(t *testing.T) {
	b := &builder{}
	root := b.dir("home",
		b.dir("a", b.dir("b", b.file("x", 4096, 100)).withOwn(4096)).withOwn(4096),
	).withOwn(8192)
	r, _ := walkNoSums(t, root)
	if got := byPath(t, r, "a", "b").OnDisk; got != 8192 {
		t.Errorf("b %d", got)
	}
	if got := byPath(t, r, "a").OnDisk; got != 12288 {
		t.Errorf("a %d", got)
	}
	if got := r.Nodes[0].OnDisk; got != 20480 {
		t.Errorf("root %d", got)
	}
}

func TestTheLogicalSizeLeavesTheFoldersOwnEntryOut(t *testing.T) {
	b := &builder{}
	root := b.dir("home", b.dir("a", b.file("x", 4096, 100)).withOwn(4096)).withOwn(4096)
	r, _ := walkNoSums(t, root)
	if r.Nodes[0].Logical != 100 || byPath(t, r, "a").Logical != 100 {
		t.Errorf("logical %+v", r.Nodes)
	}
	if r.Nodes[0].Entries != 3 {
		t.Errorf("entries %d", r.Nodes[0].Entries)
	}
}

// capTree has a root with two folders of three files each.
func capTree(b *builder) *fent {
	mk := func(name string, sizes ...int64) *fent {
		var kids []*fent
		for i, s := range sizes {
			kids = append(kids, b.file(fmt.Sprintf("f%d", i), s, 1))
		}
		return b.dir(name, kids...)
	}
	return b.dir("home", mk("a", 9000, 5000, 1000), mk("b", 8000, 7000, 2000))
}

// sumsOK checks that every folder with children equals its children's sizes.
func sumsOK(t *testing.T, r Result) {
	t.Helper()
	checkSums(t, r, nil)
}

func TestTheNodeCapFillsTheLastLevelWithTheLargestNodes(t *testing.T) {
	b := &builder{}
	// 1 + 2 nodes; room for 4 of the 6 files: the two folders each need a
	// smaller node only if they lose a file.
	r, _ := walkFake(t, capTree(b), Options{MaxNodes: 7})
	if !r.Capped || len(r.Nodes) != 7 {
		t.Fatalf("capped %v nodes %d", r.Capped, len(r.Nodes))
	}
	sumsOK(t, r)
	// Taken by size: 9000, 8000, 7000 are kept; 5000 folds with 1000 into
	// a's smaller, 2000 into b's smaller would need more room than there is.
	if n := byPath(t, r, "a", "f0"); n.OnDisk != 9000 {
		t.Errorf("a/f0 %+v", n)
	}
	if n := byPath(t, r, "b", "f0"); n.OnDisk != 8000 {
		t.Errorf("b/f0 %+v", n)
	}
}

func TestAPartLevelFoldsTheRestIntoSmaller(t *testing.T) {
	b := &builder{}
	r, _ := walkFake(t, capTree(b), Options{MaxNodes: 8})
	if !r.Capped || len(r.Nodes) > 8 {
		t.Fatalf("capped %v nodes %d", r.Capped, len(r.Nodes))
	}
	sumsOK(t, r)
	var smaller int
	var folded int64
	for _, n := range r.Nodes {
		if n.Kind == KindSmaller {
			smaller++
			folded += n.OnDisk
			if n.Entries < 1 {
				t.Errorf("smaller %+v", n)
			}
		}
	}
	if smaller == 0 || folded == 0 {
		t.Fatalf("no smaller node in %+v", r.Nodes)
	}
	if r.Nodes[0].OnDisk != 9000+5000+1000+8000+7000+2000 {
		t.Errorf("root %d", r.Nodes[0].OnDisk)
	}
}

func TestTheNodeCapIsNeverExceeded(t *testing.T) {
	for max := 1; max <= 16; max++ {
		b := &builder{}
		r, _ := walkFake(t, capTree(b), Options{MaxNodes: max})
		if len(r.Nodes) > max && max >= 1 && len(r.Nodes) != 1 {
			t.Errorf("cap %d: %d nodes", max, len(r.Nodes))
		}
		if len(r.Nodes) < 9 && !r.Capped {
			t.Errorf("cap %d: not capped with %d nodes", max, len(r.Nodes))
		}
		sumsOK(t, r)
	}
}
