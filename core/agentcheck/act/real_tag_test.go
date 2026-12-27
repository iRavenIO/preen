//go:build preentest

package act

import (
	"path/filepath"
	"testing"

	"github.com/iRavenIO/preen/core/paths"
)

// With the real protected lists over a fake home: a flagged file in a protected
// place, or outside the home, is refused.
func TestPlanWithTheRealLists(t *testing.T) {
	r := newRig(t)
	defer paths.SetRootForTest(r.home)()
	checker, err := paths.NewChecker()
	must(t, err)
	if _, err := Plan(r.file(r.path), r.home, checker, r.now); err != nil {
		t.Fatalf("a project file: %v", err)
	}
	for _, p := range []string{".ssh/AGENTS.md", "Library/Mail/AGENTS.md", ".zshrc"} {
		p = filepath.Join(r.home, p)
		write(t, p, content)
		_, err := Plan(r.file(p), r.home, checker, r.now)
		wantRefusal(t, err, ReasonProtected)
	}
	out := newRig(t)
	_, err = Plan(r.file(out.path), r.home, checker, r.now)
	wantRefusal(t, err, ReasonProtected)
}
