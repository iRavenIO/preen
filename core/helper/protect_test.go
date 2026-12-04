//go:build preentest

package helper

import (
	"context"
	"fmt"
	"testing"
	"time"

	"gitlab.com/koushamad/preen/core/plan"
	"gitlab.com/koushamad/preen/core/protect/act"
	"gitlab.com/koushamad/preen/core/protect/scan"
	"gitlab.com/koushamad/preen/core/root"
)

func (f *fakeEngine) ProtectScan(ctx context.Context, p root.Person, progress func(scan.Progress)) (string, scan.Result, error) {
	f.note("protect_scan", p)
	if f.pscan != nil {
		return f.pscan(ctx, p, progress)
	}
	return fmt.Sprintf("ps-%d", p.UID()), scan.Result{Verdict: scan.VerdictClean, Findings: []scan.Finding{{ID: "0123456789abcdef", Path: "/Library/x"}}}, nil
}

func (f *fakeEngine) ProtectPlan(ctx context.Context, p root.Person, session string, items []string) (*act.Plan, error) {
	f.note("protect_plan", p)
	if f.pplan != nil {
		return f.pplan(ctx, p, session, items)
	}
	return &act.Plan{ID: fmt.Sprintf("pp-%d", p.UID()), Digest: "d1", Expires: time.Now().Add(act.PlanLife),
		Items: []act.Item{{FindingID: "0123456789abcdef", Target: "/Library/x", Choice: act.Quarantine}}}, nil
}

func (f *fakeEngine) ProtectExecute(ctx context.Context, p root.Person, planID string, dry bool, digest string) ([]act.Result, error) {
	f.note("protect_execute", p)
	if f.pexec != nil {
		return f.pexec(ctx, p, planID, dry, digest)
	}
	return []act.Result{{FindingID: "0123456789abcdef", State: act.StateDone, Line: "Moved to the Trash."}}, nil
}

func TestProtectOpsAreStrict(t *testing.T) {
	e := newEnv(t)
	e.start()
	c := e.dial(502)
	for _, raw := range []string{
		`{"op":"protect_scan","path":"/etc"}`,
		`{"op":"protect_scan","home":"/Users/other"}`,
		`{"op":"protect_scan","modules":["cleanup"]}`,
		`{"op":"protect_plan","session":"s","items":["a"],"path":"/etc/passwd"}`,
		`{"op":"protect_plan","session":"s","items":["a"],"pid":1}`,
		`{"op":"protect_plan","session":"s","items":["a"],"confirmed":{"a":true}}`,
		`{"op":"protect_plan","session":"s"}`,
		`{"op":"protect_execute","plan":"p","dry_run":true,"pid":1}`,
		`{"op":"protect_execute","plan":"p","dry_run":false,"target":"/bin/sh"}`,
		`{"op":"protect_execute","plan":"p"}`,
	} {
		wantErr(t, e.call(c, raw), CodeBadRequest)
	}
	if e.fe.total() != 0 {
		t.Error("the engine was called")
	}
}

func TestProtectPlanUnknownSession(t *testing.T) {
	e := newEnv(t)
	e.start()
	a, b := e.dial(502), e.dial(503)
	done := e.call(a, `{"op":"protect_scan"}`)
	wantType(t, done, "protect_scan_done")
	session := done["session"].(string)
	// Another person, an id that was never made, and a cleanup scan's id.
	wantErr(t, e.call(b, fmt.Sprintf(`{"op":"protect_plan","session":%q,"items":["0123456789abcdef"]}`, session)), CodeUnknownSession)
	wantErr(t, e.call(a, `{"op":"protect_plan","session":"nope","items":["0123456789abcdef"]}`), CodeUnknownSession)
	sd := e.call(a, `{"op":"scan","modules":["cleanup"]}`)
	if s, ok := sd["session"].(string); ok {
		wantErr(t, e.call(a, fmt.Sprintf(`{"op":"protect_plan","session":%q,"items":["x"]}`, s)), CodeUnknownSession)
	}
	e.fe.pplan = func(context.Context, root.Person, string, []string) (*act.Plan, error) {
		return nil, fmt.Errorf("%w (zz)", act.ErrUnknownFinding)
	}
	wantErr(t, e.call(a, fmt.Sprintf(`{"op":"protect_plan","session":%q,"items":["zz"]}`, session)), CodeUnknownFinding)
	e.fe.pplan = func(context.Context, root.Person, string, []string) (*act.Plan, error) {
		return nil, plan.ErrUnknownSession
	}
	wantErr(t, e.call(a, fmt.Sprintf(`{"op":"protect_plan","session":%q,"items":["x"]}`, session)), CodeUnknownSession)
}

func TestProtectExecuteRunsOnce(t *testing.T) {
	e := newEnv(t)
	e.start()
	a, b := e.dial(502), e.dial(503)
	session := e.call(a, `{"op":"protect_scan"}`)["session"].(string)
	pl := e.call(a, fmt.Sprintf(`{"op":"protect_plan","session":%q,"items":["0123456789abcdef"]}`, session))
	wantType(t, pl, "protect_plan")
	id, digest := pl["plan"].(string), pl["digest"].(string)
	items := pl["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["id"] != "0123456789abcdef" {
		t.Fatalf("plan %v", pl)
	}
	// Another person's try, a wrong digest and a missing one run nothing.
	wantErr(t, e.call(b, fmt.Sprintf(`{"op":"protect_execute","plan":%q,"dry_run":false,"confirm":%q}`, id, digest)), CodeUnknownPlan)
	wantErr(t, e.call(a, fmt.Sprintf(`{"op":"protect_execute","plan":%q,"dry_run":false,"confirm":"nope"}`, id)), CodeConfirmMismatch)
	wantErr(t, e.call(a, fmt.Sprintf(`{"op":"protect_execute","plan":%q,"dry_run":false}`, id)), CodeConfirmMismatch)
	// A cleanup execute does not take a Protection plan.
	wantErr(t, e.call(a, fmt.Sprintf(`{"op":"execute","plan":%q,"dry_run":true}`, id)), CodeUnknownPlan)
	if n := e.fe.count("protect_execute"); n != 0 {
		t.Fatalf("the engine ran %d times", n)
	}
	d := e.call(a, fmt.Sprintf(`{"op":"protect_execute","plan":%q,"dry_run":false,"confirm":%q}`, id, digest))
	wantType(t, d, "protect_execute_done")
	if d["done"].(float64) != 1 {
		t.Fatalf("done %v", d)
	}
	wantErr(t, e.call(a, fmt.Sprintf(`{"op":"protect_execute","plan":%q,"dry_run":false,"confirm":%q}`, id, digest)), CodeUnknownPlan)
	if n := e.fe.count("protect_execute"); n != 1 {
		t.Fatalf("the engine ran %d times", n)
	}
	// The engine's own refusals keep their codes.
	e.fe.pexec = func(context.Context, root.Person, string, bool, string) ([]act.Result, error) {
		return nil, act.ErrUsed
	}
	pl = e.call(a, fmt.Sprintf(`{"op":"protect_plan","session":%q,"items":["0123456789abcdef"]}`, session))
	wantErr(t, e.call(a, fmt.Sprintf(`{"op":"protect_execute","plan":%q,"dry_run":true}`, pl["plan"])), CodePlanUsed)
}

func TestHelloListsProtect(t *testing.T) {
	e := newEnv(t)
	e.start()
	h := e.call(e.dial(502), `{"op":"hello"}`)
	caps, _ := h["capabilities"].([]any)
	if len(caps) != 1 || caps[0] != "protect" {
		t.Fatalf("hello %v", h)
	}
}
