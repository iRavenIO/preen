//go:build preentest

package engine

import (
	"errors"
	"sync"

	"gitlab.com/koushamad/preen/core/scanner"
)

var (
	hookMu      sync.Mutex
	hookRunning = map[string]string{} // owner -> display name of the app that runs
	hookFree    func() (int64, error) // nil: free space is not measured
)

// SetFreeForTest sets what the free space of the home volume reads, for every
// engine built from now on that has no free space seam of its own. The default
// in a test build is that it cannot be measured. It exists only in test
// builds. The returned function puts the previous setting back.
func SetFreeForTest(free func() (int64, error)) (restore func()) {
	hookMu.Lock()
	prev := hookFree
	hookFree = free
	hookMu.Unlock()
	return func() {
		hookMu.Lock()
		hookFree = prev
		hookMu.Unlock()
	}
}

// SetRunningForTest says which owners run, and under which name, for every
// engine built from now on that has no process seams of its own. The default
// in a test build is that nothing runs: a test never looks at the real
// process list. It exists only in test builds. The returned function puts
// the previous setting back.
func SetRunningForTest(running map[string]string) (restore func()) {
	hookMu.Lock()
	prev := hookRunning
	hookRunning = map[string]string{}
	for k, v := range running {
		hookRunning[k] = v
	}
	hookMu.Unlock()
	return func() {
		hookMu.Lock()
		hookRunning = prev
		hookMu.Unlock()
	}
}

func hookCheck() scanner.OwnerCheck {
	hookMu.Lock()
	run := map[string]string{}
	for k, v := range hookRunning {
		run[k] = v
	}
	hookMu.Unlock()
	return scanner.OwnerCheck{
		Running: func(owners []string) (bool, string, error) {
			for _, o := range owners {
				if _, ok := run[o]; ok {
					return true, o, nil
				}
			}
			return false, "", nil
		},
		Name: func(o string) string { return run[o] },
	}
}

// hookSeams fills the process seams that a test left empty. Free space is
// not measured by default in a test build, so no test reads the real disk.
func hookSeams(s *seams) {
	if s.free == nil {
		s.free = func() (int64, error) {
			hookMu.Lock()
			f := hookFree
			hookMu.Unlock()
			if f == nil {
				return 0, errors.New("free space not measured in a test build")
			}
			return f()
		}
	}
	if s.scanOwners == nil {
		s.scanOwners = func() (scanner.OwnerCheck, error) { return hookCheck(), nil }
	}
	if s.planOwners == nil {
		s.planOwners = func() (scanner.OwnerCheck, error) { return hookCheck(), nil }
	}
	if s.execOwners == nil {
		s.execOwners = func(o []string) (bool, string, error) { return hookCheck().Running(o) }
	}
}
