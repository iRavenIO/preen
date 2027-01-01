// Package dupes finds files with equal content.
//
// It is the hasher only: the caller walks the folder and hands over
// candidates, each with the folder handle it was listed in. The package
// narrows them in four steps: hard links folded, grouped by logical size,
// compared by the SHA-256 of the first and last 64 KiB, then by the SHA-256 of
// the whole file. Files that share a clone id are equal by construction and
// are not read twice.
//
// File contents are read only here and only under these rules: each file is
// opened by handle relative to its folder, read-only, with no link followed;
// fstat must show the scanned identity, a regular file and no dataless flag
// before the first read; reads bypass the file cache, run at utility I/O
// priority, one file at a time, in 1 MiB blocks, under the process policies
// (fsx.ApplyProcessPolicies); a read error drops the file; the run can be
// cancelled between blocks; at most 1 TB is read. A file that changes while
// it is read, or since it was scanned, is dropped and never reported equal.
// Hashes stay inside Run: a group carries an opaque id and no hash.
package dupes

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"sort"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/fsx"
)

const (
	// MinSize is the smallest logical size that is compared: 100 KB, in the
	// decimal units.
	MinSize int64 = 100_000
	// MaxBytes is the most that one run reads: 1 TB, decimal.
	MaxBytes int64 = 1_000_000_000_000
	// BlockSize is the size of one read.
	BlockSize = 1 << 20
	// EdgeSize is the length of the head and of the tail that are hashed
	// first. A file of at most twice this is read whole at that step.
	EdgeSize = 64 << 10
)

// Candidate is one file the walk found. Every field except Tag comes from the
// walk (fsx.Detail) and is checked again against fstat before a read.
type Candidate struct {
	Folder Folder // the folder the file was listed in
	Name   string // one component, never a path
	Tag    any    // the caller's own reference; never read here

	Dev   uint64
	Ino   uint64
	Type  uint32 // S_IFREG for a regular file
	Size  int64  // logical size
	Mtime time.Time
	Birth time.Time // zero when not known; checked only when set

	HaveFlags bool   // the walk returned the BSD flags
	Flags     uint32 // valid when HaveFlags
	CloneID   uint64 // valid when HaveClone
	HaveClone bool

	InPackage bool // inside a package: packages are not compared
	Hidden    bool // hidden: not compared
}

// FromDetail builds a candidate from a walked entry. The caller sets InPackage
// and Hidden, which the walk decides.
func FromDetail(f Folder, d fsx.Detail) Candidate {
	c := Candidate{
		Folder: f, Name: d.Name, Type: d.Type, Dev: d.Dev, Ino: d.Ino, Mtime: d.Mtime,
		HaveFlags: d.HaveFlags, Flags: d.Flags, CloneID: d.CloneID, HaveClone: d.HaveClone,
	}
	if d.HaveFile {
		c.Size = d.Size
	} else {
		c.Type = unix.S_IFMT // size not known: never a candidate
	}
	return c
}

// Options set the bounds of one run. RootDev must be set; the other zero values take the defaults.
type Options struct {
	// RootDev is the device of the folder picked. Files of another device are
	// left out. It has no default: zero leaves everything out.
	RootDev uint64
	// MinSize and MaxBytes default to the package constants.
	MinSize  int64
	MaxBytes int64
	// Progress is called after every block read, and once at the end with nothing
	// left when something was read.
	Progress func(Progress)

	// Seams for tests; nil means the real thing.
	Policies func() error                       // default fsx.ApplyProcessPolicies
	Priority func() (restore func(), err error) // default utility I/O priority
}

// Progress is the state of the run: bytes read so far and an upper bound of the
// bytes still to read.
type Progress struct {
	Read int64
	Left int64
}

// Member is one file of a group. CloneClass is zero, or a number shared by the
// members of the group that share a clone id.
type Member struct {
	Candidate
	CloneClass int
	order      int // position in the input
}

// Group is a set of files with equal size and equal content. Id is opaque and
// changes with every run.
type Group struct {
	ID    string
	Size  int64
	Files []Member
}

// Notes count what the run left out or could not do. Nothing is cut silently.
type Notes struct {
	Candidates    int // handed over
	Compared      int // candidates that passed the rules of prepare
	TooSmall      int
	NotRegular    int
	Dataless      int // dataless, or flags not known: never read
	Package       int
	Hidden        int
	OtherDevice   int
	HardLinks     int // links folded into another candidate
	ReadErrors    int // dropped: a read or open failed
	Changed       int // dropped: not the scanned file, or changed while read
	ClonesNotRead int // files whose content was taken from a clone, not read
	ResourceFork  int // left out: the file has a resource fork, which is not compared
	BytesRead     int64
	CapReached    bool // the 1 TB bound stopped the run
	Cancelled     bool
}

// Result is what Run found. Groups are sorted by size, largest first.
type Result struct {
	Groups []Group
	Notes  Notes
}

// Errors that drop a file.
var (
	errChanged  = errors.New("dupes: file is not the one scanned, or changed")
	errDataless = errors.New("dupes: file is dataless")
	errCap      = errors.New("dupes: read cap reached")
	errFork     = errors.New("dupes: file has a resource fork")
)

// Run compares the candidates. It returns an error, and no groups, when the
// run is cancelled (a cancelled scan makes no plan) or cannot start under its
// rules. A cap stop is not an error: the groups already complete are kept and
// Notes.CapReached is set.
func Run(ctx context.Context, cands []Candidate, o Options) (Result, error) {
	if o.MinSize <= 0 {
		o.MinSize = MinSize
	}
	if o.MaxBytes <= 0 {
		o.MaxBytes = MaxBytes
	}
	pol := o.Policies
	if pol == nil {
		pol = fsx.ApplyProcessPolicies
	}
	if err := pol(); err != nil {
		return Result{}, err
	}
	prio := o.Priority
	if prio == nil {
		prio = utilityPriority
	}
	restore, err := prio()
	if err != nil {
		return Result{}, err
	}
	defer restore()

	var salt [16]byte
	if _, err := rand.Read(salt[:]); err != nil {
		return Result{}, err
	}
	r := &runner{ctx: ctx, o: o, salt: salt}
	r.notes.Candidates = len(cands)
	classes := r.prepare(cands)
	err = r.compare(classes)

	res := Result{Notes: r.notes}
	res.Notes.BytesRead = r.read
	switch {
	case errors.Is(err, errCap):
		res.Notes.CapReached = true
		res.Groups = r.groups
	case err != nil:
		res.Notes.Cancelled = errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
		return res, err
	default:
		res.Groups = r.groups
	}
	// A file that differs in its first bytes is not read on, so the last block
	// does not end the count.
	if o.Progress != nil && r.read > 0 {
		o.Progress(Progress{Read: r.read})
	}
	sort.SliceStable(res.Groups, func(i, j int) bool {
		a, b := res.Groups[i], res.Groups[j]
		if a.Size != b.Size {
			return a.Size > b.Size
		}
		return a.Files[0].order < b.Files[0].order
	})
	return res, nil
}

type runner struct {
	ctx    context.Context
	o      Options
	salt   [16]byte
	buf    []byte
	notes  Notes
	read   int64
	groups []Group

	// progress: planned bytes of the size groups not yet started, and of the
	// current one with what it has read so far.
	future, cur, curRead int64
}

// item is a candidate with its position in the input.
type item struct {
	Candidate
	order int
}

// class is a set of candidates with one clone id: equal by construction. The
// first one is read for all.
type class struct {
	members []item
}

func (c *class) rep() *item { return &c.members[0] }

func (r *runner) prepare(cands []Candidate) []*class {
	type key struct{ a, b uint64 }
	seen := map[key]bool{}
	byClone := map[key]*class{}
	var out []*class
	for i, c := range cands {
		switch {
		case c.Folder == nil || c.Type != unix.S_IFREG:
			r.notes.NotRegular++
			continue
		case c.Dev != r.o.RootDev:
			r.notes.OtherDevice++
			continue
		case c.InPackage:
			r.notes.Package++
			continue
		case c.Hidden:
			r.notes.Hidden++
			continue
		case !c.HaveFlags || c.Flags&unix.SF_DATALESS != 0:
			r.notes.Dataless++
			continue
		case c.Size < r.o.MinSize:
			r.notes.TooSmall++
			continue
		}
		k := key{c.Dev, c.Ino}
		if seen[k] {
			r.notes.HardLinks++
			continue
		}
		seen[k] = true
		r.notes.Compared++
		it := item{c, i}
		if c.HaveClone && c.CloneID != 0 { // an id of 0 is never trusted
			ck := key{c.Dev, c.CloneID}
			if cl := byClone[ck]; cl != nil && cl.rep().Size == c.Size {
				cl.members = append(cl.members, it)
				continue
			}
			cl := &class{members: []item{it}}
			byClone[ck] = cl
			out = append(out, cl)
			continue
		}
		out = append(out, &class{members: []item{it}})
	}
	return out
}

func planned(size int64) int64 {
	if size > 2*EdgeSize {
		return size + 2*EdgeSize
	}
	return size
}

func (r *runner) compare(classes []*class) error {
	bySize := map[int64][]*class{}
	for _, c := range classes {
		bySize[c.rep().Size] = append(bySize[c.rep().Size], c)
	}
	var sizes []int64
	for s, cs := range bySize {
		n := 0
		for _, c := range cs {
			n += len(c.members)
		}
		if n < 2 { // a size seen once is dropped
			continue
		}
		sizes = append(sizes, s)
		if len(cs) > 1 {
			r.future += int64(len(cs)) * planned(s)
		}
	}
	// Largest first: the groups that free the most are complete first.
	sort.Slice(sizes, func(i, j int) bool { return sizes[i] > sizes[j] })
	for _, s := range sizes {
		cs := bySize[s]
		if len(cs) > 1 {
			r.future -= int64(len(cs)) * planned(s)
		}
		r.cur, r.curRead = 0, 0
		if err := r.sizeGroup(s, cs); err != nil {
			return err
		}
	}
	return nil
}

type digest [sha256.Size]byte

// trust checks every member of a class of clones on its open handle, before
// anything is hashed: the identity, size and times of the scan, the clone id
// read again after a sync and an id other than 0. A
// member that fails the file checks is dropped and counted. A member that is
// the scanned file but whose clone id cannot be trusted is read like any other
// file, as a class of its own.
func (r *runner) trust(cs []*class) ([]*class, error) {
	var out []*class
	for _, c := range cs {
		if len(c.members) < 2 {
			out = append(out, c)
			continue
		}
		var ok []item
		for _, m := range c.members {
			if err := r.ctx.Err(); err != nil {
				return nil, err
			}
			f, st, synced, err := r.openSynced(&m)
			if err != nil {
				r.count(err)
				continue
			}
			f.Close()
			if synced && st.HaveClone && st.CloneID != 0 {
				ok = append(ok, m)
			} else {
				out = append(out, &class{members: []item{m}})
			}
		}
		if len(ok) > 0 {
			out = append(out, &class{members: ok})
		}
	}
	return out, nil
}

func files(cs []*class) int {
	n := 0
	for _, c := range cs {
		n += len(c.members)
	}
	return n
}

func (r *runner) sizeGroup(size int64, cs []*class) error {
	cs, err := r.trust(cs)
	if err != nil {
		return err
	}
	if files(cs) < 2 {
		return nil
	}
	if len(cs) > 1 {
		r.cur = int64(len(cs)) * planned(size)
	}
	// Step 4: head and tail. Only when more than one class could differ.
	partial := map[digest][]*class{}
	full := map[*class]digest{}
	if len(cs) == 1 {
		partial[digest{}] = cs
	} else {
		for _, c := range cs {
			var d digest
			var whole bool
			err := r.hashClass(c, func(it *item) (e error) { d, whole, e = r.edgeHash(it); return })
			if err == errClassGone {
				continue
			}
			if err != nil {
				return err
			}
			partial[d] = append(partial[d], c)
			if whole {
				full[c] = d
			}
		}
	}
	// Step 5: the whole file, for keys seen more than once.
	var keys []digest
	for k := range partial {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return string(keys[i][:]) < string(keys[j][:]) })
	for _, k := range keys {
		bucket := partial[k]
		if files(bucket) < 2 {
			continue
		}
		byFull := map[digest][]*class{}
		if len(bucket) == 1 {
			byFull[k] = bucket
		} else {
			for _, c := range bucket {
				d, ok := full[c]
				if !ok {
					err := r.hashClass(c, func(it *item) (e error) { d, e = r.fullHash(it); return })
					if err == errClassGone {
						continue
					}
					if err != nil {
						return err
					}
				}
				byFull[d] = append(byFull[d], c)
			}
		}
		for d, cls := range byFull {
			r.emit(size, d, cls)
		}
	}
	return nil
}

// emit makes a group of the classes of one full hash. Every member is opened
// and checked again here, the ones that were hashed too, so a file that changed
// after its hash is left out. A clone member that is not the representative is
// counted as not read.
func (r *runner) emit(size int64, d digest, cls []*class) {
	var members []item
	var classNo []int
	cloned := 0
	for i, c := range cls {
		for j, m := range c.members {
			f, _, synced, err := r.openSynced(&m)
			if err != nil {
				r.count(err)
				continue
			}
			f.Close()
			// Without the sync the clone id proves nothing, and a member
			// of a set of clones may not have been read.
			if !synced && len(c.members) > 1 {
				r.notes.ReadErrors++
				continue
			}
			if j > 0 {
				cloned++
			}
			members = append(members, m)
			classNo = append(classNo, i)
		}
	}
	if len(members) < 2 {
		return
	}
	r.notes.ClonesNotRead += cloned
	idx := make([]int, len(members))
	for i := range idx {
		idx[i] = i
	}
	sort.Slice(idx, func(a, b int) bool { return members[idx[a]].order < members[idx[b]].order })
	count := map[int]int{}
	for _, n := range classNo {
		count[n]++
	}
	no := map[int]int{}
	g := Group{Size: size}
	for _, i := range idx {
		m := Member{Candidate: members[i].Candidate, order: members[i].order}
		if count[classNo[i]] > 1 {
			if _, ok := no[classNo[i]]; !ok {
				no[classNo[i]] = len(no) + 1
			}
			m.CloneClass = no[classNo[i]]
		}
		g.Files = append(g.Files, m)
	}
	// The id is opaque: salted, and without the hash itself in a form that
	// could be compared between runs or with another file.
	h := sha256.New()
	h.Write(r.salt[:])
	h.Write(d[:])
	var b [24]byte
	binary.BigEndian.PutUint64(b[0:], uint64(size))
	binary.BigEndian.PutUint64(b[8:], g.Files[0].Dev)
	binary.BigEndian.PutUint64(b[16:], g.Files[0].Ino)
	h.Write(b[:])
	g.ID = hex.EncodeToString(h.Sum(nil)[:12])
	r.groups = append(r.groups, g)
}
