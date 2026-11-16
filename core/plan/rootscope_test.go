//go:build preentest

package plan

import (
	"testing"
)

const rootEntry = `- id: sys.caches
  module: cleanup
  group: sysg
  title: System caches
  scope: root
  paths: ["/Library/Caches/*"]
  risk: review
  remove: trash
  expected_owners: [root]
`

// A catalogue that holds an entry of scope root gives the person's scan and
// plan the person's entries only: the root entry's id is unknown to the plan's
// lookup, and a plan of every scanned item holds no item of the root rule.
func TestPersonPlanNeverSeesARootEntry(t *testing.T) {
	e := newEnvWith(t, rootEntry, spec{name: "a"})
	if _, ok := e.deps.Entry("sys.caches"); ok {
		t.Error("the plan's entry lookup finds the root entry")
	}
	if _, ok := e.deps.Entry("a"); !ok {
		t.Error("the plan's entry lookup lost the person's entry")
	}
	pl := e.mustMake([]string{"a"})
	if len(pl.Accepted) != 1 {
		t.Fatalf("accepted %d", len(pl.Accepted))
	}
	for _, it := range e.sess.Items() {
		if it.RuleID == "sys.caches" {
			t.Errorf("the person's scan holds an item of the root rule: %+v", it)
		}
	}
}
