//go:build preentest

package scanner

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"gitlab.com/koushamad/preen/core/paths"
	"gitlab.com/koushamad/preen/core/procs"
)

// ---- helpers --------------------------------------------------------------

func xmlPlist(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	text := `<?xml version="1.0" encoding="UTF-8"?><plist version="1.0">` + body + `</plist>`
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func binaryPlist(t *testing.T, path, body string) {
	t.Helper()
	if _, err := os.Stat("/usr/bin/plutil"); err != nil {
		t.Skip("plutil is not here")
	}
	xmlPlist(t, path, body)
	if out, err := exec.Command("/usr/bin/plutil", "-convert", "binary1", path).CombinedOutput(); err != nil {
		t.Fatalf("plutil: %v %s", err, out)
	}
}

func sourceItems(t *testing.T, s *Session, rule string) map[string]Item {
	t.Helper()
	out := map[string]Item{}
	for _, it := range s.Items() {
		if it.RuleID == rule {
			out[it.Path] = it
		}
	}
	return out
}

func scanCleanup(t *testing.T, owners func() (OwnerCheck, error)) *Session {
	t.Helper()
	return scanWith(t, &Scanner{Catalogue: builtin(t), Owners: owners})
}

func fileOf(t *testing.T, path string, n int) { t.Helper(); mkfile(t, path, n) }

// ---- mail attachments -----------------------------------------------------

const mailAccountsXML = `<dict><key>MailAccounts</key><array>
<dict><key>AccountType</key><string>IMAPAccount</string><key>UniqueId</key><string>AAAA</string></dict>
<dict><key>AccountType</key><string>EWSAccount</string><key>UniqueId</key><string>EEEE</string></dict>
<dict><key>AccountType</key><string>POPAccount</string><key>UniqueId</key><string>PPPP</string></dict>
<dict><key>AccountType</key><string>SomethingNew</string><key>UniqueId</key><string>NNNN</string></dict>
</array></dict>`

func mailTree(t *testing.T, home string, accounts string, binary bool) {
	t.Helper()
	p := filepath.Join(home, "Library/Mail/V10/MailData/Accounts.plist")
	if binary {
		binaryPlist(t, p, accounts)
	} else {
		xmlPlist(t, p, accounts)
	}
	for _, a := range []string{"AAAA", "EEEE", "PPPP", "NNNN", "ZZZZ"} {
		base := filepath.Join(home, "Library/Mail/V10", a, "INBOX.mbox/U1/Data/3/Attachments/7/1")
		fileOf(t, filepath.Join(base, "a.pdf"), 100)
		fileOf(t, filepath.Join(home, "Library/Mail/V10", a, "INBOX.mbox/U1/Data/3/Messages/1.emlx"), 999)
	}
}

func TestMailAttachmentsAccountTypes(t *testing.T) {
	for _, binary := range []bool{false, true} {
		t.Run(fmt.Sprintf("binary=%v", binary), func(t *testing.T) {
			home := fakeHome(t)
			mailTree(t, home, mailAccountsXML, binary)
			items := sourceItems(t, scanCleanup(t, nil), "cleanup.mail-attachments")
			if len(items) != 5 {
				t.Fatalf("%d items: %v", len(items), srcKeys(items))
			}
			want := map[string]string{"AAAA": "", "EEEE": "", "PPPP": BlockedServerCopy, "NNNN": BlockedServerCopy, "ZZZZ": BlockedServerCopy}
			for acc, blocked := range want {
				it := items[filepath.Join(home, "Library/Mail/V10", acc, "INBOX.mbox/U1/Data/3/Attachments/7")]
				if it.NominalSize != 100 {
					t.Errorf("%s: size %d, want 100 (only the attachments)", acc, it.NominalSize)
				}
				if it.Preselected || it.Risk != "review" || it.Remove != "trash" {
					t.Errorf("%s: %+v", acc, it)
				}
				got := it.Blocked
				if blocked == "" {
					if got != "" {
						t.Errorf("%s: blocked %q, want selectable", acc, got)
					}
					continue
				}
				if got != blocked || it.BlockedBy != TextServerCopy {
					t.Errorf("%s: blocked %q by %q, want %q", acc, got, it.BlockedBy, blocked)
				}
			}
		})
	}
}

func TestMailUnreadableAccountsBlockAll(t *testing.T) {
	for name, setup := range map[string]func(home string){
		"corrupt": func(home string) {
			p := filepath.Join(home, "Library/Mail/V10/MailData/Accounts.plist")
			_ = os.WriteFile(p, []byte("not a plist"), 0o644)
		},
		"missing": func(home string) { _ = os.Remove(filepath.Join(home, "Library/Mail/V10/MailData/Accounts.plist")) },
		"no MailAccounts": func(home string) {
			xmlPlist(t, filepath.Join(home, "Library/Mail/V10/MailData/Accounts.plist"), `<dict/>`)
		},
	} {
		t.Run(name, func(t *testing.T) {
			home := fakeHome(t)
			mailTree(t, home, mailAccountsXML, false)
			setup(home)
			items := sourceItems(t, scanCleanup(t, nil), "cleanup.mail-attachments")
			if len(items) != 5 {
				t.Fatalf("%d items", len(items))
			}
			for p, it := range items {
				if it.Blocked != BlockedServerCopy {
					t.Errorf("%s: blocked %q, want %q", p, it.Blocked, BlockedServerCopy)
				}
			}
		})
	}
}

func TestMailRunningOwnerAndNoLinks(t *testing.T) {
	home := fakeHome(t)
	mailTree(t, home, mailAccountsXML, false)
	// A link named Attachments must not be followed or offered.
	outside := t.TempDir()
	fileOf(t, filepath.Join(outside, "secret"), 50)
	if err := os.Symlink(outside, filepath.Join(home, "Library/Mail/V10/AAAA/INBOX.mbox/Attachments")); err != nil {
		t.Fatal(err)
	}
	items := sourceItems(t, scanCleanup(t, fakeOwners(map[string]string{"com.apple.mail": "Mail"})), "cleanup.mail-attachments")
	if len(items) != 5 {
		t.Fatalf("%d items: %v", len(items), srcKeys(items))
	}
	for p, it := range items {
		if len(it.Owners) != 1 || it.Owners[0] != "com.apple.mail" {
			t.Errorf("%s: owners %v", p, it.Owners)
		}
		if strings.Contains(p, "INBOX.mbox/Attachments") {
			t.Errorf("a link was offered: %s", p)
		}
	}
}

func srcKeys[V any](m map[string]V) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// ---- broken preferences ---------------------------------------------------

func TestBrokenPreferences(t *testing.T) {
	home := fakeHome(t)
	pref := filepath.Join(home, "Library/Preferences")
	xmlPlist(t, filepath.Join(pref, "com.good.xml.plist"), `<dict><key>a</key><string>b</string></dict>`)
	binaryPlist(t, filepath.Join(pref, "com.good.binary.plist"), `<dict><key>a</key><integer>1</integer></dict>`)
	fileOf(t, filepath.Join(pref, "com.broken.app.plist"), 0)
	if err := os.WriteFile(filepath.Join(pref, "com.broken.text.plist"), []byte("<plist><dict>"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pref, "com.apple.broken.plist"), []byte("junk"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pref, ".GlobalPreferences.plist"), []byte("junk"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pref, "notes.txt"), []byte("junk"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pref, "ByHost", "x"), nil, 0o644); err != nil {
		if err := os.MkdirAll(filepath.Join(pref, "ByHost"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(pref, "ByHost", "com.byhost.broken.plist"), []byte("junk"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(pref, "com.broken.app.plist"), filepath.Join(pref, "com.link.plist")); err != nil {
		t.Fatal(err)
	}
	items := sourceItems(t, scanCleanup(t, fakeOwners(map[string]string{"com.broken.text": "Text"})), "cleanup.broken-preferences")
	got := srcKeys(items)
	want := []string{filepath.Join(pref, "com.broken.app.plist"), filepath.Join(pref, "com.broken.text.plist")}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("items\n%v\nwant\n%v", got, want)
	}
	zero := items[want[0]]
	if zero.NominalSize != 0 || len(zero.Owners) != 1 || zero.Owners[0] != "com.broken.app" || zero.Preselected {
		t.Errorf("zero-byte item: %+v", zero)
	}
	if items[want[1]].NominalSize != int64(len("<plist><dict>")) {
		t.Errorf("size of the text file: %d", items[want[1]].NominalSize)
	}
}

// ---- Photos caches --------------------------------------------------------

func TestPhotosCachesOnlyTheTwoFolders(t *testing.T) {
	home := fakeHome(t)
	t.Cleanup(SetPhotosOpenByForTest(func(ts []procs.OpenTarget) []procs.OpenState { return make([]procs.OpenState, len(ts)) }))
	lib := filepath.Join(home, "Pictures/My Library.photoslibrary")
	fileOf(t, filepath.Join(lib, "resources/caches/c1"), 11)
	fileOf(t, filepath.Join(lib, "resources/caches/deep/c2"), 12)
	fileOf(t, filepath.Join(lib, "resources/derivatives/masters/0/m1"), 21)
	fileOf(t, filepath.Join(lib, "resources/derivatives/thumbs/t1"), 900)
	fileOf(t, filepath.Join(lib, "resources/other/o1"), 901)
	fileOf(t, filepath.Join(lib, "originals/0/IMG.heic"), 902)
	fileOf(t, filepath.Join(lib, "database/Photos.sqlite"), 903)
	fileOf(t, filepath.Join(lib, "private/p"), 904)
	fileOf(t, filepath.Join(lib, "scopes/s"), 905)
	// Not a library, and a library whose name is a link.
	fileOf(t, filepath.Join(home, "Pictures/Holiday/resources/caches/x"), 7)
	other := t.TempDir()
	fileOf(t, filepath.Join(other, "resources/caches/x"), 8)
	if err := os.Symlink(other, filepath.Join(home, "Pictures/Linked.photoslibrary")); err != nil {
		t.Fatal(err)
	}
	s := scanCleanup(t, nil)
	items := sourceItems(t, s, "cleanup.photos-caches")
	want := []string{filepath.Join(lib, "resources/caches/c1"), filepath.Join(lib, "resources/caches/deep")}
	if got := srcKeys(items); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("items\n%v\nwant\n%v", got, want)
	}
	for i, size := range []int64{11, 12} {
		if n := items[want[i]].NominalSize; n != size {
			t.Errorf("%s size %d, want %d", want[i], n, size)
		}
		if items[want[i]].Blocked != "" {
			t.Errorf("%s blocked %q", want[i], items[want[i]].Blocked)
		}
	}
	for _, it := range s.Items() {
		for _, bad := range []string{"originals", "database", "private", "scopes", "thumbs", "other"} {
			if strings.Contains(it.Path, "/"+bad) {
				t.Errorf("an item under %s: %s", bad, it.Path)
			}
		}
	}
	// Photos is the only owner: the daemons are not (they restart on demand).
	for _, it := range items {
		if len(it.Owners) != 1 || it.Owners[0] != "com.apple.Photos" {
			t.Errorf("owners %v, want only Photos", it.Owners)
		}
	}
	// S5: the masters are not offered, and the allowance refuses them.
	if v := paths.CheckPhotosCache(filepath.Join(lib, "resources/derivatives/masters/0")); v.Allowed {
		t.Error("a masters path was allowed")
	}
}

func hasOwner(it Item, o string) bool {
	for _, x := range it.Owners {
		if x == o {
			return true
		}
	}
	return false
}

// ---- language files -------------------------------------------------------

// makeApp writes a tiny app bundle. signed is "" (no signature), "adhoc", or
// "mas" (an App Store receipt, no signature).
func makeApp(t *testing.T, root, name, id, signed string, langs ...string) string {
	t.Helper()
	app := filepath.Join(root, name+".app")
	exe := filepath.Join(app, "Contents/MacOS/tool")
	if err := os.MkdirAll(filepath.Dir(exe), 0o755); err != nil {
		t.Fatal(err)
	}
	src, err := os.ReadFile("/usr/bin/true")
	if err != nil {
		t.Skip("no /usr/bin/true")
	}
	if err := os.WriteFile(exe, src, 0o755); err != nil {
		t.Fatal(err)
	}
	xmlPlist(t, filepath.Join(app, "Contents/Info.plist"),
		`<dict><key>CFBundleIdentifier</key><string>`+id+`</string><key>CFBundleExecutable</key><string>tool</string></dict>`)
	for _, l := range langs {
		fileOf(t, filepath.Join(app, "Contents/Resources", l+".lproj/Localizable.strings"), 1000)
	}
	fileOf(t, filepath.Join(app, "Contents/Resources/readme.txt"), 5)
	if signed == "mas" {
		fileOf(t, filepath.Join(app, "Contents/_MASReceipt/receipt"), 5)
	}
	cs := func(args ...string) {
		if out, err := exec.Command("/usr/bin/codesign", args...).CombinedOutput(); err != nil {
			t.Skipf("codesign %v: %v %s", args, err, out)
		}
	}
	cs("--remove-signature", exe)
	if signed == "adhoc" {
		cs("-s", "-", "--force", app)
	}
	return app
}

func languagesHome(t *testing.T) (home, sys string) {
	t.Helper()
	home = fakeHome(t)
	sys = t.TempDir()
	t.Cleanup(paths.SetSystemRootForTest(sys))
	xmlPlist(t, filepath.Join(home, "Library/Preferences/.GlobalPreferences.plist"),
		`<dict><key>AppleLanguages</key><array><string>en-GB</string><string>fr-FR</string></array></dict>`)
	return home, sys
}

func TestLanguageFilesSignedUnsignedAndStore(t *testing.T) {
	home, sys := languagesHome(t)
	langs := []string{"en", "en_GB", "fr", "fr_CA", "Base", "de", "ja", "zh-Hans", "English", "Unknown thing"}
	sysApps := filepath.Join(sys, "Applications")
	homeApps := filepath.Join(home, "Applications")
	makeApp(t, homeApps, "Plain", "com.example.plain", "", langs...)
	makeApp(t, sysApps, "Plain2", "com.example.plain2", "", langs...)
	makeApp(t, homeApps, "Sealed", "com.example.sealed", "adhoc", langs...)
	makeApp(t, sysApps, "Store", "com.example.store", "mas", langs...)
	makeApp(t, sysApps, "AppleThing", "com.apple.thing", "", langs...)
	makeApp(t, sysApps, "Nothing", "com.example.none", "", "en", "fr", "Base")
	s := scanCleanup(t, nil)
	items := sourceItems(t, s, "cleanup.language-files")
	dropped := []string{"de", "ja", "zh-Hans"}
	var wantPaths []string
	for _, d := range dropped {
		for _, base := range []string{
			filepath.Join(homeApps, "Plain.app"), filepath.Join(sysApps, "Plain2.app"), filepath.Join(homeApps, "Sealed.app"),
		} {
			wantPaths = append(wantPaths, filepath.Join(base, "Contents/Resources", d+".lproj"))
		}
	}
	sort.Strings(wantPaths)
	// The Resolved form of the fake system root may differ from its plain form.
	norm := func(p string) string {
		r, err := filepath.EvalSymlinks(filepath.Dir(p))
		if err != nil {
			return p
		}
		return filepath.Join(r, filepath.Base(p))
	}
	got := map[string]Item{}
	for p, it := range items {
		got[norm(p)] = it
	}
	var gotKeys []string
	for p := range got {
		gotKeys = append(gotKeys, p)
	}
	sort.Strings(gotKeys)
	var wantNorm []string
	for _, p := range wantPaths {
		wantNorm = append(wantNorm, norm(p))
	}
	sort.Strings(wantNorm)
	if strings.Join(gotKeys, "\n") != strings.Join(wantNorm, "\n") {
		t.Fatalf("items\n%s\nwant\n%s", strings.Join(gotKeys, "\n"), strings.Join(wantNorm, "\n"))
	}
	for p, it := range got {
		if it.NominalSize != 1000 {
			t.Errorf("%s: size %d, want 1000", p, it.NominalSize)
		}
		switch {
		case strings.Contains(p, "/Sealed.app/"):
			if it.Blocked != BlockedKept || it.BlockedBy != TextKeptSigned {
				t.Errorf("%s: blocked %q by %q", p, it.Blocked, it.BlockedBy)
			}
		case strings.HasPrefix(p, norm(homeApps)+"/Plain.app/"):
			if it.Blocked != "" {
				t.Errorf("%s: an unsigned app's folder must be selectable, blocked %q (%s)", p, it.Blocked, it.BlockedBy)
			}
		default:
			if it.Blocked != "" {
				t.Errorf("%s: blocked %q", p, it.Blocked)
			}
		}
		if it.Preselected {
			t.Errorf("%s is preselected", p)
		}
	}
}

func TestLanguageFilesUnknownLanguagesKeepEverything(t *testing.T) {
	home, sys := languagesHome(t)
	makeApp(t, filepath.Join(home, "Applications"), "Plain", "com.example.plain", "", "de", "ja")
	_ = sys
	for name, setup := range map[string]func(){
		"missing": func() { _ = os.Remove(filepath.Join(home, "Library/Preferences/.GlobalPreferences.plist")) },
		"corrupt": func() {
			_ = os.WriteFile(filepath.Join(home, "Library/Preferences/.GlobalPreferences.plist"), []byte("junk"), 0o644)
		},
		"empty list": func() {
			xmlPlist(t, filepath.Join(home, "Library/Preferences/.GlobalPreferences.plist"), `<dict><key>AppleLanguages</key><array/></dict>`)
		},
	} {
		t.Run(name, func(t *testing.T) {
			setup()
			if items := sourceItems(t, scanCleanup(t, nil), "cleanup.language-files"); len(items) != 0 {
				t.Fatalf("with no known languages %d items were offered", len(items))
			}
		})
	}
}

func TestLanguagePart(t *testing.T) {
	for in, want := range map[string]string{"en-GB": "en", "en_GB": "en", "zh-Hans-CN": "zh", "FR": "fr", "English": "en", "German": "de"} {
		if got, ok := languagePart(in); !ok || got != want {
			t.Errorf("%q: %q %v, want %q", in, got, ok, want)
		}
	}
	for _, in := range []string{"", "Unknown thing", "x", "12", "../x"} {
		if _, ok := languagePart(in); ok {
			t.Errorf("%q is no language", in)
		}
	}
}

// ---- fix round 3 ----------------------------------------------------------

func TestBrokenPreferencesCoreFoundationReadsMore(t *testing.T) {
	home := fakeHome(t)
	pref := filepath.Join(home, "Library/Preferences")
	write := func(name string, data []byte) {
		t.Helper()
		if err := os.MkdirAll(pref, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(pref, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	wide := append([]byte("bplist00"), 0x14)
	wide = append(wide, make([]byte, 8)...)
	wide = append(wide, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff) // 2^64-1 in 16 bytes
	wide = append(wide, 8)                                              // the offset table
	tr := make([]byte, 32)
	tr[6], tr[7], tr[15], tr[31] = 1, 1, 1, byte(len(wide)-1)
	write("com.fix.wide.plist", append(wide, tr...))
	write("com.fix.openstep.plist", []byte("{ a = b; c = (d, e); }"))
	write("com.fix.uint64.plist", []byte(`<plist version="1.0"><integer>18446744073709551615</integer></plist>`))
	write("com.fix.comment.plist", []byte(`<plist version="1.0"><!-- a -- b --><string>x</string></plist>`))
	write("com.fix.xml11.plist", []byte(`<?xml version="1.1"?><plist version="1.0"><string>x</string></plist>`))
	write("com.fix.control.plist", []byte("<plist version=\"1.0\"><string>a\x03b</string></plist>"))
	write("com.fix.broken.plist", []byte("<plist><dict>"))
	items := sourceItems(t, scanCleanup(t, nil), "cleanup.broken-preferences")
	if got := srcKeys(items); len(got) != 1 || got[0] != filepath.Join(pref, "com.fix.broken.plist") {
		t.Fatalf("items %v: only the file CoreFoundation refuses is broken", got)
	}
	rpref, err := filepath.EvalSymlinks(pref)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"wide", "openstep", "uint64", "comment", "xml11", "control"} {
		if broken, known := PlistBroken(filepath.Join(rpref, "com.fix."+n+".plist")); broken || !known {
			t.Errorf("%s: broken=%v known=%v", n, broken, known)
		}
	}
	if broken, known := PlistBroken(filepath.Join(rpref, "com.fix.broken.plist")); !broken || !known {
		t.Errorf("broken file: %v %v", broken, known)
	}
}

// S7: a file over the limit is unknown, not broken.
func TestOversizePreferenceIsNotBroken(t *testing.T) {
	home := fakeHome(t)
	pref := filepath.Join(home, "Library/Preferences")
	big := make([]byte, maxPlistRead+1)
	copy(big, "<plist><dict>")
	if err := os.MkdirAll(pref, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pref, "com.fix.big.plist"), big, 0o644); err != nil {
		t.Fatal(err)
	}
	if items := sourceItems(t, scanCleanup(t, nil), "cleanup.broken-preferences"); len(items) != 0 {
		t.Fatalf("an oversize file was listed: %v", srcKeys(items))
	}
	if b, k := classifyPlist(big[:maxPlistRead]); k && !b {
		t.Log("at the limit it is judged")
	}
	if b, k := classifyPlist(big); b || k {
		t.Errorf("oversize: broken=%v known=%v", b, k)
	}
}

func appWithRegion(t *testing.T, root, name, id, region string, langs ...string) string {
	t.Helper()
	app := makeApp(t, root, name, id, "", langs...)
	body := `<dict><key>CFBundleIdentifier</key><string>` + id + `</string><key>CFBundleExecutable</key><string>tool</string>`
	if region != "" {
		body += `<key>CFBundleDevelopmentRegion</key><string>` + region + `</string>`
	}
	xmlPlist(t, filepath.Join(app, "Contents/Info.plist"), body+`</dict>`)
	return app
}

func TestLanguageFilesDevelopmentRegionAndLastLanguage(t *testing.T) {
	home, _ := languagesHome(t) // the person reads en-GB and fr-FR
	_ = os.MkdirAll(filepath.Join(home, "Applications"), 0o755)
	root, err := filepath.EvalSymlinks(filepath.Join(home, "Applications"))
	if err != nil {
		t.Fatal(err)
	}
	appWithRegion(t, root, "Dev", "com.example.dev", "de", "de", "ja")                 // de is the region, nothing readable left
	appWithRegion(t, root, "DevBase", "com.example.devbase", "de", "de", "ja", "Base") // Base is readable: ja goes, de stays
	appWithRegion(t, root, "Only", "com.example.only", "en", "ja")                     // one foreign language: nothing readable left
	appWithRegion(t, root, "Plain", "com.example.plain", "", "de", "fr")               // no region: en; fr is read, de goes
	app := appWithRegion(t, root, "NoInfo", "com.example.noinfo", "en", "de", "en")
	if err := os.Remove(filepath.Join(app, "Contents/Info.plist")); err != nil {
		t.Fatal(err)
	}
	items := sourceItems(t, scanCleanup(t, nil), "cleanup.language-files")
	var got []string
	for p := range items {
		rel, _ := filepath.Rel(root, p)
		got = append(got, rel)
	}
	sort.Strings(got)
	want := []string{"DevBase.app/Contents/Resources/ja.lproj", "Plain.app/Contents/Resources/de.lproj"}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("items\n%v\nwant\n%v", got, want)
	}
	// S1: the app is the owner of its folders: bundle id and program.
	for p, it := range items {
		if len(it.Owners) != 2 || it.Owners[0] == "" || !strings.HasSuffix(it.Owners[1], ".app/Contents/MacOS/tool") {
			t.Errorf("%s: owners %v", p, it.Owners)
		}
	}
}

func TestLanguageFilesRunningAppBlocksTheItem(t *testing.T) {
	home, _ := languagesHome(t)
	app := appWithRegion(t, filepath.Join(home, "Applications"), "Plain", "com.example.plain", "en", "de", "en")
	exe, err := filepath.EvalSymlinks(filepath.Join(app, "Contents/MacOS/tool"))
	if err != nil {
		t.Fatal(err)
	}
	for _, running := range []string{"com.example.plain", exe} {
		items := sourceItems(t, scanCleanup(t, fakeOwners(map[string]string{running: "Plain"})), "cleanup.language-files")
		if len(items) != 1 {
			t.Fatalf("%d items", len(items))
		}
		for _, it := range items {
			if it.Blocked != BlockedOwnerRunning {
				t.Errorf("%s running: blocked %q", running, it.Blocked)
			}
		}
	}
}

// S6: two accounts of one folder name need both to be server accounts, and a
// local mailbox or the drafts are never offered.
func TestMailAccountsAndMailboxes(t *testing.T) {
	home := fakeHome(t)
	xmlPlist(t, filepath.Join(home, "Library/Mail/V10/MailData/Accounts.plist"), `<dict><key>MailAccounts</key><array>
<dict><key>AccountType</key><string>IMAPAccount</string><key>UniqueId</key><string>DUP</string></dict>
<dict><key>AccountType</key><string>LocalAccount</string><key>UniqueId</key><string>DUP</string></dict>
<dict><key>AccountType</key><string>IMAPAccount</string><key>UniqueId</key><string>OK</string></dict>
</array></dict>`)
	for _, a := range []string{"DUP", "OK"} {
		fileOf(t, filepath.Join(home, "Library/Mail/V10", a, "INBOX.mbox/U/Data/Attachments/1/f"), 10)
	}
	fileOf(t, filepath.Join(home, "Library/Mail/V10/OK/Drafts.mbox/U/Data/Attachments/1/f"), 10)
	fileOf(t, filepath.Join(home, "Library/Mail/V10/OK/On My Mac.mbox/U/Data/Attachments/1/f"), 10)
	fileOf(t, filepath.Join(home, "Library/Mail/V10/maildata/Attachments/1/f"), 10)
	items := sourceItems(t, scanCleanup(t, nil), "cleanup.mail-attachments")
	if len(items) != 2 {
		t.Fatalf("%d items: %v", len(items), srcKeys(items))
	}
	for p, it := range items {
		dup := strings.Contains(p, "/DUP/")
		if dup != (it.Blocked == BlockedServerCopy) {
			t.Errorf("%s: blocked %q", p, it.Blocked)
		}
	}
}

func TestMailUnreadableMailboxIsNoted(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root reads everything")
	}
	home := fakeHome(t)
	xmlPlist(t, filepath.Join(home, "Library/Mail/V10/MailData/Accounts.plist"), mailAccountsXML)
	box := filepath.Join(home, "Library/Mail/V10/AAAA/Locked.mbox")
	fileOf(t, filepath.Join(box, "U/x"), 5)
	if err := os.Chmod(box, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(box, 0o755) })
	s := scanCleanup(t, nil)
	found := false
	for _, n := range s.Notes() {
		if n.RuleID == "cleanup.mail-attachments" && strings.HasSuffix(n.Path, "Locked.mbox") {
			found = true
		}
	}
	if !found {
		t.Errorf("no note for the unreadable mailbox: %+v", s.Notes())
	}
}

// ---- fix round 4 ----------------------------------------------------------

func photosHome(t *testing.T) (string, string) {
	t.Helper()
	home := fakeHome(t)
	lib := filepath.Join(home, "Pictures/L.photoslibrary")
	fileOf(t, filepath.Join(lib, "resources/caches/c1"), 11)
	return home, lib
}

func TestPhotosDaemonHoldingAFileRefusesTheItem(t *testing.T) {
	_, lib := photosHome(t)
	var asked []procs.OpenTarget
	state := procs.OpenState{}
	t.Cleanup(SetPhotosOpenByForTest(func(ts []procs.OpenTarget) []procs.OpenState {
		asked = append(asked, ts...)
		return []procs.OpenState{state}
	}))
	item := func(owners func() (OwnerCheck, error)) Item {
		items := sourceItems(t, scanCleanup(t, owners), "cleanup.photos-caches")
		if len(items) != 1 {
			t.Fatalf("%d items", len(items))
		}
		return items[filepath.Join(lib, "resources/caches/c1")]
	}
	// A daemon runs, and holds no file of the item: not refused.
	daemons := map[string]string{}
	for _, d := range photosDaemons {
		daemons[d] = d
	}
	if it := item(fakeOwners(daemons)); it.Blocked != "" {
		t.Errorf("a running daemon with no file open: blocked %q", it.Blocked)
	}
	if len(asked) == 0 || !asked[0].Tree || len(asked[0].Paths) == 0 {
		t.Errorf("the open files were not asked about the folder: %+v", asked)
	}
	// A daemon holds a file inside it: refused with the plain line.
	state = procs.OpenState{By: "photolibraryd"}
	if it := item(nil); it.Blocked != BlockedPhotosBusy || it.BlockedBy != "This may be in use now. Try again later." {
		t.Errorf("a daemon holding a file: blocked %q by %q", it.Blocked, it.BlockedBy)
	}
	// Photos itself running refuses it as an owner.
	state = procs.OpenState{}
	if it := item(fakeOwners(map[string]string{"com.apple.Photos": "Photos"})); it.Blocked != BlockedOwnerRunning {
		t.Errorf("Photos running: blocked %q", it.Blocked)
	}
	// Any other holder, a list nobody can read, and a list a Photos daemon
	// refused to give refuse it too.
	for _, st := range []procs.OpenState{
		{By: "Finder"},
		{Unknown: true},
		{Unknown: true, Why: "procs: list processes: boom"},
		{Unknown: true, Why: "procs: open files of process 9: operation not permitted (refused by: login, photolibraryd)"},
		{Unknown: true, Why: "x (refused by: )"},
		{Unknown: true, Why: "x: operation not permitted (refused by: process 812)"},
		{SystemRefusedBy: []string{"nsurlsessiond", "photolibraryd"}},
		{Unknown: true, Why: "x (refused by: login); the owner of some processes could not be read"},
	} {
		state = st
		if it := item(nil); it.Blocked != BlockedPhotosBusy {
			t.Errorf("%+v: blocked %q", st, it.Blocked)
		}
	}
	// A list only unrelated programs refused does not.
	state = procs.OpenState{Unknown: true, Why: "procs: open files of process 9: operation not permitted (refused by: login)", SystemRefusedBy: []string{"routined"}}
	if it := item(nil); it.Blocked != "" {
		t.Errorf("only login refused: blocked %q", it.Blocked)
	}
}

func TestLanguageFilesUnknownDevelopmentRegionOffersNothing(t *testing.T) {
	home, _ := languagesHome(t)
	_ = os.MkdirAll(filepath.Join(home, "Applications"), 0o755)
	root, _ := filepath.EvalSymlinks(filepath.Join(home, "Applications"))
	appWithRegion(t, root, "Swede", "com.example.swede", "Swedish", "sv", "ja", "en")
	appWithRegion(t, root, "Odd", "com.example.odd", "Klingonese", "tlh", "ja", "en")
	items := sourceItems(t, scanCleanup(t, nil), "cleanup.language-files")
	var got []string
	for p := range items {
		rel, _ := filepath.Rel(root, p)
		got = append(got, rel)
	}
	// Swedish is a known old name: sv stays, ja goes. Klingonese is no known
	// language: nothing of that app is offered.
	if len(got) != 1 || got[0] != "Swede.app/Contents/Resources/ja.lproj" {
		t.Fatalf("items %v", got)
	}
}

// B: the localizations an app declares.
func TestLanguageFilesDeclaredLocalizationsTheLanguagePersonReadsNone(t *testing.T) {
	home, _ := languagesHome(t) // en-GB and fr-FR
	_ = os.MkdirAll(filepath.Join(home, "Applications"), 0o755)
	root, _ := filepath.EvalSymlinks(filepath.Join(home, "Applications"))
	declare := func(name, id string, locs ...string) {
		app := appWithRegion(t, root, name, id, "en", "de", "ja", "en")
		var b strings.Builder
		for _, l := range locs {
			b.WriteString("<string>" + l + "</string>")
		}
		xmlPlist(t, filepath.Join(app, "Contents/Info.plist"), `<dict><key>CFBundleIdentifier</key><string>`+id+
			`</string><key>CFBundleExecutable</key><string>tool</string><key>CFBundleDevelopmentRegion</key><string>en</string><key>CFBundleLocalizations</key><array>`+b.String()+`</array></dict>`)
	}
	declare("OnlyForeign", "com.example.foreign", "de", "ja")
	declare("DeclaresEnglish", "com.example.english", "de", "en")
	items := sourceItems(t, scanCleanup(t, nil), "cleanup.language-files")
	for p := range items {
		if strings.Contains(p, "OnlyForeign.app") {
			t.Errorf("an app that declares nothing the person reads was offered: %s", p)
		}
	}
	if len(items) != 2 {
		t.Errorf("%d items, want the two folders of DeclaresEnglish: %v", len(items), srcKeys(items))
	}
}

func TestIsMailData(t *testing.T) {
	for _, n := range []string{"MailData", "maildata", "MAILDATA"} {
		if !isMailData(n) {
			t.Errorf("%s", n)
		}
	}
	if isMailData("MailData2") {
		t.Error("MailData2")
	}
}

// Nit 4: the CoreFoundation limit is 4 MiB; a larger file is unknown, not broken.
func TestPreferenceOverTheCoreFoundationLimitIsNotBroken(t *testing.T) {
	big := make([]byte, 5<<20)
	copy(big, "<plist><dict>")
	if b, k := classifyPlist(big); b || k {
		t.Errorf("5 MiB: broken=%v known=%v", b, k)
	}
	if b, k := classifyPlist([]byte("<plist><dict>")); !b || !k {
		t.Errorf("small broken file: broken=%v known=%v", b, k)
	}
}
