//go:build !preentest

package netmon

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"gitlab.com/koushamad/preen/core/relguard"
)

// The release guard of the package. The parsers read bytes and nothing else:
// they may not use the file system, the environment, the network or other
// programs. The one cgo file, sockets.go, may call only the two libproc
// functions that read a process's sockets, the one that lists processes, and
// memset and memcpy, and it only reads.

var rules = relguard.Rules{AllowedImports: map[string]bool{
	"encoding/binary": true, "net/netip": true, "sync": true, "time": true,
}}

// cgoFile may import C and unsafe, which the generic guard refuses; its own
// checks are below.
const cgoFile = "sockets.go"

var allowedCCalls = map[string]bool{
	"proc_pidinfo": true, "proc_pidfdinfo": true, "proc_listallpids": true,
	"memset": true, "memcpy": true, "ntohs": true, "sizeof": true,
	"if": true, "while": true, "for": true, "switch": true, "return": true,
}

var allowedCTypes = map[string]bool{ // C.name uses on the Go side that are not functions
	"int": true, "preen_sock": true, "sizeof_struct_proc_fdinfo": true,
}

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

var (
	callRe   = regexp.MustCompile(`\b([A-Za-z_][A-Za-z0-9_]*)\s*\(`)
	goCRe    = regexp.MustCompile(`\bC\.([A-Za-z_][A-Za-z0-9_]*)`)
	commRe   = regexp.MustCompile(`(?s)/\*.*?\*/|//[^\n]*`)
	pragmaRe = regexp.MustCompile(`#\s*(include|cgo)\s+(.*)`)
)

// cPreamble is the C text of a cgo file: the comment right before import "C".
func cPreamble(src string) (string, bool) {
	i := strings.Index(src, "import \"C\"")
	if i < 0 {
		return "", false
	}
	head := src[:i]
	start := strings.LastIndex(head, "/*")
	end := strings.LastIndex(head, "*/")
	if start < 0 || end < start {
		return "", false
	}
	return head[start+2 : end], true
}

// cProblems lists the calls and includes in a cgo file that are not allowed.
func cProblems(src string) []string {
	pre, ok := cPreamble(src)
	if !ok {
		return []string{"no C preamble"}
	}
	var out []string
	allowedInc := map[string]bool{
		"<errno.h>": true, "<libproc.h>": true, "<string.h>": true, "<sys/proc_info.h>": true,
		"<sys/socket.h>": true, "<netinet/in.h>": true,
	}
	for _, m := range pragmaRe.FindAllStringSubmatch(pre, -1) {
		if m[1] == "cgo" {
			out = append(out, "cgo directive: "+strings.TrimSpace(m[2]))
		} else if !allowedInc[strings.TrimSpace(m[2])] {
			out = append(out, "include "+strings.TrimSpace(m[2]))
		}
	}
	code := commRe.ReplaceAllString(pre, "")
	for _, m := range callRe.FindAllStringSubmatch(code, -1) {
		n := m[1]
		if strings.HasPrefix(n, "preen_") || allowedCCalls[n] {
			continue
		}
		out = append(out, "calls "+n)
	}
	// Go side: only the package's own C helpers and plain types.
	goPart := src[strings.Index(src, "import \"C\"")+len("import \"C\""):]
	goPart = commRe.ReplaceAllString(goPart, "")
	for _, m := range goCRe.FindAllStringSubmatch(goPart, -1) {
		if !strings.HasPrefix(m[1], "preen_") && !allowedCTypes[m[1]] {
			out = append(out, "Go uses C."+m[1])
		}
	}
	sort.Strings(out)
	return out
}

func TestReleaseGuard(t *testing.T) {
	src := sources(t)
	if len(src) < 6 {
		t.Fatal("the guard saw too few files")
	}
	for name, s := range src {
		if name == cgoFile {
			continue
		}
		for _, p := range relguard.Problems(name, s, rules) {
			t.Errorf("%s: %s", name, p)
		}
	}
	for _, p := range cProblems(string(src[cgoFile])) {
		t.Errorf("%s: %s", cgoFile, p)
	}
	// the cgo file may import only these
	for _, line := range strings.Split(string(src[cgoFile]), "\n") {
		l := strings.TrimSpace(line)
		if strings.HasPrefix(l, "\"") && strings.HasSuffix(l, "\"") {
			switch l {
			case `"errors"`, `"net/netip"`, `"unsafe"`:
			default:
				t.Errorf("%s: imports %s", cgoFile, l)
			}
		}
	}
}

// The check itself must catch what it is there for.
func TestCProblemsCatchesOtherCalls(t *testing.T) {
	bad := "package x\n/*\n#include <stdlib.h>\n#cgo LDFLAGS: -lfoo\nstatic int preen_a(void) { return connect(1, 0, 0) + socket(1, 2, 3) + system(\"x\"); }\n*/\nimport \"C\"\nfunc f() { C.system(nil) }\n"
	got := strings.Join(cProblems(bad), "|")
	for _, want := range []string{"calls connect", "calls socket", "calls system", "include <stdlib.h>", "cgo directive", "Go uses C.system"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %q", want, got)
		}
	}
	if p := cProblems("package x\n/* int a; */\nimport \"C\"\n"); len(p) != 0 {
		t.Errorf("clean source flagged: %v", p)
	}
}

func TestReleaseGuardCatchesParserFileWrites(t *testing.T) {
	bad := []byte("package netmon\nimport \"os\"\nfunc f() { os.WriteFile(\"x\", nil, 0o600) }\n")
	if len(relguard.Problems("x.go", bad, rules)) == 0 {
		t.Fatal("a write in a parser file was not caught")
	}
}
