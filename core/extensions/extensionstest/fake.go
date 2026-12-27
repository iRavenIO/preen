//go:build preentest

// Package extensionstest puts a stand-in for pluginkit below the fake root of a
// test build, where package owner looks for it. No test build runs the real
// tool.
package extensionstest

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iRavenIO/preen/core/paths"
)

// Fake is the stand-in. It notes its arguments. A list of a point is the file
// of that name in Dir; -e runs the shell text of the file "change".
type Fake struct {
	t   *testing.T
	Dir string
}

// New installs the stand-in: every list is empty and a change does nothing.
func New(t *testing.T) *Fake {
	t.Helper()
	if !paths.TestRootSet() {
		dir, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(paths.SetRootForTest(dir))
	}
	root, err := paths.Expand("~")
	if err != nil {
		t.Fatal(err)
	}
	f := &Fake{t: t, Dir: t.TempDir()}
	p := filepath.Join(root, "/usr/bin/pluginkit")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\nD='" + f.Dir + "'\n{ printf '%s|' \"$@\"; echo; } >> \"$D/calls\"\n" +
		"case \"$1\" in\n-m) [ -f \"$D/hook\" ] && . \"$D/hook\"; [ -f \"$D/$5\" ] && /bin/cat \"$D/$5\"; exit 0 ;;\n" +
		"-e) [ -f \"$D/change\" ] && . \"$D/change\"; exit 0 ;;\nesac\nexit 64\n"
	if err := os.WriteFile(p, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p, 0o755); err != nil {
		t.Fatal(err)
	}
	return f
}

// Set writes one of the files of Dir: a list, "change" or "hook".
func (f *Fake) Set(name, body string) {
	f.t.Helper()
	if err := os.WriteFile(filepath.Join(f.Dir, name), []byte(body), 0o644); err != nil {
		f.t.Fatal(err)
	}
}

// Line is a line as the tool writes it.
func Line(tag, id, version, path string) string {
	return fmt.Sprintf("%-4s %s(%s)\t01234567-89AB-CDEF-0123-456789ABCDEF\t2026-01-02 03:04:05 +0000\t%s\n", tag, id, version, path)
}

// Calls is every run of the stand-in, in order: each argument followed by "|".
func (f *Fake) Calls() []string {
	f.t.Helper()
	b, _ := os.ReadFile(filepath.Join(f.Dir, "calls"))
	if len(b) == 0 {
		return nil
	}
	return strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
}
