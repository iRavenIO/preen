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

var fakeSHA = strings.Repeat("c3", 32)

func TestProtectScanPrintsGroupsAndNeverCleansWhenIncomplete(t *testing.T) {
	home := fakeHome(t)
	var got scan.Options
	old := protectScan
	protectScan = func(_ context.Context, o scan.Options) (scan.Result, error) {
		got = o
		return scan.Result{
			Verdict: scan.VerdictIncomplete, Summary: "Nothing wrong was found, but not everything could be checked.",
			Findings: []scan.Finding{{Path: "/opt/evil", Group: scan.GroupMalware, Family: "Fam", Source: "Preen", RuleID: "r1", Size: 4096, Running: true},
				{Path: "/opt/odd", Group: scan.GroupSuspicious, Reasons: []string{"It has no valid signature.", "It starts every time you log in or start the Mac."}}},
			NotRead: []string{home + "/Documents (no permission)"},
		}, nil
	}
	t.Cleanup(func() { protectScan = old })
	r := runCmd(t, opts{}, "protect", "scan")
	if r.code != 0 {
		t.Fatalf("code %d: %s", r.code, r.err)
	}
	for _, want := range []string{"not everything could be checked", "Malware (1)", "/opt/evil", "Fam, Preen rule r1", "running",
		"Suspicious (1)", "- It has no valid signature.", "Not read:", "Documents (no permission)"} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("output lacks %q:\n%s", want, r.stdout)
		}
	}
	if strings.Contains(r.stdout, "Nothing wrong was found.") {
		t.Error("said clean")
	}
	if got.Home != home || got.Version != "v0.0.0-test" {
		t.Errorf("options = %+v", got)
	}
	j := runCmd(t, opts{}, "protect", "scan", "--json")
	if j.code != 0 || !strings.Contains(j.stdout, `"verdict": "incomplete"`) {
		t.Errorf("json: %d %s", j.code, j.stdout)
	}
}

func TestProtectScanRefusesArguments(t *testing.T) {
	fakeHome(t)
	if r := runCmd(t, opts{}, "protect", "scan", "one", "two"); r.code != exitUsage {
		t.Errorf("code = %d", r.code)
	}
}

func TestProtectIgnoreAddListRemove(t *testing.T) {
	home := fakeHome(t)
	p := home + "/Downloads/kept"
	if r := runCmd(t, opts{}, "protect", "ignore", "list"); r.code != 0 || !strings.Contains(r.stdout, "empty") {
		t.Fatalf("list: %d %q", r.code, r.stdout)
	}
	if r := runCmd(t, opts{}, "protect", "ignore", "add", p, fakeSHA); r.code != 0 {
		t.Fatalf("add: %d %s", r.code, r.err)
	}
	if r := runCmd(t, opts{}, "protect", "ignore", "list"); !strings.Contains(r.stdout, fakeSHA+"  "+p) {
		t.Errorf("list: %q", r.stdout)
	}
	if r := runCmd(t, opts{}, "protect", "ignore", "remove", p, fakeSHA); r.code != 0 || !strings.Contains(r.stdout, "Removed") {
		t.Errorf("remove: %d %q", r.code, r.stdout)
	}
	if r := runCmd(t, opts{}, "protect", "ignore", "list"); !strings.Contains(r.stdout, "empty") {
		t.Errorf("list after: %q", r.stdout)
	}
}

func TestProtectIgnoreRefusesBadInput(t *testing.T) {
	fakeHome(t)
	for _, args := range [][]string{
		{"add", "/a/b", "nothex"},
		{"add", "relative", fakeSHA},
		{"add", "/a/b"},
	} {
		if r := runCmd(t, opts{}, append([]string{"protect", "ignore"}, args...)...); r.code == 0 {
			t.Errorf("%v accepted", args)
		}
	}
}

// A hostile ignore file is refused with a plain line; the scan still runs and
// says so, and the file is never followed.
func TestProtectIgnoreHostileFileIsRefused(t *testing.T) {
	home := fakeHome(t)
	dir := filepath.Join(home, "Library/Application Support/Preen")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(home, "elsewhere.json")
	if err := os.WriteFile(target, []byte(`{"version":1,"entries":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(dir, "protect-ignore.json")); err != nil {
		t.Fatal(err)
	}
	if r := runCmd(t, opts{}, "protect", "ignore", "list"); r.code == 0 || !strings.Contains(r.err, "unsafe place") {
		t.Errorf("list through a link: %d %q", r.code, r.err)
	}
	old := protectScan
	protectScan = func(_ context.Context, o scan.Options) (scan.Result, error) {
		if o.Ignore != nil {
			t.Error("a refused list was handed to the scan")
		}
		return scan.Result{Verdict: scan.VerdictIncomplete, Summary: "x"}, nil
	}
	t.Cleanup(func() { protectScan = old })
	r := runCmd(t, opts{}, "protect", "scan")
	if r.code != 0 || !strings.Contains(r.stdout, "unsafe place") {
		t.Errorf("scan: %d %q", r.code, r.stdout)
	}
}

// A hostile name never reaches the terminal as raw bytes.
func TestProtectScanEscapesHostileNames(t *testing.T) {
	fakeHome(t)
	evil := "/private/tmp/a\x1b[2J\x1b[HNothing wrong was found.\n"
	old := protectScan
	protectScan = func(_ context.Context, o scan.Options) (scan.Result, error) {
		return scan.Result{Verdict: scan.VerdictIncomplete, Summary: "Not everything could be checked.",
			Findings:   []scan.Finding{{Path: evil, Group: scan.GroupMalware, Family: "F\x1b[31m", StartedBy: evil}},
			NotRead:    []string{evil + " (no permission)"},
			Incomplete: []string{evil},
			Notes:      []string{"line one\nline two " + evil},
		}, nil
	}
	t.Cleanup(func() { protectScan = old })
	r := runCmd(t, opts{}, "protect", "scan")
	if r.code != 0 {
		t.Fatalf("code %d", r.code)
	}
	if strings.Contains(r.stdout, "\x1b") {
		t.Errorf("an escape byte reached the output: %q", r.stdout)
	}
	if strings.Contains(r.stdout, "\nNothing wrong was found.") {
		t.Errorf("a fake line was printed: %q", r.stdout)
	}
	if !strings.Contains(r.stdout, "a?[2J") || !strings.Contains(r.stdout, "line two /private/tmp/a?[2J") {
		t.Errorf("the name is not made safe: %q", r.stdout)
	}
}
