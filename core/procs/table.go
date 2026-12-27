package procs

/*
#include <errno.h>
#include <libproc.h>
#include <string.h>
#include <sys/proc_info.h>
#include <sys/sysctl.h>

// preen_procargs fills buf with the KERN_PROCARGS2 answer of pid. It returns
// 0 and sets *len, else errno.
static int preen_procargs(int pid, void *buf, size_t *len) {
	int mib[3] = {CTL_KERN, KERN_PROCARGS2, pid};
	errno = 0;
	if (sysctl(mib, 3, buf, len, NULL, 0) != 0) {
		return errno != 0 ? errno : EINVAL;
	}
	return 0;
}

// preen_cwd copies the current folder of pid into buf. It returns the length,
// or 0 on failure.
static int preen_cwd(int pid, char *buf, int size) {
	struct proc_vnodepathinfo info;
	memset(&info, 0, sizeof info);
	int n = proc_pidinfo(pid, PROC_PIDVNODEPATHINFO, 0, &info, sizeof info);
	if (n < (int)sizeof info) {
		return 0;
	}
	size_t len = strnlen(info.pvi_cdir.vip_path, sizeof info.pvi_cdir.vip_path);
	if (len >= (size_t)size) {
		return 0;
	}
	memcpy(buf, info.pvi_cdir.vip_path, len);
	return (int)len;
}

static int preen_exe(int pid, char *buf, int size) {
	return proc_pidpath(pid, buf, size);
}
*/
import "C"

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// Row is one process of the current user as the process table names it. No path
// is read for it.
type Row struct {
	PID, PPID int
	Start     int64 // start time in nanoseconds since the epoch
	Zombie    bool
	Name      string // at most 16 bytes, as the kernel keeps it
	// Stopped says that the process is frozen (SSTOP).
	Stopped bool
	// PGID is its process group, TPGID the foreground group of its
	// controlling terminal, which TTY says it has.
	PGID, TPGID int
	TTY         bool
	// UID is its effective user.
	UID uint32
}

// Program is what a process was started as. It never holds the environment.
type Program struct {
	Path string   // the path given to exec; a link is not resolved
	Args []string // argv, the first is the name the caller chose
	Cut  bool     // not all arguments are here
}

// maxArgBytes is how much of the arguments is kept.
const maxArgBytes = 64 << 10

var errNotMine = errors.New("procs: no such process of the current user")

// Table lists all processes of the current user, those whose real and effective
// user are ours, from one answer of the process table.
func Table() ([]Row, error) {
	uid := os.Getuid()
	var kps []unix.KinfoProc
	var err error
	// The table can grow between the size call and the read.
	for range 4 {
		kps, err = unix.SysctlKinfoProcSlice("kern.proc.uid", uid)
		if !errors.Is(err, unix.ENOMEM) {
			break
		}
	}
	if err != nil {
		return nil, fmt.Errorf("procs: cannot read the process table: %w", err)
	}
	rows := make([]Row, 0, len(kps))
	for i := range kps {
		if r, ok := rowOf(&kps[i]); ok {
			rows = append(rows, r)
		}
	}
	return rows, nil
}

func rowOf(kp *unix.KinfoProc) (Row, bool) {
	uid := uint32(os.Getuid())
	if kp.Proc.P_pid <= 0 || kp.Eproc.Pcred.P_ruid != uid || kp.Eproc.Ucred.Uid != uid {
		return Row{}, false
	}
	return anyRow(kp), true
}

// anyRow is the row of a process of any user.
func anyRow(kp *unix.KinfoProc) Row {
	name := kp.Proc.P_comm[:]
	n := 0
	for n < len(name) && name[n] != 0 {
		n++
	}
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(name[i])
	}
	return Row{
		PID:     int(kp.Proc.P_pid),
		PPID:    int(kp.Eproc.Ppid),
		Start:   int64(kp.Proc.P_starttime.Sec)*1e9 + int64(kp.Proc.P_starttime.Usec)*1e3,
		Zombie:  kp.Proc.P_stat == szomb,
		Name:    string(b),
		Stopped: kp.Proc.P_stat == sstop,
		PGID:    int(kp.Eproc.Pgid),
		TPGID:   int(kp.Eproc.Tpgid),
		TTY:     kp.Eproc.Tdev != -1,
		UID:     kp.Eproc.Ucred.Uid,
	}
}

// lookRow reads one live process of the current user. A variable so that a test
// can change the answer between two reads.
var lookRow = func(pid int) (Row, error) {
	kp, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil {
		return Row{}, errNotMine
	}
	r, ok := rowOf(kp)
	if !ok || r.PID != pid || r.Zombie {
		return Row{}, errNotMine
	}
	return r, nil
}

// same says whether pid is still the process that started at start. A number is
// used again, so every read of one process asks before and after.
func same(pid int, start int64) error {
	r, err := lookRow(pid)
	if err != nil {
		return err
	}
	if r.Start != start {
		return errors.New("procs: the number belongs to another process now")
	}
	return nil
}

// readProcArgs fills buf with the KERN_PROCARGS2 answer of pid. A variable so
// that a test can hand in hostile bytes and watch the buffer.
var readProcArgs = func(pid int, buf []byte) (int, error) {
	n := C.size_t(len(buf))
	if e := C.preen_procargs(C.int(pid), unsafe.Pointer(&buf[0]), &n); e != 0 {
		return 0, syscall.Errno(e)
	}
	return int(n), nil
}

// Args reads the arguments of the process pid that started at start.
//
// The answer of the system also holds the environment, which holds keys. Only
// the arguments are copied out, and the whole buffer is wiped before return.
func Args(pid int, start int64) (Program, error) {
	if err := same(pid, start); err != nil {
		return Program{}, err
	}
	// The buffer must hold the whole argument area: into a smaller one the
	// kernel copies the END of the area, which is environment only.
	max, err := unix.SysctlUint32("kern.argmax")
	if err != nil || max == 0 {
		return Program{}, errors.New("procs: cannot size the argument buffer")
	}
	// The kernel refuses a buffer larger than the largest argument area.
	buf := make([]byte, int(max))
	defer clear(buf)
	n, err := readProcArgs(pid, buf)
	if err != nil {
		return Program{}, fmt.Errorf("procs: cannot read the arguments: %w", err)
	}
	if n < 0 || n > len(buf) {
		return Program{}, errors.New("procs: the arguments did not fit")
	}
	p, err := parseArgs(buf[:n])
	if err != nil {
		return Program{}, err
	}
	if err := same(pid, start); err != nil {
		return Program{}, err
	}
	return p, nil
}

var errArgsForm = errors.New("procs: the arguments have an unknown form")

// parseArgs reads a KERN_PROCARGS2 answer: argc, the exec path, zeros up to a
// multiple of 8 from the start of the path, argc strings, then the
// environment. Nothing behind the last argument is read.
//
// The place of the first argument is computed, not found by skipping zeros: an
// empty first argument is a zero too, and skipping it would take the first
// environment entry for an argument.
//
// A program can write over its own argument area. Two empty strings in a row
// are what is left of a longer area that a new title did not fill, so the
// reading stops there. A program that instead joins its arguments into fewer
// strings, and leaves no zeros, makes the count reach into the environment;
// this cannot be seen from outside. Such a string has the form NAME=value, and
// the caller must mask it.
func parseArgs(b []byte) (Program, error) {
	if len(b) < 4 {
		return Program{}, errArgsForm
	}
	argc := int(int32(binary.LittleEndian.Uint32(b)))
	b = b[4:]
	end := bytes.IndexByte(b, 0)
	if end <= 0 {
		return Program{}, errArgsForm
	}
	first := (end + 1 + 7) &^ 7
	if first > len(b) {
		return Program{}, errArgsForm
	}
	for _, c := range b[end:first] {
		if c != 0 {
			return Program{}, errArgsForm
		}
	}
	p := Program{Path: string(b[:end])}
	rest := b[first:]
	if argc < 0 || argc > len(rest) {
		p.Cut = true
		return p, nil
	}
	room := maxArgBytes
	for i := range argc {
		j := bytes.IndexByte(rest, 0)
		if j < 0 {
			// Fewer strings than argc: the count is not to be trusted, so none
			// of them is surely an argument.
			return Program{Path: p.Path, Cut: true}, nil
		}
		if j == 0 && i > 0 && len(p.Args) > 0 && p.Args[len(p.Args)-1] == "" && !p.Cut {
			p.Args = p.Args[:len(p.Args)-1]
			p.Cut = true
			break
		}
		switch {
		case room <= 0:
			p.Cut = true
		case j+1 > room:
			p.Args = append(p.Args, string(rest[:room]))
			p.Cut, room = true, 0
		default:
			p.Args = append(p.Args, string(rest[:j]))
			room -= j + 1
		}
		rest = rest[j+1:]
	}
	return p, nil
}

// Path reads the program file of the process pid that started at start. It
// fails for a program whose file is gone.
func Path(pid int, start int64) (string, error) {
	return text(pid, start, func(buf *C.char, size C.int) C.int { return C.preen_exe(C.int(pid), buf, size) })
}

// Folder reads the current folder of the process pid that started at start.
func Folder(pid int, start int64) (string, error) {
	return text(pid, start, func(buf *C.char, size C.int) C.int { return C.preen_cwd(C.int(pid), buf, size) })
}

func text(pid int, start int64, read func(*C.char, C.int) C.int) (string, error) {
	if err := same(pid, start); err != nil {
		return "", err
	}
	var buf [pathMax]byte
	n := int(read((*C.char)(unsafe.Pointer(&buf[0])), C.int(len(buf))))
	if n <= 0 || n > len(buf) {
		return "", errors.New("procs: the system did not answer")
	}
	if err := same(pid, start); err != nil {
		return "", err
	}
	return string(buf[:n]), nil
}
