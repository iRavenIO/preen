package nethist

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func blockedFlow(pid int, app, remote, by string) Flow {
	f := flow(pid, app, remote, 0)
	f.Blocked, f.BlockedBy = true, by
	return f
}

func TestRequestBlockedFieldsValid(t *testing.T) {
	r := goodReq(1, 1000, "a")
	r.Blocked, r.BlockedBy = true, "malware"
	if err := r.Valid(); err != nil {
		t.Fatalf("good blocked request refused: %v", err)
	}
	r.BlockedBy = ""
	if err := r.Valid(); err != nil {
		t.Fatalf("blocked without a label refused: %v", err)
	}
	for name, by := range map[string]string{
		"too long": strings.Repeat("a", 256),
		"control":  "bad\nlabel",
		"not utf8": "bad\xff",
	} {
		r := goodReq(1, 1000, "a")
		r.Blocked, r.BlockedBy = true, by
		if r.Valid() == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	r = goodReq(1, 1000, "a")
	r.BlockedBy = "malware"
	if r.Valid() == nil {
		t.Error("blocked_by without blocked accepted")
	}
	r.BlockedBy = strings.Repeat("a", 255)
	r.Blocked = true
	if err := r.Valid(); err != nil {
		t.Errorf("255 bytes refused: %v", err)
	}
}

func TestRecorderKeepsBlocked(t *testing.T) {
	clk := newClock(base)
	rec, s, _ := newRec(t, clk)
	b := blockedFlow(1, "a", "93.184.216.34:443", "example.com")
	plain := flow(2, "a", "93.184.216.35:443", 10)
	// A label on a flow that is not blocked is dropped, never stored.
	plain.BlockedBy = "stray"
	rec.Tick([]Flow{b, plain}, true)
	// The marks are taken when the flow is first seen.
	b2 := b
	b2.Blocked, b2.BlockedBy = false, ""
	clk.Add(2 * time.Second)
	rec.Tick([]Flow{b2, plain}, true)
	clk.Add(2 * time.Second)
	rec.Tick(nil, true)
	p, err := s.History("a", "", 10)
	if err != nil || len(p.Requests) != 2 {
		t.Fatalf("%v %+v", err, p)
	}
	for _, r := range p.Requests {
		switch r.IP {
		case "93.184.216.34":
			if !r.Blocked || r.BlockedBy != "example.com" {
				t.Errorf("blocked request %+v", r)
			}
		default:
			if r.Blocked || r.BlockedBy != "" {
				t.Errorf("plain request %+v", r)
			}
		}
	}
}

func TestAppTotalCountsBlocked(t *testing.T) {
	clk := newClock(base)
	rec, s, dir := newRec(t, clk)
	rec.Tick([]Flow{blockedFlow(1, "a", "93.184.216.34:443", "malware"), blockedFlow(2, "a", "93.184.216.36:443", "malware"),
		flow(3, "a", "93.184.216.35:443", 10)}, true)
	clk.Add(2 * time.Second)
	rec.Tick(nil, true)
	l := rec.Live(0)
	if len(l.Apps) != 1 || l.Apps[0].Requests != 3 || l.Apps[0].Blocked != 2 {
		t.Fatalf("apps %+v", l.Apps)
	}
	if err := s.Flush(); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s2 := openStore(t, dir, Options{Now: clk.Now})
	if a := s2.Totals().Apps; len(a) != 1 || a[0].Blocked != 2 {
		t.Fatalf("after reopen %+v", a)
	}
	s2.Close()
	// Totals that say more blocked than requests are refused and rebuilt
	// from the day files.
	b, err := os.ReadFile(filepath.Join(dir, totalsName))
	if err != nil {
		t.Fatal(err)
	}
	bad := strings.Replace(string(b), `"blocked":2`, `"blocked":9`, 1)
	if bad == string(b) {
		t.Fatalf("no blocked count in %s", b)
	}
	if err := os.WriteFile(filepath.Join(dir, totalsName), []byte(bad), 0o600); err != nil {
		t.Fatal(err)
	}
	s3 := openStore(t, dir, Options{Now: clk.Now})
	if a := s3.Totals().Apps; len(a) != 1 || a[0].Blocked != 2 || a[0].Requests != 3 {
		t.Fatalf("after rebuild %+v", a)
	}
}

func TestLiveBlockedNewestFirstAtMost200(t *testing.T) {
	clk := newClock(base)
	rec, _, _ := newRec(t, clk)
	for i := 0; i < MaxBlocked+50; i++ {
		rec.Tick([]Flow{blockedFlow(i+1, "a", fmt.Sprintf("93.184.%d.%d:443", 1+i/200, 1+i%200), "malware")}, true)
		clk.Add(time.Second)
	}
	l := rec.Live(0)
	if len(l.Blocked) != MaxBlocked {
		t.Fatalf("blocked %d", len(l.Blocked))
	}
	for i := 1; i < len(l.Blocked); i++ {
		if l.Blocked[i-1].Seq <= l.Blocked[i].Seq {
			t.Fatalf("not newest first at %d", i)
		}
	}
	if l.Blocked[0].Seq != uint64(MaxBlocked+50) || !l.Blocked[0].Blocked || l.Blocked[0].Ended != 0 {
		t.Fatalf("newest %+v", l.Blocked[0])
	}
	// An ended request shows its end in the list.
	if l.Blocked[1].Ended == 0 {
		t.Fatalf("ended request %+v", l.Blocked[1])
	}
	// No blocked flow: an empty list, not null.
	rec2, _, _ := newRec(t, clk)
	rec2.Tick([]Flow{flow(1, "a", "93.184.216.34:443", 1)}, true)
	b, _ := json.Marshal(rec2.Live(0))
	if !strings.Contains(string(b), `"blocked":[]`) {
		t.Fatalf("%s", b)
	}
}

func TestClearEmptiesBlocked(t *testing.T) {
	clk := newClock(base)
	rec, _, _ := newRec(t, clk)
	rec.Tick([]Flow{blockedFlow(1, "a", "93.184.216.34:443", "malware")}, true)
	if len(rec.Live(0).Blocked) != 1 {
		t.Fatal("not kept")
	}
	if err := rec.Clear(); err != nil {
		t.Fatal(err)
	}
	if l := rec.Live(0); len(l.Blocked) != 0 || l.Blocked == nil {
		t.Fatalf("after clear %+v", l.Blocked)
	}
}

func TestOldRecordReadsNotBlocked(t *testing.T) {
	r := goodReq(1, base, "a")
	b, _ := json.Marshal(r)
	if strings.Contains(string(b), "blocked") {
		t.Fatalf("a plain request writes the new fields: %s", b)
	}
	got, ok := parseLine(b)
	if !ok || got.Blocked || got.BlockedBy != "" {
		t.Fatalf("%+v %v", got, ok)
	}
	// An old totals file, without blocked, reads as before.
	dir := storeDir(t)
	s := openStore(t, dir, Options{Now: newClock(base).Now})
	mustAppend(t, s, r)
	if err := s.Flush(); err != nil {
		t.Fatal(err)
	}
	s.Close()
	tb, _ := os.ReadFile(filepath.Join(dir, totalsName))
	if strings.Contains(string(tb), "blocked") {
		t.Fatalf("totals %s", tb)
	}
	s2 := openStore(t, dir, Options{Now: newClock(base).Now})
	if a := s2.Totals().Apps; len(a) != 1 || a[0].Blocked != 0 || a[0].Requests != 1 {
		t.Fatalf("%+v", a)
	}
}
