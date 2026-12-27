package scanner

/*
#cgo LDFLAGS: -framework CoreServices -framework CoreFoundation
#include <CoreServices/CoreServices.h>
#include <stdlib.h>

// preen_last_used stores the Spotlight last-used date of path as Unix seconds.
// It returns 1 when the system has one, else 0.
static int preen_last_used(const char *path, double *out) {
	CFStringRef s = CFStringCreateWithCString(kCFAllocatorDefault, path, kCFStringEncodingUTF8);
	if (s == NULL) {
		return 0;
	}
	MDItemRef item = MDItemCreate(kCFAllocatorDefault, s);
	CFRelease(s);
	if (item == NULL) {
		return 0;
	}
	CFTypeRef v = MDItemCopyAttribute(item, kMDItemLastUsedDate);
	CFRelease(item);
	if (v == NULL) {
		return 0;
	}
	int ok = 0;
	if (CFGetTypeID(v) == CFDateGetTypeID()) {
		*out = CFDateGetAbsoluteTime((CFDateRef)v) + kCFAbsoluteTimeIntervalSince1970;
		ok = 1;
	}
	CFRelease(v);
	return ok;
}
*/
import "C"

import (
	"math"
	"strings"
	"time"
	"unsafe"
)

// lastUsedLookup returns the date the system recorded for the last use of the
// file at path. Tests replace it so they do not depend on Spotlight.
var lastUsedLookup = systemLastUsed

func systemLastUsed(path string) (time.Time, bool) {
	if path == "" || strings.IndexByte(path, 0) >= 0 {
		return time.Time{}, false
	}
	cs := C.CString(path)
	defer C.free(unsafe.Pointer(cs))
	var secs C.double
	if C.preen_last_used(cs, &secs) == 0 {
		return time.Time{}, false
	}
	f := float64(secs)
	if math.IsNaN(f) || math.IsInf(f, 0) || f <= 0 {
		return time.Time{}, false
	}
	whole := math.Floor(f)
	return time.Unix(int64(whole), int64((f-whole)*1e9)), true
}
