//go:build preentest

package root

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Only resetbtm can be built or started: every other verb, extra arguments, an
// empty list and a verb that only looks like it are refused before start.
func TestBTMOnlyResetbtmCanBeBuilt(t *testing.T) {
	if got := btmArgs(); len(got) != 1 || got[0] != "resetbtm" {
		t.Fatalf("btmArgs = %q", got)
	}
	if len(btmVerbs) != 1 || !btmVerbs["resetbtm"] {
		t.Fatalf("the verb table is %v", btmVerbs)
	}
	bad := [][]string{nil, {}, {"clear"}, {"resetlist"}, {"archive"}, {"dumpbtm"}, {"resetbtm", "-x"},
		{"resetbtm", "resetbtm"}, {"RESETBTM"}, {"resetbtm "}, {" resetbtm"}, {"resetbtm\x00"}, {"-resetbtm"},
		{"clear", "resetbtm"}}
	for _, args := range bad {
		if err := vetBTMArgs(args); err == nil {
			t.Errorf("vetBTMArgs(%q) passed", args)
		}
		called := false
		_, err := runBTM(context.Background(), args, func(context.Context, []string) (runOutput, error) {
			called = true
			return runOutput{}, nil
		})
		if err == nil || called || !errors.Is(err, errBTMNotStarted) {
			t.Errorf("runBTM(%q) started the program (err %v)", args, err)
		}
	}
	if err := vetBTMArgs([]string{"resetbtm"}); err != nil {
		t.Errorf("resetbtm refused: %v", err)
	}
}

// In the release file the reset vets its argument list and the sealed program
// before it starts anything.
func TestBTMStartVetsBeforeItRuns(t *testing.T) {
	src, err := os.ReadFile("launchctl_release.go")
	if err != nil {
		t.Fatal(err)
	}
	body := string(src)
	i := strings.Index(body, "func btmStart(")
	if i < 0 {
		t.Fatal("btmStart is missing")
	}
	body = body[i:]
	if j := strings.Index(body, "\n}\n"); j > 0 {
		body = body[:j]
	}
	va, vs, run := strings.Index(body, "vetBTMArgs(args)"), strings.Index(body, "vetSealedBinary(sfltoolBinary)"), strings.Index(body, "owner.Run(")
	if va < 0 || vs < 0 || run < 0 || va > run || vs > run {
		t.Error("btmStart does not vet the arguments and the program before owner.Run")
	}
	if !strings.Contains(body, "errors.Is(err, owner.ErrNotStarted)") || !strings.HasSuffix(body, "}, err") {
		t.Error("btmStart does not tell an error before the start from one after it")
	}
	if !strings.Contains(body, "[]string{}, btmTimeout, owner.LogLimit") {
		t.Error("btmStart does not run with an empty environment, its timeout and the 64 KiB cap")
	}
}

// A file that is not the sealed, restricted program of the system is refused:
// one of the person, a link to the real one, a folder.
func TestBTMBinaryMustBeSealed(t *testing.T) {
	dir := t.TempDir()
	own := filepath.Join(dir, "sfltool")
	if err := os.WriteFile(own, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(sfltoolBinary, link); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{own, link, dir, filepath.Join(dir, "missing"), "/etc/hosts"} {
		if err := vetSealedBinary(p); err == nil {
			t.Errorf("vetSealedBinary(%s) passed", p)
		}
	}
	// The real program only is stat'ed here, never run.
	if _, err := os.Lstat(sfltoolBinary); errors.Is(err, os.ErrNotExist) {
		t.Skip("no sfltool on this Mac")
	}
	if err := vetSealedBinary(sfltoolBinary); err != nil {
		t.Errorf("the system's sfltool was refused: %v", err)
	}
}
