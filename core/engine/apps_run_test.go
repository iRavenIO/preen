//go:build preentest

package engine

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gitlab.com/koushamad/preen/core/apps"
	"gitlab.com/koushamad/preen/core/executor"
	"gitlab.com/koushamad/preen/core/paths"
	"gitlab.com/koushamad/preen/core/plan"
	"gitlab.com/koushamad/preen/core/records"
	"gitlab.com/koushamad/preen/core/scanner"
	"gitlab.com/koushamad/preen/core/trash"
)

// tree describes every path below root: kind, size and mode, and the content of
// files, so that any change on disk shows.
func tree(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		fi, err := os.Lstat(p)
		if err != nil {
			return err
		}
		s := fi.Mode().String()
		if fi.Mode().IsRegular() {
			b, _ := os.ReadFile(p)
			s += " " + string(b) + " " + fi.ModTime().String()
		}
		out[rel] = s
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func sameTree(t *testing.T, before, after map[string]string) {
	t.Helper()
	if len(before) != len(after) {
		t.Fatalf("the disk changed: %d entries before, %d after", len(before), len(after))
	}
	for k, v := range before {
		if after[k] != v {
			t.Fatalf("the disk changed at %s", k)
		}
	}
}

// appRunEngine is an engine with no process seams of its own, so that the test
// hooks decide what runs and what is known: nothing, unless a test says so.
func appRunEngine(t *testing.T) *Engine {
	t.Helper()
	e, err := build(Options{RecordsDir: filepath.Join(t.TempDir(), "records")}, seams{})
	if err != nil {
		t.Fatal(err)
	}
	return e
}

type appRun struct {
	t    *testing.T
	e    *Engine
	home string
	sess *scanner.Session
	// def are the ids of the default parts of the app, by path relative to home.
	def map[string]string
	// bundle is the id and path of the app's bundle, when the scanner offers one.
	bundle     string
	bundlePath string
	// name is the id of the part that matches by name only.
	name string
	left map[string]string // leftover ids by path relative to home
}

// newAppRun makes the fake home of appsHome plus more parts of the one app, scans
// the module and finds the ids.
func newAppRun(t *testing.T) *appRun {
	t.Helper()
	home := appsHome(t)
	put(t, filepath.Join(home, "Library/Caches/com.acme.foo/c"), "cache")
	put(t, filepath.Join(home, "Library/Saved Application State/com.acme.foo.savedState/s"), "state")
	put(t, filepath.Join(home, "Library/Application Support/Acme Foo/n"), "by name")
	t.Cleanup(SetAllowNotReadyForTest(true))
	e := appRunEngine(t)
	sess, err := e.Scan(context.Background(), []string{"applications"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	r := &appRun{t: t, e: e, home: home, sess: sess, def: map[string]string{}, left: map[string]string{}}
	for _, it := range sess.Items() {
		rel, _ := filepath.Rel(home, it.Path)
		switch {
		case it.RuleID == scanner.RuleLeftover:
			r.left[rel] = it.ID
		case it.Part == "bundle":
			// The bundle is not one of the default parts of the tests of the parts.
			r.bundle, r.bundlePath = it.ID, it.Path
		case it.AppDefault:
			r.def[rel] = it.ID
		case it.Match == "name":
			r.name = it.ID
		}
	}
	if len(r.def) != 3 || r.name == "" || len(r.left) != 2 {
		t.Fatalf("fixture: default parts %v, name part %q, leftovers %v", r.def, r.name, r.left)
	}
	return r
}

// lsKnows says what the Launch Services stand-in of package apps knows, for the
// rest of the test. The scan, the plan and the run all ask it, unless a test
// overrides the engine's own answer with SetAppKnownForTest.
func lsKnows(t *testing.T, known map[string]bool, err error) {
	t.Helper()
	t.Cleanup(apps.SetLaunchServicesForTest(func(id string) (bool, error) {
		if err != nil {
			return false, err
		}
		return id == "com.apple.finder" || known[id], nil
	}))
}

func (r *appRun) ids() []string {
	var out []string
	for _, id := range r.def {
		out = append(out, id)
	}
	return out
}

func (r *appRun) plan(ids ...string) *plan.Plan {
	r.t.Helper()
	p, err := r.e.Plan(plan.Request{Session: r.sess.ID(), Items: ids})
	if err != nil {
		r.t.Fatal(err)
	}
	return p
}

func (r *appRun) run(p *plan.Plan, dry bool) ([]executor.Result, executor.Summary) {
	r.t.Helper()
	var res []executor.Result
	sum, err := r.e.Execute(context.Background(), p.ID, dry, func(x executor.Result) { res = append(res, x) })
	if err != nil {
		r.t.Fatal(err)
	}
	return res, sum
}

func (r *appRun) logLines() []records.Record {
	r.t.Helper()
	var out []records.Record
	if err := r.e.Records().ReadLog(func(l records.Record) error { out = append(out, l); return nil }); err != nil {
		r.t.Fatal(err)
	}
	return out
}

// E: scan the module, select one app's default parts by id, plan, dry run
// (nothing changes), then a real run into the fake Trash.
func TestEngineUninstallsOneAppsPartsEndToEnd(t *testing.T) {
	r := newAppRun(t)
	before := tree(t, r.home)

	p := r.plan(r.ids()...)
	if len(p.Rejected) != 0 || len(p.Accepted) != 3 {
		t.Fatalf("accepted %d rejected %+v", len(p.Accepted), p.Rejected)
	}
	for _, a := range p.Accepted {
		if a.Action != plan.ActionTrash || a.Item.AppKey == "" || a.Item.Part == "" {
			t.Errorf("accepted %+v", a)
		}
	}

	// Dry run: every part would go, and nothing changes on disk.
	res, sum := r.run(p, true)
	if len(res) != 3 || !sum.DryRun || sum.Trashed != 3 {
		t.Fatalf("dry run: %+v %+v", res, sum)
	}
	sameTree(t, before, tree(t, r.home))

	// A real run moves them into the fake Trash.
	p2 := r.plan(r.ids()...)
	res, sum = r.run(p2, false)
	if sum.Trashed != 3 || sum.Failed != 0 || sum.Skipped != 0 {
		t.Fatalf("real run: %+v %+v", res, sum)
	}
	trash := filepath.Join(r.home, ".Trash")
	for rel := range r.def {
		if exists(filepath.Join(r.home, rel)) {
			t.Errorf("%s was not moved", rel)
		}
	}
	for _, x := range res {
		if x.State != executor.Trashed || x.Reason != "" || !strings.HasPrefix(x.TrashedTo, trash+"/") || !exists(x.TrashedTo) {
			t.Errorf("result %+v", x)
		}
	}
	// What was not selected stays: the part that matches by name, and both leftovers.
	for _, rel := range []string{"Library/Application Support/Acme Foo/n", "Library/Application Support/com.gone.old.app/x",
		"Library/Application Scripts/com.gone.old.app/x"} {
		if !exists(filepath.Join(r.home, rel)) {
			t.Errorf("%s was removed", rel)
		}
	}
	// The log has the dry and the real lines, in order, and the run line.
	lines := r.logLines()
	if len(lines) != 6 {
		t.Fatalf("log has %d lines", len(lines))
	}
	for i, l := range lines {
		if l.Rule != scanner.RulePart || l.Session != r.sess.ID() || l.DryRun != (i < 3) || string(l.State) != "trashed" {
			t.Errorf("line %d: %+v", i, l)
		}
	}
}

// E: a leftover is moved too, when its app is not installed, and never when
// Launch Services knows the id: at plan time and at the run.
func TestEngineLeftoverIsCheckedAgainWithLaunchServices(t *testing.T) {
	r := newAppRun(t)
	one := r.left["Library/Application Support/com.gone.old.app"]
	lsKnows(t, nil, nil) // Launch Services knows no app but Finder

	// Known when the plan is made: refused as app-installed.
	restore := SetAppKnownForTest(func(id string) (bool, error) { return id == "com.gone.old.app", nil })
	p := r.plan(one)
	if len(p.Accepted) != 0 || len(p.Rejected) != 1 || p.Rejected[0].Reason != plan.ReasonAppInstalled {
		t.Fatalf("%+v", p)
	}
	restore()

	// Not known at plan time, installed before the run: skipped, still there.
	p = r.plan(one)
	if len(p.Accepted) != 1 {
		t.Fatalf("%+v", p.Rejected)
	}
	defer SetAppKnownForTest(func(id string) (bool, error) { return true, nil })()
	before := tree(t, r.home)
	res, sum := r.run(p, false)
	if len(res) != 1 || res[0].State != executor.Skipped || res[0].Reason != executor.ReasonAppInstalled || sum.Skipped != 1 {
		t.Fatalf("%+v %+v", res, sum)
	}
	sameTree(t, before, tree(t, r.home))
}

// E: Launch Services that cannot be asked stops a leftover at both places.
func TestEngineLeftoverFailsClosedWhenLaunchServicesFails(t *testing.T) {
	r := newAppRun(t)
	one := r.left["Library/Application Support/com.gone.old.app"]
	lsKnows(t, nil, nil)
	defer SetAppKnownForTest(func(string) (bool, error) { return false, context.DeadlineExceeded })()
	p := r.plan(one)
	if len(p.Accepted) != 0 || len(p.Rejected) != 1 || p.Rejected[0].Reason != plan.ReasonAppUnknown {
		t.Fatalf("%+v", p)
	}
}

// E: a leftover with its app gone goes to the Trash, and nothing else of the
// leftovers does.
func TestEngineMovesALeftoverWhenItsAppIsGone(t *testing.T) {
	r := newAppRun(t)
	lsKnows(t, nil, nil) // Launch Services knows no app but Finder
	one := r.left["Library/Application Support/com.gone.old.app"]
	res, sum := r.run(r.plan(one), false)
	if sum.Trashed != 1 || len(res) != 1 || res[0].State != executor.Trashed {
		t.Fatalf("%+v %+v", res, sum)
	}
	if exists(filepath.Join(r.home, "Library/Application Support/com.gone.old.app")) {
		t.Error("the leftover was not moved")
	}
	if !exists(filepath.Join(r.home, "Library/Application Scripts/com.gone.old.app/x")) {
		t.Error("the other leftover was removed")
	}
}

// E: an app that runs keeps its parts. By bundle id it is refused for every
// part; by an executable inside one part, for that part.
func TestEngineRunningAppKeepsItsParts(t *testing.T) {
	t.Run("by bundle id", func(t *testing.T) {
		r := newAppRun(t)
		defer SetRunningForTest(map[string]string{"com.acme.foo": "Acme Foo"})()
		before := tree(t, r.home)
		p := r.plan(r.ids()...)
		if len(p.Accepted) != 0 || len(p.Rejected) != 3 {
			t.Fatalf("%+v", p)
		}
		for _, x := range p.Rejected {
			if x.Reason != plan.ReasonOwnerRunning || !strings.Contains(x.Detail, "Acme Foo") {
				t.Errorf("%+v", x)
			}
		}
		sameTree(t, before, tree(t, r.home))
	})
	t.Run("by an executable inside one part", func(t *testing.T) {
		r := newAppRun(t)
		support := filepath.Join(r.home, "Library/Application Support/com.acme.foo")
		defer SetRunningExesForTest([]string{filepath.Join(support, "Updater.app/Contents/MacOS/updater")})()
		p := r.plan(r.ids()...)
		if len(p.Accepted) != 2 || len(p.Rejected) != 1 {
			t.Fatalf("%+v", p)
		}
		if x := p.Rejected[0]; x.Path != support || x.Reason != plan.ReasonOwnerRunning || !strings.Contains(x.Detail, "updater") {
			t.Errorf("%+v", x)
		}
	})
	t.Run("starts between plan and run", func(t *testing.T) {
		r := newAppRun(t)
		p := r.plan(r.ids()...)
		if len(p.Accepted) != 3 {
			t.Fatalf("%+v", p.Rejected)
		}
		support := filepath.Join(r.home, "Library/Application Support/com.acme.foo")
		defer SetRunningExesForTest([]string{filepath.Join(support, "Updater")})()
		res, sum := r.run(p, false)
		var stayed int
		for _, x := range res {
			switch x.Path {
			case support:
				if x.State != executor.Skipped || x.Reason != executor.ReasonOwnerRunning {
					t.Errorf("%+v", x)
				}
				stayed++
			default:
				if x.State != executor.Trashed {
					t.Errorf("%+v", x)
				}
			}
		}
		if stayed != 1 || sum.Skipped != 1 || sum.Trashed != 2 {
			t.Errorf("%+v", sum)
		}
		if !exists(support) {
			t.Error("the part of a running app was moved")
		}
	})
}

// With only the stand-in of package apps set, the scan, the plan and the run
// give one answer: an app that Launch Services knows from the start is never
// offered as a leftover, one that appears after the scan is refused by the plan,
// one that appears after the plan is skipped by the run, and a failing Launch
// Services refuses at both places.
func TestEngineAppsStubIsTheOnlyAnswerForLeftovers(t *testing.T) {
	const id = "com.gone.old.app"
	leftover := func(r *appRun) string { return r.left["Library/Application Support/"+id] }

	t.Run("known before the scan", func(t *testing.T) {
		home := appsHome(t)
		_ = home
		t.Cleanup(SetAllowNotReadyForTest(true))
		lsKnows(t, map[string]bool{id: true}, nil)
		e := appRunEngine(t)
		sess, err := e.Scan(context.Background(), []string{"applications"}, nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, it := range sess.Items() {
			if it.RuleID == scanner.RuleLeftover && it.App == id {
				t.Errorf("a leftover of an app that Launch Services knows was offered: %s", it.Path)
			}
		}
	})
	t.Run("known after the scan", func(t *testing.T) {
		r := newAppRun(t)
		lsKnows(t, map[string]bool{id: true}, nil)
		p := r.plan(leftover(r))
		if len(p.Accepted) != 0 || len(p.Rejected) != 1 || p.Rejected[0].Reason != plan.ReasonAppInstalled {
			t.Fatalf("%+v", p)
		}
	})
	t.Run("known after the plan", func(t *testing.T) {
		r := newAppRun(t)
		known := map[string]bool{}
		lsKnows(t, known, nil)
		p := r.plan(leftover(r))
		if len(p.Accepted) != 1 {
			t.Fatalf("%+v", p.Rejected)
		}
		known[id] = true
		before := tree(t, r.home)
		res, _ := r.run(p, false)
		if len(res) != 1 || res[0].State != executor.Skipped || res[0].Reason != executor.ReasonAppInstalled {
			t.Fatalf("%+v", res)
		}
		sameTree(t, before, tree(t, r.home))
	})
	t.Run("cannot be asked", func(t *testing.T) {
		r := newAppRun(t)
		lsKnows(t, nil, context.DeadlineExceeded)
		p := r.plan(leftover(r))
		if len(p.Accepted) != 0 || len(p.Rejected) != 1 || p.Rejected[0].Reason != plan.ReasonAppUnknown {
			t.Fatalf("%+v", p)
		}
	})
	t.Run("the override wins", func(t *testing.T) {
		r := newAppRun(t)
		lsKnows(t, map[string]bool{id: true}, nil)
		defer SetAppKnownForTest(func(string) (bool, error) { return false, nil })()
		if p := r.plan(leftover(r)); len(p.Accepted) != 1 {
			t.Fatalf("%+v", p.Rejected)
		}
	})
}

// E: the whole app. Scan, plan the bundle with its parts, dry run (nothing
// changes in the fake home or the fake /Applications), then a real run: the
// bundle goes first and its parts after it, all into the fake Trash.
func TestEngineUninstallsAnAppWithItsBundle(t *testing.T) {
	r := newAppRun(t)
	if r.bundle == "" {
		t.Fatal("the scanner offers no bundle")
	}
	sysRoot, err := paths.SystemRoot()
	if err != nil {
		t.Fatal(err)
	}
	ids := append(r.ids(), r.bundle)
	home, sys := tree(t, r.home), tree(t, sysRoot)

	p := r.plan(ids...)
	if len(p.Rejected) != 0 || len(p.Accepted) != 4 {
		t.Fatalf("accepted %d rejected %+v", len(p.Accepted), p.Rejected)
	}
	if first := p.Accepted[0].Item; first.ID != r.bundle || first.Part != "bundle" {
		t.Errorf("the bundle is not first: %+v", first)
	}
	res, sum := r.run(p, true)
	if len(res) != 4 || sum.Trashed != 4 || !sum.DryRun {
		t.Fatalf("dry run: %+v %+v", res, sum)
	}
	sameTree(t, home, tree(t, r.home))
	sameTree(t, sys, tree(t, sysRoot))

	res, sum = r.run(r.plan(ids...), false)
	if sum.Trashed != 4 || sum.Failed != 0 || sum.Skipped != 0 {
		t.Fatalf("real run: %+v %+v", res, sum)
	}
	if res[0].ItemID != r.bundle {
		t.Errorf("the bundle did not go first: %+v", res)
	}
	if exists(r.bundlePath) {
		t.Error("the bundle is still in /Applications")
	}
	for _, x := range res {
		if x.State != executor.Trashed || !strings.HasPrefix(x.TrashedTo, filepath.Join(r.home, ".Trash")+"/") || !exists(x.TrashedTo) {
			t.Errorf("result %+v", x)
		}
	}
}

// E (fixes 0.2.1, rule 10): the bundle goes first. With something running from
// inside a part, the part stays: it is a leftover, and the bundle is in the Trash.
func TestEngineBundleGoesFirstAndAPartThatDoesNotGoStays(t *testing.T) {
	r := newAppRun(t)
	if r.bundle == "" {
		t.Fatal("the scanner offers no bundle")
	}
	ids := append(r.ids(), r.bundle)
	p := r.plan(ids...)
	if len(p.Accepted) != 4 {
		t.Fatalf("%+v", p.Rejected)
	}
	support := filepath.Join(r.home, "Library/Application Support/com.acme.foo")
	defer SetRunningExesForTest([]string{filepath.Join(support, "Updater")})()
	res, sum := r.run(p, false)
	if sum.Trashed != 3 || sum.Skipped != 1 {
		t.Fatalf("%+v %+v", res, sum)
	}
	first := res[0]
	if first.ItemID != r.bundle || first.State != executor.Trashed || first.Reason != "" {
		t.Errorf("bundle result %+v", first)
	}
	if exists(r.bundlePath) || !exists(support) {
		t.Error("the bundle stayed or the running part was moved")
	}
}

// E: the bundle holding the running engine, and Preen's own id, are refused by
// the plan.
func TestEngineRefusesTheBundleThatHoldsTheEngine(t *testing.T) {
	r := newAppRun(t)
	if r.bundle == "" {
		t.Fatal("the scanner offers no bundle")
	}
	defer SetEngineExeForTest(filepath.Join(r.bundlePath, "Contents", "MacOS", "preen"))()
	p := r.plan(r.bundle)
	if len(p.Accepted) != 0 || len(p.Rejected) != 1 || p.Rejected[0].Reason != plan.ReasonProtected ||
		!strings.Contains(p.Rejected[0].Detail, "engine") {
		t.Fatalf("%+v", p)
	}
}

// E: an app owned by another user goes through the Finder. The scan lists the
// bundle with its note and not ticked; the plan needs its own yes; a dry run
// asks nothing; a real run asks the recycler once, after the parts, and the
// bundle lands in the fake Trash; a refusal leaves the bundle and keeps the
// parts in the Trash. The stand-in recycler of package trash is the only one
// here: the real system is never asked.
func TestEngineMovesAnAppThatNeedsTheFinder(t *testing.T) {
	t.Cleanup(apps.SetUIDForTest(uint32(os.Getuid()) + 1))
	r := newAppRun(t)
	if r.bundle == "" {
		t.Fatal("the scanner offers no bundle")
	}
	it, _ := r.sess.Item(r.bundle)
	if !it.ViaFinder || it.Blocked != "" || it.AppDefault || it.Note != scanner.NoteViaFinder {
		t.Fatalf("bundle %+v", it)
	}
	ids := append(r.ids(), r.bundle)

	// No yes, no bundle: the parts are planned, the bundle is not.
	p := r.plan(ids...)
	// Fixes 0.2.1, rule 10: the app stays, so its parts are refused with it.
	if len(p.Accepted) != 0 || len(p.Rejected) != 4 || p.Rejected[0].Reason != plan.ReasonNeedsConfirmation {
		t.Fatalf("unconfirmed: accepted %d rejected %+v", len(p.Accepted), p.Rejected)
	}
	confirmed := func() *plan.Plan {
		p, err := r.e.Plan(plan.Request{Session: r.sess.ID(), Items: ids, Confirmed: map[string]bool{r.bundle: true}})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	p = confirmed()
	if len(p.Rejected) != 0 || len(p.Accepted) != 4 || p.Accepted[0].Action != plan.ActionRecycle {
		t.Fatalf("confirmed: %+v %+v", p.Accepted, p.Rejected)
	}

	defer trash.SetRecycleForTest(trash.RecycleSucceed, "")()
	home := tree(t, r.home)
	res, sum := r.run(p, true)
	if len(res) != 4 || sum.Trashed != 4 || !sum.DryRun || len(trash.RecycledForTest()) != 0 {
		t.Fatalf("dry run: %+v %+v asked %v", res, sum, trash.RecycledForTest())
	}
	if res[0].Detail != executor.DetailRecycleDryRun {
		t.Errorf("dry run words: %q", res[0].Detail)
	}
	sameTree(t, home, tree(t, r.home))

	res, sum = r.run(confirmed(), false)
	if sum.Trashed != 4 || sum.Failed != 0 || sum.Skipped != 0 || len(trash.RecycledForTest()) != 1 {
		t.Fatalf("real run: %+v %+v asked %v", res, sum, trash.RecycledForTest())
	}
	if res[0].ItemID != r.bundle || exists(r.bundlePath) || !exists(res[0].TrashedTo) {
		t.Errorf("bundle result %+v", res[0])
	}
}

func TestEngineKeepsTheBundleWhenTheFinderRefuses(t *testing.T) {
	t.Cleanup(apps.SetUIDForTest(uint32(os.Getuid()) + 1))
	r := newAppRun(t)
	ids := append(r.ids(), r.bundle)
	defer trash.SetRecycleForTest(trash.RecycleFail, "The operation was cancelled.")()
	p, err := r.e.Plan(plan.Request{Session: r.sess.ID(), Items: ids, Confirmed: map[string]bool{r.bundle: true}})
	if err != nil {
		t.Fatal(err)
	}
	res, sum := r.run(p, false)
	if sum.Trashed != 0 || sum.Failed != 1 || sum.Skipped != 3 {
		t.Fatalf("%+v %+v", res, sum)
	}
	first := res[0]
	if first.ItemID != r.bundle || first.State != executor.Failed || first.Reason != executor.ReasonRecycleFailed ||
		first.Detail != "The operation was cancelled." {
		t.Errorf("bundle result %+v", first)
	}
	if !exists(r.bundlePath) {
		t.Error("the bundle moved")
	}
	// Rule 10: the parts of an app whose bundle does not move are left alone.
	for _, x := range res[1:] {
		if x.State != executor.Skipped || x.Reason != executor.ReasonAppStays || x.Detail != executor.DetailAppStays {
			t.Errorf("part result %+v", x)
		}
	}
}
