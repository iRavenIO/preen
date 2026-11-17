//go:build preentest

package serve

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"gitlab.com/koushamad/preen/core/startup"
)

// A broken startup row of an app that is gone is also a root leftover of the
// applications scan. When the person chose the leftover, the Overview's plan takes
// the file from the root plan and leaves the startup row out, so one file is never
// named twice.
func TestRelayOverviewLeftoverTakesTheStartupRow(t *testing.T) { overviewLeftover(t, false) }

// When the root plan refuses the leftover, the startup row is not dropped: the
// person's part plans it as it was.
func TestRelayOverviewRefusedLeftoverKeepsTheStartupRow(t *testing.T) { overviewLeftover(t, true) }

func overviewLeftover(t *testing.T, refused bool) {
	gate := make(chan struct{})
	f := newFakeOverview(t, gate)
	f.mods = []string{"cleanup", "applications"}
	f.cat = nil // the built-in catalogue has the tied entries of the applications module
	f.known = map[string]bool{}
	t.Cleanup(SetFindStartupForTest(func(id string) (*startup.Snapshot, bool) {
		return &startup.Snapshot{ID: id, Rows: []startup.Row{
			{ID: "r1", Plist: "/Library/LaunchDaemons/com.old.app.helper.plist"}, {ID: "r2", Plist: "/Library/LaunchDaemons/com.other.plist"}}}, true
	}))
	s := testServer(f.fakeEngine)
	s.eng = f
	s.now = func() time.Time { return relayT0 }
	c := start(t, s)
	c.hello()
	c.send(`{"type":"helper_state","request_id":"hs","state":"ready","build":"1"}`)
	c.next()
	c.send(`{"type":"scan","request_id":"o","overview":true}`)
	call := nextCall(t, c, "scan").str("call")
	leftover := `{"type":"item","session":"R1","item":"hl1","path":"/Library/LaunchDaemons/com.old.app.helper.plist","rule":"apps.leftover","module":"applications","group":"leftovers","title":"Leftovers","risk":"never-auto","size":10,"nominal_size":10,"app":"com.old.app","app_name":"com.old.app","part":"system","match":"id","preselected":false}`
	c.sendRelay(map[string]any{"type": "root_event", "request_id": "e", "call": call, "event": json.RawMessage(leftover)})
	c.sendRelay(map[string]any{"type": "root_reply", "request_id": "r", "call": call, "reply": json.RawMessage(`{"type":"scan_done","session":"R1","items":1,"bytes":10,"notes":[]}`)})
	close(gate)
	var sess, leftoverID string
	for _, e := range c.until("scan_done") {
		switch e.str("type") {
		case "scan_done":
			sess = e.str("session")
		case "item":
			if it := e["item"].(map[string]any); it["by"] == "administrator" {
				leftoverID = it["id"].(string)
			}
		}
	}
	if leftoverID == "" {
		t.Fatal("the root leftover was not shown in the Overview")
	}
	c.send(`{"type":"plan","request_id":"p","scope":"overview","session":"` + sess + `","items":["` + leftoverID + `"],"startup":{"snapshot":"S","rows":["r1","r2"],"count":2}}`)
	pc := nextCall(t, c, "plan")
	if items := pc["items"].([]any); len(items) != 1 || items[0] != "hl1" {
		t.Errorf("the helper was sent %v", items)
	}
	reply := `{"type":"plan_ready","plan":"Q1","items":1,"bytes":10,"digest":"` + strings.Repeat("ab", 32) + `","expires":"2026-11-17T09:10:00Z",` +
		`"accepted":[{"item":"hl1","path":"/Library/LaunchDaemons/com.old.app.helper.plist","title":"x","size":10}],"refused":[],` +
		`"dry":[{"item":"hl1","path":"/Library/LaunchDaemons/com.old.app.helper.plist","state":"trashed","bytes":10,"dry_run":true}]}`
	if refused {
		reply = `{"type":"plan_ready","plan":"Q1","items":0,"bytes":0,"digest":"` + strings.Repeat("ab", 32) + `","expires":"2026-11-17T09:10:00Z",` +
			`"accepted":[],"refused":[{"item":"hl1","path":"/Library/LaunchDaemons/com.old.app.helper.plist","reason":"ignored","detail":"on the list"}],"dry":[]}`
	}
	c.sendRelay(map[string]any{"type": "root_reply", "request_id": "pr", "call": pc.str("call"), "reply": json.RawMessage(reply)})
	evs := c.until("plan_ready")
	ready := evs[len(evs)-1]
	rej, _ := ready["startup"].(map[string]any)["rejected"].([]any)
	if refused {
		if len(rej) != 0 {
			t.Errorf("startup rejected %v although the root plan refused the file", rej)
		}
		if st := f.planned.Startup; st == nil || len(st.Rows) != 2 || st.Count != 2 {
			t.Errorf("the Overview's plan was made for %+v", f.planned.Startup)
		}
		c.finish()
		return
	}
	if len(rej) != 1 || rej[0].(map[string]any)["row"] != "r1" || rej[0].(map[string]any)["reason"] != "in-root-plan" {
		t.Errorf("startup rejected %v", rej)
	}
	if st := f.planned.Startup; st == nil || len(st.Rows) != 1 || st.Rows[0] != "r2" || st.Count != 1 {
		t.Errorf("the Overview's plan was made for %+v", f.planned.Startup)
	}
	c.finish()
}
