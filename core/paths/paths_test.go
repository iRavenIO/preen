//go:build preentest

package paths

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeHome makes a home folder under a temporary folder, with the
// protected folders that the symbolic link tests point at, and moves the
// root there.
func fakeHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Cleanup(SetRootForTest(home))
	for _, d := range []string{"Library/Mail", "Library/Caches", "Documents", "Projects", "Library/Mailbox"} {
		if err := os.MkdirAll(filepath.Join(home, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return home
}

func TestCheckTable(t *testing.T) {
	home := fakeHome(t)
	cases := []struct {
		name      string
		path      string
		reason    Reason
		protected string
	}{
		{"relative", "Library/Mail", ReasonNotAbsolute, ""},
		{"empty", "", ReasonNotAbsolute, ""},
		{"tilde not expanded", "~/Library/Mail", ReasonNotAbsolute, ""},
		{"outside home", "/etc/hosts", ReasonOutsideHome, "~"},
		{"outside home sibling prefix", home + "-other/x", ReasonOutsideHome, "~"},
		{"subtree equal", home + "/Library/Mail", ReasonSubtreeEqual, "~/Library/Mail"},
		{"subtree inside", home + "/Library/Mail/V10/x.emlx", ReasonSubtreeInside, "~/Library/Mail"},
		{"subtree inside, not yet existing", home + "/.ssh/new_key", ReasonSubtreeInside, "~/.ssh"},
		{"subtree contains", home + "/Library/Application Support", ReasonSubtreeContains, "~/Library/Application Support/AddressBook"},
		{"subtree file equal", home + "/.gitconfig", ReasonSubtreeEqual, "~/.gitconfig"},
		{"subtree nested entry equal", home + "/.config/gh", ReasonSubtreeEqual, "~/.config/gh"},
		{"subtree contains via root entry", home + "/.config", ReasonSubtreeContains, "~/.config/gh"},
		{"subtree deep entry", home + "/Library/Group Containers/group.com.apple.notes/x", ReasonSubtreeInside, "~/Library/Group Containers/group.com.apple.notes"},
		{"home contains subtree entries", home, ReasonSubtreeContains, "~/Library/Keychains"},
		{"Library contains subtree entries", home + "/Library", ReasonSubtreeContains, "~/Library/Keychains"},
		{"root equal Caches", home + "/Library/Caches", ReasonRootEqual, "~/Library/Caches"},
		{"root equal Downloads", home + "/Downloads", ReasonRootEqual, "~/Downloads"},
		{"root equal Trash", home + "/.Trash", ReasonRootEqual, "~/.Trash"},
		{"root folder contains home", "/", ReasonSubtreeContains, "~/Library/Keychains"},
		{"parent of home", filepath.Dir(home), ReasonSubtreeContains, "~/Library/Keychains"},
		{"inside root entry allowed", home + "/Library/Caches/com.example.app", ReasonNone, ""},
		{"inside root entry deep allowed", home + "/Library/Caches/com.example.app/a/b", ReasonNone, ""},
		{"inside Documents allowed", home + "/Documents/notes.txt", ReasonNone, ""},
		{"plain folder allowed", home + "/Projects/app/node_modules", ReasonNone, ""},
		{"shared name prefix allowed", home + "/Library/Mailbox", ReasonNone, ""},
		{"shared name prefix inside allowed", home + "/Library/Mailbox/x", ReasonNone, ""},
		{"shared prefix of .ssh", home + "/.sshd/x", ReasonNone, ""},
		{"case differs subtree", home + "/library/MAIL/x", ReasonSubtreeInside, "~/Library/Mail"},
		{"case differs root", home + "/DOWNLOADS", ReasonRootEqual, "~/Downloads"},
		{"photos library equal", home + "/Pictures/Photos Library.photoslibrary", ReasonSubtreeEqual, "*.photoslibrary"},
		{"photos library inside", home + "/Pictures/Photos Library.photoslibrary/database/x", ReasonSubtreeInside, "*.photoslibrary"},
		{"photos library elsewhere", home + "/Projects/old/Trip.PhotosLibrary/x", ReasonSubtreeInside, "*.photoslibrary"},
		{"photos library outside home", "/Volumes/Backup/X.photoslibrary", ReasonSubtreeEqual, "*.photoslibrary"},
		{"Pictures root", home + "/Pictures", ReasonRootEqual, "~/Pictures"},
		{"inside Pictures allowed", home + "/Pictures/holiday.jpg", ReasonNone, ""},
		{"trailing slash", home + "/Library/Mail/", ReasonSubtreeEqual, "~/Library/Mail"},
		{"double slash", home + "//Library//Mail", ReasonSubtreeEqual, "~/Library/Mail"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			v := Check(c.path)
			if v.Reason != c.reason || v.Protected != c.protected || v.Allowed != (c.reason == ReasonNone) {
				t.Fatalf("Check(%q) = %+v, want reason %q protected %q", c.path, v, c.reason, c.protected)
			}
		})
	}
}

func TestEveryListEntryIsEnforced(t *testing.T) {
	home := fakeHome(t)
	for _, e := range subtreeProtected {
		p := filepath.Join(home, strings.TrimPrefix(e, "~/"))
		if v := Check(p); v.Reason != ReasonSubtreeEqual || v.Protected != e {
			t.Errorf("equal %s: %+v", e, v)
		}
		if v := Check(filepath.Join(p, "child", "x")); v.Reason != ReasonSubtreeInside || v.Protected != e {
			t.Errorf("inside %s: %+v", e, v)
		}
		if v := Check(filepath.Dir(p)); v.Allowed && !strings.HasPrefix(e, "~/.") {
			t.Errorf("parent of %s allowed", e)
		}
	}
	for _, e := range rootProtected {
		p := home
		if e != "~" {
			p = filepath.Join(home, strings.TrimPrefix(e, "~/"))
		}
		v := Check(p)
		if v.Allowed {
			t.Errorf("equal %s allowed", e)
		}
		if v := Check(filepath.Join(p, "child")); v.Reason == ReasonRootEqual || v.Reason == ReasonRootContains {
			// A child may still be refused as outside or subtree, but never
			// as the root entry itself.
			if v.Protected == e {
				t.Errorf("child of %s refused as %+v", e, v)
			}
		}
	}
}

// The subtree list is checked first, so most "contains" cases are explained
// by it. This test empties it to exercise the root list on its own.
func TestRootListAlone(t *testing.T) {
	home := fakeHome(t)
	saved := subtreeProtected
	subtreeProtected = nil
	defer func() { subtreeProtected = saved }()
	cases := []struct {
		path      string
		reason    Reason
		protected string
	}{
		{home, ReasonRootEqual, "~"},
		{"/", ReasonRootContains, "~"},
		{filepath.Dir(home), ReasonRootContains, "~"},
		{home + "/Library", ReasonRootEqual, "~/Library"},
		{home + "/Library/Caches", ReasonRootEqual, "~/Library/Caches"},
		{home + "/Library/Caches/app", ReasonNone, ""},
		{home + "/.local/share", ReasonRootEqual, "~/.local/share"},
		{home + "/Projects", ReasonNone, ""},
	}
	for _, c := range cases {
		if v := Check(c.path); v.Reason != c.reason || v.Protected != c.protected {
			t.Errorf("Check(%q) = %+v, want %q %q", c.path, v, c.reason, c.protected)
		}
	}
}

func TestDotDot(t *testing.T) {
	home := fakeHome(t)
	for _, d := range []string{"Projects/a/b", "Projects/nothing", "Projects/x"} {
		if err := os.MkdirAll(filepath.Join(home, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	cases := []struct {
		path   string
		reason Reason
	}{
		{home + "/Documents/../Library/Mail", ReasonSubtreeEqual},
		{home + "/Documents/../Library/Mail/x", ReasonSubtreeInside},
		{home + "/Projects/a/b/../../../.ssh/id", ReasonSubtreeInside},
		{home + "/Projects/../../../etc", ReasonOutsideHome},
		{home + "/Projects/../..", ReasonSubtreeContains},
		{home + "/Projects/nothing/../../Library/Mail", ReasonSubtreeEqual},
		{home + "/Projects/../Documents", ReasonRootEqual},
		{home + "/Projects/x/../y", ReasonNone},
		// The kernel cannot step back out of a folder that is not there.
		{home + "/Projects/missing/../../Library/Mail", ReasonUnresolvable},
	}
	for _, c := range cases {
		if v := Check(c.path); v.Reason != c.reason {
			t.Errorf("Check(%q) = %+v, want %q", c.path, v, c.reason)
		}
	}
}

func TestDotDotAfterLink(t *testing.T) {
	home := fakeHome(t)
	deep := filepath.Join(home, "Library", "Mail", "deep")
	if err := os.MkdirAll(deep, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(home, "Projects", "l")
	if err := os.Symlink(deep, link); err != nil {
		t.Fatal(err)
	}
	// Lexically this is ~/Projects/x. The kernel would open ~/Library/Mail/x.
	v := Check(link + "/../x")
	if v.Reason != ReasonSubtreeInside || v.Protected != "~/Library/Mail" {
		t.Fatalf("%+v", v)
	}
}

func TestSymlinks(t *testing.T) {
	home := fakeHome(t)
	outside := t.TempDir()
	mk := func(target, link string) string {
		t.Helper()
		l := filepath.Join(home, link)
		if err := os.MkdirAll(filepath.Dir(l), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, l); err != nil {
			t.Fatal(err)
		}
		return l
	}
	mail := filepath.Join(home, "Library", "Mail")
	if err := os.WriteFile(filepath.Join(mail, "f"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	toMail := mk(mail, "Documents/mail-link")
	toLib := mk(filepath.Join(home, "Library"), "Projects/lib-link")
	toCaches := mk(filepath.Join(home, "Library", "Caches"), "Projects/caches-link")
	toOutside := mk(outside, "Projects/out-link")
	toHome := mk(home, "Projects/home-link")
	dangling := mk(filepath.Join(home, "Library", "Mail", "gone"), "Projects/dangling")
	loopA := mk(filepath.Join(home, "Projects", "loop-b"), "Projects/loop-a")
	mk(loopA, "Projects/loop-b")
	file := filepath.Join(home, "Projects", "plain-file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name   string
		path   string
		reason Reason
	}{
		{"link to protected folder", toMail, ReasonSubtreeEqual},
		{"inside link to protected folder", toMail + "/f", ReasonSubtreeInside},
		{"not yet existing under link", toMail + "/new/deeper/file", ReasonSubtreeInside},
		{"link in a middle component", toLib + "/Mail/f", ReasonSubtreeInside},
		{"middle link, missing tail", toLib + "/Mail/a/b", ReasonSubtreeInside},
		{"link to root entry", toCaches, ReasonRootEqual},
		{"inside link to root entry allowed", toCaches + "/app", ReasonNone},
		{"link out of home", toOutside, ReasonOutsideHome},
		{"inside link out of home", toOutside + "/x", ReasonOutsideHome},
		{"link to home", toHome, ReasonSubtreeContains},
		{"dangling link", dangling, ReasonUnresolvable},
		{"under dangling link", dangling + "/x", ReasonUnresolvable},
		{"link loop", loopA, ReasonUnresolvable},
		{"file used as folder", file + "/x", ReasonUnresolvable},
		{"not yet existing, no link", home + "/Projects/new/deeper", ReasonNone},
	}
	for _, c := range cases {
		if v := Check(c.path); v.Reason != c.reason || v.Allowed != (c.reason == ReasonNone) {
			t.Errorf("%s: Check(%q) = %+v, want %q", c.name, c.path, v, c.reason)
		}
	}

	// CheckResolved does not resolve its input, but file identity still
	// shows that the link is the protected folder.
	if v := CheckResolved(toMail); v.Reason != ReasonSubtreeEqual {
		t.Errorf("CheckResolved(link to Mail) = %+v", v)
	}
	if v := CheckResolved(mail); v.Reason != ReasonSubtreeEqual {
		t.Errorf("CheckResolved(%q) = %+v", mail, v)
	}
	if v := CheckResolved("relative"); v.Reason != ReasonNotAbsolute {
		t.Errorf("CheckResolved relative = %+v", v)
	}
	if v := CheckResolved("/etc"); v.Reason != ReasonOutsideHome {
		t.Errorf("CheckResolved /etc = %+v", v)
	}
}

// The home itself may sit behind a link, as temporary folders do on macOS.
func TestHomeBehindLink(t *testing.T) {
	base := t.TempDir()
	real := filepath.Join(base, "real")
	linked := filepath.Join(base, "linked")
	if err := os.MkdirAll(filepath.Join(real, "Library", "Mail"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, linked); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(SetRootForTest(linked))

	for _, p := range []string{
		linked + "/Library/Mail/x",
		real + "/Library/Mail/x",
		real + "/Library/Mail",
	} {
		if v := Check(p); v.Reason != ReasonSubtreeInside && v.Reason != ReasonSubtreeEqual {
			t.Errorf("Check(%q) = %+v", p, v)
		}
	}
	for _, p := range []string{linked, real} {
		if v := Check(p); v.Reason != ReasonSubtreeContains {
			t.Errorf("Check(%q) = %+v", p, v)
		}
	}
	if v := Check(real + "/Projects/x"); !v.Allowed {
		t.Errorf("Check real project = %+v", v)
	}
	// Lexical check also knows both forms of the home.
	rr, err := filepath.EvalSymlinks(real)
	if err != nil {
		t.Fatal(err)
	}
	if v := CheckResolved(rr + "/Library/Mail/x"); v.Reason != ReasonSubtreeInside {
		t.Errorf("CheckResolved resolved = %+v", v)
	}
}

// A protected folder that is itself a link elsewhere is protected at both ends.
func TestProtectedEntryThatIsALink(t *testing.T) {
	home := fakeHome(t)
	elsewhere := filepath.Join(home, "Projects", "dotfiles-ssh")
	if err := os.MkdirAll(elsewhere, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, filepath.Join(home, ".ssh")); err != nil {
		t.Fatal(err)
	}
	if v := Check(elsewhere + "/id_ed25519"); v.Reason != ReasonSubtreeInside || v.Protected != "~/.ssh" {
		t.Fatalf("%+v", v)
	}
}

func TestRelate(t *testing.T) {
	cases := []struct {
		a, b string
		want Relation
	}{
		{"/a/b", "/a/b", Equal},
		{"/a/b/", "/a//b", Equal},
		{"/a/b/c", "/a/b", Inside},
		{"/a", "/a/b", Contains},
		{"/a/bc", "/a/b", None},
		{"/a/b", "/a/bc", None},
		{"/A/B", "/a/b", Equal},
		{"/a/B/c", "/a/b", Inside},
		{"/x", "/a", None},
		{"/a/../b", "/b", Equal},
		{"/", "/a", Contains},
		{"/a", "/", Inside},
		{"a/b", "/a/b", None},
	}
	for _, c := range cases {
		if got := Relate(c.a, c.b); got != c.want {
			t.Errorf("Relate(%q, %q) = %d, want %d", c.a, c.b, got, c.want)
		}
	}
}

func TestExpand(t *testing.T) {
	home := fakeHome(t)
	ok := map[string]string{
		"~":              home,
		"~/":             home,
		"~/Library/Mail": home + "/Library/Mail",
		"~/a//b/":        home + "/a/b",
	}
	for in, want := range ok {
		got, err := Expand(in)
		if err != nil || got != want {
			t.Errorf("Expand(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{
		"", "/etc/passwd", "Library", "~user/x", "~x", "$HOME/x", "./~",
		"~/..", "~/../x", "~/a/../b", "~/a/..", "~//..",
	} {
		if got, err := Expand(in); err == nil {
			t.Errorf("Expand(%q) = %q, want an error", in, got)
		}
	}
}

func TestSetRootForTestRestores(t *testing.T) {
	before, _ := root()
	restore := SetRootForTest(t.TempDir())
	during, _ := root()
	if during == before {
		t.Fatal("root did not move")
	}
	restore()
	if after, _ := root(); after != before {
		t.Fatalf("root = %q after restore, want %q", after, before)
	}
}

func TestHomeIsNotTheFakeRoot(t *testing.T) {
	fakeHome(t)
	if h := Home(); h == "" {
		t.Skip("no home in the user database")
	} else if p, _ := root(); h == p {
		t.Fatal("Home() followed the test root")
	}
}
