//go:build !preentest

package recycle

import "testing"

// A release build uses the system's recycler, never a stand-in.
func TestReleaseUsesTheSystem(t *testing.T) {
	if _, ok := Default().(systemRecycler); !ok {
		t.Errorf("Default() is %T, want the system recycler", Default())
	}
}

// The recycler refuses a path that is not clean and absolute before it asks the
// system anything. Only such paths are tried here: a real path would show a
// dialog and could move a real item.
func TestReleaseRecyclerRefusesPathsThatAreNotClean(t *testing.T) {
	for _, p := range []string{"", "relative/x", "/a/../b", "/a//b", "/a/b/", "/a\x00b"} {
		if _, err := Default().Recycle(p); err == nil {
			t.Errorf("Recycle(%q) did not refuse", p)
		}
	}
}
