//go:build preentest

package startup

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"gitlab.com/koushamad/preen/core/paths"
)

var (
	seamMu   sync.Mutex
	runStub  func(args []string) (exit int, stdout string, err error)
	uidStub  *uint32
	selfStub *selfInfo
	openStub func(name string)
)

func beforeOpen(name string) {
	seamMu.Lock()
	f := openStub
	seamMu.Unlock()
	if f != nil {
		f(name)
	}
}

// SetBeforeOpenForTest sets a function that runs between the look at a plist
// and its opening, so that a test can swap the file there.
func SetBeforeOpenForTest(f func(name string)) (restore func()) {
	seamMu.Lock()
	prev := openStub
	openStub = f
	seamMu.Unlock()
	return func() { seamMu.Lock(); openStub = prev; seamMu.Unlock() }
}

// In a test build none of the real readers is ever called. With no stub set,
// launchctl cannot be run and the engine's identity is unknown, so a snapshot
// fails closed.

func launchctlRun(ctx context.Context, args []string) (runOutput, error) {
	if err := vetArgs(args); err != nil {
		return runOutput{}, err
	}
	seamMu.Lock()
	f := runStub
	seamMu.Unlock()
	if f == nil {
		return runOutput{}, errors.New("startup: no launchctl in a test build")
	}
	exit, out, err := f(append([]string(nil), args...))
	if err != nil {
		return runOutput{}, err
	}
	return runOutput{Exit: exit, Stdout: out}, nil
}

func ownUID() uint32 {
	seamMu.Lock()
	defer seamMu.Unlock()
	if uidStub == nil {
		return 501
	}
	return *uidStub
}

func selfIdentity() selfInfo {
	seamMu.Lock()
	defer seamMu.Unlock()
	if selfStub == nil {
		return selfInfo{PID: 4242, Ancestors: []int{4000, 1}, ChainReadable: true}
	}
	c := *selfStub
	c.Ancestors = append([]int(nil), selfStub.Ancestors...)
	return c
}

// SetLaunchctlForTest sets the answer of every run of launchctl: the exit
// status, the text of stdout and an error. It sees the argument list that
// passed the check of the read forms. No test build ever runs the real
// program.
func SetLaunchctlForTest(f func(args []string) (exit int, stdout string, err error)) (restore func()) {
	seamMu.Lock()
	prev := runStub
	runStub = f
	seamMu.Unlock()
	return func() { seamMu.Lock(); runStub = prev; seamMu.Unlock() }
}

// SetUIDForTest sets the engine's own user id (501 without it).
func SetUIDForTest(uid uint32) (restore func()) {
	seamMu.Lock()
	prev := uidStub
	uidStub = &uid
	seamMu.Unlock()
	return func() { seamMu.Lock(); uidStub = prev; seamMu.Unlock() }
}

// SetSelfForTest sets the engine's pid, the path of its executable, its parent
// chain, nearest first, and whether the chain could be read in full.
func SetSelfForTest(pid int, exe string, ancestors []int, readable bool) (restore func()) {
	seamMu.Lock()
	prev := selfStub
	selfStub = &selfInfo{PID: pid, Exe: exe, Ancestors: append([]int(nil), ancestors...), ChainReadable: readable}
	seamMu.Unlock()
	return func() { seamMu.Lock(); selfStub = prev; seamMu.Unlock() }
}

// SetKeepClockForTest sets the clock snapshots are dated with.
func SetKeepClockForTest(now func() time.Time) (restore func()) {
	prev := keepClock
	keepClock = now
	return func() { keepClock = prev }
}

// logicalPath maps a path inside the fake system root to the logical path the
// system would name it by, so that the look-up of a program, which works below
// the fake root, finds what a test put there. The fake root is matched in its
// written and its resolved form.
func logicalPath(p string) string {
	root, err := paths.SystemRoot()
	if err != nil {
		return p
	}
	forms := []string{root}
	if r, rerr := filepath.EvalSymlinks(root); rerr == nil {
		forms = append(forms, r)
	}
	for _, f := range forms {
		if p == f {
			return "/"
		}
		if strings.HasPrefix(p, f+"/") {
			return p[len(f):]
		}
	}
	return p
}
