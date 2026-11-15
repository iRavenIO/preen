//go:build preentest

package serve

import (
	"context"
	"testing"

	"gitlab.com/koushamad/preen/core/catalogue"
	"gitlab.com/koushamad/preen/core/engine"
	"gitlab.com/koushamad/preen/core/executor"
	"gitlab.com/koushamad/preen/core/plan"
	"gitlab.com/koushamad/preen/core/scanner"
)

func permPlan() *plan.Plan {
	file := func(id string, size int64) scanner.Item {
		it := item(1)
		it.ID, it.Risk, it.Remove, it.SizeOnDisk = id, "review", "trash", size
		return it
	}
	app := func(id string, size int64, part string) scanner.Item {
		it := file(id, size)
		it.RuleID, it.Module, it.Group = scanner.RulePart, "applications", scanner.GroupInstalledApps
		it.AppKey, it.App, it.AppName, it.Part, it.Match = "k1", "com.acme.foo", "Foo", part, "id"
		return it
	}
	sh := app("sh", 40, "support")
	sh.AppKey, sh.AppKeys = "", []string{"k1", "k2"}
	return &plan.Plan{ID: "P", Removal: plan.RemovalDeletePermanently, Accepted: []plan.Accepted{
		{Item: file("a", 100), Action: plan.ActionDeletePermanently},
		{Item: app("p1", 30, "support"), Action: plan.ActionDeletePermanently},
		{Item: app("p2", 20, "launch-agent"), Action: plan.ActionTrash},
		{Item: sh, Action: plan.ActionTrash},
	}}
}

// The plan event of a plan that deletes permanently carries what the
// confirmation shows, from the engine's own numbers.
func TestPlanReadyCarriesTheConfirmationNumbers(t *testing.T) {
	var got plan.Request
	f := &fakeEngine{plan: func(r plan.Request) (*plan.Plan, error) { got = r; return permPlan(), nil }}
	c := start(t, testServer(f))
	c.hello()
	c.send(`{"type":"plan","request_id":"p","session":"S","items":["a"],"removal":"delete-permanently"}`)
	e := c.next()
	if got.Removal != plan.RemovalDeletePermanently {
		t.Errorf("removal sent to the engine: %q", got.Removal)
	}
	if e.str("removal") != "delete-permanently" {
		t.Errorf("removal %v", e["removal"])
	}
	totals := map[string][2]float64{}
	var order []string
	for _, x := range e["totals"].([]any) {
		m := x.(map[string]any)
		totals[m["action"].(string)] = [2]float64{m["items"].(float64), m["bytes"].(float64)}
		order = append(order, m["action"].(string))
	}
	if totals["delete-permanently"] != [2]float64{2, 130} || totals["trash"] != [2]float64{2, 60} || len(order) != 2 || order[0] != "delete-permanently" {
		t.Errorf("totals %v order %v", totals, order)
	}
	apps := e["apps"].([]any)
	if len(apps) != 2 {
		t.Fatalf("apps %v", apps)
	}
	foo, shared := apps[0].(map[string]any), apps[1].(map[string]any)
	if foo["name"] != "Foo" || foo["delete_items"] != float64(1) || foo["delete_bytes"] != float64(30) ||
		foo["trash_items"] != float64(1) || foo["trash_bytes"] != float64(20) || foo["shared"] != nil {
		t.Errorf("foo %v", foo)
	}
	if shared["shared"] != true || shared["trash_items"] != float64(1) || shared["trash_bytes"] != float64(40) {
		t.Errorf("shared %v", shared)
	}
	acts := map[string]string{}
	for _, a := range e["accepted"].([]any) {
		m := a.(map[string]any)
		acts[m["item"].(string)] = m["action"].(string)
	}
	if acts["a"] != "delete-permanently" || acts["p2"] != "trash" {
		t.Errorf("accepted %v", acts)
	}
	c.finish()
}

// A Trash plan's event has none of the new fields, and a request without a
// removal asks the engine for the Trash.
func TestPlanReadyOfATrashPlanHasNoNewFields(t *testing.T) {
	var got plan.Request
	f := &fakeEngine{plan: func(r plan.Request) (*plan.Plan, error) {
		got = r
		return &plan.Plan{ID: "P", Removal: plan.RemovalTrash, Accepted: []plan.Accepted{{Item: item(1), Action: plan.ActionTrash}}}, nil
	}}
	c := start(t, testServer(f))
	c.hello()
	c.send(`{"type":"plan","request_id":"p","session":"S","items":["i1"]}`)
	e := c.next()
	for _, k := range []string{"removal", "totals", "apps"} {
		if _, ok := e[k]; ok {
			t.Errorf("a Trash plan has %q", k)
		}
	}
	if got.Removal != "" {
		t.Errorf("removal %q", got.Removal)
	}
	c.finish()
}

func TestPlanRefusalsOfTheRemovalChoice(t *testing.T) {
	for _, tc := range []struct {
		err  error
		code string
	}{
		{plan.ErrUnknownRemoval, "bad-request"},
		{plan.ErrPermanentAsRoot, "permanent-as-root"},
	} {
		err := tc.err
		f := &fakeEngine{plan: func(plan.Request) (*plan.Plan, error) { return nil, err }}
		c := start(t, testServer(f))
		c.hello()
		c.send(`{"type":"plan","request_id":"p","session":"S","items":["a"],"removal":"x"}`)
		c.expectError("p", tc.code)
		c.finish()
	}
}

// The execute request states the removal again and the count; a missing field is
// passed as missing, never as a permanent run.
func TestExecutePassesTheRemovalAndTheCount(t *testing.T) {
	f := &fakeEngine{execute: func(_ context.Context, id string, dry bool, emit func(executor.Result)) (executor.Summary, error) {
		emit(executor.Result{ItemID: "a", Path: "/p/a", State: executor.Deleted, Bytes: 100, Action: plan.ActionDeletePermanently})
		emit(executor.Result{ItemID: "b", Path: "/p/b", State: executor.Trashed, Bytes: 50, Action: plan.ActionTrash, TrashedTo: "/t/b"})
		return executor.Summary{Deleted: 1, Trashed: 1, FreedBytes: 100, TrashedBytes: 50,
			DeletedPermanently: 1, DeletedPermanentlyBytes: 100}, nil
	}}
	c := start(t, testServer(f))
	c.hello()
	c.send(`{"type":"execute","request_id":"x","plan":"P","dry_run":false,"removal":"delete-permanently","confirmed_permanent":1}`)
	evs := c.until("run_done")
	if len(f.opts) != 1 || f.opts[0].Removal != plan.RemovalDeletePermanently || f.opts[0].ConfirmedPermanent == nil || *f.opts[0].ConfirmedPermanent != 1 {
		t.Errorf("options %+v", f.opts)
	}
	if evs[0]["action"] != "delete-permanently" {
		t.Errorf("result %v", evs[0])
	}
	if _, ok := evs[1]["action"]; ok {
		t.Errorf("a Trash result has an action: %v", evs[1])
	}
	s := evs[2]["summary"].(map[string]any)
	if s["deleted_permanently"] != float64(1) || s["deleted_permanently_bytes"] != float64(100) {
		t.Errorf("summary %v", s)
	}

	c.send(`{"type":"execute","request_id":"y","plan":"P","dry_run":true}`)
	c.until("run_done")
	if o := f.opts[1]; o.Removal != "" || o.ConfirmedPermanent != nil {
		t.Errorf("a request without them: %+v", o)
	}
	// A summary with no permanent delete leaves the new fields out.
	c.finish()
}

func TestExecuteRefusalsOfTheRemovalAndTheCount(t *testing.T) {
	for _, tc := range []struct {
		err  error
		code string
	}{
		{engine.ErrRemovalMismatch, "removal-mismatch"},
		{engine.ErrConfirmMismatch, "confirm-mismatch"},
	} {
		err := tc.err
		f := &fakeEngine{execute: func(context.Context, string, bool, func(executor.Result)) (executor.Summary, error) {
			return executor.Summary{}, err
		}}
		c := start(t, testServer(f))
		c.hello()
		c.send(`{"type":"execute","request_id":"x","plan":"P","dry_run":false}`)
		c.expectError("x", tc.code)
		c.noMore()
		c.finish()
	}
	// A missing dry_run is still a bad request, with or without a removal.
	c := start(t, testServer(&fakeEngine{}))
	c.hello()
	c.send(`{"type":"execute","request_id":"x","plan":"P","removal":"delete-permanently","confirmed_permanent":1}`)
	c.expectError("x", "bad-request")
	c.finish()
}

// The display flag on an item comes from the one rule, and a bundle only the
// Finder can move or something blocks does not show it.
func TestCanDeletePermanentlyOnItems(t *testing.T) {
	s := testServer(&fakeEngine{})
	flagged := scanner.Item{ID: "f", RuleID: "developer.editors.playwright", Module: "developer", Risk: catalogue.RiskReview, Remove: catalogue.RemoveTrash}
	plain := scanner.Item{ID: "p", RuleID: "developer.xcode.archives", Module: "developer", Risk: catalogue.RiskReview, Remove: catalogue.RemoveTrash}
	bundle := scanner.Item{ID: "b", RuleID: plan.RuleBundle, Module: "applications", Part: plan.PartBundle, AppKey: "k",
		Risk: catalogue.RiskReview, Remove: catalogue.RemoveTrash}
	finder, blocked := bundle, bundle
	finder.ViaFinder = true
	blocked.Blocked = "owner-running"
	for name, want := range map[string]struct {
		it   scanner.Item
		flag bool
	}{"flagged": {flagged, true}, "archive": {plain, false}, "bundle": {bundle, true}, "finder bundle": {finder, false}, "blocked bundle": {blocked, false}} {
		if got := s.itemOf(want.it).CanDeletePermanently; got != want.flag {
			t.Errorf("%s: %v, want %v", name, got, want.flag)
		}
	}
}
