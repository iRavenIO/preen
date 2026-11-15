//go:build !preentest

package progpath

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gitlab.com/koushamad/preen/core/relguard"
)

// The release guard of the package. This code reads the file system for the
// root engine and for the startup list, so it must not write, remove, rename
// or change anything, open a file with a flag that is not a named read-only
// flag, read the environment, start a program, or import what is not listed.

var rules = relguard.Rules{AllowedImports: map[string]bool{"errors": true, "fmt": true, "os": true, "path/filepath": true, "strings": true, "golang.org/x/sys/unix": true, "gitlab.com/koushamad/preen/core/paths": true}}

func sources(t *testing.T) map[string][]byte {
	t.Helper()
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	out := map[string][]byte{}
	for _, e := range entries {
		n := e.Name()
		switch strings.ToLower(filepath.Ext(n)) {
		case ".c", ".m", ".mm", ".h", ".hpp", ".cc", ".cpp", ".s", ".swift":
			t.Errorf("%s: a source file other than Go in the package", n)
		}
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

func TestReleaseGuard(t *testing.T) {
	src := sources(t)
	if len(src) < 1 {
		t.Fatal("the guard saw no file")
	}
	for name, s := range src {
		for _, p := range relguard.Problems(name, s, rules) {
			t.Errorf("%s: %s", name, p)
		}
	}
}
