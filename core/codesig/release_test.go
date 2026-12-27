//go:build !preentest

package codesig

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/iRavenIO/preen/core/relguard"
)

// The release guard of the package. Every file that is not a test is read. The
// package only reads: nothing in it may write, remove, rename, change an
// attribute, start a program or make a signature. The C files are read too:
// every function they call must be on one fixed list.

var rules = relguard.Rules{
	AllowedImports: map[string]bool{
		"C": true, "unsafe": true,
		// context: VerifyStrict can be cancelled.
		"context": true, "crypto/x509": true, "encoding/hex": true, "errors": true, "fmt": true,
		"path/filepath": true, "strings": true, "time": true,
		relguard.UnixPkg: true,
	},
	AllowSelectors: map[string]bool{},
}

// cgoFile is the only Go file that imports C and unsafe.
const cgoFile = "real_darwin.go"

// cFiles are the C and header files of the package.
var cFiles = []string{"codesig_darwin.c", "codesig_darwin.h"}

// allowedC are the only functions the C code calls or defines.
var allowedC = map[string]bool{
	// Security: open static code, check it, read its signing information, parse a requirement.
	"SecStaticCodeCreateWithPath": true, "SecStaticCodeCheckValidity": true,
	"SecCodeCopySigningInformation": true, "SecRequirementCreateWithString": true,
	"SecCertificateCopyData": true,
	// CoreFoundation: build a URL and a string, read values, release.
	"CFURLCreateFromFileSystemRepresentation": true, "CFStringCreateWithCString": true, "CFRelease": true,
	"CFDictionaryGetValue": true, "CFGetTypeID": true, "CFNumberGetTypeID": true, "CFNumberGetValue": true,
	"CFStringGetTypeID": true, "CFStringGetCString": true, "CFDataGetTypeID": true, "CFDataGetLength": true,
	"CFDataGetBytePtr": true, "CFArrayGetTypeID": true, "CFArrayGetCount": true, "CFArrayGetValueAtIndex": true,
	// The C library: memory and strings only.
	"memset": true, "memcpy": true, "strlen": true,
	// The package's own.
	"preen_codesig": true, "meets": true,
}

// allowedGoC are the names Go takes from C.
var allowedGoC = map[string]bool{
	"CString": true, "GoString": true, "GoBytes": true, "free": true, "int": true,
	"preen_sig": true, "preen_codesig": true,
	// The three modes of preen_codesig.
	"PREEN_QUICK": true, "PREEN_DEEP": true, "PREEN_STRICT": true,
}

var (
	cKeywords    = map[string]bool{"if": true, "for": true, "while": true, "switch": true, "return": true, "sizeof": true}
	cLineComment = regexp.MustCompile(`//[^\n]*`)
	cCall        = regexp.MustCompile(`\b([A-Za-z_][A-Za-z0-9_]*)\s*\(`)
	cInclude     = regexp.MustCompile(`#\s*include\s*[<"]([^>"]+)[>"]`)
)

// allowedIncludes are the only headers.
var allowedIncludes = map[string]bool{
	"Security/Security.h": true, "CoreFoundation/CoreFoundation.h": true, "string.h": true,
	"stdlib.h": true, "stddef.h": true, "codesig_darwin.h": true,
}

func goFiles(t *testing.T) map[string][]byte {
	t.Helper()
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	out := map[string][]byte{}
	for _, e := range entries {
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

func TestReleaseGoFilesOnlyRead(t *testing.T) {
	files := goFiles(t)
	if len(files) < 4 {
		t.Fatalf("the guard saw only %d files", len(files))
	}
	for name, src := range files {
		for _, p := range relguard.Problems(name, src, rules) {
			if name == cgoFile && (p == "imports C" || p == "imports unsafe") {
				continue
			}
			t.Errorf("%s: %s", name, p)
		}
		if name != cgoFile && strings.Contains(string(src), "\nimport \"C\"") {
			t.Errorf("%s imports C", name)
		}
	}
}

// The guard must see what it is for: bad sources fail it.
func TestTheGuardSeesWrites(t *testing.T) {
	for name, src := range map[string]string{
		"create":  "package p\nimport \"os\"\nfunc f(){ os.Create(\"x\") }\n",
		"rename":  "package p\nimport \"os\"\nfunc f(){ os.Rename(\"a\", \"b\") }\n",
		"chmod":   "package p\nimport \"os\"\nfunc f(){ os.Chmod(\"a\", 0) }\n",
		"exec":    "package p\nimport \"os/exec\"\nfunc f(){ exec.Command(\"codesign\") }\n",
		"xattr":   "package p\nimport \"golang.org/x/sys/unix\"\nfunc f(){ unix.Setxattr(\"a\", \"b\", nil, 0) }\n",
		"rmxattr": "package p\nimport \"golang.org/x/sys/unix\"\nfunc f(){ unix.Removexattr(\"a\", \"b\") }\n",
		"fxattr":  "package p\nimport \"golang.org/x/sys/unix\"\nfunc f(){ unix.Fsetxattr(1, \"b\", nil, 0) }\n",
		"openw":   "package p\nimport \"golang.org/x/sys/unix\"\nfunc f(){ unix.Open(\"a\", unix.O_RDWR, 0) }\n",
		"syscall": "package p\nimport \"syscall\"\nfunc f(){ syscall.Exec(\"a\", nil, nil) }\n",
	} {
		if len(relguard.Problems(name+".go", []byte(src), rules)) == 0 {
			t.Errorf("the guard accepts %s", name)
		}
	}
}

func cText(t *testing.T) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, n := range cFiles {
		b, err := os.ReadFile(n)
		if err != nil {
			t.Fatal(err)
		}
		out[n] = cLineComment.ReplaceAllString(string(b), "")
	}
	return out
}

func TestOnlyTheListedSourceFiles(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		switch strings.ToLower(filepath.Ext(e.Name())) {
		case ".c", ".h":
			found := false
			for _, n := range cFiles {
				found = found || n == e.Name()
			}
			if !found {
				t.Errorf("%s: a C file that the guard does not read", e.Name())
			}
		case ".m", ".mm", ".hpp", ".cc", ".cpp", ".s", ".swift":
			t.Errorf("%s: a source file the guard does not read", e.Name())
		}
	}
}

func TestCCodeUsesOnlyAllowedCalls(t *testing.T) {
	for name, c := range cText(t) {
		if len(c) < 100 {
			t.Fatalf("%s: the C text was not found", name)
		}
		if strings.Contains(c, "#cgo") {
			t.Errorf("%s: a #cgo line in a C file", name)
		}
		for _, m := range cInclude.FindAllStringSubmatch(c, -1) {
			if !allowedIncludes[m[1]] {
				t.Errorf("%s: includes %s", name, m[1])
			}
		}
		for _, m := range cCall.FindAllStringSubmatch(c, -1) {
			if !cKeywords[m[1]] && !allowedC[m[1]] {
				t.Errorf("%s: the C code names %s, which is not on the list", name, m[1])
			}
		}
	}
	// The Go side: every name taken from C, and the one #cgo line.
	src := goFiles(t)[cgoFile]
	f, err := parser.ParseFile(token.NewFileSet(), cgoFile, src, parser.ParseComments)
	if err != nil {
		t.Fatal(err)
	}
	ast.Inspect(f, func(n ast.Node) bool {
		if sel, ok := n.(*ast.SelectorExpr); ok {
			if id, ok := sel.X.(*ast.Ident); ok && id.Name == "C" && !allowedGoC[sel.Sel.Name] {
				t.Errorf("%s: Go takes C.%s, which is not on the list", cgoFile, sel.Sel.Name)
			}
		}
		return true
	})
	for _, line := range strings.Split(string(src), "\n") {
		if strings.HasPrefix(line, "#cgo") && strings.TrimSpace(line) != "#cgo LDFLAGS: -framework Security -framework CoreFoundation" {
			t.Errorf("%s: the #cgo line %q", cgoFile, line)
		}
	}
}

// The C code never changes an attribute, a signature or a file, and never
// names the signer or the assessment calls.
func TestCCodeNamesNoWriterCall(t *testing.T) {
	for name, c := range cText(t) {
		for _, bad := range []string{"xattr", "removexattr", "setxattr", "fsetxattr", "quarantine", "SecCodeSigner", "SecAssessment",
			"SecStaticCodeCreateWithPathAndAttributes", "open(", "write", "unlink", "rename", "chmod", "chown", "chflags",
			"system", "exec", "spawn", "fork", "popen", "dlopen", "getenv"} {
			if strings.Contains(c, bad) {
				t.Errorf("%s names %s", name, bad)
			}
		}
	}
}

// The check of the C list sees a bad call.
func TestTheCListSeesAWriter(t *testing.T) {
	bad := "int f(void) { return setxattr(\"a\", \"b\", 0, 0, 0, 0); }"
	seen := false
	for _, m := range cCall.FindAllStringSubmatch(bad, -1) {
		if !cKeywords[m[1]] && !allowedC[m[1]] {
			seen = true
		}
	}
	if !seen {
		t.Error("the C list accepts setxattr")
	}
}
