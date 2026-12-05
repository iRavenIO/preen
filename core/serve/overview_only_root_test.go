package serve

import (
	"encoding/json"
	"testing"
	"time"

	"gitlab.com/koushamad/preen/core/engine"
)

// onlyFake is the fake Overview with the check of a scan of some parts, which
// lets every request through.
type onlyFake struct{ *fakeOverview }

func (onlyFake) CheckOverviewOnly(engine.OverviewOptions) error { return nil }

// A scan of some parts still asks the helper for the root part of every
// Overview module that is not skipped, carried ones included; without the
// helper, the needs-helper groups of the carried modules still reach scan_done.
func TestScanOverviewOnlyKeepsRootPartOfCarriedSteps(t *testing.T) {
	scan := `{"type":"scan","request_id":"o","overview":true,"only":["developer"],"base":"B"}`
	t.Run("helper ready", func(t *testing.T) {
		f := newFakeOverview(t, nil)
		f.mods = []string{"cleanup", "developer"}
		s := testServer(f.fakeEngine)
		s.eng = onlyFake{f}
		s.now = func() time.Time { return relayT0 }
		c := start(t, s)
		c.hello()
		c.send(`{"type":"helper_state","request_id":"hs","state":"ready","build":"1"}`)
		c.next()
		c.send(scan)
		call := nextCall(t, c, "scan")
		mods, _ := call["modules"].([]any)
		if len(mods) != 1 || mods[0] != "cleanup" {
			t.Errorf("the helper was asked for %v, want the carried cleanup", mods)
		}
		c.sendRelay(map[string]any{"type": "root_event", "request_id": "e", "call": call.str("call"), "event": json.RawMessage(hItem1)})
		c.sendRelay(map[string]any{"type": "root_reply", "request_id": "r", "call": call.str("call"),
			"reply": json.RawMessage(`{"type":"scan_done","session":"R1","items":1,"bytes":1,"notes":[]}`)})
		root := 0
		for _, e := range c.until("scan_done") {
			if e.str("type") == "item" && e["item"].(map[string]any)["by"] == "administrator" {
				root++
			}
		}
		if root != 1 {
			t.Errorf("%d root items shown, want 1", root)
		}
		c.finish()
	})
	t.Run("helper absent", func(t *testing.T) {
		f := newFakeOverview(t, nil)
		f.mods = []string{"cleanup", "developer"}
		s := testServer(f.fakeEngine)
		s.eng = onlyFake{f}
		c := start(t, s)
		c.hello()
		c.send(`{"type":"helper_state","request_id":"hs","state":"none","build":""}`)
		c.next()
		c.send(scan)
		evs := c.until("scan_done")
		groups, _ := evs[len(evs)-1]["groups"].([]any)
		needs := 0
		for _, g := range groups {
			if g.(map[string]any)["state"] == "needs-helper" {
				needs++
			}
		}
		if needs == 0 {
			t.Errorf("no needs-helper group for the carried cleanup: %v", groups)
		}
		c.finish()
	})
}

// Root item ids run on across scans: the second scan never reuses an id of the
// first, so a row a window kept from an earlier scan cannot name another path.
func TestRootItemIDsNeverRepeatAcrossScans(t *testing.T) {
	c, _ := readyRelay(t, relayFake(t, nil))
	idsOf := func(req string) map[string]bool {
		c.send(`{"type":"scan","request_id":"` + req + `","modules":["cleanup"]}`)
		call := nextCall(t, c, "scan").str("call")
		c.sendRelay(map[string]any{"type": "root_event", "request_id": "e" + req, "call": call, "event": json.RawMessage(hItem1)})
		c.sendRelay(map[string]any{"type": "root_reply", "request_id": "r" + req, "call": call,
			"reply": json.RawMessage(`{"type":"scan_done","session":"R1","items":1,"bytes":1,"notes":[]}`)})
		out := map[string]bool{}
		for _, e := range c.until("scan_done") {
			if it, _ := e["item"].(map[string]any); e.str("type") == "item" && it["by"] == "administrator" {
				out[it["id"].(string)] = true
			}
		}
		return out
	}
	first, second := idsOf("a"), idsOf("b")
	if len(first) == 0 || len(second) == 0 {
		t.Fatalf("no root items: %v %v", first, second)
	}
	for id := range second {
		if first[id] {
			t.Errorf("id %s names an item of both scans", id)
		}
	}
	c.finish()
}
