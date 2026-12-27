//go:build preentest

package paths

import "testing"

// A test build with no test root must not find the real home.
func TestNoRootFailsClosed(t *testing.T) {
	if TestRootSet() {
		t.Fatal("a test root was left set by another test")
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

// A test build with no fake system root must not fall back to "/".
func TestNoSystemRootFailsClosed(t *testing.T) {
	if SystemRootSet() {
		t.Fatal("a system root was left set by another test")
	}
	if p, err := SystemRoot(); err == nil || p != "" {
		t.Errorf("SystemRoot = %q, %v, want an error", p, err)
	}
	for _, name := range []string{"/Applications", "/System", "/"} {
		if p, err := SystemPath(name); err == nil || p != "" {
			t.Errorf("SystemPath(%q) = %q, %v, want an error", name, p, err)
		}
	}
	for _, p := range []string{"/Applications/Safari.app", "/Applications", "/System/Applications/Mail.app"} {
		if v := CheckBundle(p); v.Allowed {
			t.Errorf("CheckBundle allowed %q with no roots: %+v", p, v)
		}
	}
}
