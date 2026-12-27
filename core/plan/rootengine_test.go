//go:build preentest

package plan

import (
	"errors"
	"testing"

	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/paths"
	"github.com/iRavenIO/preen/core/scanner"
)

// A planner built for the root engine turns nothing into a delete, a permanent
// delete, a command or a Finder recycle. The walk goes over every kind of
// removal an item can name, every risk and the Trash group, with a request for
// each removal, and finds no accepted action but a move to the Trash.
func TestRootEnginePlansNothingButATrashMove(t *testing.T) {
	removes := []catalogue.Remove{catalogue.RemoveDelete, catalogue.RemoveTrash, catalogue.RemoveCommand, "shred", ""}
	risks := []catalogue.Risk{catalogue.RiskSafe, catalogue.RiskReview, catalogue.RiskNeverAuto}
	groups := []string{"g", catalogue.GroupTrash}
	for _, rm := range removes {
		for _, risk := range risks {
			for _, group := range groups {
				for _, removal := range []Removal{"", RemovalTrash} {
					e := newEnv(t, spec{name: "a"})
					d := e.deps
					d.RootEngine = true
					d.RootCheck = func(string) paths.RootVerdict { return paths.RootVerdict{Allowed: true} }
					d.Entry = func(string) (catalogue.Entry, bool) {
						return catalogue.Entry{Scope: catalogue.ScopeRoot, ExpectedOwners: []string{"root"}}, true
					}
					p, err := New(d)
					if err != nil {
						t.Fatal(err)
					}
					p.session = func(string) (source, bool) {
						it := fakeItem(e.home, risk, rm, group)
						return fakeSession{items: map[string]scanner.Item{"x": it}, state: scanner.Finished, ended: t0}, true
					}
					pl, err := p.Make(Request{Session: "s", Items: []string{"x"}, Confirmed: map[string]bool{"x": true}, Removal: removal})
					if err != nil {
						t.Fatal(err)
					}
					for _, a := range pl.Accepted {
						if a.Action != ActionTrash {
							t.Errorf("remove %q risk %s group %s: accepted action %s", rm, risk, group, a.Action)
						}
						if rm != catalogue.RemoveTrash {
							t.Errorf("remove %q risk %s group %s: accepted", rm, risk, group)
						}
					}
					if rm == catalogue.RemoveTrash {
						if len(pl.Accepted) != 1 || len(pl.Rejected) != 0 {
							t.Errorf("remove %q risk %s group %s: %+v", rm, risk, group, pl)
						}
					} else if len(pl.Accepted) != 0 || len(pl.Rejected) != 1 || pl.Rejected[0].Reason != ReasonPolicy ||
						pl.Rejected[0].Detail != RootNeverDeletes {
						t.Errorf("remove %q risk %s group %s: %+v", rm, risk, group, pl)
					}
				}
			}
		}
	}
}

func TestRootEngineRefusesAPermanentDelete(t *testing.T) {
	e := newEnv(t, spec{name: "a"})
	d := e.deps
	d.RootEngine = true
	d.RootCheck = func(string) paths.RootVerdict { return paths.RootVerdict{} }
	d.IsRoot = func() bool { return false } // the mark alone is enough
	p, err := New(d)
	if err != nil {
		t.Fatal(err)
	}
	_, err = p.Make(Request{Session: e.sess.ID(), Items: []string{e.id("a")}, Removal: RemovalDeletePermanently})
	if !errors.Is(err, ErrPermanentAsRoot) {
		t.Errorf("error %v", err)
	}
}

// The person's planner, built without the mark, still deletes.
func TestPersonPlannerStillDeletes(t *testing.T) {
	e := newEnv(t, spec{name: "a"})
	pl := e.mustMake([]string{"a"})
	if len(pl.Accepted) != 1 || pl.Accepted[0].Action != ActionDelete {
		t.Errorf("accepted %+v", pl.Accepted)
	}
}
