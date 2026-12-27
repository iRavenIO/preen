//go:build preentest

package main

import (
	"encoding/json"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/agentlog/control"
)

// The processes are invented and the hook answers every signal, so nothing on
// this Mac is signalled.
func TestAgentControlJSON(t *testing.T) {
	acHome(t)
	var sent []unix.Signal
	t.Cleanup(control.HookSignalsForTest(func(pid int, _ int64, sig unix.Signal) (bool, error) {
		sent = append(sent, sig)
		if pid == 100 {
			acProcs[0].Stopped = sig == unix.SIGSTOP
			if sig == unix.SIGTERM {
				acProcs = nil
			}
		}
		return true, nil
	}))
	state := func(o opts, args ...string) control.Result {
		r := alRun(t, o, 0, args...)
		var got control.Result
		if err := json.Unmarshal([]byte(r.stdout), &got); err != nil {
			t.Fatalf("%q: %v", r.stdout, err)
		}
		return got
	}
	if got := state(opts{terminal: true, stdin: "yes\n"}, "pause", "s1", "--json"); got.State != "paused" || got.Counts.Paused != 1 {
		t.Fatalf("%+v", got)
	}
	if got := state(opts{}, "continue", "s1", "--json"); got.State != "continued" || got.Counts.Continued != 1 {
		t.Fatalf("%+v", got)
	}
	if got := state(opts{terminal: true, stdin: "1\n"}, "stop", "s1", "--json"); got.State != "stopped" || got.Counts.Ended != 1 {
		t.Fatalf("%+v", got)
	}
}
