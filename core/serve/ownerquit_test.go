//go:build preentest

package serve

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/iRavenIO/preen/core/engine"
	"github.com/iRavenIO/preen/core/memory"
	"github.com/iRavenIO/preen/core/plan"
)

const ownerID = "com.example.tool"

// ownerClient starts a server over the real engine on a fake home. The home
// holds a cache of an owner that runs and can be quit (a fake Mac app), and a
// log file nobody owns. The reopen of an app is a stub.
func ownerClient(t *testing.T) (*client, *engine.UninstallSim, *[]string) {
	t.Helper()
	home := fakeHome(t)
	put(t, filepath.Join(home, "Library/Caches/"+ownerID+"/f"), "x")
	put(t, filepath.Join(home, "Library/Logs/plain.log"), "y")
	sim := engine.NewUninstallSim(t)
	sim.AddApp("Tool", ownerID, "/Applications/Tool.app", true)
	t.Cleanup(engine.SetOwnerAppsForTest(map[string]string{ownerID: "/Applications/Tool.app"}))
	var mu sync.Mutex
	var opened []string
	t.Cleanup(memory.SetOpenForTest(func(bundle, id string) int {
		mu.Lock()
		opened = append(opened, id)
		mu.Unlock()
		return 1
	}))
	eng, err := engine.New(engine.Options{RecordsDir: filepath.Join(home, "records")})
	if err != nil {
		t.Fatal(err)
	}
	c := start(t, newServer(eng, "test", nil, nil))
	c.hello()
	return c, sim, &opened
}

// ownerScan scans the cleanup module and returns the session and the items.
func ownerScan(t *testing.T, c *client) (string, []map[string]any) {
	t.Helper()
	c.send(`{"type":"scan","request_id":"s","modules":["cleanup"]}`)
	var sess string
	var items []map[string]any
	for _, e := range c.until("scan_done") {
		switch e.str("type") {
		case "item":
			it, _ := e["item"].(map[string]any)
			items = append(items, it)
		case "scan_done":
			sess = e.str("session")
		}
	}
	return sess, items
}

func idsOf(items []map[string]any) string {
	var ids []string
	for _, it := range items {
		ids = append(ids, `"`+it["id"].(string)+`"`)
	}
	return strings.Join(ids, ",")
}

func TestItemBodyOwnerFields(t *testing.T) {
	c, _, _ := ownerClient(t)
	_, items := ownerScan(t, c)
	var blocked, plain int
	for _, it := range items {
		if it["blocked"] == "owner-running" {
			blocked++
			if it["owner_id"] != ownerID || it["owner_quittable"] != true {
				t.Errorf("owner-running item: %v", it)
			}
			continue
		}
		plain++
		if _, ok := it["owner_id"]; ok {
			t.Errorf("owner_id on an item that is not owner-running: %v", it)
		}
		if _, ok := it["owner_quittable"]; ok {
			t.Errorf("owner_quittable on an item that is not owner-running: %v", it)
		}
	}
	if blocked == 0 || plain == 0 {
		t.Fatalf("want both kinds of item, got %d owner-running and %d others", blocked, plain)
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestPlanQuitOwnersReady(t *testing.T) {
	var got plan.Request
	f := &fakeEngine{plan: func(r plan.Request) (*plan.Plan, error) {
		got = r
		return &plan.Plan{ID: "P", Accepted: []plan.Accepted{{Item: item(1), Action: plan.ActionTrash}},
			OwnerQuits: []plan.OwnerQuit{{BundleID: ownerID, Name: "Tool", BundlePath: "/Applications/Tool.app", Items: 2, Bytes: 8192}}}, nil
	}}
	c := start(t, testServer(f))
	c.hello()
	c.send(`{"type":"plan","request_id":"p","session":"S","items":["i1"],"quit_owners":["` + ownerID + `"]}`)
	e := c.next()
	if len(got.QuitOwners) != 1 || got.QuitOwners[0] != ownerID {
		t.Errorf("request to engine = %+v", got)
	}
	oq, _ := e["owner_quits"].([]any)
	if e.str("type") != "plan_ready" || len(oq) != 1 {
		t.Fatalf("plan_ready = %v", e)
	}
	q := oq[0].(map[string]any)
	if q["bundle_id"] != ownerID || q["name"] != "Tool" || q["items"] != float64(2) || q["bytes"] != float64(8192) || len(q) != 4 {
		t.Errorf("owner quit = %v", q)
	}
	raw, _ := json.Marshal(e)
	if strings.Contains(string(raw), "/Applications") {
		t.Errorf("a bundle path is on the wire: %s", raw)
	}
	c.finish()
}

func TestPlanWithoutQuitOwnersUnchanged(t *testing.T) {
	f := &fakeEngine{plan: func(plan.Request) (*plan.Plan, error) {
		return &plan.Plan{ID: "P", Accepted: []plan.Accepted{{Item: item(1), Action: plan.ActionTrash}}}, nil
	}}
	c := start(t, testServer(f))
	c.hello()
	c.send(`{"type":"plan","request_id":"p","session":"S","items":["i1"]}`)
	e := c.next()
	if _, ok := e["owner_quits"]; ok {
		t.Errorf("owner_quits in %v", e)
	}
	keys := map[string]bool{}
	for k := range e {
		keys[k] = true
	}
	for _, k := range []string{"type", "request_id", "plan", "accepted", "rejected"} {
		if !keys[k] {
			t.Errorf("missing %s", k)
		}
		delete(keys, k)
	}
	if len(keys) != 0 {
		t.Errorf("new keys: %v", keys)
	}
	c.finish()
}

func TestPlanQuitOwnersUnknownFails(t *testing.T) {
	for _, err := range []error{plan.ErrQuitOwnerUnknown, plan.ErrQuitOwnersRoot} {
		err := err
		f := &fakeEngine{plan: func(plan.Request) (*plan.Plan, error) { return nil, err }}
		c := start(t, testServer(f))
		c.hello()
		c.send(`{"type":"plan","request_id":"p","session":"S","items":["i1"],"quit_owners":["com.nobody"]}`)
		c.expectError("p", "bad-request")
		c.finish()
	}
}

// ownerOverviewClient is ownerClient on the fake Mac of the Overview goldens.
// It returns the client, the session and the id of the owner's cache item.
func ownerOverviewClient(t *testing.T) (*client, *engine.UninstallSim, *[]string, string, string) {
	t.Helper()
	home := fakeHome(t)
	var ssim *engine.StartupSim
	overviewMac(t, &ssim)(home)
	put(t, filepath.Join(home, "Library/Caches/"+ownerID+"/f"), "x")
	sim := engine.NewUninstallSim(t)
	sim.AddApp("Tool", ownerID, "/Applications/Tool.app", true)
	t.Cleanup(engine.SetOwnerAppsForTest(map[string]string{ownerID: "/Applications/Tool.app"}))
	var mu sync.Mutex
	var opened []string
	t.Cleanup(memory.SetOpenForTest(func(bundle, id string) int {
		mu.Lock()
		opened = append(opened, id)
		mu.Unlock()
		return 1
	}))
	eng, err := engine.New(engine.Options{RecordsDir: filepath.Join(home, "records")})
	if err != nil {
		t.Fatal(err)
	}
	s := newServer(eng, "test", nil, nil)
	s.free = func(string) (int64, int64, error) { return 1000, 2000, nil }
	c := start(t, s)
	c.hello()
	c.send(`{"type":"scan","request_id":"s","overview":true}`)
	var sess, id string
	for _, e := range c.until("scan_done") {
		switch e.str("type") {
		case "scan_done":
			sess = e.str("session")
		case "item":
			if it, _ := e["item"].(map[string]any); it["owner_id"] == ownerID {
				id, _ = it["id"].(string)
			}
		}
	}
	if sess == "" || id == "" {
		t.Fatalf("session %q item %q", sess, id)
	}
	return c, sim, &opened, sess, id
}

func TestOverviewPlanAcceptsQuitOwners(t *testing.T) {
	c, _, _, sess, id := ownerOverviewClient(t)
	c.send(`{"type":"plan","request_id":"p1","scope":"overview","session":"` + sess + `","items":["` + id + `"]}`)
	for _, e := range c.until("plan_ready") {
		if e.str("type") == "plan_ready" {
			if a, _ := e["accepted"].([]any); len(a) != 0 {
				t.Errorf("without quit_owners the item is accepted: %v", e)
			}
			if r, _ := e["rejected"].([]any); len(r) != 1 || r[0].(map[string]any)["reason"] != "owner-running" {
				t.Errorf("without quit_owners: %v", e)
			}
			if _, ok := e["owner_quits"]; ok {
				t.Errorf("owner_quits without quit_owners: %v", e)
			}
		}
	}
	c.send(`{"type":"plan","request_id":"p2","scope":"overview","session":"` + sess + `","items":["` + id + `"],"quit_owners":["` + ownerID + `"]}`)
	for _, e := range c.until("plan_ready") {
		if e.str("type") == "plan_ready" {
			a, _ := e["accepted"].([]any)
			oq, _ := e["owner_quits"].([]any)
			if len(a) != 1 || len(oq) != 1 || oq[0].(map[string]any)["bundle_id"] != ownerID {
				t.Errorf("with quit_owners: %v", e)
			}
		}
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func overviewOwnerPlan(t *testing.T, c *client, sess, id string) string {
	t.Helper()
	c.send(`{"type":"plan","request_id":"p","scope":"overview","session":"` + sess + `","items":["` + id + `"],"quit_owners":["` + ownerID + `"]}`)
	var pid string
	for _, e := range c.until("plan_ready") {
		pid = e.str("plan")
	}
	return pid
}

func TestOverviewExecuteQuitOwnersEvents(t *testing.T) {
	c, _, opened, sess, id := ownerOverviewClient(t)
	pid := overviewOwnerPlan(t, c, sess, id)
	c.send(`{"type":"execute","request_id":"x","plan":"` + pid + `","dry_run":false,"removal":"trash","quit_owners":["` + ownerID + `"]}`)
	var order []string
	for _, e := range c.until("run_done") {
		switch e.str("type") {
		case "owner_quit", "owner_reopen", "result", "run_done":
			order = append(order, e.str("type"))
		case "error":
			t.Fatalf("error %v", e)
		}
		if e.str("type") == "owner_quit" && e.str("state") != "quit" {
			t.Errorf("owner_quit = %v", e)
		}
		if e.str("type") == "owner_reopen" && e.str("state") != "opened" {
			t.Errorf("owner_reopen = %v", e)
		}
	}
	if len(order) < 4 || order[0] != "owner_quit" || order[len(order)-2] != "owner_reopen" || order[len(order)-1] != "run_done" {
		t.Fatalf("order = %v", order)
	}
	for _, o := range order[1 : len(order)-2] {
		if o != "result" {
			t.Errorf("order = %v", order)
		}
	}
	if len(*opened) != 1 {
		t.Errorf("opened %v", *opened)
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestOverviewExecuteQuitOwnersMismatchRefused(t *testing.T) {
	c, sim, opened, sess, id := ownerOverviewClient(t)
	pid := overviewOwnerPlan(t, c, sess, id)
	c.send(`{"type":"execute","request_id":"x","plan":"` + pid + `","dry_run":false,"removal":"trash"}`)
	for _, e := range c.until("error") {
		if e.str("type") == "owner_quit" {
			t.Errorf("an owner was quit: %v", e)
		}
		if e.str("type") == "error" && e.str("code") != "quit-mismatch" {
			t.Errorf("error = %v", e)
		}
	}
	if len(sim.Log()) != 0 || len(*opened) != 0 {
		t.Errorf("the fake Mac was asked %v and opened %v", sim.Log(), *opened)
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestExecuteQuitOwnersEvents(t *testing.T) {
	c, sim, opened := ownerClient(t)
	sess, items := ownerScan(t, c)
	c.send(`{"type":"plan","request_id":"p","session":"` + sess + `","items":[` + idsOf(items) + `],"quit_owners":["` + ownerID + `"]}`)
	var planID string
	for _, e := range c.until("plan_ready") {
		planID = e.str("plan")
		if e.str("type") == "plan_ready" {
			if oq, _ := e["owner_quits"].([]any); len(oq) != 1 {
				t.Fatalf("plan_ready = %v", e)
			}
		}
	}
	c.send(`{"type":"execute","request_id":"x","plan":"` + planID + `","dry_run":false,"removal":"trash","quit_owners":["` + ownerID + `"]}`)
	var order []string
	for _, e := range c.until("run_done") {
		switch e.str("type") {
		case "owner_quit":
			if e.str("state") != "quit" || e.str("bundle_id") != ownerID || e.str("name") != "Tool" || e.str("plan") != planID || e.str("request_id") != "x" {
				t.Errorf("owner_quit = %v", e)
			}
			order = append(order, "owner_quit")
		case "owner_reopen":
			if e.str("state") != "opened" {
				t.Errorf("owner_reopen = %v", e)
			}
			order = append(order, "owner_reopen")
		case "result":
			order = append(order, "result")
		case "run_done":
			order = append(order, "run_done")
		case "error":
			t.Fatalf("error %v", e)
		}
	}
	if len(order) < 4 || order[0] != "owner_quit" || order[len(order)-2] != "owner_reopen" || order[len(order)-1] != "run_done" {
		t.Errorf("order = %v", order)
	}
	for _, o := range order[1 : len(order)-2] {
		if o != "result" {
			t.Errorf("order = %v", order)
		}
	}
	if len(*opened) != 1 || (*opened)[0] != ownerID {
		t.Errorf("opened %v", *opened)
	}
	if got := strings.Join(sim.Log(), ","); !strings.Contains(got, "quit Tool") {
		t.Errorf("the fake Mac was asked: %s", got)
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestExecuteQuitOwnersMismatchRefused(t *testing.T) {
	c, sim, opened := ownerClient(t)
	sess, items := ownerScan(t, c)
	c.send(`{"type":"plan","request_id":"p","session":"` + sess + `","items":[` + idsOf(items) + `],"quit_owners":["` + ownerID + `"]}`)
	var planID string
	for _, e := range c.until("plan_ready") {
		planID = e.str("plan")
	}
	c.send(`{"type":"execute","request_id":"x","plan":"` + planID + `","dry_run":false,"removal":"trash"}`)
	for _, e := range c.until("error") {
		if e.str("type") == "owner_quit" {
			t.Errorf("an owner was quit: %v", e)
		}
	}
	if len(sim.Log()) != 0 || len(*opened) != 0 {
		t.Errorf("the fake Mac was asked %v and opened %v", sim.Log(), *opened)
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestRootPartNeverGetsQuitOwners(t *testing.T) {
	f := relayFake(t, nil)
	var person plan.Request
	inner := f.plan
	f.plan = func(r plan.Request) (*plan.Plan, error) { person = r; return inner(r) }
	c, _ := readyRelay(t, f)
	sess := scanOneRootItem(t, c)
	c.send(`{"type":"plan","request_id":"p","session":"` + sess + `","items":["r1","i1"],"quit_owners":["` + ownerID + `"]}`)
	call := nextCall(t, c, "plan")
	raw, _ := json.Marshal(call)
	if strings.Contains(string(raw), "quit_owners") || strings.Contains(string(raw), ownerID) {
		t.Errorf("the helper's plan call carries quit_owners: %s", raw)
	}
	c.sendRelay(map[string]any{"type": "root_reply", "request_id": "pr", "call": call.str("call"), "reply": json.RawMessage(planReply("h1"))})
	c.until("plan_ready")
	if len(person.QuitOwners) != 1 || person.QuitOwners[0] != ownerID {
		t.Errorf("the person's part got %v", person.QuitOwners)
	}
	c.finish()
}

// N5: an Overview plan with quit_owners and no storage item fails like the plain
// plan, even when startup rows are named.
func TestOverviewPlanQuitOwnersWithoutStorageItemFails(t *testing.T) {
	c, _, _, _, _ := ownerOverviewClient(t)
	c.send(`{"type":"scan","request_id":"s2","overview":true}`)
	var sess, snap string
	for _, e := range c.until("scan_done") {
		if e.str("type") == "scan_done" {
			sess = e.str("session")
			snap = e["overview"].(map[string]any)["startup"].(map[string]any)["snapshot"].(string)
		}
	}
	if sess == "" || snap == "" {
		t.Fatalf("session %q snapshot %q", sess, snap)
	}
	c.send(`{"type":"plan","request_id":"p","scope":"overview","session":"` + sess + `","items":[],"quit_owners":["` + ownerID +
		`"],"startup":{"snapshot":"` + snap + `","rows":["r4","r5"],"count":2}}`)
	c.expectError("p", "bad-request")
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

// R3: the engine says which kind of owner holds an item.
func TestItemBodyOwnerKind(t *testing.T) {
	c, _, _ := ownerClient(t)
	_, items := ownerScan(t, c)
	var n int
	for _, it := range items {
		if it["blocked"] == "owner-running" {
			n++
			if it["owner_kind"] != "app" {
				t.Errorf("owner-running item: %v", it)
			}
			continue
		}
		if _, ok := it["owner_kind"]; ok {
			t.Errorf("owner_kind on an item that is not owner-running: %v", it)
		}
	}
	if n == 0 {
		t.Fatal("no owner-running item")
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}
