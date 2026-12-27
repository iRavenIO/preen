//go:build preentest

package serve_test

import (
	"encoding/json"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/firewall"
	"github.com/iRavenIO/preen/core/helper"
	"github.com/iRavenIO/preen/core/root"
)

// A person who is no administrator is asked, through the real engine and the
// real helper, and answers. The filter is played on the helper's own side.
func TestRelayQuestionsOfAPersonWhoIsNoAdministrator(t *testing.T) {
	uid := uint32(os.Getuid())
	hub, err := helper.NewFilterHub(helper.FilterConfig{Team: "ABCDE12345", Log: func(string) {},
		Console: func() (uint32, bool) { return uid, true }})
	if err != nil {
		t.Fatal(err)
	}
	a := newE2E(t, func(c *helper.Config) { c.Filter = hub })
	t.Cleanup(root.SetAdminForTest(func(uint32) (bool, error) { return false, nil }))

	hub.Update(firewall.State{Version: 1, Enabled: true, Strict: true})
	filter, err := hub.Connect(helper.Peer{UID: 0, Trusted: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(filter.Close)
	var mu sync.Mutex
	var got []string
	say := func(raw string) {
		t.Helper()
		if r := filter.Handle([]byte(raw), func(m []byte) {
			mu.Lock()
			defer mu.Unlock()
			got = append(got, string(m))
		}); r != nil {
			t.Fatalf("%s: %s", raw, r)
		}
	}
	say(`{"op":"filter_hello","protocol":1,"build":"200"}`)
	say(`{"op":"filter_state","state":"on","rules":0}`)

	a.send(map[string]any{"type": "helper_state", "request_id": "hs2", "state": "questions", "build": ""})
	a.until("helper_state")
	asks := func() e2eEvent {
		a.send(map[string]any{"type": "fw_asks", "request_id": "q"})
		return last(a.until("fw_asks"))
	}
	if e := asks(); e["strict"] != true {
		t.Fatalf("the helper was not asked: %v", e)
	}
	say(`{"op":"filter_ask","question":1,"name":"App","bundle_id":"com.example.app","team":"ABCDE12345","host":"example.com","address":"192.0.2.1","port":443,"direction":"out","can_always":true}`)
	list, _ := asks()["asks"].([]any)
	if len(list) != 1 {
		t.Fatalf("questions %v", list)
	}
	id := list[0].(map[string]any)["id"].(float64)
	a.send(map[string]any{"type": "fw_answer", "request_id": "a", "question": json.Number(fmt.Sprintf("%.0f", id)), "answer": "allow"})
	if e := last(a.until("fw_answered")); e.str("type") != "fw_answered" {
		t.Fatalf("%v", e)
	}
	answered := func() bool {
		mu.Lock()
		defer mu.Unlock()
		for _, m := range got {
			var v map[string]any
			if json.Unmarshal([]byte(m), &v) == nil && v["type"] == "filter_answer" && v["answer"] == "allow" && v["question"] == float64(1) {
				return true
			}
		}
		return false
	}
	for end := time.Now().Add(10 * time.Second); !answered(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			mu.Lock()
			t.Fatalf("the filter got no answer: %v", got)
		}
	}
	// The rules are not this person's to read.
	a.send(map[string]any{"type": "fw_list", "request_id": "l"})
	if e := last(a.until("fw_state")); e.str("type") != "error" {
		t.Errorf("%v", e)
	}
	a.callMu.Lock()
	defer a.callMu.Unlock()
	for _, c := range a.calls {
		if op := c.str("op"); op != "fw_asks" && op != "fw_answer" {
			t.Errorf("the helper was asked for %s", op)
		}
	}
}
