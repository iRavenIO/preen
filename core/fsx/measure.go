package fsx

import (
	"context"
	"time"

	"golang.org/x/sys/unix"
)

// Usage is what Measure found.
type Usage struct {
	OnDisk  int64     // allocated bytes that removal would free
	Nominal int64     // logical bytes
	Newest  time.Time // newest modification time among the entries seen
	Partial bool      // something could not be read
	Entries int64     // entries seen, the item itself included
	Refused bool      // an entry name was refused by the caller's test
}

// bulkWalk selects the walker. The plain walker is kept so that tests can
// compare it with the bulk one on the same tree.
var bulkWalk = true

// maxDepth bounds the recursion, and with it the number of open handles.
const maxDepth = 512

// Measure sizes the file, link or folder called name inside d. A symbolic
// link counts as itself and is never followed. Entries on another device
// than d are skipped. refuse may be nil; when it returns true for name or
// for any entry met in the walk, the walk stops and Usage.Refused is set.
// A cancelled ctx stops the walk with ctx.Err().
func (d *Dir) Measure(ctx context.Context, name string, refuse func(name string) bool) (Usage, error) {
	return d.measure(ctx, name, refuse, bulkWalk)
}

type linkInfo struct {
	nlink uint32
	seen  uint32
	alloc int64
}

type walker struct {
	ctx    context.Context
	refuse func(string) bool
	dev    uint64
	bulk   bool
	buf    []byte
	links  map[uint64]*linkInfo
	u      Usage
	stop   bool // refused: unwind at once
}

// info is one entry, as either walker sees it.
type info struct {
	name     string
	mode     uint32 // S_IFMT bits
	dev      uint64
	ino      uint64
	mtime    time.Time
	nlink    uint32
	alloc    int64
	size     int64
	haveFile bool // nlink, alloc and size are set
}

func infoFromStat(name string, st *unix.Stat_t) info {
	return info{
		name:     name,
		mode:     uint32(st.Mode) & unix.S_IFMT,
		dev:      uint64(uint32(st.Dev)),
		ino:      st.Ino,
		mtime:    time.Unix(int64(st.Mtim.Sec), int64(st.Mtim.Nsec)),
		nlink:    uint32(st.Nlink),
		alloc:    st.Blocks * 512,
		size:     st.Size,
		haveFile: true,
	}
}

func (d *Dir) measure(ctx context.Context, name string, refuse func(string) bool, bulk bool) (Usage, error) {
	if err := checkName(name); err != nil {
		return Usage{}, err
	}
	if err := ctx.Err(); err != nil {
		return Usage{}, err
	}
	self, err := d.Identity()
	if err != nil {
		return Usage{}, err
	}
	_, st, err := d.Lstat(name)
	if err != nil {
		return Usage{}, err
	}
	w := &walker{ctx: ctx, refuse: refuse, dev: self.Dev, bulk: bulk, links: map[uint64]*linkInfo{}}
	if bulk {
		w.buf = make([]byte, 128<<10)
	}
	if refuse != nil && refuse(name) {
		return Usage{Refused: true}, nil
	}
	it := infoFromStat(name, &st)
	if it.dev != w.dev {
		return Usage{}, nil
	}
	w.u.Entries = 1
	w.u.Newest = it.mtime
	switch it.mode {
	case unix.S_IFDIR:
		fd, err := openDirAt(d.fd, name)
		if err != nil {
			w.u.Partial = true
			break
		}
		var got unix.Stat_t
		if unix.Fstat(fd, &got) != nil || got.Ino != it.ino || uint64(uint32(got.Dev)) != it.dev {
			// The name now leads somewhere else than the Lstat saw.
			unix.Close(fd)
			w.u.Partial = true
			break
		}
		err = w.walk(fd, 1)
		unix.Close(fd)
		if err != nil {
			return w.result(), err
		}
	case unix.S_IFLNK:
		w.addFile(it.ino, 1, it.alloc, it.size)
	case unix.S_IFREG:
		w.addFile(it.ino, it.nlink, it.alloc, it.size)
	}
	return w.result(), nil
}

// result settles the hard links: a file counts on disk only when every one
// of its links was seen inside the item.
func (w *walker) result() Usage {
	for _, l := range w.links {
		if l.seen >= l.nlink {
			w.u.OnDisk += l.alloc
		}
	}
	return w.u
}

// addFile accounts for one regular file or link.
func (w *walker) addFile(ino uint64, nlink uint32, alloc, size int64) {
	if nlink <= 1 {
		w.u.OnDisk += alloc
		w.u.Nominal += size
		return
	}
	l := w.links[ino]
	if l == nil {
		l = &linkInfo{nlink: nlink, alloc: alloc}
		w.links[ino] = l
		w.u.Nominal += size
	}
	l.seen++
}

// walk measures the folder open as fd. The caller closes fd.
func (w *walker) walk(fd int, depth int) error {
	if err := w.ctx.Err(); err != nil {
		return err
	}
	if depth > maxDepth {
		w.u.Partial = true
		return nil
	}
	var subs []info
	var err error
	if w.bulk {
		subs, err = w.listBulk(fd)
	} else {
		subs, err = w.listPlain(fd)
	}
	if err != nil {
		return err
	}
	for _, s := range subs {
		if w.stop {
			return nil
		}
		if err := w.ctx.Err(); err != nil {
			return err
		}
		nfd, err := openDirAt(fd, s.name)
		if err != nil {
			w.u.Partial = true
			continue
		}
		var got unix.Stat_t
		if unix.Fstat(nfd, &got) != nil || got.Ino != s.ino || uint64(uint32(got.Dev)) != s.dev {
			unix.Close(nfd)
			w.u.Partial = true
			continue
		}
		err = w.walk(nfd, depth+1)
		unix.Close(nfd)
		if err != nil {
			return err
		}
	}
	return nil
}

// handle accounts for one entry seen in the folder open as fd. It returns
// the entry when it is a folder to descend into.
func (w *walker) handle(fd int, it info) (sub bool) {
	if w.refuse != nil && w.refuse(it.name) {
		w.u.Refused = true
		w.stop = true
		return false
	}
	if it.dev != w.dev {
		return false
	}
	w.u.Entries++
	if it.mtime.After(w.u.Newest) {
		w.u.Newest = it.mtime
	}
	switch it.mode {
	case unix.S_IFDIR:
		return true
	case unix.S_IFLNK:
		if !it.haveFile || w.bulk {
			// The bulk call is not trusted for links: ask the file system.
			var st unix.Stat_t
			if err := eintr(func() error { return unix.Fstatat(fd, it.name, &st, unix.AT_SYMLINK_NOFOLLOW) }); err != nil {
				w.u.Partial = true
				return false
			}
			it = infoFromStat(it.name, &st)
		}
		w.addFile(it.ino, 1, it.alloc, it.size)
	case unix.S_IFREG:
		if !it.haveFile {
			var st unix.Stat_t
			if err := eintr(func() error { return unix.Fstatat(fd, it.name, &st, unix.AT_SYMLINK_NOFOLLOW) }); err != nil {
				w.u.Partial = true
				return false
			}
			it = infoFromStat(it.name, &st)
			if it.mode != unix.S_IFREG {
				// Replaced while we looked: count nothing for it.
				w.u.Partial = true
				return false
			}
		}
		w.addFile(it.ino, it.nlink, it.alloc, it.size)
	}
	return false
}

// listPlain reads the folder with a directory listing and one fstatat per
// entry. It returns the sub-folders to descend into.
func (w *walker) listPlain(fd int) ([]info, error) {
	rfd, err := openDirAt(fd, ".")
	if err != nil {
		w.u.Partial = true
		return nil, nil
	}
	names, err := readNames(rfd)
	if err != nil {
		w.u.Partial = true
	}
	var subs []info
	for i, name := range names {
		if i%256 == 0 {
			if err := w.ctx.Err(); err != nil {
				return nil, err
			}
		}
		if w.stop {
			return nil, nil
		}
		var st unix.Stat_t
		if err := eintr(func() error { return unix.Fstatat(fd, name, &st, unix.AT_SYMLINK_NOFOLLOW) }); err != nil {
			if w.refuse != nil && w.refuse(name) {
				w.u.Refused, w.stop = true, true
				return nil, nil
			}
			w.u.Partial = true
			w.u.Entries++
			continue
		}
		it := infoFromStat(name, &st)
		if w.handle(fd, it) {
			subs = append(subs, it)
		}
	}
	return subs, nil
}
