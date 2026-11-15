//go:build preentest

package root

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

const helperID = "org.vendor.helperd"

// installWithHelper installs an app whose Info.plist names helperID in
// SMPrivilegedExecutables, as the app of a privileged helper tool does.
func (w *world) installWithHelper(name, id string) {
	w.write(filepath.Join(w.sys, "Applications", name+".app", "Contents", "Info.plist"),
		`<?xml version="1.0" encoding="UTF-8"?><plist version="1.0"><dict><key>CFBundleIdentifier</key><string>`+id+
			`</string><key>SMPrivilegedExecutables</key><dict><key>`+helperID+`</key><string>anchor apple</string></dict></dict></plist>`)
}

// Mutation caught: the ids named by SMPrivilegedExecutables are not counted as
// carried by the installed app, so the helper tool of an installed app is
// moved to the Trash. The same file is accepted once the app is gone, which
// shows the refusal comes from the app and not from the file.
func TestHelperToolOfInstalledAppIsRefused(t *testing.T) {
	w := newWorld(t)
	tool := w.lib("PrivilegedHelperTools", helperID)
	w.write(tool, "bin")
	w.installWithHelper("Owner", "us.example.owner")
	res := w.remove(helperID, "/Library/PrivilegedHelperTools/"+helperID)
	w.wantRefused(res, ReasonInstalled)
	if !exists(tool) || len(w.trashNames()) != 0 {
		t.Error("the helper tool moved")
	}
	if err := os.RemoveAll(filepath.Join(w.sys, "Applications", "Owner.app")); err != nil {
		t.Fatal(err)
	}
	res = w.remove(helperID, "/Library/PrivilegedHelperTools/"+helperID)
	if res.State != StateDone {
		t.Fatalf("after the app is gone: %+v", res)
	}
	if exists(tool) {
		t.Error("the original is still there")
	}
}

// Mutation caught: stop-daemon does not count the ids of SMPrivilegedExecutables
// as installed, so the daemon of an installed app is stopped. The same daemon is
// accepted once the app is gone.
func TestDaemonOfInstalledAppIsRefused(t *testing.T) {
	w := newWorld(t)
	w.daemon(helperID+".plist", helperID)
	w.installWithHelper("Owner", "us.example.owner")
	res, err := StopDaemon(context.Background(), w.log, helperID, helperID, Options{})
	if err != nil {
		t.Fatal(err)
	}
	w.wantRefused(res, ReasonInstalled)
	if w.bootCount() != 0 {
		t.Error("launchctl was called")
	}
	if err := os.RemoveAll(filepath.Join(w.sys, "Applications", "Owner.app")); err != nil {
		t.Fatal(err)
	}
	res, err = StopDaemon(context.Background(), w.log, helperID, helperID, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if res.State == StateRefused {
		t.Fatalf("after the app is gone: %+v", res)
	}
}
