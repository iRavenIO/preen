//go:build preentest

package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/records"
)

// An asked line whose item has an outcome line is shown as asked. An asked
// line with no outcome says the item may be partly deleted.
func TestLogShowsAskedWithoutOutcome(t *testing.T) {
	buildHome(t)
	e, err := newApp(strings.NewReader(""), &strings.Builder{}, &strings.Builder{}).engine()
	if err != nil {
		t.Fatal(err)
	}
	st := e.Records()
	at := time.Date(2026, 11, 15, 9, 0, 0, 0, time.UTC)
	add := func(state records.State, item, path string) {
		t.Helper()
		err := st.Append(records.Record{Time: at, Session: "s", Plan: "p1", Item: item, Rule: "r",
			Path: path, State: state, Bytes: 4096, Action: map[bool]string{true: "delete"}[state == records.Asked]})
		if err != nil {
			t.Fatal(err)
		}
	}
	add(records.Asked, "i1", "/cache/finished")
	add(records.Deleted, "i1", "/cache/finished")
	add(records.Asked, "i2", "/cache/stopped")

	out := runCmd(t, opts{}, "log").stdout
	var finished, stopped string
	for _, l := range strings.Split(out, "\n") {
		switch {
		case strings.HasSuffix(l, "/cache/stopped"):
			stopped = l
		case strings.HasSuffix(l, "/cache/finished") && strings.Contains(l, " asked "):
			finished = l
		}
	}
	if finished == "" || strings.Contains(finished, "no outcome") {
		t.Errorf("finished asked line: %q", finished)
	}
	if !strings.Contains(stopped, "asked") || !strings.Contains(stopped, "started, no outcome: may be partly deleted") {
		t.Errorf("stopped asked line: %q", stopped)
	}

	// The JSON form is the stored line.
	var recs []map[string]any
	js := runCmd(t, opts{}, "log", "-n", "1", "--json").stdout
	if err := json.Unmarshal([]byte(js), &recs); err != nil || len(recs) != 1 ||
		recs[0]["state"] != "asked" || recs[0]["action"] != "delete" {
		t.Errorf("json = %s (%v)", js, err)
	}
}

// A task or an update that was started and has no outcome says so, on its own
// line only: an earlier run that ended stays as it is.
func TestLogShowsTasksAndUpdatesWithoutOutcome(t *testing.T) {
	buildHome(t)
	e, err := newApp(strings.NewReader(""), &strings.Builder{}, &strings.Builder{}).engine()
	if err != nil {
		t.Fatal(err)
	}
	st := e.Records()
	at := time.Date(2026, 11, 15, 9, 0, 0, 0, time.UTC)
	for i, state := range []string{"asked", "", "asked"} {
		task, update := state, state
		if state == "" {
			task, update = "done", "installed"
		}
		when := at.Add(time.Duration(i) * time.Minute)
		if err := st.AppendMaintenance(records.MaintenanceRecord{Time: when, Task: "launch-services", State: task}); err != nil {
			t.Fatal(err)
		}
		if err := st.AppendUpdate(records.UpdateRecord{Time: when, Name: "Paint", BundleID: "com.example.paint",
			From: "1", To: "2", State: update}); err != nil {
			t.Fatal(err)
		}
	}
	var got []string
	for _, l := range strings.Split(strings.TrimSpace(runCmd(t, opts{}, "log").stdout), "\n") {
		got = append(got, map[bool]string{true: "open", false: "closed"}[strings.Contains(l, "no outcome")])
	}
	if s := strings.Join(got, " "); s != "closed closed closed closed open open" {
		t.Errorf("lines: %s", s)
	}
}
