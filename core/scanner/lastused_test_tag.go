//go:build preentest

package scanner

import "time"

// SetLastUsedForTest replaces the Spotlight lookup of the last-used date, for
// every scan from now on, so that a test of another package does not ask the
// real Spotlight and does not depend on what it has indexed. It exists only in
// test builds. The returned function puts the previous lookup back.
func SetLastUsedForTest(f func(path string) (time.Time, bool)) (restore func()) {
	prev := lastUsedLookup
	lastUsedLookup = f
	return func() { lastUsedLookup = prev }
}
