//go:build !preentest

package trash

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework Foundation
#import <Foundation/Foundation.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

// preen_trash moves path to the Trash. It returns 0 and the new location in
// out, or 1 and the error text in err.
static int preen_trash(const char *path, char *out, int outlen, char *err, int errlen) {
	@autoreleasepool {
		// No stat and no link resolution: the URL names the item as given,
		// so a link is trashed as a link.
		NSURL *u = [NSURL fileURLWithFileSystemRepresentation:path isDirectory:NO relativeToURL:nil];
		if (u == nil) {
			snprintf(err, errlen, "invalid path");
			return 1;
		}
		NSURL *res = nil;
		NSError *e = nil;
		BOOL ok = [[NSFileManager defaultManager] trashItemAtURL:u resultingItemURL:&res error:&e];
		if (!ok) {
			const char *m = e != nil ? [[e localizedDescription] UTF8String] : NULL;
			snprintf(err, errlen, "%s", m != NULL ? m : "unknown error");
			return 1;
		}
		const char *r = res != nil ? [[res path] UTF8String] : NULL;
		if (r == NULL) {
			out[0] = 0;
		} else {
			snprintf(out, outlen, "%s", r);
		}
		return 0;
	}
}
*/
import "C"

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"unsafe"
)

type system struct{}

// Default returns the mover that asks the system to move items to the
// Trash, which gives Finder's "Put Back".
func Default() Mover { return system{} }

func (system) Move(absPath string) (string, error) {
	if !filepath.IsAbs(absPath) || filepath.Clean(absPath) != absPath || strings.IndexByte(absPath, 0) >= 0 {
		return "", fmt.Errorf("trash: not a clean absolute path: %q", absPath)
	}
	cpath := C.CString(absPath)
	defer C.free(unsafe.Pointer(cpath))
	out := make([]byte, 4096)
	msg := make([]byte, 1024)
	rc := C.preen_trash(cpath, (*C.char)(unsafe.Pointer(&out[0])), C.int(len(out)),
		(*C.char)(unsafe.Pointer(&msg[0])), C.int(len(msg)))
	if rc != 0 {
		return "", errors.New("trash: " + reason(msg))
	}
	return cstr(out), nil
}

// reason is the system's error text for the person. It may be empty, or cut
// inside a character by the size of the buffer.
func reason(msg []byte) string {
	if s := strings.ToValidUTF8(cstr(msg), ""); s != "" {
		return s
	}
	return "macOS gave no reason"
}

func cstr(b []byte) string {
	for i, c := range b {
		if c == 0 {
			return string(b[:i])
		}
	}
	return string(b)
}
