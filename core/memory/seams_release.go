//go:build !preentest

package memory

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework CoreFoundation -framework AppKit
#include <AppKit/AppKit.h>
#include <errno.h>
#include <libproc.h>
#include <mach/mach.h>
#include <mach/mach_host.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>
#include <sys/proc_info.h>
#include <sys/resource.h>
#include <sys/sysctl.h>
#include <CoreFoundation/CoreFoundation.h>

typedef struct {
	uint64_t page_size, installed, internal, purgeable, wired, compressor, external, free_count;
	uint64_t swap_used, swap_total;
	int level;
} preen_vm;

// preen_read_vm fills out from one host_statistics64 call and three sysctls.
// It returns 0 on success, else a small code naming the call that failed.
static int preen_read_vm(preen_vm *out) {
	memset(out, 0, sizeof *out);
	mach_port_t host = mach_host_self();
	vm_size_t ps = 0;
	if (host_page_size(host, &ps) != KERN_SUCCESS) {
		mach_port_deallocate(mach_task_self(), host);
		return 1;
	}
	vm_statistics64_data_t vm;
	mach_msg_type_number_t count = HOST_VM_INFO64_COUNT;
	kern_return_t kr = host_statistics64(host, HOST_VM_INFO64, (host_info64_t)&vm, &count);
	mach_port_deallocate(mach_task_self(), host);
	if (kr != KERN_SUCCESS) {
		return 2;
	}
	out->page_size = ps;
	out->internal = vm.internal_page_count;
	out->purgeable = vm.purgeable_count;
	out->wired = vm.wire_count;
	out->compressor = vm.compressor_page_count;
	out->external = vm.external_page_count;
	out->free_count = vm.free_count;

	uint64_t mem = 0;
	size_t len = sizeof mem;
	if (sysctlbyname("hw.memsize", &mem, &len, NULL, 0) != 0 || len != sizeof mem) {
		return 3;
	}
	out->installed = mem;

	struct xsw_usage sw;
	len = sizeof sw;
	if (sysctlbyname("vm.swapusage", &sw, &len, NULL, 0) != 0 || len != sizeof sw) {
		return 4;
	}
	out->swap_used = sw.xsu_used;
	out->swap_total = sw.xsu_total;

	int level = 0;
	len = sizeof level;
	if (sysctlbyname("kern.memorystatus_vm_pressure_level", &level, &len, NULL, 0) != 0 || len != sizeof level) {
		level = -1;
	}
	out->level = level;
	return 0;
}

static int preen_list(int *buf, int bytes) {
	return proc_listallpids(buf, bytes);
}

// preen_info stores the real uid, whether the process is a zombie and its
// start time. It returns 0 on success, else errno.
static int preen_info(int pid, unsigned int *uid, int *zombie, int64_t *sec, int64_t *usec) {
	struct proc_bsdinfo info;
	memset(&info, 0, sizeof info);
	errno = 0;
	int n = proc_pidinfo(pid, PROC_PIDTBSDINFO, 0, &info, sizeof info);
	if (n < (int)sizeof info) {
		return errno != 0 ? errno : ESRCH;
	}
	*uid = info.pbi_ruid;
	*zombie = info.pbi_status == 5; // SZOMB
	*sec = (int64_t)info.pbi_start_tvsec;
	*usec = (int64_t)info.pbi_start_tvusec;
	return 0;
}

// preen_footprint stores ri_phys_footprint. It returns 0 on success, else errno.
static int preen_footprint(int pid, uint64_t *out) {
	struct rusage_info_v4 ri;
	memset(&ri, 0, sizeof ri);
	errno = 0;
	if (proc_pid_rusage(pid, RUSAGE_INFO_V4, (rusage_info_t *)&ri) != 0) {
		return errno != 0 ? errno : EINVAL;
	}
	*out = ri.ri_phys_footprint;
	return 0;
}

// preen_path copies the executable path into buf and returns its length, or
// 0 on failure with errno in *err.
static int preen_path(int pid, char *buf, int size, int *err) {
	errno = 0;
	int n = proc_pidpath(pid, buf, size);
	*err = n > 0 ? 0 : errno;
	return n;
}

// preen_bundle_id copies the identifier of the bundle at path into buf.
// It returns 1 when the bundle has one, else 0.
static int preen_bundle_id(const char *path, char *buf, int size) {
	CFURLRef url = CFURLCreateFromFileSystemRepresentation(
		kCFAllocatorDefault, (const UInt8 *)path, strlen(path), true);
	if (url == NULL) {
		return 0;
	}
	int ok = 0;
	CFBundleRef bundle = CFBundleCreate(kCFAllocatorDefault, url);
	if (bundle != NULL) {
		CFStringRef id = CFBundleGetIdentifier(bundle);
		if (id != NULL && CFStringGetCString(id, buf, size, kCFStringEncodingUTF8)) {
			ok = 1;
		}
		CFRelease(bundle);
	}
	CFRelease(url);
	return ok;
}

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

// preen_ppid stores the parent pid of pid, read with sysctl, which gives it
// for the process of any user. It returns 0 on success, else errno.
static int preen_ppid(int pid, int *ppid) {
	int mib[4] = {CTL_KERN, KERN_PROC, KERN_PROC_PID, pid};
	struct kinfo_proc kp;
	size_t len = sizeof kp;
	memset(&kp, 0, sizeof kp);
	errno = 0;
	if (sysctl(mib, 4, &kp, &len, NULL, 0) != 0) {
		return errno != 0 ? errno : EINVAL;
	}
	if (len < sizeof kp || kp.kp_proc.p_pid != pid) {
		return ESRCH;
	}
	*ppid = (int)kp.kp_eproc.e_ppid;
	return 0;
}

// preen_ask_quit asks the running application with pid to quit, the way the
// Dock's Quit does, or with force the way Force Quit does. Right before the
// request it checks that the application the system names is the process
// that was checked: the same pid, the same bundle and executable paths, and,
// when the system gives a launch date, a launch date within two seconds of
// the kernel start time (sec, usec). It returns 1 when the system took the
// request, 0 when it did not (which includes there being no such
// application), and 2 when the application is not the one described. This is
// the only place in Preen that ends another program, and it uses nothing but
// this request of AppKit.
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
*/
import "C"

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"
	"unsafe"
)

// readKernel reads the memory figures from the kernel.
func readKernel() (Raw, error) {
	var v C.preen_vm
	if rc := C.preen_read_vm(&v); rc != 0 {
		return Raw{}, fmt.Errorf("memory: cannot read the memory figures (step %d)", int(rc))
	}
	return Raw{
		PageSize:   uint64(v.page_size),
		Installed:  uint64(v.installed),
		Internal:   uint64(v.internal),
		Purgeable:  uint64(v.purgeable),
		Wired:      uint64(v.wired),
		Compressor: uint64(v.compressor),
		External:   uint64(v.external),
		Free:       uint64(v.free_count),
		SwapUsed:   uint64(v.swap_used),
		SwapTotal:  uint64(v.swap_total),
		Level:      int(v.level),
	}, nil
}

const pathMax = 4096

// listProcesses lists every process whose footprint and executable could be
// read, and counts the ones that could not (other users, root). A process that
// exits while it is read, and a zombie, is not counted.
func listProcesses() ([]Process, int, error) {
	pids, got, err := listPIDs()
	if err != nil {
		return nil, 0, err
	}
	var out []Process
	unread := 0
	for _, p := range pids[:got] {
		pid := int(p)
		if pid <= 0 {
			continue
		}
		var uid C.uint
		var zombie C.int
		var sec, usec C.int64_t
		if rc := C.preen_info(C.int(pid), &uid, &zombie, &sec, &usec); rc != 0 {
			if syscall.Errno(rc) != syscall.ESRCH {
				unread++
			}
			continue
		}
		if zombie != 0 {
			continue
		}
		var fp C.uint64_t
		if rc := C.preen_footprint(C.int(pid), &fp); rc != 0 {
			if syscall.Errno(rc) != syscall.ESRCH {
				unread++
			}
			continue
		}
		buf := make([]byte, pathMax)
		var e C.int
		l := int(C.preen_path(C.int(pid), (*C.char)(unsafe.Pointer(&buf[0])), C.int(len(buf)), &e))
		if l <= 0 {
			if syscall.Errno(e) != syscall.ESRCH {
				unread++
			}
			continue
		}
		out = append(out, Process{
			PID:       pid,
			Start:     time.Unix(int64(sec), int64(usec)*1000),
			UID:       uint32(uid),
			Exe:       filepath.Clean(string(buf[:l])),
			Footprint: uint64(fp),
		})
	}
	return out, unread, nil
}

// listPIDs returns a buffer and the number of valid entries, growing the
// buffer until the list fits with room to spare.
func listPIDs() ([]C.int, int, error) {
	n := int(C.preen_list(nil, 0))
	if n <= 0 {
		return nil, 0, errors.New("memory: cannot list processes")
	}
	size := n + n/2 + 64
	for attempt := 0; attempt < 4; attempt++ {
		pids := make([]C.int, size)
		got := int(C.preen_list(&pids[0], C.int(size*int(unsafe.Sizeof(pids[0])))))
		if got <= 0 {
			return nil, 0, errors.New("memory: cannot list processes")
		}
		if got < size {
			return pids, got, nil
		}
		size *= 2
	}
	return nil, 0, errors.New("memory: process list did not fit the buffer")
}

// bundleID returns the identifier of the bundle at path, or empty.
func bundleID(path string) string {
	cp := C.CString(path)
	defer C.free(unsafe.Pointer(cp))
	buf := make([]byte, 1024)
	if C.preen_bundle_id(cp, (*C.char)(unsafe.Pointer(&buf[0])), C.int(len(buf))) == 0 {
		return ""
	}
	return C.GoString((*C.char)(unsafe.Pointer(&buf[0])))
}

// appKind asks the system whether pid is a regular app (one with a place in
// the Dock). known is false when the system does not know the process as an
// application.
func appKind(pid int) (regular, known bool) {
	switch C.preen_app_kind(C.int(pid)) {
	case 1:
		return true, true
	case 0:
		return false, true
	}
	return false, false
}

// parentOf gives the parent pid of any process, whoever owns it.
func parentOf(pid int) (int, error) {
	var pp C.int
	if rc := C.preen_ppid(C.int(pid), &pp); rc != 0 {
		return 0, fmt.Errorf("memory: parent of %d: %w", pid, syscall.Errno(rc))
	}
	return int(pp), nil
}

// programOf gives the path of the program of a process, or "" when it cannot
// be read, as it often cannot for the processes of root.
func programOf(pid int) string {
	buf := make([]byte, pathMax)
	var e C.int
	l := int(C.preen_path(C.int(pid), (*C.char)(unsafe.Pointer(&buf[0])), C.int(len(buf)), &e))
	if l <= 0 {
		return ""
	}
	return filepath.Clean(string(buf[:l]))
}

// selfIdentity returns what the engine knows about itself: its pid, its
// parent's pid, the resolved path of its executable, its users and its whole
// parent chain up to pid 1. A chain that cannot be read in full is marked so
// and nothing is then quittable.
func selfIdentity() (self, error) {
	exe, err := os.Executable()
	if err != nil {
		return self{}, err
	}
	if r, rerr := filepath.EvalSymlinks(exe); rerr == nil {
		exe = r
	}
	s := self{
		PID:  os.Getpid(),
		PPID: os.Getppid(),
		Exe:  filepath.Clean(exe),
		UID:  uint32(os.Getuid()),
		EUID: uint32(os.Geteuid()),
	}
	chain, ok := walkAncestors(s.PPID, parentOf, programOf)
	s.Ancestors, s.AncestorsUnreadable = chain, !ok
	return s, nil
}

// inspectPID reads the start time, the user and the executable of pid as they
// are now. ok is false when there is no such process, or only a zombie.
func inspectPID(pid int) (p Process, ok bool, err error) {
	var uid C.uint
	var zombie C.int
	var sec, usec C.int64_t
	if rc := C.preen_info(C.int(pid), &uid, &zombie, &sec, &usec); rc != 0 {
		if syscall.Errno(rc) == syscall.ESRCH {
			return Process{}, false, nil
		}
		return Process{}, false, fmt.Errorf("memory: process %d: %w", pid, syscall.Errno(rc))
	}
	if zombie != 0 {
		return Process{}, false, nil
	}
	buf := make([]byte, pathMax)
	var e C.int
	l := int(C.preen_path(C.int(pid), (*C.char)(unsafe.Pointer(&buf[0])), C.int(len(buf)), &e))
	if l <= 0 {
		if syscall.Errno(e) == syscall.ESRCH {
			return Process{}, false, nil
		}
		return Process{}, false, fmt.Errorf("memory: process %d: %w", pid, syscall.Errno(e))
	}
	return Process{
		PID:   pid,
		Start: time.Unix(int64(sec), int64(usec)*1000),
		UID:   uint32(uid),
		Exe:   filepath.Clean(string(buf[:l])),
	}, true, nil
}

// requestQuit asks the app of the main process t.PID to quit, or with force
// to be force quit. sent is false when the system took no request, for
// example because it knows no application with that pid. When the system's
// application is not the one described by t the request is not made and the
// error is ErrNotSame.
func requestQuit(t QuitTarget, force bool) (sent bool, err error) {
	if t.PID <= 1 {
		return false, fmt.Errorf("memory: refusing to ask process %d", t.PID)
	}
	f := 0
	if force {
		f = 1
	}
	bp := C.CString(t.BundlePath)
	defer C.free(unsafe.Pointer(bp))
	ep := C.CString(t.Exe)
	defer C.free(unsafe.Pointer(ep))
	sec := t.Start.Unix()
	usec := int64(t.Start.Nanosecond() / 1000)
	switch C.preen_ask_quit(C.int(t.PID), C.int(f), bp, ep, C.int64_t(sec), C.int64_t(usec)) {
	case 1:
		return true, nil
	case 2:
		return false, ErrNotSame
	}
	return false, nil
}
