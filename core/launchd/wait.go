package launchd

import (
	"context"
	"sync"
	"time"
)

// This is the one wait that follows a stop request which launchd took. After
// "launchctl bootout" ends with status 0, launchd may still list the job for a
// moment. The caller reads the state again every 250 ms, for at most 25
// seconds, and goes on as soon as the job is gone. The wait ends at once when
// the context ends. It reads and changes nothing itself: the caller gives the
// read.

// The interval and the limit of the wait.
const (
	StopInterval = 250 * time.Millisecond
	StopLimit    = 25 * time.Second
)

// Seen is what one read of the job's state showed.
type Seen int

const (
	// SeenGone: launchd does not list the job.
	SeenGone Seen = iota
	// SeenListed: launchd still lists the job.
	SeenListed
	// SeenUnknown: the state could not be read.
	SeenUnknown
)

// Waited is how a wait ended.
type Waited int

const (
	// WaitGone: the job is gone.
	WaitGone Waited = iota
	// WaitListed: the limit passed and launchd still lists the job.
	WaitListed
	// WaitUnknown: a read could not tell, so the wait ended there.
	WaitUnknown
	// WaitCancelled: the context ended.
	WaitCancelled
)

// Waiter holds the interval, the limit and the clock of a wait, so that a test
// can replace them.
type Waiter struct {
	Interval time.Duration
	Limit    time.Duration
	// Now is the clock. Sleep waits for d, or ends early and says false when the
	// context ends.
	Now   func() time.Time
	Sleep func(ctx context.Context, d time.Duration) bool
}

// StopWaiter is the wait the engines use: 250 ms and 25 seconds on the real
// clock. A test build may replace it.
func StopWaiter() Waiter {
	waiterMu.RLock()
	w := stopWaiter
	waiterMu.RUnlock()
	if w.Now == nil {
		w.Now = time.Now
	}
	if w.Sleep == nil {
		w.Sleep = sleepFor
	}
	return w
}

// stopWaiter is the wait the engines use. Only a test build changes it, through
// SetStopWaiterForTest, which is state of the whole process: a test that sets
// it must not run in parallel with another that waits. The lock keeps the read
// and the write from racing; it does not make two tests agree on one value.
var (
	waiterMu   sync.RWMutex
	stopWaiter = Waiter{Interval: StopInterval, Limit: StopLimit}
)

func sleepFor(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// Gone reads at once, then after every interval, until the job is gone, a
// read cannot tell, the limit has passed or the context ends. A read that is
// running is not cut off by the limit; the caller gives it a limit of its own.
func (w Waiter) Gone(ctx context.Context, read func(ctx context.Context) Seen) Waited {
	now, sleep := w.Now, w.Sleep
	if now == nil {
		now = time.Now
	}
	if sleep == nil {
		sleep = sleepFor
	}
	start := now()
	for {
		if ctx.Err() != nil {
			return WaitCancelled
		}
		seen := read(ctx)
		if ctx.Err() != nil && seen != SeenGone {
			return WaitCancelled
		}
		switch seen {
		case SeenGone:
			return WaitGone
		case SeenUnknown:
			return WaitUnknown
		}
		if now().Sub(start) >= w.Limit {
			return WaitListed
		}
		if !sleep(ctx, w.Interval) {
			return WaitCancelled
		}
	}
}
