//go:build preentest

package engine

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"gitlab.com/koushamad/preen/core/plan"
	"gitlab.com/koushamad/preen/core/protect/act"
	"gitlab.com/koushamad/preen/core/protect/scan"
)

// protectWorld is a root world whose Protection scan finds one file in the
// fake system folders.
func protectWorld(t *testing.T) (*rworld, string) {
	t.Helper()
	w := newRWorld(t, rootYAML)
	f := filepath.Join(w.sys, "Library", "Application Support", "evil")
	if err := os.WriteFile(f, []byte("payload"), 0o644); err != nil {
		t.Fatal(err)
	}
	was := protectScan
	protectScan = func(context.Context, scan.Options) (scan.Result, error) {
		return scan.Result{Findings: []scan.Finding{{ID: "0123456789abcdef", Path: f, Group: scan.GroupMalware, Family: "Fam", RuleID: "r1"}}}, nil
	}
	t.Cleanup(func() { protectScan = was })
	return w, f
}

func TestRootProtectPlanOfAnotherPersonIsUnknown(t *testing.T) {
	w, f := protectWorld(t)
	ctx := context.Background()
	// A second person needs a home of their own, which a test cannot chown, so
	// the scan and the plan are handed to another user id instead.
	other := w.uid + 1
	give := func(id string, plan bool) {
		w.e.mu.Lock()
		defer w.e.mu.Unlock()
		if plan {
			w.e.protect.plans[id].uid = other
		} else {
			w.e.protect.sessions[id].uid = other
		}
	}
	session, _, err := w.e.ProtectScan(ctx, w.person, nil)
	if err != nil {
		t.Fatal(err)
	}
	give(session, false)
	if _, err := w.e.ProtectPlan(ctx, w.person, session, []string{"0123456789abcdef"}); !errors.Is(err, plan.ErrUnknownSession) {
		t.Fatalf("session of another person: %v", err)
	}
	session, _, err = w.e.ProtectScan(ctx, w.person, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.e.ProtectPlan(ctx, w.person, session, []string{"ffffffffffffffff"}); !errors.Is(err, act.ErrUnknownFinding) {
		t.Fatalf("unknown finding: %v", err)
	}
	p, err := w.e.ProtectPlan(ctx, w.person, session, []string{"0123456789abcdef"})
	if err != nil {
		t.Fatal(err)
	}
	give(p.ID, true)
	if _, err := w.e.ProtectExecute(ctx, w.person, p.ID, true, ""); !errors.Is(err, plan.ErrUnknownPlan) {
		t.Fatalf("plan of another person: %v", err)
	}
	if _, err := w.e.ProtectExecute(ctx, w.person, p.ID, false, p.Digest); !errors.Is(err, plan.ErrUnknownPlan) {
		t.Fatalf("plan of another person, real: %v", err)
	}
	if _, err := os.Lstat(f); err != nil {
		t.Fatal("the file moved")
	}
	// The person's own plan runs once.
	p, err = w.e.ProtectPlan(ctx, w.person, session, []string{"0123456789abcdef"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.e.ProtectExecute(ctx, w.person, p.ID, true, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := w.e.ProtectExecute(ctx, w.person, p.ID, true, ""); !errors.Is(err, plan.ErrUnknownPlan) {
		t.Fatalf("second run: %v", err)
	}
}

func TestRootProtectExecuteNeedsTheDigest(t *testing.T) {
	w, f := protectWorld(t)
	ctx := context.Background()
	session, _, err := w.e.ProtectScan(ctx, w.person, nil)
	if err != nil {
		t.Fatal(err)
	}
	p, err := w.e.ProtectPlan(ctx, w.person, session, []string{"0123456789abcdef"})
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"", "nope", p.Digest + "x"} {
		if _, err := w.e.ProtectExecute(ctx, w.person, p.ID, false, d); !errors.Is(err, ErrRootConfirmMismatch) {
			t.Fatalf("digest %q: %v", d, err)
		}
	}
	if _, err := os.Lstat(f); err != nil {
		t.Fatal("the file moved")
	}
	// A wrong digest did not spend the plan.
	if _, err := w.e.ProtectExecute(ctx, w.person, p.ID, true, ""); err != nil {
		t.Fatalf("dry run after the refusals: %v", err)
	}
}

func TestRootProtectKeepsTwoScansPerPerson(t *testing.T) {
	w, _ := protectWorld(t)
	ctx := context.Background()
	var ids []string
	for i := 0; i < 3; i++ {
		id, _, err := w.e.ProtectScan(ctx, w.person, nil)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	if _, err := w.e.ProtectPlan(ctx, w.person, ids[0], []string{"0123456789abcdef"}); !errors.Is(err, plan.ErrUnknownSession) {
		t.Fatalf("oldest session: %v", err)
	}
	if _, err := w.e.ProtectPlan(ctx, w.person, ids[2], []string{"0123456789abcdef"}); err != nil {
		t.Fatal(err)
	}
}
