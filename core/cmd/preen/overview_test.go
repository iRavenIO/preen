//go:build preentest

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/apps"
	"github.com/iRavenIO/preen/core/engine"
	"github.com/iRavenIO/preen/core/memory"
	"github.com/iRavenIO/preen/core/overview"
	"github.com/iRavenIO/preen/core/scanner"
)

// overviewWorld is a fake Mac for `preen overview`: caches, a Developer folder,
// a model, a big app that was opened long ago, the fake memory of the memory
// tests, and a startup list with a working agent, two broken agents the person
// can remove and an Apple agent that is broken but locked. Nothing here reads
// the real Mac, starts launchctl or touches a real file.
func overviewWorld(t *testing.T) (string, *engine.StartupSim) {
	t.Helper()
	home := fakeHome(t)
	sim := engine.NewStartupSim(t, home)
	installMemMac(t, false)
	put(t, filepath.Join(home, "Library/Caches/plaincache/a.bin"), 3)
	put(t, filepath.Join(home, "Library/Caches/com.example.tool/c.bin"), 1)
	put(t, filepath.Join(home, "Library/Logs/app.log"), 1)
	put(t, filepath.Join(home, "Library/Developer/Xcode/DerivedData/Proj-abc/Build/x"), 2)
	put(t, filepath.Join(home, ".cache/huggingface/hub/models--a--b/blobs/x"), 2)
	foo := sim.App("Foo", "com.foo.app")
	big := make([]byte, 50_004_000)
	if err := os.WriteFile(filepath.Join(foo, "Contents/Resources/big.bin"), big, 0o644); err != nil {
		if err := os.MkdirAll(filepath.Join(foo, "Contents/Resources"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(foo, "Contents/Resources/big.bin"), big, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(apps.SetLastOpenedForTest(func(p string) (time.Time, bool) {
		if strings.HasSuffix(p, "/Foo.app") {
			return time.Date(2015, 1, 1, 0, 0, 0, 0, time.UTC), true
		}
		return time.Now(), true
	}))
	sim.Agent("com.example.alpha", true, 812, false)
	sim.AgentRunning("com.example.gone1", "/usr/local/bin/missing1", false, 0, false)
	sim.AgentRunning("com.example.gone2", "/usr/local/bin/missing2", false, 0, false)
	sim.AgentRunning("com.apple.brokenthing", "/usr/local/bin/missing3", false, 0, false)
	// Broken and removable, with a token in its arguments and its environment.
	sim.AgentWithSecrets("com.example.zsecret", "/usr/local/bin/missing4")
	return home, sim
}

func overviewNorm(s, home string, sim *engine.StartupSim) string {
	s = startupRunsRE.ReplaceAllString(timeRE.ReplaceAllString(s, "TIME"), "X")
	return startupNorm(s, home, sim)
}

func TestOverviewText(t *testing.T) {
	home, sim := overviewWorld(t)
	before := treeOf(t, home)
	r := runCmd(t, opts{}, "overview")
	if r.code != exitOK || r.err != "" {
		t.Fatalf("code %d err %q\n%s", r.code, r.err, r.stdout)
	}
	golden(t, "overview.txt", overviewNorm(r.stdout, home, sim))
	// No argument or environment value is in the text, and none in the log.
	if strings.Contains(r.stdout+r.err, engine.SimSecret) {
		t.Error("the token is in the text")
	}
	if b, err := os.ReadFile(filepath.Join(home, "records", "operations.jsonl")); err == nil && strings.Contains(string(b), engine.SimSecret) {
		t.Error("the token is in the log")
	}
	for _, s := range []string{"Looking at the whole Mac", "Cleanup:", "Developer:", "Virtual Machines:", "AI Models:", "Applications:", "Memory:", "Startup:",
		"Ready to clean:", "Worth a look:", "Apps you may not need:", "Foo", "Leftovers of removed apps:",
		"preen startup remove --apply -- com.example.gone1", "preen startup remove --apply -- com.example.gone2",
		"preen clean all --apply", "(without --apply it is a dry run)", "Free space:"} {
		if !strings.Contains(r.stdout, s) {
			t.Errorf("the text lacks %q", s)
		}
	}
	// The locked Apple item is listed and has no command to remove it.
	if !strings.Contains(r.stdout, "com.apple.brokenthing") || strings.Contains(r.stdout, "-- com.apple.brokenthing") {
		t.Errorf("the Apple item:\n%s", r.stdout)
	}
	// The command that is printed works as printed: its "--" ends the flags. Without
	// --apply it is a dry run, which changes nothing.
	dry := runCmd(t, opts{}, "startup", "remove", "--", "com.example.gone1")
	if dry.code != exitOK || !strings.Contains(dry.stdout, "Dry run") {
		t.Errorf("the printed command does not run: code %d err %q out %q", dry.code, dry.err, dry.stdout)
	}
	// Order of the steps, as they end.
	last := -1
	for _, s := range []string{"Cleanup:", "Developer:", "Virtual Machines:", "AI Models:", "Applications:", "Memory:", "Startup:"} {
		i := strings.Index(r.stdout, s)
		if i < last {
			t.Errorf("%s is out of order", s)
		}
		last = i
	}
	// It removes nothing, changes no list and writes no line.
	if after := treeOf(t, home); !same(before, after) || len(sim.Changes()) != 0 {
		t.Errorf("the overview changed something:\nbefore %v\nafter  %v", before, after)
	}
	for _, e := range logOf(t, home) {
		if e.Startup != nil || e.Run != nil {
			t.Errorf("the overview wrote a log line: %+v", e)
		}
	}
}

func TestOverviewJSON(t *testing.T) {
	home, sim := overviewWorld(t)
	r := runCmd(t, opts{}, "overview", "--json")
	if r.code != exitOK || r.err != "" {
		t.Fatalf("code %d err %q", r.code, r.err)
	}
	if strings.Contains(r.stdout+r.err, engine.SimSecret) {
		t.Error("the token is in the JSON")
	}
	// Nothing on stdout before the one object.
	if !strings.HasPrefix(r.stdout, "{") {
		t.Fatalf("stdout starts with %q", r.stdout[:20])
	}
	var got struct {
		Session string `json:"session"`
		Steps   []struct {
			ID    string `json:"id"`
			State string `json:"state"`
		} `json:"steps"`
		Summary   overview.Summary `json:"summary"`
		FreeSpace *jsonFree        `json:"free_space"`
		Notes     []jsonNote       `json:"notes"`
	}
	dec := json.NewDecoder(strings.NewReader(r.stdout))
	if err := dec.Decode(&got); err != nil {
		t.Fatal(err)
	}
	if dec.More() {
		t.Error("more than one object on stdout")
	}
	if got.Session == "" || len(got.Steps) != 7 || got.FreeSpace == nil || got.Notes == nil {
		t.Errorf("json: %+v", got)
	}
	for _, s := range got.Steps {
		if s.State != "done" {
			t.Errorf("step %s is %s", s.ID, s.State)
		}
	}
	if got.Summary.Startup.RemovableCount != 3 || got.Summary.Storage.Ready.Items == 0 {
		t.Errorf("summary %+v", got.Summary.Startup)
	}
	golden(t, "overview.json", overviewNorm(r.stdout, home, sim))
}

func TestOverviewSkip(t *testing.T) {
	home, sim := overviewWorld(t)
	r := runCmd(t, opts{}, "overview", "--skip", "developer", "--skip", "memory")
	if r.code != exitOK || r.err != "" {
		t.Fatalf("code %d err %q", r.code, r.err)
	}
	golden(t, "overview-skip.txt", overviewNorm(r.stdout, home, sim))
	for _, re := range []string{`(?m)^Developer:\s+skipped$`, `(?m)^Memory:\s+skipped$`} {
		if !regexp.MustCompile(re).MatchString(r.stdout) {
			t.Errorf("no line %q:\n%s", re, r.stdout)
		}
	}
}

func TestOverviewUsageErrors(t *testing.T) {
	overviewWorld(t)
	for _, args := range [][]string{{"overview", "--skip", "nope"}, {"overview", "extra"}, {"overview", "--bogus"}} {
		r := runCmd(t, opts{}, args...)
		if r.code != exitUsage || r.err == "" || r.stdout != "" {
			t.Errorf("%v: code %d err %q out %q", args, r.code, r.err, r.stdout)
		}
	}
}

// Progress goes to stderr only on a terminal.
func TestOverviewProgressOnlyOnATerminal(t *testing.T) {
	overviewWorld(t)
	r := runCmd(t, opts{}, "overview")
	if r.err != "" {
		t.Errorf("stderr in a pipe: %q", r.err)
	}
	r = runCmd(t, opts{stderrTerminal: true}, "overview")
	for _, s := range []string{"Cleanup...", "Memory...", "Startup...", "Reading the installed apps..."} {
		if !strings.Contains(r.err, s) {
			t.Errorf("stderr lacks %q: %q", s, r.err)
		}
	}
	r = runCmd(t, opts{stderrTerminal: true}, "overview", "--json")
	if !strings.HasPrefix(r.stdout, "{") {
		t.Errorf("json on a terminal: %q", r.stdout[:10])
	}
}

// A step that fails or runs too long is reported, the others go on, the whole
// summary is printed and the exit code is 1.
func TestOverviewFailedAndTimedOutStepsGiveExitCodeOne(t *testing.T) {
	home, sim := overviewWorld(t)
	t.Cleanup(memory.SetKernelForTest(func() (memory.Raw, error) { return memory.Raw{}, errors.New("no figures today") }))
	r := runCmd(t, opts{}, "overview")
	if r.code != exitError || r.err != "" {
		t.Fatalf("code %d err %q", r.code, r.err)
	}
	for _, s := range []string{"could not finish: ", "Memory: could not be read:", "Ready to clean:", "preen clean all --apply"} {
		if !strings.Contains(r.stdout, s) {
			t.Errorf("no %q:\n%s", s, r.stdout)
		}
	}
	if !regexp.MustCompile(`(?m)^Startup:\s+\d+ items`).MatchString(r.stdout) {
		t.Errorf("the startup step did not go on:\n%s", r.stdout)
	}
	golden(t, "overview-failed.txt", overviewNorm(r.stdout, home, sim))
	// The same in JSON.
	rj := runCmd(t, opts{}, "overview", "--json")
	var got struct {
		Steps []struct{ ID, State, Error string } `json:"steps"`
	}
	if rj.code != exitError || json.Unmarshal([]byte(rj.stdout), &got) != nil {
		t.Fatalf("json: code %d %q", rj.code, rj.stdout)
	}
	for _, s := range got.Steps {
		if s.ID == "memory" && (s.State != "failed" || s.Error == "") {
			t.Errorf("memory step %+v", s)
		}
	}

	// A step that never ends: its limit ends it.
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	t.Cleanup(memory.SetKernelForTest(func() (memory.Raw, error) { <-release; return memory.Raw{}, nil }))
	t.Cleanup(engine.SetOverviewLimitsForTest(time.Minute, 50*time.Millisecond, time.Minute))
	r = runCmd(t, opts{}, "overview")
	if r.code != exitError || !regexp.MustCompile(`(?m)^Memory:\s+stopped at its time limit`).MatchString(r.stdout) {
		t.Errorf("timed out: code %d\n%s", r.code, r.stdout)
	}
}

// Ctrl-C ends the scan and prints nothing more.
func TestOverviewCancelPrintsNothingMore(t *testing.T) {
	overviewWorld(t)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(memory.SetKernelForTest(func() (memory.Raw, error) { cancel(); return memory.Raw{}, errors.New("cancelled") }))
	var out, errb bytes.Buffer
	a := newApp(strings.NewReader(""), &out, &errb)
	a.ctx = ctx
	a.freeSpace = func(string) (int64, int64, error) { return 1, 2, nil }
	a.isTerminal = func(io.Reader) bool { return false }
	code := a.execute([]string{"overview"})
	if code != exitError || errb.Len() != 0 {
		t.Errorf("code %d err %q", code, errb.String())
	}
	if strings.Contains(out.String(), "Ready to clean") || strings.Contains(out.String(), "Free space") {
		t.Errorf("a cancelled overview printed its summary:\n%s", out.String())
	}
}

// The cards, worded from a summary made by hand: a blocked app, a Trash group,
// groups that could not be read, a failed step, apps with and without a date,
// a heavy memory app, and startup rows of each outcome.
func TestOverviewSummaryWording(t *testing.T) {
	var out, errb bytes.Buffer
	a := newApp(strings.NewReader(""), &out, &errb)
	a.titles = func(id string) string {
		return map[string]string{"user-caches": "User caches", "trash": "Trash", "docker": "Docker"}[id]
	}
	s := overview.Summary{Rules: overview.DefaultRules()}
	s.Storage.Ready = overview.Ready{Items: 3, Size: 3_000_000, About: true, Modules: []overview.ModuleCount{{Module: "cleanup", Items: 2, Size: 1_000_000}, {Module: "developer", Items: 1, Size: 2_000_000}}}
	s.Storage.Look = overview.Look{Items: 2, Size: 9_000_000, Groups: []overview.LookGroup{
		{Group: "trash", Module: "cleanup", Risk: "review", Remove: "delete", Items: 1, Size: 1_000_000},
		{Group: "docker", Module: "virtual-machines", Risk: "never-auto", Remove: "trash", ToTrash: true, Items: 1, Size: 8_000_000},
	}}
	s.Storage.Blocked = overview.Blocked{Items: 1, Size: 500_000, By: []overview.BlockedBy{{Name: "Firefox", Items: 1, Size: 500_000}}, Background: overview.Count{Items: 2, Size: 22_000}, EmptyOwners: 4, UnknownItems: 1, UnknownSize: 100_000, OtherItems: 2, OtherSize: 5_000}
	s.Storage.NoAccess = []string{"mail-downloads"}
	s.Storage.Modules = []overview.ModuleState{{Module: "ai-models", State: scanner.StepTimedOut}}
	s.Apps = overview.Apps{State: scanner.StepDone, UnusedCount: 12, UnusedSize: 900_000_000, NoDateCount: 2, Unused: []overview.UnusedApp{
		{Name: "Big", Size: 400_000_000, LastOpened: time.Date(2025, 1, 2, 0, 0, 0, 0, time.UTC), ViaFinder: true}}}
	s.Apps.Leftovers = overview.Count{Items: 3, Size: 30_000}
	s.Memory = overview.Memory{State: scanner.StepDone, Pressure: "warning", Installed: 16e9, Used: 12e9, Cached: 2e9, SwapUsed: 1e9, Over: 1, Estimate: 4e9, Unread: 3,
		Apps: []overview.MemoryApp{{Name: "Notes", Footprint: 4e9, Heavy: true}}}
	s.Startup = overview.StartupOut{State: scanner.StepDone, BrokenCount: 3, RemovableCount: 1, NeedsAdminCount: 1, CannotCount: 1, Broken: []overview.BrokenRow{
		{Label: "com.a.gone", AppName: "A", Outcome: overview.Removable, BrokenWhy: "its program is missing", Program: "/x/y"},
		{Label: "com.b.daemon", Outcome: overview.NeedsAdmin, Command: overview.AdminCommand},
		{Label: "com.apple.x", Outcome: overview.CannotRemove, CannotWhy: "Preen leaves it alone: it belongs to macOS or an Apple app"},
	}}
	a.printOverviewSummary(s)
	a.printOverviewNext(s)
	golden(t, "overview-cards.txt", out.String())
	for _, bad := range []string{"-- com.b.daemon", "-- com.apple.x"} {
		if strings.Contains(out.String(), bad) {
			t.Errorf("a command for a row that cannot be removed here: %s", bad)
		}
	}
	for _, want := range []string{"emptying deletes for good", "to the Trash, each needs a yes", "more after you quit Firefox", "needs Full Disk Access",
		"22.0 kB more is in use by background services of macOS and is left alone", "4 other running apps or services hold only items of 0 B",
		"1 group could not be read because Preen has no Full Disk Access",
		"ai-models: timed-out", "heavy", "about 3.7 GiB"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("the cards lack %q", want)
		}
	}
}

// A label with a control character is never put in a command that a person
// would paste: the command is then the list.
func TestStartupRemoveCommandWithAControlCharacter(t *testing.T) {
	if got := startupRemoveCommand("com.example.gone1"); got != "preen startup remove --apply -- com.example.gone1" {
		t.Errorf("plain label: %q", got)
	}
	for _, label := range []string{"com.evil\x1b[2Jx", "a\nb", "a\x00b"} {
		if got := startupRemoveCommand(label); got != "preen startup" {
			t.Errorf("%q: %q", label, got)
		}
	}
}

func TestOverviewPrintsPartAccessGroups(t *testing.T) {
	var out, errb bytes.Buffer
	a := newApp(strings.NewReader(""), &out, &errb)
	a.titles = func(id string) string { return map[string]string{"user-caches": "User caches", "trash": "Trash"}[id] }
	s := overview.Summary{Rules: overview.DefaultRules()}
	s.Storage.Look = overview.Look{Items: 1, Size: 1000}
	s.Storage.PartAccess = []string{"user-caches"}
	a.printOverviewSummary(s)
	got := out.String()
	if !strings.Contains(got, "  User caches [user-caches]  some folders could not be read (needs Full Disk Access)\n") ||
		!strings.Contains(got, "  Some folders could not be read because Preen has no Full Disk Access. To let it read them:\n") {
		t.Errorf("part access lines missing:\n%s", got)
	}
	out.Reset()
	s.Storage.NoAccess = []string{"trash"}
	a.printOverviewSummary(s)
	if got := out.String(); !strings.Contains(got, "  1 group could not be read because Preen has no Full Disk Access.") {
		t.Errorf("sentence for both lists missing:\n%s", got)
	}
}

func TestOverviewCountsOnlyUnreadableGroups(t *testing.T) {
	var out, errb bytes.Buffer
	a := newApp(strings.NewReader(""), &out, &errb)
	a.titles = func(id string) string { return map[string]string{"user-caches": "User caches", "trash": "Trash"}[id] }
	s := overview.Summary{Rules: overview.DefaultRules()}
	s.Storage.Look = overview.Look{Items: 1, Size: 1000}
	s.Storage.NoAccess = []string{"trash"}
	s.Storage.PartAccess = []string{"user-caches"}
	a.printOverviewSummary(s)
	got := out.String()
	if !strings.Contains(got, "1 group could not be read because Preen has no Full Disk Access") ||
		!strings.Contains(got, "  User caches [user-caches]  some folders could not be read (needs Full Disk Access)\n") {
		t.Errorf("lines missing:\n%s", got)
	}
}
