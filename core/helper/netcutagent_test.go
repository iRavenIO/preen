//go:build preentest

package helper

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/iRavenIO/preen/core/nethist"
)

// The agent of a cut is named for the time it was in force, also after it
// ended, and only when no other agent had a cut then.
func TestAgentOfACutAtATime(t *testing.T) {
	w := newCutWorld(t)
	c := w.cutter()
	at := func(s int) int64 { return int64(1000 + s) }
	name := func(s int) string { return c.agentAt(at(s)) }
	if name(0) != "" {
		t.Error("a name without a cut")
	}
	label := CutLabel{Agent: "Claude Code", Session: "s1"}
	w.now = time.Unix(at(10), 0)
	c.Cut(cutUID, 300, label, w.named(100))
	if name(10) != "Claude Code" || name(9) != "" {
		t.Errorf("in force: %q %q", name(10), name(9))
	}
	w.now = time.Unix(at(20), 0)
	c.Uncut(cutUID, label)
	if name(15) != "Claude Code" || name(21) != "" {
		t.Errorf("ended: %q %q", name(15), name(21))
	}
	w.now = time.Unix(at(12), 0)
	c.Cut(cutUID, 300, CutLabel{Agent: "Codex", Session: "s2"}, w.named(200))
	if name(15) != "" {
		t.Errorf("two agents, one named: %q", name(15))
	}
	// What is no longer remembered is not guessed.
	for i := range maxEndedCuts + 1 {
		w.now = time.Unix(at(30+i), 0)
		c.Cut(cutUID, 300, label, w.named(100))
		c.Uncut(cutUID, label)
	}
	if name(20) != "" {
		t.Errorf("a forgotten time is named: %q", name(20))
	}
}

func TestCutNameIsMadeSafe(t *testing.T) {
	got := cutName("  a\nb\u202ec\x00" + strings.Repeat("é", 100))
	if utf8.RuneCountInString(got) != nethist.MaxBlockedAgent || !strings.HasPrefix(got, "abcé") {
		t.Errorf("%q", got)
	}
	r := nethist.Request{AppKey: "k", App: "n", IP: "1.1.1.1", Port: 443, Proto: "TCP", Direction: "outgoing", At: 1,
		Blocked: true, BlockedAgent: got}
	if err := r.Valid(); err != nil {
		t.Error(err)
	}
	for name, bad := range map[string]func(*nethist.Request){
		"too long":  func(r *nethist.Request) { r.BlockedAgent = strings.Repeat("a", 65) },
		"control":   func(r *nethist.Request) { r.BlockedAgent = "a\nb" },
		"unblocked": func(r *nethist.Request) { r.Blocked = false },
	} {
		x := r
		bad(&x)
		if x.Valid() == nil {
			t.Errorf("%s is taken", name)
		}
	}
}

// The record of a flow that a cut blocked keeps the name; another block does not.
func TestTakeKeepsTheAgentOfACut(t *testing.T) {
	r := newHistRig(t, nil)
	defer r.h.Close()
	r.h.cutAgent = func(int64) string { return "Codex" }
	r.h.Feed(true)
	rec := FilterRecord{Name: "claude", Address: "1.1.1.1", Port: 443, Proto: "tcp", Blocked: true, By: "cut", Time: r.t.Unix()}
	other := rec
	other.By, other.Address = "answer", "8.8.8.8"
	if err := r.h.Take([]FilterRecord{rec, other}, 0); err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, e := range r.h.rec.Live(0).Events {
		got[e.IP] = e.BlockedAgent
	}
	if len(got) != 2 || got["1.1.1.1"] != "Codex" || got["8.8.8.8"] != "" {
		t.Errorf("%v", got)
	}
}

// A block shortly after the end of a cut is not given to another agent.
func TestBlockAfterTheEndOfACut(t *testing.T) {
	w := newCutWorld(t)
	c := w.cutter()
	a := CutLabel{Agent: "Claude Code", Session: "s1"}
	w.now = time.Unix(1010, 0)
	c.Cut(cutUID, 300, a, w.named(100))
	w.now = time.Unix(1020, 0)
	c.Uncut(cutUID, a)
	c.Cut(cutUID, 300, CutLabel{Agent: "Codex", Session: "s2"}, w.named(200))
	for at, want := range map[int64]string{1021: "", 1022: "", 1023: "Codex"} {
		if got := c.agentAt(at); got != want {
			t.Errorf("%d: %q, want %q", at, got, want)
		}
	}
}
