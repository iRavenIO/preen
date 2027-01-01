//go:build preentest

package serve

import (
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/engine"
)

// dupScan is one scan of a home with three copies of one file and a file that is not a copy.
type dupScan struct {
	session, group string
	copies         []string // item ids, the suggested copy first
	other          string   // the item id of the file that is not a copy
	progress       []event
}

// dupClient starts an engine on a made-up home. Its clock moves by step with each look: with a second no progress
// message is held back for coming too soon, with 0 every one is that can be.
func dupClient(t *testing.T, step time.Duration) *client {
	t.Helper()
	home := fakeHome(t)
	dupFiles(t, home)
	t.Cleanup(engine.SetFreeForTest(func() (int64, error) { return 1000, nil }))
	eng, err := engine.New(engine.Options{RecordsDir: filepath.Join(home, "records")})
	if err != nil {
		t.Fatal(err)
	}
	s := newServer(eng, "test", nil, nil)
	var ticks atomic.Int64
	begin := time.Now()
	s.now = func() time.Time { return begin.Add(time.Duration(ticks.Add(1)) * step) }
	c := start(t, s)
	c.hello()
	return c
}

func (c *client) dupScan(id string) dupScan {
	c.t.Helper()
	c.send(`{"type":"scan","request_id":"` + id + `","modules":["files"],"min_size":10000000,"duplicates":true}`)
	var d dupScan
	for _, e := range c.until("scan_done") {
		switch e.str("type") {
		case "progress":
			if e.str("stage") == "duplicates" {
				d.progress = append(d.progress, e)
			}
		case "item":
			it, _ := e["item"].(map[string]any)
			item, _ := it["id"].(string)
			g, _ := it["dup_group"].(string)
			keep, _ := it["dup_keep"].(bool)
			switch {
			case g == "":
				d.other = item
			case keep:
				d.group, d.copies = g, append([]string{item}, d.copies...)
			default:
				d.group, d.copies = g, append(d.copies, item)
			}
		case "scan_done":
			d.session = e.str("session")
		}
	}
	if d.session == "" || d.group == "" || len(d.copies) != 3 || d.other == "" {
		c.t.Fatalf("the scan gave %+v", d)
	}
	return d
}

// planned sends a plan request and returns the ids of the planned items and the ids of the refused ones by reason.
func (c *client) planned(id string, d dupScan, more map[string]any) (accepted []string, refused map[string][]string) {
	c.t.Helper()
	req := map[string]any{"type": "plan", "request_id": id, "session": d.session, "dup_group": d.group}
	for k, v := range more {
		req[k] = v
	}
	c.sendJSON(req)
	e := c.next()
	if e.str("type") != "plan_ready" {
		c.t.Fatalf("%s: %v", id, e)
	}
	refused = map[string][]string{}
	for _, list := range []string{"accepted", "rejected"} {
		rows, _ := e[list].([]any)
		for _, r := range rows {
			row, _ := r.(map[string]any)
			item, _ := row["item"].(string)
			if list == "accepted" {
				accepted = append(accepted, item)
			} else {
				reason, _ := row["reason"].(string)
				refused[reason] = append(refused[reason], item)
			}
		}
	}
	return accepted, refused
}

func sameIDs(a, b []string) bool {
	a, b = slices.Clone(a), slices.Clone(b)
	slices.Sort(a)
	slices.Sort(b)
	return slices.Equal(a, b)
}

func TestDupProgressOnlyGoesForward(t *testing.T) {
	c := dupClient(t, time.Second)
	d := c.dupScan("s")
	if len(d.progress) < 3 {
		t.Fatalf("%d progress messages of the stage duplicates", len(d.progress))
	}
	read, left := -1.0, -1.0
	for i, e := range d.progress {
		r, ok1 := e["read_bytes"].(float64)
		l, ok2 := e["read_left"].(float64)
		if !ok1 || !ok2 || e.str("request_id") != "s" {
			t.Fatalf("message %d: %v", i, e)
		}
		if r < read || l < 0 || i > 0 && l > left {
			t.Errorf("message %d: read %v after %v, left %v after %v", i, r, read, l, left)
		}
		read, left = r, l
	}
	if first, _ := d.progress[0]["read_left"].(float64); first == 0 || read == 0 || left != 0 {
		t.Errorf("left %v at first; at the end read %v, left %v", first, read, left)
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

// However fast the scan is, its last message is not held back.
func TestTheLastDupProgressIsAlwaysSent(t *testing.T) {
	c := dupClient(t, 0)
	d := c.dupScan("s")
	if n := len(d.progress); n < 2 || n > 3 {
		t.Errorf("%d messages in one moment", n)
	}
	if left, ok := d.progress[len(d.progress)-1]["read_left"].(float64); !ok || left != 0 {
		t.Errorf("the last message: %v", d.progress[len(d.progress)-1])
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestAGroupOfAnotherSessionIsNotPlanned(t *testing.T) {
	c := dupClient(t, time.Second)
	first, second := c.dupScan("s1"), c.dupScan("s2")
	if first.group == second.group || first.session == second.session {
		t.Fatalf("two scans share an id: %+v, %+v", first, second)
	}
	for id, keep := range map[string]string{"own copy": second.copies[0], "copy of the other session": first.copies[0]} {
		c.sendJSON(map[string]any{"type": "plan", "request_id": id, "session": second.session, "dup_group": first.group, "keep": keep})
		if e := c.expectError(id, "bad-request"); e.str("message") != "dup_group names no group of copies in this session" {
			t.Errorf("%s: %q", id, e.str("message"))
		}
	}
	// No plan follows the error.
	c.noMore()
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

// Items next to dup_group are planned with the other copies. They never take the copy that stays.
func TestItemsNextToAGroup(t *testing.T) {
	c := dupClient(t, time.Second)
	d := c.dupScan("s")
	keep, others := d.copies[0], d.copies[1:]

	accepted, refused := c.planned("more", d, map[string]any{"keep": keep, "items": []string{d.other}})
	if !sameIDs(accepted, append([]string{d.other}, others...)) || len(refused) != 0 {
		t.Errorf("another item: planned %v, refused %v", accepted, refused)
	}
	accepted, refused = c.planned("twice", d, map[string]any{"keep": keep, "items": others[:1]})
	if !sameIDs(accepted, others) || len(refused) != 0 {
		t.Errorf("a copy named twice: planned %v, refused %v", accepted, refused)
	}
	accepted, refused = c.planned("all", d, map[string]any{"keep": keep, "items": []string{keep}})
	if len(accepted) != 0 || !sameIDs(refused["last-copy"], d.copies) {
		t.Errorf("the copy that stays as an item: planned %v, refused %v", accepted, refused)
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}
