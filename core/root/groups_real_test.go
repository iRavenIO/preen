//go:build !preentest

package root

import (
	"errors"
	"os"
	"testing"
)

// The real read of a person's groups, in a release build, for the account this
// test runs as and nobody else: the user database entry of os.Getuid() is the only
// thing read. The groups the process carries must all be in the list, the primary
// group is first and none is twice. The user database may know more groups than the
// process carries.
func TestTheRealGroupReadForTheTestsOwnUser(t *testing.T) {
	uid, gid := uint32(os.Getuid()), uint32(os.Getgid())
	if uid == 0 {
		t.Skip("the test runs as root: Groups() is for an ordinary person")
	}
	p := Person{uid: uid, gid: gid, name: "self", home: "/Users/self", phys: "/Users/self", source: SourceSelf}
	got, err := p.Groups()
	if errors.Is(err, ErrNoGroups) {
		t.Skipf("the user database cannot be read here: %v", err)
	}
	if err != nil {
		t.Fatal(err)
	}
	if len(got) == 0 || got[0] != gid {
		t.Fatalf("groups %v: the first is not the primary group %d", got, gid)
	}
	in := map[uint32]bool{}
	for _, g := range got {
		if in[g] {
			t.Errorf("group %d twice in %v", g, got)
		}
		in[g] = true
	}
	carried, err := os.Getgroups()
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range carried {
		if !in[uint32(c)] {
			t.Errorf("the process carries group %d, the list %v lacks it", c, got)
		}
	}
	t.Logf("the account has %d groups, the process carries %d", len(got), len(carried))
}
