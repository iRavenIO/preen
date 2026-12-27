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
	if deep {
		return realRead(path, C.PREEN_DEEP)
	}
	return realRead(path, C.PREEN_QUICK)
}

// realStrict is the read of VerifyStrict.
func realStrict(path string, _ bool) (Info, error) { return realRead(path, C.PREEN_STRICT) }

func realRead(path string, mode C.int) (Info, error) {
	cs := C.CString(path)
	defer C.free(unsafe.Pointer(cs))
	var out C.preen_sig
	if rc := C.preen_codesig(cs, mode, &out); rc != 0 {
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
