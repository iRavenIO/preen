//go:build preentest

package memory

import (
	"context"
	"errors"
	"io/fs"
	"sync"
	"time"
)

var (
	seamMu     sync.Mutex
	kernelStub func() (Raw, error)
	procStub   func() ([]Process, int, error)
	idStub     func(path string) string
	kindStub   func(pid int) (regular, known bool)
	selfStub   *self
	inspStub   func(pid int) (Process, bool, error)
	askStub    func(t QuitTarget, force bool) (bool, error)
	statStub   func(path string) (fileMeta, error)
	purgeStub  func(ctx context.Context) (int, string, error)
	openStub   func(bundle, id string) int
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

func selfIdentity() (self, error) {
	seamMu.Lock()
	s := selfStub
	seamMu.Unlock()
	if s == nil {
		return self{}, errors.New("memory: no own identity in a test build")
	}
	c := *s
	c.Ancestors = append([]Ancestor(nil), s.Ancestors...)
	return c, nil
}

// inspectPID and requestQuit fail closed with no stub: nothing can be read
// and nothing is ever asked to quit.

func inspectPID(pid int) (Process, bool, error) {
	seamMu.Lock()
	f := inspStub
	seamMu.Unlock()
	if f == nil {
		return Process{}, false, errors.New("memory: no process inspection in a test build")
	}
	return f(pid)
}

func requestQuit(t QuitTarget, force bool) (bool, error) {
	seamMu.Lock()
	f := askStub
	seamMu.Unlock()
	if f == nil {
		return false, errors.New("memory: no quit request in a test build")
	}
	return f(t, force)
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
// its executable. The engine runs as user 501, its only ancestor is its
// parent, and the chain is readable; change that with SetUserForTest and
// SetAncestorsForTest.
func SetSelfForTest(pid, ppid int, exe string) (restore func()) {
	seamMu.Lock()
	prev := selfStub
	s := &self{PID: pid, PPID: ppid, Exe: exe, UID: 501, EUID: 501}
	if ppid > 0 {
		s.Ancestors = []Ancestor{{PID: ppid}}
	}
	selfStub = s
	seamMu.Unlock()
	return func() { seamMu.Lock(); selfStub = prev; seamMu.Unlock() }
}

func editSelf(f func(*self)) (restore func()) {
	seamMu.Lock()
	prev := selfStub
	var s self
	if prev != nil {
		s = *prev
	}
	f(&s)
	selfStub = &s
	seamMu.Unlock()
	return func() { seamMu.Lock(); selfStub = prev; seamMu.Unlock() }
}

// SetUserForTest sets the real and the effective user of the engine.
func SetUserForTest(uid, euid uint32) (restore func()) {
	return editSelf(func(s *self) { s.UID, s.EUID = uid, euid })
}

// SetAncestorsForTest sets the engine's parent chain, nearest first, and
// whether it could be read in full.
func SetAncestorsForTest(chain []Ancestor, readable bool) (restore func()) {
	return editSelf(func(s *self) {
		s.Ancestors = append([]Ancestor(nil), chain...)
		s.AncestorsUnreadable = !readable
	})
}

// SetInspectForTest sets the lookup of one process by pid: its start time,
// user and executable as they are now, and whether it exists.
func SetInspectForTest(f func(pid int) (Process, bool, error)) (restore func()) {
	seamMu.Lock()
	prev := inspStub
	inspStub = f
	seamMu.Unlock()
	return func() { seamMu.Lock(); inspStub = prev; seamMu.Unlock() }
}

// SetRequestQuitForTest sets the request to quit. No test build ever asks a
// real process.
func SetRequestQuitForTest(f func(t QuitTarget, force bool) (bool, error)) (restore func()) {
	seamMu.Lock()
	prev := askStub
	askStub = f
	seamMu.Unlock()
	return func() { seamMu.Lock(); askStub = prev; seamMu.Unlock() }
}

// statNoFollow and runPurge fail closed with no stub: no file can be looked
// at, so purge is never trusted, and nothing is ever run.

func statNoFollow(path string) (fileMeta, error) {
	seamMu.Lock()
	f := statStub
	seamMu.Unlock()
	if f == nil {
		return fileMeta{}, errors.New("memory: no file lookup in a test build")
	}
	return f(path)
}

func runPurge(ctx context.Context) (int, string, error) {
	seamMu.Lock()
	f := purgeStub
	seamMu.Unlock()
	if f == nil {
		return -1, "", errors.New("memory: no command run in a test build")
	}
	return f(ctx)
}

// SetFileMetaForTest sets the lookup of one path without following links:
// its mode (fs.ModeSymlink for a link) and its owner.
func SetFileMetaForTest(f func(path string) (mode fs.FileMode, uid uint32, err error)) (restore func()) {
	seamMu.Lock()
	prev := statStub
	statStub = func(path string) (fileMeta, error) {
		m, u, err := f(path)
		return fileMeta{Mode: m, UID: u}, err
	}
	seamMu.Unlock()
	return func() { seamMu.Lock(); statStub = prev; seamMu.Unlock() }
}

// SetPurgeForTest sets the run of the command: its exit status, the end of its
// stderr and an error. No test build ever runs a real command.
func SetPurgeForTest(f func(ctx context.Context) (exit int, stderrTail string, err error)) (restore func()) {
	seamMu.Lock()
	prev := purgeStub
	purgeStub = f
	seamMu.Unlock()
	return func() { seamMu.Lock(); purgeStub = prev; seamMu.Unlock() }
}

// SetFreePauseForTest sets how long Free waits after the command before it
// reads the figures again.
func SetFreePauseForTest(d time.Duration) (restore func()) {
	prev := freePause
	freePause = d
	return func() { freePause = prev }
}

// SetQuitWaitsForTest sets how long a quit waits for the app to end after a
// graceful request and after a force request, and how often it looks. It
// exists only in test builds, so that a test of an app that stays running does
// not wait the real ten seconds.
func SetQuitWaitsForTest(graceful, force, poll time.Duration) (restore func()) {
	pw, pe, pp := quitWait, forceWait, pollEvery
	quitWait, forceWait, pollEvery = graceful, force, poll
	return func() { quitWait, forceWait, pollEvery = pw, pe, pp }
}

// SetStayClockForTest replaces the clock that dates the permission to force an
// app that stayed running. It exists only in test builds.
func SetStayClockForTest(now func() time.Time) (restore func()) {
	prev := stayClock
	stayClock = now
	return func() { stayClock = prev }
}

// openApp fails closed with no stub: no app is ever opened in a test build.
func openApp(bundle, id string) (result int, installed bool) {
	seamMu.Lock()
	f := openStub
	seamMu.Unlock()
	if f == nil {
		return 0, false
	}
	return f(bundle, id), true
}

// SetOpenForTest sets the answer to a request to open an app. It exists only
// in test builds. The returned function puts the previous setting back.
func SetOpenForTest(f func(bundle, id string) int) (restore func()) {
	seamMu.Lock()
	prev := openStub
	openStub = f
	seamMu.Unlock()
	return func() { seamMu.Lock(); openStub = prev; seamMu.Unlock() }
}
