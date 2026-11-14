package owner

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// env.go may name PATH, as a key it refuses and the one it sets.
// The package never looks a program up by name and never reads the engine's
// environment. This reads every source file of the package, whatever its
// build tag, and refuses the calls that would do it.
func TestNoPathLookupAndNoEnvironment(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil || len(files) == 0 {
		t.Fatal("no source files", err)
	}
	banned := map[string]bool{"LookPath": true, "LookPathContext": true, "Getenv": true, "LookupEnv": true,
		"Environ": true, "TempDir": true, "ExpandEnv": true, "Setenv": true, "Unsetenv": true, "Clearenv": true}
	checked := 0
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		checked++
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		af, err := parser.ParseFile(token.NewFileSet(), f, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(af, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.SelectorExpr:
				if banned[x.Sel.Name] {
					t.Errorf("%s uses %s", f, x.Sel.Name)
				}
			case *ast.CallExpr:
				if id, ok := x.Fun.(*ast.Ident); ok && banned[id.Name] {
					t.Errorf("%s calls %s", f, id.Name)
				}
			case *ast.BasicLit:
				if x.Kind == token.STRING {
					if s, err := strconv.Unquote(x.Value); err == nil && (s == "PATH" || s == "PATH=") && f != "env.go" {
						t.Errorf("%s names the PATH variable", f)
					}
				}
			}
			return true
		})
	}
	if checked < 6 {
		t.Errorf("only %d source files checked", checked)
	}
}

// The release build keeps no way to move where binaries are found.
func TestReleaseSeamsHaveNoSetting(t *testing.T) {
	src, err := os.ReadFile("seams_release.go")
	if err != nil {
		t.Fatal(err)
	}
	s := string(src)
	if !strings.HasPrefix(s, "//go:build !preentest") {
		t.Error("seams_release.go is not release only")
	}
	for _, bad := range []string{"var ", "os.Getenv", "flag.", "Set"} {
		if strings.Contains(s, bad) {
			t.Errorf("seams_release.go contains %q", bad)
		}
	}
}
