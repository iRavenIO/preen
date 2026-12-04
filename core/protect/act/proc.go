package act

import (
	"errors"
	"strings"

	"golang.org/x/sys/unix"

	"gitlab.com/koushamad/preen/core/procs"
)

// ProcInfo is what the system says about one process right now.
type ProcInfo struct {
	Exists bool
	Zombie bool
	UID    uint32
	Start  int64 // start time in nanoseconds since the epoch
	Path   string
}

// szomb is the process state of a program that ended and is not yet reaped.
const szomb = 5

// realLookup reads one process. It follows no path and changes nothing. The
// path is read only when wantPath is set, because it lists the person's
// processes.
func realLookup(pid int, wantPath bool) (ProcInfo, error) {
	if pid <= 1 {
		return ProcInfo{}, errors.New("not a pid Preen acts on")
	}
	kp, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil || kp.Proc.P_pid != int32(pid) {
		if e := unix.Kill(pid, 0); e == unix.ESRCH {
			return ProcInfo{}, nil
		}
		if err == nil {
			return ProcInfo{}, nil
		}
		return ProcInfo{}, err
	}
	info := ProcInfo{
		Exists: true,
		Zombie: kp.Proc.P_stat == szomb,
		UID:    kp.Eproc.Ucred.Uid,
		Start:  int64(kp.Proc.P_starttime.Sec)*1e9 + int64(kp.Proc.P_starttime.Usec)*1e3,
	}
	if wantPath && !info.Zombie {
		snap, err := procs.Snapshot()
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

func hasDirPrefix(p, dir string) bool { return p == dir || strings.HasPrefix(p, dir+"/") }
