//go:build preentest

package executor

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/fsx"
	"github.com/iRavenIO/preen/core/plan"
	"github.com/iRavenIO/preen/core/records"
	"github.com/iRavenIO/preen/core/root"
	"github.com/iRavenIO/preen/core/scanner"
)

// The root executor's uninstall of an app, with
// a mover that records every call in order and answers as the test says.

type fakeRootApps struct {
	fakeRootMover
	calls []string // "stop com.app", "bundle /Applications/X.app", "part /Library/..."

	stopErr   map[string]error // by app id
	bundleErr map[string]error // by app id
	partErr   map[string]error // by path
	stopReqs  []root.StopRequest
	bundleReq []root.BundleRequest
	partReqs  []root.PartRequest
	cancelAt  string // cancel the context at this call
	cancel    context.CancelFunc
}

func (f *fakeRootApps) note(s string) {
	f.mu.Lock()
	f.calls = append(f.calls, s)
	f.mu.Unlock()
	if f.cancelAt == s && f.cancel != nil {
		f.cancel()
	}
}

func (f *fakeRootApps) StopJobs(ctx context.Context, req root.StopRequest) (root.StopResult, error) {
	f.note("stop " + req.App)
	f.stopReqs = append(f.stopReqs, req)
	return root.StopResult{}, f.stopErr[req.App]
}

func (f *fakeRootApps) MoveBundle(ctx context.Context, req root.BundleRequest) (root.MoveResult, error) {
	f.note("bundle " + req.Path)
	f.bundleReq = append(f.bundleReq, req)
	if err := f.bundleErr[req.App]; err != nil {
		return root.MoveResult{}, err
	}
	return root.MoveResult{TrashedTo: "/Users/person/.Trash/app", ID: strings.Repeat("b", 32), Restorable: true, Entries: 10, Bytes: 100}, nil
}

func (f *fakeRootApps) MovePart(ctx context.Context, req root.PartRequest) (root.MoveResult, error) {
	f.note("part " + req.Path)
	f.partReqs = append(f.partReqs, req)
	if err := f.partErr[req.Path]; err != nil {
		return root.MoveResult{}, err
	}
	return root.MoveResult{TrashedTo: "/Users/person/.Trash/part", ID: strings.Repeat("c", 32), Restorable: true, Entries: 1}, nil
}

var rootAppEntries = map[string]catalogue.Entry{
	"apps.system-bundle":           {ID: "apps.system-bundle", Module: "applications", Scope: catalogue.ScopeRoot, Tie: catalogue.TieAppBundle, ExpectedOwners: []string{"any"}},
	"apps.system-part.support":     {ID: "apps.system-part.support", Module: "applications", Scope: catalogue.ScopeRoot, Tie: catalogue.TieAppID, ExpectedOwners: []string{"any"}},
	"apps.system-part.daemon":      {ID: "apps.system-part.daemon", Module: "applications", Scope: catalogue.ScopeRoot, Tie: catalogue.TieAppID, ExpectedOwners: []string{"root"}},
	"apps.system-leftover.support": {ID: "apps.system-leftover.support", Module: "applications", Scope: catalogue.ScopeRoot, Tie: catalogue.TieGoneID, ExpectedOwners: []string{"any"}},
	"apps.notie":                   {ID: "apps.notie", Module: "applications", Scope: catalogue.ScopeRoot, ExpectedOwners: []string{"any"}},
}

func rootAppExec(t *testing.T, m RootMover, logged *[]records.Record) *Executor {
	t.Helper()
	e, err := New(Deps{
		RootMover: m,
		Log:       func(r records.Record) error { *logged = append(*logged, r); return nil },
		// Something of the app runs and the owner check says so: a root run does not
		// ask it for an app (the root engine looks again itself).
		Owners:  func([]string) (bool, string, error) { return true, "Zoom", nil },
		Ignored: func() ([]string, error) { return nil, nil },
		Now:     func() time.Time { return time.Date(2026, 11, 17, 12, 0, 0, 0, time.UTC) },
		Entry: func(id string) (catalogue.Entry, bool) {
			if e, ok := rootAppEntries[id]; ok {
				return e, true
			}
			return rootEntry(id)
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return e
}

var rootAppIdent = fsx.Identity{Dev: 1, Ino: 100, Type: 0o040000, Birth: time.Unix(10, 0)}

func rootAppBundle(id, name, app, key string, stops ...string) scanner.Item {
	path := "/Applications/" + name + ".app"
	return scanner.Item{ID: id, Path: path, RuleID: "apps.system-bundle", Module: "applications", Group: "installed-apps",
		Risk: catalogue.RiskReview, Remove: catalogue.RemoveTrash, SizeOnDisk: 1000, Part: plan.PartBundle, App: app, AppKey: key,
		AppPath: path, AppIdentity: rootAppIdent, Identity: rootAppIdent, Owners: []string{app}, Stops: stops}
}

func rootAppPart(id, rule, path, app, key string) scanner.Item {
	return scanner.Item{ID: id, Path: path, RuleID: rule, Module: "applications", Group: "installed-apps", Risk: catalogue.RiskReview,
		Remove: catalogue.RemoveTrash, SizeOnDisk: 10, Part: plan.PartSystem, App: app, AppKey: key, Owners: []string{app},
		Identity: fsx.Identity{Dev: 1, Ino: 5, Type: 0o100000, Birth: time.Unix(3, 0)}}
}

func trashPlan(items ...scanner.Item) *plan.Plan {
	p := &plan.Plan{ID: "p"}
	for _, it := range items {
		p.Accepted = append(p.Accepted, plan.Accepted{Item: it, Action: plan.ActionTrash})
	}
	return p
}

func runRootApps(t *testing.T, m RootMover, p *plan.Plan, dry bool) ([]Result, Summary, []records.Record) {
	t.Helper()
	var logged []records.Record
	var got []Result
	sum, err := rootAppExec(t, m, &logged).Run(context.Background(), p, dry, func(r Result) { got = append(got, r) })
	if err != nil {
		t.Fatal(err)
	}
	return got, sum, logged
}

func resultsByID(rs []Result) map[string]Result {
	m := map[string]Result{}
	for _, r := range rs {
		m[r.ItemID] = r
	}
	return m
}

// Per app, in plan order: the stops, the bundle, then its files; the next app
// after that. One lock for the whole run, and every call is made with the
// run's context.
func TestRootExecutorUninstallsEachAppInPlanOrder(t *testing.T) {
	m := &fakeRootApps{}
	zb := rootAppBundle("zb", "Zoom", "us.zoom.xos", "k1", "us.zoom.ZoomDaemon")
	zd := rootAppPart("zd", "apps.system-part.daemon", "/Library/LaunchDaemons/us.zoom.ZoomDaemon.plist", "us.zoom.xos", "k1")
	zs := rootAppPart("zs", "apps.system-part.support", "/Library/Application Support/us.zoom.xos", "us.zoom.xos", "k1")
	ob := rootAppBundle("ob", "Other", "com.other.app", "k2")
	os1 := rootAppPart("os", "apps.system-part.support", "/Library/Application Support/com.other.app", "com.other.app", "k2")
	left := rootAppPart("lf", "apps.system-leftover.support", "/Library/Application Support/com.gone.app", "com.gone.app", "")
	left.Part, left.AppKey, left.Group, left.Risk = plan.PartSystem, "", scanner.GroupLeftovers, catalogue.RiskNeverAuto
	got, sum, logged := runRootApps(t, m, trashPlan(zb, zd, zs, ob, os1, left), false)
	wantCalls := []string{"stop us.zoom.xos", "bundle /Applications/Zoom.app", "part /Library/LaunchDaemons/us.zoom.ZoomDaemon.plist",
		"part /Library/Application Support/us.zoom.xos", "stop com.other.app", "bundle /Applications/Other.app",
		"part /Library/Application Support/com.other.app", "part /Library/Application Support/com.gone.app"}
	if strings.Join(m.calls, "\n") != strings.Join(wantCalls, "\n") {
		t.Errorf("calls\n%s\nwant\n%s", strings.Join(m.calls, "\n"), strings.Join(wantCalls, "\n"))
	}
	for _, r := range got {
		want(t, r, Trashed, "")
		if r.MoveID == "" || r.TrashedTo == "" {
			t.Errorf("%s: no move id or place: %+v", r.ItemID, r)
		}
	}
	if sum.Trashed != 6 || sum.Failed != 0 || len(logged) != 6 {
		t.Errorf("summary %+v, %d lines", sum, len(logged))
	}
	if m.begins != 1 || m.ends != 1 {
		t.Errorf("begin %d end %d", m.begins, m.ends)
	}
	// What each request carried: the plan's stops (to be compared, not run), the
	// item's own identity, the entry's owners, the sibling files of the same app.
	if len(m.stopReqs) != 2 || m.stopReqs[0].App != "us.zoom.xos" || strings.Join(m.stopReqs[0].Labels, ",") != "us.zoom.ZoomDaemon" ||
		m.stopReqs[0].AppPath != "/Applications/Zoom.app" || len(m.stopReqs[1].Labels) != 0 {
		t.Errorf("stop requests %+v", m.stopReqs)
	}
	b := m.bundleReq[0]
	if b.Path != "/Applications/Zoom.app" || b.App != "us.zoom.xos" || b.Identity.Ino != 100 || b.AppIdentity.Ino != 100 ||
		strings.Join(b.ExpectedOwners, ",") != "any" || b.DryRun {
		t.Errorf("bundle request %+v", b)
	}
	pr := m.partReqs[0]
	if pr.ID != "us.zoom.xos" || pr.App != "us.zoom.xos" || pr.Leftover || len(pr.Siblings) != 2 ||
		strings.Join(pr.ExpectedOwners, ",") != "root" || pr.Identity.Ino != 5 {
		t.Errorf("part request %+v", pr)
	}
	lf := m.partReqs[len(m.partReqs)-1]
	if !lf.Leftover || lf.App != "" || lf.ID != "com.gone.app" || len(lf.Siblings) != 0 {
		t.Errorf("leftover request %+v", lf)
	}
}

// A failed stop skips the rest of the app and moves nothing of it; the next
// app goes on.
func TestRootExecutorAFailedStopSkipsTheRestOfThatApp(t *testing.T) {
	m := &fakeRootApps{stopErr: map[string]error{"us.zoom.xos": &root.MoveError{State: root.StateFailed, Reason: root.ReasonStopFailed, Detail: "us.zoom.ZoomDaemon was not stopped"}}}
	zb := rootAppBundle("zb", "Zoom", "us.zoom.xos", "k1", "us.zoom.ZoomDaemon")
	zs := rootAppPart("zs", "apps.system-part.support", "/Library/Application Support/us.zoom.xos", "us.zoom.xos", "k1")
	ob := rootAppBundle("ob", "Other", "com.other.app", "k2")
	got, sum, _ := runRootApps(t, m, trashPlan(zb, zs, ob), false)
	r := resultsByID(got)
	want(t, r["zb"], Failed, ReasonStopFailed)
	want(t, r["zs"], Skipped, ReasonStopFailed)
	want(t, r["ob"], Trashed, "")
	if !strings.Contains(r["zb"].Detail, "was not stopped") {
		t.Errorf("detail %q", r["zb"].Detail)
	}
	if strings.Join(m.calls, "|") != "stop us.zoom.xos|stop com.other.app|bundle /Applications/Other.app" {
		t.Errorf("calls %v", m.calls)
	}
	if sum.Failed != 1 || sum.Skipped != 1 || sum.Trashed != 1 {
		t.Errorf("summary %+v", sum)
	}
	// A refusal of the stops (what the fresh read ties is not the plan's, or a job is
	// locked) skips the bundle with the reason, and its files as incomplete.
	for _, reason := range []string{root.ReasonChanged, root.ReasonStartupLocked, root.ReasonIndexUnsure} {
		m := &fakeRootApps{stopErr: map[string]error{"us.zoom.xos": &root.MoveError{State: root.StateRefused, Reason: reason, Detail: "d"}}}
		got, _, _ := runRootApps(t, m, trashPlan(zb, zs), false)
		r := resultsByID(got)
		want(t, r["zb"], Skipped, reason)
		want(t, r["zs"], Skipped, ReasonAppIncomplete)
		if len(m.bundleReq) != 0 || len(m.partReqs) != 0 {
			t.Errorf("%s: something moved", reason)
		}
	}
}

// A bundle that did not move leaves its files where they are: skipped as app-
// incomplete, whatever the bundle's own reason was.
func TestRootExecutorFilesStayWhenTheBundleDidNotMove(t *testing.T) {
	for name, err := range map[string]error{
		"app management": &root.MoveError{State: root.StateFailed, Reason: root.ReasonAppManagement, Detail: root.AppManagementText},
		"it runs":        &root.MoveError{State: root.StateRefused, Reason: root.ReasonAppRunning, Detail: "Zoom runs"},
		"kept by macOS":  &root.MoveError{State: root.StateRefused, Reason: root.ReasonMacOS, Detail: "macOS keeps it"},
		"extension":      &root.MoveError{State: root.StateRefused, Reason: root.ReasonSystemExtension, Detail: "d"},
		"changed":        &root.MoveError{State: root.StateRefused, Reason: root.ReasonChanged, Detail: "d"},
		"not the person": errors.New("boom"),
	} {
		t.Run(name, func(t *testing.T) {
			m := &fakeRootApps{bundleErr: map[string]error{"us.zoom.xos": err}}
			zb := rootAppBundle("zb", "Zoom", "us.zoom.xos", "k1")
			zd := rootAppPart("zd", "apps.system-part.daemon", "/Library/LaunchDaemons/us.zoom.ZoomDaemon.plist", "us.zoom.xos", "k1")
			zs := rootAppPart("zs", "apps.system-part.support", "/Library/Application Support/us.zoom.xos", "us.zoom.xos", "k1")
			ob := rootAppBundle("ob", "Other", "com.other.app", "k2")
			os1 := rootAppPart("os", "apps.system-part.support", "/Library/Application Support/com.other.app", "com.other.app", "k2")
			got, _, _ := runRootApps(t, m, trashPlan(zb, zd, zs, ob, os1), false)
			r := resultsByID(got)
			if r["zb"].State != Failed && r["zb"].State != Skipped {
				t.Errorf("the bundle: %+v", r["zb"])
			}
			want(t, r["zd"], Skipped, ReasonAppIncomplete)
			want(t, r["zs"], Skipped, ReasonAppIncomplete)
			// The next app is not held back by the first.
			want(t, r["ob"], Trashed, "")
			want(t, r["os"], Trashed, "")
			for _, c := range m.calls {
				if strings.HasPrefix(c, "part /Library/LaunchDaemons") || strings.HasSuffix(c, "us.zoom.xos") && strings.HasPrefix(c, "part") {
					t.Errorf("a file of the first app was asked for: %s", c)
				}
			}
			if !strings.Contains(r["zb"].Detail, "nothing of us.zoom.xos was moved after the bundle") {
				t.Errorf("the bundle's detail %q", r["zb"].Detail)
			}
			if name == "app management" && (r["zb"].Reason != ReasonAppManagement || !strings.Contains(r["zb"].Detail, "App Management")) {
				t.Errorf("app management: %+v", r["zb"])
			}
		})
	}
}

// A file of an app that comes in a plan without its bundle having run before
// is skipped, whatever the plan says.
func TestRootExecutorAFileNeverMovesBeforeItsBundle(t *testing.T) {
	m := &fakeRootApps{}
	zb := rootAppBundle("zb", "Zoom", "us.zoom.xos", "k1")
	zs := rootAppPart("zs", "apps.system-part.support", "/Library/Application Support/us.zoom.xos", "us.zoom.xos", "k1")
	got, _, _ := runRootApps(t, m, trashPlan(zs, zb), false)
	r := resultsByID(got)
	want(t, r["zs"], Skipped, ReasonAppIncomplete)
	want(t, r["zb"], Trashed, "")
	for _, c := range m.calls {
		if strings.HasPrefix(c, "part") {
			t.Errorf("a file was asked for: %s", c)
		}
	}
	// A file with the key of an app whose bundle is not in the plan at all.
	m = &fakeRootApps{}
	got, _, _ = runRootApps(t, m, trashPlan(zs), false)
	want(t, only(t, got), Skipped, ReasonAppIncomplete)
	if len(m.calls) != 0 {
		t.Errorf("calls %v", m.calls)
	}
}

// A dry run asks the same questions with DryRun set, takes no lock, and reports
// the restore facts; a file of the app is asked for as if the bundle had moved.
func TestRootExecutorDryRunOfAnUninstall(t *testing.T) {
	m := &fakeRootApps{}
	zb := rootAppBundle("zb", "Zoom", "us.zoom.xos", "k1", "us.zoom.ZoomDaemon")
	zs := rootAppPart("zs", "apps.system-part.support", "/Library/Application Support/us.zoom.xos", "us.zoom.xos", "k1")
	got, _, _ := runRootApps(t, m, trashPlan(zb, zs), true)
	for _, r := range got {
		want(t, r, Trashed, "")
		if !r.DryRun || r.MoveID != "" {
			t.Errorf("%s: %+v", r.ItemID, r)
		}
		if r.Restore == nil || !r.Restore.Available {
			t.Errorf("%s: restore %+v", r.ItemID, r.Restore)
		}
	}
	if m.begins != 0 || !m.stopReqs[0].DryRun || !m.bundleReq[0].DryRun || !m.partReqs[0].DryRun {
		t.Errorf("begins %d stop %+v bundle %+v part %+v", m.begins, m.stopReqs, m.bundleReq, m.partReqs)
	}
	// A bundle that the dry run refuses leaves its files out of it too.
	m = &fakeRootApps{bundleErr: map[string]error{"us.zoom.xos": &root.MoveError{State: root.StateRefused, Reason: root.ReasonMacOS, Detail: "d"}}}
	got, _, _ = runRootApps(t, m, trashPlan(zb, zs), true)
	want(t, resultsByID(got)["zs"], Skipped, ReasonAppIncomplete)
}

// What the plan said about Restore is passed on: a move is made only while it holds.
func TestRootExecutorPassesTheRestoreNeedOn(t *testing.T) {
	m := &fakeRootApps{}
	zb := rootAppBundle("zb", "Zoom", "us.zoom.xos", "k1")
	zs := rootAppPart("zs", "apps.system-part.support", "/Library/Application Support/us.zoom.xos", "us.zoom.xos", "k1")
	p := trashPlan(zb, zs)
	p.Accepted[0].Restore = &plan.RestoreFacts{Available: true}
	runRootApps(t, m, p, false)
	if !m.bundleReq[0].NeedRestore || m.partReqs[0].NeedRestore {
		t.Errorf("need: bundle %v part %v", m.bundleReq[0].NeedRestore, m.partReqs[0].NeedRestore)
	}
}

// Every action a plan can carry, for every kind of item of the module, with the
// engine built as a root engine: only a move to the Trash reaches the mover, and
// it reaches it through the three calls of this step; nothing is deleted; the
// tree is as it was; and the person's removal (beforeRemove) is never reached.
func TestRootExecutorWalksEveryActionOfTheUninstallAndDeletesNothing(t *testing.T) {
	dir := t.TempDir()
	victim := filepath.Join(dir, "victim")
	os.WriteFile(victim, []byte("v"), 0o644)
	before := snap(t, dir, true)
	prev := beforeRemove
	beforeRemove = func(p string) { t.Errorf("a removal was reached for %s", p) }
	defer func() { beforeRemove = prev }()
	kinds := map[string]func() []scanner.Item{
		"bundle": func() []scanner.Item { return []scanner.Item{rootAppBundle("zb", "Zoom", "us.zoom.xos", "k1")} },
		"part": func() []scanner.Item {
			return []scanner.Item{rootAppBundle("zb", "Zoom", "us.zoom.xos", "k1"),
				rootAppPart("zs", "apps.system-part.support", "/Library/Application Support/us.zoom.xos", "us.zoom.xos", "k1")}
		},
		"leftover": func() []scanner.Item {
			l := rootAppPart("lf", "apps.system-leftover.support", "/Library/Application Support/com.gone.app", "com.gone.app", "")
			l.AppKey, l.Risk = "", catalogue.RiskNeverAuto
			return []scanner.Item{l}
		},
	}
	actions := []plan.Action{plan.ActionDelete, plan.ActionDeletePermanently, plan.ActionRecycle, plan.ActionCommand, plan.ActionTrash, "weird", ""}
	for kind, mk := range kinds {
		for _, dry := range []bool{false, true} {
			for _, act := range actions {
				for _, remove := range []catalogue.Remove{catalogue.RemoveDelete, catalogue.RemoveTrash, catalogue.RemoveCommand} {
					m := &fakeRootApps{}
					items := mk()
					p := &plan.Plan{ID: "p"}
					for _, it := range items {
						it.Remove = remove
						p.Accepted = append(p.Accepted, plan.Accepted{Item: it, Action: act})
					}
					got, _, _ := runRootApps(t, m, p, dry)
					moves := act == plan.ActionTrash && remove == catalogue.RemoveTrash
					if moves == (len(m.calls) == 0) {
						t.Errorf("%s dry %v action %q remove %q: %d calls", kind, dry, act, remove, len(m.calls))
					}
					for _, r := range got {
						if moves {
							want(t, r, Trashed, "")
						} else {
							want(t, r, Failed, ReasonPolicy)
						}
					}
					if len(m.moves) != 0 {
						t.Errorf("%s: the plain move of the mover was used", kind)
					}
				}
			}
		}
	}
	if after := snap(t, dir, true); len(after) != len(before) || after["victim"] != before["victim"] {
		t.Errorf("the tree changed")
	}
}

// An item of the module that the catalogue does not tie, or whose entry is not
// of scope root, is still refused; an ignored path is skipped; and a
// mover that cannot uninstall apps refuses them.
func TestRootExecutorStillRefusesWhatIsNotTied(t *testing.T) {
	zb := rootAppBundle("zb", "Zoom", "us.zoom.xos", "k1")
	zb.RuleID = "apps.notie"
	m := &fakeRootApps{}
	got, _, _ := runRootApps(t, m, trashPlan(zb), false)
	want(t, only(t, got), Failed, ReasonPolicy)
	if len(m.calls) != 0 {
		t.Errorf("calls %v", m.calls)
	}
	// A mover with no RootApps.
	plain := &fakeRootMover{}
	got, _, _ = runRootApps(t, plain, trashPlan(rootAppBundle("zb", "Zoom", "us.zoom.xos", "k1")), false)
	want(t, only(t, got), Failed, ReasonPolicy)
	if len(plain.moves) != 0 {
		t.Error("the plain move was used")
	}
	// An ignored path.
	var logged []records.Record
	e, err := New(Deps{RootMover: &fakeRootApps{}, Log: func(r records.Record) error { logged = append(logged, r); return nil },
		Owners: func([]string) (bool, string, error) { return false, "", nil }, Ignored: func() ([]string, error) { return []string{"/Applications/Zoom.app"}, nil },
		Now: time.Now, Entry: func(id string) (catalogue.Entry, bool) { e, ok := rootAppEntries[id]; return e, ok }})
	if err != nil {
		t.Fatal(err)
	}
	var res []Result
	e.Run(context.Background(), trashPlan(rootAppBundle("zb", "Zoom", "us.zoom.xos", "k1")), false, func(r Result) { res = append(res, r) })
	want(t, only(t, res), Skipped, ReasonIgnored)
	// A path that is not clean.
	bad := rootAppBundle("zb", "Zoom", "us.zoom.xos", "k1")
	bad.Path = "/Applications/../Applications/Zoom.app"
	got, _, _ = runRootApps(t, &fakeRootApps{}, trashPlan(bad), false)
	want(t, only(t, got), Skipped, ReasonProtected)
}

// A cancel after the bundle stops the run at the next item; the files of the app
// are skipped as cancelled, never moved.
func TestRootExecutorACancelStopsAfterTheCurrentItem(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	m := &fakeRootApps{cancelAt: "bundle /Applications/Zoom.app", cancel: cancel}
	zb := rootAppBundle("zb", "Zoom", "us.zoom.xos", "k1")
	zs := rootAppPart("zs", "apps.system-part.support", "/Library/Application Support/us.zoom.xos", "us.zoom.xos", "k1")
	var logged []records.Record
	var got []Result
	if _, err := rootAppExec(t, m, &logged).Run(ctx, trashPlan(zb, zs), false, func(r Result) { got = append(got, r) }); err != nil {
		t.Fatal(err)
	}
	r := resultsByID(got)
	want(t, r["zb"], Trashed, "")
	want(t, r["zs"], Skipped, ReasonCancelled)
	for _, c := range m.calls {
		if strings.HasPrefix(c, "part") {
			t.Errorf("a file moved after the cancel: %s", c)
		}
	}
}

// A line of the log that cannot be written ends the run; the item that moved is
// reported as moved with a note, the rest is skipped (the rule of every root run).
func TestRootExecutorALogThatFailsEndsTheRunWithTheItemReportedAsMoved(t *testing.T) {
	m := &fakeRootApps{bundleErr: map[string]error{"us.zoom.xos": fmt.Errorf("%w: disk full", root.ErrLog)}}
	zb := rootAppBundle("zb", "Zoom", "us.zoom.xos", "k1")
	zs := rootAppPart("zs", "apps.system-part.support", "/Library/Application Support/us.zoom.xos", "us.zoom.xos", "k1")
	var logged []records.Record
	var got []Result
	_, err := rootAppExec(t, m, &logged).Run(context.Background(), trashPlan(zb, zs), false, func(r Result) { got = append(got, r) })
	if err == nil {
		t.Error("no error for a log that failed")
	}
	if resultsByID(got)["zs"].State != Skipped {
		t.Errorf("results %+v", got)
	}
}

// refusedSecondStop stops the first job and refuses the second.
type refusedSecondStop struct{ fakeRootApps }

func (f *refusedSecondStop) StopJobs(context.Context, root.StopRequest) (root.StopResult, error) {
	return root.StopResult{Stopped: []string{"a.job"}}, &root.MoveError{State: root.StateRefused, Reason: root.ReasonChanged, Detail: "the plist of b.job changed"}
}

// A job that was stopped is named whatever ends the stops.
func TestRootExecutorARefusedStopStillNamesWhatWasStopped(t *testing.T) {
	zb := rootAppBundle("zb", "Zoom", "us.zoom.xos", "k1", "a.job", "b.job")
	got, _, _ := runRootApps(t, &refusedSecondStop{}, trashPlan(zb), false)
	r := resultsByID(got)["zb"]
	if r.State != Skipped || !strings.Contains(r.Detail, "stopped as administrator: a.job") {
		t.Errorf("%+v", r)
	}
}

func TestJoinDetailLeavesNoTrailingSeparator(t *testing.T) {
	if got := joinDetail("a", ""); got != "a" {
		t.Errorf("%q", got)
	}
}
