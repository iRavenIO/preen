package dupes

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/fsx"
)

// open opens the file by handle and checks it before anything is read: it must
// be a regular file with the scanned identity, size and times, and not
// dataless. Then it turns the file cache off for this file.
func (r *runner) open(it *item) (File, Stat, error) {
	f, err := it.Folder.OpenFile(it.Name)
	if err != nil {
		if errors.Is(err, fsx.ErrLink) {
			return nil, Stat{}, fmt.Errorf("%w: %v", errChanged, err)
		}
		return nil, Stat{}, err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, Stat{}, err
	}
	if err := sameFile(&it.Candidate, st); err != nil {
		f.Close()
		return nil, Stat{}, err
	}
	if err := f.NoCache(); err != nil {
		f.Close()
		return nil, Stat{}, fmt.Errorf("dupes: no-cache: %w", err)
	}
	return f, st, nil
}

// openSynced is open followed by a sync and a second look. A change made
// through a shared memory map gives a clone a new clone id, and new times,
// only once it is written out; the sync makes the system do that. synced is
// false when the sync failed: the clone id must then not be trusted.
func (r *runner) openSynced(it *item) (f File, st Stat, synced bool, err error) {
	f, st, err = r.open(it)
	if err != nil {
		return nil, Stat{}, false, err
	}
	if f.Sync() != nil {
		return f, st, false, nil
	}
	st, err = f.Stat()
	if err == nil {
		err = sameFile(&it.Candidate, st)
	}
	if err != nil {
		f.Close()
		return nil, Stat{}, false, err
	}
	return f, st, true, nil
}

func sameFile(c *Candidate, st Stat) error {
	switch {
	case st.Type != unix.S_IFREG:
		return fmt.Errorf("%w: not a regular file", errChanged)
	case st.Dev != c.Dev || st.Ino != c.Ino:
		return fmt.Errorf("%w: identity", errChanged)
	case st.Size != c.Size || !st.Mtime.Equal(c.Mtime):
		return fmt.Errorf("%w: size or time", errChanged)
	case !c.Birth.IsZero() && !st.Birth.Equal(c.Birth):
		return fmt.Errorf("%w: creation time", errChanged)
	case c.HaveClone && c.CloneID != 0 && !(st.HaveClone && st.CloneID == c.CloneID):
		return fmt.Errorf("%w: clone id", errChanged)
	case st.Dataless():
		return errDataless
	case st.Fork:
		return errFork
	}
	return nil
}

// feed reads n bytes at off in blocks into h. The run is cancelled, and the
// cap enforced, before every block.
func (r *runner) feed(h hash.Hash, f File, off, n int64) error {
	if r.buf == nil {
		r.buf = make([]byte, BlockSize)
	}
	for n > 0 {
		if err := r.ctx.Err(); err != nil {
			return err
		}
		want := n
		if want > BlockSize {
			want = BlockSize
		}
		if r.read+want > r.o.MaxBytes {
			return errCap
		}
		got, err := readFullAt(f, r.buf[:want], off)
		r.read += int64(got)
		r.curRead += int64(got)
		if err != nil {
			if errors.Is(err, io.ErrUnexpectedEOF) {
				return fmt.Errorf("%w: shorter than scanned", errChanged)
			}
			return err
		}
		h.Write(r.buf[:want])
		off += want
		n -= want
		if r.o.Progress != nil {
			left := r.cur - r.curRead
			if left < 0 {
				left = 0
			}
			r.o.Progress(Progress{Read: r.read, Left: r.future + left})
		}
	}
	return nil
}

// finish checks that the file is the same after the read as before it, and
// that nothing follows the last byte read.
func (r *runner) finish(f File, before Stat, it *item) error {
	var probe [1]byte
	if n, _ := f.ReadAt(probe[:], before.Size); n > 0 {
		r.read += int64(n) // the probe is a read: it counts in BytesRead
		return fmt.Errorf("%w: longer than scanned", errChanged)
	}
	after, err := f.Stat()
	if err != nil {
		return err
	}
	if err := sameFile(&it.Candidate, after); err != nil {
		return err
	}
	if !statEqual(after, before) {
		return fmt.Errorf("%w: changed while read", errChanged)
	}
	return nil
}

// edgeHash hashes the first and last EdgeSize bytes, or the whole file when it
// is at most twice that (whole is then true and the digest is the full one).
func (r *runner) edgeHash(it *item) (d digest, whole bool, err error) {
	f, st, err := r.open(it)
	if err != nil {
		return d, false, err
	}
	defer f.Close()
	h := sha256.New()
	if st.Size <= 2*EdgeSize {
		whole = true
		err = r.feed(h, f, 0, st.Size)
	} else if err = r.feed(h, f, 0, EdgeSize); err == nil {
		err = r.feed(h, f, st.Size-EdgeSize, EdgeSize)
	}
	if err == nil {
		err = r.finish(f, st, it)
	}
	if err != nil {
		return d, false, err
	}
	h.Sum(d[:0])
	return d, whole, nil
}

// fullHash hashes the whole file.
func (r *runner) fullHash(it *item) (d digest, err error) {
	f, st, err := r.open(it)
	if err != nil {
		return d, err
	}
	defer f.Close()
	h := sha256.New()
	if err = r.feed(h, f, 0, st.Size); err == nil {
		err = r.finish(f, st, it)
	}
	if err != nil {
		return d, err
	}
	h.Sum(d[:0])
	return d, nil
}

// fatal reports an error that ends the run instead of dropping one file.
func (r *runner) fatal(err error) bool {
	return errors.Is(err, errCap) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

func (r *runner) count(err error) {
	switch {
	case errors.Is(err, errDataless):
		r.notes.Dataless++
	case errors.Is(err, errFork):
		r.notes.ResourceFork++
	case errors.Is(err, errChanged), errors.Is(err, fs.ErrNotExist):
		r.notes.Changed++
	default:
		r.notes.ReadErrors++
	}
}

// errClassGone ends a class whose every member failed.
var errClassGone = errors.New("dupes: no member of the class is left")

// hashClass runs fn on the class representative. When the representative
// fails, that one file is counted and dropped and the next member of the class
// takes its place; only a file that really failed is counted.
func (r *runner) hashClass(c *class, fn func(*item) error) error {
	for {
		err := fn(c.rep())
		if err == nil {
			return nil
		}
		if r.fatal(err) {
			return err
		}
		r.count(err)
		c.members = c.members[1:]
		if len(c.members) == 0 {
			return errClassGone
		}
	}
}

func statEqual(a, b Stat) bool {
	return a.Dev == b.Dev && a.Ino == b.Ino && a.Type == b.Type && a.Size == b.Size &&
		a.Mtime.Equal(b.Mtime) && a.Birth.Equal(b.Birth) && a.Flags == b.Flags
}
