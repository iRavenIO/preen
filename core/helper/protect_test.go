//go:build preentest

package helper

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/plan"
	"github.com/iRavenIO/preen/core/protect/act"
	"github.com/iRavenIO/preen/core/protect/ignore"
	"github.com/iRavenIO/preen/core/protect/scan"
	"github.com/iRavenIO/preen/core/root"
)

func (f *fakeEngine) ProtectScan(ctx context.Context, p root.Person, keep scan.Ignorer, progress func(scan.Progress)) (string, scan.Result, error) {
	f.note("protect_scan", p)
	if f.pscan != nil {
		return f.pscan(ctx, p, keep, progress)
	}
	return fmt.Sprintf("ps-%d", p.UID()), scan.Result{Verdict: scan.VerdictClean, Findings: []scan.Finding{{ID: "0123456789abcdef", Path: "/Library/x"}}}, nil
}

func (f *fakeEngine) ProtectFile(ctx context.Context, p root.Person, path string) (string, scan.Result, error) {
	f.note("protect_file", p)
	return f.pfile(ctx, p, path)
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

func (f *fakeEngine) ProtectQuarantine(ctx context.Context, p root.Person) ([]act.ListEntry, error) {
	f.note("protect_quarantine", p)
	if f.pquar != nil {
		return f.pquar(ctx, p)
	}
	return []act.ListEntry{{ID: "0123456789abcdef", Path: "/Library/x", Size: 5, Root: true}}, nil
}

func (f *fakeEngine) ProtectRestore(ctx context.Context, p root.Person, id string, dry bool) (act.RestoreResult, error) {
	f.note("protect_restore", p)
	if f.prestore != nil {
		return f.prestore(ctx, p, id, dry)
	}
	return act.RestoreResult{ID: id, DryRun: dry, Done: !dry, Line: "done"}, nil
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

// keepLines are the digest lines of one kept file and one kept key.
func keepLines() ([]string, string, string) {
	sha := strings.Repeat("ab", 32)
	lines, _ := ignore.Digests([]ignore.Entry{{SHA256: sha, Path: "/Library/Kept/evil"}, {Key: "rule:ext"}})
	return lines, sha, "/Library/Kept/evil"
}

func TestHelperScanSendsItsDataVersion(t *testing.T) {
	e := newEnv(t)
	e.start()
	c := e.dial(502)
	e.fe.pscan = func(context.Context, root.Person, scan.Ignorer, func(scan.Progress)) (string, scan.Result, error) {
		return "ps-1", scan.Result{Verdict: scan.VerdictClean, DataVersion: 1734567890, Ignored: 2}, nil
	}
	done := e.call(c, `{"op":"protect_scan"}`)
	wantType(t, done, "protect_scan_done")
	if v, _ := done["data_version"].(float64); int64(v) != 1734567890 {
		t.Fatalf("data_version = %v", done["data_version"])
	}
	if n, _ := done["ignored"].(float64); n != 2 {
		t.Fatalf("ignored = %v", done["ignored"])
	}
}

func TestHelperScanAppliesTheKeepList(t *testing.T) {
	e := newEnv(t)
	e.start()
	c := e.dial(502)
	lines, sha, kept := keepLines()
	var got scan.Ignorer
	e.fe.pscan = func(_ context.Context, _ root.Person, keep scan.Ignorer, _ func(scan.Progress)) (string, scan.Result, error) {
		got = keep
		// The engine's scan drops a finding the list holds, as scan.Scan does.
		var res scan.Result
		for _, f := range []scan.Finding{{ID: "0123456789abcdef", Path: kept, SHA256: sha}, {ID: "1123456789abcdef", Path: "/Library/Other/evil", SHA256: sha},
			{ID: "2123456789abcdef", Key: "rule:ext", NoFile: true}} {
			if keep != nil && (f.SHA256 != "" && keep.Has(f.SHA256, f.Path) || f.Key != "" && keep.(interface{ HasKey(string) bool }).HasKey(f.Key)) {
				res.Ignored++
				continue
			}
			res.Findings = append(res.Findings, f)
		}
		return "ps-1", res, nil
	}
	b, _ := json.Marshal(map[string]any{"op": "protect_scan", "keep": lines})
	done := e.call(c, string(b))
	wantType(t, done, "protect_scan_done")
	if got == nil || !got.Has(sha, kept) || got.Has(sha, "/Library/Other/evil") {
		t.Fatalf("the engine did not get the keep list: %v", got)
	}
	if n, _ := done["ignored"].(float64); n != 2 {
		t.Fatalf("done = %v", done)
	}
	// Without a list nothing is dropped, and the engine gets none.
	got = nil
	done = e.call(c, `{"op":"protect_scan"}`)
	if got != nil {
		t.Fatal("a keep list came from nowhere")
	}
	if n, _ := done["ignored"].(float64); n != 0 {
		t.Fatalf("done = %v", done)
	}
}

func TestKeepListIsDataNotAPath(t *testing.T) {
	lines, _, _ := keepLines()
	ok, _ := json.Marshal(map[string]any{"op": "protect_scan", "keep": lines})
	r, err := Decode(ok)
	if err != nil || len(r.Keep) != 2 {
		t.Fatalf("%v %+v", err, r)
	}
	for name, raw := range map[string]string{
		"a path":        `{"op":"protect_scan","keep":["/etc/passwd"]}`,
		"a path hash":   `{"op":"protect_scan","keep":["` + strings.Repeat("a", 64) + `:/etc/passwd"]}`,
		"a file name":   `{"op":"protect_scan","keep":"/Users/p/Library/Application Support/Preen/protect-ignore.json"}`,
		"a field":       `{"op":"protect_scan","keep_file":"/etc/passwd"}`,
		"a path field":  `{"op":"protect_scan","keep_path":"/etc/passwd"}`,
		"null entry":    `{"op":"protect_scan","keep":[null]}`,
		"another op":    `{"op":"scan","modules":["cleanup"],"keep":[]}`,
		"plan op":       `{"op":"protect_plan","session":"s","items":["a"],"keep":[]}`,
		"execute op":    `{"op":"protect_execute","plan":"p","dry_run":true,"keep":[]}`,
		"too many":      `{"op":"protect_scan","keep":[` + strings.TrimSuffix(strings.Repeat(`"k:`+strings.Repeat("a", 64)+`",`, ignore.MaxDigests+1), ",") + `]}`,
		"upper-case":    `{"op":"protect_scan","keep":["k:` + strings.Repeat("A", 64) + `"]}`,
		"short key sum": `{"op":"protect_scan","keep":["k:abc"]}`,
	} {
		if _, err := Decode([]byte(raw)); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	// A request the handler refuses never reaches the engine.
	e := newEnv(t)
	e.start()
	c := e.dial(502)
	wantErr(t, e.call(c, `{"op":"protect_scan","keep":["/etc/passwd"]}`), CodeBadRequest)
	if e.fe.total() != 0 {
		t.Error("the engine was called")
	}
}

// The list takes no field, so a client cannot name a folder to read.
func TestRootListTakesNoFolder(t *testing.T) {
	e := newEnv(t)
	e.start()
	c := e.dial(502)
	for _, raw := range []string{
		`{"op":"protect_quarantine","path":"/etc"}`,
		`{"op":"protect_quarantine","home":"/Users/other"}`,
		`{"op":"protect_quarantine","record":"0123456789abcdef"}`,
		`{"op":"protect_quarantine","dry_run":true}`,
	} {
		wantErr(t, e.call(c, raw), CodeBadRequest)
	}
	if e.fe.total() != 0 {
		t.Error("the engine was called")
	}
	m := e.call(c, `{"op":"protect_quarantine"}`)
	wantType(t, m, "protect_quarantine")
	es := m["entries"].([]any)
	if len(es) != 1 || es[0].(map[string]any)["root"] != true {
		t.Fatalf("entries %v", m)
	}
}

func TestRootRestoreIsByIdOnly(t *testing.T) {
	e := newEnv(t)
	e.start()
	c := e.dial(502)
	for _, raw := range []string{
		`{"op":"protect_restore","record":"/Library/Application Support/Preen/Quarantine/0123456789abcdef","dry_run":false}`,
		`{"op":"protect_restore","record":"../0123456789abcdef","dry_run":false}`,
		`{"op":"protect_restore","record":"0123456789abcdef/item","dry_run":false}`,
		`{"op":"protect_restore","record":"0123456789ABCDEF","dry_run":false}`,
		`{"op":"protect_restore","record":"0123","dry_run":false}`,
	} {
		wantErr(t, e.call(c, raw), CodeBadRequest)
	}
	for _, raw := range []string{
		`{"op":"protect_restore","record":"0123456789abcdef"}`,
		`{"op":"protect_restore","dry_run":false}`,
		`{"op":"protect_restore","record":"0123456789abcdef","dry_run":false,"path":"/etc/passwd"}`,
		`{"op":"protect_restore","record":"0123456789abcdef","dry_run":false,"to":"/tmp"}`,
		`{"op":"protect_restore","record":"0123456789abcdef","dry_run":false,"owner":"501"}`,
	} {
		wantErr(t, e.call(c, raw), CodeBadRequest)
	}
	if e.fe.total() != 0 {
		t.Fatal("the engine was called")
	}
	m := e.call(c, `{"op":"protect_restore","record":"0123456789abcdef","dry_run":true}`)
	wantType(t, m, "protect_restore_done")
	if m["record"] != "0123456789abcdef" || m["dry_run"] != true {
		t.Fatalf("%v", m)
	}
}

func TestRootRestoreIsRefusedDuringARun(t *testing.T) {
	e := newEnv(t)
	started, release := make(chan struct{}), make(chan struct{})
	e.fe.pexec = func(context.Context, root.Person, string, bool, string) ([]act.Result, error) {
		close(started)
		<-release
		return nil, nil
	}
	e.start()
	a, b := e.dial(502), e.dial(502)
	session := e.call(a, `{"op":"protect_scan"}`)["session"].(string)
	pl := e.call(a, fmt.Sprintf(`{"op":"protect_plan","session":%q,"items":["0123456789abcdef"]}`, session))
	done := make(chan msg, 1)
	go func() {
		done <- e.call(a, fmt.Sprintf(`{"op":"protect_execute","plan":%q,"dry_run":true}`, pl["plan"]))
	}()
	<-started
	wantErr(t, e.call(b, `{"op":"protect_restore","record":"0123456789abcdef","dry_run":false}`), CodeBusy)
	if n := e.fe.count("protect_restore"); n != 0 {
		t.Errorf("the engine restored %d times during a run", n)
	}
	close(release)
	wantType(t, <-done, "protect_execute_done")
	wantType(t, e.call(b, `{"op":"protect_restore","record":"0123456789abcdef","dry_run":false}`), "protect_restore_done")
}

// The limit of time keeps the findings of a root scan and says that the check
// was not whole. A person's cancel still drops it.
func TestHelperScanOutOfTimeKeepsTheFindings(t *testing.T) {
	e := newEnv(t)
	e.fe.pscan = func(ctx context.Context, _ root.Person, _ scan.Ignorer, _ func(scan.Progress)) (string, scan.Result, error) {
		<-ctx.Done()
		return "ps-1", scan.Result{Cancelled: true, Verdict: scan.VerdictFound,
			Findings: []scan.Finding{{ID: "0123456789abcdef", Path: "/Library/x"}}}, nil
	}
	e.start(func(c *Config) { c.ScanTimeout = 30 * time.Millisecond })
	r, events, err := e.dial(502).Call([]byte(`{"op":"protect_scan"}`))
	if err != nil {
		t.Fatal(err)
	}
	done := parse(t, r)
	wantType(t, done, "protect_scan_done")
	if done["verdict"] != string(scan.VerdictIncomplete) || len(events) != 1 {
		t.Errorf("%v with %d findings", done["verdict"], len(events))
	}
}

// A scan that was cancelled before its time ran out keeps nothing.
func TestHelperScanThatWasCancelledStaysCancelled(t *testing.T) {
	e := newEnv(t)
	e.fe.pscan = func(context.Context, root.Person, scan.Ignorer, func(scan.Progress)) (string, scan.Result, error) {
		return "ps-1", scan.Result{Cancelled: true, Findings: []scan.Finding{{ID: "0123456789abcdef", Path: "/Library/x"}}}, nil
	}
	e.start()
	wantErr(t, e.call(e.dial(502), `{"op":"protect_scan"}`), CodeCancelled)
}
