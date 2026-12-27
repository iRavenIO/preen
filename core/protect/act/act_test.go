//go:build preentest

package act

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/protect/ignore"
	"github.com/iRavenIO/preen/core/protect/scan"
	"github.com/iRavenIO/preen/core/records"
)

func TestQuarantineThenRestoreRoundTrip(t *testing.T) {
	e := newEnv(t)
	f := e.write("Downloads/evil", 0o755, "payload")
	d := filepath.Join(e.home, "Downloads", "bundle")
	e.write("Downloads/bundle/run.sh", 0o750, "#!/bin/sh")
	e.write("Downloads/bundle/data.txt", 0o644, "x")
	p := e.plan(Options{}, finding("f1", f, scan.GroupMalware), finding("f2", filepath.Join(d, "run.sh"), scan.GroupAdware))
	// f2 is inside a plain folder: it acts on the file, not the folder.
	rs := e.run(p, true)
	for _, r := range rs {
		if r.State != StateDone {
			t.Fatalf("%+v", r)
		}
	}
	if exists(f) || exists(filepath.Join(d, "run.sh")) {
		t.Fatal("files were not moved")
	}
	if !exists(filepath.Join(d, "data.txt")) {
		t.Fatal("a neighbour was moved")
	}
	es := e.entries()
	if len(es) != 2 {
		t.Fatalf("entries = %+v", es)
	}
	q := quarantineRootOf(e.home)
	for _, en := range es {
		item := filepath.Join(q, en.ID, slotItem)
		if m := mode(t, item); m&0o111 != 0 {
			t.Errorf("%s keeps execute bits: %v", en.Path, m)
		}
		if !hasAttr(item) {
			t.Errorf("%s has no quarantine attribute", en.Path)
		}
	}
	if m := mode(t, q); m != 0o700 {
		t.Errorf("quarantine mode = %o", m)
	}
	for _, en := range es {
		res, err := Restore(e.home, en.ID, true)
		if err != nil || !res.Done {
			t.Fatalf("restore: %+v %v", res, err)
		}
	}
	if m := mode(t, f); m != 0o755 {
		t.Errorf("mode after restore = %o", m)
	}
	if m := mode(t, filepath.Join(d, "run.sh")); m != 0o750 {
		t.Errorf("mode after restore = %o", m)
	}
	if hasAttr(f) {
		t.Error("the quarantine attribute stayed")
	}
	if len(e.entries()) != 0 {
		t.Error("entries are left")
	}
}

func TestFolderQuarantineStripsEveryFileAndRestoreBringsThemBack(t *testing.T) {
	e := newEnv(t)
	e.write("Downloads/Bad.app/Contents/MacOS/bad", 0o755, "m")
	e.write("Downloads/Bad.app/Contents/Resources/tool", 0o700, "m")
	e.write("Downloads/Bad.app/Contents/Info.plist", 0o644, "m")
	f := filepath.Join(e.home, "Downloads/Bad.app/Contents/MacOS/bad")
	p := e.plan(Options{}, finding("a1", f, scan.GroupMalware))
	if p.Items[0].Target != filepath.Join(e.home, "Downloads/Bad.app") {
		t.Fatalf("target = %s", p.Items[0].Target)
	}
	r := e.run(p, true)[0]
	if r.State != StateDone {
		t.Fatalf("%+v", r)
	}
	en := e.entries()[0]
	item := filepath.Join(quarantineRootOf(e.home), en.ID, slotItem)
	for _, rel := range []string{"Contents/MacOS/bad", "Contents/Resources/tool"} {
		if m := mode(t, filepath.Join(item, rel)); m&0o111 != 0 {
			t.Errorf("%s keeps %o", rel, m)
		}
	}
	if _, err := Restore(e.home, en.ID, true); err != nil {
		t.Fatal(err)
	}
	if m := mode(t, f); m != 0o755 {
		t.Errorf("bad = %o", m)
	}
	if m := mode(t, filepath.Join(e.home, "Downloads/Bad.app/Contents/Resources/tool")); m != 0o700 {
		t.Errorf("tool = %o", m)
	}
}

func TestOutermostAppIsTheTarget(t *testing.T) {
	e := newEnv(t)
	e.write("Downloads/Outer.app/Contents/Info.plist", 0o644, "<plist/>")
	e.write("Downloads/Outer.app/Contents/Frameworks/Inner.app/Contents/MacOS/x", 0o755, "m")
	f := filepath.Join(e.home, "Downloads/Outer.app/Contents/Frameworks/Inner.app/Contents/MacOS/x")
	p := e.plan(Options{}, finding("o1", f, scan.GroupMalware))
	it := p.Items[0]
	if it.Refused != "" || it.Target != filepath.Join(e.home, "Downloads/Outer.app") || it.Name != "Outer.app" {
		t.Fatalf("%+v", it)
	}
	e.run(p, true)
	if exists(filepath.Join(e.home, "Downloads/Outer.app")) {
		t.Error("the host app stayed")
	}
}

func TestRestoreRefusesATakenNameAndAReplacedParent(t *testing.T) {
	e := newEnv(t)
	f := e.write("Downloads/evil", 0o755, "payload")
	e.run(e.plan(Options{}, finding("f1", f, scan.GroupMalware)), true)
	id := e.entries()[0].ID

	if err := os.WriteFile(f, []byte("someone else"), 0o644); err != nil {
		t.Fatal(err)
	}
	res, _ := Restore(e.home, id, true)
	if res.Done || res.Reason != string(ReasonChanged) || !strings.Contains(res.Line, "taken") {
		t.Fatalf("taken name: %+v", res)
	}
	if b, _ := os.ReadFile(f); string(b) != "someone else" {
		t.Fatal("restore overwrote a file")
	}
	os.Remove(f)

	dl := filepath.Join(e.home, "Downloads")
	if err := os.Rename(dl, dl+"-old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dl, 0o755); err != nil {
		t.Fatal(err)
	}
	res, _ = Restore(e.home, id, true)
	if res.Done || !strings.Contains(res.Line, "replaced") {
		t.Fatalf("replaced parent: %+v", res)
	}
	if exists(f) || len(e.entries()) != 1 {
		t.Fatal("something moved")
	}
	// A parent that is now a link is refused too.
	os.Remove(dl)
	if err := os.Symlink(dl+"-old", dl); err != nil {
		t.Fatal(err)
	}
	res, _ = Restore(e.home, id, true)
	if res.Done || res.Reason != string(ReasonLink) {
		t.Fatalf("link parent: %+v", res)
	}
	// Dry run changes nothing and a bad id is refused.
	if res, _ = Restore(e.home, "../../etc", true); res.Done || res.Reason == "" {
		t.Fatalf("bad id: %+v", res)
	}
}

func TestLinkAtTheTargetIsRefusedAndNotFollowed(t *testing.T) {
	e := newEnv(t)
	real := e.write("Downloads/real", 0o755, "payload")
	link := filepath.Join(e.home, "Downloads", "lnk")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	p := e.plan(Options{}, finding("l1", link, scan.GroupMalware))
	if p.Items[0].Refused != ReasonLink {
		t.Fatalf("%+v", p.Items[0])
	}
	// The target is a plain file at plan time and a link at run time.
	f := e.write("Downloads/evil", 0o755, "p2")
	p = e.plan(Options{}, finding("l2", f, scan.GroupMalware))
	os.Remove(f)
	if err := os.Symlink(real, f); err != nil {
		t.Fatal(err)
	}
	r := e.run(p, true)[0]
	if r.State != StateRefused || r.Reason != ReasonLink {
		t.Fatalf("%+v", r)
	}
	if !exists(real) || mode(t, real) != 0o755 {
		t.Fatal("the link was followed")
	}
}

func TestLinkInTheQuarantineRootIsRefused(t *testing.T) {
	e := newEnv(t)
	f := e.write("Downloads/evil", 0o755, "payload")
	other := filepath.Join(e.home, "elsewhere")
	if err := os.MkdirAll(other, 0o700); err != nil {
		t.Fatal(err)
	}
	q := quarantineRootOf(e.home)
	if err := os.MkdirAll(filepath.Dir(q), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, q); err != nil {
		t.Fatal(err)
	}
	p := e.plan(Options{}, finding("q1", f, scan.GroupMalware))
	r := e.run(p, true)[0]
	if r.State != StateFailed || r.Reason != ReasonLink {
		t.Fatalf("%+v", r)
	}
	if !exists(f) {
		t.Fatal("the file moved through a link")
	}
	if names, _ := os.ReadDir(other); len(names) != 0 {
		t.Fatal("something was written through the link")
	}
	if _, err := List(e.home); err == nil {
		t.Error("List used a linked quarantine")
	}
}

func TestIdentityChangedAfterThePlanIsRefused(t *testing.T) {
	e := newEnv(t)
	f := e.write("Downloads/evil", 0o755, "payload")
	p := e.plan(Options{}, finding("c1", f, scan.GroupMalware))
	os.Remove(f)
	e.write("Downloads/evil", 0o755, "payload")
	r := e.run(p, true)[0]
	if r.State != StateRefused || r.Reason != ReasonChanged {
		t.Fatalf("%+v", r)
	}
	if len(e.entries()) != 0 {
		t.Error("it moved")
	}
	// The same inode with other content is changed too.
	f2 := e.write("Downloads/evil2", 0o755, "payload")
	p = e.plan(Options{}, finding("c2", f2, scan.GroupMalware))
	time.Sleep(10 * time.Millisecond)
	if err := os.WriteFile(f2, []byte("payloaX"), 0o755); err != nil {
		t.Fatal(err)
	}
	if r = e.run(p, true)[0]; r.Reason != ReasonChanged {
		t.Fatalf("%+v", r)
	}
	// A replaced parent folder.
	f3 := e.write("Downloads/sub/evil3", 0o755, "z")
	p = e.plan(Options{}, finding("c3", f3, scan.GroupMalware))
	sub := filepath.Join(e.home, "Downloads/sub")
	os.Rename(sub, sub+"-x")
	os.Mkdir(sub, 0o755)
	os.Rename(filepath.Join(sub+"-x", "evil3"), f3)
	if r = e.run(p, true)[0]; r.Reason != ReasonChanged {
		t.Fatalf("parent: %+v", r)
	}
}

func TestPlanExpiresAndRunsOnce(t *testing.T) {
	e := newEnv(t)
	f := e.write("Downloads/evil", 0o755, "payload")
	p := e.plan(Options{}, finding("x1", f, scan.GroupMalware))
	e.run(p, true)
	if _, err := Execute(context.Background(), p, RunOptions{Apply: true, Log: e.log}); err != ErrUsed {
		t.Fatalf("second run: %v", err)
	}
	f = e.write("Downloads/evil", 0o755, "payload")
	p = e.plan(Options{}, finding("x2", f, scan.GroupMalware))
	restore := SetNowForTest(func() time.Time { return time.Now().Add(PlanLife + time.Second) })
	defer restore()
	if _, err := Execute(context.Background(), p, RunOptions{Apply: true, Log: e.log}); err != ErrExpired {
		t.Fatalf("expired: %v", err)
	}
	restore()
	if !exists(f) {
		t.Fatal("an expired plan moved a file")
	}
	// A plan whose items were changed no longer matches its digest.
	p.Items[0].Target = "/etc/passwd"
	if _, err := Execute(context.Background(), p, RunOptions{Apply: true, Log: e.log}); err != ErrDigest {
		t.Fatalf("digest: %v", err)
	}
}

func TestAnotherVolumeMovesNothing(t *testing.T) {
	e := newEnv(t)
	f := e.write("Downloads/evil", 0o755, "payload")
	defer SetVolumeForTest(func(a, b uint64) bool { return false })()
	p := e.plan(Options{}, finding("v1", f, scan.GroupMalware))
	if p.Items[0].Refused != ReasonOtherVolume {
		t.Fatalf("%+v", p.Items[0])
	}
	// The plan said yes and the volume changed before the run.
	SetVolumeForTest(func(a, b uint64) bool { return true })()
	restore := SetVolumeForTest(func(a, b uint64) bool { return true })
	p = e.plan(Options{}, finding("v1", f, scan.GroupMalware))
	restore()
	defer SetVolumeForTest(func(a, b uint64) bool { return false })()
	r := e.run(p, true)[0]
	if r.State != StateFailed || r.Reason != ReasonOtherVolume {
		t.Fatalf("%+v", r)
	}
	if !exists(f) || mode(t, f) != 0o755 || len(e.entries()) != 0 {
		t.Fatal("something moved")
	}
}

func TestNoFileOffersKeepOnly(t *testing.T) {
	e := newEnv(t)
	nf := scan.Finding{ID: "n1", NoFile: true, Group: scan.GroupAdware, Family: "Ext"}
	p := e.plan(Options{}, nf)
	it := p.Items[0]
	if len(it.Offers) != 1 || it.Offers[0] != Keep || it.Refused != ReasonNoFile || !strings.Contains(it.Line, "Firefox's Add-ons page") {
		t.Fatalf("%+v", it)
	}
	if r := e.run(p, true)[0]; r.State != StateRefused || r.Reason != ReasonNoFile {
		t.Fatalf("%+v", r)
	}
	p = e.plan(Options{Delete: true}, nf)
	if p.Items[0].Refused != ReasonNoFile {
		t.Fatal("delete was offered")
	}
}

func TestKeepAddsTheIgnoreEntry(t *testing.T) {
	e := newEnv(t)
	f := e.write("Downloads/evil", 0o755, "payload")
	fd := finding("k1", f, scan.GroupMalware)
	p := e.plan(Options{Keeps: []string{"k1"}}, fd)
	if dry := e.run(p, false)[0]; dry.State != StateDryRun {
		t.Fatalf("%+v", dry)
	}
	st, _ := ignore.OpenAt(e.home)
	if m, _ := st.Matcher(); m.Has(fd.SHA256, f) {
		t.Fatal("a dry run kept it")
	}
	r := e.run(p, true)[0]
	if r.State != StateDone {
		t.Fatalf("%+v", r)
	}
	m, err := st.Matcher()
	if err != nil || !m.Has(fd.SHA256, f) {
		t.Fatalf("not on the list: %v", err)
	}
	if !exists(f) || len(e.entries()) != 0 {
		t.Fatal("keep changed a file")
	}
	// The next scan drops a finding that the matcher knows. The scan's own
	// rule is `Ignore.Has(f.SHA256, f.Path)`; the matcher is what it gets.
	var _ scan.Ignorer = m
}

func TestStopSigtermEndsTheProgramAndTheFileMoves(t *testing.T) {
	e := newEnv(t)
	pr := e.spawn("Downloads/evil", "sleep")
	fd := finding("s1", pr.path, scan.GroupMalware)
	fd.PIDs = []int{pr.cmd.Process.Pid}
	var sent []unix.Signal
	defer SetSignalForTest(func(pid int, s unix.Signal) error { sent = append(sent, s); return unix.Kill(pid, s) })()
	p := e.plan(Options{}, fd)
	if p.Items[0].Refused != "" || len(p.Items[0].Procs) != 1 {
		t.Fatalf("%+v", p.Items[0])
	}
	r := e.run(p, true)[0]
	if r.State != StateDone {
		t.Fatalf("%+v", r)
	}
	if !pr.ended() || len(sent) != 1 || sent[0] != unix.SIGTERM {
		t.Fatalf("ended=%v sent=%v", pr.alive(), sent)
	}
	if exists(pr.path) || len(e.entries()) != 1 {
		t.Fatal("the file did not move")
	}
}

func TestStopSigkillComesAfterTheGrace(t *testing.T) {
	e := newEnv(t)
	pr := e.spawn("Downloads/evil", "ignoreterm")
	fd := finding("s2", pr.path, scan.GroupMalware)
	fd.PIDs = []int{pr.cmd.Process.Pid}
	defer SetWaitsForTest(400*time.Millisecond, 3*time.Second, 20*time.Millisecond)()
	var sent []unix.Signal
	var at []time.Time
	defer SetSignalForTest(func(pid int, s unix.Signal) error {
		sent, at = append(sent, s), append(at, time.Now())
		return unix.Kill(pid, s)
	})()
	r := e.run(e.plan(Options{}, fd), true)[0]
	if r.State != StateDone || !pr.ended() {
		t.Fatalf("%+v", r)
	}
	if len(sent) != 2 || sent[0] != unix.SIGTERM || sent[1] != unix.SIGKILL {
		t.Fatalf("sent = %v", sent)
	}
	if at[1].Sub(at[0]) < 400*time.Millisecond {
		t.Fatalf("SIGKILL came after %v", at[1].Sub(at[0]))
	}
}

func TestStopRefusesAChangedStartTime(t *testing.T) {
	e := newEnv(t)
	pr := e.spawn("Downloads/evil", "sleep")
	fd := finding("s3", pr.path, scan.GroupMalware)
	fd.PIDs = []int{pr.cmd.Process.Pid}
	p := e.plan(Options{}, fd)
	var sent int
	defer SetSignalForTest(func(pid int, s unix.Signal) error { sent++; return nil })()
	defer SetLookupForTest(func(pid int, wantPath bool) (ProcInfo, error) {
		info, err := realLookup(pid, wantPath)
		info.Start += int64(time.Second)
		return info, err
	})()
	r := e.run(p, true)[0]
	if r.State != StateFailed || r.Reason != ReasonChanged || sent != 0 {
		t.Fatalf("%+v sent=%d", r, sent)
	}
	if !exists(pr.path) || !pr.alive() {
		t.Fatal("the file or the program was touched")
	}
}

func TestStopRefusesAnAppleSignedProgram(t *testing.T) {
	e := newEnv(t)
	pr := e.spawn("Downloads/evil", "sleep")
	fd := finding("s4", pr.path, scan.GroupMalware)
	fd.PIDs = []int{pr.cmd.Process.Pid}
	apple := func(string) (codesigFacts, error) { return appleFacts(), nil }
	// At the plan.
	restore := SetSignerForTest(apple)
	p := e.plan(Options{}, fd)
	if p.Items[0].Refused != ReasonApple {
		t.Fatalf("%+v", p.Items[0])
	}
	restore()
	// At the run: the plan said no Apple and the signature is Apple now.
	p = e.plan(Options{}, fd)
	var sent int
	defer SetSignalForTest(func(int, unix.Signal) error { sent++; return nil })()
	defer SetSignerForTest(apple)()
	r := e.run(p, true)[0]
	if r.Reason != ReasonApple || sent != 0 || !exists(pr.path) {
		t.Fatalf("%+v sent=%d", r, sent)
	}
	// A program on the sealed volume is never stopped either.
	if r, _ := procRefusal(ProcInfo{UID: personUID()}, Proc{Path: "/System/Library/CoreServices/Finder.app/Contents/MacOS/Finder"}, "/System/x", "/System/x"); r != ReasonApple {
		t.Errorf("sealed: %q", r)
	}
}

func TestAStopThatFailsLeavesTheFile(t *testing.T) {
	e := newEnv(t)
	pr := e.spawn("Downloads/evil", "sleep")
	fd := finding("s5", pr.path, scan.GroupMalware)
	fd.PIDs = []int{pr.cmd.Process.Pid}
	p := e.plan(Options{}, fd)
	defer SetWaitsForTest(60*time.Millisecond, 60*time.Millisecond, 10*time.Millisecond)()
	var sent []unix.Signal
	defer SetSignalForTest(func(pid int, s unix.Signal) error { sent = append(sent, s); return nil })()
	r := e.run(p, true)[0]
	if r.State != StateFailed || r.Reason != ReasonStopFailed {
		t.Fatalf("%+v", r)
	}
	if !exists(pr.path) || len(e.entries()) != 0 || len(sent) != 2 {
		t.Fatalf("file or entries touched, sent=%v", sent)
	}
	for _, l := range e.logged() {
		if l.State == records.Deleted {
			t.Fatal("deleted")
		}
	}
}

func TestOtherUsersProgramIsNeedsHelper(t *testing.T) {
	e := newEnv(t)
	f := e.write("Downloads/evil", 0o755, "p")
	fd := finding("u1", f, scan.GroupMalware)
	fd.PIDs = []int{424242}
	defer SetLookupForTest(func(pid int, _ bool) (ProcInfo, error) {
		return ProcInfo{Exists: true, UID: personUID() + 1, Start: 1, Path: f}, nil
	})()
	if it := e.plan(Options{}, fd).Items[0]; it.Refused != ReasonNeedsHelper {
		t.Fatalf("%+v", it)
	}
}

func TestLaunchAgentIsSwitchedOffAndItsPlistJoinsTheEntry(t *testing.T) {
	e := newEnv(t)
	f := e.write("Downloads/evil", 0o755, "payload")
	pl := e.write("Library/LaunchAgents/com.evil.plist", 0o644, "<plist/>")
	fd := finding("g1", f, scan.GroupMalware)
	fd.StartedBy = "Launch agent com.evil (" + pl + ")"
	var off []string
	defer SetTurnOffForTest(func(_ context.Context, _ Logger, plist string, dry bool) (bool, string) {
		off = append(off, plist)
		if !exists(f) {
			t.Error("the file moved before the agent was switched off")
		}
		return true, ""
	})()
	p := e.plan(Options{}, fd)
	if p.Items[0].Agent != pl || p.Items[0].Note != "" {
		t.Fatalf("%+v", p.Items[0])
	}
	if r := e.run(p, true)[0]; r.State != StateDone {
		t.Fatalf("%+v", r)
	}
	if len(off) != 1 || off[0] != pl {
		t.Fatalf("off = %v", off)
	}
	id := e.entries()[0].ID
	for _, slot := range []string{slotItem, slotAgent} {
		if !exists(filepath.Join(quarantineRootOf(e.home), id, slot)) {
			t.Errorf("no %s in the entry", slot)
		}
	}
	if exists(pl) || exists(f) {
		t.Fatal("not both moved")
	}
	if res, _ := Restore(e.home, id, true); !res.Done || !exists(pl) || !exists(f) {
		t.Fatalf("%+v", res)
	}
}

func TestAnAgentThatCannotBeSwitchedOffLeavesTheFile(t *testing.T) {
	e := newEnv(t)
	f := e.write("Downloads/evil", 0o755, "payload")
	pl := e.write("Library/LaunchAgents/com.evil.plist", 0o644, "<plist/>")
	fd := finding("g2", f, scan.GroupMalware)
	fd.StartedBy = "Launch agent com.evil (" + pl + "); Login item Evil"
	defer SetTurnOffForTest(func(context.Context, Logger, string, bool) (bool, string) { return false, "launchd said no." })()
	p := e.plan(Options{}, fd)
	if p.Items[0].Note != settingsLine {
		t.Fatalf("note = %q", p.Items[0].Note)
	}
	r := e.run(p, true)[0]
	if r.State != StateFailed || r.Reason != ReasonTurnOffFailed || !exists(f) || !exists(pl) || len(e.entries()) != 0 {
		t.Fatalf("%+v", r)
	}
}

func TestDeletePermanentlyNeedsTheTypedCount(t *testing.T) {
	e := newEnv(t)
	f := e.write("Downloads/evil", 0o755, "payload")
	p := e.plan(Options{Delete: true}, finding("d1", f, scan.GroupMalware))
	if p.Items[0].Choice != Delete {
		t.Fatal("not a delete")
	}
	if _, err := Execute(context.Background(), p, RunOptions{Apply: true, Log: e.log}); err != ErrNoCount {
		t.Fatalf("no count: %v", err)
	}
	two := 2
	if _, err := Execute(context.Background(), p, RunOptions{Apply: true, Log: e.log, ConfirmedCount: &two}); err != ErrBadCount {
		t.Fatalf("bad count: %v", err)
	}
	one := 1
	func() {
		defer SetRootForTest(true)()
		if _, err := Execute(context.Background(), p, RunOptions{Apply: true, Log: e.log, ConfirmedCount: &one}); err != ErrAsRoot {
			t.Fatalf("root: %v", err)
		}
		// The dry run says the same, not "would delete".
		dry, err := Execute(context.Background(), p, RunOptions{Log: e.log})
		if err != nil || dry[0].State != StateRefused || dry[0].Reason != ReasonRoot {
			t.Fatalf("dry run as root: %+v %v", dry, err)
		}
	}()
	if !exists(f) {
		t.Fatal("deleted without the count")
	}
	rs, err := Execute(context.Background(), p, RunOptions{Apply: true, Log: e.log, ConfirmedCount: &one})
	if err != nil || rs[0].State != StateDone {
		t.Fatalf("%+v %v", rs, err)
	}
	if exists(f) || len(e.entries()) != 0 {
		t.Fatal("not deleted, or quarantined")
	}
	var asked, deleted int
	for _, l := range e.logged() {
		switch l.State {
		case records.Asked:
			asked++
		case records.Deleted:
			deleted++
		}
	}
	if asked != 1 || deleted != 1 {
		t.Errorf("log asked=%d deleted=%d", asked, deleted)
	}
}

func TestDeleteRechecksTheIdentity(t *testing.T) {
	e := newEnv(t)
	d := filepath.Join(e.home, "Downloads", "Bad.app")
	e.write("Downloads/Bad.app/Contents/Info.plist", 0o644, "<plist/>")
	e.write("Downloads/Bad.app/Contents/MacOS/bad", 0o755, "payload")
	p := e.plan(Options{Delete: true}, finding("d2", filepath.Join(d, "Contents/MacOS/bad"), scan.GroupMalware))
	os.RemoveAll(d)
	e.write("Downloads/Bad.app/Contents/Info.plist", 0o644, "<plist/>")
	e.write("Downloads/Bad.app/Contents/MacOS/bad", 0o755, "payload")
	one := 1
	rs, err := Execute(context.Background(), p, RunOptions{Apply: true, Log: e.log, ConfirmedCount: &one})
	if err != nil || rs[0].Reason != ReasonChanged || !exists(d) {
		t.Fatalf("%+v %v", rs, err)
	}
	// The folder itself goes with its content when the identity holds.
	p = e.plan(Options{Delete: true}, finding("d3", filepath.Join(d, "Contents/MacOS/bad"), scan.GroupMalware))
	if rs, err = Execute(context.Background(), p, RunOptions{Apply: true, Log: e.log, ConfirmedCount: &one}); err != nil || rs[0].State != StateDone || exists(d) {
		t.Fatalf("%+v %v", rs, err)
	}
}

func TestAFailedQuarantineIsNeverFollowedByADelete(t *testing.T) {
	e := newEnv(t)
	f := e.write("Downloads/evil", 0o755, "payload")
	// A quarantine folder of another user: refused.
	q := quarantineRootOf(e.home)
	if err := os.MkdirAll(q, 0o700); err != nil {
		t.Fatal(err)
	}
	p := e.plan(Options{}, finding("m1", f, scan.GroupMalware))
	defer SetUIDForTest(personUID() + 1)()
	// The person is "someone else" now, so the folder is foreign.
	r := e.run(p, true)[0]
	if r.State == StateDone || !exists(f) {
		t.Fatalf("%+v", r)
	}
	for _, l := range e.logged() {
		if l.State == records.Deleted || l.State == records.Asked {
			t.Fatalf("a delete was tried: %+v", l)
		}
	}
}

func TestDryRunChangesNothing(t *testing.T) {
	e := newEnv(t)
	f := e.write("Downloads/evil", 0o755, "payload")
	pl := e.write("Library/LaunchAgents/com.evil.plist", 0o644, "<plist/>")
	fd := finding("r1", f, scan.GroupMalware)
	fd.StartedBy = "Launch agent com.evil (" + pl + ")"
	called := false
	defer SetTurnOffForTest(func(context.Context, Logger, string, bool) (bool, string) { called = true; return true, "" })()
	p := e.plan(Options{}, fd)
	r := e.run(p, false)[0]
	if r.State != StateDryRun || called {
		t.Fatalf("%+v called=%v", r, called)
	}
	if !exists(f) || mode(t, f) != 0o755 || exists(quarantineRootOf(e.home)) || len(e.logged()) != 0 {
		t.Fatal("a dry run changed something")
	}
	// A dry run does not use the plan up, and a dry run of a delete needs no count.
	pd := e.plan(Options{Delete: true}, fd)
	if _, err := Execute(context.Background(), pd, RunOptions{}); err != nil {
		t.Fatal(err)
	}
	if r := e.run(p, true)[0]; r.State != StateDone {
		t.Fatalf("%+v", r)
	}
}

func TestRefusalsOfTheTarget(t *testing.T) {
	e := newEnv(t)
	out := filepath.Join(filepath.Dir(e.home), "outside-file")
	os.WriteFile(out, []byte("x"), 0o644)
	t.Cleanup(func() { os.Remove(out) })
	q := quarantineRootOf(e.home)
	os.MkdirAll(q, 0o700)
	inQ := filepath.Join(q, "f")
	os.WriteFile(inQ, []byte("x"), 0o644)
	f := e.write("Downloads/evil", 0o755, "x")
	gone := filepath.Join(e.home, "Downloads", "gone")
	cases := []struct {
		name string
		path string
		want Reason
	}{
		{"outside the home", out, ReasonNeedsHelper},
		{"sealed volume", "/System/Library/CoreServices/Finder.app/Contents/MacOS/Finder", ReasonProtected},
		{"in the quarantine", inQ, ReasonProtected},
		{"gone", gone, ReasonChanged},
		{"not clean", e.home + "/Downloads/../Downloads/evil", ReasonProtected},
	}
	for _, c := range cases {
		p := e.plan(Options{}, finding("z", c.path, scan.GroupMalware))
		if p.Items[0].Refused != c.want {
			t.Errorf("%s: %+v", c.name, p.Items[0])
		}
	}
	defer SetUIDForTest(personUID() + 1)()
	if it := e.plan(Options{}, finding("z", f, scan.GroupMalware)).Items[0]; it.Refused != ReasonNeedsHelper {
		t.Errorf("foreign owner: %+v", it)
	}
}

func TestPicksAndKeepsChooseTheFindings(t *testing.T) {
	e := newEnv(t)
	a := e.write("Downloads/a", 0o755, "a")
	b := e.write("Downloads/b", 0o755, "b")
	c := e.write("Downloads/c", 0o755, "c")
	fs := []scan.Finding{finding("m", a, scan.GroupMalware), finding("s", b, scan.GroupSuspicious), finding("k", c, scan.GroupAdware)}
	p := e.plan(Options{}, fs...)
	if len(p.Items) != 2 || p.Items[0].FindingID != "m" || p.Items[1].FindingID != "k" {
		t.Fatalf("default: %+v", p.Items)
	}
	p = e.plan(Options{Picks: []string{"s"}, Keeps: []string{"k"}}, fs...)
	if len(p.Items) != 3 || p.Items[2].Choice != Keep || p.Items[1].Choice != Quarantine {
		t.Fatalf("%+v", p.Items)
	}
	if _, err := BuildPlan(scan.Result{Findings: fs}, Options{Home: e.home, Picks: []string{"nope"}}); err == nil {
		t.Error("an unknown id was accepted")
	}
	if _, err := BuildPlan(scan.Result{Findings: fs}, Options{Home: e.home, Picks: []string{"s"}, Keeps: []string{"s"}}); err == nil {
		t.Error("pick and keep of one id was accepted")
	}
}

func TestModesPartialPastTheWalkLimit(t *testing.T) {
	e := newEnv(t)
	e.write("Downloads/Big.app/Contents/Info.plist", 0o644, "<plist/>")
	for i := 0; i < 5; i++ {
		e.write("Downloads/Big.app/Contents/f"+string(rune('a'+i)), 0o755, "x")
	}
	old := modeWalkLimit
	modeWalkLimit = 2
	defer func() { modeWalkLimit = old }()
	r := e.run(e.plan(Options{}, finding("p1", filepath.Join(e.home, "Downloads/Big.app/Contents/fa"), scan.GroupMalware)), true)[0]
	if r.State != StateDone || r.Reason != ReasonModesPart {
		t.Fatalf("%+v", r)
	}
}

func TestStopOfAnOwnedProcessThatIsAlreadyGoneIsFine(t *testing.T) {
	e := newEnv(t)
	f := e.write("Downloads/evil", 0o755, "p")
	fd := finding("w1", f, scan.GroupMalware)
	fd.PIDs = []int{999999}
	if it := e.plan(Options{}, fd).Items[0]; it.Refused != "" || len(it.Procs) != 0 {
		t.Fatalf("%+v", it)
	}
}
