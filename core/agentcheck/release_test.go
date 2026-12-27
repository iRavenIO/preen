//go:build !preentest

package agentcheck

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iRavenIO/preen/core/relguard"
)

// The release guard of the package. The package only reads: it must not
// write, remove, rename or change anything, open a file with a flag that is
// not a named read-only flag, read the environment, start a program, open the
// network, or import what is not listed.

var rules = relguard.Rules{AllowedImports: map[string]bool{
	"bytes": true, "context": true, "crypto/sha256": true, "encoding/hex": true, "encoding/json": true,
	"errors": true, "fmt": true, "io": true, "net/url": true, "os": true, "path": true, "path/filepath": true,
	"regexp": true, "regexp/syntax": true, "slices": true, "sort": true, "strconv": true, "strings": true, "time": true, "net/netip": true, "unicode": true, "unicode/utf16": true, "unicode/utf8": true,
	"golang.org/x/sys/unix":              true,
	"github.com/iRavenIO/preen/core/fsx": true,
	// The paths of the system folders and the reader of property lists.
	"github.com/iRavenIO/preen/core/paths": true, "github.com/iRavenIO/preen/core/plistx": true,
	// One file runs /usr/bin/crontab -l, through package owner.
	"github.com/iRavenIO/preen/core/catalogue": true, "github.com/iRavenIO/preen/core/owner": true,
	// cmp only orders and picks values.
	"cmp": true,
	// look holds the words and rules for actions that the data file adds to
	// (data.go checks them). It only reads text: TestLookOnlyReadsText keeps it
	// from starting a program, using the network or touching a file.
	"github.com/iRavenIO/preen/core/agentlog/look": true,
}, OnlyImport: map[string]string{
	"github.com/iRavenIO/preen/core/catalogue": "cron_release.go",
	"github.com/iRavenIO/preen/core/owner":     "cron_release.go",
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

// lookRules are all that package look may import: none of them starts a
// program, opens the network or writes (net/netip only parses addresses).
var lookRules = relguard.Rules{AllowedImports: map[string]bool{
	"cmp": true, "errors": true, "fmt": true, "maps": true, "net/netip": true, "path": true, "regexp": true,
	"slices": true, "strings": true,
}}

func TestLookOnlyReadsText(t *testing.T) {
	files, err := filepath.Glob("../agentlog/look/*.go")
	if err != nil || len(files) < 5 {
		t.Fatal(len(files), err)
	}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range relguard.Problems(filepath.Base(f), b, lookRules) {
			t.Errorf("%s: %s", f, p)
		}
	}
}

func TestReleaseGuardCatchesForbiddenImports(t *testing.T) {
	for _, imp := range []string{"os/exec", "net", "net/http", "syscall"} {
		bad := []byte("package agentcheck\nimport _ \"" + imp + "\"\n")
		if len(relguard.Problems("bad.go", bad, rules)) == 0 || len(relguard.Problems("bad.go", bad, lookRules)) == 0 {
			t.Errorf("the guard did not flag %s", imp)
		}
	}
}
