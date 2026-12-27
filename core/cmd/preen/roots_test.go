//go:build preentest

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// transcript runs the commands in order and writes down what each one said.
func transcript(t *testing.T, home string, cmds [][]string) string {
	t.Helper()
	var b strings.Builder
	for _, args := range cmds {
		r := runCmd(t, opts{}, args...)
		fmt.Fprintf(&b, "$ preen %s\n", strings.Join(args, " "))
		fmt.Fprintf(&b, "exit %d\n", r.code)
		if r.stdout != "" {
			b.WriteString(r.stdout)
		}
		if r.err != "" {
			fmt.Fprintf(&b, "stderr: %s", r.err)
		}
		b.WriteString("\n")
	}
	return normalise(b.String(), home)
}

func TestRootsTranscript(t *testing.T) {
	home := fakeHome(t)
	for _, d := range []string{"Sites", "Sites/api", "Code", "Documents", ".ssh", "Library/Caches", "Sites/Ed.app/Contents"} {
		if err := os.MkdirAll(filepath.Join(home, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(home, "file"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(home, "Sites"), filepath.Join(home, "link")); err != nil {
		t.Fatal(err)
	}
	got := transcript(t, home, [][]string{
		{"roots", "list"},
		{"roots", "add", "~/Sites"},
		{"roots", "add", filepath.Join(home, "Sites")},
		{"roots", "add", "~/Code"},
		{"roots", "list"},
		{"roots", "list", "--json"},
		{"roots", "add", "~"},
		{"roots", "list", "--module", "other"},
		{"roots", "remove", "~/Sites"},
		{"roots", "remove", "~/Sites"},
		{"roots", "list"},
		{"roots", "add", "~/Missing"},
		{"roots", "add", "~/file"},
		{"roots", "add", "~/link"},
		{"roots", "add", "~/.ssh"},
		{"roots", "add", "~/Library/Caches"},
		{"roots", "add", "~/Sites/Ed.app/Contents"},
		{"roots", "add", "--module", "cleanup", "~/Sites"},
		{"roots", "add", "/tmp"},
		{"roots", "add", "~/Sites/../Code"},
		{"roots", "add", "relative"},
		{"roots", "add", "~/Documents"},
		{"roots", "list"},
	})
	golden(t, "roots.txt", got)
}

func TestRootsAreKeptApartFromTheIgnoreList(t *testing.T) {
	home := fakeHome(t)
	if err := os.MkdirAll(filepath.Join(home, "Sites"), 0o755); err != nil {
		t.Fatal(err)
	}
	runCmd(t, opts{}, "roots", "add", "~/Sites")
	if r := runCmd(t, opts{}, "ignore", "list", "--module", "developer"); !strings.Contains(r.stdout, "Nothing is ignored") {
		t.Errorf("a search folder shows in the ignore list: %q", r.stdout)
	}
	runCmd(t, opts{}, "ignore", "add", "--module", "developer", filepath.Join(home, "Sites", "x"))
	var j struct {
		Module string
		Paths  []string
	}
	out := runCmd(t, opts{}, "roots", "list", "--json").stdout
	if err := json.Unmarshal([]byte(out), &j); err != nil || j.Module != "developer" ||
		len(j.Paths) != 1 || j.Paths[0] != filepath.Join(home, "Sites") {
		t.Errorf("roots list --json = %+v, %v", j, err)
	}
}

func TestRootsUsage(t *testing.T) {
	fakeHome(t)
	for _, args := range [][]string{
		{"roots", "add"},
		{"roots", "add", "a", "b"},
		{"roots", "remove"},
		{"roots", "list", "extra"},
		{"roots", "bogus"},
		{"roots"},
		{"roots", "add", "relative/path"},
		{"roots", "add", "/not/in/home"},
		{"roots", "remove", "relative"},
	} {
		if r := runCmd(t, opts{}, args...); r.code != 2 {
			t.Errorf("%v: exit %d, want 2 (stderr %q)", args, r.code, r.err)
		}
	}
}

func TestRootsCommandNeverTouchesTheFolder(t *testing.T) {
	home := fakeHome(t)
	proj := filepath.Join(home, "Sites", "p")
	if err := os.MkdirAll(filepath.Join(proj, "node_modules"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(proj, "package.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	// The first run makes the records folder; the snapshot leaves out its
	// content but not the folders above it.
	runCmd(t, opts{}, "roots", "list")
	before := snapshot(t, home)
	runCmd(t, opts{}, "roots", "add", "~/Sites")
	runCmd(t, opts{}, "roots", "list")
	runCmd(t, opts{}, "roots", "remove", "~/Sites")
	if after := snapshot(t, home); !same(before, after) {
		t.Errorf("the home changed:\n%v\n%v", before, after)
	}
}
