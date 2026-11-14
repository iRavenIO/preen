//go:build preentest

package main

import (
	"context"
	"io/fs"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"gitlab.com/koushamad/preen/core/memory"
	"gitlab.com/koushamad/preen/core/paths"
	"gitlab.com/koushamad/preen/core/records"
)

// memMac is a machine of recorded figures and a fixed process list. Nothing
// here reads the real process list or asks a real process to quit.
type memMac struct {
	mu    sync.Mutex
	live  map[int]memory.Process
	asks  []string
	purge int
	reads uint64
}

func memProc(pid int, exe string, mb uint64) memory.Process {
	return memory.Process{PID: pid, Start: time.Unix(int64(1000+pid), 0), UID: 501, Exe: exe, Footprint: mb << 20}
}

const (
	appNotes = "/Applications/Notes.app"
	appStay  = "/Applications/Stay.app"
)

func installMemMac(t *testing.T, root bool) *memMac {
	t.Helper()
	m := &memMac{live: map[int]memory.Process{}}
	procs := []memory.Process{
		memProc(100, appNotes+"/Contents/MacOS/Notes", 300),
		memProc(101, appNotes+"/Contents/Frameworks/H.app/Contents/MacOS/H", 100),
		memProc(150, appStay+"/Contents/MacOS/Stay", 200),
		memProc(120, "/System/Library/CoreServices/Finder.app/Contents/MacOS/Finder", 50),
		memProc(130, "/Applications/Twin.app/Contents/MacOS/Twin", 40),
		memProc(131, "/Users/x/Applications/Twin.app/Contents/MacOS/Twin", 30),
		memProc(140, "/usr/bin/lone", 10),
		memProc(160, "/Applications/Terminal.app/Contents/MacOS/Terminal", 20),
		memProc(180, "/usr/local/bin/preen-engine", 20),
	}
	for _, p := range procs {
		m.live[p.PID] = p
	}
	t.Cleanup(memory.SetKernelForTest(func() (memory.Raw, error) {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.reads++
		return memory.Raw{PageSize: 16384, Installed: 16 << 30, Internal: 400000, Purgeable: 50000, Wired: 150000,
			Compressor: 100000, External: 200000, Free: 20000 + m.reads*1000, SwapUsed: 1 << 30, SwapTotal: 2 << 30, Level: 1}, nil
	}))
	t.Cleanup(memory.SetProcessesForTest(func() ([]memory.Process, int, error) { return procs, 3, nil }))
	t.Cleanup(memory.SetBundleIDForTest(func(path string) string {
		return map[string]string{
			appNotes: "org.example.notes", appStay: "org.example.stay",
			"/System/Library/CoreServices/Finder.app": "com.apple.finder",
			"/Applications/Twin.app":                  "org.example.twin1",
			"/Users/x/Applications/Twin.app":          "org.example.twin2",
			"/Applications/Terminal.app":              "org.example.terminal",
		}[path]
	}))
	t.Cleanup(memory.SetAppKindForTest(func(pid int) (bool, bool) { return pid != 180 && pid != 140, pid != 180 && pid != 140 }))
	t.Cleanup(memory.SetSelfForTest(180, 160, "/usr/local/bin/preen-engine"))
	if root {
		t.Cleanup(memory.SetUserForTest(0, 0))
	}
	t.Cleanup(memory.SetInspectForTest(func(pid int) (memory.Process, bool, error) {
		m.mu.Lock()
		defer m.mu.Unlock()
		p, ok := m.live[pid]
		return p, ok, nil
	}))
	t.Cleanup(memory.SetRequestQuitForTest(func(tg memory.QuitTarget, force bool) (bool, error) {
		m.mu.Lock()
		defer m.mu.Unlock()
		verb := "quit "
		if force {
			verb = "force "
		}
		m.asks = append(m.asks, verb+tg.BundlePath)
		// Notes ends at once; Stay ends only when forced.
		if tg.BundlePath != appStay || force {
			delete(m.live, tg.PID)
		}
		return true, nil
	}))
	t.Cleanup(memory.SetQuitWaitsForTest(40*time.Millisecond, 20*time.Millisecond, 2*time.Millisecond))
	t.Cleanup(memory.SetFreePauseForTest(time.Millisecond))
	t.Cleanup(memory.SetFileMetaForTest(func(p string) (fs.FileMode, uint32, error) {
		switch p {
		case "/usr/sbin/purge":
			return 0o755, 0, nil
		case "/usr/sbin", "/usr", "/":
			return fs.ModeDir | 0o755, 0, nil
		}
		return 0, 0, fs.ErrNotExist
	}))
	t.Cleanup(memory.SetPurgeForTest(func(context.Context) (int, string, error) {
		m.mu.Lock()
		m.purge++
		m.mu.Unlock()
		return 0, "", nil
	}))
	return m
}

func (m *memMac) asked() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.asks...)
}

func TestMemoryPrintsFiguresAndTheTopConsumers(t *testing.T) {
	home := fakeHome(t)
	installMemMac(t, false)
	r := runCmd(t, opts{}, "memory")
	if r.code != 0 {
		t.Fatalf("exit %d: %s", r.code, r.err)
	}
	golden(t, "memory.txt", normalise(r.stdout, home))
	r = runCmd(t, opts{}, "memory", "--top", "2")
	if r.code != 0 || !strings.Contains(r.stdout, "Biggest consumers (2 of 8)") || strings.Contains(r.stdout, "Finder") {
		t.Errorf("--top 2: exit %d\n%s", r.code, r.stdout)
	}
	r = runCmd(t, opts{}, "memory", "--all")
	if r.code != 0 || !strings.Contains(r.stdout, "Biggest consumers (8 of 8)") || !strings.Contains(r.stdout, "lone") {
		t.Errorf("--all: exit %d\n%s", r.code, r.stdout)
	}
}

func TestMemoryJSON(t *testing.T) {
	home := fakeHome(t)
	m := installMemMac(t, false)
	r := runCmd(t, opts{}, "memory", "--json", "--top", "3")
	if r.code != 0 {
		t.Fatalf("exit %d: %s", r.code, r.err)
	}
	golden(t, "memory.json", normalise(r.stdout, home))
	if a := m.asked(); len(a) != 0 {
		t.Errorf("reading asked %v", a)
	}
}

func TestMemoryUsageErrors(t *testing.T) {
	fakeHome(t)
	installMemMac(t, false)
	for name, args := range map[string][]string{
		"top zero":         {"memory", "--top", "0"},
		"top and all":      {"memory", "--top", "2", "--all"},
		"stray argument":   {"memory", "extra"},
		"quit no name":     {"memory", "quit"},
		"quit two names":   {"memory", "quit", "a", "b"},
		"free an argument": {"memory", "free", "x"},
	} {
		r := runCmd(t, opts{}, args...)
		if r.code != 2 || r.stdout != "" || r.err == "" {
			t.Errorf("%s: exit %d, stdout %q, stderr %q", name, r.code, r.stdout, r.err)
		}
	}
}

func TestMemoryQuitMatchesNameAndBundleIDExactly(t *testing.T) {
	fakeHome(t)
	for _, arg := range []string{"Notes", "notes", "NOTES", "org.example.notes", "Org.Example.Notes"} {
		m := installMemMac(t, false)
		r := runCmd(t, opts{}, "memory", "quit", "--yes", arg)
		if r.code != 0 || !strings.Contains(r.stdout, "Notes (org.example.notes) ended after the request to quit") ||
			!strings.Contains(r.stdout, "Memory before -> after") || !strings.Contains(r.stdout, "Free") {
			t.Errorf("%s: exit %d\n%s\n%s", arg, r.code, r.stdout, r.err)
		}
		if a := m.asked(); len(a) != 1 || a[0] != "quit "+appNotes {
			t.Errorf("%s: requests = %v", arg, a)
		}
	}
	// Part of a name selects nothing.
	m := installMemMac(t, false)
	for _, arg := range []string{"Note", "org.example", "100", "pid:100", "Notes.app", "*"} {
		r := runCmd(t, opts{}, "memory", "quit", "--yes", arg)
		if r.code != 2 || !strings.Contains(r.err, "no app is named") {
			t.Errorf("%s: exit %d: %s", arg, r.code, r.err)
		}
	}
	if a := m.asked(); len(a) != 0 {
		t.Errorf("a partial name asked %v", a)
	}
}

func TestMemoryQuitMoreThanOneFitSelectsNothing(t *testing.T) {
	fakeHome(t)
	m := installMemMac(t, false)
	r := runCmd(t, opts{}, "memory", "quit", "--yes", "twin")
	if r.code != 2 || r.stdout != "" || !strings.Contains(r.err, "fits 2 apps, so nothing is selected") ||
		!strings.Contains(r.err, "org.example.twin1") || !strings.Contains(r.err, "org.example.twin2") {
		t.Errorf("exit %d: %s", r.code, r.err)
	}
	if a := m.asked(); len(a) != 0 {
		t.Errorf("an ambiguous name asked %v", a)
	}
	// The bundle id picks one.
	r = runCmd(t, opts{}, "memory", "quit", "--yes", "org.example.twin2")
	if r.code != 0 || len(m.asked()) != 1 || m.asked()[0] != "quit /Users/x/Applications/Twin.app" {
		t.Errorf("exit %d: %s %v", r.code, r.err, m.asked())
	}
}

func TestMemoryQuitRowsThatCannotBeQuit(t *testing.T) {
	fakeHome(t)
	m := installMemMac(t, false)
	for arg, why := range map[string]string{
		"Finder": "system app", "com.apple.finder": "system app", "Terminal": "part of Preen or what runs it",
		"lone": "not an app", "preen-engine": "part of Preen or what runs it",
	} {
		r := runCmd(t, opts{}, "memory", "quit", "--yes", arg)
		if r.code != 2 || !strings.Contains(r.err, "cannot be quit from Preen: "+why) {
			t.Errorf("%s: exit %d: %s", arg, r.code, r.err)
		}
	}
	if a := m.asked(); len(a) != 0 {
		t.Errorf("asked %v", a)
	}
}

func TestMemoryQuitNeedsAYes(t *testing.T) {
	home := fakeHome(t)
	m := installMemMac(t, false)
	// No terminal, no --yes: nothing is asked, and no engine work is done.
	r := runCmd(t, opts{stdin: "y\n"}, "memory", "quit", "Notes")
	if r.code != 2 || !strings.Contains(r.err, "stdin is not a terminal") || len(m.asked()) != 0 {
		t.Errorf("no terminal: exit %d: %s %v", r.code, r.err, m.asked())
	}
	// A terminal and a no.
	for _, in := range []string{"n\n", "\n", "", "yes please\n", "ok\n"} {
		r = runCmd(t, opts{terminal: true, stdin: in}, "memory", "quit", "Notes")
		if r.code == 0 || !strings.Contains(r.err, "Ask Notes (org.example.notes) to quit?") || len(m.asked()) != 0 {
			t.Errorf("answer %q: exit %d: %s %v", in, r.code, r.err, m.asked())
		}
	}
	// A terminal and a yes.
	r = runCmd(t, opts{terminal: true, stdin: "Y\n"}, "memory", "quit", "Notes")
	if r.code != 0 || len(m.asked()) != 1 {
		t.Errorf("yes: exit %d: %s %v", r.code, r.err, m.asked())
	}
	// Both outcomes are in the log: asked and the result, and nothing for the refusals above.
	en := logOf(t, home)
	if len(en) != 2 || en[0].Quit.State != records.QuitAsked || en[1].Quit.State != records.QuitDone {
		t.Errorf("log = %+v", en)
	}
}

func logOf(t *testing.T, home string) []records.Entry {
	t.Helper()
	st, err := records.Open(home + "/Library/Application Support/preen")
	if err != nil {
		t.Fatal(err)
	}
	var out []records.Entry
	if err := st.ReadEntries(func(e records.Entry) error { out = append(out, e); return nil }); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestMemoryQuitStillRunningAndGone(t *testing.T) {
	fakeHome(t)
	m := installMemMac(t, false)
	r := runCmd(t, opts{}, "memory", "quit", "--yes", "Stay")
	if r.code != exitFailed || !strings.Contains(r.stdout, "Stay (org.example.stay) is still running after the request to quit") ||
		!strings.Contains(r.err, "--force") {
		t.Errorf("still running: exit %d\n%s\n%s", r.code, r.stdout, r.err)
	}
	if a := m.asked(); len(a) != 1 {
		t.Errorf("requests = %v", a)
	}
	// An app that ended before the request is not an error.
	m2 := installMemMac(t, false)
	// The list shows it, the look at it just before the request does not.
	restore := memory.SetInspectForTest(func(pid int) (memory.Process, bool, error) {
		m2.mu.Lock()
		defer m2.mu.Unlock()
		p, ok := m2.live[pid]
		if pid == 100 {
			return memory.Process{}, false, nil
		}
		return p, ok, nil
	})
	defer restore()
	r = runCmd(t, opts{}, "memory", "quit", "--yes", "Notes")
	if r.code != 0 || !strings.Contains(r.stdout, "was no longer running; nothing was asked") || len(m2.asked()) != 0 {
		t.Errorf("gone: exit %d\n%s\n%s %v", r.code, r.stdout, r.err, m2.asked())
	}
}

func TestMemoryForceNeedsItsOwnYesAtATerminal(t *testing.T) {
	fakeHome(t)
	m := installMemMac(t, false)
	// --yes does not stand for it, and without a terminal nothing is asked
	// of the app at all, not even the normal quit.
	r := runCmd(t, opts{stdin: "yes\n"}, "memory", "quit", "--yes", "--force", "Stay")
	if r.code != 2 || !strings.Contains(r.err, "--yes does not stand for it") || len(m.asked()) != 0 {
		t.Errorf("no terminal: exit %d: %s %v", r.code, r.err, m.asked())
	}
	// With a terminal and --yes the normal quit goes ahead; the force still
	// asks, and "y" is not enough.
	r = runCmd(t, opts{terminal: true, stdin: "y\n"}, "memory", "quit", "--yes", "--force", "Stay")
	if r.code != exitFailed || !strings.Contains(r.err, "Unsaved work in it is lost") || !strings.Contains(r.err, "Type yes to force it") ||
		!strings.Contains(r.stdout, "The app was left running.") {
		t.Errorf("y: exit %d\n%s\n%s", r.code, r.stdout, r.err)
	}
	if a := m.asked(); len(a) != 1 || a[0] != "quit "+appStay {
		t.Errorf("requests = %v", a)
	}
	// Nothing to read at all is a no.
	r = runCmd(t, opts{terminal: true, stdin: ""}, "memory", "quit", "--yes", "--force", "Stay")
	if r.code != exitFailed || len(m.asked()) != 2 {
		t.Errorf("empty: exit %d, requests %v", r.code, m.asked())
	}
	// A typed yes forces it, on a fresh look at the same app.
	r = runCmd(t, opts{terminal: true, stdin: "yes\n"}, "memory", "quit", "--yes", "--force", "Stay")
	if r.code != 0 || !strings.Contains(r.stdout, "Stay (org.example.stay) ended after the request to force quit") {
		t.Errorf("yes: exit %d\n%s\n%s", r.code, r.stdout, r.err)
	}
	if a := m.asked(); len(a) != 4 || a[3] != "force "+appStay {
		t.Errorf("requests = %v", a)
	}
}

func TestMemoryForceWithBothQuestions(t *testing.T) {
	fakeHome(t)
	m := installMemMac(t, false)
	r := runCmd(t, opts{terminal: true, stdin: "y\nyes\n"}, "memory", "quit", "--force", "Stay")
	if r.code != 0 || !strings.Contains(r.err, "Ask Stay (org.example.stay) to quit?") || !strings.Contains(r.err, "Type yes to force it") {
		t.Errorf("exit %d\n%s\n%s", r.code, r.stdout, r.err)
	}
	if a := m.asked(); len(a) != 2 || a[0] != "quit "+appStay || a[1] != "force "+appStay {
		t.Errorf("requests = %v", a)
	}
	// An app that ends by itself leaves nothing to force: no second question.
	m2 := installMemMac(t, false)
	r = runCmd(t, opts{terminal: true, stdin: "y\n"}, "memory", "quit", "--force", "Notes")
	if r.code != 0 || strings.Contains(r.err, "Type yes") || len(m2.asked()) != 1 {
		t.Errorf("ended: exit %d\n%s\n%s", r.code, r.stdout, r.err)
	}
}

func TestMemoryFreeNeedsRootAndTriesNothingWithout(t *testing.T) {
	home := fakeHome(t)
	m := installMemMac(t, false)
	r := runCmd(t, opts{}, "memory", "free")
	if r.code != 2 || r.stdout != "" || !strings.Contains(r.err, "sudo preen memory free") || m.purge != 0 {
		t.Errorf("exit %d: %s %q purge %d", r.code, r.err, r.stdout, m.purge)
	}
	if en := logOf(t, home); len(en) != 0 {
		t.Errorf("the refusal wrote lines: %+v", en)
	}
}

func TestMemoryFreeAsRootPrintsBeforeAndAfter(t *testing.T) {
	home := fakeHome(t)
	m := installMemMac(t, true)
	r := runCmd(t, opts{root: true}, "memory", "free")
	if r.code != 0 {
		t.Fatalf("exit %d: %s", r.code, r.err)
	}
	if !strings.Contains(r.stdout, "Recorded in "+home) {
		t.Errorf("the log path is not said: %s", r.stdout)
	}
	if m.purge != 1 {
		t.Errorf("purge ran %d times", m.purge)
	}
	// The log line has the figures, and `preen log` prints them.
	r = runCmd(t, opts{root: true}, "log")
	if r.code != 0 || !strings.Contains(r.stdout, "emptied the file cache, free memory ") || !strings.Contains(r.stdout, " -> ") ||
		!strings.Contains(r.stdout, "cached files") {
		t.Errorf("log: exit %d\n%s", r.code, r.stdout)
	}
}

// The command line checks root, but the engine does too: a command line that
// believes it is root, on an engine that is not, runs nothing.
func TestMemoryFreeRefusedByTheEngineIsAFailure(t *testing.T) {
	fakeHome(t)
	m := installMemMac(t, false)
	r := runCmd(t, opts{root: true}, "memory", "free")
	if r.code != exitFailed || !strings.Contains(r.stdout, "not emptied (needs-root)") || m.purge != 0 {
		t.Errorf("exit %d\n%s\n%s purge %d", r.code, r.stdout, r.err, m.purge)
	}
}

func TestMemoryUnreadCountSaysNothingAboutWhoseTheyAre(t *testing.T) {
	fakeHome(t)
	installMemMac(t, false)
	r := runCmd(t, opts{}, "memory")
	if !strings.Contains(r.stdout, "3 processes could not be read, so they are not listed.") || strings.Contains(r.stdout, "other users") {
		t.Errorf("stdout:\n%s", r.stdout)
	}
}

// An app whose name is another row's bundle id, and a name that fits a row
// that cannot be quit: both fit more than one row, so nothing is selected.
func TestMemoryQuitCountsEveryRowThatFits(t *testing.T) {
	fakeHome(t)
	m := installMemMac(t, false)
	procs := []memory.Process{
		memProc(150, appStay+"/Contents/MacOS/Stay", 200),
		memProc(132, "/Applications/org.example.stay.app/Contents/MacOS/x", 5),
		memProc(120, "/System/Library/CoreServices/Finder.app/Contents/MacOS/Finder", 50),
		memProc(133, "/Applications/com.apple.finder.app/Contents/MacOS/y", 5),
		memProc(160, "/Applications/Terminal.app/Contents/MacOS/Terminal", 20),
		memProc(180, "/usr/local/bin/preen-engine", 20),
	}
	t.Cleanup(memory.SetProcessesForTest(func() ([]memory.Process, int, error) { return procs, 0, nil }))
	t.Cleanup(memory.SetBundleIDForTest(func(path string) string {
		return map[string]string{
			appStay: "org.example.stay", "/Applications/org.example.stay.app": "org.example.odd",
			"/System/Library/CoreServices/Finder.app": "com.apple.finder", "/Applications/com.apple.finder.app": "org.example.odd2",
			"/Applications/Terminal.app": "org.example.terminal",
		}[path]
	}))
	for _, tt := range []struct{ arg, listed, marked string }{
		{"org.example.stay", "org.example.odd", ""},
		{"com.apple.finder", "org.example.odd2", "(cannot be quit: system app)"},
	} {
		r := runCmd(t, opts{}, "memory", "quit", "--yes", tt.arg)
		if r.code != 2 || r.stdout != "" || !strings.Contains(r.err, "fits 2 apps, so nothing is selected") ||
			!strings.Contains(r.err, tt.listed) || !strings.Contains(r.err, tt.marked) {
			t.Errorf("%s: exit %d: %s", tt.arg, r.code, r.err)
		}
	}
	if a := m.asked(); len(a) != 0 {
		t.Errorf("an ambiguous name asked %v", a)
	}
}

// relaunchSecondLook makes the second look at the process list, the one
// before a force, show the app as another process, or as gone.
func relaunchSecondLook(t *testing.T, second []memory.Process) {
	t.Helper()
	first := []memory.Process{
		memProc(150, appStay+"/Contents/MacOS/Stay", 200),
		memProc(160, "/Applications/Terminal.app/Contents/MacOS/Terminal", 20),
		memProc(180, "/usr/local/bin/preen-engine", 20),
	}
	tail := first[1:]
	second = append(append([]memory.Process{}, second...), tail...)
	calls := 0
	t.Cleanup(memory.SetProcessesForTest(func() ([]memory.Process, int, error) {
		calls++
		if calls == 1 {
			return first, 0, nil
		}
		return second, 0, nil
	}))
}

func TestMemoryForceNeedsTheSameProcessAfterTheSecondLook(t *testing.T) {
	stayExe := appStay + "/Contents/MacOS/Stay"
	same := memProc(150, stayExe, 200)
	for name, tt := range map[string]struct {
		second   []memory.Process
		code     int
		instance bool
	}{
		"new pid":        {[]memory.Process{memProc(151, stayExe, 200)}, exitFailed, true},
		"same pid again": {[]memory.Process{{PID: 150, Start: same.Start.Add(time.Hour), UID: 501, Exe: stayExe, Footprint: 200 << 20}}, exitFailed, true},
		"gone":           {nil, 0, false},
	} {
		fakeHome(t)
		m := installMemMac(t, false)
		relaunchSecondLook(t, tt.second)
		r := runCmd(t, opts{terminal: true, stdin: "yes\n"}, "memory", "quit", "--yes", "--force", "Stay")
		if r.code != tt.code || !strings.Contains(r.stdout, "is no longer the process that was asked to quit; nothing was forced.") ||
			strings.Contains(r.stdout, "no longer running") || strings.Contains(r.stdout, "refused") ||
			strings.Contains(r.stdout, "A new instance of it is running now.") != tt.instance {
			t.Errorf("%s: exit %d\n%s\n%s", name, r.code, r.stdout, r.err)
		}
		// Only the normal quit was asked: nothing was forced, by key or any
		// other way.
		if a := m.asked(); len(a) != 1 || a[0] != "quit "+appStay {
			t.Errorf("%s: requests = %v", name, a)
		}
	}
}

// Under sudo the engine's home is root's, so the lines are in root's log.
// The person's log does not show them, and the command says where they are.
func TestMemoryFreeAsRootSaysWhereTheLogIs(t *testing.T) {
	person := fakeHome(t)
	root := fakeHome(t) // the engine of the root run sees this home
	m := installMemMac(t, true)
	r := runCmd(t, opts{root: true}, "memory", "free")
	if r.code != 0 {
		t.Fatalf("exit %d: %s", r.code, r.err)
	}
	logPath := filepath.Join(root, "Library/Application Support/preen/operations.jsonl")
	if !strings.Contains(r.stdout, "Recorded in "+logPath+".") || !strings.Contains(r.stdout, "administrator's log, not yours") {
		t.Errorf("stdout:\n%s", r.stdout)
	}
	golden(t, "memory-free.txt", normalise(r.stdout, root))
	if m.purge != 1 {
		t.Errorf("purge ran %d times", m.purge)
	}
	// The person's own run of preen log sees none of it, and nothing was
	// written into the person's home.
	defer paths.SetRootForTest(person)()
	r = runCmd(t, opts{}, "log")
	if r.code != 0 || strings.Contains(r.stdout, "free") {
		t.Errorf("the person's log shows the free: exit %d\n%s", r.code, r.stdout)
	}
	if exists(filepath.Join(person, "Library/Application Support/preen/operations.jsonl")) && len(logOf(t, person)) != 0 {
		t.Error("the free was written into the person's log")
	}
	if len(logOf(t, root)) != 2 {
		t.Errorf("root's log = %+v", logOf(t, root))
	}
}

func TestMemoryQuitSaysWhenOnlyAHelperRuns(t *testing.T) {
	fakeHome(t)
	m := installMemMac(t, false)
	helper := memProc(300, "/Applications/Widgety.app/Contents/PlugIns/W.appex/Contents/MacOS/W", 10)
	t.Cleanup(memory.SetProcessesForTest(func() ([]memory.Process, int, error) { return []memory.Process{helper}, 0, nil }))
	t.Cleanup(memory.SetBundleIDForTest(func(string) string { return "org.example.widgety" }))
	r := runCmd(t, opts{}, "memory", "quit", "--yes", "Widgety")
	if r.code != 2 || !strings.Contains(r.err, "cannot be quit from Preen: the app itself is not running; only a helper of it is") {
		t.Errorf("exit %d: %s", r.code, r.err)
	}
	if a := m.asked(); len(a) != 0 {
		t.Errorf("asked %v", a)
	}
}
