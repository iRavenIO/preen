//go:build !preentest

package updates

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/iRavenIO/preen/core/relguard"
)

// The release guard of the package: it only reads, and no setter for tests is
// in a release build.
var rules = relguard.Rules{
	AllowedImports: map[string]bool{
		"bytes": true, "cmp": true, "context": true, "crypto/tls": true, "crypto/x509": true,
		"encoding/base64": true, "encoding/xml": true, "errors": true, "fmt": true, "io": true, "io/fs": true,
		"net": true, "net/http": true, "net/netip": true, "net/url": true, "os": true, "path/filepath": true,
		"slices": true, "strconv": true, "strings": true, "sync": true, "sync/atomic": true, "time": true, "unicode": true, "unicode/utf8": true,
		// Prepare: the EdDSA signature and the mapped file that may shrink, the
		// name of a work folder, the table of a zip, the processors of a program.
		"crypto/ed25519": true, "crypto/rand": true, "crypto/sha512": true, "encoding/hex": true, "runtime/debug": true,
		"archive/zip": true, "debug/macho": true, "path": true,
		// The names and versions in the update file of an Electron app: matching only.
		"regexp": true,
		// The signature of both apps, and the three tools of tools.go.
		"github.com/iRavenIO/preen/core/codesig":   true,
		"github.com/iRavenIO/preen/core/catalogue": true,
		"github.com/iRavenIO/preen/core/owner":     true,
		relguard.UnixPkg:                           true,
		"github.com/iRavenIO/preen/core/apps":      true,
		"github.com/iRavenIO/preen/core/fsx":       true,
		"github.com/iRavenIO/preen/core/plistx":    true,
		"github.com/iRavenIO/preen/core/scanner":   true,
		// Replace: the journal, the quit of an uninstall and the Trash.
		"encoding/json":                         true,
		"github.com/iRavenIO/preen/core/memory": true,
		"github.com/iRavenIO/preen/core/trash":  true,
	},
	OnlyImport:     map[string]string{"github.com/iRavenIO/preen/core/owner": "tools.go"},
	AllowSelectors: map[string]bool{},
}

// writes are the only writes of the package, each by its file and its call.
var writes = map[string]map[string]string{
	"fetch.go": {
		"uses a method named Write": "the archive goes to the writer of the caller",
	},
	"work.go": {
		"uses golang.org/x/sys/unix.Mkdirat":  "the parts of the work folder and the folder itself",
		"uses golang.org/x/sys/unix.Fchmod":   "the folder of the work folders gets mode 0700",
		"uses golang.org/x/sys/unix.Unlinkat": "a new work folder that cannot be used is taken back",
		"uses golang.org/x/sys/unix.Fchmodat": "a folder of an unpacked app that may not be written, before removal",
		"uses golang.org/x/sys/unix.Fchflags": "a lock flag of an unpacked app, before removal",
		"uses the flag O_CREAT":               "the lock file",
		"golang.org/x/sys/unix.Openat with open flags that are not only named read-only flags": "the lock file",
	},
	"prepare.go": {
		"uses the flag O_RDWR":  "the new file of the download",
		"uses the flag O_CREAT": "the new file of the download",
		"uses the flag O_EXCL":  "the new file of the download",
		"golang.org/x/sys/unix.Openat with open flags that are not only named read-only flags": "the new file of the download",
	},
	"proxy.go": {
		"imports C, which is not on the list": "the proxy settings of the system, read only; see TestProxyOnlyReads",
		"imports C":                           "the proxy settings of the system, read only; see TestProxyOnlyReads",
	},
	"unpack.go": {
		"uses golang.org/x/sys/unix.RenameatxNp": "the new app gets the name of the installed one, in the work folder",
		"uses golang.org/x/sys/unix.Mkdirat":     "the folders for the unpacked app and the mounts",
	},
	"replace.go": {
		"uses golang.org/x/sys/unix.RenameatxNp": "the old and the new app change places in one step",
	},
	"journal.go": {
		"uses the flag O_WRONLY": "the new journal",
		"uses the flag O_CREAT":  "the new journal",
		"uses the flag O_EXCL":   "the new journal",
		"golang.org/x/sys/unix.Openat with open flags that are not only named read-only flags": "the new journal",
		"uses a method named Write":           "the new journal",
		"uses a method named Sync":            "the journal is on the disk before anything moves",
		"uses golang.org/x/sys/unix.Unlinkat": "the settled journal",
	},
}

func TestReleaseFilesOnlyRead(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil || len(files) == 0 {
		t.Fatal(files, err)
	}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range relguard.Problems(f, src, rules) {
			if writes[f][p] == "" {
				t.Errorf("%s: %s", f, p)
			}
		}
	}
	seam, err := os.ReadFile("seams_test_tag.go")
	if err != nil || !relguard.Tagged(seam) {
		t.Error("the seam of the tests is not behind the tag:", err)
	}
}

// The C part of proxy.go calls nothing but the reading of the settings.
func TestProxyOnlyReads(t *testing.T) {
	src, err := os.ReadFile("proxy.go")
	if err != nil {
		t.Fatal(err)
	}
	known := map[string]bool{"preen_on": true, "preen_proxy": true, "CFNetworkCopySystemProxySettings": true,
		"CFDictionaryGetValue": true, "CFGetTypeID": true, "CFNumberGetTypeID": true, "CFNumberGetValue": true,
		"CFRelease": true, "return": true, "if": true, "systemProxy": true}
	for _, m := range regexp.MustCompile(`([A-Za-z_][A-Za-z0-9_]*) ?\(`).FindAllStringSubmatch(string(src), -1) {
		if !known[m[1]] {
			t.Error("proxy.go calls", m[1])
		}
	}
}
