package procs

/*
#include <errno.h>
#include <libproc.h>
#include <stdlib.h>
#include <string.h>
#include <sys/proc_info.h>

// preen_fd_bytes returns the room needed for the descriptors of pid, or -1 with
// errno in *err.
static int preen_fd_bytes(int pid, int *err) {
	errno = 0;
	int n = proc_pidinfo(pid, PROC_PIDLISTFDS, 0, NULL, 0);
	if (n < 0 || (n == 0 && errno != 0)) {
		*err = errno != 0 ? errno : ESRCH;
		return -1;
	}
	*err = 0;
	return n;
}

// preen_fds fills buf (size bytes) with the descriptors of pid. It returns the
// number of descriptors, or -1 with errno in *err.
static int preen_fds(int pid, void *buf, int size, int *err) {
	errno = 0;
	int n = proc_pidinfo(pid, PROC_PIDLISTFDS, 0, buf, size);
	if (n < 0 || (n == 0 && errno != 0)) {
		*err = errno != 0 ? errno : ESRCH;
		return -1;
	}
	*err = 0;
	return n / (int)sizeof(struct proc_fdinfo);
}

static int preen_fd_number(void *buf, int i) { return ((struct proc_fdinfo *)buf)[i].proc_fd; }
static int preen_fd_is_vnode(void *buf, int i) { return ((struct proc_fdinfo *)buf)[i].proc_fdtype == PROX_FDTYPE_VNODE; }

// preen_vnode reads the file behind descriptor fd of pid: its device, its
// inode and the path the system reports. It returns 0, or errno.
static int preen_vnode(int pid, int fd, unsigned int *dev, unsigned long long *ino, char *path, int size) {
	struct vnode_fdinfowithpath vi;
	memset(&vi, 0, sizeof vi);
	errno = 0;
	int n = proc_pidfdinfo(pid, fd, PROC_PIDFDVNODEPATHINFO, &vi, sizeof vi);
	if (n < (int)sizeof vi) {
		return errno != 0 ? errno : ESRCH;
	}
	*dev = (unsigned int)vi.pvip.vip_vi.vi_stat.vst_dev;
	*ino = vi.pvip.vip_vi.vi_stat.vst_ino;
	strlcpy(path, vi.pvip.vip_path, size);
	return 0;
}

// preen_vnode_id is preen_vnode without the path: only the device and the inode.
static int preen_vnode_id(int pid, int fd, unsigned int *dev, unsigned long long *ino) {
	struct vnode_fdinfo vi;
	memset(&vi, 0, sizeof vi);
	errno = 0;
	int n = proc_pidfdinfo(pid, fd, PROC_PIDFDVNODEINFO, &vi, sizeof vi);
	if (n < (int)sizeof vi) {
		return errno != 0 ? errno : ESRCH;
	}
	*dev = (unsigned int)vi.pvi.vi_stat.vst_dev;
	*ino = vi.pvi.vi_stat.vst_ino;
	return 0;
}

// preen_exe copies the executable path of pid into buf and returns its length,
// or 0.
static int preen_exe(int pid, char *buf, int size) {
	return proc_pidpath(pid, buf, size);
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

// OpenTarget is one thing whose open state is asked for: a file, or a package
// that is open when any file inside it is. Paths holds the path in each form
// it may be reported in (a process lists the real path, with links resolved).
// Dev and Ino are its identity.
type OpenTarget struct {
	Paths    []string
	Dev, Ino uint64
	Tree     bool
}

// OpenState is the answer for one target: the app that has it open, or Unknown
// when the open files of the person's processes could not all be read, so that
// nobody can say that it is not open. A target found open is never Unknown.
type OpenState struct {
	By      string
	Unknown bool
	// Why says, when Unknown is set, what could not be read and which programs
	// refused to say what they have open.
	Why string
	// SystemRefusedBy names the programs of macOS that refused to describe some
	// of their open files, for a target no file of the list holds. Such
	// refusals do not make the list incomplete, but a caller that cares about
	// one of these programs can see them.
	SystemRefusedBy []string
}

// OpenFile is one open file of one process of the person.
type OpenFile struct {
	PID int
	// Name is what to show for the process: its app, else its program.
	Name     string
	Dev, Ino uint64
	// Path is the path the system reports for the open file.
	Path string
}

// OpenList is the open files of the person's own processes, from one pass. It
// holds nothing of root's processes or of other users', which cannot be seen.
// Incomplete is set when the list of processes, or the open files of one of
// them, could not be read for a reason other than the process having ended.
//
// The system refuses to describe some descriptors of its own programs (the
// agents under /System/Library, /usr/libexec and the like, such as the one that
// makes thumbnails). Those are counted in SystemRefused, their names are kept in
// SystemRefusedBy, and they do not make the list incomplete: such a program
// holds a file for a moment and never edits one of the person's documents, and
// a list that was always incomplete would refuse every item. A program inside
// an .app bundle never counts as one of those (Preview, TextEdit and Safari
// hold the person's documents), and neither does any other program. A
// descriptor of any of them that the system refuses makes the list incomplete,
// and Why names the programs that refused.
type OpenList struct {
	Files           []OpenFile
	Incomplete      bool
	Why             string
	SystemRefused   int
	SystemRefusedBy []string
}

// openList takes one pass over the open files of the person's processes. It is a
// variable so that a test can answer without reading the process list.
var openList = realOpenList

// OpenBy answers, from one pass over the open files of the person's own
// processes, which targets are open and in which app. It returns one state per
// target, in order. When the pass fails as a whole every target is Unknown.
func OpenBy(targets []OpenTarget) []OpenState {
	return openList().Match(targets)
}

// Match answers for each target from the list. A target is open when a file of
// the list has its device and inode, or its path; a Tree is open when a file of
// the list lies inside it. The app named is that of the process with the lowest
// pid that has it open. A target that is not found is Unknown when the list is
// incomplete.
func (l OpenList) Match(targets []OpenTarget) []OpenState {
	files := append([]OpenFile(nil), l.Files...)
	sort.SliceStable(files, func(i, j int) bool { return files[i].PID < files[j].PID })
	lower := make([]string, len(files))
	for i, f := range files {
		lower[i] = strings.ToLower(f.Path)
	}
	out := make([]OpenState, len(targets))
	for i, t := range targets {
		if by, ok := holder(t, files, lower); ok {
			out[i] = OpenState{By: by}
			continue
		}
		out[i] = OpenState{Unknown: l.Incomplete, SystemRefusedBy: append([]string(nil), l.SystemRefusedBy...)}
		if l.Incomplete {
			out[i].Why = l.Why
		}
	}
	return out
}

func holder(t OpenTarget, files []OpenFile, lower []string) (string, bool) {
	var bases []string
	for _, p := range t.Paths {
		if p != "" {
			bases = append(bases, strings.ToLower(filepath.Clean(p)))
		}
	}
	for i, f := range files {
		if t.Ino != 0 && f.Ino == t.Ino && f.Dev == t.Dev {
			return nameOf(f), true
		}
		for _, b := range bases {
			if lower[i] == b || t.Tree && strings.HasPrefix(lower[i], strings.TrimSuffix(b, "/")+"/") {
				return nameOf(f), true
			}
		}
	}
	return "", false
}

func nameOf(f OpenFile) string {
	if f.Name != "" {
		return f.Name
	}
	return fmt.Sprintf("process %d", f.PID)
}

// vanished says a process or a descriptor went away during the pass. That is
// not a failure.
func vanished(e syscall.Errno) bool {
	return e == syscall.ESRCH || e == syscall.EBADF || e == syscall.ENOENT
}

// fdRefusals counts descriptors that the system would not describe, for a
// process that was otherwise read.
type fdRefusals struct {
	pid, n int
	err    syscall.Errno
}

func (e *fdRefusals) Error() string {
	return fmt.Sprintf("procs: %d open files of process %d could not be described: %v", e.n, e.pid, e.err)
}

// openFilesOfPID lists the open files (descriptors that lead to a file or a
// folder) of one process. A process that has ended gives nothing and no error.
// A descriptor that the system refuses to describe does not stop the others: the
// files that were read come back with an *fdRefusals error.
var openFilesOfPID = realOpenFilesOfPID

func realOpenFilesOfPID(pid int) ([]OpenFile, error) {
	var cerr C.int
	size := int(C.preen_fd_bytes(C.int(pid), &cerr))
	if size < 0 {
		if e := syscall.Errno(cerr); vanished(e) {
			return nil, nil
		} else {
			return nil, fmt.Errorf("procs: open files of process %d: %w", pid, e)
		}
	}
	// The number of descriptors may grow between the two calls.
	size += size/4 + 16*int(unsafe.Sizeof(C.struct_proc_fdinfo{}))
	buf := C.malloc(C.size_t(size))
	defer C.free(buf)
	n := int(C.preen_fds(C.int(pid), buf, C.int(size), &cerr))
	if n < 0 {
		if e := syscall.Errno(cerr); vanished(e) {
			return nil, nil
		} else {
			return nil, fmt.Errorf("procs: open files of process %d: %w", pid, e)
		}
	}
	var out []OpenFile
	var refused *fdRefusals
	path := make([]byte, 1024)
	for i := 0; i < n; i++ {
		if C.preen_fd_is_vnode(buf, C.int(i)) == 0 {
			continue
		}
		var dev C.uint
		var ino C.ulonglong
		if e := syscall.Errno(C.preen_vnode(C.int(pid), C.preen_fd_number(buf, C.int(i)), &dev, &ino,
			(*C.char)(unsafe.Pointer(&path[0])), C.int(len(path)))); e != 0 {
			switch {
			case vanished(e):
			case e == syscall.EPERM || e == syscall.EACCES:
				if refused == nil {
					refused = &fdRefusals{pid: pid, err: e}
				}
				refused.n++
			default:
				return out, fmt.Errorf("procs: open file of process %d: %w", pid, e)
			}
			continue
		}
		end := 0
		for end < len(path) && path[end] != 0 {
			end++
		}
		out = append(out, OpenFile{PID: pid, Dev: uint64(dev), Ino: uint64(ino), Path: string(path[:end])})
	}
	if refused != nil {
		return out, refused
	}
	return out, nil
}

// exePath gives the path of the program a process runs, or "".
var exePath = func(pid int) string {
	buf := make([]byte, pathMax)
	n := int(C.preen_exe(C.int(pid), (*C.char)(unsafe.Pointer(&buf[0])), C.int(len(buf))))
	if n <= 0 {
		return ""
	}
	return string(buf[:n])
}

// systemProgramDirs are the places of the system's own programs that have no
// window: the agents and tools of macOS.
var systemProgramDirs = []string{"/System/Library/", "/usr/libexec/", "/usr/sbin/", "/usr/bin/", "/sbin/", "/bin/", "/Library/Apple/"}

// insideApp says whether a program lies inside an .app bundle.
func insideApp(exe string) bool {
	parts := strings.Split(filepath.Clean(exe), "/")
	for _, c := range parts[:len(parts)-1] {
		if len(c) > len(".app") && strings.EqualFold(c[len(c)-len(".app"):], ".app") {
			return true
		}
	}
	return false
}

// systemProgram says whether a program is one of the system's own agents or
// tools: it lies under /System/Library, /usr/libexec, /usr/sbin, /usr/bin,
// /sbin, /bin or /Library/Apple, and not inside an .app bundle. A program inside
// an .app is never one, wherever the bundle lies, because the apps that hold
// the person's documents (Preview, TextEdit, QuickTime Player, Safari) are
// under /System too. A program whose path is not known is not.
func systemProgram(exe string) bool {
	if exe == "" || insideApp(exe) {
		return false
	}
	for _, p := range systemProgramDirs {
		if strings.HasPrefix(exe, p) {
			return true
		}
	}
	return false
}

// collect takes the open files of the given processes. A process whose open
// files cannot be read makes the list incomplete, except that descriptors the
// system refuses to describe in one of its own programs, and such a program the
// system refuses as a whole, are only counted. Why
// names the programs that made the list incomplete.
func collect(pids []int, ofPID func(int) ([]OpenFile, error), exe func(int) string) OpenList {
	var l OpenList
	var bad, sys []string
	addName := func(list *[]string, n string) {
		for _, x := range *list {
			if x == n {
				return
			}
		}
		*list = append(*list, n)
	}
	for _, pid := range pids {
		files, err := ofPID(pid)
		path := ""
		if err != nil || len(files) > 0 {
			path = exe(pid)
		}
		name := displayName(path)
		var refused *fdRefusals
		switch {
		case err == nil:
		case errors.As(err, &refused) && systemProgram(path):
			l.SystemRefused += refused.n
			addName(&sys, name)
		case errors.Is(err, syscall.EPERM) && systemProgram(path):
			// The system refuses the whole process: one of its own tools that
			// runs with other rights for the person (login, for each Terminal
			// window). It holds no file of the person's that an app would.
			l.SystemRefused++
			addName(&sys, name)
		default:
			if !l.Incomplete {
				l.Why = err.Error()
			}
			l.Incomplete = true
			if name == "" {
				name = fmt.Sprintf("process %d", pid)
			}
			addName(&bad, name)
		}
		for _, f := range files {
			f.Name = displayName(path)
			l.Files = append(l.Files, f)
		}
	}
	if len(bad) > 0 {
		l.Why += " (refused by: " + strings.Join(bad, ", ") + ")"
	}
	sort.Strings(sys)
	l.SystemRefusedBy = sys
	return l
}

// ownPIDs lists the processes of the person. A process whose user cannot be
// read, for a reason other than having ended, makes the answer incomplete.
func ownPIDs() (pids []int, incomplete bool, err error) {
	all, got, err := listPIDs()
	if err != nil {
		return nil, false, err
	}
	me := uint(os.Getuid())
	for _, p := range all[:got] {
		pid := int(p)
		if pid <= 0 {
			continue
		}
		u, _, e := readUID(pid)
		switch {
		case e == syscall.ESRCH:
		case e != 0:
			// The process table says whose it is, where proc_pidinfo refuses
			// the processes of root and of the system.
			k, kerr := readKinfo(pid)
			switch {
			case kerr == syscall.ESRCH:
			case kerr != 0:
				incomplete = true
			case uint(k.UID) == me:
				pids = append(pids, pid)
			}
		case u == me:
			pids = append(pids, pid)
		}
	}
	return pids, incomplete, nil
}

func realOpenList() OpenList {
	pids, incomplete, err := ownPIDs()
	if err != nil {
		return OpenList{Incomplete: true, Why: err.Error()}
	}
	l := collect(pids, openFilesOfPID, exePath)
	if incomplete {
		if l.Incomplete {
			l.Why += "; the owner of some processes could not be read"
		} else {
			l.Incomplete, l.Why = true, "the owner of some processes could not be read"
		}
	}
	return l
}
