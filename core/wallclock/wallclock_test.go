package wallclock

import (
	"testing"
	"time"
)

// A time with a monotonic reading is compared by the wall clock.
func TestAge(t *testing.T) {
	made := time.Now()
	// Round(0) stands for a wall clock that moved on while the Mac slept: the
	// monotonic reading of made is left as it was.
	later := made.Add(time.Hour)
	if Age(later, made) != time.Hour || Age(later.Round(0), made) != time.Hour {
		t.Error(Age(later, made))
	}
	if Stale(made.Add(time.Minute), made, time.Hour) || !Stale(made.Add(2*time.Hour), made, time.Hour) {
		t.Error("stale by age")
	}
	if !Stale(made.Add(-time.Second), made, time.Hour) {
		t.Error("a time in the future is stale")
	}
	if !Expired(made, made) || Expired(made, made.Add(time.Second)) {
		t.Error("expired")
	}
}
