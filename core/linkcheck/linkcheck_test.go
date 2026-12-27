// Package linkcheck holds one test: the packages a root engine will use link
// no AppKit. It has no other code.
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
// flags and the preambles' headers.
var forbiddenFlags = []string{"AppKit", "SwiftUI", "Cocoa", "Carbon", "UIKit"}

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
		// The compiler flags and the headers a cgo preamble includes: an
		// include of AppKit or Cocoa links nothing by itself, but a module
		// import (-fmodules) pulls frameworks in without a linker flag.
		cflags := goList(t, goBin, tags, "{{.ImportPath}} {{.CgoCFLAGS}} {{.CgoFiles}}", rootPackages)
		if strings.Contains(cflags, "-fmodules") {
			t.Errorf("tags %q: a root package compiles with -fmodules:\n%s", tags, cflags)
		}
		for _, pkg := range depsWithCgo(t, goBin, tags) {
			for _, f := range cgoSources(t, pkg) {
				src, err := os.ReadFile(f)
				if err != nil {
					t.Fatal(err)
				}
				for _, h := range []string{"AppKit/", "Cocoa/", "Carbon/", "UIKit/", "SwiftUI/", "@import AppKit", "@import Cocoa"} {
					if strings.Contains(string(src), h) {
						t.Errorf("tags %q: %s includes %s", tags, f, h)
					}
				}
			}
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
}

// depsWithCgo lists the directories of the packages the root packages depend
// on that have cgo files.
func depsWithCgo(t *testing.T, goBin, tags string) []string {
	t.Helper()
	out := goList(t, goBin, tags, "{{if .CgoFiles}}{{.Dir}}{{end}}", rootPackages)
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

// cgoSources returns the Go files of the directory that import "C" (those whose
// preambles include headers), built or not under the tags.
func cgoSources(t *testing.T, dir string) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(dir, "*.go"))
	if err != nil {
		t.Fatal(err)
	}
	var out []string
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
		{"appkit.Install", ""},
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
			if strings.Contains(string(b), r.call) && rel != r.allowed && rel != "cmd/preen/main.go" {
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
	var tm trash.Mover = trash.Default()
	if !reflect.TypeOf(tm).Implements(reflect.TypeOf((*trash.Mover)(nil)).Elem()) {
		t.Error("trash.Default is not a trash.Mover: the check would see nothing")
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
// may link: not the protocol server, not the command line, not the Finder
// recycle bridge, not the quit call's AppKit package, and no framework of the
// window. It does link more of the person's packages than the root engine needs
// (trash, disk, perms, overview, ...) through engine, executor and plan; that
// is a known point and is not what this test is about. What it
// pins is the list of what must never be linked.
func TestHelperProgramLinksNothingOfThePersonsProgram(t *testing.T) {
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Fatal("go is not on the PATH: the check cannot run, and a check that cannot run is a failure")
	}
	never := []string{"serve", "cmd/preen", "trash/recycle", "memory/appkit"}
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
	}
	// The check can see each of them: the person's program has all four.
	person := goList(t, goBin, "", "{{.ImportPath}}", []string{"cmd/preen"})
	for _, n := range never {
		if n == "cmd/preen" {
			continue
		}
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
		t.Skip("no go program")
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
