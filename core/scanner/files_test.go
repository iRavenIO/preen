//go:build preentest

package scanner

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/fsx"
)

// filesNow is the clock of the scans: well after the creation time of every file
// a test makes, which is the real now, so that only the files a test dates
// itself count as recent.
var filesNow = time.Now().Add(100 * 24 * time.Hour)

// small is the least size the tests ask for: files of a few KB stand in for
// large ones, so no test writes megabytes.
const small = 10000

// bigData is a file that is large for the tests.
const bigData = 20000

func filesTest(t *testing.T) string {
	t.Helper()
	home := fakeHome(t)
	prevFloor, prevList := minSizeFloor, listFilesDir
	minSizeFloor = 1
	t.Cleanup(func() { minSizeFloor, listFilesDir = prevFloor, prevList })
	return home
}

// noOpen says nobody has anything open.
func noOpen(_ context.Context, targets []OpenTarget) []OpenState {
	return make([]OpenState, len(targets))
}

func filesScanner(t *testing.T) *Scanner {
	t.Helper()
	return &Scanner{
		Catalogue: builtin(t),
		Now:       func() time.Time { return filesNow },
		List:      noLists,
		Volumes:   func() []string { return nil },
		Open:      noOpen,
	}
}

func scanFilesWith(t *testing.T, sc *Scanner, opts FilesOptions) *Session {
	t.Helper()
	s, err := sc.ScanWith(context.Background(), []string{"files"}, ScanOptions{Files: opts}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if s.State() != Finished {
		t.Fatalf("state = %v", s.State())
	}
	return s
}

func scanFiles(t *testing.T, sc *Scanner) *Session {
	return scanFilesWith(t, sc, FilesOptions{MinSize: small})
}

// old sets the modification time of a path well before the recent window.
func old(t *testing.T, path string) {
	t.Helper()
	when := filesNow.Add(-400 * 24 * time.Hour)
	if err := os.Chtimes(path, when, when); err != nil {
		t.Fatal(err)
	}
}

func big(t *testing.T, path string) {
	t.Helper()
	mkfile(t, path, bigData)
	old(t, path)
}

// fileItems maps the items of the session by their path below home.
func fileItems(home string, s *Session) map[string]Item {
	out := map[string]Item{}
	for _, it := range s.Items() {
		r, err := filepath.Rel(home, it.Path)
		if err != nil {
			r = it.Path
		}
		out[r] = it
	}
	return out
}

func fileKeys(m map[string]Item) []string {
	out := []string{}
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func noteOf(s *Session, reason string) (RuleNote, bool) {
	for _, n := range s.Notes() {
		if n.Reason == reason {
			return n, true
		}
	}
	return RuleNote{}, false
}

func reasonNotes(s *Session, reason string) []RuleNote {
	var out []RuleNote
	for _, n := range s.Notes() {
		if n.Reason == reason {
			out = append(out, n)
		}
	}
	return out
}

// override makes the listing of the walk say something the file system of a test
// cannot: a cloud-only file, a sync root, another device. It changes only the
// entries it names.
func override(t *testing.T, by map[string]func(*fsx.Detail)) {
	t.Helper()
	prev := listFilesDir
	listFilesDir = func(d *fsx.Dir) ([]fsx.Detail, error) {
		list, err := prev(d)
		for i := range list {
			if f, ok := by[list[i].Name]; ok {
				f(&list[i])
			}
		}
		return list, err
	}
}

func dataless(d *fsx.Detail) { d.Flags |= unix.SF_DATALESS; d.HaveFlags = true }
func syncRoot(d *fsx.Detail) { d.ExtFlags |= 0x4; d.HaveExt = true }

// Large files are offered, small ones are not; every item has the module's
// fixed shape: review risk, the Trash, nothing preselected.
func TestFilesScanOffersLargeFilesOnly(t *testing.T) {
	home := filesTest(t)
	big(t, filepath.Join(home, "Movies", "film.mov"))
	big(t, filepath.Join(home, "projects", "deep", "er", "data.bin"))
	mkfile(t, filepath.Join(home, "Movies", "tiny.mov"), 100)
	s := scanFiles(t, filesScanner(t))
	items := fileItems(home, s)
	if got, want := fileKeys(items), []string{"Movies/film.mov", "projects/deep/er/data.bin"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("items %v, want %v", got, want)
	}
	for _, it := range items {
		if it.Module != "files" || it.Group != "large-old" || it.RuleID != "files.large-old" {
			t.Errorf("%s: module %q group %q rule %q", it.Path, it.Module, it.Group, it.RuleID)
		}
		if it.Risk != catalogue.RiskReview || it.Remove != catalogue.RemoveTrash || it.Preselected {
			t.Errorf("%s: risk %q remove %q preselected %v", it.Path, it.Risk, it.Remove, it.Preselected)
		}
		if it.Partial || it.Blocked != "" || it.Elsewhere != "" || it.Synced != "" || it.Package {
			t.Errorf("%s: %+v", it.Path, it)
		}
		if it.SizeOnDisk < bigData || it.NominalSize != bigData {
			t.Errorf("%s: size on disk %d, nominal %d", it.Path, it.SizeOnDisk, it.NominalSize)
		}
		if it.Identity.Ino == 0 || it.Identity.Type != unix.S_IFREG || it.Identity.Birth.IsZero() {
			t.Errorf("%s: identity %+v", it.Path, it.Identity)
		}
		if it.LastUsedSource != LastOpenedModified || it.LastUsed.Before(filesNow.Add(-401*24*time.Hour)) {
			t.Errorf("%s: last used %v from %q", it.Path, it.LastUsed, it.LastUsedSource)
		}
		if it.Recent || it.RecentDays != 7 {
			t.Errorf("%s: recent %v days %d", it.Path, it.Recent, it.RecentDays)
		}
	}
	if items["Movies/film.mov"].Kind != "video" || items["projects/deep/er/data.bin"].Kind != "other" {
		t.Errorf("kinds %q and %q", items["Movies/film.mov"].Kind, items["projects/deep/er/data.bin"].Kind)
	}
	g := s.Groups()
	if len(g) != 2 || g[0].ID != "large-old" || g[0].Items != 2 || g[0].Selected != 0 || g[0].State != GroupOK || g[1].ID != "downloads" || g[1].Items != 0 {
		t.Errorf("groups %+v", g)
	}
	if g[0].Rules[0] != "files.large-old" {
		t.Errorf("rules %v", g[0].Rules)
	}
}

// The default size is 50 MB. Files of a few KB are not large by default.
func TestFilesScanDefaultsAndRanges(t *testing.T) {
	home := filesTest(t)
	big(t, filepath.Join(home, "a.bin"))
	s := scanFilesWith(t, filesScanner(t), FilesOptions{})
	if len(s.Items()) != 0 {
		t.Fatalf("a 20 KB file is large by default: %v", s.Items())
	}
	minSizeFloor = MinMinSize
	for _, o := range []FilesOptions{
		{MinSize: MinMinSize - 1},
		{MinSize: MaxMinSize + 1},
		{MinSize: -5},
		{RecentDays: 91},
		{RecentDays: -1},
	} {
		sess, err := filesScanner(t).ScanWith(context.Background(), []string{"files"}, ScanOptions{Files: o}, nil, nil)
		if !errors.Is(err, ErrFilesOption) || sess != nil {
			t.Errorf("%+v: session %v, error %v", o, sess, err)
		}
	}
	// The edges are fine, and options of a module that is not scanned are not
	// looked at.
	for _, o := range []FilesOptions{{MinSize: MinMinSize}, {MinSize: MaxMinSize}, {RecentDays: 1}, {RecentDays: 90}} {
		if _, err := filesScanner(t).ScanWith(context.Background(), []string{"files"}, ScanOptions{Files: o}, nil, nil); err != nil {
			t.Errorf("%+v: %v", o, err)
		}
	}
	if _, err := filesScanner(t).ScanWith(context.Background(), []string{"cleanup"}, ScanOptions{Files: FilesOptions{MinSize: 1}}, nil, nil); err != nil {
		t.Errorf("options of a module that is not scanned: %v", err)
	}
}

// Every place the walk does not enter is skipped, and the ones that
// should say so do.
func TestFilesScanSkipsPlacesAndSaysSo(t *testing.T) {
	home := filesTest(t)
	big(t, filepath.Join(home, "ok", "keep.bin"))
	big(t, filepath.Join(home, "Library", "x", "lib.bin"))
	big(t, filepath.Join(home, "Applications", "tool.bin"))
	big(t, filepath.Join(home, "ok", "Applications", "deeper.bin")) // only the home's top is skipped
	big(t, filepath.Join(home, ".hidden", "h.bin"))
	big(t, filepath.Join(home, "ok", ".git", "objects", "pack.bin"))
	big(t, filepath.Join(home, "ok", ".dotfile.bin"))
	big(t, filepath.Join(home, "real", "target.bin"))
	symlink(t, filepath.Join(home, "real"), filepath.Join(home, "linkdir"))
	symlink(t, filepath.Join(home, "real", "target.bin"), filepath.Join(home, "linkfile.bin"))
	s := scanFiles(t, filesScanner(t))
	got := fileKeys(fileItems(home, s))
	want := []string{"ok/Applications/deeper.bin", "ok/keep.bin", "real/target.bin"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("items %v, want %v", got, want)
	}
	n, ok := noteOf(s, ReasonHidden)
	if !ok || n.RuleID != RuleLargeOld || n.Path != home || !strings.Contains(n.Detail, "3 hidden entries") {
		t.Errorf("hidden note: %+v (all notes %+v)", n, s.Notes())
	}
	// Library and Applications at the top of the home are not mentioned.
	for _, n := range s.Notes() {
		if strings.Contains(n.Path, "Library") || strings.HasSuffix(n.Path, "/Applications") {
			t.Errorf("a note for a place that other modules own: %+v", n)
		}
	}
}

// A package is one item and is never entered; an app library and a virtual
// machine are one item each, never-auto; a Photos library is a note.
func TestFilesScanPackagesAreOneItem(t *testing.T) {
	home := filesTest(t)
	for i := 0; i < 3; i++ {
		big(t, filepath.Join(home, "Stuff", "Thing.app", "Contents", "Res", "f"+string(rune('a'+i))+".bin"))
	}
	big(t, filepath.Join(home, "Stuff", "Song.musiclibrary", "data.bin"))
	big(t, filepath.Join(home, "Stuff", "Win.utm", "disk.bin"))
	big(t, filepath.Join(home, "Stuff", "doc.pages", "d.bin"))
	big(t, filepath.Join(home, "Pictures", "Photos Library.photoslibrary", "originals", "p.bin"))
	big(t, filepath.Join(home, "Stuff", "disk.vmdk"))
	s := scanFiles(t, filesScanner(t))
	items := fileItems(home, s)
	want := []string{"Stuff/Song.musiclibrary", "Stuff/Thing.app", "Stuff/Win.utm", "Stuff/disk.vmdk", "Stuff/doc.pages"}
	if got := fileKeys(items); !reflect.DeepEqual(got, want) {
		t.Fatalf("items %v, want %v", got, want)
	}
	app := items["Stuff/Thing.app"]
	if !app.Package || app.Kind != "app" || app.Risk != catalogue.RiskReview || app.NominalSize != 3*bigData || app.SizeOnDisk < 3*bigData {
		t.Errorf("app: %+v", app)
	}
	if app.LastUsedSource != LastOpenedModified || app.LastUsed.Before(filesNow.Add(-401*24*time.Hour)) {
		t.Errorf("a package is last opened when something inside last changed: %v from %q", app.LastUsed, app.LastUsedSource)
	}
	if !app.FreesKnown || app.Frees < 3*bigData {
		t.Errorf("a package frees the sum of its files: %d, %v", app.Frees, app.FreesKnown)
	}
	for rel, kind := range map[string]string{"Stuff/Song.musiclibrary": "library", "Stuff/Win.utm": "vm", "Stuff/disk.vmdk": "vm"} {
		it := items[rel]
		if it.Kind != kind || it.Risk != catalogue.RiskNeverAuto {
			t.Errorf("%s: kind %q risk %q", rel, it.Kind, it.Risk)
		}
	}
	if items["Stuff/disk.vmdk"].Package {
		t.Error("a disk image file is not a package")
	}
	if p := items["Stuff/doc.pages"]; !p.Package || p.Kind != "document" || p.Risk != catalogue.RiskReview {
		t.Errorf("pages: %+v", p)
	}
	n, ok := noteOf(s, ReasonPhotosLibrary)
	if !ok || !strings.HasSuffix(n.Path, "Photos Library.photoslibrary") || !strings.Contains(n.Detail, "Photos") {
		t.Errorf("photos note: %+v", n)
	}
}

// Build folders that Developer offers are never entered and are counted in one
// note; one without its marker is just a folder.
func TestFilesScanBuildFoldersAreSkippedWithANote(t *testing.T) {
	home := filesTest(t)
	big(t, filepath.Join(home, "app", "node_modules", "dep", "native.node"))
	mkfile(t, filepath.Join(home, "app", "package.json"), 5)
	big(t, filepath.Join(home, "lib", "target", "debug", "x.bin"))
	mkfile(t, filepath.Join(home, "lib", "Cargo.toml"), 5)
	big(t, filepath.Join(home, "plain", "target", "out.bin"))     // no marker beside: a plain folder
	big(t, filepath.Join(home, "stray", "node_modules", "y.bin")) // node_modules is never entered
	s := scanFiles(t, filesScanner(t))
	if got, want := fileKeys(fileItems(home, s)), []string{"plain/target/out.bin"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("items %v, want %v", got, want)
	}
	n, ok := noteOf(s, ReasonBuildFolders)
	if !ok || !strings.Contains(n.Detail, "3 build folders") || !strings.Contains(n.Detail, "left out here; Developer lists the ones in your project folders") {
		t.Errorf("build note: %+v", n)
	}
}

func TestFilesScanOtherDeviceFolderIsSkippedWithANote(t *testing.T) {
	home := filesTest(t)
	big(t, filepath.Join(home, "mounted", "inside.bin"))
	big(t, filepath.Join(home, "local", "here.bin"))
	override(t, map[string]func(*fsx.Detail){"mounted": func(d *fsx.Detail) { d.Dev += 7 }})
	s := scanFiles(t, filesScanner(t))
	if got, want := fileKeys(fileItems(home, s)), []string{"local/here.bin"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("items %v, want %v", got, want)
	}
	n, ok := noteOf(s, ReasonOtherDevice)
	if !ok || n.Path != filepath.Join(home, "mounted") {
		t.Errorf("other device note: %+v", n)
	}
}

func TestFilesScanNamesOtherVolumes(t *testing.T) {
	home := filesTest(t)
	big(t, filepath.Join(home, "a.bin"))
	sc := filesScanner(t)
	sc.Volumes = func() []string { return []string{"/Volumes/Backup", "/Volumes/Photos"} }
	s := scanFiles(t, sc)
	notes := reasonNotes(s, ReasonOtherVolume)
	if len(notes) != 2 || notes[0].Path != "/Volumes/Backup" || notes[1].Path != "/Volumes/Photos" {
		t.Errorf("volume notes %+v", notes)
	}
}

// A cloud-only file is never an item and never read; the scan counts it in one
// note. A cloud-only folder is not listed.
func TestFilesScanCloudOnlyFilesAreOnlyANote(t *testing.T) {
	home := filesTest(t)
	big(t, filepath.Join(home, "Docs", "cloud1.mov"))
	big(t, filepath.Join(home, "Docs", "cloud2.mov"))
	big(t, filepath.Join(home, "Docs", "local.mov"))
	big(t, filepath.Join(home, "gone", "inside.bin"))
	override(t, map[string]func(*fsx.Detail){
		"cloud1.mov": dataless, "cloud2.mov": dataless, "gone": dataless,
	})
	s := scanFiles(t, filesScanner(t))
	if got, want := fileKeys(fileItems(home, s)), []string{"Docs/local.mov"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("items %v, want %v", got, want)
	}
	n, ok := noteOf(s, ReasonCloudFiles)
	if !ok || n.Bytes != 2*bigData || !strings.Contains(n.Detail, "2 files are kept in the cloud only") || !strings.Contains(n.Detail, "no space") {
		t.Errorf("cloud note: %+v", n)
	}
	f, ok := noteOf(s, ReasonCloudFolder)
	if !ok || f.Path != filepath.Join(home, "gone") {
		t.Errorf("cloud folder note: %+v", f)
	}
}

// Files below a sync root are never-auto and say where they sync. Picking a folder
// inside a sync root finds the root above it.
func TestFilesScanSyncedFilesAreNeverAuto(t *testing.T) {
	home := filesTest(t)
	big(t, filepath.Join(home, "Documents", "contract.bin"))
	big(t, filepath.Join(home, "Documents", "sub", "deeper.bin"))
	big(t, filepath.Join(home, "Elsewhere", "plain.bin"))
	big(t, filepath.Join(home, "Odd", "Sync", "x.bin"))
	big(t, filepath.Join(home, "Odd", "Free", "y.bin"))
	override(t, map[string]func(*fsx.Detail){"Documents": syncRoot, "Sync": syncRoot})
	s := scanFiles(t, filesScanner(t))
	items := fileItems(home, s)
	for rel, synced := range map[string]string{
		"Documents/contract.bin":   SyncedICloud,
		"Documents/sub/deeper.bin": SyncedICloud,
		"Elsewhere/plain.bin":      "",
		"Odd/Sync/x.bin":           SyncedFileProvider,
		"Odd/Free/y.bin":           "",
	} {
		it := items[rel]
		wantRisk := catalogue.RiskReview
		if synced != "" {
			wantRisk = catalogue.RiskNeverAuto
		}
		if it.Synced != synced || it.Risk != wantRisk {
			t.Errorf("%s: synced %q risk %q, want %q and %q", rel, it.Synced, it.Risk, synced, wantRisk)
		}
	}
	// A folder picked inside the root.
	s = scanFilesWith(t, filesScanner(t), FilesOptions{MinSize: small, Folder: filepath.Join(home, "Documents", "sub")})
	items = fileItems(home, s)
	if it := items["Documents/sub/deeper.bin"]; it.Synced != SyncedICloud || it.Risk != catalogue.RiskNeverAuto || len(items) != 1 {
		t.Errorf("picked inside a sync root: %v", items)
	}
}

// The folder and depth caps stop the branch, say so in a note, and
// keep what was found.
func TestFilesScanFolderAndDepthCaps(t *testing.T) {
	home := filesTest(t)
	big(t, filepath.Join(home, "a", "one.bin"))
	big(t, filepath.Join(home, "b", "two.bin"))
	big(t, filepath.Join(home, "c", "d", "e", "f", "deep.bin"))
	prevF, prevD := maxFilesFolders, maxFilesDepth
	defer func() { maxFilesFolders, maxFilesDepth = prevF, prevD }()

	maxFilesFolders = 2 // the home and one more
	s := scanFiles(t, filesScanner(t))
	if n, ok := noteOf(s, ReasonWalkCap); !ok || !strings.Contains(n.Detail, "2 folders") {
		t.Errorf("walk cap note: %+v", s.Notes())
	}
	if len(s.Items()) == 0 {
		t.Error("a capped scan lists nothing")
	}

	maxFilesFolders = 1000
	maxFilesDepth = 3
	s = scanFiles(t, filesScanner(t))
	if got, want := fileKeys(fileItems(home, s)), []string{"a/one.bin", "b/two.bin"}; !reflect.DeepEqual(got, want) {
		t.Errorf("items %v, want %v", got, want)
	}
	if _, ok := noteOf(s, ReasonDepthLimit); !ok {
		t.Errorf("no depth note: %+v", s.Notes())
	}
}

func TestFilesScanCancelGivesACancelledSessionWithoutItems(t *testing.T) {
	home := filesTest(t)
	big(t, filepath.Join(home, "a.bin"))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var got []Item
	s, err := filesScanner(t).ScanWith(ctx, []string{"files"}, ScanOptions{Files: FilesOptions{MinSize: small}}, func(it Item) { got = append(got, it) }, nil)
	if s == nil || s.State() != Cancelled || !errors.Is(err, context.Canceled) || len(got) != 0 {
		t.Errorf("state %v, error %v, items %d", s.State(), err, len(got))
	}
}

// Frees comes from the bulk attributes: hard links, clones and unknown figures.
func TestFilesScanFreesIsHonest(t *testing.T) {
	home := filesTest(t)
	big(t, filepath.Join(home, "solo.bin"))
	big(t, filepath.Join(home, "linked", "one.bin"))
	if err := os.Link(filepath.Join(home, "linked", "one.bin"), filepath.Join(home, "linked", "two.bin")); err != nil {
		t.Fatal(err)
	}
	big(t, filepath.Join(home, "orig.bin"))
	cloned := unix.Clonefile(filepath.Join(home, "orig.bin"), filepath.Join(home, "clone.bin"), 0) == nil
	big(t, filepath.Join(home, "unknown.bin"))
	override(t, map[string]func(*fsx.Detail){"unknown.bin": func(d *fsx.Detail) { d.HaveExt, d.HavePrivate = false, false }})
	items := fileItems(home, scanFiles(t, filesScanner(t)))

	if it := items["solo.bin"]; !it.FreesKnown || it.Frees != it.SizeOnDisk || it.HardLinks != 0 || it.SharesBlocks != SharesNone {
		t.Errorf("solo: %+v", it.FilesFields)
	}
	one, two := items["linked/one.bin"], items["linked/two.bin"]
	if one.Identity.Ino != two.Identity.Ino || one.HardLinks != 1 || !one.FreesKnown || one.Frees != 0 ||
		!one.FreesSoloKnown || one.FreesSolo != one.SizeOnDisk || one.ID == two.ID {
		t.Errorf("two names of one file: %+v / %+v", one.FilesFields, two.FilesFields)
	}
	if u := items["unknown.bin"]; u.FreesKnown {
		t.Errorf("a file with no extended attributes has a figure: %+v", u.FilesFields)
	}
	if !cloned {
		t.Log("no clones on this volume")
		return
	}
	o, c := items["orig.bin"], items["clone.bin"]
	if o.SharesBlocks != SharesAll || c.SharesBlocks != SharesAll || o.CloneID == 0 || o.CloneID != c.CloneID ||
		o.Frees != 0 || c.Frees != 0 || !o.FreesKnown || !c.FreesKnown {
		t.Errorf("clone: %+v / %+v", o.FilesFields, c.FilesFields)
	}
	if o.CloneRefs != 0 {
		t.Errorf("the clone count is not read yet, so it must be 0, not %d", o.CloneRefs)
	}
}

// A package's figure is the sum of its files, and unknown when one file is.
func TestFilesScanPackageFreesSumsItsFiles(t *testing.T) {
	home := filesTest(t)
	big(t, filepath.Join(home, "A.app", "one.bin"))
	big(t, filepath.Join(home, "A.app", "sub", "two.bin"))
	big(t, filepath.Join(home, "B.app", "one.bin"))
	big(t, filepath.Join(home, "B.app", "odd.bin"))
	big(t, filepath.Join(home, "C.app", "one.bin"))
	big(t, filepath.Join(home, "C.app", "cloud.bin"))
	override(t, map[string]func(*fsx.Detail){
		"odd.bin":   func(d *fsx.Detail) { d.HaveExt, d.HavePrivate = false, false },
		"cloud.bin": dataless,
	})
	items := fileItems(home, scanFilesWith(t, filesScanner(t), FilesOptions{MinSize: 1}))
	a := items["A.app"]
	if !a.FreesKnown || a.Frees < 2*bigData || a.Frees > a.SizeOnDisk {
		t.Errorf("A: %d known %v on disk %d", a.Frees, a.FreesKnown, a.SizeOnDisk)
	}
	if b := items["B.app"]; b.FreesKnown || b.Frees != 0 {
		t.Errorf("B has a file with an unknown figure: %+v", b.FilesFields)
	}
	// A cloud-only file inside a package frees nothing, and that is known.
	if c := items["C.app"]; !c.FreesKnown || c.Frees < bigData || c.Frees >= 2*bigData+4096*2 {
		t.Errorf("C: frees %d known %v", c.Frees, c.FreesKnown)
	}
}

// The recent rule reads the newest of the modification time, the creation
// time and the date added; the window comes from the options. (A creation time
// later than the modification time is not kept by the system when the
// modification time is set back, so the test reads the date added.)
func TestFilesScanMarksRecentFiles(t *testing.T) {
	home := filesTest(t)
	big(t, filepath.Join(home, "old.bin")) // modified 400 days before the clock, added 100 days before it
	big(t, filepath.Join(home, "new.bin"))
	when := filesNow.Add(-3 * 24 * time.Hour)
	if err := os.Chtimes(filepath.Join(home, "new.bin"), when, when); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		days     int
		old, new bool
	}{
		{7, false, true},
		{2, false, false},
		{30, false, true},
		{90, false, true},
		{1, false, false},
	} {
		items := fileItems(home, scanFilesWith(t, filesScanner(t), FilesOptions{MinSize: small, RecentDays: c.days}))
		if o, n := items["old.bin"], items["new.bin"]; o.Recent != c.old || n.Recent != c.new || o.RecentDays != c.days {
			t.Errorf("window %d: old %v, new %v", c.days, o.Recent, n.Recent)
		}
	}
	// The date added counts, as the modification time does: the file was modified
	// long ago but added 60 days before this clock.
	sc := filesScanner(t)
	sc.Now = func() time.Time { return time.Now().Add(60 * 24 * time.Hour) }
	items := fileItems(home, scanFilesWith(t, sc, FilesOptions{MinSize: small, RecentDays: 90}))
	if !items["old.bin"].Recent {
		t.Error("a file added 60 days before the clock is recent in a 90-day window, whatever its modification time says")
	}
	items = fileItems(home, scanFilesWith(t, sc, FilesOptions{MinSize: small, RecentDays: 30}))
	if items["old.bin"].Recent {
		t.Error("a file added 60 days before the clock is not recent in a 30-day window")
	}
}

func TestRecentWithinEdges(t *testing.T) {
	now := filesNow
	day := 24 * time.Hour
	for _, c := range []struct {
		name string
		t    time.Time
		days int
		want bool
	}{
		{"just under the window", now.Add(-7*day + time.Second), 7, true},
		{"exactly the window", now.Add(-7 * day), 7, false},
		{"just over", now.Add(-7*day - time.Second), 7, false},
		{"one day window", now.Add(-day + time.Minute), 1, true},
		{"ninety days", now.Add(-90*day + time.Minute), 90, true},
		{"over ninety is held at ninety", now.Add(-91 * day), 500, false},
		{"zero days means the default", now.Add(-6 * day), 0, true},
		{"unknown date", time.Time{}, 7, true},
		{"the future", now.Add(time.Hour), 7, true},
	} {
		if got := RecentWithin(c.t, now, c.days); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

// The date of last use is Spotlight's when it has one, else the modification
// time, and the item says which.
func TestFilesScanLastOpenedSource(t *testing.T) {
	home := filesTest(t)
	big(t, filepath.Join(home, "known.bin"))
	big(t, filepath.Join(home, "unknown.bin"))
	big(t, filepath.Join(home, "P.app", "f.bin"))
	spot := time.Date(2026, 5, 5, 0, 0, 0, 0, time.UTC)
	lastUsedLookup = func(p string) (time.Time, bool) {
		if strings.HasSuffix(p, "known.bin") && !strings.HasSuffix(p, "unknown.bin") || strings.HasSuffix(p, "P.app") {
			return spot, true
		}
		return time.Time{}, false
	}
	items := fileItems(home, scanFiles(t, filesScanner(t)))
	if k := items["known.bin"]; k.LastUsedSource != LastOpenedSpotlight || !k.LastUsed.Equal(spot) {
		t.Errorf("known: %v from %q", k.LastUsed, k.LastUsedSource)
	}
	if u := items["unknown.bin"]; u.LastUsedSource != LastOpenedModified {
		t.Errorf("unknown: %v from %q", u.LastUsed, u.LastUsedSource)
	}
	if p := items["P.app"]; p.LastUsedSource != LastOpenedModified || p.LastUsed.Equal(spot) {
		t.Errorf("a package ignores Spotlight: %v from %q", p.LastUsed, p.LastUsedSource)
	}
}

// The open files are looked up once for all items, through the seam, and the
// answer is on the item.
func TestFilesScanAsksWhoHasEachItemOpen(t *testing.T) {
	home := filesTest(t)
	big(t, filepath.Join(home, "held.bin"))
	big(t, filepath.Join(home, "free.bin"))
	big(t, filepath.Join(home, "unsure.bin"))
	big(t, filepath.Join(home, "Pkg.app", "x.bin"))
	calls := 0
	var asked []OpenTarget
	sc := filesScanner(t)
	sc.Open = func(_ context.Context, targets []OpenTarget) []OpenState {
		calls++
		asked = append(asked, targets...)
		out := make([]OpenState, len(targets))
		for i, tg := range targets {
			switch {
			case strings.HasSuffix(tg.Paths[0], "/held.bin"):
				out[i].By = "Preview"
			case strings.HasSuffix(tg.Paths[0], "/unsure.bin"):
				out[i].Unknown = true
			}
		}
		return out
	}
	items := fileItems(home, scanFiles(t, sc))
	if calls != 1 || len(asked) != 4 {
		t.Fatalf("lookups %d, targets %d", calls, len(asked))
	}
	if items["held.bin"].OpenBy != "Preview" || items["held.bin"].OpenUnknown {
		t.Errorf("held: %+v", items["held.bin"].FilesFields)
	}
	if free := items["free.bin"]; free.OpenBy != "" || free.OpenUnknown {
		t.Errorf("free: %+v", free.FilesFields)
	}
	if u := items["unsure.bin"]; u.OpenBy != "" || !u.OpenUnknown {
		t.Errorf("unsure: %+v", u.FilesFields)
	}
	for _, tg := range asked {
		it := items[strings.TrimPrefix(tg.Paths[0], home+"/")]
		if tg.Dev != it.Identity.Dev || tg.Ino != it.Identity.Ino || tg.Tree != it.Package {
			t.Errorf("target %+v for %s", tg, it.Path)
		}
	}

	// With no lookup nobody can say, and every item shows that.
	sc.Open = nil
	for rel, it := range fileItems(home, scanFiles(t, sc)) {
		if !it.OpenUnknown || it.OpenBy != "" {
			t.Errorf("%s: %+v", rel, it.FilesFields)
		}
	}
}

// In one session with Cleanup, a path that Cleanup offers is shown as
// Cleanup's; in a session of Files alone it is Files' own.
func TestFilesScanSharedSessionKeepsCleanupsItems(t *testing.T) {
	home := filesTest(t)
	big(t, filepath.Join(home, "Downloads", "setup.dmg"))
	big(t, filepath.Join(home, "Downloads", "movie.mov"))
	sc := filesScanner(t)
	sc.Roots = func(string) ([]string, error) { return nil, nil }
	s, err := sc.ScanWith(context.Background(), []string{"cleanup", "files"}, ScanOptions{Files: FilesOptions{MinSize: small}}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	items := map[string]Item{}
	for _, it := range s.Items() {
		items[it.Module+":"+strings.TrimPrefix(it.Path, home+"/")] = it
	}
	if c := items["cleanup:Downloads/setup.dmg"]; c.ID == "" || c.Elsewhere != "" {
		t.Fatalf("cleanup does not offer the installer: %v", fileKeys(fileItems(home, s)))
	}
	f := items["files:Downloads/setup.dmg"]
	if f.ID == "" || f.Elsewhere != "cleanup" {
		t.Errorf("files item: %+v", f)
	}
	if m := items["files:Downloads/movie.mov"]; m.ID == "" || m.Elsewhere != "" || m.Group != "downloads" || len(m.AlsoIn) != 1 || m.AlsoIn[0] != "large-old" {
		t.Errorf("a file nobody else offers: %+v", m)
	}
	for _, g := range s.Groups() {
		// Downloads entries belong to the downloads group first: the movie is its
		// one item, and the installer, Cleanup's here, is counted there.
		if g.ID == "large-old" && g.Items != 0 || g.ID == "downloads" && g.Items != 1 {
			t.Errorf("the group counts a path twice: %+v", g)
		}
		if g.ID == "installers" && g.Items != 1 {
			t.Errorf("installers: %+v", g)
		}
	}
	// Files alone offers the installer as its own.
	alone := fileItems(home, scanFiles(t, filesScanner(t)))
	if it := alone["Downloads/setup.dmg"]; it.ID == "" || it.Elsewhere != "" {
		t.Errorf("files alone: %+v", it)
	}
}

// A virtual machine bundle that the Virtual Machines module offers stays that
// module's in one session.
func TestFilesScanSharedSessionKeepsVirtualMachines(t *testing.T) {
	home := filesTest(t)
	big(t, filepath.Join(home, "Parallels", "Win.pvm", "disk.hdd"))
	big(t, filepath.Join(home, "Parallels", "other.bin"))
	sc := filesScanner(t)
	sc.Roots = func(string) ([]string, error) { return nil, nil }
	s, err := sc.ScanWith(context.Background(), []string{"virtual-machines", "files"}, ScanOptions{Files: FilesOptions{MinSize: small}}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	var vm, f Item
	for _, it := range s.Items() {
		switch {
		case it.Module == "virtual-machines" && strings.HasSuffix(it.Path, "Win.pvm"):
			vm = it
		case it.Module == "files" && strings.HasSuffix(it.Path, "Win.pvm"):
			f = it
		case it.Module == "files" && strings.HasSuffix(it.Path, "other.bin"):
			if it.Elsewhere != "" {
				t.Errorf("a file the VM module does not offer: %+v", it.FilesFields)
			}
		}
	}
	if vm.ID == "" || f.ID == "" || f.Elsewhere != "virtual-machines" || f.Kind != "vm" || f.Risk != catalogue.RiskNeverAuto {
		t.Errorf("vm %q, files item %+v", vm.ID, f.FilesFields)
	}
}

// The scan refuses to run when the process policies are not in force, and says so;
// the other modules of the session still run.
func TestFilesScanRefusesWithoutTheProcessPolicies(t *testing.T) {
	home := filesTest(t)
	big(t, filepath.Join(home, "a.bin"))
	big(t, filepath.Join(home, "Downloads", "x.dmg"))
	sc := filesScanner(t)
	sc.Policy = func() error { return errors.New("policy refused") }
	sc.Roots = func(string) ([]string, error) { return nil, nil }
	s, err := sc.ScanWith(context.Background(), []string{"cleanup", "files"}, ScanOptions{Files: FilesOptions{MinSize: small}}, nil, nil)
	if err != nil || s.State() != Finished {
		t.Fatalf("state %v, error %v", s.State(), err)
	}
	for _, it := range s.Items() {
		if it.Module == "files" {
			t.Errorf("the Files scan ran: %s", it.Path)
		}
	}
	n, ok := noteOf(s, ReasonProcessPolicy)
	if !ok || n.RuleID != RuleLargeOld || !strings.Contains(n.Detail, "policy refused") || !strings.Contains(n.Detail, "did not run") {
		t.Errorf("note: %+v", n)
	}
	cleanup := false
	for _, it := range s.Items() {
		cleanup = cleanup || it.Module == "cleanup"
	}
	if !cleanup {
		t.Error("Cleanup did not run in the same session")
	}
	// With the policies in force the same scan runs.
	sc.Policy = func() error { return nil }
	if len(fileItems(home, scanFiles(t, sc))) != 2 {
		t.Error("the scan did not run with the policies in force")
	}
}

// The folder picked is the only one walked, and the scan looks at it again.
func TestFilesScanPickedFolder(t *testing.T) {
	home := filesTest(t)
	big(t, filepath.Join(home, "Movies", "a.mov"))
	big(t, filepath.Join(home, "Music", "b.mp3"))
	pick := func(folder string) *Session {
		return scanFilesWith(t, filesScanner(t), FilesOptions{MinSize: small, Folder: folder})
	}
	if got, want := fileKeys(fileItems(home, pick(filepath.Join(home, "Movies")))), []string{"Movies/a.mov"}; !reflect.DeepEqual(got, want) {
		t.Errorf("Movies: %v", got)
	}
	if got := fileKeys(fileItems(home, pick(home))); len(got) != 2 {
		t.Errorf("home: %v", got)
	}
	for _, folder := range []string{
		"/", "/tmp", filepath.Join(home, "Library"), filepath.Join(home, ".config"),
		filepath.Join(home, "Movies") + "/", home + "/Movies/../Music", "Movies",
		filepath.Join(home, "X.app"), filepath.Join(home, "Movies", "Lib.photoslibrary", "inner"),
		filepath.Join(home, "Applications"), filepath.Join(home, "a", "node_modules"),
	} {
		s := pick(folder)
		n, ok := noteOf(s, ReasonSkippedFolder)
		if !ok || len(s.Items()) != 0 || n.Path != folder {
			t.Errorf("folder %q: note %+v, %d items", folder, n, len(s.Items()))
		}
	}
	// A folder that is not there is a note, not a failure.
	s := pick(filepath.Join(home, "Nowhere"))
	if _, ok := noteOf(s, ReasonNotFound); !ok || len(s.Items()) != 0 {
		t.Errorf("a missing folder: %+v", s.Notes())
	}
}

// Nothing in the Files module is ever deleted, preselected or safe, whatever the
// scan found.
func TestFilesScanItemsAreNeverSafeOrDeleted(t *testing.T) {
	home := filesTest(t)
	big(t, filepath.Join(home, "a.bin"))
	big(t, filepath.Join(home, "Documents", "b.bin"))
	big(t, filepath.Join(home, "Z.utm", "d"))
	big(t, filepath.Join(home, "P.app", "d"))
	override(t, map[string]func(*fsx.Detail){"Documents": syncRoot})
	s := scanFiles(t, filesScanner(t))
	if len(s.Items()) != 4 {
		t.Fatalf("items %d", len(s.Items()))
	}
	for _, it := range s.Items() {
		if it.Risk == catalogue.RiskSafe || it.Remove != catalogue.RemoveTrash || it.Preselected {
			t.Errorf("%s: risk %q remove %q preselected %v", it.Path, it.Risk, it.Remove, it.Preselected)
		}
	}
}

// ScanSteps accepts the module too, with the default options.
func TestFilesModuleRunsAsAStep(t *testing.T) {
	home := filesTest(t)
	big(t, filepath.Join(home, "a.bin"))
	sc := filesScanner(t)
	minSizeFloor = 1
	s, err := sc.ScanSteps(context.Background(), []Step{{Module: "files"}}, nil, StepHooks{})
	if err != nil || s.State() != Finished {
		t.Fatalf("state %v, error %v", s.State(), err)
	}
	recs := s.Steps()
	if len(recs) != 1 || recs[0].State != StepDone {
		t.Errorf("steps %+v", recs)
	}
}
