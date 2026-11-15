//go:build !preentest

package startup

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"gitlab.com/koushamad/preen/core/relguard"
)

// The release guard of the package. It reads the source of every file that is
// not a test and not built only for tests. This step only reads: no file is
// written, moved, removed, changed in mode or owner, and launchctl is started
// from one file with the read forms alone.

// runnerFile is the one release file that may name package owner, and so the
// one place a program is started.
const runnerFile = "launchctl_release.go"

// writeFlags and the rest of the calls that change a file are banned by
// package relguard, which every package that reads files for the root engine
// or for the startup list shares. Here are the rules of this package.
var rules = relguard.Rules{
	AllowedImports: map[string]bool{
		"context": true, "crypto/rand": true, "encoding/hex": true, "errors": true, "fmt": true, "io": true,
		"os": true, "path/filepath": true, "regexp": true, "sort": true, "strconv": true, "strings": true,
		"sync": true, "syscall": true, "time": true,
		relguard.UnixPkg:                            true,
		"gitlab.com/koushamad/preen/core/apps":      true,
		"gitlab.com/koushamad/preen/core/catalogue": true,
		"gitlab.com/koushamad/preen/core/fsx":       true,
		"gitlab.com/koushamad/preen/core/launchd":   true,
		"gitlab.com/koushamad/preen/core/owner":     true,
		"gitlab.com/koushamad/preen/core/paths":     true,
		"gitlab.com/koushamad/preen/core/progpath":  true,
	},
	OnlyImport:     map[string]string{"gitlab.com/koushamad/preen/core/owner": runnerFile},
	AllowSelectors: map[string]bool{"syscall.Stat_t": true},
}

// bannedWords are the names that a release file must not carry: a method that
// removes, deletes, renames or trashes.
var bannedWords = []string{"remove", "delete", "unlink", "rename", "trash", "rmdir", "chmod", "chown"}

// launchctlVerbs are the verbs of launchctl that change state, and the others
// that are not one of the read forms. No string of a release file is one.
var launchctlVerbs = map[string]bool{
	"enable": true, "disable": true, "bootout": true, "bootstrap": true, "load": true, "unload": true,
	"start": true, "stop": true, "kickstart": true, "kill": true, "remove": true, "submit": true, "attach": true,
	"debug": true, "config": true, "setenv": true, "unsetenv": true, "reboot": true, "asuser": true,
	"bsexec": true, "managerpid": true, "manageruid": true, "managername": true, "error": true, "limit": true,
	"stdout": true, "stderr": true, "umask": true, "bslist": true, "bstree": true, "version": true, "blame": true,
	"dumpstate": true, "dumpjpcategory": true, "plist": true, "procinfo": true, "hostinfo": true, "resolveport": true,
	"examine": true, "print-cache": true, "uncache": true, "getenv": true, "shutdown": true, "userswitch": true,
	"openshell": true, "runstats": true, "dumpstate-ext": true,
}

const ownerImport = "gitlab.com/koushamad/preen/core/owner"

func isTagged(src []byte) bool { return relguard.Tagged(src) }

// problems lists what a source file of the package must not do.
func problems(name string, src []byte) []string {
	out := relguard.Problems(name, src, rules)
	if isTagged(src) {
		return out
	}
	f, err := parser.ParseFile(token.NewFileSet(), name, src, 0)
	if err != nil {
		return append(out, err.Error())
	}
	ast.Inspect(f, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.Ident:
			low := strings.ToLower(x.Name)
			for _, w := range bannedWords {
				if strings.Contains(low, w) {
					out = append(out, "has the name "+x.Name)
				}
			}
		case *ast.BasicLit:
			if x.Kind == token.STRING {
				v, _ := strconv.Unquote(x.Value)
				if launchctlVerbs[strings.ToLower(v)] {
					out = append(out, "the string "+x.Value+" is a verb of launchctl that is not one of the read forms")
				}
			}
		}
		return true
	})
	return out
}

func sourceFiles(t *testing.T) map[string][]byte {
	t.Helper()
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	out := map[string][]byte{}
	for _, e := range entries {
		n := e.Name()
		if !strings.HasSuffix(n, ".go") || strings.HasSuffix(n, "_test.go") {
			continue
		}
		b, err := os.ReadFile(n)
		if err != nil {
			t.Fatal(err)
		}
		out[n] = b
	}
	return out
}

// No release file writes, removes, renames or changes a file, reads the
// environment or the command line, starts a program, or declares a setter for
// tests; only the runner file names owner.
func TestNothingThatChangesAnythingInRelease(t *testing.T) {
	files := sourceFiles(t)
	if len(files) < 8 {
		t.Fatalf("the guard saw only %d files", len(files))
	}
	for name, src := range files {
		for _, p := range problems(name, src) {
			t.Errorf("%s: %s", name, p)
		}
	}
}

// The package holds Go files only, with no cgo: a C, Objective-C, header or
// assembly file would escape the guard above.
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

// The one program is started in the runner file, which names owner and the one
// binary, and nowhere else. The binary's path is named once.
func TestOneProgramInOneFile(t *testing.T) {
	files := sourceFiles(t)
	runner, ok := files[runnerFile]
	if !ok {
		t.Fatalf("%s is missing", runnerFile)
	}
	if !strings.Contains(string(runner), "owner.Run(") || !strings.Contains(string(runner), "owner.Resolve(") {
		t.Error("the runner does not go through owner.Resolve and owner.Run")
	}
	if !strings.Contains(string(runner), "vetArgs(args)") {
		t.Error("the runner does not check the argument list")
	}
	n := 0
	for name, src := range files {
		if isTagged(src) {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), name, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(x ast.Node) bool {
			if b, ok := x.(*ast.BasicLit); ok && b.Kind == token.STRING {
				if v, _ := strconv.Unquote(b.Value); strings.Contains(v, "launchctl") && strings.HasPrefix(v, "/") {
					n++
					if name != runnerFile {
						t.Errorf("%s names the binary by path", name)
					}
				}
			}
			return true
		})
	}
	if n != 1 {
		t.Errorf("the path of launchctl is named %d times, want 1", n)
	}
}

// realNames are the names of this package that read or act on the real
// machine.
var realNames = map[string]bool{
	"Take": true, "takeWith": true, "gather": true, "launchctlRun": true, "readLaunchFolder": true,
	"readLoginMap": true, "bundleSources": true, "countAppleJobs": true, "programStateOf": true,
	"selfIdentity": true, "ownUID": true, "readSmallFile": true, "openBelow": true, "launchFolders": true,
	"readPlists": true, "parentOf": true, "logicalPath": true, "ask": true, "programResolve": true,
	"beforeOpen": true,
}

// realUses lists the uses of realNames in a source file: a call, a method call
// (the name of a method is an identifier too) and a function used as a value.
func realUses(name string, src []byte) []string {
	f, err := parser.ParseFile(token.NewFileSet(), name, src, 0)
	if err != nil {
		return []string{err.Error()}
	}
	var out []string
	ast.Inspect(f, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok && realNames[id.Name] {
			out = append(out, id.Name)
		}
		return true
	})
	return out
}

// A test file that is built without the tag runs in a plain go test. It must
// not use anything that reads or acts on the real machine, as a call, a method
// call or a value.
func TestUntaggedTestsReachNothingReal(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, "_test.go") || name == "release_test.go" {
			continue
		}
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if isTagged(src) {
			continue
		}
		for _, u := range realUses(name, src) {
			t.Errorf("%s uses %s without the preentest tag", name, u)
		}
	}
}

func TestTheUntaggedCheckSeesCallsMethodsAndValues(t *testing.T) {
	for name, src := range map[string]string{
		"call":         `package p; func f() { Take(nil) }`,
		"method call":  `package p; func f(a *asker) { a.ask(0, "") }`,
		"value":        `package p; var x = input{ProgramState: programStateOf}`,
		"passed":       `package p; func f() { g(launchctlRun) }`,
		"assigned":     `package p; var h = selfIdentity`,
		"struct field": `package p; type s struct{ f func() }; var v = s{f: ownUID}`,
	} {
		if len(realUses("x_test.go", []byte(src))) == 0 {
			t.Errorf("%s is not seen", name)
		}
	}
	if len(realUses("x_test.go", []byte(`package p; func f() { buildRows(input{}) }`))) != 0 {
		t.Error("a pure function is reported")
	}
}

// The guard must see what it is meant to see.
func TestGuardSeesEachBannedThing(t *testing.T) {
	for name, src := range map[string]string{
		"os.Remove":                 `package p; import "os"; func f() { os.Remove("x") }`,
		"os.RemoveAll":              `package p; import "os"; func f() { os.RemoveAll("x") }`,
		"os.Rename":                 `package p; import "os"; func f() { os.Rename("a", "b") }`,
		"os.WriteFile":              `package p; import "os"; func f() { os.WriteFile("a", nil, 0) }`,
		"os.Create":                 `package p; import "os"; func f() { os.Create("a") }`,
		"os.Mkdir":                  `package p; import "os"; func f() { os.Mkdir("a", 0) }`,
		"os.Chmod":                  `package p; import "os"; func f() { os.Chmod("a", 0) }`,
		"os.Chown":                  `package p; import "os"; func f() { os.Chown("a", 0, 0) }`,
		"os.OpenFile":               `package p; import "os"; func f() { os.OpenFile("a", 0, 0) }`,
		"os.Symlink":                `package p; import "os"; func f() { os.Symlink("a", "b") }`,
		"os.Getenv":                 `package p; import "os"; func f() { os.Getenv("a") }`,
		"os.Args":                   `package p; import o "os"; var _ = o.Args`,
		"unix.Unlinkat":             `package p; import "golang.org/x/sys/unix"; func f() { unix.Unlinkat(0, "a", 0) }`,
		"unix.Renameat":             `package p; import u "golang.org/x/sys/unix"; func f() { u.Renameat(0, "a", 0, "b") }`,
		"unix.Fchmod":               `package p; import "golang.org/x/sys/unix"; func f() { unix.Fchmod(0, 0) }`,
		"unix.Fchown":               `package p; import "golang.org/x/sys/unix"; func f() { unix.Fchown(0, 0, 0) }`,
		"unix.Write":                `package p; import "golang.org/x/sys/unix"; func f() { unix.Write(0, nil) }`,
		"unix.Kill":                 `package p; import "golang.org/x/sys/unix"; func f() { unix.Kill(1, 9) }`,
		"write flag":                `package p; import "golang.org/x/sys/unix"; var _ = unix.O_RDWR`,
		"create flag":               `package p; import "golang.org/x/sys/unix"; var _ = unix.O_CREAT`,
		"syscall.Unlink":            `package p; import "syscall"; func f() { syscall.Unlink("a") }`,
		"os/exec":                   `package p; import "os/exec"; var _ = exec.Command`,
		"flag":                      `package p; import "flag"; var _ = flag.Args`,
		"cgo":                       "package p\nimport \"C\"\n",
		"owner elsewhere":           `package p; import "gitlab.com/koushamad/preen/core/owner"; var _ = owner.Run`,
		"root":                      `package p; import "gitlab.com/koushamad/preen/core/root"; var _ = root.Options{}`,
		"trash":                     `package p; import _ "gitlab.com/koushamad/preen/core/trash"`,
		"dot import":                `package p; import . "os"`,
		"setter":                    `package p; func SetRootForTest() {}`,
		"remove method":             `package p; type d struct{}; func (d) RemoveItem() {}; func f(x d) { x.RemoveItem() }`,
		"delete name":               `package p; func deleteIt() {}`,
		"disable verb":              `package p; var v = []string{"disable", "gui/501/com.x.y"}`,
		"enable verb":               `package p; var v = "enable"`,
		"bootout verb":              `package p; var v = "bootout"`,
		"bootstrap verb":            `package p; var v = "Bootstrap"`,
		"kickstart verb":            `package p; var v = "kickstart"`,
		"load verb":                 `package p; var v = "load"`,
		"unix.Syscall":              `package p; import "golang.org/x/sys/unix"; func f() { unix.Syscall(0, 0, 0, 0) }`,
		"unix.RawSyscall":           `package p; import "golang.org/x/sys/unix"; func f() { unix.RawSyscall6(0, 0, 0, 0, 0, 0, 0) }`,
		"Clonefile":                 `package p; import "golang.org/x/sys/unix"; func f() { unix.Clonefile("a", "b", 0) }`,
		"Copyfile":                  `package p; import "golang.org/x/sys/unix"; var f = unix.Copyfile`,
		"Mount":                     `package p; import "golang.org/x/sys/unix"; var f = unix.Mount`,
		"Unmount":                   `package p; import "golang.org/x/sys/unix"; var f = unix.Unmount`,
		"Setattrlist":               `package p; import "golang.org/x/sys/unix"; var f = unix.Setattrlist`,
		"Futimes":                   `package p; import "golang.org/x/sys/unix"; var f = unix.Futimes`,
		"Utimes":                    `package p; import "golang.org/x/sys/unix"; var f = unix.UtimesNano`,
		"Write method":              `package p; func f(x interface{ Write([]byte) }) { x.Write(nil) }`,
		"WriteAt method":            `package p; func f(x interface{ WriteAt([]byte, int64) }) { x.WriteAt(nil, 0) }`,
		"unsafe":                    `package p; import "unsafe"; var _ unsafe.Pointer`,
		"an import not on the list": `package p; import "net"; var _ = net.IPv4len`,
		"open for writing":          `package p; import "golang.org/x/sys/unix"; func f() { unix.Openat(1, "a", unix.O_RDWR, 0) }`,
		"open with a number":        `package p; import "golang.org/x/sys/unix"; func f() { unix.Open("a", 0, 0) }`,
		"syscall.Kill":              `package p; import "syscall"; var _ = syscall.Kill`,
	} {
		if len(problems("x.go", []byte(src))) == 0 {
			t.Errorf("%s is not seen", name)
		}
	}
	if p := problems(runnerFile, []byte(`package p; import "gitlab.com/koushamad/preen/core/owner"; var _ = owner.Run`)); len(p) != 0 {
		t.Errorf("the runner file is reported: %v", p)
	}
	if p := problems("x.go", []byte("//go:build preentest\n\npackage p\nfunc SetXForTest() {}\n")); len(p) != 0 {
		t.Errorf("a tagged setter is reported: %v", p)
	}
	if p := problems("x.go", []byte(`package p; var v = []string{"list", "print", "print-disabled", "system"}`)); len(p) != 0 {
		t.Errorf("the read forms are reported: %v", p)
	}
}
