//go:build !preentest

package memory

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework AppKit
#include <AppKit/AppKit.h>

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
*/
import "C"

// appPolicy asks the system what kind of application pid is: one of the
// policy constants.
func appPolicy(pid int) int {
	switch C.preen_app_policy(C.int(pid)) {
	case 0:
		return policyRegular
	case 1:
		return policyAccessory
	case 2:
		return policyBackground
	}
	return policyUnknown
}
