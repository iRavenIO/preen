//go:build preentest

package root

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/iRavenIO/preen/core/maintain"
	"github.com/iRavenIO/preen/core/maintain/maintaintest"
	"github.com/iRavenIO/preen/core/paths"
)

const (
	dayA = "2026-01-01-000001"
	dayB = "2026-01-02-000002"
)

// unsealed makes the check of one tool fail.
func unsealed(t *testing.T, tool string) {
	t.Helper()
	old := maintainVet
	t.Cleanup(func() { maintainVet = old })
	maintainVet = func(path string) error {
		if path == tool {
			return errors.New("not on the sealed system volume")
		}
		return nil
	}
}

func logText(t *testing.T, w *world) string {
	t.Helper()
	b, err := json.Marshal(w.log.lines)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestMaintenanceRunsExactCommandsAndLogs(t *testing.T) {
	for task, want := range map[string][]string{
		"dns":       {"dscacheutil|-flushcache|", "killall|-u|_mdnsresponder|-HUP|mDNSResponder|"},
		"spotlight": {"mdutil|-s|/|", "mdutil|-E|/|"},
	} {
		w, p := btmPerson(t)
		f := maintaintest.New(t)
		res, err := MaintenanceFor(context.Background(), w.log, p, task)
		if err != nil || res.Task != maintain.StateDone || res.State != StateDone || !slices.Equal(f.Calls(), want) {
			t.Fatalf("%s: %+v %v %q", task, res, err, f.Calls())
		}
		if len(w.log.lines) != 2 || strings.Count(logText(t, w), `"detail":"`+task+`"`) != 2 {
			t.Errorf("%s: log %s", task, logText(t, w))
		}
	}
}

// A tool that is not the system's stops the task before anything runs, also
// when it is not the first of the task.
func TestMaintenanceChecksEveryToolFirst(t *testing.T) {
	for task, tool := range map[string]string{"dns": maintain.Killall, "spotlight": maintain.Mdutil} {
		t.Run(task, func(t *testing.T) {
			w, p := btmPerson(t)
			f := maintaintest.New(t)
			unsealed(t, tool)
			res, err := MaintenanceFor(context.Background(), w.log, p, task)
			if err != nil || res.Task != maintain.StateRefused || res.Reason != ReasonNotSealed || len(f.Calls()) != 0 {
				t.Fatalf("%+v %v %q", res, err, f.Calls())
			}
		})
	}
	w, p := btmPerson(t)
	f := maintaintest.New(t, dayA)
	unsealed(t, maintain.Tmutil)
	res, err := SnapshotsDeleteFor(context.Background(), w.log, p, []string{dayA})
	if err != nil || res.States != nil || res.Reason != ReasonNotSealed || len(f.Calls()) != 0 {
		t.Fatalf("%+v %v %q", res, err, f.Calls())
	}
}

func TestMaintenanceWithAMissingOrFailingTool(t *testing.T) {
	w, p := btmPerson(t)
	f := maintaintest.New(t)
	at, err := paths.Expand("~")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(at + maintain.Dscacheutil); err != nil {
		t.Fatal(err)
	}
	res, err := MaintenanceFor(context.Background(), w.log, p, "dns")
	if err != nil || res.Task != maintain.StateFailed || len(f.Calls()) != 0 {
		t.Fatalf("missing: %+v %v %q", res, err, f.Calls())
	}
	f = maintaintest.New(t)
	f.Set("mdutil", `[ "$1" = -s ] && { /bin/cat "$D/spotlight"; exit 0; }; exit 1`+"\n")
	res, err = MaintenanceFor(context.Background(), w.log, p, "spotlight")
	if err != nil || res.Task != maintain.StateFailed || res.State != StateFailed {
		t.Fatalf("status 1: %+v %v", res, err)
	}
	f.Set("spotlight", "/:\n\tIndexing disabled. \n")
	res, err = MaintenanceFor(context.Background(), w.log, p, "spotlight")
	if err != nil || res.Task != maintain.StateRefused || res.Reason != ReasonSpotlightOff {
		t.Fatalf("off: %+v %v", res, err)
	}
}

func TestMaintenanceRefusesWhatItDoesNotRun(t *testing.T) {
	w, p := btmPerson(t)
	f := maintaintest.New(t, dayA)
	res, err := MaintenanceFor(context.Background(), w.log, p, maintain.TaskLaunchServices)
	if err != nil || res.Task != "" || res.State != StateRefused {
		t.Fatalf("%+v %v", res, err)
	}
	del, err := SnapshotsDeleteFor(context.Background(), w.log, p, []string{dayA, dayA})
	if err != nil || del.States != nil || del.State != StateRefused {
		t.Fatalf("%+v %v", del, err)
	}
	// The gate: an engine that is not root, and a person no constructor made.
	del, err = SnapshotsDeleteFor(context.Background(), w.log, Person{}, []string{dayA})
	if err != nil || del.States != nil || del.State != StateRefused {
		t.Fatalf("%+v %v", del, err)
	}
	t.Cleanup(SetEffectiveUIDForTest(501))
	res, err = MaintenanceFor(context.Background(), w.log, p, "dns")
	if err != nil || res.Task != "" || res.Reason != ReasonNeedsRoot {
		t.Fatalf("%+v %v", res, err)
	}
	del, err = SnapshotsDeleteFor(context.Background(), w.log, p, []string{dayA})
	if err != nil || del.States != nil || del.Reason != ReasonNeedsRoot {
		t.Fatalf("%+v %v", del, err)
	}
	if len(f.Calls()) != 0 {
		t.Fatalf("ran %q", f.Calls())
	}
}

func TestSnapshotsDeleteStatesAndTheirLines(t *testing.T) {
	w, p := btmPerson(t)
	f := maintaintest.New(t, dayA, dayB)
	const gone = "2025-05-05-050505"
	res, err := SnapshotsDeleteFor(context.Background(), w.log, p, []string{dayB, gone})
	if err != nil || !slices.Equal(res.States, []string{maintain.SnapshotGone, maintain.SnapshotNotListed}) || res.State != StateFailed {
		t.Fatalf("%+v %v", res, err)
	}
	want := []string{"tmutil|listlocalsnapshotdates|/|", "tmutil|deletelocalsnapshots|" + dayB + "|", "tmutil|listlocalsnapshotdates|/|"}
	if !slices.Equal(f.Calls(), want) {
		t.Fatalf("calls %q", f.Calls())
	}
	lines := logText(t, w)
	if !strings.Contains(lines, "asked to delete "+dayB+", "+gone) || !strings.Contains(lines, dayB+" gone, "+gone+" not_listed") {
		t.Errorf("log %s", lines)
	}
	f.Set("tmutil", `[ "$1" = listlocalsnapshotdates ] && /bin/cat "$D/dates"; exit 0`+"\n")
	res, err = SnapshotsDeleteFor(context.Background(), w.log, p, []string{dayA})
	if err != nil || !slices.Equal(res.States, []string{maintain.SnapshotStillHere}) || res.State != StateFailed {
		t.Fatalf("%+v %v", res, err)
	}
	f.Set("tmutil", `case "$1" in listlocalsnapshotdates) /bin/cat "$D/dates" ;; *) echo what > "$D/dates" ;; esac`+"\n")
	res, err = SnapshotsDeleteFor(context.Background(), w.log, p, []string{dayA})
	if err != nil || !slices.Equal(res.States, []string{maintain.StateUnknown}) || res.Reason != ReasonOutcomeUnknown {
		t.Fatalf("%+v %v", res, err)
	}
}
