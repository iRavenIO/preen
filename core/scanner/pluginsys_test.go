//go:build preentest

package scanner

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/iRavenIO/preen/core/codesig"
	"github.com/iRavenIO/preen/core/paths"
)

// The person's scan lists the plug-ins of /Library as rows that need the helper.
func TestPersonScanListsSystemPluginsAsNeedingTheHelper(t *testing.T) {
	fakeHome(t)
	sys, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(paths.SetSystemRootForTest(sys))
	for _, n := range []string{"Mine", "Apple"} {
		if err := os.MkdirAll(filepath.Join(sys, "Library/QuickLook", n+".qlgenerator"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(sys, "Library/QuickLook/File.qlgenerator"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	items := pluginScan(t, pluginSigner{}).Items()
	if len(items) != 2 {
		t.Fatalf("%+v", items)
	}
	for _, it := range items {
		if !it.NeedsHelper || it.Blocked != BlockedNeedsAdmin || it.BlockedBy != NeedsHelperPlugin ||
			filepath.Dir(it.Path) != "/Library/QuickLook" {
			t.Errorf("%+v", it)
		}
	}
	// Apple's takes its name and its signature, and is not listed.
	if err := os.MkdirAll(filepath.Join(sys, "Library/QuickLook/Apple.qlgenerator/Contents"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sys, "Library/QuickLook/Apple.qlgenerator/Contents/Info.plist"),
		[]byte(`<?xml version="1.0"?><plist version="1.0"><dict><key>CFBundleIdentifier</key><string>com.apple.q</string></dict></plist>`), 0o644); err != nil {
		t.Fatal(err)
	}
	items = pluginScan(t, pluginSigner{"Apple.qlgenerator": codesig.FactsForTest(codesig.Apple, "com.apple.q", "", "Apple", "")}).Items()
	if len(items) != 1 || filepath.Base(items[0].Path) != "Mine.qlgenerator" {
		t.Errorf("%+v", items)
	}
}
