//go:build !preentest

package apps

/*
#cgo LDFLAGS: -framework CoreServices -framework CoreFoundation
#include <CoreServices/CoreServices.h>
#include <stdlib.h>

// preen_ls_find asks Launch Services for an app with the bundle id. It
// returns 1 when one exists, 0 when Launch Services says there is none, and -1
// when it cannot be asked.
static int preen_ls_find(const char *id) {
	CFStringRef s = CFStringCreateWithCString(kCFAllocatorDefault, id, kCFStringEncodingUTF8);
	if (s == NULL) {
		return -1;
	}
	CFErrorRef err = NULL;
	CFArrayRef urls = LSCopyApplicationURLsForBundleIdentifier(s, &err);
	CFRelease(s);
	if (urls != NULL) {
		int n = CFArrayGetCount(urls) > 0;
		CFRelease(urls);
		if (err != NULL) {
			CFRelease(err);
		}
		return n;
	}
	int r = -1;
	if (err != NULL) {
		if (CFErrorGetCode(err) == kLSApplicationNotFoundErr &&
			CFEqual(CFErrorGetDomain(err), kCFErrorDomainOSStatus)) {
			r = 0;
		}
		CFRelease(err);
	}
	return r;
}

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
	"errors"
	"math"
	"os"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"

	"gitlab.com/koushamad/preen/core/procs"
)

// runningIDs lists the bundle ids of every program the user runs. complete is
// false when some process could not be inspected.
func runningIDs() (ids []string, complete bool, err error) {
	snap, err := procs.Snapshot()
	if err != nil {
		return nil, false, err
	}
	seen := map[string]bool{}
	for _, p := range snap.Procs {
		for _, id := range p.BundleIDs {
			if !seen[id] {
				seen[id] = true
				ids = append(ids, id)
			}
		}
	}
	return ids, snap.Unreadable == 0, nil
}

// runningIDsFor is runningIDs for the programs of the given users.
func runningIDsFor(uids []uint32) (ids []string, complete bool, err error) {
	snap, err := procs.SnapshotFor(uids)
	if err != nil {
		return nil, false, err
	}
	ids, complete = snapIDs(snap)
	return ids, complete, nil
}

// runningIDsAll is runningIDs for the programs of every user.
func runningIDsAll() (ids []string, complete bool, err error) {
	snap, err := procs.SnapshotAll()
	if err != nil {
		return nil, false, err
	}
	ids, complete = snapIDs(snap)
	return ids, complete, nil
}

// snapIDs lists each bundle id of a snapshot once, and says whether every
// process of it could be inspected.
func snapIDs(snap procs.Snap) (ids []string, complete bool) {
	seen := map[string]bool{}
	for _, p := range snap.Procs {
		for _, id := range p.BundleIDs {
			if !seen[id] {
				seen[id] = true
				ids = append(ids, id)
			}
		}
	}
	return ids, snap.Unreadable == 0
}

// currentUID is the user id that "owned by the user" is measured against.
func currentUID() uint32 { return uint32(os.Getuid()) }

// parentWritable asks the system whether the current user can write the
// folder: permissions, ACLs and a read-only volume all count.
func parentWritable(dir string) bool { return unix.Access(dir, unix.W_OK) == nil }

// launchServices asks Launch Services whether an app with the bundle id
// exists anywhere on this Mac. An error means it could not be asked.
func launchServices(id string) (bool, error) {
	if id == "" || strings.IndexByte(id, 0) >= 0 {
		return false, errors.New("apps: not a bundle id")
	}
	cs := C.CString(id)
	defer C.free(unsafe.Pointer(cs))
	switch C.preen_ls_find(cs) {
	case 1:
		return true, nil
	case 0:
		return false, nil
	}
	return false, errors.New("apps: Launch Services could not be asked")
}

// lastOpened returns the date Spotlight recorded for the last use of the
// bundle at path.
func lastOpened(path string) (time.Time, bool) {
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
