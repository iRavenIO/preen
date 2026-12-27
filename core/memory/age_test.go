//go:build preentest

package memory

import (
	"testing"
	"time"
)

// A clock that was set back does not keep the permission to force quit.
func TestForcePermissionFromTheFutureHasRunOut(t *testing.T) {
	now := time.Now()
	old := stayClock
	t.Cleanup(func() { stayClock = old })
	stayClock = func() time.Time { return now }
	var k forceKey
	markStayed(k)
	t.Cleanup(func() { clearStayed(k) })
	stayClock = func() time.Time { return now.Add(-time.Hour) }
	if hasStayed(k) {
		t.Fatal("still permitted")
	}
}
