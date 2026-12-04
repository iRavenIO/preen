//go:build !preentest

package scan

import "testing"

const tagged = false

const xpMarker = "xp-test-marker"

// xpDir in a release build cannot point the loader at a test folder: the
// loader refuses it, and the scan says the rules are missing.
func xpDir(t *testing.T) string { return t.TempDir() }
