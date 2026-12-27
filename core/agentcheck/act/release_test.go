//go:build !preentest

package act

import (
	"os"
	"strings"
	"testing"

	"github.com/iRavenIO/preen/core/relguard"
)

// The release guard of the package. It may move a file to the Trash through
// package trash and do nothing else to a file: no write, remove or rename of
// its own, and no program. It takes the mover from its caller.
var rules = relguard.Rules{AllowedImports: map[string]bool{
	"context": true, "crypto/rand": true, "crypto/sha256": true, "encoding/hex": true, "errors": true,
	"io": true, "os": true, "path/filepath": true, "strings": true, "sync": true, "time": true,
	"golang.org/x/sys/unix":                     true,
	"github.com/iRavenIO/preen/core/agentcheck": true, "github.com/iRavenIO/preen/core/fsx": true,
	"github.com/iRavenIO/preen/core/paths": true, "github.com/iRavenIO/preen/core/records": true,
	"github.com/iRavenIO/preen/core/trash": true,
}}

func TestReleaseGuard(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, e := range entries {
		n := e.Name()
		if !strings.HasSuffix(n, ".go") || strings.HasSuffix(n, "_test.go") {
			continue
		}
		b, err := os.ReadFile(n)
		if err != nil {
			t.Fatal(err)
		}
		seen++
		for _, p := range relguard.Problems(n, b, rules) {
			t.Errorf("%s: %s", n, p)
		}
		// The mover is always the caller's, and nothing here removes.
		for _, bad := range []string{"trash.Default", "RemoveItem", "Unlink", "Recycle"} {
			if strings.Contains(string(b), bad) {
				t.Errorf("%s: uses %s", n, bad)
			}
		}
	}
	if seen == 0 {
		t.Fatal("the guard saw no file")
	}
	bad := []byte("package act\nimport \"os\"\nfunc f() { os.Remove(\"x\") }\n")
	if len(relguard.Problems("bad.go", bad, rules)) == 0 {
		t.Fatal("the guard did not flag os.Remove")
	}
}
