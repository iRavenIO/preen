//go:build !preentest

package memory

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

var banned = map[string]bool{
	"os.Getenv": true, "os.LookupEnv": true, "os.Environ": true, "os.ExpandEnv": true,
	"os.Expand": true, "os.UserHomeDir": true, "os.Args": true,
	"syscall.Getenv": true, "syscall.Environ": true,
	"golang.org/x/sys/unix.Getenv": true, "golang.org/x/sys/unix.Environ": true,
}

// quitWords are the names and strings, compared without regard to case, that
// a release file must not hold: they would be another way to end a program
// than the one request of the seam (a signal, a kill, a process handle, a
// script, a libproc termination, a spawn).
var quitWords = []string{
	"kill", "killpg(", "signal", "sigkill", "sigterm", "sigint", "sys_kill", "proc_terminate",
	"nsapplescript", "aesend", "osascript", "posix_spawn", "system(",
}

// quitExactWords are compared as they are written.
var quitExactWords = []string{"Syscall", "StartProcess", "ForkExec"}

// seamFile is the one release file that may ask an app to quit.
const seamFile = "seams_release.go"

// quitProblem names what is wrong with one name or string of a release file,
// or returns "". terminate and forceTerminate belong to the seam file alone.
func quitProblem(name, text string) string {
	lower := strings.ToLower(text)
	for _, w := range quitWords {
		if strings.Contains(lower, w) {
			return fmt.Sprintf("%q holds %q", text, w)
		}
	}
	for _, w := range quitExactWords {
		if strings.Contains(text, w) {
			return fmt.Sprintf("%q holds %q", text, w)
		}
	}
	if name != seamFile && strings.Contains(lower, "terminate") {
		return fmt.Sprintf("%q holds terminate outside %s", text, seamFile)
	}
	return ""
}

// problems lists what a source file of the package must not do: import flag,
// read the environment or the command line, mention the environment in a cgo
// preamble, or declare a name ending in ForTest unless the file is built only
// with the preentest tag. A file that is not built only for tests must also
// hold no other way of ending a program than the one request of the seam
// file.
func problems(name string, src []byte) []string {
	var out []string
	tagged := strings.HasPrefix(string(src), "//go:build preentest\n")
	f, err := parser.ParseFile(token.NewFileSet(), name, src, parser.ParseComments)
	if err != nil {
		return []string{err.Error()}
	}
	imports := map[string]string{}
	for _, imp := range f.Imports {
		p, _ := strconv.Unquote(imp.Path.Value)
		if p == "flag" {
			out = append(out, "imports flag")
		}
		if p == "os/exec" && !tagged {
			out = append(out, "imports os/exec")
		}
		local := p[strings.LastIndex(p, "/")+1:]
		if imp.Name != nil {
			local = imp.Name.Name
		}
		imports[local] = p
	}
	for _, d := range f.Decls {
		if gd, ok := d.(*ast.GenDecl); ok && gd.Tok == token.IMPORT && gd.Doc != nil {
			raw := gd.Doc.Text()
			text := strings.ToLower(raw)
			for _, w := range []string{"getenv", "environ", "nshomedirectory", "home", "cfcopyhomedirectoryurl", "getpwuid", "confstr"} {
				if strings.Contains(text, w) {
					out = append(out, fmt.Sprintf("a cgo preamble mentions %q", w))
				}
			}
			if !tagged {
				if p := quitProblem(name, raw); p != "" {
					out = append(out, "a cgo preamble: "+p)
				}
			}
		}
	}
	ast.Inspect(f, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.SelectorExpr:
			if id, ok := x.X.(*ast.Ident); ok && banned[imports[id.Name]+"."+x.Sel.Name] {
				out = append(out, "uses "+imports[id.Name]+"."+x.Sel.Name)
			}
			if id, ok := x.X.(*ast.Ident); ok && !tagged {
				full := imports[id.Name] + "." + x.Sel.Name
				if full == "os.FindProcess" || full == "os/exec.Command" {
					out = append(out, "uses "+full)
				}
			}
		case *ast.Ident:
			if !tagged {
				if p := quitProblem(name, x.Name); p != "" {
					out = append(out, "name "+p)
				}
			}
		case *ast.BasicLit:
			if !tagged && x.Kind == token.STRING {
				if p := quitProblem(name, x.Value); p != "" {
					out = append(out, "string "+p)
				}
			}
		case *ast.FuncDecl:
			if strings.HasSuffix(x.Name.Name, "ForTest") && !tagged {
				out = append(out, "declares "+x.Name.Name+" without the preentest tag")
			}
		}
		return true
	})
	return out
}

// No file of the package reads the environment or the command line, and only
// files marked preentest declare a name ending in ForTest.
func TestNoEnvironmentAndNoTestSetterInRelease(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		seen++
		for _, p := range problems(name, src) {
			t.Errorf("%s: %s", name, p)
		}
	}
	if seen < 5 {
		t.Errorf("the guard saw only %d files", seen)
	}
}

// The package holds Go files only: a C, Objective-C, header or assembly file
// would be compiled by cgo and escape the guard above.
func TestNoSourceOtherThanGo(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		switch strings.ToLower(filepath.Ext(e.Name())) {
		case ".c", ".m", ".mm", ".h", ".hpp", ".cc", ".cpp", ".s", ".swift":
			t.Errorf("%s: a source file other than Go in the package", e.Name())
		}
	}
}

// The seam file asks for a quit in two places only: terminate and
// forceTerminate on one application, and nothing else of libproc or the like.
func TestSeamAsksInTwoPlacesOnly(t *testing.T) {
	src, err := os.ReadFile(seamFile)
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(src), "[a terminate]"); n != 1 {
		t.Errorf("%d graceful requests in %s, want 1", n, seamFile)
	}
	if n := strings.Count(string(src), "[a forceTerminate]"); n != 1 {
		t.Errorf("%d forced requests in %s, want 1", n, seamFile)
	}
	low := strings.ToLower(string(src))
	// The isTerminated property is a question, not a request.
	if n := strings.Count(low, "terminate") - strings.Count(low, "terminated"); n != 2 {
		t.Errorf("%d mentions of terminate in %s, want 2", n, seamFile)
	}
}

// A test file that is built without the tag runs in a plain go test. It must
// not call anything that reads or acts on the real machine.
func TestUntaggedTestsReachNothingReal(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	real := map[string]bool{
		"Take": true, "Quit": true, "quit": true, "quitLogged": true, "requestQuit": true,
		"inspectPID": true, "appKind": true, "listProcesses": true, "readKernel": true,
		"selfIdentity": true, "bundleID": true,
	}
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasPrefix(string(src), "//go:build preentest\n") {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), name, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			if c, ok := n.(*ast.CallExpr); ok {
				if id, ok := c.Fun.(*ast.Ident); ok && real[id.Name] {
					t.Errorf("%s calls %s without the preentest tag", name, id.Name)
				}
			}
			return true
		})
	}
}

// The guard must see what it is meant to see.
func TestGuardSeesEachBannedThing(t *testing.T) {
	for name, src := range map[string]string{
		"syscall.Getenv":  `package p; import "syscall"; var _, _ = syscall.Getenv("X")`,
		"unix.Getenv":     `package p; import u "golang.org/x/sys/unix"; var _, _ = u.Getenv("X")`,
		"unix.Environ":    `package p; import "golang.org/x/sys/unix"; var _ = unix.Environ()`,
		"os.Getenv":       `package p; import "os"; var _ = os.Getenv("X")`,
		"os.Args":         `package p; import o "os"; var _ = o.Args`,
		"flag":            `package p; import "flag"; var _ = flag.Args`,
		"cgo getenv":      "package p\n/*\nstatic char *f() { return getenv(\"HOME\"); }\n*/\nimport \"C\"\n",
		"cgo environ":     "package p\n/*\nextern char **environ;\n*/\nimport \"C\"\n",
		"cgo HOME":        "package p\n/*\nstatic const char *h = \"HOME\";\n*/\nimport \"C\"\n",
		"cgo home url":    "package p\n/*\nstatic void f() { CFCopyHomeDirectoryURL(); }\n*/\nimport \"C\"\n",
		"cgo getpwuid":    "package p\n/*\nstatic void f() { getpwuid(0); }\n*/\nimport \"C\"\n",
		"cgo confstr":     "package p\n/*\nstatic void f() { confstr(0, 0, 0); }\n*/\nimport \"C\"\n",
		"setter":          `package p; func SetRootForTest() {}`,
		"syscall.Kill":    `package p; import "syscall"; var _ = syscall.Kill`,
		"unix.Kill":       `package p; import "golang.org/x/sys/unix"; var _ = unix.Kill`,
		"kill name":       `package p; func killIt() {}`,
		"Kill name":       `package p; func Kill() {}`,
		"Signal name":     `package p; import "os"; var _ os.Signal`,
		"FindProcess":     `package p; import "os"; var _, _ = os.FindProcess(1)`,
		"exec.Command":    `package p; import "os/exec"; var _ = exec.Command("x")`,
		"os/exec import":  `package p; import _ "os/exec"`,
		"NSAppleScript":   `package p; var s = "NSAppleScript"`,
		"AESend":          `package p; func f() { AESend() }`,
		"kill string":     `package p; var s = "kill -9"`,
		"terminate name":  `package p; func terminate() {}`,
		"force name":      `package p; func forceTerminate() {}`,
		"terminate text":  `package p; var s = "forceTerminate"`,
		"cgo kill":        "package p\n/*\nstatic void f() { kill(1, 9); }\n*/\nimport \"C\"\n",
		"cgo signal":      "package p\n/*\nstatic void f() { raise(SIGTERM); signal(1, 0); }\n*/\nimport \"C\"\n",
		"cgo applescript": "package p\n/*\nstatic void f() { [[NSAppleScript alloc] init]; }\n*/\nimport \"C\"\n",
		"cgo AESend":      "package p\n/*\nstatic void f() { AESendMessage(0,0,0,0); }\n*/\nimport \"C\"\n",
		"cgo terminate":   "package p\n/*\nstatic void f() { [a terminate]; }\n*/\nimport \"C\"\n",
	} {
		if len(problems("x.go", []byte(src))) == 0 {
			t.Errorf("%s is not seen", name)
		}
	}
	if p := problems("x.go", []byte("//go:build preentest\n\npackage p\nfunc SetXForTest() {}\n")); len(p) != 0 {
		t.Errorf("a tagged setter is reported: %v", p)
	}
	if p := problems("x.go", []byte("package p\nfunc F() {}\n")); len(p) != 0 {
		t.Errorf("clean source reported: %v", p)
	}
	// The seam file alone may ask an app to quit; nothing else is allowed
	// there, and a file built only for tests is not a release file.
	seam := "package p\n/*\nstatic int f() { return [a terminate] + [a forceTerminate]; }\n*/\nimport \"C\"\n"
	if p := problems(seamFile, []byte(seam)); len(p) != 0 {
		t.Errorf("the seam file is reported: %v", p)
	}
	if p := problems("x.go", []byte(seam)); len(p) == 0 {
		t.Error("terminate outside the seam file is not seen")
	}
	if p := problems(seamFile, []byte("package p\nfunc f() { syscall_Kill() }\n")); len(p) == 0 {
		t.Error("kill in the seam file is not seen")
	}
	if p := problems("x.go", []byte("//go:build preentest\n\npackage p\nfunc terminate() { _ = \"forceTerminate\" }\n")); len(p) != 0 {
		t.Errorf("a test-only file is reported: %v", p)
	}
}
