// Package speedtest reports, in tests, that something took too long. How long a
// test takes says as much about the Mac as about the code, so on a shared build
// Mac a slow result is written down and does not fail the test. Everything else
// a test checks still fails it.
package speedtest

import (
	"os"
	"testing"
)

// Env is the variable that decides. With the value "report" a slow result is
// only logged. Without it, as on a developer's Mac, it fails the test.
const Env = "PREEN_SPEED"

// Slow says that a measured time is over its limit.
func Slow(t testing.TB, format string, args ...any) {
	t.Helper()
	if os.Getenv(Env) == "report" {
		t.Logf("slow, not a failure here: "+format, args...)
		return
	}
	t.Errorf(format, args...)
}
