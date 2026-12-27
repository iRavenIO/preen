package scanner

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/dupes"
	"github.com/iRavenIO/preen/core/fsx"
	"github.com/iRavenIO/preen/core/paths"
	"github.com/iRavenIO/preen/core/pkgdir"
)

// afterDownloads is a seam for tests: called between the read of ~/Downloads and
// the walk, where a file can be replaced.
var afterDownloads func()

// ErrFilesOption is wrapped by the error of an option of the Files scan that is
// out of range or names a folder the scan refuses.
var ErrFilesOption = errors.New("scanner: files option")

func errFilesOption(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrFilesOption, fmt.Sprintf(format, args...))
}

// Limits of the file walk. Variables so that a
// test can lower them.
var (
	maxFilesFolders = 500000
	maxFilesDepth   = 64
	// maxPackageEntries bounds the look inside one package.
	maxPackageEntries = 200000
	// maxFilesPerFolder bounds the files looked at in one folder, and
	// maxFilesCandidates the large files kept for the list: past it the largest
	// stay. Both say so in a note when they are reached.
	maxFilesPerFolder  = 200000
	maxFilesCandidates = 50000
)

// currentUID is the user the scan runs for. A variable so that a test can make
// a file belong to someone else.
var currentUID = func() uint32 { return uint32(os.Geteuid()) }

// listFilesDir lists a folder with the bulk attributes. It is a variable so that
// a test can stand in for what a file system with cloud files, sync roots and
// clones would say, none of which a test can make.
var listFilesDir = func(d *fsx.Dir) ([]fsx.Detail, error) { return d.ListDetail() }

// isFilesModule reports whether m is the Files module and the catalogue can
// feed it: it describes the module and has a file-kinds table.
func (sc *Scanner) isFilesModule(m string) bool {
	if m != FilesModule {
		return false
	}
	for _, d := range sc.Catalogue.AllModules() {
		if d.ID == FilesModule {
			return sc.Catalogue.FileKind("x.mp4") != catalogue.KindOther
		}
	}
	return false
}

// ScanWith is ScanStaged with the options of the scan: the folder, the least
// size and the recent window of the Files module. Options of a module that is
// not scanned are not looked at, and are not checked either.
func (sc *Scanner) ScanWith(ctx context.Context, modules []string, opts ScanOptions, emit func(Item), stage func(module, stage string)) (*Session, error) {
	return sc.scanStaged(ctx, modules, opts, emit, stage)
}

// filesWalk is the state of one Files scan.
type filesWalk struct {
	r    *run
	opts FilesOptions
	root string // the picked folder as the person sees it
	dev  uint64
	home bool // the walk starts at the home folder

	folders  int
	depthHit bool
	capHit   bool

	found []catalogue.Entry // the entries that look for build folders

	hidden     int
	unreadable map[string]int // folder -> entries that could not be read
	cloudFiles int
	cloudBytes int64
	buildN     int

	cands        []Item
	candsDrop    int            // large files left out of the list because it was full
	folderCapped map[string]int // folder -> files not looked at, past the per-folder limit
	claims       map[string]string

	dl *dlState // the top level of ~/Downloads, read apart from the walk

	// The duplicate scan (filesdupes.go). rel is the picked folder below the home,
	// rootDir its handle, open for the whole scan. fold is the folder being walked,
	// for the candidates found in it.
	rel       []string
	rootDir   *fsx.Dir
	fold      dupes.Folder
	dupCands  []dupes.Candidate
	dupCapHit bool
	dups      []dupGroup

	// Similar photos (filesimages.go). films holds the base names of the .mov
	// files of the folder being walked.
	pics      []Item
	seenPics  map[[2]uint64]bool
	films     map[string]bool
	picLinks  int
	picDrop   int
	cloudPics int
}

// scanFiles offers the large files of the picked folder. Every place it does not enter says so in a note.
func (r *run) scanFiles() error {
	if !r.scanned[FilesModule] {
		return nil
	}
	if err := r.ctx.Err(); err != nil {
		return err
	}
	// The process policies that keep the scan from downloading cloud-only files
	// are the second wall behind the flag check. Without them nothing is read.
	if r.sc.Policy != nil {
		if err := r.sc.Policy(); err != nil {
			r.addNote(RuleNote{RuleID: RuleLargeOld, Reason: ReasonProcessPolicy,
				Detail: shorten("the Files scan did not run, because the settings that keep it from downloading cloud files could not be set: " + err.Error())})
			return nil
		}
	}
	opts, err := r.filesOpts.withDefaults()
	if err != nil {
		return err
	}
	rel, ok := r.filesFolder(opts.Folder)
	w := &filesWalk{r: r, opts: opts, unreadable: map[string]int{}, folderCapped: map[string]int{}, home: len(rel) == 0}
	// Downloads is always looked at, whatever folder was picked, also when the
	// picked folder was refused.
	if err := w.collectDownloads(ok && coversDownloads(rel)); err != nil {
		return err
	}
	if afterDownloads != nil {
		afterDownloads()
	}
	if !ok {
		return w.offerDownloadsOnly()
	}
	for _, e := range r.cat.Entries() {
		if e.Found != nil {
			w.found = append(w.found, e)
		}
	}
	w.root = r.relPath(rel)
	dir, dev, ok := r.openFolderFor([]string{RuleLargeOld}, rel, true)
	if !ok {
		return w.offerDownloadsOnly()
	}
	defer dir.Close()
	w.dev = dev
	w.rel, w.rootDir = rel, dir

	synced := ""
	if len(rel) > 0 {
		synced, err = r.syncedAbove(rel)
		if err != nil {
			return err
		}
	}
	if err := w.walk(dir, rel, 0, synced); err != nil {
		return err
	}
	// The picked folder's handle is still open: the hasher opens files below it.
	if err := w.findDuplicates(); err != nil {
		return err
	}
	w.finish()
	return r.ctx.Err()
}

// filesFolder turns the picked folder into its components below the home, or
// says why the scan refuses it. The engine has already vetted the folder; the
// scan looks again, because it is the scan that opens it.
func (r *run) filesFolder(folder string) ([]string, bool) {
	refuse := func(why string) ([]string, bool) {
		r.addNote(RuleNote{RuleID: RuleLargeOld, Path: folder, Reason: ReasonSkippedFolder, Detail: why})
		return nil, false
	}
	if folder == "" || r.isHome(folder) {
		return nil, true
	}
	if !filepath.IsAbs(folder) || filepath.Clean(folder) != folder {
		return refuse("not an absolute clean path")
	}
	rel, inside := r.homeRel(folder)
	if !inside {
		return refuse("outside the home folder")
	}
	if !catalogue.FoundRootOK(rel) {
		return refuse("not a folder Files looks into")
	}
	for i, c := range rel {
		if strings.HasPrefix(c, ".") || pkgdir.Is(r.cat, c, r.resolvedPathOf(r.relPath(rel[:i+1]))) {
			return refuse("inside a hidden folder, a package, an app library or a virtual machine")
		}
	}
	return rel, true
}

// syncedAbove says whether the picked folder lies inside a sync root: one of
// its parents is the root of a File Provider folder (iCloud Desktop and
// Documents, say). It lists each parent once, down the chain. When it cannot
// be read (a parent cannot be opened or listed, or the system did not return
// the flags that say it) the answer is SyncedUnknown, and the folder is treated
// as synced: removing a file there may reach every device, so a wrong "no" is
// worse than a wrong "yes".
func (r *run) syncedAbove(rel []string) (string, error) {
	return syncedAbove(r.ctx, r.resolvedHome, rel)
}

// SyncedAt says which cloud a thing in the folder rel below the resolved home
// would leave too when it is removed: "" for none, as the files scan says it.
func SyncedAt(ctx context.Context, resolvedHome string, rel []string) (string, error) {
	return syncedAbove(ctx, resolvedHome, rel)
}

func syncedAbove(ctx context.Context, resolvedHome string, rel []string) (string, error) {
	synced := ""
	unknown := func() string {
		if synced != "" {
			return synced
		}
		return SyncedUnknown
	}
	cur, err := fsx.OpenRoot(resolvedHome)
	if err != nil {
		return unknown(), nil
	}
	for i, c := range rel {
		if err := ctx.Err(); err != nil {
			cur.Close()
			return "", err
		}
		list, lerr := listFilesDir(cur)
		if lerr != nil {
			cur.Close()
			return unknown(), nil
		}
		var found *fsx.Detail
		for j := range list {
			if list[j].Name == c {
				found = &list[j]
				break
			}
		}
		if found == nil || !found.HaveExt {
			cur.Close()
			return unknown(), nil
		}
		if found.SyncRoot() && synced == "" {
			synced = syncKind(rel[:i+1])
		}
		if i == len(rel)-1 {
			break
		}
		next, oerr := cur.OpenDir(c)
		cur.Close()
		if oerr != nil {
			return unknown(), nil
		}
		cur = next
	}
	cur.Close()
	return synced, nil
}

// syncKind names the provider of a sync root. The only roots inside the home,
// outside Library, are the ones iCloud makes for Desktop and Documents.
func syncKind(rel []string) string {
	if len(rel) == 1 && (rel[0] == "Desktop" || rel[0] == "Documents") {
		return SyncedICloud
	}
	return SyncedFileProvider
}

// walk lists one folder and offers what is in it. rel is the folder's path
// below the home and depth its level below the picked folder.
func (w *filesWalk) walk(dir *fsx.Dir, rel []string, depth int, synced string) error {
	r := w.r
	if w.folders++; w.folders > maxFilesFolders {
		w.capHit = true
		return nil
	}
	list, err := listFilesDir(dir)
	if err != nil {
		r.addNote(RuleNote{RuleID: RuleLargeOld, Path: r.relPath(rel), Reason: openReason(err)})
		return nil
	}
	names := make([]string, len(list))
	for i, d := range list {
		names[i] = d.Name
	}
	// The folder's own path is needed to ask whether a subfolder is a package (its
	// bit, the system). When it cannot be read, no subfolder is entered: a package
	// must never be walked into because a question could not be asked.
	dpath, perr := dir.Path()
	if perr != nil {
		dpath = ""
	}
	files := 0
	savedFold := w.fold
	w.fold = nil
	defer func() { w.fold = savedFold }()
	if w.opts.Images {
		savedFilms := w.films
		w.films = filmNames(list)
		defer func() { w.films = savedFilms }()
	}
	for _, d := range list {
		if err := r.ctx.Err(); err != nil {
			return err
		}
		if d.Unreadable {
			w.unreadable[r.relPath(rel)]++
			continue
		}
		if strings.HasPrefix(d.Name, ".") {
			w.hidden++
			continue
		}
		crel := append(append([]string(nil), rel...), d.Name)
		switch d.Type {
		case unix.S_IFREG:
			if files++; files > maxFilesPerFolder {
				w.folderCapped[r.relPath(rel)]++
				continue
			}
			if err := w.file(dir, d, crel, synced); err != nil {
				return err
			}
		case unix.S_IFDIR:
			if err := w.folder(dir, d, dpath, names, crel, depth, synced); err != nil {
				return err
			}
		}
		// A link, a pipe, a socket or a device is not an item.
	}
	return nil
}

// folder decides what the walk does with one folder: skip it with a note,
// offer it as a package, or enter it.
func (w *filesWalk) folder(dir *fsx.Dir, d fsx.Detail, dpath string, siblings, crel []string, depth int, synced string) error {
	r := w.r
	name := d.Name
	full := r.relPath(crel)
	// ~/Library and ~/Applications are other modules' ground.
	if w.home && len(crel) == 1 && (strings.EqualFold(name, "Library") || strings.EqualFold(name, "Applications")) {
		return nil
	}
	if d.Dev != w.dev {
		r.addNote(RuleNote{RuleID: RuleLargeOld, Path: full, Reason: ReasonOtherDevice})
		return nil
	}
	if d.Dataless() {
		r.addNote(RuleNote{RuleID: RuleLargeOld, Path: full, Reason: ReasonCloudFolder,
			Detail: "kept in the cloud only; listing it could download it"})
		return nil
	}
	// A Photos library is looked after by Photos alone.
	// Its size is not measured: walking it in full for a line of a note would
	// cost more than the note is worth.
	if paths.ProtectedName(name) {
		r.addNote(RuleNote{RuleID: RuleLargeOld, Path: full, Reason: ReasonPhotosLibrary,
			Detail: "manage it in Photos; size not measured"})
		return nil
	}
	build, err := w.isBuildFolder(dir, name, siblings, crel)
	if err != nil {
		return err
	}
	if build {
		return nil
	}
	// One function says what a package is, for the walk, the plan and the check of
	// the picked folder: the name's ending, the package bit, or the system.
	if dpath == "" && !pkgdir.ByName(r.cat, name) {
		r.addNote(RuleNote{RuleID: RuleLargeOld, Path: full, Reason: ReasonUnreadable,
			Detail: "its place could not be read, so Files cannot tell whether it is a package"})
		return nil
	}
	if pkgdir.Is(r.cat, name, filepath.Join(dpath, name)) {
		return w.packageItem(dir, d, crel, synced)
	}
	if depth+1 >= maxFilesDepth {
		w.depthHit = true
		return nil
	}
	if synced == "" {
		switch {
		case !d.HaveExt:
			synced = SyncedUnknown // the system did not say whether it is a sync root
		case d.SyncRoot():
			synced = syncKind(crel)
		}
	}
	sub, err := dir.OpenDir(name)
	if err != nil {
		if errors.Is(err, fsx.ErrLink) {
			return nil
		}
		r.addNote(RuleNote{RuleID: RuleLargeOld, Path: full, Reason: openReason(err)})
		return nil
	}
	err = w.walk(sub, crel, depth+1, synced)
	sub.Close()
	return err
}

// isBuildFolder reports whether the folder has the look of a build folder: a
// found_in_roots name with its marker beside it or inside it, or a
// node_modules folder. Such a folder is counted in one note, not measured
// (node_modules can hold a million files), and never entered.
func (w *filesWalk) isBuildFolder(dir *fsx.Dir, name string, siblings, crel []string) (bool, error) {
	r := w.r
	hit := name == "node_modules"
	if !hit {
		for _, e := range w.found {
			if !e.Found.MatchName(name) {
				continue
			}
			if _, ok := r.markerTime(dir, name, siblings, e); !ok {
				continue
			}
			// A project that is itself called build has a marker or a repository
			// at its top: that is a project, not output.
			if r.looksLikeProject(dir, name, e) {
				continue
			}
			hit = true
			break
		}
	}
	if hit {
		w.buildN++
	}
	return hit, nil
}

// file considers one regular file.
func (w *filesWalk) file(dir *fsx.Dir, d fsx.Detail, crel []string, synced string) error {
	if d.Dataless() {
		// Never read, never hashed, never an item, and it frees nothing here.
		w.cloudFiles++
		w.cloudBytes += d.Size
		if w.opts.Images && isPicture(d.Name, d.Size) {
			w.cloudPics++
		}
		return nil
	}
	if !d.HaveFile {
		w.unreadable[w.r.relPath(crel[:len(crel)-1])]++
		return nil
	}
	w.dupCandidate(d, crel, synced)
	w.imageCandidate(dir, d, crel, synced)
	if d.Alloc < w.opts.MinSize {
		return nil
	}
	it, ok := w.r.fileItem(w, dir, d, crel, synced)
	if ok {
		w.addCand(it)
	}
	return nil
}

// addCand keeps a candidate. The list is bounded: when it holds twice the limit
// the smallest are dropped, so that the largest stay, and the note says that
// some were left out.
func (w *filesWalk) addCand(it Item) {
	w.cands = append(w.cands, it)
	if len(w.cands) >= 2*maxFilesCandidates {
		w.trimCands()
	}
}

// sortCands puts the candidates largest first, by path among equals.
func (w *filesWalk) sortCands() {
	sortLargest(w.cands)
}

// sortLargest orders items largest first, by path among equals.
func sortLargest(items []Item) {
	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i], items[j]
		if a.SizeOnDisk != b.SizeOnDisk {
			return a.SizeOnDisk > b.SizeOnDisk
		}
		return a.Path < b.Path
	})
}

// trimCands drops all but the largest maxFilesCandidates candidates.
func (w *filesWalk) trimCands() {
	if len(w.cands) <= maxFilesCandidates {
		return
	}
	w.sortCands()
	w.candsDrop += len(w.cands) - maxFilesCandidates
	w.cands = append([]Item(nil), w.cands[:maxFilesCandidates]...)
}

// packageItem offers a package, an app library or a virtual machine bundle as
// one item.
func (w *filesWalk) packageItem(dir *fsx.Dir, d fsx.Detail, crel []string, synced string) error {
	r := w.r
	name := d.Name
	full := r.relPath(crel)
	use, err := dir.Measure(r.ctx, name, paths.ProtectedName)
	if err != nil {
		if cerr := r.ctx.Err(); cerr != nil {
			return cerr
		}
		r.addNote(RuleNote{RuleID: RuleLargeOld, Path: full, Reason: ReasonUnreadable})
		return nil
	}
	if use.Refused {
		r.addNote(RuleNote{RuleID: RuleLargeOld, Path: full, Reason: ReasonProtected})
		return nil
	}
	if use.OnDisk < w.opts.MinSize {
		return nil
	}
	it, ok := r.packageItem(w, dir, d, crel, use, synced)
	if ok {
		w.addCand(it)
	}
	return nil
}

// fileItem builds the item of one large file, or says it is not to be offered.
func (r *run) fileItem(w *filesWalk, dir *fsx.Dir, d fsx.Detail, crel []string, synced string) (Item, bool) {
	full := r.relPath(crel)
	if !r.checker.Check(full).Allowed {
		return Item{}, false
	}
	id, st, err := dir.Lstat(d.Name)
	if err != nil || id.Type != unix.S_IFREG || id.Ino != d.Ino || id.Dev != w.dev {
		return Item{}, false // gone or swapped since the listing
	}
	it := r.baseFilesItem(w, d.Name, full, crel, id, synced)
	it.Locked = LockedWhy(st.Flags, st.Uid, currentUID())
	it.SizeOnDisk, it.NominalSize = d.Alloc, d.Size
	it.Modified, it.Added = d.Mtime, d.Added
	it.Newest = newestOf(d.Mtime, id.Birth, d.Added)
	it.LastUsed, it.LastUsedSource = d.Mtime, LastOpenedModified
	if p, perr := dir.Path(); perr == nil {
		if t, ok := lastUsedLookup(filepath.Join(p, d.Name)); ok {
			it.LastUsed, it.LastUsedSource = t, LastOpenedSpotlight
		}
	}
	it.Frees, it.FreesKnown = d.Frees()
	solo := d
	solo.Nlink = 1
	it.FreesSolo, it.FreesSoloKnown = solo.Frees()
	it.HardLinks = max(int(d.Nlink)-1, 0)
	switch d.SharesBlocks() {
	case fsx.SharesNone:
		it.SharesBlocks = SharesNone
	case fsx.SharesSome:
		it.SharesBlocks = SharesSome
	case fsx.SharesAll:
		it.SharesBlocks = SharesAll
	}
	if d.HaveClone && d.CloneID != 0 && d.SharesBlocks() != fsx.SharesNone {
		it.CloneID = d.CloneID
	}
	r.markRecent(&it)
	return it, true
}

// packageItem builds the item of a package, an app library or a virtual
// machine bundle.
func (r *run) packageItem(w *filesWalk, dir *fsx.Dir, d fsx.Detail, crel []string, use fsx.Usage, synced string) (Item, bool) {
	full := r.relPath(crel)
	if !r.checker.Check(full).Allowed {
		return Item{}, false
	}
	id, st, err := dir.Lstat(d.Name)
	if err != nil || id.Type != unix.S_IFDIR || id.Ino != d.Ino || id.Dev != w.dev {
		return Item{}, false
	}
	it := r.baseFilesItem(w, d.Name, full, crel, id, synced)
	it.Locked = LockedWhy(st.Flags, st.Uid, currentUID())
	it.Package = true
	it.SizeOnDisk, it.NominalSize = use.OnDisk, use.Nominal
	it.Partial = use.Partial
	newest := use.Newest
	if d.Mtime.After(newest) {
		newest = d.Mtime
	}
	it.Modified, it.Added = newest, d.Added
	it.Newest = newestOf(newest, id.Birth, d.Added)
	// A package is last opened when something inside it last changed; the
	// bounded walk already made that date.
	it.LastUsed, it.LastUsedSource = newest, LastOpenedModified
	it.Frees, it.FreesKnown, it.Partial = r.packageFrees(dir, d.Name, it.Partial)
	it.FreesSolo, it.FreesSoloKnown = it.Frees, it.FreesKnown
	if titles := r.cat.HoldsNeverAuto("~/" + strings.Join(crel, "/")); len(titles) > 0 {
		it.Risk = catalogue.RiskNeverAuto
		it.Holds = titles[0]
	}
	r.markRecent(&it)
	return it, true
}

// baseFilesItem sets what every Files item has in common.
func (r *run) baseFilesItem(w *filesWalk, name, full string, crel []string, id fsx.Identity, synced string) Item {
	it := Item{
		ID: newID(), Session: r.sess.id, Path: full,
		RuleID: RuleLargeOld, Module: FilesModule, Group: GroupLargeOld, Title: name,
		Risk: catalogue.RiskReview, Remove: catalogue.RemoveTrash,
		Identity: id,
	}
	it.Kind = r.cat.FileKind(name)
	// A package is a folder that Finder shows as one file; a disk image or a
	// virtual disk of the same family is a plain file.
	it.Package = id.Type == unix.S_IFDIR
	it.Synced = synced
	it.RecentDays = w.opts.RecentDays
	if synced != "" || r.cat.IsAppLibraryName(name) || r.cat.IsVMName(name) {
		it.Risk = catalogue.RiskNeverAuto
	}
	return it
}

// markRecent sets Recent from the item's newest change and the scan's clock.
func (r *run) markRecent(it *Item) {
	it.Recent = RecentWithin(it.Newest, r.now, it.RecentDays)
}

// RecentWithin reports whether a change at t is within days (1 to 90) before
// now. A date in the future, or one that is not known, counts as recent: the
// answer errs on the side of keeping the file.
func RecentWithin(t, now time.Time, days int) bool {
	if days < MinRecentDays {
		days = DefaultRecentDays
	}
	if days > MaxRecentDays {
		days = MaxRecentDays
	}
	if t.IsZero() {
		return true
	}
	return now.Sub(t) < time.Duration(days)*24*time.Hour
}

func newestOf(ts ...time.Time) time.Time {
	var out time.Time
	for _, t := range ts {
		if t.After(out) {
			out = t
		}
	}
	return out
}

// packageFrees adds up what removing every file of the package frees, and says
// whether that is known: it is not when any file's figure is unknown or any
// file has other hard links. It also marks the package partial when something
// inside could not be read.
func (r *run) packageFrees(dir *fsx.Dir, name string, partial bool) (n int64, known, outPartial bool) {
	root, err := dir.OpenDir(name)
	if err != nil {
		return 0, false, true
	}
	defer root.Close()
	known = true
	entries := 0
	var walk func(d *fsx.Dir, depth int)
	walk = func(d *fsx.Dir, depth int) {
		if r.ctx.Err() != nil || !known && partial {
			return
		}
		list, err := listFilesDir(d)
		if err != nil {
			known, partial = false, true
			return
		}
		for _, e := range list {
			if entries++; entries > maxPackageEntries || r.ctx.Err() != nil {
				known, partial = false, true
				return
			}
			switch {
			case e.Unreadable:
				known, partial = false, true
			case e.Type == unix.S_IFDIR:
				if depth+1 >= maxFilesDepth {
					known, partial = false, true
					continue
				}
				sub, err := d.OpenDir(e.Name)
				if err != nil {
					known, partial = false, true
					continue
				}
				walk(sub, depth+1)
				sub.Close()
			case e.Type == unix.S_IFREG:
				if e.Nlink > 1 && !e.Dataless() {
					known = false // a name with other links frees nothing alone
					continue
				}
				f, ok := e.Frees()
				if !ok {
					known = false
					continue
				}
				n += f
			}
		}
	}
	walk(root, 0)
	if !known {
		n = 0
	}
	return n, known, partial
}

// finish ends the walk: the open files are looked up once for every
// candidate, the candidates are marked as other modules' where they are, the
// notes are written and the items go to the session, largest first.
func (w *filesWalk) finish() {
	r := w.r
	root := w.root
	note := func(reason, detail string, bytes int64) {
		r.addNote(RuleNote{RuleID: RuleLargeOld, Path: root, Reason: reason, Detail: detail, Bytes: bytes})
	}
	if w.hidden > 0 {
		note(ReasonHidden, fmt.Sprintf("%s skipped", plural(w.hidden, "hidden entry", "hidden entries")), 0)
	}
	if w.cloudFiles > 0 {
		note(ReasonCloudFiles, fmt.Sprintf("%s kept in the cloud only; they use no space on this Mac, so removing them frees nothing",
			plural(w.cloudFiles, "file is", "files are")), w.cloudBytes)
	}
	if w.buildN > 0 {
		note(ReasonBuildFolders, fmt.Sprintf("%s left out here; Developer lists the ones in your project folders; size not measured", plural(w.buildN, "build folder", "build folders")), 0)
	}
	folders := make([]string, 0, len(w.unreadable))
	for f := range w.unreadable {
		folders = append(folders, f)
	}
	sort.Strings(folders)
	for _, f := range folders {
		r.addNote(RuleNote{RuleID: RuleLargeOld, Path: f, Reason: ReasonUnreadable,
			Detail: plural(w.unreadable[f], "entry", "entries") + " could not be read"})
	}
	if w.capHit {
		note(ReasonWalkCap, fmt.Sprintf("stopped after %d folders", maxFilesFolders), 0)
	}
	cappedFolders := make([]string, 0, len(w.folderCapped))
	for f := range w.folderCapped {
		cappedFolders = append(cappedFolders, f)
	}
	sort.Strings(cappedFolders)
	for _, f := range cappedFolders {
		r.addNote(RuleNote{RuleID: RuleLargeOld, Path: f, Reason: ReasonWalkCap,
			Detail: fmt.Sprintf("%s of this folder were not looked at; Files looks at %d files of one folder", plural(w.folderCapped[f], "file", "files"), maxFilesPerFolder)})
	}
	w.trimCands()
	if w.candsDrop > 0 {
		note(ReasonWalkCap, fmt.Sprintf("%s were left out of the list; the largest %d are listed. Raise the least size or pick a smaller folder",
			plural(w.candsDrop, "large file", "large files"), maxFilesCandidates), 0)
	}
	if w.depthHit {
		note(ReasonDepthLimit, fmt.Sprintf("folders deeper than %d levels were not looked at", maxFilesDepth), 0)
	}
	vols, err := r.volumes()
	if err != nil {
		r.volumesUnlisted(RuleLargeOld)
	}
	for _, v := range vols {
		r.addNote(RuleNote{RuleID: RuleLargeOld, Path: v, Reason: ReasonOtherVolume})
	}

	w.downloadNotes()
	w.finishImages()
	w.sortCands()
	w.offerAll()
}

// offerDownloadsOnly ends a Files scan whose picked folder could not be walked:
// Downloads is still offered.
func (w *filesWalk) offerDownloadsOnly() error {
	w.downloadNotes()
	w.offerAll()
	return w.r.ctx.Err()
}

// offerAll looks up the open files of what is to be offered, marks what other
// modules offer, and gives the items to the session: the Downloads items first,
// then the large files, largest first.
func (w *filesWalk) offerAll() {
	r := w.r
	all := w.settleImages(w.settleDuplicates(w.settleDownloads()))
	w.lookOpen(all)
	w.markElsewhere(all)
	for _, it := range all {
		if r.ctx.Err() != nil {
			return
		}
		r.offerItem(it)
	}
}

// volumes lists the other mounted volumes, which this part does not look at.
func (r *run) volumes() ([]string, error) {
	if r.sc.Volumes != nil {
		return r.sc.Volumes(), nil
	}
	return defaultVolumes()
}

// volumesUnlisted notes for a rule that the other disks could not be listed.
func (r *run) volumesUnlisted(rule string) {
	r.addNote(RuleNote{RuleID: rule, Path: "/Volumes", Reason: ReasonOtherVolume,
		Detail: "the other disks could not be listed"})
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// lookOpen asks, once, which candidates a process of the person has open. With
// no lookup, nobody can say, and every candidate shows that.
func (w *filesWalk) lookOpen(cands []Item) {
	r := w.r
	if len(cands) == 0 {
		return
	}
	if r.sc.Open == nil {
		for i := range cands {
			cands[i].OpenUnknown = true
		}
		return
	}
	targets := make([]OpenTarget, len(cands))
	for i, it := range cands {
		targets[i] = OpenTargetOf(it, r.resolvedPathOf(it.Path))
	}
	states := r.sc.Open(r.ctx, targets)
	for i := range cands {
		if i >= len(states) {
			cands[i].OpenUnknown = true
			continue
		}
		cands[i].OpenBy = states[i].By
		cands[i].OpenUnknown = states[i].Unknown && states[i].By == ""
	}
}

// DataVolume is the prefix under which the system also shows the files of the
// home on a Mac with a sealed system volume: a process may report a file as
// /System/Volumes/Data/Users/... where the person sees /Users/....
const DataVolume = "/System/Volumes/Data"

// OpenTargetOf is the question "who has this item open" for a Files item. The
// resolved path is the item's path with the home's links resolved; it may equal
// the item's own path. A process reports the real path, so the target holds
// every form a path may be reported in: plain, resolved, and each with the
// data volume's prefix.
func OpenTargetOf(it Item, resolved string) OpenTarget {
	t := OpenTarget{Dev: it.Identity.Dev, Ino: it.Identity.Ino, Tree: it.Package || it.Identity.Type == unix.S_IFDIR}
	seen := map[string]bool{}
	add := func(p string) {
		if p != "" && !seen[p] {
			seen[p] = true
			t.Paths = append(t.Paths, p)
		}
	}
	add(it.Path)
	add(resolved)
	for _, p := range []string{it.Path, resolved} {
		if p != "" && !strings.HasPrefix(p, DataVolume+"/") {
			add(DataVolume + p)
		}
	}
	return t
}

// resolvedPathOf gives a path of the home in its resolved form.
func (r *run) resolvedPathOf(p string) string {
	if rel, ok := r.homeRel(p); ok {
		return filepath.Join(append([]string{r.resolvedHome}, rel...)...)
	}
	return p
}

// markElsewhere sets Elsewhere on every candidate that another module offers or
// owns:
//
//   - its path, or a folder above it, is an item of another module in this
//     session;
//   - the catalogue claims its path, or a folder above it, for another module
//     (a virtual machine folder, say), whether or not that module is scanned: a
//     scan of Files alone has no other module, and the item is still that
//     module's. A claim that holds only for files of a certain age (installers
//     in Downloads) is not a claim here, since the age is that module's to judge;
//   - for a package, an item of another module lies inside it. The package is
//     then shown as holding another module's item and is not offered.
func (w *filesWalk) markElsewhere(cands []Item) {
	r := w.r
	by := map[string]string{}
	for _, it := range r.sess.Items() {
		if it.Module != FilesModule {
			by[strings.ToLower(it.Path)] = it.Module
		}
	}
	for i := range cands {
		c := &cands[i]
		if m := w.claimModule(c.Path); m != "" {
			c.Elsewhere = m
		}
		if len(by) == 0 {
			continue
		}
		p := strings.ToLower(c.Path)
		for c.Elsewhere == "" && p != "" && p != "/" && p != "." {
			if m, ok := by[p]; ok {
				c.Elsewhere = m
				break
			}
			p = filepath.Dir(p)
		}
		if c.Elsewhere == "" && c.Package {
			prefix := strings.ToLower(c.Path) + "/"
			for other, m := range by {
				if strings.HasPrefix(other, prefix) {
					c.Elsewhere, c.ElsewhereInside = m, true
					break
				}
			}
		}
	}
}

// claimModule gives the module that the catalogue says owns the path, or a
// folder above it, when that is not Files or Applications and the claim does not
// depend on age. Answers for a folder are kept, since many files share them.
func (w *filesWalk) claimModule(path string) string {
	r := w.r
	rel, ok := r.homeRel(path)
	if !ok {
		return ""
	}
	if w.claims == nil {
		w.claims = map[string]string{}
	}
	for n := 1; n <= len(rel); n++ {
		key := strings.Join(rel[:n], "/")
		m, seen := w.claims[key]
		if !seen {
			if c, ok := r.cat.Claim(rel[:n]); ok && c.Module != FilesModule && c.Module != appsModule && c.MinAgeDays == 0 {
				m = c.Module
			}
			w.claims[key] = m
		}
		if m != "" {
			return m
		}
	}
	return ""
}
