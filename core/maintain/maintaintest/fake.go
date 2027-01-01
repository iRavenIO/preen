//go:build preentest

// Package maintaintest puts stand-ins for the maintenance tools below the fake
// root of a test build, where package owner looks for them. No test build runs
// the real tools.
package maintaintest

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iRavenIO/preen/core/paths"
)

// The path of lsregister. The package maintain cannot be imported: its own
// tests use this one.
const lsregister = "/System/Library/Frameworks/CoreServices.framework/Frameworks/LaunchServices.framework/Support/lsregister"

// Fake is the stand-ins. Each notes its arguments, then runs the shell text of
// the file of Dir that has its name.
type Fake struct {
	t    *testing.T
	Dir  string
	root string
}

// New installs the stand-ins: every task works, Spotlight is on and the Mac has
// the given snapshots.
func New(t *testing.T, dates ...string) *Fake {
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
	f := &Fake{t: t, Dir: t.TempDir(), root: root}
	for _, p := range []string{lsregister, "/usr/bin/dscacheutil", "/usr/bin/killall", "/usr/bin/mdutil", "/usr/bin/tmutil"} {
		f.install(p)
		f.Set(filepath.Base(p), "exit 0\n")
	}
	f.Set("mdutil", `case "$1" in
-s) /bin/cat "$D/spotlight" ;;
-E) printf '/:\n\tIndexing enabled. \n' ;;
esac
`)
	f.Set("tmutil", `case "$1" in
listlocalsnapshotdates) /bin/cat "$D/dates" ;;
deletelocalsnapshots) /usr/bin/grep -vxF -e "$2" "$D/dates" > "$D/new"; /bin/mv "$D/new" "$D/dates" ;;
*) exit 64 ;;
esac
`)
	f.Set("spotlight", "/:\n\tIndexing enabled. \n")
	f.Snapshots(dates...)
	return f
}

func (f *Fake) install(path string) {
	f.t.Helper()
	p := filepath.Join(f.root, path)
	name := filepath.Base(path)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		f.t.Fatal(err)
	}
	script := "#!/bin/sh\nD='" + f.Dir + "'\n{ printf '%s|' " + name + " \"$@\"; echo; } >> \"$D/calls\"\n. \"$D/" + name + "\"\n"
	if err := os.WriteFile(p, []byte(script), 0o755); err != nil {
		f.t.Fatal(err)
	}
	if err := os.Chmod(p, 0o755); err != nil {
		f.t.Fatal(err)
	}
}

// Set writes one of the files of Dir: the text of a tool, or an answer.
func (f *Fake) Set(name, body string) {
	f.t.Helper()
	if err := os.WriteFile(filepath.Join(f.Dir, name), []byte(body), 0o644); err != nil {
		f.t.Fatal(err)
	}
}

// Snapshots sets the local snapshots.
func (f *Fake) Snapshots(dates ...string) {
	f.t.Helper()
	s := "Snapshot dates for disk /:\n"
	for _, d := range dates {
		s += d + "\n"
	}
	f.Set("dates", s)
}

// Calls is every run of a stand-in, in order: the name of the tool and each
// argument, each followed by "|". It is nil when none ever ran.
func (f *Fake) Calls() []string {
	f.t.Helper()
	b, err := os.ReadFile(filepath.Join(f.Dir, "calls"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		f.t.Fatal(err)
	}
	return strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
}
