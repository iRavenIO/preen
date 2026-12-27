//go:build preentest

package scan

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/iRavenIO/preen/core/codesig"
	"github.com/iRavenIO/preen/core/protect/rules"
)

// Apple's blocked Safari extension list is bundle id plus Team ID. A Safari
// extension inside an app is read with its signature, so the entry matches.
func TestSafariExtensionBlockedByXProtectMeta(t *testing.T) {
	x := newFx(t)
	appex := "/Applications/Host.app/Contents/PlugIns/Bad.appex/Contents"
	x.put(appex+"/Info.plist", appexPlist("com.apple.Safari.web-extension", "com.bad.safari", "BadProg"), 0o644)
	x.put(appex+"/MacOS/BadProg", macho("blocked-safari-ext"), 0o755)
	me := uint32(os.Getuid())
	t.Cleanup(rules.SetOwnerCheckForTest(func(uid uint32) bool { return uid == me || uid == 0 }))
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	meta := `<?xml version="1.0" encoding="UTF-8"?><plist version="1.0"><dict><key>ExtensionBlacklist</key><dict><key>Extensions</key><array>` +
		`<dict><key>CFBundleIdentifier</key><string>com.bad.safari</string><key>Developer Identifier</key><string>6ERPEMNB65</string></dict>` +
		`</array></dict></dict></plist>`
	if err := os.WriteFile(filepath.Join(dir, "XProtect.meta.plist"), []byte(meta), 0o600); err != nil {
		t.Fatal(err)
	}
	o := x.opts()
	o.XProtectDir = dir
	o.Signer = signs{"Bad.appex": {Kind: codesig.DeveloperID, Valid: true, Team: "6ERPEMNB65"}}.signer()
	r := x.scan(o)
	f := find(r, "/Applications/Host.app/Contents/PlugIns/Bad.appex")
	if f == nil || len(r.Findings) != 1 || f.Source != SourceXProtect {
		t.Fatalf("findings %+v notes %v", r.Findings, r.Notes)
	}
	// Another signer: the bundle id alone does not match.
	o.Signer = signs{"Bad.appex": {Kind: codesig.DeveloperID, Valid: true, Team: "ABCDE12345"}}.signer()
	if r := x.scan(o); len(r.Findings) != 0 {
		t.Errorf("wrong team matched: %+v", r.Findings)
	}
}

type keptAt struct{ path string }

func (k keptAt) Has(_, path string) bool { return path == k.path }

// A Safari content blocker is flagged like any extension, and not once the
// person kept its finding.
func TestListFlagsContentBlockersButNotKeptOnes(t *testing.T) {
	x := newFx(t)
	appex := "/Applications/Host.app/Contents/PlugIns/Bad.appex"
	x.put(appex+"/Contents/Info.plist", appexPlist("com.apple.Safari.content-blocker", "com.bad.safari", "BadProg"), 0o644)
	x.put(appex+"/Contents/MacOS/BadProg", macho("blocked-safari-ext"), 0o755)
	me := uint32(os.Getuid())
	t.Cleanup(rules.SetOwnerCheckForTest(func(uid uint32) bool { return uid == me || uid == 0 }))
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	meta := `<?xml version="1.0" encoding="UTF-8"?><plist version="1.0"><dict><key>ExtensionBlacklist</key><dict><key>Extensions</key><array>` +
		`<dict><key>CFBundleIdentifier</key><string>com.bad.safari</string><key>Developer Identifier</key><string>6ERPEMNB65</string></dict>` +
		`</array></dict></dict></plist>`
	if err := os.WriteFile(filepath.Join(dir, "XProtect.meta.plist"), []byte(meta), 0o600); err != nil {
		t.Fatal(err)
	}
	o := x.opts()
	o.XProtectDir = dir
	o.Signer = signs{"Bad.appex": {Kind: codesig.DeveloperID, Valid: true, Team: "6ERPEMNB65"}}.signer()
	list := func() Listed {
		t.Helper()
		got, err := listExtensions(context.Background(), o.Options, o.seams)
		if err != nil || len(got.Extensions) != 1 {
			t.Fatal(err, got.Extensions)
		}
		return got.Extensions[0]
	}
	if row := list(); row.Flag == "" {
		t.Fatalf("no flag: %+v", row)
	}
	o.Ignore = keptAt{appex}
	if row := list(); row.Flag != "" {
		t.Errorf("a kept extension is flagged: %+v", row)
	}
}
