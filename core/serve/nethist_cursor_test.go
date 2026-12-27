package serve

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/nethist"
	"github.com/iRavenIO/preen/core/netview"
)

const seedApp = "com.example.seed"

// cursorOwnStart makes the engine record on its own: the helper says it does
// not record. It seeds n requests of seedApp into the own store.
func cursorOwnStart(t *testing.T, c *client, s *server, n int) {
	t.Helper()
	notRec := histMod(t, histLive, func(m map[string]any) { m["recording"] = false })
	if _, e := histAsk(t, c, `{"type":"net_live","request_id":"own0","after":0}`, opNetLive, "own0", notRec, ""); e.str("type") != "net_live" {
		t.Fatalf("net_live: %v", e)
	}
	o := s.ownRecorder()
	if o == nil {
		t.Fatal("no own recorder")
	}
	now := time.Now().Unix()
	for i := 0; i < n; i++ {
		r := nethist.Request{Seq: uint64(1000 + i), At: now - int64(i), AppKey: seedApp, App: "Seed", IP: "8.8.8.8", Port: 443,
			Proto: "TCP", Direction: "outgoing"}
		if err := o.store.Append(r); err != nil {
			t.Fatal(err)
		}
	}
	s.setKeys(&netview.Live{Apps: []netview.LiveApp{{Key: seedApp}, {Key: "com.apple.mail"}}})
}

// cursorHelperStart makes the helper record.
func cursorHelperStart(t *testing.T, c *client, s *server, id string) {
	t.Helper()
	if _, e := histAsk(t, c, `{"type":"net_live","request_id":"`+id+`","after":0}`, opNetLive, id, json.RawMessage(histLive), ""); e.str("type") != "net_live" || e["recording"] != true {
		t.Fatalf("helper net_live: %v", e)
	}
	s.setKeys(&netview.Live{Apps: []netview.LiveApp{{Key: seedApp}, {Key: "com.apple.mail"}}})
}

func cursorAsk(t *testing.T, c *client, id, before string) event {
	t.Helper()
	line := `{"type":"net_history","request_id":"` + id + `","app":"` + seedApp + `","limit":1`
	if before != "" {
		line += `,"before":"` + before + `"`
	}
	c.send(line + `}`)
	return histAnswerOf(t, c, id)
}

func TestAHistoryCursorCarriesItsStoresMark(t *testing.T) {
	c, s := histServer(t)
	cursorOwnStart(t, c, s, 3)
	e := cursorAsk(t, c, "a", "")
	next, _ := e["next"].(string)
	if e.str("type") != "net_history" || !strings.HasPrefix(next, "o:") || len(next) > maxHistoryCursor {
		t.Errorf("own page: %v", e)
	}
	cursorHelperStart(t, c, s, "hl")
	page := histMod(t, histPage, func(m map[string]any) { m["next"] = "2026-12-01:12" })
	call, e := histAsk(t, c, `{"type":"net_history","request_id":"b","app":"com.apple.mail","limit":1}`, opNetHistory, "b", page, "")
	if e.str("next") != "h:2026-12-01:12" {
		t.Errorf("helper page: %v", e)
	}
	if _, has := call["before"]; has {
		t.Errorf("first page carries before: %v", call)
	}
	// The helper gets its own cursor back without the mark.
	call, _ = histAsk(t, c, `{"type":"net_history","request_id":"c","app":"com.apple.mail","before":"h:2026-12-01:12","limit":1}`, opNetHistory, "c", page, "")
	if call["before"] != "2026-12-01:12" {
		t.Errorf("the mark reached the helper: %v", call)
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestAnOwnCursorIsNotSentToTheHelperAfterTheSwitch(t *testing.T) {
	c, s := histServer(t)
	cursorOwnStart(t, c, s, 3)
	e := cursorAsk(t, c, "a", "")
	next := e.str("next")
	if !strings.HasPrefix(next, "o:") {
		t.Fatalf("own page: %v", e)
	}
	cursorHelperStart(t, c, s, "hl")
	// An error comes with no call to the helper: histAnswerOf fails on any
	// other event.
	wantCode(t, "own cursor after the switch", cursorAsk(t, c, "b", next), codeNetFailed)
	if m := cursorAsk(t, c, "b2", next).str("message"); m != histFailedText {
		t.Errorf("message = %q", m)
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestAHelperCursorIsNotUsedOnTheOwnStore(t *testing.T) {
	c, s := histServer(t)
	cursorHelperStart(t, c, s, "hl")
	s.setKeys(&netview.Live{Apps: []netview.LiveApp{{Key: seedApp}}})
	page := histMod(t, histPage, func(m map[string]any) { m["next"] = "2026-12-01:12" })
	_, e := histAsk(t, c, `{"type":"net_history","request_id":"a","app":"`+seedApp+`","limit":1}`, opNetHistory, "a", page, "")
	next := e.str("next")
	if next != "h:2026-12-01:12" {
		t.Fatalf("helper page: %v", e)
	}
	cursorOwnStart(t, c, s, 3)
	wantCode(t, "helper cursor on the own store", cursorAsk(t, c, "b", next), codeNetFailed)
	// The first page goes to the own store.
	if e := cursorAsk(t, c, "f", ""); e.str("type") != "net_history" || len(e["requests"].([]any)) != 1 {
		t.Errorf("first page: %v", e)
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestACursorWithoutAMarkIsRefused(t *testing.T) {
	c, s := histServer(t)
	cursorOwnStart(t, c, s, 3)
	for i, b := range []string{"2026-12-01:0", "h:2026-12-01:0", "o:", "x:o:2026-12-01:0", "O:2026-12-01:0"} {
		wantCode(t, "own, before "+b, cursorAsk(t, c, "o"+string(rune('a'+i)), b), codeNetFailed)
	}
	cursorHelperStart(t, c, s, "hl")
	for i, b := range []string{"2026-12-01:0", "o:2026-12-01:0", "h:", "x:h:2026-12-01:0", "H:2026-12-01:0"} {
		wantCode(t, "helper, before "+b, cursorAsk(t, c, "h"+string(rune('a'+i)), b), codeNetFailed)
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestPagingWithinOneStoreIsUnchanged(t *testing.T) {
	c, s := histServer(t)
	cursorOwnStart(t, c, s, 4)
	o := s.ownRecorder()
	var want []uint64
	var rawCur nethist.Cursor
	for {
		p, err := o.store.History(seedApp, rawCur, 1)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range p.Requests {
			want = append(want, r.Seq)
		}
		if p.Next == "" {
			break
		}
		rawCur = p.Next
	}
	if len(want) != 4 {
		t.Fatalf("the store holds %v", want)
	}
	var got []uint64
	before := ""
	for i := 0; i < 20; i++ {
		e := cursorAsk(t, c, "w"+string(rune('a'+i)), before)
		if e.str("type") != "net_history" {
			t.Fatalf("page %d: %v", i, e)
		}
		for _, r := range e["requests"].([]any) {
			got = append(got, uint64(r.(map[string]any)["seq"].(float64)))
		}
		before = e.str("next")
		if before == "" {
			break
		}
		if !strings.HasPrefix(before, "o:") {
			t.Fatalf("next without a mark: %q", before)
		}
	}
	if len(got) != len(want) {
		t.Fatalf("pages gave %v, the store %v", got, want)
	}
	for i := range got {
		if got[i] != want[i] {
			t.Fatalf("pages gave %v, the store %v", got, want)
		}
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

// helperSays answers a net_live with the helper's recording flag.
func helperSays(t *testing.T, c *client, id string, recording bool) event {
	t.Helper()
	m := histMod(t, histLive, func(m map[string]any) { m["recording"] = recording })
	_, e := histAsk(t, c, `{"type":"net_live","request_id":"`+id+`","after":0}`, opNetLive, id, m, "")
	if e.str("type") != "net_live" {
		t.Fatalf("net_live %s: %v", id, e)
	}
	return e
}

func ownRuns(s *server) bool {
	s.histMu.Lock()
	defer s.histMu.Unlock()
	return s.own != nil
}

func TestTheEngineRecordsAgainWhenTheHelperStopsRecording(t *testing.T) {
	c, s := histServer(t)
	helperSays(t, c, "a", true)
	if ownRuns(s) || !s.histHelperAnswered() {
		t.Fatal("the helper records: the engine must not")
	}
	e := helperSays(t, c, "b", false)
	if e.str("epoch") == "0123456789abcdef" || e["recording"] != true {
		t.Errorf("net_live is not the engine's own: %v", e)
	}
	if !ownRuns(s) || s.histHelperAnswered() {
		t.Error("the own recorder did not start")
	}
	// net_history is answered from the own store: no call to the helper.
	for i := 0; ; i++ {
		e = helperSays(t, c, "p"+string(rune('a'+i%26))+string(rune('a'+i/26)), false)
		if apps, _ := e["apps"].([]any); len(apps) == 1 {
			break
		}
		if i > 200 {
			t.Fatal("the own recorder records nothing")
		}
		time.Sleep(10 * time.Millisecond)
	}
	c.send(`{"type":"net_history","request_id":"h","app":"com.example.own","limit":10}`)
	if h := histAnswerOf(t, c, "h"); h.str("type") != "net_history" {
		t.Errorf("own net_history: %v", h)
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestTheSwitchWorksBackAndForthTwice(t *testing.T) {
	c, s := histServer(t)
	for round := 0; round < 2; round++ {
		id := string(rune('a' + round*2))
		if e := helperSays(t, c, id, true); e.str("epoch") != "0123456789abcdef" {
			t.Fatalf("round %d: the helper's answer is not relayed: %v", round, e)
		}
		if ownRuns(s) || !s.histHelperAnswered() {
			t.Fatalf("round %d: the own recorder runs beside the helper", round)
		}
		id = string(rune('b' + round*2))
		if e := helperSays(t, c, id, false); e.str("epoch") == "0123456789abcdef" {
			t.Fatalf("round %d: the engine does not answer: %v", round, e)
		}
		if !ownRuns(s) || s.histHelperAnswered() {
			t.Fatalf("round %d: the own recorder is not running", round)
		}
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestNoOwnRecorderWhileTheHelperRecords(t *testing.T) {
	c, s := histServer(t)
	cursorOwnStart(t, c, s, 1)
	helperSays(t, c, "a", true)
	for i := 0; i < 3; i++ {
		helperSays(t, c, "r"+string(rune('a'+i)), true)
		if ownRuns(s) {
			t.Fatal("the own recorder runs while the helper records")
		}
	}
	call, e := histAsk(t, c, `{"type":"net_history","request_id":"h","app":"com.apple.mail","limit":1}`, opNetHistory, "h", json.RawMessage(histPage), "")
	if call["app"] != "com.apple.mail" || e.str("type") != "net_history" || ownRuns(s) {
		t.Errorf("history call %v answer %v own %v", call, e, ownRuns(s))
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}
