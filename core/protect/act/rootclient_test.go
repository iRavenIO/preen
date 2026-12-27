//go:build preentest

package act

import (
	"testing"

	"github.com/iRavenIO/preen/core/protect/scan"
)

// The helper never stops the program that asks it, whatever that runs from.
func TestRootPlanLeavesTheClient(t *testing.T) {
	res := scan.Result{Findings: []scan.Finding{{ID: "a", NoFile: true, PIDs: []int{4242}}}}
	pl, err := BuildRootPlan(res, RootOptions{Home: t.TempDir(), ClientPID: 4242, Picks: []string{"a"}})
	if err != nil {
		t.Fatal(err)
	}
	if it := pl.Items[0]; it.Refused != ReasonProtected || len(it.Procs) != 0 {
		t.Fatalf("%+v", it)
	}
}
