package scan

import (
	"reflect"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/protect/rules"
)

// The budget of a set is not exported; it is read here so that nothing has to
// wait for it to run out.
func TestOnlyATestSetsTheRuleBudget(t *testing.T) {
	x := newFx(t)
	for set, want := range map[time.Duration]time.Duration{0: rules.DefaultBudget, time.Minute: time.Minute} {
		o := x.opts()
		o.Budget = set
		s, err := newScanner(o.Options, o.seams)
		if err != nil {
			t.Fatal(err)
		}
		s.loadRules()
		if got := time.Duration(reflect.ValueOf(s.set).Elem().FieldByName("budget").FieldByName("v").Int()); got != want {
			t.Errorf("Budget %v: the set has %v, want %v", set, got, want)
		}
	}
}
