package firewall

import (
	"sync/atomic"
	"time"
)

// clockSeam is the package's clock: the time in seconds since 1970, and the
// timer of a timed rule. Tests change it through setClock.
type clockSeam struct {
	now   func() int64
	after func(d time.Duration, f func()) *time.Timer
}

var clock atomic.Pointer[clockSeam]

// nowUnix is the time now in seconds since 1970: when a list is added, when a
// timed rule ends, and whether it has ended.
func nowUnix() int64 {
	if c := clock.Load(); c != nil && c.now != nil {
		return c.now()
	}
	return time.Now().Unix()
}

// afterFunc starts the timer of a timed rule.
func afterFunc(d time.Duration, f func()) *time.Timer {
	if c := clock.Load(); c != nil && c.after != nil {
		return c.after(d, f)
	}
	return time.AfterFunc(d, f)
}

// setClock puts now and after in place of the clock and the timer; nil keeps
// the real one. It gives the function that puts back what was there.
func setClock(now func() int64, after func(time.Duration, func()) *time.Timer) (restore func()) {
	old := clock.Swap(&clockSeam{now: now, after: after})
	return func() { clock.Store(old) }
}
