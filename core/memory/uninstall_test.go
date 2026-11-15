//go:build preentest

package memory

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"gitlab.com/koushamad/preen/core/procs"
	"gitlab.com/koushamad/preen/core/records"
)

// A fake machine for the quit of an uninstall: a table of processes, a record
// of every request to quit, and nothing real.

const (
	notesApp   = "/Applications/Notes.app"
	notesHelp  = notesApp + "/Contents/Library/LoginItems/NotesHelper.app"
	notesXPC   = notesApp + "/Contents/XPCServices/Sync.xpc"
	notesPart  = "/Users/test/Library/Application Support/Notes"
	termApp    = "/Applications/Terminal.app"
	engineExe  = "/usr/local/bin/preen-engine"
	vaultApp   = "/Applications/Vault.app"
	otherApp   = "/Applications/Other.app"
	copyOfNote = "/Elsewhere/Notes.app"
)

type uworld struct {
	t       *testing.T
	mu      sync.Mutex
	live    map[int]Process
	asks    []int
	targets []QuitTarget
	// onAsk removes these pids when the request for the key pid arrives.
	onAsk map[int][]int
	// askFn, when set, answers a request instead of the default.
	askFn func(pid int) (bool, error)
	// beforeInspect runs on every lookup of a pid.
	beforeInspect func(w *uworld, pid int)
	listErr       error
	unread        int
	inspects      int
	allowForce    bool
}

func (w *uworld) askList() []int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]int(nil), w.asks...)
}

func (w *uworld) remove(pids ...int) {
	w.mu.Lock()
	for _, p := range pids {
		delete(w.live, p)
	}
	w.mu.Unlock()
}

func (w *uworld) put(pr Process) {
	w.mu.Lock()
	w.live[pr.PID] = pr
	w.mu.Unlock()
}

func ufixture() []Process {
	return []Process{
		p(200, notesApp+mac+"Notes", 100),
		p(201, notesXPC+mac+"Sync", 10),
		p(202, notesHelp+mac+"NotesHelper", 10),
		p(210, notesPart+"/updater", 10),
		p(220, otherApp+mac+"Other", 100),
		p(230, "/Applications/Safari.app"+mac+"Safari", 100),
		p(231, "/System/Library/CoreServices/Finder.app"+mac+"Finder", 100),
		p(232, vaultApp+mac+"Vault", 100),
		p(233, "/Applications/Preen.app"+mac+"Preen", 100),
		p(240, "/Applications/Quiet.app"+mac+"Quiet", 10),
		p(250, engineExe, 10),
		p(251, termApp+mac+"Terminal", 10),
		p(160, termApp+mac+"Terminal", 10),
	}
}

var uids = map[string]string{
	notesApp:                   "org.example.notes",
	notesHelp:                  "org.example.notes.helper",
	notesXPC:                   "org.example.notes.sync",
	otherApp:                   "org.example.other",
	"/Applications/Safari.app": "com.apple.Safari",
	"/System/Library/CoreServices/Finder.app": "com.apple.finder",
	vaultApp:                  "org.example.vault",
	"/Applications/Preen.app": "dev.koushamad.preen",
	"/Applications/Quiet.app": "org.example.quiet",
	termApp:                   "org.example.terminal",
	copyOfNote:                "org.example.notes",
}

func newUWorld(t *testing.T) *uworld {
	t.Helper()
	w := &uworld{t: t, live: map[int]Process{}, onAsk: map[int][]int{}}
	for _, pr := range ufixture() {
		w.live[pr.PID] = pr
	}
	t.Cleanup(SetProcessesForTest(func() ([]Process, int, error) {
		w.mu.Lock()
		defer w.mu.Unlock()
		if w.listErr != nil {
			return nil, 0, w.listErr
		}
		var out []Process
		for _, pr := range w.live {
			out = append(out, pr)
		}
		sort.Slice(out, func(i, j int) bool { return out[i].PID < out[j].PID })
		return out, w.unread, nil
	}))
	t.Cleanup(SetBundleIDForTest(func(path string) string { return uids[path] }))
	t.Cleanup(SetAppPolicyForTest(func(pid int) int {
		switch pid {
		case 202, 240:
			if pid == 240 {
				return PolicyBackground
			}
			return PolicyAccessory
		case 200, 220, 230, 231, 232, 233, 251, 160, 260:
			return PolicyRegular
		}
		return PolicyUnknown
	}))
	t.Cleanup(SetAppKindForTest(func(pid int) (bool, bool) {
		switch pid {
		case 200, 220, 230, 231, 232, 233, 251, 160:
			return true, true
		case 202, 240:
			return false, true
		}
		return false, false
	}))
	t.Cleanup(SetSelfForTest(250, 160, engineExe))
	t.Cleanup(SetAncestorsForTest([]Ancestor{{PID: 160, Exe: termApp + mac + "Terminal"}, {PID: 1}}, true))
	t.Cleanup(SetInspectForTest(func(pid int) (Process, bool, error) {
		w.mu.Lock()
		fn := w.beforeInspect
		w.mu.Unlock()
		if fn != nil {
			fn(w, pid)
		}
		w.mu.Lock()
		defer w.mu.Unlock()
		w.inspects++
		pr, ok := w.live[pid]
		return pr, ok, nil
	}))
	t.Cleanup(SetRequestQuitForTest(func(tg QuitTarget, force bool) (bool, error) {
		w.mu.Lock()
		w.asks = append(w.asks, tg.PID)
		w.targets = append(w.targets, tg)
		fn, gone := w.askFn, w.onAsk[tg.PID]
		w.mu.Unlock()
		if force && !w.allowForce {
			w.t.Error("a force request was made by the uninstall quit")
		}
		if fn != nil {
			return fn(tg.PID)
		}
		w.remove(gone...)
		return true, nil
	}))
	pw, pe, pp := quitWait, forceWait, pollEvery
	quitWait, forceWait, pollEvery = 40*time.Millisecond, 20*time.Millisecond, 2*time.Millisecond
	t.Cleanup(SetRecheckWaitForTest(40*time.Millisecond, 2*time.Millisecond))
	resetQuitState()
	t.Cleanup(func() {
		quitWait, forceWait, pollEvery = pw, pe, pp
		resetQuitState()
	})
	return w
}

func notesAppDef() UninstallApp {
	return UninstallApp{
		Name: "Notes", BundleID: "org.example.notes", BundlePath: notesApp,
		Parts:     []string{notesPart},
		Owners:    []string{"org.example.notes", "org.example.notes.helper", "org.example.notes.sync"},
		Protected: func(id string) bool { return strings.EqualFold(id, "org.example.vault") },
	}
}

func pidsOf(ms []SetMember) []int {
	var out []int
	for _, m := range ms {
		out = append(out, m.PID)
	}
	return out
}

func equalInts(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestRunningSetOfAnApp(t *testing.T) {
	w := newUWorld(t)
	w.unread = 3
	set, err := RunningSet(context.Background(), notesAppDef())
	if err != nil {
		t.Fatal(err)
	}
	if set.Refusal != nil {
		t.Fatalf("refused: %+v", set.Refusal)
	}
	// The app's own program first, then the nested application, then the rest.
	if got := pidsOf(set.Members); !equalInts(got, []int{200, 202, 201, 210}) {
		t.Fatalf("members %v", got)
	}
	if set.Unread != 3 {
		t.Errorf("unread %d", set.Unread)
	}
	m := set.Members
	if !m[0].Main || m[0].Kind != MemberApplication || m[0].Matched != MatchBundle || m[0].Name != "Notes" || m[0].BundleID != "org.example.notes" || m[0].BundlePath != notesApp {
		t.Errorf("main: %+v", m[0])
	}
	if m[1].Main || m[1].Kind != MemberApplication || m[1].BundlePath != notesHelp || m[1].BundleID != "org.example.notes.helper" {
		t.Errorf("nested app: %+v", m[1])
	}
	if m[2].Kind != MemberOther || m[2].Matched != MatchBundle || m[3].Kind != MemberOther || m[3].Matched != MatchPart {
		t.Errorf("others: %+v %+v", m[2], m[3])
	}
	if got := pidsOf(set.Applications()); !equalInts(got, []int{200, 202}) {
		t.Errorf("applications %v", got)
	}
	if len(w.askList()) != 0 {
		t.Error("working out the set asked something")
	}
}

func TestRunningSetDoesNotReachOtherApps(t *testing.T) {
	newUWorld(t)
	set, _ := RunningSet(context.Background(), notesAppDef())
	for _, m := range set.Members {
		switch m.PID {
		case 220, 230, 231, 232, 233, 240, 250, 251:
			t.Errorf("%d belongs to another app", m.PID)
		}
	}
}

func TestRunningSetByOwnerIDAloneIsNeverQuit(t *testing.T) {
	w := newUWorld(t)
	w.put(p(260, copyOfNote+mac+"Notes", 10))
	// A second copy of the app with the same id runs from elsewhere. Preen
	// does not reach it: it is neither inside the bundle nor a part.
	set, err := RunningSet(context.Background(), notesAppDef())
	if err != nil {
		t.Fatal(err)
	}
	var copyM *SetMember
	for i := range set.Members {
		if set.Members[i].PID == 260 {
			copyM = &set.Members[i]
		}
	}
	if copyM == nil || copyM.Matched != MatchOwner || copyM.Kind != MemberOther {
		t.Fatalf("copy: %+v", copyM)
	}
	if set.Refusal == nil || set.Refusal.PID != 260 {
		t.Errorf("a copy of the app running from elsewhere must refuse the quit: %+v", set.Refusal)
	}
	res, _ := QuitForUninstall(context.Background(), &seqLog{}, notesAppDef(), UninstallOptions{})
	if res.State != StateRefused || len(w.askList()) != 0 {
		t.Errorf("%+v %v", res, w.askList())
	}
}

func TestEveryNeverRuleRefuses(t *testing.T) {
	cases := []struct {
		name   string
		app    func() UninstallApp
		setup  func(w *uworld)
		reason string
		word   string
	}{
		{"never list", func() UninstallApp {
			return UninstallApp{Name: "Finder", BundleID: "com.apple.finder", BundlePath: "/System/Library/CoreServices/Finder.app", Owners: []string{"com.apple.finder"}}
		}, nil, UninstallRefused, "system"},
		{"apple app", func() UninstallApp {
			return UninstallApp{Name: "Safari", BundleID: "com.apple.Safari", BundlePath: "/Applications/Safari.app"}
		}, nil, UninstallRefused, "Apple"},
		{"apple app in another case", func() UninstallApp {
			return UninstallApp{Name: "X", BundleID: "COM.APPLE.Thing", BundlePath: "/Applications/Safari.app"}
		}, nil, UninstallRefused, "Apple"},
		{"preen itself", func() UninstallApp {
			return UninstallApp{Name: "Preen", BundleID: "dev.koushamad.preen", BundlePath: "/Applications/Preen.app"}
		}, nil, UninstallRefused, "Preen"},
		{"protected app", func() UninstallApp {
			return UninstallApp{Name: "Vault", BundleID: "org.example.vault", BundlePath: vaultApp,
				Protected: func(id string) bool { return id == "org.example.vault" }}
		}, nil, UninstallRefused, "protected"},
		{"protected nested id", func() UninstallApp {
			a := notesAppDef()
			a.Protected = func(id string) bool { return id == "org.example.notes.sync" }
			return a
		}, nil, UninstallRefused, "protected"},
		{"the terminal above the engine", func() UninstallApp {
			return UninstallApp{Name: "Terminal", BundleID: "org.example.terminal", BundlePath: termApp, Owners: []string{"org.example.terminal"}}
		}, nil, UninstallThisSession, "run the uninstall from somewhere else"},
		{"the engine itself", func() UninstallApp {
			return UninstallApp{Name: "Engine", BundleID: "org.example.engine", BundlePath: "/Applications/Engine.app", Parts: []string{"/usr/local/bin"}}
		}, nil, UninstallThisSession, "sits above"},
		{"the engine's parent", func() UninstallApp {
			return UninstallApp{Name: "T", BundleID: "org.example.t", BundlePath: "/Applications/T.app", Parts: []string{termApp}}
		}, func(w *uworld) {}, UninstallThisSession, ""},
		{"ancestors unreadable", notesAppDef, func(w *uworld) {
			t := w.t
			t.Cleanup(SetAncestorsForTest([]Ancestor{{PID: 160}}, false))
		}, UninstallRefused, "unknown"},
		{"another user", notesAppDef, func(w *uworld) {
			pr := p(201, notesXPC+mac+"Sync", 10)
			pr.UID = 502
			w.put(pr)
		}, UninstallRefused, "another user"},
		{"root", notesAppDef, func(w *uworld) {
			w.t.Cleanup(SetUserForTest(0, 0))
		}, UninstallRefused, "root"},
		{"effective root", notesAppDef, func(w *uworld) {
			w.t.Cleanup(SetUserForTest(501, 0))
		}, UninstallRefused, "root"},
		{"background-only app", func() UninstallApp {
			return UninstallApp{Name: "Quiet", BundleID: "org.example.quiet", BundlePath: "/Applications/Quiet.app", Owners: []string{"org.example.quiet"}}
		}, nil, UninstallRefused, "background-only"},
		{"unknown to the system", notesAppDef, func(w *uworld) {
			w.t.Cleanup(SetAppPolicyForTest(func(int) int { return PolicyUnknown }))
		}, UninstallRefused, "unknown"},
		{"helper without its app", notesAppDef, func(w *uworld) {
			w.remove(200, 202)
		}, UninstallRefused, "not an application"},
		{"part process without its app", func() UninstallApp {
			return UninstallApp{Name: "N", BundleID: "org.example.n", BundlePath: "/Applications/N.app", Parts: []string{notesPart}}
		}, nil, UninstallRefused, "not an application"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := newUWorld(t)
			if c.setup != nil {
				c.setup(w)
			}
			l := &seqLog{}
			set, err := RunningSet(context.Background(), c.app())
			if err != nil {
				t.Fatal(err)
			}
			if set.Refusal == nil || set.Refusal.Reason != c.reason || !strings.Contains(set.Refusal.Detail, c.word) {
				t.Fatalf("refusal = %+v", set.Refusal)
			}
			res, err := QuitForUninstall(context.Background(), l, c.app(), UninstallOptions{})
			if err != nil {
				t.Fatal(err)
			}
			if res.State != StateRefused || res.Reason != c.reason || len(res.Applications) != 0 {
				t.Errorf("result = %+v", res)
			}
			if got := w.askList(); len(got) != 0 {
				t.Errorf("a refusal sent requests: %v", got)
			}
			if len(l.lines) != 0 {
				t.Errorf("a refusal wrote lines: %v", l.lines)
			}
		})
	}
}

func TestRefusalNamesTheProcessThatDecided(t *testing.T) {
	w := newUWorld(t)
	pr := p(201, notesXPC+mac+"Sync", 10)
	pr.UID = 502
	w.put(pr)
	set, _ := RunningSet(context.Background(), notesAppDef())
	if set.Refusal == nil || set.Refusal.PID != 201 || set.Refusal.Name != "Notes" {
		t.Fatalf("%+v", set.Refusal)
	}
}

func TestUninstallNothingRunningIsGone(t *testing.T) {
	w := newUWorld(t)
	w.remove(200, 201, 202, 210)
	l := &seqLog{}
	res, err := QuitForUninstall(context.Background(), l, notesAppDef(), UninstallOptions{})
	if err != nil || res.State != StateGone || len(w.askList()) != 0 || len(l.lines) != 0 {
		t.Fatalf("%+v %v %v", res, err, w.askList())
	}
}

func TestQuitAsksTheMainAppThenTheNestedApp(t *testing.T) {
	w := newUWorld(t)
	w.onAsk[200] = []int{200, 201}
	w.onAsk[202] = []int{202}
	w.remove(210) // the updater is not running
	var events []string
	l := &seqLog{events: &events}
	res, err := QuitForUninstall(context.Background(), l, notesAppDef(), UninstallOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if res.State != StateQuit || res.MainRunning || len(res.Remaining) != 0 || len(res.Applications) != 2 {
		t.Fatalf("%+v", res)
	}
	if got := w.askList(); !equalInts(got, []int{200, 202}) {
		t.Fatalf("asked %v", got)
	}
	// The request for the nested app names the nested bundle.
	if w.targets[0].BundlePath != notesApp || w.targets[1].BundlePath != notesHelp ||
		w.targets[1].Exe != notesHelp+mac+"NotesHelper" {
		t.Errorf("targets %+v", w.targets)
	}
	for _, a := range res.Applications {
		if a.State != StateQuit || a.Force {
			t.Errorf("application result %+v", a)
		}
	}
	// Each application has its "asked" line before its request, and an outcome
	// line after.
	if got := ids(l.lines); got != "asked,quit,asked,quit" {
		t.Errorf("lines %q", got)
	}
	if len(l.lines) == 4 && (l.lines[0].BundleID != "org.example.notes" || l.lines[2].BundleID != "org.example.notes.helper") {
		t.Errorf("lines %+v", l.lines)
	}
	if hasStayed(forceKey{row: lockOf(notesApp), pid: 200, start: time.Unix(1200, 0).UnixNano()}) {
		t.Error("an app that quit is marked as stayed")
	}
}

func TestUninstallAskedLineComesBeforeTheRequest(t *testing.T) {
	w := newUWorld(t)
	var events []string
	l := &seqLog{events: &events}
	w.askFn = func(pid int) (bool, error) {
		w.mu.Lock()
		events = append(events, "ask")
		w.mu.Unlock()
		return true, nil
	}
	w.remove(202)
	QuitForUninstall(context.Background(), l, notesAppDef(), UninstallOptions{})
	if len(events) < 3 || events[0] != "log:asked" || events[1] != "ask" || events[2] != "log:still-running" {
		t.Errorf("events %v", events)
	}
}

func TestNothingIsSentToAProcessThatIsNotAnApplication(t *testing.T) {
	w := newUWorld(t)
	w.onAsk[200] = []int{200, 201, 210}
	w.onAsk[202] = []int{202}
	QuitForUninstall(context.Background(), &seqLog{}, notesAppDef(), UninstallOptions{})
	for _, pid := range w.askList() {
		if pid == 201 || pid == 210 || pid == 260 {
			t.Errorf("a request went to %d", pid)
		}
	}
}

func TestAppThatStaysRunningIsMarkedForForce(t *testing.T) {
	w := newUWorld(t)
	w.onAsk[202] = []int{202}
	w.remove(201, 210)
	l := &seqLog{}
	res, err := QuitForUninstall(context.Background(), l, notesAppDef(), UninstallOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if res.State != StateStillRunning || !res.MainRunning || !res.ForceOK || res.Applications[0].State != StateStillRunning {
		t.Fatalf("%+v", res)
	}
	// The nested app is not asked while the app's own program stays open.
	if !res.NestedSkipped || len(res.Applications) != 1 || !equalInts(w.askList(), []int{200}) {
		t.Errorf("nested app was asked: %+v %v", res, w.askList())
	}
	if got := pidsOf(res.Remaining); !equalInts(got, []int{200, 202}) {
		t.Errorf("remaining %v", got)
	}
	// The same bookkeeping as a "still running" result of the Memory module:
	// a force of this row is now allowed, and not before.
	key := forceKey{row: lockOf(notesApp), pid: 200, start: time.Unix(1200, 0).UnixNano()}
	if !hasStayed(key) {
		t.Fatal("the app is not marked as stayed")
	}
	snap := &Snapshot{Taken: time.Now()}
	procs := []Process{p(200, notesApp+mac+"Notes", 100)}
	snap.Rows = buildRows(procs, 0, testEnv(map[string]string{notesApp: "org.example.notes"}, map[int][2]bool{200: {true, true}}, self{PID: 250, PPID: 160, UID: 501, EUID: 501}))
	w.allowForce = true
	res2, err := quit(context.Background(), nil, snap, notesApp, true)
	if err != nil || res2.Reason == ReasonForceNotAllowed {
		t.Fatalf("force after a stay: %+v %v", res2, err)
	}
}

func TestUninstallForceNotAllowedWithoutAStay(t *testing.T) {
	newUWorld(t)
	snap := &Snapshot{Taken: time.Now()}
	procs := []Process{p(200, notesApp+mac+"Notes", 100)}
	snap.Rows = buildRows(procs, 0, testEnv(map[string]string{notesApp: "org.example.notes"}, map[int][2]bool{200: {true, true}}, self{PID: 250, PPID: 160, UID: 501, EUID: 501}))
	res, _ := quit(context.Background(), nil, snap, notesApp, true)
	if res.Reason != ReasonForceNotAllowed {
		t.Errorf("%+v", res)
	}
}

func TestLeftoverChildKeepsTheAppRunning(t *testing.T) {
	w := newUWorld(t)
	w.onAsk[200] = []int{200}
	w.onAsk[202] = []int{202}
	w.remove(210)
	res, _ := QuitForUninstall(context.Background(), &seqLog{}, notesAppDef(), UninstallOptions{})
	// The helper process 201 did not end with its app: the set still runs.
	if res.State != StateStillRunning || res.MainRunning || !equalInts(pidsOf(res.Remaining), []int{201}) {
		t.Fatalf("%+v", res)
	}
}

func TestAcceptCanRefuseTheWholeQuit(t *testing.T) {
	w := newUWorld(t)
	res, err := QuitForUninstall(context.Background(), &seqLog{}, notesAppDef(), UninstallOptions{
		Accept: func(m SetMember) (bool, string) {
			if m.PID == 202 {
				return false, "NotesHelper is not an app the plan saw"
			}
			return true, ""
		}})
	if err != nil || res.State != StateRefused || res.Reason != ReasonChanged || !strings.Contains(res.Detail, "NotesHelper") {
		t.Fatalf("%+v %v", res, err)
	}
	if len(w.askList()) != 0 {
		t.Error("something was asked")
	}
}

func TestChangedProcessIsNotAsked(t *testing.T) {
	w := newUWorld(t)
	w.beforeInspect = func(w *uworld, pid int) {
		if pid == 200 {
			w.mu.Lock()
			pr := w.live[200]
			pr.Start = pr.Start.Add(time.Hour) // another process took the pid
			w.live[200] = pr
			w.mu.Unlock()
		}
	}
	res, _ := QuitForUninstall(context.Background(), &seqLog{}, notesAppDef(), UninstallOptions{})
	for _, pid := range w.askList() {
		if pid == 200 {
			t.Error("a process that changed was asked")
		}
	}
	if len(res.Applications) == 0 || res.Applications[0].State != StateRefused || res.Applications[0].Reason != ReasonChanged {
		t.Errorf("%+v", res.Applications)
	}
}

func TestSystemApplicationNotTheOneThatWasChecked(t *testing.T) {
	w := newUWorld(t)
	w.askFn = func(pid int) (bool, error) { return false, ErrNotSame }
	l := &seqLog{}
	res, _ := QuitForUninstall(context.Background(), l, notesAppDef(), UninstallOptions{})
	if res.Applications[0].State != StateRefused || res.Applications[0].Reason != ReasonChanged {
		t.Errorf("%+v", res.Applications[0])
	}
}

// wantNoForce asserts that a result offers no force and marked nothing in the
// force table: the main program was not asked, or was asked and did not stay.
func wantNoForce(t *testing.T, res UninstallResult) {
	t.Helper()
	if res.MainRunning || res.ForceOK {
		t.Errorf("a force is offered: %+v", res)
	}
	key := forceKey{row: lockOf(notesApp), pid: 200, start: time.Unix(1200, 0).UnixNano()}
	if hasStayed(key) {
		t.Error("the force table holds an app that did not stay running after a request")
	}
}

func TestRequestNotTaken(t *testing.T) {
	w := newUWorld(t)
	w.askFn = func(pid int) (bool, error) { return false, nil }
	res, _ := QuitForUninstall(context.Background(), &seqLog{}, notesAppDef(), UninstallOptions{})
	if res.Applications[0].State != StateFailed || res.Applications[0].Reason != ReasonNotSent {
		t.Errorf("%+v", res.Applications[0])
	}
	wantNoForce(t, res)
	w.askFn = func(pid int) (bool, error) { return false, errors.New("boom") }
	res, _ = QuitForUninstall(context.Background(), &seqLog{}, notesAppDef(), UninstallOptions{})
	if res.Applications[0].State != StateFailed || res.Applications[0].Reason != ReasonRequestError {
		t.Errorf("%+v", res.Applications[0])
	}
	wantNoForce(t, res)
}

func TestAppEndedBetweenTheSetAndTheRequest(t *testing.T) {
	w := newUWorld(t)
	w.askFn = func(pid int) (bool, error) {
		w.remove(pid)
		return false, nil
	}
	res, _ := QuitForUninstall(context.Background(), &seqLog{}, notesAppDef(), UninstallOptions{})
	if res.Applications[0].State != StateGone || res.Applications[0].Reason != ReasonAlreadyGone {
		t.Errorf("%+v", res.Applications[0])
	}
}

func TestLogFailureBeforeTheRequestAsksNothing(t *testing.T) {
	w := newUWorld(t)
	l := &seqLog{failOn: 1}
	res, err := QuitForUninstall(context.Background(), l, notesAppDef(), UninstallOptions{})
	if !errors.Is(err, ErrLog) || res.State != StateFailed || res.Reason != ReasonLogFailed {
		t.Fatalf("%+v %v", res, err)
	}
	if len(w.askList()) != 0 {
		t.Error("a request was made without its line")
	}
}

func TestLogFailureOnTheOutcomeStopsTheRun(t *testing.T) {
	w := newUWorld(t)
	w.onAsk[200] = []int{200}
	l := &seqLog{failOn: 2}
	res, err := QuitForUninstall(context.Background(), l, notesAppDef(), UninstallOptions{})
	if !errors.Is(err, ErrLog) || res.State != StateFailed {
		t.Fatalf("%+v %v", res, err)
	}
	if got := w.askList(); !equalInts(got, []int{200}) {
		t.Errorf("the nested app was asked after a log failure: %v", got)
	}
}

func TestUninstallNoLogNoQuit(t *testing.T) {
	w := newUWorld(t)
	if _, err := QuitForUninstall(context.Background(), nil, notesAppDef(), UninstallOptions{}); err == nil {
		t.Error("a quit without a log")
	}
	if len(w.askList()) != 0 {
		t.Error("asked")
	}
}

func TestUninstallBusyAppIsNotAskedTwice(t *testing.T) {
	w := newUWorld(t)
	quitMu.Lock()
	inflight[lockOf(notesApp)] = true
	quitMu.Unlock()
	res, _ := QuitForUninstall(context.Background(), &seqLog{}, notesAppDef(), UninstallOptions{})
	if res.Applications[0].Reason != ReasonBusy || len(w.askList()) != 0 && w.askList()[0] == 200 {
		t.Errorf("%+v", res.Applications[0])
	}
	wantNoForce(t, res)
}

func TestUninstallCancelledBeforeAnythingIsAsked(t *testing.T) {
	w := newUWorld(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := QuitForUninstall(ctx, &seqLog{}, notesAppDef(), UninstallOptions{}); err == nil {
		t.Error("a cancelled context ran")
	}
	if len(w.askList()) != 0 {
		t.Error("asked")
	}
}

func TestSetFailsClosedWhenTheListFails(t *testing.T) {
	w := newUWorld(t)
	w.listErr = errors.New("no list")
	if _, err := RunningSet(context.Background(), notesAppDef()); err == nil {
		t.Error("no error")
	}
	if _, err := StillRunning(context.Background(), notesAppDef()); err == nil {
		t.Error("no error")
	}
	if _, err := QuitForUninstall(context.Background(), &seqLog{}, notesAppDef(), UninstallOptions{}); err == nil {
		t.Error("no error")
	}
}

func TestBadPathsAreRefusedAsErrors(t *testing.T) {
	newUWorld(t)
	for _, a := range []UninstallApp{
		{BundlePath: "Notes.app"},
		{BundlePath: notesApp + "/"},
		{BundlePath: notesApp, Parts: []string{"relative"}},
	} {
		if _, err := RunningSet(context.Background(), a); err == nil {
			t.Errorf("%+v was accepted", a)
		}
	}
}

func TestWaitClearPollsThenReturnsWhatRuns(t *testing.T) {
	w := newUWorld(t)
	w.remove(202, 201, 210)
	// The app ends after a few looks.
	go func() {
		time.Sleep(10 * time.Millisecond)
		w.remove(200)
	}()
	left, err := WaitClear(context.Background(), notesAppDef())
	if err != nil || len(left) != 0 {
		t.Fatalf("%v %v", left, err)
	}
	// An app that stays: the wait ends at its bound with the list.
	w.put(p(200, notesApp+mac+"Notes", 100))
	start := time.Now()
	left, err = WaitClear(context.Background(), notesAppDef())
	if err != nil || !equalInts(pidsOf(left), []int{200}) || time.Since(start) < 30*time.Millisecond {
		t.Fatalf("%v %v %v", left, err, time.Since(start))
	}
	// A cancelled context ends it early.
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(5 * time.Millisecond); cancel() }()
	if _, err := WaitClear(ctx, notesAppDef()); err == nil {
		t.Error("a cancelled wait gave no error")
	}
}

func TestStillRunningListsWhateverRuns(t *testing.T) {
	newUWorld(t)
	// The re-check lists processes even when a never rule would refuse the quit.
	a := notesAppDef()
	a.Protected = func(string) bool { return true }
	left, err := StillRunning(context.Background(), a)
	if err != nil || !equalInts(pidsOf(left), []int{200, 202, 201, 210}) {
		t.Fatalf("%v %v", pidsOf(left), err)
	}
}

func TestQuitStateIsRecordedAsRecords(t *testing.T) {
	w := newUWorld(t)
	w.onAsk[200] = []int{200, 201}
	w.onAsk[202] = []int{202}
	l := &seqLog{}
	QuitForUninstall(context.Background(), l, notesAppDef(), UninstallOptions{})
	if len(l.lines) != 4 || l.lines[0].State != records.QuitAsked {
		t.Fatalf("%+v", l.lines)
	}
}

func withIDs(t *testing.T, extra map[string]string) {
	t.Helper()
	prev := map[string]string{}
	for k, v := range extra {
		prev[k] = uids[k]
		uids[k] = v
	}
	t.Cleanup(func() {
		for k, v := range prev {
			if v == "" {
				delete(uids, k)
			} else {
				uids[k] = v
			}
		}
	})
}

// An app of Electron's kind: helper apps under Contents/Frameworks are never
// asked to quit, and a nested login item is asked only after the main app ended.
func TestFrameworkHelpersAreNeverAsked(t *testing.T) {
	w := newUWorld(t)
	rend := notesApp + "/Contents/Frameworks/Notes Helper (Renderer).app"
	gpu := notesApp + "/Contents/Frameworks/Notes Helper (GPU).app"
	withIDs(t, map[string]string{rend: "org.example.notes.renderer", gpu: "org.example.notes.gpu"})
	w.put(p(300, rend+mac+"Notes Helper (Renderer)", 10))
	w.put(p(301, gpu+mac+"Notes Helper (GPU)", 10))
	t.Cleanup(SetAppPolicyForTest(func(pid int) int {
		switch pid {
		case 200:
			return PolicyRegular
		case 202, 300, 301:
			return PolicyAccessory
		}
		return PolicyUnknown
	}))
	// The main app stays open (a save dialog): nothing nested is asked.
	res, _ := QuitForUninstall(context.Background(), &seqLog{}, notesAppDef(), UninstallOptions{})
	if got := w.askList(); !equalInts(got, []int{200}) {
		t.Fatalf("asked %v", got)
	}
	if !res.NestedSkipped || res.State != StateStillRunning {
		t.Errorf("%+v", res)
	}
	set, _ := RunningSet(context.Background(), notesAppDef())
	for _, m := range set.Members {
		if (m.PID == 300 || m.PID == 301) && (m.Kind != MemberOther || m.Matched != MatchBundle) {
			t.Errorf("a framework helper is not an other member: %+v", m)
		}
	}
	// Once the main app ends, the login item is asked and the helpers never.
	w.askFn = nil
	w.onAsk[200] = []int{200, 300, 301}
	w.onAsk[202] = []int{202}
	w.mu.Lock()
	w.asks = nil
	w.mu.Unlock()
	res, _ = QuitForUninstall(context.Background(), &seqLog{}, notesAppDef(), UninstallOptions{})
	if got := w.askList(); !equalInts(got, []int{200, 202}) {
		t.Errorf("asked %v", got)
	}
	if res.NestedSkipped {
		t.Errorf("%+v", res)
	}
}

func TestNestedAppsAreAskedWhenTheMainAppIsNotRunning(t *testing.T) {
	w := newUWorld(t)
	w.remove(200, 201, 210)
	w.onAsk[202] = []int{202}
	res, _ := QuitForUninstall(context.Background(), &seqLog{}, notesAppDef(), UninstallOptions{})
	if !equalInts(w.askList(), []int{202}) || res.State != StateQuit {
		t.Errorf("%+v %v", res, w.askList())
	}
}

// Firefox's plug-in host is a background-only app inside the bundle, and a
// bundle may hold another program beside the main one: listed, not a refusal.
func TestBackgroundOnlyNestedAppsAndExtraProgramsAreOthers(t *testing.T) {
	w := newUWorld(t)
	plug := notesApp + "/Contents/MacOS/plugin-container.app"
	loginBG := notesApp + "/Contents/Library/LoginItems/Quiet.app"
	withIDs(t, map[string]string{plug: "org.example.notes.plugin", loginBG: "org.example.notes.quiet"})
	w.put(p(310, plug+mac+"plugin-container", 10))
	w.put(p(311, notesApp+mac+"crashreporter", 10))
	w.put(p(312, loginBG+mac+"Quiet", 10))
	t.Cleanup(SetAppPolicyForTest(func(pid int) int {
		switch pid {
		case 200:
			return PolicyRegular
		case 202:
			return PolicyAccessory
		case 310, 312:
			return PolicyBackground
		}
		return PolicyUnknown
	}))
	w.onAsk[200] = []int{200, 310, 311, 312, 201, 210}
	w.onAsk[202] = []int{202}
	set, err := RunningSet(context.Background(), notesAppDef())
	if err != nil || set.Refusal != nil {
		t.Fatalf("%+v %v", set.Refusal, err)
	}
	for _, m := range set.Members {
		switch m.PID {
		case 310, 311, 312:
			if m.Kind != MemberOther {
				t.Errorf("%d is %s", m.PID, m.Kind)
			}
		}
	}
	res, _ := QuitForUninstall(context.Background(), &seqLog{}, notesAppDef(), UninstallOptions{})
	if got := w.askList(); !equalInts(got, []int{200, 202}) || res.State != StateQuit {
		t.Errorf("asked %v: %+v", got, res)
	}
	// After the main app quit, a program that stays is found by StillRunning.
	w.put(p(311, notesApp+mac+"crashreporter", 10))
	left, err := StillRunning(context.Background(), notesAppDef())
	if err != nil || !equalInts(pidsOf(left), []int{311}) {
		t.Errorf("%v %v", pidsOf(left), err)
	}
}

func TestBackgroundOnlyNestedAppWithoutTheMainAppIsRefused(t *testing.T) {
	w := newUWorld(t)
	loginBG := notesApp + "/Contents/Library/LoginItems/Quiet.app"
	withIDs(t, map[string]string{loginBG: "org.example.notes.quiet"})
	w.remove(200, 201, 202, 210)
	w.put(p(312, loginBG+mac+"Quiet", 10))
	t.Cleanup(SetAppPolicyForTest(func(int) int { return PolicyBackground }))
	set, _ := RunningSet(context.Background(), notesAppDef())
	if set.Refusal == nil || set.Refusal.PID != 312 {
		t.Fatalf("%+v", set.Refusal)
	}
}

func TestMainProgramIsTheLowestPidAndAnExtraProgramIsOther(t *testing.T) {
	w := newUWorld(t)
	w.put(p(190, notesApp+mac+"Notes-second", 10))
	set, _ := RunningSet(context.Background(), notesAppDef())
	var main []int
	for _, m := range set.Members {
		if m.Main {
			main = append(main, m.PID)
		}
	}
	if !equalInts(main, []int{190}) {
		t.Errorf("main %v", main)
	}
	// 190 has no policy in this world: it is the main program, so it refuses.
	if set.Refusal == nil || set.Refusal.PID != 190 {
		t.Errorf("%+v", set.Refusal)
	}
	// With the policy known, 190 is the main program and the force key is its.
	t.Cleanup(SetAppPolicyForTest(func(pid int) int {
		switch pid {
		case 190:
			return PolicyRegular
		case 202:
			return PolicyAccessory
		}
		return PolicyUnknown
	}))
	w.askFn = func(int) (bool, error) { return true, nil }
	res, _ := QuitForUninstall(context.Background(), &seqLog{}, notesAppDef(), UninstallOptions{})
	if !res.MainRunning || !res.ForceOK || !hasStayed(forceKey{row: lockOf(notesApp), pid: 190, start: time.Unix(1190, 0).UnixNano()}) {
		t.Errorf("%+v", res)
	}
}

func TestEmptyIDsRefuse(t *testing.T) {
	w := newUWorld(t)
	a := notesAppDef()
	a.BundleID = ""
	set, _ := RunningSet(context.Background(), a)
	if set.Refusal == nil || !strings.Contains(set.Refusal.Detail, "unknown") {
		t.Errorf("an app without an id passed: %+v", set.Refusal)
	}
	// An application of the set whose id cannot be read.
	withIDs(t, map[string]string{notesHelp: ""})
	set, _ = RunningSet(context.Background(), notesAppDef())
	if set.Refusal == nil || set.Refusal.PID != 202 || !strings.Contains(set.Refusal.Detail, "unknown") {
		t.Errorf("an application without an id passed: %+v", set.Refusal)
	}
	if len(w.askList()) != 0 {
		t.Error("asked")
	}
	withIDs(t, map[string]string{notesApp: ""})
	set, _ = RunningSet(context.Background(), notesAppDef())
	if set.Refusal == nil {
		t.Error("a main program without an id passed")
	}
}

func TestPreenIDsAreNeverQuit(t *testing.T) {
	for id, want := range map[string]bool{
		"dev.koushamad.preen": true, "DEV.koushamad.Preen": true, "dev.koushamad.preen.helper": true,
		"dev.koushamad.preen.a.b": true, "dev.koushamad.preenx": false, "dev.koushamad": false,
		"com.apple.finder": true, "org.example.notes": false,
	} {
		if got := onNeverList(id); got != want {
			t.Errorf("%s: %v", id, got)
		}
	}
	newUWorld(t)
	a := notesAppDef()
	a.Owners = append(a.Owners, "dev.koushamad.preen.helper")
	if set, _ := RunningSet(context.Background(), a); set.Refusal == nil {
		t.Error("an owner id under Preen's passed")
	}
}

// Another logged-in user running the same app, seen only by the system-wide
// list, is not clear.
func TestAnotherUsersProcessIsNotClear(t *testing.T) {
	w := newUWorld(t)
	w.remove(200, 201, 202, 210)
	snap := func() (procs.Snap, error) {
		return procs.Snap{Procs: []procs.Process{{PID: 999, Exe: notesApp + mac + "Notes", BundleIDs: []string{"org.example.notes"}}}}, nil
	}
	defer SetProcsForTest(snap)()
	left, err := StillRunning(context.Background(), notesAppDef())
	if err != nil || !equalInts(pidsOf(left), []int{999}) || left[0].Matched != MatchProcs {
		t.Fatalf("%v %v", left, err)
	}
	set, _ := RunningSet(context.Background(), notesAppDef())
	if set.Refusal == nil || set.Refusal.PID != 999 || !strings.Contains(set.Refusal.Detail, "another user") {
		t.Errorf("%+v", set.Refusal)
	}
	res, _ := QuitForUninstall(context.Background(), &seqLog{}, notesAppDef(), UninstallOptions{})
	if res.State != StateRefused || len(w.askList()) != 0 {
		t.Errorf("%+v", res)
	}
}

func TestUnreadableProcessesWithNothingSeenIsAnError(t *testing.T) {
	w := newUWorld(t)
	w.remove(200, 201, 202, 210)
	defer SetProcsForTest(func() (procs.Snap, error) { return procs.Snap{Unreadable: 2}, nil })()
	if _, err := StillRunning(context.Background(), notesAppDef()); !errors.Is(err, procs.ErrIncomplete) {
		t.Errorf("StillRunning: %v", err)
	}
	if _, err := RunningSet(context.Background(), notesAppDef()); !errors.Is(err, procs.ErrIncomplete) {
		t.Errorf("RunningSet: %v", err)
	}
	if _, err := WaitClear(context.Background(), notesAppDef()); !errors.Is(err, procs.ErrIncomplete) {
		t.Errorf("WaitClear: %v", err)
	}
	if _, err := QuitForUninstall(context.Background(), &seqLog{}, notesAppDef(), UninstallOptions{}); err == nil {
		t.Error("a quit ran on a set that could not be read")
	}
	defer SetProcsForTest(func() (procs.Snap, error) { return procs.Snap{}, errors.New("no list") })()
	if _, err := StillRunning(context.Background(), notesAppDef()); err == nil {
		t.Error("no error when the system-wide list fails")
	}
}

// A main app that is a menu bar app can be asked, but a force is not offered,
// because the row of the Memory module would refuse it.
func TestMenuBarMainAppGetsNoForce(t *testing.T) {
	w := newUWorld(t)
	t.Cleanup(SetAppPolicyForTest(func(pid int) int {
		switch pid {
		case 200, 202:
			return PolicyAccessory
		}
		return PolicyUnknown
	}))
	w.askFn = func(int) (bool, error) { return true, nil }
	res, _ := QuitForUninstall(context.Background(), &seqLog{}, notesAppDef(), UninstallOptions{})
	if !res.MainRunning || res.ForceOK {
		t.Errorf("%+v", res)
	}
	if hasStayed(forceKey{row: lockOf(notesApp), pid: 200, start: time.Unix(1200, 0).UnixNano()}) {
		t.Error("a menu bar app was marked for force")
	}
}

// The processes whose program could not be read: each case of the rule of
// procs.Snap.CouldBelong, through the app's three answers.
func TestUnreadableProcessRules(t *testing.T) {
	type unseen = procs.Unseen
	cases := []struct {
		name  string
		gone  bool // the app does not run
		seen  []unseen
		count int
		err   bool
	}{
		{"root, other name, parent outside the set", true, []unseen{{PID: 900, OwnerKnown: true, UID: 0, PPID: 1, Name: "launchd2"}}, 1, false},
		{"system user, other name", true, []unseen{{PID: 901, OwnerKnown: true, UID: 205, PPID: 1, Name: "locationd"}}, 1, false},
		{"me, other name", true, []unseen{{PID: 902, OwnerKnown: true, UID: 501, PPID: 1, Name: "other"}}, 1, false},
		{"the name of the app", true, []unseen{{PID: 903, OwnerKnown: true, UID: 0, PPID: 1, Name: "notes"}}, 1, true},
		{"the name of a program of the bundle", true, []unseen{{PID: 904, OwnerKnown: true, UID: 0, PPID: 1, Name: "NotesSync"}}, 1, true},
		{"the name of the folder, cut to sixteen bytes", true, []unseen{{PID: 905, OwnerKnown: true, UID: 0, PPID: 1, Name: "Notes Long Prog"}}, 1, false},
		{"another person's, whatever the name", true, []unseen{{PID: 906, OwnerKnown: true, UID: 502, PPID: 1, Name: "zzz"}}, 1, true},
		{"the table does not answer", true, []unseen{{PID: 907}}, 1, true},
		{"a count with no entry for it", true, nil, 1, true},
		{"a child of the app", false, []unseen{{PID: 908, OwnerKnown: true, UID: 0, PPID: 200, Name: "zzz"}}, 1, true},
		{"a grandchild of the app", false, []unseen{{PID: 908, OwnerKnown: true, UID: 0, PPID: 909, Name: "a"}, {PID: 909, OwnerKnown: true, UID: 0, PPID: 200, Name: "b"}}, 2, true},
		{"a child of something else", false, []unseen{{PID: 908, OwnerKnown: true, UID: 0, PPID: 777, Name: "zzz"}}, 1, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := newUWorld(t)
			if c.gone {
				w.remove(200, 201, 202, 210)
			}
			app := notesAppDef()
			app.Programs = []string{"NotesSync"}
			app.Name = "Notes"
			if strings.Contains(c.name, "folder") {
				app.BundlePath = notesApp // folder name Notes
			}
			base := procs.Snap{Unreadable: c.count, Unseen: c.seen}
			if !c.gone {
				base.Procs = []procs.Process{{PID: 200, Exe: notesApp + mac + "Notes", BundleIDs: []string{"org.example.notes"}}}
			}
			defer SetProcsForTest(func() (procs.Snap, error) { return base, nil })()
			left, err := StillRunning(context.Background(), app)
			if c.err {
				if !errors.Is(err, procs.ErrIncomplete) {
					t.Fatalf("StillRunning: %v %v", pidsOf(left), err)
				}
				if _, err := RunningSet(context.Background(), app); !errors.Is(err, procs.ErrIncomplete) {
					t.Errorf("RunningSet: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("StillRunning: %v", err)
			}
			if c.gone && len(left) != 0 {
				t.Errorf("a clear app was not clear: %v", pidsOf(left))
			}
			set, err := RunningSet(context.Background(), app)
			if err != nil {
				t.Errorf("RunningSet: %v", err)
			} else if c.gone && (len(set.Members) != 0 || set.Refusal != nil) {
				t.Errorf("RunningSet %+v", set)
			}
		})
	}
}

// A daemon of the app that root runs from inside the bundle has a readable
// path: it is seen, so the bundle is not removed under it, and the quit refuses.
func TestRootDaemonFromInsideTheBundleIsSeen(t *testing.T) {
	w := newUWorld(t)
	w.remove(200, 201, 202, 210)
	daemon := notesApp + "/Contents/Library/LaunchServices/org.example.notes.daemon"
	defer SetProcsForTest(func() (procs.Snap, error) {
		return procs.Snap{Procs: []procs.Process{{PID: 55, Exe: daemon}}, Unreadable: 3,
			Unseen: []procs.Unseen{{PID: 1, OwnerKnown: true, UID: 0, PPID: 0, Name: "launchd"}, {PID: 2, OwnerKnown: true, UID: 0, PPID: 1, Name: "x"}, {PID: 3, OwnerKnown: true, UID: 205, PPID: 1, Name: "y"}}}, nil
	})()
	left, err := StillRunning(context.Background(), notesAppDef())
	if err != nil || !equalInts(pidsOf(left), []int{55}) || left[0].Matched != MatchProcs {
		t.Fatalf("%v %v", left, err)
	}
	res, _ := QuitForUninstall(context.Background(), &seqLog{}, notesAppDef(), UninstallOptions{})
	if res.State != StateRefused || !strings.Contains(res.Detail, "another user") || len(w.askList()) != 0 {
		t.Errorf("%+v", res)
	}
	// Its path unreadable too: it is bounded by name, and a daemon that carries
	// the name of its file is not missed.
	defer SetProcsForTest(func() (procs.Snap, error) {
		return procs.Snap{Unreadable: 1, Unseen: []procs.Unseen{{PID: 55, OwnerKnown: true, UID: 0, PPID: 1, Name: "org.example.note"}}}, nil
	})()
	a := notesAppDef()
	a.Programs = []string{"org.example.notes.daemon"} // the kernel keeps 16 bytes of it
	if _, err := StillRunning(context.Background(), a); !errors.Is(err, procs.ErrIncomplete) {
		t.Errorf("a daemon with an unreadable path was missed: %v", err)
	}
}

// A nested id that is a plain name, not a reverse domain name, cannot be asked
// of the system-wide list and must not make the check fail.
func TestPlainNestedIDsDoNotBreakTheSystemWideCheck(t *testing.T) {
	newUWorld(t)
	a := notesAppDef()
	a.Owners = append(a.Owners, "SwiftyMarkdown", "bad id.x", ".lead")
	if got := a.ownerIDs(); len(got) != 3 || got[0] != "org.example.notes" {
		t.Errorf("owner ids %v", got)
	}
	if _, err := RunningSet(context.Background(), a); err != nil {
		t.Errorf("RunningSet: %v", err)
	}
	if _, err := StillRunning(context.Background(), a); err != nil {
		t.Errorf("StillRunning: %v", err)
	}
}

func TestProgramsOfReadsTheBundle(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	app := filepath.Join(root, "Code.app")
	write := func(p, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(app, "Contents/MacOS/Electron"), "x")
	write(filepath.Join(app, "Contents/MacOS/crashpad"), "x")
	write(filepath.Join(app, "Contents/Library/LaunchServices/org.example.code.helper"), "x")
	write(filepath.Join(app, "Contents/Library/LaunchDaemons/org.example.code.daemon.plist"),
		`<?xml version="1.0"?><plist version="1.0"><dict><key>Label</key><string>org.example.code.daemon</string><key>ProgramArguments</key><array><string>/Library/PrivilegedHelperTools/org.example.code.daemon</string><string>--secret</string></array></dict></plist>`)
	write(filepath.Join(app, "Contents/Library/LaunchAgents/org.example.code.agent.plist"),
		`<?xml version="1.0"?><plist version="1.0"><dict><key>Label</key><string>org.example.code.agent</string><key>BundleProgram</key><string>Contents/MacOS/agentd</string></dict></plist>`)
	write(filepath.Join(app, "Contents/Resources/not-a-program"), "x")
	write(filepath.Join(root, "support/updater"), "x")
	if err := os.MkdirAll(filepath.Join(root, "support/folder"), 0o755); err != nil {
		t.Fatal(err)
	}
	a := UninstallApp{Name: "Code", BundleID: "org.example.code", BundlePath: app,
		Parts: []string{filepath.Join(root, "support/updater"), filepath.Join(root, "support/folder"), filepath.Join(root, "support/missing")}}
	got, err := ProgramsOf(a)
	want := []string{"Electron", "agentd", "crashpad", "org.example.code.daemon", "org.example.code.helper", "updater"}
	if err != nil || strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("%v %v", got, err)
	}
	if b, err := a.WithPrograms(); err != nil || len(b.Programs) != len(want) {
		t.Errorf("WithPrograms: %v %v", b.Programs, err)
	}
	// A process of root, outside the bundle, named after its file, is found by it.
	defer SetProcsForTest(func() (procs.Snap, error) {
		return procs.Snap{Unreadable: 1, Unseen: []procs.Unseen{{PID: 77, OwnerKnown: true, UID: 0, PPID: 1, Name: "org.example.code"}}}, nil
	})()
	newUWorld(t)
	a.Programs = got
	a.Parts = nil
	if _, err := StillRunning(context.Background(), a); !errors.Is(err, procs.ErrIncomplete) {
		t.Errorf("a daemon named after its file was missed: %v", err)
	}
}

func TestProgramsOfFailsClosed(t *testing.T) {
	root, _ := filepath.EvalSymlinks(t.TempDir())
	app := filepath.Join(root, "A.app")
	if err := os.MkdirAll(filepath.Join(app, "Contents"), 0o755); err != nil {
		t.Fatal(err)
	}
	a := UninstallApp{Name: "A", BundleID: "org.example.a", BundlePath: app}
	if got, err := ProgramsOf(a); err != nil || len(got) != 0 {
		t.Errorf("a bundle with no programs: %v %v", got, err)
	}
	// A link where a folder should be.
	other := filepath.Join(root, "elsewhere")
	os.MkdirAll(other, 0o755)
	os.WriteFile(filepath.Join(other, "x"), []byte("x"), 0o755)
	if err := os.Symlink(other, filepath.Join(app, "Contents/MacOS")); err != nil {
		t.Fatal(err)
	}
	if _, err := ProgramsOf(a); err == nil {
		t.Error("a link was followed")
	}
	os.Remove(filepath.Join(app, "Contents/MacOS"))
	// A bundle with more names than the cap.
	os.MkdirAll(filepath.Join(app, "Contents/MacOS"), 0o755)
	for i := 0; i < maxPrograms+1; i++ {
		os.WriteFile(filepath.Join(app, "Contents/MacOS", "p"+strconv.Itoa(i)), []byte("x"), 0o755)
	}
	if _, err := ProgramsOf(a); !errors.Is(err, ErrTooManyPrograms) {
		t.Errorf("the cap: %v", err)
	}
	// A bad plist is an error, not silence.
	os.RemoveAll(filepath.Join(app, "Contents/MacOS"))
	os.MkdirAll(filepath.Join(app, "Contents/Library/LaunchDaemons"), 0o755)
	os.WriteFile(filepath.Join(app, "Contents/Library/LaunchDaemons/x.plist"), []byte("not a plist"), 0o644)
	if _, err := ProgramsOf(a); err == nil {
		t.Error("a broken plist passed")
	}
	if _, err := ProgramsOf(UninstallApp{BundlePath: "relative"}); err == nil {
		t.Error("a relative path passed")
	}
	if _, err := ProgramsOf(UninstallApp{BundlePath: filepath.Join(root, "Missing.app")}); err == nil {
		t.Error("a missing bundle passed")
	}
}

// A helper app under Contents/Frameworks is never asked, even when a part is
// the bundle itself or a folder above it.
func TestFrameworkHelperIsNeverAskedWhateverThePartsAre(t *testing.T) {
	for _, part := range []string{notesApp, "/Applications", "/"} {
		w := newUWorld(t)
		rend := notesApp + "/Contents/Frameworks/Notes Helper.app"
		withIDs(t, map[string]string{rend: "org.example.notes.renderer"})
		w.put(p(300, rend+mac+"Notes Helper", 10))
		t.Cleanup(SetAppPolicyForTest(func(pid int) int {
			switch pid {
			case 200:
				return PolicyRegular
			case 202, 300:
				return PolicyAccessory
			}
			return PolicyUnknown
		}))
		a := notesAppDef()
		a.Parts = append(a.Parts, part)
		a.Programs = []string{"Notes"}
		set, err := RunningSet(context.Background(), a)
		if err != nil {
			t.Fatalf("%s: %v", part, err)
		}
		for _, m := range set.Members {
			if m.PID == 300 && m.Kind != MemberOther {
				t.Errorf("part %q: the framework helper is %s", part, m.Kind)
			}
		}
		w.onAsk[200] = []int{200, 300}
		w.onAsk[202] = []int{202}
		QuitForUninstall(context.Background(), &seqLog{}, a, UninstallOptions{})
		for _, pid := range w.askList() {
			if pid == 300 {
				t.Errorf("part %q: the framework helper was asked", part)
			}
		}
	}
}

// The name the process table keeps is the file's, so the folder's name and the
// app's name may differ; programs of the bundle are named by Programs.
func TestUnreadableProcessIsMatchedByFolderNameNotOnlyAppName(t *testing.T) {
	w := newUWorld(t)
	w.remove(200, 201, 202, 210)
	defer SetProcsForTest(func() (procs.Snap, error) {
		return procs.Snap{Unreadable: 1, Unseen: []procs.Unseen{{PID: 77, OwnerKnown: true, UID: 0, PPID: 1, Name: "Notes"}}}, nil
	})()
	a := notesAppDef()
	a.Name = "Writer" // not the folder's name
	a.Programs = []string{"Other"}
	if _, err := StillRunning(context.Background(), a); !errors.Is(err, procs.ErrIncomplete) {
		t.Errorf("the folder's name was not tried: %v", err)
	}
	a.BundlePath = "/Applications/Elsewhere.app"
	if _, err := StillRunning(context.Background(), a); err != nil {
		t.Errorf("a name that is nobody's: %v", err)
	}
}

// While no program names are known, every unreadable process of mine counts.
func TestEmptyProgramsCountEveryUnreadableProcessOfMine(t *testing.T) {
	w := newUWorld(t)
	w.remove(200, 201, 202, 210)
	defer SetProcsForTest(func() (procs.Snap, error) {
		return procs.Snap{Unreadable: 2, Unseen: []procs.Unseen{
			{PID: 77, OwnerKnown: true, UID: 501, PPID: 1, Name: "zzz"},
			{PID: 78, OwnerKnown: true, UID: 0, PPID: 1, Name: "yyy"},
		}}, nil
	})()
	a := notesAppDef()
	if _, err := StillRunning(context.Background(), a); !errors.Is(err, procs.ErrIncomplete) {
		t.Errorf("an unreadable process of mine passed with no names: %v", err)
	}
	a.Programs = []string{"Notes"}
	if _, err := StillRunning(context.Background(), a); err != nil {
		t.Errorf("with the names known it is bounded out: %v", err)
	}
}
