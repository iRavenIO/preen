package store

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/agentlog"
)

func bigState(files int) *state {
	at := time.Date(2026, 12, 27, 1, 0, 0, 0, time.UTC)
	st := &state{Version: version, LastRun: at, Gaps: []Gap{{at, at.Add(time.Hour)}},
		Agents: map[string]*AgentState{"claude": {Error: "x", At: at, Newest: &Action{}}},
		Files:  map[string]map[string]*fileState{"claude": {}}}
	for i := range files {
		c := agentlog.Cursor{Ino: uint64(i), Closed: []string{"a", "b"}, Total: []int64{1, 2},
			Open: []agentlog.OpenCall{{Action: agentlog.Action{ID: "i", Start: at, Created: []string{"/p"}}}}}
		for k := range 100 {
			c.Seen = append(c.Seen, agentlog.Given{Key: uint64(k), At: int64(i)})
		}
		st.Files["claude"][fmt.Sprint(i)] = &fileState{Cursor: c, Size: 9, Mod: at}
	}
	return st
}

func TestCloneIsWrittenAlikeAndSharesNothing(t *testing.T) {
	st := bigState(3)
	c := st.clone()
	a, _ := json.Marshal(st)
	b, _ := json.Marshal(c)
	if string(a) != string(b) || !st.sameAs(c) {
		t.Fatalf("the copy differs:\n%s\n%s", a, b)
	}
	changes := map[string]func(){
		"an open call":   func() { c.Files["claude"]["1"].Cursor.Open[0].Action.Tool = "Bash" },
		"what it made":   func() { c.Files["claude"]["1"].Cursor.Open[0].Action.Created[0] = "/q" },
		"a given part":   func() { c.Files["claude"]["1"].Cursor.Seen[5].Key = 999 },
		"a closed call":  func() { c.Files["claude"]["1"].Cursor.Closed[0] = "z" },
		"a new file":     func() { c.Files["claude"]["new"] = &fileState{} },
		"a file gone":    func() { delete(c.Files["claude"], "2") },
		"an error":       func() { c.Agents["claude"].Error = "y" },
		"a gap":          func() { c.Gaps[0].To = time.Time{} },
		"the newest one": func() { c.Agents["claude"].Newest.ID = "n" },
	}
	for name, change := range changes {
		c = st.clone()
		change()
		if st.sameAs(c) {
			t.Errorf("%s: the change is not seen", name)
		}
		if again, _ := json.Marshal(st); string(again) != string(a) {
			t.Fatalf("%s: the change reached the first state", name)
		}
	}
}

func TestAMissingListIsAnEmptyOne(t *testing.T) {
	st := bigState(1)
	c := st.clone()
	st.Files["claude"]["0"].Cursor.Counted = nil
	c.Files["claude"]["0"].Cursor.Counted = []agentlog.Counted{}
	// The same moment, read from the file in another place.
	c.UsageSince, st.UsageSince = st.LastRun.In(time.FixedZone("x", 3600)), st.LastRun
	if !st.sameAs(c) {
		t.Fatal("the two are written alike")
	}
}

func BenchmarkStateTick(b *testing.B) {
	st := bigState(1500)
	for b.Loop() {
		c := st.clone()
		was := c.clone().quiet()
		if !c.quiet().sameAs(was) {
			b.Fatal("changed")
		}
	}
}
