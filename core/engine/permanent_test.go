//go:build preentest

package engine

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"gitlab.com/koushamad/preen/core/apps"
	"gitlab.com/koushamad/preen/core/paths"
	"gitlab.com/koushamad/preen/core/plan"
	"gitlab.com/koushamad/preen/core/records"
	"gitlab.com/koushamad/preen/core/scanner"
)

const playwrightRule = "developer.editors.playwright"

// permFix is an engine over a fake home with one flagged item (the Playwright
// cache) and one plain Trash item (Maven would be flagged, so the Xcode archive
// stands in for a review item that is not).
type permFix struct {
	t       *testing.T
	e       *Engine
	home    string
	sess    *scanner.Session
	flagged string
	plain   string
	ids     map[string]string // path -> item id
}

func newPermFix(t *testing.T) *permFix {
	home := fakeHome(t)
	flagged := filepath.Join(home, "Library/Caches/ms-playwright/chromium-1")
	plain := filepath.Join(home, "Library/Developer/Xcode/Archives/2026-01-01")
	put(t, filepath.Join(flagged, "f"), "browser")
	put(t, filepath.Join(plain, "f"), "archive")
	f := newFakes()
	e, err := build(Options{RecordsDir: filepath.Join(t.TempDir(), "records")}, f.seams())
	if err != nil {
		t.Fatal(err)
	}
	sess, err := e.scanner.Scan(context.Background(), []string{"developer"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	e.sessions.Add(sess)
	px := &permFix{t: t, e: e, home: home, sess: sess, flagged: flagged, plain: plain, ids: map[string]string{}}
	for _, it := range sess.Items() {
		px.ids[it.Path] = it.ID
	}
	if px.ids[flagged] == "" || px.ids[plain] == "" {
		t.Fatalf("scan found %v", px.ids)
	}
	return px
}

func (f *permFix) plan(removal plan.Removal, paths ...string) *plan.Plan {
	f.t.Helper()
	var ids []string
	for _, p := range paths {
		ids = append(ids, f.ids[p])
	}
	p, err := f.e.Plan(plan.Request{Session: f.sess.ID(), Items: ids, Removal: removal})
	if err != nil {
		f.t.Fatal(err)
	}
	return p
}

func intp(n int) *int { return &n }

// A run that does not say the plan's removal is refused, the plan is spent, and
// nothing is deleted. A missing removal means the Trash.
func TestExecuteRefusesAMissingOrOtherRemovalAndSpendsThePlan(t *testing.T) {
	f := newPermFix(t)
	for name, opts := range map[string]ExecuteOptions{
		"missing":              {},
		"trash":                {Removal: plan.RemovalTrash, ConfirmedPermanent: intp(1)},
		"missing with a count": {ConfirmedPermanent: intp(1)},
	} {
		t.Run(name, func(t *testing.T) {
			p := f.plan(plan.RemovalDeletePermanently, f.flagged)
			if n := p.Totals()[plan.ActionDeletePermanently].Items; n != 1 {
				t.Fatalf("the plan deletes %d permanently", n)
			}
			for _, dry := range []bool{true, false} {
				p = f.plan(plan.RemovalDeletePermanently, f.flagged)
				_, err := f.e.ExecuteWith(context.Background(), p.ID, dry, opts, nil)
				if !errors.Is(err, ErrRemovalMismatch) {
					t.Fatalf("dry %v: err = %v", dry, err)
				}
				if _, err := f.e.ExecuteWith(context.Background(), p.ID, true, ExecuteOptions{Removal: plan.RemovalDeletePermanently}, nil); !errors.Is(err, plan.ErrPlanUsed) {
					t.Errorf("the plan was not spent: %v", err)
				}
			}
			if !exists(f.flagged) {
				t.Error("deleted")
			}
		})
	}
	// A Trash plan run as permanent is a mismatch too.
	p := f.plan(plan.RemovalTrash, f.flagged)
	_, err := f.e.ExecuteWith(context.Background(), p.ID, false, ExecuteOptions{Removal: plan.RemovalDeletePermanently, ConfirmedPermanent: intp(1)}, nil)
	if !errors.Is(err, ErrRemovalMismatch) || !exists(f.flagged) {
		t.Errorf("trash plan as permanent: %v", err)
	}
	// And the old entry points still mean the Trash.
	p = f.plan(plan.RemovalDeletePermanently, f.flagged)
	if _, err := f.e.Execute(context.Background(), p.ID, true, nil); !errors.Is(err, ErrRemovalMismatch) {
		t.Errorf("Execute of a permanent plan: %v", err)
	}
}

// A real permanent run needs the engine's own count, after Take; a dry run does
// not. A wrong or missing count refuses and spends the plan.
func TestExecuteNeedsTheEnginesCountForARealPermanentRun(t *testing.T) {
	f := newPermFix(t)
	permanent := ExecuteOptions{Removal: plan.RemovalDeletePermanently}
	for name, n := range map[string]*int{"missing": nil, "zero": intp(0), "too many": intp(2)} {
		t.Run(name, func(t *testing.T) {
			p := f.plan(plan.RemovalDeletePermanently, f.flagged, f.plain)
			if got := p.Totals()[plan.ActionDeletePermanently].Items; got != 1 {
				t.Fatalf("plan deletes %d permanently", got)
			}
			o := permanent
			o.ConfirmedPermanent = n
			_, err := f.e.ExecuteWith(context.Background(), p.ID, false, o, nil)
			if !errors.Is(err, ErrConfirmMismatch) {
				t.Fatalf("err = %v", err)
			}
			if _, err := f.e.ExecuteWith(context.Background(), p.ID, true, permanent, nil); !errors.Is(err, plan.ErrPlanUsed) {
				t.Errorf("the plan was not spent: %v", err)
			}
			if !exists(f.flagged) || !exists(f.plain) {
				t.Error("something was removed")
			}
		})
	}

	// A dry run needs no count and removes nothing.
	p := f.plan(plan.RemovalDeletePermanently, f.flagged, f.plain)
	out, err := f.e.ExecuteWith(context.Background(), p.ID, true, permanent, nil)
	if err != nil || out.Summary.DeletedPermanently != 1 || !exists(f.flagged) {
		t.Fatalf("dry run: %+v %v", out.Summary, err)
	}

	// The right count runs it: the flagged item is deleted, the other one goes
	// to the Trash, and the run line says what the run was.
	p = f.plan(plan.RemovalDeletePermanently, f.flagged, f.plain)
	permanent.ConfirmedPermanent = intp(1)
	out, err = f.e.ExecuteWith(context.Background(), p.ID, false, permanent, nil)
	if err != nil {
		t.Fatal(err)
	}
	if exists(f.flagged) || exists(f.plain) {
		t.Error("an item is still in place")
	}
	if out.Summary.DeletedPermanently != 1 || out.Summary.Trashed != 1 {
		t.Errorf("summary %+v", out.Summary)
	}
	var runs []records.Run
	if err := f.e.Records().ReadEntries(func(e records.Entry) error {
		if e.Run != nil {
			runs = append(runs, *e.Run)
		}
		return nil
	}); err != nil || len(runs) != 1 || runs[0].Removal != "delete-permanently" {
		t.Errorf("run lines %+v %v", runs, err)
	}
}

// A plan with nothing to delete permanently needs no count, and a stale count of
// another number is refused all the same.
func TestExecuteOfAPermanentPlanWithNothingPermanent(t *testing.T) {
	f := newPermFix(t)
	p := f.plan(plan.RemovalDeletePermanently, f.plain)
	if n := p.Totals()[plan.ActionDeletePermanently].Items; n != 0 {
		t.Fatalf("n = %d", n)
	}
	if _, err := f.e.ExecuteWith(context.Background(), p.ID, false,
		ExecuteOptions{Removal: plan.RemovalDeletePermanently, ConfirmedPermanent: intp(3)}, nil); !errors.Is(err, ErrConfirmMismatch) {
		t.Errorf("stale count: %v", err)
	}
	p = f.plan(plan.RemovalDeletePermanently, f.plain)
	out, err := f.e.ExecuteWith(context.Background(), p.ID, false, ExecuteOptions{Removal: plan.RemovalDeletePermanently}, nil)
	if err != nil || out.Summary.Trashed != 1 {
		t.Errorf("%+v %v", out.Summary, err)
	}
	// A Trash run is unchanged and writes no removal into its run line.
	f2 := newPermFix(t)
	p = f2.plan(plan.RemovalTrash, f2.flagged)
	if _, err := f2.e.ExecuteMeasured(context.Background(), p.ID, false, nil); err != nil {
		t.Fatal(err)
	}
	_ = f2.e.Records().ReadEntries(func(e records.Entry) error {
		if e.Run != nil && e.Run.Removal != "" {
			t.Errorf("a Trash run says removal %q", e.Run.Removal)
		}
		return nil
	})
}

// The executor's question about a leftover's ids is answered from one fresh
// index of the apps: an installed app, an id that is the front of an installed
// id, an index that cannot be trusted.
func TestInstalledNowIsWiredToTheAppIndex(t *testing.T) {
	fakeHome(t)
	t.Cleanup(paths.SetSystemRootForTest(t.TempDir()))
	sys, err := paths.SystemRoot()
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"Applications", "System/Applications"} {
		if err := os.MkdirAll(filepath.Join(sys, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	put(t, filepath.Join(sys, "Applications/Helper.app/Contents/Info.plist"),
		`<?xml version="1.0"?><plist version="1.0"><dict><key>CFBundleIdentifier</key><string>com.gone.app.helper</string></dict></plist>`)
	complete := true
	t.Cleanup(apps.SetLaunchServicesForTest(func(id string) (bool, error) { return id == "com.apple.finder", nil }))
	t.Cleanup(apps.SetRunningIDsForTest(func() ([]string, bool, error) { return nil, complete, nil }))
	e := newEngine(t, newFakes())

	ask := e.installedFunc(context.Background())
	for id, want := range map[string]bool{
		"com.gone.app.helper":   true, // installed
		"com.gone.app":          true, // the front of an installed id
		"com.gone.app.helper.x": true, // behind an installed id
		"com.other.thing":       false,
	} {
		got, err := ask(id)
		if err != nil || got != want {
			t.Errorf("%s: %v, %v, want %v", id, got, err, want)
		}
	}
	complete = false
	if _, err := e.installedFunc(context.Background())("com.other.thing"); err == nil {
		t.Error("an incomplete index answered")
	}
}
