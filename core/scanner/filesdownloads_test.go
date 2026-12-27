//go:build preentest

package scanner

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/fsx"
)

// quarantineOf makes the quarantine reader of a test say what the map says for a
// name, and nothing for any other: no test reads a real attribute.
func quarantineOf(t *testing.T, by map[string]string) {
	t.Helper()
	prev := readQuarantine
	readQuarantine = func(_ *fsx.Dir, _, name string, _ fsx.Identity) ([]byte, bool) {
		v, ok := by[name]
		return []byte(v), ok
	}
	t.Cleanup(func() { readQuarantine = prev })
}

func downloadItems(home string, s *Session) map[string]Item {
	out := map[string]Item{}
	for rel, it := range fileItems(home, s) {
		if it.Group == GroupDownloads {
			out[rel] = it
		}
	}
	return out
}

func largeOldItems(home string, s *Session) map[string]Item {
	out := map[string]Item{}
	for rel, it := range fileItems(home, s) {
		if it.Group == GroupLargeOld {
			out[rel] = it
		}
	}
	return out
}

// Every top-level entry of Downloads is one item, whatever its size: a file, a
// package, a folder. The folder is not opened up, and nothing hidden is offered.
func TestDownloadsOffersEveryTopLevelEntry(t *testing.T) {
	home := filesTest(t)
	quarantineOf(t, nil)
	mkfile(t, filepath.Join(home, "Downloads", "tiny.txt"), 100)
	big(t, filepath.Join(home, "Downloads", "film.mov"))
	mkfile(t, filepath.Join(home, "Downloads", "Thing.bundle", "inner.bin"), 300)
	big(t, filepath.Join(home, "Downloads", "unpacked", "a.bin"))
	mkfile(t, filepath.Join(home, "Downloads", "unpacked", "sub", "b.bin"), 5)
	mkfile(t, filepath.Join(home, "Downloads", ".hidden"), 10)
	mkfile(t, filepath.Join(home, "Downloads", ".DS_Store"), 10)
	for _, p := range []string{"tiny.txt", "Thing.bundle", "unpacked"} {
		old(t, filepath.Join(home, "Downloads", p))
	}
	s := scanFiles(t, filesScanner(t))

	dl := downloadItems(home, s)
	if got, want := fileKeys(dl), []string{"Downloads/Thing.bundle", "Downloads/film.mov", "Downloads/tiny.txt", "Downloads/unpacked"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("downloads %v, want %v", got, want)
	}
	for rel, it := range dl {
		if it.Module != "files" || it.RuleID != "files.downloads" || it.Risk != catalogue.RiskReview || it.Remove != catalogue.RemoveTrash || it.Preselected {
			t.Errorf("%s: %+v", rel, it)
		}
		if it.Source != SourceOther || it.Partial || it.Added.IsZero() || it.Identity.Ino == 0 {
			t.Errorf("%s: source %q partial %v added %v", rel, it.Source, it.Partial, it.Added)
		}
	}
	if it := dl["Downloads/tiny.txt"]; it.Package || it.Folder || it.SizeOnDisk == 0 || len(it.AlsoIn) != 0 {
		t.Errorf("a small file is an item, and is not also a large one: %+v", it)
	}
	if it := dl["Downloads/Thing.bundle"]; !it.Package || it.Folder || it.Kind != "package" {
		t.Errorf("a package: %+v", it)
	}
	f := dl["Downloads/unpacked"]
	if !f.Package || !f.Folder || f.SizeOnDisk < bigData+5 || f.Partial {
		t.Errorf("a folder is measured as one: %+v", f)
	}
	if it := dl["Downloads/film.mov"]; !reflect.DeepEqual(it.AlsoIn, []string{GroupLargeOld}) {
		t.Errorf("a large download is also in large-old: %+v", it.AlsoIn)
	}
	// Large and old keeps what is inside the folder, and nothing else of Downloads.
	if got, want := fileKeys(largeOldItems(home, s)), []string{"Downloads/unpacked/a.bin"}; !reflect.DeepEqual(got, want) {
		t.Errorf("large-old %v, want %v", got, want)
	}
	// One path, one item: the large movie is in the session once.
	n := 0
	for _, it := range s.Items() {
		if it.Path == filepath.Join(home, "Downloads", "film.mov") {
			n++
		}
	}
	if n != 1 {
		t.Errorf("film.mov is %d items", n)
	}
	// The hidden entries of Downloads are counted once, by the walk that passes there.
	hidden := reasonNotes(s, ReasonHidden)
	if len(hidden) != 1 || !strings.Contains(hidden[0].Detail, "2 hidden entries") {
		t.Errorf("hidden notes %+v", hidden)
	}
	groups := s.Groups()
	if len(groups) != 2 || groups[1].ID != GroupDownloads || groups[1].Items != 4 || groups[1].Selected != 0 {
		t.Errorf("groups %+v", groups)
	}
}

// Downloads is looked at whatever folder was picked, also when the picked folder
// is refused.
func TestDownloadsIsAlwaysLookedAt(t *testing.T) {
	home := filesTest(t)
	quarantineOf(t, nil)
	mkfile(t, filepath.Join(home, "Downloads", "a.txt"), 10)
	mkfile(t, filepath.Join(home, "Downloads", ".hidden"), 10)
	big(t, filepath.Join(home, "Documents", "doc.bin"))
	s := scanFilesWith(t, filesScanner(t), FilesOptions{MinSize: small, Folder: filepath.Join(home, "Documents")})
	if got := fileKeys(downloadItems(home, s)); !reflect.DeepEqual(got, []string{"Downloads/a.txt"}) {
		t.Errorf("a picked folder elsewhere: %v", got)
	}
	if got := fileKeys(largeOldItems(home, s)); !reflect.DeepEqual(got, []string{"Documents/doc.bin"}) {
		t.Errorf("large-old %v", got)
	}
	// The walk does not pass through Downloads, so Downloads says what it skipped.
	var own []RuleNote
	for _, n := range reasonNotes(s, ReasonHidden) {
		if n.RuleID == RuleDownloads {
			own = append(own, n)
		}
	}
	if len(own) != 1 || own[0].Path != filepath.Join(home, "Downloads") {
		t.Errorf("hidden notes %+v", reasonNotes(s, ReasonHidden))
	}

	// A folder the scan refuses: still Downloads, and the refusal is said.
	s = scanFilesWith(t, filesScanner(t), FilesOptions{MinSize: small, Folder: "/etc"})
	if got := fileKeys(downloadItems(home, s)); !reflect.DeepEqual(got, []string{"Downloads/a.txt"}) {
		t.Errorf("a refused folder: %v", got)
	}
	if _, ok := noteOf(s, ReasonSkippedFolder); !ok {
		t.Error("the refusal of the picked folder is not said")
	}
	if len(largeOldItems(home, s)) != 0 {
		t.Errorf("large-old %v", fileKeys(largeOldItems(home, s)))
	}
}

// Links in Downloads are not items and are not followed; a Downloads that is
// itself a link is not entered.
func TestDownloadsFollowsNoLink(t *testing.T) {
	home := filesTest(t)
	quarantineOf(t, nil)
	mkfile(t, filepath.Join(home, "Elsewhere", "secret.txt"), 10)
	mkfile(t, filepath.Join(home, "Downloads", "real.txt"), 10)
	if err := os.Symlink(filepath.Join(home, "Elsewhere", "secret.txt"), filepath.Join(home, "Downloads", "filelink")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(home, "Elsewhere"), filepath.Join(home, "Downloads", "dirlink")); err != nil {
		t.Fatal(err)
	}
	s := scanFiles(t, filesScanner(t))
	if got := fileKeys(downloadItems(home, s)); !reflect.DeepEqual(got, []string{"Downloads/real.txt"}) {
		t.Errorf("links in Downloads: %v", got)
	}

	// Downloads as a link: nothing of it is looked at, and the note says why.
	home = filesTest(t)
	mkfile(t, filepath.Join(home, "Elsewhere", "secret.txt"), 10)
	if err := os.Symlink(filepath.Join(home, "Elsewhere"), filepath.Join(home, "Downloads")); err != nil {
		t.Fatal(err)
	}
	s = scanFiles(t, filesScanner(t))
	if got := fileKeys(downloadItems(home, s)); len(got) != 0 {
		t.Errorf("a linked Downloads: %v", got)
	}
	found := false
	for _, n := range s.Notes() {
		found = found || n.RuleID == RuleDownloads && n.Reason == ReasonLink
	}
	if !found {
		t.Errorf("notes %+v", s.Notes())
	}
}

// A cloud-only file of Downloads is never an item; it is counted once.
func TestDownloadsCloudOnlyFilesAreNotItems(t *testing.T) {
	home := filesTest(t)
	quarantineOf(t, nil)
	mkfile(t, filepath.Join(home, "Downloads", "cloud.mov"), 500)
	mkfile(t, filepath.Join(home, "Downloads", "here.txt"), 10)
	override(t, map[string]func(*fsx.Detail){"cloud.mov": dataless})
	s := scanFiles(t, filesScanner(t))
	if got := fileKeys(downloadItems(home, s)); !reflect.DeepEqual(got, []string{"Downloads/here.txt"}) {
		t.Errorf("items %v", got)
	}
	if n := reasonNotes(s, ReasonCloudFiles); len(n) != 1 || !strings.HasPrefix(n[0].Detail, "1 file is") {
		t.Errorf("a walk through Downloads counts it once: %+v", n)
	}
	// With the walk elsewhere, Downloads counts it itself.
	s = scanFilesWith(t, filesScanner(t), FilesOptions{MinSize: small, Folder: filepath.Join(home, "Documents")})
	n := reasonNotes(s, ReasonCloudFiles)
	if len(n) != 1 || n[0].RuleID != RuleDownloads {
		t.Errorf("Downloads counts its own: %+v", n)
	}
}

// A Photos library of Downloads is not offered, a virtual machine bundle needs its
// own yes, and a freshly downloaded file is marked recent.
func TestDownloadsProtectedLibrariesAndRiskAndRecent(t *testing.T) {
	home := filesTest(t)
	quarantineOf(t, nil)
	mkfile(t, filepath.Join(home, "Downloads", "Pics.photoslibrary", "db"), 10)
	mkfile(t, filepath.Join(home, "Downloads", "Win.utm", "disk"), 10)
	old(t, filepath.Join(home, "Downloads", "Win.utm"))
	mkfile(t, filepath.Join(home, "Downloads", "fresh.zip"), 10)
	when := filesNow.Add(-3 * 24 * time.Hour)
	if err := os.Chtimes(filepath.Join(home, "Downloads", "fresh.zip"), when, when); err != nil {
		t.Fatal(err)
	}
	s := scanFiles(t, filesScanner(t))
	dl := downloadItems(home, s)
	if got := fileKeys(dl); !reflect.DeepEqual(got, []string{"Downloads/Win.utm", "Downloads/fresh.zip"}) {
		t.Fatalf("items %v", got)
	}
	if it := dl["Downloads/Win.utm"]; it.Risk != catalogue.RiskNeverAuto || it.Kind != "vm" {
		t.Errorf("vm: %+v", it)
	}
	if it := dl["Downloads/fresh.zip"]; !it.Recent {
		t.Errorf("fresh: %+v", it.FilesFields)
	}
	found := false
	for _, n := range s.Notes() {
		found = found || n.RuleID == RuleDownloads && n.Reason == ReasonPhotosLibrary
	}
	if !found {
		t.Errorf("no note for the Photos library: %+v", s.Notes())
	}
}

// The number of entries looked at is bounded, and the note says so.
func TestDownloadsEntryCap(t *testing.T) {
	home := filesTest(t)
	quarantineOf(t, nil)
	prev := maxDownloadsEntries
	maxDownloadsEntries = 2
	t.Cleanup(func() { maxDownloadsEntries = prev })
	for _, n := range []string{"a", "b", "c", "d"} {
		mkfile(t, filepath.Join(home, "Downloads", n+".txt"), 10)
	}
	s := scanFiles(t, filesScanner(t))
	if n := len(downloadItems(home, s)); n != 2 {
		t.Errorf("%d items", n)
	}
	capNote := false
	for _, n := range reasonNotes(s, ReasonWalkCap) {
		capNote = capNote || n.RuleID == RuleDownloads && strings.Contains(n.Detail, "2 entries")
	}
	if !capNote {
		t.Errorf("notes %+v", s.Notes())
	}
}

// The source of an entry is the app of its quarantine attribute; AirDrop's agent
// is AirDrop; no attribute is Other; text that cannot be a name is Other.
func TestDownloadsSourceGroups(t *testing.T) {
	home := filesTest(t)
	quarantineOf(t, map[string]string{
		"a.zip":     "0083;5f3e1a2b;Safari;5A3F0F2E-0000-0000-0000-000000000001",
		"b.zip":     "0083;5f3e1a2b;Safari;",
		"c.zip":     "0081;5f3e1a2b;sharingd;",
		"d.zip":     "0083;5f3e1a2b;Google Chrome;",
		"folder":    "0083;5f3e1a2b;Mail;",
		"evil.zip":  "0083;5f3e1a2b;\x1b[31mSafari\x1b[0m\r\n;",
		"empty.zip": "0083;5f3e1a2b;;",
		"short.zip": "0083",
		"huge.zip":  "0083;5f3e1a2b;" + strings.Repeat("A", 5000),
		"utf.zip":   "0083;5f3e1a2b;\xff\xfe;",
	})
	for _, n := range []string{"a.zip", "b.zip", "c.zip", "d.zip", "evil.zip", "empty.zip", "short.zip", "huge.zip", "utf.zip", "none.zip"} {
		mkfile(t, filepath.Join(home, "Downloads", n), 10)
	}
	mkfile(t, filepath.Join(home, "Downloads", "folder", "x"), 10)
	s := scanFiles(t, filesScanner(t))
	got := map[string]string{}
	for rel, it := range downloadItems(home, s) {
		got[strings.TrimPrefix(rel, "Downloads/")] = it.Source
	}
	want := map[string]string{
		"a.zip": "Safari", "b.zip": "Safari", "c.zip": "AirDrop", "d.zip": "Google Chrome", "folder": "Mail",
		"evil.zip":  "[31mSafari[0m", // the escape bytes are gone; what is left is plain text
		"empty.zip": "Other", "short.zip": "Other", "huge.zip": "Other", "utf.zip": "Other", "none.zip": "Other",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("sources\n got %q\nwant %q", got, want)
	}
}

func TestSourceOfQuarantine(t *testing.T) {
	long := "0083;5f3e1a2b;" + strings.Repeat("é", 200) + ";x"
	for _, c := range []struct {
		name, in, want string
	}{
		{"safari", "0083;5f3e1a2b;Safari;UUID", "Safari"},
		{"no uuid", "0083;5f3e1a2b;Safari", "Safari"},
		{"airdrop agent", "0081;5f3e1a2b;sharingd;", SourceAirDrop},
		{"airdrop agent upper", "0081;5f3e1a2b;SharingD;", SourceAirDrop},
		{"space kept inside", "0083;1;Google Chrome;", "Google Chrome"},
		{"trimmed", "0083;1;  Mail  ;", "Mail"},
		{"escaped space", `0083;1;Telegram\x20Lite;u`, "Telegram Lite"},
		{"escaped semicolon", `0083;1;A\x3bB;u`, "A;B"},
		{"escaped control dropped", `0083;1;Sa\x1bfari;u`, "Safari"},
		{"escape not hex stays", `0083;1;A\xZZB;u`, `A\xZZB`},
		{"escape to invalid utf8 stays", `0083;1;A\xffB;u`, `A\xffB`},
		{"empty", "", ""},
		{"two fields", "0083;5f3e1a2b", ""},
		{"empty name", "0083;5f3e1a2b;;u", ""},
		{"only control", "0083;5f3e1a2b;\x00\x07\x1b;u", ""},
		{"escape dropped", "0083;1;\x1b]0;title\x07Safari;u", "]0"},
		{"newline dropped", "0083;1;Sa\nfari;u", "Safari"},
		{"bidi override dropped", "0083;1;Safari\u202egpj.exe;u", "Safarigpj.exe"},
		{"line separator dropped", "0083;1;Sa\u2028fari;u", "Safari"},
		{"invalid utf8", "0083;1;\xff\xfe;u", ""},
		{"partly invalid utf8", "0083;1;Saf\xffari;u", ""},
		{"path text stays text", "0083;1;../../etc/passwd;u", "../../etc/passwd"},
		{"cut", long, strings.Repeat("é", maxSourceRunes)},
		{"over a kibibyte", "0083;1;" + strings.Repeat("A", maxQuarantineBytes) + ";u", ""},
	} {
		if got := SourceOfQuarantine([]byte(c.in)); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
	for _, r := range SourceOfQuarantine([]byte("0083;1;a\x1b[2Jb\u200fc;u")) {
		if r < ' ' || r == 0x7f || r == '\u200f' {
			t.Errorf("a control or formatting character survived: %q", r)
		}
	}
}

// setQuarantine puts the attribute on a path of the test's own.
func setQuarantine(t *testing.T, path string, value []byte) {
	t.Helper()
	if err := unix.Setxattr(path, quarantineAttr, value, 0); err != nil {
		t.Skipf("this file system takes no attribute: %v", err)
	}
}

// The real reader works by handle: it reads the attribute of the entry the scan
// saw, at most a kibibyte, and nothing that is not that entry.
func TestSystemQuarantineReadsByHandle(t *testing.T) {
	root := t.TempDir()
	resolved, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	mkfile(t, filepath.Join(resolved, "ok.zip"), 10)
	mkfile(t, filepath.Join(resolved, "big.zip"), 10)
	mkfile(t, filepath.Join(resolved, "none.zip"), 10)
	mkfile(t, filepath.Join(resolved, "other.zip"), 10)
	mkdir(t, filepath.Join(resolved, "folder"))
	mkdir(t, filepath.Join(resolved, "target"))
	setQuarantine(t, filepath.Join(resolved, "ok.zip"), []byte("0083;5f3e1a2b;Safari;U"))
	setQuarantine(t, filepath.Join(resolved, "folder"), []byte("0083;5f3e1a2b;Mail;U"))
	setQuarantine(t, filepath.Join(resolved, "target"), []byte("0083;5f3e1a2b;Evil;U"))
	setQuarantine(t, filepath.Join(resolved, "other.zip"), []byte("0083;5f3e1a2b;Other app;U"))
	// An attribute of more than a kibibyte is not read.
	setQuarantine(t, filepath.Join(resolved, "big.zip"), append([]byte("0083;5f3e1a2b;Safari;"), bytes.Repeat([]byte("x"), 2000)...))
	if err := os.Symlink(filepath.Join(resolved, "ok.zip"), filepath.Join(resolved, "link.zip")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(resolved, "target"), filepath.Join(resolved, "dirlink")); err != nil {
		t.Fatal(err)
	}
	dir, err := fsx.OpenRoot(resolved)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	dpath, err := dir.Path()
	if err != nil {
		t.Fatal(err)
	}
	idOf := func(name string) fsx.Identity {
		id, _, err := dir.Lstat(name)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	read := func(name string, id fsx.Identity) (string, bool) {
		b, ok := systemQuarantine(dir, dpath, name, id)
		return string(b), ok
	}
	if v, ok := read("ok.zip", idOf("ok.zip")); !ok || SourceOfQuarantine([]byte(v)) != "Safari" {
		t.Errorf("a file: %q %v", v, ok)
	}
	if v, ok := read("folder", idOf("folder")); !ok || SourceOfQuarantine([]byte(v)) != "Mail" {
		t.Errorf("a folder: %q %v", v, ok)
	}
	if v, ok := read("none.zip", idOf("none.zip")); ok {
		t.Errorf("no attribute: %q", v)
	}
	if v, ok := read("big.zip", idOf("big.zip")); ok {
		t.Errorf("an attribute of more than a kibibyte was read: %d bytes", len(v))
	}
	// A link is not followed, whatever type the caller believes it has.
	for _, typ := range []uint32{unix.S_IFREG, unix.S_IFDIR, unix.S_IFLNK} {
		id := idOf("link.zip")
		id.Type = typ
		if v, ok := read("link.zip", id); ok {
			t.Errorf("a link to a file was followed as type %o: %q", typ, v)
		}
		id = idOf("dirlink")
		id.Type = typ
		if v, ok := read("dirlink", id); ok {
			t.Errorf("a link to a folder was followed as type %o: %q", typ, v)
		}
	}
	// The identity of the link's target does not help: the link is still not followed.
	if v, ok := read("link.zip", idOf("ok.zip")); ok {
		t.Errorf("a link was followed to the file the scan saw: %q", v)
	}
	if v, ok := read("dirlink", idOf("target")); ok {
		t.Errorf("a link was followed to the folder the scan saw: %q", v)
	}
	// What is there is not the entry the scan saw: another file took the name.
	stale := idOf("other.zip")
	if v, ok := read("ok.zip", stale); ok {
		t.Errorf("another entry's attribute was read: %q", v)
	}
	staleDir := idOf("target")
	if v, ok := read("folder", staleDir); ok {
		t.Errorf("another folder's attribute was read: %q", v)
	}
	// A wrong type for a real entry reads nothing either.
	id := idOf("ok.zip")
	id.Type = unix.S_IFDIR
	if v, ok := read("ok.zip", id); ok {
		t.Errorf("a file read as a folder: %q", v)
	}
	// No place for a folder: nothing is read by a path that was not given, not
	// even a relative one that would lead to a folder of the same name.
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(resolved); err != nil {
		t.Fatal(err)
	}
	defer os.Chdir(wd)
	if v, ok := systemQuarantine(dir, "", "folder", idOf("folder")); ok {
		t.Errorf("a folder with no place: %q", v)
	}
	if v, ok := systemQuarantine(dir, "relative/place", "folder", idOf("folder")); ok {
		t.Errorf("a folder with a relative place: %q", v)
	}
	// A name that is not one component is refused.
	if v, ok := read("../ok.zip", idOf("ok.zip")); ok {
		t.Errorf("a path as a name: %q", v)
	}
}

// A plain folder is one item, so what lies anywhere inside it decides its risk: a
// virtual machine, an app library or a synced folder makes it never-auto, and
// Holds says why. A folder with nothing of the kind stays review.
func TestDownloadsFolderHoldingSomethingNeedsItsOwnYes(t *testing.T) {
	home := filesTest(t)
	quarantineOf(t, nil)
	mkfile(t, filepath.Join(home, "Downloads", "vm", "deep", "Win.utm", "disk"), 10)
	mkfile(t, filepath.Join(home, "Downloads", "disk", "box.vdi"), 10)
	mkfile(t, filepath.Join(home, "Downloads", "music", "Old.musiclibrary", "db"), 10)
	mkfile(t, filepath.Join(home, "Downloads", "synced", "inner", "f"), 10)
	mkfile(t, filepath.Join(home, "Downloads", "plain", "sub", "f"), 10)
	override(t, map[string]func(*fsx.Detail){"inner": syncRoot})
	s := scanFiles(t, filesScanner(t))
	dl := downloadItems(home, s)
	for rel, holds := range map[string]string{
		"Downloads/vm": "Win.utm", "Downloads/disk": "box.vdi", "Downloads/music": "Old.musiclibrary", "Downloads/synced": "a synced folder",
	} {
		it := dl[rel]
		if it.Risk != catalogue.RiskNeverAuto || it.Holds != holds || !it.Folder {
			t.Errorf("%s: risk %q holds %q", rel, it.Risk, it.Holds)
		}
	}
	if it := dl["Downloads/plain"]; it.Risk != catalogue.RiskReview || it.Holds != "" {
		t.Errorf("a plain folder: %q %q", it.Risk, it.Holds)
	}
}

// A folder that cannot be checked in full is not cleared.
func TestDownloadsFolderThatCannotBeCheckedNeedsItsOwnYes(t *testing.T) {
	home := filesTest(t)
	quarantineOf(t, nil)
	mkfile(t, filepath.Join(home, "Downloads", "box", "f"), 10)
	prev := maxPackageEntries
	maxPackageEntries = 0
	t.Cleanup(func() { maxPackageEntries = prev })
	s := scanFiles(t, filesScanner(t))
	if it := downloadItems(home, s)["Downloads/box"]; it.Risk != catalogue.RiskNeverAuto || it.Holds == "" {
		t.Errorf("%q %q", it.Risk, it.Holds)
	}
}

// A top-level folder that is a sync root, or whose flags were not returned, is
// never-auto and says it is synced.
func TestDownloadsEntryInASyncRootIsNeverAuto(t *testing.T) {
	home := filesTest(t)
	quarantineOf(t, nil)
	mkfile(t, filepath.Join(home, "Downloads", "cloud", "f"), 10)
	mkfile(t, filepath.Join(home, "Downloads", "noflags", "f"), 10)
	override(t, map[string]func(*fsx.Detail){
		"cloud":   syncRoot,
		"noflags": func(d *fsx.Detail) { d.HaveExt = false },
	})
	s := scanFiles(t, filesScanner(t))
	dl := downloadItems(home, s)
	if it := dl["Downloads/cloud"]; it.Synced != SyncedFileProvider || it.Risk != catalogue.RiskNeverAuto {
		t.Errorf("sync root: %q %q", it.Synced, it.Risk)
	}
	if it := dl["Downloads/noflags"]; it.Synced != SyncedUnknown || it.Risk != catalogue.RiskNeverAuto {
		t.Errorf("flags unknown: %q %q", it.Synced, it.Risk)
	}
}

// The open files are looked up for the Downloads items at scan time.
func TestDownloadsItemsShowWhoHasThemOpen(t *testing.T) {
	home := filesTest(t)
	quarantineOf(t, nil)
	mkfile(t, filepath.Join(home, "Downloads", "held.zip"), 10)
	mkfile(t, filepath.Join(home, "Downloads", "free.zip"), 10)
	sc := filesScanner(t)
	sc.Open = func(_ context.Context, ts []OpenTarget) []OpenState {
		out := make([]OpenState, len(ts))
		for i, tg := range ts {
			if strings.HasSuffix(tg.Paths[0], "/held.zip") {
				out[i].By = "Preview"
			}
		}
		return out
	}
	dl := downloadItems(home, scanFiles(t, sc))
	if dl["Downloads/held.zip"].OpenBy != "Preview" || dl["Downloads/free.zip"].OpenBy != "" || dl["Downloads/free.zip"].OpenUnknown {
		t.Errorf("held %+v free %+v", dl["Downloads/held.zip"].FilesFields, dl["Downloads/free.zip"].FilesFields)
	}
	sc.Open = nil
	if it := downloadItems(home, scanFiles(t, sc))["Downloads/free.zip"]; !it.OpenUnknown {
		t.Errorf("with no lookup nobody can say: %+v", it.FilesFields)
	}
}

// A folder of Downloads that holds a Photos library deeper down is not offered.
func TestDownloadsFolderHoldingAPhotosLibraryIsNotOffered(t *testing.T) {
	home := filesTest(t)
	quarantineOf(t, nil)
	mkfile(t, filepath.Join(home, "Downloads", "stuff", "Pics.photoslibrary", "db"), 10)
	mkfile(t, filepath.Join(home, "Downloads", "fine", "f"), 10)
	s := scanFiles(t, filesScanner(t))
	if got := fileKeys(downloadItems(home, s)); !reflect.DeepEqual(got, []string{"Downloads/fine"}) {
		t.Errorf("items %v", got)
	}
	found := false
	for _, n := range s.Notes() {
		found = found || n.RuleID == RuleDownloads && n.Reason == ReasonProtected && strings.HasSuffix(n.Path, "/Downloads/stuff")
	}
	if !found {
		t.Errorf("notes %+v", s.Notes())
	}
}

// A picked folder typed in another case is the same folder: a file of Downloads
// is one item, and what the walk counts there is not counted again.
func TestDownloadsPickedFolderInAnotherCase(t *testing.T) {
	home := filesTest(t)
	quarantineOf(t, nil)
	big(t, filepath.Join(home, "Downloads", "film.mov"))
	mkfile(t, filepath.Join(home, "Downloads", ".hidden"), 10)
	if _, err := os.Stat(filepath.Join(home, "downloads", "film.mov")); err != nil {
		t.Skip("a case-sensitive file system")
	}
	s := scanFilesWith(t, filesScanner(t), FilesOptions{MinSize: small, Folder: filepath.Join(home, "downloads")})
	n := 0
	for _, it := range s.Items() {
		if strings.EqualFold(it.Path, filepath.Join(home, "Downloads", "film.mov")) {
			n++
		}
	}
	if n != 1 {
		t.Errorf("film.mov is %d items: %v", n, fileKeys(fileItems(home, s)))
	}
	hidden := 0
	for _, nt := range reasonNotes(s, ReasonHidden) {
		hidden += strings.Count(nt.Detail, "1 hidden entry")
	}
	if hidden != 1 {
		t.Errorf("hidden counted %d times: %+v", hidden, reasonNotes(s, ReasonHidden))
	}
}

// A large file is also in large-old; a plain folder never is.
func TestDownloadsAlsoInOnlyForFiles(t *testing.T) {
	home := filesTest(t)
	quarantineOf(t, nil)
	big(t, filepath.Join(home, "Downloads", "film.mov"))
	big(t, filepath.Join(home, "Downloads", "unpacked", "a.bin"))
	big(t, filepath.Join(home, "Downloads", "Thing.bundle", "b.bin"))
	dl := downloadItems(home, scanFiles(t, filesScanner(t)))
	if len(dl["Downloads/film.mov"].AlsoIn) != 1 || len(dl["Downloads/unpacked"].AlsoIn) != 0 {
		t.Errorf("file %v folder %v", dl["Downloads/film.mov"].AlsoIn, dl["Downloads/unpacked"].AlsoIn)
	}
}

// A Downloads folder that holds another module's item is shown as holding it.
func TestDownloadsFolderHoldingAnotherModulesItem(t *testing.T) {
	home := filesTest(t)
	r := &run{cat: builtin(t), sess: newSession([]string{"cleanup", "files"}, nil), plainHome: home, resolvedHome: home}
	r.sess.add(Item{ID: "c1", Module: "cleanup", Path: filepath.Join(home, "Downloads", "stuff", "setup.dmg")})
	w := &filesWalk{r: r}
	cands := []Item{{ID: "f1", Module: FilesModule, Group: GroupDownloads, Path: filepath.Join(home, "Downloads", "stuff"), FilesFields: FilesFields{Package: true, Folder: true}}}
	w.markElsewhere(cands)
	if c := cands[0]; c.Elsewhere != "cleanup" || !c.ElsewhereInside {
		t.Errorf("%+v", c.FilesFields)
	}
}
