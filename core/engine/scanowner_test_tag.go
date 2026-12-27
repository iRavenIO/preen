//go:build preentest

package engine

import "sync"

var (
	scanOwnerMu   sync.Mutex
	scanOwnerFrom uint32
	scanOwnerTo   uint32
	scanOwnerSet  bool
)

// SetRootScanOwnerForTest makes the root scan judge an item that the user `from`
// owns as if the user `to` owned it, so that a fixture file of the test user
// counts as root's (to is 0). It exists only in a test build. The returned
// function puts the previous reading back.
func SetRootScanOwnerForTest(from, to uint32) (restore func()) {
	scanOwnerMu.Lock()
	pf, pt, ps := scanOwnerFrom, scanOwnerTo, scanOwnerSet
	scanOwnerFrom, scanOwnerTo, scanOwnerSet = from, to, true
	scanOwnerMu.Unlock()
	return func() {
		scanOwnerMu.Lock()
		scanOwnerFrom, scanOwnerTo, scanOwnerSet = pf, pt, ps
		scanOwnerMu.Unlock()
	}
}

func scanOwner(uid uint32) uint32 {
	scanOwnerMu.Lock()
	defer scanOwnerMu.Unlock()
	if scanOwnerSet && uid == scanOwnerFrom {
		return scanOwnerTo
	}
	return uid
}
