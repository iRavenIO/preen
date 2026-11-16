//go:build preentest

package paths

import "testing"

// The restricted-flag seam exists in a test build, and its answer decides.
func TestRootCheckerWithTheSeamInATestBuild(t *testing.T) {
	root := t.TempDir()
	defer SetSystemRootForTest(root)()
	c, err := NewRootCheckerWith(func(p string) (bool, error) { return p == "/Library", nil })
	if err != nil {
		t.Fatal(err)
	}
	want(t, c, true, "/Library/Caches/x", false, RootReasonRestricted)
	c, _ = NewRootCheckerWith(func(string) (bool, error) { return false, nil })
	want(t, c, true, "/Library/Caches/x", true, "")
}
