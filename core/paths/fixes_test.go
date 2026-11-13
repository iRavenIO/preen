//go:build cmmtest

package paths

import (
	"os"
	"path/filepath"
	"testing"
)

func mkdirs(t *testing.T, home string, dirs ...string) {
	t.Helper()
	for _, d := range dirs {
		if err := os.MkdirAll(filepath.Join(home, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

// C1.1: spellings that the file system treats as the same name. With the
// protected folder absent the path does not exist; with it present it does
// (and resolves to the real folder).
func TestFoldedSpellingsRefused(t *testing.T) {
	typed := []string{
		".ßh", ".ẞh/id", ".conﬁg/gh", ".conﬁg/gh/hosts.yml", ".gitconﬁg",
		"Library/Meßages", "Library/Application Support/AddreßBook", ".paßword-ﬆore",
		".ſsh/id", "Library/Keychains", "Library/Mail", "Pictures/P.photoſlibrary",
		"Pictures/P.photoſlibrary/database", ".ssh",
		"Library/Mail/Å",
	}
	for _, exists := range []bool{false, true} {
		home := fakeHome(t)
		if exists {
			mkdirs(t, home, ".ssh", ".config/gh", "Library/Messages", "Library/Application Support/AddressBook",
				".password-store", "Library/Keychains", "Pictures/P.photoslibrary/database")
			if err := os.WriteFile(filepath.Join(home, ".gitconfig"), []byte("g"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		for _, p := range typed {
			v := Check(filepath.Join(home, p))
			if v.Allowed {
				t.Errorf("exists=%v: %q allowed", exists, p)
			}
		}
	}
}

func TestFoldFunction(t *testing.T) {
	equal := [][2]string{
		{"ß", "ss"}, {"ẞ", "SS"}, {"ſ", "s"}, {"K", "k"}, {"ﬁ", "fi"},
		{"ﬀ", "ff"}, {"ﬂ", "fl"}, {"ﬃ", "ffi"}, {"ﬄ", "ffl"},
		{"ﬅ", "st"}, {"ﬆ", "st"}, {";", ";"}, {"`", "`"},
		{"Å", "Å"}, {"Café", "Café"}, {"CAFÉ", "café"},
		{"أ", "أ"},
	}
	for _, c := range equal {
		if !sameName(c[0], c[1]) {
			t.Errorf("sameName(%q, %q) = false", c[0], c[1])
		}
	}
	if sameName("ssh", "ss") || sameName(".ssh", ".ssH ") {
		t.Error("distinct names folded equal")
	}
}

func TestRelateNormalisation(t *testing.T) {
	nfc := "/h/Café"
	nfd := "/h/Café"
	if Relate(nfc, nfd) != Equal || Relate(nfd, nfc) != Equal {
		t.Error("composed and decomposed names differ")
	}
	if Relate(nfc+"/x", nfd) != Inside || Relate(nfd, nfc+"/x") != Contains {
		t.Error("inside/contains differ across normalisation")
	}
	fa, fd := "/h/أ", "/h/أ"
	if Relate(fa, fd) != Equal {
		t.Error("Persian composed and decomposed differ")
	}
	if Relate("/h/ssh", "/h/ss") != None {
		t.Error("related by prefix")
	}
}

func TestProtectedName(t *testing.T) {
	yes := []string{"P.photoslibrary", "P.PhotosLibrary", "x.photoſlibrary", "a.photolibrary", "a.aplibrary", "A.APLIBRARY", ".photoslibrary"}
	no := []string{"photoslibrary", "x.photoslibrary.bak", "library", "x.photos", ""}
	for _, n := range yes {
		if !ProtectedName(n) {
			t.Errorf("ProtectedName(%q) = false", n)
		}
	}
	for _, n := range no {
		if ProtectedName(n) {
			t.Errorf("ProtectedName(%q) = true", n)
		}
	}
	home := fakeHome(t)
	for _, n := range []string{"a.photolibrary", "b.aplibrary"} {
		if v := Check(filepath.Join(home, "Projects", n, "x")); v.Reason != ReasonSubtreeInside {
			t.Errorf("%s: %+v", n, v)
		}
	}
	mkdirs(t, home, "Documents/Old/Trip.photoslibrary/originals")
	if v := Check(filepath.Join(home, "Documents/Old")); v.Allowed {
		// A folder that merely holds a library is the scanner's job (it
		// refuses on meeting the name); Check only knows the path.
		t.Logf("folder holding a library: %+v", v)
	}
}

// C1.2: an alias that no spelling table knows is caught by identity. The
// test plays the alias by giving a protected entry the identity of a
// folder with an unrelated name.
func TestIdentityNet(t *testing.T) {
	home := fakeHome(t)
	mkdirs(t, home, "Projects/alias/sub", "Projects/alias/sub/deeper", "Library/Mail")
	id := func(p string) fid {
		v, ok, err := statID(p)
		if err != nil || !ok {
			t.Fatal(p, err)
		}
		return v
	}
	c, err := NewChecker()
	if err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(home, "Projects", "alias")
	sub := filepath.Join(alias, "sub")
	for i := range c.subtree {
		if c.subtree[i].name == "~/.aws" {
			c.subtree[i].id, c.subtree[i].exists = id(sub), true
			c.subtree[i].anc = []fid{id(alias)}
		}
	}
	for i := range c.root {
		if c.root[i].name == "~/Movies" {
			c.root[i].id, c.root[i].exists = id(sub), true
			c.root[i].anc = []fid{id(alias)}
		}
	}
	cases := []struct {
		path   string
		reason Reason
	}{
		{sub, ReasonSubtreeEqual},
		{sub + "/deeper", ReasonSubtreeInside},
		{sub + "/missing/file", ReasonSubtreeInside},
		{alias, ReasonSubtreeContains},
		{filepath.Join(home, "Projects", "other"), ReasonNone},
	}
	for _, k := range cases {
		if v := c.Check(k.path); v.Reason != k.reason {
			t.Errorf("Check(%q) = %+v, want %q", k.path, v, k.reason)
		}
	}
	// Root list: equal and contains by identity, inside allowed.
	c.subtree = nil
	if v := c.Check(sub); v.Reason != ReasonRootEqual {
		t.Errorf("root equal: %+v", v)
	}
	if v := c.Check(alias); v.Reason != ReasonRootContains {
		t.Errorf("root contains: %+v", v)
	}
	if v := c.Check(sub + "/deeper"); !v.Allowed {
		t.Errorf("root inside: %+v", v)
	}
}

// C2: a protected entry that is a link is resolved in CheckResolved too.
func TestCheckResolvedResolvesProtectedEntries(t *testing.T) {
	home := fakeHome(t)
	real := filepath.Join(home, "Projects", "dotfiles", "ssh")
	mkdirs(t, home, "Projects/dotfiles/ssh")
	if err := os.WriteFile(filepath.Join(real, "id_ed25519"), []byte("k"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, filepath.Join(home, ".ssh")); err != nil {
		t.Fatal(err)
	}
	r, err := filepath.EvalSymlinks(filepath.Join(home, ".ssh", "id_ed25519"))
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{r, filepath.Dir(r)} {
		if v := CheckResolved(p); v.Allowed || v.Protected != "~/.ssh" {
			t.Errorf("CheckResolved(%q) = %+v", p, v)
		}
	}
	if v := CheckResolved(filepath.Dir(filepath.Dir(r))); v.Reason != ReasonSubtreeContains {
		t.Errorf("parent: %+v", v)
	}
}

func TestCheckResolvedRefusesUnclean(t *testing.T) {
	home := fakeHome(t)
	for _, p := range []string{
		home + "/Library/Mail/.", home + "/./Library", home + "/Projects/../Library/Mail",
		home + "//Projects", home + "/Projects/", home + "/Projects\x00/x", home + "/..",
	} {
		if v := CheckResolved(p); v.Reason != ReasonUnresolvable {
			t.Errorf("CheckResolved(%q) = %+v", p, v)
		}
	}
	if v := CheckResolved("/"); v.Reason == ReasonUnresolvable || v.Reason == ReasonNotAbsolute {
		t.Errorf("CheckResolved(/) = %+v", v)
	}
}

// CheckResolved of the resolved form agrees with Check of the path.
func TestCheckResolvedAgreesWithCheck(t *testing.T) {
	home := fakeHome(t)
	mkdirs(t, home, "Projects/real", "Projects/deep/er")
	link := func(target, name string) string {
		l := filepath.Join(home, name)
		if err := os.Symlink(target, l); err != nil {
			t.Fatal(err)
		}
		return l
	}
	toMail := link(filepath.Join(home, "Library", "Mail"), "Projects/m")
	toLib := link(filepath.Join(home, "Library"), "Projects/lib")
	toOut := link(t.TempDir(), "Projects/out")
	paths := []string{
		home, home + "/Library", home + "/Library/Mail", home + "/Library/Mail/x",
		home + "/Library/Caches/app", home + "/Library/Caches", home + "/.ssh/k",
		home + "/Projects/real", home + "/Projects/new/file", home + "/Documents",
		home + "/Documents/x", toMail, toMail + "/x", toLib + "/Mail/x", toLib + "/Caches/y",
		toOut, toOut + "/x", "/etc/hosts", "/", filepath.Dir(home),
		home + "/Pictures/P.photoslibrary/a", home + "/.ßh", home + "/Projects/deep/er/../real",
	}
	for _, p := range paths {
		r, err := resolvePath(p)
		if err != nil {
			t.Fatalf("%s: %v", p, err)
		}
		want := Check(p)
		got := CheckResolved(r)
		if got != want {
			t.Errorf("%q: Check = %+v, CheckResolved(%q) = %+v", p, want, r, got)
		}
	}
}

// m1 and M3: a protected entry that cannot be resolved makes everything unresolvable.
func TestProtectedEntryDanglingLink(t *testing.T) {
	for _, entry := range []string{".aws", "Downloads", ".config/gh", "Library/Caches"} {
		home := fakeHome(t)
		l := filepath.Join(home, entry)
		if err := os.MkdirAll(filepath.Dir(l), 0o755); err != nil {
			t.Fatal(err)
		}
		_ = os.RemoveAll(l)
		if err := os.Symlink(filepath.Join(home, "gone", "away"), l); err != nil {
			t.Fatal(err)
		}
		for _, p := range []string{home + "/Projects/x", l, home + "/Library/Caches/app"} {
			if v := Check(p); v.Reason != ReasonUnresolvable {
				t.Errorf("%s: Check(%q) = %+v", entry, p, v)
			}
			if v := CheckResolved(p); v.Reason != ReasonUnresolvable {
				t.Errorf("%s: CheckResolved(%q) = %+v", entry, p, v)
			}
		}
		if _, err := NewChecker(); err == nil {
			t.Errorf("%s: NewChecker succeeded", entry)
		}
	}
}

// M3: a link inside a protected folder that points out of it.
func TestLinkInsideProtectedPointingOut(t *testing.T) {
	home := fakeHome(t)
	mkdirs(t, home, "Projects/x")
	l := filepath.Join(home, "Library", "Mail", "out")
	if err := os.Symlink(filepath.Join(home, "Projects", "x"), l); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{l, l + "/file", l + "/a/b"} {
		if v := Check(p); v.Allowed || v.Protected != "~/Library/Mail" {
			t.Errorf("Check(%q) = %+v", p, v)
		}
	}
}

func TestNewListEntries(t *testing.T) {
	home := fakeHome(t)
	for _, e := range []string{
		"Library/Safari", "Library/Autosave Information", "Library/Application Support/Google/Chrome",
		"Library/Application Support/Firefox", ".git-credentials", ".npmrc", ".pypirc",
		".cargo/credentials.toml", ".oci", ".config/rclone", ".config/op", ".terraform.d",
		".gem/credentials", ".zshrc", ".zshenv", ".zprofile", ".bashrc", ".bash_profile",
		".profile", ".zsh_history", ".bash_history",
		"Library/Group Containers/group.com.apple.reminders",
		"Library/Group Containers/group.com.apple.VoiceMemos.shared",
		"Library/Group Containers/2BUA8C4S2C.com.1password",
	} {
		if v := Check(filepath.Join(home, e)); v.Reason != ReasonSubtreeEqual {
			t.Errorf("%s: %+v", e, v)
		}
	}
}

// Checker is a snapshot: the same answers as the package function.
func TestCheckerMatchesPackageFunctions(t *testing.T) {
	home := fakeHome(t)
	c, err := NewChecker()
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{home, home + "/Library/Mail/x", home + "/Projects/a", "/etc", "rel"} {
		if c.Check(p) != Check(p) {
			t.Errorf("Check differs for %q", p)
		}
	}
}

// Firmlink: the same folder reached under /System/Volumes/Data.
func TestFirmlink(t *testing.T) {
	home := fakeHome(t)
	r, _ := filepath.EvalSymlinks(home)
	p := "/System/Volumes/Data" + r + "/Library/Mail"
	if _, err := os.Stat(p); err != nil {
		t.Skip("no firmlink path:", err)
	}
	if v := Check(p); v.Allowed {
		t.Errorf("firmlink Mail allowed: %+v", v)
	}
	if v := Check("/System/Volumes/Data" + r + "/Library/Mail/x"); v.Allowed {
		t.Errorf("firmlink Mail/x allowed: %+v", v)
	}
}
