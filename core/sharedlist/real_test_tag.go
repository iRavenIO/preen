//go:build preentest

package sharedlist

import (
	"os"
	"sync"
)

var (
	stubMu sync.Mutex
	stub   *System
)

// SetForTest puts s where Real would be, until the returned function is called.
func SetForTest(s System) (restore func()) {
	stubMu.Lock()
	defer stubMu.Unlock()
	old := stub
	stub = &s
	return func() {
		stubMu.Lock()
		defer stubMu.Unlock()
		stub = old
	}
}

// Real in a test build is never this Mac: without a stand-in no service runs.
func Real() System {
	stubMu.Lock()
	defer stubMu.Unlock()
	if stub != nil {
		return *stub
	}
	return System{UID: uint32(os.Getuid()), List: func() ([]int, error) { return nil, nil }}
}
