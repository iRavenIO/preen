package dupes

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/fsx"
)

// Stat is what fstat says about an open file.
type Stat struct {
	Dev   uint64
	Ino   uint64
	Type  uint32 // mode & S_IFMT
	Size  int64
	Mtime time.Time
	Birth time.Time
	Flags uint32 // BSD flags, including SF_DATALESS

	// CloneID is the clone id read on the open handle (ATTR_CMNEXT_CLONEID),
	// valid when HaveClone.
	CloneID   uint64
	HaveClone bool

	// Fork reports a resource fork with data in it.
	Fork bool
}

// Dataless reports that the file is kept in the cloud only.
func (s Stat) Dataless() bool { return s.Flags&unix.SF_DATALESS != 0 }

// File is one open file. It is the seam between the hasher and the disk: tests
// replace it to count bytes and to refuse a dataless file.
type File interface {
	// Stat is fstat on the open handle.
	Stat() (Stat, error)
	// NoCache asks the system not to keep what is read in the file cache
	// (F_NOCACHE).
	NoCache() error
	// Sync is fsync on the open handle. It writes out changes made through a
	// shared memory map.
	Sync() error
	// ReadAt reads like io.ReaderAt.
	ReadAt(p []byte, off int64) (int, error)
	Close() error
}

// Folder opens files by handle: name is one component of the folder the walk
// listed, never a path.
type Folder interface {
	// OpenFile opens a regular file read-only. It must not follow a link.
	OpenFile(name string) (File, error)
}

// NewFolder wraps an open folder handle. Files are opened with openat on the
// handle, O_NOFOLLOW, and must be regular files.
func NewFolder(d *fsx.Dir) Folder { return dirFolder{d} }

type dirFolder struct{ d *fsx.Dir }

func (f dirFolder) OpenFile(name string) (File, error) {
	of, err := f.d.OpenFile(name)
	if err != nil {
		return nil, err
	}
	return osFile{of}, nil
}

type osFile struct{ f *os.File }

func (o osFile) control(fn func(fd int) error) error {
	rc, err := o.f.SyscallConn()
	if err != nil {
		return err
	}
	var inner error
	if err := rc.Control(func(fd uintptr) { inner = fn(int(fd)) }); err != nil {
		return err
	}
	return inner
}

func (o osFile) Stat() (Stat, error) {
	var st unix.Stat_t
	err := o.control(func(fd int) error {
		for {
			err := unix.Fstat(fd, &st)
			if err != unix.EINTR {
				return err
			}
		}
	})
	if err != nil {
		return Stat{}, err
	}
	out := Stat{
		Dev:   uint64(uint32(st.Dev)),
		Ino:   st.Ino,
		Type:  uint32(st.Mode) & unix.S_IFMT,
		Size:  st.Size,
		Mtime: time.Unix(int64(st.Mtim.Sec), int64(st.Mtim.Nsec)),
		Birth: time.Unix(int64(st.Btim.Sec), int64(st.Btim.Nsec)),
		Flags: st.Flags,
	}
	out.CloneID, out.HaveClone = o.cloneID()
	var fork int
	err = o.control(func(fd int) (e error) {
		fork, e = unix.Fgetxattr(fd, "com.apple.ResourceFork", nil)
		return e
	})
	switch {
	case err == nil:
		out.Fork = fork > 0
	case !errors.Is(err, unix.ENOATTR) && !errors.Is(err, unix.ENOTSUP):
		return Stat{}, fmt.Errorf("dupes: resource fork: %w", err)
	}
	return out, nil
}

// Attribute bits (sys/attr.h; not in x/sys).
const (
	attrCmnextCloneID = 0x00000100
)

// cloneID asks the open handle for its clone id (fgetattrlist with the
// extended common attributes). have is false when the system does not return
// it.
func (o osFile) cloneID() (id uint64, have bool) {
	al := unix.Attrlist{
		Bitmapcount: unix.ATTR_BIT_MAP_COUNT,
		Commonattr:  unix.ATTR_CMN_RETURNED_ATTRS,
		Forkattr:    attrCmnextCloneID,
	}
	var buf [64]byte
	err := o.control(func(fd int) error {
		for {
			_, _, e := unix.Syscall6(unix.SYS_FGETATTRLIST, uintptr(fd), uintptr(unsafe.Pointer(&al)),
				uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), uintptr(unix.FSOPT_ATTR_CMN_EXTENDED), 0)
			if e == unix.EINTR {
				continue
			}
			if e != 0 {
				return e
			}
			return nil
		}
	})
	// Layout: length, the returned set of five words, then the id.
	if err != nil || binary.LittleEndian.Uint32(buf[0:]) < 32 {
		return 0, false
	}
	if binary.LittleEndian.Uint32(buf[20:])&attrCmnextCloneID == 0 {
		return 0, false
	}
	return binary.LittleEndian.Uint64(buf[24:]), true
}

func (o osFile) NoCache() error {
	return o.control(func(fd int) error {
		_, err := unix.FcntlInt(uintptr(fd), unix.F_NOCACHE, 1)
		return err
	})
}

// Sync is a plain fsync: the drive's own cache need not be flushed.
func (o osFile) Sync() error {
	return o.control(func(fd int) error {
		for {
			if err := unix.Fsync(fd); err != unix.EINTR {
				return err
			}
		}
	})
}

func (o osFile) ReadAt(p []byte, off int64) (int, error) { return o.f.ReadAt(p, off) }
func (o osFile) Close() error                            { return o.f.Close() }

// readFullAt reads len(p) bytes at off. A short read is io.ErrUnexpectedEOF.
func readFullAt(f File, p []byte, off int64) (int, error) {
	n := 0
	for n < len(p) {
		m, err := f.ReadAt(p[n:], off+int64(n))
		n += m
		if err != nil {
			if n == len(p) {
				return n, nil
			}
			if errors.Is(err, io.EOF) {
				return n, io.ErrUnexpectedEOF
			}
			return n, err
		}
		if m == 0 {
			return n, fmt.Errorf("dupes: read made no progress")
		}
	}
	return n, nil
}
