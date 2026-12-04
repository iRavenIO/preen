//go:build preentest

package scanner

import "gitlab.com/koushamad/preen/core/fsx"

// SetQuarantineForTest replaces the reader of the quarantine attribute, for every
// scan from now on, so that a test of another package says which app downloaded
// which entry of Downloads without setting a real attribute. f gets the name of
// the entry and returns the raw attribute, or false for none. It exists only in
// test builds. The returned function puts the previous reader back.
func SetQuarantineForTest(f func(name string) ([]byte, bool)) (restore func()) {
	prev := readQuarantine
	readQuarantine = func(_ *fsx.Dir, _, name string, _ fsx.Identity) ([]byte, bool) { return f(name) }
	return func() { readQuarantine = prev }
}
