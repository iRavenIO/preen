//go:build preentest

package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/protect/act"
	"github.com/iRavenIO/preen/core/protect/ignore"
	"github.com/iRavenIO/preen/core/protect/scan"
)

// hostile is a file name that would clear the screen and show a second line.
const hostile = "evil\x1b[2J\nfaked line"

func assertQuiet(t *testing.T, r result) {
	t.Helper()
	all := r.stdout + r.err
	if strings.Contains(all, "\x1b") || strings.Contains(all, "\nfaked line") {
		t.Fatalf("a name reached the terminal as it is:\n%q", all)
	}
}

func TestANameFromTheDiskCannotMoveTheTerminal(t *testing.T) {
	home := fakeHome(t)
	for _, dir := range []string{"Library/Caches/" + hostile, "Downloads"} {
		if err := os.MkdirAll(filepath.Join(home, dir), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{"Library/Caches/" + hostile + "/data", "Downloads/" + hostile + ".dmg"} {
		if err := os.WriteFile(filepath.Join(home, f), make([]byte, 4096), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{
		{"scan"}, {"clean"}, {"ignore", "add", "cleanup", filepath.Join(home, "Library/Caches", hostile)},
		{"ignore", "list"}, {"clean", "--apply"}, {"log"},
	} {
		assertQuiet(t, runCmd(t, opts{}, args...))
	}
}

func TestProtectCleanHandsTheCommandsContextToTheScan(t *testing.T) {
	_, file, _ := protectFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	found := protectScan
	protectScan = func(c context.Context, o scan.Options) (scan.Result, error) {
		if c.Err() == nil {
			t.Error("the scan cannot be stopped")
		}
		return found(c, o)
	}
	defer func() { protectScan = found }()
	var out, errb strings.Builder
	a := newApp(strings.NewReader(""), &out, &errb)
	a.ctx = ctx
	a.isRoot = func() bool { return false }
	if code := a.execute([]string{"protect", "clean", "--apply"}); code != exitError || !strings.Contains(errb.String(), "stopped") || !exists(file) {
		t.Fatalf("code %d err %q", code, errb.String())
	}
}

func TestStartupChangeIsNotRunAsRoot(t *testing.T) {
	fakeHome(t)
	for _, verb := range []string{"disable", "enable", "remove"} {
		r := runCmd(t, opts{root: true}, "startup", verb, "org.example.agent", "--apply")
		if r.code != exitUsage || !strings.Contains(r.err, "not as root") {
			t.Errorf("%s: code %d err %q", verb, r.code, r.err)
		}
	}
}

// The error of the system holds the path as it is: it must stay on one line.
func TestANameInAnErrorStartsNoLine(t *testing.T) {
	home := fakeHome(t)
	r := runCmd(t, opts{}, "sizes", filepath.Join(home, "gone\nfaked line"))
	if r.code == exitOK {
		t.Fatalf("no error: %q", r.stdout)
	}
	assertQuiet(t, r)
}

func TestDeletedDataIsNeverCalledUnmoved(t *testing.T) {
	for outcome, c := range map[string]struct {
		apply         bool
		trash, delete int
		want          string
	}{
		"deleted":        {true, 0, 2, "; its data was deleted permanently"},
		"would delete":   {false, 0, 2, "; its data would be deleted permanently"},
		"both":           {true, 1, 2, "; some of its files are in the Trash and some were deleted permanently"},
		"would do both":  {false, 1, 2, "; some of its files would go to the Trash and some would be deleted permanently"},
		"nothing at all": {false, 0, 0, "; none of its files would be moved"},
	} {
		al := jsonAppLeft{Name: "Acme", Outcome: "would-not-uninstall", InTrash: c.trash, Deleted: c.delete}
		if c.apply {
			al.Outcome = "not-uninstalled"
		}
		var out strings.Builder
		a := newApp(strings.NewReader(""), &out, &out)
		a.printStaysBehind([]jsonAppLeft{al}, nil, c.apply)
		if !strings.Contains(out.String(), c.want) {
			t.Errorf("%s: %q lacks %q", outcome, out.String(), c.want)
		}
	}
}

// The list before the typed count ticks exactly the files that move.
func TestAgentHoldTicksWhatMoves(t *testing.T) {
	run, source := holdHome(t)
	r := alRun(t, opts{}, exitOK, "hold", "s1", "--all-made")
	if strings.Count(r.stdout, "[x]") != 2 || strings.Contains(r.stdout, "[ ]") || !strings.Contains(r.stdout, "would move 2 files") {
		t.Fatalf("%q", r.stdout)
	}
	kept(t, run, source)
	r = alRun(t, opts{terminal: true, stdin: "2\n"}, exitOK, "hold", "s1", "--apply", "--all-made")
	if strings.Count(r.err, "[x]") != 2 || !strings.Contains(r.stdout, "Moved 2 files") || exists(run) || exists(source) {
		t.Fatalf("%q %q", r.stdout, r.err)
	}
}

func TestProtectCleanStopsOnAKeepListThatCannotBeRead(t *testing.T) {
	home, file, _ := protectFixture(t)
	st, err := ignore.OpenAt(home)
	if err != nil {
		t.Fatal(err)
	}
	list := st.Path()
	if !strings.HasPrefix(list, home+string(filepath.Separator)) {
		t.Fatalf("the keep list %s is not in the fake home %s", list, home)
	}
	if err := os.MkdirAll(filepath.Dir(list), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(list, []byte("not a list"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := runCmd(t, opts{}, "protect", "clean", "--apply")
	if r.code != exitError || !strings.Contains(r.err, "nothing was run") || !exists(file) {
		t.Fatalf("code %d out %q err %q", r.code, r.stdout, r.err)
	}
}

func TestAgentHoldDryRunSaysTheListIsCut(t *testing.T) {
	run, _ := holdHome(t)
	home := filepath.Dir(filepath.Dir(run))
	text := ""
	for i := range act.MaxHold + 1 {
		p := filepath.Join(home, "work", fmt.Sprintf("f%03d.sh", i))
		at := time.Now().Add(-100 * time.Millisecond)
		if err := os.WriteFile(p, []byte("#!/bin/sh\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		id := "n" + filepath.Base(p)
		text += alRec("assistant", at, []any{map[string]any{"type": "tool_use", "id": id, "name": "Write", "input": map[string]any{"file_path": p}}})
		text += strings.Replace(alEnd(id, false, time.Now()), `{`, `{"toolUseResult":{"type":"create"},`, 1)
	}
	alPut(t, home, alSession, text)
	r := alRun(t, opts{}, exitOK, "hold", "s1", "--all-made")
	if !strings.Contains(r.stdout, "files are held at once") || strings.Count(r.stdout, "[x]") != act.MaxHold {
		t.Fatalf("%d ticked: %q", strings.Count(r.stdout, "[x]"), r.stdout[max(0, len(r.stdout)-600):])
	}
}
