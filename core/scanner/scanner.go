// Package scanner finds what the catalogue's rules allow to be removed, and
// measures it. It is a safety package: when anything is unclear the item is
// skipped or marked partial, never offered on a guess. It never writes,
// renames or removes anything. It reads the content of a file only to
// learn what the file is about: property lists, signatures, the manifest of a
// listed Ollama model, preference files checked for damage and, when asked, the
// files the duplicate scan compares.
package scanner

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/apps"
	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/fsx"
	"github.com/iRavenIO/preen/core/owner"
	"github.com/iRavenIO/preen/core/paths"
)

// ErrUnknownModule is returned when a scan names a module with no entries.
var ErrUnknownModule = errors.New("scanner: unknown module")

// OwnerCheck answers questions about running apps from one process snapshot.
type OwnerCheck struct {
	// Running reports whether any owner runs, and which one. An error means
	// it could not be told.
	Running func(owners []string) (running bool, who string, err error)
	// Name gives the name to show for a running owner. It may be nil.
	Name func(owner string) string
	// Background says whether a running owner is a background process of
	// macOS and not an app a person quits. It may be nil; then every owner is
	// taken for an app. It is for display only.
	Background func(owner string) bool
	// App gives the name and the bundle path of the app that a running owner
	// is, when it is an app a person can quit. It may be nil.
	App func(owner string) (name, bundlePath string, ok bool)
}

// Scanner scans a catalogue. Now defaults to time.Now.
type Scanner struct {
	Catalogue *catalogue.Catalogue
	Now       func() time.Time
	// Owners is called once at the start of a scan and takes one process
	// snapshot. With no Owners nothing is marked as blocked. When it fails,
	// every item that has owners is marked owner-unknown.
	Owners func() (OwnerCheck, error)
	// Volumes lists the other mounted volumes, as /Volumes/<name>. The
	// default looks at /Volumes and, in test builds, finds none.
	Volumes func() []string
	// List runs a tool's named read-only list. The default is owner.List; a
	// test replaces it.
	List ListFunc
	// Roots gives the folders the person named for a module's searches. With
	// no Roots, such entries find nothing and the scan says so in a note.
	Roots func(module string) ([]string, error)
	// Apps builds the index of installed apps for the applications module. It
	// is called once per scan that covers the module. With no Apps the module
	// offers nothing and the scan says so in a note.
	Apps func(ctx context.Context) (*apps.Index, error)
	// EngineExe says which executable runs the engine, resolved. A bundle that
	// holds it is shown blocked. With no EngineExe, or when it fails, that rule
	// is not shown; the plan asks again and decides.
	EngineExe func() (string, error)
	// Stage, when set, is called as a module moves from one stage of its scan to
	// the next: for the applications module, when the app index build starts,
	// when matching starts and when measuring starts. It is called on the
	// goroutine that scans. ScanStaged takes a hook for one scan instead.
	Stage func(module, stage string)
	// Policy reports whether the process I/O policies that keep a scan from
	// downloading cloud-only files and changing access times are in force. The
	// Files module does not run when it returns an error. With no Policy the
	// scan trusts the caller.
	Policy func() error
	// Open answers which of the person's processes have a Files item open (see
	// OpenLookup). With none, every Files item shows that nobody can say.
	Open OpenLookup
	// Signer reads who signed a plug-in; nil means codesig.
	Signer BundleSigner
}

// Stages of the applications module's scan, as passed to the stage hook.
const (
	StageAppIndex  = "app-index"
	StageMatching  = "matching"
	StageMeasuring = "measuring"
)

// ListFunc runs the named list of a tool and returns its records.
type ListFunc func(ctx context.Context, t catalogue.Tool, name string) ([]owner.Record, error)

func (sc *Scanner) list(ctx context.Context, t catalogue.Tool, name string) ([]owner.Record, error) {
	if sc.List != nil {
		return sc.List(ctx, t, name)
	}
	return owner.List(ctx, t, name)
}

func (sc *Scanner) now() time.Time {
	if sc.Now != nil {
		return sc.Now()
	}
	return time.Now()
}

// Scan walks the rules of the named modules and calls emit for each item as
// soon as it is measured. It returns the session even when it was cancelled
// or failed; the error is then ctx.Err() or the cause. An unknown module is
// an error before anything is walked, and no session is returned.
func (sc *Scanner) Scan(ctx context.Context, modules []string, emit func(Item)) (*Session, error) {
	return sc.ScanStaged(ctx, modules, emit, nil)
}

// ScanStaged is Scan with a hook for this scan that is called as the stages
// of a module begin. With a nil hook the Stage field of the scanner is used.
func (sc *Scanner) ScanStaged(ctx context.Context, modules []string, emit func(Item), stage func(module, stage string)) (*Session, error) {
	return sc.scanStaged(ctx, modules, ScanOptions{}, emit, stage)
}

func (sc *Scanner) scanStaged(ctx context.Context, modules []string, opts ScanOptions, emit func(Item), stage func(module, stage string)) (*Session, error) {
	if stage == nil {
		stage = sc.Stage
	}
	if sc.Catalogue == nil {
		return nil, errors.New("scanner: no catalogue")
	}
	if len(modules) == 0 {
		return nil, fmt.Errorf("%w: no module named", ErrUnknownModule)
	}
	var mods []string
	var entries []catalogue.Entry
	seen := map[string]bool{}
	for _, m := range modules {
		if seen[m] {
			continue
		}
		seen[m] = true
		es := sc.Catalogue.Module(m)
		if len(es) == 0 && !sc.isAppsModule(m) && !sc.isFilesModule(m) {
			return nil, fmt.Errorf("%w: %q", ErrUnknownModule, m)
		}
		mods = append(mods, m)
		entries = append(entries, es...)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].ID < entries[j].ID })
	var filesOpts FilesOptions
	if seen[FilesModule] {
		var err error
		if filesOpts, err = opts.Files.withDefaults(); err != nil {
			return nil, err
		}
	}

	sess := newSession(mods, entries)
	scanned := map[string]bool{}
	for _, m := range mods {
		scanned[m] = true
	}
	if scanned[appsModule] {
		// The module has no entries: its groups are the two the app source fills.
		sess.addGroup(GroupInstalledApps, RulePart, apps.RuleBundle)
		sess.addGroup(GroupLeftovers, RuleLeftover)
	}
	if scanned[FilesModule] {
		sess.addGroup(GroupLargeOld, RuleLargeOld)
		sess.addGroup(GroupDownloads, RuleDownloads)
		if filesOpts.Duplicates {
			sess.addGroup(GroupDuplicates, RuleDuplicates)
		}
		if filesOpts.Images {
			sess.addGroup(GroupSimilarPhotos, RuleSimilarPhotos)
		}
	}
	r := &run{sc: sc, ctx: ctx, sess: sess, emit: emit, stage: stage, cat: sc.Catalogue, scanned: scanned,
		seen: map[string]bool{}, notes: map[RuleNote]bool{}, comps: map[string]catalogue.Pattern{},
		modelDigests: map[string][]string{}, filesOpts: filesOpts}
	err := r.scan(entries)
	state := Finished
	switch {
	case ctx.Err() != nil:
		state, err = Cancelled, ctx.Err()
	case err != nil:
		state = Failed
	}
	sess.end(state, sc.now())
	return sess, err
}

// run is the state of one scan.
type run struct {
	sc      *Scanner
	ctx     context.Context
	sess    *Session
	emit    func(Item)
	stage   func(module, stage string)
	cat     *catalogue.Catalogue
	checker *paths.Checker
	// scanned holds the modules this scan covers.
	scanned map[string]bool

	plainHome    string
	resolvedHome string
	// now is the scan's clock, read once in begin. The unused rule of app
	// bundles uses it, so that every bundle is judged at the same moment.
	now time.Time

	owners    OwnerCheck // set when ownersOn
	ownersOn  bool
	ownersErr error // the snapshot failed

	seen  map[string]bool // lower-cased relative paths already offered
	kept  [][]string      // lower-cased components of this entry's offered items
	notes map[RuleNote]bool
	comps map[string]catalogue.Pattern

	hold bool   // the items of the entry being scanned wait until it is done
	held []Item // the waiting items

	lists        map[listKey]*listResult // one run of each list per scan
	wg           sync.WaitGroup          // the list runs
	modelDigests map[string][]string     // item path -> blob digests of an Ollama model
	filesOpts    FilesOptions            // the options of the Files module, with defaults filled in

	// unowned holds the modules of a step-mode scan whose step ended skipped,
	// failed or timed out. The app source does not leave paths to them.
	unowned map[string]bool
	// carriedPaths holds the paths of the items a carrying scan takes from its
	// base, with the module of each. A carried module owns these paths and no
	// other: a path its rules would match but no carried item holds is not
	// hidden behind it.
	carriedPaths map[string]string

	onItem func(Item) // called for each item as it is added to the session; step mode counts with it
}

// at tells the stage hook that a module has reached a stage.
func (r *run) at(module, stage string) {
	if r.stage != nil {
		r.stage(module, stage)
	}
}

func (r *run) scan(entries []catalogue.Entry) error {
	if err := r.begin(); err != nil {
		return err
	}
	return r.scanSet(entries, "")
}

// begin does what a scan needs once, before its first module: the home
// folder, the path checker and the process snapshot.
func (r *run) begin() error {
	r.now = r.sc.now()
	plain, err := paths.Expand("~")
	if err != nil {
		return err
	}
	resolved, err := filepath.EvalSymlinks(plain)
	if err != nil {
		return fmt.Errorf("scanner: home folder: %w", err)
	}
	r.plainHome, r.resolvedHome = plain, resolved
	if r.checker, err = paths.NewChecker(); err != nil {
		return err
	}
	if r.sc.Owners != nil {
		r.ownersOn = true
		r.owners, r.ownersErr = r.sc.Owners()
		if r.ownersErr == nil && r.owners.Running == nil {
			r.ownersErr = errors.New("scanner: no owner check")
		}
	}
	return nil
}

// scanSet scans the given entries: the walked ones, the listed ones, the
// found ones, the app source and the notes that look across items. With
// module empty it does all of that, as a plain scan does. With a module it
// does the app source only for the applications module and the stored-twice
// check only for the AI models module, so that a step of one module does the
// work of that module alone.
func (r *run) scanSet(entries []catalogue.Entry, module string) error {
	// The lists run beside the walks. Walked entries go first, so a slow tool
	// holds back only the items that come from it.
	lctx, cancel := context.WithCancel(r.ctx)
	r.runLists(lctx, entries)
	defer func() { cancel(); r.wg.Wait() }()
	for _, listed := range []bool{false, true} {
		for _, e := range entries {
			if (e.List != nil) != listed {
				continue
			}
			if err := r.ctx.Err(); err != nil {
				return err
			}
			if err := r.scanEntry(e); err != nil {
				return err
			}
		}
	}
	if err := r.scanFound(entries); err != nil {
		return err
	}
	if module == "" || module == appsModule {
		if err := r.scanApps(); err != nil {
			return err
		}
	}
	if module == "" || module == FilesModule {
		if err := r.scanFiles(); err != nil {
			return err
		}
	}
	r.noteOtherVolumes(entries)
	if module == "" || module == aiModelsModule {
		return r.noteStoredTwice()
	}
	return nil
}

// noteOtherVolumes says, for each trash rule of the scan, which other
// mounted volumes were not looked at.
func (r *run) noteOtherVolumes(entries []catalogue.Entry) {
	var vols []string
	for _, e := range entries {
		if e.Group != catalogue.GroupTrash {
			continue
		}
		if vols == nil {
			var err error
			if vols, err = r.volumes(); err != nil {
				r.volumesUnlisted(e.ID)
			}
			if vols == nil {
				vols = []string{}
			}
		}
		for _, v := range vols {
			n := RuleNote{RuleID: e.ID, Path: v, Reason: ReasonOtherVolume}
			if !r.notes[n] {
				r.notes[n] = true
				r.sess.note(n)
			}
		}
	}
}

// openReason is the note reason for a folder that could not be opened or
// listed. Only a refusal by the system for lack of permission is no-access.
func openReason(err error) string {
	if errors.Is(err, unix.EPERM) {
		return ReasonNoAccess
	}
	return ReasonUnreadable
}

// markBlocked sets the display mark of an item from the scan's process
// snapshot. Items without owners are never blocked.
func (r *run) markBlocked(it *Item) {
	// A reason that no process can lift stays; it is not replaced by a running
	// owner.
	if it.Blocked != "" || !r.ownersOn || len(it.Owners) == 0 {
		return
	}
	if r.ownersErr != nil {
		it.Blocked = BlockedOwnerUnknown
		return
	}
	running, who, err := r.owners.Running(it.Owners)
	switch {
	case err != nil:
		it.Blocked = BlockedOwnerUnknown
	case running:
		it.Blocked = BlockedOwnerRunning
		it.BlockedBy = who
		it.BlockedOwner = who
		it.OwnerQuittable, it.OwnerKind = r.ownerKind(it.Owners, who)
		if r.owners.Name != nil {
			if n := r.owners.Name(who); n != "" {
				it.BlockedBy = n
			}
		}
		if r.owners.Background != nil {
			it.BlockedBackground = r.owners.Background(who)
		}
	}
}

// ownerKind judges every running owner of an item. The item is quittable only
// when each running owner is. The kind is "app" then; else it is the kind of the
// first running owner that cannot be quit: "path", "self", "background" or
// "other".
func (r *run) ownerKind(owners []string, first string) (bool, string) {
	stuck := ""
	for _, o := range owners {
		running, who, err := r.owners.Running([]string{o})
		if err != nil {
			return false, OwnerKindOther
		}
		if !running {
			continue
		}
		if !r.quittable(who) {
			stuck = who
			break
		}
	}
	if stuck == "" {
		if r.quittable(first) {
			return true, OwnerKindApp
		}
		stuck = first
	}
	l := strings.ToLower(stuck)
	switch {
	case strings.HasPrefix(stuck, "/"):
		return false, OwnerKindPath
	case l == "dev.koushamad.preen" || strings.HasPrefix(l, "dev.koushamad.preen."):
		return false, OwnerKindSelf
	case r.owners.Background != nil && r.owners.Background(stuck):
		return false, OwnerKindBackground
	}
	return false, OwnerKindOther
}

// quittable says whether a running owner is an app the window may quit: a
// bundle id (not a path), not Preen and not the Finder, with a known app.
func (r *run) quittable(who string) bool {
	if r.owners.App == nil || strings.HasPrefix(who, "/") {
		return false
	}
	l := strings.ToLower(who)
	if l == "dev.koushamad.preen" || strings.HasPrefix(l, "dev.koushamad.preen.") || l == "com.apple.finder" {
		return false
	}
	_, _, ok := r.owners.App(who)
	return ok
}

func (r *run) note(e catalogue.Entry, rel []string, reason string) {
	r.addNote(RuleNote{RuleID: e.ID, Path: r.relPath(rel), Reason: reason})
}

// relPath is the absolute path of components below the home. The components of
// an app bundle outside the home start with bundleMark and then name the whole
// path; see scanBundles.
func (r *run) relPath(rel []string) string {
	if len(rel) > 0 && rel[0] == bundleMark {
		return "/" + filepath.Join(rel[1:]...)
	}
	return filepath.Join(append([]string{r.plainHome}, rel...)...)
}

// addNote records a note once.
func (r *run) addNote(n RuleNote) {
	if r.notes[n] {
		return
	}
	r.notes[n] = true
	r.sess.note(n)
}

// scanEntry offers the items of one entry. Shallow patterns go first, so an
// item that covers another one of the same entry is found before the inner one.
func (r *run) scanEntry(e catalogue.Entry) error {
	if e.Found != nil {
		return nil // searched for together, in scanFound
	}
	if e.Source != "" {
		return r.scanSource(e)
	}
	r.kept = nil
	if e.KeepNewest {
		r.hold, r.held = true, nil
		defer r.releaseHeld()
	}
	if e.List != nil {
		return r.scanListed(e)
	}
	pats := append([]catalogue.Pattern(nil), e.Paths...)
	sort.SliceStable(pats, func(i, j int) bool {
		a, b := pats[i].Components(), pats[j].Components()
		if len(a) != len(b) {
			return len(a) < len(b)
		}
		return pats[i].String() < pats[j].String()
	})
	for _, p := range pats {
		if err := r.scanPattern(e, p); err != nil {
			return err
		}
	}
	return nil
}

// prefixLen returns how many leading components of a pattern are the rule's
// folder: those before the first wildcard, or all but the last when literal.
func prefixLen(comps []string) int {
	for i, c := range comps {
		if strings.Contains(c, "*") {
			return i
		}
	}
	return len(comps) - 1
}

func (r *run) scanPattern(e catalogue.Entry, p catalogue.Pattern) error {
	// The person's scan reads the home. An absolute pattern belongs to the root
	// engine; reading it as a path below ~ would scan the wrong place.
	if p.Absolute() {
		return fmt.Errorf("scanner: entry %q has the absolute pattern %s, which is not the person's", e.ID, p)
	}
	comps := p.Components()
	n := prefixLen(comps)
	if n < 1 {
		return nil // the catalogue never lets this happen; offer nothing
	}
	prefix, rest := comps[:n], comps[n:]
	root, dev, ok := r.openFolder(e, prefix, false)
	if !ok {
		return nil
	}
	defer root.Close()
	return r.walk(e, root, dev, append([]string(nil), prefix...), rest)
}

// openFolder opens the folder named by the components below the home, checks
// that its rule may look inside, and returns its device. When it cannot, it
// says why in a note and returns false. A folder that is not there gets a
// note only when notFound is set.
func (r *run) openFolder(e catalogue.Entry, prefix []string, notFound bool) (*fsx.Dir, uint64, bool) {
	return r.openFolderFor([]string{e.ID}, prefix, notFound)
}

// openFolderFor is openFolder for a source that files its notes under several
// rule ids: the app source reads one folder for two groups.
func (r *run) openFolderFor(rules []string, prefix []string, notFound bool) (*fsx.Dir, uint64, bool) {
	return r.openFolderWith(rules, prefix, notFound, r.ruleFolderAllowed)
}

// openFolderWith is openFolderFor with the test that vets the opened folder.
// Only openFolderFor and the one allowance of the applications module (see
// preferencesFolderAllowed) call it.
func (r *run) openFolderWith(rules []string, prefix []string, notFound bool, allowed func(path string) bool) (*fsx.Dir, uint64, bool) {
	note := func(reason string) {
		for _, id := range rules {
			r.addNote(RuleNote{RuleID: id, Path: filepath.Join(append([]string{r.plainHome}, prefix...)...), Reason: reason})
		}
	}
	root, err := fsx.OpenRoot(filepath.Join(append([]string{r.resolvedHome}, prefix...)...))
	if err != nil {
		switch {
		case errors.Is(err, fsx.ErrLink):
			note(ReasonLink)
		case errors.Is(err, fs.ErrNotExist), errors.Is(err, unix.ENOTDIR):
			if notFound {
				note(ReasonNotFound)
			}
		default:
			note(openReason(err))
		}
		return nil, 0, false
	}
	path, err := root.Path()
	if err != nil {
		root.Close()
		note(ReasonUnreadable)
		return nil, 0, false
	}
	if !allowed(path) {
		root.Close()
		note(ReasonProtected)
		return nil, 0, false
	}
	id, err := root.Identity()
	if err != nil {
		root.Close()
		note(ReasonUnreadable)
		return nil, 0, false
	}
	return root, id.Dev, true
}

// ruleFolderAllowed accepts a rule folder that is allowed, or that is refused
// only because it is, holds or sits above a protected path: its items are
// checked one by one.
func (r *run) ruleFolderAllowed(path string) bool {
	v := r.checker.CheckResolved(path)
	if v.Allowed {
		return true
	}
	switch v.Reason {
	case paths.ReasonRootEqual, paths.ReasonRootContains, paths.ReasonSubtreeContains:
		return true
	}
	return false
}

// match reports whether name fits one component of a pattern. Pattern keeps
// its component matcher private, so a one-component stand-in does the work.
func (r *run) match(comp, name string) bool {
	if !strings.Contains(comp, "*") {
		return strings.EqualFold(comp, name)
	}
	p, ok := r.comps[comp]
	if !ok {
		var err error
		if p, err = catalogue.Parse("~/x/" + comp); err != nil {
			return false
		}
		r.comps[comp] = p
	}
	return p.Match([]string{"x", name})
}

// walk matches the remaining pattern components below dir, which holds the
// path rel.
func (r *run) walk(e catalogue.Entry, dir *fsx.Dir, dev uint64, rel, rest []string) error {
	names, err := dir.Names()
	if err != nil {
		r.note(e, rel, openReason(err))
		return nil
	}
	for _, name := range names {
		if err := r.ctx.Err(); err != nil {
			return err
		}
		if !r.match(rest[0], name) {
			continue
		}
		nrel := append(append([]string(nil), rel...), name)
		if len(rest) == 1 {
			if c, ok := r.cat.Claim(nrel); !ok || c.ID != e.ID {
				continue
			}
			if err := r.offer(e, dir, dev, nrel); err != nil {
				return err
			}
			continue
		}
		id, _, err := dir.Lstat(name)
		if err != nil {
			continue
		}
		switch {
		case id.Type == unix.S_IFLNK:
			r.note(e, nrel, ReasonLink)
			continue
		case id.Type != unix.S_IFDIR:
			continue
		case id.Dev != dev:
			r.note(e, nrel, ReasonOtherDevice)
			continue
		}
		sub, err := dir.OpenDir(name)
		if err != nil {
			r.noteOpenError(e, nrel, err)
			continue
		}
		err = r.walk(e, sub, dev, nrel, rest[1:])
		sub.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

func (r *run) noteOpenError(e catalogue.Entry, rel []string, err error) {
	switch {
	case errors.Is(err, fsx.ErrLink):
		r.note(e, rel, ReasonLink)
	case errors.Is(err, fs.ErrNotExist):
	default:
		r.note(e, rel, openReason(err))
	}
}

// aboveExclude reports whether rel is a strict leading part of one of the
// entry's excludes.
func (r *run) aboveExclude(e catalogue.Entry, rel []string) bool {
	for _, x := range e.Excludes {
		xc := x.Components()
		if len(xc) <= len(rel) {
			continue
		}
		ok := true
		for i, name := range rel {
			if !r.match(xc[i], name) {
				ok = false
				break
			}
		}
		if ok {
			return true
		}
	}
	return false
}

func (r *run) excluded(e catalogue.Entry, rel []string) bool {
	for _, x := range e.Excludes {
		if x.Match(rel) {
			return true
		}
	}
	return false
}

// offer turns the claimed path rel (a name inside dir) into an item, or, for
// a folder that holds paths another rule owns, into its children.
func (r *run) offer(e catalogue.Entry, dir *fsx.Dir, dev uint64, rel []string) error {
	if err := r.ctx.Err(); err != nil {
		return err
	}
	name := rel[len(rel)-1]
	id, st, err := dir.Lstat(name)
	if err != nil {
		return nil // gone since the listing
	}
	if id.Type == unix.S_IFDIR && r.aboveExclude(e, rel) {
		sub, err := dir.OpenDir(name)
		if err != nil {
			r.noteOpenError(e, rel, err)
			return nil
		}
		defer sub.Close()
		children, err := sub.Names()
		if err != nil {
			r.note(e, rel, openReason(err))
			return nil
		}
		for _, c := range children {
			crel := append(append([]string(nil), rel...), c)
			if r.excluded(e, crel) {
				continue // left to its own rule
			}
			if err := r.offer(e, sub, dev, crel); err != nil {
				return err
			}
		}
		return nil
	}
	return r.item(e, dir, dev, rel, id, st)
}

func lowerKey(rel []string) []string {
	out := make([]string, len(rel))
	for i, c := range rel {
		out[i] = strings.ToLower(c)
	}
	return out
}

func (r *run) coveredByKept(key []string) bool {
	for _, k := range r.kept {
		if len(k) >= len(key) {
			continue
		}
		in := true
		for i := range k {
			if k[i] != key[i] {
				in = false
				break
			}
		}
		if in {
			return true
		}
	}
	return false
}

func (r *run) item(e catalogue.Entry, dir *fsx.Dir, dev uint64, rel []string, id fsx.Identity, st unix.Stat_t) error {
	return r.itemExt(e, dir, dev, rel, id, st, nil)
}

// itemExt is item for a thing a tool listed too: ext carries what the list
// said about it.
func (r *run) itemExt(e catalogue.Entry, dir *fsx.Dir, dev uint64, rel []string, id fsx.Identity, st unix.Stat_t, ext *listedExt) error {
	name := rel[len(rel)-1]
	key := lowerKey(rel)
	flat := strings.Join(key, "/")
	if r.seen[flat] || r.coveredByKept(key) {
		if ext != nil && r.seen[flat] {
			r.note(e, rel, ReasonDuplicate)
		}
		return nil
	}
	full := r.relPath(rel)
	if !r.itemPathAllowed(e, ext, rel, full) {
		return nil
	}
	if id.Dev != dev {
		r.note(e, rel, ReasonOtherDevice)
		return nil
	}
	mtime := time.Unix(int64(st.Mtim.Sec), int64(st.Mtim.Nsec))
	switch e.Kind {
	case catalogue.KindFile:
		if id.Type == unix.S_IFDIR || id.Type == unix.S_IFLNK {
			return nil
		}
	case catalogue.KindDir:
		if id.Type != unix.S_IFDIR {
			return nil
		}
	}
	if e.MinAgeDays > 0 {
		cutoff := r.sc.now().Add(-time.Duration(e.MinAgeDays) * 24 * time.Hour)
		if !mtime.Before(cutoff) {
			return nil
		}
	}
	if len(e.Requires) > 0 && !r.hasRequired(dir, name, id, e.Requires) {
		return nil
	}
	if e.Marker != "" && !r.hasMarker(dir, name, id, e.Marker) {
		return nil // not that kind of folder
	}
	var value string
	var command []string
	if e.Remove == catalogue.RemoveCommand {
		if ext != nil {
			value = ext.value
		}
		var err error
		if command, err = owner.CommandArgs(e, value); err != nil {
			r.note(e, rel, ReasonBadValue)
			return nil
		}
	}

	use, err := dir.Measure(r.ctx, name, paths.ProtectedName)
	if err != nil {
		if cerr := r.ctx.Err(); cerr != nil {
			return cerr
		}
		r.note(e, rel, ReasonUnreadable)
		return nil
	}
	// A folder's own time does not move when a file in it is written to, so
	// the age of a folder is that of its newest content.
	if e.MinAgeDays > 0 && id.Type == unix.S_IFDIR {
		cutoff := r.sc.now().Add(-time.Duration(e.MinAgeDays) * 24 * time.Hour)
		if use.Partial || !use.Newest.Before(cutoff) {
			return nil
		}
	}
	if use.Refused {
		r.note(e, rel, ReasonProtected)
		return nil
	}
	if err := r.ctx.Err(); err != nil {
		return err
	}
	// A source that wants quiet items offers only those whose newest change is
	// older than its cutoff and that were measured in full.
	if ext != nil && !ext.quietBefore.IsZero() {
		newest := use.Newest
		if mtime.After(newest) {
			newest = mtime
		}
		if use.Partial || !newest.Before(ext.quietBefore) {
			ext.heldBack = true
			return nil
		}
	}

	it := Item{
		ID: newID(), Session: r.sess.id, Path: full,
		RuleID: e.ID, Module: e.Module, Group: e.Group, Title: e.Title,
		Risk: e.Risk, Remove: e.Remove,
		SizeOnDisk: use.OnDisk, NominalSize: use.Nominal,
		Partial:  use.Partial,
		Owners:   owners(e, name),
		Identity: id,
		IsLink:   id.Type == unix.S_IFLNK,
		Value:    value,
		Command:  command,
	}
	if ext != nil {
		ext.apply(&it)
	}
	// A server that must run for its own command is expected to run.
	if !e.NeedsRunning {
		r.markBlocked(&it)
	}
	// The Trash is part of a clean: its group is preselected although its
	// entry is review. No other review entry is.
	it.Preselected = (e.Risk == catalogue.RiskSafe || e.Group == catalogue.GroupTrash) && !e.NoPreselect &&
		!it.Partial && it.Blocked == "" && !it.ToolRefuses
	switch id.Type {
	case unix.S_IFDIR:
		it.LastUsed = use.Newest
	case unix.S_IFLNK:
		it.LastUsed = mtime
	default:
		it.LastUsed = mtime
		if p, err := dir.Path(); err == nil {
			if t, ok := lastUsedLookup(filepath.Join(p, name)); ok {
				it.LastUsed = t
			}
		}
	}

	if ext != nil && ext.useMtime {
		it.LastUsed = mtime
	}
	if ext != nil && ext.app != nil {
		ext.app.finish(&it)
	}
	if ext != nil && !ext.lastUsed.IsZero() {
		it.LastUsed = ext.lastUsed
	}
	if ext != nil && ext.atLeast.After(it.LastUsed) {
		it.LastUsed = ext.atLeast
	}
	// An item that was in use lately is listed, and left unselected.
	if ext != nil && ext.idle > 0 && it.Preselected {
		if it.LastUsed.IsZero() || !it.LastUsed.Before(r.sc.now().Add(-ext.idle)) {
			it.Preselected = false
		}
	}

	r.seen[flat] = true
	r.kept = append(r.kept, key)
	r.offerItem(it)
	return nil
}

// offerItem adds a finished item to the session and emits it, or holds it
// back while the entry that found it is still being scanned.
func (r *run) offerItem(it Item) {
	if r.hold {
		r.held = append(r.held, it)
		return
	}
	r.sess.add(it)
	if r.onItem != nil {
		r.onItem(it)
	}
	if r.emit != nil {
		r.emit(it.clone())
	}
}

// hasRequired reports whether every required name exists inside the item,
// checked through handles. Anything unclear counts as missing.
func (r *run) hasRequired(dir *fsx.Dir, name string, id fsx.Identity, requires []string) bool {
	if id.Type != unix.S_IFDIR {
		return false
	}
	sub, err := dir.OpenDir(name)
	if err != nil {
		return false
	}
	defer sub.Close()
	for _, q := range requires {
		if !existsBelow(sub, strings.Split(q, "/")) {
			return false
		}
	}
	return true
}

// hasMarker reports whether the folder holds the marker directly inside it:
// the name itself, or one name that fits a pattern with a *.
func (r *run) hasMarker(dir *fsx.Dir, name string, id fsx.Identity, marker string) bool {
	if id.Type != unix.S_IFDIR {
		return false
	}
	sub, err := dir.OpenDir(name)
	if err != nil {
		return false
	}
	defer sub.Close()
	if !strings.Contains(marker, "*") {
		_, _, err := sub.Lstat(marker)
		return err == nil
	}
	names, err := sub.Names()
	if err != nil {
		return false
	}
	for _, n := range names {
		if r.match(marker, n) {
			return true
		}
	}
	return false
}

func existsBelow(d *fsx.Dir, parts []string) bool {
	id, _, err := d.Lstat(parts[0])
	if err != nil {
		return false
	}
	if len(parts) == 1 {
		return true
	}
	if id.Type != unix.S_IFDIR {
		return false
	}
	sub, err := d.OpenDir(parts[0])
	if err != nil {
		return false
	}
	defer sub.Close()
	return existsBelow(sub, parts[1:])
}

var bundleLike = regexp.MustCompile(`^[A-Za-z0-9_-]+(\.[A-Za-z0-9_-]+)+$`)

// owners returns the entry's owners. An entry with none gets the item's own
// name as owner when that name looks like a bundle id.
func owners(e catalogue.Entry, name string) []string {
	out := append([]string(nil), e.Owners...)
	// An entry that needs its owner running names it itself: a guess from a
	// folder name would turn a block into a pass.
	if len(out) == 0 && !e.NeedsRunning && bundleLike.MatchString(name) {
		out = append(out, name)
	}
	return out
}
