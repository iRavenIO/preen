//go:build preentest

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/catalogue/cattest"
	"github.com/iRavenIO/preen/core/engine"
	"github.com/iRavenIO/preen/core/records"
	rootengine "github.com/iRavenIO/preen/core/root"
)

const sysYAML = `- id: sys.caches
  module: cleanup
  group: sysg
  title: System caches
  scope: root
  paths: ["/Library/Caches/*"]
  risk: review
  remove: trash
  expected_owners: [any]
- id: sys.rootonly
  module: cleanup
  group: sysroot
  title: Root's logs
  scope: root
  paths: ["/Library/Logs/*"]
  risk: review
  remove: trash
  expected_owners: [root]
`

// sysWorld is rootWorld with the places of the system caches and logs, root's
// home with its log place, an administrator person, the effective user root, and
// (with yaml) a catalogue that has entries of scope root.
func sysWorld(t *testing.T, yaml string) (sys, personDir string) {
	t.Helper()
	sys, personDir, _ = sysWorldHome(t, yaml)
	return sys, personDir
}

// sysWorldHome is sysWorld that also returns the fake home of the person's own
// engine.
func sysWorldHome(t *testing.T, yaml string) (sys, personDir, home string) {
	t.Helper()
	home, _, personDir = rootWorld(t)
	sys = filepath.Dir(filepath.Dir(personDir))
	for _, d := range []string{"Library/Caches", "Library/Logs", "private/var/root"} {
		if err := os.MkdirAll(filepath.Join(sys, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	os.Chmod(filepath.Join(sys, "private/var/root"), 0o750)
	t.Cleanup(rootengine.SetEffectiveUIDForTest(0))
	t.Cleanup(rootengine.SetAdminForTest(func(uint32) (bool, error) { return true, nil }))
	t.Cleanup(rootengine.SetRootHomeForTest("/var/root"))
	if yaml != "" {
		cat, err := catalogue.Load(cattest.FS(yaml), catalogue.DefaultOptions())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(engine.SetRootCatalogueForTest(cat))
	}
	return sys, personDir, home
}

func rootRun(t *testing.T, o opts, args ...string) result {
	t.Helper()
	o.root = true
	return runCmd(t, o, append([]string{"root"}, args...)...)
}

func cachePut(t *testing.T, sys, rel string, blocks int) string {
	t.Helper()
	p := filepath.Join(sys, rel)
	put(t, p, blocks)
	return p
}

// The built-in catalogue has the system entries of Cleanup: system caches, logs
// and crash reports. On a system root with nothing in those places the scan
// lists the groups by their titles with nothing found, and a clean has nothing
// to select and asks nothing.
func TestRootScanAndCleanWithTheBuiltInSystemEntriesAndNothingThere(t *testing.T) {
	sysWorld(t, "")
	r := rootRun(t, opts{}, "scan")
	if r.code != exitOK || r.err != "" {
		t.Fatalf("scan: code %d err %q", r.code, r.err)
	}
	for _, want := range []string{"scanned as administrator", "System caches", "System logs", "System crash reports", "nothing found"} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("the scan lacks %q:\n%s", want, r.stdout)
		}
	}
	if strings.Contains(r.stdout, "[x]") || strings.Contains(r.stdout, "No system entries yet") {
		t.Errorf("the scan says something wrong:\n%s", r.stdout)
	}
	for _, args := range [][]string{{"clean"}, {"clean", "--all", "--apply"}} {
		r := rootRun(t, opts{}, args...)
		if r.code != exitOK || !strings.Contains(r.stdout, "Nothing is selected") || r.err != "" {
			t.Errorf("%v: code %d out %q err %q", args, r.code, r.stdout, r.err)
		}
	}
}

// Every command of the root engine needs root, a dry run included, and the
// person from sudo who is an administrator.
func TestRootEngineCommandsNeedRootAndAnAdministrator(t *testing.T) {
	sys, _ := sysWorld(t, sysYAML)
	p := cachePut(t, sys, "Library/Caches/a/f", 1)
	for _, args := range [][]string{{"root", "scan"}, {"root", "clean", "--all"}, {"root", "clean", "--all", "--apply"}, {"root", "moves"},
		{"root", "restore", strings.Repeat("a", 32)}, {"root", "finish", strings.Repeat("a", 32), "--apply"}} {
		r := runCmd(t, opts{}, args...)
		if r.code != exitUsage || !strings.Contains(r.err, "needs root") || !strings.Contains(r.err, "sudo preen root") || r.stdout != "" {
			t.Errorf("%v: code %d out %q err %q", args, r.code, r.stdout, r.err)
		}
	}
	// As root, but sudo said nothing, or the person is not an administrator.
	rootengine.SetSudoUIDForTest("", false)
	if r := rootRun(t, opts{}, "scan"); r.code != exitUsage || !strings.Contains(r.err, "nothing was done") || r.stdout != "" {
		t.Errorf("no person: code %d out %q err %q", r.code, r.stdout, r.err)
	}
	t.Cleanup(rootengine.SetSudoUIDForTest(fmt.Sprint(os.Getuid()), true))
	rootengine.SetSudoUIDForTest(fmt.Sprint(os.Getuid()), true)
	rootengine.SetAdminForTest(func(uint32) (bool, error) { return false, nil })
	if r := rootRun(t, opts{}, "scan"); r.code != exitUsage || !strings.Contains(r.err, "not an administrator") {
		t.Errorf("standard user: code %d err %q", r.code, r.err)
	}
	if !exists(p) {
		t.Error("something moved")
	}
}

func TestRootScanListsWhatIsThereAndTicksNothing(t *testing.T) {
	sys, _ := sysWorld(t, sysYAML)
	cachePut(t, sys, "Library/Caches/com.example.a/f", 2)
	cachePut(t, sys, "Library/Logs/x.log", 1) // not root's: its entry expects root
	r := rootRun(t, opts{}, "scan")
	if r.code != exitOK || r.err != "" {
		t.Fatalf("code %d err %q", r.code, r.err)
	}
	for _, want := range []string{"scanned as administrator", "Title of sysg [sysg]", "[ ]", "/Library/Caches/com.example.a",
		"[-]", "/Library/Logs/x.log", "belongs to user", "which its entry does not expect"} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("the scan lacks %q:\n%s", want, r.stdout)
		}
	}
	if strings.Contains(r.stdout, "[x]") {
		t.Errorf("an item is ticked:\n%s", r.stdout)
	}
	if r := rootRun(t, opts{}, "scan", "nomodule"); r.code != exitUsage {
		t.Errorf("an unknown module: %d %q", r.code, r.err)
	}
}

// The dry run of a clean shows the plan with Restore per item, moves nothing and
// is not --apply.
func TestRootCleanDryRunShowsThePlanAndMovesNothing(t *testing.T) {
	sys, personDir := sysWorld(t, sysYAML)
	a := cachePut(t, sys, "Library/Caches/com.example.a/f", 2)
	log := cachePut(t, sys, "Library/Logs/x.log", 1)
	// Nothing is selected without a selector: no system item is ticked.
	r := rootRun(t, opts{}, "clean")
	if r.code != exitOK || !strings.Contains(r.stdout, "Nothing is selected") {
		t.Errorf("code %d out %q err %q", r.code, r.stdout, r.err)
	}
	r = rootRun(t, opts{}, "clean", "--all")
	if r.code != exitOK || r.err != "" {
		t.Fatalf("code %d err %q out %q", r.code, r.err, r.stdout)
	}
	for _, want := range []string{"Dry run: nothing is moved", "As administrator: 1 item,", "They go to your Trash",
		"Restore available: yes (", "extended attributes are not put back", "/Library/Caches/com.example.a",
		"Not included:", "/Library/Logs/x.log", "owner-unexpected", "Add --apply to clean"} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("the dry run lacks %q:\n%s", want, r.stdout)
		}
	}
	if !exists(a) || !exists(log) {
		t.Error("the dry run moved something")
	}
	if es, _ := os.ReadDir(filepath.Join(personDir, ".Trash")); len(es) != 0 {
		t.Errorf("the Trash holds %v", es)
	}
	// A dry run asks nothing and a selector that names nothing stops it.
	r = rootRun(t, opts{}, "clean", "--item", "/Library/Caches/nothing")
	if r.code != exitUsage || !strings.Contains(r.err, "nothing was run") {
		t.Errorf("unmatched: %d %q", r.code, r.err)
	}
}

var idRe = regexp.MustCompile(`[0-9a-f]{32}`)

// The real run: the typed yes, the move into the person's Trash, what it says,
// the list of moves and Restore, which puts the item back.
func TestRootCleanApplyMovesAsksAndCanBeRestored(t *testing.T) {
	sys, personDir, home := sysWorldHome(t, sysYAML)
	a := cachePut(t, sys, "Library/Caches/com.example.a/f", 2)
	cachePut(t, sys, "Library/Caches/com.example.a/sub/g", 1)
	args := []string{"clean", "--group", "sysg", "--apply"}
	// No terminal: no run, and no flag stands for the yes.
	r := rootRun(t, opts{}, args...)
	if r.code != exitUsage || !strings.Contains(r.err, "typing yes at a terminal") || !exists(a) {
		t.Errorf("no terminal: %d %q", r.code, r.err)
	}
	// A terminal for the answer and none for the plan: nobody would see what a yes is for.
	r = rootRun(t, opts{terminal: true, stdin: "yes\n"}, args...)
	if r.code != exitUsage || !exists(a) {
		t.Errorf("plan not on a terminal: %d %q", r.code, r.err)
	}
	// A no.
	r = rootRun(t, opts{terminal: true, stderrTerminal: true, stdin: "no\n"}, args...)
	if r.code != exitDeclined || !strings.Contains(r.stdout, "Nothing was moved.") || !exists(a) {
		t.Errorf("declined: %d out %q", r.code, r.stdout)
	}
	// A yes.
	r = rootRun(t, opts{terminal: true, stderrTerminal: true, stdin: "yes\n"}, args...)
	if r.code != exitOK || r.err != "" {
		t.Fatalf("code %d err %q out %q", r.code, r.err, r.stdout)
	}
	for _, want := range []string{"Applying:", "As administrator: 1 item,", "Type yes to move these 1 item", "moved   /Library/Caches/com.example.a to ",
		"1 item,", "moved to your Trash; 0 skipped, 0 failed", "sudo preen root moves lists what can be put back", "Recorded in", "administrator's log"} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("the run lacks %q:\n%s", want, r.stdout)
		}
	}
	if exists(a) || !exists(filepath.Join(personDir, ".Trash", "com.example.a", "sub", "g")) {
		t.Error("the item did not move into the person's Trash")
	}
	// The moves.
	m := rootRun(t, opts{}, "moves")
	id := idRe.FindString(m.stdout)
	if m.code != exitOK || id == "" || !strings.Contains(m.stdout, "restorable") ||
		!strings.Contains(m.stdout, "sudo preen root restore "+id+" --apply") || !strings.Contains(m.stdout, "/Library/Caches/com.example.a") {
		t.Fatalf("moves: %d %q", m.code, m.stdout)
	}
	// A dry Restore changes nothing; a real one asks for the yes.
	d := rootRun(t, opts{}, "restore", id)
	if d.code != exitOK || !strings.Contains(d.stdout, "Dry run: every check passed") || exists(a) {
		t.Errorf("dry restore: %d %q %q", d.code, d.stdout, d.err)
	}
	if r := rootRun(t, opts{}, "restore", id, "--apply"); r.code != exitUsage || exists(a) {
		t.Errorf("restore without a terminal: %d %q", r.code, r.err)
	}
	if r := rootRun(t, opts{terminal: true, stderrTerminal: true, stdin: "n\n"}, "restore", id, "--apply"); r.code != exitDeclined || exists(a) {
		t.Errorf("declined restore: %d %q", r.code, r.stdout)
	}
	rr := rootRun(t, opts{terminal: true, stderrTerminal: true, stdin: "yes\n"}, "restore", id, "--apply")
	if rr.code != exitOK || !strings.Contains(rr.stdout, "restore: done.") || !strings.Contains(rr.stdout, "Extended attributes are not put back") ||
		!exists(filepath.Join(sys, "Library/Caches/com.example.a/sub/g")) {
		t.Fatalf("restore: %d %q %q", rr.code, rr.stdout, rr.err)
	}
	if m := rootRun(t, opts{}, "moves"); !strings.Contains(m.stdout, "restored") || strings.Contains(m.stdout, "put it back:") {
		t.Errorf("moves after: %q", m.stdout)
	}
	// And a second Restore is refused with its reason.
	if r := rootRun(t, opts{}, "restore", id); r.code != exitFailed || !strings.Contains(r.stdout, "already-restored") {
		t.Errorf("again: %d %q", r.code, r.stdout)
	}
	if exists(filepath.Join(home, "Library/Application Support/preen")) {
		t.Error("the person's log folder was written")
	}
	// The lines are in root's log, which the person's `preen log` does not show.
	if lr := runCmd(t, opts{}, "log"); strings.Contains(lr.stdout, "com.example.a") {
		t.Errorf("the person's log shows root's work: %q", lr.stdout)
	}
}

// The caps of the plan: the command says what to do, and runs nothing.
func TestRootCleanCapMessage(t *testing.T) {
	sys, _ := sysWorld(t, sysYAML)
	for i := 0; i < 301; i++ {
		cachePut(t, sys, fmt.Sprintf("Library/Caches/c%03d/f", i), 1)
	}
	r := rootRun(t, opts{}, "clean", "--all")
	if r.code != exitUsage || !strings.Contains(r.err, "select fewer system items") || !strings.Contains(r.err, "300 items or 64 GB") {
		t.Errorf("code %d err %q out %q", r.code, r.err, r.stdout)
	}
}

// A move that stopped in its hand-over is shown with what can be done, and the
// finish command refuses what has no record. (The finish itself is tested in
// package root, where the crash can be made.)
func TestRootMovesShowsAnInterruptedHandOver(t *testing.T) {
	sys, _ := sysWorld(t, sysYAML)
	cachePut(t, sys, "Library/Caches/x/f", 1) // makes the engine's log place
	rootRun(t, opts{}, "scan")
	st, err := records.Open(filepath.Join(sys, "private/var/root/Library/Application Support/preen"))
	if err != nil {
		t.Fatal(err)
	}
	id := strings.Repeat("c", 32)
	uid := uint32(os.Getuid())
	trashed := "/Users/person/.Trash/x"
	for _, l := range []records.RootRecord{
		{Action: "move", State: records.RootAsked, Person: uid, ID: id, Path: "/Library/Caches/x"},
		{Action: "move", State: records.RootMoved, Person: uid, ID: id, Path: "/Library/Caches/x", TrashedTo: trashed},
	} {
		if err := st.AppendRoot(l); err != nil {
			t.Fatal(err)
		}
	}
	m := rootRun(t, opts{}, "moves")
	if m.code != exitOK || !strings.Contains(m.stdout, id+"  ") || !strings.Contains(m.stdout, "unfinished") ||
		!strings.Contains(m.stdout, "sudo preen root finish "+id+" --apply") || !strings.Contains(m.stdout, trashed) {
		t.Fatalf("moves: %d %q", m.code, m.stdout)
	}
	f := rootRun(t, opts{}, "finish", id)
	if f.code != exitFailed || f.stdout != "finish was refused (no-record): the entry record (pre) is missing, so the hand-over cannot be finished: "+
		"an administrator can look at "+trashed+"\nNothing was changed by the refusal.\n" {
		t.Errorf("finish: %d %q", f.code, f.stdout)
	}
	// A restore of it says where the item is.
	r := rootRun(t, opts{}, "restore", id)
	if r.code != exitFailed || !strings.Contains(r.stdout, "unfinished") || !strings.Contains(r.stdout, trashed) {
		t.Errorf("restore: %d %q", r.code, r.stdout)
	}
}

func TestRootHelpNamesTheNewCommands(t *testing.T) {
	sysWorld(t, "")
	r := runCmd(t, opts{}, "root", "--help")
	for _, want := range []string{"sudo preen root scan", "sudo preen root clean", "sudo preen root moves", "sudo preen root restore ID", "sudo preen root finish ID",
		"sudo preen root free"} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("help lacks %q", want)
		}
	}
	for _, c := range []string{"scan", "clean", "moves", "restore", "finish"} {
		if r := runCmd(t, opts{}, "root", c, "--help"); r.code != exitOK {
			t.Errorf("%s --help: %d", c, r.code)
		}
	}
}

// The group line of a root scan counts what can be chosen and says how many
// more cannot be cleaned; an empty folder is left out and a note says so. The
// blocked item is still listed with its reason.
func TestRootScanGroupLineSaysWhatCannotBeCleaned(t *testing.T) {
	sys, _ := sysWorld(t, sysYAML)
	// The test user owns these, which the entry (expected owner root) does not
	// expect: they are listed as blocked.
	cachePut(t, sys, "Library/Logs/com.apple.iconservices.store/f", 4)
	cachePut(t, sys, "Library/Logs/com.apple.other.store/f", 4)
	if err := os.MkdirAll(filepath.Join(sys, "Library/Caches/Xsan"), 0o755); err != nil {
		t.Fatal(err)
	}
	r := rootRun(t, opts{}, "scan")
	if r.code != exitOK {
		t.Fatalf("code %d err %q", r.code, r.err)
	}
	if !strings.Contains(r.stdout, "[sysroot]: nothing that can be cleaned (2 more cannot be cleaned, ") {
		t.Errorf("group line:\n%s", r.stdout)
	}
	for _, want := range []string{"com.apple.iconservices.store", "does not expect", "1 empty item was left out of Title of sysg  (sys.caches)"} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("the scan lacks %q:\n%s", want, r.stdout)
		}
	}
	if strings.Contains(r.stdout, "Xsan") {
		t.Errorf("an empty folder is listed:\n%s", r.stdout)
	}
}
