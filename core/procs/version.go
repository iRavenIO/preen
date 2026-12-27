package procs

/*
#include <libproc.h>
#include <stdint.h>
#include <string.h>

// The unique identifiers of a process (XNU bsd/sys/proc_info.h, not in the
// SDK): flavor 17, 56 bytes.
struct preen_uniq {
	uint8_t uuid[16];
	uint64_t unique;
	uint64_t parent_unique;
	int32_t idversion;
	int32_t orig_ppidversion;
	uint64_t reserve2;
	uint64_t reserve3;
};

static int preen_uniq_info(int pid, struct preen_uniq *u) {
	memset(u, 0, sizeof *u);
	return proc_pidinfo(pid, 17, 0, u, sizeof *u);
}
*/
import "C"

import (
	"errors"
	"fmt"
	"unsafe"

	"golang.org/x/sys/unix"
)

// Identity says which program a process number stands for now.
type Identity struct {
	Start int64 // start time in nanoseconds since the epoch
	UID   uint32
	// IDVersion is the number in the audit token. An exec gives the process a
	// new one while its number and start stay; a fork gives the child a number
	// and a version of its own, and nothing of the parent's. So a process is
	// followed by number and start, and its version is read again each time.
	IDVersion uint32
	// Unique is never given twice in one boot and stays over an exec.
	// ParentUnique is that of the process that made it, and stays when the
	// parent ends and the child gets another parent.
	Unique, ParentUnique uint64
}

// Version reads the identity of a process of any user that the caller may see.
// The start time is read before and after, so that all of it belongs to the
// same process.
func Version(pid int) (Identity, error) {
	_, before, err := Parent(pid)
	if err != nil {
		return Identity{}, err
	}
	var u C.struct_preen_uniq
	if n := C.preen_uniq_info(C.int(pid), &u); n != C.int(C.sizeof_struct_preen_uniq) {
		return Identity{}, errors.New("procs: the system did not answer")
	}
	kp, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil || int(kp.Proc.P_pid) != pid || kp.Proc.P_stat == szomb {
		return Identity{}, errNotMine
	}
	after := int64(kp.Proc.P_starttime.Sec)*1e9 + int64(kp.Proc.P_starttime.Usec)*1e3
	if after != before {
		return Identity{}, errors.New("procs: the number belongs to another process now")
	}
	return Identity{Start: after, UID: kp.Eproc.Ucred.Uid, IDVersion: uint32(u.idversion),
		Unique: uint64(u.unique), ParentUnique: uint64(u.parent_unique)}, nil
}

// TableAll reads the processes of every user.
func TableAll() ([]Row, error) {
	var kps []unix.KinfoProc
	var err error
	// The table can grow between the size call and the read.
	for range 4 {
		kps, err = unix.SysctlKinfoProcSlice("kern.proc.all")
		if !errors.Is(err, unix.ENOMEM) {
			break
		}
	}
	if err != nil {
		return nil, fmt.Errorf("procs: cannot read the process table: %w", err)
	}
	rows := make([]Row, 0, len(kps))
	for i := range kps {
		if kps[i].Proc.P_pid > 0 {
			rows = append(rows, anyRow(&kps[i]))
		}
	}
	return rows, nil
}

// ExeOf is Path for a process of any user.
func ExeOf(pid int, start int64) (string, error) {
	check := func() error {
		_, got, err := Parent(pid)
		if err == nil && got != start {
			err = errors.New("procs: the number belongs to another process now")
		}
		return err
	}
	if err := check(); err != nil {
		return "", err
	}
	var buf [pathMax]byte
	n := int(C.proc_pidpath(C.int(pid), unsafe.Pointer(&buf[0]), C.uint32_t(len(buf))))
	if n <= 0 || n > len(buf) {
		return "", errors.New("procs: the system did not answer")
	}
	if err := check(); err != nil {
		return "", err
	}
	return string(buf[:n]), nil
}
