//go:build preentest

package act

import (
	"testing"

	"github.com/iRavenIO/preen/core/protect/scan"
)

// With OnlyPicks a malware finding that was not picked stays out of the plan.
func TestOnlyPicksLeavesTheUnpickedOut(t *testing.T) {
	e := newEnv(t)
	fs := []scan.Finding{{ID: "a", Group: scan.GroupMalware}, {ID: "b", Group: scan.GroupAdware}}
	for _, del := range []bool{false, true} {
		p := e.plan(Options{Picks: []string{"b"}, OnlyPicks: true, Delete: del}, fs...)
		if len(p.Items) != 1 {
			t.Fatalf("delete %v: %+v", del, p.Items)
		}
	}
}
