// Package disk reports the free space of a volume, two ways.
package disk

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework Foundation
#import <Foundation/Foundation.h>
#include <stdlib.h>

// preen_important returns the space available for important usage, which
// counts purgeable space, or -1 when the system does not give it.
static long long preen_important(const char *path) {
	@autoreleasepool {
		NSURL *u = [NSURL fileURLWithFileSystemRepresentation:path isDirectory:YES relativeToURL:nil];
		if (u == nil) {
			return -1;
		}
		NSNumber *n = nil;
		NSError *e = nil;
		if (![u getResourceValue:&n forKey:NSURLVolumeAvailableCapacityForImportantUsageKey error:&e] || n == nil) {
			return -1;
		}
		return [n longLongValue];
	}
}
*/
import "C"

import (
	"fmt"
	"unsafe"

	"golang.org/x/sys/unix"
)

// Volume returns the size of the volume that holds path and the space
// available on it, as Free gives it.
func Volume(path string) (total, raw, withPurgeable int64, err error) {
	var st unix.Statfs_t
	if err := unix.Statfs(path, &st); err != nil {
		return 0, 0, 0, fmt.Errorf("disk: %w", err)
	}
	raw, withPurgeable, err = Free(path)
	return int64(st.Blocks) * int64(st.Bsize), raw, withPurgeable, err
}

// Free returns the space available on the volume that holds path: raw, as
// statfs reports it, and including purgeable space, which the system frees
// when it needs room. Purgeable space is never counted as reclaimed. When
// the system gives no second number, withPurgeable equals raw.
func Free(path string) (raw, withPurgeable int64, err error) {
	var st unix.Statfs_t
	if err := unix.Statfs(path, &st); err != nil {
		return 0, 0, fmt.Errorf("disk: %w", err)
	}
	raw = int64(st.Bavail) * int64(st.Bsize)

	cs := C.CString(path)
	defer C.free(unsafe.Pointer(cs))
	withPurgeable = int64(C.preen_important(cs))
	if withPurgeable < raw {
		// Missing key (-1), or a figure below the raw one: keep the raw.
		withPurgeable = raw
	}
	return raw, withPurgeable, nil
}
