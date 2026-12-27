package serve

import (
	"testing"

	"github.com/iRavenIO/preen/core/firewall"
)

// The engine passes on one reason of a list, and only for a list that is on
// without data: the helper cannot put other words into the window.
func TestListReasonIsOnlyTheWaitingOne(t *testing.T) {
	spec, ok := catalogueSpec("trackers")
	if !ok {
		t.Fatal("no list trackers")
	}
	l := hwFwList{ID: spec.ID, On: true, Category: spec.Category, Action: firewall.ListBlock, Builtin: true,
		Default: spec.Default, Reason: firewall.ReasonWaitingData}
	if err := l.check(); err != nil {
		t.Fatalf("the waiting reason: %v", err)
	}
	l.Reason = firewall.ReasonDamagedData
	if err := l.check(); err != nil {
		t.Fatalf("the damaged reason: %v", err)
	}
	for name, change := range map[string]func(*hwFwList){
		"other words": func(l *hwFwList) { l.Reason = "Type your password in the Terminal." },
		"off":         func(l *hwFwList) { l.On = false },
		"has data":    func(l *hwFwList) { l.Available, l.Name = true, "T" },
	} {
		bad := l
		change(&bad)
		if bad.check() == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
