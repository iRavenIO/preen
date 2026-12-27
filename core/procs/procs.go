// Package procs reports which programs the current user is running, so that
// an item is left alone while one of its owners is in use.
package procs

/*
#cgo LDFLAGS: -framework CoreFoundation
#define __STDC_WANT_LIB_EXT1__ 1 // memset_s
#include <errno.h>
#include <libproc.h>
#include <stdlib.h>
#include <string.h>
#include <sys/proc_info.h>
#include <sys/sysctl.h>
#include <unistd.h>
#include <CoreFoundation/CoreFoundation.h>

static int preen_list(int *buf, int bytes) {
	return proc_listallpids(buf, bytes);
}

// preen_uid stores the real uid of pid and whether it is a zombie. It returns
// 0 on success, else errno.
static int preen_uid(int pid, unsigned int *uid, int *zombie) {
	struct proc_bsdinfo info;
	memset(&info, 0, sizeof info);
	errno = 0;
	int n = proc_pidinfo(pid, PROC_PIDTBSDINFO, 0, &info, sizeof info);
	if (n < (int)sizeof info) {
		return errno != 0 ? errno : ESRCH;
	}
	*uid = info.pbi_ruid;
	*zombie = info.pbi_status == 5; // SZOMB
	return 0;
}

// preen_kinfo reads, from the kernel's process table (sysctl kern.proc.pid),
// the owner, the parent, whether the process is a zombie and its name (the
// kernel keeps at most 16 bytes of it). The table answers for every process of
// every user, where proc_pidinfo refuses root's and the system's. It returns
// 0 on success, else errno.
static int preen_kinfo(int pid, unsigned int *uid, int *ppid, int *zombie, char *comm, int size) {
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
	// The real user, as proc_pidinfo gives it, not the effective one.
	*uid = kp.kp_eproc.e_pcred.p_ruid;
	*ppid = (int)kp.kp_eproc.e_ppid;
	*zombie = kp.kp_proc.p_stat == SZOMB;
	if (size > 0) {
		size_t room = (size_t)size - 1;
		size_t have = sizeof kp.kp_proc.p_comm;
		size_t n = 0;
		while (n < room && n < have && kp.kp_proc.p_comm[n] != 0) {
			comm[n] = kp.kp_proc.p_comm[n];
			n++;
		}
		comm[n] = 0;
	}
	return 0;
}

// preen_path copies the executable path of pid into buf. It returns the
// length, or 0 on failure with errno in *err.
static int preen_path(int pid, char *buf, int size, int *err) {
	errno = 0;
	int n = proc_pidpath(pid, buf, size);
	*err = n > 0 ? 0 : errno;
	return n;
}

// preen_wipe frees a KERN_PROCARGS2 answer. It also holds the environment of the
// process, where keys stand, so nothing of it is left in memory.
static void preen_wipe(char *args, size_t room) {
	memset_s(args, room, 0, room);
	free(args);
}

// preen_args_path copies the executable path a process was started from (from
// KERN_PROCARGS2) into buf. It returns the length, or 0 on failure with
// errno in *err.
static int preen_args_path(int pid, char *buf, int size, int *err) {
	int mib[3] = {CTL_KERN, KERN_PROCARGS2, pid};
	size_t len = 0;
	errno = 0;
	if (sysctl(mib, 3, NULL, &len, NULL, 0) != 0 || len <= sizeof(int)) {
		*err = errno != 0 ? errno : EINVAL;
		return 0;
	}
	len += 4096; // the arguments may grow between the two calls
	size_t room = len;
	char *args = malloc(room);
	if (args == NULL) {
		*err = ENOMEM;
		return 0;
	}
	errno = 0;
	if (sysctl(mib, 3, args, &len, NULL, 0) != 0 || len <= sizeof(int)) {
		*err = errno != 0 ? errno : EINVAL;
		preen_wipe(args, room);
		return 0;
	}
	size_t max = len - sizeof(int);
	const char *p = args + sizeof(int);
	size_t n = strnlen(p, max);
	if (n == 0 || n >= max || n >= (size_t)size) {
		*err = EINVAL;
		preen_wipe(args, room);
		return 0;
	}
	memcpy(buf, p, n);
	preen_wipe(args, room);
	*err = 0;
	return (int)n;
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
*/
import "C"

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"unsafe"
)

// ErrIncomplete means some processes of the user could not be inspected and
// none of the owners matched, so an owner may still be running.
var ErrIncomplete = errors.New("procs: some processes could not be inspected")

// Snap is the result of Snapshot.
type Snap struct {
	Procs []Process
	// Unreadable counts same-user processes whose executable path could not
	// be read for a reason other than having exited.
	Unreadable int
	// Unseen has one entry for each process counted in Unreadable, with what
	// the process table says about it.
	Unseen []Unseen
}

// Unseen is a process that is in the list of processes and whose program could
// not be read. What the kernel's process table says about it is kept, so that a
// caller can tell whether it could be a program it looks for.
type Unseen struct {
	PID int
	// OwnerKnown is false when not even the process table answered; then UID,
	// PPID and Name mean nothing.
	OwnerKnown bool
	UID        uint32
	PPID       int
	// Name is the kernel's name for the process: at most 16 bytes of the
	// program's file name.
	Name string
}

// Process is one running process of the current user.
type Process struct {
	PID int
	Exe string
	// StartExe is the path the process was started from when it differs from
	// Exe, for example after the program was moved or replaced. Else empty.
	StartExe string
	// BundleIDs holds the identifier of every bundle that encloses Exe.
	BundleIDs []string
}

const pathMax = 4096

var bundleSuffixes = []string{".app", ".appex", ".xpc", ".framework"}

// Snapshot lists the processes of the current user.
func Snapshot() (Snap, error) {
	return snapshotOf([]uint{uint(os.Getuid())})
}

// SnapshotFor lists the processes of the given users, for an engine that runs
// as root and must also see what the person it acts for runs. The list needs
// at least one user. A process of those users that cannot be inspected is
// counted in Unreadable, as for Snapshot.
func SnapshotFor(uids []uint32) (Snap, error) {
	if len(uids) == 0 {
		return Snap{}, errors.New("procs: no user to list the processes of")
	}
	set := make([]uint, 0, len(uids))
	for _, u := range uids {
		set = append(set, uint(u))
	}
	return snapshotOf(set)
}

// SnapshotAll lists the processes of every user, for an engine that runs as
// root: a file under /Library belongs to the whole Mac, so a program that
// another logged-in user or a service user runs counts too. A process whose
// user cannot be read, for a reason other than having exited, is counted in
// Unreadable, as is one whose executable cannot be read.
func SnapshotAll() (Snap, error) {
	return snapshotWith(nil, true)
}

func snapshotOf(uids []uint) (Snap, error) {
	wanted := func(u uint) bool {
		for _, w := range uids {
			if w == u {
				return true
			}
		}
		return false
	}
	return snapshotWith(wanted, false)
}

// readUID reads the real user of a process and whether it is a zombie. errno
// is 0 when it was read. A variable so that a test can make it fail.
var readUID = func(pid int) (uid uint, zombie bool, errno syscall.Errno) {
	var u C.uint
	var z C.int
	if e := C.preen_uid(C.int(pid), &u, &z); e != 0 {
		return 0, false, syscall.Errno(e)
	}
	return uint(u), z != 0, 0
}

// note records a process whose program could not be read, and says whether it
// is to be counted. Only the system-wide list asks the process table, so
// Snapshot and SnapshotFor count as they always did; there a process that the
// table says has exited is not counted.
func (s *Snap) note(system bool, pid int) bool {
	if !system {
		return true
	}
	u, ok := unseen(pid)
	if ok {
		s.Unseen = append(s.Unseen, u)
	}
	return ok
}

// kinfo is what the kernel's process table says about one process.
type kinfo struct {
	UID    uint32
	PPID   int
	Zombie bool
	Name   string
}

// readKinfo reads the process table for pid. errno is 0 when it was read. A
// variable so that a test can make it fail or answer.
var readKinfo = func(pid int) (kinfo, syscall.Errno) {
	var uid C.uint
	var ppid, zombie C.int
	buf := make([]byte, 32)
	if e := C.preen_kinfo(C.int(pid), &uid, &ppid, &zombie, (*C.char)(unsafe.Pointer(&buf[0])), C.int(len(buf))); e != 0 {
		return kinfo{}, syscall.Errno(e)
	}
	return kinfo{UID: uint32(uid), PPID: int(ppid), Zombie: zombie != 0, Name: C.GoString((*C.char)(unsafe.Pointer(&buf[0])))}, 0
}

// unseen describes a process whose program could not be read, from the process
// table, as far as the table answers. ok is false when the table says there is
// no such process: it has exited, and is not counted.
func unseen(pid int) (u Unseen, ok bool) {
	k, e := readKinfo(pid)
	switch {
	case e == syscall.ESRCH:
		return Unseen{}, false
	case e != 0:
		return Unseen{PID: pid}, true
	}
	return Unseen{PID: pid, OwnerKnown: true, UID: k.UID, PPID: k.PPID, Name: k.Name}, true
}

// snapshotWith lists the processes whose user wanted accepts, or of every
// user when wanted is nil. With countUID set, a process whose user cannot be
// read for a reason other than having exited is counted in Unreadable;
// without it, such a process is passed over. With it, the owner of a process
// that proc_pidinfo refuses is read from the kernel's process table, which
// answers for the processes of root and of the system.
func snapshotWith(wanted func(uint) bool, countUID bool) (Snap, error) {
	pids, got, err := listPIDs()
	if err != nil {
		return Snap{}, err
	}
	cache := map[string]string{}
	var out Snap
	for _, p := range pids[:got] {
		pid := int(p)
		if pid <= 0 {
			continue
		}
		u, isZombie, uerr := readUID(pid)
		unknownOwner := false
		if uerr != 0 && countUID && uerr != syscall.ESRCH {
			// proc_pidinfo is refused for root's and the system's processes.
			// The kernel's process table is not, and has the owner of every one.
			k, kerr := readKinfo(pid)
			switch {
			case kerr == 0:
				u, isZombie, uerr = uint(k.UID), k.Zombie, 0
			case kerr == syscall.ESRCH:
				// It exited between the two reads: nothing to count.
				continue
			default:
				unknownOwner = true
			}
		}
		if uerr != 0 {
			if countUID && uerr != syscall.ESRCH {
				out.Unreadable++
				if unknownOwner {
					out.Unseen = append(out.Unseen, Unseen{PID: pid})
				}
			}
			continue
		}
		if wanted != nil && !wanted(u) {
			continue
		}
		var zombie C.int
		if isZombie {
			zombie = 1
		}
		buf := make([]byte, pathMax)
		var e C.int
		fromArgs, start := "", ""
		l := int(C.preen_path(C.int(pid), (*C.char)(unsafe.Pointer(&buf[0])), C.int(len(buf)), &e))
		if l <= 0 {
			// A zombie has no executable and a vanished process is gone.
			if zombie != 0 || syscall.Errno(e) == syscall.ESRCH {
				continue
			}
			// The file may have been replaced or deleted while the process
			// runs. Fall back to the path it was started from.
			l = int(C.preen_args_path(C.int(pid), (*C.char)(unsafe.Pointer(&buf[0])), C.int(len(buf)), &e))
			if l <= 0 {
				if syscall.Errno(e) != syscall.ESRCH && out.note(countUID, pid) {
					out.Unreadable++
				}
				continue
			}
			if buf[0] != '/' {
				if out.note(countUID, pid) {
					out.Unreadable++
				}
				continue
			}
			fromArgs = filepath.Clean(string(buf[:l]))
		}
		exe := string(buf[:l])
		if fromArgs != "" {
			exe = fromArgs
		} else {
			// Best effort: the file may have been moved since the start.
			var e2 C.int
			sb := make([]byte, pathMax)
			if n := int(C.preen_args_path(C.int(pid), (*C.char)(unsafe.Pointer(&sb[0])), C.int(len(sb)), &e2)); n > 0 && sb[0] == '/' {
				if sp := filepath.Clean(string(sb[:n])); sp != exe {
					start = sp
				}
			}
		}
		ids := bundleIDs(exe, cache)
		if start != "" {
			for _, id := range bundleIDs(start, cache) {
				if !contains(ids, id) {
					ids = append(ids, id)
				}
			}
		}
		out.Procs = append(out.Procs, Process{PID: pid, Exe: exe, StartExe: start, BundleIDs: ids})
	}
	return out, nil
}

// listPIDs returns a buffer and the number of valid entries. It grows the
// buffer until the list fits with room to spare, so it is never cut short.
func listPIDs() ([]C.int, int, error) {
	n := int(C.preen_list(nil, 0))
	if n <= 0 {
		return nil, 0, errors.New("procs: cannot list processes")
	}
	size := n + n/2 + 64
	for attempt := 0; attempt < 4; attempt++ {
		pids := make([]C.int, size)
		got := int(C.preen_list(&pids[0], C.int(size*int(unsafe.Sizeof(pids[0])))))
		if got <= 0 {
			return nil, 0, errors.New("procs: cannot list processes")
		}
		if got < size {
			return pids, got, nil
		}
		size *= 2
	}
	return nil, 0, errors.New("procs: process list did not fit the buffer")
}

// bundleIDs returns the identifiers of all bundles enclosing exe.
func bundleIDs(exe string, cache map[string]string) []string {
	var ids []string
	for dir := filepath.Dir(exe); dir != "/" && dir != "."; dir = filepath.Dir(dir) {
		if !hasBundleSuffix(dir) {
			continue
		}
		id, ok := cache[dir]
		if !ok {
			id = bundleID(dir)
			cache[dir] = id
		}
		if id != "" {
			ids = append(ids, id)
		}
	}
	return ids
}

func hasBundleSuffix(p string) bool {
	base := strings.ToLower(filepath.Base(p))
	for _, s := range bundleSuffixes {
		if strings.HasSuffix(base, s) {
			return true
		}
	}
	return false
}

func bundleID(dir string) string {
	cdir := C.CString(dir)
	defer C.free(unsafe.Pointer(cdir))
	buf := make([]byte, 1024)
	if C.preen_bundle_id(cdir, (*C.char)(unsafe.Pointer(&buf[0])), C.int(len(buf))) == 0 {
		return ""
	}
	return C.GoString((*C.char)(unsafe.Pointer(&buf[0])))
}

// Set is a snapshot indexed for matching.
type Set struct {
	ids        map[string]string // lower-case bundle id -> id as found
	exes       map[string]bool   // lower-case executable paths, plain and resolved
	names      map[string]string // lower-case bundle id or executable path -> display name
	apps       map[string]bool   // lower-case key -> some process of it is an app a person opens
	bundles    map[string]string // lower-case bundle id -> bundle path of a user app's main executable
	unreadable int
}

// NewSet indexes a snapshot for Set.Running.
func NewSet(snap Snap) Set {
	s := Set{ids: map[string]string{}, exes: map[string]bool{}, names: map[string]string{},
		apps: map[string]bool{}, bundles: map[string]string{}, unreadable: snap.Unreadable}
	setName := func(key, name string) {
		key = strings.ToLower(key)
		if _, ok := s.names[key]; !ok {
			s.names[key] = name
		}
	}
	for _, p := range snap.Procs {
		name := displayName(p.Exe)
		isApp := IsUserApp(p.Exe)
		if b := mainBundle(p); b != "" {
			k := strings.ToLower(p.BundleIDs[0])
			if _, seen := s.bundles[k]; !seen {
				s.bundles[k] = b
			}
		}
		for _, id := range p.BundleIDs {
			s.ids[strings.ToLower(id)] = id
			setName(id, name)
			if isApp {
				s.apps[strings.ToLower(id)] = true
			}
		}
		for _, e := range []string{p.Exe, p.StartExe} {
			if e == "" {
				continue
			}
			e = filepath.Clean(e)
			s.exes[strings.ToLower(e)] = true
			setName(e, name)
			if isApp {
				s.apps[strings.ToLower(e)] = true
			}
			if r, err := filepath.EvalSymlinks(e); err == nil {
				s.exes[strings.ToLower(r)] = true
				setName(r, name)
				if isApp {
					s.apps[strings.ToLower(r)] = true
				}
			}
		}
	}
	return s
}

// mainBundle returns the bundle path of a process that is the main executable
// of a user app: the executable sits directly in <B>/Contents/MacOS, B ends in
// ".app", and the first bundle id is B's own. It is empty otherwise. When some
// enclosing bundle has no id the first id may belong to another bundle, so the
// answer is empty.
func mainBundle(p Process) string {
	if p.Exe == "" || len(p.BundleIDs) == 0 || !IsUserApp(p.Exe) {
		return ""
	}
	macos := filepath.Dir(filepath.Clean(p.Exe))
	contents := filepath.Dir(macos)
	b := filepath.Dir(contents)
	if filepath.Base(macos) != "MacOS" || filepath.Base(contents) != "Contents" || !filepath.IsAbs(b) {
		return ""
	}
	if base := strings.ToLower(filepath.Base(b)); len(base) <= len(".app") || !strings.HasSuffix(base, ".app") {
		return ""
	}
	n, apps := 0, 0
	for dir := filepath.Dir(filepath.Clean(p.Exe)); dir != "/" && dir != "."; dir = filepath.Dir(dir) {
		if hasBundleSuffix(dir) {
			n++
		}
		if strings.HasSuffix(strings.ToLower(filepath.Base(dir)), ".app") {
			apps++
		}
	}
	// An app inside another app is a helper or an agent, not an app to quit.
	if apps != 1 || n != len(p.BundleIDs) {
		return ""
	}
	return b
}

// AppOf returns the app that an owner (a bundle id, never a path) belongs to,
// when its main executable runs from an app bundle under an Applications
// folder. A helper inside the bundle does not count.
func (s Set) AppOf(owner string) (name, bundlePath string, ok bool) {
	if owner == "" || strings.HasPrefix(owner, "/") {
		return "", "", false
	}
	b, found := s.bundles[strings.ToLower(owner)]
	if !found {
		return "", "", false
	}
	return s.Name(owner), b, true
}

// displayName names a program for people: the outermost .app bundle on its
// executable path without the suffix, else the executable's own name.
func displayName(exe string) string {
	if exe == "" {
		return ""
	}
	parts := strings.Split(filepath.Clean(exe), "/")
	for _, c := range parts[:len(parts)-1] {
		if len(c) > len(".app") && strings.EqualFold(c[len(c)-len(".app"):], ".app") {
			return c[:len(c)-len(".app")]
		}
	}
	return filepath.Base(exe)
}

// IsUserApp says whether an executable belongs to an app a person opens and
// quits: it sits inside an .app bundle that lies under an Applications folder
// (/Applications, ~/Applications, /System/Applications, or the system's
// Safari under its cryptex). Background services of macOS, helpers outside
// those folders and bare programs are not.
func IsUserApp(exe string) bool {
	if exe == "" {
		return false
	}
	parts := strings.Split(filepath.Clean(exe), "/")
	for i, c := range parts[:len(parts)-1] {
		if len(c) > len(".app") && strings.EqualFold(c[len(c)-len(".app"):], ".app") {
			for _, d := range parts[:i] {
				if d == "Applications" {
					return true
				}
			}
			return false
		}
	}
	return false
}

// IsBackground says whether a running owner is known to be a background
// process and not an app a person quits. An owner that is not in the snapshot
// is not called a background process. It is for display only and never
// decides anything.
func (s Set) IsBackground(owner string) bool {
	key := owner
	if strings.HasPrefix(owner, "/") {
		key = filepath.Clean(owner)
	}
	k := strings.ToLower(key)
	if _, known := s.names[k]; !known {
		if strings.HasPrefix(owner, "/") {
			if r, err := filepath.EvalSymlinks(key); err == nil {
				k = strings.ToLower(r)
			}
		}
		if _, known := s.names[k]; !known {
			return false
		}
	}
	return !s.apps[k]
}

// Name returns a name to show for a running owner: the app it belongs to,
// else the program's own name, else the owner string itself. It is for
// display only and never decides anything.
func (s Set) Name(owner string) string {
	key := owner
	if strings.HasPrefix(owner, "/") {
		key = filepath.Clean(owner)
	}
	if n, ok := s.names[strings.ToLower(key)]; ok && n != "" {
		return n
	}
	if strings.HasPrefix(owner, "/") {
		if r, err := filepath.EvalSymlinks(key); err == nil {
			if n, ok := s.names[strings.ToLower(r)]; ok && n != "" {
				return n
			}
		}
	}
	return owner
}

// Running reports whether any owner runs in the snapshot, and which one.
// An invalid owner is an error. If nothing matched but some processes could
// not be inspected, the answer is ErrIncomplete.
func (s Set) Running(owners []string) (bool, string, error) {
	for _, o := range owners {
		if err := validOwner(o); err != nil {
			return false, "", err
		}
	}
	for _, o := range owners {
		if s.match(o) {
			return true, o, nil
		}
	}
	if len(owners) > 0 && s.unreadable > 0 {
		return false, "", ErrIncomplete
	}
	return false, "", nil
}

func (s Set) match(owner string) bool {
	if strings.HasPrefix(owner, "/") {
		c := filepath.Clean(owner)
		if s.exes[strings.ToLower(c)] {
			return true
		}
		if r, err := filepath.EvalSymlinks(c); err == nil {
			return s.exes[strings.ToLower(r)]
		}
		return false
	}
	_, ok := s.ids[strings.ToLower(owner)]
	return ok
}

// Running takes a fresh snapshot and reports whether any owner runs. An
// invalid owner or a failed snapshot is an error, so callers fail closed.
func Running(owners []string) (bool, string, error) {
	if len(owners) == 0 {
		return false, "", nil
	}
	snap, err := Snapshot()
	if err != nil {
		return false, "", err
	}
	return NewSet(snap).Running(owners)
}

// RunningInside reports whether any process of the user runs from an
// executable that lies inside dir, and under which name. dir must be an
// absolute clean path. An executable counts when it equals dir or lies below
// it, in its plain or link-resolved form, compared without regard to case.
// The link-resolved form of dir is tried too. If nothing matched but some
// processes could not be inspected, the answer is ErrIncomplete. Names of
// processes and bundle ids play no part here.
func (s Set) RunningInside(dir string) (who string, running bool, err error) {
	if !filepath.IsAbs(dir) || filepath.Clean(dir) != dir {
		return "", false, fmt.Errorf("procs: %q is not an absolute clean path", dir)
	}
	bases := []string{strings.ToLower(dir)}
	if r, rerr := filepath.EvalSymlinks(dir); rerr == nil && !strings.EqualFold(r, dir) {
		bases = append(bases, strings.ToLower(r))
	}
	var best string
	for exe := range s.exes {
		for _, b := range bases {
			if !insideOrEqual(exe, b) {
				continue
			}
			// The map has no order: pick the smallest path so the answer
			// does not change from one call to the next.
			if best == "" || exe < best {
				best = exe
			}
		}
	}
	if best != "" {
		return s.names[best], true, nil
	}
	if s.unreadable > 0 {
		return "", false, ErrIncomplete
	}
	return "", false, nil
}

// insideOrEqual reports whether path equals base or lies below it. Both are
// clean and lower-case. A sibling that shares a name prefix does not match.
func insideOrEqual(path, base string) bool {
	if base == "/" {
		return strings.HasPrefix(path, "/")
	}
	return path == base || strings.HasPrefix(path, base+"/")
}

// RunningInside takes a fresh snapshot and reports whether any process runs
// from an executable inside dir. A failed snapshot is an error, so callers
// fail closed.
func RunningInside(dir string) (who string, running bool, err error) {
	if !filepath.IsAbs(dir) || filepath.Clean(dir) != dir {
		return "", false, fmt.Errorf("procs: %q is not an absolute clean path", dir)
	}
	snap, err := Snapshot()
	if err != nil {
		return "", false, err
	}
	return NewSet(snap).RunningInside(dir)
}

// validOwner accepts an absolute path or a dotted bundle id. A bare process
// name is refused on purpose.
func validOwner(o string) error {
	if strings.HasPrefix(o, "/") {
		return nil
	}
	if strings.Contains(o, ".") && !strings.HasPrefix(o, ".") && !strings.HasSuffix(o, ".") {
		ok := true
		for _, r := range o {
			switch {
			case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '-', r == '_':
			default:
				ok = false
			}
		}
		if ok {
			return nil
		}
	}
	return fmt.Errorf("procs: owner %q is neither a bundle id nor an absolute path", o)
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// Member is one process of a running set: a process that runs from inside one
// of the folders asked about, or whose bundle carries one of the ids.
type Member struct {
	PID int
	Exe string
	// Name is for people: the app the program belongs to, else its own name.
	Name string
	// Matched is the folder, as it was given, or the id that put the process
	// in the set.
	Matched string
}

// Members lists, in pid order, the processes of the snapshot that run from an
// executable inside one of dirs (each an absolute clean path; the link-resolved
// form is tried too, and a match on it is reported under the folder as given) or whose enclosing bundles carry one of the owners (bundle
// ids, compared without regard to case). It reads nothing from the machine: it
// is the same matching as RunningInside and Running, applied to a snapshot, for
// a caller that needs the processes and their names and not only a yes.
//
// An invalid dir or owner is an error. If nothing matched but some processes
// could not be inspected, the answer is ErrIncomplete.
func (s Snap) Members(dirs, owners []string) ([]Member, error) {
	type base struct{ low, given string }
	var bases []base
	for _, d := range dirs {
		if !filepath.IsAbs(d) || filepath.Clean(d) != d {
			return nil, fmt.Errorf("procs: %q is not an absolute clean path", d)
		}
		bases = append(bases, base{strings.ToLower(d), d})
		if r, err := filepath.EvalSymlinks(d); err == nil && !strings.EqualFold(r, d) {
			bases = append(bases, base{strings.ToLower(r), d})
		}
	}
	ids := map[string]string{}
	for _, o := range owners {
		if err := validOwner(o); err != nil || strings.HasPrefix(o, "/") {
			return nil, fmt.Errorf("procs: owner %q is not a bundle id", o)
		}
		ids[strings.ToLower(o)] = o
	}
	var out []Member
	for _, p := range s.Procs {
		matched := ""
		for _, exe := range []string{p.Exe, p.StartExe} {
			if exe == "" || matched != "" {
				continue
			}
			low := strings.ToLower(filepath.Clean(exe))
			for _, b := range bases {
				if insideOrEqual(low, b.low) {
					matched = b.given
					break
				}
			}
		}
		if matched == "" {
			for _, id := range p.BundleIDs {
				if o, ok := ids[strings.ToLower(id)]; ok {
					matched = o
					break
				}
			}
		}
		if matched != "" {
			out = append(out, Member{PID: p.PID, Exe: p.Exe, Name: displayName(p.Exe), Matched: matched})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].PID < out[j].PID })
	if len(out) == 0 && s.Unreadable > 0 && (len(dirs) > 0 || len(owners) > 0) {
		return nil, ErrIncomplete
	}
	return out, nil
}

// Seen is Members without the rule about processes that could not be read: it
// lists what was seen and says nothing about what was not. The caller decides
// what an unseen process means (see CouldBelong).
func (s Snap) Seen(dirs, owners []string) ([]Member, error) {
	t := s
	t.Unreadable = 0
	return t.Members(dirs, owners)
}

// CouldBelong lists the processes of the snapshot whose program could not be
// read and that could still be a program the caller looks for. It is the
// bound that replaces "anything unreadable". A process counts when
//
//   - the process table does not answer for it, so nothing bounds it;
//   - it belongs to a person other than me (an id of 500 or more), whatever its
//     name: another person's copy of an app is the case that must not be
//     missed, and such a process is rare enough to count every time;
//   - it is mine and the caller knows no program names (anyOfMine), so nothing
//     bounds it;
//   - its name, the kernel's 16 bytes of the program's file name, is the name
//     of one of names, both cut at 16 bytes as the kernel cuts, then compared
//     without regard to case; or
//   - its parent is in the set, a process of seen or one counted before it: a
//     child of the program is the program's own.
//
// A process of root or of the system with another name and a parent outside the
// set cannot be the program: a daemon that was started from inside the bundle
// has a readable path and is in seen, and a daemon whose path cannot be read
// carries the name of its file or is the child of a program of the set. An
// Unreadable count with no Unseen entry for it is not bounded and counts.
func (s Snap) CouldBelong(me uint32, seen []int, names []string, anyOfMine bool) []Unseen {
	in := map[int]bool{}
	for _, p := range seen {
		in[p] = true
	}
	cut := make([]string, 0, len(names))
	for _, n := range names {
		if n != "" {
			cut = append(cut, cutName(n))
		}
	}
	named := func(comm string) bool {
		comm = cutName(comm)
		for _, n := range cut {
			if strings.EqualFold(n, comm) {
				return true
			}
		}
		return false
	}
	var out []Unseen
	taken := map[int]bool{}
	for changed := true; changed; {
		changed = false
		for _, u := range s.Unseen {
			if taken[u.PID] {
				continue
			}
			could := !u.OwnerKnown ||
				(u.UID >= 500 && u.UID != me) ||
				(anyOfMine && u.UID == me) ||
				named(u.Name) ||
				in[u.PPID]
			if could {
				taken[u.PID], in[u.PID] = true, true
				out = append(out, u)
				changed = true
			}
		}
	}
	if extra := s.Unreadable - len(s.Unseen); extra > 0 {
		for i := 0; i < extra; i++ {
			out = append(out, Unseen{})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].PID < out[j].PID })
	return out
}

// maxName is the most bytes of a program's name that the kernel keeps.
const maxName = 16

// cutName cuts a name at 16 bytes, as the kernel does when it stores it. The
// cut may fall inside a character, as the kernel's does.
func cutName(s string) string {
	if len(s) > maxName {
		return s[:maxName]
	}
	return s
}
