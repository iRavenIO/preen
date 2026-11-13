//go:build preentest

package paths

import "testing"

// A test build with no test root must not find the real home.
func TestNoRootFailsClosed(t *testing.T) {
	if TestRootSet() {
		t.Skip("a test root is set by another test")
	}
	if p, err := Expand("~"); err == nil {
		t.Errorf("Expand(~) = %q, want an error", p)
	}
	if v := Check("/tmp/x"); v.Allowed {
		t.Errorf("Check allowed a path with no root: %+v", v)
	}
	if c, err := NewChecker(); err == nil || c != nil {
		t.Errorf("NewChecker = %v, %v, want an error", c, err)
	}
}
