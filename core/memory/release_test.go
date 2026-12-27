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

// seamFile is the one release file that may ask an app to quit. It lives in
// the subpackage that holds the AppKit calls, so that package memory itself
// links no AppKit (a root engine uses memory).
const seamFile = "appkit/appkit_release.go"

// purgeFile is the one release file that may start a program, and the program
// is the constant purgeBinary alone.
const purgeFile = "purge_release.go"

// purgeEnv is the one string with a slash that purgeFile may hold besides
// import paths and the working folder "/": the fixed environment of the command.
const purgeEnv = "PATH=/usr/bin:/bin:/usr/sbin:/sbin"

// execAllowed are the names of os/exec that purgeFile may use.
var execAllowed = map[string]bool{"CommandContext": true, "ExitError": true, "ErrWaitDelay": true}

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
	isPurge := name == purgeFile && !tagged
	imports := map[string]string{}
	importLits := map[*ast.BasicLit]bool{}
	for _, imp := range f.Imports {
		p, _ := strconv.Unquote(imp.Path.Value)
		importLits[imp.Path] = true
		if p == "flag" {
			out = append(out, "imports flag")
		}
		if p == "os/exec" && !tagged && !isPurge {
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
	commands, mentions, envSets := 0, 0, 0
	// declared reports a declaration of purgeBinary: the one constant lives
	// in free.go, and nothing else may take the name (no shadowing).
	declared := func(id *ast.Ident) {
		if id != nil && id.Name == "purgeBinary" && !tagged && name != "free.go" {
			out = append(out, "declares purgeBinary outside free.go")
		}
	}
	ast.Inspect(f, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.ValueSpec:
			for _, id := range x.Names {
				declared(id)
			}
		case *ast.Field:
			for _, id := range x.Names {
				declared(id)
			}
		case *ast.FuncDecl:
			declared(x.Name)
			if strings.HasSuffix(x.Name.Name, "ForTest") && !tagged {
				out = append(out, "declares "+x.Name.Name+" without the preentest tag")
			}
		case *ast.AssignStmt:
			if x.Tok == token.DEFINE {
				for _, l := range x.Lhs {
					if id, ok := l.(*ast.Ident); ok {
						declared(id)
					}
				}
			}
			if !isPurge {
				break
			}
			// The command is only ever changed by one assignment of its
			// environment, and by nothing else.
			for i, l := range x.Lhs {
				sel, ok := l.(*ast.SelectorExpr)
				if !ok {
					continue
				}
				switch sel.Sel.Name {
				case "Path", "Args", "SysProcAttr", "ExtraFiles", "Cancel":
					out = append(out, "assigns "+sel.Sel.Name)
				case "Env":
					envSets++
					lit, ok := (ast.Expr)(nil), false
					if x.Tok == token.ASSIGN && len(x.Lhs) == 1 && len(x.Rhs) == 1 {
						lit, ok = x.Rhs[i], true
					}
					cl, isLit := lit.(*ast.CompositeLit)
					if !ok || !isLit || len(cl.Elts) != 1 {
						out = append(out, "assigns Env other than the fixed line")
						break
					}
					if b, isStr := cl.Elts[0].(*ast.BasicLit); !isStr || b.Kind != token.STRING {
						out = append(out, "assigns Env other than the fixed line")
					} else if v, _ := strconv.Unquote(b.Value); v != purgeEnv {
						out = append(out, "assigns Env other than the fixed line")
					}
				}
			}
		case *ast.CallExpr:
			// The one command: exec.CommandContext(ctx, purgeBinary), with
			// no argument after the program.
			if sel, ok := x.Fun.(*ast.SelectorExpr); ok && isPurge {
				if id, ok := sel.X.(*ast.Ident); ok && imports[id.Name] == "os/exec" && sel.Sel.Name == "CommandContext" {
					commands++
					if len(x.Args) != 2 {
						out = append(out, "a command with arguments")
					} else if a, ok := x.Args[1].(*ast.Ident); !ok || a.Name != "purgeBinary" {
						out = append(out, "a command other than purgeBinary")
					}
				}
			}
		case *ast.SelectorExpr:
			if id, ok := x.X.(*ast.Ident); ok && banned[imports[id.Name]+"."+x.Sel.Name] {
				out = append(out, "uses "+imports[id.Name]+"."+x.Sel.Name)
			}
			if id, ok := x.X.(*ast.Ident); ok && !tagged {
				full := imports[id.Name] + "." + x.Sel.Name
				if full == "os.FindProcess" {
					out = append(out, "uses "+full)
				}
				if strings.HasPrefix(full, "os/exec.") && !(isPurge && execAllowed[x.Sel.Name]) {
					out = append(out, "uses "+full)
				}
				if isPurge && full == "os/exec.CommandContext" {
					mentions++
				}
			}
		case *ast.Ident:
			if !tagged {
				if p := quitProblem(name, x.Name); p != "" {
					out = append(out, "name "+p)
				}
			}
		case *ast.BasicLit:
			if isPurge && x.Kind == token.STRING && !importLits[x] {
				if v, _ := strconv.Unquote(x.Value); strings.Contains(v, "/") && v != purgeEnv && v != "/" {
					out = append(out, fmt.Sprintf("string %q holds a path", v))
				}
			}
			if !tagged && x.Kind == token.STRING {
				if p := quitProblem(name, x.Value); p != "" {
					out = append(out, "string "+p)
				}
			}
		}
		return true
	})
	if isPurge {
		if commands != 1 || mentions != 1 {
			out = append(out, fmt.Sprintf("%d calls and %d mentions of exec.CommandContext, want 1 and 1", commands, mentions))
		}
		if envSets != 1 {
			out = append(out, fmt.Sprintf("%d assignments of Env, want 1", envSets))
		}
	}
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
	// The subpackage with the AppKit calls is held to the same rules.
	sub, err := os.ReadDir("appkit")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range sub {
		name := e.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(filepath.Join("appkit", name))
		if err != nil {
			t.Fatal(err)
		}
		// Written as the seam file's own name so that its one request is allowed.
		check := "appkit/" + name
		for _, p := range problems(check, src) {
			t.Errorf("%s: %s", check, p)
		}
	}
}

// The package holds Go files only: a C, Objective-C, header or assembly file
// would be compiled by cgo and escape the guard above.
func TestNoSourceOtherThanGo(t *testing.T) {
	for _, dir := range []string{".", "appkit"} {
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			switch strings.ToLower(filepath.Ext(e.Name())) {
			case ".c", ".m", ".mm", ".h", ".hpp", ".cc", ".cpp", ".s", ".swift":
				t.Errorf("%s: a source file other than Go in the package", filepath.Join(dir, e.Name()))
			}
		}
	}
}

// Package memory links no AppKit: a root engine uses it. The one release file
// that names AppKit is the seam file of the subpackage.
func TestMemoryPackageNamesNoAppKit(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		src, err := os.ReadFile(e.Name())
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(src), "AppKit.h") || strings.Contains(string(src), "-framework AppKit") {
			t.Errorf("%s names AppKit", e.Name())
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

// The seam opens an app in one place only: one open request, never bringing
// the app to the front, and no other way to open a file or an app. No other
// file of core holds the open request.
func TestSeamOpensInOnePlaceOnly(t *testing.T) {
	src, err := os.ReadFile(seamFile)
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(src), "openApplicationAtURL"); n != 1 {
		t.Errorf("%d open requests in %s, want 1", n, seamFile)
	}
	if n := strings.Count(string(src), "activates = NO"); n < 1 {
		t.Errorf("%s never sets activates = NO", seamFile)
	}
	for _, w := range []string{"launchApplication", "openURL", "openFile"} {
		if strings.Contains(string(src), w) {
			t.Errorf("%s holds %s", seamFile, w)
		}
	}
	seam, err := filepath.Abs(seamFile)
	if err != nil {
		t.Fatal(err)
	}
	err = filepath.WalkDir("..", func(path string, d os.DirEntry, werr error) error {
		if werr != nil || d.IsDir() {
			return werr
		}
		if abs, _ := filepath.Abs(path); abs == seam {
			return nil
		}
		if filepath.Base(path) == "release_test.go" && filepath.Dir(path) == "../memory" {
			return nil // this guard names the request
		}
		b, rerr := os.ReadFile(path)
		if rerr != nil {
			return rerr
		}
		if strings.Contains(string(b), "openApplicationAtURL") {
			t.Errorf("%s holds the open request", path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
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
		"selfIdentity": true, "bundleID": true, "appPolicy": true, "Free": true, "freeOnce": true, "writeFree": true,
		"runPurge": true, "statNoFollow": true, "vetPurge": true,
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
		// This one file clears the application layer before each call, so
		// every call it makes fails closed and reaches nothing.
		if name == "appkit_release_test.go" {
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
	// purgeFile alone may start a program, and only the one command.
	good := "package p\nimport (\n\"context\"\n\"os/exec\"\n)\nfunc f(c context.Context) {\n\tcmd := exec.CommandContext(c, purgeBinary)\n\tcmd.Env = []string{\"PATH=/usr/bin:/bin:/usr/sbin:/sbin\"}\n\tvar e *exec.ExitError\n\t_ = e\n}\n"
	if p := problems(purgeFile, []byte(good)); len(p) != 0 {
		t.Errorf("the purge file is reported: %v", p)
	}
	for name, src := range map[string]string{
		"other file":      good,
		"second string":   strings.Replace(good, "purgeBinary)", "\"/bin/ls\")", 1),
		"extra argument":  strings.Replace(good, "c, purgeBinary)", "c, purgeBinary, \"-a\")", 1),
		"other name":      strings.Replace(good, "c, purgeBinary)", "c, other)", 1),
		"plain Command":   strings.Replace(good, "CommandContext(c, purgeBinary)", "Command(purgeBinary)", 1),
		"second command":  strings.Replace(good, "\t_ = e\n", "\t_ = exec.CommandContext(c, purgeBinary)\n", 1),
		"loose path":      strings.Replace(good, "\t_ = e\n", "\t_ = \"/usr/bin/open\"\n", 1),
		"LookPath":        strings.Replace(good, "\t_ = e\n", "\t_, _ = exec.LookPath(\"x\")\n", 1),
		"kill name":       strings.Replace(good, "\t_ = e\n", "\tkillIt()\n", 1),
		"set Path":        strings.Replace(good, "\t_ = e\n", "\tcmd.Path = \"purge\"\n", 1),
		"set Args":        strings.Replace(good, "\t_ = e\n", "\tcmd.Args = append(cmd.Args, \"-x\")\n", 1),
		"set SysProcAttr": strings.Replace(good, "\t_ = e\n", "\tcmd.SysProcAttr = nil\n", 1),
		"set ExtraFiles":  strings.Replace(good, "\t_ = e\n", "\tcmd.ExtraFiles = nil\n", 1),
		"set Cancel":      strings.Replace(good, "\t_ = e\n", "\tcmd.Cancel = nil\n", 1),
		"append Env":      strings.Replace(good, "\t_ = e\n", "\tcmd.Env = append(cmd.Env, v)\n", 1),
		"Env other line":  strings.Replace(good, "[]string{\"PATH=/usr/bin:/bin:/usr/sbin:/sbin\"}", "[]string{\"A=b\"}", 1),
		"Env two lines":   strings.Replace(good, "[]string{\"PATH=/usr/bin:/bin:/usr/sbin:/sbin\"}", "[]string{\"PATH=/usr/bin:/bin:/usr/sbin:/sbin\", \"A=b\"}", 1),
		"Env set twice":   strings.Replace(good, "\t_ = e\n", "\tcmd.Env = []string{\"PATH=/usr/bin:/bin:/usr/sbin:/sbin\"}\n", 1),
		"no Env":          strings.Replace(good, "\tcmd.Env = []string{\"PATH=/usr/bin:/bin:/usr/sbin:/sbin\"}\n", "", 1),
		"func value":      strings.Replace(strings.Replace(good, "exec.CommandContext(c, purgeBinary)", "run(c, purgeBinary)", 1), "\tcmd :=", "\trun := exec.CommandContext\n\tcmd :=", 1),
		"no command":      strings.Replace(good, "\tcmd := exec.CommandContext(c, purgeBinary)\n", "\tvar cmd *exec.Cmd\n", 1),
		"shadow define":   strings.Replace(good, "\tcmd :=", "\tpurgeBinary := \"x\"\n\tcmd :=", 1),
		"shadow param":    strings.Replace(good, "func f(c context.Context)", "func f(c context.Context, purgeBinary string)", 1),
		"shadow var":      strings.Replace(good, "\tcmd :=", "\tvar purgeBinary = \"x\"\n\tcmd :=", 1),
		"find process":    strings.Replace(good, "import (", "import (\n\"os\"", 1) + "var _, _ = os.FindProcess(1)\n",
	} {
		n := purgeFile
		if name == "other file" {
			n = "x.go"
		}
		if len(problems(n, []byte(src))) == 0 {
			t.Errorf("%s is not seen", name)
		}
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

// The command's path is named once, as a constant of free.go, and appears as
// a string in no other release file.
func TestPurgePathNamedOnce(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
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
		n := 0
		ast.Inspect(f, func(x ast.Node) bool {
			if b, ok := x.(*ast.BasicLit); ok && b.Kind == token.STRING {
				if v, _ := strconv.Unquote(b.Value); strings.Contains(v, "purge") && strings.HasPrefix(v, "/") {
					n++
				}
			}
			return true
		})
		want := 0
		if name == "free.go" {
			want = 1
		}
		if n != want {
			t.Errorf("%s holds %d strings naming purge by path, want %d", name, n, want)
		}
	}
}

// The one command is started in purge_release.go and nowhere else: that file
// exists, holds exactly one call of exec.CommandContext, and no other release
// file mentions exec.Command, exec.CommandContext or exec.LookPath. The name
// purgeBinary is declared once, as the constant of free.go.
func TestOneCommandInTheReleaseFiles(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	calls, decls, purgeSeen := 0, 0, false
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasPrefix(string(src), "//go:build preentest\n") {
			continue
		}
		if name == purgeFile {
			purgeSeen = true
		}
		f, err := parser.ParseFile(token.NewFileSet(), name, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		imports := map[string]string{}
		for _, imp := range f.Imports {
			p, _ := strconv.Unquote(imp.Path.Value)
			local := p[strings.LastIndex(p, "/")+1:]
			if imp.Name != nil {
				local = imp.Name.Name
			}
			imports[local] = p
		}
		ast.Inspect(f, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.SelectorExpr:
				if id, ok := x.X.(*ast.Ident); ok && imports[id.Name] == "os/exec" &&
					(x.Sel.Name == "Command" || x.Sel.Name == "LookPath") {
					t.Errorf("%s mentions exec.%s", name, x.Sel.Name)
				}
			case *ast.CallExpr:
				if sel, ok := x.Fun.(*ast.SelectorExpr); ok {
					if id, ok := sel.X.(*ast.Ident); ok && imports[id.Name] == "os/exec" && sel.Sel.Name == "CommandContext" {
						calls++
						if name != purgeFile {
							t.Errorf("%s calls exec.CommandContext", name)
						}
					}
				}
			case *ast.ValueSpec:
				for _, id := range x.Names {
					if id.Name == "purgeBinary" {
						decls++
						if name != "free.go" {
							t.Errorf("%s declares purgeBinary", name)
						}
					}
				}
			}
			return true
		})
	}
	if !purgeSeen {
		t.Errorf("%s is missing", purgeFile)
	}
	if calls != 1 {
		t.Errorf("%d calls of exec.CommandContext in the release files, want 1", calls)
	}
	if decls != 1 {
		t.Errorf("%d declarations of purgeBinary, want 1", decls)
	}
}
