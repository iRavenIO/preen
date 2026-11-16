//go:build preentest

package plan

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"gitlab.com/koushamad/preen/core/catalogue"
	"gitlab.com/koushamad/preen/core/scanner"
)

var storageScope = []string{"cleanup", "developer", "virtual-machines", "ai-models"}

func (a *appEnv) planScoped(scope []string, ids ...string) *Plan {
	a.t.Helper()
	pl, err := a.p.Make(Request{Session: "s", Items: ids, Scope: scope})
	if err != nil {
		a.t.Fatal(err)
	}
	return pl
}

// A storage item, an Applications item and a Files item, with and without scope.
func TestScopeLimitsTheModules(t *testing.T) {
	a := newAppEnv(t)
	cache := a.sess.Items()[0] // the cleanup item of the fixture
	a.part("p1", "k1", "com.acme.foo")
	a.leftover("l1", "com.gone.app")
	// An item of Files is review, goes to the Trash, is not recent and has nothing
	// open; the module's own rules are tested in files_test.go.
	files := cache
	files.ID, files.Module = "f1", "files"
	files.Path = filepath.Join(a.home, "Movies", "f1.bin")
	files.Risk, files.Remove, files.Preselected = catalogue.RiskReview, catalogue.RemoveTrash, false
	files.Newest, files.RecentDays = t0.Add(-365*24*time.Hour), 7
	a.p.d.OpenBy = func(_ context.Context, ts []scanner.OpenTarget) []scanner.OpenState {
		return make([]scanner.OpenState, len(ts))
	}
	a.put(files)
	ids := []string{cache.ID, "p1", "l1", "f1"}

	// No scope, and an empty one: nothing changes.
	for _, scope := range [][]string{nil, {}} {
		pl := a.planScoped(scope, ids...)
		if len(pl.Rejected) != 0 || !reflect.DeepEqual(acceptedIDs(pl), ids) {
			t.Fatalf("scope %v: accepted %v rejected %+v", scope, acceptedIDs(pl), pl.Rejected)
		}
	}

	pl := a.planScoped(storageScope, ids...)
	if !reflect.DeepEqual(acceptedIDs(pl), []string{cache.ID}) {
		t.Fatalf("accepted %v", acceptedIDs(pl))
	}
	for _, id := range []string{"p1", "l1", "f1"} {
		r := rejection(t, pl, id)
		if r.Reason != ReasonNotInScope || r.Path == "" || r.Detail == "" {
			t.Errorf("%s: %+v", id, r)
		}
	}

	// A scope that names the module lets the item through.
	pl = a.planScoped([]string{"applications"}, "p1", "l1", cache.ID)
	if !reflect.DeepEqual(acceptedIDs(pl), []string{"p1", "l1"}) {
		t.Errorf("accepted %v", acceptedIDs(pl))
	}
	if r := rejection(t, pl, cache.ID); r.Reason != ReasonNotInScope {
		t.Errorf("%+v", r)
	}
}

// An out-of-scope bundle is refused too, and its parts with it.
func TestScopeRefusesABundle(t *testing.T) {
	a := newAppEnv(t)
	a.bundle("Foo", "k1", "com.acme.foo")
	pl := a.planScoped(storageScope, "Foo")
	if r := rejection(t, pl, "Foo"); r.Reason != ReasonNotInScope {
		t.Errorf("%+v", r)
	}
	if len(pl.Accepted) != 0 {
		t.Errorf("accepted %v", acceptedIDs(pl))
	}
}

// Every other refusal wins over the scope, and keeps its own order.
func TestOtherRefusalsWinOverScope(t *testing.T) {
	a := newAppEnv(t)
	a.part("owner", "k1", "com.acme.foo")
	a.part("ignored", "k2", "com.acme.bar")
	partial := a.part("partial", "k3", "com.acme.baz")
	partial.Partial = true
	a.put(partial)
	a.inside = func(dir string) (string, bool, error) {
		if dir == a.items["owner"].Path {
			return "Foo", true, nil
		}
		return "", false, nil
	}
	if _, err := a.store.AddIgnore("applications", a.items["ignored"].Path); err != nil {
		t.Fatal(err)
	}
	pl := a.planScoped(storageScope, "owner", "ignored", "partial", "nope")
	want := map[string]Reason{"owner": ReasonOwnerRunning, "ignored": ReasonIgnored, "partial": ReasonPartial, "nope": ReasonUnknownItem}
	for id, reason := range want {
		if r := rejection(t, pl, id); r.Reason != reason {
			t.Errorf("%s: %q, want %q", id, r.Reason, reason)
		}
	}
	// The order of the refusals is the request order.
	var order []string
	for _, r := range pl.Rejected {
		order = append(order, r.ItemID)
	}
	if !reflect.DeepEqual(order, []string{"owner", "ignored", "partial", "nope"}) {
		t.Errorf("order %v", order)
	}
	// A never-auto item without its yes still asks for the yes first.
	a.part("never", "k4", "com.acme.q")
	it := a.items["never"]
	it.Risk = catalogue.RiskNeverAuto
	a.put(it)
	pl = a.planScoped(storageScope, "never")
	if r := rejection(t, pl, "never"); r.Reason == ReasonNotInScope {
		t.Errorf("scope hid %+v", r)
	}
}

// The whole-request refusals stay first, with or without a scope.
func TestWholeRequestRefusalsComeBeforeScope(t *testing.T) {
	e := newEnv(t, spec{name: "a"})
	if _, err := e.p.Make(Request{Session: e.sess.ID(), Scope: storageScope}); err != ErrEmpty {
		t.Errorf("empty: %v", err)
	}
	if _, err := e.p.Make(Request{Session: "nope", Items: []string{"x"}, Scope: storageScope}); err != ErrUnknownSession {
		t.Errorf("unknown session: %v", err)
	}
	if _, err := e.p.Make(Request{Session: e.sess.ID(), Items: []string{"x"}, Scope: storageScope, Removal: "burn"}); err == nil {
		t.Error("unknown removal")
	}
	e.now = e.now.Add(ScanTTL + 1)
	if _, err := e.p.Make(Request{Session: e.sess.ID(), Items: []string{e.id("a")}, Scope: []string{"applications"}}); err == nil {
		t.Error("expired scan")
	}
}

// A scope reaches no further than the plan: a storage item is accepted as before.
func TestScopeKeepsStorageItemsAndTheirActions(t *testing.T) {
	e := newEnv(t, spec{name: "a"}, spec{name: "b", risk: "review"})
	pl, err := e.p.Make(Request{Session: e.sess.ID(), Items: []string{e.id("a"), e.id("b")}, Scope: storageScope})
	if err != nil || len(pl.Rejected) != 0 || len(pl.Accepted) != 2 {
		t.Fatalf("%v %+v", err, pl)
	}
	if pl.Accepted[0].Action != ActionDelete || pl.Accepted[1].Action != ActionTrash {
		t.Errorf("%+v", pl.Accepted)
	}
}
