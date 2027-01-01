//go:build !preentest

package plistcf

import (
	"os"
	"strings"
	"testing"

	"github.com/iRavenIO/preen/core/relguard"
)

// The Go files of the package may import C and unsafe in the one cgo file and
// nothing else beyond errors.
var rules = relguard.Rules{AllowedImports: map[string]bool{"C": true, "unsafe": true, "errors": true}}

func TestReleaseGuard(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, e := range entries {
		n := e.Name()
		if strings.HasSuffix(n, ".c") {
			b, err := os.ReadFile(n)
			if err != nil {
				t.Fatal(err)
			}
			// Only CoreFoundation property list calls.
			for _, bad := range []string{"fopen", "system(", "exec", "unlink", "fwrite", "open("} {
				if strings.Contains(string(b), bad) {
					t.Errorf("%s: %s", n, bad)
				}
			}
		}
		if !strings.HasSuffix(n, ".go") || strings.HasSuffix(n, "_test.go") {
			continue
		}
		b, err := os.ReadFile(n)
		if err != nil {
			t.Fatal(err)
		}
		seen++
		for _, p := range relguard.Problems(n, b, rules) {
			if n == "plistcf_darwin.go" && (p == "imports C" || p == "imports unsafe") {
				continue
			}
			t.Errorf("%s: %s", n, p)
		}
	}
	if seen == 0 {
		t.Fatal("the guard saw no file")
	}
}
