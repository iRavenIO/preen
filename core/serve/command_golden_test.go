//go:build preentest

package serve

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The streams below run a scan, a plan and an execute of a command item
// against the real engine. The tool is a script below the fake home, where a
// test build looks for binaries; no real tool runs.

const simUDID = "A1B2C3D4-0000-4000-8000-000000000002"

func simulatorSetup(removes bool) func(home string) {
	return func(home string) {
		devRoot := filepath.Join(home, "Library/Developer/CoreSimulator/Devices")
		data := filepath.Join(devRoot, simUDID, "data")
		put := func(p, s string) {
			os.MkdirAll(filepath.Dir(p), 0o755)
			os.WriteFile(p, []byte(s), 0o644)
		}
		put(filepath.Join(data, "Library/a.bin"), strings.Repeat("x", 3000))
		put(filepath.Join(home, "fixtures/devices.json"), fmt.Sprintf(
			`{"devices": {"com.apple.CoreSimulator.SimRuntime.iOS-26-5": [{"dataPath": %q, "udid": %q, "isAvailable": false, "state": "Shutdown", "name": "Old iPhone"}]}}`,
			data, simUDID))
		put(filepath.Join(home, "fixtures/runtimes.json"), "{}")
		del := "exit 1"
		if removes {
			del = fmt.Sprintf("[ -n \"$4\" ] && rm -rf '%s'/\"$4\"", devRoot)
		}
		script := fmt.Sprintf(`#!/bin/sh
echo "$*" >> '%s'
case "$*" in
  *"runtime list"*) cat '%s';;
  *"list -j devices"*) cat '%s';;
  *"simctl delete"*) %s;;
  *) exit 9;;
esac
`, filepath.Join(home, "fixtures/xcrun.log"), filepath.Join(home, "fixtures/runtimes.json"),
			filepath.Join(home, "fixtures/devices.json"), del)
		bin := filepath.Join(home, "usr/bin/xcrun")
		os.MkdirAll(filepath.Dir(bin), 0o755)
		os.WriteFile(bin, []byte(script), 0o755)
		os.Chmod(bin, 0o755)
	}
}

func calls(home string) string {
	b, _ := os.ReadFile(filepath.Join(home, "fixtures/xcrun.log"))
	return string(b)
}

func TestGoldenCommandItemDryRun(t *testing.T) {
	home := runGolden(t, "command", simulatorSetup(true))
	if !exists(filepath.Join(home, "Library/Developer/CoreSimulator/Devices", simUDID)) {
		t.Error("a dry run removed the simulator")
	}
	if strings.Contains(calls(home), "simctl delete") {
		t.Errorf("a dry run ran the removing command:\n%s", calls(home))
	}
}

func TestGoldenCommandItemFailsWithItsDetail(t *testing.T) {
	home := runGolden(t, "commandfail", simulatorSetup(false))
	if !exists(filepath.Join(home, "Library/Developer/CoreSimulator/Devices", simUDID)) {
		t.Error("the simulator is gone after a failed command")
	}
	if n := strings.Count(calls(home), "simctl delete"); n != 1 {
		t.Errorf("the command ran %d times:\n%s", n, calls(home))
	}
	if exists(filepath.Join(home, ".Trash", simUDID)) {
		t.Error("a failed command was followed by a move to the Trash")
	}
}
