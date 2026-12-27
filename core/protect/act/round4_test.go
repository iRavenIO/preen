//go:build preentest

package act

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iRavenIO/preen/core/protect/scan"
	"github.com/iRavenIO/preen/core/records"
)

func strandHooks(suffix string) func() {
	r1 := SetBeforeRenameForTest(func(path string) {
		if strings.HasSuffix(path, suffix) {
			os.Rename(path, path+".orig")
			os.WriteFile(path, []byte("swapped"), 0o755)
		}
	})
	r2 := SetAfterRenameForTest(func(path string) {
		if strings.HasSuffix(path, suffix) {
			os.WriteFile(path, []byte("recreated"), 0o644)
		}
	})
	return func() { r1(); r2() }
}

// Should-fix 1, nits 3
func TestAStrandedEntryShowsItsNoteInListAndRestore(t *testing.T) {
	e := newEnv(t)
	f := e.write("Downloads/evil", 0o755, "payload")
	defer strandHooks("evil")()
	r := e.run(e.plan(Options{}, finding("n1", f, scan.GroupMalware)), true)[0]
	if r.Reason != ReasonStranded {
		t.Fatalf("%+v", r)
	}
	es := e.entries()
	if len(es) != 1 || !strings.Contains(es[0].Note, "not the object that was checked") || es[0].Size != int64(len("swapped")) {
		t.Fatalf("%+v", es)
	}
	os.Remove(f)
	dry, _ := Restore(e.home, r.Quarantine, false)
	if !strings.HasPrefix(dry.Line, "Note: This is not the object") {
		t.Fatalf("dry: %q", dry.Line)
	}
	res, _ := Restore(e.home, r.Quarantine, true)
	if !res.Done || !strings.HasPrefix(res.Line, "Note: This is not the object") {
		t.Fatalf("apply: %+v", res)
	}
}

// Should-fix 2
func TestAStrandedPlistInDeleteModeIsNotReportedAsMoved(t *testing.T) {
	e := newEnv(t)
	f := e.write("Downloads/evil", 0o755, "payload")
	pl := e.write("Library/LaunchAgents/com.evil.plist", 0o644, "<plist/>")
	fd := finding("n2", f, scan.GroupMalware)
	fd.StartedBy = "Launch agent com.evil (" + pl + ")"
	defer SetTurnOffForTest(func(context.Context, Logger, string, bool) (bool, string) { return true, "" })()
	defer strandHooks(".plist")()
	one := 1
	rs, err := Execute(context.Background(), e.plan(Options{Delete: true}, fd), RunOptions{Apply: true, Log: e.log, ConfirmedCount: &one})
	if err != nil {
		t.Fatal(err)
	}
	r := rs[0]
	if exists(f) || r.Reason != ReasonStranded || r.Quarantine == "" || strings.Contains(r.Line, "Moved the launch agent") || !strings.Contains(r.Line, "was not moved") {
		t.Fatalf("%+v", r)
	}
	var failed, quarantined bool
	for _, l := range e.logged() {
		if l.Action == "quarantine-agent" {
			failed = failed || (l.State == records.Failed && l.Reason == string(ReasonStranded))
			quarantined = quarantined || l.State == records.Quarantined
		}
	}
	if !failed || quarantined {
		t.Fatalf("log failed=%v quarantined=%v", failed, quarantined)
	}
}

// Nit 6
func TestExtensionPathCaseDoesNotSkipTheBrowserCheck(t *testing.T) {
	e := newEnv(t)
	rel := "Library/Application Support/Microsoft Edge/Default/Extensions/abcdefghijklmnopabcdefghijklmnop"
	e.write(rel+"/1.0_0/manifest.json", 0o644, "{}")
	alt := filepath.Join(e.home, "library/application support/microsoft edge/default/extensions/abcdefghijklmnopabcdefghijklmnop")
	if _, err := os.Lstat(alt); err != nil {
		t.Skip("a case-sensitive volume")
	}
	var asked int
	defer SetBrowserRunningForTest(func(string) (bool, error) { asked++; return true, nil })()
	if it := e.plan(Options{}, finding("n6", alt, scan.GroupAdware)).Items[0]; it.Refused != ReasonBrowserOpen || asked == 0 {
		t.Fatalf("%+v asked=%d", it, asked)
	}
}

// T001: the plist of a startup item could not be moved after the item was.
func TestStrandedPlistReadsDoneWithANote(t *testing.T) {
	e := newEnv(t)
	f := e.write("Downloads/evil", 0o755, "payload")
	pl := e.write("Library/LaunchAgents/com.evil.plist", 0o644, "<plist/>")
	fd := finding("t1a", f, scan.GroupMalware)
	fd.StartedBy = "Launch agent com.evil (" + pl + ")"
	defer SetTurnOffForTest(func(context.Context, Logger, string, bool) (bool, string) { return true, "" })()
	defer strandHooks(".plist")()
	r := e.run(e.plan(Options{}, fd), true)[0]
	if r.State != StateDone || r.Quarantine == "" || exists(f) {
		t.Fatalf("%+v", r)
	}
	if !strings.Contains(r.Line, pl) || !strings.Contains(r.Line, "no longer starts anything") {
		t.Fatalf("the line does not name the plist that is left: %q", r.Line)
	}
}

// T001: the item could not be moved, so the plist is in place too.
func TestPlistStillInPlaceReadsFailed(t *testing.T) {
	e := newEnv(t)
	f := e.write("Downloads/evil", 0o755, "payload")
	pl := e.write("Library/LaunchAgents/com.evil.plist", 0o644, "<plist/>")
	fd := finding("t1b", f, scan.GroupMalware)
	fd.StartedBy = "Launch agent com.evil (" + pl + ")"
	defer SetTurnOffForTest(func(context.Context, Logger, string, bool) (bool, string) { return true, "" })()
	p := e.plan(Options{}, fd)
	// The item is replaced before the move: it stays, and so does the plist.
	defer SetBeforeRenameForTest(func(path string) {
		if strings.HasSuffix(path, "evil") {
			os.Remove(path)
			os.WriteFile(path, []byte("other content"), 0o755)
		}
	})()
	r := e.run(p, true)[0]
	if r.State != StateFailed || r.Reason == "" || !exists(f) || !exists(pl) {
		t.Fatalf("%+v", r)
	}
	if !strings.Contains(r.Line, agentStaysOff) {
		t.Fatalf("the line does not say the job stays switched off: %q", r.Line)
	}
}

// T001: the execute-permission warning is in the line, also with a plist that stays.
func TestExecuteBitThatStaysIsNamed(t *testing.T) {
	e := newEnv(t)
	e.write("Downloads/Big.app/Contents/Info.plist", 0o644, "<plist/>")
	for i := 0; i < 5; i++ {
		e.write("Downloads/Big.app/Contents/f"+string(rune('a'+i)), 0o755, "x")
	}
	old := modeWalkLimit
	modeWalkLimit = 2
	defer func() { modeWalkLimit = old }()
	r := e.run(e.plan(Options{}, finding("t1c", filepath.Join(e.home, "Downloads/Big.app/Contents/fa"), scan.GroupMalware)), true)[0]
	if r.State != StateDone || !strings.Contains(r.Line, "Moved it to the quarantine, but its execute permission could not be removed.") {
		t.Fatalf("%+v", r)
	}
	if strings.Count(r.Line, "execute") != 1 {
		t.Errorf("the warning is said twice: %q", r.Line)
	}
}
