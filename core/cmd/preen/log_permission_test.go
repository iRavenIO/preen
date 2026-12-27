//go:build preentest

package main

import (
	"strings"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/records"
)

// preen log shows the permission lines and the new fields of the quit, startup
// and run lines in plain words, and never the argument of a job or anything of
// a privacy database. An old line reads as before.
func TestLogShowsPermissionLinesAndNewFields(t *testing.T) {
	buildHome(t)
	e, err := newApp(strings.NewReader(""), &strings.Builder{}, &strings.Builder{}).engine()
	if err != nil {
		t.Fatal(err)
	}
	st := e.Records()
	at := time.Date(2026, 11, 15, 9, 0, 0, 0, time.UTC)
	zero := 0
	five := 5
	for _, r := range []records.PermissionRecord{
		{Time: at, Action: "reset", State: records.PermissionAsked, Plan: "p1", App: "Example", BundleID: "org.example.app", Service: "Camera", Via: records.ViaPerson},
		{Time: at, Action: "reset", State: records.PermissionDone, Plan: "p1", App: "Example", BundleID: "org.example.app", Service: "Camera", Via: records.ViaPerson,
			Args: []string{"reset", "Camera", "org.example.app"}, Exit: &zero, Verified: records.VerifiedGone},
		{Time: at, Action: "reset", State: records.PermissionFailed, App: "Example", BundleID: "org.example.app", Service: "Microphone", Snapshot: "s1",
			Args: []string{"reset", "Microphone", "org.example.app"}, Exit: &five, Verified: records.VerifiedStillThere, Reason: "reset-left", Detail: "it is still listed"},
		{Time: at, Action: "reset", State: records.PermissionRefused, App: "Example", BundleID: "org.example.app", Service: "All", Reason: "refused", Detail: "no"},
		{Time: at, Action: "reset", State: records.PermissionSkipped, App: "Example", BundleID: "org.example.app", Service: "Photos", Reason: "app-incomplete"},
		{Time: at, Action: "reset", State: records.PermissionDone, App: "Example", BundleID: "org.example.app", Service: "Accessibility", Via: records.ViaRoot,
			Args: []string{"reset", "Accessibility", "org.example.app"}, Exit: &zero, Verified: records.VerifiedUnknown},
	} {
		if err := st.AppendPermission(r); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.AppendQuit(records.QuitRecord{Time: at, Name: "Example", BundleID: "org.example.app", State: records.QuitAsked, Plan: "p1", AppKey: "a1", Via: records.ViaUninstall}); err != nil {
		t.Fatal(err)
	}
	if err := st.AppendQuit(records.QuitRecord{Time: at, Name: "Example", BundleID: "org.example.app", State: records.QuitAsked}); err != nil {
		t.Fatal(err)
	}
	if err := st.AppendStartup(records.StartupRecord{Time: at, Action: "stop-job", State: records.StartupDone, Label: "org.example.app.agent", Plan: "p1",
		Runs: []records.StartupRun{{Form: "bootout gui/501/org.example.app.agent", Exit: 0}}}); err != nil {
		t.Fatal(err)
	}
	if err := st.AppendRun(records.Run{Time: at, Plan: "p1", Deleted: 1, Quits: 1, Settings: 2}); err != nil {
		t.Fatal(err)
	}
	if err := st.AppendRun(records.Run{Time: at, Plan: "p2", Deleted: 1, Quits: 0, Settings: 1}); err != nil {
		t.Fatal(err)
	}
	out := runCmd(t, opts{}, "log", "-n", "50").stdout
	for _, want := range []string{
		"perm  asked to reset Camera of Example (org.example.app)",
		"perm  reset Camera of Example (org.example.app), ran tccutil reset Camera org.example.app (exit status 0), checked: gone",
		"perm  the request to reset Microphone of Example (org.example.app) failed, ran tccutil reset Microphone org.example.app (exit status 5), checked: still there: reset-left (it is still listed)",
		"perm  the request to reset All of Example (org.example.app) was refused: refused (no)",
		"perm  skipped the reset of Photos of Example (org.example.app): app-incomplete",
		"perm  reset Accessibility of Example (org.example.app), ran tccutil reset Accessibility org.example.app (exit status 0), could not be checked (as root)",
		"quit  asked Example (org.example.app) to quit for an uninstall",
		"startup org.example.app.agent was ended, ran launchctl bootout gui/501/org.example.app.agent (exit status 0)",
		"1 deleted, 0 trashed, 0 skipped, 0 failed  0 B freed  1 app asked to quit  permissions and settings of 2 apps handled",
		"permissions and settings of 1 app handled",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
	for _, l := range strings.Split(out, "\n") {
		if strings.Contains(l, "asked Example (org.example.app) to quit") && !strings.Contains(l, "for an uninstall") && strings.Contains(l, "uninstall") {
			t.Errorf("a quit of the Memory module says uninstall: %q", l)
		}
	}
	// The JSON list is indented; the check ignores the spacing.
	js := strings.ReplaceAll(runCmd(t, opts{}, "log", "-n", "50", "--json").stdout, `": `, `":`)
	for _, want := range []string{`"kind":"permission"`, `"service":"Camera"`, `"verified":"gone"`, `"via":"uninstall"`, `"quits":1`} {
		if !strings.Contains(js, want) {
			t.Errorf("json lacks %s", want)
		}
	}
}

// A quit that a clean asked is shown "to clean", and a reopen as its own line.
func TestLogPrintsCleanQuit(t *testing.T) {
	var b strings.Builder
	at := time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)
	printQuit(&b, records.QuitRecord{Time: at, Name: "Foo", BundleID: "com.x.foo", State: records.QuitDone, Plan: "p1", Via: records.ViaClean})
	got := b.String()
	if !strings.Contains(got, "Foo (com.x.foo) ended after the request to quit to clean") || strings.Contains(got, "uninstall") {
		t.Errorf("line = %q", got)
	}
}

func TestLogPrintsReopen(t *testing.T) {
	var b strings.Builder
	at := time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)
	printQuit(&b, records.QuitRecord{Time: at, Name: "Foo", BundleID: "com.x.foo", State: records.QuitOpened, Via: records.ViaReopen})
	printQuit(&b, records.QuitRecord{Time: at, Name: "Foo", BundleID: "com.x.foo", State: records.QuitFailed, Via: records.ViaReopen, Detail: "it did not open"})
	got := b.String()
	if !strings.Contains(got, "Preen opened Foo again") || !strings.Contains(got, "Preen could not open Foo again: it did not open") {
		t.Errorf("lines = %q", got)
	}
}
