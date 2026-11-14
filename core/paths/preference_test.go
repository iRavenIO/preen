//go:build preentest

package paths

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// prefHome makes a fake home with Library/Preferences and returns it.
func prefHome(t *testing.T) (home, prefs string) {
	t.Helper()
	home = t.TempDir()
	t.Cleanup(SetRootForTest(home))
	prefs = home + "/Library/Preferences"
	mk(t, prefs)
	return home, prefs
}

func writeFile(t *testing.T, p string) {
	t.Helper()
	if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestCheckPreferenceAllowedShapes(t *testing.T) {
	_, prefs := prefHome(t)
	for _, n := range []string{
		"com.example.app.plist", "a.b.plist", "com.example.app-1_x.plist", "COM.Example.App.plist",
		"org.9.plist", "com.example.sub.part.plist", "a-b.c_d.plist", "-.-.plist",
		"com.applesauce.x.plist", "apple.com.x.plist", "com.example.apple.plist", "groups.example.app.plist",
		"example.group.app.plist",
	} {
		writeFile(t, prefs+"/"+n)
		if v := CheckPreference(prefs + "/" + n); !v.Allowed || v.Reason != ReasonNone {
			t.Errorf("CheckPreference(%q) = %+v, want allowed", n, v)
		}
		// The general checks keep refusing the very same path.
		for fn, check := range map[string]func(string) Verdict{"Check": Check, "CheckResolved": CheckResolved} {
			if v := check(prefs + "/" + n); v.Allowed || v.Reason != ReasonSubtreeInside || v.Protected != "~/Library/Preferences" {
				t.Errorf("%s(%q) = %+v, want subtree-inside ~/Library/Preferences", fn, n, v)
			}
		}
		if v := newCheckerMust(t).Check(prefs + "/" + n); v.Allowed {
			t.Errorf("Checker.Check allowed %q", n)
		}
	}
}

// newCheckerMust is a small helper for the table above.
func newCheckerMust(t *testing.T) *Checker {
	t.Helper()
	c, err := NewChecker()
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// The home behind a link: the written and the resolved spelling both pass.
func TestCheckPreferenceResolvedHome(t *testing.T) {
	base := t.TempDir()
	real := filepath.Join(base, "realhome")
	mk(t, real+"/Library/Preferences")
	writeFile(t, real+"/Library/Preferences/com.example.app.plist")
	linked := filepath.Join(base, "linkedhome")
	if err := os.Symlink(real, linked); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(SetRootForTest(linked))
	res, _ := filepath.EvalSymlinks(real)
	for _, p := range []string{
		linked + "/Library/Preferences/com.example.app.plist",
		res + "/Library/Preferences/com.example.app.plist",
	} {
		if v := CheckPreference(p); !v.Allowed {
			t.Errorf("CheckPreference(%q) = %+v, want allowed", p, v)
		}
		if v := Check(p); v.Allowed || v.Reason != ReasonSubtreeInside {
			t.Errorf("Check(%q) = %+v", p, v)
		}
	}
	// A third spelling that is neither of the two is outside the shape.
	if res != real {
		if v := CheckPreference(real + "/Library/Preferences/com.example.app.plist"); v.Allowed {
			t.Errorf("unrelated spelling allowed: %+v", v)
		}
	}
}

func TestCheckPreferenceRefusals(t *testing.T) {
	home, prefs := prefHome(t)
	elsewhere := t.TempDir()
	mk(t, prefs+"/x.y.plist", prefs+"/ByHost", prefs+"/Folder/Deep", home+"/Documents", elsewhere)
	writeFile(t, prefs+"/foo.plist")
	writeFile(t, prefs+"/.GlobalPreferences.plist")
	writeFile(t, prefs+"/X.PLIST")
	writeFile(t, prefs+"/my app.x.plist")
	writeFile(t, prefs+"/com.exämple.app.plist")
	writeFile(t, home+"/Documents/com.example.app.plist")
	writeFile(t, elsewhere+"/com.example.app.plist")
	writeFile(t, prefs+"/target.x.plist")
	if err := os.Symlink(prefs+"/target.x.plist", prefs+"/link.x.plist"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(prefs+"/nowhere.x.plist", prefs+"/dangling.x.plist"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere+"/com.example.app.plist", prefs+"/out.x.plist"); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(prefs+"/target.x.plist", prefs+"/hard.x.plist"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(prefs+"/x.y.plist", prefs+"/linkdir.x.plist"); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name   string
		path   string
		reason Reason
	}{
		{"apple, dock", prefs + "/com.apple.dock.plist", ReasonPreferenceShape},
		{"apple, upper case", prefs + "/COM.APPLE.dock.plist", ReasonPreferenceShape},
		{"apple, mixed case", prefs + "/Com.Apple.finder.plist", ReasonPreferenceShape},
		{"apple, security", prefs + "/com.apple.security.KCN.plist", ReasonPreferenceShape},
		{"apple, loginwindow", prefs + "/com.apple.loginwindow.plist", ReasonPreferenceShape},
		{"apple, group", prefs + "/group.com.apple.mail.plist", ReasonPreferenceShape},
		{"apple, systemgroup", prefs + "/systemgroup.com.apple.x.plist", ReasonPreferenceShape},
		{"apple, deeper in the id", prefs + "/x.com.apple.y.plist", ReasonPreferenceShape},
		{"group id", prefs + "/group.example.app.plist", ReasonPreferenceShape},
		{"group id, upper case", prefs + "/GROUP.example.app.plist", ReasonPreferenceShape},
		{"systemgroup id", prefs + "/systemgroup.example.app.plist", ReasonPreferenceShape},
		{"folder named x.y.plist", prefs + "/x.y.plist", ReasonNotRegular},
		{"link named so", prefs + "/link.x.plist", ReasonPreferenceLink},
		{"link to a folder", prefs + "/linkdir.x.plist", ReasonPreferenceLink},
		{"dangling link", prefs + "/dangling.x.plist", ReasonPreferenceLink},
		{"link out of the home", prefs + "/out.x.plist", ReasonPreferenceLink},
		{"hard linked file", prefs + "/hard.x.plist", ReasonPreferenceLink},
		{"the other name of the hard link", prefs + "/target.x.plist", ReasonPreferenceLink},
		{"ByHost", prefs + "/ByHost/x.y.plist", ReasonPreferenceShape},
		{"deeper", prefs + "/Folder/Deep/x.y.plist", ReasonPreferenceShape},
		{"one part", prefs + "/foo.plist", ReasonPreferenceShape},
		{"global preferences", prefs + "/.GlobalPreferences.plist", ReasonPreferenceShape},
		{"hidden", prefs + "/.hidden.x.plist", ReasonPreferenceShape},
		{"upper case suffix", prefs + "/X.PLIST", ReasonPreferenceShape},
		{"mixed case suffix", prefs + "/x.y.Plist", ReasonPreferenceShape},
		{"no suffix", prefs + "/com.example.app", ReasonPreferenceShape},
		{"suffix not last", prefs + "/com.example.app.plist.bak", ReasonPreferenceShape},
		{"space", prefs + "/my app.x.plist", ReasonPreferenceShape},
		{"non-ASCII letter", prefs + "/com.exämple.app.plist", ReasonPreferenceShape},
		{"empty part", prefs + "/com.example..app.plist", ReasonPreferenceShape},
		{"leading empty part", prefs + "/a..plist", ReasonPreferenceShape},
		{"trailing space", prefs + "/com.example.app.plist ", ReasonPreferenceShape},
		{"name is only the suffix", prefs + "/.plist", ReasonPreferenceShape},
		{"newline", prefs + "/com.exa\nmple.plist", ReasonPreferenceShape},
		{"tab", prefs + "/com.exa\tmple.plist", ReasonPreferenceShape},
		{"escape", prefs + "/com.\x1b[31mx.plist", ReasonPreferenceShape},
		{"del", prefs + "/com.exa\x7fmple.plist", ReasonPreferenceShape},
		{"invalid UTF-8", prefs + "/com.exa\xffmple.plist", ReasonPreferenceShape},
		{"NUL", prefs + "/com.example.app.plist\x00", ReasonUnresolvable},
		{"another folder of the home", home + "/Documents/com.example.app.plist", ReasonPreferenceShape},
		{"Library itself", home + "/Library/com.example.app.plist", ReasonPreferenceShape},
		{"outside the home", elsewhere + "/com.example.app.plist", ReasonPreferenceShape},
		{"the folder itself", prefs, ReasonPreferenceShape},
		{"the folder with a slash", prefs + "/", ReasonUnresolvable},
		{"the home", home, ReasonPreferenceShape},
		{"missing file", prefs + "/com.missing.app.plist", ReasonGone},
		{"folder case differs", home + "/library/preferences/com.example.app.plist", ReasonPreferenceShape},
		{"relative", "Library/Preferences/com.example.app.plist", ReasonNotAbsolute},
		{"tilde", "~/Library/Preferences/com.example.app.plist", ReasonNotAbsolute},
		{"empty", "", ReasonNotAbsolute},
		{"double slash", prefs + "//com.example.app.plist", ReasonUnresolvable},
		{"dot component", prefs + "/./com.example.app.plist", ReasonUnresolvable},
		{"dotdot component", prefs + "/ByHost/../com.example.app.plist", ReasonUnresolvable},
		{"dotdot out", home + "/Documents/../Library/Preferences/com.example.app.plist", ReasonUnresolvable},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			v := CheckPreference(c.path)
			if v.Allowed || v.Reason != c.reason {
				t.Fatalf("CheckPreference(%q) = %+v, want %q", c.path, v, c.reason)
			}
		})
	}
}

func TestCheckPreferenceFoldersAreNotLinks(t *testing.T) {
	// Library is a link.
	home := t.TempDir()
	t.Cleanup(SetRootForTest(home))
	real := t.TempDir()
	mk(t, real+"/Preferences")
	writeFile(t, real+"/Preferences/com.example.app.plist")
	if err := os.Symlink(real, home+"/Library"); err != nil {
		t.Fatal(err)
	}
	if v := CheckPreference(home + "/Library/Preferences/com.example.app.plist"); v.Allowed || v.Reason != ReasonPreferenceLink {
		t.Errorf("Library is a link: %+v", v)
	}

	// Preferences is a link.
	home2 := t.TempDir()
	t.Cleanup(SetRootForTest(home2))
	real2 := t.TempDir()
	writeFile(t, real2+"/com.example.app.plist")
	mk(t, home2+"/Library")
	if err := os.Symlink(real2, home2+"/Library/Preferences"); err != nil {
		t.Fatal(err)
	}
	if v := CheckPreference(home2 + "/Library/Preferences/com.example.app.plist"); v.Allowed || v.Reason != ReasonPreferenceLink {
		t.Errorf("Preferences is a link: %+v", v)
	}

	// Library or Preferences is a file, not a folder.
	home3 := t.TempDir()
	t.Cleanup(SetRootForTest(home3))
	writeFile(t, home3+"/Library")
	if v := CheckPreference(home3 + "/Library/Preferences/com.example.app.plist"); v.Allowed || v.Reason != ReasonNotDirectory {
		t.Errorf("Library is a file: %+v", v)
	}
	home4 := t.TempDir()
	t.Cleanup(SetRootForTest(home4))
	mk(t, home4+"/Library")
	writeFile(t, home4+"/Library/Preferences")
	if v := CheckPreference(home4 + "/Library/Preferences/com.example.app.plist"); v.Allowed || v.Reason != ReasonNotDirectory {
		t.Errorf("Preferences is a file: %+v", v)
	}
	// Preferences is missing.
	home5 := t.TempDir()
	t.Cleanup(SetRootForTest(home5))
	mk(t, home5+"/Library")
	if v := CheckPreference(home5 + "/Library/Preferences/com.example.app.plist"); v.Allowed || v.Reason != ReasonGone {
		t.Errorf("Preferences is missing: %+v", v)
	}
}

// Every refusal of Check that is not the Preferences entry is returned as
// it is: a protected entry that is a link to the file, a file that sits in
// a photo library name, and a missing home.
func TestCheckPreferenceKeepsOtherRefusals(t *testing.T) {
	home, prefs := prefHome(t)
	mk(t, home+"/.config")
	writeFile(t, prefs+"/com.example.app.plist")
	if v := CheckPreference(prefs + "/com.example.app.plist"); !v.Allowed {
		t.Fatalf("control: %+v", v)
	}
	// ~/.config/op is protected; made a link to the file it makes the file
	// equal to that entry by identity and by name.
	if err := os.Symlink(prefs+"/com.example.app.plist", home+"/.config/op"); err != nil {
		t.Fatal(err)
	}
	v := CheckPreference(prefs + "/com.example.app.plist")
	if v.Allowed || v.Reason != ReasonSubtreeEqual || v.Protected != "~/.config/op" {
		t.Errorf("a protected entry that is the file: %+v, want subtree-equal ~/.config/op", v)
	}
	// Check itself still names the first entry it meets: the folder.
	if v := Check(prefs + "/com.example.app.plist"); v.Allowed {
		t.Errorf("Check allowed it: %+v", v)
	}
	// With no home, everything fails closed.
	rootMu.Lock()
	prev := [3]any{overridden, overridePlain, overrideRes}
	overridden, overridePlain, overrideRes = true, "", ""
	rootMu.Unlock()
	defer func() {
		rootMu.Lock()
		overridden, overridePlain, overrideRes = prev[0].(bool), prev[1].(string), prev[2].(string)
		rootMu.Unlock()
	}()
	if v := CheckPreference(prefs + "/com.example.app.plist"); v.Allowed || v.Reason != ReasonUnresolvable {
		t.Errorf("no home: %+v", v)
	}
}

// CheckPreference answers about one shape only: every other path that the
// ordinary check refuses inside the folder is refused here too, and no
// other protected folder gets an allowance.
func TestCheckPreferenceIsNotAGeneralAllowance(t *testing.T) {
	home, _ := prefHome(t)
	mk(t, home+"/Library/Mail", home+"/Library/Keychains", home+"/.ssh")
	for _, p := range []string{
		home + "/Library/Mail/com.example.app.plist", home + "/Library/Keychains/com.example.app.plist",
		home + "/.ssh/com.example.app.plist", home + "/.gitconfig",
	} {
		writeFile(t, p)
		if v := CheckPreference(p); v.Allowed {
			t.Errorf("CheckPreference(%q) allowed", p)
		}
	}
}

// With no home set, a test build fails closed.
func TestCheckPreferenceNoRootFailsClosed(t *testing.T) {
	if TestRootSet() {
		t.Fatal("a root was left set by another test")
	}
	if v := CheckPreference("/Users/x/Library/Preferences/com.example.app.plist"); v.Allowed {
		t.Errorf("allowed with no home: %+v", v)
	}
}

// A home that turned into a link after it was resolved is not the same
// place: the folder no longer resolves to itself below the resolved home.
func TestCheckPreferenceFolderMustResolveToItself(t *testing.T) {
	base := t.TempDir()
	home := filepath.Join(base, "home")
	mk(t, home+"/Library/Preferences")
	writeFile(t, home+"/Library/Preferences/com.example.app.plist")
	t.Cleanup(SetRootForTest(home))
	p := home + "/Library/Preferences/com.example.app.plist"
	if v := CheckPreference(p); !v.Allowed {
		t.Fatalf("control: %+v", v)
	}
	moved := filepath.Join(base, "moved")
	if err := os.Rename(home, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(moved, home); err != nil {
		t.Fatal(err)
	}
	if v := CheckPreference(p); v.Allowed || v.Reason != ReasonPreferenceLink {
		t.Errorf("home turned into a link: %+v", v)
	}
}

// preferenceID is the name shape and nothing else: a direct table, so the
// rules that CheckPreference repeats on purpose cannot hide a change to it.
func TestPreferenceID(t *testing.T) {
	for name, want := range map[string]bool{
		"com.example.app.plist": true, "a.b.plist": true, "A-b_1.C.plist": true, "x.com.y.plist": true,
		"com.applesauce.x.plist": true, "apple.com.x.plist": true, "com.example.apple.plist": true,
		"groups.example.app.plist": true, "example.group.app.plist": true,
		"foo.plist": false, ".plist": false, "a..plist": false, ".a.b.plist": false, ".GlobalPreferences.plist": false,
		"a.b.PLIST": false, "a.b.Plist": false, "a.b": false, "a.b.plist.bak": false, "": false, "plist": false,
		"a b.c.plist": false, "a.b c.plist": false, "a.\u00e4.plist": false, "a.b\n.plist": false, "a.b\x00.plist": false,
		"a.b\xff.plist": false, "a/b.c.plist": false, "a.b/c.plist": false, "a\\b.c.plist": false, "a.b\x7f.plist": false,
		"com.apple.dock.plist": false, "COM.APPLE.dock.plist": false, "Com.Apple.x.plist": false,
		"group.com.apple.mail.plist": false, "systemgroup.com.apple.x.plist": false,
		"x.com.apple.plist": false, "group.example.app.plist": false, "GROUP.x.y.plist": false,
		"SystemGroup.x.y.plist": false, "com.apple.plist": false,
	} {
		if got := preferenceID(name); got != want {
			t.Errorf("preferenceID(%q) = %v, want %v", name, got, want)
		}
	}
}

// The decision of one step of the walk, from plain values.
func TestPreferenceStep(t *testing.T) {
	folder := stepInfo{isDir: true, nlink: 5, dev: 7}
	file := stepInfo{isRegular: true, nlink: 1, dev: 7}
	cases := []struct {
		name string
		file bool
		s    stepInfo
		dev  uint64
		want Reason
	}{
		{"folder", false, folder, 0, ReasonNone},
		{"folder link", false, stepInfo{isLink: true, isDir: true}, 0, ReasonPreferenceLink},
		{"folder that is a file", false, stepInfo{isRegular: true}, 0, ReasonNotDirectory},
		{"folder on another device is not judged here", false, stepInfo{isDir: true, dev: 99}, 7, ReasonNone},
		{"file", true, file, 7, ReasonNone},
		{"file link", true, stepInfo{isLink: true, isRegular: true, nlink: 1, dev: 7}, 7, ReasonPreferenceLink},
		{"file link to a folder", true, stepInfo{isLink: true, isDir: true, nlink: 1, dev: 7}, 7, ReasonPreferenceLink},
		{"file that is a folder", true, stepInfo{isDir: true, nlink: 2, dev: 7}, 7, ReasonNotRegular},
		{"file that is neither", true, stepInfo{nlink: 1, dev: 7}, 7, ReasonNotRegular},
		{"hard link", true, stepInfo{isRegular: true, nlink: 2, dev: 7}, 7, ReasonPreferenceLink},
		{"link count zero", true, stepInfo{isRegular: true, nlink: 0, dev: 7}, 7, ReasonPreferenceLink},
		{"other device", true, stepInfo{isRegular: true, nlink: 1, dev: 8}, 7, ReasonOtherDevice},
		{"device zero against a folder", true, stepInfo{isRegular: true, nlink: 1, dev: 0}, 7, ReasonOtherDevice},
		{"same device zero", true, stepInfo{isRegular: true, nlink: 1, dev: 0}, 0, ReasonNone},
	}
	for _, c := range cases {
		if got := preferenceStep(c.file, c.s, c.dev); got != c.want {
			t.Errorf("%s: preferenceStep = %q, want %q", c.name, got, c.want)
		}
	}
}

// withoutPreferences builds a copy; the snapshot it came from is not
// changed and still refuses.
func TestWithoutPreferencesLeavesTheOriginal(t *testing.T) {
	_, prefs := prefHome(t)
	writeFile(t, prefs+"/com.example.app.plist")
	c := newCheckerMust(t)
	before := len(c.subtree)
	d := c.withoutPreferences()
	if len(c.subtree) != before {
		t.Fatalf("the original lost entries: %d -> %d", before, len(c.subtree))
	}
	if len(d.subtree) >= before {
		t.Fatalf("the copy kept the entry: %d of %d", len(d.subtree), before)
	}
	for _, e := range d.subtree {
		if e.name == preferencesEntry {
			t.Fatal("the copy still holds the Preferences entry")
		}
	}
	p := prefs + "/com.example.app.plist"
	if v := c.Check(p); v.Allowed || v.Reason != ReasonSubtreeInside || v.Protected != preferencesEntry {
		t.Errorf("the original after the copy: %+v", v)
	}
	if v := d.Check(p); !v.Allowed {
		t.Errorf("the copy refuses: %+v", v)
	}
	if v := c.Check(p); v.Allowed {
		t.Errorf("the original allows after the copy was used: %+v", v)
	}
}

// A protected entry that is a link to the Preferences folder itself, or to
// the file, refuses the file under its own name.
func TestCheckPreferenceProtectedLinkToTheFolder(t *testing.T) {
	home, prefs := prefHome(t)
	writeFile(t, prefs+"/com.example.app.plist")
	if err := os.Symlink(prefs, home+"/.aws"); err != nil {
		t.Fatal(err)
	}
	v := CheckPreference(prefs + "/com.example.app.plist")
	if v.Allowed || v.Reason != ReasonSubtreeInside || v.Protected != "~/.aws" {
		t.Errorf("link to the folder: %+v, want subtree-inside ~/.aws", v)
	}
	if err := os.Remove(home + "/.aws"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(prefs+"/com.example.app.plist", home+"/.netrc"); err != nil {
		t.Fatal(err)
	}
	v = CheckPreference(prefs + "/com.example.app.plist")
	if v.Allowed || v.Reason != ReasonSubtreeEqual || v.Protected != "~/.netrc" {
		t.Errorf("link to the file: %+v, want subtree-equal ~/.netrc", v)
	}
}

// A FIFO named like a preference file is not a regular file.
func TestCheckPreferenceFIFO(t *testing.T) {
	_, prefs := prefHome(t)
	if err := syscall.Mkfifo(prefs+"/f.i.plist", 0o644); err != nil {
		t.Skip("no FIFO here:", err)
	}
	if v := CheckPreference(prefs + "/f.i.plist"); v.Allowed || v.Reason != ReasonNotRegular {
		t.Errorf("FIFO: %+v, want not-regular", v)
	}
}
