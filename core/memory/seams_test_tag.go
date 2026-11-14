//go:build preentest

package memory

import (
	"errors"
	"sync"
)

var (
	seamMu     sync.Mutex
	kernelStub func() (Raw, error)
	procStub   func() ([]Process, int, error)
	idStub     func(path string) string
	kindStub   func(pid int) (regular, known bool)
	selfStub   *self
)

// In a test build none of the real readers is ever called. With no stub set,
// the kernel, the process list and the engine's identity fail, so Take fails
// closed. An unset bundle id reader returns no id, and an unset app kind
// lookup says unknown, which never allows a quit.

func readKernel() (Raw, error) {
	seamMu.Lock()
	f := kernelStub
	seamMu.Unlock()
	if f == nil {
		return Raw{}, errors.New("memory: no kernel figures in a test build")
	}
	return f()
}

func listProcesses() ([]Process, int, error) {
	seamMu.Lock()
	f := procStub
	seamMu.Unlock()
	if f == nil {
		return nil, 0, errors.New("memory: no process list in a test build")
	}
	return f()
}

func bundleID(path string) string {
	seamMu.Lock()
	f := idStub
	seamMu.Unlock()
	if f == nil {
		return ""
	}
	return f(path)
}

func appKind(pid int) (regular, known bool) {
	seamMu.Lock()
	f := kindStub
	seamMu.Unlock()
	if f == nil {
		return false, false
	}
	return f(pid)
}

func selfIdentity() (pid, ppid int, exe string, err error) {
	seamMu.Lock()
	s := selfStub
	seamMu.Unlock()
	if s == nil {
		return 0, 0, "", errors.New("memory: no own identity in a test build")
	}
	return s.PID, s.PPID, s.Exe, nil
}

// SetKernelForTest sets the kernel figures. It exists only in test builds.
// The returned function puts the previous setting back.
func SetKernelForTest(f func() (Raw, error)) (restore func()) {
	seamMu.Lock()
	prev := kernelStub
	kernelStub = f
	seamMu.Unlock()
	return func() { seamMu.Lock(); kernelStub = prev; seamMu.Unlock() }
}

// SetProcessesForTest sets the process list and the count of processes that
// could not be read.
func SetProcessesForTest(f func() ([]Process, int, error)) (restore func()) {
	seamMu.Lock()
	prev := procStub
	procStub = f
	seamMu.Unlock()
	return func() { seamMu.Lock(); procStub = prev; seamMu.Unlock() }
}

// SetBundleIDForTest sets the bundle id reader.
func SetBundleIDForTest(f func(path string) string) (restore func()) {
	seamMu.Lock()
	prev := idStub
	idStub = f
	seamMu.Unlock()
	return func() { seamMu.Lock(); idStub = prev; seamMu.Unlock() }
}

// SetAppKindForTest sets the app kind lookup.
func SetAppKindForTest(f func(pid int) (regular, known bool)) (restore func()) {
	seamMu.Lock()
	prev := kindStub
	kindStub = f
	seamMu.Unlock()
	return func() { seamMu.Lock(); kindStub = prev; seamMu.Unlock() }
}

// SetSelfForTest sets the engine's own pid, its parent's pid and the path of
// its executable.
func SetSelfForTest(pid, ppid int, exe string) (restore func()) {
	seamMu.Lock()
	prev := selfStub
	selfStub = &self{PID: pid, PPID: ppid, Exe: exe}
	seamMu.Unlock()
	return func() { seamMu.Lock(); selfStub = prev; seamMu.Unlock() }
}
