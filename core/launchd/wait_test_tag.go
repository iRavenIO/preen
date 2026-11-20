//go:build preentest

package launchd

import "time"

// In a test build the wait is short by default, so that no test waits 25
// seconds of real time. A test that wants to count reads or the clock sets a
// waiter of its own.
func init() {
	waiterMu.Lock()
	defer waiterMu.Unlock()
	stopWaiter = Waiter{Interval: time.Millisecond, Limit: 20 * time.Millisecond}
}

// SetStopWaiterForTest replaces the wait of the engines. It returns the
// function that puts the previous one back.
func SetStopWaiterForTest(w Waiter) (restore func()) {
	waiterMu.Lock()
	prev := stopWaiter
	stopWaiter = w
	waiterMu.Unlock()
	return func() { waiterMu.Lock(); stopWaiter = prev; waiterMu.Unlock() }
}
