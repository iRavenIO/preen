//go:build !preentest

package engine

import "testing"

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
