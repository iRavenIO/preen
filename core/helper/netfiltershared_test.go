//go:build preentest

package helper

import (
	"bytes"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/firewall"
)

// The files testdata/filter_*.jsonl tie both sides of the wire: this test makes
// the helper's file and reads the filter's, and FilterWireTests of the app does
// the reverse.

func sharedRules() []firewall.Rule {
	app := appRule(1, firewall.KindApp, "")
	noTeam := appRule(2, firewall.KindApp, "")
	noTeam.Action, noTeam.App = firewall.Allow, &firewall.App{BundleID: "com.example.other", Name: "Other"}
	port := appRule(3, firewall.KindPort, "udp 1900-1910")
	port.Direction = firewall.In
	one := appRule(4, firewall.KindPort, "tcp 25")
	one.Direction = firewall.Out
	return []firewall.Rule{app, noTeam, port, one, appRule(5, firewall.KindIP, "192.0.2.1"), appRule(6, firewall.KindIP, "2001:DB8::1"),
		appRule(7, firewall.KindRange, "198.51.100.0/24"), appRule(8, firewall.KindRange, "2001:db8::/32")}
}

func TestFilterSharedHelperMessages(t *testing.T) {
	h := newFilterHub(t, func(c *FilterConfig) {
		c.Console = func() (uint32, bool) { return screenUID, true }
		// No time passes: the presence does not end while the lines are made.
		c.After = func(time.Duration, func()) {}
	})
	h.Update(stateOf(true, sharedRules()...))
	p := connectFilter(t, h)
	p.say(t, filterHelloRaw)
	waitFor(t, "hello and rules", func() bool { return p.line.count() == 2 })
	p.say(t, `{"op":"filter_records","batch":9,"records":[],"dropped":0}`)
	waitFor(t, "records_ok", func() bool { return p.line.count() == 3 })
	p.say(t, `{"op":"filter_ask_end"}`)
	waitFor(t, "error", func() bool { return p.line.count() == 4 })
	// Strict mode: its table, then somebody is there, then an answer.
	strict := stateOf(true)
	strict.Strict = true
	h.Update(strict)
	waitFor(t, "strict rules", func() bool { return p.line.count() == 5 })
	h.Asks(screenUID)
	waitFor(t, "present", func() bool { return p.line.count() == 6 })
	p.say(t, askRaw(3))
	_, asks := h.Asks(screenUID)
	if len(asks) != 1 || h.Answer(screenUID, asks[0].ID, "allow") != "" {
		t.Fatalf("%+v", asks)
	}
	waitFor(t, "answer", func() bool { return p.line.count() == 7 })
	// A question that is not kept: the error names it.
	p.say(t, askRaw(4))
	p.say(t, askRaw(4))
	waitFor(t, "refusal", func() bool { return p.line.count() == 8 })
	// The cuts, last so that the lines before keep their places.
	w := newCutWorld(t)
	c, err := NewCutter(CutterConfig{System: w.system(), Filter: h, After: func(time.Duration, func()) {}})
	if err != nil {
		t.Fatal(err)
	}
	p.say(t, `{"op":"cuts_ready"}`)
	waitFor(t, "empty cuts", func() bool { return p.line.count() == 9 })
	p.say(t, `{"op":"filter_state","state":"on","rules":0}`)
	if _, _, code := c.Cut(cutUID, 301, label, w.named(100)); code != "" {
		t.Fatal(code)
	}
	waitFor(t, "cuts", func() bool { return p.line.count() == 10 })
	p.say(t, `{"op":"cut_check","id":1,"pid":100,"version":1}`)
	waitFor(t, "cut_answer", func() bool { return p.line.count() == 11 })
	p.line.mu.Lock()
	defer p.line.mu.Unlock()
	got := append(bytes.Join(p.line.msgs, []byte{'\n'}), '\n')
	want, err := os.ReadFile("testdata/filter_from_helper.jsonl")
	if err != nil || !bytes.Equal(got, want) {
		t.Errorf("%v\n%s", err, got)
	}
}

func TestFilterSharedFilterMessages(t *testing.T) {
	b, err := os.ReadFile("testdata/filter_from_filter.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	var ops []string
	for _, line := range strings.Split(strings.TrimSuffix(string(b), "\n"), "\n") {
		r, e := decodeFilter([]byte(line))
		if e != nil {
			t.Fatalf("%s: %v", line, e)
		}
		ops = append(ops, r.op)
		if r.op == opFilterRecords && (len(r.records) != 2 || r.records[0].By != "0000000000000001" || r.records[1].Address != "2001:db8::1" || r.dropped != 2) {
			t.Errorf("%+v", r)
		}
	}
	if got := strings.Join(ops, " "); got != "filter_hello filter_state filter_state filter_ask filter_ask_end filter_records cuts_ready cut_check" {
		t.Error(got)
	}
}
