//go:build preentest

package paths

import (
	"os"
	"path/filepath"
	"testing"
)

func allowHome(t *testing.T) (home, sys string) {
	t.Helper()
	home = t.TempDir()
	sys = t.TempDir()
	t.Cleanup(SetRootForTest(home))
	t.Cleanup(SetSystemRootForTest(sys))
	return home, sys
}

func touch(t *testing.T, p string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func link(t *testing.T, target, at string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(at), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, at); err != nil {
		t.Fatal(err)
	}
}

type allowCase struct {
	name string
	path string
	ok   bool
}

func runCases(t *testing.T, f func(string) Verdict, cases []allowCase) {
	t.Helper()
	for _, c := range cases {
		if v := f(c.path); v.Allowed != c.ok {
			t.Errorf("%s: allowed=%v (%s %s), want %v", c.name, v.Allowed, v.Reason, v.Protected, c.ok)
		}
	}
}

func TestCheckMailAttachment(t *testing.T) {
	home, _ := allowHome(t)
	m := home + "/Library/Mail/V10"
	touch(t, m+"/ACC/INBOX.mbox/U/Data/Attachments/7/f.pdf")
	touch(t, m+"/ACC/INBOX.mbox/U/Data/Messages/1.emlx")
	touch(t, m+"/MailData/Attachments/x")
	touch(t, m+"/ACC/Attachments/top.txt")
	outside := t.TempDir()
	touch(t, outside+"/Attachments/y")
	link(t, outside, m+"/LNK")
	link(t, outside, m+"/ACC/INBOX.mbox/U/Data/Attachments/linkitem")
	link(t, m+"/ACC/INBOX.mbox", m+"/ACC/Alias.mbox")
	for _, spelling := range []string{"maildata", "MAILDATA", "MailData"} {
		if CheckMailAttachment(m + "/" + spelling + "/Attachments/x").Allowed {
			t.Errorf("%s was allowed", spelling)
		}
	}
	touch(t, m+"/maildata2/Attachments/x")
	touch(t, m+"/ACC/Drafts.mbox/U/Data/Attachments/7/f")
	touch(t, m+"/ACC/OUTBOX.mbox/U/Data/Attachments/7/f")
	touch(t, m+"/ACC/On My Mac.mbox/U/Data/Attachments/7/f")
	runCases(t, CheckMailAttachment, []allowCase{
		{"item", m + "/ACC/INBOX.mbox/U/Data/Attachments/7", true},
		{"shallow", m + "/ACC/Attachments/top.txt", true},
		{"drafts", m + "/ACC/Drafts.mbox/U/Data/Attachments/7", false},
		{"outbox", m + "/ACC/OUTBOX.mbox/U/Data/Attachments/7", false},
		{"on my mac", m + "/ACC/On My Mac.mbox/U/Data/Attachments/7", false},
		{"messages", m + "/ACC/INBOX.mbox/U/Data/Messages/1.emlx", false},
		{"the Attachments folder itself", m + "/ACC/INBOX.mbox/U/Data/Attachments", false},
		{"deeper than an item", m + "/ACC/INBOX.mbox/U/Data/Attachments/7/f.pdf", false},
		{"MailData", m + "/MailData/Attachments/x", false},
		{"link as the item", m + "/ACC/INBOX.mbox/U/Data/Attachments/linkitem", false},
		{"link in the middle", m + "/ACC/Alias.mbox/U/Data/Attachments/7", false},
		{"link as the account", m + "/LNK/Attachments/y", false},
		{"not V digits", home + "/Library/Mail/Vx/ACC/Attachments/top.txt", false},
		{"Mail itself", home + "/Library/Mail", false},
		{"missing", m + "/ACC/Attachments/none", false},
		{"relative", "Library/Mail/V10/ACC/Attachments/top.txt", false},
		{"dot dot", m + "/ACC/../ACC/Attachments/top.txt", false},
	})
	// The ordinary check still refuses Mail.
	if Check(m + "/ACC/Attachments/top.txt").Allowed {
		t.Error("the ordinary check must keep refusing Mail")
	}
}

func TestCheckMailAttachmentRefusedForAnotherReason(t *testing.T) {
	home, _ := allowHome(t)
	// A Mail folder that sits inside another protected folder stays refused.
	p := home + "/Library/Keychains/Library/Mail/V10/ACC/Attachments/x"
	touch(t, p)
	if CheckMailAttachment(p).Allowed {
		t.Error("allowed")
	}
}

func TestCheckPhotosCache(t *testing.T) {
	home, _ := allowHome(t)
	lib := home + "/Pictures/L.photoslibrary"
	touch(t, lib+"/resources/caches/c1")
	touch(t, lib+"/resources/caches/dir/c2")
	touch(t, lib+"/resources/derivatives/masters/m1")
	touch(t, lib+"/resources/derivatives/thumbs/t1")
	touch(t, lib+"/originals/o")
	touch(t, lib+"/database/d")
	touch(t, lib+"/private/p")
	touch(t, lib+"/resources/other/x")
	touch(t, home+"/Pictures/Sub/L2.photoslibrary/resources/caches/c")
	touch(t, home+"/Pictures/.hidden.photoslibrary/resources/caches/c")
	outside := t.TempDir()
	touch(t, outside+"/resources/caches/z")
	link(t, outside, home+"/Pictures/Lnk.photoslibrary")
	link(t, outside, lib+"/resources/derivatives/lnk")
	link(t, lib+"/resources/caches/dir", lib+"/resources/caches/linkitem")
	touch(t, lib+"/resources/caches/n.photoslibrary")
	runCases(t, CheckPhotosCache, []allowCase{
		{"caches item", lib + "/resources/caches/c1", true},
		{"caches folder item", lib + "/resources/caches/dir", true},
		{"masters item is refused", lib + "/resources/derivatives/masters/m1", false},
		{"caches itself", lib + "/resources/caches", false},
		{"masters itself", lib + "/resources/derivatives/masters", false},
		{"deeper than an item", lib + "/resources/caches/dir/c2", false},
		{"originals", lib + "/originals/o", false},
		{"database", lib + "/database/d", false},
		{"private", lib + "/private/p", false},
		{"other derivatives", lib + "/resources/derivatives/thumbs/t1", false},
		{"other resources", lib + "/resources/other/x", false},
		{"library not a direct child", home + "/Pictures/Sub/L2.photoslibrary/resources/caches/c", false},
		{"hidden library", home + "/Pictures/.hidden.photoslibrary/resources/caches/c", false},
		{"link as the library", home + "/Pictures/Lnk.photoslibrary/resources/caches/z", false},
		{"link as derivatives masters", lib + "/resources/derivatives/lnk/masters/z", false},
		{"link as the item", lib + "/resources/caches/linkitem", false},
		{"library suffix in the item", lib + "/resources/caches/n.photoslibrary", false},
		{"missing", lib + "/resources/caches/none", false},
	})
	if Check(lib + "/resources/caches/c1").Allowed {
		t.Error("the ordinary check must keep refusing a Photos library")
	}
}

func TestCheckLanguageFolder(t *testing.T) {
	home, sys := allowHome(t)
	mk := func(root, name string, langs ...string) string {
		app := root + "/" + name + ".app"
		for _, l := range langs {
			touch(t, app+"/Contents/Resources/"+l+".lproj/x")
		}
		return app
	}
	sa := mk(sys+"/Applications", "A", "de", "Base", "en")
	ha := mk(home+"/Applications", "H", "de")
	mk(sys+"/Applications/Folder", "Nested", "de")
	outside := t.TempDir()
	touch(t, outside+"/Contents/Resources/de.lproj/x")
	link(t, outside, sys+"/Applications/L.app")
	link(t, sa+"/Contents/Resources/de.lproj", sa+"/Contents/Resources/fr.lproj")
	touch(t, sa+"/Contents/MacOS/de.lproj/x")
	runCases(t, func(p string) Verdict { return CheckLanguageFolder(p, "") }, []allowCase{
		{"/Applications app", sa + "/Contents/Resources/de.lproj", true},
		{"~/Applications app", ha + "/Contents/Resources/de.lproj", true},
		{"Base", sa + "/Contents/Resources/Base.lproj", false},
		{"en", sa + "/Contents/Resources/en.lproj", false},
		{"inside the folder", sa + "/Contents/Resources/de.lproj/x", false},
		{"not Resources", sa + "/Contents/MacOS/de.lproj", false},
		{"nested app folder", sys + "/Applications/Folder/Nested.app/Contents/Resources/de.lproj", false},
		{"link as the app", sys + "/Applications/L.app/Contents/Resources/de.lproj", false},
		{"link as the lproj", sa + "/Contents/Resources/fr.lproj", false},
		{"missing", sa + "/Contents/Resources/ja.lproj", false},
	})
	// English in every spelling, and the development region.
	for _, n := range []string{"BASE", "base", "English", "en_US", "en-GB", "EN", "english"} {
		touch(t, sa+"/Contents/Resources/"+n+".lproj/x")
		if CheckLanguageFolder(sa+"/Contents/Resources/"+n+".lproj", "").Allowed {
			t.Errorf("%s.lproj was allowed", n)
		}
	}
	for dev, lang := range map[string]string{"de": "de", "de_AT": "de", "German": "de", "DE": "de"} {
		if CheckLanguageFolder(sa+"/Contents/Resources/"+lang+".lproj", dev).Allowed {
			t.Errorf("the development region %s was allowed", dev)
		}
	}
	// A development region that is no known language refuses every folder; an
	// old name that is known keeps its language.
	touch(t, sa+"/Contents/Resources/sv.lproj/x")
	if CheckLanguageFolder(sa+"/Contents/Resources/sv.lproj", "Swedish").Allowed {
		t.Error("sv with the development region Swedish was allowed")
	}
	if CheckLanguageFolder(sa+"/Contents/Resources/de.lproj", "Klingonese").Allowed {
		t.Error("an unknown development region allowed a folder")
	}
	if !CheckLanguageFolder(sa+"/Contents/Resources/de.lproj", "Swedish").Allowed {
		t.Error("de with the development region Swedish was refused")
	}
	if !CheckLanguageFolder(sa+"/Contents/Resources/de.lproj", "fr").Allowed {
		t.Error("a folder that is not the development region was refused")
	}
	if Check(sa + "/Contents/Resources/de.lproj").Allowed {
		t.Error("the ordinary check must keep refusing outside the home")
	}
}

func TestCheckLanguageFolderOwnership(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("running as root")
	}
	_, sys := allowHome(t)
	app := sys + "/Applications/R.app"
	touch(t, app+"/Contents/Resources/de.lproj/x")
	if v := CheckLanguageFolder(app+"/Contents/Resources/de.lproj", ""); !v.Allowed {
		t.Fatalf("own app refused: %v", v)
	}
	// An app owned by root cannot be made in a test; the check for the owner is
	// the same comparison against the user id, so test it on the walk.
	if v := walkReal([]string{app}, false, true, "x", ReasonLanguageShape); !v.Allowed {
		t.Fatal(v)
	}
	if v := walkReal([]string{"/usr"}, false, true, "x", ReasonLanguageShape); v.Allowed || v.Reason != ReasonNotYours {
		t.Fatalf("a folder of root: %v", v)
	}
}

func TestLanguageCode(t *testing.T) {
	for in, want := range map[string]string{"en-GB": "en", "en_GB": "en", "Swedish": "sv", "Korean": "ko", "Chinese": "zh", "Portuguese": "pt", "zh-Hans-CN": "zh", "FR": "fr", "nb": "no", "nb-NO": "no", "no": "no", "Norwegian": "no"} {
		if got, ok := LanguageCode(in); !ok || got != want {
			t.Errorf("%q: %q %v, want %q", in, got, ok, want)
		}
	}
	for _, in := range []string{"", "Klingonese", "x", "12", "a b"} {
		if _, ok := LanguageCode(in); ok {
			t.Errorf("%q is no language", in)
		}
	}
}

// The two libraries Photos leaves behind are protected with all under them,
// whatever the case, and their names stop a walk of a folder that holds one.
func TestMigratedLibrariesAreProtected(t *testing.T) {
	home := t.TempDir()
	t.Cleanup(SetRootForTest(home))
	c, err := NewChecker()
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"a.migratedphotolibrary", "a.migratedaplibrary", "A.MigratedPhotoLibrary", "A.MIGRATEDAPLIBRARY"} {
		if !ProtectedName(n) {
			t.Errorf("%s: a walk may pass it", n)
		}
		for _, p := range []string{home + "/Pictures/" + n, home + "/Pictures/" + n + "/Masters/a.jpg",
			home + "/Library/Caches/x/" + n + "/f"} {
			if c.Check(p).Allowed || CheckPhotosCache(p).Allowed {
				t.Errorf("%s allowed", p)
			}
		}
	}
}

// The shape of an allowance does not replace the ordinary check: an item that a
// protected entry leads to is refused by that entry.
func TestAllowancesKeepTheOrdinaryCheck(t *testing.T) {
	home, _ := allowHome(t)
	mail := home + "/Library/Mail/V10/ACC/INBOX.mbox/U/Data/Attachments/7"
	photos := home + "/Pictures/P.photoslibrary/resources/caches/x"
	touch(t, mail+"/f.pdf")
	touch(t, photos+"/f")
	for name, c := range map[string]struct {
		item  string
		check func(string) Verdict
	}{"mail": {mail, CheckMailAttachment}, "photos": {photos, CheckPhotosCache}} {
		if v := c.check(c.item); !v.Allowed {
			t.Fatalf("%s control: %+v", name, v)
		}
		at := home + "/.config/op"
		link(t, c.item, at)
		if v := c.check(c.item); v.Allowed || v.Reason != ReasonSubtreeEqual || v.Protected != "~/.config/op" {
			t.Errorf("%s: %+v, want subtree-equal ~/.config/op", name, v)
		}
		if err := os.Remove(at); err != nil {
			t.Fatal(err)
		}
	}
}

// A step below a file is gone, not unresolvable.
func TestWalkBelowAFileIsGone(t *testing.T) {
	home, _ := allowHome(t)
	touch(t, home+"/a")
	v := walkReal([]string{home, home + "/a", home + "/a/b"}, true, false, "", ReasonUnresolvable)
	if v.Allowed || v.Reason != ReasonNotDirectory {
		t.Errorf("a file as a folder: %+v", v)
	}
	v = walkReal([]string{home, home + "/a/b"}, true, false, "", ReasonUnresolvable)
	if v.Allowed || v.Reason != ReasonGone {
		t.Errorf("below a file: %+v", v)
	}
}
