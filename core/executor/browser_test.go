//go:build preentest

package executor

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/plan"
	"github.com/iRavenIO/preen/core/records"
	"github.com/iRavenIO/preen/core/root"
	"github.com/iRavenIO/preen/core/scanner"
)

const chromeDefault = "Library/Application Support/Google/Chrome/Default"

// keptNames are files of a profile that no run may touch.
var keptNames = []string{"Login Data", "Bookmarks", "Preferences"}

type bx struct {
	t      *testing.T
	home   string
	dir    string // the Default profile of Chrome
	h      *harness
	it     scanner.Item
	moves  []string // names asked to be moved, in order
	moveAt func(n int, path string) error
	opens  int
	openBy func(n int, targets []scanner.OpenTarget) []scanner.OpenState
}

type bxMover struct{ x *bx }

func (m bxMover) Move(p string) (string, error) {
	rel, _ := filepath.Rel(m.x.dir, p)
	m.x.moves = append(m.x.moves, rel)
	if m.x.moveAt != nil {
		if err := m.x.moveAt(len(m.x.moves), p); err != nil {
			return "", err
		}
	}
	return newHarness(m.x.t).mover.Move(p)
}

var historyFiles = []string{"History-shm", "History-wal", "History-journal", "History"}

func newBX(t *testing.T) *bx {
	t.Helper()
	return newBXAt(t, fakeHome(t), newHarness(t))
}

// newBXAt makes the profile in a fake home that a harness already has.
func newBXAt(t *testing.T, home string, h *harness) *bx {
	t.Helper()
	x := &bx{t: t, home: home, dir: filepath.Join(home, chromeDefault), h: h}
	for _, n := range append(slices.Clone(historyFiles), keptNames...) {
		text := n
		if n == "History-journal" {
			text = ""
		}
		put(t, filepath.Join(x.dir, n), text)
	}
	x.h.mover = bxMover{x}
	inner := x.h.tweak
	x.h.tweak = func(d *Deps) {
		if inner != nil {
			inner(d)
		}
		d.OpenBy = func(_ context.Context, targets []scanner.OpenTarget) []scanner.OpenState {
			x.opens++
			if x.openBy != nil {
				return x.openBy(x.opens, targets)
			}
			return make([]scanner.OpenState, len(targets))
		}
	}
	oldWait, oldPause := holdWait, holdPause
	holdWait, holdPause = 200*time.Millisecond, 10*time.Millisecond
	t.Cleanup(func() { holdWait, holdPause = oldWait, oldPause; beforeMember = nil })
	x.it = x.scan()["Default"]
	return x
}

// scan gives the history items by profile.
func (x *bx) scan() map[string]scanner.Item {
	x.t.Helper()
	c, err := catalogue.Default()
	if err != nil {
		x.t.Fatal(err)
	}
	sess, err := (&scanner.Scanner{Catalogue: c}).Scan(context.Background(), []string{scanner.PrivacyModule}, nil)
	if err != nil {
		x.t.Fatal(err)
	}
	out := map[string]scanner.Item{}
	for _, it := range sess.Items() {
		if it.Group == catalogue.SourceBrowserHistory {
			out[it.Label] = it
		}
	}
	return out
}

func (x *bx) run(dry bool) Result {
	x.t.Helper()
	rs, _, err := x.h.run(accept(x.it), dry)
	if err != nil {
		x.t.Fatal(err)
	}
	return only(x.t, rs)
}

func (x *bx) keptStay() {
	x.t.Helper()
	for _, n := range keptNames {
		if !exists(filepath.Join(x.dir, n)) {
			x.t.Errorf("%s is gone", n)
		}
	}
}

// untouched asks that nothing was moved and every file of the set is there.
func (x *bx) untouched() {
	x.t.Helper()
	if len(x.moves) != 0 {
		x.t.Errorf("moved %v", x.moves)
	}
	x.keptStay()
}

func TestBrowserSetMovesInOrderAndIsLogged(t *testing.T) {
	x := newBX(t)
	r := x.run(false)
	want(t, r, Trashed, "")
	if !slices.Equal(x.moves, historyFiles) {
		t.Errorf("order = %v", x.moves)
	}
	if r.Detail != "4 files moved to the Trash" || !strings.HasSuffix(r.TrashedTo, "History") {
		t.Errorf("result = %+v", r)
	}
	if len(x.h.logged) != 4 {
		t.Fatalf("log = %+v", x.h.logged)
	}
	for i, l := range x.h.logged {
		if l.Item != x.it.ID || l.State != records.Trashed || l.Path != filepath.Join(x.dir, historyFiles[i]) || !exists(l.TrashedTo) {
			t.Errorf("line %d = %+v", i, l)
		}
	}
	x.keptStay()
}

func TestBrowserSetAsTheBrowserLeftItAtQuit(t *testing.T) {
	x := newBX(t)
	// New sizes, History as a new plain file, -wal gone, a new sidecar.
	put(t, filepath.Join(x.dir, "History.new"), "written at quit, longer than before")
	if err := os.Rename(filepath.Join(x.dir, "History.new"), filepath.Join(x.dir, "History")); err != nil {
		t.Fatal(err)
	}
	os.Remove(filepath.Join(x.dir, "History-wal"))
	put(t, filepath.Join(x.dir, "Shortcuts"), "new database")
	want(t, x.run(false), Trashed, "")
	if got := []string{"Shortcuts", "History-shm", "History-journal", "History"}; !slices.Equal(x.moves, got) {
		t.Errorf("moves = %v", x.moves)
	}
	x.keptStay()
}

func TestBrowserSetStopsWhenTheBrowserStartsAgain(t *testing.T) {
	x := newBX(t)
	x.it.Owners = []string{"com.google.Chrome"}
	x.moveAt = func(n int, _ string) error {
		x.h.ownerRun["com.google.Chrome"] = true
		return nil
	}
	r := x.run(false)
	want(t, r, Failed, ReasonOwnerRunning)
	if len(x.moves) != 1 {
		t.Errorf("files moved under a running browser: %v", x.moves)
	}
	if !strings.Contains(r.Detail, "only 1 of 4") || !strings.HasSuffix(r.Detail, "not moved: History-wal, History-journal, History") {
		t.Errorf("detail = %q", r.Detail)
	}
	last := x.h.logged[len(x.h.logged)-1]
	if last.State != records.Failed || last.TrashedTo != "" || last.Bytes != 0 {
		t.Errorf("closing line = %+v", last)
	}
}

func TestBrowserSetRefusals(t *testing.T) {
	outside := func(x *bx) string {
		p := filepath.Join(x.home, "other")
		put(x.t, p, "other")
		return p
	}
	wal := func(x *bx) string { return filepath.Join(x.dir, "History-wal") }
	for name, c := range map[string]struct {
		change func(x *bx)
		st     State
		reason string
	}{
		"folder replaced": {func(x *bx) {
			os.Rename(x.dir, x.dir+" old")
			for _, n := range append(slices.Clone(historyFiles[3:]), keptNames...) {
				put(x.t, filepath.Join(x.dir, n), "")
			}
		}, Skipped, ReasonChanged},
		"folder a link": {func(x *bx) {
			os.Rename(x.dir, x.dir+" old")
			os.Symlink(x.dir+" old", x.dir)
		}, Skipped, ReasonLink},
		"member a link": {func(x *bx) {
			os.Remove(wal(x))
			os.Symlink(outside(x), wal(x))
		}, Skipped, ReasonChanged},
		"member a FIFO": {func(x *bx) {
			os.Remove(wal(x))
			unix.Mkfifo(wal(x), 0o600)
		}, Skipped, ReasonChanged},
		"member a hard link": {func(x *bx) {
			os.Remove(wal(x))
			os.Link(filepath.Join(x.dir, "Login Data"), wal(x))
		}, Skipped, ReasonChanged},
		"another owner": {func(x *bx) {
			old := currentUID
			currentUID = func() uint32 { return old() + 1 }
			x.t.Cleanup(func() { currentUID = old })
		}, Skipped, ReasonChanged},
		"hot journal": {func(x *bx) {
			put(x.t, filepath.Join(x.dir, "History-journal"), "half")
		}, Skipped, ReasonHotJournal},
		"all gone": {func(x *bx) {
			for _, n := range historyFiles {
				os.Remove(filepath.Join(x.dir, n))
			}
		}, Skipped, ReasonGone},
		"owner runs":    {func(x *bx) { x.h.ownerRun["com.google.Chrome"] = true }, Skipped, ReasonOwnerRunning},
		"owner unknown": {func(x *bx) { x.h.ownerErr = errors.New("no list") }, Skipped, ReasonOwnerUnknown},
		"ignored":       {func(x *bx) { x.h.ignored = []string{wal(x)} }, Skipped, ReasonIgnored},
	} {
		t.Run(name, func(t *testing.T) {
			x := newBX(t)
			c.change(x)
			want(t, x.run(false), c.st, c.reason)
			x.untouched()
		})
	}
}

func TestBrowserSetAlteredPlanIsRefused(t *testing.T) {
	for name, change := range map[string]func(a *plan.Accepted){
		"permanent":        func(a *plan.Accepted) { a.Action = plan.ActionDeletePermanently },
		"delete":           func(a *plan.Accepted) { a.Action = plan.ActionDelete },
		"other module":     func(a *plan.Accepted) { a.Item.Module = "cleanup" },
		"bookmarks":        func(a *plan.Accepted) { a.Item.Members = []scanner.Member{{Path: "Bookmarks"}} },
		"out of profile":   func(a *plan.Accepted) { a.Item.Members = []scanner.Member{{Path: "../Profile 1/History"}} },
		"other item place": func(a *plan.Accepted) { a.Item.Path = filepath.Join(filepath.Dir(a.Item.Path), "Login Data") },
	} {
		t.Run(name, func(t *testing.T) {
			x := newBX(t)
			p := accept(x.it)
			change(&p.Accepted[0])
			p.Removal = plan.RemovalDeletePermanently
			rs, _, err := x.h.run(p, false)
			if err != nil {
				t.Fatal(err)
			}
			want(t, only(t, rs), Failed, ReasonPolicy)
			x.untouched()
		})
	}
}

func TestBrowserSetNeverAsRoot(t *testing.T) {
	x := newBX(t)
	inner := x.h.tweak
	x.h.tweak = func(d *Deps) { inner(d); d.IsRoot = func() bool { return true } }
	want(t, x.run(false), Failed, ReasonPolicy)
	x.untouched()
}

func TestBrowserSetNeverByTheRootEngine(t *testing.T) {
	x := newBX(t)
	// A root executor takes the root branch, which has no way for a set.
	r := &run{e: &Executor{d: Deps{RootMover: noRootMover{t}}}}
	want(t, r.item(context.Background(), accept(x.it).Accepted[0]), Failed, ReasonPolicy)
	x.untouched()
}

func TestBrowserSetWaitsForTheHolder(t *testing.T) {
	held := func(by string, unknown bool) func([]scanner.OpenTarget) []scanner.OpenState {
		return func(ts []scanner.OpenTarget) []scanner.OpenState {
			out := make([]scanner.OpenState, len(ts))
			out[len(out)-1] = scanner.OpenState{By: by, Unknown: unknown}
			return out
		}
	}
	t.Run("ends", func(t *testing.T) {
		x := newBX(t)
		holdWait = 5 * time.Second
		x.openBy = func(n int, ts []scanner.OpenTarget) []scanner.OpenState {
			if n < 3 {
				return held("Safari Helper", false)(ts)
			}
			return make([]scanner.OpenState, len(ts))
		}
		want(t, x.run(false), Trashed, "")
		if x.opens < 2 || len(x.moves) != 4 {
			t.Errorf("looks %d, moves %v", x.opens, x.moves)
		}
	})
	t.Run("stays", func(t *testing.T) {
		x := newBX(t)
		x.openBy = func(_ int, ts []scanner.OpenTarget) []scanner.OpenState { return held("Safari Helper", false)(ts) }
		r := x.run(false)
		want(t, r, Skipped, ReasonFileOpen)
		if r.Detail != "Safari Helper still uses these files." {
			t.Errorf("detail = %q", r.Detail)
		}
		x.untouched()
	})
	t.Run("check fails", func(t *testing.T) {
		x := newBX(t)
		x.openBy = func(_ int, ts []scanner.OpenTarget) []scanner.OpenState { return held("", true)(ts) }
		want(t, x.run(false), Skipped, ReasonOpenUnknown)
		x.untouched()
	})
	t.Run("no check", func(t *testing.T) {
		x := newBX(t)
		x.h.tweak = nil
		want(t, x.run(false), Skipped, ReasonOpenUnknown)
		x.untouched()
	})
	t.Run("cancel", func(t *testing.T) {
		x := newBX(t)
		holdWait = time.Minute
		ctx, cancel := context.WithCancel(context.Background())
		x.openBy = func(_ int, ts []scanner.OpenTarget) []scanner.OpenState {
			cancel()
			return held("Safari Helper", false)(ts)
		}
		rs, _, err := x.h.runCtx(ctx, accept(x.it), false, nil)
		if err != nil {
			t.Fatal(err)
		}
		want(t, only(t, rs), Skipped, ReasonCancelled)
		x.untouched()
	})
}

func TestBrowserSetFirstFailureStops(t *testing.T) {
	x := newBX(t)
	put(t, filepath.Join(x.dir, "Visited Links"), "v")
	x.moveAt = func(n int, _ string) error {
		if n == 2 {
			return errors.New("the Trash is full")
		}
		return nil
	}
	r := x.run(false)
	want(t, r, Failed, ReasonTrashFailed)
	if len(x.moves) != 2 {
		t.Errorf("moves = %v", x.moves)
	}
	if r.Detail != "only 1 of 5 files moved to the Trash: Visited Links; not moved: History-shm, History-wal, History-journal, History; the Trash is full" {
		t.Errorf("detail = %q", r.Detail)
	}
	for _, n := range historyFiles {
		if !exists(filepath.Join(x.dir, n)) {
			t.Errorf("%s is gone", n)
		}
	}
	x.keptStay()
}

func TestBrowserSetNoTrashDeletesNothing(t *testing.T) {
	x := newBX(t)
	x.moveAt = func(int, string) error { return errors.New("no Trash on this volume") }
	r := x.run(false)
	want(t, r, Failed, ReasonTrashFailed)
	if !strings.HasPrefix(r.Detail, "nothing was moved") || strings.Contains(r.Detail, "removed") {
		t.Errorf("detail = %q", r.Detail)
	}
	for _, n := range historyFiles {
		if !exists(filepath.Join(x.dir, n)) {
			t.Errorf("%s is gone", n)
		}
	}
}

func TestBrowserSetMemberSwappedBeforeItsMove(t *testing.T) {
	x := newBX(t)
	beforeMember = func(p string) {
		if filepath.Base(p) == "History" {
			os.Rename(p, p+" old")
			put(t, p, "another")
		}
	}
	want(t, x.run(false), Failed, ReasonChanged)
	if !exists(filepath.Join(x.dir, "History")) {
		t.Error("the new file was moved")
	}
}

func TestBrowserSetDryRun(t *testing.T) {
	x := newBX(t)
	before := snap(t, x.home, true)
	r := x.run(true)
	want(t, r, Trashed, "")
	if r.Detail != "would move 4 files to the Trash: History-shm, History-wal, History-journal, History" {
		t.Errorf("detail = %q", r.Detail)
	}
	after := snap(t, x.home, true)
	if len(before) != len(after) || len(x.moves) != 0 {
		t.Errorf("a dry run changed something: %v", x.moves)
	}
}

func TestBrowserSetTwoProfilesOneBroken(t *testing.T) {
	x := newBX(t)
	other := filepath.Join(filepath.Dir(x.dir), "Profile 1")
	put(t, filepath.Join(other, "History"), "h")
	items := x.scan()
	put(t, filepath.Join(x.dir, "History-journal"), "half")
	rs, _, err := x.h.run(accept(items["Default"], items["Profile 1"]), false)
	if err != nil || len(rs) != 2 {
		t.Fatal(rs, err)
	}
	byID := map[string]Result{}
	for _, r := range rs {
		byID[r.ItemID] = r
	}
	want(t, byID[items["Default"].ID], Skipped, ReasonHotJournal)
	want(t, byID[items["Profile 1"].ID], Trashed, "")
	if exists(filepath.Join(other, "History")) || !exists(filepath.Join(x.dir, "History")) {
		t.Error("the wrong profile moved")
	}
}

func TestBrowserSetWithAQuit(t *testing.T) {
	const chrome = "com.google.Chrome"
	for name, c := range map[string]struct {
		journal string
		dry     bool
		st      State
		reason  string
		reopens int
	}{
		"cleans and opens again":   {st: Trashed, reopens: 1},
		"journal left by the quit": {journal: "half", st: Skipped, reason: ReasonHotJournal, reopens: 1},
		"dry run":                  {journal: "in use", dry: true, st: Trashed},
	} {
		t.Run(name, func(t *testing.T) {
			f := newOQFix(t)
			f.followOwners(chrome)
			x := newBXAt(t, f.home, f.h)
			gone := f.apps.onGone
			f.apps.onGone = func() {
				gone()
				put(t, filepath.Join(x.dir, "History-journal"), c.journal)
			}
			if c.dry {
				put(t, filepath.Join(x.dir, "History-journal"), c.journal)
			}
			p := &plan.Plan{ID: "plan-1", QuitOwners: []string{chrome},
				Accepted:   []plan.Accepted{{Item: x.it, Action: plan.ActionTrash, QuitOwners: []string{chrome}}},
				OwnerQuits: []plan.OwnerQuit{{BundleID: chrome, Name: "Chrome", BundlePath: "/Applications/Google Chrome.app", Items: 1}}}
			rs, _, err := f.runWith(p, c.dry)
			if err != nil {
				t.Fatal(err)
			}
			want(t, only(t, rs), c.st, c.reason)
			if len(f.reopened) != c.reopens {
				t.Errorf("reopened %v (%+v)", f.reopened, f.reports)
			}
			if (c.dry || c.st != Trashed) && len(x.moves) != 0 {
				t.Errorf("moved %v", x.moves)
			}
			x.keptStay()
		})
	}
}

// noRootMover is a root mover that must never be asked.
type noRootMover struct{ t *testing.T }

func (m noRootMover) Begin(ctx context.Context) (context.Context, func(), error) {
	return ctx, func() {}, nil
}

func (m noRootMover) Move(context.Context, root.MoveRequest) (root.MoveResult, error) {
	m.t.Error("the root mover was asked")
	return root.MoveResult{}, nil
}

// safari makes the fixture one Safari item: the cookies, one plain file, or the
// history of the first profile.
func (x *bx) safari(group, rel string) {
	x.t.Helper()
	path := filepath.Join(x.home, rel)
	put(x.t, path, "safari")
	c, err := catalogue.Default()
	if err != nil {
		x.t.Fatal(err)
	}
	sess, err := (&scanner.Scanner{Catalogue: c}).Scan(context.Background(), []string{scanner.PrivacyModule}, nil)
	if err != nil {
		x.t.Fatal(err)
	}
	for _, it := range sess.Items() {
		if it.Group == group && it.Path == path {
			x.it, x.dir = it, filepath.Dir(path)
			return
		}
	}
	x.t.Fatalf("no item for %s", rel)
}

const safariCookies = "Library/Containers/com.apple.Safari/Data/Library/Cookies/Cookies.binarycookies"

func TestSafariCookiesStayWhenSafariStartsBeforeTheMove(t *testing.T) {
	x := newBX(t)
	x.safari(catalogue.SourceBrowserCookies, safariCookies)
	// Safari starts while Preen looks at the open files, after the first check.
	x.openBy = func(_ int, ts []scanner.OpenTarget) []scanner.OpenState {
		x.h.ownerRun["com.apple.Safari"] = true
		return make([]scanner.OpenState, len(ts))
	}
	want(t, x.run(false), Skipped, ReasonOwnerRunning)
	if len(x.moves) != 0 || !exists(x.it.Path) {
		t.Errorf("moved %v", x.moves)
	}
}

func TestSafariHistoryServiceHoldsSaysTheNextStep(t *testing.T) {
	x := newBX(t)
	x.safari(catalogue.SourceBrowserHistory, "Library/Safari/History.db")
	x.openBy = func(_ int, ts []scanner.OpenTarget) []scanner.OpenState {
		out := make([]scanner.OpenState, len(ts))
		out[0].By = "com.apple.Safari.History"
		return out
	}
	r := x.run(false)
	want(t, r, Skipped, ReasonFileOpen)
	if r.Detail != "Safari's history service still uses these files. Log out and in again, then clean." {
		t.Errorf("detail = %q", r.Detail)
	}
}

func TestBrowserSetOneUnverifiedSaysSo(t *testing.T) {
	x := newBX(t)
	calls := 0
	lstatTrashed = func(p string, st *unix.Stat_t) error {
		if calls++; calls == 2 {
			return unix.EPERM
		}
		return unix.Lstat(p, st)
	}
	t.Cleanup(func() { lstatTrashed = unix.Lstat })
	r := x.run(false)
	want(t, r, Trashed, ReasonUnverified)
	if r.Detail != "4 files moved to the Trash" || len(x.moves) != 4 {
		t.Errorf("result = %+v, moves %v", r, x.moves)
	}
	if last := x.h.logged[len(x.h.logged)-1]; len(x.h.logged) != 5 || last.Reason != ReasonUnverified || last.Bytes != 0 {
		t.Errorf("log = %+v", x.h.logged)
	}
}

func TestBrowserSetFileChangedOnItsWay(t *testing.T) {
	for name, c := range map[string]struct {
		safari bool
		at     int // the move whose file is replaced just before it
		detail string
	}{
		"only file": {safari: true, at: 1,
			detail: "Cookies.binarycookies changed on the way and is in the Trash"},
		"first": {at: 1,
			detail: "History-shm changed on the way and is in the Trash; still in place: History-wal, History-journal, History"},
		"middle": {at: 2,
			detail: "only 1 of 4 files moved to the Trash: History-shm; History-wal changed on the way and is in the Trash; not moved: History-journal, History"},
		"last": {at: 4,
			detail: "only 3 of 4 files moved to the Trash: History-shm, History-wal, History-journal; History changed on the way and is in the Trash"},
	} {
		t.Run(name, func(t *testing.T) {
			x := newBX(t)
			if c.safari {
				x.safari(catalogue.SourceBrowserCookies, safariCookies)
			}
			var changed string
			x.moveAt = func(n int, p string) error {
				if n == c.at {
					changed = p
					if err := os.Rename(p, p+" old"); err != nil {
						return err
					}
					put(t, p, "written again")
				}
				return nil
			}
			r := x.run(false)
			want(t, r, Failed, ReasonChangedDuringTrash)
			if r.Detail != c.detail {
				t.Errorf("detail = %q", r.Detail)
			}
			if strings.Contains(r.Detail, "nothing was moved") || strings.Contains(r.Detail, "still in place: "+filepath.Base(changed)) {
				t.Errorf("the file is said to be in its place: %q", r.Detail)
			}
			if r.TrashedTo == "" || !exists(r.TrashedTo) {
				t.Errorf("no place in the result: %+v", r)
			}
			if !slices.ContainsFunc(x.h.logged, func(l records.Record) bool {
				return l.Path == changed && l.State == records.Failed && l.TrashedTo == r.TrashedTo
			}) {
				t.Errorf("no line holds the place: %+v", x.h.logged)
			}
		})
	}
}

// A file that moved without a line in the log can be found only by the result.
func TestBrowserSetLogFailsAfterAMove(t *testing.T) {
	x := newBX(t)
	x.h.logErr = func(n int) error {
		if n == 2 {
			return errors.New("disk full")
		}
		return nil
	}
	rs, _, err := x.h.run(accept(x.it), false)
	if err == nil {
		t.Error("the run does not say that the log failed")
	}
	r := only(t, rs)
	want(t, r, Failed, ReasonLogFailed)
	if len(x.moves) != 2 || filepath.Base(r.TrashedTo) != historyFiles[1] || !exists(r.TrashedTo) {
		t.Errorf("moves = %v, result = %+v", x.moves, r)
	}
	x.keptStay()
}
