// Package wallclock measures ages by the wall clock. The monotonic reading of
// a time.Time stands still while the Mac sleeps, so a plan or a list would look
// younger than it is.
package wallclock

import "time"

// Age is how long ago t was. It is negative when t is in the future, which
// means the clock was set back: a caller that guards a removal treats that as
// expired.
func Age(now, t time.Time) time.Duration { return now.Round(0).Sub(t.Round(0)) }

// Stale says whether something made at t may no longer be used: it is older
// than ttl, or in the future.
func Stale(now, t time.Time, ttl time.Duration) bool {
	a := Age(now, t)
	return a < 0 || a > ttl
}

// Expired says whether the moment expires has been reached.
func Expired(now, expires time.Time) bool { return Age(now, expires) >= 0 }
