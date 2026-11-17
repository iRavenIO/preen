//go:build preentest

package startup

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

func TestSystemJobsReadsPidAndProgram(t *testing.T) {
	m := newMac(t)
	m.set("print system/com.a.run", 0, serviceText("system", "com.a.run", "/Library/LaunchDaemons/com.a.run.plist", "pid = 321", "program = /Applications/A.app/Contents/MacOS/a"))
	m.set("print system/com.a.idle", 0, strings.Replace(serviceText("system", "com.a.idle", "/Library/LaunchDaemons/com.a.idle.plist", "program = /opt/a/idle"), "state = running", "state = waiting", 1))
	m.set("print system/com.a.bad", 0, "this is not the text of a service")
	m.set("print system/com.a.fail", 1, "")
	jobs, err := SystemJobs(context.Background(), []string{"com.a.run", "com.a.idle", "com.a.unknown", "com.a.bad", "com.a.fail"})
	if err != nil {
		t.Fatal(err)
	}
	want := []SystemJob{
		{Label: "com.a.run", PID: 321, Program: "/Applications/A.app/Contents/MacOS/a", Loaded: true},
		{Label: "com.a.idle", Program: "/opt/a/idle", Loaded: true},
		{Label: "com.a.unknown"},
		{Label: "com.a.bad"},
		{Label: "com.a.fail"},
	}
	if len(jobs) != len(want) {
		t.Fatalf("%+v", jobs)
	}
	for i := range want {
		if jobs[i] != want[i] {
			t.Errorf("%d: %+v, want %+v", i, jobs[i], want[i])
		}
	}
	exact := []string{"print system/com.a.run", "print system/com.a.idle", "print system/com.a.unknown", "print system/com.a.bad", "print system/com.a.fail"}
	if strings.Join(m.lc.calls, "|") != strings.Join(exact, "|") {
		t.Errorf("launchctl saw %v", m.lc.calls)
	}
	if strings.Contains(fmt.Sprintf("%+v", jobs), secretToken) {
		t.Error("a secret is in the jobs")
	}
}

func TestSystemJobsRefusesBadInput(t *testing.T) {
	m := newMac(t)
	for _, bad := range [][]string{{"com.ok.one", "bad label"}, {""}, {"../x"}, {"com.x/y"}, {"-x"}} {
		if _, err := SystemJobs(context.Background(), bad); err == nil {
			t.Errorf("%q is accepted", bad)
		}
	}
	many := make([]string, MaxSystemJobLabels+1)
	for i := range many {
		many[i] = fmt.Sprintf("com.m.j%d", i)
	}
	if _, err := SystemJobs(context.Background(), many); err == nil {
		t.Error("more than the bound is accepted")
	}
	if len(m.lc.calls) != 0 {
		t.Errorf("launchctl was run: %v", m.lc.calls)
	}
	if jobs, err := SystemJobs(context.Background(), many[:MaxSystemJobLabels]); err != nil || len(jobs) != MaxSystemJobLabels {
		t.Errorf("the bound itself: %d %v", len(jobs), err)
	}
}

func TestSystemJobsStopsWhenTheContextEnds(t *testing.T) {
	m := newMac(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := SystemJobs(ctx, []string{"com.a.run"}); err == nil {
		t.Error("an ended context is accepted")
	}
	if len(m.lc.calls) != 0 {
		t.Errorf("launchctl was run: %v", m.lc.calls)
	}
}

// It reads no plist and no folder: the fake system root is left as it was.
func TestSystemJobsTouchesNoFile(t *testing.T) {
	m := newMac(t)
	put(t, m.daemonDir()+"/com.a.run.plist", agentPlist("com.a.run", "/opt/a", ""))
	m.set("print system/com.a.run", 0, serviceText("system", "com.a.run", "x", "pid = 5"))
	before := hashTree(t, m.home, m.sys)
	jobs, err := SystemJobs(context.Background(), []string{"com.a.run"})
	if err != nil || jobs[0].PID != 5 {
		t.Fatalf("%+v %v", jobs, err)
	}
	if !equalMaps(before, hashTree(t, m.home, m.sys)) {
		t.Error("a file changed")
	}
}
