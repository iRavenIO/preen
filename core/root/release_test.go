//go:build !preentest

package root

import (
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// The release guard of the package. It reads every source file, whatever its
// build tag, and refuses what would let the root engine delete, run a program
// of its own choosing, read the environment beyond SUDO_UID and SUDO_USER, or carry a test
// setter into a release build.

const (
	seamFile      = "seams_release.go"
	launchctlFile = "launchctl_release.go"
	daemonFile    = "daemon.go"
	handleFile    = "handle.go"
	walkFile      = "walk.go"
	buildFile     = "build.go"
	aclFile       = "acl.go"
	runnerFile    = "runner.go"
	pfctlFile     = "pfctl_release.go"
	scutilFile    = "scutil_release.go"
)

// launchctlWords are the verbs of launchctl that the root engine uses and the
// name of the system domain. No string of a release file is one, except in the
// one file that builds argument lists.
var launchctlWords = map[string]bool{
	"bootout": true, "print": true, "disable": true, "enable": true, "bootstrap": true,
	"print-disabled": true, "system": true, "gui": true,
}

const unixPkg = "golang.org/x/sys/unix"

// bannedCalls may not appear in any file of the package.
var bannedCalls = map[string]bool{
	"os.Getenv": true, "os.Environ": true, "os.ExpandEnv": true, "os.Expand": true,
	"os.UserHomeDir": true, "os.Args": true, "os.Setenv": true,
	"syscall.Getenv": true, "syscall.Environ": true,
	unixPkg + ".Getenv": true, unixPkg + ".Environ": true,
	// Nothing is ever deleted, created, written, copied or truncated.
	"os.Remove": true, "os.RemoveAll": true, "os.Truncate": true, "os.WriteFile": true,
	"os.Create": true, "os.CreateTemp": true, "os.OpenFile": true, "os.Rename": true,
	"os.Link": true, "os.Symlink": true, "os.Mkdir": true, "os.MkdirAll": true, "os.MkdirTemp": true,
	"os.Chown": true, "os.Lchown": true, "os.Chmod": true, "os.Chtimes": true,
	unixPkg + ".Unlink": true, unixPkg + ".Unlinkat": true, unixPkg + ".Rmdir": true, unixPkg + ".Rename": true,
	unixPkg + ".Exchangedata": true, unixPkg + ".Truncate": true, unixPkg + ".Ftruncate": true,
	unixPkg + ".Symlink": true, unixPkg + ".Symlinkat": true, unixPkg + ".Link": true, unixPkg + ".Linkat": true,
	unixPkg + ".Mkdir": true, unixPkg + ".Mkdirat": true, unixPkg + ".Mkfifo": true, unixPkg + ".Mknod": true,
	unixPkg + ".Chown": true, unixPkg + ".Lchown": true, unixPkg + ".Fchownat": true,
	unixPkg + ".Chmod": true, unixPkg + ".Fchmodat": true,
	unixPkg + ".Clonefile": true, unixPkg + ".Clonefileat": true, unixPkg + ".Fclonefileat": true,
	unixPkg + ".Copyfile": true, unixPkg + ".Fcopyfile": true,
	unixPkg + ".Write": true, unixPkg + ".Pwrite": true, unixPkg + ".Unmount": true, unixPkg + ".Mount": true,
	unixPkg + ".Syscall": true, unixPkg + ".Syscall6": true, unixPkg + ".Syscall9": true,
	unixPkg + ".RawSyscall": true, unixPkg + ".RawSyscall6": true,
	unixPkg + ".Exec": true, unixPkg + ".ForkExec": true,
	// Nothing changes a file's flags, times or extended attributes, and no
	// signal is sent.
	unixPkg + ".Setattrlist": true, unixPkg + ".Chflags": true, unixPkg + ".Fchflags": true,
	unixPkg + ".Setxattr": true, unixPkg + ".Fsetxattr": true,
	unixPkg + ".Removexattr": true, unixPkg + ".Fremovexattr": true, unixPkg + ".Kill": true,
	"os.StartProcess": true, "os.FindProcess": true,
}

// bannedPrefixes ban every call of the package whose name starts with one of
// these: the calls that set the times of a file.
var bannedPrefixes = []string{unixPkg + ".Utimes", unixPkg + ".Futimes", unixPkg + ".Lutimes"}

// bannedPackages may not be used at all, whatever is called.
var bannedPackages = map[string]bool{"syscall": true}

// openCalls are the opening calls and the place of their flags argument.
var openCalls = map[string]int{unixPkg + ".Open": 1, unixPkg + ".Openat": 2}

// readFlags are the only flags an open may be built from: none of them can
// create, write or truncate.
var readFlags = map[string]bool{
	"O_RDONLY": true, "O_NOFOLLOW": true, "O_NOFOLLOW_ANY": true, "O_NONBLOCK": true, "O_CLOEXEC": true,
	"O_DIRECTORY": true,
}

// onlyIn names, for each call that the package needs, the one file that may
// make it.
var onlyIn = map[string]string{
	unixPkg + ".Open":        handleFile,
	unixPkg + ".Openat":      handleFile,
	unixPkg + ".Fchown":      handleFile,
	unixPkg + ".Fchmod":      handleFile,
	unixPkg + ".Renameat":    handleFile,
	unixPkg + ".RenameatxNp": handleFile,
	unixPkg + ".RenamexNp":   handleFile,
	"os.LookupEnv":           seamFile,
	"os.NewFile":             handleFile,
}

// fileMay says whether the file may make a call that onlyIn gives to only. The
// calls of handle.go are also made in walk.go, the file of the walks of the
// mover, and in build.go, the file of Restore's copy, and nowhere else.
func fileMay(name, only string) bool {
	return name == only || (only == handleFile && (name == walkFile || name == buildFile))
}

// createIn names, for each call that creates, writes, changes the owner or the
// times of an entry, or unlinks, the functions of build.go that may make it, and
// no other function of the package. Names with a dot are methods: the type, then
// the method.
var createIn = map[string][]string{
	unixPkg + ".Mkdirat":   {"openOwnFolder", "openStaging", "builder.folder"},
	unixPkg + ".Symlinkat": {"builder.link"},
	unixPkg + ".Write":     {"writeAll"},
	unixPkg + ".Fchownat":  {"realChownLinkAt"},
	unixPkg + ".Futimes":   {"setRecorded"},
	unixPkg + ".Unlinkat":  {unlinkOnlyIn},
}

const (
	unlinkCall    = unixPkg + ".Unlinkat"
	unlinkOnlyIn  = "clearStaging"
	createFlagSet = "O_CLOEXEC|O_CREAT|O_EXCL|O_NOFOLLOW|O_WRONLY"
	// createOnlyIn is the one function whose open may create, and whose hash
	// writer may be written to; hashFile also writes to its hash.
	createOnlyIn = "builder.file"
	hashOnlyIn   = "hashFile"
)

// buildFlags are the flags of an open that creates, allowed in build.go only, and
// there only as exactly the set createFlagSet, in the call of createOnlyIn.
var buildFlags = map[string]bool{"O_CREAT": true, "O_EXCL": true, "O_WRONLY": true}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// mayCall says whether the file may make a call that createIn lists, inside the
// function fn.
func mayCall(name, fn, full string) bool {
	fns, ok := createIn[full]
	return ok && name == buildFile && contains(fns, fn)
}

// hashWrite says whether the method call x.Write is the write to the hash: the
// variable h, in the function that hashes (hashFile) or in the one copy function.
func hashWrite(name string, x *ast.SelectorExpr, fn string) bool {
	id, ok := x.X.(*ast.Ident)
	return name == buildFile && x.Sel.Name == "Write" && ok && id.Name == "h" && (fn == hashOnlyIn || fn == createOnlyIn)
}

// guardedRefs names the creating, writing and owner-changing helpers and
// seams, and the files that may name each of them (any use of the name, not
// only a call). An unlisted file that names one is refused: a helper reached
// from another file is a way round the checks of the function it is meant to be
// used from.
var guardedRefs = map[string][]string{
	// build.go: everything that makes, writes or unlinks in the staging folder.
	"openOwnFolder": {buildFile, "restore.go"}, "writeAll": {buildFile, "restore.go"},
	"setRecorded": {buildFile, "restore.go"}, "chownLinkAt": {buildFile, "restore.go"},
	"realChownLinkAt": {buildFile, "restore.go"}, "clearStaging": {buildFile, "restore.go"},
	"openStaging": {buildFile, "restore.go"}, "newBuilder": {buildFile, "restore.go"},
	"builder": {buildFile, "restore.go"}, "staging": {buildFile, "restore.go"},
	"createFlags": {buildFile},
	// The seams of the change of owner and mode, and the access list calls.
	"chownFd": {walkFile, buildFile}, "chmodFd": {walkFile, buildFile},
	"clearACLFd": {walkFile}, "clearACL": {aclFile, walkFile, handleFile}, "hasACL": {aclFile, buildFile},
}

// cIncludes are the only directives of the C code of acl.go, and its whole text
// is aclPreamble: the comment above import "C", as the go tool hands it to cgo.
var cIncludes = map[string]bool{
	"#include <sys/types.h>": true, "#include <sys/acl.h>": true, "#include <errno.h>": true,
	"#include <bsm/audit.h>": true, "#include <membership.h>": true,
}

const aclPreamble = `#include <sys/types.h>
#include <sys/acl.h>
#include <errno.h>
#include <bsm/audit.h>
#include <membership.h>

static int preen_clear_acl(int fd) {
	acl_t empty = acl_init(0);
	if (empty == NULL) {
		return -1;
	}
	int r = acl_set_fd_np(fd, empty, ACL_TYPE_EXTENDED);
	int saved = errno;
	acl_free(empty);
	errno = saved;
	return r;
}

static int preen_acl_entries(int fd) {
	acl_t list = acl_get_fd_np(fd, ACL_TYPE_EXTENDED);
	if (list == NULL) {
		if (errno == ENOENT) {
			return 0;
		}
		return -1;
	}
	acl_entry_t entry;
	int r = acl_get_entry(list, ACL_FIRST_ENTRY, &entry);
	int saved = errno;
	acl_free(list);
	errno = saved;
	if (r == 0) {
		return 1;
	}
	return 0;
}

static int preen_acl_allows(int fd) {
	acl_t list = acl_get_fd_np(fd, ACL_TYPE_EXTENDED);
	if (list == NULL) {
		if (errno == ENOENT) {
			return 0;
		}
		return -1;
	}
	acl_entry_t entry;
	int found = 0;
	for (int id = ACL_FIRST_ENTRY; found == 0 && acl_get_entry(list, id, &entry) == 0; id = ACL_NEXT_ENTRY) {
		acl_tag_t tag;
		if (acl_get_tag_type(entry, &tag) != 0) {
			found = -1;
		} else if (tag == ACL_EXTENDED_ALLOW) {
			found = 1;
		}
	}
	int saved = errno;
	acl_free(list);
	errno = saved;
	return found;
}

static int preen_audit_uid(unsigned int *out) {
	au_id_t id = AU_DEFAUDITID;
	if (getauid(&id) != 0) {
		return -1;
	}
	if (id == AU_DEFAUDITID) {
		return 1;
	}
	*out = (unsigned int)id;
	return 0;
}

static int preen_check_membership(unsigned int uid, unsigned int gid, int *is_member) {
	uuid_t user;
	uuid_t group;
	int r = mbr_uid_to_uuid((uid_t)uid, user);
	if (r != 0) {
		return r;
	}
	r = mbr_gid_to_uuid((gid_t)gid, group);
	if (r != 0) {
		return r;
	}
	return mbr_check_membership(user, group, is_member);
}
`

// cPreambleProblems says what is wrong with the C code of acl.go. Its text must
// be exactly aclPreamble; the messages for a #cgo line, a #define or an include
// that is not in the list say why, since each of them is a way to link or
// run something the Go code never names.
func cPreambleProblems(pre string) []string {
	var out []string
	for _, line := range strings.Split(pre, "\n") {
		t := strings.TrimSpace(line)
		if !strings.HasPrefix(t, "#") || cIncludes[t] {
			continue
		}
		d := strings.TrimSpace(strings.TrimPrefix(t, "#"))
		switch {
		case strings.HasPrefix(d, "cgo"):
			out = append(out, "the C code has a #cgo line ("+t+"), which can link a library or framework")
		case strings.HasPrefix(d, "define"), strings.HasPrefix(d, "undef"):
			out = append(out, "the C code has a #define or #undef ("+t+"), which can rename one call to another")
		case strings.HasPrefix(d, "include"), strings.HasPrefix(d, "import"):
			out = append(out, "the C code includes more than the five headers ("+t+")")
		default:
			out = append(out, "the C code has a preprocessor line ("+t+")")
		}
	}
	if pre != aclPreamble {
		out = append(out, "the C code of "+aclFile+" is not the fixed text the guard expects")
	}
	return out
}

// funcName is the name of a function declaration for the guard: the name, or
// the type and the name for a method.
func funcName(fd *ast.FuncDecl) string {
	if fd.Recv == nil || len(fd.Recv.List) == 0 {
		return fd.Name.Name
	}
	t := fd.Recv.List[0].Type
	if st, ok := t.(*ast.StarExpr); ok {
		t = st.X
	}
	if id, ok := t.(*ast.Ident); ok {
		return id.Name + "." + fd.Name.Name
	}
	return "?." + fd.Name.Name
}

// cAllowed are the only names of C that the Go side may use.
var cAllowed = map[string]bool{"preen_clear_acl": true, "preen_acl_entries": true, "preen_acl_allows": true, "int": true,
	"preen_audit_uid": true, "preen_check_membership": true, "uint": true}

// bannedMethods are method names that write, whatever they are called on.
var bannedMethods = map[string]bool{
	"Write": true, "WriteString": true, "WriteAt": true, "Truncate": true,
	"Chmod": true, "Chown": true, "Chtimes": true,
}

// bannedFlags are open flags that create, write or truncate.
var bannedFlags = map[string]bool{
	"O_CREAT": true, "O_TRUNC": true, "O_WRONLY": true, "O_RDWR": true, "O_APPEND": true, "O_EXCL": true,
}

// allowedImports are every import the package may have. A new one is a
// conscious step: it is added here.
var allowedImports = map[string]bool{
	// net/netip only parses addresses (pfctl.go reads the tables of pf); it
	// opens nothing.
	"net/netip": true,
	"C":         true, "context": true, "crypto/rand": true, "crypto/sha256": true, "encoding/hex": true, "encoding/json": true, "errors": true, "fmt": true, "io": true, "os": true, "os/user": true,
	"path/filepath": true, "sort": true, "strconv": true, "strings": true, "sync": true, "time": true,
	unixPkg:                               true,
	"github.com/iRavenIO/preen/core/apps": true,
	"github.com/iRavenIO/preen/core/catalogue": true,
	"github.com/iRavenIO/preen/core/codesig":   true,
	"github.com/iRavenIO/preen/core/memory":    true,
	"github.com/iRavenIO/preen/core/owner":     true,
	"github.com/iRavenIO/preen/core/launchd":   true,
	"github.com/iRavenIO/preen/core/maintain":  true,
	"github.com/iRavenIO/preen/core/paths":     true,
	"github.com/iRavenIO/preen/core/progpath":  true,
	"github.com/iRavenIO/preen/core/procs":     true,
	"github.com/iRavenIO/preen/core/records":   true,
	"github.com/iRavenIO/preen/core/startup":   true,
	"github.com/iRavenIO/preen/core/wifi":      true,
}

const startupPkg = "github.com/iRavenIO/preen/core/startup"

// allowedStartup are the only names of package startup the root engine may
// use: the pure rules of the list and the words of its locks. The functions of
// package startup that change anything, or list, are not among them.
var allowedStartup = map[string]bool{
	"ParseDaemonKeys": true, "ParseDisabledOverrides": true, "SystemProgram": true, "JudgeDaemon": true,
	"DaemonFacts": true, "DaemonJudgement": true, "WalkAncestors": true, "ParseDaemonRun": true,
	"ReasonApple": true, "ReasonPreen": true, "ReasonProtected": true, "ReasonIndexUnsure": true,
	// Two pure rules: which programs are interpreters, and how sentences are joined.
	"IsInterpreter": true, "Sentences": true, "JudgeProgram": true, "AgentLoaded": true,
	// The rows of the two system folders: read only, in startuprows.go
	// and nowhere else.
	"SystemRows": true, "Person": true, "Row": true, "ChangeAdministrator": true,
}

// bannedStartup are named, so that the message says why.
var bannedStartup = map[string]bool{"Remove": true, "Disable": true, "Enable": true, "Take": true}

func importLocal(imp *ast.ImportSpec) (local, path string) {
	p, _ := strconv.Unquote(imp.Path.Value)
	local = p[strings.LastIndex(p, "/")+1:]
	if imp.Name != nil {
		local = imp.Name.Name
	}
	return local, p
}

// problems lists what a source file of the package must not do.
func problems(name string, src []byte) []string {
	var out []string
	tagged := strings.HasPrefix(string(src), "//go:build preentest\n")
	f, err := parser.ParseFile(token.NewFileSet(), name, src, parser.ParseComments)
	if err != nil {
		return []string{err.Error()}
	}
	if !tagged {
		for _, cg := range f.Comments {
			for _, c := range cg.List {
				for _, bad := range []string{"//export ", "//go:linkname", "//go:cgo"} {
					if strings.HasPrefix(c.Text, bad) {
						out = append(out, "has the directive "+strings.TrimSpace(bad))
					}
				}
			}
		}
	}
	imports := map[string]string{}
	for _, imp := range f.Imports {
		local, p := importLocal(imp)
		if local == "." {
			out = append(out, "dot import of "+p)
		}
		imports[local] = p
		if !tagged && !allowedImports[p] {
			out = append(out, "imports "+p+", which is not on the list")
		}
		if p == "C" && !tagged {
			if name != aclFile {
				out = append(out, "imports C outside "+aclFile)
			} else {
				out = append(out, cPreambleProblems(cGroup(f, imp))...)
			}
		}
		switch {
		case p == "flag", p == "os/exec", p == "os/signal", p == "plugin", p == "unsafe":
			if !tagged {
				out = append(out, "imports "+p)
			}
		case p == "github.com/iRavenIO/preen/core/owner" && name != launchctlFile && name != pfctlFile && name != scutilFile && !tagged:
			out = append(out, "imports owner outside "+launchctlFile+", "+pfctlFile+" and "+scutilFile)
		case p == "github.com/iRavenIO/preen/core/procs" && name != seamFile && !tagged:
			out = append(out, "imports procs outside "+seamFile)
		// Package wifi runs system tools itself, so one file may reach it.
		case p == "github.com/iRavenIO/preen/core/wifi" && name != "wifi.go" && !tagged:
			out = append(out, "imports wifi outside wifi.go")
		// Package maintain runs system tools too.
		case p == "github.com/iRavenIO/preen/core/maintain" && name != "maintain.go" && !tagged:
			out = append(out, "imports maintain outside maintain.go")
		}
	}
	consts := fileConsts(f)
	// funcAt names the function a position is in.
	type span struct {
		from, to token.Pos
		name     string
	}
	var spans []span
	for _, d := range f.Decls {
		if fd, ok := d.(*ast.FuncDecl); ok {
			spans = append(spans, span{fd.Pos(), fd.End(), funcName(fd)})
		}
	}
	funcAt := func(p token.Pos) string {
		for _, s := range spans {
			if p >= s.from && p < s.to {
				return s.name
			}
		}
		return ""
	}
	// called holds the selectors that are the function of a call. The walk
	// meets a call before its function, so the set is filled in time.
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
			id, ok := x.X.(*ast.Ident)
			// A function of package unix is judged by the lists of calls below,
			// not by its name as a method.
			pkgUnix := ok && imports[id.Name] == unixPkg
			if bannedMethods[x.Sel.Name] && !pkgUnix && !hashWrite(name, x, funcAt(x.Pos())) {
				out = append(out, "uses a method named "+x.Sel.Name)
			}
			if !ok {
				break
			}
			if imports[id.Name] == startupPkg {
				switch {
				case bannedStartup[x.Sel.Name]:
					out = append(out, "uses startup."+x.Sel.Name+", which changes things")
				case !allowedStartup[x.Sel.Name]:
					out = append(out, "uses startup."+x.Sel.Name+", which is not on the list")
				}
			}
			if imports[id.Name] == unixPkg && bannedFlags[x.Sel.Name] && !(name == buildFile && buildFlags[x.Sel.Name]) {
				out = append(out, "uses the flag "+x.Sel.Name)
			}
			full := imports[id.Name] + "." + x.Sel.Name
			if imports[id.Name] == "C" && !cAllowed[x.Sel.Name] {
				out = append(out, "uses C."+x.Sel.Name)
			}
			may := mayCall(name, funcAt(x.Pos()), full)
			if (bannedCalls[full] && !may) || bannedPackages[imports[id.Name]] {
				out = append(out, "uses "+full)
			}
			if _, listed := createIn[full]; listed && !may && !bannedCalls[full] {
				out = append(out, "uses "+full)
			}
			for _, pre := range bannedPrefixes {
				if strings.HasPrefix(full, pre) && !may {
					out = append(out, "uses "+full)
				}
			}
			if only, ok := onlyIn[full]; ok && !fileMay(name, only) {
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
						okFlags := len(x.Args) > at && readOnlyFlags(x.Args[at], imports, consts, 0)
						if !okFlags && name == buildFile && len(x.Args) > at && full == unixPkg+".Openat" && funcAt(x.Pos()) == createOnlyIn {
							okFlags = flagSet(x.Args[at], imports, consts) == createFlagSet
						}
						if !okFlags {
							out = append(out, full+" with open flags that are not only named read-only flags")
						}
					}
				}
			}
			if sel, ok := x.Fun.(*ast.SelectorExpr); ok && !tagged {
				if id, ok := sel.X.(*ast.Ident); ok && imports[id.Name] == "os" && sel.Sel.Name == "LookupEnv" {
					if len(x.Args) != 1 {
						out = append(out, "LookupEnv with other than one argument")
					} else if b, ok := x.Args[0].(*ast.BasicLit); !ok || (b.Value != `"SUDO_UID"` && b.Value != `"SUDO_USER"`) {
						out = append(out, "LookupEnv of something other than SUDO_UID or SUDO_USER")
					}
				}
			}
		case *ast.BasicLit:
			if x.Kind != token.STRING || tagged {
				break
			}
			v, _ := strconv.Unquote(x.Value)
			if strings.Contains(v, "/launchctl") && name != daemonFile && name != launchctlFile {
				out = append(out, fmt.Sprintf("string %q names launchctl outside %s", v, daemonFile))
			}
			if name != daemonFile && launchctlWords[strings.ToLower(v)] {
				out = append(out, fmt.Sprintf("string %q is a word of launchctl outside %s", v, daemonFile))
			}
			if name != launchctlFile && strings.Contains(v, "PATH=") {
				out = append(out, "sets an environment outside "+launchctlFile)
			}
		}
		return true
	})
	return out
}

// fileConsts maps each constant of the file that has its own value to that
// value.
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

// cGroup is the comment right above the import of C: cgo's preamble, whether
// it is on the import line or on its own import declaration.
func cGroup(f *ast.File, imp *ast.ImportSpec) string {
	if imp.Doc != nil {
		return imp.Doc.Text()
	}
	for _, d := range f.Decls {
		g, ok := d.(*ast.GenDecl)
		if !ok || g.Tok != token.IMPORT {
			continue
		}
		for _, s := range g.Specs {
			if s == imp && g.Doc != nil {
				return g.Doc.Text()
			}
		}
	}
	return ""
}

// flagSet is the set of named flags of package unix that e joins with "|",
// directly or through constants of the file, sorted and joined with "|"; "" for
// anything else (a number, a variable, another operator).
func flagSet(e ast.Expr, imports map[string]string, consts map[string]ast.Expr) string {
	set := map[string]bool{}
	var walk func(e ast.Expr, depth int) bool
	walk = func(e ast.Expr, depth int) bool {
		if depth > 8 {
			return false
		}
		switch x := e.(type) {
		case *ast.ParenExpr:
			return walk(x.X, depth+1)
		case *ast.BinaryExpr:
			return x.Op == token.OR && walk(x.X, depth+1) && walk(x.Y, depth+1)
		case *ast.SelectorExpr:
			id, ok := x.X.(*ast.Ident)
			if !ok || imports[id.Name] != unixPkg {
				return false
			}
			set[x.Sel.Name] = true
			return true
		case *ast.Ident:
			v, ok := consts[x.Name]
			return ok && walk(v, depth+1)
		}
		return false
	}
	if !walk(e, 0) {
		return ""
	}
	names := make([]string, 0, len(set))
	for n := range set {
		names = append(names, n)
	}
	sort.Strings(names)
	return strings.Join(names, "|")
}

// readOnlyFlags says whether e is built only from the named read-only flags
// of package unix, joined with "|", directly or through constants of the file
// that are built the same way. A number, a variable or another operator is
// refused.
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
		return ok && imports[id.Name] == unixPkg && readFlags[x.Sel.Name]
	case *ast.Ident:
		v, ok := consts[x.Name]
		return ok && readOnlyFlags(v, imports, consts, depth+1)
	}
	return false
}

// refusedExts are the extensions of files in the package folder that the go
// tool would build or link besides Go: C, C++, Objective C, assembly, Fortran,
// Swift, headers and object files (.syso). None may be there.
var refusedExts = map[string]bool{
	".c": true, ".m": true, ".mm": true, ".h": true, ".hpp": true, ".cc": true, ".cpp": true, ".s": true, ".swift": true,
	".syso": true, ".cxx": true, ".sx": true, ".f": true, ".for": true,
}

// readSources reads every Go source file of the folder that is not a test file,
// whatever its build tag, and lists the files that are not Go source and are
// refused.
func readSources(dir string) (map[string][]byte, []string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, []string{err.Error()}
	}
	out := map[string][]byte{}
	var problems []string
	for _, e := range entries {
		name := e.Name()
		if refusedExts[strings.ToLower(filepath.Ext(name))] {
			problems = append(problems, name+": a source file other than Go in the package")
		}
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			problems = append(problems, err.Error())
			continue
		}
		out[name] = src
	}
	return out, problems
}

// referenceProblems lists every use of a guarded name (guardedRefs), in any
// form, in a file that may not name it: a call, a function value, a package
// variable set to it.
func referenceProblems(src map[string][]byte) []string {
	var out []string
	names := make([]string, 0, len(src))
	for n := range src {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, name := range names {
		if strings.HasPrefix(string(src[name]), "//go:build preentest\n") {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), name, src[name], 0)
		if err != nil {
			out = append(out, name+": "+err.Error())
			continue
		}
		ast.Inspect(f, func(n ast.Node) bool {
			if id, ok := n.(*ast.Ident); ok {
				if files, guarded := guardedRefs[id.Name]; guarded && !contains(files, name) {
					out = append(out, fmt.Sprintf("%s: names %s, which only %s may", name, id.Name, strings.Join(files, " and ")))
				}
			}
			return true
		})
	}
	return out
}

// folderProblems is the whole guard on one folder: the files that are not Go,
// each source file, and the references to the guarded names across them.
func folderProblems(dir string) []string {
	src, out := readSources(dir)
	names := make([]string, 0, len(src))
	for n := range src {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		for _, p := range problems(n, src[n]) {
			out = append(out, n+": "+p)
		}
	}
	return append(out, referenceProblems(src)...)
}

func sources(t *testing.T) map[string][]byte {
	t.Helper()
	out, errs := readSources(".")
	for _, e := range errs {
		if !strings.Contains(e, "a source file other than Go") {
			t.Fatal(e)
		}
	}
	return out
}

func TestReleaseGuard(t *testing.T) {
	if n := len(sources(t)); n < 8 {
		t.Fatalf("the guard saw only %d files", n)
	}
	for _, p := range folderProblems(".") {
		t.Error(p)
	}
}

// The seam file of a release build has no setter, and every seam setter is in
// a file built only for tests.
func TestSeamFilesAreSplitByTag(t *testing.T) {
	src := sources(t)
	if !strings.HasPrefix(string(src[seamFile]), "//go:build !preentest\n") {
		t.Errorf("%s is not release only", seamFile)
	}
	if !strings.HasPrefix(string(src["seams_test_tag.go"]), "//go:build preentest\n") {
		t.Error("seams_test_tag.go is not test only")
	}
	if strings.Contains(string(src[seamFile]), "ForTest") {
		t.Errorf("%s holds a setter", seamFile)
	}
}

// The moments a test build can act at are empty functions in a release build.
func TestReleaseHooksDoNothing(t *testing.T) {
	f, err := parser.ParseFile(token.NewFileSet(), seamFile, sources(t)[seamFile], 0)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{"beforeMove": true, "afterEntryStat": true, "afterEntryOpen": true, "afterItemMoved": true, "beforeLoad": true,
		"beforeRename": true, "restoreStep": true}
	for _, d := range f.Decls {
		fd, ok := d.(*ast.FuncDecl)
		if !ok || !want[fd.Name.Name] {
			continue
		}
		delete(want, fd.Name.Name)
		if fd.Body == nil || len(fd.Body.List) != 0 || fd.Type.Results != nil {
			t.Errorf("%s does something in a release build", fd.Name.Name)
		}
	}
	for name := range want {
		t.Errorf("%s is missing from %s", name, seamFile)
	}
}

// realReadTests are the test files of a release build besides this one. Each
// only reads, and only what belongs to the account the test runs as:
// groups_real_test.go asks the user database for that account's own groups.
var realReadTests = map[string]bool{"groups_real_test.go": true}

// Every test file but this one and the named read-only ones is built only for
// tests, so a plain go test changes nothing and reaches nothing of anyone else.
func TestOtherTestsAreTagged(t *testing.T) {
	entries, _ := os.ReadDir(".")
	for _, e := range entries {
		n := e.Name()
		if !strings.HasSuffix(n, "_test.go") || n == "release_test.go" {
			continue
		}
		b, _ := os.ReadFile(n)
		if realReadTests[n] {
			if !strings.HasPrefix(string(b), "//go:build !preentest\n") {
				t.Errorf("%s must be built only without the preentest tag", n)
			}
			continue
		}
		if !strings.HasPrefix(string(b), "//go:build preentest\n") {
			t.Errorf("%s is not built only with the preentest tag", n)
		}
	}
}

// The launchctl path is named once, as the constant, and the one command is a
// call of owner.Run with it.
func TestLaunchctlNamedOnce(t *testing.T) {
	n := 0
	for name, s := range sources(t) {
		if strings.HasPrefix(string(s), "//go:build preentest\n") {
			continue
		}
		n += strings.Count(string(s), `"/bin/launchctl"`)
		if name != daemonFile && strings.Contains(string(s), `"/bin/`) {
			t.Errorf("%s names a program", name)
		}
	}
	if n != 1 {
		t.Errorf("launchctl is named %d times, want 1", n)
	}
}

// The guard must see what it is meant to see.
func TestGuardSeesEachBannedThing(t *testing.T) {
	bad := map[string]string{
		"os.Getenv":           `package p; import "os"; var _ = os.Getenv("X")`,
		"other LookupEnv":     `package p; import "os"; var _, _ = os.LookupEnv("HOME")`,
		"LookupEnv elsewhere": `package p; import "os"; var _, _ = os.LookupEnv("SUDO_UID")`,
		"flag":                `package p; import "flag"; var _ = flag.Args`,
		"os/exec":             `package p; import "os/exec"; var _ = exec.Command`,
		"remove":              `package p; import "os"; var _ = os.Remove`,
		"removeall":           `package p; import o "os"; var _ = o.RemoveAll`,
		"unlinkat":            `package p; import "golang.org/x/sys/unix"; var _ = unix.Unlinkat`,
		"rmdir":               `package p; import "golang.org/x/sys/unix"; var _ = unix.Rmdir`,
		"rename":              `package p; import "os"; var _ = os.Rename`,
		"renameat":            `package p; import "golang.org/x/sys/unix"; var _ = unix.Renameat`,
		"setter":              "package p\nfunc SetXForTest() {}\n",
		"launchctl text":      `package p; var _ = "/bin/launchctl"`,
		"env line":            `package p; var _ = "PATH=/bin"`,
		"owner":               `package p; import "github.com/iRavenIO/preen/core/owner"; var _ = owner.Run`,
		"procs":               `package p; import "github.com/iRavenIO/preen/core/procs"; var _ = procs.SnapshotAll`,
		"wifi":                `package p; import "github.com/iRavenIO/preen/core/wifi"; var _ = wifi.Forget`,
		"maintain":            `package p; import "github.com/iRavenIO/preen/core/maintain"; var _ = maintain.FlushDNS`,
	}
	for name, src := range bad {
		if len(problems("other.go", []byte(src))) == 0 {
			t.Errorf("%s: not seen", name)
		}
	}
	// The allowed shapes pass where they belong.
	for _, name := range []string{"SUDO_UID", "SUDO_USER"} {
		if p := problems(seamFile, []byte(`package p; import "os"; var _, _ = os.LookupEnv("`+name+`")`)); len(p) != 0 {
			t.Errorf("%s refused: %v", name, p)
		}
	}
	for _, call := range []string{"RenameatxNp", "Fchown", "Fchmod", "Fstat"} {
		if p := problems(handleFile, []byte(`package p; import "golang.org/x/sys/unix"; var _ = unix.`+call)); len(p) != 0 {
			t.Errorf("%s in handle.go refused: %v", call, p)
		}
	}
	// Open and Openat pass in handle.go when they are called with flags built
	// only from the named read-only flags, directly or through a constant.
	okOpen := `package p
import "golang.org/x/sys/unix"
const dirFlags = unix.O_NOFOLLOW_ANY | unix.O_DIRECTORY | unix.O_RDONLY | unix.O_CLOEXEC
func f() {
	unix.Open("/x", dirFlags, 0)
	unix.Openat(3, "x", unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	unix.Openat(3, ".", (dirFlags|unix.O_NONBLOCK), 0)
}
`
	if p := problems(handleFile, []byte(okOpen)); len(p) != 0 {
		t.Errorf("Open and Openat with named read-only flags refused: %v", p)
	}
}

// The guard must see each of these, and say so by name: a call reached
// through a dot import or an alias, open flags that are not named read-only
// flags, calls that change a file's flags, times or extended attributes, a
// signal, and any use of the syscall package.
func TestGuardSeesImportTricksFlagsAndMetadata(t *testing.T) {
	const u = `import "golang.org/x/sys/unix"; `
	const ua = `import ux "golang.org/x/sys/unix"; `
	cases := []struct{ name, file, src, want string }{
		{"dot import of unix", "other.go", `package p; import . "golang.org/x/sys/unix"; var _ = Unlinkat`, "dot import"},
		{"dot import of os", "other.go", `package p; import . "os"; var _ = Remove`, "dot import"},
		{"dot import of syscall", "other.go", `package p; import . "syscall"; var _ = Kill`, "dot import"},
		{"aliased unix", "other.go", `package p; ` + ua + `var _ = ux.Unlinkat`, "uses " + unixPkg + ".Unlinkat"},
		{"aliased syscall", "other.go", `package p; import sc "syscall"; var _ = sc.Getpid`, "uses syscall.Getpid"},
		{"syscall call", "other.go", `package p; import "syscall"; var _ = syscall.Kill`, "uses syscall.Kill"},
		{"Setattrlist", "other.go", `package p; ` + u + `var _ = unix.Setattrlist`, "Setattrlist"},
		{"Chflags", "other.go", `package p; ` + u + `var _ = unix.Chflags`, "Chflags"},
		{"Fchflags", "other.go", `package p; ` + ua + `var _ = ux.Fchflags`, "Fchflags"},
		{"Utimes", "other.go", `package p; ` + u + `var _ = unix.Utimes`, "Utimes"},
		{"UtimesNano", "other.go", `package p; ` + u + `var _ = unix.UtimesNano`, "UtimesNano"},
		{"UtimesNanoAt", "other.go", `package p; ` + u + `var _ = unix.UtimesNanoAt`, "UtimesNanoAt"},
		{"Futimes", "other.go", `package p; ` + u + `var _ = unix.Futimes`, "Futimes"},
		{"Setxattr", "other.go", `package p; ` + u + `var _ = unix.Setxattr`, "Setxattr"},
		{"Fsetxattr", "other.go", `package p; ` + u + `var _ = unix.Fsetxattr`, "Fsetxattr"},
		{"Removexattr", "other.go", `package p; ` + u + `var _ = unix.Removexattr`, "Removexattr"},
		{"Fremovexattr", "other.go", `package p; ` + u + `var _ = unix.Fremovexattr`, "Fremovexattr"},
		{"Kill", "other.go", `package p; ` + u + `var _ = unix.Kill`, "uses " + unixPkg + ".Kill"},
		{"Fchflags in handle.go", handleFile, `package p; ` + u + `var _ = unix.Fchflags`, "Fchflags"},
		{"numeric flags", handleFile, `package p; ` + u + `func f() { unix.Openat(3, "x", 0x200|0x1, 0o644) }`, "open flags"},
		{"numeric Open flags", handleFile, `package p; ` + u + `func f() { unix.Open("/x", 0x601, 0o644) }`, "open flags"},
		{"one numeric part", handleFile, `package p; ` + u + `func f() { unix.Openat(3, "x", unix.O_RDONLY|1, 0) }`, "open flags"},
		{"a numeric constant", handleFile, `package p; ` + u + `const fl = 0x201; func f() { unix.Open("/x", fl, 0) }`, "open flags"},
		{"a variable", handleFile, `package p; ` + u + `var fl = unix.O_RDONLY; func f() { unix.Open("/x", fl, 0) }`, "open flags"},
		{"a flag not on the list", handleFile, `package p; ` + u + `func f() { unix.Openat(3, "x", unix.O_RDONLY|unix.O_EXLOCK, 0) }`, "open flags"},
		{"another operator", handleFile, `package p; ` + u + `func f() { unix.Openat(3, "x", unix.O_RDONLY+unix.O_CLOEXEC, 0) }`, "open flags"},
		{"aliased numeric flags", handleFile, `package p; ` + ua + `func f() { ux.Openat(3, "x", 0x202, 0) }`, "open flags"},
		{"Openat as a value", handleFile, `package p; ` + u + `var f = unix.Openat`, "not called directly"},
		{"Open as a value", handleFile, `package p; ` + u + `var f = unix.Open`, "not called directly"},
	}
	for _, c := range cases {
		got := problems(c.file, []byte(c.src))
		if !strings.Contains(strings.Join(got, "\n"), c.want) {
			t.Errorf("%s: want a problem with %q, got %q", c.name, c.want, got)
		}
	}
	if p := problems("x_test_tag.go", []byte("//go:build preentest\n\npackage p\nfunc SetXForTest() {}\n")); len(p) != 0 {
		t.Errorf("tagged setter refused: %v", p)
	}
}

// The one program is started through bootoutArgs and printArgs, which check the
// label, and the release file never builds an argument list of its own.
func TestLaunchctlFileUsesTheCheckedArguments(t *testing.T) {
	b, err := os.ReadFile(launchctlFile)
	if err != nil {
		t.Fatal(err)
	}
	src := string(b)
	for _, want := range []string{"bootoutArgs(label)", "printArgs(label)"} {
		if strings.Count(src, want) != 1 {
			t.Errorf("%s: %s is not called exactly once", launchctlFile, want)
		}
	}
	for _, bad := range []string{"systemDomain", `"bootout"`, `"print"`} {
		if strings.Contains(src, bad) {
			t.Errorf("%s builds an argument list itself (%s)", launchctlFile, bad)
		}
	}
	if n := strings.Count(src, "bootoutAgentArgs(p.UID(), label)"); n != 1 {
		t.Errorf("%s: bootoutAgentArgs(p.UID(), label) is called %d times, want once", launchctlFile, n)
	}
	if n := strings.Count(src, "launchctlRun("); n != 3 { // the definition and the two callers
		t.Errorf("%s: launchctlRun is used %d times, want 3", launchctlFile, n)
	}
	// The form of the graphical domain goes through its own runner, which is
	// vetted for the user id of the person, and is called from one place.
	if n := strings.Count(src, "launchctlRunAgent("); n != 2 { // the definition and its caller
		t.Errorf("%s: launchctlRunAgent is used %d times, want 2", launchctlFile, n)
	}
}

// rootSeams are the seams that say which user a file or folder must belong to.
var rootSeams = map[string]bool{"plistOwner": true, "folderOwner": true, "programOwner": true, "stagingOwner": true}

// The seam of a release build gives the user a launch daemon's plist must belong
// to as root, and no other.
func TestReleasePlistOwnerIsRoot(t *testing.T) {
	f, err := parser.ParseFile(token.NewFileSet(), seamFile, sources(t)[seamFile], 0)
	if err != nil {
		t.Fatal(err)
	}
	found := 0
	for _, d := range f.Decls {
		fd, ok := d.(*ast.FuncDecl)
		if !ok || !rootSeams[fd.Name.Name] {
			continue
		}
		found++
		if fd.Body == nil || len(fd.Body.List) != 1 {
			t.Fatal(fd.Name.Name + " does more than answer")
		}
		ret, ok := fd.Body.List[0].(*ast.ReturnStmt)
		if !ok || len(ret.Results) != 1 {
			t.Fatal(fd.Name.Name + " does not return one value")
		}
		if lit, ok := ret.Results[0].(*ast.BasicLit); !ok || lit.Value != "0" {
			t.Error(fd.Name.Name + " does not answer 0 (root)")
		}
	}
	if found != len(rootSeams) {
		t.Errorf("%d of the %d owner seams are in %s", found, len(rootSeams), seamFile)
	}
}

// recorder is a stand-in for the step that starts launchctl. It records the
// lists it is given and starts nothing.
type recorder struct{ got [][]string }

func (r *recorder) start(_ context.Context, args []string) (runOutput, error) {
	r.got = append(r.got, append([]string(nil), args...))
	return runOutput{Stdout: "ran"}, nil
}

const lab = "com.example.daemon"

// The runner hands the program step a list that passed the check, once, and a list that did not pass
// never reaches it. Nothing here starts launchctl: the step is a recorder.
func TestTheRunnerChecksBeforeItStarts(t *testing.T) {
	all := [][]string{
		{"bootout", "system/" + lab}, {"print", "system/" + lab}, {"disable", "system/" + lab},
		{"enable", "system/" + lab}, {"bootstrap", "system", "/Library/LaunchDaemons/" + lab + ".plist"},
		{"print-disabled", "system"},
	}
	for _, a := range all {
		r := &recorder{}
		if _, err := runVetted(context.Background(), callerEnable|callerDisable|callerStop, a, r.start); err == nil || len(r.got) != 0 {
			t.Errorf("an unknown caller ran %v", a)
		}
	}
	// Each caller runs its own forms and the reads, and no other form reaches
	// the step that starts the program.
	own := map[caller][]string{
		callerStop:    {"bootout", "print"},
		callerDisable: {"disable", "bootout", "print", "print-disabled"},
		callerEnable:  {"enable", "bootstrap", "print", "print-disabled"},
	}
	for c, verbs := range own {
		for _, a := range all {
			r := &recorder{}
			_, err := runVetted(context.Background(), c, a, r.start)
			want := false
			for _, v := range verbs {
				want = want || v == a[0]
			}
			if want && (err != nil || len(r.got) != 1 || strings.Join(r.got[0], " ") != strings.Join(a, " ")) {
				t.Errorf("caller %d, %v: %v %v", c, a, r.got, err)
			}
			if !want && (err == nil || len(r.got) != 0) {
				t.Errorf("caller %d ran %v: %v %v", c, a, r.got, err)
			}
		}
	}
	bad := [][]string{
		nil, {"help"}, {"list"}, {"print"}, {"print", "system"}, {"print-disabled"}, {"print-disabled", "system/" + lab},
		{"print-disabled", "gui/501"}, {"disable", "gui/501/" + lab}, {"enable", "gui/501/" + lab}, {"disable", "system"},
		{"disable", "system/"}, {"disable", "system/a.b"}, {"disable", "system/" + lab, "extra"}, {"bootout", "gui/501/" + lab},
		{"bootout", "system"}, {"kickstart", "system/" + lab}, {"kill", "9", "system/" + lab}, {"load", "/Library/LaunchDaemons/" + lab + ".plist"},
		{"unload", "/Library/LaunchDaemons/" + lab + ".plist"}, {"remove", lab}, {"bootstrap", "gui/501", "/Library/LaunchDaemons/" + lab + ".plist"},
		{"bootstrap", "system"}, {"bootstrap", "system", "/tmp/" + lab + ".plist"},
		{"bootstrap", "system", "/Library/LaunchAgents/" + lab + ".plist"},
		{"bootstrap", "system", "/Library/LaunchDaemons/../../tmp/" + lab + ".plist"},
		{"bootstrap", "system", "/Library/LaunchDaemons/sub/" + lab + ".plist"},
		{"bootstrap", "system", "/Library/LaunchDaemons/" + lab},
		{"bootstrap", "system", "/Library/LaunchDaemons/.plist"},
		{"bootstrap", "system", "/Library/LaunchDaemons/a b.c.d.plist"},
		{"bootstrap", "system", "/Library/LaunchDaemons/" + lab + ".plist", "extra"},
		{"disable", "system/a b.c.d"}, {"disable", "system/" + lab + "\n"},
	}
	for _, a := range bad {
		r := &recorder{}
		if _, err := runVetted(context.Background(), callerDisable, a, r.start); err == nil || len(r.got) != 0 {
			t.Errorf("%q: err %v, the step was called with %v", a, err, r.got)
		}
	}
}

// runForm builds each form from the label alone and hands it to the step, and a label that fails the
// rule never reaches it.
func TestEachFormIsBuiltFromTheLabelAlone(t *testing.T) {
	want := map[daemonForm]string{
		formDisable:       "disable system/" + lab,
		formEnable:        "enable system/" + lab,
		formBootstrap:     "bootstrap system /Library/LaunchDaemons/" + lab + ".plist",
		formPrintDisabled: "print-disabled system",
	}
	callers := map[daemonForm]caller{formDisable: callerDisable, formEnable: callerEnable, formBootstrap: callerEnable, formPrintDisabled: callerDisable}
	for f, line := range want {
		r := &recorder{}
		if _, err := runForm(context.Background(), callers[f], f, lab, r.start); err != nil || len(r.got) != 1 || strings.Join(r.got[0], " ") != line {
			t.Errorf("form %d: %v %v, want %q", f, r.got, err, line)
		}
	}
	for _, f := range []daemonForm{formDisable, formEnable, formBootstrap} {
		for _, l := range []string{"", "a.b", "com.x.y/../z", "com.x.y z", "system/com.x.y", "../com.x.y"} {
			r := &recorder{}
			if _, err := runForm(context.Background(), callers[f], f, l, r.start); err == nil || len(r.got) != 0 {
				t.Errorf("form %d with %q: %v %v", f, l, r.got, err)
			}
		}
	}
	r := &recorder{}
	if _, err := runForm(context.Background(), callerDisable, daemonForm(99), lab, r.start); err == nil || len(r.got) != 0 {
		t.Error("an unknown form was run")
	}
}

// The check stands before the step that starts the program, in the runner, and the release file starts
// launchctl only through the runner.
func TestTheCheckStandsBeforeTheStart(t *testing.T) {
	src := sources(t)
	body := string(src[runnerFile])
	i := strings.Index(body, "func runVetted(")
	if i < 0 {
		t.Fatal("runVetted is missing")
	}
	body = body[i:]
	v, st := strings.Index(body, "vetArgs(c, args)"), strings.Index(body, "start(ctx")
	if v < 0 || st < 0 || v > st {
		t.Error("runVetted does not check with vetArgs before it starts the program")
	}
	// The form of the graphical domain is vetted before it starts, and for the
	// person's own user id.
	rb := string(src[runnerFile])
	ai := strings.Index(rb, "func runVettedAgent(")
	if ai < 0 {
		t.Fatal("runVettedAgent is missing")
	}
	rb = rb[ai:]
	if av, as := strings.Index(rb, "vetAgentArgs(c, uid, args)"), strings.Index(rb, "start(ctx"); av < 0 || as < 0 || av > as {
		t.Error("runVettedAgent does not check with vetAgentArgs before it starts the program")
	}
	if strings.Contains(string(src[runnerFile]), "core/owner") {
		t.Error("the runner imports owner")
	}
	rel := string(src[launchctlFile])
	for _, want := range []string{"return runVetted(ctx, c, args, startLaunchctl)", "return runForm(ctx, c, f, label, startLaunchctl)",
		"return runVettedAgent(ctx, c, uid, args, startLaunchctl)"} {
		if strings.Count(rel, want) != 1 {
			t.Errorf("%s: %q is not there exactly once", launchctlFile, want)
		}
	}
	n := 0
	for _, line := range strings.Split(rel, "\n") {
		if !strings.HasPrefix(strings.TrimSpace(line), "//") {
			n += strings.Count(line, "startLaunchctl")
		}
	}
	if n != 4 { // three uses and the definition
		t.Errorf("%s: startLaunchctl is named %d times outside comments, want 4", launchctlFile, n)
	}
	for name, s := range src {
		if name == launchctlFile || strings.HasPrefix(string(s), "//go:build preentest\n") {
			continue
		}
		if strings.Contains(string(s), "startLaunchctl") || strings.Contains(string(s), "launchctlRun(") ||
			(name != pfctlFile && name != scutilFile && strings.Contains(string(s), "owner.Run")) {
			t.Errorf("%s starts or names the program step", name)
		}
	}
}

// pfctl is started in one release file, by one call of owner.Run after the argument check and the
// check of the sealed program, and pfctlStart is called only from Pfctl.Run, after vetPfctlArgs.
func TestPfctlCheckStandsBeforeTheStart(t *testing.T) {
	src := sources(t)
	rel := string(src[pfctlFile])
	i := strings.Index(rel, "func pfctlStart(")
	if i < 0 {
		t.Fatal("pfctlStart is missing")
	}
	body := rel[i:]
	v, s, r := strings.Index(body, "vetPfctlArgs(args)"), strings.Index(body, "vetSealedBinary(pfctlBinary)"), strings.Index(body, "owner.Run(")
	if v < 0 || s < 0 || r < 0 || v > r || s > r {
		t.Errorf("%s: the checks do not stand before owner.Run", pfctlFile)
	}
	if strings.Count(rel, "owner.Run(") != 1 || !strings.Contains(rel, "[]string{}, pfctlTimeout, owner.LogLimit)") {
		t.Errorf("%s: not one owner.Run with an empty environment, the timeout and the log limit", pfctlFile)
	}
	run := string(src["pfctl.go"])
	j := strings.Index(run, "func (Pfctl) Run(")
	if j < 0 {
		t.Fatal("Pfctl.Run is missing")
	}
	run = run[j:]
	if v, st := strings.Index(run, "vetPfctlArgs(args)"), strings.Index(run, "pfctlStart("); v < 0 || st < 0 || v > st {
		t.Error("Pfctl.Run does not check with vetPfctlArgs before it starts pfctl")
	}
	n := 0
	for name, s := range src {
		if strings.HasPrefix(string(s), "//go:build preentest\n") || name == pfctlFile {
			continue
		}
		n += strings.Count(string(s), "pfctlStart(")
	}
	if n != 1 {
		t.Errorf("pfctlStart is called %d times outside its definition, want 1", n)
	}
}

// Only the file that builds argument lists names a verb of launchctl or the system domain.
func TestOnlyTheArgumentFileNamesTheVerbs(t *testing.T) {
	for _, w := range []string{"disable", "enable", "bootstrap", "bootout", "print", "print-disabled", "system", "System", "gui"} {
		src := []byte(`package p; var v = "` + w + `"`)
		if len(problems("switch.go", src)) == 0 || len(problems(launchctlFile, src)) == 0 || len(problems(seamFile, src)) == 0 {
			t.Errorf("%q is not seen outside %s", w, daemonFile)
		}
		if p := problems(daemonFile, src); len(p) != 0 {
			t.Errorf("%q in %s: %v", w, daemonFile, p)
		}
	}
	if p := problems("switch.go", []byte(`package p; var v = "system-root"`)); len(p) != 0 {
		t.Errorf("an unrelated word is reported: %v", p)
	}
}

// The guard lets root use only the listed names of package startup, and names each of the four that
// change things; trash, the file writers of fsx and owner outside the one runner file are refused too.
func TestGuardLimitsWhatRootUsesOfStartup(t *testing.T) {
	const imp = `import "github.com/iRavenIO/preen/core/startup"; `
	for _, name := range []string{"Remove", "Disable", "Enable", "Take"} {
		if got := problems("switch.go", []byte(`package p; `+imp+`var _ = startup.`+name)); !strings.Contains(strings.Join(got, "\n"), "which changes things") {
			t.Errorf("startup.%s is not seen: %v", name, got)
		}
	}
	for _, name := range []string{"Snapshot", "Result", "Logger", "ErrLog", "SetKeepClockForTest", "Notes"} {
		if got := problems("switch.go", []byte(`package p; `+imp+`var _ = startup.`+name)); !strings.Contains(strings.Join(got, "\n"), "not on the list") {
			t.Errorf("startup.%s is not seen: %v", name, got)
		}
	}
	for name := range allowedStartup {
		if got := problems("switch.go", []byte(`package p; `+imp+`var _ = startup.`+name)); len(got) != 0 {
			t.Errorf("startup.%s is refused: %v", name, got)
		}
	}
	if got := problems("switch.go", []byte(`package p; import st "github.com/iRavenIO/preen/core/startup"; var _ = st.Remove`)); len(got) == 0 {
		t.Error("an alias hides startup.Remove")
	}
	for name, src := range map[string]string{
		"trash":                `package p; import "github.com/iRavenIO/preen/core/trash"; var _ = trash.Default`,
		"fsx":                  `package p; import "github.com/iRavenIO/preen/core/fsx"; var _ = fsx.Open`,
		"owner":                `package p; import "github.com/iRavenIO/preen/core/owner"; var _ = owner.Run`,
		"an import not listed": `package p; import "github.com/iRavenIO/preen/core/executor"; var _ = 1`,
	} {
		if len(problems("switch.go", []byte(src))) == 0 {
			t.Errorf("%s is not seen", name)
		}
	}
	for _, f := range []string{launchctlFile, pfctlFile, scutilFile} {
		if p := problems(f, []byte(`package p; import "github.com/iRavenIO/preen/core/owner"; var _ = owner.Run`)); len(p) != 0 {
			t.Errorf("the runner file %s is refused: %v", f, p)
		}
	}
	// What the root files really use is on the list.
	for name, s := range sources(t) {
		if strings.HasPrefix(string(s), "//go:build preentest\n") {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), name, s, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			if x, ok := n.(*ast.SelectorExpr); ok {
				if id, ok := x.X.(*ast.Ident); ok && id.Name == "startup" && !allowedStartup[x.Sel.Name] {
					t.Errorf("%s uses startup.%s", name, x.Sel.Name)
				}
			}
			return true
		})
	}
}

// Every name on the list is used, so that the list does not grow beyond need.
func TestEveryAllowedStartupNameIsUsed(t *testing.T) {
	var all strings.Builder
	for _, s := range sources(t) {
		all.Write(s)
	}
	for name := range allowedStartup {
		if !strings.Contains(all.String(), "startup."+name) {
			t.Errorf("startup.%s is on the list and not used", name)
		}
	}
}

// The one exception to "nothing is created, written or unlinked" is Restore's copy in build.go, and
// the one unlink is in clearStaging. The guard sees each of these anywhere else, and a create that is
// not exclusive or follows a link.
func TestGuardKeepsCreatingAndUnlinkingInTheStagingCode(t *testing.T) {
	const u = `import "golang.org/x/sys/unix"; `
	bad := []struct{ name, file, src string }{
		{"Mkdirat elsewhere", walkFile, `package p; ` + u + `var _ = unix.Mkdirat`},
		{"Symlinkat elsewhere", handleFile, `package p; ` + u + `var _ = unix.Symlinkat`},
		{"Write elsewhere", walkFile, `package p; ` + u + `var _ = unix.Write`},
		{"Fchownat elsewhere", "mover.go", `package p; ` + u + `var _ = unix.Fchownat`},
		{"Futimes elsewhere", "restore.go", `package p; ` + u + `var _ = unix.Futimes`},
		{"Unlinkat elsewhere", "restore.go", `package p; ` + u + `func clearStaging() { _ = unix.Unlinkat }`},
		{"Unlinkat in another function of build.go", buildFile, `package p; ` + u + `func other() { _ = unix.Unlinkat }`},
		{"Unlinkat outside any function", buildFile, `package p; ` + u + `var _ = unix.Unlinkat`},
		{"a create without O_EXCL", buildFile, `package p; ` + u + `func f() { unix.Openat(3, "x", unix.O_WRONLY|unix.O_CREAT|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0) }`},
		{"a create that follows a link", buildFile, `package p; ` + u + `func f() { unix.Openat(3, "x", unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_CLOEXEC, 0) }`},
		{"a create that truncates", buildFile, `package p; ` + u + `func f() { unix.Openat(3, "x", unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_TRUNC, 0) }`},
		{"a create elsewhere", walkFile, `package p; ` + u + `func f() { unix.Openat(3, "x", unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0) }`},
		{"Open that creates in build.go", buildFile, `package p; ` + u + `func f() { unix.Open("/x", unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0) }`},
		{"Rmdir in build.go", buildFile, `package p; ` + u + `func clearStaging() { _ = unix.Rmdir }`},
		{"a Write method elsewhere", walkFile, `package p; var w interface{ Write([]byte) (int, error) }; var _ = w.Write`},
		{"Mkdirat in another function of build.go", buildFile, `package p; ` + u + `func other() { _ = unix.Mkdirat }`},
		{"Mkdirat in a method of the wrong name", buildFile, `package p; ` + u + `func (b *builder) other() { _ = unix.Mkdirat }`},
		{"Symlinkat in another function of build.go", buildFile, `package p; ` + u + `func other() { _ = unix.Symlinkat }`},
		{"Write in another function of build.go", buildFile, `package p; ` + u + `func other() { _ = unix.Write }`},
		{"Futimes in another function of build.go", buildFile, `package p; ` + u + `func other() { _ = unix.Futimes }`},
		{"Fchownat in another function of build.go", buildFile, `package p; ` + u + `func other() { _ = unix.Fchownat }`},
		{"a create in another function of build.go", buildFile, `package p; ` + u + `func other() { unix.Openat(3, "x", unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0) }`},
		{"a create in a function that only has the name file", buildFile, `package p; ` + u + `func file() { unix.Openat(3, "x", unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0) }`},
		{"a Write method in another function of build.go", buildFile, `package p; func other() { h.Write(nil) }`},
		{"a Write method on another variable in the copy", buildFile, `package p; func (b *builder) file() { w.Write(nil) }`},
		{"a Write method on another variable in hashFile", buildFile, `package p; func hashFile() { b.Write(nil) }`},
		{"a Write method in another file", walkFile, `package p; func hashFile() { h.Write(nil) }`},
		{"#cgo in acl.go", aclFile, "package p\n/*\n#cgo LDFLAGS: -framework AppKit\n*/\nimport \"C\"\n"},
		{"//export in acl.go", aclFile, "package p\n//export f\nfunc f() {}\n"},
		{"go:linkname", walkFile, "package p\n//go:linkname f runtime.f\nfunc f()\n"},
		{"C outside acl.go", walkFile, "package p\n// #include <unistd.h>\nimport \"C\"\nvar _ = C.int(0)\n"},
		{"other C code in acl.go", aclFile, "package p\n/*\n#include <sys/acl.h>\nstatic int f(int fd) { return unlink(\"x\"); } // acl_set_fd_np\n*/\nimport \"C\"\n"},
		{"another C name in acl.go", aclFile, "package p\n/*\nstatic int preen_clear_acl(int fd) { return acl_set_fd_np(fd, 0, 0); }\n*/\nimport \"C\"\nvar _ = C.unlink\n"},
	}
	for _, c := range bad {
		if len(problems(c.file, []byte(c.src))) == 0 {
			t.Errorf("%s: not seen", c.name)
		}
	}
	good := []struct{ name, file, src string }{
		{"the creating functions of build.go", buildFile, `package p; ` + u + `const createFlags = unix.O_WRONLY | unix.O_CREAT | unix.O_EXCL | unix.O_NOFOLLOW | unix.O_CLOEXEC
func (b *builder) file() { unix.Openat(3, "x", createFlags, 0o600); h.Write(nil) }
func (b *builder) folder() { _ = unix.Mkdirat }
func (b *builder) link() { _ = unix.Symlinkat }
func openOwnFolder() { _ = unix.Mkdirat }
func openStaging() { _ = unix.Mkdirat }
func writeAll() { _ = unix.Write }
func setRecorded() { _ = unix.Futimes }
func realChownLinkAt() { _ = unix.Fchownat }
func hashFile() { h.Write(nil) }`},
		{"the unlink of clearStaging", buildFile, `package p; ` + u + `func clearStaging() { f := func() { _ = unix.Unlinkat }; f() }`},
	}
	for _, c := range good {
		if p := problems(c.file, []byte(c.src)); len(p) != 0 {
			t.Errorf("%s refused: %v", c.name, p)
		}
	}
}

// The real sources: unix.Unlinkat is named only inside clearStaging, and
// clearStaging is called only by Restore (restore.go) on its own attempt. This is
// the narrow exception to the walk that proves no unlink of an item is reachable.
func TestOnlyClearStagingUnlinks(t *testing.T) {
	calls := map[string]int{}
	for name, s := range sources(t) {
		if strings.HasPrefix(string(s), "//go:build preentest\n") {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), name, s, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range f.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok {
				continue
			}
			ast.Inspect(fd, func(n ast.Node) bool {
				switch x := n.(type) {
				case *ast.SelectorExpr:
					if x.Sel.Name == "Unlinkat" || x.Sel.Name == "Unlink" || x.Sel.Name == "Rmdir" {
						if name != buildFile || fd.Name.Name != unlinkOnlyIn {
							t.Errorf("%s: %s names %s", name, fd.Name.Name, x.Sel.Name)
						}
						calls["unlink"]++
					}
				case *ast.CallExpr:
					if id, ok := x.Fun.(*ast.Ident); ok && id.Name == unlinkOnlyIn {
						calls[name]++
					}
				}
				return true
			})
		}
	}
	if calls["unlink"] != 2 || calls["restore.go"] != 2 || len(calls) != 2 {
		t.Errorf("uses %v: want two unlinks in clearStaging and two calls of it in restore.go, nothing else", calls)
	}
}

// copyPackage copies the Go source files of the package (not its tests) into a
// new folder, so that a test can plant something in the copy and run the whole
// guard on it.
func copyPackage(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	src, _ := readSources(".")
	for n, b := range src {
		if err := os.WriteFile(filepath.Join(dir, n), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func appendTo(t *testing.T, dir, name, text string) {
	t.Helper()
	f, err := os.OpenFile(filepath.Join(dir, name), os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(text); err != nil {
		t.Fatal(err)
	}
}

func replaceIn(t *testing.T, dir, name, old, repl string) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), old) {
		t.Fatalf("%s does not hold %q", name, old)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(strings.Replace(string(b), old, repl, 1)), 0o644); err != nil {
		t.Fatal(err)
	}
}

// The guard, run on a copy of the real package, passes; planted in the copy, each of the things below
// makes it fail.
func TestTheGuardSeesWhatIsPlantedInACopyOfThePackage(t *testing.T) {
	if p := folderProblems(copyPackage(t)); len(p) != 0 {
		t.Fatalf("the copy of the package is refused: %v", p)
	}
	const createOpen = `unix.Openat(3, "x", unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)`
	cases := []struct {
		name  string
		plant func(t *testing.T, dir string)
		want  string
	}{
		// The C code and the files of the folder.
		{"a #cgo line", func(t *testing.T, d string) {
			replaceIn(t, d, aclFile, "#include <errno.h>\n", "#include <errno.h>\n#cgo LDFLAGS: -framework AppKit\n")
		}, "#cgo"},
		{"a #cgo line with a space", func(t *testing.T, d string) {
			replaceIn(t, d, aclFile, "#include <errno.h>\n", "#include <errno.h>\n# cgo LDFLAGS: -lfoo\n")
		}, "#cgo"},
		{"a #define", func(t *testing.T, d string) {
			replaceIn(t, d, aclFile, "static int preen_clear_acl", "#define acl_free unlink\nstatic int preen_clear_acl")
		}, "#define"},
		{"one more #include", func(t *testing.T, d string) {
			replaceIn(t, d, aclFile, "#include <errno.h>\n", "#include <errno.h>\n#include <unistd.h>\n")
		}, "more than the five headers"},
		{"another preprocessor line", func(t *testing.T, d string) {
			replaceIn(t, d, aclFile, "#include <errno.h>\n", "#include <errno.h>\n#pragma comment(lib, \"x\")\n")
		}, "preprocessor line"},
		{"another C function", func(t *testing.T, d string) {
			replaceIn(t, d, aclFile, "*/\nimport \"C\"", "static int extra(int fd) { return fd; }\n*/\nimport \"C\"")
		}, "not the fixed text"},
		{"the C code changed in one character", func(t *testing.T, d string) {
			replaceIn(t, d, aclFile, "acl_init(0)", "acl_init(1)")
		}, "not the fixed text"},
		{"a second import of C", func(t *testing.T, d string) {
			appendTo(t, d, "other.go", "package root\n// #include <unistd.h>\nimport \"C\"\n")
		}, "imports C outside"},
		{"a .syso file", func(t *testing.T, d string) { appendTo(t, d, "x.syso", "x") }, "other than Go"},
		{"a .cxx file", func(t *testing.T, d string) { appendTo(t, d, "x.cxx", "x") }, "other than Go"},
		{"a .sx file", func(t *testing.T, d string) { appendTo(t, d, "x.sx", "x") }, "other than Go"},
		{"a .f file", func(t *testing.T, d string) { appendTo(t, d, "x.f", "x") }, "other than Go"},
		{"a .for file", func(t *testing.T, d string) { appendTo(t, d, "x.for", "x") }, "other than Go"},
		{"a .S file", func(t *testing.T, d string) { appendTo(t, d, "x.S", "x") }, "other than Go"},
		{"a .c file", func(t *testing.T, d string) { appendTo(t, d, "x.c", "x") }, "other than Go"},
		// Who reaches the helpers, and where the calls are made.
		{"clearStaging as a package value", func(t *testing.T, d string) {
			appendTo(t, d, walkFile, "\nvar planted = clearStaging\n")
		}, "names clearStaging"},
		{"setRecorded called from walk.go", func(t *testing.T, d string) {
			appendTo(t, d, walkFile, "\nfunc planted(fd int) error { return setRecorded(fd, entryRec{}) }\n")
		}, "names setRecorded"},
		{"openOwnFolder called from mover.go", func(t *testing.T, d string) {
			appendTo(t, d, "mover.go", "\nfunc planted(fd int) { openOwnFolder(fd, \"x\", \"x\", 0) }\n")
		}, "names openOwnFolder"},
		{"writeAll called from sysfile.go", func(t *testing.T, d string) {
			appendTo(t, d, "sysfile.go", "\nfunc planted(fd int) { writeAll(fd, nil) }\n")
		}, "names writeAll"},
		{"chownLinkAt used from handle.go", func(t *testing.T, d string) {
			appendTo(t, d, handleFile, "\nvar planted = chownLinkAt\n")
		}, "names chownLinkAt"},
		{"realChownLinkAt used from handle.go", func(t *testing.T, d string) {
			appendTo(t, d, handleFile, "\nvar planted = realChownLinkAt\n")
		}, "names realChownLinkAt"},
		{"a staging folder built in mover.go", func(t *testing.T, d string) {
			appendTo(t, d, "mover.go", "\nvar planted = &staging{dir: 3}\n")
		}, "names staging"},
		{"a builder made in mover.go", func(t *testing.T, d string) {
			appendTo(t, d, "mover.go", "\nvar planted = newBuilder(nil, nil, 0)\n")
		}, "names newBuilder"},
		{"openStaging used in walk.go", func(t *testing.T, d string) {
			appendTo(t, d, walkFile, "\nvar planted = openStaging\n")
		}, "names openStaging"},
		{"the create flags used in restore.go", func(t *testing.T, d string) {
			appendTo(t, d, "restore.go", "\nconst planted = createFlags\n")
		}, "names createFlags"},
		{"the change of owner used in mover.go", func(t *testing.T, d string) {
			appendTo(t, d, "mover.go", "\nvar planted = chownFd\n")
		}, "names chownFd"},
		{"the access list clearing used in mover.go", func(t *testing.T, d string) {
			appendTo(t, d, "mover.go", "\nvar planted = clearACLFd\n")
		}, "names clearACLFd"},
		{"Mkdirat in another function of build.go", func(t *testing.T, d string) {
			appendTo(t, d, buildFile, "\nfunc planted(fd int) { unix.Mkdirat(fd, \"x\", 0o700) }\n")
		}, "uses " + unixPkg + ".Mkdirat"},
		{"Symlinkat in another function of build.go", func(t *testing.T, d string) {
			appendTo(t, d, buildFile, "\nfunc planted(fd int) { unix.Symlinkat(\"a\", fd, \"x\") }\n")
		}, "uses " + unixPkg + ".Symlinkat"},
		{"Write in another function of build.go", func(t *testing.T, d string) {
			appendTo(t, d, buildFile, "\nfunc planted(fd int) { unix.Write(fd, nil) }\n")
		}, "uses " + unixPkg + ".Write"},
		{"a create in another function of build.go", func(t *testing.T, d string) {
			appendTo(t, d, buildFile, "\nfunc planted() { "+createOpen+" }\n")
		}, "open flags"},
		{"a .Write in another function of build.go", func(t *testing.T, d string) {
			appendTo(t, d, buildFile, "\nfunc planted(h interface{ Write([]byte) (int, error) }) { h.Write(nil) }\n")
		}, "method named Write"},
		{"a .Write on another variable in the copy function", func(t *testing.T, d string) {
			appendTo(t, d, buildFile, "\nfunc (b *builder) file(w interface{ Write([]byte) (int, error) }) { w.Write(nil) }\n")
		}, "method named Write"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := copyPackage(t)
			c.plant(t, dir)
			got := folderProblems(dir)
			if !strings.Contains(strings.Join(got, "\n"), c.want) {
				t.Errorf("want a problem with %q, got %q", c.want, got)
			}
		})
	}
}

// Every guarded name is still a name in the sources: a list that outlives the
// code it guards would let a rename undo the guard.
func TestEveryGuardedNameIsStillUsed(t *testing.T) {
	seen := map[string]bool{}
	for name, s := range sources(t) {
		if strings.HasPrefix(string(s), "//go:build preentest\n") {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), name, s, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			if id, ok := n.(*ast.Ident); ok {
				if files, guarded := guardedRefs[id.Name]; guarded && contains(files, name) {
					seen[id.Name] = true
				}
			}
			return true
		})
	}
	for n := range guardedRefs {
		if !seen[n] {
			t.Errorf("%s is guarded and not used in a file that may use it", n)
		}
	}
	funcs := map[string]bool{}
	for name, s := range sources(t) {
		f, err := parser.ParseFile(token.NewFileSet(), name, s, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range f.Decls {
			if fd, ok := d.(*ast.FuncDecl); ok && name == buildFile {
				funcs[funcName(fd)] = true
			}
		}
	}
	for full, fns := range createIn {
		for _, fn := range fns {
			if !funcs[fn] {
				t.Errorf("%s may be called in %s, which is not a function of %s", full, fn, buildFile)
			}
		}
	}
	for _, fn := range []string{createOnlyIn, hashOnlyIn} {
		if !funcs[fn] {
			t.Errorf("%s is named by the guard and is not a function of %s", fn, buildFile)
		}
	}
}

// A release build asks the system. Run as an ordinary user, the person and root's
// log are refused before anything is looked at, and the real answers of the
// group database, root's home and the audit user id are there.
func TestReleaseRefusesAnOrdinaryUser(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("the test needs an ordinary user")
	}
	if p, err := FromSudo(); !errors.Is(err, ErrNeedsRoot) || p.Valid() {
		t.Errorf("FromSudo() = %+v, %v, want ErrNeedsRoot", p, err)
	}
	if st, err := OpenRootLog(); !errors.Is(err, ErrNeedsRoot) || st != nil {
		t.Errorf("OpenRootLog() = %v, %v, want ErrNeedsRoot", st, err)
	}
	if IsRoot() {
		t.Error("an ordinary user is root")
	}
}

func TestReleaseSeamsAreTheRealOnes(t *testing.T) {
	home, err := rootHome()
	if err != nil || (home != "/var/root" && home != "/private/var/root") {
		t.Errorf("rootHome() = %q, %v, want root's home from the user database", home, err)
	}
	u, err := user.Current()
	if err != nil {
		t.Skip("no current user")
	}
	uid, _ := strconv.ParseUint(u.Uid, 10, 32)
	gid, _ := strconv.ParseUint(u.Gid, 10, 32)
	if _, err := adminMember(uint32(uid), uint32(gid)); err != nil {
		t.Errorf("adminMember for the current user: %v", err)
	}
	// Not a member of a group that does not exist: the call answers, it does not guess.
	if ok, err := checkMembership(uint32(uid), 4000000); ok {
		t.Errorf("member of a group that does not exist: %v", err)
	}
	if id, err := auditUID(); err == nil && id == 0 {
		t.Error("the audit user id of a test run is root")
	}
}

// The helper's person is made from the user id of the XPC peer and from nothing
// the sudo path reads. FromPeer and checkedPerson (the tail both constructors
// share) may not name the readers of SUDO_UID, SUDO_USER or the audit user id,
// the real user id, resolvePerson or FromSudo, nor mention either variable.
func TestFromPeerReadsNoSudoOrAuditUser(t *testing.T) {
	src := sources(t)
	banned := map[string]bool{
		"sudoUID": true, "sudoUser": true, "auditUID": true, "auditUserID": true, "realUID": true,
		"resolvePerson": true, "FromSudo": true, "SourceSudo": true, "SourceSelf": true,
	}
	want := map[string]bool{"FromPeer": true, "checkedPerson": true}
	for name, b := range src {
		f, err := parser.ParseFile(token.NewFileSet(), name, b, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range f.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok || fd.Recv != nil || !want[fd.Name.Name] {
				continue
			}
			delete(want, fd.Name.Name)
			ast.Inspect(fd, func(n ast.Node) bool {
				switch x := n.(type) {
				case *ast.Ident:
					if banned[x.Name] {
						t.Errorf("%s in %s names %s", fd.Name.Name, name, x.Name)
					}
				case *ast.BasicLit:
					if strings.Contains(x.Value, "SUDO_") || strings.Contains(strings.ToLower(x.Value), "audit") {
						t.Errorf("%s in %s has the text %s", fd.Name.Name, name, x.Value)
					}
				}
				return true
			})
		}
	}
	for name := range want {
		t.Errorf("%s was not found: the guard would see nothing", name)
	}
}

// The team id is read by one call, in the file that moves a bundle, into the
// record; no other file of the package names it, and the sentences of a Restore
// are fixed text.
func TestTheTeamIDHasOnePlaceInTheSource(t *testing.T) {
	calls := 0
	for name, b := range sources(t) {
		n := strings.Count(string(b), ".Team()")
		calls += n
		if n > 0 && name != "uninstall.go" {
			t.Errorf("%s reads the team id", name)
		}
		if name != "uninstall.go" && name != "mover.go" && strings.Contains(string(b), "Team") && !strings.Contains(name, "seams") {
			t.Errorf("%s names Team", name)
		}
	}
	if calls != 1 {
		t.Errorf("the team id is read %d times, want once", calls)
	}
	for _, sentence := range []string{SignatureOK, SignatureMismatch, signatureNone, SignatureUnread, AppManagementText} {
		if strings.Contains(strings.ToLower(sentence), "team") {
			t.Errorf("%q", sentence)
		}
	}
}

// Nothing in the uninstall steps unlinks an item: the guard that walks every file of the
// package sees the files of these steps, and none of
// them names a call that removes.
func TestTheNewActionsNeverUnlinkAnItemInTheSource(t *testing.T) {
	src := sources(t)
	for _, name := range []string{"uninstall.go", "startupchange.go", "restore.go"} {
		b, ok := src[name]
		if !ok {
			t.Fatalf("the guard does not see %s", name)
		}
		for _, bad := range []string{"os.Remove", "unix.Unlink", "unix.Unlinkat", "unix.Rmdir", "os.RemoveAll", "unix.Rename(", "exec.Command"} {
			if strings.Contains(string(b), bad) {
				t.Errorf("%s names %s", name, bad)
			}
		}
		if p := problems(name, b); len(p) != 0 {
			t.Errorf("%s: %v", name, p)
		}
	}
}

// scutil is started in one release file, by one call of owner.Run, with an empty environment and the
// fixed time limit, after scutilRun checked the program; scutilStart is called only from scutil.go,
// and ScutilDNS uses the ownership check and has no parameter.
func TestScutilCheckStandsBeforeTheStart(t *testing.T) {
	src := sources(t)
	rel := string(src[scutilFile])
	if strings.Count(rel, "owner.Run(") != 1 || !strings.Contains(rel, "[]string{}, scutilTimeout, owner.ListLimit)") {
		t.Errorf("%s: not one owner.Run with an empty environment, the timeout and the list limit", scutilFile)
	}
	run := string(src["scutil.go"])
	i := strings.Index(run, "func scutilRun(")
	if i < 0 {
		t.Fatal("scutilRun is missing")
	}
	body := run[i:]
	v, st, m := strings.Index(body, "vet(scutilBinary)"), strings.Index(body, "start(ctx"), strings.Index(body, "scutilMaxOutput")
	if v < 0 || st < 0 || m < 0 || v > st {
		t.Error("scutilRun does not check the program before it starts it, or does not bound the output")
	}
	if !strings.Contains(run, "func ScutilDNS() ([]byte, error)") ||
		!strings.Contains(run, "scutilRun(context.Background(), vetSealedBinary, scutilStart)") {
		t.Error("ScutilDNS takes an argument or does not use vetSealedBinary")
	}
	for name, s := range src {
		if strings.HasPrefix(string(s), "//go:build preentest\n") || name == scutilFile || name == "scutil.go" {
			continue
		}
		if strings.Contains(string(s), "scutilStart(") || strings.Contains(string(s), `"/usr/sbin/scutil"`) {
			t.Errorf("%s names the program step or the path", name)
		}
	}
}

func TestGuardStillRefusesOtherImports(t *testing.T) {
	for _, imp := range []string{"os/exec", "net", "net/http", "syscall", "cmp"} {
		found := problems("bad.go", []byte("package root\nimport _ \""+imp+"\"\n"))
		if !slices.ContainsFunc(found, func(p string) bool { return strings.Contains(p, "imports "+imp) }) {
			t.Errorf("%s: %v", imp, found)
		}
	}
}
