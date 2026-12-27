//go:build !preentest

package startup

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/iRavenIO/preen/core/paths"
	"github.com/iRavenIO/preen/core/relguard"
)

// The release guard of the package. It reads the source of every file that is
// not a test and not built only for tests. This step only reads: no file is
// written, moved, removed, changed in mode or owner, and launchctl is started
// from one file with the read forms alone.

// runnerFile is the one release file that may name package owner, and so the
// one place a program is started.
const runnerFile = "launchctl_release.go"

// changeFile is the one file that may name the four forms of launchctl that
// change state, and moveFile the one that may name the Trash mover and the
// words of a removal. No other file may.
const (
	changeFile = "launchctl_change.go"
	moveFile   = "remove.go"
)

// changeVerbs are the four forms the change file may name.
var changeVerbs = map[string]bool{"enable": true, "disable": true, "bootout": true, "bootstrap": true}

// moveWords are the banned words that the file which moves a plist may use.
var moveWords = map[string]bool{"remove": true, "trash": true}

// writeFlags and the rest of the calls that change a file are banned by
// package relguard, which every package that reads files for the root engine
// or for the startup list shares. Here are the rules of this package.
var rules = relguard.Rules{
	AllowedImports: map[string]bool{
		"context": true, "crypto/rand": true, "encoding/hex": true, "errors": true, "fmt": true, "io": true,
		"os": true, "path/filepath": true, "regexp": true, "sort": true, "strconv": true, "strings": true,
		"sync": true, "syscall": true, "time": true,
		relguard.UnixPkg:                           true,
		"github.com/iRavenIO/preen/core/apps":      true,
		"github.com/iRavenIO/preen/core/catalogue": true,
		"github.com/iRavenIO/preen/core/codesig":   true,
		"github.com/iRavenIO/preen/core/fsx":       true,
		"github.com/iRavenIO/preen/core/launchd":   true,
		"github.com/iRavenIO/preen/core/owner":     true,
		"github.com/iRavenIO/preen/core/paths":     true,
		"github.com/iRavenIO/preen/core/progpath":  true,
		"github.com/iRavenIO/preen/core/records":   true,
		"github.com/iRavenIO/preen/core/trash":     true,
		"github.com/iRavenIO/preen/core/wallclock": true,
	},
	OnlyImport: map[string]string{
		"github.com/iRavenIO/preen/core/owner": runnerFile,
		"github.com/iRavenIO/preen/core/trash": moveFile,
	},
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

const ownerImport = "github.com/iRavenIO/preen/core/owner"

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
			if name == changeFile && low == "domainsystem" {
				out = append(out, "names the system domain next to the forms that change state")
			}
			for _, w := range bannedWords {
				if name == moveFile && moveWords[w] {
					continue
				}
				if strings.Contains(low, w) {
					out = append(out, "has the name "+x.Name)
				}
			}
		case *ast.BasicLit:
			if x.Kind == token.STRING {
				v, _ := strconv.Unquote(x.Value)
				low := strings.ToLower(v)
				if name == changeFile && strings.Contains(low, "system") {
					out = append(out, "the string "+x.Value+" names the system domain next to the forms that change state")
				}
				switch {
				case name == changeFile && changeVerbs[low]:
				case name == moveFile && low == "remove":
				case launchctlVerbs[low]:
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
	for _, want := range []string{"return runRead(ctx, args, startLaunchctl)", "return runReadFor(ctx, uid, args, startLaunchctl)", "return runChange(ctx, args, startLaunchctl)"} {
		if !strings.Contains(string(runner), want) {
			t.Errorf("the runner does not go through the check: %q is missing", want)
		}
	}
	// The check stands before the step that starts the program, in both.
	checks, ok := files["runner.go"]
	if !ok {
		t.Fatal("runner.go is missing")
	}
	for _, c := range []struct{ vet, fn string }{{"vetArgs(args)", "runRead"}, {"vetArgsFor(args, uid)", "runReadFor"}, {"vetChangeArgs(args)", "runChange"}} {
		body := string(checks)
		i := strings.Index(body, "func "+c.fn+"(")
		if i < 0 {
			t.Fatalf("%s is missing", c.fn)
		}
		body = body[i:]
		v, st := strings.Index(body, c.vet), strings.Index(body, "start(ctx")
		if v < 0 || st < 0 || v > st {
			t.Errorf("%s does not check with %s before it starts the program", c.fn, c.vet)
		}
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
	// The system rows and the signer.
	"SystemRows": true, "SystemJobs": true, "systemRowsWith": true, "newSigner": true, "launchctlRunFor": true,
	// The actions and what they read and run.
	"Disable": true, "Enable": true, "Remove": true, "runAction": true, "freshen": true, "readRow": true,
	"readLaunchd": true, "launchctlRunChange": true, "moveToTrash": true, "beforeMoving": true, "moveOverride": true, "startLaunchctl": true, "startStub": true, "startChangeStub": true,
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
		"owner elsewhere":           `package p; import "github.com/iRavenIO/preen/core/owner"; var _ = owner.Run`,
		"root":                      `package p; import "github.com/iRavenIO/preen/core/root"; var _ = root.Options{}`,
		"trash":                     `package p; import _ "github.com/iRavenIO/preen/core/trash"`,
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
	if p := problems(runnerFile, []byte(`package p; import "github.com/iRavenIO/preen/core/owner"; var _ = owner.Run`)); len(p) != 0 {
		t.Errorf("the runner file is reported: %v", p)
	}
	if p := problems("x.go", []byte("//go:build preentest\n\npackage p\nfunc SetXForTest() {}\n")); len(p) != 0 {
		t.Errorf("a tagged setter is reported: %v", p)
	}
	if p := problems("x.go", []byte(`package p; var v = []string{"list", "print", "print-disabled", "system"}`)); len(p) != 0 {
		t.Errorf("the read forms are reported: %v", p)
	}
}

// The four forms that change state, and the words of a removal, are allowed in
// one file each and nowhere else; the system domain may not stand beside the
// forms at all; every other verb stays banned in those files too.
func TestTheExceptionsOfTheGuardAreNarrow(t *testing.T) {
	for v := range changeVerbs {
		src := []byte(`package p; var v = "` + v + `"`)
		if p := problems(changeFile, src); len(p) != 0 {
			t.Errorf("%s in %s: %v", v, changeFile, p)
		}
		for _, other := range []string{"x.go", moveFile, runnerFile, "forms.go"} {
			if len(problems(other, src)) == 0 {
				t.Errorf("%s is not seen in %s", v, other)
			}
		}
	}
	for _, v := range []string{"load", "unload", "kickstart", "kill", "remove", "start", "stop", "submit", "print-cache"} {
		if len(problems(changeFile, []byte(`package p; var v = "`+v+`"`))) == 0 {
			t.Errorf("%q is not seen in %s", v, changeFile)
		}
	}
	for name, src := range map[string]string{
		"the system domain as a string": `package p; var v = "system/com.x.y"`,
		"the system domain, bare":       `package p; var v = "System"`,
		"the system domain as a name":   `package p; var v = domainSystem`,
	} {
		if len(problems(changeFile, []byte(src))) == 0 {
			t.Errorf("%s is not seen in %s", name, changeFile)
		}
	}
	if p := problems("forms.go", []byte(`package p; const domainSystem = "system"`)); len(p) != 0 {
		t.Errorf("the read forms may name the system domain: %v", p)
	}
	// The removal.
	for name, src := range map[string]string{
		"a name with remove": `package p; func Remove() {}`,
		"a name with trash":  `package p; var trashed int`,
	} {
		if p := problems(moveFile, []byte(src)); len(p) != 0 {
			t.Errorf("%s in %s: %v", name, moveFile, p)
		}
		if len(problems("action.go", []byte(src))) == 0 {
			t.Errorf("%s is not seen outside %s", name, moveFile)
		}
	}
	for name, src := range map[string]string{
		"delete":        `package p; func deleteIt() {}`,
		"rename":        `package p; func renameIt() {}`,
		"unlink":        `package p; var unlinked int`,
		"os.Remove":     `package p; import "os"; func f() { os.Remove("x") }`,
		"unix.Renameat": `package p; import "golang.org/x/sys/unix"; func f() { unix.Renameat(0, "a", 0, "b") }`,
	} {
		if len(problems(moveFile, []byte(src))) == 0 {
			t.Errorf("%s is not seen in %s", name, moveFile)
		}
	}
	if p := problems(moveFile, []byte(`package p; import "github.com/iRavenIO/preen/core/trash"; var _ = trash.Default`)); len(p) != 0 {
		t.Errorf("the mover in %s: %v", moveFile, p)
	}
	if len(problems("action.go", []byte(`package p; import "github.com/iRavenIO/preen/core/trash"; var _ = trash.Default`))) == 0 {
		t.Error("the Trash mover is not seen outside " + moveFile)
	}
	// Only the owner import of the runner, the mover import of the removal.
	if len(problems(moveFile, []byte(`package p; import "github.com/iRavenIO/preen/core/owner"; var _ = owner.Run`))) == 0 {
		t.Errorf("owner is not seen in %s", moveFile)
	}
}

// No file other than the change file builds an argument list for a form that
// changes state, and the change file names the domain of the person only.
func TestOnlyTheChangeFileBuildsChangeForms(t *testing.T) {
	for name, src := range sourceFiles(t) {
		if name == changeFile || isTagged(src) {
			continue
		}
		for _, w := range []string{"verbDisable", "verbEnable", "verbBootout", "verbBootstrap", "ActionDisable", "ActionEnable"} {
			if strings.Contains(string(src), w) {
				t.Errorf("%s names %s", name, w)
			}
		}
	}
}

// recorder is a stand-in for the step that starts launchctl. It records the
// lists it is given and starts nothing.
type recorder struct{ got [][]string }

func (r *recorder) start(_ context.Context, args []string) (runOutput, error) {
	r.got = append(r.got, append([]string(nil), args...))
	return runOutput{Stdout: "ran"}, nil
}

func uidText() string { return strconv.Itoa(os.Getuid()) }

func agentFolderOfTheHome(t *testing.T) string {
	t.Helper()
	p, err := paths.Expand("~/Library/LaunchAgents")
	if err != nil {
		t.Skip("no home folder:", err)
	}
	return p
}

// The runner of the read forms hands the program step a list that passed the
// check, once, and a list that did not pass never reaches it. Nothing here
// starts launchctl: the step is a recorder.
// Mutation caught: the check made inert, or moved after the step.
func TestTheReadRunnerChecksBeforeItStarts(t *testing.T) {
	u := uidText()
	good := [][]string{{"list"}, {"print", "system"}, {"print", "gui/" + u}, {"print", "gui/" + u + "/com.x.y"},
		{"print", "system/com.x.y"}, {"print-disabled", "gui/" + u}, {"print-disabled", "system"}}
	for _, a := range good {
		r := &recorder{}
		if _, err := runRead(context.Background(), a, r.start); err != nil || len(r.got) != 1 || strings.Join(r.got[0], " ") != strings.Join(a, " ") {
			t.Errorf("%v: %v %v", a, r.got, err)
		}
	}
	bad := [][]string{nil, {"help"}, {"disable", "gui/" + u + "/com.x.y"}, {"bootout", "gui/" + u + "/com.x.y"}, {"kickstart", "system/com.x.y"},
		{"print", "gui/0"}, {"print", "gui/" + u + "0"}, {"print", "pid/1"}, {"list", "extra"}, {"print-disabled", "gui/" + u + "/com.x.y"},
		{"print", "gui/" + u + "/a b"}, {"print"}, {"load", "x"}}
	for _, a := range bad {
		r := &recorder{}
		if _, err := runRead(context.Background(), a, r.start); err == nil || len(r.got) != 0 {
			t.Errorf("%q: err %v, the step was called with %v", a, err, r.got)
		}
	}
}

// The same for the four forms that change state.
// Mutation caught: the check made inert (for example "err != nil && args == nil").
func TestTheChangeRunnerChecksBeforeItStarts(t *testing.T) {
	u := uidText()
	user := agentFolderOfTheHome(t)
	good := [][]string{{"disable", "gui/" + u + "/com.x.y"}, {"enable", "gui/" + u + "/com.x.y"}, {"bootout", "gui/" + u + "/com.x.y"},
		{"bootstrap", "gui/" + u, user + "/com.x.y.plist"}}
	for _, a := range good {
		r := &recorder{}
		if _, err := runChange(context.Background(), a, r.start); err != nil || len(r.got) != 1 || strings.Join(r.got[0], " ") != strings.Join(a, " ") {
			t.Errorf("%v: %v %v", a, r.got, err)
		}
	}
	bad := [][]string{nil, {"help"}, {"list"}, {"print", "gui/" + u}, {"disable", "system/com.x.y"}, {"enable", "system/com.x.y"}, {"bootout", "system/com.x.y"},
		{"bootstrap", "system", user + "/com.x.y.plist"}, {"disable", "gui/0/com.x.y"}, {"kickstart", "gui/" + u + "/com.x.y"},
		{"kill", "9", "gui/" + u + "/com.x.y"}, {"load", user + "/com.x.y.plist"}, {"remove", "com.x.y"}, {"disable", "gui/" + u + "/a b"},
		{"bootstrap", "gui/" + u, "/tmp/com.x.y.plist"}, {"bootstrap", "gui/" + u, "/Library/LaunchDaemons/com.x.y.plist"}, {"disable", "gui/" + u + "/com.x.y", "extra"}}
	for _, a := range bad {
		r := &recorder{}
		if _, err := runChange(context.Background(), a, r.start); err == nil || len(r.got) != 0 {
			t.Errorf("%q: err %v, the step was called with %v", a, err, r.got)
		}
	}
	// A read form is not a change form and the other way round.
	r := &recorder{}
	if _, err := runChange(context.Background(), []string{"list"}, r.start); err == nil || len(r.got) != 0 {
		t.Error("the change runner took a read form")
	}
	if _, err := runRead(context.Background(), []string{"disable", "gui/" + u + "/com.x.y"}, r.start); err == nil || len(r.got) != 0 {
		t.Error("the read runner took a change form")
	}
}

// Only the files that write records may import the records package.
func TestOnlyTheFilesThatWriteRecordsImportThem(t *testing.T) {
	for name, src := range sourceFiles(t) {
		if isTagged(src) {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), name, src, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, imp := range f.Imports {
			if p, _ := strconv.Unquote(imp.Path.Value); p == "github.com/iRavenIO/preen/core/records" && name != "action.go" && name != moveFile {
				t.Errorf("%s imports records", name)
			}
		}
	}
	if len(importsOutside("x.go", `package p; import "github.com/iRavenIO/preen/core/records"; var _ = records.Run{}`)) == 0 {
		t.Error("the check does not see an import of records")
	}
}

func importsOutside(name, src string) []string {
	f, err := parser.ParseFile(token.NewFileSet(), name, src, parser.ImportsOnly)
	if err != nil {
		return nil
	}
	var out []string
	for _, imp := range f.Imports {
		if p, _ := strconv.Unquote(imp.Path.Value); p == "github.com/iRavenIO/preen/core/records" && name != "action.go" && name != moveFile {
			out = append(out, name)
		}
	}
	return out
}

// The team id of a signature stays out of every row: no release file asks for
// it.
func TestNoReleaseFileAsksForTheTeamID(t *testing.T) {
	for name, src := range sourceFiles(t) {
		if strings.Contains(string(src), ".Team(") {
			t.Errorf("%s asks for the team id", name)
		}
	}
}
