//go:build preentest

package helper

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/protect/act"
	"github.com/iRavenIO/preen/core/protect/scan"
	"github.com/iRavenIO/preen/core/root"
)

func TestMonitorSessionThenPlanAndRun(t *testing.T) {
	path, id := tempFile(t, "evil")
	m, _, _ := heldHub(t, MonitorConfig{})
	add(m, harm(scan.CheckMalware, path, id))
	find := items(t, m)[0]["id"].(string)

	e := newEnv(t)
	var asked string
	e.fe.pfile = func(_ context.Context, _ root.Person, p string) (string, scan.Result, error) {
		asked = p
		return "ps-1", scan.Result{Verdict: scan.VerdictFound, Findings: []scan.Finding{{ID: "0123456789abcdef", Path: p}}}, nil
	}
	e.fe.pexec = func(_ context.Context, _ root.Person, _ string, dry bool, _ string) ([]act.Result, error) {
		if !dry {
			if err := os.Remove(path); err != nil {
				return nil, err
			}
		}
		return []act.Result{{FindingID: "0123456789abcdef", State: act.StateDone}}, nil
	}
	e.start(func(c *Config) { c.Monitor = m })
	c := e.dial(502)

	for _, raw := range []string{
		`{"op":"monitor_session"}`,
		`{"op":"monitor_session","finding":null}`,
		`{"op":"monitor_session","finding":"a b"}`,
		fmt.Sprintf(`{"op":"monitor_session","finding":%q,"path":"/etc/hosts"}`, find),
	} {
		wantErr(t, e.call(c, raw), CodeBadRequest)
	}
	wantErr(t, e.call(c, `{"op":"monitor_session","finding":"nothing"}`), CodeUnknownFinding)
	ask := fmt.Sprintf(`{"op":"monitor_session","finding":%q}`, find)
	wantErr(t, e.call(e.dial(700), ask), CodeNotAdmin)
	if e.fe.total() != 0 {
		t.Fatal("the engine was called")
	}

	// The call gives the last message; the finding comes before it.
	last, events, err := c.Call([]byte(ask))
	if err != nil {
		t.Fatal(err)
	}
	done := parse(t, last)
	wantType(t, done, "protect_scan_done")
	if asked != path || len(events) != 1 || parse(t, events[0])["type"] != "protect_finding" {
		t.Fatalf("asked %q, events %d", asked, len(events))
	}
	session := done["session"].(string)
	// The session is this person's alone.
	planReq := fmt.Sprintf(`{"op":"protect_plan","session":%q,"items":["0123456789abcdef"]}`, session)
	wantErr(t, e.call(e.dial(503), planReq), CodeUnknownSession)
	for _, dry := range []bool{true, false} {
		pl := e.call(c, planReq)
		wantType(t, pl, "protect_plan")
		wantType(t, e.call(c, fmt.Sprintf(`{"op":"protect_execute","plan":%q,"dry_run":%t,"confirm":%q}`, pl["plan"], dry, pl["digest"])), "protect_execute_done")
		// The list drops the file only once it is gone.
		if n := len(items(t, m)); n != map[bool]int{true: 1, false: 0}[dry] {
			t.Fatalf("dry %v: %d entries", dry, n)
		}
	}
}

func TestMonitorSessionHoldsTheJobSlot(t *testing.T) {
	path, id := tempFile(t, "evil")
	m, _, _ := heldHub(t, MonitorConfig{})
	add(m, harm(scan.CheckMalware, path, id))
	ask := fmt.Sprintf(`{"op":"monitor_session","finding":%q}`, items(t, m)[0]["id"])

	e := newEnv(t)
	in, out := make(chan struct{}), make(chan struct{})
	e.fe.pfile = func(context.Context, root.Person, string) (string, scan.Result, error) {
		close(in)
		<-out
		return "ps-1", scan.Result{Verdict: scan.VerdictClean}, nil
	}
	e.start(func(c *Config) { c.Monitor = m })
	a, b := e.dial(502), e.dial(503)
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		_, _, _ = a.Call([]byte(ask))
	}()
	select {
	case <-in:
	case <-time.After(5 * time.Second):
		t.Fatal("the engine was not called")
	}
	wantErr(t, e.call(b, `{"op":"protect_scan"}`), CodeBusy)
	wantErr(t, e.call(b, ask), CodeBusy)
	close(out)
	<-ended
}

func TestMonitorSessionWithoutAHub(t *testing.T) {
	e := newEnv(t)
	e.start()
	wantErr(t, e.call(e.dial(502), `{"op":"monitor_session","finding":"abc"}`), CodeUnsupported)
}
