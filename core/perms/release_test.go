//go:build !preentest

package perms

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"gitlab.com/koushamad/preen/core/relguard"
)

// The release guard of the package. It reads the source of every file that is
// not a test and not built only for tests. Nothing in them may write, remove,
// rename or change a file, read the environment or the command line, or start
// a program except in the runner file named below.

// runnerFile is the one release file that may name package owner, and so the
// one place a program is started.
const runnerFile = "run_release.go"

var rules = relguard.Rules{
	AllowedImports: map[string]bool{
		"C": true, "unsafe": true,
		"bytes": true, "context": true, "errors": true, "fmt": true, "io": true, "io/fs": true, "os": true,
		"path/filepath": true, "regexp": true, "slices": true, "sort": true, "strconv": true, "strings": true,
		"sync": true, "time": true, "unicode": true, "unicode/utf8": true, "crypto/rand": true, "encoding/hex": true,
		relguard.UnixPkg:                            true,
		"gitlab.com/koushamad/preen/core/access":    true,
		"gitlab.com/koushamad/preen/core/apps":      true,
		"gitlab.com/koushamad/preen/core/catalogue": true,
		"gitlab.com/koushamad/preen/core/fsx":       true,
		"gitlab.com/koushamad/preen/core/owner":     true,
		"gitlab.com/koushamad/preen/core/paths":     true,
		"gitlab.com/koushamad/preen/core/progpath":  true,
		"gitlab.com/koushamad/preen/core/records":   true,
		"gitlab.com/koushamad/preen/core/startup":   true,
	},
	OnlyImport: map[string]string{
		"gitlab.com/koushamad/preen/core/owner": runnerFile,
	},
	AllowSelectors: map[string]bool{"syscall.Stat_t": true},
}

// cgoFiles are the only files that may import C and unsafe. Package relguard
// bans both; here each is allowed in these two files and nowhere else.
var cgoFiles = map[string]bool{"sqlite.go": true, "plists.go": true, "tccproc.go": true}

// dataFiles hold the words of the design's vocabulary: a row says how it is
// removed. They call nothing that removes.
var dataFiles = map[string]bool{"snapshot.go": true, "grant.go": true}

// bannedWords are names that a release file must not carry.
var bannedWords = []string{"remove", "delete", "unlink", "rename", "trash", "rmdir", "chmod", "chown"}

// writeWords are words of SQL that change a database. No string of a release
// file holds one as a word.
var writeWords = []string{"INSERT", "UPDATE", "DELETE", "CREATE", "DROP", "ALTER", "ATTACH", "VACUUM", "REPLACE", "REINDEX"}

func sourceFiles(t *testing.T) map[string][]byte {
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

func TestNothingThatChangesAnythingInRelease(t *testing.T) {
	files := sourceFiles(t)
	if len(files) < 10 {
		t.Fatalf("the guard saw only %d files", len(files))
	}
	for name, src := range files {
		for _, p := range relguard.Problems(name, src, rules) {
			if cgoFiles[name] && (p == "imports C" || p == "imports unsafe") {
				continue
			}
			t.Errorf("%s: %s", name, p)
		}
		if !cgoFiles[name] && !relguard.Tagged(src) && strings.Contains(string(src), "\nimport \"C\"") {
			t.Errorf("%s imports C", name)
		}
		if relguard.Tagged(src) {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), name, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.Ident:
				low := strings.ToLower(x.Name)
				for _, w := range bannedWords {
					if dataFiles[name] && w == "remove" {
						continue
					}
					if strings.Contains(low, w) {
						t.Errorf("%s: has the name %s", name, x.Name)
					}
				}
			case *ast.BasicLit:
				if x.Kind != token.STRING {
					return true
				}
				v, _ := strconv.Unquote(x.Value)
				for _, w := range strings.FieldsFunc(strings.ToUpper(v), func(r rune) bool { return r < 'A' || r > 'Z' }) {
					for _, bad := range writeWords {
						if w == bad {
							t.Errorf("%s: the string %s holds the SQL word %s", name, x.Value, bad)
						}
					}
				}
			}
			return true
		})
	}
}

// The C code of the package opens a database for reading and nothing else, and
// no release file selects a column that the design does not list.
func TestDatabaseIsOpenedReadOnly(t *testing.T) {
	src := string(sourceFiles(t)["sqlite.go"])
	if !strings.Contains(src, "SQLITE_OPEN_READONLY") || !strings.Contains(src, "SQLITE_OPEN_NOFOLLOW") {
		t.Error("the database is not opened read only with no follow")
	}
	for name, s := range sourceFiles(t) {
		if relguard.Tagged(s) {
			continue
		}
		for _, bad := range []string{"SQLITE_OPEN_READWRITE", "SQLITE_OPEN_CREATE", "sqlite3_exec", "sqlite3_open(", "sqlite3_backup", "sqlite3_deserialize"} {
			if strings.Contains(string(s), bad) {
				t.Errorf("%s names %s", name, bad)
			}
		}
		for _, col := range []string{"csreq", "indirect_object_code_identity", "boot_uuid"} {
			if strings.Contains(string(s), col) {
				t.Errorf("%s names the column %s", name, col)
			}
		}
	}
}

// The programs are started in the runner file, which names owner, and nowhere
// else; the check of the argument list stands before the step that starts the
// program; and the only programs are the three of the table.
func TestOneProgramInOneFile(t *testing.T) {
	files := sourceFiles(t)
	runner, ok := files[runnerFile]
	if !ok {
		t.Fatalf("%s is missing", runnerFile)
	}
	for _, want := range []string{"owner.Run(", "owner.Resolve(", "return runCommand(ctx, id, startProgram)", "return runReset(ctx, service, id, startProgram)"} {
		if !strings.Contains(string(runner), want) {
			t.Errorf("the runner file does not hold %q", want)
		}
	}
	check, ok := files["runner.go"]
	if !ok {
		t.Fatal("runner.go is missing")
	}
	body := string(check)
	i := strings.Index(body, "func runCommand(")
	if i < 0 {
		t.Fatal("runCommand is missing")
	}
	body = body[i:]
	v, st := strings.Index(body, "vetCommand(id, args)"), strings.Index(body, "start(ctx")
	if v < 0 || st < 0 || v > st {
		t.Error("runCommand does not check with vetCommand before it starts the program")
	}
	body = string(check)
	j := strings.Index(body, "func runReset(")
	if j < 0 {
		t.Fatal("runReset is missing")
	}
	body = body[j:]
	v, st = strings.Index(body, "vetReset(args)"), strings.Index(body, "start(ctx")
	if v < 0 || st < 0 || v > st {
		t.Error("runReset does not check with vetReset before it starts the program")
	}
	// The one program that changes state is named once, as one constant, and its
	// argument list is built in one place.
	if strings.Count(string(check), `"/usr/bin/tccutil"`) != 1 || strings.Count(string(check), `[]string{"reset", service, id}`) != 1 {
		t.Error("tccutil's path or its argument list is not named exactly once in runner.go")
	}
	for name, src := range files {
		if name != "runner.go" && (strings.Contains(string(src), `/usr/bin/tccutil`) || strings.Contains(string(src), `[]string{"reset"`)) && !relguard.Tagged(src) {
			t.Errorf("%s names the reset program or its verb outside runner.go", name)
		}
	}
	// Every absolute path to a program is in runner.go.
	for name, src := range files {
		if relguard.Tagged(src) || name == "runner.go" {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), name, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			if b, ok := n.(*ast.BasicLit); ok && b.Kind == token.STRING {
				v, _ := strconv.Unquote(b.Value)
				for _, bin := range []string{"/usr/bin/", "/usr/sbin/", "/bin/", "/sbin/"} {
					if strings.HasPrefix(v, bin) && !strings.Contains(v, ":") {
						t.Errorf("%s names a program path %s", name, v)
					}
				}
			}
			return true
		})
	}
	if len(cmdForms) != 3 {
		t.Errorf("%d programs in the table", len(cmdForms))
	}
	for id, f := range cmdForms {
		switch f.Binary {
		case "/usr/bin/systemextensionsctl", "/usr/sbin/scutil", "/usr/bin/profiles":
		default:
			t.Errorf("%s: program %s is not one of the three", id, f.Binary)
		}
	}
}

// The package holds no source file other than Go beside the cgo comments: a C,
// header or assembly file would escape the guard above.
func TestNoSourceOtherThanGo(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		switch strings.ToLower(filepath.Ext(e.Name())) {
		case ".c", ".m", ".mm", ".h", ".hpp", ".cc", ".cpp", ".s", ".swift":
			t.Errorf("%s: a source file other than Go in the package", e.Name())
		}
	}
}

// The C of the two cgo files is read too. Every function it calls and every
// name Go takes from C must be on a fixed list; the word PRAGMA stays out of
// the C and out of every string but the two fixed statements; and the calls
// that load code or open the schema for writing are named nowhere.
var allowedC = map[string]bool{
	// SQLite: open read only, read, close.
	"sqlite3_open_v2": true, "sqlite3_db_config": true, "sqlite3_close": true, "sqlite3_interrupt": true,
	"sqlite3_extended_errcode": true, "sqlite3_prepare_v2": true, "sqlite3_column_count": true,
	"sqlite3_step": true, "sqlite3_finalize": true, "sqlite3_column_type": true, "sqlite3_column_int64": true,
	"sqlite3_column_bytes": true, "sqlite3_column_text": true,
	// CoreFoundation: parse in memory, read values, release.
	"CFDataCreate": true, "CFPropertyListCreateWithData": true, "CFRelease": true, "CFGetTypeID": true,
	"CFStringGetTypeID": true, "CFStringGetLength": true, "CFStringGetMaximumSizeForEncoding": true,
	"CFStringGetBytes": true, "CFRangeMake": true, "CFDictionaryGetTypeID": true, "CFDictionaryGetCount": true,
	"CFDictionaryGetKeysAndValues": true, "CFDictionaryGetValue": true, "CFArrayGetTypeID": true,
	"CFArrayGetCount": true, "CFArrayGetValueAtIndex": true, "CFBooleanGetTypeID": true, "CFBooleanGetValue": true,
	"CFSTR": true,
	// The C library: memory and one search.
	"malloc": true, "calloc": true, "free": true, "memchr": true, "memset": true, "memcpy": true, "strnlen": true,
	// libproc: the processes of one user, one process's path and parent, its open files.
	"proc_listpids": true, "proc_pidinfo": true, "proc_pidpath": true, "proc_pidfdinfo": true,
	// The package's own C functions.
	"preen_open": true, "preen_defend": true, "preen_copy_string": true, "preen_free_ids": true, "preen_entries": true,
	"preen_pids": true, "preen_proc": true, "preen_fds": true,
}

// allowedGoC are the names Go takes from C.
var allowedGoC = map[string]bool{
	"sqlite3": true, "sqlite3_stmt": true, "CString": true, "GoString": true, "GoStringN": true, "free": true,
	"char": true, "int": true, "uint": true, "long": true, "UInt8": true, "schar": true,
	"preen_open": true, "preen_defend": true, "preen_entries": true, "preen_free_ids": true,
	"preen_pids": true, "preen_proc": true, "preen_fds": true,
	"sqlite3_close": true, "sqlite3_interrupt": true, "sqlite3_extended_errcode": true, "sqlite3_prepare_v2": true,
	"sqlite3_column_count": true, "sqlite3_step": true, "sqlite3_finalize": true, "sqlite3_column_type": true,
	"sqlite3_column_int64": true, "sqlite3_column_bytes": true, "sqlite3_column_text": true,
	"SQLITE_OK": true, "SQLITE_ROW": true, "SQLITE_DONE": true, "SQLITE_INTEGER": true, "SQLITE_FLOAT": true,
	"SQLITE_TEXT": true, "SQLITE_BLOB": true,
}

var (
	cKeywords    = map[string]bool{"if": true, "for": true, "while": true, "switch": true, "return": true, "sizeof": true}
	cLineComment = regexp.MustCompile(`//[^\n]*`)
	cCall        = regexp.MustCompile(`\b([A-Za-z_][A-Za-z0-9_]*)\s*\(`)
	cDefined     = regexp.MustCompile(`static\s+[A-Za-z_][A-Za-z0-9_ \*]*?\b(preen_[a-z_]+)\s*\(`)
)

// fixedPragmas are the only strings of a release file that hold PRAGMA.
var fixedPragmas = map[string]bool{"PRAGMA query_only = 1": true, "PRAGMA table_info(access)": true}

func cPreamble(t *testing.T, name string, src []byte) string {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), name, src, parser.ParseComments)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range f.Decls {
		g, ok := d.(*ast.GenDecl)
		if !ok || g.Tok != token.IMPORT {
			continue
		}
		for _, sp := range g.Specs {
			if is := sp.(*ast.ImportSpec); is.Path.Value == `"C"` && g.Doc != nil {
				return g.Doc.Text()
			}
		}
	}
	return ""
}

func TestCCodeUsesOnlyAllowedCalls(t *testing.T) {
	files := sourceFiles(t)
	for name := range cgoFiles {
		src, ok := files[name]
		if !ok {
			t.Fatalf("%s is missing", name)
		}
		c := cPreamble(t, name, src)
		if len(c) < 200 {
			t.Fatalf("%s: the C preamble was not found", name)
		}
		c = cLineComment.ReplaceAllString(c, "")
		low := strings.ToLower(c)
		for _, bad := range []string{"pragma", "load_extension", "writable_schema", "sqlite3_exec", "sqlite3_enable_load_extension"} {
			if strings.Contains(low, bad) {
				t.Errorf("%s: the C code names %s", name, bad)
			}
		}
		defined := map[string]bool{}
		for _, m := range cDefined.FindAllStringSubmatch(c, -1) {
			defined[m[1]] = true
		}
		for d := range defined {
			if !allowedC[d] {
				t.Errorf("%s: defines %s, which is not on the list", name, d)
			}
		}
		for _, m := range cCall.FindAllStringSubmatch(c, -1) {
			if !cKeywords[m[1]] && !allowedC[m[1]] {
				t.Errorf("%s: the C code calls %s, which is not on the list", name, m[1])
			}
		}
		// Go side: every name taken from C.
		f, _ := parser.ParseFile(token.NewFileSet(), name, src, 0)
		ast.Inspect(f, func(n ast.Node) bool {
			if sel, ok := n.(*ast.SelectorExpr); ok {
				if id, ok := sel.X.(*ast.Ident); ok && id.Name == "C" && !allowedGoC[sel.Sel.Name] {
					t.Errorf("%s: Go takes C.%s, which is not on the list", name, sel.Sel.Name)
				}
			}
			return true
		})
	}
}

func TestPragmaAndExtensionTextStaysOut(t *testing.T) {
	for name, src := range sourceFiles(t) {
		if relguard.Tagged(src) {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), name, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			if b, ok := n.(*ast.BasicLit); ok && b.Kind == token.STRING {
				v, _ := strconv.Unquote(b.Value)
				low := strings.ToLower(v)
				if strings.Contains(low, "load_extension") || strings.Contains(low, "writable_schema") {
					t.Errorf("%s: the string %s names a call that is banned", name, b.Value)
				}
				if strings.Contains(low, "pragma") && !fixedPragmas[v] {
					// The statement table joins parts: look at the parts below.
					if !strings.HasPrefix(v, "PRAGMA ") || !(strings.Contains(v, "query_only = 1") || strings.Contains(v, "table_info(access)")) {
						t.Errorf("%s: the string %s holds PRAGMA outside the fixed statements", name, b.Value)
					}
				}
			}
			return true
		})
	}
	// The statement table holds exactly the two fixed pragmas and no other.
	src := string(sourceFiles(t)["sqlite.go"])
	if n := strings.Count(src, "PRAGMA"); n != 2 {
		t.Errorf("sqlite.go holds PRAGMA %d times, want 2", n)
	}
}
