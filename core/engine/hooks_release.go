//go:build !preentest

package engine

import (
	"time"

	"gitlab.com/koushamad/preen/core/apps"
	"gitlab.com/koushamad/preen/core/plan"
	"gitlab.com/koushamad/preen/core/procs"
)

// hookSeams does nothing in a release build: the real process list is always
// used.
func hookSeams(*seams) {}

// rootHookSeams does nothing in a release build: the root engine reads the
// built-in catalogue, the real process list and root's own log.
func rootHookSeams(*rootSeams) {}

// runningInside answers whether a process runs from an executable inside dir
// and under which name, from a fresh snapshot of the user's processes.
func runningInside(dir string) (who string, running bool, err error) {
	return procs.RunningInside(dir)
}

// allowNotReady is false in a release build: a module that is not ready is
// refused, with no setting that changes it.
func allowNotReady() bool { return false }

// appKnown asks Launch Services whether an app with the bundle id is
// installed anywhere on this Mac.
func appKnown(id string) (known bool, err error) { return apps.KnownToLaunchServices(id) }

// isRoot says whether the engine runs as root. A release build asks the system
// and nothing can change the answer.
func isRoot() bool { return plan.RunsAsRoot() }

// engineExe says which executable runs the engine. A release build asks the
// system and nothing can change the answer.
func engineExe() (string, error) { return realExe() }

// overviewLimits are the time limits of the Overview's steps: each storage
// step, the memory step and the startup step. A release build has the
// constants and nothing can change them.
func overviewLimits() (storage, mem, start time.Duration) {
	return OverviewStorageLimit, OverviewMemoryLimit, OverviewStartupLimit
}
