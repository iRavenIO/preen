//go:build preentest

package main

// The processes are invented and the helper is a fake.

import (
	"context"
	"strings"
	"testing"

	"github.com/iRavenIO/preen/core/agentlog/control"
)

type fakeCuts struct {
	cut, uncut []string
	list       []cutSession
	refused    int
}

func (f *fakeCuts) Cuts(context.Context) (bool, []cutSession, error) { return true, f.list, nil }

func (f *fakeCuts) Cut(_ context.Context, agent, session string, list []control.Member) (int, int, error) {
	f.cut = append(f.cut, session)
	return len(list) - f.refused, f.refused, nil
}

func (f *fakeCuts) Uncut(_ context.Context, agent, session string) error {
	f.uncut = append(f.uncut, session)
	return nil
}

func TestAgentCutCommands(t *testing.T) {
	acHome(t)
	real := agentCutHelper
	// Without a fake there is no helper, and it is said.
	r := alRun(t, opts{terminal: true, stdin: "yes\n"}, exitError, "cut", "s1")
	if !strings.Contains(r.err, "helper") || !strings.Contains(r.err, "open Agents") || !strings.Contains(r.err, `More and "Cut Its Network"`) {
		t.Error(r.err)
	}
	f := &fakeCuts{}
	agentCutHelper = func() (cutHelper, error) { return f, nil }
	t.Cleanup(func() { agentCutHelper = real })
	alRun(t, opts{}, exitUsage, "cut", "s1")
	alRun(t, opts{terminal: true, stdin: "yes\n"}, exitUsage, "cut", "s1", "--yes")
	r = alRun(t, opts{terminal: true, stdin: "y\n"}, exitDeclined, "cut", "s1")
	if len(f.cut) != 0 || !strings.Contains(r.err, "Nothing was touched.") {
		t.Fatal(f.cut, r.err)
	}
	r = alRun(t, opts{terminal: true, stdin: "yes\n"}, 0, "cut", "s1", "--json")
	if len(f.cut) != 1 || !strings.Contains(r.stdout, `"state":"cut"`) {
		t.Fatal(f.cut, r.stdout)
	}
	f.refused = 1
	r = alRun(t, opts{terminal: true, stdin: "yes\n"}, exitError, "cut", "s1")
	if !strings.Contains(r.err+r.stdout, "program") {
		t.Error(r.stdout, r.err)
	}
	r = alRun(t, opts{}, 0, "cuts")
	if !strings.Contains(r.stdout, "No session has its network cut.") {
		t.Error(r.stdout)
	}
	alRun(t, opts{}, 0, "uncut", "s1")
	if len(f.uncut) != 1 {
		t.Fatal(f.uncut)
	}
}
