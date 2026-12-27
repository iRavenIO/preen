//go:build preentest

package serve

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/maintain"
	"github.com/iRavenIO/preen/core/maintain/maintaintest"
)

func deleteSnaps(c *client, ids ...string) {
	b, _ := json.Marshal(map[string]any{"type": "snapshots_delete", "request_id": "d", "items": ids})
	c.send(string(b))
}

// answer gives the helper's answer to a call. $C in it is the id of the call.
func answer(c *client, call event, rest string) {
	id := call.str("call")
	c.send(`{"type":"root_reply","request_id":"rr","call":"` + id + `",` + strings.ReplaceAll(rest, "$C", id) + `}`)
}

func wantMaint(t *testing.T, c *client, code, message string) {
	t.Helper()
	e := c.next()
	if e.str("type") != "error" || e.str("code") != code || (message != "" && e.str("message") != message) {
		t.Fatalf("want error %s %q, got %v", code, message, e)
	}
}

func TestMaintenanceRelaysTasksAndWordsEveryState(t *testing.T) {
	c, s, f := maintServer(t)
	for _, tc := range []struct{ task, state, reason, message string }{
		{"dns", "done", "", "The DNS cache is flushed."},
		{"dns", "failed", "", "The DNS cache could not be flushed."},
		{"dns", "refused", "", "The DNS cache was not flushed."},
		{"dns", "unknown", "", "Preen does not know whether the DNS cache was flushed."},
		{"spotlight", "done", "", maintain.SpotlightStarted},
		{"spotlight", "failed", "", "Spotlight could not be told to build its index again."},
		{"spotlight", "refused", "", "Spotlight's index was not rebuilt."},
		{"spotlight", "refused", "spotlight-off", spotlightOffMessage},
		{"spotlight", "unknown", "", "Preen does not know whether Spotlight started to build its index again."},
	} {
		runTask(c, "r", tc.task)
		call := nextCall(t, c, "maintenance_run")
		if call.str("task") != tc.task || len(call) != 5 {
			t.Fatalf("%v", call)
		}
		answer(c, call, `"reply":{"id":"$C","type":"maintenance_done","state":"`+tc.state+`","reason":"`+tc.reason+`"}`)
		done := c.until("maintenance_done")
		e := done[len(done)-1]
		if e.str("state") != tc.state || e.str("message") != tc.message || e.str("task") != tc.task {
			t.Errorf("%v: %v", tc, e)
		}
	}
	// The helper writes the lines of the log, and serve runs nothing.
	if len(f.Calls()) != 0 || len(maintLines(t, s.eng.Records())) != 0 {
		t.Fatalf("serve ran %q", f.Calls())
	}
}

// A lost or wrong answer is unknown, never done or gone.
func TestMaintenanceLostAndOldHelper(t *testing.T) {
	for name, reply := range map[string]string{
		"connection lost": `"error":"no-helper","message":""`,
		"no answer":       `"error":"no-answer","message":""`,
		"bad reply":       `"error":"bad-reply","message":""`,
		"not a state":     `"reply":{"id":"$C","type":"maintenance_done","state":"gone"}`,
		"another number":  `"reply":{"id":"$C","type":"snapshots_delete_done","states":["gone","gone"]}`,
	} {
		t.Run(name, func(t *testing.T) {
			c, _, _ := maintServer(t, snapA)
			if name != "another number" {
				runTask(c, "r", "dns")
				answer(c, nextCall(t, c, "maintenance_run"), reply)
				done := c.until("maintenance_done")
				if e := done[len(done)-1]; e.str("state") != maintain.StateUnknown {
					t.Fatalf("%v", e)
				}
			}
			if name == "not a state" {
				return
			}
			_, ids := maintState(t, c)
			deleteSnaps(c, ids[0])
			answer(c, nextCall(t, c, "snapshots_delete"), reply)
			done := c.until("snapshots_delete_done")
			row := done[len(done)-1]["results"].([]any)[0].(map[string]any)
			if row["state"] != maintain.StateUnknown || row["date"] != snapA || row["message"] != snapshotMessage(maintain.StateUnknown) {
				t.Fatalf("%v", row)
			}
		})
	}
	c, _, _ := maintServer(t, snapA)
	old := `"error":"bad-request","message":"unknown op"`
	runTask(c, "r", "spotlight")
	answer(c, nextCall(t, c, "maintenance_run"), old)
	wantMaint(t, c, codeMaintenanceFailed, maintenanceOldHelper)
	_, ids := maintState(t, c)
	deleteSnaps(c, ids[0])
	answer(c, nextCall(t, c, "snapshots_delete"), old)
	wantMaint(t, c, codeMaintenanceFailed, snapshotsOldHelper)
}

func TestSnapshotsDeleteNeedsAHelperOneTaskAndAFreshList(t *testing.T) {
	c, _, f := maintServer(t, snapA, snapB)
	_, ids := maintState(t, c)
	c.send(`{"type":"helper_state","request_id":"hs","state":"none","build":""}`)
	c.next()
	deleteSnaps(c, ids...)
	wantMaint(t, c, rcNoHelper, "")
	runTask(c, "r", "dns")
	wantMaint(t, c, rcNoHelper, "")
	c.send(`{"type":"helper_state","request_id":"hs","state":"ready","build":"1"}`)
	c.next()

	// A second task while one runs, and the ids stay usable.
	runTask(c, "r", "dns")
	first := nextCall(t, c, "maintenance_run")
	deleteSnaps(c, ids...)
	wantMaint(t, c, codeBusy, maintenanceBusy)
	runTask(c, "two", "spotlight")
	wantMaint(t, c, codeBusy, maintenanceBusy)
	answer(c, first, `"reply":{"id":"$C","type":"maintenance_done","state":"done"}`)
	c.until("maintenance_done")

	deleteSnaps(c, ids[1], ids[0])
	call := nextCall(t, c, "snapshots_delete")
	if !slices.Equal(call["dates"].([]any), []any{snapB, snapA}) || len(call) != 5 {
		t.Fatalf("%v", call)
	}
	answer(c, call, `"reply":{"id":"$C","type":"snapshots_delete_done","states":["not_listed","still_there"]}`)
	done := c.until("snapshots_delete_done")
	rows := done[len(done)-1]["results"].([]any)
	if rows[0].(map[string]any)["message"] != "It was not in the list any more." || rows[1].(map[string]any)["id"] != ids[0] {
		t.Fatalf("%v", rows)
	}
	deleteSnaps(c, ids[0])
	wantMaint(t, c, codeUnknownLocalSnapshot, "")
	for _, call := range f.Calls() {
		if call != "mdutil|-s|/|" && call != "tmutil|listlocalsnapshotdates|/|" {
			t.Fatalf("serve ran %q", call)
		}
	}
}

// The golden stream of a state, both tasks and a deletion relayed to the helper.
func TestMaintenanceRelayStream(t *testing.T) {
	maintaintest.New(t, snapA, snapB)
	checkRelay(t, "maintenance", &fakeEngine{store: openStore(t)}, nil)
}

// A busy helper ran nothing: the person is told so and the ids stay usable.
// What the helper says of itself is not shown.
func TestMaintenanceBusyAndRefusingHelper(t *testing.T) {
	c, _, _ := maintServer(t, snapA)
	busy := `"error":"busy","message":"another scan or run is going on"`
	runTask(c, "r", "dns")
	answer(c, nextCall(t, c, "maintenance_run"), busy)
	wantMaint(t, c, codeBusy, taskHelperBusy)
	_, ids := maintState(t, c)
	deleteSnaps(c, ids[0])
	answer(c, nextCall(t, c, "snapshots_delete"), busy)
	wantMaint(t, c, codeBusy, snapshotsHelperBusy)
	deleteSnaps(c, ids[0])
	inner := `"error":"failed","message":"maintain: the list of snapshots is not the expected one"`
	answer(c, nextCall(t, c, "snapshots_delete"), inner)
	wantMaint(t, c, codeMaintenanceFailed, snapshotsRefused)
	runTask(c, "r", "dns")
	answer(c, nextCall(t, c, "maintenance_run"), inner)
	wantMaint(t, c, codeMaintenanceFailed, taskRefused)
}

// After a cancel the answer may take as long as the step that runs, far longer
// than a short call, and it still comes back.
func TestCancelOfADeletionKeepsItsAnswer(t *testing.T) {
	c, s, _ := maintServer(t, snapA, snapB)
	s.relay.shortWait = time.Millisecond
	_, ids := maintState(t, c)
	deleteSnaps(c, ids...)
	call := nextCall(t, c, "snapshots_delete")
	c.send(`{"type":"cancel","request_id":"x","target":"d"}`)
	cancel := nextCall(t, c, "cancel")
	if cancel.str("request") != call.str("call") {
		t.Fatalf("%v", cancel)
	}
	// The cancel call has the short limit; its end is the moment the deletion
	// would have been given up with it, so the answer waits for that.
	for open := true; open; time.Sleep(time.Millisecond) {
		s.relay.mu.Lock()
		_, open = s.relay.calls[cancel.str("call")]
		s.relay.mu.Unlock()
	}
	answer(c, call, `"reply":{"id":"$C","type":"snapshots_delete_done","states":["gone","still_there"]}`)
	done := c.until("snapshots_delete_done")
	rows := done[len(done)-1]["results"].([]any)
	if rows[0].(map[string]any)["state"] != "gone" || rows[1].(map[string]any)["state"] != "still_there" {
		t.Fatalf("%v", rows)
	}
}

// A helper that is busy or refuses ran nothing: the ids of the networks stay
// usable and nothing of what it says is shown.
func TestWifiForgetBusyAndRefusingHelper(t *testing.T) {
	c, _, _ := wifiServer(t, "SecretPlace")
	_, ids := wifiList(t, c)
	for _, tc := range []struct{ reply, code, message string }{
		{`"error":"busy","message":"another scan or run is going on"`, codeBusy, wifiHelperBusy},
		{`"error":"failed","message":"wifi: inner words"`, codeWifiRefused, wifiRefused},
		{`"error":"not-admin","message":"inner words"`, codeWifiRefused, wifiRefused},
	} {
		forget(c, ids[0])
		answer(c, nextCall(t, c, "wifi_forget"), tc.reply)
		wantMaint(t, c, tc.code, tc.message)
	}
	forget(c, ids[0])
	nextCall(t, c, "wifi_forget")
}
