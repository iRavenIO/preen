//go:build preentest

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

// Spellings that the file system treats as the same name. With the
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
		{"\u0149", "\u02bcn"}, {"\u0587", "\u0565\u0582"}, {"\u1e9a", "a\u02be"},
		{"\ufb13", "\u0574\u0576"}, {"\ufb14", "\u0574\u0565"}, {"\ufb15", "\u0574\u056b"},
		{"\ufb16", "\u057e\u0576"}, {"\ufb17", "\u0574\u056d"},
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
	// Check knows only the path; the walk stops at the name.
	if v := Check(filepath.Join(home, "Documents/Old")); !v.Allowed {
		t.Errorf("folder holding a library: %+v", v)
	}
}

// An alias that no spelling table knows is caught by identity. The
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

// A protected entry that is a link is resolved in CheckResolved too.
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

// A protected entry that is a dangling link must not stop the tool: the
// entry and its link target stay protected, everything else is judged normally.
func TestProtectedEntryDanglingLink(t *testing.T) {
	cases := []struct {
		entry   string
		equal   Reason
		subtree bool
	}{
		{".aws", ReasonSubtreeEqual, true},
		{".config/gh", ReasonSubtreeEqual, true},
		{"Downloads", ReasonRootEqual, false},
		{"Library/Caches", ReasonRootEqual, false},
	}
	for _, c := range cases {
		home := fakeHome(t)
		l := filepath.Join(home, c.entry)
		if err := os.MkdirAll(filepath.Dir(l), 0o755); err != nil {
			t.Fatal(err)
		}
		_ = os.RemoveAll(l)
		target := filepath.Join(home, "gone", "away")
		if err := os.Symlink(target, l); err != nil {
			t.Fatal(err)
		}
		if _, err := NewChecker(); err != nil {
			t.Fatalf("%s: NewChecker failed: %v", c.entry, err)
		}
		if v := Check(home + "/Projects/x"); !v.Allowed {
			t.Errorf("%s: unrelated path: %+v", c.entry, v)
		}
		if v := Check(home + "/Documents/x"); !v.Allowed {
			t.Errorf("%s: unrelated path: %+v", c.entry, v)
		}
		if c.entry != "Library/Caches" {
			if v := Check(home + "/Library/Caches/x"); !v.Allowed {
				t.Errorf("%s: Library/Caches/x: %+v", c.entry, v)
			}
		}
		if v := Check(l); v.Allowed {
			t.Errorf("%s: Check(entry) allowed", c.entry)
		}
		if v := CheckResolved(l); v.Reason != c.equal {
			t.Errorf("%s: CheckResolved(entry) = %+v", c.entry, v)
		}
		if v := CheckResolved(target); v.Reason != c.equal {
			t.Errorf("%s: CheckResolved(target) = %+v", c.entry, v)
		}
		if c.subtree {
			for _, p := range []string{l + "/x", target + "/x"} {
				if v := CheckResolved(p); v.Reason != ReasonSubtreeInside {
					t.Errorf("%s: CheckResolved(%q) = %+v", c.entry, p, v)
				}
				if v := Check(p); v.Allowed {
					t.Errorf("%s: Check(%q) allowed", c.entry, p)
				}
			}
		}
	}
}

func TestDanglingEntryWithRelativeTarget(t *testing.T) {
	home := fakeHome(t)
	if err := os.Symlink("dotfiles/npmrc", filepath.Join(home, ".npmrc")); err != nil {
		t.Fatal(err)
	}
	if v := CheckResolved(home + "/dotfiles/npmrc"); v.Reason != ReasonSubtreeEqual || v.Protected != "~/.npmrc" {
		t.Errorf("target: %+v", v)
	}
	if v := CheckResolved(home + "/dotfiles/other"); !v.Allowed {
		t.Errorf("sibling of target: %+v", v)
	}
}

// A folder with mode 000 provokes a permission error on stat.
func lockedDir(t *testing.T, dir string) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root ignores file modes")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
}

func TestStatErrorOnInput(t *testing.T) {
	home := fakeHome(t)
	locked := filepath.Join(home, "Projects", "locked")
	lockedDir(t, locked)
	p := locked + "/x"
	if v := Check(p); v.Reason != ReasonUnresolvable {
		t.Errorf("Check: %+v", v)
	}
	// CheckResolved does not resolve, so the failure comes from the identity stat.
	if v := CheckResolved(p); v.Reason != ReasonUnresolvable {
		t.Errorf("CheckResolved: %+v", v)
	}
}

func TestStatErrorOnProtectedEntry(t *testing.T) {
	home := fakeHome(t)
	lockedDir(t, filepath.Join(home, ".config"))
	c, err := NewChecker()
	if err != nil {
		t.Fatalf("NewChecker failed: %v", err)
	}
	// The entry could not be examined, but it is not ignored.
	if v := c.CheckResolved(home + "/.config/gh"); v.Reason != ReasonSubtreeEqual {
		t.Errorf("entry: %+v", v)
	}
	if v := c.CheckResolved(home + "/.config/gh/hosts.yml"); v.Reason != ReasonSubtreeInside {
		t.Errorf("inside entry: %+v", v)
	}
	if v := c.Check(home + "/Projects/x"); !v.Allowed {
		t.Errorf("unrelated: %+v", v)
	}
	if v := c.Check(home + "/Library/Caches/x"); !v.Allowed {
		t.Errorf("unrelated: %+v", v)
	}
}

// The ancestors of the typed path are compared by identity too, which
// differ from the resolved path's when the last part is a link.
func TestIdentityOfTypedPathAncestors(t *testing.T) {
	home := fakeHome(t)
	mkdirs(t, home, "Projects", "Elsewhere/target")
	l := filepath.Join(home, "Projects", "lnk")
	if err := os.Symlink(filepath.Join(home, "Elsewhere", "target"), l); err != nil {
		t.Fatal(err)
	}
	c, err := NewChecker()
	if err != nil {
		t.Fatal(err)
	}
	id, ok, err := statID(filepath.Join(home, "Projects"))
	if err != nil || !ok {
		t.Fatal(err)
	}
	if v := c.Check(l); !v.Allowed {
		t.Fatalf("before: %+v", v)
	}
	for i := range c.subtree {
		if c.subtree[i].name == "~/.aws" {
			c.subtree[i].id, c.subtree[i].exists = id, true
		}
	}
	if v := c.Check(l); v.Reason != ReasonSubtreeInside || v.Protected != "~/.aws" {
		t.Fatalf("typed ancestor not compared: %+v", v)
	}
}

func TestEmptyHomeRefusesEverything(t *testing.T) {
	rootMu.Lock()
	prev := [3]any{overridden, overridePlain, overrideRes}
	overridden, overridePlain, overrideRes = true, "", ""
	rootMu.Unlock()
	defer func() {
		rootMu.Lock()
		overridden, overridePlain, overrideRes = prev[0].(bool), prev[1].(string), prev[2].(string)
		rootMu.Unlock()
	}()
	if _, err := NewChecker(); err == nil {
		t.Error("NewChecker succeeded without a home")
	}
	for _, p := range []string{"/", "/etc", "/Users/x/Projects/a", "/tmp/x"} {
		if v := Check(p); v.Allowed || v.Reason != ReasonUnresolvable {
			t.Errorf("Check(%q) = %+v", p, v)
		}
		if v := CheckResolved(p); v.Allowed || v.Reason != ReasonUnresolvable {
			t.Errorf("CheckResolved(%q) = %+v", p, v)
		}
	}
	if _, err := Expand("~/x"); err == nil {
		t.Error("Expand succeeded without a home")
	}
}

// A link inside a protected folder that points out of it.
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
		"Library/Group Containers/group.com.apple.calendar",
		"Library/Containers/com.apple.Safari/Data/Library/Safari", "Library/Thunderbird",
		"Library/Application Support/Chromium", "Library/Group Containers/2BUA8C4S2C.com.agilebits",
		"Library/Application Support/com.apple.voicememos", ".claude.json", ".config/git", ".pgpass",
		".zlogin", ".bash_login", ".codex/auth.json", ".m2/settings.xml", ".gradle/gradle.properties",
		".cache/huggingface/token",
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
	if v := Check(p); v.Reason != ReasonSubtreeEqual || v.Protected != "~/Library/Mail" {
		t.Errorf("firmlink Mail: %+v", v)
	}
	if v := Check("/System/Volumes/Data" + r + "/Library/Mail/x"); v.Reason != ReasonSubtreeInside || v.Protected != "~/Library/Mail" {
		t.Errorf("firmlink Mail/x: %+v", v)
	}
}
