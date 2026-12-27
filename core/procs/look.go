package procs

import (
	"errors"

	"golang.org/x/sys/unix"
)

// Info is what one process is now, read right before it is signalled.
type Info struct {
	Exists bool
	Zombie bool
	UID    uint32
	Start  int64 // start time in nanoseconds since the epoch
	Path   string
}

// szomb is the process state of a program that ended and is not yet reaped.
const szomb = 5

// sstop is the process state of a frozen program.
const sstop = 4

// Look reads one process. The path is read only when asked for.
func Look(pid int, wantPath bool) (Info, error) {
	if pid <= 1 {
		return Info{}, errors.New("not a pid Preen acts on")
	}
	kp, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil || kp.Proc.P_pid != int32(pid) {
		if e := unix.Kill(pid, 0); e == unix.ESRCH {
			return Info{}, nil
		}
		if err == nil {
			return Info{}, nil
		}
		return Info{}, err
	}
	info := Info{
		Exists: true,
		Zombie: kp.Proc.P_stat == szomb,
		UID:    kp.Eproc.Ucred.Uid,
		Start:  int64(kp.Proc.P_starttime.Sec)*1e9 + int64(kp.Proc.P_starttime.Usec)*1e3,
	}
	if wantPath && !info.Zombie {
		snap, err := Snapshot()
		if err != nil && len(snap.Procs) == 0 {
			return info, err
		}
		for _, p := range snap.Procs {
			if p.PID == pid {
				info.Path = p.Exe
			}
		}
	}
	return info, nil
}

// Parent reads the parent and the start of one process of any user, so that a
// chain of processes can be walked through those of root.
func Parent(pid int) (ppid int, start int64, err error) {
	kp, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil {
		return 0, 0, err
	}
	if kp.Proc.P_pid != int32(pid) {
		return 0, 0, errNotMine
	}
	return int(kp.Eproc.Ppid), int64(kp.Proc.P_starttime.Sec)*1e9 + int64(kp.Proc.P_starttime.Usec)*1e3, nil
}
