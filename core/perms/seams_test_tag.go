//go:build preentest

package perms

import (
	"context"
	"errors"
	"os"
	"sync"
	"time"
)

var (
	seamMu     sync.Mutex
	ownerStub  = map[Which]*uint32{}
	openHook   func(w Which)
	readHook   func(w Which)
	timeoutSet *time.Duration
)

func expectedOwner(w Which) uint32 {
	seamMu.Lock()
	defer seamMu.Unlock()
	if p := ownerStub[w]; p != nil {
		return *p
	}
	// The files of a test belong to the user who runs it.
	return uint32(os.Getuid())
}

func beforeOpen(w Which) {
	seamMu.Lock()
	f := openHook
	seamMu.Unlock()
	if f != nil {
		f(w)
	}
}

func afterRead(w Which) {
	seamMu.Lock()
	f := readHook
	seamMu.Unlock()
	if f != nil {
		f(w)
	}
}

func readTimeout() time.Duration {
	seamMu.Lock()
	defer seamMu.Unlock()
	if timeoutSet != nil {
		return *timeoutSet
	}
	return readTimeoutDefault
}

// Kinds of file the plist readers look at.
const (
	fileSystem = "system"
	filePerson = "person"
)

var plistOwnerStub *uint32

// plistOwnerOK says whether a file may belong to the user. In a test build
// every file belongs to the user who runs the test, unless a test sets
// another owner.
func plistOwnerOK(kind string, uid uint32) bool {
	seamMu.Lock()
	defer seamMu.Unlock()
	if plistOwnerStub != nil {
		return uid == *plistOwnerStub
	}
	return uid == uint32(os.Getuid())
}

// SetPlistOwnerForTest sets the one user a plist may belong to, so that a test
// can make the owner wrong.
func SetPlistOwnerForTest(uid uint32) (restore func()) {
	seamMu.Lock()
	prev := plistOwnerStub
	plistOwnerStub = &uid
	seamMu.Unlock()
	return func() { seamMu.Lock(); plistOwnerStub = prev; seamMu.Unlock() }
}

// SetExpectedOwnerForTest sets the user a database must belong to, so that a
// test can make the owner wrong. Without it both databases are expected to
// belong to the user who runs the test.
func SetExpectedOwnerForTest(w Which, uid uint32) (restore func()) {
	seamMu.Lock()
	prev := ownerStub[w]
	ownerStub[w] = &uid
	seamMu.Unlock()
	return func() { seamMu.Lock(); ownerStub[w] = prev; seamMu.Unlock() }
}

// SetBeforeOpenForTest sets a function that runs between the look at the file
// and its opening, so that a test can swap the file there.
func SetBeforeOpenForTest(f func(w Which)) (restore func()) {
	seamMu.Lock()
	prev := openHook
	openHook = f
	seamMu.Unlock()
	return func() { seamMu.Lock(); openHook = prev; seamMu.Unlock() }
}

// SetAfterReadForTest sets a function that runs after the rows are read, so
// that a test can replace the file during the read.
func SetAfterReadForTest(f func(w Which)) (restore func()) {
	seamMu.Lock()
	prev := readHook
	readHook = f
	seamMu.Unlock()
	return func() { seamMu.Lock(); readHook = prev; seamMu.Unlock() }
}

// SetReadTimeoutForTest sets the time one database may take.
func SetReadTimeoutForTest(d time.Duration) (restore func()) {
	seamMu.Lock()
	prev := timeoutSet
	timeoutSet = &d
	seamMu.Unlock()
	return func() { seamMu.Lock(); timeoutSet = prev; seamMu.Unlock() }
}

var cmdStub func(id string, args []string) (exit int, stdout string, err error)

// runSystem never starts a program in a test build: the argument list is
// checked and handed to the stub, which answers an exit status and a text.
// With no stub set no program can be run, so a source fails closed.
func runSystem(ctx context.Context, id cmdID) (runOutput, error) {
	return runCommand(ctx, id, func(ctx context.Context, id cmdID, binary string, args []string) (runOutput, error) {
		seamMu.Lock()
		f := cmdStub
		seamMu.Unlock()
		if f == nil {
			return runOutput{}, errors.New("perms: no system program in a test build")
		}
		exit, out, err := f(string(id), append([]string(nil), args...))
		if err != nil {
			return runOutput{}, err
		}
		return runOutput{Exit: exit, Stdout: out}, nil
	})
}

// SetCommandForTest sets the answer of every run of a system program: the exit
// status, the text of stdout and an error. It sees the command name and the
// argument list that passed the check. No test build ever runs a real program.
func SetCommandForTest(f func(id string, args []string) (exit int, stdout string, err error)) (restore func()) {
	seamMu.Lock()
	prev := cmdStub
	cmdStub = f
	seamMu.Unlock()
	return func() { seamMu.Lock(); cmdStub = prev; seamMu.Unlock() }
}

// SetKeepClockForTest sets the clock snapshots are dated and aged with.
func SetKeepClockForTest(now func() time.Time) (restore func()) {
	keepMu.Lock()
	prev := keepClock
	keepClock = now
	keepMu.Unlock()
	return func() { keepMu.Lock(); keepClock = prev; keepMu.Unlock() }
}

// ForgetSnapshotsForTest drops every kept snapshot.
func ForgetSnapshotsForTest() {
	keepMu.Lock()
	kept = nil
	keepMu.Unlock()
}

var (
	resetStub func(args []string) (exit int, stderr string, err error)
	euidStub  *uint32
)

// runTccutil never starts a program in a test build: the argument list is
// checked and handed to the stub, which answers an exit status and the text of
// stderr. With no stub set nothing can be reset.
func runTccutil(ctx context.Context, service, id string) (runOutput, error) {
	return runReset(ctx, service, id, func(ctx context.Context, cid cmdID, binary string, args []string) (runOutput, error) {
		seamMu.Lock()
		f := resetStub
		seamMu.Unlock()
		if f == nil {
			return runOutput{}, errors.New("perms: no tccutil in a test build")
		}
		exit, stderr, err := f(append([]string(nil), args...))
		if err != nil {
			return runOutput{}, err
		}
		return runOutput{Exit: exit, Stderr: stderr}, nil
	})
}

// SetResetForTest sets the answer of every run of tccutil: the exit status, the
// text of stderr and an error. It sees the argument list that passed the check.
// No test build ever runs the real program.
func SetResetForTest(f func(args []string) (exit int, stderr string, err error)) (restore func()) {
	seamMu.Lock()
	prev := resetStub
	resetStub = f
	seamMu.Unlock()
	return func() { seamMu.Lock(); resetStub = prev; seamMu.Unlock() }
}

// effectiveUID is the user the engine runs as; a test can set another.
func effectiveUID() uint32 {
	seamMu.Lock()
	defer seamMu.Unlock()
	if euidStub != nil {
		return *euidStub
	}
	return uint32(os.Geteuid())
}

// SetEffectiveUIDForTest sets the user the engine runs as.
func SetEffectiveUIDForTest(uid uint32) (restore func()) {
	seamMu.Lock()
	prev := euidStub
	euidStub = &uid
	seamMu.Unlock()
	return func() { seamMu.Lock(); euidStub = prev; seamMu.Unlock() }
}
