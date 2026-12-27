//go:build !preentest

// Package appkit holds the calls to AppKit that package memory needs: what
// kind of application a process is, and the one request that asks an
// application to quit. Package memory itself links no AppKit, so that a root
// engine can use it; the person's own program passes this package in with
// Install.
package appkit

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework AppKit
#include <AppKit/AppKit.h>
#include <stdint.h>
#include <string.h>

// preen_app_kind asks the system about the running application with pid:
// 1 for a regular app, 0 for an accessory or background one, -1 when the
// system does not know the process as an application.
static int preen_app_kind(int pid) {
	@autoreleasepool {
		NSRunningApplication *a = [NSRunningApplication runningApplicationWithProcessIdentifier:(pid_t)pid];
		if (a == nil) {
			return -1;
		}
		return a.activationPolicy == NSApplicationActivationPolicyRegular ? 1 : 0;
	}
}

// preen_app_policy reads the activation policy of the running application
// with pid: 0 for a regular app, 1 for an accessory app (a menu bar app), 2
// for a background-only app, -1 when the system does not know the process as
// an application. It only reads.
static int preen_app_policy(int pid) {
	@autoreleasepool {
		NSRunningApplication *a = [NSRunningApplication runningApplicationWithProcessIdentifier:(pid_t)pid];
		if (a == nil) {
			return -1;
		}
		switch (a.activationPolicy) {
		case NSApplicationActivationPolicyRegular:
			return 0;
		case NSApplicationActivationPolicyAccessory:
			return 1;
		default:
			return 2;
		}
	}
}

// preen_ask_quit asks the running application with pid to quit, the way the
// Dock's Quit does, or with force the way Force Quit does. Right before the
// request it checks that the application the system names is the process
// that was checked: the same pid, the same bundle and executable paths, and,
// when the system gives a launch date, a launch date within two seconds of
// the kernel start time (sec, usec). It returns 1 when the system took the
// request, 0 when it did not (which includes there being no such
// application), and 2 when the application is not the one described. This is
// the only place in Preen that ends another program or opens one again, and it
// uses nothing but these requests of AppKit.
static int preen_ask_quit(int pid, int force, const char *bundle, const char *exe, int64_t sec, int64_t usec) {
	@autoreleasepool {
		NSRunningApplication *a = [NSRunningApplication runningApplicationWithProcessIdentifier:(pid_t)pid];
		if (a == nil || a.terminated) {
			return 0;
		}
		if (a.processIdentifier != (pid_t)pid) {
			return 2;
		}
		NSURL *bu = a.bundleURL;
		NSURL *eu = a.executableURL;
		if (bu == nil || eu == nil || bu.path == nil || eu.path == nil) {
			return 2;
		}
		if (strcmp([bu.path fileSystemRepresentation], bundle) != 0 ||
		    strcmp([eu.path fileSystemRepresentation], exe) != 0) {
			return 2;
		}
		NSDate *launched = a.launchDate;
		if (launched != nil) {
			double want = (double)sec + (double)usec / 1e6;
			double got = [launched timeIntervalSince1970];
			if (got - want > 2.0 || want - got > 2.0) {
				return 2;
			}
		}
		BOOL ok = force ? [a forceTerminate] : [a terminate];
		return ok ? 1 : 0;
	}
}

// preen_open_app opens the application bundle at the path, without bringing
// it to the front, after checking that its bundle id is id. It returns 1 when
// the app opened, 2 when the bundle at that path has another bundle id (or
// none), 0 when it did not open within ten seconds.
static int preen_open_app(const char *bundle, const char *id) {
	@autoreleasepool {
		NSString *path = [NSString stringWithUTF8String:bundle];
		NSString *want = [NSString stringWithUTF8String:id];
		if (path == nil || want == nil) {
			return 0;
		}
		// Read the id from the file now. A cached bundle object could hold the
		// id of an app that was replaced since.
		NSURL *plist = [NSURL fileURLWithPath:[path stringByAppendingPathComponent:@"Contents/Info.plist"]];
		NSDictionary *info = [NSDictionary dictionaryWithContentsOfURL:plist];
		NSObject *have = info[@"CFBundleIdentifier"];
		if (![have isKindOfClass:[NSString class]] || ![(NSString *)have isEqualToString:want]) {
			return 2;
		}
		NSWorkspaceOpenConfiguration *c = [NSWorkspaceOpenConfiguration configuration];
		c.activates = NO;
		c.addsToRecentItems = NO;
		__block int result = 0;
		dispatch_group_t done = dispatch_group_create();
		dispatch_group_enter(done);
		[[NSWorkspace sharedWorkspace] openApplicationAtURL:[NSURL fileURLWithPath:path]
			configuration:c
			completionHandler:^(NSRunningApplication *app, NSError *err) {
				result = (app != nil && err == nil) ? 1 : 0;
				dispatch_group_leave(done);
			}];
		// This file is not built with ARC (no -fobjc-arc in the cgo flags), so
		// the group is released by hand. The block keeps its own retain.
		long late = dispatch_group_wait(done, dispatch_time(DISPATCH_TIME_NOW, 10 * NSEC_PER_SEC));
		dispatch_release(done);
		return late != 0 ? 0 : result;
	}
}
*/
import "C"

import (
	"unsafe"

	"github.com/iRavenIO/preen/core/memory"
)

type system struct{}

// Install makes the system's answers the ones package memory uses. The
// person's program calls it once, before anything reads or quits.
func Install() { memory.SetAppKit(system{}) }

func (system) Kind(pid int) int { return int(C.preen_app_kind(C.int(pid))) }

func (system) Policy(pid int) int { return int(C.preen_app_policy(C.int(pid))) }

func (system) AskQuit(pid int, force bool, bundle, exe string, sec, usec int64) int {
	f := 0
	if force {
		f = 1
	}
	bp := C.CString(bundle)
	defer C.free(unsafe.Pointer(bp))
	ep := C.CString(exe)
	defer C.free(unsafe.Pointer(ep))
	return int(C.preen_ask_quit(C.int(pid), C.int(f), bp, ep, C.int64_t(sec), C.int64_t(usec)))
}

func (system) Open(bundle, id string) int {
	bp := C.CString(bundle)
	defer C.free(unsafe.Pointer(bp))
	ip := C.CString(id)
	defer C.free(unsafe.Pointer(ip))
	return int(C.preen_open_app(bp, ip))
}
