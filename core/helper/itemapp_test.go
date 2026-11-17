//go:build preentest

package helper

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"gitlab.com/koushamad/preen/core/engine"
	"gitlab.com/koushamad/preen/core/fsx"
	"gitlab.com/koushamad/preen/core/plan"
	"gitlab.com/koushamad/preen/core/scanner"
)

// The item message of the applications module carries the fields the relay links
// an app by (part 8, step C5).

var appBirth = time.Date(2026, 11, 17, 8, 6, 57, 532587860, time.UTC)

func appBundleItem() scanner.Item {
	id := fsx.Identity{Dev: 16777231, Ino: 982262937, Type: 0o040000, Birth: appBirth}
	return scanner.Item{ID: "i1", Session: "s1", Path: "/Applications/Zoom.app", RuleID: "apps.system-bundle", Module: "applications",
		Group: "installed-apps", Title: "zoom.us", Risk: "review", SizeOnDisk: 1000, NominalSize: 1000, App: "us.zoom.xos", AppName: "zoom.us",
		Part: "bundle", Match: "bundle", AppPath: "/Applications/Zoom.app", AppIdentity: id, Identity: id,
		Stops: []string{"us.zoom.ZoomDaemon", "us.zoom.agent"}, Signature: "developer-id", SignedBy: "Zoom Video Communications, Inc."}
}

func itemWire(t *testing.T, it scanner.Item) map[string]any {
	t.Helper()
	b, err := json.Marshal(itemOf("q1", it))
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestABundleItemCarriesTheFieldsOfItsApp(t *testing.T) {
	b, _ := json.Marshal(itemOf("q1", appBundleItem()))
	want := `{"id":"q1","type":"item","session":"s1","item":"i1","path":"/Applications/Zoom.app","rule":"apps.system-bundle",` +
		`"module":"applications","group":"installed-apps","title":"zoom.us","risk":"review","size":1000,"nominal_size":1000,` +
		`"app":"us.zoom.xos","app_name":"zoom.us","preselected":false,"app_path":"/Applications/Zoom.app","part":"bundle","match":"bundle",` +
		`"stops":["us.zoom.ZoomDaemon","us.zoom.agent"],"signature":"developer-id","signed_by":"Zoom Video Communications, Inc.",` +
		`"dev":16777231,"ino":982262937,"birth":"2026-11-17T08:06:57.53258786Z"}`
	if string(b) != want {
		t.Errorf("\n got %s\nwant %s", b, want)
	}
	if strings.Contains(strings.ToLower(string(b)), "team") {
		t.Error("a team id on the wire")
	}
}

func TestAPartAndALeftoverCarryTheirOwnFields(t *testing.T) {
	part := scanner.Item{ID: "i2", Path: "/Library/Application Support/us.zoom.xos", RuleID: "apps.system-part.support", Module: "applications",
		Risk: "review", App: "us.zoom.xos", Part: "system", Match: "id", AppPath: "/Applications/Zoom.app",
		AppIdentity: fsx.Identity{Dev: 1, Ino: 2, Birth: appBirth}, Identity: fsx.Identity{Dev: 1, Ino: 9, Birth: appBirth.Add(1)}}
	m := itemWire(t, part)
	if m["app_path"] != "/Applications/Zoom.app" || m["part"] != "system" || m["match"] != "id" || m["dev"] != 1.0 || m["ino"] != 2.0 {
		t.Errorf("part: %v", m)
	}
	if _, ok := m["stops"]; ok || m["signature"] != nil || m["signed_by"] != nil {
		t.Errorf("a part carries stops or a signature: %v", m)
	}
	left := scanner.Item{ID: "i3", Path: "/Library/Application Support/com.gone.app", RuleID: "apps.system-leftover.support", Module: "applications",
		Risk: "never-auto", App: "com.gone.app", Part: "system"}
	m = itemWire(t, left)
	for _, k := range []string{"app_path", "match", "stops", "signature", "signed_by", "dev", "ino", "birth"} {
		if _, ok := m[k]; ok {
			t.Errorf("a leftover carries %s: %v", k, m)
		}
	}
	if m["part"] != "system" || m["app"] != "com.gone.app" {
		t.Errorf("leftover: %v", m)
	}
}

func TestTheLabelsAreBoundedAndValid(t *testing.T) {
	it := appBundleItem()
	it.Stops = nil
	for i := 0; i < 60; i++ {
		it.Stops = append(it.Stops, "com.example.job"+string(rune('a'+i%26))+string(rune('a'+i/26)))
	}
	m := itemWire(t, it)
	if n := len(m["stops"].([]any)); n != MaxItemStops {
		t.Errorf("%d labels, want %d", n, MaxItemStops)
	}
	if m["blocked"] != "unreadable" {
		t.Errorf("an item that lost labels is not blocked: %v", m["blocked"])
	}
	it = appBundleItem()
	it.Stops = []string{"good.job.label", "bad label", "a/b", "", "x\ny"}
	m = itemWire(t, it)
	if got := m["stops"].([]any); len(got) != 1 || got[0] != "good.job.label" || m["blocked"] != "unreadable" || m["blocked_by"] == "" {
		t.Errorf("stops %v blocked %v", m["stops"], m["blocked"])
	}
	// An item blocked already keeps its own reason.
	it.Blocked, it.BlockedBy = "needs-admin", "x"
	if m = itemWire(t, it); m["blocked"] != "needs-admin" {
		t.Errorf("blocked %v", m["blocked"])
	}
	// A valid list is not blocked.
	if m = itemWire(t, appBundleItem()); m["blocked"] != nil {
		t.Errorf("blocked %v", m["blocked"])
	}
}

func TestTheTextFieldsAreClippedAndCleaned(t *testing.T) {
	it := appBundleItem()
	it.AppPath = "/Applications/" + strings.Repeat("x", 3000) + ".app"
	it.SignedBy = "Dev\x00\n\x1b[31mName\xff"
	m := itemWire(t, it)
	if n := len(m["app_path"].(string)); n > MaxFieldBytes {
		t.Errorf("app_path %d bytes", n)
	}
	sb := m["signed_by"].(string)
	if strings.ContainsAny(sb, "\x00\n\x1b") || !strings.Contains(sb, "Name") {
		t.Errorf("signed_by %q", sb)
	}
}

func TestItemsOfOtherModulesCarryNothingNew(t *testing.T) {
	it := appBundleItem()
	it.Module = "cleanup"
	m := itemWire(t, it)
	for _, k := range []string{"app_path", "part", "match", "stops", "signature", "signed_by", "dev", "ino", "birth"} {
		if _, ok := m[k]; ok {
			t.Errorf("an item of another module carries %s", k)
		}
	}
}

func planOf(items ...scanner.Item) *engine.RootPlan {
	rp := &engine.RootPlan{Plan: &plan.Plan{ID: "p1"}, Digest: "d", Expires: time.Date(2026, 11, 17, 9, 0, 0, 0, time.UTC)}
	for _, it := range items {
		rp.Plan.Accepted = append(rp.Plan.Accepted, plan.Accepted{Item: it, Action: plan.ActionTrash})
	}
	rp.Items = len(items)
	return rp
}

func TestAPlanReplyNamesTheAppsOfItsBundles(t *testing.T) {
	part := scanner.Item{ID: "i2", Path: "/Library/Application Support/us.zoom.xos", Module: "applications", Part: "system", App: "us.zoom.xos"}
	b, _ := json.Marshal(planReadyOf("q1", planOf(appBundleItem(), part)))
	want := `{"app":"us.zoom.xos","item":"i1","path":"/Applications/Zoom.app","dev":16777231,"ino":982262937,` +
		`"birth":"2026-11-17T08:06:57.53258786Z","stops":["us.zoom.ZoomDaemon","us.zoom.agent"]}`
	if !strings.Contains(string(b), `"apps":[`+want+`]`) {
		t.Errorf("\n got %s\nwant apps %s", b, want)
	}
	if strings.Contains(strings.ToLower(string(b)), "team") {
		t.Error("a team id on the wire")
	}
}

func TestAPlanReplyWithoutAppsIsUnchanged(t *testing.T) {
	cache := scanner.Item{ID: "c1", Path: "/Library/Caches/x", Module: "cleanup", Title: "x", SizeOnDisk: 5}
	b, _ := json.Marshal(planReadyOf("q1", planOf(cache)))
	want := `{"id":"q1","type":"plan_ready","plan":"p1","items":1,"bytes":0,"digest":"d","expires":"2026-11-17T09:00:00Z",` +
		`"accepted":[{"item":"c1","path":"/Library/Caches/x","title":"x","size":5}],"refused":[],"dry":[]}`
	if string(b) != want {
		t.Errorf("\n got %s\nwant %s", b, want)
	}
	if strings.Contains(string(b), `"apps"`) {
		t.Error("apps on a plan without apps")
	}
}

func TestThePlanReplyLabelsAreBounded(t *testing.T) {
	it := appBundleItem()
	it.Stops = []string{"bad label", "good.job.label"}
	for i := 0; i < 60; i++ {
		it.Stops = append(it.Stops, "com.example.job"+string(rune('a'+i%26))+string(rune('a'+i/26)))
	}
	m := planReadyOf("q1", planOf(it))
	if len(m.Apps) != 1 || len(m.Apps[0].Stops) != MaxItemStops || m.Apps[0].Stops[0] != "good.job.label" {
		t.Errorf("%+v", m.Apps)
	}
}
