//go:build preentest

package paths

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// fakeRoots sets a fake home and, beside it and never inside it, a fake
// system root. Each holds an Applications folder.
func fakeRoots(t *testing.T) (home, sys string) {
	t.Helper()
	home = fakeHome(t)
	sys = t.TempDir()
	t.Cleanup(SetSystemRootForTest(sys))
	for _, d := range []string{home + "/Applications", sys + "/Applications"} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return home, sys
}

func mk(t *testing.T, dirs ...string) {
	t.Helper()
	for _, d := range dirs {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

func mustPanic(t *testing.T, what string, f func()) {
	t.Helper()
	defer func() {
		t.Helper()
		if recover() == nil {
			t.Errorf("%s: no panic", what)
		}
	}()
	f()
}

func TestCheckBundleAllowedShapes(t *testing.T) {
	home, sys := fakeRoots(t)
	for _, root := range []string{sys + "/Applications", home + "/Applications"} {
		mk(t, root+"/Safari.app", root+"/Utilities/Terminal.app", root+"/Adobe Suite/Photo Editor.app",
			root+"/Upper.APP", root+"/Mixed.App", root+"/a b c.app", root+"/Utilities.app.bak/Inner.app",
			root+"/Dotted.name.app")
		for _, p := range []string{
			root + "/Safari.app", root + "/Utilities/Terminal.app", root + "/Adobe Suite/Photo Editor.app",
			root + "/Upper.APP", root + "/Mixed.App", root + "/a b c.app", root + "/Utilities.app.bak/Inner.app",
			root + "/Dotted.name.app",
		} {
			if v := CheckBundle(p); !v.Allowed || v.Reason != ReasonNone {
				t.Errorf("CheckBundle(%q) = %+v, want allowed", p, v)
			}
		}
	}
}

// The folders may be spelled in their resolved form too: a temporary folder
// sits behind a link, and so may a home.
func TestCheckBundleResolvedSpelling(t *testing.T) {
	base := t.TempDir()
	realHome := filepath.Join(base, "realhome")
	mk(t, realHome+"/Applications/X.app")
	linkedHome := filepath.Join(base, "linkedhome")
	if err := os.Symlink(realHome, linkedHome); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(SetRootForTest(linkedHome))
	realSys := t.TempDir()
	mk(t, realSys+"/Applications/Y.app")
	linkedSys := filepath.Join(t.TempDir(), "linkedsys")
	if err := os.Symlink(realSys, linkedSys); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(SetSystemRootForTest(linkedSys))
	r, _ := filepath.EvalSymlinks(realHome)
	rs, _ := filepath.EvalSymlinks(realSys)
	for _, p := range []string{
		linkedHome + "/Applications/X.app", r + "/Applications/X.app",
		linkedSys + "/Applications/Y.app", rs + "/Applications/Y.app",
	} {
		if v := CheckBundle(p); !v.Allowed {
			t.Errorf("CheckBundle(%q) = %+v, want allowed", p, v)
		}
	}
	// The plain spelling of the real folder that is not the root's own
	// spelling stays outside.
	if v := CheckBundle(realHome + "/Applications/X.app"); v.Allowed != (realHome == r) {
		t.Errorf("unrelated spelling of the home: %+v", v)
	}
}

func TestCheckBundleRefusals(t *testing.T) {
	home, sys := fakeRoots(t)
	outside := t.TempDir()
	sa, ha := sys+"/Applications", home+"/Applications"

	mk(t, sa+"/Folder", sa+"/Folder/Deep/X.app", sa+"/Real/X.app", sa+"/Outer.app/Inner.app",
		sa+"/Outer.app/Sub/Inner.app", sa+"/.Hidden/X.app", sa+"/Folder/.Hidden.app",
		sa+"/Foo.app.app/X.app", sa+"/Foo.APP/X.app",
		sys+"/System/Applications/Calculator.app", sys+"/System/Library/CoreServices/Finder.app",
		ha+"/Folder", ha+"/Real/X.app", ha+"/Outer.app/Inner.app",
		home+"/Documents/Stray.app", home+"/Library/Stray.app", outside+"/Elsewhere.app",
		sys+"/Other/Stray.app", sys+"/Stray.app", sa+"/FileFolder")
	if err := os.WriteFile(sa+"/File.app", []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sa+"/FileFolder/X.app", []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sa+"/NotAFolder", []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	links := map[string]string{
		sa + "/Link.app":         sa + "/Real/X.app",
		sa + "/LinkFolder":       sa + "/Real",
		sa + "/Real/Inner.app":   sa + "/Real/X.app",
		ha + "/Link.app":         ha + "/Real/X.app",
		ha + "/LinkFolder":       ha + "/Real",
		sa + "/ToHome.app":       home + "/Documents/Stray.app",
		sa + "/ToSystem.app":     sys + "/System/Applications/Calculator.app",
		sa + "/DanglingLink.app": sa + "/nowhere.app",
		sa + "/LinkFolderOut":    outside,
		sa + "/RelativeLink.app": "Real/X.app",
		sys + "/System/Link.app": sa + "/Real/X.app",
	}
	for l, target := range links {
		if err := os.Symlink(target, l); err != nil {
			t.Fatal(err)
		}
	}
	mk(t, outside+"/Escape.app")
	if err := os.Symlink(outside+"/Escape.app", sa+"/Real/Escape.app"); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name   string
		path   string
		reason Reason
	}{
		{"relative", "Applications/X.app", ReasonNotAbsolute},
		{"empty", "", ReasonNotAbsolute},
		{"tilde", "~/Applications/X.app", ReasonNotAbsolute},
		{"double slash", sa + "//Real/X.app", ReasonUnresolvable},
		{"dot component", sa + "/./Real/X.app", ReasonUnresolvable},
		{"dotdot component", sa + "/Real/../Real/X.app", ReasonUnresolvable},
		{"dotdot out", sa + "/../Applications/Real/X.app", ReasonUnresolvable},
		{"trailing slash", sa + "/Real/X.app/", ReasonUnresolvable},
		{"nul byte", sa + "/Real/X.app\x00", ReasonUnresolvable},
		{"nul byte inside", sa + "/Re\x00al/X.app", ReasonUnresolvable},

		{"system app folder itself", sa, ReasonBundleShape},
		{"home app folder itself", ha, ReasonBundleShape},
		{"folder only", sa + "/Folder", ReasonBundleShape},
		{"home folder only", ha + "/Folder", ReasonBundleShape},
		{"depth three", sa + "/Folder/Deep/X.app", ReasonBundleShape},
		{"bundle inside bundle", sa + "/Outer.app/Inner.app", ReasonBundleShape},
		{"bundle inside bundle, home", ha + "/Outer.app/Inner.app", ReasonBundleShape},
		{"deep inside bundle", sa + "/Outer.app/Sub/Inner.app", ReasonBundleShape},
		{"file inside bundle", sa + "/Outer.app/Contents", ReasonBundleShape},
		{"folder ends in .app, upper case", sa + "/Foo.APP/X.app", ReasonBundleShape},
		{"folder ends in .app twice", sa + "/Foo.app.app/X.app", ReasonBundleShape},
		{"hidden folder", sa + "/.Hidden/X.app", ReasonBundleShape},
		{"hidden bundle", sa + "/.Hidden.app", ReasonBundleShape},
		{"hidden bundle in folder", sa + "/Folder/.Hidden.app", ReasonBundleShape},
		{"name empty", sa + "/.app", ReasonBundleShape},
		{"no suffix", sa + "/Folder/Tool", ReasonBundleShape},
		{"suffix in the middle", sa + "/Safari.app.bak", ReasonBundleShape},
		{"suffix without a dot", sa + "/Safariapp", ReasonBundleShape},
		{"wrong suffix", sa + "/Safari.pkg", ReasonBundleShape},

		{"file named X.app", sa + "/File.app", ReasonNotDirectory},
		{"folder is a file", sa + "/NotAFolder/X.app", ReasonNotDirectory},
		{"file in a folder", sa + "/FileFolder/X.app", ReasonNotDirectory},
		{"missing bundle", sa + "/Missing.app", ReasonGone},
		{"missing in home", ha + "/Missing.app", ReasonGone},
		{"missing in folder", sa + "/Folder/Missing.app", ReasonGone},
		{"missing folder", sa + "/NoFolder/X.app", ReasonGone},
		{"below a file", sa + "/File.app/X.app", ReasonBundleShape},

		{"link named X.app", sa + "/Link.app", ReasonBundleLink},
		{"link named X.app, home", ha + "/Link.app", ReasonBundleLink},
		{"link folder", sa + "/LinkFolder/X.app", ReasonBundleLink},
		{"link folder, home", ha + "/LinkFolder/X.app", ReasonBundleLink},
		{"link folder out of the root", sa + "/LinkFolderOut/Escape.app", ReasonBundleLink},
		{"link in a folder", sa + "/Real/Inner.app", ReasonBundleLink},
		{"link out of the root", sa + "/Real/Escape.app", ReasonBundleLink},
		{"link to the home", sa + "/ToHome.app", ReasonBundleLink},
		{"link to /System", sa + "/ToSystem.app", ReasonBundleLink},
		{"dangling link", sa + "/DanglingLink.app", ReasonBundleLink},
		{"relative link", sa + "/RelativeLink.app", ReasonBundleLink},

		{"under /System", sys + "/System/Applications/Calculator.app", ReasonBundleSystem},
		{"deeper under /System", sys + "/System/Library/CoreServices/Finder.app", ReasonBundleSystem},
		{"link under /System", sys + "/System/Link.app", ReasonBundleSystem},
		{"/System itself", sys + "/System", ReasonBundleSystem},
		{"home, outside ~/Applications", home + "/Documents/Stray.app", ReasonOutsideAppRoots},
		{"home Library", home + "/Library/Stray.app", ReasonOutsideAppRoots},
		{"home itself", home, ReasonOutsideAppRoots},
		{"outside both roots", outside + "/Elsewhere.app", ReasonOutsideAppRoots},
		{"system root, beside Applications", sys + "/Stray.app", ReasonOutsideAppRoots},
		{"system root, other folder", sys + "/Other/Stray.app", ReasonOutsideAppRoots},
		{"system root itself", sys, ReasonOutsideAppRoots},
		{"real /Applications in a test build", "/Applications/Safari.app", ReasonOutsideAppRoots},
		{"root", "/", ReasonOutsideAppRoots},
		{"root case differs", sys + "/APPLICATIONS/Real/X.app", ReasonOutsideAppRoots},
		{"home root case differs", home + "/applications/Real/X.app", ReasonOutsideAppRoots},
		{"sibling prefix", sa + "-other/X.app", ReasonOutsideAppRoots},
		{"home sibling prefix", ha + "Extra/X.app", ReasonOutsideAppRoots},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			v := CheckBundle(c.path)
			if v.Allowed || v.Reason != c.reason {
				t.Fatalf("CheckBundle(%q) = %+v, want reason %q", c.path, v, c.reason)
			}
		})
	}
}

// An app folder that is a link, or missing, is not a way in.
func TestCheckBundleAppFolderIsALink(t *testing.T) {
	home, sys := fakeRoots(t)
	elsewhere := t.TempDir()
	mk(t, elsewhere+"/X.app")
	for _, root := range []string{sys + "/Applications", home + "/Applications"} {
		if err := os.Remove(root); err != nil {
			t.Fatal(err)
		}
		if v := CheckBundle(root + "/X.app"); v.Reason != ReasonGone {
			t.Errorf("missing app folder: %+v", v)
		}
		if err := os.Symlink(elsewhere, root); err != nil {
			t.Fatal(err)
		}
		if v := CheckBundle(root + "/X.app"); v.Allowed || v.Reason != ReasonBundleLink {
			t.Errorf("linked app folder %s: %+v", root, v)
		}
	}
}

// A link in the folder above the bundle that the path does not show is the
// same refusal, even when the link points inside the app folder.
func TestCheckBundleLinkedParentAboveRoot(t *testing.T) {
	base := t.TempDir()
	realSys := filepath.Join(base, "real")
	mk(t, realSys+"/Applications/X.app")
	t.Cleanup(SetRootForTest(t.TempDir()))
	t.Cleanup(SetSystemRootForTest(realSys))
	if v := CheckBundle(realSys + "/Applications/X.app"); !v.Allowed {
		t.Fatalf("plain: %+v", v)
	}
	// Move the folder and put a link where it was: what was resolved at
	// set time no longer matches.
	moved := filepath.Join(base, "moved")
	if err := os.Rename(realSys, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(moved, realSys); err != nil {
		t.Fatal(err)
	}
	if v := CheckBundle(realSys + "/Applications/X.app"); v.Allowed {
		t.Errorf("a root that turned into a link is allowed: %+v", v)
	}
}

func TestCheckBundleVerdictNamesTheRoot(t *testing.T) {
	home, sys := fakeRoots(t)
	mk(t, sys+"/Applications/Missing", home+"/Applications/Sub")
	if v := CheckBundle(sys + "/Applications/Missing.app"); v.Protected != "/Applications" {
		t.Errorf("system root not named: %+v", v)
	}
	if v := CheckBundle(home + "/Applications/Missing.app"); v.Protected != "~/Applications" {
		t.Errorf("home root not named: %+v", v)
	}
}

// Check and CheckResolved stay as they are: a bundle under the fake system
// root is outside the home, and even a bundle in the home's Applications
// folder gets the answer of the ordinary check.
func TestCheckRefusesBundlesOutsideTheHome(t *testing.T) {
	home, sys := fakeRoots(t)
	mk(t, sys+"/Applications/X.app", sys+"/Applications/Utilities/Y.app", home+"/Applications/Z.app")
	for _, p := range []string{
		sys + "/Applications/X.app", sys + "/Applications/Utilities/Y.app",
		sys + "/Applications", sys,
	} {
		if v := Check(p); v.Allowed || v.Reason != ReasonOutsideHome || v.Protected != "~" {
			t.Errorf("Check(%q) = %+v, want outside-home", p, v)
		}
		if v := CheckResolved(p); v.Allowed {
			t.Errorf("CheckResolved(%q) = %+v, want refused", p, v)
		}
	}
	r, _ := filepath.EvalSymlinks(sys)
	if v := Check(r + "/Applications/X.app"); v.Allowed || v.Reason != ReasonOutsideHome {
		t.Errorf("Check on the resolved spelling = %+v", v)
	}
	if v := Check(home + "/Applications"); v.Reason != ReasonRootEqual || v.Protected != "~/Applications" {
		t.Errorf("Check(~/Applications) = %+v", v)
	}
}

// A new app folder is root protected; items inside stay allowed.
func TestAppLocationFoldersAreRootProtected(t *testing.T) {
	home := fakeHome(t)
	for _, e := range []string{
		"~/Applications", "~/Library/LaunchAgents", "~/Library/Saved Application State",
		"~/Library/HTTPStorages", "~/Library/WebKit", "~/Library/Application Scripts",
	} {
		p := filepath.Join(home, strings.TrimPrefix(e, "~/"))
		if v := Check(p); v.Reason != ReasonRootEqual || v.Protected != e {
			t.Errorf("equal %s: %+v", e, v)
		}
		if v := Check(p + "/com.example.app"); !v.Allowed {
			t.Errorf("item inside %s refused: %+v", e, v)
		}
		if v := Check(p + "/com.example.app/a/b"); !v.Allowed {
			t.Errorf("deep item inside %s refused: %+v", e, v)
		}
		if v := Check(filepath.Join(filepath.Dir(p))); v.Allowed {
			t.Errorf("parent of %s allowed", e)
		}
	}
	// The root list alone, so the subtree list cannot explain the answer.
	saved := subtreeProtected
	subtreeProtected = nil
	defer func() { subtreeProtected = saved }()
	for _, e := range []string{
		"Applications", "Library/LaunchAgents", "Library/Saved Application State",
		"Library/HTTPStorages", "Library/WebKit", "Library/Application Scripts",
	} {
		p := filepath.Join(home, e)
		if v := Check(p); v.Reason != ReasonRootEqual || v.Protected != "~/"+e {
			t.Errorf("list alone, equal %s: %+v", e, v)
		}
		if v := Check(p + "/child"); v.Reason != ReasonNone {
			t.Errorf("list alone, inside %s: %+v", e, v)
		}
	}
	for _, e := range rootProtected {
		if e == "~/Applications" {
			return
		}
	}
	t.Error("~/Applications is not in the root list")
}

func TestSystemRootSeam(t *testing.T) {
	if _, err := SystemPath("relative"); err == nil {
		t.Error("SystemPath accepted a relative name")
	}
	sys := t.TempDir()
	restore := SetSystemRootForTest(sys)
	if !SystemRootSet() {
		t.Error("SystemRootSet is false after the setter")
	}
	if got, err := SystemRoot(); err != nil || got != sys {
		t.Errorf("SystemRoot() = %q, %v, want %q", got, err, sys)
	}
	for name, want := range map[string]string{
		"/Applications": sys + "/Applications", "/System": sys + "/System", "/": sys,
		"/Applications/Utilities": sys + "/Applications/Utilities",
	} {
		if got, err := SystemPath(name); err != nil || got != want {
			t.Errorf("SystemPath(%q) = %q, %v, want %q", name, got, err, want)
		}
	}
	for _, name := range []string{"", "Applications", "/Applications/", "/Applications//X", "/a/../b", "/a/./b", "/x\x00"} {
		if got, err := SystemPath(name); err == nil {
			t.Errorf("SystemPath(%q) = %q, want an error", name, got)
		}
	}
	restore()
	if SystemRootSet() {
		t.Error("restore did not clear the system root")
	}
	if got, err := SystemRoot(); err == nil {
		t.Errorf("SystemRoot() = %q after restore, want an error", got)
	}
	if got, err := SystemPath("/Applications"); err == nil {
		t.Errorf("SystemPath = %q with no root, want an error", got)
	}
}

func TestSystemRootRestoresPrevious(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	ra := SetSystemRootForTest(a)
	rb := SetSystemRootForTest(b)
	if got, _ := SystemRoot(); got != b {
		t.Fatalf("root = %q, want %q", got, b)
	}
	rb()
	if got, _ := SystemRoot(); got != a {
		t.Fatalf("root = %q after restore, want %q", got, a)
	}
	ra()
	if SystemRootSet() {
		t.Fatal("still set")
	}
}

func TestSetSystemRootRefusesBadFolders(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	ok := t.TempDir()
	for name, dir := range map[string]string{
		"empty":         "",
		"relative":      "some/folder",
		"dot":           ".",
		"slash":         "/",
		"trailing":      ok + "/",
		"unclean":       ok + "/./x",
		"dotdot":        ok + "/../" + filepath.Base(ok),
		"double":        ok + "//x",
		"nul":           ok + "\x00",
		"missing":       ok + "/missing",
		"a file":        file,
		"below a file":  file + "/x",
		"slash tricky":  "//",
		"slash dotdot":  "/..",
		"slash dot":     "/.",
		"slash trailer": "///",
	} {
		mustPanic(t, name, func() { SetSystemRootForTest(dir) })
	}
	// A link that resolves to "/" is the same as "/".
	l := filepath.Join(t.TempDir(), "rootlink")
	if err := os.Symlink("/", l); err != nil {
		t.Fatal(err)
	}
	mustPanic(t, "link to /", func() { SetSystemRootForTest(l) })
	if SystemRootSet() {
		t.Error("a refused call left a system root behind")
	}
}

func TestSystemRootNeverOverlapsTheHome(t *testing.T) {
	base := t.TempDir()
	home := filepath.Join(base, "home")
	mk(t, home+"/inside/deeper", base+"/beside")
	restoreHome := SetRootForTest(home)
	defer restoreHome()

	// System root second.
	mustPanic(t, "equal", func() { SetSystemRootForTest(home) })
	mustPanic(t, "inside", func() { SetSystemRootForTest(home + "/inside") })
	mustPanic(t, "deep inside", func() { SetSystemRootForTest(home + "/inside/deeper") })
	mustPanic(t, "contains", func() { SetSystemRootForTest(base) })
	l := filepath.Join(t.TempDir(), "link-into-home")
	if err := os.Symlink(home+"/inside", l); err != nil {
		t.Fatal(err)
	}
	mustPanic(t, "link into the home", func() { SetSystemRootForTest(l) })
	lc := filepath.Join(t.TempDir(), "link-to-base")
	if err := os.Symlink(base, lc); err != nil {
		t.Fatal(err)
	}
	mustPanic(t, "link to a parent of the home", func() { SetSystemRootForTest(lc) })
	if SystemRootSet() {
		t.Fatal("a refused call left a system root behind")
	}
	r := SetSystemRootForTest(base + "/beside")
	r()

	// The home is a link: its resolved form counts too.
	linkedHome := filepath.Join(t.TempDir(), "linkedhome")
	if err := os.Symlink(home, linkedHome); err != nil {
		t.Fatal(err)
	}
	restoreLinked := SetRootForTest(linkedHome)
	mustPanic(t, "plain spelling of the resolved home", func() { SetSystemRootForTest(home) })
	mustPanic(t, "inside the resolved home", func() { SetSystemRootForTest(home + "/inside") })
	restoreLinked()
}

func TestHomeNeverOverlapsTheSystemRoot(t *testing.T) {
	base := t.TempDir()
	sys := filepath.Join(base, "sys")
	mk(t, sys+"/Applications", base+"/beside")
	restoreSys := SetSystemRootForTest(sys)
	defer restoreSys()

	// Home second.
	mustPanic(t, "equal", func() { SetRootForTest(sys) })
	mustPanic(t, "inside", func() { SetRootForTest(sys + "/Applications") })
	mustPanic(t, "contains", func() { SetRootForTest(base) })
	l := filepath.Join(t.TempDir(), "link-into-sys")
	if err := os.Symlink(sys+"/Applications", l); err != nil {
		t.Fatal(err)
	}
	mustPanic(t, "link into the system root", func() { SetRootForTest(l) })
	lc := filepath.Join(t.TempDir(), "link-to-base")
	if err := os.Symlink(base, lc); err != nil {
		t.Fatal(err)
	}
	mustPanic(t, "link to a parent of the system root", func() { SetRootForTest(lc) })
	if TestRootSet() {
		t.Fatal("a refused call left a home behind")
	}
	r := SetRootForTest(base + "/beside")
	r()
}

// With a home and no system root, CheckBundle fails closed; with a system
// root and no home, it does too.
func TestCheckBundleFailsClosedWithoutARoot(t *testing.T) {
	home := fakeHome(t)
	mk(t, home+"/Applications/X.app")

	rootMu.Lock()
	prev := [3]any{sysOverridden, sysOverridePlain, sysOverrideRes}
	sysOverridden, sysOverridePlain, sysOverrideRes = false, "", ""
	rootMu.Unlock()
	restoreSys := func() {
		rootMu.Lock()
		sysOverridden, sysOverridePlain, sysOverrideRes = prev[0].(bool), prev[1].(string), prev[2].(string)
		rootMu.Unlock()
	}
	defer restoreSys()
	if v := CheckBundle(home + "/Applications/X.app"); v.Allowed || v.Reason != ReasonUnresolvable {
		t.Errorf("no system root: %+v", v)
	}
	if v := CheckBundle("/Applications/X.app"); v.Allowed {
		t.Errorf("no system root, real path: %+v", v)
	}

	sys := t.TempDir()
	mk(t, sys+"/Applications/X.app")
	set := SetSystemRootForTest(sys)
	defer set()
	rootMu.Lock()
	hprev := [3]any{overridden, overridePlain, overrideRes}
	overridden, overridePlain, overrideRes = false, "", ""
	rootMu.Unlock()
	defer func() {
		rootMu.Lock()
		overridden, overridePlain, overrideRes = hprev[0].(bool), hprev[1].(string), hprev[2].(string)
		rootMu.Unlock()
	}()
	if v := CheckBundle(sys + "/Applications/X.app"); v.Allowed || v.Reason != ReasonUnresolvable {
		t.Errorf("no home: %+v", v)
	}
}

// The middle folder is not a bundle of any kind: not by its name, in any
// case, and not by a Contents entry of any type inside it.
func TestCheckBundleMiddleFolderIsNotABundle(t *testing.T) {
	home, sys := fakeRoots(t)
	for _, root := range []string{sys + "/Applications", home + "/Applications"} {
		for _, suffix := range []string{
			".app", ".appex", ".xpc", ".framework", ".bundle", ".plugin", ".qlgenerator",
			".mdimporter", ".systemextension", ".prefPane", ".saver", ".kext", ".dext", ".component",
		} {
			for _, spelling := range []string{suffix, strings.ToUpper(suffix), strings.ToLower(suffix)} {
				d := root + "/Pack" + spelling
				mk(t, d+"/X.app")
				if v := CheckBundle(d + "/X.app"); v.Allowed || v.Reason != ReasonBundleShape {
					t.Errorf("CheckBundle(%q) = %+v, want bundle-shape", d+"/X.app", v)
				}
			}
		}
		// Contents as a folder, as a file, as a link and as a dangling link.
		for name, make := range map[string]func(string){
			"dir":      func(p string) { mk(t, p) },
			"file":     func(p string) { _ = os.WriteFile(p, []byte("x"), 0o644) },
			"link":     func(p string) { _ = os.Symlink(root, p) },
			"dangling": func(p string) { _ = os.Symlink(root+"/nowhere", p) },
		} {
			d := root + "/Plain " + name
			mk(t, d+"/X.app")
			make(d + "/Contents")
			if v := CheckBundle(d + "/X.app"); v.Allowed || v.Reason != ReasonBundleShape {
				t.Errorf("Contents as %s: %+v, want bundle-shape", name, v)
			}
		}
		// Folders that only look like packages stay allowed.
		for _, f := range []string{"Tools.d", "v1.2 tools", "Apps.localized", "Bundles", "My.application", "app"} {
			d := root + "/" + f
			mk(t, d+"/X.app")
			if v := CheckBundle(d + "/X.app"); !v.Allowed {
				t.Errorf("CheckBundle(%q) = %+v, want allowed", d+"/X.app", v)
			}
		}
	}
}

// A newline, tab, escape or DEL byte in any component is refused, and so is
// invalid UTF-8; the checks come from the bytes alone, so nothing needs to
// exist.
func TestCheckBundleControlBytes(t *testing.T) {
	home, sys := fakeRoots(t)
	for _, root := range []string{sys + "/Applications", home + "/Applications"} {
		for name, p := range map[string]string{
			"newline in the bundle":   root + "/Ev\nil.app",
			"tab in the bundle":       root + "/Tab\tbed.app",
			"escape in the bundle":    root + "/Tab\t\x1b[31m.app",
			"del in the bundle":       root + "/Del\x7f.app",
			"newline in the folder":   root + "/Fol\nder/X.app",
			"escape in the folder":    root + "/\x1b[2JFolder/X.app",
			"control at the end":      root + "/X.app\n",
			"unit separator":          root + "/A\x1fB.app",
			"invalid UTF-8":           root + "/Bad\xff.app",
			"invalid UTF-8 in folder": root + "/Bad\xc3/X.app",
		} {
			if v := CheckBundle(p); v.Allowed || v.Reason != ReasonBundleShape {
				t.Errorf("%s: CheckBundle(%q) = %+v, want bundle-shape", name, p, v)
			}
		}
	}
	// NUL stays unresolvable, as before.
	if v := CheckBundle(sys + "/Applications/X\x00.app"); v.Reason != ReasonUnresolvable {
		t.Errorf("NUL: %+v", v)
	}
}

// Errors from the file system other than "not there" fail closed.
func TestCheckBundleStatErrors(t *testing.T) {
	_, sys := fakeRoots(t)
	sa := sys + "/Applications"
	long := strings.Repeat("a", 300) + ".app"
	if v := CheckBundle(sa + "/" + long); v.Allowed || v.Reason != ReasonUnresolvable {
		t.Errorf("name too long: %+v", v)
	}
	mk(t, sa+"/Folder")
	if v := CheckBundle(sa + "/Folder/" + long); v.Allowed || v.Reason != ReasonUnresolvable {
		t.Errorf("name too long in a folder: %+v", v)
	}
	lockedDir(t, sa+"/Locked")
	if v := CheckBundle(sa + "/Locked/X.app"); v.Allowed || v.Reason != ReasonUnresolvable {
		t.Errorf("folder without access: %+v", v)
	}
}

// The folder rules that the overlap rule of the test roots keeps out of
// reach are tested through the function that takes the roots.
func TestCheckBundleRootsUnderSystem(t *testing.T) {
	_, sys := fakeRoots(t)
	fakeHomeUnderSystem := sys + "/System/Users/me"
	mk(t, fakeHomeUnderSystem+"/Applications/X.app", sys+"/Applications/Y.app")
	p := fakeHomeUnderSystem + "/Applications/X.app"
	if v := checkBundle(p, fakeHomeUnderSystem, fakeHomeUnderSystem, sys, sys); v.Allowed || v.Reason != ReasonBundleSystem {
		t.Errorf("app folder under /System: %+v", v)
	}
	// The same call with a home beside the system root has no such refusal
	// from the /System rule.
	if v := checkBundle(sys+"/Applications/Y.app", "/nowhere/home", "/nowhere/home", sys, sys); v.Reason == ReasonBundleSystem {
		t.Errorf("a system app refused as /System: %+v", v)
	}
}

// The overlap rule is checked on every read, so a pair that arose through a
// restore fails closed. This is the order that got through when the rule
// was checked only when setting.
func TestOverlapAfterRestoreFailsClosed(t *testing.T) {
	base := t.TempDir()
	h1, h2 := filepath.Join(base, "h1"), filepath.Join(base, "h2")
	mk(t, h1+"/inner/Applications/X.app", h2)
	restoreH1 := SetRootForTest(h1)
	restoreH2 := SetRootForTest(h2)
	restoreSys := SetSystemRootForTest(h1 + "/inner") // checked against h2: fine
	restoreH2()                                       // h1 comes back and overlaps the system root
	defer func() {
		restoreSys()
		restoreH1()
	}()
	if p, r := root(); p != "" || r != "" {
		t.Errorf("root() = %q, %q during an overlap, want empty", p, r)
	}
	if p, r := sysRoot(); p != "" || r != "" {
		t.Errorf("sysRoot() = %q, %q during an overlap, want empty", p, r)
	}
	if _, err := SystemRoot(); err == nil {
		t.Error("SystemRoot succeeded during an overlap")
	}
	if _, err := SystemPath("/Applications"); err == nil {
		t.Error("SystemPath succeeded during an overlap")
	}
	if _, err := Expand("~/x"); err == nil {
		t.Error("Expand succeeded during an overlap")
	}
	if _, err := NewChecker(); err == nil {
		t.Error("NewChecker succeeded during an overlap")
	}
	for _, p := range []string{h1 + "/inner/Applications/X.app", h1 + "/x"} {
		if v := CheckBundle(p); v.Allowed {
			t.Errorf("CheckBundle(%q) allowed during an overlap: %+v", p, v)
		}
		if v := Check(p); v.Allowed {
			t.Errorf("Check(%q) allowed during an overlap: %+v", p, v)
		}
	}
	// The other order of restores: the system root goes first and the home
	// that overlapped it is the one left.
	restoreSys()
	if p, _ := root(); p != h1 {
		t.Errorf("root() = %q after the system root went, want %q", p, h1)
	}
	if _, err := SystemRoot(); err == nil {
		t.Error("SystemRoot succeeded with none set")
	}
	restoreSys = func() {}
}

func TestSetRootRefusesRelativePath(t *testing.T) {
	home := fakeHome(t)
	for _, d := range []string{"", "relhome", "./relhome", "../x"} {
		mustPanic(t, "relative "+d, func() { SetRootForTest(d) })
	}
	if p, _ := root(); p != home {
		t.Fatalf("a refused call changed the home to %q", p)
	}
}

// Check refuses a bundle that a protected path points into, under either
// app folder, by the answer of the one check that owns the lists.
func TestCheckBundleMeetsProtectedLists(t *testing.T) {
	home, sys := fakeRoots(t)
	mk(t, home+"/Applications/H.app/Contents/MacOS", sys+"/Applications/S.app/Contents/MacOS",
		sys+"/Applications/Folder/F.app/Contents/MacOS", home+"/.config", home+"/Library/Application Support")
	for _, p := range []string{home + "/Applications/H.app", sys + "/Applications/S.app", sys + "/Applications/Folder/F.app"} {
		if v := CheckBundle(p); !v.Allowed {
			t.Fatalf("control: CheckBundle(%q) = %+v", p, v)
		}
	}
	// A protected folder that is a link into a bundle: the bundle contains
	// the protected entry's resolved form.
	links := map[string]string{
		home + "/.config/op":                              home + "/Applications/H.app/Contents",
		home + "/Library/Application Support/AddressBook": sys + "/Applications/S.app/Contents/MacOS",
		home + "/.config/gcloud":                          sys + "/Applications/Folder/F.app/Contents",
	}
	for l, target := range links {
		if err := os.Symlink(target, l); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []string{home + "/Applications/H.app", sys + "/Applications/S.app", sys + "/Applications/Folder/F.app"} {
		v := CheckBundle(p)
		if v.Allowed || v.Reason != ReasonSubtreeContains {
			t.Errorf("CheckBundle(%q) = %+v, want subtree-contains", p, v)
		}
	}
}

// A volume mounted over the bundle or over the folder is another device.
func TestCheckBundleOtherDevice(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("needs hdiutil")
	}
	home, sys := fakeRoots(t)
	for _, root := range []string{sys + "/Applications", home + "/Applications"} {
		onVolume := func(mountpoint string) {
			t.Helper()
			img := filepath.Join(t.TempDir(), "v.dmg")
			if out, err := exec.Command("hdiutil", "create", "-quiet", "-size", "2m", "-fs", "HFS+", "-volname", "preentest", img).CombinedOutput(); err != nil {
				t.Skip("hdiutil create:", err, string(out))
			}
			if out, err := exec.Command("hdiutil", "attach", "-quiet", "-nobrowse", "-noverify", "-mountpoint", mountpoint, img).CombinedOutput(); err != nil {
				t.Skip("hdiutil attach:", err, string(out))
			}
			t.Cleanup(func() { _ = exec.Command("hdiutil", "detach", "-quiet", "-force", mountpoint).Run() })
		}
		mk(t, root+"/Mounted.app", root+"/MountedFolder", root+"/Same.app")
		onVolume(root + "/Mounted.app")
		onVolume(root + "/MountedFolder")
		if err := os.Mkdir(root+"/MountedFolder/X.app", 0o755); err != nil {
			t.Skip("cannot write on the volume:", err)
		}
		for _, p := range []string{root + "/Mounted.app", root + "/MountedFolder/X.app"} {
			if v := CheckBundle(p); v.Allowed || v.Reason != ReasonOtherDevice {
				t.Errorf("CheckBundle(%q) = %+v, want other-device", p, v)
			}
		}
		if v := CheckBundle(root + "/Same.app"); !v.Allowed {
			t.Errorf("a bundle on the device of its folder is refused: %+v", v)
		}
	}
}
