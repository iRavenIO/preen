//go:build preentest

package scan

import (
	"os"
	"path/filepath"
	"testing"

	"gitlab.com/koushamad/preen/core/codesig"
	"gitlab.com/koushamad/preen/core/protect/rules"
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
