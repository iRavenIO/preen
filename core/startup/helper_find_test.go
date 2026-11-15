//go:build preentest

package startup

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// helperWorld is a fake Mac with an installed app, Foo, and an app service of
// it that launchd reports with the given program identifier.
type helperWorld struct {
	*fakeMac
	app string
}

func newHelperWorld(t *testing.T, programID string) *helperWorld {
	t.Helper()
	m := newMac(t)
	app := filepath.Join(m.sys, "Applications", "Foo.app")
	put(t, filepath.Join(app, "Contents/Info.plist"), m.plistInfo("Foo", "com.foo.app"))
	m.base()
	m.set("print gui/501", 0, domainText("gui/501", "0 0 com.foo.svc"))
	m.set("print gui/501/com.foo.svc", 0, appServiceText("gui/501", "com.foo.svc", "com.foo.app", programID))
	if r, err := filepath.EvalSymlinks(app); err == nil {
		app = r // the index names the app by its resolved path
	}
	return &helperWorld{fakeMac: m, app: app}
}

// helper writes a helper bundle with its own bundle id.
func (w *helperWorld) helper(name, id string) string {
	p := filepath.Join(w.app, "Contents/Library/LoginItems", name)
	put(w.t, filepath.Join(p, "Contents/Info.plist"), w.plistInfo(name, id))
	return p
}

func (w *helperWorld) row(label string) Row {
	w.t.Helper()
	snap, err := Take(context.Background())
	if err != nil {
		w.t.Fatal(err)
	}
	return rowNamed(w.t, snap, label)
}

// unknownProgram checks the three marks of a program that is not known: none,
// not hidden, state unknown, and not broken.
func unknownProgram(t *testing.T, r Row) {
	t.Helper()
	if r.Program != "" || r.ProgramHidden || r.ProgramState != Unknown || r.Broken {
		t.Errorf("program %q hidden %v state %s broken %v (%q), want none, not hidden, unknown, not broken",
			r.Program, r.ProgramHidden, r.ProgramState, r.Broken, r.BrokenWhy)
	}
}

// The program identifier of an app service that has no slash is the bundle id
// of a helper inside the app. The program is that bundle, and a missing bundle
// never makes the row broken.
func TestAppServiceProgramIdentifierIsTheIDOfAHelperBundle(t *testing.T) {
	t.Run("found by id", func(t *testing.T) {
		w := newHelperWorld(t, "com.foo.app.launcher")
		want := w.helper("Launcher.app", "com.foo.app.launcher")
		w.helper("Other.app", "com.foo.app.other")
		r := w.row("com.foo.svc")
		if r.Program != want || r.ProgramState != ProgramPresent || r.Broken || r.ProgramHidden {
			t.Errorf("%+v", r)
		}
	})
	t.Run("the id is compared without regard to case", func(t *testing.T) {
		w := newHelperWorld(t, "COM.Foo.App.Launcher")
		want := w.helper("Launcher.app", "com.foo.app.launcher")
		if r := w.row("com.foo.svc"); r.Program != want || r.Broken {
			t.Errorf("%+v", r)
		}
	})
	t.Run("no bundle has the id", func(t *testing.T) {
		w := newHelperWorld(t, "com.foo.app.launcher")
		w.helper("Other.app", "com.foo.app.other")
		unknownProgram(t, w.row("com.foo.svc"))
	})
	t.Run("no LoginItems folder", func(t *testing.T) {
		w := newHelperWorld(t, "com.foo.app.launcher")
		unknownProgram(t, w.row("com.foo.svc"))
	})
	t.Run("the folder cannot be read", func(t *testing.T) {
		w := newHelperWorld(t, "com.foo.app.launcher")
		w.helper("Launcher.app", "com.foo.app.launcher")
		dir := filepath.Join(w.app, "Contents/Library/LoginItems")
		if err := os.Chmod(dir, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.Chmod(dir, 0o755) })
		unknownProgram(t, w.row("com.foo.svc"))
	})
	t.Run("a link in the way", func(t *testing.T) {
		w := newHelperWorld(t, "com.foo.app.launcher")
		elsewhere := filepath.Join(w.sys, "elsewhere/LoginItems")
		put(t, filepath.Join(elsewhere, "Launcher.app/Contents/Info.plist"), w.plistInfo("Launcher", "com.foo.app.launcher"))
		if err := os.MkdirAll(filepath.Join(w.app, "Contents/Library"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(elsewhere, filepath.Join(w.app, "Contents/Library/LoginItems")); err != nil {
			t.Fatal(err)
		}
		unknownProgram(t, w.row("com.foo.svc"))
	})
	t.Run("the helper is a link", func(t *testing.T) {
		w := newHelperWorld(t, "com.foo.app.launcher")
		real := filepath.Join(w.sys, "elsewhere/Launcher.app")
		put(t, filepath.Join(real, "Contents/Info.plist"), w.plistInfo("Launcher", "com.foo.app.launcher"))
		if err := os.MkdirAll(filepath.Join(w.app, "Contents/Library/LoginItems"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(real, filepath.Join(w.app, "Contents/Library/LoginItems/Launcher.app")); err != nil {
			t.Fatal(err)
		}
		unknownProgram(t, w.row("com.foo.svc"))
	})
	t.Run("only 64 entries are looked at", func(t *testing.T) {
		w := newHelperWorld(t, "com.foo.app.late")
		for i := 0; i < 70; i++ {
			w.helper(fmt.Sprintf("A%02d.app", i), fmt.Sprintf("com.foo.app.n%02d", i))
		}
		late := w.helper("Z.app", "com.foo.app.late")
		unknownProgram(t, w.row("com.foo.svc"))
		if _, err := os.Lstat(late); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("a helper among the first 64 is found", func(t *testing.T) {
		w := newHelperWorld(t, "com.foo.app.n03")
		for i := 0; i < 70; i++ {
			w.helper(fmt.Sprintf("A%02d.app", i), fmt.Sprintf("com.foo.app.n%02d", i))
		}
		if r := w.row("com.foo.svc"); r.Program != filepath.Join(w.app, "Contents/Library/LoginItems/A03.app") || r.Broken {
			t.Errorf("%+v", r)
		}
	})
	t.Run("not shaped like a bundle id", func(t *testing.T) {
		w := newHelperWorld(t, "launcher")
		w.helper("launcher", "launcher")
		unknownProgram(t, w.row("com.foo.svc"))
	})
	t.Run("an identifier with a slash is a path in the bundle", func(t *testing.T) {
		w := newHelperWorld(t, "Contents/MacOS/helper")
		put(t, filepath.Join(w.app, "Contents/MacOS/helper"), "x")
		if r := w.row("com.foo.svc"); r.Program != filepath.Join(w.app, "Contents/MacOS/helper") || r.ProgramState != ProgramPresent || r.Broken {
			t.Errorf("present: %+v", r)
		}
	})
	t.Run("a vetted path that does not exist is missing", func(t *testing.T) {
		w := newHelperWorld(t, "Contents/MacOS/helper")
		if r := w.row("com.foo.svc"); r.Program != filepath.Join(w.app, "Contents/MacOS/helper") || r.ProgramState != ProgramMissing || !r.Broken {
			t.Errorf("missing: %+v", r)
		}
	})
}

// A login helper of the map that no bundle explains has no program and is not
// broken while its app is installed.
func TestLoginHelperOfTheMapWithoutABundleHasNoProgram(t *testing.T) {
	w := newHelperWorld(t, "com.foo.app.launcher")
	put(t, filepath.Join(w.sys, "private/var/db/com.apple.xpc.launchd/loginitems.501.plist"),
		launchPlistText(`<key>com.foo.recorded</key><string>com.foo.app</string>`))
	unknownProgram(t, w.row("com.foo.recorded"))
}
