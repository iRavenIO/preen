//go:build preentest

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"gitlab.com/koushamad/preen/core/engine"
	"gitlab.com/koushamad/preen/core/records"
	"gitlab.com/koushamad/preen/core/startup"
)

// startupWorld is a fake Mac with launch agents of the person (alpha, loaded;
// beta, switched off; gamma, loaded), an agent of Apple's, one agent each of
// two installed apps (Foo has one, Dup has two) and a daemon with a token in
// its arguments. Nothing here starts launchctl or reads a real launch folder.
func startupWorld(t *testing.T) (string, *engine.StartupSim) {
	t.Helper()
	home := fakeHome(t)
	sim := engine.NewStartupSim(t, home)
	sim.Agent("com.example.alpha", true, 812, false)
	sim.Agent("com.example.beta", false, 0, true)
	sim.Agent("com.example.gamma", true, 900, false)
	sim.Agent("com.apple.thing", true, 901, false)
	foo := sim.App("Foo", "com.foo.app")
	sim.AgentRunning("com.foo.helper", filepath.Join(foo, "Contents/MacOS/Foo"), true, 700, false)
	dup := sim.App("Dup", "com.dup.app")
	sim.AgentRunning("com.dup.one", filepath.Join(dup, "Contents/MacOS/Dup"), false, 0, false)
	sim.AgentRunning("com.dup.two", filepath.Join(dup, "Contents/MacOS/Dup"), false, 0, false)
	sim.Daemon("com.example.daemon")
	return home, sim
}

// startupNorm writes what varies between runs as a placeholder.
func startupNorm(s, home string, sim *engine.StartupSim) string {
	s = strings.ReplaceAll(s, sim.Sys, "$SYS")
	s = strings.ReplaceAll(s, "gui/"+sim.UID(), "gui/UID")
	return normalise(s, home)
}

var startupRunsRE = regexp.MustCompile(`[0-9a-f]{16}`)

func changesOf(sim *engine.StartupSim) string { return strings.Join(sim.Changes(), " | ") }

// Point 3: the three sections with each row's name, app, program, state and
// who can change it, the lock with its sentence, the notes. Nothing of the
// daemon's arguments.
func TestStartupListGolden(t *testing.T) {
	home, sim := startupWorld(t)
	before := treeOf(t, home)
	r := runCmd(t, opts{}, "startup")
	if r.code != exitOK {
		t.Fatalf("code %d err %q", r.code, r.err)
	}
	golden(t, "startup.txt", startupNorm(r.stdout, home, sim))
	if strings.Contains(r.stdout, engine.SimSecret) || strings.Contains(r.stdout, "--token") {
		t.Errorf("the daemon's arguments are shown:\n%s", r.stdout)
	}
	for _, s := range []string{"Login items (0)", "Launch agents (", "Launch daemons (1)", "Locked (apple): It belongs to macOS or to Apple",
		"an administrator (sudo)", "App: Foo (com.foo.app)", "Open at Login entries are kept by macOS"} {
		if !strings.Contains(r.stdout, s) {
			t.Errorf("the list lacks %q", s)
		}
	}
	if after := treeOf(t, home); !same(before, after) || len(sim.Changes()) != 0 {
		t.Errorf("listing changed something:\nbefore %v\nafter  %v", before, after)
	}
}

func TestStartupListJSON(t *testing.T) {
	home, sim := startupWorld(t)
	r := runCmd(t, opts{}, "startup", "--json")
	if r.code != exitOK {
		t.Fatalf("code %d err %q", r.code, r.err)
	}
	var got struct {
		Taken string                   `json:"taken"`
		Rows  []map[string]interface{} `json:"rows"`
		Notes map[string]interface{}   `json:"notes"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &got); err != nil {
		t.Fatal(err)
	}
	if got.Taken == "" || len(got.Rows) != 8 || got.Notes["open_at_login"] == nil {
		t.Errorf("json = %s", r.stdout)
	}
	if strings.Contains(r.stdout, engine.SimSecret) || strings.Contains(r.stdout, "--token") {
		t.Error("the daemon's arguments are in the JSON")
	}
	for _, row := range got.Rows {
		for _, k := range []string{"Identity", "identity", "owner", "arguments", "environment"} {
			if _, ok := row[k]; ok {
				t.Errorf("row has %q", k)
			}
		}
	}
	golden(t, "startup.json", startupNorm(startupRunsRE.ReplaceAllString(timeRE.ReplaceAllString(r.stdout, "TIME"), "X"), home, sim))
}

// Point 3: the help says the command is new and that a change is a dry run unless --apply.
func TestStartupHelpSaysNewAndDryRun(t *testing.T) {
	startupWorld(t)
	for _, args := range [][]string{{"startup", "--help"}, {"startup", "disable", "--help"}, {"startup", "enable", "--help"}, {"startup", "remove", "--help"}} {
		r := runCmd(t, opts{}, args...)
		for _, s := range []string{"New command", "--apply"} {
			if r.code != exitOK || !strings.Contains(r.stdout, s) {
				t.Errorf("%v help lacks %q: code %d", args, s, r.code)
			}
		}
	}
	r := runCmd(t, opts{}, "startup", "remove", "--help")
	if !strings.Contains(r.stdout, "does not stand for it") && !strings.Contains(r.stdout, "always needs the word yes typed at a terminal") {
		t.Errorf("remove help does not say that --yes is not enough:\n%s", r.stdout)
	}
	if r := runCmd(t, opts{}, "--help"); !strings.Contains(r.stdout, "Startup (new)") || !strings.Contains(r.stdout, "startup") {
		t.Error("the main help does not name the command")
	}
	if r := runCmd(t, opts{}, "startup", "--help"); !strings.Contains(r.stdout, "New: ") && !strings.Contains(r.stdout, "New command") {
		t.Error("no mark of the command as new")
	}
}

// Point 3: with no --apply every action is a dry run: every check, what would
// be done in order, and nothing changed.
func TestStartupActionsAreDryRunsByDefault(t *testing.T) {
	home, sim := startupWorld(t)
	before := treeOf(t, home)
	var all strings.Builder
	for _, c := range [][]string{
		{"startup", "disable", "com.example.alpha"}, {"startup", "enable", "com.example.beta"}, {"startup", "remove", "com.example.gamma"},
	} {
		r := runCmd(t, opts{}, c...)
		if r.code != exitOK || !strings.Contains(r.stdout, "Dry run: every check passed. Nothing was changed.") || !strings.Contains(r.stdout, "--apply") {
			t.Errorf("%v: code %d out %q err %q", c, r.code, r.stdout, r.err)
		}
		all.WriteString("$ preen " + strings.Join(c, " ") + "\n" + r.stdout)
	}
	golden(t, "startup-dry.txt", startupNorm(all.String(), home, sim))
	if got := sim.Changes(); len(got) != 0 {
		t.Errorf("a dry run changed launchd: %v", got)
	}
	if !same(before, treeOf(t, home)) {
		t.Error("a dry run changed the home")
	}
	lr := runCmd(t, opts{}, "log")
	if strings.Contains(lr.stdout, "startup") {
		t.Errorf("a dry run wrote lines: %q", lr.stdout)
	}
}

// Point 3: --apply with --yes disables, in order, and says what was read back.
func TestStartupDisableApplyYes(t *testing.T) {
	home, sim := startupWorld(t)
	r := runCmd(t, opts{}, "startup", "disable", "com.example.alpha", "--apply", "--yes")
	if r.code != exitOK {
		t.Fatalf("code %d out %q err %q", r.code, r.stdout, r.err)
	}
	golden(t, "startup-disable-apply.txt", startupNorm(r.stdout, home, sim))
	u := sim.UID()
	if got, want := changesOf(sim), "disable gui/"+u+"/com.example.alpha | bootout gui/"+u+"/com.example.alpha"; got != want {
		t.Errorf("forms = %q, want %q", got, want)
	}
	if !strings.Contains(r.stdout, "Read from launchd afterwards: switched off, not loaded.") {
		t.Error("the state read back is not said")
	}
}

func TestStartupEnableApplyYes(t *testing.T) {
	home, sim := startupWorld(t)
	r := runCmd(t, opts{}, "startup", "ENABLE", "com.example.beta", "--apply", "--yes")
	if r.code == exitOK {
		t.Fatalf("a verb in capitals is not a command: %q", r.stdout)
	}
	r = runCmd(t, opts{}, "startup", "enable", "COM.Example.Beta", "--apply", "--yes")
	if r.code != exitOK {
		t.Fatalf("code %d out %q err %q", r.code, r.stdout, r.err)
	}
	golden(t, "startup-enable-apply.txt", startupNorm(r.stdout, home, sim))
	u := sim.UID()
	if got, want := changesOf(sim), "enable gui/"+u+"/com.example.beta | bootstrap gui/"+u+" "+filepath.Join(sim.AgentDir(), "com.example.beta.plist"); got != want {
		t.Errorf("forms = %q, want %q", got, want)
	}
}

// Point 3: a yes on the terminal is asked, and a no changes nothing. Without a
// terminal and without --yes the command refuses before it asks anything.
func TestStartupApplyAsksOnTheTerminal(t *testing.T) {
	_, sim := startupWorld(t)
	r := runCmd(t, opts{terminal: true, stdin: "n\n"}, "startup", "disable", "com.example.alpha", "--apply")
	if r.code != exitFailed || !strings.Contains(r.stdout, "Nothing was changed.") || !strings.Contains(r.err, "Switch off com.example.alpha") {
		t.Errorf("no: code %d out %q err %q", r.code, r.stdout, r.err)
	}
	if len(sim.Changes()) != 0 {
		t.Errorf("a no changed launchd: %v", sim.Changes())
	}
	r = runCmd(t, opts{}, "startup", "disable", "com.example.alpha", "--apply")
	if r.code != exitUsage || !strings.Contains(r.err, "not a terminal") || len(sim.Changes()) != 0 {
		t.Errorf("no terminal: code %d err %q forms %v", r.code, r.err, sim.Changes())
	}
	r = runCmd(t, opts{terminal: true, stdin: "yes\n"}, "startup", "disable", "com.example.alpha", "--apply")
	if r.code != exitOK || len(sim.Changes()) != 2 {
		t.Errorf("yes: code %d out %q err %q forms %v", r.code, r.stdout, r.err, sim.Changes())
	}
	if !strings.Contains(r.err, "Switch off com.example.alpha, which stops /usr/local/bin/tool now? [y/N]") {
		t.Errorf("the question does not name the program that stops: %q", r.err)
	}
}

func TestStartupYesNeedsApply(t *testing.T) {
	_, sim := startupWorld(t)
	r := runCmd(t, opts{}, "startup", "disable", "com.example.alpha", "--yes")
	if r.code != exitUsage || len(sim.Changes()) != 0 {
		t.Errorf("code %d err %q", r.code, r.err)
	}
}

// Point 3: Remove always needs the word yes typed at a terminal; --yes does not
// cover it, and no terminal refuses before anything is done.
func TestStartupRemoveNeedsATypedYes(t *testing.T) {
	home, sim := startupWorld(t)
	plist := filepath.Join(sim.AgentDir(), "com.example.gamma.plist")
	r := runCmd(t, opts{}, "startup", "remove", "com.example.gamma", "--apply", "--yes")
	if r.code != exitUsage || !strings.Contains(r.err, "does not stand for it") || !exists(plist) || len(sim.Changes()) != 0 {
		t.Errorf("no terminal: code %d err %q", r.code, r.err)
	}
	r = runCmd(t, opts{terminal: true, stdin: "y\n"}, "startup", "remove", "com.example.gamma", "--apply", "--yes")
	if r.code != exitFailed || !exists(plist) || len(sim.Changes()) != 0 || !strings.Contains(r.err, "Type yes") {
		t.Errorf("y with --yes: code %d out %q err %q", r.code, r.stdout, r.err)
	}
	r = runCmd(t, opts{terminal: true, stdin: "yes\n"}, "startup", "remove", "com.example.gamma", "--apply")
	if r.code != exitOK || exists(plist) || !exists(filepath.Join(home, ".Trash/com.example.gamma.plist")) {
		t.Fatalf("yes: code %d out %q err %q", r.code, r.stdout, r.err)
	}
	golden(t, "startup-remove-apply.txt", startupNorm(r.stdout, home, sim))
	if !strings.Contains(r.stdout, "The plist is in your Trash: ") {
		t.Error("the place in the Trash is not said")
	}
	if got, want := changesOf(sim), "bootout gui/"+sim.UID()+"/com.example.gamma"; got != want {
		t.Errorf("forms = %q, want %q", got, want)
	}
}

// Point 3: a name is a label, or an app with exactly one item that can be
// changed. More than one fit selects nothing and lists them.
func TestStartupNamesSelectOneRow(t *testing.T) {
	_, sim := startupWorld(t)
	r := runCmd(t, opts{}, "startup", "disable", "Foo")
	if r.code != exitOK || !strings.Contains(r.stdout, "com.foo.helper") {
		t.Errorf("app name: code %d out %q err %q", r.code, r.stdout, r.err)
	}
	r = runCmd(t, opts{}, "startup", "disable", "com.foo.app")
	if r.code != exitOK || !strings.Contains(r.stdout, "com.foo.helper") {
		t.Errorf("bundle id: code %d out %q err %q", r.code, r.stdout, r.err)
	}
	r = runCmd(t, opts{}, "startup", "disable", "dup")
	if r.code != exitUsage || !strings.Contains(r.err, "fits 2 items") || !strings.Contains(r.err, "com.dup.one") || !strings.Contains(r.err, "com.dup.two") {
		t.Errorf("two items of one app: code %d err %q", r.code, r.err)
	}
	if strings.Contains(r.stdout, "Dry run") {
		t.Error("a name that fits two items selected one")
	}
	r = runCmd(t, opts{}, "startup", "disable", "com.dup.one")
	if r.code != exitOK {
		t.Errorf("a label of an app with two items: code %d err %q", r.code, r.err)
	}
	r = runCmd(t, opts{}, "startup", "disable", "nothing.here")
	if r.code != exitUsage || !strings.Contains(r.err, "no startup item is named") {
		t.Errorf("nothing: code %d err %q", r.code, r.err)
	}
	if len(sim.Changes()) != 0 {
		t.Errorf("a selection changed launchd: %v", sim.Changes())
	}
}

func TestMatchStartupByPlistAndKind(t *testing.T) {
	rows := []startup.Row{
		{Label: "com.x.a", Kind: startup.KindAgent, Scope: startup.ScopeUser, Plist: "/Users/u/Library/LaunchAgents/com.x.a.plist"},
		{Label: "com.x.a", Kind: startup.KindAgent, Scope: startup.ScopeAllUsers, Plist: "/Library/LaunchAgents/com.x.a.plist"},
		{Label: "com.x.h", Kind: startup.KindLoginHelper},
		{Label: "com.x.h", Kind: startup.KindAppService},
		{Label: "odd.label", Kind: startup.KindAgent, Plist: "/Users/u/Library/LaunchAgents/other-name.plist"},
	}
	for _, c := range []struct {
		name, kind string
		want       string // the plist or kind of the row, or "" for no single row
		how        int
	}{
		{"/library/launchagents/COM.x.a.plist", "", "/Library/LaunchAgents/com.x.a.plist", fitOne},
		{"/Users/u/Library/LaunchAgents/com.x.a.plist", "", "/Users/u/Library/LaunchAgents/com.x.a.plist", fitOne},
		{"com.x.a", "", "", fitManyLabel},
		{"com.x.a.plist", "", "", fitManyLabel},
		{"other-name.plist", "", "/Users/u/Library/LaunchAgents/other-name.plist", fitOne},
		{"other-name", "", "/Users/u/Library/LaunchAgents/other-name.plist", fitOne},
		{"com.x.h", "", "", fitManyLabel},
		{"com.x.h", startup.KindLoginHelper, startup.KindLoginHelper, fitOne},
		{"com.x.h", startup.KindAppService, startup.KindAppService, fitOne},
		{"com.x.h", startup.KindDaemon, "", fitNothing},
		{"com.x", "", "", fitNothing},
	} {
		row, fits, how := matchStartup(rows, c.name, c.kind)
		got := ""
		if row != nil {
			got = row.Plist
			if got == "" {
				got = row.Kind
			}
		}
		if how != c.how || got != c.want || (row != nil && len(fits) != 0) {
			t.Errorf("%q kind %q: got %q (%d fits) how %d, want %q / %d", c.name, c.kind, got, len(fits), how, c.want, c.how)
		}
	}
}

func TestMatchStartup(t *testing.T) {
	rows := []startup.Row{
		{Label: "a.one", App: "x.app", AppName: "X", Change: startup.ChangeYou},
		{Label: "a.two", App: "x.app", AppName: "X", Change: startup.ChangeWithApp},
		{Label: "b.one", App: "y.app", AppName: "Y", Change: startup.ChangeWithApp},
		{Label: "b.two", App: "y.app", AppName: "Y", Change: startup.ChangeNobody},
		{Label: "z.one", App: "z.app", AppName: "Z", Change: startup.ChangeYou},
		{Label: "z.two", App: "z.app", AppName: "Z", Change: startup.ChangeAdministrator},
		{Label: "dup", Change: startup.ChangeYou}, {Label: "DUP", Change: startup.ChangeYou},
	}
	for _, c := range []struct {
		name  string
		label string
		how   int
	}{
		{"A.ONE", "a.one", fitOne}, {"x", "a.one", fitOne}, {"x.app", "a.one", fitOne},
		{"y", "", fitNoneApp}, {"z", "", fitManyApp}, {"dup", "", fitManyLabel}, {"q", "", fitNothing},
		{"prefix", "", fitNothing}, {"a.", "", fitNothing},
	} {
		row, fits, how := matchStartup(rows, c.name, "")
		if how != c.how || (c.label != "" && (row == nil || row.Label != c.label)) || (c.label == "" && row != nil) {
			t.Errorf("%q: row %v fits %d how %d, want %q / %d", c.name, row, len(fits), how, c.label, c.how)
		}
	}
}

// Point 3: a locked item is refused with its reason in a sentence, before
// anything is asked.
func TestStartupLockedItemIsRefusedWithItsReason(t *testing.T) {
	_, sim := startupWorld(t)
	for _, action := range []string{"disable", "enable", "remove"} {
		r := runCmd(t, opts{}, "startup", action, "com.apple.thing", "--apply", "--yes")
		if action == "remove" {
			r = runCmd(t, opts{terminal: true, stdin: "yes\n"}, "startup", action, "com.apple.thing", "--apply")
		}
		if r.code != exitUsage || !strings.Contains(r.err, "(apple)") || !strings.Contains(r.err, "It belongs to macOS or to Apple") {
			t.Errorf("%s: code %d err %q", action, r.code, r.err)
		}
	}
	if len(sim.Changes()) != 0 {
		t.Errorf("a locked item was changed: %v", sim.Changes())
	}
}

// Point 3: a daemon prints the exact sudo line and does nothing; so does
// --apply.
func TestStartupDaemonPrintsTheSudoLine(t *testing.T) {
	home, sim := startupWorld(t)
	before := treeOf(t, home)
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"startup", "disable", "com.example.daemon"}, "  sudo preen root disable-daemon com.example.daemon\n"},
		{[]string{"startup", "enable", "com.example.daemon", "--apply", "--yes"}, "  sudo preen root enable-daemon com.example.daemon\n"},
		{[]string{"startup", "disable", "com.example.daemon", "--apply", "--yes"}, "  sudo preen root disable-daemon com.example.daemon\n"},
	} {
		r := runCmd(t, opts{}, c.args...)
		if r.code != exitUsage || !strings.Contains(r.stdout, c.want) || !strings.Contains(r.stdout, "Preen did nothing") {
			t.Errorf("%v: code %d out %q", c.args, r.code, r.stdout)
		}
	}
	r := runCmd(t, opts{terminal: true, stdin: "yes\n"}, "startup", "remove", "com.example.daemon", "--apply")
	if r.code != exitUsage || !strings.Contains(r.stdout, "preen root remove-system-file --help") {
		t.Errorf("remove: code %d out %q", r.code, r.stdout)
	}
	if len(sim.Changes()) != 0 || !same(before, treeOf(t, home)) {
		t.Error("a daemon was changed by the command")
	}
}

// Point 3: an item of an app and a login helper point to System Settings.
func TestStartupGuideForRowsPreenDoesNotChange(t *testing.T) {
	label := "com.foo.service"
	for _, c := range []struct {
		row    startup.Row
		action string
		want   string
	}{
		{startup.Row{Label: label, Kind: startup.KindAppService, Change: startup.ChangeSystemSettings}, "disable", "System Settings, General, Login Items"},
		{startup.Row{Label: label, Kind: startup.KindLoginHelper, Change: startup.ChangeSystemSettings}, "enable", "System Settings, General, Login Items"},
		{startup.Row{Label: label, Kind: startup.KindAppService, Change: startup.ChangeSystemSettings}, "remove", "goes with its app"},
		{startup.Row{Label: label, Kind: startup.KindAppService, Change: startup.ChangeWithApp}, "disable", "goes with its app"},
		{startup.Row{Label: label, Kind: startup.KindLoginHelper, Change: startup.ChangeNobody}, "disable", "never edits launchd's private files"},
		{startup.Row{Label: label, Kind: startup.KindAgent, Scope: startup.ScopeAllUsers, Change: startup.ChangeYou}, "remove", "administrator removes"},
		{startup.Row{Label: label, Kind: startup.KindDaemon, Change: startup.ChangeAdministrator}, "disable", "sudo preen root disable-daemon " + label},
	} {
		if got := startupGuide(c.row, c.action); !strings.Contains(got, c.want) {
			t.Errorf("%s %s: guide = %q, want %q", c.row.Kind, c.action, got, c.want)
		}
	}
	if got := startupGuide(startup.Row{Label: label, Kind: startup.KindAgent, Scope: startup.ScopeUser, Change: startup.ChangeYou}, "disable"); got != "" {
		t.Errorf("an agent of the person has a guide: %q", got)
	}
}

// Point 3: a failure of launchctl is a result with its reason and the forms
// that ran, and a failed exit.
func TestStartupFailureIsPrintedWithItsReason(t *testing.T) {
	home, sim := startupWorld(t)
	sim.Fail["disable"] = true
	r := runCmd(t, opts{}, "startup", "disable", "com.example.alpha", "--apply", "--yes")
	if r.code != exitFailed || !strings.Contains(r.stdout, "failed (disable-failed)") || !strings.Contains(r.stdout, "The switch was not written") ||
		!strings.Contains(r.stdout, "launchctl disable gui/"+sim.UID()+"/com.example.alpha (exit status 1)") {
		t.Errorf("code %d out %q", r.code, r.stdout)
	}
	golden(t, "startup-failed.txt", startupNorm(r.stdout, home, sim))
}

// Point 3: a second action on a row that was acted on is not possible within
// one command, but a row changed under the person's hands is refused as changed.
func TestStartupApplyOnAnAgentThatIsAlreadyOff(t *testing.T) {
	_, sim := startupWorld(t)
	r := runCmd(t, opts{}, "startup", "disable", "com.example.beta", "--apply", "--yes")
	if r.code != exitOK || !strings.Contains(r.stdout, "switched off; it was not running") {
		t.Errorf("code %d out %q", r.code, r.stdout)
	}
	if got, want := changesOf(sim), "disable gui/"+sim.UID()+"/com.example.beta"; got != want {
		t.Errorf("forms = %q, want %q", got, want)
	}
}

// Point 4: preen log prints the startup lines as lines of their own, with the
// action in plain words, the outcome and the forms, and never the job's
// arguments; and the root lines of disable-daemon and enable-daemon with their
// forms.
func TestLogPrintsStartupAndRootSwitchLines(t *testing.T) {
	home, sim := startupWorld(t)
	for _, c := range [][]string{
		{"startup", "disable", "com.example.alpha", "--apply", "--yes"},
		{"startup", "enable", "com.example.beta", "--apply", "--yes"},
	} {
		if r := runCmd(t, opts{}, c...); r.code != exitOK {
			t.Fatalf("%v: code %d out %q err %q", c, r.code, r.stdout, r.err)
		}
	}
	if r := runCmd(t, opts{terminal: true, stdin: "yes\n"}, "startup", "remove", "com.example.gamma", "--apply"); r.code != exitOK {
		t.Fatalf("remove: code %d out %q err %q", r.code, r.stdout, r.err)
	}
	e, err := engine.New(engine.Options{})
	if err != nil {
		t.Fatal(err)
	}
	st := e.Records()
	for _, rec := range []records.StartupRecord{
		{Action: "off", State: records.StartupRefused, Label: "com.apple.thing", Reason: "apple", Detail: "locked: apple"},
		{Action: "on", State: records.StartupFailed, Label: "com.example.beta", App: "com.foo.app", Reason: "load-failed", Detail: "it is switched on from the next login",
			Runs: []records.StartupRun{{Form: "enable gui/777/com.example.beta", Exit: 0}, {Form: "bootstrap gui/777 /x.plist", Exit: 5}}},
	} {
		if err := st.AppendStartup(rec); err != nil {
			t.Fatal(err)
		}
	}
	for _, rec := range []records.RootRecord{
		{Action: "disable-daemon", State: records.RootAsked, Person: 501, Label: "com.example.daemon"},
		{Action: "disable-daemon", State: records.RootDone, Person: 501, Label: "com.example.daemon",
			Runs: []records.StartupRun{{Form: "disable system/com.example.daemon", Exit: 0}, {Form: "bootout system/com.example.daemon", Exit: 0}}},
		{Action: "enable-daemon", State: records.RootRefused, Person: 501, Label: "com.apple.x.y", Reason: "apple", Detail: "an Apple daemon"},
		{Action: "enable-daemon", State: records.RootFailed, Person: 501, Label: "com.example.daemon", Reason: "load-failed",
			Runs: []records.StartupRun{{Form: "enable system/com.example.daemon", Exit: 0}, {Form: "bootstrap system /Library/LaunchDaemons/com.example.daemon.plist", Exit: 5}}},
	} {
		if err := st.AppendRoot(rec); err != nil {
			t.Fatal(err)
		}
	}
	r := runCmd(t, opts{}, "log", "-n", "50")
	if r.code != exitOK {
		t.Fatalf("code %d err %q", r.code, r.err)
	}
	out := startupNorm(r.stdout, home, sim)
	golden(t, "log-startup.txt", out)
	for _, s := range []string{"startup asked to switch off com.example.alpha", "com.example.alpha was switched off", "com.example.beta was switched on",
		"com.example.gamma was moved to the Trash (now $HOME/.Trash/com.example.gamma.plist)", "the request to switch off com.apple.thing was refused: apple",
		"the request to switch on com.example.beta (com.foo.app) failed", "asked disable-daemon com.example.daemon (asked to switch it off)",
		"did disable-daemon com.example.daemon (switched off), ran launchctl disable system/com.example.daemon (exit status 0)",
		"refused enable-daemon com.apple.x.y", "failed enable-daemon com.example.daemon"} {
		if !strings.Contains(out, s) {
			t.Errorf("the log lacks %q:\n%s", s, out)
		}
	}
	if strings.Contains(r.stdout, engine.SimSecret) || strings.Contains(r.stdout, "--token") {
		t.Error("the job's arguments are in the log")
	}
	js := runCmd(t, opts{}, "log", "--json")
	if js.code != exitOK || !strings.Contains(js.stdout, `"kind": "startup"`) || strings.Contains(js.stdout, engine.SimSecret) {
		t.Errorf("json log: code %d", js.code)
	}
}

// Point 5: every reason constant of package startup and of the new root actions
// has a sentence, every sentence is for a reason that exists in the source, and
// the fixture the window reads lists exactly the sentences.
func TestEveryStartupReasonHasASentence(t *testing.T) {
	need := map[string]bool{}
	for _, f := range []string{"startup.go", "action.go", "remove.go"} {
		for _, v := range reasonConstants(t, filepath.Join("..", "..", "startup", f), "") {
			need[v] = true
		}
	}
	for _, v := range reasonConstants(t, filepath.Join("..", "..", "root", "root.go"), "ReasonBadLabel") {
		need[v] = true
	}
	known := map[string]bool{}
	for v := range need {
		known[v] = true
	}
	for _, v := range reasonConstants(t, filepath.Join("..", "..", "root", "root.go"), "") {
		known[v] = true
	}
	// The relay's own reasons (serve/rootstartup.go) are not constants of the two
	// packages above; each must still be spelled in that source.
	src, err := os.ReadFile(filepath.Join("..", "..", "serve", "rootstartup.go"))
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{"app-known", "app-unsure"} {
		if !strings.Contains(string(src), `Reason: "`+v+`"`) {
			t.Errorf("the relay no longer gives the reason %q", v)
		}
		known[v] = true
	}
	if len(need) < 20 {
		t.Fatalf("only %d reasons were found in the source", len(need))
	}
	for v := range need {
		if s, ok := startupReasons[v]; !ok || strings.TrimSpace(s) == "" {
			t.Errorf("the reason %q has no sentence", v)
		}
	}
	for v, s := range startupReasons {
		if !known[v] {
			t.Errorf("the sentence for %q belongs to no reason of the source", v)
		}
		if strings.Contains(s, "\u2014") || !strings.HasSuffix(s, ".") {
			t.Errorf("the sentence for %q is not one plain sentence: %q", v, s)
		}
	}
	b, err := os.ReadFile(filepath.Join("..", "..", "serve", "testdata", "startup-reasons.txt"))
	if err != nil {
		t.Fatal(err)
	}
	var want []string
	for v := range startupReasons {
		want = append(want, v)
	}
	sortStrings(want)
	if got := strings.Split(strings.TrimSpace(string(b)), "\n"); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("serve/testdata/startup-reasons.txt lists\n%v\nthe sentences are for\n%v", got, want)
	}
	if startupReason("no-such-reason") != "no-such-reason" {
		t.Error("an unknown reason is not shown as it is")
	}
}

// treeOf is the tree of the home as the snapshot helper lists it, without the
// folder of the records, which opening the engine creates.
func treeOf(t *testing.T, home string) []string {
	t.Helper()
	var out []string
	for _, l := range snapshot(t, home) {
		if !strings.Contains(l, "/Library/Application Support") {
			out = append(out, l)
		}
	}
	return out
}

// Two rows share a label: no label picks one, the full plist path does, and the
// list says which is which.
func TestStartupSharedLabelNeedsAPathOrAKind(t *testing.T) {
	_, sim := startupWorld(t)
	user := sim.Agent("com.example.twin", false, 0, false)
	all := sim.AllUsersAgent("com.example.twin", false, 0)
	r := runCmd(t, opts{}, "startup", "enable", "com.example.twin")
	if r.code != exitUsage || !strings.Contains(r.err, "fits 2 items") || !strings.Contains(r.err, user) || !strings.Contains(r.err, all) ||
		!strings.Contains(r.err, "agent, user") || !strings.Contains(r.err, "agent, all-users") {
		t.Errorf("label: code %d err %q", r.code, r.err)
	}
	r = runCmd(t, opts{}, "startup", "enable", all)
	if r.code != exitOK || !strings.Contains(r.stdout, "bootstrap gui/"+sim.UID()+" "+all) {
		t.Errorf("path: code %d out %q err %q", r.code, r.stdout, r.err)
	}
	r = runCmd(t, opts{}, "startup", "enable", "com.example.twin.plist", "--kind", "daemon")
	if r.code != exitUsage || !strings.Contains(r.err, "no startup item is named") {
		t.Errorf("kind: code %d err %q", r.code, r.err)
	}
	if len(sim.Changes()) != 0 {
		t.Errorf("a dry run changed launchd: %v", sim.Changes())
	}
}

func TestStartupNameByPlistFileName(t *testing.T) {
	_, sim := startupWorld(t)
	for _, name := range []string{"com.example.alpha.plist", "COM.EXAMPLE.ALPHA.PLIST", filepath.Join(sim.AgentDir(), "com.example.alpha.plist")} {
		r := runCmd(t, opts{}, "startup", "disable", name)
		if r.code != exitOK || !strings.Contains(r.stdout, "com.example.alpha") {
			t.Errorf("%q: code %d out %q err %q", name, r.code, r.stdout, r.err)
		}
	}
}

func TestStartupEmptyNameAndBadKindAreUsageErrors(t *testing.T) {
	_, sim := startupWorld(t)
	for _, args := range [][]string{
		{"startup", "disable", ""}, {"startup", "disable", "  "},
		{"startup", "disable", "com.example.alpha", "--kind", "login"},
	} {
		r := runCmd(t, opts{}, args...)
		if r.code != exitUsage || len(sim.Changes()) != 0 {
			t.Errorf("%q: code %d err %q", args, r.code, r.err)
		}
	}
	r := runCmd(t, opts{}, "startup", "disable", "com.example.alpha", "--kind", "agent")
	if r.code != exitOK {
		t.Errorf("a right kind: code %d err %q", r.code, r.err)
	}
}

// A dry run that the engine refuses stops --apply before anything is asked.
func TestStartupRefusedDryRunStopsApplyBeforeTheQuestion(t *testing.T) {
	_, sim := startupWorld(t)
	opens := 0
	t.Cleanup(startup.SetBeforeOpenForTest(func(name string) {
		if name != "com.example.alpha.plist" {
			return
		}
		opens++
		// The first look is the list, the second the dry run's: the plist is
		// replaced by another file between the two.
		if opens == 2 {
			p := filepath.Join(sim.AgentDir(), name)
			b, _ := os.ReadFile(p)
			os.Remove(p)
			os.WriteFile(p, b, 0o644)
		}
	}))
	r := runCmd(t, opts{terminal: true, stdin: "y\n"}, "startup", "disable", "com.example.alpha", "--apply")
	if r.code != exitFailed || !strings.Contains(r.stdout, "was refused (") || strings.Contains(r.stdout, "Preen will:") || strings.Contains(r.err, "[y/N]") {
		t.Errorf("code %d out %q err %q", r.code, r.stdout, r.err)
	}
	if len(sim.Changes()) != 0 {
		t.Errorf("launchd changed: %v", sim.Changes())
	}
}

// An error that wraps the log failure counts as an outcome only when it comes
// with one.
func TestStartupErrorNeedsAResultForALogFailure(t *testing.T) {
	logErr := fmt.Errorf("%w: disk full", startup.ErrLog)
	if err := startupError(logErr, startup.Result{}); err == nil {
		t.Error("a log failure with no result was counted as success")
	}
	if err := startupError(logErr, startup.Result{State: startup.ResultDone}); err != nil {
		t.Errorf("a log failure with a result: %v", err)
	}
	if err := startupError(nil, startup.Result{}); err != nil {
		t.Error(err)
	}
	if err := startupError(engine.ErrUnknownSnapshot, startup.Result{}); err == nil || !strings.Contains(err.Error(), "out of date") {
		t.Errorf("unknown snapshot: %v", err)
	}
}

// An agent that runs for every user is switched off for this person only, and
// the person is told before the question.
func TestStartupAllUsersAgentSaysOnlyForYou(t *testing.T) {
	_, sim := startupWorld(t)
	sim.AllUsersAgent("com.example.everyone", true, 77)
	r := runCmd(t, opts{}, "startup", "disable", "com.example.everyone", "--apply", "--yes")
	if r.code != exitOK || !strings.Contains(r.stdout, "This is only for you: the item stays on for the other users of this Mac.") ||
		!strings.Contains(r.stdout, "it stays on for the other users of this Mac") {
		t.Errorf("code %d out %q err %q", r.code, r.stdout, r.err)
	}
	if got := startupNotes(startup.Row{Scope: startup.ScopeUser}, engine.StartupDisable); len(got) != 0 {
		t.Errorf("notes of an agent of the person: %v", got)
	}
	if got := startupNotes(startup.Row{Scope: startup.ScopeAllUsers}, engine.StartupEnable); len(got) != 0 {
		t.Errorf("notes of enabling: %v", got)
	}
}

// --yes does not stand for the typed yes of a removal, also at a terminal: the
// question is asked, and the answer decides.
func TestStartupRemoveWithYesAtATerminalStillAsks(t *testing.T) {
	_, sim := startupWorld(t)
	r := runCmd(t, opts{terminal: true, stdin: "yes\n"}, "startup", "remove", "com.example.gamma", "--apply", "--yes")
	if r.code != exitOK || !strings.Contains(r.err, "Type yes") {
		t.Errorf("typed yes: code %d out %q err %q", r.code, r.stdout, r.err)
	}
	if got := changesOf(sim); !strings.Contains(got, "bootout") {
		t.Errorf("forms = %q", got)
	}
}

// preen log cleans the reason and the detail like the other text it prints.
func TestLogCleansReasonAndDetail(t *testing.T) {
	startupWorld(t)
	e, err := engine.New(engine.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.Records().AppendStartup(records.StartupRecord{Action: "off", State: records.StartupFailed, Label: "com.example.a",
		Reason: "x\u202ey", Detail: "bad\x1b[31m name"}); err != nil {
		t.Fatal(err)
	}
	r := runCmd(t, opts{}, "log")
	if strings.ContainsAny(r.stdout, "\u202e\x1b") || !strings.Contains(r.stdout, "x?y (bad?[31m name)") {
		t.Errorf("log = %q", r.stdout)
	}
}

// The command line's JSON leaves out the app's path, like the wire.
func TestStartupJSONLeavesOutTheAppPath(t *testing.T) {
	startupWorld(t)
	r := runCmd(t, opts{}, "startup", "--json")
	if r.code != exitOK || strings.Contains(r.stdout, "app_path") || !strings.Contains(r.stdout, "com.foo.app") {
		t.Errorf("code %d, app_path present %v", r.code, strings.Contains(r.stdout, "app_path"))
	}
}
