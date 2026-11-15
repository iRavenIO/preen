//go:build preentest

package engine

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"gitlab.com/koushamad/preen/core/catalogue"
	"gitlab.com/koushamad/preen/core/executor"
	"gitlab.com/koushamad/preen/core/owner"
	"gitlab.com/koushamad/preen/core/paths"
	"gitlab.com/koushamad/preen/core/plan"
	"gitlab.com/koushamad/preen/core/records"
	"gitlab.com/koushamad/preen/core/scanner"
	"gitlab.com/koushamad/preen/core/trash"
)

func fakeHome(t *testing.T) string {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(paths.SetRootForTest(home))
	return home
}

func put(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func exists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

// fakes counts the owner checks and says which owners run.
type fakes struct {
	mu        sync.Mutex
	running   map[string]bool
	snapshots int // process snapshots taken for plans
	scanSnaps int // process snapshots taken for scans
	scanErr   error
	names     map[string]string // display names of running owners
	planCalls int               // owner questions answered for plans
	execCalls int
	snapErr   error
}

func (f *fakes) ask(o []string) (bool, string, error) {
	for _, x := range o {
		if f.running[x] {
			return true, x, nil
		}
	}
	return false, "", nil
}

func (f *fakes) seams() seams {
	return seams{
		trash: trash.Default(),
		now:   func() time.Time { return time.Now() },
		scanOwners: func() (scanner.OwnerCheck, error) {
			f.mu.Lock()
			f.scanSnaps++
			f.mu.Unlock()
			if f.scanErr != nil {
				return scanner.OwnerCheck{}, f.scanErr
			}
			return scanner.OwnerCheck{Running: f.ask, Name: func(o string) string { return f.names[o] }}, nil
		},
		planOwners: func() (scanner.OwnerCheck, error) {
			f.mu.Lock()
			f.snapshots++
			f.mu.Unlock()
			if f.snapErr != nil {
				return scanner.OwnerCheck{}, f.snapErr
			}
			return scanner.OwnerCheck{
				Running: func(o []string) (bool, string, error) {
					f.mu.Lock()
					f.planCalls++
					f.mu.Unlock()
					return f.ask(o)
				},
				Name: func(o string) string { return f.names[o] },
			}, nil
		},
		execOwners: func(o []string) (bool, string, error) {
			f.mu.Lock()
			f.execCalls++
			f.mu.Unlock()
			return f.ask(o)
		},
	}
}

func newEngine(t *testing.T, f *fakes) *Engine {
	t.Helper()
	e, err := build(Options{RecordsDir: filepath.Join(t.TempDir(), "records")}, f.seams())
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func newFakes() *fakes { return &fakes{running: map[string]bool{}, names: map[string]string{}} }

func byPath(items []scanner.Item) map[string]scanner.Item {
	m := map[string]scanner.Item{}
	for _, it := range items {
		m[it.Path] = it
	}
	return m
}

func TestNewLoadsBuiltInCatalogue(t *testing.T) {
	fakeHome(t)
	e, err := New(Options{RecordsDir: filepath.Join(t.TempDir(), "r")})
	if err != nil {
		t.Fatal(err)
	}
	if len(e.Catalogue().Module("cleanup")) == 0 {
		t.Error("no cleanup entries")
	}
	if e.Records() == nil {
		t.Error("no records")
	}
}

func TestDefaultRecordsDirIsInTheHome(t *testing.T) {
	home := fakeHome(t)
	if _, err := New(Options{}); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(filepath.Join(home, "Library/Application Support/preen")); err != nil || !fi.IsDir() {
		t.Errorf("records folder missing in the fake home: %v", err)
	}
}

func TestScanPlanExecuteRoundTripMatchesLog(t *testing.T) {
	home := fakeHome(t)
	put(t, filepath.Join(home, "Library/Caches/plaincache/f"), "cache data")
	put(t, filepath.Join(home, "Library/Caches/com.example.tool/f"), "owned")
	put(t, filepath.Join(home, "Library/Caches/com.example.busy/f"), "busy")
	put(t, filepath.Join(home, "Library/Logs/oldlog"), "log")
	put(t, filepath.Join(home, "Documents/keep.txt"), "keep")
	f := newFakes()
	f.running["com.example.busy"] = true
	e := newEngine(t, f)

	var streamed []scanner.Item
	sess, err := e.Scan(context.Background(), []string{"cleanup"}, func(it scanner.Item) { streamed = append(streamed, it) })
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := e.Session(sess.ID()); !ok || got != sess {
		t.Fatal("session not registered")
	}
	items := byPath(sess.Items())
	if len(items) != len(streamed) || len(items) < 4 {
		t.Fatalf("items %d, streamed %d", len(items), len(streamed))
	}
	var ids []string
	for _, it := range sess.Items() {
		ids = append(ids, it.ID)
	}
	p, err := e.Plan(plan.Request{Session: sess.ID(), Items: ids})
	if err != nil {
		t.Fatal(err)
	}
	if f.snapshots != 1 {
		t.Errorf("%d process snapshots for one plan, want 1", f.snapshots)
	}
	rejectedBusy := false
	for _, r := range p.Rejected {
		if r.Path == filepath.Join(home, "Library/Caches/com.example.busy") && r.Reason == plan.ReasonOwnerRunning {
			rejectedBusy = true
		}
	}
	if !rejectedBusy {
		t.Errorf("the busy item was not rejected at plan time: %+v", p.Rejected)
	}
	if len(p.Accepted) != 3 {
		t.Fatalf("accepted %d, want 3: %+v", len(p.Accepted), p.Accepted)
	}

	// A dry run uses the plan up; a second plan does the real run.
	var dry []executor.Result
	if _, err := e.Execute(context.Background(), p.ID, true, func(r executor.Result) { dry = append(dry, r) }); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Execute(context.Background(), p.ID, false, nil); !errors.Is(err, plan.ErrPlanUsed) {
		t.Fatalf("second Execute err = %v, want ErrPlanUsed", err)
	}
	if !exists(filepath.Join(home, "Library/Caches/plaincache/f")) {
		t.Fatal("the dry run removed something")
	}

	p2, err := e.Plan(plan.Request{Session: sess.ID(), Items: ids})
	if err != nil {
		t.Fatal(err)
	}
	var real []executor.Result
	sum, err := e.Execute(context.Background(), p2.ID, false, func(r executor.Result) { real = append(real, r) })
	if err != nil {
		t.Fatal(err)
	}
	if sum.Deleted != 3 || sum.Failed != 0 {
		t.Errorf("summary = %+v", sum)
	}
	for _, rel := range []string{"Library/Caches/plaincache", "Library/Caches/com.example.tool", "Library/Logs/oldlog"} {
		if exists(filepath.Join(home, rel)) {
			t.Errorf("%s remains", rel)
		}
	}
	for _, rel := range []string{"Library/Caches/com.example.busy/f", "Documents/keep.txt"} {
		if !exists(filepath.Join(home, rel)) {
			t.Errorf("%s was removed", rel)
		}
	}

	var lines []records.Record
	asked := 0
	if err := e.Records().ReadLog(func(r records.Record) error {
		if r.State == records.Asked { // written before each real delete
			asked++
			return nil
		}
		lines = append(lines, r)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if asked != 3 {
		t.Errorf("asked lines = %d, want 3 (one per real delete)", asked)
	}
	all := append(append([]executor.Result{}, dry...), real...)
	if len(lines) != len(all) || len(all) != 6 {
		t.Fatalf("log lines %d, results %d", len(lines), len(all))
	}
	for i, r := range all {
		l := lines[i]
		wantPlan := p.ID
		if i >= len(dry) {
			wantPlan = p2.ID
		}
		if l.Item != r.ItemID || l.Path != r.Path || l.Rule != r.RuleID || string(l.State) != string(r.State) ||
			l.Reason != r.Reason || l.Bytes != r.Bytes || l.DryRun != r.DryRun || l.Plan != wantPlan || l.Session != sess.ID() {
			t.Errorf("line %d = %+v, result %+v", i, l, r)
		}
	}
	// One fresh owner check per item that has owners, in both runs.
	withOwners := 0
	for _, a := range p.Accepted {
		if len(a.Item.Owners) > 0 {
			withOwners++
		}
	}
	if withOwners == 0 || f.execCalls != 2*withOwners {
		t.Errorf("executor owner checks = %d, want %d", f.execCalls, 2*withOwners)
	}
}

func TestUnknownPlan(t *testing.T) {
	fakeHome(t)
	e := newEngine(t, newFakes())
	if _, err := e.Execute(context.Background(), "nope", false, nil); !errors.Is(err, plan.ErrUnknownPlan) {
		t.Fatalf("err = %v", err)
	}
}

func TestSnapshotFailureRejectsItemsWithOwners(t *testing.T) {
	home := fakeHome(t)
	put(t, filepath.Join(home, "Library/Caches/com.example.tool/f"), "x")
	put(t, filepath.Join(home, "Library/Logs/plainlog"), "x")
	f := newFakes()
	f.snapErr = errors.New("no processes")
	e := newEngine(t, f)
	sess, _ := e.Scan(context.Background(), []string{"cleanup"}, nil)
	var ids []string
	for _, it := range sess.Items() {
		ids = append(ids, it.ID)
	}
	p, err := e.Plan(plan.Request{Session: sess.ID(), Items: ids})
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Rejected) != 1 || p.Rejected[0].Reason != plan.ReasonOwnerUnknown {
		t.Errorf("rejected = %+v", p.Rejected)
	}
}

func TestScanMarksBlockedItemsAndPlanSaysQuitTheApp(t *testing.T) {
	home := fakeHome(t)
	put(t, filepath.Join(home, "Library/Caches/com.example.busy/f"), "busy")
	put(t, filepath.Join(home, "Library/Caches/com.example.idle/f"), "idle")
	put(t, filepath.Join(home, "Library/Caches/plain/f"), "plain")
	f := newFakes()
	f.running["com.example.busy"] = true
	f.names["com.example.busy"] = "Busy App"
	e := newEngine(t, f)
	sess, p := makePlan(t, e)
	if f.scanSnaps != 1 {
		t.Errorf("%d process snapshots for one scan, want 1", f.scanSnaps)
	}
	items := byPath(sess.Items())
	busy := items[filepath.Join(home, "Library/Caches/com.example.busy")]
	if busy.Blocked != scanner.BlockedOwnerRunning || busy.BlockedBy != "Busy App" || busy.Preselected {
		t.Errorf("busy = %+v", busy)
	}
	for _, n := range []string{"com.example.idle", "plain"} {
		if it := items[filepath.Join(home, "Library/Caches", n)]; it.Blocked != "" || !it.Preselected {
			t.Errorf("%s = %+v", n, it)
		}
	}
	if len(p.Rejected) != 1 || p.Rejected[0].Reason != plan.ReasonOwnerRunning ||
		p.Rejected[0].Detail != "quit Busy App to clean (com.example.busy is running)" {
		t.Errorf("rejected = %+v", p.Rejected)
	}
}

func TestScanSnapshotFailureMarksItemsWithOwnersUnknown(t *testing.T) {
	home := fakeHome(t)
	put(t, filepath.Join(home, "Library/Caches/com.example.tool/f"), "x")
	put(t, filepath.Join(home, "Library/Logs/plainlog"), "x")
	f := newFakes()
	f.scanErr = errors.New("no processes")
	e := newEngine(t, f)
	sess, err := e.Scan(context.Background(), []string{"cleanup"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range sess.Items() {
		want := ""
		if len(it.Owners) > 0 {
			want = scanner.BlockedOwnerUnknown
		}
		if it.Blocked != want || (want != "" && it.Preselected) {
			t.Errorf("%s: %+v", it.Path, it)
		}
	}
}

func TestTestBuildNeverReadsTheRealProcessList(t *testing.T) {
	home := fakeHome(t)
	put(t, filepath.Join(home, "Library/Caches/com.example.tool/f"), "x")
	restore := SetRunningForTest(map[string]string{"com.example.tool": "Tool"})
	defer restore()
	e, err := New(Options{RecordsDir: filepath.Join(t.TempDir(), "r")})
	if err != nil {
		t.Fatal(err)
	}
	sess, err := e.Scan(context.Background(), []string{"cleanup"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	it := sess.Items()[0]
	if it.Blocked != scanner.BlockedOwnerRunning || it.BlockedBy != "Tool" {
		t.Errorf("item = %+v", it)
	}
	restore()
	sess, _ = e.Scan(context.Background(), []string{"cleanup"}, nil)
	if it := sess.Items()[0]; it.Blocked != "" {
		t.Errorf("after restore: %+v", it)
	}
}

// makePlan scans the fake home and plans every item.
func makePlan(t *testing.T, e *Engine) (*scanner.Session, *plan.Plan) {
	t.Helper()
	sess, err := e.Scan(context.Background(), []string{"cleanup"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, it := range sess.Items() {
		ids = append(ids, it.ID)
	}
	p, err := e.Plan(plan.Request{Session: sess.ID(), Items: ids})
	if err != nil {
		t.Fatal(err)
	}
	return sess, p
}

func TestExecuteDuringScanOfSameModuleIsBusyAndKeepsPlan(t *testing.T) {
	home := fakeHome(t)
	put(t, filepath.Join(home, "Library/Caches/c1/f"), "x")
	e := newEngine(t, newFakes())
	_, p := makePlan(t, e)

	inScan, release := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	var once sync.Once
	go func() {
		_, err := e.Scan(context.Background(), []string{"cleanup"}, func(scanner.Item) {
			once.Do(func() { close(inScan) })
			<-release
		})
		done <- err
	}()
	<-inScan
	if _, err := e.Execute(context.Background(), p.ID, false, nil); !errors.Is(err, ErrBusy) {
		t.Fatalf("Execute during a scan: err = %v, want ErrBusy", err)
	}
	if !exists(filepath.Join(home, "Library/Caches/c1/f")) {
		t.Error("item removed while busy")
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	// The plan was not used up.
	sum, err := e.Execute(context.Background(), p.ID, false, nil)
	if err != nil {
		t.Fatalf("Execute after the scan: %v", err)
	}
	if sum.Deleted != 1 {
		t.Errorf("summary = %+v", sum)
	}
}

func TestScanAndSecondExecuteDuringExecuteAreBusy(t *testing.T) {
	home := fakeHome(t)
	put(t, filepath.Join(home, "Library/Caches/c1/f"), "x")
	put(t, filepath.Join(home, "Library/Caches/c2/f"), "x")
	e := newEngine(t, newFakes())
	_, p1 := makePlan(t, e)
	_, p2 := makePlan(t, e)

	inRun, release := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	var once sync.Once
	go func() {
		_, err := e.Execute(context.Background(), p1.ID, false, func(executor.Result) {
			once.Do(func() { close(inRun) })
			<-release
		})
		done <- err
	}()
	<-inRun
	if _, err := e.Scan(context.Background(), []string{"cleanup"}, nil); !errors.Is(err, ErrBusy) {
		t.Errorf("Scan during Execute: err = %v, want ErrBusy", err)
	}
	if _, err := e.Execute(context.Background(), p2.ID, false, nil); !errors.Is(err, ErrBusy) {
		t.Errorf("second Execute during Execute: err = %v, want ErrBusy", err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	// Idle again: the second plan was kept, and a scan is allowed.
	if _, err := e.Scan(context.Background(), []string{"cleanup"}, nil); err != nil {
		t.Errorf("Scan after Execute: %v", err)
	}
	if _, err := e.Execute(context.Background(), p2.ID, true, nil); err != nil {
		t.Errorf("Execute after Execute: %v", err)
	}
}

func TestScanOfUnknownModuleLeavesEngineIdle(t *testing.T) {
	fakeHome(t)
	e := newEngine(t, newFakes())
	if _, err := e.Scan(context.Background(), []string{"nope"}, nil); err == nil || errors.Is(err, ErrBusy) {
		t.Fatalf("err = %v, want an unknown module error", err)
	}
	if len(e.scanning) != 0 {
		t.Errorf("scanning = %v", e.scanning)
	}
}

func TestExecuteDoesNotTouchWhatWasNotPlanned(t *testing.T) {
	home := fakeHome(t)
	put(t, filepath.Join(home, "Library/Caches/c1/f"), "x")
	put(t, filepath.Join(home, "Library/Caches/c2/f"), "y")
	e := newEngine(t, newFakes())
	sess, err := e.Scan(context.Background(), []string{"cleanup"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	items := byPath(sess.Items())
	p, err := e.Plan(plan.Request{Session: sess.ID(), Items: []string{items[filepath.Join(home, "Library/Caches/c1")].ID}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.Execute(context.Background(), p.ID, false, nil); err != nil {
		t.Fatal(err)
	}
	if exists(filepath.Join(home, "Library/Caches/c1")) || !exists(filepath.Join(home, "Library/Caches/c2/f")) {
		t.Error("the wrong items were removed")
	}
}

// runLines returns the run lines of the log.
func runLines(t *testing.T, e *Engine) []records.Run {
	t.Helper()
	var out []records.Run
	err := e.Records().ReadEntries(func(en records.Entry) error {
		if en.Run != nil {
			out = append(out, *en.Run)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestRealRunWritesOneRunLineAndDryRunNone(t *testing.T) {
	home := fakeHome(t)
	put(t, filepath.Join(home, "Library/Caches/plaincache/f"), "cache data")
	put(t, filepath.Join(home, "Library/Logs/oldlog"), "log")
	f := newFakes()
	s := f.seams()
	var calls int64
	s.free = func() (int64, error) {
		calls++
		return 1000 * calls, nil
	}
	e, err := build(Options{RecordsDir: filepath.Join(t.TempDir(), "records")}, s)
	if err != nil {
		t.Fatal(err)
	}
	sess, err := e.Scan(context.Background(), []string{"cleanup"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, it := range sess.Items() {
		ids = append(ids, it.ID)
	}
	dryPlan, err := e.Plan(plan.Request{Session: sess.ID(), Items: ids})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.Execute(context.Background(), dryPlan.ID, true, nil); err != nil {
		t.Fatal(err)
	}
	if got := runLines(t, e); len(got) != 0 || calls != 0 {
		t.Fatalf("dry run wrote %d run lines and measured %d times", len(got), calls)
	}

	p, err := e.Plan(plan.Request{Session: sess.ID(), Items: ids})
	if err != nil {
		t.Fatal(err)
	}
	out, err := e.ExecuteMeasured(context.Background(), p.ID, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	sum := out.Summary
	got := runLines(t, e)
	if len(got) != 1 {
		t.Fatalf("%d run lines, want 1", len(got))
	}
	if out.FreeBefore == nil || got[0].FreeBefore == nil || *out.FreeBefore != *got[0].FreeBefore ||
		out.FreeAfter == nil || got[0].FreeAfter == nil || *out.FreeAfter != *got[0].FreeAfter {
		t.Errorf("outcome free space %v -> %v differs from the log line %v -> %v",
			out.FreeBefore, out.FreeAfter, got[0].FreeBefore, got[0].FreeAfter)
	}
	r := got[0]
	if r.Plan != p.ID || r.Session != sess.ID() || r.Kind != "run" ||
		r.Deleted != sum.Deleted || r.Trashed != sum.Trashed || r.Skipped != sum.Skipped || r.Failed != sum.Failed ||
		r.FreedBytes != sum.FreedBytes || r.TrashedBytes != sum.TrashedBytes {
		t.Errorf("run line = %+v, summary %+v", r, sum)
	}
	if r.Deleted == 0 {
		t.Errorf("nothing was deleted: %+v", r)
	}
	if r.FreeBefore == nil || *r.FreeBefore != 1000 || r.FreeAfter == nil || *r.FreeAfter != 2000 {
		t.Errorf("free space = %v -> %v, want 1000 -> 2000", r.FreeBefore, r.FreeAfter)
	}
}

func TestRunLineOmitsWhatCannotBeMeasured(t *testing.T) {
	home := fakeHome(t)
	put(t, filepath.Join(home, "Library/Logs/oldlog"), "log")
	s := newFakes().seams()
	s.free = func() (int64, error) { return 0, errors.New("no volume") }
	e, err := build(Options{RecordsDir: filepath.Join(t.TempDir(), "records")}, s)
	if err != nil {
		t.Fatal(err)
	}
	sess, err := e.Scan(context.Background(), []string{"cleanup"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, it := range sess.Items() {
		ids = append(ids, it.ID)
	}
	p, err := e.Plan(plan.Request{Session: sess.ID(), Items: ids})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.Execute(context.Background(), p.ID, false, nil); err != nil {
		t.Fatal(err)
	}
	got := runLines(t, e)
	if len(got) != 1 || got[0].FreeBefore != nil || got[0].FreeAfter != nil {
		t.Errorf("run lines = %+v", got)
	}
}

// The scanner gets its tool lists through the engine's seam.
func TestListSeamReachesTheScanner(t *testing.T) {
	fakeHome(t)
	f := newFakes()
	var calls []string
	s := f.seams()
	s.list = func(_ context.Context, tl catalogue.Tool, name string) ([]owner.Record, error) {
		calls = append(calls, tl.ID+"/"+name)
		return nil, errors.New("fake tool is down")
	}
	e, err := build(Options{RecordsDir: filepath.Join(t.TempDir(), "records")}, s)
	if err != nil {
		t.Fatal(err)
	}
	sess, err := e.scanner.Scan(context.Background(), []string{"ai-models"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(calls) != 1 || calls[0] != "ollama/models" {
		t.Errorf("list calls %v", calls)
	}
	failed := false
	for _, n := range sess.Notes() {
		failed = failed || (n.RuleID == "ai.ollama.models" && n.Reason == scanner.ReasonToolFailed)
	}
	if !failed {
		t.Errorf("no tool-failed note: %+v", sess.Notes())
	}
	// The module is ready, so the engine scans it too. (The ready flag itself
	// is covered by the catalogue tests with a test catalogue.)
	if _, err := e.Scan(context.Background(), []string{"ai-models"}, nil); err != nil {
		t.Errorf("Engine.Scan refuses a ready module: %v", err)
	}
	if _, err := e.Scan(context.Background(), []string{"nosuchmodule"}, nil); err == nil {
		t.Error("Engine.Scan accepts an unknown module")
	}

	// With no seam the real list is used: nothing is replaced.
	e2, err := build(Options{RecordsDir: filepath.Join(t.TempDir(), "records2")}, f.seams())
	if err != nil {
		t.Fatal(err)
	}
	if e2.scanner.List != nil {
		t.Error("a list seam appeared without being set")
	}
}
