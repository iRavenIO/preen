package fsx

import (
	"encoding/binary"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

// Attributes asked of getattrlistbulk. The reply holds them in a fixed order
// (see parseRecord), and only those the system says it returned.
const (
	reqCommon = unix.ATTR_CMN_RETURNED_ATTRS | unix.ATTR_CMN_ERROR | unix.ATTR_CMN_NAME |
		unix.ATTR_CMN_DEVID | unix.ATTR_CMN_OBJTYPE | unix.ATTR_CMN_MODTIME | unix.ATTR_CMN_FILEID
	reqFile = unix.ATTR_FILE_LINKCOUNT | unix.ATTR_FILE_ALLOCSIZE | unix.ATTR_FILE_DATALENGTH
)

// spec says which attributes a call asks for and so which ones a record
// holds. The base spec is what Measure and List have always asked for. The
// detail spec adds the optional ones of detail.go.
type spec struct {
	common, file, fork uint32
	extended           bool // FSOPT_ATTR_CMN_EXTENDED: fork holds the extended common attributes
}

var baseSpec = spec{common: reqCommon, file: reqFile}

// Object types (vtype) in the object type attribute.
const (
	vREG = 1
	vDIR = 2
	vLNK = 5
)

// bulkCall reads the next batch of entries of the folder open as fd into
// buf. It returns the number of records, and 0 at the end.
func bulkCall(fd int, buf []byte) (int, error) { return bulkCallSpec(fd, buf, baseSpec) }

// bulkCallSpec is bulkCall with the attributes of sp.
func bulkCallSpec(fd int, buf []byte, sp spec) (int, error) {
	al := unix.Attrlist{
		Bitmapcount: unix.ATTR_BIT_MAP_COUNT,
		Commonattr:  sp.common,
		Fileattr:    sp.file,
		Forkattr:    sp.fork,
	}
	opts := uintptr(unix.FSOPT_RETURN_REALDEV)
	if sp.extended {
		opts |= unix.FSOPT_ATTR_CMN_EXTENDED
	}
	for {
		n, _, e := unix.Syscall6(unix.SYS_GETATTRLISTBULK, uintptr(fd),
			uintptr(unsafe.Pointer(&al)), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)),
			opts, 0)
		if e == unix.EINTR {
			continue
		}
		if e != 0 {
			return 0, e
		}
		return int(n), nil
	}
}

// rec is one parsed record.
type rec struct {
	info
	errno uint32 // set when the system could not read the entry's attributes
	extra        // the optional attributes of detail.go, when asked for
}

// reader reads little-endian values from a record with bounds checks.
type reader struct {
	b   []byte
	off int
	bad bool
}

func (r *reader) take(n int) []byte {
	if r.bad || n < 0 || r.off+n > len(r.b) {
		r.bad = true
		return nil
	}
	s := r.b[r.off : r.off+n]
	r.off += n
	return s
}

func (r *reader) u32() uint32 {
	if b := r.take(4); b != nil {
		return binary.LittleEndian.Uint32(b)
	}
	return 0
}

func (r *reader) u64() uint64 {
	if b := r.take(8); b != nil {
		return binary.LittleEndian.Uint64(b)
	}
	return 0
}

// parseRecord decodes one packed record. Layout, all fields packed on four
// bytes: length, the returned-attribute sets (five words), then the error
// word, name reference, device, object type, modification time and file id
// when returned, then the file attributes: link count, allocated size, data
// length. The name bytes sit at an offset from the name reference. ok is
// false when the record cannot be trusted.
func parseRecord(b []byte) (r rec, length int, ok bool) { return parseRecordSpec(b, baseSpec) }

// parseRecordSpec is parseRecord for a call made with the attributes of sp.
// The attributes follow in the order of their bits within each set, except
// that the error word comes first. The extended common attributes follow the
// file attributes.
func parseRecordSpec(b []byte, sp spec) (r rec, length int, ok bool) {
	rd := reader{b: b}
	length = int(rd.u32())
	if rd.bad || length < 4+20 || length > len(b) {
		return rec{}, 0, false
	}
	rd = reader{b: b[:length], off: 4}
	common, _, _, file := rd.u32(), rd.u32(), rd.u32(), rd.u32()
	fork := rd.u32()
	if rd.bad {
		return rec{}, length, false
	}
	// An attribute we did not ask for would shift every offset after it.
	if common&^sp.common != 0 || file&^sp.file != 0 || fork&^sp.fork != 0 {
		return rec{}, length, false
	}
	if common&unix.ATTR_CMN_ERROR != 0 {
		r.errno = rd.u32()
	}
	if common&unix.ATTR_CMN_NAME != 0 {
		at := rd.off
		off := int32(rd.u32())
		n := int(rd.u32())
		if rd.bad {
			return rec{}, length, false
		}
		start := at + int(off)
		if off < 0 || n < 1 || start < at || start+n > length {
			return rec{}, length, false
		}
		name := b[start : start+n]
		if name[n-1] != 0 {
			return rec{}, length, false
		}
		r.name = string(name[:n-1])
	}
	var haveDev, haveType, haveTime, haveIno bool
	if common&unix.ATTR_CMN_DEVID != 0 {
		r.dev = uint64(rd.u32())
		haveDev = true
	}
	if common&unix.ATTR_CMN_OBJTYPE != 0 {
		switch rd.u32() {
		case vREG:
			r.mode = unix.S_IFREG
		case vDIR:
			r.mode = unix.S_IFDIR
		case vLNK:
			r.mode = unix.S_IFLNK
		default:
			r.mode = unix.S_IFMT // some other kind: neither file, folder nor link
		}
		haveType = true
	}
	if common&unix.ATTR_CMN_MODTIME != 0 {
		sec, nsec := int64(rd.u64()), int64(rd.u64())
		r.mtime = time.Unix(sec, nsec)
		haveTime = true
	}
	if common&unix.ATTR_CMN_FLAGS != 0 {
		r.flags = rd.u32()
		r.haveFlags = true
	}
	if common&unix.ATTR_CMN_FILEID != 0 {
		r.ino = rd.u64()
		haveIno = true
	}
	if common&unix.ATTR_CMN_ADDEDTIME != 0 {
		sec, nsec := int64(rd.u64()), int64(rd.u64())
		r.added = time.Unix(sec, nsec)
	}
	var haveLinks, haveAlloc, haveLen bool
	if file&unix.ATTR_FILE_LINKCOUNT != 0 {
		r.nlink = rd.u32()
		haveLinks = true
	}
	if file&unix.ATTR_FILE_ALLOCSIZE != 0 {
		r.alloc = int64(rd.u64())
		haveAlloc = true
	}
	if file&unix.ATTR_FILE_DATALENGTH != 0 {
		r.size = int64(rd.u64())
		haveLen = true
	}
	if fork&attrCmnextPrivateSize != 0 {
		r.private = int64(rd.u64())
		r.havePrivate = true
	}
	if fork&attrCmnextCloneID != 0 {
		r.cloneID = rd.u64()
		r.haveClone = true
	}
	if fork&attrCmnextExtFlags != 0 {
		r.extFlags = rd.u64()
		r.haveExt = true
	}
	if rd.bad {
		return rec{}, length, false
	}
	if r.errno != 0 {
		// Only the name is of use when the system reports an error.
		return r, length, r.name != ""
	}
	if r.name == "" || !haveDev || !haveType || !haveTime || !haveIno {
		return rec{}, length, false
	}
	r.haveFile = haveLinks && haveAlloc && haveLen
	return r, length, true
}

// listBulk reads the folder open as fd with getattrlistbulk, accounts for
// each entry and returns the sub-folders to descend into.
func (w *walker) listBulk(fd int) ([]info, error) {
	var subs []info
	for {
		if err := w.ctx.Err(); err != nil {
			return nil, err
		}
		n, err := bulkCall(fd, w.buf)
		if err != nil {
			w.u.Partial = true
			return subs, nil
		}
		if n == 0 {
			return subs, nil
		}
		b := w.buf
		for i := 0; i < n; i++ {
			r, length, ok := parseRecord(b)
			if length == 0 {
				// The batch cannot be followed any further.
				w.u.Partial = true
				break
			}
			b = b[length:]
			switch {
			case !ok:
				w.u.Partial = true
				w.u.Entries++
			case r.errno != 0:
				if w.refuse != nil && w.refuse(r.name) {
					w.u.Refused, w.stop = true, true
					return subs, nil
				}
				w.u.Partial = true
				w.u.Entries++
			default:
				if w.handle(fd, r.info) {
					subs = append(subs, r.info)
				}
				if w.stop {
					return subs, nil
				}
			}
		}
	}
}
