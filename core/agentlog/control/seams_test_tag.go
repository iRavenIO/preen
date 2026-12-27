//go:build preentest

package control

import (
	"os"
	"sync"

	"golang.org/x/sys/unix"
)

// In a test build a signal reaches only a process that the test registered by
// number and start time when it started it. Everything else ends the run.

var seam struct {
	sync.Mutex
	allowed map[[2]int64]bool
	hook    func(pid int, start int64, sig unix.Signal) (handled bool, err error)
}

// AllowForTest registers a process that the test started.
func AllowForTest(pid int, start int64) {
	seam.Lock()
	defer seam.Unlock()
	if seam.allowed == nil {
		seam.allowed = map[[2]int64]bool{}
	}
	seam.allowed[[2]int64{int64(pid), start}] = true
}

// HookSignalsForTest is told of every signal. When it says handled, nothing
// else happens, so that a test with invented processes signals nothing.
func HookSignalsForTest(fn func(pid int, start int64, sig unix.Signal) (bool, error)) (restore func()) {
	seam.Lock()
	defer seam.Unlock()
	old := seam.hook
	seam.hook = fn
	return func() {
		seam.Lock()
		defer seam.Unlock()
		seam.hook = old
	}
}

func send(pid int, start int64, sig unix.Signal) error {
	seam.Lock()
	hook, ok := seam.hook, seam.allowed[[2]int64{int64(pid), start}]
	seam.Unlock()
	if hook != nil {
		if handled, err := hook(pid, start, sig); handled {
			return err
		}
	}
	if !ok || pid <= 1 || pid == os.Getpid() || pid == os.Getppid() {
		panic("control: a signal for a process that the test did not start")
	}
	// The number may belong to another process by now.
	kp, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil || int64(kp.Proc.P_starttime.Sec)*1e9+int64(kp.Proc.P_starttime.Usec)*1e3 != start {
		return unix.ESRCH
	}
	return unix.Kill(pid, sig)
}
