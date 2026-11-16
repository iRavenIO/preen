package fsx

import (
	"os"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

// AddedTime reads the date added of name inside d: the date the entry came into
// its folder, as the bulk listing returns it. It asks through the folder's
// handle (getattrlistat with FSOPT_NOFOLLOW), so a link at name answers for the
// link itself and nothing is followed. have is false when the system did not
// return the attribute for this entry.
func (d *Dir) AddedTime(name string) (t time.Time, have bool, err error) {
	if err := checkName(name); err != nil {
		return time.Time{}, false, err
	}
	p, err := unix.BytePtrFromString(name)
	if err != nil {
		return time.Time{}, false, err
	}
	al := unix.Attrlist{
		Bitmapcount: unix.ATTR_BIT_MAP_COUNT,
		Commonattr:  unix.ATTR_CMN_RETURNED_ATTRS | unix.ATTR_CMN_ADDEDTIME,
	}
	// The reply: its length (4 bytes), the returned-attribute sets (5 words of 4
	// bytes), then the date added as a timespec (8 and 8 bytes) when returned.
	buf := make([]byte, 64)
	for {
		_, _, e := unix.Syscall6(unix.SYS_GETATTRLISTAT, uintptr(d.fd), uintptr(unsafe.Pointer(p)),
			uintptr(unsafe.Pointer(&al)), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)),
			uintptr(unix.FSOPT_NOFOLLOW))
		if e == unix.EINTR {
			continue
		}
		if e != 0 {
			return time.Time{}, false, &os.PathError{Op: "getattrlistat", Path: name, Err: e}
		}
		break
	}
	rd := reader{b: buf}
	length := int(rd.u32())
	common := rd.u32()
	rd.take(16) // the other four sets
	if rd.bad || length < 24 || length > len(buf) || common&unix.ATTR_CMN_ADDEDTIME == 0 {
		return time.Time{}, false, nil
	}
	sec, nsec := int64(rd.u64()), int64(rd.u64())
	if rd.bad {
		return time.Time{}, false, nil
	}
	return time.Unix(sec, nsec), true, nil
}
