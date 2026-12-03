//go:build preentest

package rules

import "sync"

var (
	ownerMu   sync.Mutex
	ownerStub func(uid uint32) bool
)

// fileOwnerOK in a test build asks the stand-in that SetOwnerCheckForTest
// set, and is strict (root only) when there is none.
func fileOwnerOK(uid uint32) bool {
	ownerMu.Lock()
	f := ownerStub
	ownerMu.Unlock()
	if f == nil {
		return uid == 0
	}
	return f(uid)
}

// SetOwnerCheckForTest replaces the owner check of rule files, so a test can
// load fixtures that its own user owns. It exists only in a test build.
func SetOwnerCheckForTest(f func(uid uint32) bool) (restore func()) {
	ownerMu.Lock()
	prev := ownerStub
	ownerStub = f
	ownerMu.Unlock()
	return func() { ownerMu.Lock(); ownerStub = prev; ownerMu.Unlock() }
}

// dirAllowed: a test build may read a test folder.
func dirAllowed(string) bool { return true }
