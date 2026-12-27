package dupes

import (
	"crypto/sha256"
	"fmt"
	"io"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

const testDev = 7

var t0 = time.Unix(1700000000, 0)

// body is generated content: seed picks the pattern, flips change single bytes.
type body struct {
	seed  byte
	flips map[int64]byte
}

func (b body) at(i int64) byte {
	v := byte(i*31+i>>9) + b.seed*17
	if x, ok := b.flips[i]; ok {
		v ^= x
	}
	return v
}

func (b body) fill(p []byte, off int64) {
	for i := range p {
		p[i] = b.at(off + int64(i))
	}
}

func (b body) sum(size int64) [32]byte {
	h := sha256.New()
	buf := make([]byte, 4096)
	for off := int64(0); off < size; off += int64(len(buf)) {
		n := int64(len(buf))
		if size-off < n {
			n = size - off
		}
		b.fill(buf[:n], off)
		h.Write(buf[:n])
	}
	var d [32]byte
	h.Sum(d[:0])
	return d
}

// ffile is one file of the fake disk. All fields are guarded by fs.mu.
type ffile struct {
	st      Stat
	body    body
	openErr error
	readErr error
	noCache error
	syncErr error
	// onSync runs, with the lock held, at a sync of the handle.
	onSync func(f *ffile)
	// onRead runs, with the lock held, when a read covers [off, off+n).
	onRead func(f *ffile, off, n int64)
	fired  bool
	// extra: bytes readable past the size fstat reports (a write that fstat does
	// not show yet).
	extra int64
	// short: bytes that fstat counts but that are not there when read.
	short int64
}

type fakeFS struct {
	t     *testing.T
	mu    sync.Mutex
	files map[string]*ffile
	bytes int64
	maxN  int
	reads int
	opens int
	log   []string
}

func newFS(t *testing.T) *fakeFS { return &fakeFS{t: t, files: map[string]*ffile{}} }

func (fs *fakeFS) add(name string, ino uint64, size int64, b body) *ffile {
	f := &ffile{st: Stat{Dev: testDev, Ino: ino, Type: unix.S_IFREG, Size: size, Mtime: t0, Birth: t0}, body: b}
	fs.files[name] = f
	return f
}

func (fs *fakeFS) cand(name string) Candidate {
	f := fs.files[name]
	return Candidate{
		Folder: fs, Name: name, Dev: f.st.Dev, Ino: f.st.Ino, Type: unix.S_IFREG, Size: f.st.Size,
		Mtime: f.st.Mtime, Birth: f.st.Birth, HaveFlags: true, Flags: f.st.Flags, Tag: name,
		HaveClone: f.st.HaveClone, CloneID: f.st.CloneID,
	}
}

// setClone gives the files one clone id, as fstat on the handle will show.
func (fs *fakeFS) setClone(id uint64, names ...string) {
	for _, n := range names {
		fs.files[n].st.HaveClone, fs.files[n].st.CloneID = true, id
	}
}

func (fs *fakeFS) cands(names ...string) []Candidate {
	var out []Candidate
	for _, n := range names {
		out = append(out, fs.cand(n))
	}
	return out
}

func (fs *fakeFS) OpenFile(name string) (File, error) {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	fs.opens++
	f := fs.files[name]
	if f == nil {
		return nil, fmt.Errorf("no such file %s", name)
	}
	if f.openErr != nil {
		return nil, f.openErr
	}
	return &fhandle{fs: fs, name: name, f: f, wasDataless: f.st.Dataless()}, nil
}

type fhandle struct {
	fs          *fakeFS
	name        string
	f           *ffile
	nocache     bool
	wasDataless bool
}

func (h *fhandle) Stat() (Stat, error) {
	h.fs.mu.Lock()
	defer h.fs.mu.Unlock()
	return h.f.st, nil
}

// Sync writes out what a memory map changed: after it the file has the state
// of onSync.
func (h *fhandle) Sync() error {
	h.fs.mu.Lock()
	defer h.fs.mu.Unlock()
	if h.f.syncErr != nil {
		return h.f.syncErr
	}
	if h.f.onSync != nil {
		h.f.onSync(h.f)
	}
	return nil
}

func (h *fhandle) NoCache() error {
	h.fs.mu.Lock()
	defer h.fs.mu.Unlock()
	if h.f.noCache != nil {
		return h.f.noCache
	}
	h.nocache = true
	return nil
}

func (h *fhandle) ReadAt(p []byte, off int64) (int, error) {
	fs := h.fs
	fs.mu.Lock()
	defer fs.mu.Unlock()
	if !h.nocache {
		fs.t.Errorf("%s: read before F_NOCACHE", h.name)
	}
	if h.wasDataless {
		fs.t.Errorf("%s: read of a dataless file", h.name)
		return 0, io.ErrUnexpectedEOF
	}
	if h.f.st.Dataless() { // evicted after the open: the policy makes the read fail
		return 0, unix.EDEADLK
	}
	if len(p) > fs.maxN {
		fs.maxN = len(p)
	}
	if h.f.readErr != nil {
		return 0, h.f.readErr
	}
	size := h.f.st.Size
	size += h.f.extra - h.f.short
	if off >= size {
		return 0, io.EOF
	}
	n := int64(len(p))
	if off+n > size {
		n = size - off
	}
	if h.f.onRead != nil && n > 0 {
		h.f.onRead(h.f, off, n)
	}
	h.f.body.fill(p[:n], off)
	fs.bytes += n
	fs.reads++
	if n < int64(len(p)) {
		return int(n), io.EOF
	}
	return int(n), nil
}

func (h *fhandle) Close() error { return nil }

// opts returns options with the real policy and priority calls replaced.
func testOpts() Options {
	return Options{
		RootDev:  testDev,
		MinSize:  1000,
		Policies: func() error { return nil },
		Priority: func() (func(), error) { return func() {}, nil },
	}
}

// names returns the sorted tag lists of the groups, one string per group.
func names(res Result) []string {
	var out []string
	for _, g := range res.Groups {
		s := ""
		for _, m := range g.Files {
			s += m.Tag.(string) + ","
		}
		out = append(out, s)
	}
	return out
}
