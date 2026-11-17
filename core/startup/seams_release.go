//go:build !preentest

package startup

import (
	"context"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"

	"gitlab.com/koushamad/preen/core/codesig"
)

// In a release build every one of these asks the system. Nothing here can be
// set.

// ownUID is the real user id of the engine.
func ownUID() uint32 { return uint32(os.Getuid()) }

// selfIdentity is what the engine knows about itself: its pid, the path of its
// executable and the pids of its whole parent chain up to pid 1. A chain that
// cannot be read in full is marked so.
func selfIdentity() selfInfo {
	s := selfInfo{PID: os.Getpid()}
	if exe, err := os.Executable(); err == nil {
		if r, rerr := filepath.EvalSymlinks(exe); rerr == nil {
			exe = r
		}
		s.Exe = filepath.Clean(exe)
	}
	s.Ancestors, s.ChainReadable = walkAncestors(os.Getppid(), parentOf)
	return s
}

// parentOf gives the parent pid of any process, whoever owns it.
func parentOf(pid int) (int, error) {
	kp, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil {
		return 0, err
	}
	return int(kp.Eproc.Ppid), nil
}

// beforeOpen runs between the look at a file and its opening. A release build
// does nothing there.
func beforeOpen(string) {}

// beforeMoving runs right before the plist is moved to the Trash. A release
// build does nothing there.
func beforeMoving(string) {}

// moveOverride is the mover a test sets in its place. A release build has
// none: the move is the system's.
func moveOverride() func(path string) (string, error) { return nil }

// logicalPath is the path as the system names it. In a release build the path
// is already that.
func logicalPath(p string) string { return p }

// freshSnapshot gives the fresh snapshot that the second look of a job without
// a plist is worked out from. In a release build it is Take.
func freshSnapshot(ctx context.Context) (*Snapshot, error) { return Take(ctx) }

// newSigner gives the signer of one reading of the system folders: the real
// reader of signatures, with its bounds. A release build has no other.
func newSigner() signer { return codesig.New() }
