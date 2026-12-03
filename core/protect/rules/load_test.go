package rules

import (
	"os"
	"path/filepath"
	"testing"
)

const fixtureYara = `rule fx { strings: $a = "fixture-marker" condition: $a }`

func fixtureDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir()) // /var is a link on macOS
	if err != nil {
		t.Fatal(err)
	}
	plist := plistDoc("<array>" + xent("OSX.Fx", leaf("public.unix-executable", pat("41424344"))) + "</array>")
	meta := plistDoc(`<dict><key>ExtensionBlacklist</key><dict><key>Extensions</key><array><dict><key>CFBundleIdentifier</key><string>com.fx.safari</string><key>Developer Identifier</key><string>FXTEAM1234</string></dict></array></dict></dict>`)
	for name, b := range map[string][]byte{
		"XProtect.plist": plist, "XProtect.meta.plist": meta,
		"XProtect.yara": []byte(fixtureYara), "XPScripts.yr": []byte(`rule fx2 { condition: filesize == 3 }`),
	} {
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}
