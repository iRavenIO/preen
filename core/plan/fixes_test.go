//go:build preentest

package plan

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"testing"
	"time"
	"unsafe"

	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/paths"
	"github.com/iRavenIO/preen/core/perms"
	"github.com/iRavenIO/preen/core/root"
	"github.com/iRavenIO/preen/core/scanner"
	"github.com/iRavenIO/preen/core/sizes"
)

// slept gives the time a Mac shows after a sleep: the wall clock is wall later
// than t, the monotonic reading only awake later. time.Time has no way to make
// one, so the reading is set in place.
func slept(t *testing.T, at time.Time, wall, awake time.Duration) time.Time {
	t.Helper()
	later := at.Add(wall)
	type raw struct {
		wall uint64
		ext  int64
		loc  *time.Location
	}
	(*raw)(unsafe.Pointer(&later)).ext = (*raw)(unsafe.Pointer(&at)).ext + int64(awake)
	if later.Sub(at) != awake {
		t.Fatalf("fixture: monotonic difference %s", later.Sub(at))
	}
	return later
}

// The age of a scan and of a plan counts the time the Mac slept.
func TestAgeCountsSleep(t *testing.T) {
	start := time.Now()
	woke := slept(t, start, 8*time.Hour, time.Minute)
	if got := age(woke, start); got != 8*time.Hour {
		t.Errorf("age = %s", got)
	}
	if age(woke, start) != age(woke.Round(0), start.Round(0)) {
		t.Error("the monotonic reading changes the age")
	}

	e := newEnv(t, spec{name: "a"})
	items := map[string]scanner.Item{}
	for _, it := range e.sess.Items() {
		items[it.ID] = it
	}
	e.p.session = func(string) (source, bool) {
		return fakeSession{items: items, state: scanner.Finished, ended: start}, true
	}
	e.now = start
	pl := e.mustMake([]string{"a"})
	pruned := e.mustMake([]string{"a"})
	e.now = woke
	if _, err := e.p.Take(pl.ID); !errors.Is(err, ErrPlanExpired) {
		t.Errorf("Take after a sleep: %v", err)
	}
	if n := e.p.Prune(woke); n != 2 {
		t.Errorf("Prune dropped %d, plan %s", n, pruned.ID)
	}
	if _, err := e.make([]string{"a"}); !errors.Is(err, ErrScanExpired) {
		t.Errorf("Make after a sleep: %v", err)
	}
}

// A dry run that outlasts the plan gives no plan that Take would refuse.
func TestReviewRefusesAnExpiredPlan(t *testing.T) {
	items, ids := many(1, 1)
	p := rootPlanner(t, items, nil)
	now := t0
	p.d.Now = func() time.Time { return now }
	pl, err := p.Make(Request{Session: "s", Items: ids})
	if err != nil {
		t.Fatal(err)
	}
	now = t0.Add(ScanTTL + time.Second)
	if _, err := p.Review(pl.ID, func(Accepted) (*RestoreFacts, *Rejected) { return nil, nil }); !errors.Is(err, ErrPlanExpired) {
		t.Errorf("Review: %v", err)
	}
}

func TestCloneSharesNoStops(t *testing.T) {
	p := &Plan{Accepted: []Accepted{{Item: scanner.Item{Stops: []string{"a"}}}}}
	c := clonePlan(p)
	c.Accepted[0].Item.Stops[0] = "b"
	if p.Accepted[0].Item.Stops[0] != "a" {
		t.Error("the copy shares the labels to stop")
	}
}

// Another copy with the same id is not the app: its rows are never named.
func TestSettingsOfNeverTakesAnotherCopy(t *testing.T) {
	snap := &perms.Snapshot{
		Apps: []perms.AppRef{{Key: "other", ID: "com.acme.foo", Path: "/Users/x/Applications/Foo.app"}},
		Rows: []perms.Row{{AppKey: "other", Service: "camera", Remove: perms.RemoveTccutil}},
	}
	f := SettingsOf(snap, SettingsQuery{BundleID: "com.acme.foo", BundlePath: "/Applications/Foo.app"})
	if len(f.Reset) != 0 || !slices.Contains(f.Left, LeftEntry{Plain: "Privacy and Security", Pane: perms.PanePrivacy}) {
		t.Errorf("%+v", f)
	}
}

// With unreadable permissions and a second copy, no reset of all is promised.
func TestNoResetAllWithAnotherCopy(t *testing.T) {
	q := newQuitEnv(t)
	q.bundle("b1", "k1", "com.acme.foo")
	q.bundle("b2", "k2", "com.acme.foo")
	q.factsErr = errors.New("no Full Disk Access")
	pl := q.mustRequest(nil, []string{"k1"}, "b1")
	want := LeftEntry{Plain: "Privacy and Security (another installed copy carries the same id)", Pane: perms.PanePrivacy}
	if len(pl.Settings) != 1 || pl.Settings[0].ResetAll || !slices.Contains(pl.Settings[0].Left, want) {
		t.Errorf("%+v", pl.Settings)
	}
}

func TestShellQuoteOfASignFirst(t *testing.T) {
	if got := ShellQuote("=ls"); got != "'=ls'" {
		t.Errorf("ShellQuote = %s", got)
	}
	if got := ShellQuote("a=b"); got != "a=b" {
		t.Errorf("ShellQuote = %s", got)
	}
}

// A label that would be read as an option gets no stop-daemon line.
func TestNoStopLineForALabelThatLooksLikeAnOption(t *testing.T) {
	t.Cleanup(paths.SetSystemRootForTest(t.TempDir()))
	folder, err := paths.SystemPath(root.DaemonFolder)
	if err != nil {
		t.Fatal(err)
	}
	it := scanner.Item{Path: folder + "/-x.plist", App: "com.acme.foo"}
	if SystemLabel(it) != "-x" {
		t.Fatalf("fixture: label %q", SystemLabel(it))
	}
	if got := SystemCommands(it); len(got) != 1 {
		t.Errorf("%q", got)
	}
}

// A mark of the scan that the root planner does not ask again refuses the item.
func TestRootPlanRefusesAnUnknownMark(t *testing.T) {
	it := sysItem("a", 1)
	it.Blocked = "a-new-mark"
	p := rootPlanner(t, map[string]scanner.Item{"a": it}, nil)
	pl, err := p.Make(Request{Session: "s", Items: []string{"a"}})
	if err != nil {
		t.Fatal(err)
	}
	wantRejected(t, pl, ReasonPolicy)
}

func TestAFolderSizeItemNamedTwiceComesOnce(t *testing.T) {
	sess, _ := filesSession(t, "files")
	home, err := paths.Expand("~")
	if err != nil {
		t.Fatal(err)
	}
	if home, err = filepath.EvalSymlinks(home); err != nil {
		t.Fatal(err)
	}
	cat, err := catalogue.Default()
	if err != nil {
		t.Fatal(err)
	}
	res, err := sizes.Walk(context.Background(), sizes.NewSource(home, cat), sizes.Options{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := (&scanner.Scanner{Catalogue: cat, Now: time.Now}).SizeItems(context.Background(), sess, home, res.Nodes)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if it, ok := sess.Item(r.ID); ok && it.Node {
			if got := SelectResult(sess, Selection{Named: []string{it.ID, it.ID}}); len(got.IDs) != 1 {
				t.Errorf("ids = %q", got.IDs)
			}
			return
		}
	}
	t.Fatalf("no item of Folder sizes in %d rows", len(rows))
}
