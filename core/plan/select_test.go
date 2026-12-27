//go:build preentest

package plan

import (
	"path/filepath"
	"reflect"
	"testing"
)

// selectEnv has, in scan order (by rule id): a and b safe in group g1, c
// review in g1, d safe in g2, e never-auto in g2, f safe but blocked in g2,
// h safe but partial in g2.
func selectEnv(t *testing.T) *env {
	t.Helper()
	return newEnv(t,
		spec{name: "a", group: "g1"},
		spec{name: "b", group: "g1"},
		spec{name: "c", group: "g1", risk: "review"},
		spec{name: "d", group: "g2"},
		spec{name: "e", group: "g2", risk: "never-auto"},
		spec{name: "f", group: "g2", owners: []string{"com.example.f"}, running: true},
		spec{name: "h", group: "g2", partial: true},
	)
}

func (e *env) ids(names ...string) []string {
	out := []string{}
	for _, n := range names {
		out = append(out, e.id(n))
	}
	return out
}

func TestSelectTable(t *testing.T) {
	e := selectEnv(t)
	pathOf := func(n string) string { return filepath.Join(e.home, "Library", "Caches", n) }
	for _, tt := range []struct {
		name string
		sel  Selection
		want []string
	}{
		{"nothing asked gives the preselected items", Selection{}, []string{"a", "b", "d"}},
		{"none alone is empty", Selection{None: true}, []string{}},
		{"all lists everything", Selection{All: true}, []string{"a", "b", "c", "d", "e", "f", "h"}},
		{"all with none is still everything", Selection{All: true, None: true}, []string{"a", "b", "c", "d", "e", "f", "h"}},
		{"group adds to the preselected", Selection{Groups: []string{"g1"}}, []string{"a", "b", "c", "d"}},
		{"group from nothing", Selection{None: true, Groups: []string{"g2"}}, []string{"d", "e", "f", "h"}},
		{"two groups", Selection{None: true, Groups: []string{"g1", "g2"}}, []string{"a", "b", "c", "d", "e", "f", "h"}},
		{"rule", Selection{None: true, Rules: []string{"c"}}, []string{"c"}},
		{"rule adds to the preselected", Selection{Rules: []string{"c"}}, []string{"a", "b", "c", "d"}},
		{"item by id", Selection{None: true, Named: []string{e.id("c")}}, []string{"c"}},
		{"item by exact path", Selection{None: true, Named: []string{pathOf("e")}}, []string{"e"}},
		{"except group", Selection{ExceptGroups: []string{"g1"}}, []string{"d"}},
		{"except rule", Selection{ExceptRules: []string{"a"}}, []string{"b", "d"}},
		{"except item", Selection{ExceptNamed: []string{pathOf("b")}}, []string{"a", "d"}},
		{"except item by id", Selection{ExceptNamed: []string{e.id("d")}}, []string{"a", "b"}},
		{"except wins over all", Selection{All: true, ExceptGroups: []string{"g2"}}, []string{"a", "b", "c"}},
		{"except wins over group and rule and item", Selection{
			None: true, Groups: []string{"g1"}, Rules: []string{"d"}, Named: []string{e.id("e")},
			ExceptRules: []string{"b"}, ExceptNamed: []string{e.id("e")}}, []string{"a", "c", "d"}},
		{"except of an item that was not selected changes nothing", Selection{ExceptNamed: []string{e.id("c")}}, []string{"a", "b", "d"}},
		{"duplicates are dropped and scan order kept", Selection{
			Groups: []string{"g1", "g1"}, Rules: []string{"b", "a"}, Named: []string{e.id("a"), pathOf("a")}},
			[]string{"a", "b", "c", "d"}},
		{"blocked and partial items go on to the plan when named", Selection{None: true, Named: []string{e.id("f"), e.id("h")}}, []string{"f", "h"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ids, un := Select(e.sess, tt.sel)
			if len(un) != 0 {
				t.Errorf("unmatched %v", un)
			}
			if want := e.ids(tt.want...); !reflect.DeepEqual(ids, want) && !(len(ids) == 0 && len(want) == 0) {
				t.Errorf("ids = %v, want %v (%v)", ids, want, tt.want)
			}
		})
	}
}

func TestSelectPreselectedLeavesOutBlockedAndPartial(t *testing.T) {
	e := selectEnv(t)
	ids, _ := Select(e.sess, Selection{})
	for _, n := range []string{"f", "h", "c", "e"} {
		for _, id := range ids {
			if id == e.id(n) {
				t.Errorf("%s is preselected", n)
			}
		}
	}
}

func TestSelectUnknownNames(t *testing.T) {
	e := selectEnv(t)
	caches := filepath.Join(e.home, "Library", "Caches")
	ids, un := Select(e.sess, Selection{
		None:         true,
		Groups:       []string{"g1", "nogroup"},
		Rules:        []string{"nope", "d"},
		Named:        []string{caches, e.home, filepath.Join(caches, "a", "f"), "Library/Caches/a", "", "x"},
		ExceptGroups: []string{"gone"},
		ExceptRules:  []string{"gone2"},
		ExceptNamed:  []string{"y"},
	})
	want := []Unmatched{
		{"group", "nogroup", false}, {"rule", "nope", false},
		{"item", caches, false}, {"item", e.home, false}, {"item", filepath.Join(caches, "a", "f"), false},
		{"item", "Library/Caches/a", false}, {"item", "", false}, {"item", "x", false},
		{"group", "gone", true}, {"rule", "gone2", true}, {"item", "y", true},
	}
	if !reflect.DeepEqual(un, want) {
		t.Errorf("unmatched = %v\nwant %v", un, want)
	}
	// What did match is still selected.
	if !reflect.DeepEqual(ids, e.ids("a", "b", "c", "d")) {
		t.Errorf("ids = %v", ids)
	}
	if s := un[0].String(); s != `group "nogroup"` {
		t.Errorf("String = %q", s)
	}
}

func TestSelectKnowsGroupsWithNoItems(t *testing.T) {
	e := newEnv(t, spec{name: "a", group: "g1"})
	// A rule of the scanned modules with nothing in this scan is a real name.
	ids, un := Select(e.sess, Selection{None: true, Groups: []string{"g1"}})
	if len(un) != 0 || len(ids) != 1 {
		t.Errorf("%v %v", ids, un)
	}
}

func TestSelectAllWithNeverAutoStillNeedsConfirmation(t *testing.T) {
	e := selectEnv(t)
	e.owner = func(o []string) (bool, string, error) { return o[0] == "com.example.f", o[0], nil }
	ids, _ := Select(e.sess, Selection{All: true})
	pl, err := e.p.Make(Request{Session: e.sess.ID(), Items: ids})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]Reason{}
	for _, r := range pl.Rejected {
		got[filepath.Base(r.Path)] = r.Reason
	}
	// e needs its own confirmation; f runs; h is partial. Nothing else is refused.
	if got["e"] != ReasonNeedsConfirmation || got["h"] != ReasonPartial || got["f"] != ReasonOwnerRunning || len(got) != 3 {
		t.Errorf("rejections = %v", got)
	}
}

func TestSelectAllRunsTheOwnerCheckOnBlockedItems(t *testing.T) {
	e := selectEnv(t)
	e.owner = func(o []string) (bool, string, error) { return true, o[0], nil }
	ids, _ := Select(e.sess, Selection{None: true, Named: []string{e.id("f")}})
	pl, err := e.p.Make(Request{Session: e.sess.ID(), Items: ids})
	if err != nil {
		t.Fatal(err)
	}
	wantRejected(t, pl, ReasonOwnerRunning)
}

func TestSelectNeverConfirms(t *testing.T) {
	e := newEnv(t, spec{name: "a", risk: "never-auto"})
	ids, _ := Select(e.sess, Selection{None: true, Named: []string{e.id("a")}})
	pl, err := e.p.Make(Request{Session: e.sess.ID(), Items: ids})
	if err != nil {
		t.Fatal(err)
	}
	wantRejected(t, pl, ReasonNeedsConfirmation)
	ids, _ = Select(e.sess, Selection{All: true})
	pl, err = e.p.Make(Request{Session: e.sess.ID(), Items: ids})
	if err != nil {
		t.Fatal(err)
	}
	wantRejected(t, pl, ReasonNeedsConfirmation)
}
