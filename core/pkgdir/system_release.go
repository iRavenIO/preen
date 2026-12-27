//go:build !preentest

package pkgdir

/*
#cgo LDFLAGS: -framework CoreServices -framework CoreFoundation
#include <CoreServices/CoreServices.h>
#include <stdlib.h>

// preen_is_package returns 1 when the system says the folder at path is a
// package (kCFURLIsPackageKey), else 0.
static int preen_is_package(const char *path) {
	CFURLRef url = CFURLCreateFromFileSystemRepresentation(kCFAllocatorDefault, (const UInt8 *)path, strlen(path), true);
	if (url == NULL) {
		return 0;
	}
	CFTypeRef v = NULL;
	int ok = 0;
	if (CFURLCopyResourcePropertyForKey(url, kCFURLIsPackageKey, &v, NULL) && v != NULL) {
		ok = (v == kCFBooleanTrue);
	}
	if (v != NULL) {
		CFRelease(v);
	}
	CFRelease(url);
	return ok;
}
*/
import "C"

import (
	"strings"
	"unsafe"
)

func systemIsPackage(path string) bool {
	if path == "" || strings.IndexByte(path, 0) >= 0 {
		return false
	}
	cs := C.CString(path)
	defer C.free(unsafe.Pointer(cs))
	return C.preen_is_package(cs) != 0
}
