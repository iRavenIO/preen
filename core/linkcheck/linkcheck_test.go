// Package linkcheck holds the tests of what the programs link. It has no other
// code.
package linkcheck

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/iRavenIO/preen/core/root"
	"github.com/iRavenIO/preen/core/trash"
)

const mod = "github.com/iRavenIO/preen/core/"

// rootPackages are the packages that the root engine links: the
// catalogue, scanner, plan, executor core, records, paths, fsx, apps, startup,
// launchd, memory (figures and purge), procs, root and the engine (which the
// root engine mode will live in). core/serve and core/cmd are not in the list:
// the person's program passes the Finder recycle bridge and the quit call in.
var rootPackages = []string{
	"catalogue", "scanner", "plan", "executor", "records", "paths", "fsx",
	"apps", "startup", "launchd", "memory", "procs", "root", "engine", "pkgdir", "helper", "codesig",
}

// forbiddenFlags are frameworks that a root program must not link. They are
// looked for in the linker flags, and (with "-fmodules") in the cgo compiler
// flags and the headers of the sources.
var forbiddenFlags = []string{"AppKit", "SwiftUI", "Cocoa", "Carbon", "UIKit"}

// forbiddenHeaders are how a source names one of these frameworks.
var forbiddenHeaders = []string{"AppKit/", "Cocoa/", "Carbon/", "UIKit/", "SwiftUI/",
	"@import AppKit", "@import Cocoa", "@import Carbon", "@import UIKit", "@import SwiftUI"}

// forbidden are the packages that link AppKit.
var forbidden = []string{"trash/recycle", "memory/appkit"}

func goList(t *testing.T, goBin, tags string, format string, pkgs []string) string {
	t.Helper()
	args := []string{"list", "-deps", "-f", format}
	if tags != "" {
		args = append(args, "-tags", tags)
	}
	for _, p := range pkgs {
		args = append(args, "../"+p)
	}
	out, err := exec.Command(goBin, args...).CombinedOutput()
	if err != nil {
		t.Fatalf("go %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return string(out)
}

func TestRootPackagesLinkNoAppKit(t *testing.T) {
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Fatal("go is not on the PATH: the check cannot run, and a check that cannot run is a failure")
	}
	for _, tags := range []string{"", "preentest"} {
		out := goList(t, goBin, tags, "{{.ImportPath}}", rootPackages)
		deps := map[string]bool{}
		for _, l := range strings.Fields(out) {
			deps[l] = true
		}
		for _, p := range rootPackages {
			if !deps[mod+p] {
				t.Errorf("tags %q: %s is not in its own dependency list", tags, p)
			}
		}
		for _, f := range forbidden {
			if deps[mod+f] {
				t.Errorf("tags %q: the root packages depend on %s", tags, f)
			}
		}
		// The linker flags of every cgo package in the list: none names AppKit.
		flags := goList(t, goBin, tags, "{{.ImportPath}} {{.CgoLDFLAGS}}", rootPackages)
		for _, l := range strings.Split(flags, "\n") {
			for _, f := range forbiddenFlags {
				if strings.Contains(l, f) {
					t.Errorf("tags %q: links %s: %s", tags, f, l)
				}
			}
		}
		// The compiler flags and the headers the sources include: an
		// include of AppKit or Cocoa links nothing by itself, but a module
		// import (-fmodules) pulls frameworks in without a linker flag.
		cflags := goList(t, goBin, tags, "{{.ImportPath}} {{.CgoCFLAGS}} {{.CgoFiles}}", rootPackages)
		if strings.Contains(cflags, "-fmodules") {
			t.Errorf("tags %q: a root package compiles with -fmodules:\n%s", tags, cflags)
		}
		for _, found := range windowHeaders(t, depsWithCgo(t, goBin, tags, rootPackages)) {
			t.Errorf("tags %q: %s", tags, found)
		}
	}
}

// The check must be able to see a bad dependency: the person's engine does
// depend on the recycle bridge and on the quit call's package.
func TestTheCheckSeesTheBridges(t *testing.T) {
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Fatal("go is not on the PATH")
	}
	out := goList(t, goBin, "", "{{.ImportPath}}", []string{"cmd/preen"})
	for _, f := range forbidden {
		if !strings.Contains(out, mod+f+"\n") {
			t.Errorf("the person's program does not list %s: the check would see nothing", f)
		}
	}
	flags := goList(t, goBin, "", "{{.ImportPath}} {{.CgoLDFLAGS}}", []string{"cmd/preen"})
	if !strings.Contains(flags, "AppKit") {
		t.Error("the person's program shows no AppKit flag: the flag check would see nothing")
	}
	if len(windowHeaders(t, depsWithCgo(t, goBin, "", []string{"cmd/preen"}))) == 0 {
		t.Error("the person's program shows no header of AppKit: the header check would see nothing")
	}
	// Planted in a C file, next to a Go file that is clean.
	for name, src := range map[string]string{
		"a.c": "#include <AppKit/AppKit.h>\n", "b.c": "@import AppKit;\n", "c.m": "#import <Cocoa/Cocoa.h>\n", "d.h": "#include <AppKit/NSWorkspace.h>\n",
	} {
		dir := t.TempDir()
		for n, s := range map[string]string{"x.go": "package x\n\nimport \"C\"\n", name: src} {
			if err := os.WriteFile(filepath.Join(dir, n), []byte(s), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if got := windowHeaders(t, []string{dir}); len(got) != 1 || !strings.Contains(got[0], name) {
			t.Errorf("%s: %q is not seen: %v", name, src, got)
		}
	}
}

// windowHeaders names each source file of the directories that includes or
// imports a framework of the window.
func windowHeaders(t *testing.T, dirs []string) []string {
	t.Helper()
	var found []string
	for _, dir := range dirs {
		for _, f := range cSources(t, dir) {
			src, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			for _, h := range forbiddenHeaders {
				if strings.Contains(string(src), h) {
					found = append(found, f+" includes "+h)
				}
			}
		}
	}
	return found
}

// depsWithCgo lists the directories of the packages pkgs depend on, themselves
// included, that have cgo files. Only such a package can hold C files.
func depsWithCgo(t *testing.T, goBin, tags string, pkgs []string) []string {
	t.Helper()
	out := goList(t, goBin, tags, "{{if .CgoFiles}}{{.Dir}}{{end}}", pkgs)
	var dirs []string
	seen := map[string]bool{}
	for _, l := range strings.Split(out, "\n") {
		if l = strings.TrimSpace(l); l != "" && !seen[l] {
			seen[l] = true
			dirs = append(dirs, l)
		}
	}
	return dirs
}

// cSources returns the files of the directory that can include a header, built or
// not under the tags: every .c, .m and .h file, and the Go files that import "C".
func cSources(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	for _, ending := range []string{"*.c", "*.m", "*.h"} {
		files, err := filepath.Glob(filepath.Join(dir, ending))
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, files...)
	}
	files, err := filepath.Glob(filepath.Join(dir, "*.go"))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), "import \"C\"") {
			out = append(out, f)
		}
	}
	return out
}

// Only package memory/appkit calls SetAppKit, and only cmd/preen/main.go calls
// Install: the person's program passes the application layer in, once.
func TestAppKitIsSetOnlyWhereItIsAllowed(t *testing.T) {
	type rule struct{ call, allowed string }
	for _, r := range []rule{
		{"memory.SetAppKit(", "memory/appkit/appkit_release.go"},
		{"appkit.Install", "cmd/preen/main.go"},
		{"installAppKit(", "cmd/preen/main.go"},
	} {
		err := filepath.Walk("..", func(p string, fi os.FileInfo, err error) error {
			if err != nil || fi.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
				return err
			}
			rel := strings.TrimPrefix(filepath.ToSlash(p), "../")
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			if strings.Contains(string(b), r.call) && rel != r.allowed {
				t.Errorf("%s calls %s", rel, r.call)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	// ... and the allowed places do call them, so the scan sees something.
	for file, call := range map[string]string{
		"../memory/appkit/appkit_release.go": "memory.SetAppKit(",
		"../cmd/preen/main.go":               "appkit.Install",
	} {
		b, err := os.ReadFile(file)
		if err != nil || !strings.Contains(string(b), call) {
			t.Errorf("%s does not hold %s: %v", file, call, err)
		}
	}
}

// The root mover is never the person's Trash mover and never the Finder recycle
// bridge. As root, the system's Trash call would use root's own Trash and the
// recycler asks the Finder; neither is the way root moves an item. Four checks:
//
//   - no source file of package root or of the root branch of the executor names
//     trash.Default, the recycler, or the package trash at all;
//   - *root.Mover has neither the method set of trash.Mover nor of trash.Recycler;
//   - package root's own dependency list has neither trash/recycle nor memory/appkit,
//     with and without the test tag;
//   - the executor builds a root executor only without a Trash mover and a recycler
//     (executor's own test), so the choice is made when the executor is built.
func TestRootMoverIsNeverTheTrashAPI(t *testing.T) {
	for _, dir := range []string{"../root", "../executor"} {
		files, err := filepath.Glob(filepath.Join(dir, "*.go"))
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range files {
			base := filepath.Base(f)
			if strings.HasSuffix(f, "_test.go") || (dir == "../executor" && base != "root.go") {
				continue
			}
			b, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			src := string(b)
			for _, bad := range []string{"trash.Default", "Recycle(", "preen/core/trash\""} {
				if strings.Contains(src, bad) {
					t.Errorf("%s names %s", f, bad)
				}
			}
		}
	}
	mt := reflect.TypeOf(&root.Mover{})
	for _, iface := range []reflect.Type{reflect.TypeOf((*trash.Mover)(nil)).Elem(), reflect.TypeOf((*trash.Recycler)(nil)).Elem()} {
		if mt.Implements(iface) {
			t.Errorf("*root.Mover implements %s", iface)
		}
	}
	if _, ok := mt.MethodByName("Move"); !ok {
		t.Error("the root mover has no Move: the check would see nothing")
	}
}

func TestRootPackageHasNeitherBridge(t *testing.T) {
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Fatal("go is not on the PATH")
	}
	for _, tags := range []string{"", "preentest"} {
		out := goList(t, goBin, tags, "{{.ImportPath}}", []string{"root", "executor", "plan", "records"})
		for _, f := range forbidden {
			if strings.Contains(out, mod+f+"\n") {
				t.Errorf("tags %q: the root mover's packages depend on %s", tags, f)
			}
		}
	}
}

// The program that runs as root links none of what only the person's program
// may link: not the protocol server, not the Finder recycle bridge, not the quit call's AppKit package, and no framework of the
// window. It does link more of the person's packages than the root engine needs
// (trash, disk, perms, overview, ...) through engine, executor and plan; that
// is a known point and is not what this test is about. What it
// pins is the list of what must never be linked.
func TestHelperProgramLinksNothingOfThePersonsProgram(t *testing.T) {
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Fatal("go is not on the PATH: the check cannot run, and a check that cannot run is a failure")
	}
	never := []string{"serve", "trash/recycle", "memory/appkit"}
	for _, tags := range []string{"", "preentest"} {
		out := goList(t, goBin, tags, "{{.ImportPath}}", []string{"cmd/preen-helper"})
		deps := map[string]bool{}
		for _, l := range strings.Fields(out) {
			deps[l] = true
		}
		for _, own := range []string{"helper", "engine", "root", "cmd/preen-helper"} {
			if !deps[mod+own] {
				t.Errorf("tags %q: %s is not in the helper's dependency list: the check would see nothing", tags, own)
			}
		}
		for _, n := range never {
			if deps[mod+n] {
				t.Errorf("tags %q: preen-helper links %s", tags, n)
			}
		}
		flags := goList(t, goBin, tags, "{{.ImportPath}} {{.CgoLDFLAGS}}", []string{"cmd/preen-helper"})
		for _, l := range strings.Split(flags, "\n") {
			for _, f := range forbiddenFlags {
				if strings.Contains(l, f) {
					t.Errorf("tags %q: preen-helper links %s: %s", tags, f, l)
				}
			}
		}
		cflags := goList(t, goBin, tags, "{{.ImportPath}} {{.CgoCFLAGS}}", []string{"cmd/preen-helper"})
		if strings.Contains(cflags, "-fmodules") {
			t.Errorf("tags %q: a package of the helper compiles with -fmodules:\n%s", tags, cflags)
		}
		for _, found := range windowHeaders(t, depsWithCgo(t, goBin, tags, []string{"cmd/preen-helper"})) {
			t.Errorf("tags %q: in preen-helper, %s", tags, found)
		}
	}
	// The check can see each of them: the person's program has all three.
	person := goList(t, goBin, "", "{{.ImportPath}}", []string{"cmd/preen"})
	for _, n := range never {
		if !strings.Contains(person, mod+n+"\n") {
			t.Errorf("the person's program does not list %s: the helper check would see nothing", n)
		}
	}
}

// The person's command line forgets the helper's floor (sudo preen root
// forget-helper-floor) through the pure Go package helper/floor. It must not
// link package helper, which holds the XPC listener (cgo, the XPC library).
func TestPersonsProgramLinksNoXPCListener(t *testing.T) {
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Fatal("go is not on the PATH: the check cannot run, and a check that cannot run is a failure")
	}
	for _, tags := range []string{"", "preentest"} {
		out := goList(t, goBin, tags, "{{.ImportPath}}", []string{"cmd/preen"})
		deps := map[string]bool{}
		for _, l := range strings.Fields(out) {
			deps[l] = true
		}
		if !deps[mod+"helper/floor"] {
			t.Errorf("tags %q: cmd/preen does not list helper/floor: the check would see nothing", tags)
		}
		if deps[mod+"helper"] {
			t.Errorf("tags %q: cmd/preen links package helper, and with it the XPC listener", tags)
		}
	}
	// The helper package does hold the listener, so the check can see it.
	if cg := goList(t, goBin, "", "{{.CgoFiles}}", []string{"helper"}); !strings.Contains(cg, "xpc_darwin.go") {
		t.Errorf("package helper lists no xpc_darwin.go (%s): the check would see nothing", strings.TrimSpace(cg))
	}
	if cg := goList(t, goBin, "", "{{.CgoFiles}}", []string{"helper/floor"}); strings.Contains(cg, ".go") {
		t.Errorf("package helper/floor has cgo files: %s", strings.TrimSpace(cg))
	}
}

// A release build of the pause of agents signals through the real seam and
// holds nothing of the seam of tests; a test build is the other way round.
func TestAgentSignalSeamFollowsTheBuildTag(t *testing.T) {
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Fatal("go is not on the PATH: the check cannot run, and a check that cannot run is a failure")
	}
	for tags, want := range map[string][2]string{
		"":          {"seams_release.go", "seams_test_tag.go"},
		"preentest": {"seams_test_tag.go", "seams_release.go"},
	} {
		out, err := exec.Command(goBin, "list", "-tags", tags, "-f", "{{join .GoFiles \" \"}}", "../agentlog/control").Output()
		if err != nil {
			t.Fatal(err)
		}
		files := " " + strings.TrimSpace(string(out)) + " "
		if !strings.Contains(files, " "+want[0]+" ") || strings.Contains(files, " "+want[1]+" ") {
			t.Errorf("tags %q: %s", tags, files)
		}
	}
}
