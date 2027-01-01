package sizes

import (
	"errors"
	"fmt"
	"sync/atomic"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/fsx"
)

const testDev = 7

var errFake = errors.New("fake: refused")

// fent is one entry of the fake disk.
type fent struct {
	d       fsx.Detail
	kids    []*fent // for a folder
	pkg     bool    // the folder is a package
	openErr error   // OpenDir fails
	listErr error   // List fails
	swap    bool    // the opened folder has another inode than listed
	onOpen  func()  // called when the folder is opened
	own     int64   // blocks of the folder's own entry, in bytes
}

// withOwn sets the on-disk size of a folder's own entry.
func (e *fent) withOwn(n int64) *fent { e.own = n; return e }

// builder hands out inodes.
type builder struct{ ino uint64 }

func (b *builder) next() uint64 { b.ino++; return b.ino }

func (b *builder) dir(name string, kids ...*fent) *fent {
	return &fent{d: fsx.Detail{Name: name, Type: unix.S_IFDIR, Dev: testDev, Ino: b.next()}, kids: kids}
}

func (b *builder) pkg(name string, kids ...*fent) *fent {
	e := b.dir(name, kids...)
	e.pkg = true
	return e
}

func (b *builder) file(name string, alloc, size int64) *fent {
	return &fent{d: fsx.Detail{
		Name: name, Type: unix.S_IFREG, Dev: testDev, Ino: b.next(),
		Nlink: 1, Alloc: alloc, Size: size, HaveFile: true, HaveFlags: true,
	}}
}

// hardlink is one name of a file with nlink names, all sharing ino.
func hardlink(name string, ino uint64, nlink uint32, alloc, size int64) *fent {
	return &fent{d: fsx.Detail{
		Name: name, Type: unix.S_IFREG, Dev: testDev, Ino: ino,
		Nlink: nlink, Alloc: alloc, Size: size, HaveFile: true, HaveFlags: true,
	}}
}

func (b *builder) link(name string, alloc, size int64) *fent {
	return &fent{d: fsx.Detail{
		Name: name, Type: unix.S_IFLNK, Dev: testDev, Ino: b.next(),
		Nlink: 1, Alloc: alloc, Size: size, HaveFile: true,
	}}
}

type fakeSrc struct {
	name string
	root *fent
	open atomic.Int64 // folders open now
}

func (s *fakeSrc) Name() string { return s.name }

func (s *fakeSrc) Root() (Folder, error) {
	s.open.Add(1)
	return &fakeFolder{s: s, e: s.root}, nil
}

type fakeFolder struct {
	s      *fakeSrc
	e      *fent
	closed bool
}

func (f *fakeFolder) Identity() (uint64, uint64, error) {
	if f.e.swap {
		return f.e.d.Dev, f.e.d.Ino + 1000000, nil
	}
	return f.e.d.Dev, f.e.d.Ino, nil
}

func (f *fakeFolder) List() ([]fsx.Detail, error) {
	if f.e.listErr != nil {
		return nil, f.e.listErr
	}
	out := make([]fsx.Detail, len(f.e.kids))
	for i, k := range f.e.kids {
		out[i] = k.d
	}
	return out, nil
}

func (f *fakeFolder) find(name string) *fent {
	for _, k := range f.e.kids {
		if k.d.Name == name {
			return k
		}
	}
	return nil
}

func (f *fakeFolder) IsPackage(name string) bool {
	k := f.find(name)
	return k != nil && k.pkg
}

func (f *fakeFolder) OpenDir(name string) (Folder, error) {
	k := f.find(name)
	if k == nil || k.d.Type != unix.S_IFDIR {
		return nil, fmt.Errorf("fake: no folder %q", name)
	}
	if k.onOpen != nil {
		k.onOpen()
	}
	if k.openErr != nil {
		return nil, k.openErr
	}
	f.s.open.Add(1)
	return &fakeFolder{s: f.s, e: k}, nil
}

func (f *fakeFolder) OwnAlloc(name string) (int64, bool) {
	if name == "" {
		return f.e.own, true
	}
	k := f.find(name)
	if k == nil {
		return 0, false
	}
	return k.own, true
}

func (f *fakeFolder) Close() error {
	if !f.closed {
		f.closed = true
		f.s.open.Add(-1)
	}
	return nil
}

// checkSums asserts the tree's shape and that its totals add up: every node
// with children has the sum of its children (a test that gives a folder own
// blocks does not use it), and when the tree was not capped a childless folder is empty.
func checkSums(t *testing.T, r Result, src *fakeSrc) {
	t.Helper()
	if src != nil && src.open.Load() != 0 {
		t.Errorf("%d folders left open", src.open.Load())
	}
	if len(r.Nodes) == 0 || r.Nodes[0].ID != 1 || r.Nodes[0].Parent != 0 {
		t.Fatalf("no root: %+v", r.Nodes)
	}
	type sum struct {
		onDisk, logical, cloud int64
		n                      int
	}
	sums := map[int]*sum{}
	for i, n := range r.Nodes {
		if n.ID != i+1 {
			t.Fatalf("node %d has id %d", i+1, n.ID)
		}
		if i == 0 {
			continue
		}
		if n.Parent < 1 || n.Parent >= n.ID {
			t.Fatalf("node %d has parent %d", n.ID, n.Parent)
		}
		s := sums[n.Parent]
		if s == nil {
			s = &sum{}
			sums[n.Parent] = s
		}
		s.onDisk += n.OnDisk
		s.logical += n.Logical
		s.cloud += n.Cloud
		s.n++
		if s.n > 1 {
			prev := r.Nodes[i-1]
			if prev.Parent != n.Parent {
				t.Fatalf("children of %d are not together", n.Parent)
			}
			if prev.OnDisk < n.OnDisk || (prev.OnDisk == n.OnDisk && prev.Name >= n.Name) {
				t.Errorf("children of %d not sorted: %q %d before %q %d", n.Parent, prev.Name, prev.OnDisk, n.Name, n.OnDisk)
			}
		}
	}
	for _, n := range r.Nodes {
		s := sums[n.ID]
		if s == nil {
			if n.Kind == KindFolder && !r.Capped && !n.Partial && (n.OnDisk != 0 || n.Logical != 0 || n.Cloud != 0) {
				t.Errorf("childless folder %q has sizes %+v", n.Name, n)
			}
			continue
		}
		if n.Kind != KindFolder {
			t.Errorf("%s %q has children", n.Kind, n.Name)
		}
		if s.onDisk != n.OnDisk || s.logical != n.Logical || s.cloud != n.Cloud {
			t.Errorf("%q: sizes %d/%d/%d, children add to %d/%d/%d",
				n.Name, n.OnDisk, n.Logical, n.Cloud, s.onDisk, s.logical, s.cloud)
		}
	}
}
