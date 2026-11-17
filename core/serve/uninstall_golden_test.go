//go:build preentest

package serve

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"gitlab.com/koushamad/preen/core/apps"
	"gitlab.com/koushamad/preen/core/engine"
	"gitlab.com/koushamad/preen/core/memory"
	"gitlab.com/koushamad/preen/core/perms"
)

// The uninstall goldens play a stream against the real engine on a fake home and
// a fake Mac (engine.UninstallSim): the app, its jobs and its permissions are
// the sim's, and nothing asks a real process, launchd or tccutil.

// macOptions say how the app of the fake Mac behaves.
type macOptions struct {
	running      bool
	stays        int
	ignoresForce bool
	noForce      bool
	refuse       *memory.Refusal
	jobs         bool
	unreadable   bool
	noPerms      bool
}

// uninstallMac sets up the fake home of appsTree and a fake Mac with Acme Foo
// in the system apps folder.
func uninstallMac(t *testing.T, o macOptions, out **engine.UninstallSim) func(home string) {
	return func(home string) {
		appsTree(t)(home)
		root, err := apps.AppRoot()
		if err != nil {
			t.Fatal(err)
		}
		sim := engine.NewUninstallSim(t)
		app := sim.AddApp("Acme Foo", "com.acme.foo", filepath.Join(root, "Acme Foo.app"), o.running)
		app.Stays, app.IgnoresForce, app.NoForce, app.Refuse = o.stays, o.ignoresForce, o.noForce, o.refuse
		if o.jobs {
			sim.AddJob(app, "com.acme.foo.helper", true)
		}
		if !o.noPerms {
			sim.SetPerms(engine.SimPermissions(
				engine.SimGrant{App: app, Service: "kTCCServiceCamera", State: perms.AuthAllowed},
				engine.SimGrant{App: app, Service: "kTCCServiceScreenCapture", State: perms.AuthAllowed},
				engine.SimGrant{App: app, Service: "location", State: perms.StateHasSettings},
				engine.SimGrant{App: app, Service: "kTCCServiceMicrophone", State: perms.AuthDenied, Path: "/Users/x/bin/tool", Tool: perms.ToolPresent},
				engine.SimGrant{AppID: "com.gone.old.app", Gone: true, Service: "kTCCServiceCamera", State: perms.AuthAllowed},
				engine.SimGrant{Orphan: true, Path: "/opt/gone/tool", Tool: perms.ToolMissing, Service: "kTCCServiceAccessibility", State: perms.AuthAllowed},
				engine.SimGrant{Orphan: true, Path: "/opt/here/tool", Tool: perms.ToolPresent, Service: "kTCCServiceAccessibility", State: perms.AuthAllowed},
			))
			sim.Unreadable = o.unreadable
		}
		*out = sim
	}
}

func TestGoldenUninstallScan(t *testing.T) {
	var sim *engine.UninstallSim
	runGolden(t, "uninstall/scan", uninstallMac(t, macOptions{running: true}, &sim))
}

func playUninstall(t *testing.T, name string, o macOptions) (home string, sim *engine.UninstallSim) {
	t.Helper()
	home = runGolden(t, "uninstall/"+name, uninstallMac(t, o, &sim))
	return home, sim
}

func bundleExists(sim *engine.UninstallSim) bool {
	_, err := os.Lstat(sim.Apps[0].Path)
	return err == nil
}

func TestGoldenUninstallPlan(t *testing.T) {
	_, sim := playUninstall(t, "plan", macOptions{running: true, jobs: true})
	if got := sim.Log(); len(got) != 0 {
		t.Errorf("planning asked the system to act: %v", got)
	}
}

func TestGoldenUninstallPlanWithoutQuitIsToday(t *testing.T) {
	playUninstall(t, "plan-plain", macOptions{running: true, jobs: true})
}

func TestGoldenUninstallDryRunChangesNothing(t *testing.T) {
	_, sim := playUninstall(t, "dryrun", macOptions{running: true, jobs: true})
	if got := sim.Log(); len(got) != 0 {
		t.Errorf("a dry run asked the system to act: %v", got)
	}
	if !bundleExists(sim) || !sim.Apps[0].Running || !sim.Jobs[0].Loaded {
		t.Error("a dry run changed the app, its job or its files")
	}
}

func TestGoldenUninstallRun(t *testing.T) {
	home, sim := playUninstall(t, "run", macOptions{running: true, jobs: true})
	want := []string{"quit Acme Foo", "stop com.acme.foo.helper", "reset Camera com.acme.foo", "reset ScreenCapture com.acme.foo"}
	if got := strings.Join(sim.Log(), "|"); got != strings.Join(want, "|") {
		t.Errorf("the system was asked %v, want %v", sim.Log(), want)
	}
	if bundleExists(sim) {
		t.Error("the app is still installed")
	}
	if exists(filepath.Join(home, "Library/Caches/com.acme.foo/c")) {
		t.Error("its data is still there")
	}
	log := startupLog(t, home)
	for _, w := range []string{`"kind":"quit"`, `"via":"uninstall"`, `"kind":"permission"`, `"action":"stop-job"`, `"quits":1`, `"settings":1`} {
		if !strings.Contains(log, w) {
			t.Errorf("the operations log has no %s", w)
		}
	}
}

func TestGoldenUninstallKeepSettings(t *testing.T) {
	_, sim := playUninstall(t, "keep-settings", macOptions{running: true})
	for _, l := range sim.Log() {
		if strings.HasPrefix(l, "reset") {
			t.Errorf("permissions were reset without settings_apps: %v", sim.Log())
		}
	}
}

func TestGoldenUninstallForceQuit(t *testing.T) {
	_, sim := playUninstall(t, "force", macOptions{running: true, stays: 1})
	if got := strings.Join(sim.Log(), "|"); !strings.HasPrefix(got, "quit Acme Foo|force Acme Foo|") {
		t.Errorf("the system was asked %v", sim.Log())
	}
	if bundleExists(sim) {
		t.Error("the app is still installed after the Force Quit")
	}
}

func TestGoldenUninstallTryAgain(t *testing.T) {
	_, sim := playUninstall(t, "tryagain", macOptions{running: true, stays: 1})
	if got := strings.Join(sim.Log(), "|"); !strings.HasPrefix(got, "quit Acme Foo|quit Acme Foo|") || strings.Contains(got, "force") {
		t.Errorf("the system was asked %v", sim.Log())
	}
	if bundleExists(sim) {
		t.Error("the app is still installed after Try Again")
	}
}

func TestGoldenUninstallTryAgainOnlyOnce(t *testing.T) {
	_, sim := playUninstall(t, "tryagain-used", macOptions{running: true, stays: 5})
	if !bundleExists(sim) {
		t.Error("the app was removed although it stayed running")
	}
	for _, l := range sim.Log() {
		if strings.HasPrefix(l, "reset") || strings.HasPrefix(l, "force") {
			t.Errorf("the system was asked %v", sim.Log())
		}
	}
}

func TestGoldenUninstallSkip(t *testing.T) {
	_, sim := playUninstall(t, "skip", macOptions{running: true, stays: 5})
	if !bundleExists(sim) {
		t.Error("the app was removed although the person skipped it")
	}
	if got := strings.Join(sim.Log(), "|"); got != "quit Acme Foo" {
		t.Errorf("the system was asked %v", sim.Log())
	}
}

func TestGoldenUninstallNoAnswerIsSkip(t *testing.T) {
	t.Cleanup(engine.SetDecisionWaitForTest(150 * time.Millisecond))
	_, sim := playUninstall(t, "timeout", macOptions{running: true, stays: 5})
	if !bundleExists(sim) {
		t.Error("the app was removed although nobody answered")
	}
	if got := strings.Join(sim.Log(), "|"); got != "quit Acme Foo" {
		t.Errorf("the system was asked %v", sim.Log())
	}
}

func TestGoldenUninstallAnswerAfterTheWindowIsRefused(t *testing.T) {
	t.Cleanup(engine.SetDecisionWaitForTest(150 * time.Millisecond))
	_, sim := playUninstall(t, "timeout-late", macOptions{running: true, stays: 5})
	if !bundleExists(sim) {
		t.Error("the app was removed")
	}
	if got := strings.Join(sim.Log(), "|"); got != "quit Acme Foo" {
		t.Errorf("a late answer made the system act: %v", sim.Log())
	}
}

func TestGoldenUninstallForceOnlyWhenAllowed(t *testing.T) {
	_, sim := playUninstall(t, "forcerefused", macOptions{running: true, stays: 5, noForce: true})
	if !bundleExists(sim) {
		t.Error("the app was removed although a Force Quit was not allowed")
	}
	for _, l := range sim.Log() {
		if strings.HasPrefix(l, "force") {
			t.Errorf("a Force Quit was run where none was allowed: %v", sim.Log())
		}
	}
}

func TestGoldenUninstallRefused(t *testing.T) {
	_, sim := playUninstall(t, "refused", macOptions{running: true,
		refuse: &memory.Refusal{Reason: memory.UninstallRefused, Detail: "Acme Foo is a protected app: quit it yourself"}})
	if !bundleExists(sim) || len(sim.Log()) != 0 {
		t.Errorf("a refused app was touched: %v", sim.Log())
	}
}

func TestGoldenUninstallMismatchSpendsThePlan(t *testing.T) {
	_, sim := playUninstall(t, "mismatch-quit", macOptions{running: true})
	if !bundleExists(sim) || len(sim.Log()) != 0 {
		t.Errorf("a mismatch quit or removed something: %v", sim.Log())
	}
}

func TestGoldenUninstallSettingsMismatchSpendsThePlan(t *testing.T) {
	_, sim := playUninstall(t, "mismatch-settings", macOptions{running: true})
	if !bundleExists(sim) || len(sim.Log()) != 0 {
		t.Errorf("a mismatch quit or removed something: %v", sim.Log())
	}
}

func TestGoldenUninstallAbsentListsMismatch(t *testing.T) {
	_, sim := playUninstall(t, "mismatch-absent", macOptions{running: true})
	if !bundleExists(sim) || len(sim.Log()) != 0 {
		t.Errorf("a mismatch quit or removed something: %v", sim.Log())
	}
}

func TestGoldenUninstallErrors(t *testing.T) {
	playUninstall(t, "errors", macOptions{running: true})
}

func TestGoldenUninstallUnreadablePermissions(t *testing.T) {
	_, sim := playUninstall(t, "unreadable", macOptions{running: true, unreadable: true})
	if got := strings.Join(sim.Log(), "|"); got != "quit Acme Foo|reset All com.acme.foo" {
		t.Errorf("the system was asked %v", sim.Log())
	}
}

func TestGoldenUninstallAppNotRunning(t *testing.T) {
	_, sim := playUninstall(t, "norunning", macOptions{})
	for _, l := range sim.Log() {
		if strings.HasPrefix(l, "quit") {
			t.Errorf("an app that does not run was asked to quit: %v", sim.Log())
		}
	}
}

func TestGoldenPermissions(t *testing.T) {
	playUninstall(t, "permissions", macOptions{})
}

func TestGoldenPermissionsUnreadable(t *testing.T) {
	playUninstall(t, "permissions-unreadable", macOptions{unreadable: true})
}

func TestGoldenPermissionsReset(t *testing.T) {
	_, sim := playUninstall(t, "permissions-reset", macOptions{})
	if got := strings.Join(sim.Log(), "|"); got != "reset Camera com.acme.foo" {
		t.Errorf("the system was asked %v, want one real reset", sim.Log())
	}
}

func TestGoldenPermissionsResetErrors(t *testing.T) {
	_, sim := playUninstall(t, "permissions-errors", macOptions{})
	if len(sim.Log()) != 0 {
		t.Errorf("a refused reset asked the system to act: %v", sim.Log())
	}
}

// jobMac is a fake Mac whose launchd is the startup simulation, with the real
// job control of the engine behind it: Foo has a launch agent that launchd has
// loaded, whose arguments and environment hold a token. The apps and the
// permissions are the fake Mac's. The token must be nowhere in the stream or the
// log.
func jobMac(t *testing.T, startupSim **engine.StartupSim, sim **engine.UninstallSim) func(home string) {
	return func(home string) {
		installMac(t, false)
		s := engine.NewStartupSim(t, home)
		goldenSystemRoot = s.Sys
		goldenUID = strconv.Itoa(os.Getuid())
		t.Cleanup(func() { goldenSystemRoot, goldenUID = "", "" })
		t.Cleanup(engine.SetAllowNotReadyForTest(true))
		dir := s.App("Foo", "com.acme.foo")
		put(t, filepath.Join(home, "Library/Caches/com.acme.foo/data"), "0123456789")
		s.LoadedAgentWithSecrets("com.acme.foo", filepath.Join(dir, "Contents/MacOS/Foo"), 812)
		u := engine.NewUninstallSim(t)
		app := u.AddApp("Foo", "com.acme.foo", dir, false)
		u.SetPerms(engine.SimPermissions(engine.SimGrant{App: app, Service: "kTCCServiceCamera", State: perms.AuthAllowed}))
		// The jobs are the startup simulation's, through the engine's real control.
		t.Cleanup(engine.SetJobControlForTest(nil))
		*startupSim, *sim = s, u
	}
}

func TestGoldenUninstallStopsTheJobOfTheLaunchAgentPart(t *testing.T) {
	var s *engine.StartupSim
	var u *engine.UninstallSim
	home := runGolden(t, "uninstall/job", jobMac(t, &s, &u))
	var stopped bool
	for _, c := range s.Changes() {
		stopped = stopped || strings.Contains(c, "bootout")
	}
	if !stopped {
		t.Errorf("the job of the launch agent was not stopped before its plist moved: %v", s.Changes())
	}
	if exists(filepath.Join(home, "Library/LaunchAgents/com.acme.foo.plist")) {
		t.Error("the plist did not move")
	}
	noSecret(t, "the stream", goldenText(t, "uninstall/job"))
	noSecret(t, "the log", startupLog(t, home))
	noSecret(t, "the sim log", strings.Join(u.Log(), "\n"))
}

// An old window client sends no quit_apps and no settings_apps. A launch agent
// part that moves still has its loaded job stopped first (design 6.6).
func TestGoldenUninstallOldClientStopsTheLoadedJob(t *testing.T) {
	var s *engine.StartupSim
	var u *engine.UninstallSim
	home := runGolden(t, "uninstall/job-oldclient", jobMac(t, &s, &u))
	var stopped bool
	for _, c := range s.Changes() {
		stopped = stopped || strings.Contains(c, "bootout")
	}
	if !stopped {
		t.Errorf("the loaded job was not stopped before its plist moved: %v", s.Changes())
	}
	if exists(filepath.Join(home, "Library/LaunchAgents/com.acme.foo.plist")) {
		t.Error("the plist did not move")
	}
	if got := u.Log(); len(got) != 0 {
		t.Errorf("an old client's run asked for a quit or a reset: %v", got)
	}
	noSecret(t, "the stream", goldenText(t, "uninstall/job-oldclient"))
	noSecret(t, "the log", startupLog(t, home))
}

// A late answer, one without the number of the question, and one to a question
// that was never asked are all no-pending-quit; the right number ends the run.
func TestGoldenUninstallStaleAnswerIsRefused(t *testing.T) {
	_, sim := playUninstall(t, "pending-stale", macOptions{running: true, stays: 5})
	if !bundleExists(sim) {
		t.Error("the app was removed although the person skipped it")
	}
	if got := strings.Join(sim.Log(), "|"); got != "quit Acme Foo|quit Acme Foo" {
		t.Errorf("the system was asked %v", sim.Log())
	}
}
