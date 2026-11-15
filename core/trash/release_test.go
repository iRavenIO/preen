//go:build !preentest

package trash

import "testing"

// A release build uses the system's mover and recycler, never a stand-in.
func TestReleaseUsesTheSystem(t *testing.T) {
	if _, ok := Default().(system); !ok {
		t.Errorf("Default() is %T, want the system mover", Default())
	}
	if _, ok := DefaultRecycler().(systemRecycler); !ok {
		t.Errorf("DefaultRecycler() is %T, want the system recycler", DefaultRecycler())
	}
}

// The recycler refuses a path that is not clean and absolute before it asks the
// system anything. Only such paths are tried here: a real path would show a
// dialog and could move a real item.
func TestReleaseRecyclerRefusesPathsThatAreNotClean(t *testing.T) {
	for _, p := range []string{"", "relative/x", "/a/../b", "/a//b", "/a/b/", "/a\x00b"} {
		if _, err := DefaultRecycler().Recycle(p); err == nil {
			t.Errorf("Recycle(%q) did not refuse", p)
		}
	}
}
