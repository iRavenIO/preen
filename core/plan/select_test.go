//go:build preentest

package plan

import (
	"path/filepath"
	"reflect"
	"testing"
)

func TestSelectAllSafeNeverPicksReviewOrNeverAuto(t *testing.T) {
	e := newEnv(t, spec{name: "a"}, spec{name: "b", risk: "review"}, spec{name: "c", risk: "never-auto"}, spec{name: "d"})
	ids, un := Select(e.sess, Selection{AllSafe: true})
	if len(un) != 0 {
		t.Errorf("unmatched %v", un)
	}
	want := []string{e.id("a"), e.id("d")}
	if !reflect.DeepEqual(ids, want) {
		t.Errorf("ids = %v, want %v", ids, want)
	}
}

func TestSelectNothingAsked(t *testing.T) {
	e := newEnv(t, spec{name: "a"})
	ids, un := Select(e.sess, Selection{})
	if len(ids) != 0 || len(un) != 0 {
		t.Errorf("%v %v", ids, un)
	}
}

func TestSelectByID(t *testing.T) {
	e := newEnv(t, spec{name: "a"}, spec{name: "b", risk: "review"})
	ids, un := Select(e.sess, Selection{Named: []string{e.id("b")}})
	if !reflect.DeepEqual(ids, []string{e.id("b")}) || len(un) != 0 {
		t.Errorf("%v %v", ids, un)
	}
}

func TestSelectByExactPath(t *testing.T) {
	e := newEnv(t, spec{name: "a"}, spec{name: "b", risk: "review"})
	p := filepath.Join(e.home, "Library", "Caches", "b") + "/"
	ids, un := Select(e.sess, Selection{Named: []string{p}})
	if !reflect.DeepEqual(ids, []string{e.id("b")}) || len(un) != 0 {
		t.Errorf("%v %v", ids, un)
	}
}

func TestSelectAncestorAndInnerPathsNameNothing(t *testing.T) {
	e := newEnv(t, spec{name: "a"}, spec{name: "b", risk: "review"})
	caches := filepath.Join(e.home, "Library", "Caches")
	named := []string{caches, e.home, filepath.Join(caches, "b", "f"), "Library/Caches/b", "", "nope"}
	ids, un := Select(e.sess, Selection{Named: named})
	if len(ids) != 0 {
		t.Errorf("ids = %v", ids)
	}
	if !reflect.DeepEqual(un, named) {
		t.Errorf("unmatched = %v, want %v", un, named)
	}
}

func TestSelectDedupesAndKeepsUnmatchedOrder(t *testing.T) {
	e := newEnv(t, spec{name: "a"}, spec{name: "b", risk: "review"})
	pa := filepath.Join(e.home, "Library", "Caches", "a")
	ids, un := Select(e.sess, Selection{AllSafe: true, Named: []string{"x", e.id("a"), pa, e.id("b"), "y"}})
	if !reflect.DeepEqual(ids, []string{e.id("a"), e.id("b")}) {
		t.Errorf("ids = %v", ids)
	}
	if !reflect.DeepEqual(un, []string{"x", "y"}) {
		t.Errorf("unmatched = %v", un)
	}
}

func TestSelectNeverConfirms(t *testing.T) {
	e := newEnv(t, spec{name: "a", risk: "never-auto"})
	ids, _ := Select(e.sess, Selection{Named: []string{e.id("a")}})
	pl, err := e.p.Make(Request{Session: e.sess.ID(), Items: ids})
	if err != nil {
		t.Fatal(err)
	}
	wantRejected(t, pl, ReasonNeedsConfirmation)
}
