//go:build !preentest

package engine

import (
	"testing"
	"time"
)

// A release build has the limits of the design and no way to change them.
func TestReleaseOverviewLimitsAreTheConstants(t *testing.T) {
	a, b, c := overviewLimits()
	if a != 15*time.Minute || b != time.Minute || c != 5*time.Minute {
		t.Errorf("limits %v %v %v", a, b, c)
	}
	if OverviewStorageLimit != a || OverviewMemoryLimit != b || OverviewStartupLimit != c {
		t.Error("the limits are not the constants")
	}
}
