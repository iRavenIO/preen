//go:build darwin

package codesig

/*
#cgo LDFLAGS: -framework Security -framework CoreFoundation
#include "codesig_darwin.h"
*/
import "C"

import (
	"fmt"
	"unsafe"
)

// realReader reads one path with the Security framework: SecStaticCodeCreateWithPath,
// SecStaticCodeCheckValidity and SecCodeCopySigningInformation. Nothing else.
func realReader(path string, deep bool) (Info, error) {
	cs := C.CString(path)
	defer C.free(unsafe.Pointer(cs))
	var out C.preen_sig
	d := C.int(0)
	if deep {
		d = 1
	}
	if rc := C.preen_codesig(cs, d, &out); rc != 0 {
		return Info{}, fmt.Errorf("codesig: the Security framework could not open the path (status %d)", int(rc))
	}
	i := Info{
		Status:     int32(out.status),
		Adhoc:      out.adhoc != 0,
		Apple:      out.apple != 0,
		AppStore:   out.appstore != 0,
		DeveloperI: out.devid != 0,
		Identifier: C.GoString(&out.ident[0]),
		team:       teamPtr(C.GoString(&out.team[0])),
	}
	if out.cdhash_n > 0 {
		i.CDHash = C.GoBytes(unsafe.Pointer(&out.cdhash[0]), C.int(out.cdhash_n))
	}
	if out.leaf_n > 0 {
		i.Leaf = C.GoBytes(unsafe.Pointer(&out.leaf[0]), C.int(out.leaf_n))
	}
	return i, nil
}
