//go:build preentest

package main

import (
	"bytes"
	"encoding/json"
	"io"
	"path/filepath"
	"strings"
	"testing"

	"gitlab.com/koushamad/preen/core/catalogue"
	"gitlab.com/koushamad/preen/core/plan"
	"gitlab.com/koushamad/preen/core/records"
	"gitlab.com/koushamad/preen/core/scanner"
)

func trashHas(home, name string) bool { return exists(filepath.Join(home, ".Trash", name)) }

// A dry run says what would be deleted permanently, changes nothing and needs
// no terminal and no count.
func TestDeletePermanentlyDryRunSaysWouldDeletePermanently(t *testing.T) {
	home := buildHome(t)
	dmg := filepath.Join(home, "Downloads/old.dmg")
	before := snapshot(t, home)
	r := runCmd(t, opts{}, "clean", "--none", "--delete-permanently", "--item", dmg)
	if r.code != 0 {
		t.Fatalf("exit %d: %s", r.code, r.err)
	}
	for _, w := range []string{"would delete permanently", "Would delete permanently: 1 item", "Dry run"} {
		if !strings.Contains(r.stdout, w) {
			t.Errorf("stdout lacks %q:\n%s", w, r.stdout)
		}
	}
	if !same(before, snapshot(t, home)) {
		t.Error("a dry run changed the home")
	}
	// Without the flag the same item says it would go to the Trash.
	r = runCmd(t, opts{}, "clean", "--none", "--item", dmg)
	if !strings.Contains(r.stdout, "would trash") || strings.Contains(r.stdout, "permanently") {
		t.Errorf("the plain dry run:\n%s", r.stdout)
	}
}

func TestDeletePermanentlyApplyNeedsATerminal(t *testing.T) {
	home := buildHome(t)
	dmg := filepath.Join(home, "Downloads/old.dmg")
	for _, in := range []string{"", "1\n"} {
		r := runCmd(t, opts{stdin: in}, "clean", "--none", "--apply", "--delete-permanently", "--item", dmg)
		if r.code != exitUsage || !strings.Contains(r.err, "at a terminal") || !strings.Contains(r.err, "no flag stands for it") ||
			!strings.Contains(r.err, "nothing was run") {
			t.Errorf("stdin %q: exit %d, %q", in, r.code, r.err)
		}
		if !exists(dmg) {
			t.Error("deleted without a terminal")
		}
	}
	if !strings.Contains(runCmd(t, opts{}, "clean", "--help").stdout, "--delete-permanently") {
		t.Error("the help does not name the flag")
	}
}

// No flag stands for the count. --yes says the yes to quit apps in advance, and
// the count is still asked, and still refused when it is not typed.
func TestNoFlagStandsForTheTypedCount(t *testing.T) {
	home := buildHome(t)
	dmg := filepath.Join(home, "Downloads/old.dmg")
	r := runCmd(t, opts{terminal: true, stderrTerminal: true, stdin: "no\n"},
		"clean", "--none", "--apply", "--quit", "--delete-permanently", "--item", dmg, "--yes")
	if r.code != exitDeclined || !strings.Contains(r.err, "Type 1 to delete them") || !exists(dmg) {
		t.Errorf("--yes: exit %d, %q", r.code, r.err)
	}
	for _, flag := range [][]string{{"--confirm-count", "1"}, {"--confirm-count=1"}} {
		args := append([]string{"clean", "--none", "--apply", "--delete-permanently", "--item", dmg}, flag...)
		r := runCmd(t, opts{terminal: true, stderrTerminal: true, stdin: "no\n"}, args...)
		if r.code != exitUsage {
			t.Errorf("%v: exit %d, %q", flag, r.code, r.err)
		}
		if !exists(dmg) {
			t.Errorf("%v: deleted", flag)
		}
	}
}

// Never as root, with or without --apply.
func TestDeletePermanentlyIsRefusedAsRoot(t *testing.T) {
	home := buildHome(t)
	dmg := filepath.Join(home, "Downloads/old.dmg")
	for _, args := range [][]string{
		{"clean", "--none", "--delete-permanently", "--item", dmg},
		{"clean", "--none", "--apply", "--delete-permanently", "--item", dmg},
	} {
		r := runCmd(t, opts{root: true, terminal: true, stderrTerminal: true, stdin: "1\n"}, args...)
		if r.code != exitUsage || !strings.Contains(r.err, "never done as root") || !exists(dmg) {
			t.Errorf("%v: exit %d, %q", args, r.code, r.err)
		}
	}
}

// Anything but the exact number stops, deletes nothing and exits 3.
func TestWrongCountOrNoAnswerDeletesNothingAndExits3(t *testing.T) {
	home := buildHome(t)
	dmg := filepath.Join(home, "Downloads/old.dmg")
	for _, in := range []string{"\n", "2\n", "0\n", "y\n", "yes\n", "1 2\n", "one\n", ""} {
		r := runCmd(t, opts{terminal: true, stderrTerminal: true, stdin: in}, "clean", "--none", "--apply", "--delete-permanently", "--item", dmg)
		if r.code != 3 || !strings.Contains(r.stdout, "Nothing was deleted.") {
			t.Errorf("answer %q: exit %d\n%s%s", in, r.code, r.stdout, r.err)
		}
		if !exists(dmg) || trashHas(home, "old.dmg") {
			t.Errorf("answer %q: the item was touched", in)
		}
	}
}

// The question says what is deleted, how many, how big, that it cannot be
// undone and that the Trash keeps no copy; the right number runs it.
func TestTypedCountDeletesForGood(t *testing.T) {
	home := buildHome(t)
	dmg := filepath.Join(home, "Downloads/old.dmg")
	r := runCmd(t, opts{terminal: true, stderrTerminal: true, stdin: "1\n"}, "clean", "--none", "--apply", "--delete-permanently", "--item", dmg)
	if r.code != 0 {
		t.Fatalf("exit %d\n%s%s", r.code, r.stdout, r.err)
	}
	for _, w := range []string{"These 1 item, 20.5 kB, will be deleted permanently", "cannot be undone", "the Trash will not keep a copy", "Type 1 to delete them", "old.dmg"} {
		if !strings.Contains(r.err, w) {
			t.Errorf("the question lacks %q:\n%s", w, r.err)
		}
	}
	for _, w := range []string{"deleted permanently", "Deleted permanently: 1 item"} {
		if !strings.Contains(r.stdout, w) {
			t.Errorf("stdout lacks %q:\n%s", w, r.stdout)
		}
	}
	if exists(dmg) || trashHas(home, "old.dmg") {
		t.Error("the item is still there or in the Trash")
	}
	// The log: an asked line for it and a run line that says what the run was.
	var asked, runs int
	e, _ := newApp(strings.NewReader(""), &strings.Builder{}, &strings.Builder{}).engine()
	e.Records().ReadEntries(func(en records.Entry) error {
		if en.Run != nil && en.Run.Removal == "delete-permanently" {
			runs++
		}
		if en.Run == nil && en.Quit == nil && en.Free == nil && en.Root == nil && en.Startup == nil &&
			en.Record.State == records.Asked && en.Record.Action == "delete-permanently" {
			asked++
		}
		return nil
	})
	if asked != 1 || runs != 1 {
		t.Errorf("asked lines %d, run lines %d", asked, runs)
	}
}

// What is not allowed to be deleted goes to the Trash in the same run, and the
// question says so. The never-auto question comes first and shares the input.
func TestOtherItemsStillGoToTheTrashInAPermanentRun(t *testing.T) {
	home := buildHome(t)
	dmg := filepath.Join(home, "Downloads/old.dmg")
	backup := filepath.Join(home, "Library/Application Support/MobileSync/Backup/ABCD")
	r := runCmd(t, opts{terminal: true, stderrTerminal: true, stdin: "y\n1\n"}, "clean", "--none", "--apply", "--delete-permanently", "--item", dmg, "--item", backup)
	if r.code != 0 {
		t.Fatalf("exit %d\n%s%s", r.code, r.stdout, r.err)
	}
	if !strings.Contains(r.err, "go to the Trash, because these kinds are never deleted directly") || !strings.Contains(r.err, "These 1 item") {
		t.Errorf("the question:\n%s", r.err)
	}
	if exists(dmg) || trashHas(home, "old.dmg") || exists(backup) || !trashHas(home, "ABCD") {
		t.Error("the dmg must be gone for good and the backup in the Trash")
	}
	if !strings.Contains(r.stdout, "Moved to the Trash: 1 item") {
		t.Errorf("stdout:\n%s", r.stdout)
	}
}

// With --json the questions go to stderr and stdout is one clean object.
func TestDeletePermanentlyJSONIsClean(t *testing.T) {
	home := buildHome(t)
	dmg := filepath.Join(home, "Downloads/old.dmg")
	r := runCmd(t, opts{terminal: true, stderrTerminal: true, stdin: "1\n"}, "clean", "--none", "--apply", "--json", "--delete-permanently", "--item", dmg)
	if r.code != 0 {
		t.Fatalf("exit %d: %s", r.code, r.err)
	}
	var out struct {
		Removal string `json:"removal"`
		Results []struct {
			State, Action string
		} `json:"results"`
		Summary struct {
			DeletedPermanently int `json:"deleted_permanently"`
		} `json:"summary"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &out); err != nil {
		t.Fatalf("stdout is not one JSON object: %v\n%s", err, r.stdout)
	}
	if out.Removal != "delete-permanently" || len(out.Results) != 1 || out.Results[0].Action != "delete-permanently" || out.Summary.DeletedPermanently != 1 {
		t.Errorf("json %+v", out)
	}
	if !strings.Contains(r.err, "Type 1 to delete them") {
		t.Errorf("the question is not on stderr: %q", r.err)
	}
	// A plain run has none of the new keys.
	r = runCmd(t, opts{}, "clean", "--json")
	for _, k := range []string{`"removal"`, `"action"`, `"deleted_permanently`} {
		if strings.Contains(r.stdout, k) {
			t.Errorf("a plain run has %s", k)
		}
	}
}

// Nothing in the selection is deleted permanently: no count is asked, the run is
// the Trash's.
func TestPermanentFlagWithNothingToDeletePermanentlyAsksNothing(t *testing.T) {
	home := buildHome(t)
	backup := filepath.Join(home, "Library/Application Support/MobileSync/Backup/ABCD")
	r := runCmd(t, opts{terminal: true, stderrTerminal: true, stdin: "y\n"}, "clean", "--none", "--apply", "--delete-permanently", "--item", backup)
	if r.code != 0 || strings.Contains(r.err, "Type ") || !trashHas(home, "ABCD") {
		t.Errorf("exit %d\n%s%s", r.code, r.stdout, r.err)
	}
}

// An uninstall deleted for good names the app, its parts and what stays.
func TestPermanentUninstallNamesTheApp(t *testing.T) {
	e := appsHome(t)
	r := runCmd(t, opts{}, "clean", "applications", "--app", "Acme Foo", "--delete-permanently", "--keep-settings")
	if r.code != 0 || strings.Count(r.stdout, "would delete permanently") != 3 {
		t.Fatalf("dry run: exit %d\n%s%s", r.code, r.stdout, r.err)
	}
	if !strings.Contains(r.stdout, "Acme Foo would be deleted permanently") {
		t.Errorf("the apps line:\n%s", r.stdout)
	}
	r = runCmd(t, opts{terminal: true, stderrTerminal: true, stdin: "3\n"}, "clean", "applications", "--app", "Acme Foo", "--apply", "--delete-permanently")
	if r.code != 0 {
		t.Fatalf("exit %d\n%s%s", r.code, r.stdout, r.err)
	}
	for _, w := range []string{"Acme Foo: 3 items", "deleted permanently", "These 3 items", "Type 3 to delete them"} {
		if !strings.Contains(r.err, w) {
			t.Errorf("the question lacks %q:\n%s", w, r.err)
		}
	}
	if exists(filepath.Join(e.root, "Acme Foo.app")) || exists(filepath.Join(e.home, "Library/Caches/com.acme.foo")) {
		t.Error("the app or its data is still there")
	}
	if !exists(filepath.Join(e.home, "Library/Application Support/Acme Foo")) {
		t.Error("the part matched by name must stay")
	}
	if !strings.Contains(r.stdout, "Acme Foo deleted permanently") {
		t.Errorf("apps line:\n%s", r.stdout)
	}
}

// Stderr is part of the question, so it must be a terminal too.
func TestDeletePermanentlyApplyNeedsStderrToBeATerminalToo(t *testing.T) {
	home := buildHome(t)
	dmg := filepath.Join(home, "Downloads/old.dmg")
	r := runCmd(t, opts{terminal: true, stdin: "1\n"}, "clean", "--none", "--apply", "--delete-permanently", "--item", dmg)
	if r.code != exitUsage || !strings.Contains(r.err, "shows the list there") || !exists(dmg) {
		t.Errorf("exit %d, %q", r.code, r.err)
	}
}

// With --json a decline writes to stderr and stdout stays empty.
func TestDeclineWithJSONKeepsStdoutClean(t *testing.T) {
	home := buildHome(t)
	dmg := filepath.Join(home, "Downloads/old.dmg")
	r := runCmd(t, opts{terminal: true, stderrTerminal: true, stdin: "no\n"}, "clean", "--none", "--apply", "--json", "--delete-permanently", "--item", dmg)
	if r.code != 3 || r.stdout != "" || !strings.Contains(r.err, "Nothing was deleted.") || !exists(dmg) {
		t.Errorf("exit %d stdout %q stderr %q", r.code, r.stdout, r.err)
	}
}

// What the plan refused is listed before the question, with its reason.
func TestRejectionsAreListedBeforeTheQuestion(t *testing.T) {
	home := buildHome(t)
	dmg := filepath.Join(home, "Downloads/old.dmg")
	partial := filepath.Join(home, "Library/Caches/partialcache")
	r := runCmd(t, opts{terminal: true, stderrTerminal: true, stdin: "no\n"}, "clean", "--none", "--apply", "--delete-permanently", "--item", dmg, "--item", partial)
	i, j, k := strings.Index(r.err, "Not included:"), strings.Index(r.err, "partialcache"), strings.Index(r.err, "Type 1 to delete them")
	if i < 0 || j < i || k < j || !strings.Contains(r.err, "(partial") {
		t.Errorf("the list of rejections is not before the question:\n%s", r.err)
	}
}

// Pending input is thrown away right before the question is read.
type probeReader struct {
	r          io.Reader
	flushed    bool
	readBefore bool
}

func (p *probeReader) Read(b []byte) (int, error) {
	if !p.flushed {
		p.readBefore = true
	}
	return p.r.Read(b)
}

func TestPendingInputIsFlushedBeforeTheQuestion(t *testing.T) {
	home := buildHome(t)
	dmg := filepath.Join(home, "Downloads/old.dmg")
	pr := &probeReader{r: strings.NewReader("1\n")}
	flushes := 0
	r := runCmd(t, opts{terminal: true, stderrTerminal: true, reader: pr, flush: func(in io.Reader) {
		if in != io.Reader(pr) {
			t.Error("the flush was given another reader")
		}
		flushes++
		pr.flushed = true
	}}, "clean", "--none", "--apply", "--delete-permanently", "--item", dmg)
	if r.code != 0 || flushes != 1 || pr.readBefore {
		t.Errorf("exit %d, flushes %d, read before the flush %v\n%s", r.code, flushes, pr.readBefore, r.err)
	}
}

// The words of the question for what does not go for good, built from a plan.
func TestQuestionWordsForTheOtherActions(t *testing.T) {
	mk := func(id, key string, bundle bool, size int64) scanner.Item {
		it := scanner.Item{ID: id, Path: "/h/" + id, Module: "applications", RuleID: scanner.RulePart, Group: scanner.GroupInstalledApps,
			Risk: catalogue.RiskReview, Remove: catalogue.RemoveTrash, AppKey: key, App: "com.x." + key, AppName: "App " + key,
			Part: "support", Match: "id", SizeOnDisk: size}
		if bundle {
			it.RuleID, it.Part, it.Match = plan.RuleBundle, plan.PartBundle, "bundle"
		}
		return it
	}
	other := scanner.Item{ID: "o", Path: "/h/o", Module: "developer", RuleID: "developer.xcode.archives", Risk: catalogue.RiskReview, Remove: catalogue.RemoveTrash, SizeOnDisk: 7}
	cmdIt := scanner.Item{ID: "c", Path: "/h/c", Module: "developer", Risk: catalogue.RiskNeverAuto, Remove: catalogue.RemoveCommand, SizeOnDisk: 9}
	p := &plan.Plan{ID: "P", Removal: plan.RemovalDeletePermanently,
		Accepted: []plan.Accepted{
			// App A goes for good, entirely.
			{Item: mk("a-b", "A", true, 1000), Action: plan.ActionDeletePermanently},
			{Item: mk("a-p", "A", false, 100), Action: plan.ActionDeletePermanently},
			// App B stays on the Trash: its bundle and its data.
			{Item: mk("b-b", "B", true, 2000), Action: plan.ActionTrash},
			{Item: mk("b-p", "B", false, 200), Action: plan.ActionTrash},
			// App C goes through the Finder.
			{Item: mk("c-b", "C", true, 3000), Action: plan.ActionRecycle},
			{Item: other, Action: plan.ActionTrash},
			{Item: cmdIt, Action: plan.ActionCommand},
		},
		Rejected: []plan.Rejected{{ItemID: "r", Path: "/h/r", Reason: plan.ReasonOwnerRunning, Detail: "quit Foo"}},
	}
	var errb bytes.Buffer
	a := newApp(strings.NewReader("2\n"), io.Discard, &errb)
	a.flushInput = nil
	if !a.askPermanent(p, 2) {
		t.Fatal("the right number was refused")
	}
	out := errb.String()
	for _, w := range []string{
		"App A: 2 items, 1.1 kB deleted permanently",
		"App B: goes to the Trash with its data (2 items, 2.2 kB)",
		"App C: goes to the Trash with its data (1 item, 3.0 kB)",
		"because these kinds are never deleted directly",
		"because the app they belong to is not deleted for good",
		"because they could not be checked as removable whole",
		"go through the Finder",
		"removed by their tool's own command",
		"(owner-running: quit Foo)",
		"cannot be undone and the Trash will not keep a copy",
	} {
		if !strings.Contains(out, w) {
			t.Errorf("the question lacks %q:\n%s", w, out)
		}
	}
	if strings.Contains(out, "0 items, 0 B deleted permanently") || strings.Contains(out, "App B: 0") {
		t.Errorf("an app row of nothing:\n%s", out)
	}
}
