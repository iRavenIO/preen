//go:build preentest

package engine

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"gitlab.com/koushamad/preen/core/apps"
	"gitlab.com/koushamad/preen/core/paths"
	"gitlab.com/koushamad/preen/core/scanner"
)

const appPlist = `<?xml version="1.0" encoding="UTF-8"?><plist version="1.0"><dict>` +
	`<key>CFBundleIdentifier</key><string>com.acme.foo</string><key>CFBundleName</key><string>Acme Foo</string></dict></plist>`

// appsHome makes a fake home and a fake system root with one installed app, a
// part of it and one old leftover. Only folders are made, so no file of the
// home is looked up in Spotlight. The seams of the app index are at their test
// defaults: nothing here asks Launch Services, Spotlight or the process list.
func appsHome(t *testing.T) string {
	t.Helper()
	home := fakeHome(t)
	t.Cleanup(paths.SetSystemRootForTest(t.TempDir()))
	t.Cleanup(apps.SetLaunchServicesForTest(nil))
	t.Cleanup(apps.SetLastOpenedForTest(nil))
	t.Cleanup(apps.SetRunningIDsForTest(nil))
	t.Cleanup(apps.SetWritableForTest(nil))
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
	put(t, filepath.Join(root, "Acme Foo.app", "Contents", "Info.plist"), appPlist)
	put(t, filepath.Join(home, "Library/Application Support/com.acme.foo/x"), "data")
	put(t, filepath.Join(home, "Library/Application Support/com.gone.old.app/x"), "data")
	// The matcher offers a leftover only when a container, scripts or saved
	// state entry shows its id belonged to an app: this one is a leftover too.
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
	return home
}

// The module is described but not ready, so the engine refuses it, like an
// unknown one, unless a test build says otherwise. With the test option it is
// scanned through the engine, with the index from package apps.
func TestEngineRefusesApplicationsUnlessTheTestOptionIsSet(t *testing.T) {
	home := appsHome(t)
	e := newEngine(t, newFakes())
	if e.cat.ModuleReady("applications") {
		t.Fatal("the applications module is ready: this test is about a module that is not")
	}

	if _, err := e.Scan(context.Background(), []string{"applications"}, nil); !errors.Is(err, scanner.ErrUnknownModule) {
		t.Fatalf("without the option: err = %v, want ErrUnknownModule", err)
	}
	if _, err := e.Scan(context.Background(), []string{"cleanup", "applications"}, nil); !errors.Is(err, scanner.ErrUnknownModule) {
		t.Errorf("a scan that includes the module without the option: err = %v", err)
	}

	restore := SetAllowNotReadyForTest(true)
	var emitted []scanner.Item
	sess, err := e.Scan(context.Background(), []string{"applications"}, func(it scanner.Item) { emitted = append(emitted, it) })
	if err != nil {
		restore()
		t.Fatalf("with the option: %v", err)
	}
	items := byPath(sess.Items())
	part, ok := items[filepath.Join(home, "Library/Application Support/com.acme.foo")]
	if !ok || part.Module != "applications" || part.RuleID != "apps.part" || part.App != "com.acme.foo" || part.AppKey == "" {
		t.Errorf("part: %+v", part)
	}
	left, ok := items[filepath.Join(home, "Library/Application Support/com.gone.old.app")]
	if !ok || left.RuleID != "apps.leftover" || left.Group != "leftovers" || left.Preselected {
		t.Errorf("leftover: %+v", left)
	}
	// The part, its evidence entry, the leftover, and the app's own bundle.
	if len(emitted) != len(sess.Items()) || len(emitted) != 4 {
		t.Errorf("emitted %d, session %d, want 4", len(emitted), len(sess.Items()))
	}
	if got, ok := e.Session(sess.ID()); !ok || got != sess {
		t.Error("the session was not registered")
	}

	// The option is only for the test that sets it.
	restore()
	if _, err := e.Scan(context.Background(), []string{"applications"}, nil); !errors.Is(err, scanner.ErrUnknownModule) {
		t.Errorf("after the option was put back: err = %v", err)
	}
	// And it opens nothing else: an unknown module is still unknown.
	defer SetAllowNotReadyForTest(true)()
	if _, err := e.Scan(context.Background(), []string{"nosuchmodule"}, nil); !errors.Is(err, scanner.ErrUnknownModule) {
		t.Errorf("unknown module with the option: err = %v", err)
	}
}

// The engine wires the app index into the scanner it builds.
func TestEngineWiresTheAppIndex(t *testing.T) {
	appsHome(t)
	e := newEngine(t, newFakes())
	if e.scanner.Apps == nil {
		t.Error("the scanner has no app index source")
	}
	if e.scanner.Roots == nil {
		t.Error("the scanner lost its roots")
	}
}
