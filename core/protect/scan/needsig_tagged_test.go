//go:build preentest

package scan

import (
	"os"
	"path/filepath"
	"testing"

	"gitlab.com/koushamad/preen/core/codesig"
	"gitlab.com/koushamad/preen/core/protect/rules"
)

// Apple's blocked Safari extensions are name rules that need a Team ID, so a
// walked app's signature must be read when only such a rule is loaded.
func TestXProtectTeamGatedRuleReachesWalkedApp(t *testing.T) {
	x := newFx(t)
	x.put("/Applications/Bad.app/Contents/MacOS/Bad", macho("blocked-ext"), 0o755)
	x.put("/Applications/Bad.app/Contents/Info.plist", []byte(`<?xml version="1.0" encoding="UTF-8"?><plist version="1.0"><dict>`+
		`<key>CFBundleIdentifier</key><string>com.bad.safari</string><key>CFBundleExecutable</key><string>Bad</string></dict></plist>`), 0o644)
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
	o.Signer = signs{"Bad.app": {Kind: codesig.DeveloperID, Valid: true, Team: "6ERPEMNB65"}}.signer()
	r := x.scan(o)
	if len(r.Findings) != 1 || r.Findings[0].Source != SourceXProtect || r.Counts.Signatures == 0 {
		t.Fatalf("findings %+v signatures %d notes %v", r.Findings, r.Counts.Signatures, r.Notes)
	}
}
