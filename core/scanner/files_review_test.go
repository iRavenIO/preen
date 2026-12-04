//go:build preentest

package scanner

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"gitlab.com/koushamad/preen/core/catalogue"
	"gitlab.com/koushamad/preen/core/fsx"
	"gitlab.com/koushamad/preen/core/pkgdir"
)

// Tests of the review of steps 4 to 7 (docs/research/review-files-4to7.md).

func setFinderPackageBit(t *testing.T, dir string) {
	t.Helper()
	info := make([]byte, 32)
	info[8], info[9] = 0x20, 0x00 // kHasBundle
	if err := unix.Setxattr(dir, "com.apple.FinderInfo", info, 0); err != nil {
		t.Skipf("cannot set Finder info here: %v", err)
	}
}

// Finding 2: a folder with the Finder package bit is one item, and nothing inside
// it is offered, whatever its name.
func TestFilesScanFolderWithThePackageBitIsOneItem(t *testing.T) {
	home := filesTest(t)
	for i := 0; i < 2; i++ {
		big(t, filepath.Join(home, "Writing", "Novel", "part"+string(rune('a'+i))+".bin"))
	}
	big(t, filepath.Join(home, "Writing", "plain", "x.bin"))
	setFinderPackageBit(t, filepath.Join(home, "Writing", "Novel"))
	s := scanFiles(t, filesScanner(t))
	items := fileItems(home, s)
	if got, want := fileKeys(items), []string{"Writing/Novel", "Writing/plain/x.bin"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("items %v, want %v", got, want)
	}
	if n := items["Writing/Novel"]; !n.Package || n.NominalSize != 2*bigData {
		t.Errorf("the folder with the bit: %+v", n)
	}
}

// Finding 2: a folder the system says is a package (an ending that an installed
// app registers) is one item too; without the system's word it is a folder.
func TestFilesScanFolderTheSystemCallsAPackageIsOneItem(t *testing.T) {
	home := filesTest(t)
	big(t, filepath.Join(home, "Writing", "Novel.scriv", "Files", "a.bin"))
	prev := pkgdir.SystemSays
	defer func() { pkgdir.SystemSays = prev }()

	pkgdir.SystemSays = func(string) bool { return false }
	s := scanFiles(t, filesScanner(t))
	if got, want := fileKeys(fileItems(home, s)), []string{"Writing/Novel.scriv/Files/a.bin"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("not a package: items %v, want %v", got, want)
	}
	var asked []string
	pkgdir.SystemSays = func(p string) bool { asked = append(asked, filepath.Base(p)); return strings.HasSuffix(p, ".scriv") }
	s = scanFiles(t, filesScanner(t))
	if got, want := fileKeys(fileItems(home, s)), []string{"Writing/Novel.scriv"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("a package: items %v, want %v", got, want)
	}
	for _, a := range asked {
		if !strings.Contains(a, ".") {
			t.Errorf("the system was asked about %q, which has no ending", a)
		}
	}
}

// Finding 2: the folder picked is judged by the same function.
func TestFilesScanPickedFolderInsideAPackageByBitIsRefused(t *testing.T) {
	home := filesTest(t)
	big(t, filepath.Join(home, "Writing", "Novel", "sub", "a.bin"))
	setFinderPackageBit(t, filepath.Join(home, "Writing", "Novel"))
	s := scanFilesWith(t, filesScanner(t), FilesOptions{MinSize: small, Folder: filepath.Join(home, "Writing", "Novel", "sub")})
	if n, ok := noteOf(s, ReasonSkippedFolder); !ok || len(s.Items()) != 0 {
		t.Errorf("notes %+v, items %d", s.Notes(), len(s.Items()))
	} else if !strings.Contains(n.Detail, "package") {
		t.Errorf("note %+v", n)
	}
}

// Finding 3: when it cannot be read whether a folder lies in a sync root, the
// items are treated as synced: never-auto.
func TestFilesScanUnreadableSyncRootMeansSynced(t *testing.T) {
	home := filesTest(t)
	big(t, filepath.Join(home, "Documents", "Work", "a.bin"))
	pick := FilesOptions{MinSize: small, Folder: filepath.Join(home, "Documents", "Work")}

	// The listing of the home fails.
	prev := listFilesDir
	calls := 0
	listFilesDir = func(d *fsx.Dir) ([]fsx.Detail, error) {
		if calls++; calls == 1 {
			return nil, errors.New("listing failed")
		}
		return prev(d)
	}
	s := scanFilesWith(t, filesScanner(t), pick)
	it := fileItems(home, s)["Documents/Work/a.bin"]
	if it.Synced != SyncedUnknown || it.Risk != catalogue.RiskNeverAuto {
		t.Errorf("home listing failed: synced %q risk %q", it.Synced, it.Risk)
	}
	listFilesDir = prev

	// The system did not return the flags of a parent.
	override(t, map[string]func(*fsx.Detail){"Documents": func(d *fsx.Detail) { d.HaveExt, d.ExtFlags = false, 0 }})
	s = scanFilesWith(t, filesScanner(t), pick)
	it = fileItems(home, s)["Documents/Work/a.bin"]
	if it.Synced != SyncedUnknown || it.Risk != catalogue.RiskNeverAuto {
		t.Errorf("no flags: synced %q risk %q", it.Synced, it.Risk)
	}
	listFilesDir = prev

	// In the walk itself: a folder whose flags were not returned makes what is
	// below it unknown.
	override(t, map[string]func(*fsx.Detail){"Work": func(d *fsx.Detail) { d.HaveExt, d.ExtFlags = false, 0 }})
	s = scanFiles(t, filesScanner(t))
	it = fileItems(home, s)["Documents/Work/a.bin"]
	if it.Synced != SyncedUnknown || it.Risk != catalogue.RiskNeverAuto {
		t.Errorf("walk, no flags: synced %q risk %q", it.Synced, it.Risk)
	}
	listFilesDir = prev

	// A known, plain answer stays plain.
	big(t, filepath.Join(home, "Plain", "b.bin"))
	s = scanFilesWith(t, filesScanner(t), FilesOptions{MinSize: small, Folder: filepath.Join(home, "Plain")})
	if it := fileItems(home, s)["Plain/b.bin"]; it.Synced != "" || it.Risk != catalogue.RiskReview {
		t.Errorf("plain: synced %q risk %q", it.Synced, it.Risk)
	}
}

// Note 9: a package is matched in the data volume's form too.
func TestOpenTargetHasTheDataVolumeForm(t *testing.T) {
	it := Item{Path: "/Users/p/Movies/a.mov"}
	got := OpenTargetOf(it, "/private/Users/p/Movies/a.mov").Paths
	want := []string{
		"/Users/p/Movies/a.mov", "/private/Users/p/Movies/a.mov",
		DataVolume + "/Users/p/Movies/a.mov", DataVolume + "/private/Users/p/Movies/a.mov",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("paths %v, want %v", got, want)
	}
	if got := OpenTargetOf(it, "").Paths; !reflect.DeepEqual(got, []string{"/Users/p/Movies/a.mov", DataVolume + "/Users/p/Movies/a.mov"}) {
		t.Errorf("no resolved form: %v", got)
	}
	if got := OpenTargetOf(Item{Path: DataVolume + "/Users/p/x"}, "").Paths; len(got) != 1 {
		t.Errorf("already in the data form: %v", got)
	}
}

// Note 9: the walk is bounded, and says so. Per folder, the files past the limit
// are not looked at; in the list, the largest stay.
func TestFilesScanBoundsFilesPerFolderAndCandidates(t *testing.T) {
	home := filesTest(t)
	for i := 0; i < 5; i++ {
		big(t, filepath.Join(home, "many", "f"+string(rune('a'+i))+".bin"))
	}
	prev := maxFilesPerFolder
	defer func() { maxFilesPerFolder = prev }()
	maxFilesPerFolder = 3
	s := scanFiles(t, filesScanner(t))
	if n := len(s.Items()); n != 3 {
		t.Errorf("%d items, want the 3 of the limit", n)
	}
	var found bool
	for _, n := range reasonNotes(s, ReasonWalkCap) {
		if strings.HasSuffix(n.Path, "/many") && strings.Contains(n.Detail, "2 files of this folder were not looked at") {
			found = true
		}
	}
	if !found {
		t.Errorf("no note for the folder: %+v", s.Notes())
	}
	maxFilesPerFolder = prev

	// Candidates: of six files of different sizes the two largest are listed.
	for i := 0; i < 6; i++ {
		mkfile(t, filepath.Join(home, "sized", "s"+string(rune('a'+i))+".bin"), small+i*40000)
		old(t, filepath.Join(home, "sized", "s"+string(rune('a'+i))+".bin"))
	}
	if err := os.RemoveAll(filepath.Join(home, "many")); err != nil {
		t.Fatal(err)
	}
	prevC := maxFilesCandidates
	defer func() { maxFilesCandidates = prevC }()
	maxFilesCandidates = 2
	s = scanFiles(t, filesScanner(t))
	items := fileItems(home, s)
	if got, want := fileKeys(items), []string{"sized/se.bin", "sized/sf.bin"}; !reflect.DeepEqual(got, want) {
		t.Errorf("items %v, want the largest %v", got, want)
	}
	var capNote RuleNote
	for _, n := range reasonNotes(s, ReasonWalkCap) {
		capNote = n
	}
	if !strings.Contains(capNote.Detail, "4 large files were left out") || !strings.Contains(capNote.Detail, "largest 2") {
		t.Errorf("candidate note: %+v", s.Notes())
	}
}

// Note 9: a Photos library and the build folders are not measured for a note.
func TestFilesScanDoesNotMeasureWhatItOnlyNotes(t *testing.T) {
	home := filesTest(t)
	big(t, filepath.Join(home, "Pictures", "Photos Library.photoslibrary", "originals", "p.bin"))
	big(t, filepath.Join(home, "app", "node_modules", "dep", "native.node"))
	mkfile(t, filepath.Join(home, "app", "package.json"), 5)
	s := scanFiles(t, filesScanner(t))
	for _, reason := range []string{ReasonPhotosLibrary, ReasonBuildFolders} {
		n, ok := noteOf(s, reason)
		if !ok || n.Bytes != 0 || !strings.Contains(n.Detail, "not measured") {
			t.Errorf("%s note: %+v", reason, n)
		}
	}
}

// Note 9: a locked file, and one that another user owns, are listed with the reason.
func TestFilesScanListsLockedAndForeignFilesWithTheReason(t *testing.T) {
	home := filesTest(t)
	big(t, filepath.Join(home, "d", "locked.bin"))
	big(t, filepath.Join(home, "d", "free.bin"))
	big(t, filepath.Join(home, "d", "Locked.app", "Contents", "x.bin"))
	if err := unix.Chflags(filepath.Join(home, "d", "locked.bin"), unix.UF_IMMUTABLE); err != nil {
		t.Skipf("cannot set the locked flag here: %v", err)
	}
	defer unix.Chflags(filepath.Join(home, "d", "locked.bin"), 0)
	if err := unix.Chflags(filepath.Join(home, "d", "Locked.app"), unix.UF_IMMUTABLE); err != nil {
		t.Fatal(err)
	}
	defer unix.Chflags(filepath.Join(home, "d", "Locked.app"), 0)
	s := scanFiles(t, filesScanner(t))
	items := fileItems(home, s)
	if it := items["d/locked.bin"]; it.Locked != LockedFlag {
		t.Errorf("locked: %q", it.Locked)
	}
	if it := items["d/Locked.app"]; it.Locked != LockedFlag {
		t.Errorf("locked package: %q", it.Locked)
	}
	if it := items["d/free.bin"]; it.Locked != "" {
		t.Errorf("free: %q", it.Locked)
	}
	unix.Chflags(filepath.Join(home, "d", "locked.bin"), 0)
	unix.Chflags(filepath.Join(home, "d", "Locked.app"), 0)

	prev := currentUID
	currentUID = func() uint32 { return uint32(os.Geteuid()) + 7 }
	defer func() { currentUID = prev }()
	s = scanFiles(t, filesScanner(t))
	for rel, it := range fileItems(home, s) {
		if it.Locked != LockedOwner {
			t.Errorf("%s: %q, want other-owner", rel, it.Locked)
		}
	}
	if LockedWhy(0, 5, 5) != "" || LockedWhy(unix.SF_IMMUTABLE, 5, 5) != LockedFlag || LockedWhy(0, 4, 5) != LockedOwner {
		t.Error("LockedWhy")
	}
}

// Note 9: in a scan of Files alone the catalogue's claim makes an item another
// module's, without scanning that module. A claim that depends on age is not one.
func TestFilesScanAloneTreatsClaimedPathsAsTheOwnersWithoutScanningIt(t *testing.T) {
	home := filesTest(t)
	big(t, filepath.Join(home, "Parallels", "Win.pvm", "disk.hdd"))
	big(t, filepath.Join(home, "Parallels", "notes.bin"))
	big(t, filepath.Join(home, "VirtualBox VMs", "box", "disk.vdi"))
	big(t, filepath.Join(home, "Downloads", "setup.dmg"))
	s := scanFiles(t, filesScanner(t))
	items := fileItems(home, s)
	for rel, owner := range map[string]string{
		"Parallels/Win.pvm":           "virtual-machines",
		"VirtualBox VMs/box/disk.vdi": "virtual-machines",
		"Parallels/notes.bin":         "",
		"Downloads/setup.dmg":         "",
	} {
		it, ok := items[rel]
		if !ok || it.Elsewhere != owner || it.ElsewhereInside {
			t.Errorf("%s: %+v (%v)", rel, it.FilesFields, ok)
		}
	}
	// Only Files was scanned: no other module has an item.
	for _, it := range s.Items() {
		if it.Module != FilesModule {
			t.Errorf("another module scanned: %+v", it)
		}
	}
}

// Note 9: a package that holds an item another module offers is shown as holding
// it, and is not offered.
func TestFilesScanPackageHoldingAnotherModulesItemIsNotOffered(t *testing.T) {
	home := filesTest(t)
	r := &run{cat: builtin(t), sess: newSession([]string{"cleanup", "files"}, nil), plainHome: home, resolvedHome: home}
	r.sess.add(Item{ID: "c1", Module: "cleanup", Path: filepath.Join(home, "Stuff", "Pack.bundle", "setup.dmg")})
	r.sess.add(Item{ID: "c2", Module: "cleanup", Path: filepath.Join(home, "Stuff", "Other.dmg")})
	w := &filesWalk{r: r, cands: []Item{
		{ID: "f1", Module: FilesModule, Path: filepath.Join(home, "Stuff", "Pack.bundle"), FilesFields: FilesFields{Package: true}},
		{ID: "f2", Module: FilesModule, Path: filepath.Join(home, "Stuff", "Pack.bundle2"), FilesFields: FilesFields{Package: true}},
		{ID: "f3", Module: FilesModule, Path: filepath.Join(home, "Stuff", "Other.dmg")},
	}}
	w.markElsewhere(w.cands)
	if c := w.cands[0]; c.Elsewhere != "cleanup" || !c.ElsewhereInside {
		t.Errorf("the package that holds it: %+v", c.FilesFields)
	}
	if c := w.cands[1]; c.Elsewhere != "" {
		t.Errorf("a package whose name only starts the same: %+v", c.FilesFields)
	}
	if c := w.cands[2]; c.Elsewhere != "cleanup" || c.ElsewhereInside {
		t.Errorf("the item itself: %+v", c.FilesFields)
	}
}

// Review point 11: a real hard link in a walk. Each name is an item, each frees
// nothing alone, and the file counts once in the totals when both go.
func TestFilesScanRealHardLink(t *testing.T) {
	home := filesTest(t)
	big(t, filepath.Join(home, "h", "a.bin"))
	if err := os.Link(filepath.Join(home, "h", "a.bin"), filepath.Join(home, "h", "b.bin")); err != nil {
		t.Fatal(err)
	}
	s := scanFiles(t, filesScanner(t))
	items := fileItems(home, s)
	a, b := items["h/a.bin"], items["h/b.bin"]
	if a.ID == "" || b.ID == "" || a.HardLinks != 1 || b.HardLinks != 1 {
		t.Fatalf("a %+v b %+v", a.FilesFields, b.FilesFields)
	}
	if a.Identity.Ino != b.Identity.Ino || a.Frees != 0 || a.FreesKnown && a.Frees != 0 || !a.FreesSoloKnown || a.FreesSolo < bigData {
		t.Errorf("frees %d known %v solo %d", a.Frees, a.FreesKnown, a.FreesSolo)
	}
	one := FilesTotals([]Item{a})
	both := FilesTotals([]Item{a, b})
	if one.Frees != 0 || both.Files != 1 || both.Items != 2 || both.Frees < bigData || both.OnDisk != a.SizeOnDisk {
		t.Errorf("one %+v both %+v", one, both)
	}
}

// Review point 11: Files in step mode. The Elsewhere check sees the items of the
// steps before it; a step that was skipped has no items, so Cleanup's installer is
// Files' own, while a catalogue claim that is not age-bound still holds.
func TestFilesElsewhereInStepModeAndWithASkippedStep(t *testing.T) {
	home := filesTest(t)
	big(t, filepath.Join(home, "Downloads", "setup.dmg"))
	big(t, filepath.Join(home, "Parallels", "Win.pvm", "disk.hdd"))
	sc := filesScanner(t)
	sc.Roots = func(string) ([]string, error) { return nil, nil }
	// Step mode takes no options: the defaults are the scan's, so the least size
	// is lowered for the test.
	prevMin := defaultMinSize
	defaultMinSize = small
	defer func() { defaultMinSize = prevMin }()

	itemsOf := func(s *Session) map[string]Item {
		m := map[string]Item{}
		for _, it := range s.Items() {
			if it.Module == FilesModule {
				m[strings.TrimPrefix(it.Path, home+"/")] = it
			}
		}
		return m
	}
	steps := []Step{{Module: "cleanup"}, {Module: "virtual-machines"}, {Module: "files"}}
	s, err := sc.ScanSteps(context.Background(), steps, nil, StepHooks{})
	if err != nil || s.State() != Finished {
		t.Fatalf("%v %v", s.State(), err)
	}
	got := itemsOf(s)
	if got["Downloads/setup.dmg"].Elsewhere != "cleanup" || got["Parallels/Win.pvm"].Elsewhere != "virtual-machines" {
		t.Errorf("all steps ran: %+v %+v", got["Downloads/setup.dmg"].FilesFields, got["Parallels/Win.pvm"].FilesFields)
	}

	// The Cleanup step is skipped: nobody offers the installer, Files does. The
	// Virtual Machines step is skipped too, yet the catalogue still says whose the
	// bundle is.
	s, err = sc.ScanSteps(context.Background(), steps, nil, StepHooks{Skip: func(id string) bool { return id != "files" }})
	if err != nil || s.State() != Finished {
		t.Fatalf("%v %v", s.State(), err)
	}
	got = itemsOf(s)
	if it := got["Downloads/setup.dmg"]; it.ID == "" || it.Elsewhere != "" {
		t.Errorf("a skipped Cleanup step: %+v", it.FilesFields)
	}
	if it := got["Parallels/Win.pvm"]; it.Elsewhere != "virtual-machines" {
		t.Errorf("a skipped Virtual Machines step: %+v", it.FilesFields)
	}
}
