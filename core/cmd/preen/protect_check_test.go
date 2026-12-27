//go:build preentest

package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iRavenIO/preen/core/protect/scan"
)

func TestProtectScanOfAPath(t *testing.T) {
	home := fakeHome(t)
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "in"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	var asked []string
	res := scan.Result{Verdict: scan.VerdictFound, Summary: "1 item needs a look.", Findings: []scan.Finding{
		{Path: "/x/evil", Group: scan.GroupMalware, Family: "Fam", Source: "Preen", RuleID: "r1", Desc: "What it does. Rule by A Person."}}}
	oldCheck, oldScan := protectCheck, protectScan
	t.Cleanup(func() { protectCheck, protectScan = oldCheck, oldScan })
	protectScan = func(context.Context, scan.Options) (scan.Result, error) {
		t.Error("the whole scan ran")
		return scan.Result{}, nil
	}
	protectCheck = func(_ context.Context, o scan.Options, path string) (scan.Result, error) {
		if o.Home != home {
			t.Errorf("home = %s", o.Home)
		}
		asked = append(asked, path)
		return res, nil
	}
	r := runCmd(t, opts{}, "protect", "scan", "in/")
	if r.code != 0 || !strings.Contains(r.stdout, "/x/evil") || !strings.Contains(r.stdout, "Rule by A Person.") {
		t.Errorf("code %d, %s %s", r.code, r.stdout, r.err)
	}
	if len(asked) != 1 || asked[0] != filepath.Join(dir, "in") {
		t.Errorf("checked %q", asked)
	}
	// Nothing at the path is an error, not a clean answer.
	if r := runCmd(t, opts{}, "protect", "scan", "nope"); r.code != exitError || !strings.Contains(r.err, "nothing is at") {
		t.Errorf("missing: %d %s", r.code, r.err)
	}
	if r := runCmd(t, opts{}, "protect", "scan", ""); r.code != exitUsage {
		t.Errorf("empty: %d", r.code)
	}
	if len(asked) != 1 {
		t.Errorf("checked %q", asked)
	}
	// A stopped check shows what it found and does not end well.
	res.Cancelled = true
	if r := runCmd(t, opts{}, "protect", "scan", dir); r.code != exitError || !strings.Contains(r.stdout, "/x/evil") {
		t.Errorf("stopped: %d %s", r.code, r.stdout)
	}
}
