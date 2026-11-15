//go:build !preentest

package engine

import (
	"reflect"
	"testing"

	"gitlab.com/koushamad/preen/core/executor"
)

// The release build wires the real functions. These calls are refused before
// anything is asked of the system: no Launch Services call is made for an id
// that is not an id, and no process list is read for a path that is not
// absolute and clean.
func TestReleaseSeamsAreTheRealOnesAndRefuseBadInput(t *testing.T) {
	for _, id := range []string{"", "com.acme\x00.app"} {
		if known, err := appKnown(id); err == nil || known {
			t.Errorf("appKnown(%q) = (%v, %v), want (false, error)", id, known, err)
		}
	}
	for _, dir := range []string{"relative/path", "/a/../b", ""} {
		if who, running, err := runningInside(dir); err == nil || running || who != "" {
			t.Errorf("runningInside(%q) = (%q, %v, %v), want an error", dir, who, running, err)
		}
	}
}

// The release build asks the system which executable runs the engine.
func TestReleaseEngineExeIsTheRunningExecutable(t *testing.T) {
	exe, err := engineExe()
	if err != nil || exe == "" || exe[0] != '/' {
		t.Fatalf("engineExe() = %q, %v", exe, err)
	}
}

// The release build puts the system controls in every engine, always, and has no
// way to put anything else there: the hooks leave the seams empty, and an engine
// built by New holds the controls of package executor. The jobs and the log of
// the controls are never absent, so a launch agent is never moved without a look
// at its job. The test builds an engine only; nothing is asked of the system.
func TestReleaseEngineHoldsTheSystemControlsAndHasNoWayToSwapThem(t *testing.T) {
	var s seams
	hookSeams(&s)
	if s.apps != nil || s.jobs != nil || s.perms != nil || s.decisionWait != 0 {
		t.Fatalf("the release hooks filled a seam: %+v", s)
	}
	e, err := New(Options{RecordsDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	for name, got := range map[string][2]any{
		"apps":  {e.apps, executor.SystemApps()},
		"jobs":  {e.jobs, executor.SystemJobs()},
		"perms": {e.perms, executor.SystemPerms()},
	} {
		if got[0] == nil || reflect.TypeOf(got[0]) != reflect.TypeOf(got[1]) {
			t.Errorf("%s: the engine holds %T, want %T", name, got[0], got[1])
		}
	}
	if e.decisionWait != 0 {
		t.Errorf("the wait for a decision is %v, want the default", e.decisionWait)
	}
	if e.store == nil {
		t.Error("the engine has no operations log to write the quits and resets to")
	}
}
