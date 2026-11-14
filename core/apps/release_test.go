//go:build !preentest

package apps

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

	"gitlab.com/koushamad/preen/core/paths"
)

// A release build reads the real, fixed folders: no setting, variable or
// parameter moves them.
func TestReleaseRootsAreFixed(t *testing.T) {
	home := paths.Home()
	if home == "" {
		t.Skip("no home folder")
	}
	rs, err := Roots()
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range rs {
		got = append(got, r.Name+"="+r.Path)
	}
	res, err := filepath.EvalSymlinks(home)
	if err != nil {
		t.Skip(err)
	}
	want := []string{
		"/Applications=/Applications",
		"/Applications/Utilities=/Applications/Utilities",
		"~/Applications=" + filepath.Join(res, "Applications"),
		"/System/Applications=/System/Applications",
		"/System/Applications/Utilities=/System/Applications/Utilities",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("roots:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if p, err := AppRoot(); err != nil || p != "/Applications" {
		t.Errorf("AppRoot = %q, %v", p, err)
	}
}

var banned = map[string]bool{
	"os.Getenv": true, "os.LookupEnv": true, "os.Environ": true, "os.ExpandEnv": true,
	"os.Expand": true, "os.UserHomeDir": true, "os.Args": true,
	"syscall.Getenv": true, "syscall.Environ": true,
	"golang.org/x/sys/unix.Getenv": true, "golang.org/x/sys/unix.Environ": true,
}

// problems lists what a source file of the package must not do: import flag,
// read the environment or the command line, mention the environment in a cgo
// preamble, or declare a name ending in ForTest unless the file is built only
// with the preentest tag.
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
		local := p[strings.LastIndex(p, "/")+1:]
		if imp.Name != nil {
			local = imp.Name.Name
		}
		imports[local] = p
	}
	for _, d := range f.Decls {
		if gd, ok := d.(*ast.GenDecl); ok && gd.Tok == token.IMPORT && gd.Doc != nil {
			text := strings.ToLower(gd.Doc.Text())
			for _, w := range []string{"getenv", "environ", "nshomedirectory", "home", "cfcopyhomedirectoryurl", "getpwuid", "confstr"} {
				if strings.Contains(text, w) {
					out = append(out, fmt.Sprintf("a cgo preamble mentions %q", w))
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

// The guard must see what it is meant to see.
func TestGuardSeesEachBannedThing(t *testing.T) {
	for name, src := range map[string]string{
		"syscall.Getenv": `package p; import "syscall"; var _, _ = syscall.Getenv("X")`,
		"unix.Getenv":    `package p; import u "golang.org/x/sys/unix"; var _, _ = u.Getenv("X")`,
		"unix.Environ":   `package p; import "golang.org/x/sys/unix"; var _ = unix.Environ()`,
		"os.Getenv":      `package p; import "os"; var _ = os.Getenv("X")`,
		"os.Args":        `package p; import o "os"; var _ = o.Args`,
		"flag":           `package p; import "flag"; var _ = flag.Args`,
		"cgo getenv":     "package p\n/*\nstatic char *f() { return getenv(\"HOME\"); }\n*/\nimport \"C\"\n",
		"cgo environ":    "package p\n/*\nextern char **environ;\n*/\nimport \"C\"\n",
		"cgo HOME":       "package p\n/*\nstatic const char *h = \"HOME\";\n*/\nimport \"C\"\n",
		"cgo home url":   "package p\n/*\nstatic void f() { CFCopyHomeDirectoryURL(); }\n*/\nimport \"C\"\n",
		"cgo getpwuid":   "package p\n/*\nstatic void f() { getpwuid(0); }\n*/\nimport \"C\"\n",
		"cgo confstr":    "package p\n/*\nstatic void f() { confstr(0, 0, 0); }\n*/\nimport \"C\"\n",
		"setter":         `package p; func SetRootForTest() {}`,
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
}
