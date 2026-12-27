//go:build preentest

package root

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/records"
)

// stWorld is the world of the startup tests: the world of the mover tests with
// a fake launchd, the rows of the two system folders given by the test (package
// startup is not run here), a keeper, and the person.
type stWorld struct {
	*swWorld
	mw *mworld
	k  *StartupKeeper
	p  Person

	mu     sync.Mutex
	rows   []StartupRow // what the folders "show", in any order
	reads  int
	gotUID []uint32 // the person of each reading
	agents []string // "uid label" of each stop of an agent
	agentX int      // the exit status of the stop of an agent
	// keepLoaded leaves a stopped agent listed as loaded, so that a test says
	// when launchd drops it.
	keepLoaded bool
	notLis     map[string]bool
}

const (
	goneAppID         = "com.gone.app"
	goneHelperLabel   = "com.gone.app.helper"
	goneHelperTool    = "/Library/PrivilegedHelperTools/com.gone.app.helper"
	startupAgentLabel = "com.example.agent"
)

func newST(t *testing.T) *stWorld {
	t.Helper()
	sw := newSW(t)
	mw := mworldOf(t, sw.world)
	t.Cleanup(SetAdminForTest(func(uint32) (bool, error) { return true, nil }))
	k, err := NewStartupKeeper(mw.store)
	if err != nil {
		t.Fatal(err)
	}
	w := &stWorld{swWorld: sw, mw: mw, k: k, p: personOf(t), notLis: map[string]bool{}}
	prev := readSystemRows
	readSystemRows = w.read
	t.Cleanup(func() { readSystemRows = prev })
	prevLoaded := agentLoadedNow
	agentLoadedNow = func(ctx context.Context, p Person, label string) string {
		w.mu.Lock()
		defer w.mu.Unlock()
		for _, r := range w.rows {
			if r.Kind == rowAgent && r.Label == label {
				return r.Loaded
			}
		}
		return "unknown"
	}
	t.Cleanup(func() { agentLoadedNow = prevLoaded })
	t.Cleanup(SetAgentBootoutForTest(func(ctx context.Context, uid uint32, label string) (int, string, error) {
		w.mu.Lock()
		defer w.mu.Unlock()
		w.agents = append(w.agents, fmt.Sprintf("%d %s", uid, label))
		if w.agentX == 0 && !w.keepLoaded {
			// launchd took the request: the agent is gone from its list.
			for i := range w.rows {
				if w.rows[i].Kind == rowAgent && w.rows[i].Label == label {
					w.rows[i].Loaded = "no"
				}
			}
		}
		return w.agentX, "", nil
	}))
	return w
}

// read is what the two folders show: the rows of the test with the identity of
// their plist as it is on disk now.
func (w *stWorld) read(ctx context.Context, p Person) (startupList, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.reads++
	w.gotUID = append(w.gotUID, p.UID())
	var out startupList
	for _, r := range w.rows {
		var ident Identity
		var st unix.Stat_t
		if unix.Lstat(filepath.Join(w.sys, r.Plist), &st) == nil {
			ident = identityOfStat(&st)
		} else {
			continue // a plist that is gone is not listed
		}
		out.rows = append(out.rows, rowFacts{row: r, ident: ident})
	}
	return out, nil
}

// set puts a row in the folders, or changes the one with that kind and label.
func (w *stWorld) set(r StartupRow) {
	w.mu.Lock()
	defer w.mu.Unlock()
	// A row that says its program is missing names one that is: root does not
	// follow a link at removal, and offers Remove only for a program that is gone.
	if r.ProgramState == "missing" && r.Program == "/usr/local/bin/exampled" {
		r.Program = "/usr/local/bin/gone"
	}
	for i := range w.rows {
		if w.rows[i].Kind == r.Kind && w.rows[i].Label == r.Label {
			w.rows[i] = r
			return
		}
	}
	w.rows = append(w.rows, r)
}

// edit changes the row of a label in the folders.
func (w *stWorld) edit(label string, f func(*StartupRow)) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for i := range w.rows {
		if w.rows[i].Label == label {
			f(&w.rows[i])
			return
		}
	}
	w.t.Fatalf("no row %s", label)
}

func daemonRow(label string) StartupRow {
	return StartupRow{Kind: rowDaemon, Scope: "system", Label: label, Plist: "/Library/LaunchDaemons/" + label + ".plist", State: rowOK,
		Program: "/usr/local/bin/exampled", ProgramState: "present", Enabled: "on", Loaded: "no", Running: "no", Change: "administrator",
		Signature: "developer-id", SignedBy: "Example Ltd"}
}

func agentRow(label string) StartupRow {
	r := daemonRow(label)
	r.Kind, r.Plist = rowAgent, "/Library/LaunchAgents/"+label+".plist"
	return r
}

// agent writes the plist of an agent of /Library/LaunchAgents.
func (w *stWorld) agentPlist(label, more string) string {
	p := w.lib("LaunchAgents", label+".plist")
	w.write(p, daemonXML(label, more))
	return p
}

func (w *stWorld) snap() StartupView {
	w.t.Helper()
	v, err := w.k.Snapshot(context.Background(), w.p)
	if err != nil {
		w.t.Fatal(err)
	}
	return v
}

func rowOfView(t *testing.T, v StartupView, label string) StartupRow {
	t.Helper()
	for _, r := range v.Rows {
		if r.Label == label {
			return r
		}
	}
	t.Fatalf("no row %s in the snapshot", label)
	return StartupRow{}
}

func (w *stWorld) change(v StartupView, label, action string, dry bool) (StartupResult, error) {
	w.t.Helper()
	row := rowOfView(w.t, v, label).ID
	req := StartupChangeRequest{Snapshot: v.ID, Row: row, Action: action, DryRun: dry}
	if !dry {
		req.Confirm = v.ID + "/" + row
	}
	return w.k.Change(context.Background(), w.p, req)
}

func (w *stWorld) mustChange(v StartupView, label, action string) StartupResult {
	w.t.Helper()
	res, err := w.change(v, label, action, false)
	if err != nil {
		w.t.Fatalf("%s %s: %v", action, label, err)
	}
	return res
}

func wantResult(t *testing.T, res StartupResult, state, reason string) {
	t.Helper()
	if res.State != state || res.Reason != reason {
		t.Fatalf("state %s reason %s (%s), want %s %s", res.State, res.Reason, res.Detail, state, reason)
	}
}

// ---- the snapshot ----

// Ids are stable, and a locked row, a row with another file name or an agent offers no switch.
func TestSnapshotGivesIdsAndTheActionsOfEachRow(t *testing.T) {
	w := newST(t)
	for _, l := range []string{"com.b.daemon", "com.a.daemon", "com.c.off", "com.d.broken", "com.e.locked", "com.f.name"} {
		w.plist(l, "")
	}
	w.agentPlist(startupAgentLabel, programKeys("/usr/local/bin/exampled"))
	w.agentPlist("com.example.agentbroken", programKeys("/usr/local/bin/gone"))
	w.set(daemonRow("com.b.daemon"))
	w.set(daemonRow("com.a.daemon"))
	off := daemonRow("com.c.off")
	off.Enabled = "off"
	w.set(off)
	br := daemonRow("com.d.broken")
	br.ProgramState, br.Broken = "missing", true
	w.set(br)
	lk := daemonRow("com.e.locked")
	lk.Locks, lk.WhyNot = []string{"protected"}, "protected"
	w.set(lk)
	nm := daemonRow("com.f.name")
	nm.Plist = "/Library/LaunchDaemons/com.f.name.plist"
	nm.Label = "com.f.other"
	w.set(nm)
	w.set(agentRow(startupAgentLabel))
	ab := agentRow("com.example.agentbroken")
	ab.ProgramState, ab.Broken = "missing", true
	w.set(ab)

	v := w.snap()
	wantIDs := map[string]string{"com.a.daemon": "d1", "com.b.daemon": "d2", "com.c.off": "d3", "com.d.broken": "d4",
		"com.e.locked": "d5", "com.f.other": "d6", "com.example.agent": "a1", "com.example.agentbroken": "a2"}
	wantActs := map[string][]string{
		"com.a.daemon": {"disable"}, "com.b.daemon": {"disable"}, "com.c.off": {"enable"},
		"com.d.broken": {"disable", "remove"}, "com.e.locked": {}, "com.f.other": {},
		"com.example.agent": {}, "com.example.agentbroken": {"remove"},
	}
	if len(v.Rows) != len(wantIDs) {
		t.Fatalf("%d rows, want %d", len(v.Rows), len(wantIDs))
	}
	for _, r := range v.Rows {
		if wantIDs[r.Label] != r.ID {
			t.Errorf("%s has the id %s, want %s", r.Label, r.ID, wantIDs[r.Label])
		}
		if !reflect.DeepEqual(r.Actions, wantActs[r.Label]) {
			t.Errorf("%s offers %v, want %v", r.Label, r.Actions, wantActs[r.Label])
		}
		if r.Change != "administrator" {
			t.Errorf("%s: change %q", r.Label, r.Change)
		}
	}
	if r := rowOfView(t, v, "com.f.other"); r.NoAction != "name" {
		t.Errorf("a plist named otherwise than its label: %+v", r)
	}
	if !strings.HasPrefix(v.ID, "RS") || len(v.ID) > 40 {
		t.Errorf("snapshot id %q", v.ID)
	}
	// The same rows give the same ids again, with another snapshot id.
	v2 := w.snap()
	if v2.ID == v.ID || rowOfView(t, v2, "com.c.off").ID != "d3" {
		t.Errorf("second snapshot %s, row %s", v2.ID, rowOfView(t, v2, "com.c.off").ID)
	}
	// The rows were read for the person the engine acts for, and nobody else.
	for _, u := range w.gotUID {
		if u != w.p.UID() {
			t.Errorf("a reading for user %d", u)
		}
	}
}

// A snapshot is the person's alone, at most eight are kept, and each for 15 minutes.
func TestSnapshotIsBoundToThePersonKeptEightAndFifteenMinutes(t *testing.T) {
	w := newST(t)
	w.plist("com.a.daemon", "")
	w.set(daemonRow("com.a.daemon"))
	now := time.Date(2026, 11, 17, 10, 0, 0, 0, time.UTC)
	w.k.now = func() time.Time { return now }

	v := w.snap()
	row := rowOfView(t, v, "com.a.daemon").ID
	other, err := NewPersonForTest(w.p.UID()+1, w.p.GID(), "other", personHome)
	if err != nil {
		t.Fatal(err)
	}
	// Another uid cannot use it: the same error as for an id that does not exist.
	_, err = w.k.Change(context.Background(), other, StartupChangeRequest{Snapshot: v.ID, Row: row, Action: "disable", DryRun: true})
	if !errors.Is(err, ErrNoSnapshot) {
		t.Errorf("another person: %v", err)
	}
	_, err = w.k.Change(context.Background(), w.p, StartupChangeRequest{Snapshot: "RS0000000000000000", Row: row, Action: "disable", DryRun: true})
	if !errors.Is(err, ErrNoSnapshot) {
		t.Errorf("an unknown snapshot: %v", err)
	}
	if _, err := w.k.Change(context.Background(), w.p, StartupChangeRequest{Snapshot: v.ID, Row: "d99", Action: "disable", DryRun: true}); !errors.Is(err, ErrUnknownRow) {
		t.Errorf("an unknown row: %v", err)
	}
	if _, err := w.k.Change(context.Background(), w.p, StartupChangeRequest{Snapshot: v.ID, Row: row, Action: "restart", DryRun: true}); !errors.Is(err, ErrBadAction) {
		t.Errorf("an unknown action: %v", err)
	}
	// The other person's own snapshot is theirs, and does not push out ours.
	ov, err := w.k.Snapshot(context.Background(), other)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.k.Change(context.Background(), w.p, StartupChangeRequest{Snapshot: ov.ID, Row: row, Action: "disable", DryRun: true}); !errors.Is(err, ErrNoSnapshot) {
		t.Errorf("our person with their snapshot: %v", err)
	}
	if _, err := w.k.Change(context.Background(), w.p, StartupChangeRequest{Snapshot: v.ID, Row: row, Action: "disable", DryRun: true}); err != nil {
		t.Errorf("our snapshot after theirs: %v", err)
	}

	// Eight are kept: the ninth pushes out the oldest, and only of this person.
	ids := []string{v.ID}
	for i := 0; i < 7; i++ {
		ids = append(ids, w.snap().ID)
	}
	for _, id := range ids {
		if _, _, err := w.k.lookup(w.p, id, row); err != nil {
			t.Fatalf("snapshot %s: %v", id, err)
		}
	}
	ninth := w.snap().ID
	if _, _, err := w.k.lookup(w.p, ids[0], row); !errors.Is(err, ErrNoSnapshot) {
		t.Errorf("the oldest of nine: %v", err)
	}
	if _, _, err := w.k.lookup(w.p, ids[1], row); err != nil {
		t.Errorf("the second: %v", err)
	}
	if _, _, err := w.k.lookup(other, ov.ID, row); err != nil {
		t.Errorf("the other person's snapshot was pushed out: %v", err)
	}
	// Fifteen minutes.
	now = now.Add(14*time.Minute + 59*time.Second)
	if _, _, err := w.k.lookup(w.p, ninth, row); err != nil {
		t.Errorf("at 14 minutes 59: %v", err)
	}
	now = now.Add(2 * time.Second)
	if _, _, err := w.k.lookup(w.p, ninth, row); !errors.Is(err, ErrNoSnapshot) {
		t.Errorf("after 15 minutes: %v", err)
	}
}

// The engine, the administrator and the person are all checked.
func TestSnapshotAndChangeNeedRootAnAdministratorAndAPerson(t *testing.T) {
	w := newST(t)
	w.plist("com.a.daemon", "")
	w.set(daemonRow("com.a.daemon"))
	v := w.snap()
	row := rowOfView(t, v, "com.a.daemon").ID
	req := StartupChangeRequest{Snapshot: v.ID, Row: row, Action: "disable", DryRun: true}
	ctx := context.Background()

	if _, err := w.k.Snapshot(ctx, Person{}); !errors.Is(err, ErrNoPerson) {
		t.Errorf("a person built by hand: %v", err)
	}
	if _, err := w.k.Change(ctx, Person{}, req); !errors.Is(err, ErrNoPerson) {
		t.Errorf("a change for a person built by hand: %v", err)
	}
	t.Cleanup(SetAdminForTest(func(uint32) (bool, error) { return false, nil }))
	if _, err := w.k.Snapshot(ctx, w.p); !errors.Is(err, ErrNotAdmin) {
		t.Errorf("a standard user: %v", err)
	}
	if _, err := w.k.Change(ctx, w.p, req); !errors.Is(err, ErrNotAdmin) {
		t.Errorf("a change by a standard user: %v", err)
	}
	SetAdminForTest(func(uint32) (bool, error) { return true, nil })
	SetEffectiveUIDForTest(501)
	if _, err := w.k.Snapshot(ctx, w.p); !errors.Is(err, ErrNeedsRoot) {
		t.Errorf("not root: %v", err)
	}
	if _, err := w.k.Change(ctx, w.p, req); !errors.Is(err, ErrNeedsRoot) {
		t.Errorf("a change as not root: %v", err)
	}
	if w.f.changesAny() || len(w.mw.lines()) != 0 {
		t.Error("something was run or written")
	}
}

// ---- dispatch to the built actions ----

func (f *fakeLaunchd) changesAny() bool { return len(f.changes()) > 0 }

// Disable and enable go through the built actions and write the lines of the row.
func TestDisableAndEnableGoThroughTheBuiltActions(t *testing.T) {
	w := newST(t)
	w.plist("com.a.daemon", "")
	w.plist("com.c.off", "")
	w.loaded["com.a.daemon"] = true
	w.set(daemonRow("com.a.daemon"))
	a := daemonRow("com.a.daemon")
	a.Loaded = "yes"
	a.LoadedFrom = w.lib("LaunchDaemons", "com.a.daemon.plist")
	w.set(a)
	off := daemonRow("com.c.off")
	off.Enabled = "off"
	w.set(off)
	w.f.overrides["com.c.off"] = true
	v := w.snap()

	res := w.mustChange(v, "com.a.daemon", "disable")
	wantResult(t, res, StateDone, "")
	if res.After.Enabled != "off" || res.After.Loaded != "no" || res.After.Running != "no" || !res.Stopped || len(res.Records) != 0 || res.Restore != nil {
		t.Errorf("result %+v", res)
	}
	if got := strings.Join(w.f.changes(), " | "); got != "disable system/com.a.daemon | bootout system/com.a.daemon" {
		t.Errorf("launchctl %s", got)
	}
	w.mw.wantLines("startup-change:asked:", "disable-daemon:asked:", "disable-daemon:done:", "startup-change:done:")

	res = w.mustChange(v, "com.c.off", "enable")
	wantResult(t, res, StateDone, "")
	if res.After.Enabled != "on" || res.After.Loaded != "yes" {
		t.Errorf("result %+v", res)
	}
	if got := w.mw.lines(); got[len(got)-2] != "enable-daemon:done:" || got[len(got)-1] != "startup-change:done:" {
		t.Errorf("lines %v", got)
	}
	// Nothing was moved or removed.
	if !exists(w.lib("LaunchDaemons", "com.a.daemon.plist")) || len(w.trashNames()) != 0 {
		t.Error("a plist was touched")
	}
	// The line of the row names the person and the plist.
	for _, e := range readRoot(t, w.mw) {
		if e.Action == ActionStartupChange && (e.Person != w.p.UID() || e.Label == "" || !strings.HasPrefix(e.Path, "/Library/LaunchDaemons/")) {
			t.Errorf("line %+v", e)
		}
	}
}

// A built action that refuses is the row's refusal, with the reason of the
// built action.
func TestARefusalOfTheBuiltActionIsTheRowsRefusal(t *testing.T) {
	w := newST(t)
	w.plist("com.a.daemon", "")
	w.set(daemonRow("com.a.daemon"))
	v := w.snap()
	// The built action reads the plist itself: a plist that others can write is
	// refused there even if the listing said nothing.
	w.write(w.lib("LaunchDaemons", "com.a.daemon.plist"), daemonXML("com.a.daemon", programKeys(w.program()))+" ")
	if err := os.Chmod(w.lib("LaunchDaemons", "com.a.daemon.plist"), 0o666); err != nil {
		t.Fatal(err)
	}
	res := w.mustChange(v, "com.a.daemon", "disable")
	wantResult(t, res, StateRefused, ReasonWritable)
	w.mw.wantLines("startup-change:asked:", "disable-daemon:asked:", "disable-daemon:refused:writable", "startup-change:refused:writable")
	if w.f.changesAny() {
		t.Errorf("launchctl ran: %v", w.f.changes())
	}
}

// ---- locks, offers and refusals before anything runs ----

// Every lock refuses every action.
func TestEveryLockRefusesEveryAction(t *testing.T) {
	for _, lock := range []string{"apple", "preen", "protected", "this-session", "managed", "state-unknown", "index-unsure", "loaded-elsewhere"} {
		for _, action := range []string{"disable", "enable", "remove"} {
			w := newST(t)
			w.plist("com.a.daemon", "")
			r := daemonRow("com.a.daemon")
			r.Locks, r.WhyNot = []string{lock}, lock
			r.ProgramState, r.Broken = "missing", true
			w.set(r)
			v := w.snap()
			if acts := rowOfView(t, v, "com.a.daemon").Actions; len(acts) != 0 {
				t.Fatalf("%s offers %v", lock, acts)
			}
			res, err := w.change(v, "com.a.daemon", action, false)
			if err != nil {
				t.Fatalf("%s %s: %v", lock, action, err)
			}
			wantResult(t, res, StateRefused, lock)
			if w.f.changesAny() || len(w.trashNames()) != 0 || !exists(w.lib("LaunchDaemons", "com.a.daemon.plist")) {
				t.Errorf("%s %s: something was done", lock, action)
			}
		}
	}
}

// Root does not switch an agent, or a daemon whose file name is not its label.
func TestAnAgentIsNotSwitchedByRootAndAMismatchedNameHasNoAction(t *testing.T) {
	w := newST(t)
	w.agentPlist(startupAgentLabel, programKeys("/usr/local/bin/exampled"))
	w.plist("com.f.name", "")
	w.set(agentRow(startupAgentLabel))
	nm := daemonRow("com.f.name")
	nm.Label = "com.f.other"
	w.set(nm)
	v := w.snap()
	for _, action := range []string{"disable", "enable"} {
		v = w.snap() // a refused real change uses the row up
		res, err := w.change(v, startupAgentLabel, action, false)
		if err != nil {
			t.Fatal(err)
		}
		wantResult(t, res, StateRefused, ReasonPersonAction)
	}
	for _, action := range []string{"disable", "enable", "remove"} {
		v = w.snap()
		res, err := w.change(v, "com.f.other", action, false)
		if err != nil {
			t.Fatal(err)
		}
		wantResult(t, res, StateRefused, ReasonNotOffered)
	}
	if w.f.changesAny() || len(w.agents) != 0 {
		t.Error("something was run")
	}
}

// Anything that differs from the snapshot is refused.
func TestAnythingDifferentFromTheSnapshotIsChanged(t *testing.T) {
	cases := map[string]func(w *stWorld){
		"the plist is another file": func(w *stWorld) {
			p := w.lib("LaunchDaemons", "com.a.daemon.plist")
			os.Rename(p, p+".old")
			w.write(p, daemonXML("com.a.daemon", programKeys(w.program())))
		},
		"the program is missing now": func(w *stWorld) { w.edit("com.a.daemon", func(r *StartupRow) { r.ProgramState = "missing" }) },
		"it is switched off now":     func(w *stWorld) { w.edit("com.a.daemon", func(r *StartupRow) { r.Enabled = "off" }) },
		"it is loaded now":           func(w *stWorld) { w.edit("com.a.daemon", func(r *StartupRow) { r.Loaded = "yes" }) },
		"it is loaded from elsewhere": func(w *stWorld) {
			w.edit("com.a.daemon", func(r *StartupRow) { r.Loaded, r.LoadedFrom = "no", "/elsewhere.plist" })
		},
		"it runs now":        func(w *stWorld) { w.edit("com.a.daemon", func(r *StartupRow) { r.Running = "yes" }) },
		"its app changed":    func(w *stWorld) { w.edit("com.a.daemon", func(r *StartupRow) { r.App = "com.other.app" }) },
		"its signer changed": func(w *stWorld) { w.edit("com.a.daemon", func(r *StartupRow) { r.SignedBy = "Somebody Else" }) },
		"it is locked now": func(w *stWorld) {
			w.edit("com.a.daemon", func(r *StartupRow) { r.Locks, r.WhyNot = []string{"protected"}, "protected" })
		},
		"it is gone": func(w *stWorld) { os.Remove(w.lib("LaunchDaemons", "com.a.daemon.plist")) },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			w := newST(t)
			w.plist("com.a.daemon", "")
			w.set(daemonRow("com.a.daemon"))
			v := w.snap()
			mutate(w)
			res, err := w.change(v, "com.a.daemon", "disable", false)
			if err != nil {
				t.Fatal(err)
			}
			wantResult(t, res, StateRefused, ReasonChanged)
			if w.f.changesAny() || len(w.trashNames()) != 0 {
				t.Error("something was done")
			}
			w.mw.wantLines("startup-change:asked:", "startup-change:refused:changed")
			// A dry run sees the same difference.
			dres, err := w.change(v, "com.a.daemon", "disable", true)
			if err != nil {
				t.Fatal(err)
			}
			wantResult(t, dres, StateRefused, ReasonChanged)
		})
	}
}

// A row is acted on once per snapshot.
func TestARowIsActedOnOncePerSnapshot(t *testing.T) {
	w := newST(t)
	w.plist("com.a.daemon", "")
	w.set(daemonRow("com.a.daemon"))
	v := w.snap()
	wantResult(t, w.mustChange(v, "com.a.daemon", "disable"), StateDone, "")
	res, err := w.change(v, "com.a.daemon", "disable", false)
	if err != nil {
		t.Fatal(err)
	}
	wantResult(t, res, StateRefused, ReasonChanged)
}

// A real run needs the exact confirmation and otherwise writes no line.
func TestARealChangeNeedsTheConfirmationOfTheRow(t *testing.T) {
	w := newST(t)
	w.plist("com.a.daemon", "")
	w.plist("com.b.daemon", "")
	w.set(daemonRow("com.a.daemon"))
	w.set(daemonRow("com.b.daemon"))
	v := w.snap()
	v2 := w.snap()
	a, b := rowOfView(t, v, "com.a.daemon").ID, rowOfView(t, v, "com.b.daemon").ID
	for name, confirm := range map[string]string{
		"missing": "", "the row only": a, "the snapshot only": v.ID, "another row": v.ID + "/" + b,
		"another snapshot": v2.ID + "/" + a, "a space": v.ID + "/" + a + " ", "a slash": v.ID + "/" + a + "/",
		"upper case": strings.ToUpper(v.ID + "/" + a),
	} {
		_, err := w.k.Change(context.Background(), w.p, StartupChangeRequest{Snapshot: v.ID, Row: a, Action: "disable", Confirm: confirm})
		if !errors.Is(err, ErrStartupConfirm) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if w.f.changesAny() || len(w.mw.lines()) != 0 {
		t.Error("something was run or written")
	}
	// The exact one runs; a dry run needs none.
	if _, err := w.k.Change(context.Background(), w.p, StartupChangeRequest{Snapshot: v.ID, Row: a, Action: "disable", Confirm: v.ID + "/" + a}); err != nil {
		t.Errorf("the exact confirmation: %v", err)
	}
	if _, err := w.k.Change(context.Background(), w.p, StartupChangeRequest{Snapshot: v.ID, Row: b, Action: "disable", DryRun: true}); err != nil {
		t.Errorf("a dry run: %v", err)
	}
}

// A dry run changes, runs and writes nothing.
func TestADryRunChangesNothingAndSaysWhatWouldHappen(t *testing.T) {
	w := newST(t)
	w.plist("com.a.daemon", "")
	w.plist("com.d.broken", programKeys("/usr/local/bin/gone"))
	w.loaded["com.d.broken"] = true
	a := daemonRow("com.a.daemon")
	d := daemonRow("com.d.broken")
	d.ProgramState, d.Broken, d.Loaded = "missing", true, "yes"
	d.LoadedFrom = w.lib("LaunchDaemons", "com.d.broken.plist")
	w.set(a)
	w.set(d)
	v := w.snap()
	before := w.snapshot()
	w.mw.lines()

	for _, c := range []struct{ label, action string }{{"com.a.daemon", "disable"}, {"com.d.broken", "remove"}} {
		res, err := w.change(v, c.label, c.action, true)
		if err != nil {
			t.Fatal(err)
		}
		wantResult(t, res, StateWould, "")
		if len(res.Steps) == 0 || len(res.Records) != 0 {
			t.Errorf("%s: %+v", c.action, res)
		}
	}
	if w.f.changesAny() || len(w.agents) != 0 {
		t.Errorf("launchctl changed something: %v", w.f.changes())
	}
	if strings.Join(before, "\n") != strings.Join(w.snapshot(), "\n") {
		t.Error("the tree changed")
	}
	if got := w.mw.lines(); len(got) != 0 {
		t.Errorf("a dry run wrote %v", got)
	}
	// The dry run of a removal says what is stopped and moved, and that a
	// Restore does not load it.
	res, _ := w.change(v, "com.d.broken", "remove", true)
	text := strings.Join(res.Steps, "\n")
	for _, want := range []string{"bootout system/com.d.broken", "com.d.broken.plist", "not loaded"} {
		if !strings.Contains(text, want) {
			t.Errorf("the steps lack %q:\n%s", want, text)
		}
	}
	if res.Restore == nil || !res.Restore.Available {
		t.Errorf("restore %+v", res.Restore)
	}
}

// ---- remove ----

// The daemon is stopped, then its plist is moved, with a record for Restore.
func TestRemoveOfADaemonWithAMissingProgramStopsThenMovesThePlistWithARecord(t *testing.T) {
	w := newST(t)
	plist := w.plist("com.d.broken", programKeys("/usr/local/bin/gone"))
	w.loaded["com.d.broken"] = true
	d := daemonRow("com.d.broken")
	d.ProgramState, d.Broken, d.Loaded = "missing", true, "yes"
	d.LoadedFrom = plist
	w.set(d)
	v := w.snap()
	if acts := rowOfView(t, v, "com.d.broken").Actions; !reflect.DeepEqual(acts, []string{"disable", "remove"}) {
		t.Fatalf("actions %v", acts)
	}
	res := w.mustChange(v, "com.d.broken", "remove")
	wantResult(t, res, StateDone, "")
	if exists(plist) || !res.Stopped || res.After.Loaded != "no" || res.After.Running != "no" {
		t.Fatalf("result %+v, plist there: %v", res, exists(plist))
	}
	if len(res.Records) != 1 || len(res.Records[0]) != 32 || res.Restore == nil || !res.Restore.Available || res.Restore.Entries < 1 ||
		len(res.Moved) != 1 || res.Moved[0] != "/Library/LaunchDaemons/com.d.broken.plist" {
		t.Errorf("records and restore %+v", res)
	}
	if !strings.Contains(res.Detail, "the file is back in its folder, and it is not loaded until the Mac restarts") || strings.Contains(res.Detail, "switch it on") {
		t.Errorf("detail %q", res.Detail)
	}
	if got := strings.Join(w.f.changes(), " | "); got != "bootout system/com.d.broken" {
		t.Errorf("launchctl %s", got)
	}
	// The order in root's log: the row, the stop, the move.
	w.mw.wantLines("startup-change:asked:", "stop-daemon:asked:", "stop-daemon:done:", "move:asked:", "move:moved:", "move:done:", "startup-change:done:")
	if n := w.trashNames(); len(n) != 1 || !strings.HasPrefix(n[0], "com.d.broken") {
		t.Errorf("the Trash holds %v", n)
	}
	// Restore works from the record, and the item is not loaded afterwards.
	rr, err := w.mw.restore(res.Records[0])
	if err != nil || rr.State != StateDone {
		t.Fatalf("restore %+v %v", rr, err)
	}
	if !exists(plist) || w.loaded["com.d.broken"] {
		t.Errorf("after the Restore: plist %v, loaded %v", exists(plist), w.loaded["com.d.broken"])
	}
}

// After a failed stop nothing moves.
func TestAFailedStopMovesNothing(t *testing.T) {
	w := newST(t)
	plist := w.plist("com.d.broken", programKeys("/usr/local/bin/gone"))
	w.loaded["com.d.broken"] = true
	d := daemonRow("com.d.broken")
	d.ProgramState, d.Broken, d.Loaded, d.LoadedFrom = "missing", true, "yes", plist
	w.set(d)
	w.f.fail["bootout"] = 5
	v := w.snap()
	res := w.mustChange(v, "com.d.broken", "remove")
	wantResult(t, res, StateFailed, ReasonStopFailed)
	if !exists(plist) || len(w.trashNames()) != 0 || len(res.Records) != 0 || res.Restore != nil {
		t.Errorf("something was moved: %+v", res)
	}
	for _, l := range w.mw.lines() {
		if strings.HasPrefix(l, "move:") {
			t.Errorf("a move was started: %v", w.mw.lines())
		}
	}
	// An agent whose stop fails moves nothing either.
	ap := w.agentPlist("com.example.agentbroken", programKeys("/usr/local/bin/gone"))
	ar := agentRow("com.example.agentbroken")
	ar.ProgramState, ar.Broken, ar.Loaded = "missing", true, "yes"
	w.set(ar)
	w.agentX = 3
	v = w.snap()
	res = w.mustChange(v, "com.example.agentbroken", "remove")
	wantResult(t, res, StateFailed, ReasonStopFailed)
	if !exists(ap) || len(w.trashNames()) != 0 {
		t.Errorf("an agent was moved after a failed stop")
	}
}

// An agent is stopped in the graphical domain of the person before its plist moves.
func TestRemoveOfAnAgentStopsItInTheGraphicalDomainOfThePerson(t *testing.T) {
	w := newST(t)
	plist := w.agentPlist("com.example.agentbroken", programKeys("/usr/local/bin/gone"))
	ar := agentRow("com.example.agentbroken")
	ar.ProgramState, ar.Broken, ar.Loaded = "missing", true, "yes"
	w.set(ar)
	idle := agentRow("com.example.idle")
	idle.ProgramState, idle.Broken = "missing", true
	w.agentPlist("com.example.idle", programKeys("/usr/local/bin/gone"))
	w.set(idle)
	v := w.snap()
	res := w.mustChange(v, "com.example.agentbroken", "remove")
	wantResult(t, res, StateDone, "")
	if want := fmt.Sprintf("%d com.example.agentbroken", w.p.UID()); len(w.agents) != 1 || w.agents[0] != want {
		t.Errorf("stops %v, want %q", w.agents, want)
	}
	if exists(plist) || len(res.Records) != 1 {
		t.Errorf("result %+v", res)
	}
	w.mw.wantLines("startup-change:asked:", "stop-agent:asked:", "stop-agent:done:", "move:asked:", "move:moved:", "move:done:", "startup-change:done:")
	last := ""
	for _, e := range readRoot(t, w.mw) {
		if e.Action == ActionStopAgent && e.State == "done" && len(e.Runs) == 1 {
			last = e.Runs[0].Form
		}
	}
	if want := fmt.Sprintf("bootout gui/%d/com.example.agentbroken", w.p.UID()); last != want {
		t.Errorf("the line records %q, want %q", last, want)
	}
	// An agent that is not loaded is not stopped.
	w.agents = nil
	res = w.mustChange(v, "com.example.idle", "remove")
	wantResult(t, res, StateDone, "")
	if len(w.agents) != 0 {
		t.Errorf("an agent that is not loaded was stopped: %v", w.agents)
	}
	// Nothing about the daemon domain ran.
	if w.f.changesAny() {
		t.Errorf("launchctl: %v", w.f.changes())
	}
}

// helperWorld is a gone app whose daemon runs its helper tool.
func (w *stWorld) helperWorld() (plist string) {
	w.write(filepath.Join(w.sys, "Library/PrivilegedHelperTools/"+goneHelperLabel), "#!/bin/sh\n")
	os.Chmod(filepath.Join(w.sys, "Library/PrivilegedHelperTools/"+goneHelperLabel), 0o755)
	plist = w.plist(goneHelperLabel, programKeys(goneHelperTool))
	r := daemonRow(goneHelperLabel)
	r.Program, r.GoneApp, r.Broken, r.BrokenWhy = goneHelperTool, goneAppID, true, "its app is gone"
	w.set(r)
	return plist
}

// The plist moves before the helper tool, and the result names both.
func TestRemoveOfADaemonOfAGoneAppMovesThePlistThenTheHelperTool(t *testing.T) {
	w := newST(t)
	plist := w.helperWorld()
	tool := filepath.Join(w.sys, "Library/PrivilegedHelperTools/"+goneHelperLabel)
	w.loaded[goneHelperLabel] = true
	w.edit(goneHelperLabel, func(r *StartupRow) { r.Loaded, r.LoadedFrom = "yes", plist })
	v := w.snap()
	if acts := rowOfView(t, v, goneHelperLabel).Actions; !hasAction(acts, "remove") {
		t.Fatalf("actions %v", acts)
	}
	res := w.mustChange(v, goneHelperLabel, "remove")
	wantResult(t, res, StateDone, "")
	if exists(plist) || exists(tool) {
		t.Fatalf("plist there %v, tool there %v", exists(plist), exists(tool))
	}
	if len(res.Records) != 2 || len(res.Moved) != 2 || res.Moved[0] != "/Library/LaunchDaemons/"+goneHelperLabel+".plist" || res.Moved[1] != goneHelperTool {
		t.Errorf("records %v moved %v", res.Records, res.Moved)
	}
	if !strings.Contains(res.Detail, goneHelperTool) || !strings.Contains(res.Detail, goneHelperLabel+".plist") {
		t.Errorf("the result does not name both: %q", res.Detail)
	}
	if res.Restore == nil || !res.Restore.Available {
		t.Errorf("restore %+v", res.Restore)
	}
	w.mw.wantLines("startup-change:asked:", "stop-daemon:asked:", "stop-daemon:done:",
		"move:asked:", "move:moved:", "move:done:", "move:asked:", "move:moved:", "move:done:", "startup-change:done:")
	// Both go back from their records.
	for _, id := range res.Records {
		if rr, err := w.mw.restore(id); err != nil || rr.State != StateDone {
			t.Fatalf("restore %s: %+v %v", id, rr, err)
		}
	}
	if !exists(plist) || !exists(tool) {
		t.Error("a file did not come back")
	}
}

// A row is removed only when its program or its app is gone, and a refusal says why.
func TestRemoveRefusalsSayWhy(t *testing.T) {
	t.Run("the program is still there", func(t *testing.T) {
		w := newST(t)
		w.plist("com.a.daemon", "")
		w.set(daemonRow("com.a.daemon"))
		v := w.snap()
		res, err := w.change(v, "com.a.daemon", "remove", false)
		if err != nil {
			t.Fatal(err)
		}
		wantResult(t, res, StateRefused, ReasonProgramPresent)
		if !strings.Contains(res.Detail, "switch it off, or uninstall its app") {
			t.Errorf("detail %q", res.Detail)
		}
	})
	t.Run("it goes with its app", func(t *testing.T) {
		w := newST(t)
		w.plist("com.a.daemon", "")
		r := daemonRow("com.a.daemon")
		r.App, r.AppName, r.Broken = "com.example.app", "Example", true
		w.set(r)
		v := w.snap()
		res, err := w.change(v, "com.a.daemon", "remove", false)
		if err != nil {
			t.Fatal(err)
		}
		wantResult(t, res, StateRefused, ReasonWithApp)
	})
	t.Run("the list said the program is missing and it is there", func(t *testing.T) {
		// The root engine looks at the plist and the program itself.
		w := newST(t)
		plist := w.plist("com.d.broken", programKeys(w.program()))
		d := daemonRow("com.d.broken")
		d.ProgramState, d.Broken = "missing", true
		w.set(d)
		v := w.snap()
		res := w.mustChange(v, "com.d.broken", "remove")
		wantResult(t, res, StateRefused, ReasonProgramPresent)
		if !exists(plist) || w.f.changesAny() || len(w.trashNames()) != 0 {
			t.Error("something was done")
		}
	})
	t.Run("the app is installed", func(t *testing.T) {
		w := newST(t)
		plist := w.helperWorld()
		w.install("Gone", goneAppID)
		v := w.snap()
		res := w.mustChange(v, goneHelperLabel, "remove")
		wantResult(t, res, StateRefused, ReasonInstalled)
		if !exists(plist) || w.f.changesAny() || len(w.trashNames()) != 0 {
			t.Error("something was done")
		}
	})
	t.Run("the id is Apple's", func(t *testing.T) {
		w := newST(t)
		plist := w.helperWorld()
		tool := filepath.Join(w.sys, "Library/PrivilegedHelperTools/com.apple.helper")
		w.write(tool, "#!/bin/sh\n")
		w.edit(goneHelperLabel, func(r *StartupRow) {
			r.GoneApp, r.Program = "com.apple.helper", "/Library/PrivilegedHelperTools/com.apple.helper"
		})
		v := w.snap()
		res := w.mustChange(v, goneHelperLabel, "remove")
		wantResult(t, res, StateRefused, ReasonApple)
		if !exists(plist) || !exists(tool) || w.f.changesAny() || len(w.trashNames()) != 0 {
			t.Error("something was done")
		}
	})
	t.Run("the tool is not named by the id", func(t *testing.T) {
		w := newST(t)
		w.helperWorld()
		w.edit(goneHelperLabel, func(r *StartupRow) { r.Program = "/Library/PrivilegedHelperTools/other.tool" })
		v := w.snap()
		if hasAction(rowOfView(t, v, goneHelperLabel).Actions, "remove") {
			t.Error("remove is offered for a tool that is not named by the id")
		}
	})
	t.Run("the helper is named by another daemon", func(t *testing.T) {
		// Refused whole, before anything is stopped or moved, in the dry run too.
		w := newST(t)
		plist := w.helperWorld()
		tool := filepath.Join(w.sys, "Library/PrivilegedHelperTools/"+goneHelperLabel)
		w.loaded[goneHelperLabel] = true
		w.edit(goneHelperLabel, func(r *StartupRow) { r.Loaded, r.LoadedFrom = "yes", plist })
		w.plist("com.other.daemon", programKeys(goneHelperTool))
		w.set(daemonRow("com.other.daemon"))
		v := w.snap()
		dry, err := w.change(v, goneHelperLabel, "remove", true)
		if err != nil {
			t.Fatal(err)
		}
		wantResult(t, dry, StateRefused, ReasonHelperInUse)
		res := w.mustChange(v, goneHelperLabel, "remove")
		wantResult(t, res, StateRefused, ReasonHelperInUse)
		if !exists(plist) || !exists(tool) || w.f.changesAny() || len(w.trashNames()) != 0 || len(res.Records) != 0 {
			t.Errorf("something was done: %+v", res)
		}
		if strings.Contains(res.Detail, "snapshot") {
			t.Errorf("detail %q", res.Detail)
		}
		for _, l := range w.mw.lines() {
			if strings.HasPrefix(l, "move:") || strings.HasPrefix(l, "stop-daemon:") {
				t.Errorf("a stop or a move was started: %v", w.mw.lines())
			}
		}
	})
	t.Run("the helper is named by an agent", func(t *testing.T) {
		w := newST(t)
		plist := w.helperWorld()
		w.agentPlist("com.other.agent", programKeys(goneHelperTool))
		w.set(agentRow("com.other.agent"))
		v := w.snap()
		res := w.mustChange(v, goneHelperLabel, "remove")
		wantResult(t, res, StateRefused, ReasonHelperInUse)
		if !exists(plist) || w.f.changesAny() {
			t.Error("something was done")
		}
	})
	t.Run("the helper still runs after the stop", func(t *testing.T) {
		// Stopped, nothing moved, said so; a new snapshot makes the row usable again.
		w := newST(t)
		plist := w.helperWorld()
		tool := filepath.Join(w.sys, "Library/PrivilegedHelperTools/"+goneHelperLabel)
		w.loaded[goneHelperLabel] = true
		w.edit(goneHelperLabel, func(r *StartupRow) { r.Loaded, r.LoadedFrom = "yes", plist })
		w.mu.Lock()
		w.exes = []string{goneHelperTool}
		w.mu.Unlock()
		v := w.snap()
		dry, _ := w.change(v, goneHelperLabel, "remove", true)
		wantResult(t, dry, StateWould, "") // a dry run cannot know what still runs after the stop
		res := w.mustChange(v, goneHelperLabel, "remove")
		wantResult(t, res, StateFailed, ReasonHelperRunning)
		if !res.Stopped || !strings.Contains(res.Detail, "was stopped and it was not removed. Nothing was moved") ||
			!exists(plist) || !exists(tool) || len(w.trashNames()) != 0 || len(res.Records) != 0 {
			t.Errorf("result %+v", res)
		}
		if got := strings.Join(w.f.changes(), " | "); got != "bootout system/"+goneHelperLabel {
			t.Errorf("launchctl %s", got)
		}
		// The row is usable again in a new snapshot, once nothing runs the tool.
		w.mu.Lock()
		w.exes = nil
		w.mu.Unlock()
		w.edit(goneHelperLabel, func(r *StartupRow) { r.Loaded, r.LoadedFrom, r.Running = "no", "", "no" })
		v = w.snap()
		wantResult(t, w.mustChange(v, goneHelperLabel, "remove"), StateDone, "")
		if exists(plist) || exists(tool) {
			t.Error("the second try did not remove")
		}
	})
}

// A plist replaced after the listing is not moved.
func TestARemovalChecksTheFileThatWasListed(t *testing.T) {
	w := newST(t)
	plist := w.plist("com.d.broken", programKeys("/usr/local/bin/gone"))
	d := daemonRow("com.d.broken")
	d.ProgramState, d.Broken = "missing", true
	w.set(d)
	v := w.snap()
	os.Rename(plist, plist+".old")
	w.write(plist, daemonXML("com.d.broken", programKeys("/usr/local/bin/gone")))
	res := w.mustChange(v, "com.d.broken", "remove")
	wantResult(t, res, StateRefused, ReasonChanged)
	if len(w.trashNames()) != 0 {
		t.Error("something was moved")
	}
}

// ---- the forms of launchctl ----

// Only the one form of the graphical domain, with the person's user id, can be built and run.
func TestOnlyTheOneFormOfTheGraphicalDomainCanBeBuiltAndRun(t *testing.T) {
	good := [][]string{{"bootout", "gui/501/com.example.agent"}, {"bootout", "gui/1234/a.b.c-d"}}
	uids := []uint32{501, 1234}
	for i, a := range good {
		if err := vetAgentArgs(callerStop, uids[i], a); err != nil {
			t.Errorf("%v: %v", a, err)
		}
		// vetArgs knows no person and takes none of this shape.
		if err := vetArgs(callerStop, a); err == nil {
			t.Errorf("vetArgs accepts %v", a)
		}
	}
	// Another valid-looking user id is refused: the form is for the person's own.
	for _, c := range []struct {
		uid  uint32
		args []string
	}{
		{501, []string{"bootout", "gui/502/com.example.agent"}}, {502, []string{"bootout", "gui/501/com.example.agent"}},
		{1234, []string{"bootout", "gui/501/com.example.agent"}}, {501, []string{"bootout", "gui/1234/com.example.agent"}},
		{0, []string{"bootout", "gui/0/x.y.z"}}, {500, []string{"bootout", "gui/500/x.y.z"}},
	} {
		if err := vetAgentArgs(callerStop, c.uid, c.args); err == nil {
			t.Errorf("uid %d accepts %v", c.uid, c.args)
		}
	}
	bad := [][]string{
		{"bootout", "gui/0501/x.y.z"}, {"bootout", "gui/+501/x.y.z"}, {"bootout", "gui/-501/x.y.z"},
		{"bootout", "gui/501 /x.y.z"}, {"bootout", "gui//x.y.z"}, {"bootout", "gui/501/"}, {"bootout", "gui/501"}, {"bootout", "gui/501/a.b.c/d"},
		{"bootout", "gui/501/../x.y.z"}, {"bootout", "gui/501/ x.y.z"}, {"bootout", "gui/4294967296/x.y.z"}, {"bootout", "gui/x/y.z.a"},
		{"bootout", "user/501/x.y.z"}, {"bootout", "pid/501/x.y.z"}, {"bootout", "gui/501/x.y.z", "extra"}, {"bootout", "gui/501/x.y.z;y"},
		{"bootout", "login/501/x.y.z"}, {"bootout", "gui/501/com apple"},
		{"print", "gui/501/x.y.z"}, {"disable", "gui/501/x.y.z"}, {"enable", "gui/501/x.y.z"}, {"bootstrap", "gui/501", "/Library/LaunchAgents/x.plist"},
		{"kickstart", "gui/501/x.y.z"}, {"bootout", "gui/501", "x.y.z"}, nil, {},
	}
	for _, a := range bad {
		if err := vetAgentArgs(callerStop, 501, a); err == nil {
			t.Errorf("%v is accepted", a)
		}
	}
	// Only the action that stops runs the form.
	for _, c := range []caller{callerDisable, callerEnable} {
		if err := vetAgentArgs(c, 501, good[0]); err == nil {
			t.Errorf("caller %d runs the form of an agent", c)
		}
	}
	// It is built from the person's own user id, never below an ordinary account.
	if _, err := bootoutAgentArgs(0, "x.y.z"); err == nil {
		t.Error("a form for user 0")
	}
	if _, err := bootoutAgentArgs(500, "x.y.z"); err == nil {
		t.Error("a form for user 500")
	}
	if _, err := bootoutAgentArgs(501, "../x"); err == nil {
		t.Error("a form with a bad label")
	}
	args, err := bootoutAgentArgs(501, "com.example.agent")
	if err != nil || strings.Join(args, " ") != "bootout gui/501/com.example.agent" {
		t.Errorf("%v %v", args, err)
	}
	// runVettedAgent never starts what the check refuses, and runVetted starts
	// none of this shape.
	started := 0
	start := func(ctx context.Context, a []string) (runOutput, error) { started++; return runOutput{}, nil }
	for _, a := range bad {
		runVettedAgent(context.Background(), callerStop, 501, a, start)
		runVetted(context.Background(), callerStop, a, start)
	}
	runVettedAgent(context.Background(), callerStop, 501, []string{"bootout", "gui/502/x.y.z"}, start)
	runVettedAgent(context.Background(), callerStop, 501, []string{"bootout", "system/x.y.z"}, start)
	runVetted(context.Background(), callerStop, good[0], start)
	if started != 0 {
		t.Errorf("%d refused forms were started", started)
	}
	runVettedAgent(context.Background(), callerStop, 501, good[0], start)
	if started != 1 {
		t.Errorf("the good form was started %d times", started)
	}
	// The seam of a test build takes the person, not a number: a person that no
	// constructor made gets no form, and the stub sees the person's own uid.
	var seen []uint32
	restore := SetAgentBootoutForTest(func(ctx context.Context, uid uint32, label string) (int, string, error) {
		seen = append(seen, uid)
		return 0, "", nil
	})
	defer restore()
	if _, _, err := launchctlBootoutAgent(context.Background(), callerStop, Person{}, "x.y.z"); err == nil || len(seen) != 0 {
		t.Errorf("a stop for a person that was not made by a constructor: %v, seen %v", err, seen)
	}
	w := newWorld(t)
	p := personOf(t)
	if _, _, err := launchctlBootoutAgent(context.Background(), callerStop, p, "x.y.z"); err != nil || len(seen) != 1 || seen[0] != p.UID() {
		t.Errorf("a stop for the person: %v, seen %v", err, seen)
	}
	if _, _, err := launchctlBootoutAgent(context.Background(), callerDisable, p, "x.y.z"); err == nil {
		t.Error("another action runs the form")
	}
	_ = w
}

// ---- other points ----

// Only one change runs at a time.
func TestOneChangeAtATime(t *testing.T) {
	w := newST(t)
	w.plist("com.a.daemon", "")
	w.set(daemonRow("com.a.daemon"))
	v := w.snap()
	release, err := w.k.holdChange()
	if err != nil {
		t.Fatal(err)
	}
	_, err = w.change(v, "com.a.daemon", "disable", false)
	if !errors.Is(err, ErrBusy) {
		t.Errorf("a second change: %v", err)
	}
	release()
	if _, err := w.change(v, "com.a.daemon", "disable", false); err != nil {
		t.Errorf("after the first: %v", err)
	}
}

// No team id reaches a row or a line.
func TestNoTeamIdInARowOrALine(t *testing.T) {
	typ := reflect.TypeOf(StartupRow{})
	for i := 0; i < typ.NumField(); i++ {
		f := typ.Field(i)
		if strings.Contains(strings.ToLower(f.Name+f.Tag.Get("json")), "team") {
			t.Errorf("the row has the field %s", f.Name)
		}
	}
	w := newST(t)
	w.plist("com.a.daemon", "")
	r := daemonRow("com.a.daemon")
	w.set(r)
	v := w.snap()
	w.mustChange(v, "com.a.daemon", "disable")
	for _, e := range readRoot(t, w.mw) {
		if s := fmt.Sprintf("%+v", e); strings.Contains(strings.ToLower(s), "team") {
			t.Errorf("a line mentions a team: %s", s)
		}
	}
}

// A change needs its asked line.
func TestAChangeNeedsItsAskedLine(t *testing.T) {
	w := newST(t)
	w.plist("com.a.daemon", "")
	w.set(daemonRow("com.a.daemon"))
	v := w.snap()
	w.mw.store.failState = records.RootAsked
	res, err := w.change(v, "com.a.daemon", "disable", false)
	if !errors.Is(err, ErrLog) {
		t.Errorf("error %v", err)
	}
	if res.State != StateFailed || w.f.changesAny() {
		t.Errorf("result %+v, launchctl %v", res, w.f.changes())
	}
}

// readRoot lists the root lines of the log.
func readRoot(t *testing.T, mw *mworld) []records.RootRecord {
	t.Helper()
	var out []records.RootRecord
	err := mw.store.ReadEntries(func(e records.Entry) error {
		if e.Root != nil {
			out = append(out, *e.Root)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// ---- a stop that worked and what follows it ----

// When the stop worked and its line could not be written, nothing is moved.
func TestAStopWhoseLineCannotBeWrittenMovesNothing(t *testing.T) {
	for _, kind := range []string{"daemon", "agent"} {
		t.Run(kind, func(t *testing.T) {
			w := newST(t)
			var plist string
			var r StartupRow
			if kind == "daemon" {
				plist = w.plist("com.d.broken", programKeys("/usr/local/bin/gone"))
				w.loaded["com.d.broken"] = true
				r = daemonRow("com.d.broken")
			} else {
				plist = w.agentPlist("com.d.broken", programKeys("/usr/local/bin/gone"))
				r = agentRow("com.d.broken")
			}
			r.ProgramState, r.Broken, r.Loaded, r.LoadedFrom = "missing", true, "yes", plist
			w.set(r)
			v := w.snap()
			w.mw.store.failState = records.RootDone // the line of the stop; the row's own is a failure
			res, _ := w.change(v, "com.d.broken", "remove", false)
			wantResult(t, res, StateFailed, ReasonLogFailed)
			if !exists(plist) || len(w.trashNames()) != 0 || len(res.Records) != 0 || !res.Stopped {
				t.Errorf("result %+v", res)
			}
			if !strings.Contains(res.Detail, "was stopped and it was not removed. Nothing was moved") {
				t.Errorf("detail %q", res.Detail)
			}
			for _, l := range w.mw.lines() {
				if strings.HasPrefix(l, "move:") {
					t.Errorf("a move was started: %v", w.mw.lines())
				}
			}
		})
	}
}

// Another root process holds the lock of the one root run: nothing is stopped.
func TestARemovalIsBusyWhileAnotherRootRunHoldsTheLockAndStopsNothing(t *testing.T) {
	w := newST(t)
	plist := w.plist("com.d.broken", programKeys("/usr/local/bin/gone"))
	w.loaded["com.d.broken"] = true
	d := daemonRow("com.d.broken")
	d.ProgramState, d.Broken, d.Loaded, d.LoadedFrom = "missing", true, "yes", plist
	w.set(d)
	v := w.snap()
	other, err := NewMoverFor(w.mw.store, w.p) // another process of root: its own mover on the same log place
	if err != nil {
		t.Fatal(err)
	}
	_, end, err := other.Begin(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	res := w.mustChange(v, "com.d.broken", "remove")
	wantResult(t, res, StateRefused, ReasonBusy)
	if w.f.changesAny() || w.bootCount() != 0 || !exists(plist) || len(w.trashNames()) != 0 || res.Stopped {
		t.Errorf("something was done: %+v", res)
	}
	end()
	v = w.snap()
	wantResult(t, w.mustChange(v, "com.d.broken", "remove"), StateDone, "")
}

// A cancel that comes after the stop does not leave the daemon stopped with its plist in place:
// the moves are made with a context the caller cannot cancel.
func TestACancelAfterTheStopDoesNotLeaveTheItemStoppedAndNotRemoved(t *testing.T) {
	w := newST(t)
	plist := w.plist("com.d.broken", programKeys("/usr/local/bin/gone"))
	w.loaded["com.d.broken"] = true
	d := daemonRow("com.d.broken")
	d.ProgramState, d.Broken, d.Loaded, d.LoadedFrom = "missing", true, "yes", plist
	w.set(d)
	v := w.snap()
	ctx, cancel := context.WithCancel(context.Background())
	w.mw.world.onBoot = cancel // the caller goes away at the stop
	row := rowOfView(t, v, "com.d.broken").ID
	res, err := w.k.Change(ctx, w.p, StartupChangeRequest{Snapshot: v.ID, Row: row, Action: "remove", Confirm: v.ID + "/" + row})
	if err != nil {
		t.Fatal(err)
	}
	wantResult(t, res, StateDone, "")
	if exists(plist) || len(res.Records) != 1 || !res.Stopped {
		t.Errorf("result %+v", res)
	}
}

// When a move fails after the stop, the result says exactly that, and a new snapshot makes the row
// usable again.
func TestAFailedMoveAfterTheStopSaysStoppedNotRemoved(t *testing.T) {
	w := newST(t)
	plist := w.plist("com.d.broken", programKeys("/usr/local/bin/gone"))
	w.loaded["com.d.broken"] = true
	d := daemonRow("com.d.broken")
	d.ProgramState, d.Broken, d.Loaded, d.LoadedFrom = "missing", true, "yes", plist
	w.set(d)
	v := w.snap()
	w.mw.store.failPut = "pre" // the record of the move cannot be stored: nothing is moved
	res := w.mustChange(v, "com.d.broken", "remove")
	wantResult(t, res, StateFailed, ReasonRecordFailed)
	if !res.Stopped || !exists(plist) || len(w.trashNames()) != 0 || len(res.Records) != 0 {
		t.Errorf("result %+v", res)
	}
	for _, want := range []string{"com.d.broken was stopped and it was not removed. Nothing was moved"} {
		if !strings.Contains(res.Detail, want) {
			t.Errorf("detail %q lacks %q", res.Detail, want)
		}
	}
	// The same row in the same snapshot is used up; in a new snapshot it works.
	again, err := w.change(v, "com.d.broken", "remove", false)
	if err != nil {
		t.Fatal(err)
	}
	wantResult(t, again, StateRefused, ReasonChanged)
	w.mw.store.failPut = ""
	w.edit("com.d.broken", func(r *StartupRow) { r.Loaded, r.LoadedFrom, r.Running = "no", "", "no" })
	v = w.snap()
	wantResult(t, w.mustChange(v, "com.d.broken", "remove"), StateDone, "")
}

// What is true after a Restore: the file is back and nothing loads it until
// the next restart (an agent: the next login). No "switch it on".
func TestTheTextAfterARestoreIsTrue(t *testing.T) {
	w := newST(t)
	w.plist("com.d.broken", programKeys("/usr/local/bin/gone"))
	d := daemonRow("com.d.broken")
	d.ProgramState, d.Broken = "missing", true
	w.set(d)
	w.agentPlist("com.a.broken", programKeys("/usr/local/bin/gone"))
	a := agentRow("com.a.broken")
	a.ProgramState, a.Broken = "missing", true
	w.set(a)
	v := w.snap()
	dr, _ := w.change(v, "com.d.broken", "remove", true)
	if !strings.Contains(strings.Join(dr.Steps, "\n"), "not loaded until the Mac restarts") {
		t.Errorf("steps %v", dr.Steps)
	}
	res := w.mustChange(v, "com.d.broken", "remove")
	if !strings.Contains(res.Detail, "not loaded until the Mac restarts") || strings.Contains(strings.ToLower(res.Detail), "switch") {
		t.Errorf("daemon detail %q", res.Detail)
	}
	v = w.snap()
	ar := w.mustChange(v, "com.a.broken", "remove")
	if !strings.Contains(ar.Detail, "loaded again when you next log in") || strings.Contains(strings.ToLower(ar.Detail), "switch") {
		t.Errorf("agent detail %q", ar.Detail)
	}
}

// An agent is stopped only in the person's session, and the dry run and the
// result say that it keeps running for others.
func TestRemoveOfAnAgentSaysItKeepsRunningForOtherUsers(t *testing.T) {
	const others = "It keeps running for other users who are logged in, until they log out."
	w := newST(t)
	plist := w.agentPlist("com.a.broken", programKeys("/usr/local/bin/gone"))
	a := agentRow("com.a.broken")
	a.ProgramState, a.Broken, a.Loaded, a.LoadedFrom = "missing", true, "yes", plist
	w.set(a)
	w.agentPlist("com.a.idle", programKeys("/usr/local/bin/gone"))
	idle := agentRow("com.a.idle")
	idle.ProgramState, idle.Broken = "missing", true
	w.set(idle)
	v := w.snap()
	dry, _ := w.change(v, "com.a.broken", "remove", true)
	if !strings.Contains(strings.Join(dry.Steps, "\n"), others) {
		t.Errorf("the dry run does not say it: %v", dry.Steps)
	}
	res := w.mustChange(v, "com.a.broken", "remove")
	if !strings.Contains(res.Detail, others) {
		t.Errorf("detail %q", res.Detail)
	}
	if len(w.agents) != 1 || !strings.HasPrefix(w.agents[0], fmt.Sprintf("%d ", w.p.UID())) {
		t.Errorf("stops %v", w.agents)
	}
	// A daemon removal does not say it.
	w.plist("com.d.broken", programKeys("/usr/local/bin/gone"))
	dr := daemonRow("com.d.broken")
	dr.ProgramState, dr.Broken = "missing", true
	w.set(dr)
	v = w.snap()
	if res := w.mustChange(v, "com.d.broken", "remove"); strings.Contains(res.Detail, "other users") {
		t.Errorf("a daemon's detail %q", res.Detail)
	}
}

// An item of an installed app goes with its app, whatever its state; an item
// with no app and a missing program is removable.
func TestRemoveUnderTheFirstConditionNeedsNoInstalledApp(t *testing.T) {
	w := newST(t)
	w.plist("com.app.broken", programKeys("/usr/local/bin/gone"))
	w.plist("com.noapp.broken", programKeys("/usr/local/bin/gone"))
	a := daemonRow("com.app.broken")
	a.App, a.AppName, a.ProgramState, a.Broken = "com.vendor.app", "Vendor", "missing", true
	w.set(a)
	n := daemonRow("com.noapp.broken")
	n.ProgramState, n.Broken = "missing", true
	w.set(n)
	v := w.snap()
	if acts := rowOfView(t, v, "com.app.broken").Actions; hasAction(acts, "remove") {
		t.Errorf("an installed app's item offers %v", acts)
	}
	if acts := rowOfView(t, v, "com.noapp.broken").Actions; !hasAction(acts, "remove") {
		t.Errorf("an item with no app offers %v", acts)
	}
	res := w.mustChange(v, "com.app.broken", "remove")
	wantResult(t, res, StateRefused, ReasonWithApp)
	if !exists(w.lib("LaunchDaemons", "com.app.broken.plist")) {
		t.Error("the plist was moved")
	}
	// An app that appears after the listing is a change: nothing is removed.
	v = w.snap()
	w.edit("com.noapp.broken", func(r *StartupRow) { r.App = "com.vendor.new" })
	res, err := w.change(v, "com.noapp.broken", "remove", false)
	if err != nil {
		t.Fatal(err)
	}
	wantResult(t, res, StateRefused, ReasonChanged)
	if !exists(w.lib("LaunchDaemons", "com.noapp.broken.plist")) {
		t.Error("the plist was moved")
	}
}

// A refused real change uses the row up.
func TestARefusedRealChangeUsesTheRowUpAndSaysNothingOfIt(t *testing.T) {
	w := newST(t)
	w.plist("com.a.daemon", "")
	w.set(daemonRow("com.a.daemon"))
	v := w.snap()
	res, err := w.change(v, "com.a.daemon", "remove", false) // not offered: the program is there
	if err != nil {
		t.Fatal(err)
	}
	wantResult(t, res, StateRefused, ReasonProgramPresent)
	if strings.Contains(res.Detail, "snapshot") {
		t.Errorf("detail %q", res.Detail)
	}
	res, _ = w.change(v, "com.a.daemon", "disable", false)
	wantResult(t, res, StateRefused, ReasonChanged)
	// A dry run neither says it nor uses the row up.
	v = w.snap()
	w.change(v, "com.a.daemon", "remove", true)
	if res, _ := w.change(v, "com.a.daemon", "disable", false); res.State != StateDone {
		t.Errorf("a dry run used the row up: %+v", res)
	}
}

// Preen's own daemon is never switched or removed through this path: by its label, and by a program
// inside Preen.app. The row is unlocked in the fake listing on purpose: the built actions and the
// checks of root refuse it on their own.
func TestPreensOwnDaemonCanNeitherBeSwitchedNorRemoved(t *testing.T) {
	cases := map[string]func(w *stWorld, action string) (label string, plist string){
		"by its label": func(w *stWorld, action string) (string, string) {
			label := "dev.koushamad.preen.helper"
			prog := "/usr/local/bin/gone"
			if action == "enable" {
				// A switch on is offered only for a program that can be trusted.
				prog = w.program()
			}
			plist := w.plist(label, programKeys(prog))
			return label, plist
		},
		"by a program inside Preen.app": func(w *stWorld, action string) (string, string) {
			label := "com.example.insidepreen"
			prog := "/Applications/Preen.app/Contents/MacOS/preen-helper"
			if action == "enable" {
				f := filepath.Join(w.sys, prog)
				w.write(f, "#!/bin/sh\n")
				os.Chmod(f, 0o755)
			}
			plist := w.plist(label, programKeys(prog))
			return label, plist
		},
	}
	for name, setup := range cases {
		for _, action := range []string{"disable", "enable", "remove"} {
			t.Run(name+" "+action, func(t *testing.T) {
				w := newST(t)
				t.Cleanup(SetSelfExeForTest("/Applications/Preen.app/Contents/MacOS/preen"))
				label, plist := setup(w, action)
				r := daemonRow(label)
				r.ProgramState, r.Broken = "missing", true
				if action == "enable" {
					r.Enabled = "off"
					r.ProgramState, r.Broken = "present", false
				}
				w.set(r)
				v := w.snap()
				if acts := rowOfView(t, v, label).Actions; !hasAction(acts, action) {
					t.Fatalf("the unlocked row does not offer %s: %v", action, acts)
				}
				res, err := w.change(v, label, action, false)
				if err != nil {
					t.Fatal(err)
				}
				wantResult(t, res, StateRefused, ReasonPreen)
				if !exists(plist) || w.f.changesAny() || len(w.trashNames()) != 0 {
					t.Errorf("something was done: %+v", res)
				}
				dry, _ := w.change(w.snap(), label, action, true)
				wantResult(t, dry, StateRefused, ReasonPreen)
			})
		}
	}
}

// Without its own program the engine cannot tell what is Preen's, so it removes
// nothing.
func TestRemoveIsRefusedWhenTheEngineCannotTellItsProgram(t *testing.T) {
	w := newST(t)
	t.Cleanup(SetSelfExeForTest(""))
	plist := w.plist("com.d.broken", programKeys("/usr/local/bin/gone"))
	d := daemonRow("com.d.broken")
	d.ProgramState, d.Broken = "missing", true
	w.set(d)
	res, err := w.change(w.snap(), "com.d.broken", "remove", false)
	if err != nil {
		t.Fatal(err)
	}
	wantResult(t, res, StateRefused, ReasonPreen)
	if !exists(plist) || len(w.trashNames()) != 0 {
		t.Errorf("something was done: %+v", res)
	}
}

func TestADaemonUnloadedSinceTheListingIsNotStopped(t *testing.T) {
	w := newST(t)
	plist := w.plist("com.d.broken", programKeys("/usr/local/bin/gone"))
	d := daemonRow("com.d.broken")
	d.ProgramState, d.Broken, d.Loaded, d.LoadedFrom = "missing", true, "yes", plist
	w.set(d) // the listing says loaded, launchd at the stop does not
	res, err := w.change(w.snap(), "com.d.broken", "remove", false)
	if err != nil {
		t.Fatal(err)
	}
	wantResult(t, res, StateDone, "")
	if res.Stopped || w.f.changesAny() || res.After.Loaded != stateNo || res.After.Running != "no" || exists(plist) {
		t.Errorf("result %+v", res)
	}
}

// Something did reach the Trash, so the result must not say that nothing moved.
func TestASwappedPlistIsNotSaidToBeUnmoved(t *testing.T) {
	w := newST(t)
	plist := w.plist("com.d.broken", programKeys("/usr/local/bin/gone"))
	w.loaded["com.d.broken"] = true
	d := daemonRow("com.d.broken")
	d.ProgramState, d.Broken, d.Loaded, d.LoadedFrom = "missing", true, "yes", plist
	w.set(d)
	v := w.snap()
	onRename(t, func() {
		if err := os.Rename(plist, plist+".aside"); err != nil {
			t.Fatal(err)
		}
		w.plist("com.d.broken", programKeys("/usr/local/bin/other"))
	})
	res, err := w.change(v, "com.d.broken", "remove", false)
	if err != nil {
		t.Fatal(err)
	}
	wantResult(t, res, StateFailed, ReasonChanged)
	if strings.Contains(res.Detail, "Nothing was moved") || !strings.Contains(res.Detail, "did not put anything back") || exists(plist) {
		t.Errorf("result %+v", res)
	}
}

func TestADryRunSaysOnceThatAnAgentKeepsRunningForOthers(t *testing.T) {
	w := newST(t)
	w.agentPlist(startupAgentLabel, programKeys("/usr/local/bin/gone"))
	r := agentRow(startupAgentLabel)
	r.ProgramState, r.Broken, r.Loaded = "missing", true, "yes"
	w.set(r)
	res, err := w.change(w.snap(), startupAgentLabel, "remove", true)
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(strings.Join(res.Steps, "\n"), agentOthers); n != 1 {
		t.Errorf("said %d times: %q", n, res.Steps)
	}
}
