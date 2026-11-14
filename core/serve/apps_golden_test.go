//go:build preentest

package serve

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"gitlab.com/koushamad/preen/core/apps"
	"gitlab.com/koushamad/preen/core/engine"
	"gitlab.com/koushamad/preen/core/paths"
)

const goldenPlist = `<?xml version="1.0" encoding="UTF-8"?><plist version="1.0"><dict>` +
	`<key>CFBundleIdentifier</key><string>com.acme.foo</string><key>CFBundleName</key><string>Acme Foo</string></dict></plist>`

// goldenSystemRoot is the fake system root of the stream being played, or "".
// The normaliser writes it as $SYS, so that paths below it compare the same
// every time.
var goldenSystemRoot string

// appsTree makes a fake system root with one installed app, parts of it, a part
// that matches by name only and an old leftover. The seams of the app index stay
// at their test defaults: nothing asks Launch Services, Spotlight or the real
// process list.
func appsTree(t *testing.T) func(home string) {
	return func(home string) {
		sys, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(paths.SetSystemRootForTest(sys))
		goldenSystemRoot = sys
		t.Cleanup(func() { goldenSystemRoot = "" })
		t.Cleanup(apps.SetLaunchServicesForTest(nil))
		// Spotlight has a date for the bundle, so that every recorded item has a last_used.
		t.Cleanup(apps.SetLastOpenedForTest(func(string) (time.Time, bool) {
			return time.Date(2026, 9, 1, 12, 0, 0, 0, time.UTC), true
		}))
		t.Cleanup(apps.SetRunningIDsForTest(nil))
		t.Cleanup(apps.SetWritableForTest(nil))
		t.Cleanup(engine.SetAllowNotReadyForTest(true))
		rs, err := apps.Roots()
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range rs {
			if err := os.MkdirAll(r.Path, 0o755); err != nil {
				t.Fatal(err)
			}
		}
		root, err := apps.AppRoot()
		if err != nil {
			t.Fatal(err)
		}
		put(t, filepath.Join(root, "Acme Foo.app", "Contents", "Info.plist"), goldenPlist)
		put(t, filepath.Join(home, "Library/Caches/com.acme.foo/c"), "cache")
		put(t, filepath.Join(home, "Library/Application Support/com.acme.foo/x"), "data")
		put(t, filepath.Join(home, "Library/Application Support/Acme Foo/n"), "by name")
		put(t, filepath.Join(home, "Library/Application Support/com.gone.old.app/x"), "data")
		put(t, filepath.Join(home, "Library/Application Scripts/com.gone.old.app/x"), "data")
		old := time.Now().Add(-60 * 24 * time.Hour)
		for _, p := range []string{
			filepath.Join(home, "Library/Application Scripts/com.gone.old.app/x"),
			filepath.Join(home, "Library/Application Scripts/com.gone.old.app"),
			filepath.Join(home, "Library/Application Support/com.gone.old.app/x"),
			filepath.Join(home, "Library/Application Support/com.gone.old.app"),
		} {
			if err := os.Chtimes(p, old, old); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// Point 1: the item events of the applications module carry the app fields, the
// ones of another module carry none (the other recorded streams show that).
func TestGoldenApplicationsItems(t *testing.T) {
	runGolden(t, "apps", appsTree(t))
}
