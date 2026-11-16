//go:build preentest

package engine

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"gitlab.com/koushamad/preen/core/fsx"
)

// The engine sets the two process I/O policies when it starts, once, and the
// calls are the ones of the design: dataless materialization off, access-time
// updates off, each read back, both at the process scope (the seam records
// type and policy; the scope is checked in the fsx tests).
func TestNewSetsProcessPoliciesOnce(t *testing.T) {
	calls, restore := fsx.RecordPolicyCallsForTest()
	defer restore()
	fakeHome(t)
	for i := 0; i < 2; i++ {
		if _, err := New(Options{RecordsDir: filepath.Join(t.TempDir(), "r")}); err != nil {
			t.Fatal(err)
		}
	}
	want := []fsx.PolicyCall{
		{Set: true, Type: 3, Policy: 1},
		{Type: 3},
		{Set: true, Type: 2, Policy: 1},
		{Type: 2},
	}
	got := calls()
	if len(got) != len(want) {
		t.Fatalf("calls after two engines: %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("call %d: %v, want %v", i, got[i], want[i])
		}
	}
}

// A policy that cannot be set does not stop the engine: another module runs,
// and the failure is on the engine for the Files module to read.
func TestNewStartsWhenAProcessPolicyFails(t *testing.T) {
	restore := fsx.FailPolicyCallsForTest(errors.New("policy refused"))
	defer restore()
	home := fakeHome(t)
	put(t, filepath.Join(home, "Library/Caches/plaincache/f"), "cache data")
	e, err := newWith(Options{RecordsDir: filepath.Join(t.TempDir(), "r")}, newFakes().seams())
	if err != nil {
		t.Fatalf("the engine did not start: %v", err)
	}
	if e.PolicyError() == nil || !strings.Contains(e.PolicyError().Error(), "policy refused") {
		t.Fatalf("PolicyError = %v", e.PolicyError())
	}
	sess, err := e.Scan(context.Background(), []string{"cleanup"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(sess.Items()) == 0 {
		t.Error("the Cleanup scan found nothing")
	}
}

func TestPolicyErrorIsNilWhenThePoliciesTake(t *testing.T) {
	_, restore := fsx.RecordPolicyCallsForTest()
	defer restore()
	fakeHome(t)
	e, err := newWith(Options{RecordsDir: filepath.Join(t.TempDir(), "r")}, newFakes().seams())
	if err != nil {
		t.Fatal(err)
	}
	if e.PolicyError() != nil {
		t.Errorf("PolicyError = %v", e.PolicyError())
	}
}
