//go:build !preentest

package agentcheck

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gitlab.com/koushamad/preen/core/relguard"
)

// The release guard of the package. The package only reads: it must not
// write, remove, rename or change anything, open a file with a flag that is
// not a named read-only flag, read the environment, start a program, open the
// network, or import what is not listed.

var rules = relguard.Rules{AllowedImports: map[string]bool{
	"bytes": true, "context": true, "crypto/sha256": true, "encoding/hex": true, "encoding/json": true,
	"errors": true, "fmt": true, "io": true, "net/url": true, "os": true, "path": true, "path/filepath": true,
	"regexp": true, "regexp/syntax": true, "sort": true, "strconv": true, "strings": true, "time": true, "net/netip": true, "unicode": true, "unicode/utf16": true, "unicode/utf8": true,
	"golang.org/x/sys/unix":               true,
	"gitlab.com/koushamad/preen/core/fsx": true,
}}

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

// The guard must catch a write: this is the test that it fails on bad code.
func TestReleaseGuardCatchesWrite(t *testing.T) {
	bad := []byte("package agentcheck\nimport \"os\"\nfunc f() { os.WriteFile(\"x\", nil, 0o600) }\n")
	if len(relguard.Problems("bad.go", bad, rules)) == 0 {
		t.Fatal("the guard did not flag os.WriteFile")
	}
}
