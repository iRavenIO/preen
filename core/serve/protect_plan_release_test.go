//go:build !preentest

package serve

import "testing"

// protRoot does nothing in a release build: the protected-place check cannot
// be pointed at a temp home there, so the tests that act on files need the
// preentest tag (protect_plan_tag_test.go).
func protRoot(*testing.T, string) {}
