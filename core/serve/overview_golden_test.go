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
)

// overviewMac is a fake Mac for the Overview: a few caches, a Developer
// folder, a model and a log; the fake memory of installMac; and a startup list
// with a working agent (alpha), two broken agents the person can remove (gone1
// and gone2), an all-users agent, a broken agent of Apple's and a broken agent
// of an app that is gone. Nothing here reads the real Mac, starts launchctl or
// touches a real file.
func overviewMac(t *testing.T, sim **engine.StartupSim) func(home string) {
	return func(home string) {
		installMac(t, false)
		s := engine.NewStartupSim(t, home)
		goldenSystemRoot = s.Sys
		goldenUID = strconv.Itoa(os.Getuid())
		t.Cleanup(func() { goldenSystemRoot, goldenUID = "", "" })
		for rel, body := range map[string]string{
			"Library/Caches/Plain/data":                            "0123456789",
			"Library/Caches/com.acme.foo/data":                     "0123456789",
			"Library/Logs/app.log":                                 "log",
			"Library/Developer/Xcode/DerivedData/Proj-abc/Build/x": "build",
			".cache/huggingface/hub/models--a--b/blobs/x":          "model",
			"Documents/keep.txt":                                   "keep",
		} {
			p := filepath.Join(home, rel)
			os.MkdirAll(filepath.Dir(p), 0o755)
			os.WriteFile(p, []byte(body), 0o644)
		}
		// Foo was opened long ago, every other app just now, whatever the day.
		t.Cleanup(apps.SetLastOpenedForTest(func(p string) (time.Time, bool) {
			if strings.HasSuffix(p, "/Foo.app") {
				return time.Date(2015, 1, 1, 0, 0, 0, 0, time.UTC), true
			}
			return time.Now(), true
		}))
		s.App("Foo", "com.acme.foo")
		s.Agent("com.example.alpha", true, 812, false)
		s.AgentRunning("com.example.gone1", "/usr/local/bin/missing1", false, 0, false)
		s.AgentRunning("com.example.gone2", "/usr/local/bin/missing2", false, 0, false)
		s.AllUsersAgent("com.example.sys1", false, 0)
		s.AgentRunning("com.apple.brokenthing", "/usr/local/bin/missing3", false, 0, false)
		s.AgentWithSecrets("com.example.zsecret", "/usr/local/bin/missing4")
		s.AgentRunning("com.gone.helper", "/Applications/Gone.app/Contents/MacOS/Gone", false, 0, false)
		*sim = s
	}
}

func TestGoldenOverviewScan(t *testing.T) {
	var sim *engine.StartupSim
	home := runGolden(t, "overview/scan", overviewMac(t, &sim))
	// The Overview removes nothing and changes nothing.
	if got := sim.Changes(); len(got) != 0 {
		t.Errorf("the Overview changed launchd: %v", got)
	}
	for _, rel := range []string{"Library/Caches/Plain/data", "Library/LaunchAgents/com.example.gone1.plist", "Documents/keep.txt"} {
		if !exists(filepath.Join(home, rel)) {
			t.Errorf("%s is gone after an Overview scan", rel)
		}
	}
	noSecret(t, "the stream", goldenText(t, "overview/scan"))
}

func TestGoldenOverviewSkip(t *testing.T) {
	var sim *engine.StartupSim
	runGolden(t, "overview/skip", overviewMac(t, &sim))
}

func TestGoldenOverviewErrors(t *testing.T) {
	var sim *engine.StartupSim
	runGolden(t, "overview/errors", overviewMac(t, &sim))
}

// A run with storage only: the item goes, no startup row is touched, and the
// run says it removed no startup row.
func TestGoldenOverviewStorageOnly(t *testing.T) {
	var sim *engine.StartupSim
	home := runGolden(t, "overview/storage-only", overviewMac(t, &sim))
	if exists(filepath.Join(home, "Library/Caches/Plain")) {
		t.Error("the storage item was not removed")
	}
	if !exists(filepath.Join(sim.AgentDir(), "com.example.gone1.plist")) || !exists(filepath.Join(home, "Documents/keep.txt")) {
		t.Error("something that was not in the plan is gone")
	}
	if got := sim.Changes(); len(got) != 0 {
		t.Errorf("launchd was changed by a storage-only plan: %v", got)
	}
}

// Storage plus the two broken rows the person can remove.
func TestGoldenOverviewStorageAndRows(t *testing.T) {
	var sim *engine.StartupSim
	home := runGolden(t, "overview/with-rows", overviewMac(t, &sim))
	if exists(filepath.Join(home, "Library/Caches/Plain")) {
		t.Error("the storage item was not removed")
	}
	for _, l := range []string{"com.example.gone1", "com.example.gone2", "com.example.zsecret"} {
		if exists(filepath.Join(sim.AgentDir(), l+".plist")) || !exists(filepath.Join(home, ".Trash", l+".plist")) {
			t.Errorf("%s did not go to the Trash", l)
		}
	}
	for _, l := range []string{"com.example.alpha", "com.apple.brokenthing", "com.gone.helper"} {
		if !exists(filepath.Join(sim.AgentDir(), l+".plist")) {
			t.Errorf("%s was moved", l)
		}
	}
	log := startupLog(t, home)
	if n := strings.Count(log, `"kind":"startup"`); n != 6 {
		t.Errorf("the log has %d startup lines:\n%s", n, log)
	}
	// No argument or environment value is in the stream or the log.
	noSecret(t, "the stream", goldenText(t, "overview/with-rows"))
	noSecret(t, "the log", log)
}

// Rows that are not broken, not removable, unknown or listed twice are refused
// or ignored with a reason; the plan holds only what the engine derives.
func TestGoldenOverviewRefusedRows(t *testing.T) {
	var sim *engine.StartupSim
	home := runGolden(t, "overview/refused", overviewMac(t, &sim))
	for _, l := range []string{"com.example.alpha", "com.apple.brokenthing", "com.example.sys1", "com.gone.helper"} {
		p := filepath.Join(sim.AgentDir(), l+".plist")
		if l == "com.example.sys1" {
			p = filepath.Join(sim.Sys, "Library/LaunchAgents", l+".plist")
		}
		if !exists(p) {
			t.Errorf("%s was moved", l)
		}
	}
	if !exists(filepath.Join(home, "Documents/keep.txt")) {
		t.Error("an unplanned file was removed")
	}
	noSecret(t, "the stream", goldenText(t, "overview/refused"))
	noSecret(t, "the log", startupLog(t, home))
}

// A row that changed after the list is skipped, and the next row still runs.
func TestGoldenOverviewChangedRow(t *testing.T) {
	var sim *engine.StartupSim
	home := runGolden(t, "overview/changed", overviewMac(t, &sim))
	if exists(filepath.Join(sim.AgentDir(), "com.example.gone2.plist")) || !exists(filepath.Join(home, ".Trash", "com.example.gone2.plist")) {
		t.Error("the second row was not removed")
	}
}

// The person's count must be the plan's: a wrong one runs nothing and spends
// the plan.
func TestGoldenOverviewCountMismatch(t *testing.T) {
	var sim *engine.StartupSim
	home := runGolden(t, "overview/count", overviewMac(t, &sim))
	if !exists(filepath.Join(home, "Library/Caches/Plain/data")) || !exists(filepath.Join(sim.AgentDir(), "com.example.gone1.plist")) {
		t.Error("something was removed by a refused run")
	}
	if got := sim.Changes(); len(got) != 0 {
		t.Errorf("launchd was changed: %v", got)
	}
}
