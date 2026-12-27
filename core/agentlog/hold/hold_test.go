//go:build preentest

package hold

// Every file here is in a temporary home. No test reads the person's home or
// quarantine.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/agentlog"
	watcher "github.com/iRavenIO/preen/core/agentlog/seen"
	"github.com/iRavenIO/preen/core/agentlog/store"
	"github.com/iRavenIO/preen/core/paths"
	"github.com/iRavenIO/preen/core/protect/act"
	"github.com/iRavenIO/preen/core/records"
)

type env struct {
	t    *testing.T
	home string
	st   *store.Store
	log  *records.Store
	n    int
}

func newEnv(t *testing.T) *env {
	t.Helper()
	// Not t.TempDir: the name of the test in the path looks like a key to the
	// log, which then masks it.
	dir, err := os.MkdirTemp("", "h")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	home, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(paths.SetRootForTest(home))
	support := filepath.Join(home, "Library", "Application Support", "preen")
	st, err := store.Open(filepath.Join(support, "agentlog"), store.Options{Readers: agentlog.Readers(), Home: home})
	if err != nil {
		t.Fatal(err)
	}
	log, err := records.Open(support)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetSetting(true, store.KeepEverything); err != nil {
		t.Fatal(err)
	}
	return &env{t: t, home: home, st: st, log: log}
}

func (e *env) path(rel string) string { return filepath.Join(e.home, rel) }

func (e *env) file(rel, data string, mode os.FileMode) string {
	e.t.Helper()
	p := e.path(rel)
	err := os.MkdirAll(filepath.Dir(p), 0o755)
	if err == nil {
		err = os.WriteFile(p, []byte(data), mode)
	}
	if err == nil {
		err = os.Chmod(p, mode)
	}
	if err != nil {
		e.t.Fatal(err)
	}
	return p
}

func (e *env) touch(p string, at time.Time) {
	e.t.Helper()
	if err := os.Chtimes(p, at, at); err != nil {
		e.t.Fatal(err)
	}
}

type obj = map[string]any

// call adds one call of a session and its result to the session's file.
// created is the type that the result of a Write says.
func (e *env) call(session, tool string, input obj, start, end time.Time, cwd, created string) {
	e.t.Helper()
	e.n++
	id := fmt.Sprintf("c%d", e.n)
	line := func(typ string, at time.Time, block obj, more string) string {
		m := obj{"type": typ, "sessionId": session, "cwd": cwd, "version": "2.0.0",
			"timestamp": at.UTC().Format("2006-01-02T15:04:05.000Z"),
			"message":   obj{"role": typ, "content": []obj{block}}}
		if more == "failed" && typ == "user" {
			block["is_error"] = true
		} else if more != "" {
			m["toolUseResult"] = obj{"type": more}
		}
		b, err := json.Marshal(m)
		if err != nil {
			e.t.Fatal(err)
		}
		return string(b) + "\n"
	}
	text := line("assistant", start, obj{"type": "tool_use", "id": id, "name": tool, "input": input}, "")
	if !end.IsZero() {
		text += line("user", end, obj{"type": "tool_result", "tool_use_id": id, "content": "ok"}, created)
	}
	p := e.path(".claude/projects/-p/" + session + ".jsonl")
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		e.t.Fatal(err)
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		e.t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(text); err != nil {
		e.t.Fatal(err)
	}
}

// made writes a file and logs the Write of s1 that created it.
func (e *env) made(rel, data string, mode os.FileMode) string {
	e.t.Helper()
	start := time.Now().Add(-100 * time.Millisecond)
	p := e.file(rel, data, mode)
	e.call("s1", "Write", obj{"file_path": p}, start, time.Now(), e.home, "create")
	return p
}

// wrote logs a Write of a session to a path that says it created it.
func (e *env) wrote(session, path string) {
	e.call(session, "Write", obj{"file_path": path}, time.Now().Add(-time.Second), time.Now().Add(time.Second), e.home, "create")
}

// ran logs a command of s1 around now.
func (e *env) ran(command string) {
	e.call("s1", "Bash", obj{"command": command}, time.Now().Add(-100*time.Millisecond), time.Now().Add(100*time.Millisecond), e.home, "")
}

func (e *env) list() *Plan {
	e.t.Helper()
	if _, err := e.st.Collect(context.Background()); err != nil {
		e.t.Fatal(err)
	}
	p, err := List(context.Background(), e.st, store.SessionKey{Agent: "Claude Code", Session: "s1"}, e.home, false)
	if err != nil {
		e.t.Fatal(err)
	}
	return p
}

func (e *env) of(p *Plan, path string) File {
	e.t.Helper()
	i := slices.IndexFunc(p.Files, func(f File) bool { return f.Path == path })
	if i < 0 {
		e.t.Fatalf("%s is not listed: %+v", path, p.Files)
	}
	return p.Files[i]
}

func (e *env) is(p *Plan, path, state string, can bool, why string) {
	e.t.Helper()
	if f := e.of(p, path); f.State != state || f.Can != can || f.Why != why || !can && f.Tick {
		e.t.Errorf("%s: %+v, want %s %v %q", path, f, state, can, why)
	}
}

func (e *env) hold(p *Plan, apply bool, ids ...string) (Result, error) {
	return Hold(context.Background(), p, ids, Options{Apply: apply, Log: e.log})
}

func (e *env) entries() []act.ListEntry {
	e.t.Helper()
	es, err := act.List(e.home)
	if err != nil {
		e.t.Fatal(err)
	}
	return es
}

func stays(t *testing.T, p, data string) {
	t.Helper()
	if b, err := os.ReadFile(p); err != nil || string(b) != data {
		t.Errorf("%s: %q %v", p, b, err)
	}
}

func TestMadeFileCanBeHeldAndComesBack(t *testing.T) {
	e := newEnv(t)
	p := e.made("work/run.sh", "#!/bin/sh\necho hi\n", 0o755)
	before, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	l := e.list()
	e.is(l, p, StateMade, true, "")
	f := e.of(l, p)
	if !f.Tick || f.Kind != KindScript || f.Size != 18 || f.Made.IsZero() {
		t.Errorf("%+v", f)
	}
	dry, err := e.hold(l, false, f.ID)
	if err != nil || len(dry.Moved) != 1 || !dry.DryRun {
		t.Fatalf("%+v %v", dry, err)
	}
	stays(t, p, "#!/bin/sh\necho hi\n")
	res, err := e.hold(l, true, f.ID)
	if err != nil || len(res.Moved) != 1 || len(res.Failed) != 0 || res.LoadedMaybe {
		t.Fatalf("%+v %v", res, err)
	}
	if _, err := os.Lstat(p); !os.IsNotExist(err) {
		t.Fatal("the file stayed")
	}
	es := e.entries()
	if len(es) != 1 || es[0].Path != p || es[0].Origin == nil || *es[0].Origin != (act.Origin{Kind: "agent", Agent: "Claude Code", Session: "s1"}) {
		t.Fatalf("%+v", es)
	}
	held := filepath.Join(e.home, "Library/Application Support/Preen/Quarantine", es[0].ID, "item")
	if st, err := os.Stat(held); err != nil || st.Mode().Perm()&0o111 != 0 {
		t.Errorf("held mode: %v %v", st, err)
	}
	back, err := act.Restore(e.home, res.Moved[0].Quarantine, true)
	if err != nil || !back.Done {
		t.Fatalf("%+v %v", back, err)
	}
	stays(t, p, "#!/bin/sh\necho hi\n")
	after, err := os.Stat(p)
	if err != nil || after.Mode() != before.Mode() || !after.ModTime().Equal(before.ModTime()) {
		t.Errorf("mode %v %v, time %v %v", before.Mode(), after.Mode(), before.ModTime(), after.ModTime())
	}
}

func TestFileThatWasThereIsListedOnly(t *testing.T) {
	e := newEnv(t)
	p := e.file("work/main.go", "package main\n", 0o644)
	e.touch(p, time.Now().Add(-time.Hour))
	e.call("s1", "Edit", obj{"file_path": p}, time.Now().Add(-time.Second), time.Now(), e.home, "")
	gone := e.path("work/nothing")
	e.wrote("s1", gone)
	l := e.list()
	e.is(l, p, StateBefore, false, ReasonBefore)
	e.is(l, gone, StateGone, false, "gone")
	res, err := e.hold(l, true, e.of(l, p).ID)
	if err != nil || len(res.Moved) != 0 || len(res.Failed) != 1 || res.Failed[0].Reason != ReasonBefore {
		t.Fatalf("%+v %v", res, err)
	}
	stays(t, p, "package main\n")
}

func TestChangedAfterIsListedOnly(t *testing.T) {
	e := newEnv(t)
	p := e.made("work/a.sh", "#!/bin/sh\n", 0o755)
	e.touch(p, time.Now().Add(time.Hour))
	l := e.list()
	e.is(l, p, StateChanged, false, ReasonChanged)
}

func TestPerhapsMade(t *testing.T) {
	e := newEnv(t)
	seen := e.path("work/seen.sh")
	e.call("s1", "Read", obj{"file_path": seen}, time.Now().Add(-time.Hour), time.Now().Add(-time.Hour), e.home, "")
	old := e.file("work/old.sh", "old\n", 0o755)
	e.touch(old, time.Now().Add(-time.Hour))
	start := time.Now().Add(-100 * time.Millisecond)
	out := e.file("work/out.sh", "#!/bin/sh\n", 0o755)
	e.file("work/seen.sh", "#!/bin/sh\n", 0o755)
	cp := e.file("work/bin/tool", "#!/bin/sh\n", 0o755)
	got := e.file("work/got", "#!/bin/sh\n", 0o755)
	e.call("s1", "Bash", obj{"command": "cd work && echo x > out.sh; echo y >> seen.sh; cp ../tool bin; curl -s -o got https://example.com; echo z > old.sh"},
		start, time.Now(), e.home, "")
	l := e.list()
	for _, p := range []string{out, cp, got} {
		e.is(l, p, StatePerhaps, true, "")
		if e.of(l, p).Tick {
			t.Errorf("%s is ticked", p)
		}
	}
	e.is(l, seen, StateBefore, false, ReasonBefore)
	e.is(l, old, StateBefore, false, ReasonBefore)
}

func TestLogLiesAboutCreate(t *testing.T) {
	e := newEnv(t)
	p := e.file("work/mine.sh", "mine\n", 0o755)
	e.touch(p, time.Now().Add(-24*time.Hour))
	e.wrote("s1", p)
	l := e.list()
	e.is(l, p, StateBefore, false, ReasonBefore)
}

func TestReplacedFileIsRefusedAtTheMove(t *testing.T) {
	e := newEnv(t)
	p := e.made("work/a.sh", "#!/bin/sh\n", 0o755)
	l := e.list()
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	e.file("work/a.sh", "#!/bin/sh\n", 0o755)
	res, err := e.hold(l, true, e.of(l, p).ID)
	if err != nil || len(res.Moved) != 0 || len(res.Failed) != 1 || res.Failed[0].Reason != "changed" {
		t.Fatalf("%+v %v", res, err)
	}
	stays(t, p, "#!/bin/sh\n")
	if es := e.entries(); len(es) != 0 {
		t.Errorf("%+v", es)
	}
}

func TestLinkAndLinkedParentAreRefused(t *testing.T) {
	e := newEnv(t)
	real := e.made("real/a.sh", "#!/bin/sh\n", 0o755)
	if err := os.Symlink(real, e.path("real/link.sh")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(e.path("real"), e.path("linked")); err != nil {
		t.Fatal(err)
	}
	e.wrote("s1", e.path("real/link.sh"))
	e.wrote("s1", e.path("linked/a.sh"))
	l := e.list()
	for _, p := range []string{e.path("real/link.sh"), e.path("linked/a.sh")} {
		if f := e.of(l, p); f.Can || f.Why != "link" {
			t.Errorf("%+v", f)
		}
	}
}

func TestHardLinkIsRefused(t *testing.T) {
	e := newEnv(t)
	p := e.made("work/a.sh", "#!/bin/sh\n", 0o755)
	if err := os.Link(p, e.path("work/other")); err != nil {
		t.Fatal(err)
	}
	if f := e.of(e.list(), p); f.Can || f.Why != "hard_link" {
		t.Errorf("%+v", f)
	}
}

func TestProtectedAndSystemPlacesAreRefused(t *testing.T) {
	e := newEnv(t)
	want := map[string]string{
		e.file(".ssh/id", "k", 0o700):                                 "protected",
		e.file(".claude/hooks/x.sh", "k", 0o700):                      "protected",
		e.file("Library/Application Support/preen/x.sh", "#!", 0o700): "protected",
		"/etc/hosts":                  "outside_home",
		"/usr/local/bin/preen-none":   "system",
		"/Library/LaunchDaemons/none": "system",
	}
	for p := range want {
		e.wrote("s1", p)
	}
	e.wrote("s1", e.path("work"))
	if err := os.MkdirAll(e.path("work"), 0o755); err != nil {
		t.Fatal(err)
	}
	want[e.path("work")] = "folder"
	l := e.list()
	for p, why := range want {
		if f := e.of(l, p); f.Can || f.Why != why {
			t.Errorf("%s: %+v, want %s", p, f, why)
		}
	}
}

func TestMaskedPathIsRefused(t *testing.T) {
	e := newEnv(t)
	secret := "ghp_" + strings.Repeat("Ab1", 12)
	e.wrote("s1", e.path("work/"+secret))
	l := e.list()
	if len(l.Files) != 1 || !strings.Contains(l.Files[0].Path, "…") {
		t.Fatalf("%+v", l.Files)
	}
	// A file that has the masked name is not the one the log names.
	e.file("work/"+filepath.Base(l.Files[0].Path), "#!/bin/sh\n", 0o755)
	l = e.list()
	if f := l.Files[0]; f.Can || f.Why != ReasonMasked {
		t.Errorf("%+v", f)
	}
}

func TestRelativePathNeedsAFolder(t *testing.T) {
	e := newEnv(t)
	in := e.file("work/in.sh", "#!/bin/sh\n", 0o755)
	start := time.Now().Add(-time.Second)
	e.call("s1", "Write", obj{"file_path": "work/in.sh"}, start, time.Now(), e.home, "create")
	e.call("s1", "Write", obj{"file_path": "lost.sh"}, start, time.Now(), "", "create")
	e.call("s1", "Write", obj{"file_path": "work/../work/dots.sh"}, start, time.Now(), e.home, "create")
	l := e.list()
	e.is(l, in, StateMade, true, "")
	e.is(l, "lost.sh", StateBefore, false, ReasonNoFolder)
	e.of(l, e.path("work/dots.sh"))
}

func TestOnlyWhatCanStartIsTicked(t *testing.T) {
	e := newEnv(t)
	want := map[string]struct {
		kind string
		tick bool
	}{
		e.made("work/main.go", "package main\n", 0o644):               {KindOther, false},
		e.made("work/bin", "\xcf\xfa\xed\xfe\x00\x00", 0o644):         {KindProgram, true},
		e.made("work/s.py", "#!/usr/bin/env python3\n", 0o644):        {KindScript, true},
		e.made("work/x", "echo\n", 0o755):                             {KindScript, true},
		e.made("Library/LaunchAgents/com.x.plist", "<plist/>", 0o644): {KindStartup, true},
		e.made("work/data.plist", "<plist/>", 0o644):                  {KindOther, false},
	}
	l := e.list()
	for p, w := range want {
		if f := e.of(l, p); !f.Can || f.Kind != w.kind || f.Tick != w.tick {
			t.Errorf("%s: %+v, want %+v", p, f, w)
		}
	}
	res, err := e.hold(l, true, e.of(l, e.path("Library/LaunchAgents/com.x.plist")).ID)
	if err != nil || len(res.Moved) != 1 || !res.LoadedMaybe {
		t.Errorf("%+v %v", res, err)
	}
}

func TestTwoSessionsWroteIt(t *testing.T) {
	e := newEnv(t)
	p := e.made("work/a.sh", "#!/bin/sh\n", 0o755)
	q := e.made("work/b.sh", "#!/bin/sh\n", 0o755)
	e.wrote("s2", p)
	e.call("s2", "Bash", obj{"command": "echo x >> work/b.sh"}, time.Now().Add(-time.Second), time.Now(), e.home, "")
	l := e.list()
	e.is(l, p, StateChanged, false, ReasonOtherSession)
	e.is(l, q, StateChanged, false, ReasonOtherSession)
}

func TestPlanRunsOnceAndExpires(t *testing.T) {
	e := newEnv(t)
	p := e.made("work/a.sh", "#!/bin/sh\n", 0o755)
	q := e.made("work/b.sh", "#!/bin/sh\n", 0o755)
	l := e.list()
	if _, err := e.hold(l, true, e.of(l, p).ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.hold(l, true, e.of(l, q).ID); !errors.Is(err, act.ErrUsed) {
		t.Errorf("a second run: %v", err)
	}
	l = e.list()
	restore := act.SetNowForTest(func() time.Time { return time.Now().Add(11 * time.Minute) })
	defer restore()
	if _, err := e.hold(l, true, e.of(l, q).ID); !errors.Is(err, act.ErrExpired) {
		t.Errorf("late: %v", err)
	}
	stays(t, q, "#!/bin/sh\n")
}

func TestUnknownIDIsRefused(t *testing.T) {
	e := newEnv(t)
	p := e.made("work/a.sh", "#!/bin/sh\n", 0o755)
	l := e.list()
	for _, bad := range []string{"0000000000000000", p} {
		if _, err := e.hold(l, true, e.of(l, p).ID, bad); !errors.Is(err, act.ErrUnknownFile) {
			t.Errorf("%s: %v", bad, err)
		}
	}
	stays(t, p, "#!/bin/sh\n")
}

func TestLogOffOrClearedIsRefused(t *testing.T) {
	e := newEnv(t)
	p := e.made("work/a.sh", "#!/bin/sh\n", 0o755)
	l := e.list()
	if err := e.st.SetSetting(false, store.KeepEverything); err != nil {
		t.Fatal(err)
	}
	if _, err := e.hold(l, true, e.of(l, p).ID); !errors.Is(err, ErrOff) {
		t.Errorf("off: %v", err)
	}
	if err := e.st.SetSetting(true, store.KeepEverything); err != nil {
		t.Fatal(err)
	}
	if err := e.st.Clear(); err != nil {
		t.Fatal(err)
	}
	if _, err := e.hold(l, true, e.of(l, p).ID); !errors.Is(err, ErrCleared) {
		t.Errorf("cleared: %v", err)
	}
	stays(t, p, "#!/bin/sh\n")
}

func TestFailedMoveNeverDeletes(t *testing.T) {
	e := newEnv(t)
	p := e.made("locked/a.sh", "#!/bin/sh\n", 0o755)
	l := e.list()
	// A folder that cannot be written to refuses the rename.
	if err := os.Chmod(e.path("locked"), 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(e.path("locked"), 0o755) })
	res, err := e.hold(l, true, e.of(l, p).ID)
	if err != nil || len(res.Moved) != 0 || len(res.Failed) != 1 || res.Failed[0].Reason != "move-failed" {
		t.Fatalf("%+v %v", res, err)
	}
	stays(t, p, "#!/bin/sh\n")
	if st, err := os.Stat(p); err != nil || st.Mode().Perm() != 0o755 {
		t.Errorf("%v %v", st, err)
	}
}

func TestRestoreOverATakenNameIsRefused(t *testing.T) {
	e := newEnv(t)
	p := e.made("work/a.sh", "#!/bin/sh\n", 0o755)
	l := e.list()
	res, err := e.hold(l, true, e.of(l, p).ID)
	if err != nil || len(res.Moved) != 1 {
		t.Fatalf("%+v %v", res, err)
	}
	e.file("work/a.sh", "new\n", 0o644)
	back, err := act.Restore(e.home, res.Moved[0].Quarantine, true)
	if err != nil || back.Done {
		t.Fatalf("%+v %v", back, err)
	}
	stays(t, p, "new\n")
	if len(e.entries()) != 1 {
		t.Error("the entry went away")
	}
}

func TestCraftedRecordOfAnAgent(t *testing.T) {
	e := newEnv(t)
	p := e.made("work/a.sh", "#!/bin/sh\n", 0o755)
	l := e.list()
	res, err := e.hold(l, true, e.of(l, p).ID)
	if err != nil || len(res.Moved) != 1 {
		t.Fatalf("%+v %v", res, err)
	}
	id := res.Moved[0].Quarantine
	record := e.path("Library/Application Support/Preen/Quarantine/" + id + "/record.json")
	good, err := os.ReadFile(record)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(e.path(".ssh"), 0o700); err != nil {
		t.Fatal(err)
	}
	var dir unix.Stat_t
	if err := unix.Lstat(e.path(".ssh"), &dir); err != nil {
		t.Fatal(err)
	}
	for name, edit := range map[string]func(*act.Record){
		"a protected place": func(r *act.Record) {
			q := &r.Parts[0]
			q.Parent, q.Original = e.path(".ssh"), e.path(".ssh/a.sh")
			q.ParentID.Ino, q.ParentID.BirthSec, q.ParentID.BirthNsec = dir.Ino, dir.Btim.Sec, dir.Btim.Nsec
		},
		"another kind":   func(r *act.Record) { r.Origin.Kind = "root" },
		"a launch agent": func(r *act.Record) { r.Parts[0].Slot = "agent" },
		"no agent":       func(r *act.Record) { r.Origin.Agent = "" },
	} {
		var r act.Record
		if err := json.Unmarshal(good, &r); err != nil {
			t.Fatal(err)
		}
		edit(&r)
		b, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(record, b, 0o600); err != nil {
			t.Fatal(err)
		}
		back, err := act.Restore(e.home, id, true)
		if err != nil || back.Done {
			t.Errorf("%s: %+v %v", name, back, err)
		}
		if _, err := os.Lstat(e.path(".ssh/a.sh")); !os.IsNotExist(err) {
			t.Fatalf("%s: written", name)
		}
		if _, err := os.Lstat(p); !os.IsNotExist(err) {
			t.Fatalf("%s: put back", name)
		}
	}
}

func TestCancelInTheMiddle(t *testing.T) {
	e := newEnv(t)
	p := e.made("work/a.sh", "#!/bin/sh\n", 0o755)
	q := e.made("work/b.sh", "#!/bin/sh\n", 0o755)
	l := e.list()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	t.Cleanup(act.SetBeforeRenameForTest(func(string) { cancel() }))
	res, err := Hold(ctx, l, []string{e.of(l, p).ID, e.of(l, q).ID}, Options{Apply: true, Log: e.log})
	if err != nil || len(res.Moved) != 1 || len(res.Failed) != 1 {
		t.Fatalf("%+v %v", res, err)
	}
	stays(t, q, "#!/bin/sh\n")
	if es := e.entries(); len(es) != 1 || es[0].Path != p || es[0].Damaged != "" {
		t.Errorf("%+v", es)
	}
}

func TestHeldFileMadeByAProgram(t *testing.T) {
	e := newEnv(t)
	// The log named the path before the command wrote it, so the log alone says
	// that the file was there before. That read failed: it was not there.
	p := e.path("work/out.sh")
	old := time.Now().Add(-time.Hour)
	e.call("s1", "Read", obj{"file_path": p}, old, old, e.home, "failed")
	start := time.Now().Add(-100 * time.Millisecond)
	e.file("work/out.sh", "#!/bin/sh\n", 0o755)
	born := time.Now()
	e.call("s1", "Bash", obj{"command": "cd work && ./make.sh > out.sh"}, start, time.Now(), e.home, "")
	e.is(e.list(), p, StateBefore, false, ReasonBefore)
	agent := watcher.Program{ID: "root", PID: 100, Agent: "Claude Code", Path: "/bin/claude", SessionIDs: []string{"s1"}, Start: start}
	kid := watcher.Program{ID: "kid", Parent: "root", Root: "root", PID: 101, Path: "/bin/sh", Start: start}
	err := e.st.PutPrograms(context.Background(), watcher.Changes{New: []watcher.Program{agent, kid},
		Files: []watcher.FileSeen{{Program: "kid", Root: "root", Path: p, Op: "create", Count: 1, At: born}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	l := e.list()
	e.is(l, p, StateMade, true, "")
	if f := e.of(l, p); f.Origin != "seen" {
		t.Fatalf("%+v", f)
	}
}

// The session read the person's script, removed it and wrote another in its
// place. The monitor saw a create, but the file was there before.
func TestReplacedScriptOfThePersonIsNotTicked(t *testing.T) {
	for name, before := range map[string]string{"read": "read", "deleted": "deleted"} {
		e := newEnv(t)
		p := e.path("work/run.sh")
		old := time.Now().Add(-time.Hour)
		if before == "read" {
			e.call("s1", "Read", obj{"file_path": p}, old, old, e.home, "")
		}
		start := time.Now().Add(-100 * time.Millisecond)
		e.file("work/run.sh", "#!/bin/sh\n", 0o755)
		born := time.Now()
		e.call("s1", "Bash", obj{"command": "cd work && ./make.sh > run.sh"}, start, time.Now(), e.home, "")
		agent := watcher.Program{ID: "root", PID: 100, Agent: "Claude Code", Path: "/bin/claude", SessionIDs: []string{"s1"}, Start: start}
		kid := watcher.Program{ID: "kid", Parent: "root", Root: "root", PID: 101, Path: "/bin/sh", Start: start}
		files := []watcher.FileSeen{{Program: "kid", Root: "root", Path: p, Op: "create", Count: 1, At: born}}
		if before == "deleted" {
			files = append(files, watcher.FileSeen{Program: "kid", Root: "root", Path: p, Op: "delete", Count: 1, At: born})
		}
		if err := e.st.PutPrograms(context.Background(), watcher.Changes{New: []watcher.Program{agent, kid}, Files: files}, nil); err != nil {
			t.Fatal(err)
		}
		l := e.list()
		e.is(l, p, StatePerhaps, true, "")
		if e.of(l, p).Tick {
			t.Errorf("%s: ticked", name)
		}
	}
}

// The person removed the file the session made and put their own there. The
// session edited it later, in place.
func TestFileBornBetweenTheWritesIsNotTheSessions(t *testing.T) {
	e := newEnv(t)
	p := e.path("work/a.sh")
	long := time.Now().Add(-time.Hour)
	e.call("s1", "Write", obj{"file_path": p}, long, long, e.home, "create")
	e.file("work/a.sh", "#!/bin/sh\nmine\n", 0o755)
	later := time.Now().Add(time.Minute)
	e.call("s1", "Edit", obj{"file_path": p, "old_string": "a", "new_string": "b"}, later, later, e.home, "")
	e.is(e.list(), p, StateChanged, false, ReasonChanged)
}
