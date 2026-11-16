//go:build preentest

package apps

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gitlab.com/koushamad/preen/core/fsx"
	"gitlab.com/koushamad/preen/core/paths"
)

// fake is a fake home and a fake system root with the five app folders made.
// Tests ask Roots() for where they are.
type fake struct {
	t    *testing.T
	home string // the fake home: the folder that holds ~/Applications
	apps string // /Applications
	util string // /Applications/Utilities
	user string // ~/Applications
	sys  string // /System/Applications
	sysU string // /System/Applications/Utilities
}

// newFake points the package at a fresh fake root, makes the app folders and
// puts every seam back to its default for the test.
func newFake(t *testing.T) *fake {
	t.Helper()
	dir := t.TempDir()
	t.Cleanup(paths.SetRootForTest(dir))
	// The fake system root is a folder of its own, beside the fake home.
	t.Cleanup(paths.SetSystemRootForTest(t.TempDir()))
	t.Cleanup(SetLaunchServicesForTest(nil))
	t.Cleanup(SetLastOpenedForTest(nil))
	t.Cleanup(SetRunningIDsForTest(nil))
	t.Cleanup(SetWritableForTest(nil))
	t.Cleanup(SetFileFlagsForTest(nil))
	t.Cleanup(SetVolumeForTest(nil))
	rs, err := Roots()
	if err != nil {
		t.Fatal(err)
	}
	f := &fake{t: t}
	for _, r := range rs {
		if err := os.MkdirAll(r.Path, 0o755); err != nil {
			t.Fatal(err)
		}
		switch r.Name {
		case RootApplications:
			f.apps = r.Path
		case RootUtilities:
			f.util = r.Path
		case RootHomeApplications:
			f.user = r.Path
		case RootSystemApps:
			f.sys = r.Path
		case RootSystemUtilities:
			f.sysU = r.Path
		}
	}
	f.home = filepath.Dir(f.user)
	return f
}

func plist(id, name, display string) string {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>`)
	for _, kv := range [][2]string{{"CFBundleIdentifier", id}, {"CFBundleName", name}, {"CFBundleDisplayName", display}} {
		if kv[1] != "" {
			fmt.Fprintf(&b, "<key>%s</key><string>%s</string>", kv[0], kv[1])
		}
	}
	b.WriteString("</dict></plist>\n")
	return b.String()
}

func write(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func mkdir(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
}

func symlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
}

// app makes a bundle at dir/rel (rel ends in .app) with Contents/Info.plist
// and returns its folder.
func (f *fake) app(dir, rel, id string) string {
	f.t.Helper()
	p := filepath.Join(dir, rel)
	name := strings.TrimSuffix(filepath.Base(rel), filepath.Ext(rel))
	write(f.t, filepath.Join(p, "Contents", "Info.plist"), plist(id, name, ""))
	return p
}

// nested makes a bundle with an id at rel below an app's folder, with the
// plist in Contents.
func (f *fake) nested(appDir, rel, id string) {
	f.t.Helper()
	write(f.t, filepath.Join(appDir, rel, "Contents", "Info.plist"), plist(id, "", ""))
}

func (f *fake) build() *Index {
	f.t.Helper()
	ix, err := Build(context.Background())
	if err != nil {
		f.t.Fatal(err)
	}
	return ix
}

func find(t *testing.T, ix *Index, path string) App {
	t.Helper()
	for _, a := range ix.Apps() {
		if a.Path == path {
			return a
		}
	}
	t.Fatalf("no app at %s; have %v", path, appPaths(ix))
	return App{}
}

func has(ix *Index, path string) bool {
	for _, a := range ix.Apps() {
		if a.Path == path {
			return true
		}
	}
	return false
}

func appPaths(ix *Index) []string {
	var out []string
	for _, a := range ix.Apps() {
		out = append(out, a.Path)
	}
	return out
}

// reasons joins the reasons the index is incomplete.
func reasons(ix *Index) string { return strings.Join(ix.Incomplete(), "\n") }

// fsxOpen opens a folder of a test as a handle.
func fsxOpen(p string) (*fsx.Dir, error) {
	r, err := filepath.EvalSymlinks(p)
	if err != nil {
		return nil, err
	}
	return fsx.OpenRoot(r)
}
