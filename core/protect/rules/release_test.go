//go:build !preentest

package rules

import (
	"os"
	"strings"
	"testing"

	"gitlab.com/koushamad/preen/core/relguard"
)

// The release files of this package only read: no write, no removal, no
// program, no raw system call, no environment, no test setter.
func TestReleaseGuard(t *testing.T) {
	rules := relguard.Rules{
		AllowedImports: map[string]bool{
			"bytes": true, "encoding/base64": true, "encoding/hex": true, "encoding/xml": true, "errors": true,
			"fmt": true, "io": true, "os": true, "path/filepath": true, "regexp": true, "regexp/syntax": true,
			"sort": true, "strconv": true, "strings": true, "sync/atomic": true, "time": true,
			"unicode/utf8": true, relguard.UnixPkg: true,
		},
		OnlyImport: map[string]string{relguard.UnixPkg: "load.go"},
	}
	ents, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, e := range ents {
		name := e.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		n++
		for _, p := range relguard.Problems(name, src, rules) {
			t.Errorf("%s: %s", name, p)
		}
	}
	if n < 10 {
		t.Errorf("only %d release files seen", n)
	}
	// the test seam exists only in the tagged file
	src, _ := os.ReadFile("owner_test_tag.go")
	if !relguard.Tagged(src) {
		t.Error("owner_test_tag.go must carry the preentest tag")
	}
	if strings.Contains(string(mustRead(t, "owner.go")), "ForTest") {
		t.Error("the release owner check has a test setter")
	}
}

func mustRead(t *testing.T, name string) []byte {
	b, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
