//go:build preentest

package engine

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gitlab.com/koushamad/preen/core/executor"
	"gitlab.com/koushamad/preen/core/plan"
	"gitlab.com/koushamad/preen/core/scanner"
)

// newFilesEngine is an engine whose clock is a hundred days ahead of the files
// the test makes, so that nothing is recent but what a test wants to be.
func newFilesEngine(t *testing.T) *Engine {
	t.Helper()
	f := newFakes()
	s := f.seams()
	s.now = func() time.Time { return time.Now().Add(100 * 24 * time.Hour) }
	e, err := build(Options{RecordsDir: filepath.Join(t.TempDir(), "records")}, s)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func scanFilesItems(t *testing.T, e *Engine) (*scanner.Session, map[string]scanner.Item) {
	t.Helper()
	sess, err := e.ScanWith(context.Background(), []string{"files"}, scanOpts(""), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	m := map[string]scanner.Item{}
	for _, it := range sess.Items() {
		m[filepath.Base(it.Path)] = it
	}
	return sess, m
}

func TestFilesScanPlanAndRunMoveToTheTrashAndNeverDelete(t *testing.T) {
	defer SetAllowNotReadyForTest(true)()
	noSpotlight(t)
	home := fakeHome(t)
	bigFile(t, filepath.Join(home, "Movies", "a.mov"))
	bigFile(t, filepath.Join(home, "Movies", "b.mov"))
	e := newFilesEngine(t)
	sess, items := scanFilesItems(t, e)
	if len(items) != 2 {
		t.Fatalf("items %v", items)
	}
	// A run chosen as "delete permanently": the Files items still go to the Trash.
	p, err := e.Plan(plan.Request{Session: sess.ID(), Items: []string{items["a.mov"].ID, items["b.mov"].ID}, Removal: plan.RemovalDeletePermanently})
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Accepted) != 2 || len(p.Rejected) != 0 {
		t.Fatalf("accepted %d, rejected %+v", len(p.Accepted), p.Rejected)
	}
	for _, a := range p.Accepted {
		if a.Action != plan.ActionTrash {
			t.Errorf("%s: action %s", a.Item.Path, a.Action)
		}
	}
	zero := 0
	var got []executor.Result
	out, err := e.ExecuteWith(context.Background(), p.ID, false, ExecuteOptions{Removal: plan.RemovalDeletePermanently, ConfirmedPermanent: &zero},
		func(r executor.Result) { got = append(got, r) })
	if err != nil {
		t.Fatal(err)
	}
	if out.Summary.Trashed != 2 || out.Summary.Deleted != 0 || out.Summary.DeletedPermanently != 0 {
		t.Errorf("summary %+v", out.Summary)
	}
	for _, r := range got {
		if r.State != executor.Trashed || exists(r.Path) || !exists(r.TrashedTo) {
			t.Errorf("%+v", r)
		}
	}
}

// Who has an item open is asked at the plan and again right before the move; a
// file opened after the plan is refused and stays where it is.
func TestFilesOpenIsAskedAtThePlanAndAgainAtTheRun(t *testing.T) {
	defer SetAllowNotReadyForTest(true)()
	noSpotlight(t)
	home := fakeHome(t)
	bigFile(t, filepath.Join(home, "a.mov"))
	bigFile(t, filepath.Join(home, "b.mov"))
	var held map[string]string // base name -> app
	calls := 0
	defer SetOpenForTest(func(_ context.Context, targets []scanner.OpenTarget) []scanner.OpenState {
		calls++
		out := make([]scanner.OpenState, len(targets))
		for i, tg := range targets {
			out[i].By = held[filepath.Base(tg.Paths[0])]
		}
		return out
	})()
	e := newFilesEngine(t)
	sess, items := scanFilesItems(t, e) // lookup 1: the scan
	held = map[string]string{"a.mov": "Preview"}
	p, err := e.Plan(plan.Request{Session: sess.ID(), Items: []string{items["a.mov"].ID, items["b.mov"].ID}}) // lookup 2
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Accepted) != 1 || p.Accepted[0].Item.ID != items["b.mov"].ID || len(p.Rejected) != 1 ||
		p.Rejected[0].Reason != plan.ReasonFileOpen || !strings.Contains(p.Rejected[0].Detail, "Preview") {
		t.Fatalf("plan %+v", p)
	}
	held = map[string]string{"b.mov": "Final Cut Pro"} // opened after the plan
	var got []executor.Result
	out, err := e.ExecuteWith(context.Background(), p.ID, false, ExecuteOptions{}, func(r executor.Result) { got = append(got, r) }) // lookup 3
	if err != nil {
		t.Fatal(err)
	}
	if calls != 3 || len(got) != 1 || got[0].State != executor.Skipped || got[0].Reason != executor.ReasonFileOpen || out.Summary.Trashed != 0 {
		t.Errorf("calls %d, results %+v", calls, got)
	}
	if !exists(filepath.Join(home, "b.mov")) {
		t.Error("the file that was opened is gone")
	}
}

// 25 or more items need the person's count, carried by the plan request. Without
// it the run is refused, the plan is spent and nothing moves.
func TestFilesPlanOf25ItemsNeedsTheCount(t *testing.T) {
	defer SetAllowNotReadyForTest(true)()
	noSpotlight(t)
	home := fakeHome(t)
	for i := 0; i < 25; i++ {
		bigFile(t, filepath.Join(home, "many", fmt.Sprintf("f%02d.bin", i)))
	}
	e := newFilesEngine(t)
	sess, _ := scanFilesItems(t, e)
	var ids []string
	for _, it := range sess.Items() {
		ids = append(ids, it.ID)
	}
	if len(ids) != 25 {
		t.Fatalf("%d items", len(ids))
	}
	plan1, err := e.Plan(plan.Request{Session: sess.ID(), Items: ids})
	if err != nil || plan1.Files == nil || !plan1.Files.CountRequired || plan1.Files.CountNeeded != 25 {
		t.Fatalf("%v %+v", err, plan1.Files)
	}
	// A dry run needs no count.
	dry, err := e.Plan(plan.Request{Session: sess.ID(), Items: ids})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.ExecuteWith(context.Background(), dry.ID, true, ExecuteOptions{}, nil); err != nil {
		t.Errorf("dry run: %v", err)
	}
	// A real run without it is refused before anything moves; the plan is spent.
	_, err = e.ExecuteWith(context.Background(), plan1.ID, false, ExecuteOptions{}, nil)
	if !errors.Is(err, ErrCountMismatch) {
		t.Fatalf("error %v", err)
	}
	if _, err := e.ExecuteWith(context.Background(), plan1.ID, false, ExecuteOptions{}, nil); !errors.Is(err, plan.ErrPlanUsed) {
		t.Errorf("a second try: %v", err)
	}
	for _, it := range sess.Items() {
		if !exists(it.Path) {
			t.Fatalf("%s moved", it.Path)
		}
	}
	// A wrong count is refused the same way.
	n := 24
	wrong, err := e.Plan(plan.Request{Session: sess.ID(), Items: ids, ConfirmedCount: &n})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.ExecuteWith(context.Background(), wrong.ID, false, ExecuteOptions{}, nil); !errors.Is(err, ErrCountMismatch) {
		t.Errorf("wrong count: %v", err)
	}
	// The right one runs.
	n = 25
	right, err := e.Plan(plan.Request{Session: sess.ID(), Items: ids, ConfirmedCount: &n})
	if err != nil {
		t.Fatal(err)
	}
	out, err := e.ExecuteWith(context.Background(), right.ID, false, ExecuteOptions{}, nil)
	if err != nil || out.Summary.Trashed != 25 {
		t.Fatalf("%v %+v", err, out.Summary)
	}
	for _, it := range sess.Items() {
		if exists(it.Path) {
			t.Errorf("%s was not moved", it.Path)
		}
	}
}
