// Package relguard is the source check that the release guard tests of the
// packages that read files use. It parses a Go source file and lists what the
// file must not do: write, remove, rename or change a file, open one with a
// flag that is not a named read-only flag, read the environment, start a
// program, make a raw system call, use an import that is not on the package's
// list, or declare a setter for tests in a release build. It reads nothing
// itself and is used by tests only.
package relguard

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strconv"
	"strings"
)

// UnixPkg is the import path of golang.org/x/sys/unix.
const UnixPkg = "golang.org/x/sys/unix"

// Rules are the per-package parts of the check.
type Rules struct {
	// AllowedImports is every import a release file may have.
	AllowedImports map[string]bool
	// OnlyImport names, for an import path, the one file that may import it.
	OnlyImport map[string]string
	// OnlyIn names, for a call such as "unix.Open" written with its full
	// import path, the one file that may make it.
	OnlyIn map[string]string
	// AllowSelectors lists selectors of a banned package that are allowed,
	// written with the full import path, for example "syscall.Stat_t".
	AllowSelectors map[string]bool
}

var bannedCalls = map[string]bool{
	"os.Getenv": true, "os.Environ": true, "os.ExpandEnv": true, "os.Expand": true,
	"os.UserHomeDir": true, "os.Args": true, "os.Setenv": true, "os.Unsetenv": true, "os.LookupEnv": true,
	UnixPkg + ".Getenv": true, UnixPkg + ".Environ": true,
	"os.Remove": true, "os.RemoveAll": true, "os.Truncate": true, "os.WriteFile": true,
	"os.Create": true, "os.CreateTemp": true, "os.OpenFile": true, "os.Rename": true,
	"os.Link": true, "os.Symlink": true, "os.Mkdir": true, "os.MkdirAll": true, "os.MkdirTemp": true,
	"os.Chown": true, "os.Lchown": true, "os.Chmod": true, "os.Chtimes": true,
	"io/ioutil.WriteFile": true, "io/ioutil.TempFile": true, "io/ioutil.TempDir": true,
	UnixPkg + ".Unlink": true, UnixPkg + ".Unlinkat": true, UnixPkg + ".Rmdir": true, UnixPkg + ".Rename": true,
	UnixPkg + ".Renameat": true, UnixPkg + ".RenamexNp": true, UnixPkg + ".RenameatxNp": true,
	UnixPkg + ".Exchangedata": true, UnixPkg + ".Truncate": true, UnixPkg + ".Ftruncate": true,
	UnixPkg + ".Symlink": true, UnixPkg + ".Symlinkat": true, UnixPkg + ".Link": true, UnixPkg + ".Linkat": true,
	UnixPkg + ".Mkdir": true, UnixPkg + ".Mkdirat": true, UnixPkg + ".Mkfifo": true, UnixPkg + ".Mknod": true,
	UnixPkg + ".Chown": true, UnixPkg + ".Lchown": true, UnixPkg + ".Fchown": true, UnixPkg + ".Fchownat": true,
	UnixPkg + ".Chmod": true, UnixPkg + ".Fchmod": true, UnixPkg + ".Fchmodat": true, UnixPkg + ".Creat": true,
	UnixPkg + ".Clonefile": true, UnixPkg + ".Clonefileat": true, UnixPkg + ".Fclonefileat": true,
	UnixPkg + ".Copyfile": true, UnixPkg + ".Fcopyfile": true,
	UnixPkg + ".Write": true, UnixPkg + ".Pwrite": true, UnixPkg + ".Writev": true, UnixPkg + ".Pwritev": true,
	UnixPkg + ".Sendfile": true, UnixPkg + ".Unmount": true, UnixPkg + ".Mount": true,
	UnixPkg + ".Syscall": true, UnixPkg + ".Syscall6": true, UnixPkg + ".Syscall9": true,
	UnixPkg + ".RawSyscall": true, UnixPkg + ".RawSyscall6": true,
	UnixPkg + ".Exec": true, UnixPkg + ".ForkExec": true,
	UnixPkg + ".Setattrlist": true, UnixPkg + ".Chflags": true, UnixPkg + ".Fchflags": true,
	UnixPkg + ".Setxattr": true, UnixPkg + ".Fsetxattr": true,
	UnixPkg + ".Removexattr": true, UnixPkg + ".Fremovexattr": true, UnixPkg + ".Kill": true,
	UnixPkg + ".Setuid": true, UnixPkg + ".Seteuid": true, UnixPkg + ".Setgid": true,
	"os.StartProcess": true, "os.FindProcess": true,
}

var bannedPrefixes = []string{UnixPkg + ".Utimes", UnixPkg + ".Futimes", UnixPkg + ".Lutimes"}

// bannedPackages may not be used at all, whatever is called.
var bannedPackages = map[string]bool{"syscall": true}

var openCalls = map[string]int{UnixPkg + ".Open": 1, UnixPkg + ".Openat": 2}

// readFlags are the only flags an open may be built from.
var readFlags = map[string]bool{
	"O_RDONLY": true, "O_NOFOLLOW": true, "O_NOFOLLOW_ANY": true, "O_NONBLOCK": true, "O_CLOEXEC": true,
	"O_DIRECTORY": true,
}

var bannedMethods = map[string]bool{
	"Write": true, "WriteString": true, "WriteAt": true, "WriteTo": true, "ReadFrom": true, "Truncate": true,
	"Chmod": true, "Chown": true, "Chtimes": true, "Sync": true,
}

var bannedFlags = map[string]bool{
	"O_CREAT": true, "O_TRUNC": true, "O_WRONLY": true, "O_RDWR": true, "O_APPEND": true, "O_EXCL": true,
}

// bannedImports may not be imported by a release file, whatever the list.
var bannedImports = map[string]bool{
	"flag": true, "os/exec": true, "os/signal": true, "plugin": true, "unsafe": true, "C": true,
}

func local(imp *ast.ImportSpec) (name, path string) {
	p, _ := strconv.Unquote(imp.Path.Value)
	name = p[strings.LastIndex(p, "/")+1:]
	if imp.Name != nil {
		name = imp.Name.Name
	}
	return name, p
}

// Tagged says whether the source is built only for tests.
func Tagged(src []byte) bool { return strings.HasPrefix(string(src), "//go:build preentest\n") }

// Problems lists what the source file called name must not do under rules r.
// A file built only for tests is not checked, except that it is told apart.
func Problems(name string, src []byte, r Rules) []string {
	var out []string
	tagged := Tagged(src)
	f, err := parser.ParseFile(token.NewFileSet(), name, src, 0)
	if err != nil {
		return []string{err.Error()}
	}
	imports := map[string]string{}
	for _, imp := range f.Imports {
		l, p := local(imp)
		if l == "." {
			out = append(out, "dot import of "+p)
		}
		imports[l] = p
		if tagged {
			continue
		}
		if !r.AllowedImports[p] {
			out = append(out, "imports "+p+", which is not on the list")
		}
		if bannedImports[p] {
			out = append(out, "imports "+p)
		}
		if only, ok := r.OnlyImport[p]; ok && name != only {
			out = append(out, "imports "+p+" outside "+only)
		}
	}
	consts := fileConsts(f)
	called := map[*ast.SelectorExpr]bool{}
	ast.Inspect(f, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.FuncDecl:
			if strings.HasSuffix(x.Name.Name, "ForTest") && !tagged {
				out = append(out, "declares "+x.Name.Name+" without the preentest tag")
			}
		case *ast.SelectorExpr:
			if tagged {
				break
			}
			if bannedMethods[x.Sel.Name] {
				out = append(out, "uses a method named "+x.Sel.Name)
			}
			id, ok := x.X.(*ast.Ident)
			if !ok {
				break
			}
			if imports[id.Name] == UnixPkg && bannedFlags[x.Sel.Name] {
				out = append(out, "uses the flag "+x.Sel.Name)
			}
			full := imports[id.Name] + "." + x.Sel.Name
			if bannedCalls[full] || (bannedPackages[imports[id.Name]] && !r.AllowSelectors[full]) {
				out = append(out, "uses "+full)
			}
			for _, pre := range bannedPrefixes {
				if strings.HasPrefix(full, pre) {
					out = append(out, "uses "+full)
				}
			}
			if only, ok := r.OnlyIn[full]; ok && name != only {
				out = append(out, "uses "+full+" outside "+only)
			}
			if _, ok := openCalls[full]; ok && !called[x] {
				out = append(out, full+" is not called directly, so its open flags cannot be checked")
			}
		case *ast.CallExpr:
			if sel, ok := x.Fun.(*ast.SelectorExpr); ok && !tagged {
				called[sel] = true
				if id, ok := sel.X.(*ast.Ident); ok {
					full := imports[id.Name] + "." + sel.Sel.Name
					if at, ok := openCalls[full]; ok {
						if len(x.Args) <= at || !readOnlyFlags(x.Args[at], imports, consts, 0) {
							out = append(out, full+" with open flags that are not only named read-only flags")
						}
					}
				}
			}
		}
		return true
	})
	return out
}

func fileConsts(f *ast.File) map[string]ast.Expr {
	out := map[string]ast.Expr{}
	for _, d := range f.Decls {
		g, ok := d.(*ast.GenDecl)
		if !ok || g.Tok != token.CONST {
			continue
		}
		for _, s := range g.Specs {
			vs := s.(*ast.ValueSpec)
			if len(vs.Values) != len(vs.Names) {
				continue
			}
			for i, n := range vs.Names {
				out[n.Name] = vs.Values[i]
			}
		}
	}
	return out
}

func readOnlyFlags(e ast.Expr, imports map[string]string, consts map[string]ast.Expr, depth int) bool {
	if depth > 8 {
		return false
	}
	switch x := e.(type) {
	case *ast.ParenExpr:
		return readOnlyFlags(x.X, imports, consts, depth+1)
	case *ast.BinaryExpr:
		return x.Op == token.OR && readOnlyFlags(x.X, imports, consts, depth+1) &&
			readOnlyFlags(x.Y, imports, consts, depth+1)
	case *ast.SelectorExpr:
		id, ok := x.X.(*ast.Ident)
		return ok && imports[id.Name] == UnixPkg && readFlags[x.Sel.Name]
	case *ast.Ident:
		v, ok := consts[x.Name]
		return ok && readOnlyFlags(v, imports, consts, depth+1)
	}
	return false
}
