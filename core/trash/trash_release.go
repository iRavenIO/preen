//go:build !preentest

package trash

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework Foundation -framework AppKit
#import <Foundation/Foundation.h>
#import <AppKit/AppKit.h>
#include <dispatch/dispatch.h>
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

// preen_recycle asks the system to recycle path and waits up to secs seconds
// for the answer. It returns 0 and the new location in out, 1 and the error
// text in err, 2 when no answer came in time, or 3 when the answer gave no
// place in the Trash. The handler only writes
// variables it holds itself, so a late answer after a timeout touches nothing
// of the caller's.
static int preen_recycle(const char *path, int secs, char *out, int outlen, char *err, int errlen) {
	@autoreleasepool {
		NSURL *u = [NSURL fileURLWithFileSystemRepresentation:path isDirectory:NO relativeToURL:nil];
		if (u == nil) {
			snprintf(err, errlen, "invalid path");
			return 1;
		}
		__block NSString *resPath = nil;
		__block NSString *msg = nil;
		dispatch_semaphore_t done = dispatch_semaphore_create(0);
		// The system says it calls the handler on the dispatch queue that was
		// used for the recycleURLs call. A call made straight from a Go thread
		// has no queue of its own, and on the main thread the handler would be
		// queued to the main queue, which nothing here drains while this
		// function waits. So the call is made on a private serial queue created
		// for it, and the wait is on the calling thread, outside that queue.
		dispatch_queue_t q = dispatch_queue_create("preen.recycle", DISPATCH_QUEUE_SERIAL);
		dispatch_async(q, ^{
			[[NSWorkspace sharedWorkspace] recycleURLs:@[u] completionHandler:^(NSDictionary<NSURL *, NSURL *> *newURLs, NSError *e) {
				if (e != nil) {
					msg = [e localizedDescription];
				} else {
					NSURL *r = newURLs[u];
					if (r == nil && [newURLs count] == 1) {
						r = [[newURLs allValues] firstObject];
					}
					if (r != nil) {
						resPath = [r path];
					}
				}
				dispatch_semaphore_signal(done);
			}];
		});
		if (dispatch_semaphore_wait(done, dispatch_time(DISPATCH_TIME_NOW, (int64_t)secs * NSEC_PER_SEC)) != 0) {
			return 2;
		}
		if (msg != nil) {
			snprintf(err, errlen, "%s", [msg UTF8String]);
			return 1;
		}
		if (resPath == nil || [resPath length] == 0) {
			return 3;
		}
		snprintf(out, outlen, "%s", [resPath UTF8String]);
		return 0;
	}
}
*/
import "C"

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"gitlab.com/koushamad/preen/core/paths"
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
		return "", errors.New("trash: " + cstr(msg))
	}
	return cstr(out), nil
}

func cstr(b []byte) string {
	for i, c := range b {
		if c == 0 {
			return string(b[:i])
		}
	}
	return string(b)
}

// recycleSeconds is how long Recycle waits: long enough for a person to read
// the password dialog and type.
const recycleSeconds = 120

type systemRecycler struct{}

// DefaultRecycler returns the recycler that asks the system, which shows its
// own password dialog when the item needs one.
func DefaultRecycler() Recycler { return systemRecycler{} }

func (systemRecycler) Recycle(absPath string) (string, error) {
	// An app is never moved by root, whoever asks.
	if os.Geteuid() == 0 || os.Getuid() == 0 {
		return "", ErrRecycleRoot
	}
	if !filepath.IsAbs(absPath) || filepath.Clean(absPath) != absPath || strings.IndexByte(absPath, 0) >= 0 {
		return "", fmt.Errorf("trash: not a clean absolute path: %q", absPath)
	}
	if v := paths.CheckBundle(absPath); !v.Allowed {
		return "", fmt.Errorf("trash: not an app bundle that may be moved: %s", v.Reason)
	}
	cpath := C.CString(absPath)
	defer C.free(unsafe.Pointer(cpath))
	out := make([]byte, 4096)
	msg := make([]byte, 1024)
	switch C.preen_recycle(cpath, C.int(recycleSeconds), (*C.char)(unsafe.Pointer(&out[0])), C.int(len(out)),
		(*C.char)(unsafe.Pointer(&msg[0])), C.int(len(msg))) {
	case 0:
		return cstr(out), nil
	case 2:
		return "", ErrRecycleTimeout
	case 3:
		return "", ErrRecycleNoPlace
	}
	return "", errors.New(cstr(msg))
}
