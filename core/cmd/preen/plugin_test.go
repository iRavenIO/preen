//go:build preentest

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iRavenIO/preen/core/paths"
)

func TestScanAndCleanPlugins(t *testing.T) {
	home := fakeHome(t)
	plugin := filepath.Join(home, "Library/QuickLook/A.qlgenerator")
	putText(t, filepath.Join(plugin, "Contents/f"), "x")

	res := runCmd(t, opts{}, "scan", "--module", "extensions")
	if !strings.Contains(res.stdout, "name: A.qlgenerator  Quick Look plug-in") {
		t.Errorf("%s\n%s", res.stdout, res.err)
	}
	if res = runCmd(t, opts{}, "scan", "--module", "extensions", "--json"); !strings.Contains(res.stdout, `"developer"`) ||
		!strings.Contains(res.stdout, `"quick-look"`) {
		t.Errorf("%s", res.stdout)
	}
	if res = runCmd(t, opts{}, "scan"); strings.Contains(res.stdout, "plug-ins") {
		t.Errorf("the default scan lists plug-ins:\n%s", res.stdout)
	}
	runCmd(t, opts{terminal: true, stdin: strings.Repeat("y\n", 20)}, "clean", "--all", "--apply")
	if !exists(plugin) {
		t.Fatal("clean --all moved a plug-in")
	}
	runCmd(t, opts{terminal: true, stdin: "y\n"}, "clean", "--module", "extensions", "--item", plugin)
	runCmd(t, opts{terminal: true, stdin: "n\n"}, "clean", "--module", "extensions", "--item", plugin, "--apply")
	if !exists(plugin) {
		t.Fatal("moved without a yes, or in a dry run")
	}
	res = runCmd(t, opts{terminal: true, stdin: "y\n"}, "clean", "--module", "extensions", "--item", plugin, "--apply")
	if exists(plugin) || !strings.Contains(res.err, "An app that has this plug-in open uses it until it is quit.") {
		t.Errorf("%d %s\n%s", res.code, res.stdout, res.err)
	}
}

// The root commands scan the plug-ins only when they are named.
func TestPluginsAreInNoDefaultRootScan(t *testing.T) {
	got := defaultRootModules([]string{"cleanup", "extensions"})
	if len(got) != 1 || got[0] != "cleanup" {
		t.Errorf("%v", got)
	}
}

// The reason of a plug-in that is never removed is a sentence of its own.
func TestARefusedPluginPrintsItsReasonAlone(t *testing.T) {
	fakeHome(t)
	sys, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(paths.SetSystemRootForTest(sys))
	folder := filepath.Join(sys, "Library/QuickLook")
	putText(t, filepath.Join(folder, "Open.qlgenerator/Contents/f"), "x")
	if err := os.Chmod(folder, 0o777); err != nil {
		t.Fatal(err)
	}
	res := runCmd(t, opts{}, "scan", "--module", "extensions")
	if !strings.Contains(res.stdout, "  A folder above it can be written by everybody.") || strings.Contains(res.stdout, "not allowed to be moved") {
		t.Errorf("%s\n%s", res.stdout, res.err)
	}
}
