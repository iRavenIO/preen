//go:build !preentest

package act

import (
	"context"
	"os"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/codesig"
	"github.com/iRavenIO/preen/core/paths"
	"github.com/iRavenIO/preen/core/procs"
	"github.com/iRavenIO/preen/core/protect/scan"
)

// In a release build every one of these asks the system. Nothing here can be
// set.

func sigOf(path string) (codesig.Facts, error) { return codesig.New().Program(path) }

func sendSignal(pid int, sig unix.Signal) error { return unix.Kill(pid, sig) }

func lookup(pid int, wantPath bool) (ProcInfo, error) { return realLookup(pid, wantPath) }

func now() time.Time { return time.Now() }

func personUID() uint32 { return uint32(os.Getuid()) }

func isRoot() bool { return os.Geteuid() == 0 }

// waits are the grace after SIGTERM, the wait after SIGKILL and the pause
// between two looks.
func waits() (grace, afterKill, poll time.Duration) {
	return StopGrace, 2 * time.Second, 100 * time.Millisecond
}

func quarantineRootOf(home string) string {
	return scan.QuarantineDir(home)
}

// rootQuarantineDir is the helper's quarantine: a folder only root can use.
func rootQuarantineDir() string {
	return scan.RootQuarantineDir
}

// sameVolume says whether two device numbers are one volume. In a release
// build it is the system's own answer: the numbers are equal.
func sameVolume(a, b uint64) bool { return a == b }

func turnOffAgent(ctx context.Context, log Logger, plist string, dry bool) (bool, string) {
	return realTurnOff(ctx, log, plist, dry)
}

// browserRunning says whether the browser with this bundle id runs.
func browserRunning(owner string) (bool, error) {
	run, _, err := procs.Running([]string{owner})
	return run, err
}

// beforeRename runs between the last look at an item and its rename. A
// release build does nothing there.
func beforeRename(string) {}

// afterRename runs right after the rename. A release build does nothing there.
func afterRename(string) {}

// targetSig reads who signed a root target: a bundle as a bundle, a file as a
// program.
func targetSig(path string, bundle bool) (codesig.Facts, error) {
	if bundle {
		return codesig.New().Bundle(path)
	}
	return codesig.New().Program(path)
}

// rootCheck is the root mover's own place check (paths.RootChecker.CheckAct).
func rootCheck(path string) paths.RootVerdict {
	c, err := paths.NewRootChecker()
	if err != nil || c == nil {
		return paths.RootVerdict{Reason: paths.RootReasonUnresolved}
	}
	return c.CheckAct(path)
}

// systemStarterDirs are the folders of the system's launch jobs that the
// helper switches off.
func systemStarterDirs() []string { return []string{"/Library/LaunchDaemons", "/Library/LaunchAgents"} }

func afterStrip(string) {}
