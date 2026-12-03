//go:build darwin

package plistcf

/*
#cgo LDFLAGS: -framework CoreFoundation
#include "plistcf_darwin.h"
*/
import "C"

import "unsafe"

func reads(data []byte) (bool, error) {
	if len(data) == 0 {
		return false, nil
	}
	rc := C.preen_plist_reads((*C.uchar)(unsafe.Pointer(&data[0])), C.long(len(data)))
	switch rc {
	case 1:
		return true, nil
	case 0:
		return false, nil
	}
	return false, ErrUnavailable
}
