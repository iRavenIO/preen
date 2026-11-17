//go:build preentest

package main

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"gitlab.com/koushamad/preen/core/engine"
	"gitlab.com/koushamad/preen/core/memory"
	"gitlab.com/koushamad/preen/core/perms"
)

// Nothing here asks a real process, launchd or tccutil: the apps, the jobs and
// the permissions are those of an engine.UninstallSim.

type macWorld struct {
	*appsEnv
	t       *testing.T
	sim     *engine.UninstallSim
	app     *engine.SimApp
	running map[string]string
}

// uninstallWorld is the fake home of the apps tests with Acme Foo on a fake Mac.
func uninstallWorld(t *testing.T, running bool) *macWorld {
	t.Helper()
	e := appsHome(t)
	sim := engine.NewUninstallSim(t)
	app := sim.AddApp("Acme Foo", "com.acme.foo", filepath.Join(e.root, "Acme Foo.app"), running)
	sim.AddJob(app, "com.acme.foo.helper", running)
	sim.SetPerms(engine.SimPermissions(
		engine.SimGrant{App: app, Service: "kTCCServiceCamera", State: perms.AuthAllowed},
		engine.SimGrant{App: app, Service: "kTCCServiceScreenCapture", State: perms.AuthAllowed},
		engine.SimGrant{App: app, Service: "location", State: perms.StateHasSettings},
		engine.SimGrant{App: app, Service: "kTCCServiceMicrophone", State: perms.AuthDenied, Path: "/Users/x/bin/tool"},
		engine.SimGrant{AppID: "com.gone.old.app", Gone: true, Service: "kTCCServiceCamera", State: perms.AuthAllowed},
	))
	w := &macWorld{appsEnv: e, t: t, sim: sim, app: app}
	if running {
		w.running = map[string]string{"com.acme.foo": "Acme Foo"}
	}
	return w
}

func (w *macWorld) cmd(o opts, args ...string) result {
	w.t.Helper()
	o.running = w.running
	return runCmd(w.t, o, args...)
}

func (w *macWorld) asked() string { return strings.Join(w.sim.Log(), "|") }

func (w *macWorld) bundleThere() bool { return exists(w.app.Path) }

const cleanAcme = "applications"

// A dry run of an app that runs says what would be quit, stopped and reset, and
// changes nothing.
func TestCleanQuitDryRunSaysWhatWouldHappen(t *testing.T) {
	w := uninstallWorld(t, true)
	before := snapshot(t, w.home)
	r := w.cmd(opts{}, "clean", cleanAcme, "--app", "Acme Foo", "--quit")
	if r.code != 0 {
		t.Fatalf("exit %d\n%s%s", r.code, r.stdout, r.err)
	}
	golden(t, "clean-quit-dry.txt", w.norm(r.stdout))
	for _, want := range []string{"would first ask Acme Foo to quit", "running now: Acme Foo", "would stop its job com.acme.foo.helper",
		"would reset: Camera, Screen recording", "left for you in System Settings: Location Services"} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("the dry run lacks %q", want)
		}
	}
	if w.asked() != "" || !w.app.Running || !w.bundleThere() || !same(before, snapshot(t, w.home)) {
		t.Errorf("a dry run changed the Mac: %v", w.sim.Log())
	}
	// Without --quit the dry run says the same: it only plans.
	r2 := w.cmd(opts{}, "clean", cleanAcme, "--app", "Acme Foo")
	if r2.stdout != r.stdout {
		t.Errorf("a dry run without --quit differs:\n%s", r2.stdout)
	}
}

// A real run of an app that runs needs --quit, and then a yes.
func TestCleanApplyOfARunningAppNeedsQuitAndAYes(t *testing.T) {
	w := uninstallWorld(t, true)
	r := w.cmd(opts{}, "clean", cleanAcme, "--app", "Acme Foo", "--apply")
	if r.code != exitUsage || !strings.Contains(r.err, "Acme Foo is running; add --quit to quit it first") || r.stdout != "" {
		t.Errorf("without --quit: exit %d %q %q", r.code, r.stdout, r.err)
	}
	r = w.cmd(opts{}, "clean", cleanAcme, "--app", "Acme Foo", "--apply", "--quit")
	if r.code != exitUsage || !strings.Contains(r.err, "stdin is not a terminal; add --yes") {
		t.Errorf("without a terminal: exit %d %q", r.code, r.err)
	}
	r = w.cmd(opts{terminal: true, stdin: "n\n"}, "clean", cleanAcme, "--app", "Acme Foo", "--apply", "--quit")
	if r.code != exitDeclined || !strings.Contains(r.err, "Acme Foo will be asked to quit") || !strings.Contains(r.stdout, "Nothing was quit or removed.") {
		t.Errorf("a no: exit %d %q %q", r.code, r.stdout, r.err)
	}
	if w.asked() != "" || !w.app.Running || !w.bundleThere() {
		t.Errorf("a refusal changed the Mac: %v", w.sim.Log())
	}
}

func TestCleanQuitApplyWithYes(t *testing.T) {
	w := uninstallWorld(t, true)
	r := w.cmd(opts{}, "clean", cleanAcme, "--app", "Acme Foo", "--apply", "--quit", "--yes")
	if r.code != 0 {
		t.Fatalf("exit %d\n%s%s", r.code, r.stdout, r.err)
	}
	golden(t, "clean-quit-apply.txt", w.norm(strings.ReplaceAll(r.stdout, "\n  ", "\n  ")))
	if got := w.asked(); got != "quit Acme Foo|stop com.acme.foo.helper|reset Camera com.acme.foo|reset ScreenCapture com.acme.foo" {
		t.Errorf("the system was asked %v", w.sim.Log())
	}
	if w.bundleThere() || w.app.Running {
		t.Error("the app is still there")
	}
	// The log shows the quit, the stop and the resets, and preen log prints them.
	lg := w.cmd(opts{}, "log")
	for _, want := range []string{"quit", "Camera", "ScreenCapture"} {
		if !strings.Contains(lg.stdout, want) {
			t.Errorf("preen log lacks %q:\n%s", want, lg.stdout)
		}
	}
}

func TestCleanQuitYesAtATerminal(t *testing.T) {
	w := uninstallWorld(t, true)
	r := w.cmd(opts{terminal: true, stdin: "y\n"}, "clean", cleanAcme, "--app", "Acme Foo", "--apply", "--quit")
	if r.code != 0 || !strings.Contains(r.err, "Acme Foo will be asked to quit, the way Quit in the Dock does") {
		t.Fatalf("exit %d\n%s%s", r.code, r.stdout, r.err)
	}
	if w.bundleThere() {
		t.Error("the app is still there")
	}
}

// An app that stays running is asked about at the terminal: ask again, Force Quit
// typed, or skip. Without a terminal it is skipped; --yes never means Force Quit.
func TestCleanQuitAppThatStays(t *testing.T) {
	t.Run("ask again", func(t *testing.T) {
		w := uninstallWorld(t, true)
		w.app.Stays = 1
		r := w.cmd(opts{terminal: true, stdin: "y\nagain\n"}, "clean", cleanAcme, "--app", "Acme Foo", "--apply", "--quit")
		if r.code != 0 || !strings.Contains(r.err, "Acme Foo did not quit") || !strings.Contains(r.err, "type again") {
			t.Fatalf("exit %d\n%s%s", r.code, r.stdout, r.err)
		}
		if got := w.asked(); !strings.HasPrefix(got, "quit Acme Foo|quit Acme Foo|") || strings.Contains(got, "force") || w.bundleThere() {
			t.Errorf("the system was asked %v", w.sim.Log())
		}
	})
	t.Run("force quit is typed", func(t *testing.T) {
		w := uninstallWorld(t, true)
		w.app.Stays = 3
		r := w.cmd(opts{terminal: true, stdin: "force\n"}, "clean", cleanAcme, "--app", "Acme Foo", "--apply", "--quit", "--yes")
		if r.code != 0 || !strings.Contains(r.err, "type force to Force Quit it (unsaved changes in Acme Foo are lost)") {
			t.Fatalf("exit %d\n%s%s", r.code, r.stdout, r.err)
		}
		if got := w.asked(); !strings.HasPrefix(got, "quit Acme Foo|force Acme Foo|") || w.bundleThere() || !strings.Contains(r.stdout, "force quit at your word") {
			t.Errorf("the system was asked %v\n%s", w.sim.Log(), r.stdout)
		}
	})
	t.Run("a yes is not a force", func(t *testing.T) {
		w := uninstallWorld(t, true)
		w.app.Stays = 3
		r := w.cmd(opts{terminal: true, stdin: "yes\n"}, "clean", cleanAcme, "--app", "Acme Foo", "--apply", "--quit", "--yes")
		if strings.Contains(w.asked(), "force") || !w.bundleThere() || !strings.Contains(r.stdout, "was not quit (owner-running:") {
			t.Errorf("the system was asked %v\n%s", w.sim.Log(), r.stdout)
		}
	})
	t.Run("enter skips", func(t *testing.T) {
		w := uninstallWorld(t, true)
		w.app.Stays = 3
		r := w.cmd(opts{terminal: true, stdin: "\n"}, "clean", cleanAcme, "--app", "Acme Foo", "--apply", "--quit", "--yes")
		if w.asked() != "quit Acme Foo" || !w.bundleThere() || !strings.Contains(r.stdout, "nothing of it was removed") {
			t.Errorf("the system was asked %v\n%s", w.sim.Log(), r.stdout)
		}
	})
	t.Run("no terminal skips", func(t *testing.T) {
		w := uninstallWorld(t, true)
		w.app.Stays = 3
		r := w.cmd(opts{}, "clean", cleanAcme, "--app", "Acme Foo", "--apply", "--quit", "--yes")
		if w.asked() != "quit Acme Foo" || !w.bundleThere() || strings.Contains(r.err, "type force") {
			t.Errorf("the system was asked %v\n%s%s", w.sim.Log(), r.stdout, r.err)
		}
	})
}

// --keep-settings leaves the permissions alone.
func TestCleanKeepSettings(t *testing.T) {
	w := uninstallWorld(t, false)
	r := w.cmd(opts{}, "clean", cleanAcme, "--app", "Acme Foo", "--apply", "--keep-settings")
	if r.code != 0 || strings.Contains(r.stdout, "Permissions and settings") {
		t.Fatalf("exit %d\n%s%s", r.code, r.stdout, r.err)
	}
	for _, l := range w.sim.Log() {
		if strings.HasPrefix(l, "reset") {
			t.Errorf("a permission was reset: %v", w.sim.Log())
		}
	}
	if w.bundleThere() {
		t.Error("the app is still there")
	}
}

// By default the permissions go with the app.
func TestCleanDefaultResetsPermissionsWithTheApp(t *testing.T) {
	w := uninstallWorld(t, false)
	r := w.cmd(opts{}, "clean", cleanAcme, "--app", "Acme Foo")
	golden(t, "clean-app-settings-dry.txt", w.norm(r.stdout))
	if w.asked() != "" {
		t.Errorf("a dry run asked the system: %v", w.sim.Log())
	}
	r = w.cmd(opts{}, "clean", cleanAcme, "--app", "Acme Foo", "--apply")
	if r.code != 0 || !strings.Contains(r.stdout, "reset: Camera (checked), Screen recording (checked)") {
		t.Errorf("exit %d\n%s%s", r.code, r.stdout, r.err)
	}
}

// --json carries the quits and the settings, and nothing of a job's arguments.
func TestCleanJSONHasTheQuitsAndSettings(t *testing.T) {
	w := uninstallWorld(t, true)
	r := w.cmd(opts{}, "clean", cleanAcme, "--app", "Acme Foo", "--quit", "--json")
	var j struct {
		Quits    []map[string]any `json:"quits"`
		Settings []map[string]any `json:"settings"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &j); err != nil || len(j.Quits) != 1 || len(j.Settings) != 1 {
		t.Fatalf("%v\n%s", err, r.stdout)
	}
	if j.Quits[0]["state"] != "would-quit" {
		t.Errorf("%v", j.Quits[0])
	}
	for _, bad := range []string{"arguments", "environment", "ProgramArguments", engine.SimSecret} {
		if strings.Contains(r.stdout, bad) {
			t.Errorf("the output holds %q", bad)
		}
	}
}

// An app the flow may not quit is refused in the plan, with its reason, and
// nothing of it is removed.
func TestCleanQuitRefusedApp(t *testing.T) {
	w := uninstallWorld(t, true)
	w.app.Refuse = &memory.Refusal{Reason: memory.UninstallRefused, Detail: "Acme Foo is a protected app: quit it yourself"}
	r := w.cmd(opts{}, "clean", cleanAcme, "--app", "Acme Foo", "--quit")
	golden(t, "clean-quit-refused.txt", w.norm(r.stdout))
	if !strings.Contains(r.stdout, "quit-refused") || w.asked() != "" || !w.bundleThere() {
		t.Errorf("%v\n%s", w.sim.Log(), r.stdout)
	}
}

func TestPermissionsListsByApp(t *testing.T) {
	w := uninstallWorld(t, false)
	r := w.cmd(opts{}, "permissions")
	if r.code != 0 {
		t.Fatalf("exit %d\n%s%s", r.code, r.stdout, r.err)
	}
	golden(t, "permissions.txt", w.norm(r.stdout))
	for _, want := range []string{"Acme Foo (com.acme.foo)", "Camera", "Preen can reset it", "only in System Settings (location)",
		"Apps no longer installed", "com.gone.old.app", "a program, tool"} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("the list lacks %q:\n%s", want, r.stdout)
		}
	}
	if strings.Contains(r.stdout, "/Users/x") {
		t.Errorf("a program path is shown whole:\n%s", r.stdout)
	}
}

func TestPermissionsByServiceAndFilters(t *testing.T) {
	w := uninstallWorld(t, false)
	r := w.cmd(opts{}, "permissions", "--by-service")
	golden(t, "permissions-by-service.txt", w.norm(r.stdout))
	if !strings.Contains(r.stdout, "Camera: 2 apps") {
		t.Errorf("by service:\n%s", r.stdout)
	}
	r = w.cmd(opts{}, "permissions", "--app", "com.acme.foo")
	if r.code != 0 || strings.Contains(r.stdout, "no longer installed") || !strings.Contains(r.stdout, "Acme Foo") {
		t.Errorf("--app: exit %d\n%s", r.code, r.stdout)
	}
	r = w.cmd(opts{}, "permissions", "--service", "Camera", "--by-service")
	if r.code != 0 || strings.Contains(r.stdout, "Microphone") || !strings.Contains(r.stdout, "Camera: 2 apps") {
		t.Errorf("--service: exit %d\n%s", r.code, r.stdout)
	}
	r = w.cmd(opts{}, "permissions", "--app", "Nobody")
	if r.code != exitUsage || !strings.Contains(r.err, `no permission matches --app "Nobody"`) || r.stdout != "" {
		t.Errorf("an unknown app: exit %d %q %q", r.code, r.stdout, r.err)
	}
	r = w.cmd(opts{}, "permissions", "extra")
	if r.code != exitUsage {
		t.Errorf("an argument: exit %d", r.code)
	}
}

func TestPermissionsJSON(t *testing.T) {
	w := uninstallWorld(t, false)
	r := w.cmd(opts{}, "permissions", "--json")
	golden(t, "permissions.json", w.norm(r.stdout))
	var j struct {
		Sources []map[string]any `json:"sources"`
		Rows    []map[string]any `json:"rows"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &j); err != nil || len(j.Rows) != 5 || len(j.Sources) == 0 {
		t.Fatalf("%v\n%s", err, r.stdout)
	}
	allowed := map[string]bool{"source": true, "service": true, "plain": true, "group": true, "role": true, "target": true, "state": true,
		"client": true, "client_kind": true, "section": true, "app": true, "app_id": true, "match": true, "why": true,
		"remove": true, "pane": true, "detail": true, "service_key": true, "tool": true, "db": true, "read_by": true,
		"remove_why": true, "bucket": true}
	for _, row := range j.Rows {
		for k := range row {
			if !allowed[k] {
				t.Errorf("a row has the field %q", k)
			}
		}
	}
}

// What cannot be read is unknown, with the reason and the Full Disk Access hint,
// never none.
func TestPermissionsUnreadableIsUnknown(t *testing.T) {
	w := uninstallWorld(t, false)
	w.sim.Unreadable = true
	r := w.cmd(opts{}, "permissions")
	golden(t, "permissions-unreadable.txt", w.norm(r.stdout))
	if !strings.Contains(r.stdout, "tcc-person: unknown (Give Preen Full Disk Access to see them)") {
		t.Errorf("%s", r.stdout)
	}
	j := w.cmd(opts{}, "permissions", "--json")
	if !strings.Contains(j.stdout, `"full_disk_access_needed": true`) {
		t.Errorf("%s", j.stdout)
	}
}

// --leftovers lists the grants of apps and tools that are gone and the command
// line tools, read only; a source that is unknown is named, never left out.
func TestPermissionsLeftovers(t *testing.T) {
	w := uninstallWorld(t, false)
	w.sim.SetPerms(engine.SimPermissions(
		engine.SimGrant{App: w.app, Service: "kTCCServiceCamera", State: perms.AuthAllowed},
		engine.SimGrant{AppID: "com.gone.old.app", Gone: true, Service: "kTCCServiceCamera", State: perms.AuthDenied},
		engine.SimGrant{Orphan: true, Path: "/opt/gone/oldtool", Tool: perms.ToolMissing, Service: "kTCCServiceAccessibility", State: perms.AuthAllowed},
		engine.SimGrant{Orphan: true, Path: "/opt/here/newtool", Tool: perms.ToolPresent, Service: "kTCCServiceAccessibility", State: perms.AuthAllowed},
	))
	before := snapshot(t, w.home)
	r := w.cmd(opts{}, "permissions", "--leftovers")
	if r.code != 0 {
		t.Fatalf("exit %d\n%s%s", r.code, r.stdout, r.err)
	}
	lo := strings.Index(r.stdout, "Leftover permissions")
	cl := strings.Index(r.stdout, "Command line tools")
	if lo < 0 || cl < lo {
		t.Fatalf("%s", r.stdout)
	}
	left, tools := r.stdout[lo:cl], r.stdout[cl:]
	for _, want := range []string{"com.gone.old.app", "denied", "a program, oldtool"} {
		if !strings.Contains(left, want) {
			t.Errorf("leftovers lack %q:\n%s", want, left)
		}
	}
	if !strings.Contains(tools, "a program, newtool") || strings.Contains(left, "newtool") || strings.Contains(tools, "oldtool") ||
		strings.Contains(r.stdout, "Acme Foo") {
		t.Errorf("%s", r.stdout)
	}
	j := w.cmd(opts{}, "permissions", "--leftovers", "--json")
	var out struct {
		Rows []map[string]any `json:"rows"`
	}
	if err := json.Unmarshal([]byte(j.stdout), &out); err != nil || len(out.Rows) != 3 {
		t.Fatalf("%v\n%s", err, j.stdout)
	}
	// The buckets of the JSON are the ones the text lists were made from.
	got := map[string]string{}
	for _, row := range out.Rows {
		got[row["client"].(string)] = row["bucket"].(string)
	}
	if got["com.gone.old.app"] != "leftover" || got["oldtool"] != "leftover" || got["newtool"] != "command-line-tool" {
		t.Errorf("buckets %v", got)
	}
	if !same(before, snapshot(t, w.home)) || w.asked() != "" {
		t.Errorf("a read changed the Mac: %v", w.sim.Log())
	}
	// There is no reset of leftovers in this step.
	if bad := w.cmd(opts{}, "permissions", "reset-leftovers"); bad.code == 0 {
		t.Errorf("reset-leftovers exists: %s", bad.stdout)
	}

	// An unreadable privacy database is named, not shown as an empty list.
	w.sim.Unreadable = true
	u := w.cmd(opts{}, "permissions", "--leftovers")
	if !strings.Contains(u.stdout, "Not read in full, so these lists may be short") || !strings.Contains(u.stdout, "tcc-person: unknown") {
		t.Errorf("%s", u.stdout)
	}
}

func TestPermissionsResetDryRunThenApply(t *testing.T) {
	w := uninstallWorld(t, false)
	r := w.cmd(opts{}, "permissions", "reset", "Acme Foo")
	if r.code != 0 {
		t.Fatalf("exit %d\n%s%s", r.code, r.stdout, r.err)
	}
	golden(t, "permissions-reset-dry.txt", w.norm(r.stdout))
	for _, want := range []string{"tccutil reset Camera com.acme.foo", "tccutil reset ScreenCapture com.acme.foo", "Left for you in System Settings: Location Services"} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("the dry run lacks %q:\n%s", want, r.stdout)
		}
	}
	if w.asked() != "" {
		t.Errorf("a dry run asked the system: %v", w.sim.Log())
	}
	r = w.cmd(opts{}, "permissions", "reset", "Acme Foo", "--apply", "--yes", "--service", "Camera")
	if r.code != 0 {
		t.Fatalf("exit %d\n%s%s", r.code, r.stdout, r.err)
	}
	golden(t, "permissions-reset-apply.txt", w.norm(r.stdout))
	if w.asked() != "reset Camera com.acme.foo" {
		t.Errorf("the system was asked %v", w.sim.Log())
	}
}

func TestPermissionsResetAsksAYes(t *testing.T) {
	w := uninstallWorld(t, false)
	r := w.cmd(opts{}, "permissions", "reset", "Acme Foo", "--apply")
	if r.code != exitUsage || !strings.Contains(r.err, "stdin is not a terminal; add --yes") {
		t.Errorf("no terminal: exit %d %q", r.code, r.err)
	}
	r = w.cmd(opts{terminal: true, stdin: "n\n"}, "permissions", "reset", "Acme Foo", "--apply")
	if r.code != exitDeclined || !strings.Contains(r.err, "It will ask again the next time it needs them") || w.asked() != "" {
		t.Errorf("a no: exit %d %q %v", r.code, r.err, w.sim.Log())
	}
	r = w.cmd(opts{terminal: true, stdin: "y\n"}, "permissions", "reset", "Acme Foo", "--apply")
	if r.code != 0 || w.asked() != "reset Camera com.acme.foo|reset ScreenCapture com.acme.foo" {
		t.Errorf("a yes: exit %d %v\n%s%s", r.code, w.sim.Log(), r.stdout, r.err)
	}
}

func TestPermissionsResetRefusals(t *testing.T) {
	w := uninstallWorld(t, false)
	for name, c := range map[string]struct {
		o    opts
		args []string
		want string
	}{
		"root":             {opts{root: true}, []string{"permissions", "reset", "Acme Foo", "--apply", "--yes"}, "never as root"},
		"unknown app":      {opts{}, []string{"permissions", "reset", "Nobody"}, `no installed app with a permission is named "Nobody"`},
		"yes without more": {opts{}, []string{"permissions", "reset", "Acme Foo", "--yes"}, "--yes goes with --apply"},
		"no name":          {opts{}, []string{"permissions", "reset"}, "takes exactly one argument"},
		"empty name":       {opts{}, []string{"permissions", "reset", " "}, "NAME is empty"},
	} {
		r := w.cmd(c.o, c.args...)
		if r.code != exitUsage || !strings.Contains(r.err, c.want) || r.stdout != "" {
			t.Errorf("%s: exit %d %q %q", name, r.code, r.stdout, r.err)
		}
	}
	if w.asked() != "" {
		t.Errorf("a refusal asked the system: %v", w.sim.Log())
	}
	// An app that holds nothing Preen can reset has nothing to do.
	w.sim.SetPerms(engine.SimPermissions(engine.SimGrant{App: w.app, Service: "location", State: perms.StateHasSettings}))
	r := w.cmd(opts{}, "permissions", "reset", "Acme Foo")
	if r.code != 0 || !strings.Contains(r.stdout, "has nothing that Preen can reset") {
		t.Errorf("exit %d\n%s%s", r.code, r.stdout, r.err)
	}
}

func TestPermissionsResetJSON(t *testing.T) {
	w := uninstallWorld(t, false)
	r := w.cmd(opts{}, "permissions", "reset", "Acme Foo", "--json")
	var j struct {
		DryRun bool             `json:"dry_run"`
		Items  []map[string]any `json:"items"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &j); err != nil || !j.DryRun || len(j.Items) != 2 || j.Items[0]["command"] != "tccutil reset Camera com.acme.foo" {
		t.Errorf("%v\n%s", err, r.stdout)
	}
}
