//go:build preentest

package executor

import (
	"os"
	"path/filepath"
	"testing"

	"gitlab.com/koushamad/preen/core/catalogue"
	"gitlab.com/koushamad/preen/core/paths"
	"gitlab.com/koushamad/preen/core/plan"
	"gitlab.com/koushamad/preen/core/scanner"
)

// A plan that holds a file of an app under /Library, which the planner never
// makes, is skipped by the executor with needs-admin before any check of the
// path, and nothing is touched, in a dry run or a real one. The same item with
// a path in the home is failed by the kind guard.
func TestExecutorRefusesASystemItemFirst(t *testing.T) {
	f := newAppFix(t)
	sysFile, err := paths.SystemPath("/Library/Application Support/com.gone.tool")
	if err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(sysFile, "payload"), "data")
	homeFile := f.part("com.gone.home", "k1", "com.gone.home") // a real item of the home, to carry a real identity
	mk := func(id, path string) scanner.Item {
		it := homeFile
		it.ID, it.Path = id, path
		it.RuleID, it.Group = scanner.RuleLeftover, scanner.GroupLeftovers
		it.AppKey, it.Part = "", plan.PartSystem
		it.Risk = catalogue.RiskNeverAuto
		it.Blocked = scanner.BlockedNeedsAdmin
		return it
	}
	onDisk := mk("sys", sysFile)
	inHome := mk("home", homeFile.Path) // a path the home test would let through; the kind guard refuses it first
	for _, dry := range []bool{true, false} {
		res, sum := f.run(dry, onDisk, inHome)
		m := byID(res)
		want(t, m["sys"], Skipped, ReasonNeedsAdmin)
		want(t, m["home"], Failed, ReasonPolicy)
		if sum.Skipped != 1 || sum.Trashed != 0 || sum.Failed != 1 {
			t.Errorf("dry=%v: summary %+v", dry, sum)
		}
		if !exists(filepath.Join(sysFile, "payload")) || !exists(homeFile.Path) {
			t.Errorf("dry=%v: something was moved", dry)
		}
	}
	if _, err := os.Stat(filepath.Join(f.home, ".Trash")); err == nil {
		if es, _ := os.ReadDir(filepath.Join(f.home, ".Trash")); len(es) != 0 {
			t.Errorf("the Trash holds %d entries", len(es))
		}
	}
	if len(f.insideCalls) != 0 || len(f.knownCalls) != 0 {
		t.Errorf("seams asked: %v %v", f.insideCalls, f.knownCalls)
	}
}
