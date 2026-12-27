//go:build preentest

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/paths"
)

// holdHome is a fake home with a session s1 that made work/run.sh and
// work/main.go, and the log on.
func holdHome(t *testing.T) (run, source string) {
	t.Helper()
	// A short name: the name of the test in a path looks like a key to the log.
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
	runCmd(t, opts{}, "agents", "log", "on")
	run, source = filepath.Join(home, "work", "run.sh"), filepath.Join(home, "work", "main.go")
	if err := os.MkdirAll(filepath.Dir(run), 0o755); err != nil {
		t.Fatal(err)
	}
	text := ""
	for p, data := range map[string]string{run: "#!/bin/sh\n", source: "package main\n"} {
		at := time.Now().Add(-100 * time.Millisecond)
		if err := os.WriteFile(p, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
		id := "w" + filepath.Base(p)
		text += alRec("assistant", at, []any{map[string]any{"type": "tool_use", "id": id, "name": "Write", "input": map[string]any{"file_path": p}}})
		text += strings.Replace(alEnd(id, false, time.Now()), `{`, `{"toolUseResult":{"type":"create"},`, 1)
	}
	alPut(t, home, alSession, text)
	return run, source
}

func kept(t *testing.T, paths ...string) {
	t.Helper()
	for _, p := range paths {
		if _, err := os.Lstat(p); err != nil {
			t.Errorf("%s: %v", p, err)
		}
	}
}

func TestAgentHoldDryRunAndTerminal(t *testing.T) {
	run, source := holdHome(t)
	r := alRun(t, opts{}, exitOK, "hold", "s1")
	for _, word := range []string{"[x] made", "[ ] made", "Dry run. Nothing was changed. --apply would move 1 files."} {
		if !strings.Contains(r.stdout, word) {
			t.Errorf("no %q in %q", word, r.stdout)
		}
	}
	r = alRun(t, opts{}, exitOK, "hold", "s1", "--all-made", "--json")
	if !strings.Contains(r.stdout, `"state":"made"`) {
		t.Error(r.stdout)
	}
	r = alRun(t, opts{stdin: "1\n"}, exitUsage, "hold", "s1", "--apply")
	if !strings.Contains(r.err, "terminal") {
		t.Error(r.err)
	}
	alRun(t, opts{terminal: true}, exitUsage, "hold", "s1", "--apply", "--yes")
	kept(t, run, source)
}

func TestAgentHoldWrongCount(t *testing.T) {
	run, source := holdHome(t)
	for _, answer := range []string{"yes\n", "2\n", "\n"} {
		r := alRun(t, opts{terminal: true, stdin: answer}, exitDeclined, "hold", "s1", "--apply")
		if !strings.Contains(r.err, "Nothing was touched.") {
			t.Error(r.err)
		}
	}
	kept(t, run, source)
}

func TestAgentHoldApply(t *testing.T) {
	run, source := holdHome(t)
	r := alRun(t, opts{terminal: true, stdin: "1\n"}, exitOK, "hold", "s1", "--apply")
	if !strings.Contains(r.stdout, "Moved 1 files, 0 not.") {
		t.Error(r.stdout, r.err)
	}
	if _, err := os.Lstat(run); !os.IsNotExist(err) {
		t.Error("the script stayed")
	}
	kept(t, source)
	q := runCmd(t, opts{}, "protect", "quarantine", "list")
	if !strings.Contains(q.stdout, "From Claude Code, session s1") {
		t.Error(q.stdout, q.err)
	}
	// The other file the agent made, only when asked for.
	alRun(t, opts{terminal: true, stdin: "1\n"}, exitOK, "hold", "s1", "--apply", "--all-made")
	if _, err := os.Lstat(source); !os.IsNotExist(err) {
		t.Error("the source file stayed")
	}
}
