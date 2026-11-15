//go:build preentest

package memory

import (
	"strings"
	"time"

	"gitlab.com/koushamad/preen/core/procs"
)

var policyStub func(pid int) int

// appPolicy fails closed with no stub: the system does not know the process.
func appPolicy(pid int) int {
	seamMu.Lock()
	f := policyStub
	seamMu.Unlock()
	if f == nil {
		return policyUnknown
	}
	return f(pid)
}

// SetAppPolicyForTest sets the lookup of what kind of application a pid is:
// PolicyRegular, PolicyAccessory, PolicyBackground or PolicyUnknown.
func SetAppPolicyForTest(f func(pid int) int) (restore func()) {
	seamMu.Lock()
	prev := policyStub
	policyStub = f
	seamMu.Unlock()
	return func() { seamMu.Lock(); policyStub = prev; seamMu.Unlock() }
}

// SetRecheckWaitForTest sets how long the re-check waits for an app to clear
// and how often it looks.
func SetRecheckWaitForTest(wait, every time.Duration) (restore func()) {
	pw, pe := recheckWait, recheckEvery
	recheckWait, recheckEvery = wait, every
	return func() { recheckWait, recheckEvery = pw, pe }
}

var procsStub func() (procs.Snap, error)

// procSnapshot answers from the stub. With none set it is built from the
// process list of the other seam, so that one world answers both: every
// process and the ids of the bundles around it from the bundle id seam. No
// process is unread: the count of the other seam is that of memory figures
// that could not be read, a different thing.
func procSnapshot() (procs.Snap, error) {
	seamMu.Lock()
	f := procsStub
	seamMu.Unlock()
	if f != nil {
		return f()
	}
	list, _, err := listProcesses()
	if err != nil {
		return procs.Snap{}, err
	}
	snap := procs.Snap{}
	for _, p := range list {
		pr := procs.Process{PID: p.PID, Exe: p.Exe}
		parts := strings.Split(p.Exe, "/")
		for i := 1; i < len(parts); i++ {
			c := parts[i]
			for _, suf := range []string{".app", ".appex", ".xpc", ".framework"} {
				if len(c) > len(suf) && strings.HasSuffix(strings.ToLower(c), suf) {
					if id := bundleID(strings.Join(parts[:i+1], "/")); id != "" {
						pr.BundleIDs = append(pr.BundleIDs, id)
					}
				}
			}
		}
		snap.Procs = append(snap.Procs, pr)
	}
	return snap, nil
}

// SetProcsForTest sets the system-wide list of processes.
func SetProcsForTest(f func() (procs.Snap, error)) (restore func()) {
	seamMu.Lock()
	prev := procsStub
	procsStub = f
	seamMu.Unlock()
	return func() { seamMu.Lock(); procsStub = prev; seamMu.Unlock() }
}
