//go:build preentest

package startup

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"gitlab.com/koushamad/preen/core/codesig"
	"gitlab.com/koushamad/preen/core/paths"
)

var (
	seamMu   sync.Mutex
	runStub  func(args []string) (exit int, stdout string, err error)
	uidStub  *uint32
	selfStub *selfInfo
	openStub func(name string)
	// changeStub answers the forms of launchctl that change state.
	changeStub func(args []string) (exit int, err error)
	moveStub   func(path string) (string, error)
	moveBefore func(path string)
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

func beforeMoving(path string) {
	seamMu.Lock()
	f := moveBefore
	seamMu.Unlock()
	if f != nil {
		f(path)
	}
}

func moveOverride() func(path string) (string, error) {
	seamMu.Lock()
	defer seamMu.Unlock()
	return moveStub
}

// SetBeforeMovingForTest sets a function that runs right before the plist is
// moved to the Trash, after every check, so that a test can change the file or
// its folder there.
func SetBeforeMovingForTest(f func(path string)) (restore func()) {
	seamMu.Lock()
	prev := moveBefore
	moveBefore = f
	seamMu.Unlock()
	return func() { seamMu.Lock(); moveBefore = prev; seamMu.Unlock() }
}

// SetMoveForTest replaces the stand-in mover of the Trash, so that a test can
// make the move fail or answer with a place of its own. The function is asked
// with the path that would be moved. A nil f puts the stand-in back.
func SetMoveForTest(f func(path string) (string, error)) (restore func()) {
	seamMu.Lock()
	prev := moveStub
	moveStub = f
	seamMu.Unlock()
	return func() { seamMu.Lock(); moveStub = prev; seamMu.Unlock() }
}

// In a test build none of the real readers is ever called. With no stub set,
// launchctl cannot be run and the engine's identity is unknown, so a snapshot
// fails closed.

func launchctlRun(ctx context.Context, args []string) (runOutput, error) {
	return runRead(ctx, args, startStub)
}

// launchctlRunFor is launchctlRun for the person whose user id is given.
func launchctlRunFor(ctx context.Context, uid uint32, args []string) (runOutput, error) {
	return runReadFor(ctx, uid, args, startStub)
}

func startStub(ctx context.Context, args []string) (runOutput, error) {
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

// launchctlRunChange never starts a program in a test build: the argument list
// is checked and handed to the stub, which answers an exit status.
func launchctlRunChange(ctx context.Context, args []string) (runOutput, error) {
	return runChange(ctx, args, startChangeStub)
}

func startChangeStub(ctx context.Context, args []string) (runOutput, error) {
	seamMu.Lock()
	f := changeStub
	seamMu.Unlock()
	if f == nil {
		return runOutput{}, errors.New("startup: no launchctl in a test build")
	}
	exit, err := f(append([]string(nil), args...))
	if err != nil {
		return runOutput{}, err
	}
	return runOutput{Exit: exit}, nil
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

// SetLaunchctlChangeForTest sets the answer of every run of a form of launchctl
// that changes state: the exit status and an error. It sees the argument list
// that passed the check of the four forms. No test build ever runs the real
// program.
func SetLaunchctlChangeForTest(f func(args []string) (exit int, err error)) (restore func()) {
	seamMu.Lock()
	prev := changeStub
	changeStub = f
	seamMu.Unlock()
	return func() { seamMu.Lock(); changeStub = prev; seamMu.Unlock() }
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

var freshStub func(ctx context.Context) (*Snapshot, error)

// freshSnapshot is Take, unless a test set a stand-in.
func freshSnapshot(ctx context.Context) (*Snapshot, error) {
	seamMu.Lock()
	f := freshStub
	seamMu.Unlock()
	if f != nil {
		return f(ctx)
	}
	return Take(ctx)
}

// SetFreshSnapshotForTest sets the snapshot that the second look of a job
// without a plist is worked out from.
func SetFreshSnapshotForTest(f func(ctx context.Context) (*Snapshot, error)) (restore func()) {
	seamMu.Lock()
	prev := freshStub
	freshStub = f
	seamMu.Unlock()
	return func() { seamMu.Lock(); freshStub = prev; seamMu.Unlock() }
}

var signerStub func(path string) (codesig.Facts, error)

// stubSigner answers from the function a test set. With none set, every
// answer is an error: a test build never reads a real signature.
type stubSigner struct{}

func (stubSigner) Program(path string) (codesig.Facts, error) {
	seamMu.Lock()
	f := signerStub
	seamMu.Unlock()
	if f == nil {
		return codesig.Facts{Kind: codesig.Unknown}, errors.New("startup: no signer in a test build")
	}
	return f(path)
}

func newSigner() signer { return stubSigner{} }

// SetSignerForTest sets the answer of the signer for every program, which sees
// the path as the row has it. No test build ever reads a real signature.
func SetSignerForTest(f func(path string) (codesig.Facts, error)) (restore func()) {
	seamMu.Lock()
	prev := signerStub
	signerStub = f
	seamMu.Unlock()
	return func() { seamMu.Lock(); signerStub = prev; seamMu.Unlock() }
}
