//go:build !preentest

package scan

import (
	"os"
	"strings"
	"testing"

	"gitlab.com/koushamad/preen/core/relguard"
)

// The release guard of the package. This scan only reads: no file is written,
// moved, removed or changed, no program is started, the environment is not
// read, and nothing in a release build lets a test move the scan.

var guardRules = relguard.Rules{
	AllowedImports: map[string]bool{
		"bytes": true, "context": true, "crypto/sha1": true, "crypto/sha256": true, "encoding/hex": true, "encoding/json": true, "errors": true,
		"hash": true, "io": true, "os": true, "os/user": true, "path/filepath": true, "sort": true,
		"strconv": true, "strings": true, "sync": true, "time": true, "unicode": true, "unicode/utf8": true,
		relguard.UnixPkg:                                true,
		"gitlab.com/koushamad/preen/core/apps":          true,
		"gitlab.com/koushamad/preen/core/codesig":       true,
		"gitlab.com/koushamad/preen/core/datafile":      true,
		"gitlab.com/koushamad/preen/core/fsx":           true,
		"gitlab.com/koushamad/preen/core/plistx":        true,
		"gitlab.com/koushamad/preen/core/procs":         true,
		"gitlab.com/koushamad/preen/core/protect/rules": true,
		"gitlab.com/koushamad/preen/core/startup":       true,
	},
	AllowSelectors: map[string]bool{},
}

func releaseFiles(t *testing.T) map[string][]byte {
	t.Helper()
	ents, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	out := map[string][]byte{}
	for _, e := range ents {
		n := e.Name()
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

func TestReleaseFilesOnlyRead(t *testing.T) {
	files := releaseFiles(t)
	if len(files) < 6 {
		t.Fatalf("the guard saw %d files", len(files))
	}
	for name, src := range files {
		for _, p := range relguard.Problems(name, src, guardRules) {
			t.Errorf("%s: %s", name, p)
		}
		if strings.Contains(string(src), "core/agentcheck") {
			t.Errorf("%s imports a package that is not committed", name)
		}
	}
}

func TestTheGuardSeesWrites(t *testing.T) {
	for name, src := range map[string]string{
		"create": "package p\nimport \"os\"\nfunc f(){ os.Create(\"x\") }\n",
		"remove": "package p\nimport \"os\"\nfunc f(){ os.Remove(\"x\") }\n",
		"exec":   "package p\nimport \"os/exec\"\nfunc f(){ exec.Command(\"x\") }\n",
		"kill":   "package p\nimport \"golang.org/x/sys/unix\"\nfunc f(){ unix.Kill(1, 9) }\n",
		"env":    "package p\nimport \"os\"\nfunc f(){ os.Getenv(\"HOME\") }\n",
	} {
		if len(relguard.Problems(name+".go", []byte(src), guardRules)) == 0 {
			t.Errorf("the guard accepts %s", name)
		}
	}
}
