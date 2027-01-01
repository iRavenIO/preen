// Package sizes walks one folder once, by handle, and builds a tree of sizes
// on disk. It only measures: it removes nothing,
// reads no file contents and writes nothing.
//
// Everything below the folder is measured, hidden entries, ~/Library and
// packages included, so the sizes add up. Packages are leaves. Per folder the
// largest children are kept and the rest is folded into one "smaller" node;
// the whole tree is bounded by a node cap.
package sizes

import (
	"context"
	"runtime"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/fsx"
	"github.com/iRavenIO/preen/core/paths"
	"github.com/iRavenIO/preen/core/pkgdir"
)

// Kinds of node.
const (
	KindFolder  = "folder"
	KindPackage = "package"
	KindFile    = "file"
	KindSmaller = "smaller"
)

// Node is one entry of the tree.
type Node struct {
	ID      int    // 1 is the root; ids are given in the order nodes are made
	Parent  int    // 0 for the root
	Name    string // one path component; the root carries the folder's base name
	Kind    string // "folder", "package", "file", "smaller"
	OnDisk  int64  // size on disk of everything below, the node included
	Logical int64
	Cloud   int64 // logical size of dataless files below it; not part of OnDisk
	Entries int64 // files and folders below it (a file is 1); for "smaller": how many children it stands for
	Partial bool  // something below could not be read: sizes are "at least"
	// Holds says what the node is or holds, at any depth, that keeps it out of
	// the Trash. Newest is the latest change or date added below it.
	Holds  Holds
	Newest time.Time
}

// Holds are the marks a node carries up from everything below it.
type Holds uint8

// The marks.
const (
	HoldsProtected Holds = 1 << iota // a name that is protected wherever it is
	HoldsSynced                      // a sync folder, or one nobody can rule out
	HoldsAppLibrary
	HoldsVM
	HoldsMount // another volume
	HoldsCloud // a file or folder kept in the cloud only
)

// Options bound the tree. A zero field takes its default.
type Options struct {
	MaxChildren int     // default 200
	MinShare    float64 // default 0.005
	MaxNodes    int     // default 250000
}

// Result is the tree.
type Result struct {
	Nodes  []Node // parents before children; children of one parent sorted by OnDisk descending, then Name
	Capped bool   // MaxNodes was reached
	// Dev and Ino identify the root folder that was measured.
	Dev, Ino uint64
}

// Source is the file system the walk reads: the root folder and its name.
type Source interface {
	// Name is the base name of the root folder.
	Name() string
	// Root opens the root folder.
	Root() (Folder, error)
}

// Folder is one open folder. Names are single components, never paths. One
// reader at a time uses a Folder, but several readers use different ones.
type Folder interface {
	// Identity is the device and inode of the open folder.
	Identity() (dev, ino uint64, err error)
	// List lists the folder without following a link, "." and ".." left out.
	// A file or link with HaveFile false has no known size.
	List() ([]fsx.Detail, error)
	// IsPackage says whether the sub-folder called name is a package.
	IsPackage(name string) bool
	// OpenDir opens the sub-folder called name. It must not follow a link.
	OpenDir(name string) (Folder, error)
	// OwnAlloc is the on-disk size of the folder's own entry, what lstat
	// reports for it (blocks times 512), read without following a link. With
	// name "" it is the open folder itself, else the sub-folder called name.
	// ok is false when it cannot be read; the entry then counts 0.
	OwnAlloc(name string) (alloc int64, ok bool)
	Close() error
}

const (
	defMaxChildren = 200
	defMinShare    = 0.005
	defMaxNodes    = 250000

	// maxDepth bounds the recursion and with it the open handles of one reader.
	maxDepth = 512

	// maxReaders is how many folders are read at the same time, or the number
	// of processors when that is smaller. The time goes into the system call
	// that lists a folder, and more readers than processors only wait.
	maxReaders = 8

	progressEvery = 250 * time.Millisecond
)

func (o Options) withDefaults() Options {
	if o.MaxChildren <= 0 {
		o.MaxChildren = defMaxChildren
	}
	if o.MinShare <= 0 {
		o.MinShare = defMinShare
	}
	if o.MaxNodes <= 0 {
		o.MaxNodes = defMaxNodes
	}
	return o
}

// tnode is a node of the tree while it is built.
type tnode struct {
	name    string
	kind    string
	onDisk  int64
	logical int64
	cloud   int64
	entries int64
	partial bool
	holds   Holds
	newest  time.Time
	kids    []*tnode // kept children, sorted, the "smaller" node included
	late    []late   // what settle still has to add, in the order of the listings
}

// late is a child whose size is known only when every folder was read: a file
// with several hard links, or a folder with one somewhere below it. Only the
// first name of such a file, in the order of the listings, carries its size,
// and which name is the first does not depend on the readers.
type late struct {
	t              *tnode
	key            [2]uint64 // device and inode of the file; unused for a folder
	alloc, logical int64
}

func (t *tnode) add(c *tnode) {
	t.onDisk += c.onDisk
	t.logical += c.logical
	t.cloud += c.cloud
	t.entries += c.entries
	if c.partial {
		t.partial = true
	}
	t.holds |= c.holds
	if c.newest.After(t.newest) {
		t.newest = c.newest
	}
}

// standFor adds k to the "smaller" node t. Its marks and its date go along; its
// entries count as one child, or as the children k itself stands for.
func (t *tnode) standFor(k *tnode) {
	n := t.entries + 1
	t.add(k)
	if k.kind != KindSmaller {
		t.entries = n
	}
}

// namer is a Folder that tells app libraries and virtual machines by name.
type namer interface{ Names() pkgdir.Names }

// Classify gives the marks a name alone decides.
func Classify(names pkgdir.Names, name string) Holds {
	var h Holds
	if paths.ProtectedName(name) {
		h |= HoldsProtected
	}
	if names != nil && names.IsAppLibraryName(name) {
		h |= HoldsAppLibrary
	}
	if names != nil && names.IsVMName(name) {
		h |= HoldsVM
	}
	return h
}

type walker struct {
	ctx     context.Context
	opts    Options
	dev     uint64
	slots   chan struct{} // one for each reader at work
	entries atomic.Int64
	bytes   atomic.Int64

	mu       sync.Mutex // guards what follows, and calls of progress
	links    map[[2]uint64]struct{}
	progress func(entries, bytes int64)
	now      func() time.Time
	last     time.Time
}

// now is the clock and readers the number of readers; tests may replace them.
var (
	now     = time.Now
	readers = func() int { return min(maxReaders, runtime.NumCPU()) }
)

// Walk measures the folder src names and returns its tree. A cancelled ctx
// returns ctx.Err() and no result. progress may be nil; it is called at most
// every 250 ms with the running entry count and bytes on disk, never twice at
// the same time. Several folders are read at once; the result is the same as
// with one reader, and no reader is left when Walk returns.
func Walk(ctx context.Context, src Source, opts Options, progress func(entries, bytes int64)) (Result, error) {
	opts = opts.withDefaults()
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	root, err := src.Root()
	if err != nil {
		return Result{}, err
	}
	defer root.Close()
	dev, ino, err := root.Identity()
	if err != nil {
		return Result{}, err
	}
	w := &walker{
		ctx: ctx, opts: opts, dev: dev, links: map[[2]uint64]struct{}{},
		progress: progress, now: now, slots: make(chan struct{}, readers()),
	}
	w.slots <- struct{}{}
	w.last = w.now()
	t := &tnode{name: src.Name(), kind: KindFolder, entries: 1}
	w.entries.Store(1)
	if own, ok := root.OwnAlloc(""); ok {
		t.onDisk = own
		w.bytes.Add(own)
	}
	if err := w.folder(root, t, 1, true); err != nil {
		return Result{}, err
	}
	clear(w.links)
	w.settle(t)
	res := emit(t, opts.MaxNodes)
	res.Dev, res.Ino = dev, ino
	return res, nil
}

func (w *walker) tick() {
	if w.progress == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if n := w.now(); n.Sub(w.last) >= progressEvery {
		w.last = n
		w.progress(w.entries.Load(), w.bytes.Load())
	}
}

// first says whether key was not seen before.
func (w *walker) first(key [2]uint64) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	_, seen := w.links[key]
	w.links[key] = struct{}{}
	return !seen
}

// folder measures the open folder f into t. keep is false inside a package:
// the totals are made but no child is kept. The caller holds a slot, and holds
// it again when folder returns.
func (w *walker) folder(f Folder, t *tnode, depth int, keep bool) error {
	if err := w.ctx.Err(); err != nil {
		return err
	}
	w.tick()
	if depth > maxDepth {
		t.partial = true
		return nil
	}
	list, err := f.List()
	if err != nil {
		t.partial = true
		return nil
	}
	var (
		kids   []*tnode
		later  []late         // the sub-folders and the files with several hard links
		others sync.WaitGroup // the sub-folders that another reader reads
		shared bool           // there is one
	)
	for _, d := range list {
		if d.Unreadable {
			t.partial = true
			continue
		}
		c := &tnode{name: d.Name, kind: KindFile, entries: 1}
		w.entries.Add(1)
		isDir := d.Type == unix.S_IFDIR
		if isDir {
			c.kind = KindFolder
		}
		c.newest = d.Mtime
		if d.Added.After(c.newest) {
			c.newest = d.Added
		}
		if n, ok := f.(namer); ok {
			c.holds |= Classify(n.Names(), d.Name)
		}
		if isDir && (!d.HaveExt || d.SyncRoot()) {
			c.holds |= HoldsSynced
		}
		if d.Dataless() {
			c.holds |= HoldsCloud
		}
		switch {
		case d.Dev != w.dev:
			// Another device: a leaf of size 0.
			c.partial = true
			c.holds |= HoldsMount
			t.add(c)
		case d.Type == unix.S_IFDIR:
			if keep && f.IsPackage(d.Name) {
				c.kind = KindPackage
			}
			// The folder's own entry counts even when it cannot be read.
			if own, ok := f.OwnAlloc(d.Name); ok {
				c.onDisk = own
				w.bytes.Add(own)
			}
			later = append(later, late{t: c})
			if err = w.ctx.Err(); err != nil {
				break
			}
			s := open(f, d)
			if s == nil {
				c.partial = true
				break
			}
			keep := keep && c.kind == KindFolder
			select {
			case w.slots <- struct{}{}:
				shared = true
				others.Go(func() {
					defer func() { <-w.slots }()
					defer s.Close()
					// The only error is the cancel, which is asked for below.
					_ = w.folder(s, c, depth+1, keep)
				})
			default:
				// Every reader is at work, so this one goes on below itself.
				err = w.folder(s, c, depth+1, keep)
				s.Close()
			}
		default:
			if l, linked := w.file(c, d); linked {
				later = append(later, l)
			} else {
				t.add(c)
			}
		}
		if err != nil {
			break
		}
		if keep {
			kids = append(kids, c)
		}
	}
	if shared {
		// A reader that only waits leaves its place to another.
		<-w.slots
		others.Wait()
		w.slots <- struct{}{}
		err = w.ctx.Err()
	}
	if err != nil {
		return err
	}
	for _, l := range later {
		if l.t.kind == KindFile || len(l.t.late) > 0 {
			t.late = append(t.late, l)
		} else {
			t.add(l.t)
		}
	}
	t.kids = kids
	if keep && len(t.late) == 0 {
		t.kids = fold(kids, t.onDisk, w.opts)
	}
	return nil
}

// settle adds to t what waited until every folder was read. One reader does
// it, in the order of the listings.
func (w *walker) settle(t *tnode) {
	if len(t.late) == 0 {
		return
	}
	for _, l := range t.late {
		if l.t.kind != KindFile {
			w.settle(l.t)
		} else if w.first(l.key) {
			l.t.onDisk, l.t.logical = l.alloc, l.logical
		}
		t.add(l.t)
	}
	t.late = nil
	// Inside a package no child is kept.
	if t.kids != nil {
		t.kids = fold(t.kids, t.onDisk, w.opts)
	}
}

// open opens the sub-folder d of f. It returns nil when it cannot be read.
func open(f Folder, d fsx.Detail) Folder {
	if d.Dataless() {
		// Listing a dataless folder would make the system fetch it.
		return nil
	}
	s, err := f.OpenDir(d.Name)
	if err != nil {
		return nil
	}
	dev, ino, err := s.Identity()
	if err != nil || dev != d.Dev || ino != d.Ino {
		// The name now leads somewhere else than the listing saw.
		s.Close()
		return nil
	}
	return s
}

// file measures one entry that is not a folder. The size of a file with several
// hard links is not set but returned with true.
func (w *walker) file(c *tnode, d fsx.Detail) (l late, linked bool) {
	if d.Type == unix.S_IFREG && d.Dataless() {
		c.cloud = d.Size
		return late{}, false
	}
	if !d.HaveFile {
		if d.Type == unix.S_IFREG || d.Type == unix.S_IFLNK {
			c.partial = true
		}
		return late{}, false
	}
	if d.Type == unix.S_IFREG && d.Nlink > 1 {
		l = late{t: c, key: [2]uint64{d.Dev, d.Ino}, alloc: d.Alloc, logical: d.Size}
		if w.first(l.key) {
			w.bytes.Add(d.Alloc)
		}
		return l, true
	}
	c.onDisk = d.Alloc
	c.logical = d.Size
	w.bytes.Add(d.Alloc)
	return late{}, false
}

func less(a, b *tnode) bool {
	if a.onDisk != b.onDisk {
		return a.onDisk > b.onDisk
	}
	return a.name < b.name
}

// fold keeps the MaxChildren largest children and every child of at least
// MinShare of total; the rest becomes one "smaller" node. A child of size 0
// is never kept by its share.
func fold(kids []*tnode, total int64, o Options) []*tnode {
	sort.Slice(kids, func(i, j int) bool { return less(kids[i], kids[j]) })
	n := 0
	for n < len(kids) {
		k := kids[n]
		if n < o.MaxChildren || (k.onDisk > 0 && float64(k.onDisk) >= o.MinShare*float64(total)) {
			n++
			continue
		}
		break
	}
	if n == len(kids) {
		return kids
	}
	s := &tnode{kind: KindSmaller}
	for _, k := range kids[n:] {
		s.standFor(k)
	}
	out := append(kids[:n:n], s)
	sort.SliceStable(out, func(i, j int) bool { return less(out[i], out[j]) })
	return out
}

// emit lays the tree out breadth-first. When the next level does not fit
// under maxNodes as a whole, it is emitted in part: the largest nodes first,
// and for every parent that loses children the rest is folded into that
// parent's "smaller" node. Nothing below a partly emitted level is emitted.
func emit(root *tnode, maxNodes int) Result {
	nodes := []Node{root.node(1, 0)}
	level := []*tnode{root}
	ids := []int{1}
	capped := false
	for len(level) > 0 {
		n := 0
		for _, t := range level {
			n += len(t.kids)
		}
		if n == 0 {
			break
		}
		if len(nodes)+n > maxNodes {
			capped = true
			nodes = emitPart(nodes, level, ids, maxNodes-len(nodes))
			break
		}
		next := make([]*tnode, 0, n)
		nextIDs := make([]int, 0, n)
		for i, t := range level {
			for _, k := range t.kids {
				id := len(nodes) + 1
				nodes = append(nodes, k.node(id, ids[i]))
				next = append(next, k)
				nextIDs = append(nextIDs, id)
			}
		}
		level, ids = next, nextIDs
	}
	return Result{Nodes: nodes, Capped: capped}
}

// emitPart adds part of the level below level to nodes, at most room nodes.
func emitPart(nodes []Node, level []*tnode, ids []int, room int) []Node {
	type cand struct {
		parent int // index into level
		k      *tnode
	}
	var cands []cand
	left := make([]int, len(level)) // kids of each parent not yet taken
	for i, t := range level {
		left[i] = len(t.kids)
		for _, k := range t.kids {
			cands = append(cands, cand{i, k})
		}
	}
	sort.SliceStable(cands, func(a, b int) bool { return less(cands[a].k, cands[b].k) })

	// needs[i]: parent i loses a child and has no kept "smaller" to take it.
	// cost is the taken nodes plus one new "smaller" for each such parent.
	keptSmaller := make([]bool, len(level))
	cost := 0
	for i := range level {
		if left[i] > 0 {
			cost++
		}
	}
	taken := 0
	for taken < len(cands) {
		c := cands[taken]
		i := c.parent
		before := left[i] > 0 && !keptSmaller[i]
		left[i]--
		if c.k.kind == KindSmaller {
			keptSmaller[i] = true
		}
		after := left[i] > 0 && !keptSmaller[i]
		next := cost + 1
		if before && !after {
			next--
		}
		if next > room {
			break
		}
		cost = next
		taken++
	}
	if cost > room {
		return nodes
	}
	// Rebuild the choice per parent.
	keep := make(map[*tnode]bool, taken)
	for _, c := range cands[:taken] {
		keep[c.k] = true
	}
	for i, t := range level {
		var kept []*tnode
		var drop []*tnode
		for _, k := range t.kids {
			if keep[k] {
				kept = append(kept, k)
			} else {
				drop = append(drop, k)
			}
		}
		if len(drop) > 0 {
			var s *tnode
			for _, k := range kept {
				if k.kind == KindSmaller {
					s = k
				}
			}
			if s == nil {
				s = &tnode{kind: KindSmaller}
				kept = append(kept, s)
			} else {
				c := *s
				s = &c
				for j, k := range kept {
					if k.kind == KindSmaller {
						kept[j] = s
					}
				}
			}
			for _, k := range drop {
				s.standFor(k)
			}
			sort.SliceStable(kept, func(a, b int) bool { return less(kept[a], kept[b]) })
		}
		for _, k := range kept {
			nodes = append(nodes, k.node(len(nodes)+1, ids[i]))
		}
	}
	return nodes
}

func (t *tnode) node(id, parent int) Node {
	return Node{
		ID: id, Parent: parent, Name: t.name, Kind: t.kind,
		OnDisk: t.onDisk, Logical: t.logical, Cloud: t.cloud,
		Entries: t.entries, Partial: t.partial, Holds: t.holds, Newest: t.newest,
	}
}
