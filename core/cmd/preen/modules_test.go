//go:build preentest

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// No test here runs a real tool. A tool is a small script written below the
// fake home, where a test build looks for binaries, and it answers from text
// kept in the test.

const (
	udidOld = "A1B2C3D4-0000-4000-8000-000000000002" // an unavailable simulator
	udidNew = "A1B2C3D4-0000-4000-8000-000000000001" // an available one
)

// installTool writes a fake tool at the catalogue's absolute candidate path.
func installTool(t *testing.T, home, candidate, body string) {
	t.Helper()
	p := filepath.Join(home, candidate)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p, 0o755); err != nil {
		t.Fatal(err)
	}
}

func writeText(t *testing.T, path, text string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// devicesJSON is simctl's device list with one unavailable and one available
// simulator whose data folders are below the fake home.
func devicesJSON(home string) string {
	dev := func(udid, name, avail string) string {
		return fmt.Sprintf(`{"dataPath": %q, "udid": %q, "isAvailable": %s, "state": "Shutdown", "name": %q}`,
			filepath.Join(home, "Library/Developer/CoreSimulator/Devices", udid, "data"), udid, avail, name)
	}
	return `{"devices": {"com.apple.CoreSimulator.SimRuntime.iOS-26-5": [` +
		dev(udidOld, "Old iPhone", "false") + "," + dev(udidNew, "iPhone 17", "true") + `]}}`
}

// simulatorTool installs a fake xcrun. The lists come from files. A delete
// removes the device folder when remove is true, and fails with status 1
// otherwise. Every call is logged in the returned file.
func simulatorTool(t *testing.T, home string, remove bool) string {
	t.Helper()
	fx := filepath.Join(home, "fixtures")
	devs := writeText(t, filepath.Join(fx, "devices.json"), devicesJSON(home))
	rts := writeText(t, filepath.Join(fx, "runtimes.json"), "{}")
	log := filepath.Join(fx, "xcrun.log")
	del := "exit 1"
	if remove {
		del = fmt.Sprintf("[ -n \"$4\" ] && rm -rf '%s'/\"$4\"", filepath.Join(home, "Library/Developer/CoreSimulator/Devices"))
	}
	installTool(t, home, "/usr/bin/xcrun", fmt.Sprintf(`echo "$*" >> '%s'
case "$*" in
  *"runtime list"*) cat '%s';;
  *"list -j devices"*) cat '%s';;
  *"simctl delete"*) %s;;
  *) exit 9;;
esac
`, log, rts, devs, del))
	return log
}

func simulatorFolders(t *testing.T, home string) {
	t.Helper()
	root := filepath.Join(home, "Library/Developer/CoreSimulator/Devices")
	put(t, filepath.Join(root, udidOld, "data/Library/a.bin"), 3)
	put(t, filepath.Join(root, udidNew, "data/Library/b.bin"), 5)
}

// developerHome has Xcode and package caches, a project with a build folder
// below a named search folder, and simulators from a fake xcrun. Go is not
// installed.
func developerHome(t *testing.T) string {
	home := fakeHome(t)
	put(t, filepath.Join(home, "Library/Developer/Xcode/DerivedData/App-abc/Build/x.o"), 4)
	put(t, filepath.Join(home, "Library/Developer/Xcode/iOS DeviceSupport/17.5/s.bin"), 2)
	put(t, filepath.Join(home, "Library/Developer/Xcode/iOS DeviceSupport/18.2/s.bin"), 2)
	put(t, filepath.Join(home, ".npm/_cacache/content/x"), 6)
	put(t, filepath.Join(home, "Code/webapp/package.json"), 1)
	put(t, filepath.Join(home, "Code/webapp/node_modules/dep/index.js"), 8)
	simulatorFolders(t, home)
	simulatorTool(t, home, true)
	return home
}

func TestDeveloperScanText(t *testing.T) {
	home := developerHome(t)
	if r := runCmd(t, opts{}, "roots", "add", filepath.Join(home, "Code")); r.code != 0 {
		t.Fatalf("roots add: %d %s", r.code, r.err)
	}
	r := runCmd(t, opts{}, "scan", "--module", "developer")
	if r.code != 0 {
		t.Fatalf("exit %d: %s", r.code, r.err)
	}
	for _, want := range []string{
		"runs: xcrun --no-cache simctl delete " + udidOld,
		"name: Old iPhone",
	} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("scan lacks %q", want)
		}
	}
	golden(t, "scan-developer.txt", normalise(r.stdout, home))
}

func TestDeveloperScanJSON(t *testing.T) {
	home := developerHome(t)
	runCmd(t, opts{}, "roots", "add", filepath.Join(home, "Code"))
	r := runCmd(t, opts{}, "scan", "--module", "developer", "--json")
	if r.code != 0 {
		t.Fatalf("exit %d: %s", r.code, r.err)
	}
	var v struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &v); err != nil {
		t.Fatal(err)
	}
	var sawCommand bool
	for _, it := range v.Items {
		for _, k := range []string{"label", "size_from_tool", "tool_refuses"} {
			if _, ok := it[k]; !ok {
				t.Errorf("item lacks %q: %v", k, it)
			}
		}
		_, has := it["command"]
		if it["remove"] == "command" {
			sawCommand = sawCommand || has
		} else if has {
			t.Errorf("a %v item carries a command: %v", it["remove"], it)
		}
	}
	if !sawCommand {
		t.Error("no command item carries its command")
	}
	golden(t, "scan-developer.json", normalise(r.stdout, home))
}

func TestNoRootsNoteSaysHowToAddOne(t *testing.T) {
	developerHome(t)
	r := runCmd(t, opts{}, "scan", "developer")
	if !strings.Contains(r.stdout, "no folders to search yet: preen roots add <folder>") {
		t.Errorf("no no-roots note:\n%s", r.stdout)
	}
}

// A tool that is not there is said in plain words, in the text and with its
// detail in the JSON, and the entries that need no tool still list.
func TestToolMissingIsSaid(t *testing.T) {
	home := fakeHome(t)
	put(t, filepath.Join(home, ".npm/_cacache/content/x"), 2)
	r := runCmd(t, opts{}, "scan", "--module", "developer")
	for _, want := range []string{"xcrun was not found, so nothing of it is listed", "_cacache"} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("scan lacks %q:\n%s", want, r.stdout)
		}
	}
	var v struct {
		Notes []struct{ Reason, Detail, Path string }
	}
	if err := json.Unmarshal([]byte(runCmd(t, opts{}, "scan", "--module", "developer", "--json").stdout), &v); err != nil {
		t.Fatal(err)
	}
	var n int
	for _, x := range v.Notes {
		if x.Reason == "tool-missing" && x.Detail != "" && strings.HasSuffix(x.Path, "/usr/bin/xcrun") {
			n++
		}
	}
	if n == 0 {
		t.Errorf("no tool-missing note with a detail: %+v", v.Notes)
	}
}

func TestVirtualMachinesScanText(t *testing.T) {
	home := fakeHome(t)
	put(t, filepath.Join(home, "Library/Containers/com.docker.docker/Data/vms/0/data/Docker.raw"), 12)
	put(t, filepath.Join(home, "Library/Containers/com.utmapp.UTM/Data/Documents/Debian.utm/Data/disk.img"), 9)
	put(t, filepath.Join(home, ".lima/default/lima.yaml"), 1)
	put(t, filepath.Join(home, ".lima/default/diffdisk"), 7)
	put(t, filepath.Join(home, ".lima/_config/user"), 1) // no marker: not a VM
	put(t, filepath.Join(home, ".tart/vms/ventura/disk.img"), 6)
	r := runCmd(t, opts{}, "scan", "--module", "virtual-machines")
	if r.code != 0 {
		t.Fatalf("exit %d: %s", r.code, r.err)
	}
	if strings.Contains(r.stdout, "[x]") {
		t.Errorf("a virtual machine is preselected:\n%s", r.stdout)
	}
	golden(t, "scan-virtual-machines.txt", normalise(r.stdout, home))
}

// ollamaHome has two models of a fake ollama, sharing one blob, one Hugging
// Face repository and one LM Studio folder.
func ollamaHome(t *testing.T) (home, manifestA, manifestB string) {
	home = fakeHome(t)
	hex := func(c string) string { return strings.Repeat(c, 64) }
	manifest := func(rel, cfg string, layers ...string) string {
		type ref struct {
			Digest string `json:"digest"`
		}
		doc := struct {
			Config ref   `json:"config"`
			Layers []ref `json:"layers"`
		}{Config: ref{"sha256:" + cfg}}
		for _, l := range layers {
			doc.Layers = append(doc.Layers, ref{"sha256:" + l})
		}
		b, _ := json.Marshal(doc)
		return writeText(t, filepath.Join(home, ".ollama/models/manifests/registry.ollama.ai", rel), string(b))
	}
	manifestA = manifest("library/alpha/latest", hex("c"), hex("d"), hex("1"))
	manifestB = manifest("library/beta/latest", hex("c"), hex("d"), hex("2"))
	for _, b := range []struct {
		h      string
		blocks int
	}{{"c", 1}, {"d", 5}, {"1", 7}, {"2", 3}} {
		put(t, filepath.Join(home, ".ollama/models/blobs/sha256-"+hex(b.h)), b.blocks)
	}
	table := fmt.Sprintf("%-30s%-16s%-10s%s\n", "NAME", "ID", "SIZE", "MODIFIED") +
		fmt.Sprintf("%-30s%-16s%-10s%s\n", "alpha:latest", "0123456789ab", "1.0 GB", "7 days ago") +
		fmt.Sprintf("%-30s%-16s%-10s%s\n", "beta:latest", "0123456789ac", "1.0 GB", "7 days ago")
	fx := writeText(t, filepath.Join(home, "fixtures/ollama.txt"), table)
	installTool(t, home, "/Applications/Ollama.app/Contents/Resources/ollama", fmt.Sprintf(`case "$1" in
list) cat '%s';;
rm) case "$2" in
  alpha:latest) rm -f '%s';;
  beta:latest) rm -f '%s';;
  esac;;
*) exit 9;;
esac
`, fx, manifestA, manifestB))
	put(t, filepath.Join(home, ".cache/huggingface/hub/models--org--tiny/blobs/aaa"), 4)
	put(t, filepath.Join(home, ".lmstudio/models/publisher/model.gguf"), 10)
	return home, manifestA, manifestB
}

func TestAIModelsScanText(t *testing.T) {
	home, _, _ := ollamaHome(t)
	r := runCmd(t, opts{running: map[string]string{"com.electron.ollama": "Ollama"}}, "scan", "--module", "ai-models")
	if r.code != 0 {
		t.Fatalf("exit %d: %s", r.code, r.err)
	}
	for _, want := range []string{"runs: ollama rm alpha:latest", "name: beta:latest", "counted once"} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("scan lacks %q:\n%s", want, r.stdout)
		}
	}
	if strings.Contains(r.stdout, "[x]") {
		t.Errorf("a model is preselected:\n%s", r.stdout)
	}
	golden(t, "scan-ai-models.txt", normalise(r.stdout, home))
}

// A clean of a command item that is only a dry run shows what would run, and
// runs nothing but the lists.
func TestCleanDryRunOfACommandItem(t *testing.T) {
	home := fakeHome(t)
	simulatorFolders(t, home)
	log := simulatorTool(t, home, true)
	r := runCmd(t, opts{}, "clean", "--module", "developer", "--item", filepath.Join(home, "Library/Developer/CoreSimulator/Devices", udidOld))
	if r.code != 0 {
		t.Fatalf("exit %d: %s", r.code, r.err)
	}
	if !exists(filepath.Join(home, "Library/Developer/CoreSimulator/Devices", udidOld)) {
		t.Error("a dry run removed the simulator")
	}
	if b, _ := os.ReadFile(log); strings.Contains(string(b), "simctl delete") {
		t.Errorf("a dry run ran the removing command:\n%s", b)
	}
	for _, want := range []string{"would delete", "would run: xcrun --no-cache simctl delete " + udidOld} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("report lacks %q:\n%s", want, r.stdout)
		}
	}
	golden(t, "clean-dry-command.txt", normalise(r.stdout, home))
}

func TestCleanRunsTheCommandOnceAndReportsFailureWithItsReason(t *testing.T) {
	home := fakeHome(t)
	simulatorFolders(t, home)
	log := simulatorTool(t, home, false)
	dev := filepath.Join(home, "Library/Developer/CoreSimulator/Devices", udidOld)
	r := runCmd(t, opts{}, "clean", "--apply", "--module", "developer", "--item", filepath.Join(home, "Library/Developer/CoreSimulator/Devices", udidOld))
	if r.code != 3 {
		t.Fatalf("exit %d, want 3: %s\n%s", r.code, r.err, r.stdout)
	}
	if !strings.Contains(r.stdout, "command-failed: exit status 1; the item is still there") {
		t.Errorf("no reason and detail:\n%s", r.stdout)
	}
	if !exists(dev) {
		t.Error("the item is gone after a failed command")
	}
	if b, _ := os.ReadFile(log); strings.Count(string(b), "simctl delete") != 1 {
		t.Errorf("the command did not run exactly once:\n%s", b)
	}
	if exists(filepath.Join(home, ".Trash", udidOld)) {
		t.Error("a failed command was followed by a move to the Trash")
	}
	// The same, as JSON: the result carries the detail and the command.
	j := runCmd(t, opts{}, "clean", "--apply", "--module", "developer", "--item", filepath.Join(home, "Library/Developer/CoreSimulator/Devices", udidOld), "--json")
	var v struct {
		Results []struct {
			Reason, Detail string
			Command        []string
		}
	}
	if err := json.Unmarshal([]byte(j.stdout), &v); err != nil || len(v.Results) != 1 {
		t.Fatalf("%v: %s", err, j.stdout)
	}
	if got := v.Results[0]; got.Reason != "command-failed" || got.Detail != "exit status 1; the item is still there" ||
		len(got.Command) == 0 {
		t.Errorf("result %+v", got)
	}
}

func TestCleanRemovesASimulatorThroughItsCommand(t *testing.T) {
	home := fakeHome(t)
	simulatorFolders(t, home)
	simulatorTool(t, home, true)
	r := runCmd(t, opts{}, "clean", "--apply", "--module", "developer", "--item", filepath.Join(home, "Library/Developer/CoreSimulator/Devices", udidOld))
	if r.code != 0 {
		t.Fatalf("exit %d: %s\n%s", r.code, r.err, r.stdout)
	}
	if exists(filepath.Join(home, "Library/Developer/CoreSimulator/Devices", udidOld)) {
		t.Error("the simulator is still there")
	}
	// The available simulator is review, not preselected: it stays.
	if !exists(filepath.Join(home, "Library/Developer/CoreSimulator/Devices", udidNew)) {
		t.Error("an unselected simulator was removed")
	}
}

// Each model is asked about on its own. A yes removes that one through its
// command, a no leaves the other where it is.
func TestCleanAsksOnceForEachModel(t *testing.T) {
	_, mA, mB := ollamaHome(t)
	running := map[string]string{"com.electron.ollama": "Ollama"}

	// Not a terminal: never-auto items are refused, whatever stdin says.
	r := runCmd(t, opts{stdin: "y\ny\n", running: running}, "clean", "--apply", "--module", "ai-models", "--rule", "ai.ollama.models")
	if r.code != 0 || !exists(mA) || !exists(mB) || strings.Count(r.stdout, "needs-confirmation") != 2 {
		t.Fatalf("without a terminal: exit %d, %s\n%s", r.code, r.err, r.stdout)
	}

	// A dry run asks nothing.
	r = runCmd(t, opts{stdin: "y\ny\n", terminal: true, running: running}, "clean", "--module", "ai-models", "--rule", "ai.ollama.models")
	if strings.Contains(r.err, "[y/N]") {
		t.Errorf("a dry run asked: %q", r.err)
	}

	r = runCmd(t, opts{stdin: "y\nn\n", terminal: true, running: running}, "clean", "--apply", "--module", "ai-models", "--rule", "ai.ollama.models")
	if r.code != 0 {
		t.Fatalf("exit %d: %s\n%s", r.code, r.err, r.stdout)
	}
	if n := strings.Count(r.err, "[y/N]"); n != 2 {
		t.Fatalf("asked %d times, want once for each model: %q", n, r.err)
	}
	first := strings.Index(r.err, "alpha:latest")
	second := strings.Index(r.err, "beta:latest")
	if first < 0 || second < 0 {
		t.Fatalf("the prompts do not name the models: %q", r.err)
	}
	if !strings.Contains(r.err, `by running "ollama rm alpha:latest"`) {
		t.Errorf("the prompt does not say what will run: %q", r.err)
	}
	// The answers go in the order asked: yes to the first, no to the second.
	gone, kept := mA, mB
	if second < first {
		gone, kept = mB, mA
	}
	if exists(gone) || !exists(kept) {
		t.Errorf("gone=%v kept=%v: the yes did not reach the model it was given for", exists(gone), exists(kept))
	}
}

func TestRulesShowTheNewModules(t *testing.T) {
	fakeHome(t)
	r := runCmd(t, opts{}, "rules")
	for _, want := range []string{
		"developer.packages.go-modules", "command: go clean -modcache",
		"command: xcrun --no-cache simctl delete {value}", "command: ollama rm {value}",
		"vm.docker.desktop-disk", "ai.huggingface.repositories", "list: xcrun devices", "search: node_modules",
	} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("rules lacks %q", want)
		}
	}
	var list []struct {
		ID, Remove, Tool string
		Args             []string
	}
	if err := json.Unmarshal([]byte(runCmd(t, opts{}, "rules", "--json").stdout), &list); err != nil {
		t.Fatal(err)
	}
	var seen bool
	for _, x := range list {
		if x.ID == "ai.ollama.models" {
			seen = x.Remove == "command" && x.Tool == "ollama" && len(x.Args) == 2 && x.Args[1] == "{value}"
		}
	}
	if !seen {
		t.Error("rules --json lacks the tool and argument template of ai.ollama.models")
	}
}
