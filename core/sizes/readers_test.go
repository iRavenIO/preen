package sizes

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/fsx"
)

// withReaders walks src with n readers.
func withReaders(t *testing.T, n int, src Source, opts Options) Result {
	t.Helper()
	old := readers
	readers = func() int { return n }
	defer func() { readers = old }()
	r, err := Walk(context.Background(), src, opts, nil)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// mixedTree holds every kind of entry, and files whose names lie in several
// folders, also in a package and far apart.
func mixedTree(b *builder) *fent {
	links := []uint64{b.next(), b.next(), b.next()}
	var folders []*fent
	for i := range 12 {
		var subs []*fent
		for j := range 8 {
			var files []*fent
			for k := range 6 {
				files = append(files, b.file(fmt.Sprintf("f%d", k), int64(i*j+k)*512, int64(k)))
			}
			files = append(files, hardlink("linked", links[(i+j)%3], 32, int64(4096*(1+(i+j)%3)), 100))
			switch j {
			case 1:
				files = append(files, b.link("link", 0, 9))
			case 2:
				d := b.dir("other volume")
				d.d.Dev++
				files = append(files, d)
			case 3:
				d := b.dir("closed")
				d.listErr = errFake
				files = append(files, d, b.pkg("App.app", b.file("x", 2048, 5), hardlink("linked", links[0], 32, 4096, 100)))
			case 4:
				d := b.file("in the cloud", 0, 777)
				d.d.Flags = unix.SF_DATALESS
				files = append(files, d, b.dir("empty").withOwn(512))
			}
			subs = append(subs, b.dir(fmt.Sprintf("sub%d", j), files...).withOwn(4096))
		}
		folders = append(folders, b.dir(fmt.Sprintf("dir%d", i), subs...))
	}
	return b.dir("top", folders...)
}

func TestEightReadersGiveTheResultOfOne(t *testing.T) {
	for name, opts := range map[string]Options{
		"all":    {},
		"folded": {MaxChildren: 3, MinShare: 0.5},
		"capped": {MaxChildren: 5, MinShare: 0.5, MaxNodes: 200},
	} {
		root := mixedTree(&builder{})
		want, err := json.Marshal(withReaders(t, 1, &fakeSrc{name: "top", root: root}, opts))
		if err != nil {
			t.Fatal(err)
		}
		for i := range 20 {
			src := &fakeSrc{name: "top", root: root}
			got, err := json.Marshal(withReaders(t, 8, src, opts))
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, want) {
				t.Fatalf("%s, round %d: another result\n%s\n%s", name, i, got, want)
			}
			if n := src.open.Load(); n != 0 {
				t.Fatalf("%s: %d folders left open", name, n)
			}
		}
	}
}

// The first name in the order of the listings carries the size, also when a
// reader comes to a later one first.
func TestAHardLinkBelongsToItsFirstName(t *testing.T) {
	b := &builder{}
	ino := b.next()
	second := make(chan struct{})
	slow := b.dir("a", b.dir("deep", hardlink("one", ino, 2, 4096, 100)))
	fast := b.dir("b", hardlink("two", ino, 2, 4096, 100), b.dir("last"))
	slow.kids[0].onOpen = func() { <-second }
	fast.kids[1].onOpen = func() { close(second) }
	r := withReaders(t, 2, &fakeSrc{name: "top", root: b.dir("top", slow, fast)}, Options{})
	checkSums(t, r, nil)
	if n := byPath(t, r, "a", "deep", "one"); n.OnDisk != 4096 || n.Logical != 100 {
		t.Errorf("the first name: %+v", n)
	}
	if n := byPath(t, r, "b", "two"); n.OnDisk != 0 || n.Entries != 1 {
		t.Errorf("the second name: %+v", n)
	}
	if r.Nodes[0].OnDisk != 4096 {
		t.Errorf("counted twice: %+v", r.Nodes[0])
	}
}

// Folders meet at a gate that opens only when eight are open at once, so eight
// readers are at work; one more would be seen.
func TestAtMostEightFoldersAreReadAtOnce(t *testing.T) {
	if got := readers(); got < 1 || got > 8 || got > runtime.NumCPU() {
		t.Errorf("%d readers on %d processors", got, runtime.NumCPU())
	}
	b := &builder{}
	var at, most atomic.Int64
	var once sync.Once
	gate := make(chan struct{})
	s := &gateSrc{enter: func() {
		n := at.Add(1)
		defer at.Add(-1)
		for m := most.Load(); n > m && !most.CompareAndSwap(m, n); m = most.Load() {
		}
		if n == 8 {
			once.Do(func() { close(gate) })
		}
		select {
		case <-gate:
		case <-time.After(time.Minute):
			t.Error("eight readers never met")
			once.Do(func() { close(gate) })
		}
		runtime.Gosched()
	}}
	var kids []*fent
	for i := range 40 {
		kids = append(kids, b.dir(fmt.Sprint("d", i), b.dir("x"), b.dir("y")))
	}
	s.fakeSrc = fakeSrc{name: "top", root: b.dir("top", kids...)}
	withReaders(t, 8, s, Options{})
	if most.Load() != 8 {
		t.Errorf("%d folders read at once, want 8", most.Load())
	}
}

// gateSrc calls enter while a folder below the root is listed.
type gateSrc struct {
	fakeSrc
	enter func()
}

type gateFolder struct {
	Folder
	s *gateSrc
	// root is not counted, because it is read before any other.
	root bool
}

func (s *gateSrc) Root() (Folder, error) {
	f, err := s.fakeSrc.Root()
	return gateFolder{f, s, true}, err
}

func (f gateFolder) OpenDir(name string) (Folder, error) {
	s, err := f.Folder.OpenDir(name)
	if err != nil {
		return nil, err
	}
	return gateFolder{s, f.s, false}, nil
}

func (f gateFolder) List() ([]fsx.Detail, error) {
	if !f.root {
		f.s.enter()
	}
	return f.Folder.List()
}

func TestACancelEndsEveryReader(t *testing.T) {
	b := &builder{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var opened atomic.Int64
	var kids []*fent
	for i := range 500 {
		d := b.dir(fmt.Sprint("d", i), b.dir("x", b.file("f", 512, 1)))
		d.onOpen = func() {
			if opened.Add(1) == 20 {
				cancel()
			}
		}
		kids = append(kids, d)
	}
	src := &fakeSrc{name: "top", root: b.dir("top", kids...)}
	old := readers
	readers = func() int { return 8 }
	defer func() { readers = old }()
	before := runtime.NumGoroutine()
	r, err := Walk(ctx, src, Options{}, nil)
	if !errors.Is(err, context.Canceled) || r.Nodes != nil {
		t.Errorf("result %d nodes, error %v", len(r.Nodes), err)
	}
	if n := src.open.Load(); n != 0 {
		t.Errorf("%d folders left open", n)
	}
	// Every reader closed its folder; its goroutine ends right after.
	for end := time.Now().Add(time.Minute); runtime.NumGoroutine() > before; time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("%d goroutines, %d before", runtime.NumGoroutine(), before)
		}
	}
	if n := opened.Load(); n != 20 {
		t.Errorf("%d folders opened, want none after the twentieth", n)
	}
}
