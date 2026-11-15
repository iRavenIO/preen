//go:build !preentest

package root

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

// The release guard of the package. It reads every source file, whatever its
// build tag, and refuses what would let the root engine delete, run a program
// of its own choosing, read the environment beyond SUDO_UID, or carry a test
// setter into a release build.

const (
	seamFile      = "seams_release.go"
	launchctlFile = "launchctl_release.go"
	daemonFile    = "daemon.go"
	handleFile    = "handle.go"
)

const unixPkg = "golang.org/x/sys/unix"

// bannedCalls may not appear in any file of the package.
var bannedCalls = map[string]bool{
	"os.Getenv": true, "os.Environ": true, "os.ExpandEnv": true, "os.Expand": true,
	"os.UserHomeDir": true, "os.Args": true, "os.Setenv": true,
	"syscall.Getenv": true, "syscall.Environ": true,
	unixPkg + ".Getenv": true, unixPkg + ".Environ": true,
	// Nothing is ever deleted, created, written, copied or truncated.
	"os.Remove": true, "os.RemoveAll": true, "os.Truncate": true, "os.WriteFile": true,
	"os.Create": true, "os.CreateTemp": true, "os.OpenFile": true, "os.Rename": true,
	"os.Link": true, "os.Symlink": true, "os.Mkdir": true, "os.MkdirAll": true, "os.MkdirTemp": true,
	"os.Chown": true, "os.Lchown": true, "os.Chmod": true, "os.Chtimes": true,
	unixPkg + ".Unlink": true, unixPkg + ".Unlinkat": true, unixPkg + ".Rmdir": true, unixPkg + ".Rename": true,
	unixPkg + ".Exchangedata": true, unixPkg + ".Truncate": true, unixPkg + ".Ftruncate": true,
	unixPkg + ".Symlink": true, unixPkg + ".Symlinkat": true, unixPkg + ".Link": true, unixPkg + ".Linkat": true,
	unixPkg + ".Mkdir": true, unixPkg + ".Mkdirat": true, unixPkg + ".Mkfifo": true, unixPkg + ".Mknod": true,
	unixPkg + ".Chown": true, unixPkg + ".Lchown": true, unixPkg + ".Fchownat": true,
	unixPkg + ".Chmod": true, unixPkg + ".Fchmodat": true,
	unixPkg + ".Clonefile": true, unixPkg + ".Clonefileat": true, unixPkg + ".Fclonefileat": true,
	unixPkg + ".Copyfile": true, unixPkg + ".Fcopyfile": true,
	unixPkg + ".Write": true, unixPkg + ".Pwrite": true, unixPkg + ".Unmount": true, unixPkg + ".Mount": true,
	unixPkg + ".Syscall": true, unixPkg + ".Syscall6": true, unixPkg + ".Syscall9": true,
	unixPkg + ".RawSyscall": true, unixPkg + ".RawSyscall6": true,
	unixPkg + ".Exec": true, unixPkg + ".ForkExec": true,
	// Nothing changes a file's flags, times or extended attributes, and no
	// signal is sent.
	unixPkg + ".Setattrlist": true, unixPkg + ".Chflags": true, unixPkg + ".Fchflags": true,
	unixPkg + ".Setxattr": true, unixPkg + ".Fsetxattr": true,
	unixPkg + ".Removexattr": true, unixPkg + ".Fremovexattr": true, unixPkg + ".Kill": true,
	"os.StartProcess": true, "os.FindProcess": true,
}

// bannedPrefixes ban every call of the package whose name starts with one of
// these: the calls that set the times of a file.
var bannedPrefixes = []string{unixPkg + ".Utimes", unixPkg + ".Futimes", unixPkg + ".Lutimes"}

// bannedPackages may not be used at all, whatever is called.
var bannedPackages = map[string]bool{"syscall": true}

// openCalls are the opening calls and the place of their flags argument.
var openCalls = map[string]int{unixPkg + ".Open": 1, unixPkg + ".Openat": 2}

// readFlags are the only flags an open may be built from: none of them can
// create, write or truncate.
var readFlags = map[string]bool{
	"O_RDONLY": true, "O_NOFOLLOW": true, "O_NOFOLLOW_ANY": true, "O_NONBLOCK": true, "O_CLOEXEC": true,
	"O_DIRECTORY": true,
}

// onlyIn names, for each call that the package needs, the one file that may
// make it.
var onlyIn = map[string]string{
	unixPkg + ".Open":        handleFile,
	unixPkg + ".Openat":      handleFile,
	unixPkg + ".Fchown":      handleFile,
	unixPkg + ".Fchmod":      handleFile,
	unixPkg + ".Renameat":    handleFile,
	unixPkg + ".RenameatxNp": handleFile,
	unixPkg + ".RenamexNp":   handleFile,
	"os.LookupEnv":           seamFile,
	"os.NewFile":             handleFile,
}

// bannedMethods are method names that write, whatever they are called on.
var bannedMethods = map[string]bool{
	"Write": true, "WriteString": true, "WriteAt": true, "Truncate": true,
	"Chmod": true, "Chown": true, "Chtimes": true,
}

// bannedFlags are open flags that create, write or truncate.
var bannedFlags = map[string]bool{
	"O_CREAT": true, "O_TRUNC": true, "O_WRONLY": true, "O_RDWR": true, "O_APPEND": true, "O_EXCL": true,
}

// allowedImports are every import the package may have. A new one is a
// conscious step: it is added here.
var allowedImports = map[string]bool{
	"context": true, "errors": true, "fmt": true, "io": true, "os": true, "os/user": true,
	"path/filepath": true, "sort": true, "strconv": true, "strings": true, "sync": true, "time": true,
	unixPkg:                                true,
	"gitlab.com/koushamad/preen/core/apps": true,
	"gitlab.com/koushamad/preen/core/catalogue": true,
	"gitlab.com/koushamad/preen/core/memory":    true,
	"gitlab.com/koushamad/preen/core/owner":     true,
	"gitlab.com/koushamad/preen/core/launchd":   true,
	"gitlab.com/koushamad/preen/core/paths":     true,
	"gitlab.com/koushamad/preen/core/progpath":  true,
	"gitlab.com/koushamad/preen/core/procs":     true,
	"gitlab.com/koushamad/preen/core/records":   true,
}

func importLocal(imp *ast.ImportSpec) (local, path string) {
	p, _ := strconv.Unquote(imp.Path.Value)
	local = p[strings.LastIndex(p, "/")+1:]
	if imp.Name != nil {
		local = imp.Name.Name
	}
	return local, p
}

// problems lists what a source file of the package must not do.
func problems(name string, src []byte) []string {
	var out []string
	tagged := strings.HasPrefix(string(src), "//go:build preentest\n")
	f, err := parser.ParseFile(token.NewFileSet(), name, src, 0)
	if err != nil {
		return []string{err.Error()}
	}
	imports := map[string]string{}
	for _, imp := range f.Imports {
		local, p := importLocal(imp)
		if local == "." {
			out = append(out, "dot import of "+p)
		}
		imports[local] = p
		if !tagged && !allowedImports[p] {
			out = append(out, "imports "+p+", which is not on the list")
		}
		switch {
		case p == "flag", p == "os/exec", p == "os/signal", p == "plugin", p == "unsafe":
			if !tagged {
				out = append(out, "imports "+p)
			}
		case p == "gitlab.com/koushamad/preen/core/owner" && name != launchctlFile && !tagged:
			out = append(out, "imports owner outside "+launchctlFile)
		case p == "gitlab.com/koushamad/preen/core/procs" && name != seamFile && !tagged:
			out = append(out, "imports procs outside "+seamFile)
		}
	}
	consts := fileConsts(f)
	// called holds the selectors that are the function of a call. The walk
	// meets a call before its function, so the set is filled in time.
	called := map[*ast.SelectorExpr]bool{}
	ast.Inspect(f, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.FuncDecl:
			if strings.HasSuffix(x.Name.Name, "ForTest") && !tagged {
				out = append(out, "declares "+x.Name.Name+" without the preentest tag")
			}
		case *ast.SelectorExpr:
			if tagged {
				break
			}
			if bannedMethods[x.Sel.Name] {
				out = append(out, "uses a method named "+x.Sel.Name)
			}
			id, ok := x.X.(*ast.Ident)
			if !ok {
				break
			}
			if imports[id.Name] == unixPkg && bannedFlags[x.Sel.Name] {
				out = append(out, "uses the flag "+x.Sel.Name)
			}
			full := imports[id.Name] + "." + x.Sel.Name
			if bannedCalls[full] || bannedPackages[imports[id.Name]] {
				out = append(out, "uses "+full)
			}
			for _, pre := range bannedPrefixes {
				if strings.HasPrefix(full, pre) {
					out = append(out, "uses "+full)
				}
			}
			if only, ok := onlyIn[full]; ok && name != only {
				out = append(out, "uses "+full+" outside "+only)
			}
			if _, ok := openCalls[full]; ok && !called[x] {
				out = append(out, full+" is not called directly, so its open flags cannot be checked")
			}
		case *ast.CallExpr:
			if sel, ok := x.Fun.(*ast.SelectorExpr); ok && !tagged {
				called[sel] = true
				if id, ok := sel.X.(*ast.Ident); ok {
					full := imports[id.Name] + "." + sel.Sel.Name
					if at, ok := openCalls[full]; ok {
						if len(x.Args) <= at || !readOnlyFlags(x.Args[at], imports, consts, 0) {
							out = append(out, full+" with open flags that are not only named read-only flags")
						}
					}
				}
			}
			if sel, ok := x.Fun.(*ast.SelectorExpr); ok && !tagged {
				if id, ok := sel.X.(*ast.Ident); ok && imports[id.Name] == "os" && sel.Sel.Name == "LookupEnv" {
					if len(x.Args) != 1 {
						out = append(out, "LookupEnv with other than one argument")
					} else if b, ok := x.Args[0].(*ast.BasicLit); !ok || b.Value != `"SUDO_UID"` {
						out = append(out, "LookupEnv of something other than SUDO_UID")
					}
				}
			}
		case *ast.BasicLit:
			if x.Kind != token.STRING || tagged {
				break
			}
			v, _ := strconv.Unquote(x.Value)
			if strings.Contains(v, "/launchctl") && name != daemonFile && name != launchctlFile {
				out = append(out, fmt.Sprintf("string %q names launchctl outside %s", v, daemonFile))
			}
			if name != launchctlFile && strings.Contains(v, "PATH=") {
				out = append(out, "sets an environment outside "+launchctlFile)
			}
		}
		return true
	})
	return out
}

// fileConsts maps each constant of the file that has its own value to that
// value.
func fileConsts(f *ast.File) map[string]ast.Expr {
	out := map[string]ast.Expr{}
	for _, d := range f.Decls {
		g, ok := d.(*ast.GenDecl)
		if !ok || g.Tok != token.CONST {
			continue
		}
		for _, s := range g.Specs {
			vs := s.(*ast.ValueSpec)
			if len(vs.Values) != len(vs.Names) {
				continue
			}
			for i, n := range vs.Names {
				out[n.Name] = vs.Values[i]
			}
		}
	}
	return out
}

// readOnlyFlags says whether e is built only from the named read-only flags
// of package unix, joined with "|", directly or through constants of the file
// that are built the same way. A number, a variable or another operator is
// refused.
func readOnlyFlags(e ast.Expr, imports map[string]string, consts map[string]ast.Expr, depth int) bool {
	if depth > 8 {
		return false
	}
	switch x := e.(type) {
	case *ast.ParenExpr:
		return readOnlyFlags(x.X, imports, consts, depth+1)
	case *ast.BinaryExpr:
		return x.Op == token.OR && readOnlyFlags(x.X, imports, consts, depth+1) &&
			readOnlyFlags(x.Y, imports, consts, depth+1)
	case *ast.SelectorExpr:
		id, ok := x.X.(*ast.Ident)
		return ok && imports[id.Name] == unixPkg && readFlags[x.Sel.Name]
	case *ast.Ident:
		v, ok := consts[x.Name]
		return ok && readOnlyFlags(v, imports, consts, depth+1)
	}
	return false
}

func sources(t *testing.T) map[string][]byte {
	t.Helper()
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	out := map[string][]byte{}
	for _, e := range entries {
		name := e.Name()
		switch strings.ToLower(filepath.Ext(name)) {
		case ".c", ".m", ".mm", ".h", ".hpp", ".cc", ".cpp", ".s", ".swift":
			t.Errorf("%s: a source file other than Go in the package", name)
		}
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		out[name] = src
	}
	return out
}

func TestReleaseGuard(t *testing.T) {
	src := sources(t)
	if len(src) < 8 {
		t.Fatalf("the guard saw only %d files", len(src))
	}
	for name, s := range src {
		for _, p := range problems(name, s) {
			t.Errorf("%s: %s", name, p)
		}
	}
}

// The seam file of a release build has no setter, and every seam setter is in
// a file built only for tests.
func TestSeamFilesAreSplitByTag(t *testing.T) {
	src := sources(t)
	if !strings.HasPrefix(string(src[seamFile]), "//go:build !preentest\n") {
		t.Errorf("%s is not release only", seamFile)
	}
	if !strings.HasPrefix(string(src["seams_test_tag.go"]), "//go:build preentest\n") {
		t.Error("seams_test_tag.go is not test only")
	}
	if strings.Contains(string(src[seamFile]), "ForTest") {
		t.Errorf("%s holds a setter", seamFile)
	}
}

// The moments a test build can act at are empty functions in a release build.
func TestReleaseHooksDoNothing(t *testing.T) {
	f, err := parser.ParseFile(token.NewFileSet(), seamFile, sources(t)[seamFile], 0)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{"beforeMove": true, "afterEntryStat": true, "afterEntryOpen": true, "afterItemMoved": true}
	for _, d := range f.Decls {
		fd, ok := d.(*ast.FuncDecl)
		if !ok || !want[fd.Name.Name] {
			continue
		}
		delete(want, fd.Name.Name)
		if fd.Body == nil || len(fd.Body.List) != 0 || fd.Type.Results != nil {
			t.Errorf("%s does something in a release build", fd.Name.Name)
		}
	}
	for name := range want {
		t.Errorf("%s is missing from %s", name, seamFile)
	}
}

// Every test file but this one is built only for tests, so a plain go test
// reaches nothing real.
func TestOtherTestsAreTagged(t *testing.T) {
	entries, _ := os.ReadDir(".")
	for _, e := range entries {
		n := e.Name()
		if !strings.HasSuffix(n, "_test.go") || n == "release_test.go" {
			continue
		}
		b, _ := os.ReadFile(n)
		if !strings.HasPrefix(string(b), "//go:build preentest\n") {
			t.Errorf("%s is not built only with the preentest tag", n)
		}
	}
}

// The launchctl path is named once, as the constant, and the one command is a
// call of owner.Run with it.
func TestLaunchctlNamedOnce(t *testing.T) {
	n := 0
	for name, s := range sources(t) {
		if strings.HasPrefix(string(s), "//go:build preentest\n") {
			continue
		}
		n += strings.Count(string(s), `"/bin/launchctl"`)
		if name != daemonFile && strings.Contains(string(s), `"/bin/`) {
			t.Errorf("%s names a program", name)
		}
	}
	if n != 1 {
		t.Errorf("launchctl is named %d times, want 1", n)
	}
}

// The guard must see what it is meant to see.
func TestGuardSeesEachBannedThing(t *testing.T) {
	bad := map[string]string{
		"os.Getenv":           `package p; import "os"; var _ = os.Getenv("X")`,
		"other LookupEnv":     `package p; import "os"; var _, _ = os.LookupEnv("HOME")`,
		"LookupEnv elsewhere": `package p; import "os"; var _, _ = os.LookupEnv("SUDO_UID")`,
		"flag":                `package p; import "flag"; var _ = flag.Args`,
		"os/exec":             `package p; import "os/exec"; var _ = exec.Command`,
		"remove":              `package p; import "os"; var _ = os.Remove`,
		"removeall":           `package p; import o "os"; var _ = o.RemoveAll`,
		"unlinkat":            `package p; import "golang.org/x/sys/unix"; var _ = unix.Unlinkat`,
		"rmdir":               `package p; import "golang.org/x/sys/unix"; var _ = unix.Rmdir`,
		"rename":              `package p; import "os"; var _ = os.Rename`,
		"renameat":            `package p; import "golang.org/x/sys/unix"; var _ = unix.Renameat`,
		"setter":              "package p\nfunc SetXForTest() {}\n",
		"launchctl text":      `package p; var _ = "/bin/launchctl"`,
		"env line":            `package p; var _ = "PATH=/bin"`,
		"owner":               `package p; import "gitlab.com/koushamad/preen/core/owner"; var _ = owner.Run`,
		"procs":               `package p; import "gitlab.com/koushamad/preen/core/procs"; var _ = procs.SnapshotAll`,
	}
	for name, src := range bad {
		if len(problems("other.go", []byte(src))) == 0 {
			t.Errorf("%s: not seen", name)
		}
	}
	// The allowed shapes pass where they belong.
	if p := problems(seamFile, []byte(`package p; import "os"; var _, _ = os.LookupEnv("SUDO_UID")`)); len(p) != 0 {
		t.Errorf("SUDO_UID refused: %v", p)
	}
	for _, call := range []string{"RenameatxNp", "Fchown", "Fchmod", "Fstat"} {
		if p := problems(handleFile, []byte(`package p; import "golang.org/x/sys/unix"; var _ = unix.`+call)); len(p) != 0 {
			t.Errorf("%s in handle.go refused: %v", call, p)
		}
	}
	// Open and Openat pass in handle.go when they are called with flags built
	// only from the named read-only flags, directly or through a constant.
	okOpen := `package p
import "golang.org/x/sys/unix"
const dirFlags = unix.O_NOFOLLOW_ANY | unix.O_DIRECTORY | unix.O_RDONLY | unix.O_CLOEXEC
func f() {
	unix.Open("/x", dirFlags, 0)
	unix.Openat(3, "x", unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	unix.Openat(3, ".", (dirFlags|unix.O_NONBLOCK), 0)
}
`
	if p := problems(handleFile, []byte(okOpen)); len(p) != 0 {
		t.Errorf("Open and Openat with named read-only flags refused: %v", p)
	}
}

// The guard must see each of these, and say so by name: a call reached
// through a dot import or an alias, open flags that are not named read-only
// flags, calls that change a file's flags, times or extended attributes, a
// signal, and any use of the syscall package.
func TestGuardSeesImportTricksFlagsAndMetadata(t *testing.T) {
	const u = `import "golang.org/x/sys/unix"; `
	const ua = `import ux "golang.org/x/sys/unix"; `
	cases := []struct{ name, file, src, want string }{
		{"dot import of unix", "other.go", `package p; import . "golang.org/x/sys/unix"; var _ = Unlinkat`, "dot import"},
		{"dot import of os", "other.go", `package p; import . "os"; var _ = Remove`, "dot import"},
		{"dot import of syscall", "other.go", `package p; import . "syscall"; var _ = Kill`, "dot import"},
		{"aliased unix", "other.go", `package p; ` + ua + `var _ = ux.Unlinkat`, "uses " + unixPkg + ".Unlinkat"},
		{"aliased syscall", "other.go", `package p; import sc "syscall"; var _ = sc.Getpid`, "uses syscall.Getpid"},
		{"syscall call", "other.go", `package p; import "syscall"; var _ = syscall.Kill`, "uses syscall.Kill"},
		{"Setattrlist", "other.go", `package p; ` + u + `var _ = unix.Setattrlist`, "Setattrlist"},
		{"Chflags", "other.go", `package p; ` + u + `var _ = unix.Chflags`, "Chflags"},
		{"Fchflags", "other.go", `package p; ` + ua + `var _ = ux.Fchflags`, "Fchflags"},
		{"Utimes", "other.go", `package p; ` + u + `var _ = unix.Utimes`, "Utimes"},
		{"UtimesNano", "other.go", `package p; ` + u + `var _ = unix.UtimesNano`, "UtimesNano"},
		{"UtimesNanoAt", "other.go", `package p; ` + u + `var _ = unix.UtimesNanoAt`, "UtimesNanoAt"},
		{"Futimes", "other.go", `package p; ` + u + `var _ = unix.Futimes`, "Futimes"},
		{"Setxattr", "other.go", `package p; ` + u + `var _ = unix.Setxattr`, "Setxattr"},
		{"Fsetxattr", "other.go", `package p; ` + u + `var _ = unix.Fsetxattr`, "Fsetxattr"},
		{"Removexattr", "other.go", `package p; ` + u + `var _ = unix.Removexattr`, "Removexattr"},
		{"Fremovexattr", "other.go", `package p; ` + u + `var _ = unix.Fremovexattr`, "Fremovexattr"},
		{"Kill", "other.go", `package p; ` + u + `var _ = unix.Kill`, "uses " + unixPkg + ".Kill"},
		{"Fchflags in handle.go", handleFile, `package p; ` + u + `var _ = unix.Fchflags`, "Fchflags"},
		{"numeric flags", handleFile, `package p; ` + u + `func f() { unix.Openat(3, "x", 0x200|0x1, 0o644) }`, "open flags"},
		{"numeric Open flags", handleFile, `package p; ` + u + `func f() { unix.Open("/x", 0x601, 0o644) }`, "open flags"},
		{"one numeric part", handleFile, `package p; ` + u + `func f() { unix.Openat(3, "x", unix.O_RDONLY|1, 0) }`, "open flags"},
		{"a numeric constant", handleFile, `package p; ` + u + `const fl = 0x201; func f() { unix.Open("/x", fl, 0) }`, "open flags"},
		{"a variable", handleFile, `package p; ` + u + `var fl = unix.O_RDONLY; func f() { unix.Open("/x", fl, 0) }`, "open flags"},
		{"a flag not on the list", handleFile, `package p; ` + u + `func f() { unix.Openat(3, "x", unix.O_RDONLY|unix.O_EXLOCK, 0) }`, "open flags"},
		{"another operator", handleFile, `package p; ` + u + `func f() { unix.Openat(3, "x", unix.O_RDONLY+unix.O_CLOEXEC, 0) }`, "open flags"},
		{"aliased numeric flags", handleFile, `package p; ` + ua + `func f() { ux.Openat(3, "x", 0x202, 0) }`, "open flags"},
		{"Openat as a value", handleFile, `package p; ` + u + `var f = unix.Openat`, "not called directly"},
		{"Open as a value", handleFile, `package p; ` + u + `var f = unix.Open`, "not called directly"},
	}
	for _, c := range cases {
		got := problems(c.file, []byte(c.src))
		if !strings.Contains(strings.Join(got, "\n"), c.want) {
			t.Errorf("%s: want a problem with %q, got %q", c.name, c.want, got)
		}
	}
	if p := problems("x_test_tag.go", []byte("//go:build preentest\n\npackage p\nfunc SetXForTest() {}\n")); len(p) != 0 {
		t.Errorf("tagged setter refused: %v", p)
	}
}

// The one program is started through bootoutArgs and printArgs, which check the
// label, and the release file never builds an argument list of its own.
func TestLaunchctlFileUsesTheCheckedArguments(t *testing.T) {
	b, err := os.ReadFile(launchctlFile)
	if err != nil {
		t.Fatal(err)
	}
	src := string(b)
	for _, want := range []string{"bootoutArgs(label)", "printArgs(label)"} {
		if strings.Count(src, want) != 1 {
			t.Errorf("%s: %s is not called exactly once", launchctlFile, want)
		}
	}
	for _, bad := range []string{"systemDomain", `"bootout"`, `"print"`} {
		if strings.Contains(src, bad) {
			t.Errorf("%s builds an argument list itself (%s)", launchctlFile, bad)
		}
	}
	if n := strings.Count(src, "launchctlRun("); n != 3 { // the definition and the two callers
		t.Errorf("%s: launchctlRun is used %d times, want 3", launchctlFile, n)
	}
}
