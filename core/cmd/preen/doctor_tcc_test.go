//go:build preentest

package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"gitlab.com/koushamad/preen/core/perms"
)

// No test of this package opens a real privacy database: the doctor reads
// them through readTCC, and this file puts a fake in its place before any
// test runs.
func init() {
	readTCC = func(_ context.Context, w perms.Which) perms.TCCResult {
		return perms.TCCResult{Which: w, State: perms.StateUnknown, Reason: perms.ReasonNotFound}
	}
}

func fakeTCC(t *testing.T, f func(w perms.Which) perms.TCCResult) {
	t.Helper()
	prev := readTCC
	readTCC = func(_ context.Context, w perms.Which) perms.TCCResult { return f(w) }
	t.Cleanup(func() { readTCC = prev })
}

const doctorUUID = "0A1B2C3D-4E5F-6789-ABCD-EF0123456789"

func TestDoctorPrivacyDatabaseRefusedAtAFolder(t *testing.T) {
	buildHome(t)
	fakeTCC(t, func(w perms.Which) perms.TCCResult {
		if w == perms.SystemDB {
			return perms.TCCResult{Which: w, State: perms.StateOK, Path: "/Library/Application Support/com.apple.TCC/TCC.db"}
		}
		return perms.TCCResult{Which: w, State: perms.StateUnknown, Reason: perms.ReasonMacOSRefuses,
			Place: perms.PlaceContainer, Container: doctorUUID,
			Path: "/private/var/containers/Data/ProtectedSystem/" + doctorUUID + "/Data/Library/Application Support/com.apple.TCC/TCC.db",
			Step: "com.apple.TCC", Errno: "EPERM"}
	})
	r := runCmd(t, opts{fda: fdaGranted}, "doctor")
	for _, want := range []string{
		"Your privacy list: container " + doctorUUID + "\n",
		"  File:   /private/var/containers/Data/ProtectedSystem/" + doctorUUID + "/Data/Library/Application Support/com.apple.TCC/TCC.db\n",
		"  Result: failed at com.apple.TCC: EPERM (macos-refuses)\n",
		"The Mac's privacy list: system\n",
		"  Result: read\n",
	} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("missing %q in:\n%s", want, r.stdout)
		}
	}

	var d jsonDoctor
	j := runCmd(t, opts{fda: fdaGranted}, "doctor", "--json")
	if err := json.Unmarshal([]byte(j.stdout), &d); err != nil {
		t.Fatal(err)
	}
	p, s := d.PrivacyDatabases["person"], d.PrivacyDatabases["system"]
	if p.Result != "failed" || p.Step != "com.apple.TCC" || p.Error != "EPERM" || p.Container != doctorUUID || p.Reason != "macos-refuses" {
		t.Errorf("person %+v", p)
	}
	if s.Result != "read" || s.Reason != "" || s.Error != "" {
		t.Errorf("system %+v", s)
	}
}

func TestDoctorPrivacyDatabaseFailureWithoutAStep(t *testing.T) {
	buildHome(t)
	fakeTCC(t, func(w perms.Which) perms.TCCResult {
		return perms.TCCResult{Which: w, State: perms.StateUnknown, Reason: perms.ReasonUntestedVersion, Path: "/x/TCC.db", Step: "TCC.db"}
	})
	r := runCmd(t, opts{fda: fdaGranted}, "doctor")
	if !strings.Contains(r.stdout, "  Result: failed at TCC.db: untested-version\n") {
		t.Errorf("doctor:\n%s", r.stdout)
	}
	fakeTCC(t, func(w perms.Which) perms.TCCResult {
		return perms.TCCResult{Which: w, State: perms.StateUnknown, Reason: perms.ReasonNotFound}
	})
	r = runCmd(t, opts{fda: fdaGranted}, "doctor")
	if !strings.Contains(r.stdout, "Your privacy list: not found\n  File:   not found\n  Result: not read: not-found\n") {
		t.Errorf("doctor:\n%s", r.stdout)
	}
}
