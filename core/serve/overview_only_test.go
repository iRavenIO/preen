//go:build preentest

package serve

import (
	"fmt"
	"strings"
	"testing"

	"github.com/iRavenIO/preen/core/engine"
)

// Each case of the shape rule of Only and Base, and a base the engine refuses, is an
// error that names the field, and nothing is scanned: no step, item or root
// scan starts, and the base stays usable.
func TestScanOverviewOnlyBadFields(t *testing.T) {
	c, _, _ := overviewClient(t)
	c.send(`{"type":"scan","request_id":"b","overview":true}`)
	evs := c.until("scan_done")
	base := evs[len(evs)-1].str("session")
	if base == "" {
		t.Fatal("no session")
	}
	cases := []struct {
		name, body, code, words string
	}{
		{"only without base", `"overview":true,"only":["developer"]`, "bad-request", `"only" needs "base"`},
		{"base without only", `"overview":true,"base":"%s"`, "bad-request", `"base" needs "only"`},
		{"only with skip", `"overview":true,"only":["developer"],"base":"%s","skip":["memory"]`, "bad-request", `"only" cannot go with "skip"`},
		{"empty only", `"overview":true,"only":[],"base":"%s"`, "bad-request", `"only" names no step`},
		{"unknown id", `"overview":true,"only":["files"],"base":"%s"`, "bad-request", `"only" names "files"`},
		{"id twice", `"overview":true,"only":["developer","developer"],"base":"%s"`, "bad-request", `"only" names "developer" twice`},
		{"not an overview", `"modules":["cleanup"],"only":["cleanup"],"base":"%s"`, "bad-request", "only and base"},
		{"unknown base", `"overview":true,"only":["developer"],"base":"nope"`, "unknown-session", ""},
	}
	for i, k := range cases {
		id := fmt.Sprintf("r%d", i)
		body := k.body
		if strings.Contains(body, "%s") {
			body = fmt.Sprintf(body, base)
		}
		c.send(`{"type":"scan","request_id":"` + id + `",` + body + `}`)
		e := c.next()
		if e.str("type") != "error" || e.str("request_id") != id || e.str("code") != k.code || !strings.Contains(e.str("message"), k.words) {
			t.Errorf("%s: %v", k.name, e)
		}
	}
	c.noMore()
	// The base is untouched and can still be the base of a scan of some parts.
	c.send(`{"type":"scan","request_id":"ok","overview":true,"only":["developer"],"base":"` + base + `"}`)
	evs = c.until("scan_done")
	if done := evs[len(evs)-1]; done.str("state") != "finished" || done.str("session") == base {
		t.Errorf("the base is not usable: %v", done)
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

// The hello of an engine that can scan some parts again offers "overview-only"
// right after "overview"; a stand-in without an Overview offers neither.
func TestHelloHasOverviewOnly(t *testing.T) {
	c, _, _ := overviewClient(t)
	c.send(`{"type":"hello","request_id":"h2","protocol":1}`)
	caps, _ := c.next()["capabilities"].([]any)
	at := -1
	for i, v := range caps {
		if v == "overview" {
			at = i
		}
	}
	if at < 0 || at+1 >= len(caps) || caps[at+1] != "overview-only" {
		t.Errorf("capabilities %v", caps)
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
	var _ overviewOnlyEngine = (*engine.Engine)(nil)
}

// One module scanned again, the rest carried: the carried steps and their items
// come first, then the scanned step, then scan_done with the new session, from
// which a plan takes a carried item.
func TestGoldenOverviewOnly(t *testing.T) {
	var sim *engine.StartupSim
	runGolden(t, "overview/only", overviewMac(t, &sim))
}
