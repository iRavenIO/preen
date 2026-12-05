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

// deviceFile is the capture device of the name reader. It may open
// /dev/bpf read-only and make one system call, an ioctl with one of the BPF
// options below; its own checks are in deviceProblems.
const deviceFile = "bpf_darwin.go"

var deviceRules = relguard.Rules{AllowedImports: map[string]bool{
	"encoding/binary": true, "net/netip": true, "sync": true, "time": true,
	"errors": true, "net": true, "runtime": true, "strconv": true, "unsafe": true, relguard.UnixPkg: true,
}}

// The BPF options the device may use: never BIOCPROMISC, never a write option.
var allowedBIOC = map[string]bool{
	"BIOCSBLEN": true, "BIOCGBLEN": true, "BIOCSETIF": true, "BIOCIMMEDIATE": true, "BIOCGDLT": true,
	"BIOCSETF": true, "BIOCSRTIMEOUT": true,
}

var (
	biocRe    = regexp.MustCompile(`\bunix\.(BIOC[A-Z0-9_]*)`)
	syscallRe = regexp.MustCompile(`\bunix\.(Syscall[A-Za-z0-9]*|RawSyscall[A-Za-z0-9]*)\(([^,]*),`)
)

// deviceProblems is the generic guard with two exceptions, each checked here
// instead: unsafe, and unix.Syscall only as the ioctl of a listed BPF option.
func deviceProblems(src []byte) []string {
	var out []string
	for _, p := range relguard.Problems(deviceFile, src, deviceRules) {
		if p == "imports unsafe" || p == "uses "+relguard.UnixPkg+".Syscall" {
			continue
		}
		out = append(out, p)
	}
	code := commRe.ReplaceAllString(string(src), "")
	for _, m := range syscallRe.FindAllStringSubmatch(code, -1) {
		if m[1] != "Syscall" || strings.TrimSpace(m[2]) != "unix.SYS_IOCTL" {
			out = append(out, "calls unix."+m[1]+" with "+strings.TrimSpace(m[2]))
		}
	}
	for _, m := range biocRe.FindAllStringSubmatch(code, -1) {
		if !allowedBIOC[m[1]] {
			out = append(out, "uses "+m[1])
		}
	}
	if strings.Contains(strings.ToUpper(code), "PROMISC") {
		out = append(out, "names promiscuous mode")
	}
	sort.Strings(out)
	return out
}

// keepFile reads the kept addresses of the firewall: /etc/resolv.conf, opened
// read-only, and a read-only dump of the routing table. Its own checks are in
// keepProblems: of package os only Open, of package syscall only the names
// below, and no socket.
const keepFile = "keep_darwin.go"

var keepRules = relguard.Rules{
	AllowedImports: map[string]bool{"net/netip": true, "io": true, "os": true, "sort": true, "syscall": true},
	AllowSelectors: keepSelectors(),
}

// keepSelectors gives the allowed names of package syscall to the generic
// guard, which knows the package under any import name.
func keepSelectors() map[string]bool {
	out := map[string]bool{}
	for name := range allowedKeepSyscall {
		out["syscall."+name] = true
	}
	return out
}

var allowedKeepSyscall = map[string]bool{
	"RouteRIB": true, "NET_RT_DUMP": true, "ParseRoutingMessage": true, "ParseRoutingSockaddr": true,
	"RoutingMessage": true, "RouteMessage": true, "Sockaddr": true, "SockaddrInet4": true, "SockaddrInet6": true,
	"RTF_GATEWAY": true, "RTM_GET": true, "SizeofRtMsghdr": true, "RTAX_DST": true, "RTAX_GATEWAY": true, "RTAX_NETMASK": true,
}

var (
	keepSysRe = regexp.MustCompile(`\bsyscall\.([A-Za-z0-9_]+)`)
	keepOSRe  = regexp.MustCompile(`\bos\.([A-Za-z0-9_]+)`)
	keepRIBRe = regexp.MustCompile(`\bsyscall\.RouteRIB\(([^,]*),`)
)

// keepProblems is the generic guard, with package syscall checked name by
// name here instead.
func keepProblems(src []byte) []string {
	out := append([]string(nil), relguard.Problems(keepFile, src, keepRules)...)
	code := commRe.ReplaceAllString(string(src), "")
	for _, m := range keepSysRe.FindAllStringSubmatch(code, -1) {
		if !allowedKeepSyscall[m[1]] {
			out = append(out, "uses syscall."+m[1])
		}
	}
	for _, m := range keepRIBRe.FindAllStringSubmatch(code, -1) {
		if strings.TrimSpace(m[1]) != "syscall.NET_RT_DUMP" {
			out = append(out, "calls syscall.RouteRIB with "+strings.TrimSpace(m[1]))
		}
	}
	for _, m := range keepOSRe.FindAllStringSubmatch(code, -1) {
		if m[1] != "Open" {
			out = append(out, "uses os."+m[1])
		}
	}
	sort.Strings(out)
	return out
}

// cgoFile may import C and unsafe, which the generic guard refuses; its own
// checks are below.
const cgoFile = "sockets.go"

// pcbFile reads the system's socket table through one read-only sysctl. It may import C and unsafe too.
const pcbFile = "bytes_darwin.go"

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
		if name == pcbFile {
			// The socket table reader: its own checks are in TestPCBFileGuard (bytes_test.go).
			for _, p := range pcbProblems(string(s)) {
				t.Errorf("%s: %s", name, p)
			}
			continue
		}
		if name == cgoFile {
			continue
		}
		if name == deviceFile {
			for _, p := range deviceProblems(s) {
				t.Errorf("%s: %s", name, p)
			}
			continue
		}
		if name == keepFile {
			for _, p := range keepProblems(s) {
				t.Errorf("%s: %s", name, p)
			}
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

func TestDeviceGuardCatchesWhatTheDeviceMayNotDo(t *testing.T) {
	bad := "package netmon\nimport (\n\"unsafe\"\n\"golang.org/x/sys/unix\"\n\"os\"\n)\n" +
		"func f(p unsafe.Pointer) {\n" +
		"unix.Syscall(unix.SYS_IOCTL, 3, unix.BIOCPROMISC, 0)\n" +
		"unix.Syscall(unix.SYS_WRITE, 3, 0, 0)\n" +
		"unix.RawSyscall(unix.SYS_IOCTL, 3, 0, 0)\n" +
		"unix.IoctlSetInt(3, unix.BIOCSHDRCMPLT, 1)\n" +
		"unix.Open(\"/dev/bpf0\", unix.O_RDWR, 0)\n" +
		"unix.Write(3, nil)\n" +
		"os.Getenv(\"x\")\n}\n"
	got := strings.Join(deviceProblems([]byte(bad)), "|")
	for _, want := range []string{"uses BIOCPROMISC", "calls unix.Syscall with unix.SYS_WRITE", "calls unix.RawSyscall",
		"uses BIOCSHDRCMPLT", "names promiscuous mode", "uses the flag O_RDWR", "uses golang.org/x/sys/unix.Write",
		"imports os, which is not on the list"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %q", want, got)
		}
	}
	good := "package netmon\nimport (\n\"unsafe\"\n\"golang.org/x/sys/unix\"\n)\n" +
		"func f(p unsafe.Pointer) { unix.Syscall(unix.SYS_IOCTL, 3, unix.BIOCSETF, uintptr(p)) }\n"
	if p := deviceProblems([]byte(good)); len(p) != 0 {
		t.Errorf("clean source flagged: %v", p)
	}
	// The parser files keep the short list: unsafe and the unix package stay out.
	if len(relguard.Problems("x.go", []byte(good), rules)) == 0 {
		t.Error("a parser file with unsafe and an ioctl was not caught")
	}
}

func TestKeepGuardCatchesWhatTheKeepFileMayNotDo(t *testing.T) {
	bad := "package netmon\nimport (\n\"os\"\n\"syscall\"\n\"net\"\n)\n" +
		"func f() {\n" +
		"syscall.RouteRIB(syscall.NET_RT_FLAGS, 0)\n" +
		"syscall.Socket(1, 2, 3)\n" +
		"syscall.Write(3, nil)\n" +
		"os.WriteFile(\"x\", nil, 0o600)\n" +
		"os.OpenFile(\"x\", os.O_RDWR, 0)\n" +
		"os.Getenv(\"x\")\n" +
		"net.Dial(\"tcp\", \"x\")\n}\n"
	got := strings.Join(keepProblems([]byte(bad)), "|")
	for _, want := range []string{"calls syscall.RouteRIB with syscall.NET_RT_FLAGS", "uses syscall.Socket", "uses syscall.Write",
		"uses os.WriteFile", "uses os.OpenFile", "uses os.Getenv", "imports net, which is not on the list"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %q", want, got)
		}
	}
	good := "package netmon\nimport (\n\"os\"\n\"syscall\"\n)\n" +
		"func f() { os.Open(\"/etc/resolv.conf\"); syscall.RouteRIB(syscall.NET_RT_DUMP, 0) }\n"
	if p := keepProblems([]byte(good)); len(p) != 0 {
		t.Errorf("clean source flagged: %v", p)
	}
	// Another name for the package hides nothing.
	alias := "package netmon\nimport sc \"syscall\"\nfunc f() { sc.Socket(1, 2, 3) }\n"
	if p := strings.Join(keepProblems([]byte(alias)), "|"); !strings.Contains(p, "uses syscall.Socket") {
		t.Errorf("a renamed syscall import was not caught: %q", p)
	}
	// The parser files keep the short list.
	if len(relguard.Problems("x.go", []byte(good), rules)) == 0 {
		t.Error("a parser file that opens a file was not caught")
	}
}

func TestReleaseGuardCatchesParserFileWrites(t *testing.T) {
	bad := []byte("package netmon\nimport \"os\"\nfunc f() { os.WriteFile(\"x\", nil, 0o600) }\n")
	if len(relguard.Problems("x.go", bad, rules)) == 0 {
		t.Fatal("a write in a parser file was not caught")
	}
}
