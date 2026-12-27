//go:build !preentest

package recycle

import (
	"errors"
	"testing"

	"github.com/iRavenIO/preen/core/trash"
)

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

// Either user id being 0 is refused. The path is one that nothing could move.
func TestReleaseRecyclerRefusesRoot(t *testing.T) {
	oldE, oldU := euid, uid
	t.Cleanup(func() { euid, uid = oldE, oldU })
	root, person := func() int { return 0 }, func() int { return 501 }
	for _, c := range []struct{ e, u func() int }{{root, person}, {person, root}} {
		euid, uid = c.e, c.u
		if _, err := Default().Recycle("relative/x"); !errors.Is(err, trash.ErrRecycleRoot) {
			t.Errorf("err = %v, want ErrRecycleRoot", err)
		}
	}
}

func TestReasonIsNeverEmptyOrBroken(t *testing.T) {
	for in, want := range map[string]string{"": "macOS gave no reason", "cut \xd8": "cut "} {
		if got := reason([]byte(in)); got != want {
			t.Errorf("reason(%q) = %q, want %q", in, got, want)
		}
	}
}
