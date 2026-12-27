//go:build preentest

package main

import (
	"strings"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/agentlog/control"
	"github.com/iRavenIO/preen/core/agentlog/seen"
	"github.com/iRavenIO/preen/core/netmon"
	"github.com/iRavenIO/preen/core/procs"
)

// acProcs are the invented processes of the agent: no test reads the list of
// processes of this Mac.
var acProcs []procs.Row

func init() {
	agentControlSystem = func() control.System {
		return control.System{Self: 1 << 30, UID: 501,
			Parent: func(int) (int, int64, error) { return 1, 0, nil },
			Look: func(pid int) (procs.Info, error) {
				for _, r := range acProcs {
					if r.PID == pid {
						return procs.Info{Exists: true, UID: 501, Start: r.Start}, nil
					}
				}
				return procs.Info{}, nil
			},
			Reads: seen.Reads{
				Table:  func() ([]procs.Row, error) { return append([]procs.Row{}, acProcs...), nil },
				Path:   func(int, int64) (string, error) { return "/opt/bin/claude", nil },
				Args:   func(int, int64) (procs.Program, error) { return procs.Program{Args: []string{"claude"}}, nil },
				Folder: func(int, int64) (string, error) { return "/work/demo", nil },
				Conns:  func([]int) ([]netmon.Conn, error) { return nil, nil },
			}}
	}
}

func TestAgentControlNeedsATerminal(t *testing.T) {
	alHome(t)
	for _, action := range []string{"pause", "stop"} {
		for _, more := range [][]string{nil, {"--json"}} {
			r := alRun(t, opts{}, exitUsage, append([]string{action, "s1"}, more...)...)
			if !strings.Contains(r.err, "terminal") {
				t.Errorf("%s: %s", action, r.err)
			}
		}
	}
	// No flag stands for the answer.
	alRun(t, opts{}, exitUsage, "stop", "s1", "--yes")
	r := alRun(t, opts{}, 0, "held")
	if !strings.Contains(r.stdout, "No session is paused.") {
		t.Errorf("%q", r.stdout)
	}
}

// acHome is a log that is on with the session s1, and its agent running.
func acHome(t *testing.T) {
	t.Helper()
	_, at := alHome(t)
	acProcs = []procs.Row{{PID: 100, PPID: 1, Start: at.Add(-time.Hour).UnixNano(), Name: "claude"}}
	t.Cleanup(func() { acProcs = nil })
	runCmd(t, opts{}, "agents", "log", "on")
}

func TestAgentControlWrongAnswer(t *testing.T) {
	acHome(t)
	for action, answer := range map[string]string{"pause": "y\n", "stop": "yes\n"} {
		r := alRun(t, opts{terminal: true, stdin: answer}, exitDeclined, action, "s1")
		if !strings.Contains(r.err, "claude") || !strings.Contains(r.err, "Nothing was touched.") || !strings.Contains(r.err, "cut themselves loose") {
			t.Errorf("%s: %s", action, r.err)
		}
	}
}
