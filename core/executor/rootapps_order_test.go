//go:build preentest

package executor

import (
	"context"
	"strings"
	"testing"

	"github.com/iRavenIO/preen/core/records"
	"github.com/iRavenIO/preen/core/root"
)

// runningApp stands for an app that runs, with a daemon that runs from inside its
// bundle. It answers as the root engine does: the dry run does not ask whether the
// app runs; the real run asks after the stops; a file moves only after the bundle.
type runningApp struct {
	fakeRootApps
	running     bool
	bundleMoved bool
	ctxAlive    bool
}

func (f *runningApp) StopJobs(ctx context.Context, req root.StopRequest) (root.StopResult, error) {
	f.note("stop " + req.App)
	f.stopReqs = append(f.stopReqs, req)
	res := root.StopResult{}
	for _, l := range req.Labels {
		if req.DryRun {
			res.Steps = append(res.Steps, "stop "+l+" with launchctl bootout system/"+l)
			continue
		}
		res.Stopped = append(res.Stopped, l)
		f.running = false
	}
	return res, nil
}

func (f *runningApp) MoveBundle(ctx context.Context, req root.BundleRequest) (root.MoveResult, error) {
	f.note("bundle " + req.Path)
	f.bundleReq = append(f.bundleReq, req)
	f.ctxAlive = ctx.Err() == nil
	if req.DryRun {
		return root.MoveResult{Restorable: true, Entries: 10, Bytes: 100, Steps: []string{"after the jobs of the app are stopped and the app is quit, check again that nothing of the app runs"}}, nil
	}
	if f.running {
		return root.MoveResult{}, &root.MoveError{State: root.StateRefused, Reason: root.ReasonAppRunning, Detail: "a program of the app runs"}
	}
	f.bundleMoved = true
	return root.MoveResult{TrashedTo: "/Users/person/.Trash/app", ID: strings.Repeat("b", 32), Restorable: true, Entries: 10, Bytes: 100}, nil
}

func (f *runningApp) MovePart(ctx context.Context, req root.PartRequest) (root.MoveResult, error) {
	f.note("part " + req.Path)
	f.partReqs = append(f.partReqs, req)
	if !req.DryRun && !f.bundleMoved {
		return root.MoveResult{}, &root.MoveError{State: root.StateRefused, Reason: root.ReasonBundleNotMoved, Detail: "this run did not move the bundle"}
	}
	return root.MoveResult{TrashedTo: "/Users/person/.Trash/part", ID: strings.Repeat("c", 32), Restorable: true, Entries: 1}, nil
}

// An app that runs, with a daemon that runs from inside
// its bundle. The plan is accepted (the dry run does not ask whether the app
// runs), and the real run goes stops, bundle, plist, support folder, in that
// order, with the bundle's path and the stops handed to the files.
func TestRootExecutorAnAppThatRunsIsStoppedThenMovedThenItsFiles(t *testing.T) {
	zb := rootAppBundle("zb", "Zoom", "us.zoom.xos", "k1", "us.zoom.ZoomDaemon")
	zd := rootAppPart("zd", "apps.system-part.daemon", "/Library/LaunchDaemons/us.zoom.ZoomDaemon.plist", "us.zoom.xos", "k1")
	zs := rootAppPart("zs", "apps.system-part.support", "/Library/Application Support/us.zoom.xos", "us.zoom.xos", "k1")
	build := func() *runningApp { return &runningApp{running: true} }

	dry := build()
	got, _, _ := runRootApps(t, dry, trashPlan(zb, zd, zs), true)
	for _, r := range got {
		want(t, r, Trashed, "")
	}
	rb := resultsByID(got)["zb"]
	for _, w := range []string{"bootout system/us.zoom.ZoomDaemon", "check again that nothing of the app runs"} {
		if !strings.Contains(rb.Detail, w) {
			t.Errorf("the dry run's detail lacks %q: %q", w, rb.Detail)
		}
	}

	real := build()
	got, sum, _ := runRootApps(t, real, trashPlan(zb, zd, zs), false)
	for _, r := range got {
		want(t, r, Trashed, "")
	}
	if strings.Join(real.calls, "|") != "stop us.zoom.xos|bundle /Applications/Zoom.app|part /Library/LaunchDaemons/us.zoom.ZoomDaemon.plist|part /Library/Application Support/us.zoom.xos" {
		t.Errorf("calls %v", real.calls)
	}
	if sum.Trashed != 3 {
		t.Errorf("summary %+v", sum)
	}
	if d := resultsByID(got)["zb"].Detail; !strings.Contains(d, "stopped as administrator: us.zoom.ZoomDaemon") || !strings.Contains(d, "start again at the next restart") {
		t.Errorf("the bundle's detail does not say what was stopped: %q", d)
	}
	pr := real.partReqs[0]
	if pr.AppPath != "/Applications/Zoom.app" || strings.Join(pr.Stops, ",") != "us.zoom.ZoomDaemon" {
		t.Errorf("part request %+v", pr)
	}
	if !real.ctxAlive {
		t.Error("the bundle was moved with a context that was already cancelled")
	}
}

// When the second stop fails, the first job stays stopped and the bundle's
// result says so.
func TestRootExecutorASecondStopThatFailsReportsTheFirst(t *testing.T) {
	m := &stopTwo{}
	zb := rootAppBundle("zb", "Zoom", "us.zoom.xos", "k1", "a.job", "b.job")
	got, _, _ := runRootApps(t, m, trashPlan(zb), false)
	r := resultsByID(got)["zb"]
	want(t, r, Failed, ReasonStopFailed)
	if !strings.Contains(r.Detail, "stopped as administrator: a.job") {
		t.Errorf("detail %q", r.Detail)
	}
}

type stopTwo struct{ fakeRootApps }

func (f *stopTwo) StopJobs(ctx context.Context, req root.StopRequest) (root.StopResult, error) {
	return root.StopResult{Stopped: []string{"a.job"}}, &root.MoveError{State: root.StateFailed, Reason: root.ReasonStopFailed, Detail: "b.job was not stopped"}
}

// A bundle that went to the Trash without the move finishing says so in the
// words of its files.
func TestRootExecutorAHalfMovedBundleIsToldAsOne(t *testing.T) {
	m := &fakeRootApps{bundleErr: map[string]error{"us.zoom.xos": &root.MoveError{State: root.StateFailed, Reason: root.ReasonNotGiven, Detail: "not given"}}}
	zb := rootAppBundle("zb", "Zoom", "us.zoom.xos", "k1")
	zs := rootAppPart("zs", "apps.system-part.support", "/Library/Application Support/us.zoom.xos", "us.zoom.xos", "k1")
	// The fake answers a failure with no place; give it one through a wrapper.
	w := &halfMoved{fakeRootApps: m}
	got, _, _ := runRootApps(t, w, trashPlan(zb, zs), false)
	r := resultsByID(got)
	want(t, r["zs"], Skipped, ReasonAppIncomplete)
	if !strings.Contains(r["zs"].Detail, "the move of the bundle did not finish and something may be in your Trash") {
		t.Errorf("detail %q", r["zs"].Detail)
	}
}

type halfMoved struct{ *fakeRootApps }

func (f *halfMoved) MoveBundle(ctx context.Context, req root.BundleRequest) (root.MoveResult, error) {
	mr, err := f.fakeRootApps.MoveBundle(ctx, req)
	mr.TrashedTo = "/Users/person/.Trash/Zoom.app"
	return mr, err
}

// A file names the app whose bundle was moved; another app's file is refused.
func TestRootExecutorAFileOfAnotherAppIsRefused(t *testing.T) {
	m := &fakeRootApps{}
	zb := rootAppBundle("zb", "Zoom", "us.zoom.xos", "k1")
	zs := rootAppPart("zs", "apps.system-part.support", "/Library/Application Support/us.zoom.xos", "com.other.app", "k1")
	got, _, _ := runRootApps(t, m, trashPlan(zb, zs), false)
	r := resultsByID(got)
	if r["zs"].State == Trashed || len(m.partReqs) != 0 {
		t.Errorf("a file of another app moved: %+v", r["zs"])
	}
}

// cancelsAfterStop ends the run's context once a job is stopped, as a
// connection that drops does.
type cancelsAfterStop struct {
	runningApp
	cancel context.CancelFunc
}

func (f *cancelsAfterStop) StopJobs(ctx context.Context, req root.StopRequest) (root.StopResult, error) {
	res, err := f.runningApp.StopJobs(ctx, req)
	f.cancel()
	return res, err
}

// Stopped jobs with nothing moved is the worst end, so the move goes on.
func TestRootExecutorACancelAfterAStopDoesNotCancelTheMove(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := &cancelsAfterStop{runningApp: runningApp{running: true}, cancel: cancel}
	zb := rootAppBundle("zb", "Zoom", "us.zoom.xos", "k1", "us.zoom.ZoomDaemon")
	var logged []records.Record
	if _, err := rootAppExec(t, m, &logged).Run(ctx, trashPlan(zb), false, nil); err != nil {
		t.Fatal(err)
	}
	if !m.bundleMoved || !m.ctxAlive {
		t.Errorf("moved %v, with a live context %v", m.bundleMoved, m.ctxAlive)
	}
}
