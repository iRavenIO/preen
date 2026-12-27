//go:build preentest

package act

import (
	"context"
	"os"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/codesig"
	"github.com/iRavenIO/preen/core/paths"
	"github.com/iRavenIO/preen/core/protect/scan"
)

var (
	seamMu      sync.Mutex
	sigStub     func(path string) (codesig.Facts, error)
	signalStub  func(pid int, sig unix.Signal) error
	lookStub    func(pid int, wantPath bool) (ProcInfo, error)
	nowStub     func() time.Time
	uidStub     *uint32
	rootStub    *bool
	waitStub    *[3]time.Duration
	quarStub    func(home string) string
	rootQStub   func() string
	volStub     func(a, b uint64) bool
	browserStub func(owner string) (bool, error)
	renameHook  func(path string)
	afterHook   func(path string)
	stripHook   func(path string)
	offStub     func(ctx context.Context, log Logger, plist string, dry bool) (bool, string)
)

func sigOf(path string) (codesig.Facts, error) {
	seamMu.Lock()
	f := sigStub
	seamMu.Unlock()
	if f != nil {
		return f(path)
	}
	return codesig.New().Program(path)
}

func sendSignal(pid int, sig unix.Signal) error {
	seamMu.Lock()
	f := signalStub
	seamMu.Unlock()
	if f != nil {
		return f(pid, sig)
	}
	return unix.Kill(pid, sig)
}

func lookup(pid int, wantPath bool) (ProcInfo, error) {
	seamMu.Lock()
	f := lookStub
	seamMu.Unlock()
	if f != nil {
		return f(pid, wantPath)
	}
	return realLookup(pid, wantPath)
}

func now() time.Time {
	seamMu.Lock()
	f := nowStub
	seamMu.Unlock()
	if f != nil {
		return f()
	}
	return time.Now()
}

func personUID() uint32 {
	seamMu.Lock()
	u := uidStub
	seamMu.Unlock()
	if u != nil {
		return *u
	}
	return uint32(os.Getuid())
}

func isRoot() bool {
	seamMu.Lock()
	r := rootStub
	seamMu.Unlock()
	if r != nil {
		return *r
	}
	return os.Geteuid() == 0
}

func waits() (grace, afterKill, poll time.Duration) {
	seamMu.Lock()
	w := waitStub
	seamMu.Unlock()
	if w != nil {
		return w[0], w[1], w[2]
	}
	return StopGrace, 2 * time.Second, 100 * time.Millisecond
}

func quarantineRootOf(home string) string {
	seamMu.Lock()
	f := quarStub
	seamMu.Unlock()
	if f != nil {
		return f(home)
	}
	return scan.QuarantineDir(home)
}

func rootQuarantineDir() string {
	seamMu.Lock()
	f := rootQStub
	seamMu.Unlock()
	if f != nil {
		return f()
	}
	return scan.RootQuarantineDir
}

func sameVolume(a, b uint64) bool {
	seamMu.Lock()
	f := volStub
	seamMu.Unlock()
	if f != nil {
		return f(a, b)
	}
	return a == b
}

func turnOffAgent(ctx context.Context, log Logger, plist string, dry bool) (bool, string) {
	seamMu.Lock()
	f := offStub
	seamMu.Unlock()
	if f != nil {
		return f(ctx, log, plist, dry)
	}
	return realTurnOff(ctx, log, plist, dry)
}

func set[T any](p *T, v T) func() {
	seamMu.Lock()
	prev := *p
	*p = v
	seamMu.Unlock()
	return func() { seamMu.Lock(); *p = prev; seamMu.Unlock() }
}

// The setters exist only in a test build.

func SetSignerForTest(f func(string) (codesig.Facts, error)) func() { return set(&sigStub, f) }
func SetSignalForTest(f func(int, unix.Signal) error) func()        { return set(&signalStub, f) }
func SetLookupForTest(f func(int, bool) (ProcInfo, error)) func()   { return set(&lookStub, f) }
func SetNowForTest(f func() time.Time) func()                       { return set(&nowStub, f) }
func SetUIDForTest(u uint32) func()                                 { return set(&uidStub, &u) }
func SetRootForTest(r bool) func()                                  { return set(&rootStub, &r) }
func SetWaitsForTest(grace, afterKill, poll time.Duration) func() {
	w := [3]time.Duration{grace, afterKill, poll}
	return set(&waitStub, &w)
}
func SetQuarantineRootForTest(f func(string) string) func() { return set(&quarStub, f) }
func SetRootQuarantineForTest(f func() string) func()       { return set(&rootQStub, f) }
func SetVolumeForTest(f func(a, b uint64) bool) func()      { return set(&volStub, f) }
func SetTurnOffForTest(f func(context.Context, Logger, string, bool) (bool, string)) func() {
	return set(&offStub, f)
}

func browserRunning(owner string) (bool, error) {
	seamMu.Lock()
	f := browserStub
	seamMu.Unlock()
	if f != nil {
		return f(owner)
	}
	return false, nil
}

func beforeRename(path string) {
	seamMu.Lock()
	f := renameHook
	seamMu.Unlock()
	if f != nil {
		f(path)
	}
}

func SetBrowserRunningForTest(f func(string) (bool, error)) func() { return set(&browserStub, f) }
func SetBeforeRenameForTest(f func(string)) func()                 { return set(&renameHook, f) }

func afterRename(path string) {
	seamMu.Lock()
	f := afterHook
	seamMu.Unlock()
	if f != nil {
		f(path)
	}
}

func SetAfterRenameForTest(f func(string)) func() { return set(&afterHook, f) }

var (
	rootCheckStub func(path string) paths.RootVerdict
	starterDirs   []string
)

// targetSig reads who signed a root target. The signer stub stands in for
// both kinds.
func targetSig(path string, bundle bool) (codesig.Facts, error) {
	seamMu.Lock()
	f := sigStub
	seamMu.Unlock()
	if f != nil {
		return f(path)
	}
	if bundle {
		return codesig.New().Bundle(path)
	}
	return codesig.New().Program(path)
}

func rootCheck(path string) paths.RootVerdict {
	seamMu.Lock()
	f := rootCheckStub
	seamMu.Unlock()
	if f != nil {
		return f(path)
	}
	c, err := paths.NewRootChecker()
	if err != nil || c == nil {
		return paths.RootVerdict{Reason: paths.RootReasonUnresolved}
	}
	return c.CheckAct(path)
}

func systemStarterDirs() []string {
	seamMu.Lock()
	d := starterDirs
	seamMu.Unlock()
	if d != nil {
		return d
	}
	return []string{"/Library/LaunchDaemons", "/Library/LaunchAgents"}
}

func SetRootCheckForTest(f func(string) paths.RootVerdict) func() { return set(&rootCheckStub, f) }
func SetStarterDirsForTest(d []string) func()                     { return set(&starterDirs, d) }

// afterStrip runs between the change of the modes and the second record.
func afterStrip(path string) {
	seamMu.Lock()
	f := stripHook
	seamMu.Unlock()
	if f != nil {
		f(path)
	}
}

// SetAfterStripForTest sets it.
func SetAfterStripForTest(f func(string)) func() { return set(&stripHook, f) }
