//go:build preentest

package serve

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"gitlab.com/koushamad/preen/core/engine"
)

// goldenUID is the user id the fake Mac runs as, which the normaliser writes
// as $UID in the domains of launchd.
var goldenUID string

// startupMac sets up a fake Mac with three agents of the person (r2 alpha,
// loaded; r3 beta, switched off; r4 gamma, loaded), an agent of Apple's (r1)
// and a daemon with a token in its arguments (r5). The module is announced,
// as a test may. Nothing here starts launchctl, reads a real launch folder or
// moves a real file.
func startupMac(t *testing.T, sim **engine.StartupSim) func(home string) {
	return func(home string) {
		t.Cleanup(engine.SetStartupVisibleForTest(true))
		s := engine.NewStartupSim(t, home)
		goldenSystemRoot = s.Sys
		goldenUID = strconv.Itoa(os.Getuid())
		t.Cleanup(func() { goldenSystemRoot, goldenUID = "", "" })
		s.Agent("com.example.alpha", true, 812, false)
		s.Agent("com.example.beta", false, 0, true)
		s.Agent("com.example.gamma", true, 900, false)
		s.Agent("com.apple.thing", true, 901, false)
		s.Daemon("com.example.daemon")
		*sim = s
	}
}

func startupLog(t *testing.T, home string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(home, "records", "operations.jsonl"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return string(b)
}

// noSecret checks that the token of the daemon's arguments is nowhere in what
// a stream or the log holds.
func noSecret(t *testing.T, what, text string) {
	t.Helper()
	if strings.Contains(text, engine.SimSecret) {
		t.Errorf("the token is in %s", what)
	}
}

func goldenText(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name+".out.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// Point 2: the list, with the rows of each kind, the notes, and nothing of the
// daemon's arguments. Reading changes nothing.
func TestGoldenStartupList(t *testing.T) {
	var sim *engine.StartupSim
	runGolden(t, "startup/list", startupMac(t, &sim))
	if got := sim.Changes(); len(got) != 0 {
		t.Errorf("reading the list changed launchd: %v", got)
	}
	noSecret(t, "the list", goldenText(t, "startup/list"))
}

func TestGoldenStartupDisable(t *testing.T) {
	var sim *engine.StartupSim
	home := runGolden(t, "startup/disable", startupMac(t, &sim))
	u := os.Getuid()
	want := []string{"disable gui/" + itoa(u) + "/com.example.alpha", "bootout gui/" + itoa(u) + "/com.example.alpha"}
	if got := sim.Changes(); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("forms = %v, want %v", got, want)
	}
	log := startupLog(t, home)
	if n := strings.Count(log, `"kind":"startup"`); n != 2 || strings.Count(log, `"state":"asked"`) != 1 || strings.Count(log, `"state":"done"`) != 1 {
		t.Errorf("the log:\n%s", log)
	}
	noSecret(t, "the log", log)
	noSecret(t, "the stream", goldenText(t, "startup/disable"))
}

func TestGoldenStartupEnable(t *testing.T) {
	var sim *engine.StartupSim
	home := runGolden(t, "startup/enable", startupMac(t, &sim))
	u := os.Getuid()
	want := []string{"enable gui/" + itoa(u) + "/com.example.beta",
		"bootstrap gui/" + itoa(u) + " " + filepath.Join(sim.AgentDir(), "com.example.beta.plist")}
	if got := sim.Changes(); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("forms = %v, want %v", got, want)
	}
	if log := startupLog(t, home); strings.Count(log, `"kind":"startup"`) != 2 {
		t.Errorf("the log:\n%s", log)
	}
}

func TestGoldenStartupRemove(t *testing.T) {
	var sim *engine.StartupSim
	home := runGolden(t, "startup/remove", startupMac(t, &sim))
	if exists(filepath.Join(sim.AgentDir(), "com.example.gamma.plist")) {
		t.Error("the plist is still in its place")
	}
	if !exists(filepath.Join(home, ".Trash", "com.example.gamma.plist")) {
		t.Error("the plist is not in the Trash")
	}
	if !exists(filepath.Join(sim.AgentDir(), "com.example.alpha.plist")) {
		t.Error("another plist was moved")
	}
	u := os.Getuid()
	if got := sim.Changes(); len(got) != 1 || got[0] != "bootout gui/"+itoa(u)+"/com.example.gamma" {
		t.Errorf("forms = %v", got)
	}
	if log := startupLog(t, home); !strings.Contains(log, `"action":"remove"`) || !strings.Contains(log, `"trashed_to"`) {
		t.Errorf("the log:\n%s", log)
	}
}

// Every action as a dry run: every check, nothing run, nothing moved, no line.
func TestGoldenStartupDryRunChangesNothing(t *testing.T) {
	var sim *engine.StartupSim
	home := runGolden(t, "startup/dryrun", startupMac(t, &sim))
	if got := sim.Changes(); len(got) != 0 {
		t.Errorf("a dry run changed launchd: %v", got)
	}
	for _, n := range []string{"alpha", "beta", "gamma"} {
		if !exists(filepath.Join(sim.AgentDir(), "com.example."+n+".plist")) {
			t.Errorf("a dry run moved %s", n)
		}
	}
	if log := startupLog(t, home); strings.Contains(log, `"kind":"startup"`) {
		t.Errorf("a dry run wrote lines:\n%s", log)
	}
}

// A lock, and an action the row does not offer, are answers that run nothing.
func TestGoldenStartupRefusedByALock(t *testing.T) {
	var sim *engine.StartupSim
	home := runGolden(t, "startup/locked", startupMac(t, &sim))
	if got := sim.Changes(); len(got) != 0 {
		t.Errorf("a refusal ran something: %v", got)
	}
	if !exists(filepath.Join(sim.AgentDir(), "com.apple.thing.plist")) {
		t.Error("a locked plist was moved")
	}
	// A refusal that is not a dry run is written, as its own line, and no
	// line "asked" comes before it.
	log := startupLog(t, home)
	if strings.Count(log, `"state":"refused"`) != 2 || strings.Contains(log, `"state":"asked"`) || strings.Contains(log, `"state":"done"`) {
		t.Errorf("the log:\n%s", log)
	}
}

func TestGoldenStartupSecondActionIsChanged(t *testing.T) {
	var sim *engine.StartupSim
	runGolden(t, "startup/changed", startupMac(t, &sim))
	if got := sim.Changes(); len(got) != 2 {
		t.Errorf("forms = %v", got)
	}
}

func TestGoldenStartupErrors(t *testing.T) {
	var sim *engine.StartupSim
	home := runGolden(t, "startup/errors", startupMac(t, &sim))
	if got := sim.Changes(); len(got) != 0 {
		t.Errorf("a malformed request ran something: %v", got)
	}
	if log := startupLog(t, home); strings.Contains(log, `"kind":"startup"`) {
		t.Errorf("a malformed request wrote lines:\n%s", log)
	}
}

func TestGoldenStartupBeforeHello(t *testing.T) {
	var sim *engine.StartupSim
	runGolden(t, "startup/nohello", startupMac(t, &sim))
	if got := sim.Changes(); len(got) != 0 {
		t.Errorf("a request before hello ran something: %v", got)
	}
}

func itoa(n int) string { return strconv.Itoa(n) }
