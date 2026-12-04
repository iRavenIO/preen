//go:build preentest

package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gitlab.com/koushamad/preen/core/codesig"
	"gitlab.com/koushamad/preen/core/protect/act"
	"gitlab.com/koushamad/preen/core/protect/scan"
	"gitlab.com/koushamad/preen/core/records"
)

func protectFixture(t *testing.T) (home, file string, fd scan.Finding) {
	t.Helper()
	home = fakeHome(t)
	t.Cleanup(act.SetSignerForTest(func(string) (codesig.Facts, error) {
		return codesig.FactsForTest(codesig.DeveloperID, "x", "", "", "T"), nil
	}))
	file = filepath.Join(home, "Downloads", "evil")
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("payload"), 0o755); err != nil {
		t.Fatal(err)
	}
	fd = scan.Finding{ID: "abc123", Path: file, Group: scan.GroupMalware, Family: "Fam", RuleID: "r1", Size: 7, SHA256: strings.Repeat("ab", 32)}
	old := protectScan
	protectScan = func(context.Context, scan.Options) (scan.Result, error) {
		return scan.Result{Verdict: scan.VerdictFound, Findings: []scan.Finding{fd}}, nil
	}
	t.Cleanup(func() { protectScan = old })
	return home, file, fd
}

func TestProtectCleanIsADryRunWithoutApply(t *testing.T) {
	home, file, _ := protectFixture(t)
	r := runCmd(t, opts{}, "protect", "clean")
	if r.code != 0 || !strings.Contains(r.stdout, "Dry run. Nothing was changed") || !strings.Contains(r.stdout, "Would move it to the quarantine") {
		t.Fatalf("%d %s %s", r.code, r.stdout, r.err)
	}
	if _, err := os.Stat(file); err != nil {
		t.Fatal("a dry run moved the file")
	}
	if _, err := os.Stat(filepath.Join(home, "Library", "Application Support", "Preen")); err == nil {
		t.Fatal("a dry run made the quarantine")
	}
	if strings.Contains(r.stdout, "—") {
		t.Error("em dash")
	}
}

func TestProtectCleanApplyQuarantinesAndRestoreBringsItBack(t *testing.T) {
	_, file, _ := protectFixture(t)
	r := runCmd(t, opts{}, "protect", "clean", "--apply")
	if r.code != 0 || !strings.Contains(r.stdout, "Moved it to the quarantine") {
		t.Fatalf("%d %s %s", r.code, r.stdout, r.err)
	}
	if _, err := os.Stat(file); err == nil {
		t.Fatal("not moved")
	}
	l := runCmd(t, opts{}, "protect", "quarantine", "list", "--json")
	if l.code != 0 || !strings.Contains(l.stdout, file) {
		t.Fatalf("%d %s", l.code, l.stdout)
	}
	list := runCmd(t, opts{}, "protect", "quarantine", "list")
	id := strings.Fields(list.stdout)[0]
	if d := runCmd(t, opts{}, "protect", "restore", id); d.code != 0 || !strings.Contains(d.stdout, "Dry run") {
		t.Fatalf("dry restore: %d %s", d.code, d.stdout)
	}
	if _, err := os.Stat(file); err == nil {
		t.Fatal("a dry restore moved it")
	}
	if a := runCmd(t, opts{}, "protect", "restore", id, "--apply"); a.code != 0 || !strings.Contains(a.stdout, "back where it was") {
		t.Fatalf("restore: %d %s %s", a.code, a.stdout, a.err)
	}
	if fi, err := os.Stat(file); err != nil || fi.Mode().Perm() != 0o755 {
		t.Fatalf("restored: %v %v", fi, err)
	}
}

func TestProtectCleanDeleteNeedsATerminalAndTheTypedCount(t *testing.T) {
	_, file, _ := protectFixture(t)
	// No terminal: refused, nothing run.
	r := runCmd(t, opts{stdin: "1\n"}, "protect", "clean", "--apply", "--delete-permanently")
	if r.code != exitUsage || !strings.Contains(r.err, "no flag stands for it") {
		t.Fatalf("%d %s", r.code, r.err)
	}
	// As root: refused.
	if r = runCmd(t, opts{root: true, terminal: true, stderrTerminal: true, stdin: "1\n"}, "protect", "clean", "--apply", "--delete-permanently"); r.code != exitUsage || !strings.Contains(r.err, "never done as root") {
		t.Fatalf("root: %d %s", r.code, r.err)
	}
	// Wrong count.
	if r = runCmd(t, opts{terminal: true, stderrTerminal: true, stdin: "2\n"}, "protect", "clean", "--apply", "--delete-permanently"); r.code != exitDeclined {
		t.Fatalf("wrong count: %d %s", r.code, r.err)
	}
	if !strings.Contains(r.err, "cannot be undone") || !strings.Contains(r.err, "Trash will not keep a copy") || !strings.Contains(r.err, "Type 1") {
		t.Fatalf("the question: %s", r.err)
	}
	if _, err := os.Stat(file); err != nil {
		t.Fatal("deleted without the count")
	}
	// The flag for the count does not exist.
	if r = runCmd(t, opts{terminal: true, stderrTerminal: true}, "protect", "clean", "--apply", "--delete-permanently", "--confirm-count", "1"); r.code == 0 {
		t.Fatal("a flag stood for the count")
	}
	// Dry run of a delete needs nothing.
	if r = runCmd(t, opts{}, "protect", "clean", "--delete-permanently"); r.code != 0 || !strings.Contains(r.stdout, "Would delete it permanently") {
		t.Fatalf("dry: %d %s %s", r.code, r.stdout, r.err)
	}
	// The right count deletes.
	r = runCmd(t, opts{terminal: true, stderrTerminal: true, stdin: "1\n"}, "protect", "clean", "--apply", "--delete-permanently")
	if r.code != 0 || !strings.Contains(r.stdout, "Deleted it permanently") {
		t.Fatalf("delete: %d %s %s", r.code, r.stdout, r.err)
	}
	if _, err := os.Stat(file); err == nil {
		t.Fatal("not deleted")
	}
}

func TestProtectCleanRefusesRootAndUnknownIDs(t *testing.T) {
	protectFixture(t)
	if r := runCmd(t, opts{root: true}, "protect", "clean", "--apply"); r.code != exitUsage {
		t.Fatalf("root: %d", r.code)
	}
	if r := runCmd(t, opts{}, "protect", "clean", "--pick", "nope"); r.code != exitUsage || !strings.Contains(r.err, "No finding has the id nope") {
		t.Fatalf("%d %s", r.code, r.err)
	}
	if r := runCmd(t, opts{}, "protect", "clean", "extra"); r.code != exitUsage {
		t.Fatalf("args: %d", r.code)
	}
	if r := runCmd(t, opts{}, "protect", "restore"); r.code != exitUsage {
		t.Fatalf("restore without id: %d", r.code)
	}
}

func TestProtectCleanKeepGoesOnTheIgnoreList(t *testing.T) {
	_, file, _ := protectFixture(t)
	r := runCmd(t, opts{}, "protect", "clean", "--apply", "--keep", "abc123")
	if r.code != 0 || !strings.Contains(r.stdout, "Kept") {
		t.Fatalf("%d %s %s", r.code, r.stdout, r.err)
	}
	if l := runCmd(t, opts{}, "protect", "ignore", "list"); !strings.Contains(l.stdout, file) {
		t.Fatalf("ignore list: %s", l.stdout)
	}
}

func TestPrintRunShowsQuarantinedItems(t *testing.T) {
	var b strings.Builder
	printRun(&b, records.Run{Deleted: 1, Quarantined: 3})
	if !strings.Contains(b.String(), "1 deleted, 0 trashed, 0 skipped, 0 failed, 3 quarantined") {
		t.Fatalf("%s", b.String())
	}
	b.Reset()
	printRun(&b, records.Run{})
	if strings.Contains(b.String(), "quarantined") {
		t.Fatalf("%s", b.String())
	}
}

func TestQuarantineListShowsTheNoteOfAnEntry(t *testing.T) {
	home, _, _ := protectFixture(t)
	if r := runCmd(t, opts{}, "protect", "clean", "--apply"); r.code != 0 {
		t.Fatalf("%d %s", r.code, r.err)
	}
	q := filepath.Join(home, "Library", "Application Support", "Preen", "Quarantine")
	ents, _ := os.ReadDir(q)
	rp := filepath.Join(q, ents[0].Name(), "record.json")
	b, _ := os.ReadFile(rp)
	b = []byte(strings.Replace(string(b), `"slot": "item"`, `"slot": "item", "note": "This is not the object that was checked."`, 1))
	if err := os.WriteFile(rp, b, 0o600); err != nil {
		t.Fatal(err)
	}
	l := runCmd(t, opts{}, "protect", "quarantine", "list")
	if !strings.Contains(l.stdout, "Note: This is not the object that was checked.") {
		t.Fatalf("%s", l.stdout)
	}
}
