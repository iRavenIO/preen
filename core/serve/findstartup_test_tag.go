//go:build preentest

package serve

import (
	"sync"

	"gitlab.com/koushamad/preen/core/startup"
)

var (
	findStartupMu   sync.Mutex
	findStartupStub func(id string) (*startup.Snapshot, bool)
)

// SetFindStartupForTest replaces the lookup of a startup list by its id and
// returns the function that puts the real one back.
func SetFindStartupForTest(f func(id string) (*startup.Snapshot, bool)) func() {
	findStartupMu.Lock()
	prev := findStartupStub
	findStartupStub = f
	findStartupMu.Unlock()
	return func() {
		findStartupMu.Lock()
		findStartupStub = prev
		findStartupMu.Unlock()
	}
}

func findStartup(id string) (*startup.Snapshot, bool) {
	findStartupMu.Lock()
	f := findStartupStub
	findStartupMu.Unlock()
	if f != nil {
		return f(id)
	}
	return startup.Find(id)
}
