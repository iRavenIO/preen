//go:build preentest

package firewall

import "time"

// SetClockForTest puts now and after in place of the package's clock and the
// timer of a timed rule; nil keeps the real one. It gives the function that
// puts back what was there. It exists only in a build with the preentest tag.
func SetClockForTest(now func() int64, after func(time.Duration, func()) *time.Timer) (restore func()) {
	return setClock(now, after)
}
