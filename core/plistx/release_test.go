//go:build !preentest

package plistx

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gitlab.com/koushamad/preen/core/relguard"
)

// The release guard of the package. The reader works on bytes in memory: it
// must not touch the file system or the environment, start a program, or
// import what is not listed.

var rules = relguard.Rules{AllowedImports: map[string]bool{
	"bytes": true, "encoding/base64": true, "encoding/binary": true, "encoding/xml": true,
	"errors": true, "fmt": true, "io": true, "math": true, "strconv": true, "strings": true,
	"time": true, "unicode/utf16": true,
}}

func TestReleaseGuard(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, e := range entries {
		n := e.Name()
		switch strings.ToLower(filepath.Ext(n)) {
		case ".c", ".m", ".mm", ".h", ".s", ".swift":
			t.Errorf("%s: a source file other than Go in the package", n)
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
			t.Errorf("%s: %s", n, p)
		}
	}
	if seen == 0 {
		t.Fatal("the guard saw no file")
	}
}

func TestReleaseGuardCatchesFileAccess(t *testing.T) {
	src := []byte("package plistx\nimport \"os\"\nfunc f() { _ = os.WriteFile(\"x\", nil, 0) }\n")
	if len(relguard.Problems("bad.go", src, rules)) == 0 {
		t.Fatal("the guard missed a write and a forbidden import")
	}
}
