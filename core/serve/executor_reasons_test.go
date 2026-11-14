package serve

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// executorReasons reads every Reason constant of the executor package from its
// source, so that a reason added there cannot be missed by the fixture.
func executorReasons(t *testing.T) []string {
	t.Helper()
	seen := map[string]bool{}
	for _, name := range []string{"executor.go", "command.go"} {
		f, err := parser.ParseFile(token.NewFileSet(), filepath.Join("..", "executor", name), nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range f.Decls {
			g, ok := d.(*ast.GenDecl)
			if !ok || g.Tok != token.CONST {
				continue
			}
			for _, sp := range g.Specs {
				vs := sp.(*ast.ValueSpec)
				for i, n := range vs.Names {
					if !strings.HasPrefix(n.Name, "Reason") || i >= len(vs.Values) {
						continue
					}
					lit, ok := vs.Values[i].(*ast.BasicLit)
					if !ok || lit.Kind != token.STRING {
						continue
					}
					v, err := strconv.Unquote(lit.Value)
					if err != nil {
						t.Fatal(err)
					}
					seen[v] = true
				}
			}
		}
	}
	var out []string
	for v := range seen {
		out = append(out, v)
	}
	sort.Strings(out)
	return out
}

// The window words each of these reasons (app/Sources/PreenKit/ResultText.swift;
// its test reads the same file). The file must list every reason of the
// executor, so a new reason fails here until the window has a sentence for it.
func TestExecutorReasonFixtureListsEveryReason(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("testdata", "executor-reasons.txt"))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		got = append(got, strings.TrimSpace(l))
	}
	want := executorReasons(t)
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("testdata/executor-reasons.txt lists\n%v\nthe executor has\n%v", got, want)
	}
}
