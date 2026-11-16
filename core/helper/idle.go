package helper

import (
	"sync"
	"time"
)

// IdleTime is how long the helper stays when nobody is connected and nothing
// runs (design section 3: 10 seconds after the last connection).
const IdleTime = 10 * time.Second

// Idle tracks when the helper has had nothing to do for long enough to exit. A
// connection or a job holds it busy (Enter and Leave). The clock is a seam.
type Idle struct {
	mu    sync.Mutex
	now   func() time.Time
	after time.Duration
	n     int
	since time.Time
}

// NewIdle makes a tracker. A nil clock means time.Now; a zero after means
// IdleTime. The helper counts as idle from the moment it is made.
func NewIdle(now func() time.Time, after time.Duration) *Idle {
	if now == nil {
		now = time.Now
	}
	if after <= 0 {
		after = IdleTime
	}
	return &Idle{now: now, after: after, since: now()}
}

// Enter marks one more thing that keeps the helper.
func (i *Idle) Enter() {
	i.mu.Lock()
	i.n++
	i.mu.Unlock()
}

// Leave marks one thing less. When none is left, the idle time starts now.
func (i *Idle) Leave() {
	i.mu.Lock()
	if i.n > 0 {
		i.n--
	}
	if i.n == 0 {
		i.since = i.now()
	}
	i.mu.Unlock()
}

// Expired says whether nothing has held the helper for the idle time.
func (i *Idle) Expired() bool {
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.n == 0 && i.now().Sub(i.since) >= i.after
}

// Holding is how many things hold the helper now.
func (i *Idle) Holding() int {
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.n
}
