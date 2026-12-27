//go:build !preentest

package apps

import (
	"unsafe"

	"golang.org/x/sys/unix"
)

// folderHasACL says whether the folder carries an extended access list. It
// reads ATTR_CMN_EXTENDED_SECURITY through getattrlist: the attribute comes back
// only for an entry that has a list, and the set of returned attributes says
// whether it did. The folder is a resolved path of the index.
func folderHasACL(dir string) (bool, error) {
	const (
		cmnReturned = 0x80000000 // ATTR_CMN_RETURNED_ATTRS
		cmnExtended = 0x400000   // ATTR_CMN_EXTENDED_SECURITY
	)
	p, err := unix.BytePtrFromString(dir)
	if err != nil {
		return false, err
	}
	al := unix.Attrlist{Bitmapcount: unix.ATTR_BIT_MAP_COUNT, Commonattr: cmnReturned | cmnExtended}
	var buf [8192]byte
	for {
		_, _, e := unix.Syscall6(unix.SYS_GETATTRLIST, uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(&al)),
			uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), 0, 0)
		if e == unix.EINTR {
			continue
		}
		if e != 0 {
			return false, e
		}
		break
	}
	got := *(*uint32)(unsafe.Pointer(&buf[4]))
	return got&cmnExtended != 0, nil
}
