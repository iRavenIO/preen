package dupes

import (
	"fmt"
	"runtime"
	"unsafe"

	"golang.org/x/sys/unix"
)

// Disk I/O policy of the calling thread (sys/resource.h).
const (
	iopolCmdGet      = 1
	iopolCmdSet      = 2
	iopolScopeThread = 1 // IOPOL_SCOPE_THREAD; 2 is IOPOL_SCOPE_DARWIN_BG, a process-wide policy
	iopolTypeDisk    = 0
	iopolUtility     = 4
)

type iopolParam struct {
	scope  int32
	iotype int32
	policy int32
}

func iopol(cmd int, policy int) (int, error) {
	p := iopolParam{scope: iopolScopeThread, iotype: iopolTypeDisk, policy: int32(policy)}
	_, _, e := unix.Syscall(unix.SYS_IOPOLICYSYS, uintptr(cmd), uintptr(unsafe.Pointer(&p)), 0)
	if e != 0 {
		return 0, e
	}
	return int(p.policy), nil
}

// utilityPriority pins the calling goroutine to its thread and sets that
// thread's disk I/O policy to utility. restore puts the old policy back and
// frees the goroutine. If the policy cannot be read back as utility, the
// thread is released unchanged and an error is returned.
func utilityPriority() (restore func(), err error) {
	runtime.LockOSThread()
	prev, err := iopol(iopolCmdGet, 0)
	if err != nil {
		runtime.UnlockOSThread()
		return nil, fmt.Errorf("dupes: read I/O priority: %w", err)
	}
	if _, err := iopol(iopolCmdSet, iopolUtility); err != nil {
		runtime.UnlockOSThread()
		return nil, fmt.Errorf("dupes: set utility I/O priority: %w", err)
	}
	got, err := iopol(iopolCmdGet, 0)
	if err != nil || got != iopolUtility {
		iopol(iopolCmdSet, prev)
		runtime.UnlockOSThread()
		return nil, fmt.Errorf("dupes: utility I/O priority did not take (got %d, err %v)", got, err)
	}
	return func() {
		// If the old policy cannot be put back, the goroutine stays pinned: the
		// thread ends with it instead of going back to the pool at utility.
		if _, err := iopol(iopolCmdSet, prev); err == nil {
			runtime.UnlockOSThread()
		}
	}, nil
}
