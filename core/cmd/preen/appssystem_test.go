//go:build preentest

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gitlab.com/koushamad/preen/core/plan"
)

const sysDaemonPlist = `<?xml version="1.0"?><plist version="1.0"><dict><key>Label</key><string>%s</string></dict></plist>`

// systemFiles puts files of the installed app and of the gone app under the
// fake /Library: a launch daemon, a privileged helper and a support folder
// (whose path holds a space) for each.
func (e *appsEnv) systemFiles(t *testing.T) {
	t.Helper()
	for _, id := range []string{"com.acme.foo", "com.gone.old.app"} {
		putText(t, filepath.Join(e.sys, "Library/LaunchDaemons", id+".plist"), strings.Replace(sysDaemonPlist, "%s", id, 1))
		putText(t, filepath.Join(e.sys, "Library/PrivilegedHelperTools", id), "helper")
		putText(t, filepath.Join(e.sys, "Library/Application Support", id, "x"), "data")
		old := time.Now().Add(-60 * 24 * time.Hour)
		for _, p := range []string{filepath.Join(e.sys, "Library/Application Support", id, "x"), filepath.Join(e.sys, "Library/Application Support", id)} {
			if err := os.Chtimes(p, old, old); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestScanApplicationsShowsSystemFilesAndTheCommands(t *testing.T) {
	e := appsHome(t)
	e.systemFiles(t)
	r := runCmd(t, opts{}, "scan", "applications")
	if r.code != 0 {
		t.Fatalf("exit %d: %s", r.code, r.err)
	}
	golden(t, "scan-applications-system.txt", e.norm(r.stdout))
	out := r.stdout
	if n := strings.Count(out, "needs an administrator"); n != 6+1 { // six items, one heading of the block
		t.Errorf("%d times 'needs an administrator'\n%s", n, out)
	}
	leftSupport := filepath.Join(e.sys, "Library/Application Support/com.gone.old.app")
	for _, line := range []string{
		"    sudo preen root stop-daemon com.gone.old.app com.gone.old.app\n",
		"    sudo preen root remove-system-file com.gone.old.app " + filepath.Join(e.sys, "Library/LaunchDaemons/com.gone.old.app.plist") + "\n",
		"    sudo preen root remove-system-file com.gone.old.app " + filepath.Join(e.sys, "Library/PrivilegedHelperTools/com.gone.old.app") + "\n",
		"    sudo preen root remove-system-file com.gone.old.app '" + leftSupport + "'\n",
	} {
		if !strings.Contains(out, line) {
			t.Errorf("missing line %q in\n%s", line, out)
		}
	}
	// A helper tool and a support folder have no daemon to stop.
	if n := strings.Count(out, "stop-daemon"); n != 1 {
		t.Errorf("%d stop-daemon lines", n)
	}
	// The installed app's files get no command.
	if strings.Contains(out, "remove-system-file com.acme.foo") {
		t.Errorf("a command for a file of an installed app:\n%s", out)
	}
	if n := strings.Count(out, "goes after the app is uninstalled"); n != 3 {
		t.Errorf("%d lines say 'goes after the app is uninstalled'", n)
	}
	// Under its app, and among the leftovers.
	app := out[strings.Index(out, "Acme Foo (com.acme.foo)"):]
	app = app[:strings.Index(app, "\n\n")]
	if n := strings.Count(app, "system"); n < 3 || !strings.Contains(app, "a launch daemon") {
		t.Errorf("the files are not under their app:\n%s", app)
	}
}

func TestScanApplicationsJSONCarriesTheSystemFields(t *testing.T) {
	e := appsHome(t)
	e.systemFiles(t)
	r := runCmd(t, opts{}, "scan", "applications", "--json")
	var out struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &out); err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, it := range out.Items {
		if it["part"] != "system" {
			continue
		}
		n++
		if it["risk"] != "never-auto" || it["remove"] != "trash" || it["blocked"] != "needs-admin" || it["blocked_by"] == "" ||
			it["app_default"] == true || it["preselected"] == true || it["module"] != "applications" {
			t.Errorf("fields: %v", it)
		}
		switch it["group"] {
		case "installed-apps":
			if it["app_key"] == "" || it["app"] != "com.acme.foo" || it["rule"] != "apps.part" {
				t.Errorf("under its app: %v", it)
			}
		case "leftovers":
			if it["app_key"] != nil || it["app"] != "com.gone.old.app" || it["rule"] != "apps.leftover" {
				t.Errorf("leftover: %v", it)
			}
		default:
			t.Errorf("group %v", it["group"])
		}
	}
	if n != 6 {
		t.Errorf("%d system items, want 6", n)
	}
}

func TestCleanNeverSelectsASystemItemAndItemGetsTheRefusal(t *testing.T) {
	e := appsHome(t)
	e.systemFiles(t)
	for _, args := range [][]string{
		{"clean", "applications", "--app", "acme foo"},
		{"clean", "applications", "--reset", "com.acme.foo"},
		{"clean", "applications", "--group", "leftovers"},
	} {
		r := runCmd(t, opts{}, args...)
		if r.code != 0 || strings.Contains(r.stdout, "/Library/LaunchDaemons") || strings.Contains(r.stdout, "PrivilegedHelperTools") ||
			strings.Contains(r.stdout, e.sys+"/Library/Application Support") {
			t.Errorf("%v: exit %d\n%s%s", args, r.code, r.stdout, r.err)
		}
	}
	file := filepath.Join(e.sys, "Library/Application Support/com.gone.old.app")
	r := runCmd(t, opts{}, "clean", "applications", "--item", file)
	if !strings.Contains(r.stdout, "needs-admin") || !strings.Contains(r.stdout, systemFileSentence) ||
		!strings.Contains(r.stdout, "sudo preen root remove-system-file com.gone.old.app '"+file+"'") {
		t.Errorf("exit %d\n%s%s", r.code, r.stdout, r.err)
	}
	if !strings.Contains(r.stdout, "Rejected: 1") {
		t.Errorf("not rejected:\n%s", r.stdout)
	}
}

func TestShellQuoteAndTheCommands(t *testing.T) {
	for in, want := range map[string]string{
		"/Library/PrivilegedHelperTools/com.a.b": "/Library/PrivilegedHelperTools/com.a.b",
		"/Library/Application Support/com.a.b":   "'/Library/Application Support/com.a.b'",
		"it's":                                   `'it'\''s'`,
		"":                                       "''",
		"a$b":                                    "'a$b'",
		"a;b":                                    "'a;b'",
	} {
		if got := plan.ShellQuote(in); got != want {
			t.Errorf("ShellQuote(%q) = %q, want %q", in, got, want)
		}
	}
}

// A launch daemon of an app that looks gone but whose program is still there
// is not offered, no command is printed for it, and a note names it.
func TestScanApplicationsPrintsNoCommandForADaemonInUse(t *testing.T) {
	e := appsHome(t)
	putText(t, filepath.Join(e.sys, "opt/homebrew/bin/cloudflared"), "binary")
	body := `<?xml version="1.0"?><plist version="1.0"><dict><key>Label</key><string>com.cloudflare.cloudflared</string>` +
		`<key>ProgramArguments</key><array><string>/opt/homebrew/bin/cloudflared</string></array></dict></plist>`
	putText(t, filepath.Join(e.sys, "Library/LaunchDaemons/com.cloudflare.cloudflared.plist"), body)
	r := runCmd(t, opts{}, "scan", "applications")
	if strings.Contains(r.stdout, "com.cloudflare.cloudflared root") || strings.Contains(r.stdout, "stop-daemon") ||
		strings.Contains(r.stdout, "To remove what needs an administrator") {
		t.Errorf("a command for a daemon in use:\n%s", r.stdout)
	}
	if !strings.Contains(r.stdout, "held back: still in use (com.cloudflare.cloudflared.plist names /opt/homebrew/bin/cloudflared") {
		t.Errorf("no note:\n%s", r.stdout)
	}
}

// Mutation caught: a helper tool that an installed app names in
// SMPrivilegedExecutables is listed as a leftover and gets a command that
// removes it.
func TestScanApplicationsHelperOfInstalledAppGetsNoCommand(t *testing.T) {
	e := appsHome(t)
	putText(t, filepath.Join(e.root, "Acme Foo.app", "Contents", "Info.plist"),
		`<?xml version="1.0"?><plist version="1.0"><dict><key>CFBundleIdentifier</key><string>com.acme.foo</string>`+
			`<key>CFBundleName</key><string>Acme Foo</string><key>SMPrivilegedExecutables</key><dict>`+
			`<key>org.vendor.helperd</key><string>anchor apple</string></dict></dict></plist>`)
	putText(t, filepath.Join(e.sys, "Library/PrivilegedHelperTools", "org.vendor.helperd"), "helper")
	r := runCmd(t, opts{}, "scan", "applications")
	if r.code != 0 {
		t.Fatalf("exit %d: %s", r.code, r.err)
	}
	out := r.stdout
	if !strings.Contains(out, "org.vendor.helperd") || !strings.Contains(out, "goes after the app is uninstalled") {
		t.Errorf("the helper is not listed under its app:\n%s", out)
	}
	if strings.Contains(out, "remove-system-file org.vendor.helperd") || strings.Contains(out, "stop-daemon org.vendor.helperd") {
		t.Errorf("a command for the helper of an installed app:\n%s", out)
	}
}
