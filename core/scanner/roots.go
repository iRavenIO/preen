package scanner

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/fsx"
)

// Limits of the search for project build folders.
const (
	// maxRootDepth is how many levels below a search folder a build folder may
	// sit.
	maxRootDepth = 8
	// buildIdleDays is how long a project must have gone unused for its build
	// folders to be preselected.
	buildIdleDays = 7
)

// maxRootFolders and maxRootEntries are how many folders and how many names
// the search of one search folder looks at before it stops. Variables so that
// a test can lower them.
var (
	maxRootFolders = 200000
	maxRootEntries = 5000000
)

// lockfiles are the files that show a project's packages were last fetched or
// changed. Their date counts as use of the project.
var lockfiles = []string{
	"package-lock.json", "yarn.lock", "pnpm-lock.yaml", "Cargo.lock",
	"Package.resolved", "uv.lock", "poetry.lock",
	"bun.lock", "bun.lockb", "Pipfile.lock", "Podfile.lock", "gradle.lockfile",
}

var (
	errWalkCap   = errors.New("scanner: search folder cap")
	errWalkNames = errors.New("scanner: search folder name cap")
)

// rootWalk is the state of the search of one search folder.
type rootWalk struct {
	entries  []catalogue.Entry
	first    catalogue.Entry // the entry that root-level notes are filed under
	hidden   map[string]bool // hidden names some entry looks for, as written
	root     string          // the search folder, as stored
	count    int
	depthHit bool
	names    int
}

// scanFound searches the folders the person named for the folders that the
// scanned entries with a found_in_roots source look for.
func (r *run) scanFound(entries []catalogue.Entry) error {
	var mods []string
	by := map[string][]catalogue.Entry{}
	for _, e := range entries {
		if e.Found == nil {
			continue
		}
		if _, ok := by[e.Module]; !ok {
			mods = append(mods, e.Module)
		}
		by[e.Module] = append(by[e.Module], e)
	}
	r.kept = nil
	for _, m := range mods {
		es := by[m]
		var roots []string
		if r.sc.Roots != nil {
			var err error
			if roots, err = r.sc.Roots(m); err != nil {
				r.addNote(RuleNote{RuleID: es[0].ID, Reason: ReasonUnreadable, Detail: shorten(err.Error())})
				continue
			}
		}
		if len(roots) == 0 {
			// One note for each group of the module that has such entries.
			for _, e := range es {
				r.addNote(RuleNote{RuleID: e.Group, Reason: ReasonNoRoots,
					Detail: "no folder was named to search; add one with preen roots add"})
			}
			continue
		}
		w := &rootWalk{entries: es, first: es[0], hidden: map[string]bool{}}
		for _, e := range es {
			for _, n := range e.Found.Names {
				if strings.HasPrefix(n, ".") {
					w.hidden[n] = true
				}
			}
		}
		for _, root := range roots {
			if err := r.ctx.Err(); err != nil {
				return err
			}
			if err := r.scanRoot(w, root); err != nil {
				return err
			}
		}
	}
	return nil
}

// resolvedPath joins components below the home onto the resolved home.
func (r *run) resolvedPath(rel []string) string {
	return filepath.Join(append([]string{r.resolvedHome}, rel...)...)
}

// scanRoot searches one search folder.
func (r *run) scanRoot(w *rootWalk, root string) error {
	w.root, w.count, w.names, w.depthHit = root, 0, 0, false
	e := w.first
	var rel []string
	if !r.isHome(root) {
		// The rules of a stored folder are applied again here, whatever the
		// file said: clean, inside the home, and not a place the search never
		// goes to.
		var ok bool
		if filepath.Clean(root) != root {
			r.addNote(RuleNote{RuleID: e.ID, Path: root, Reason: ReasonProtected, Detail: "not a clean path"})
			return nil
		}
		if rel, ok = r.homeRel(root); !ok {
			r.addNote(RuleNote{RuleID: e.ID, Path: root, Reason: ReasonProtected, Detail: "outside the home folder"})
			return nil
		}
		if !catalogue.FoundRootOK(rel) || !r.ruleFolderAllowed(r.resolvedPath(rel)) {
			r.note(e, rel, ReasonProtected)
			return nil
		}
	}
	dir, dev, ok := r.openFolder(e, rel, true)
	if !ok {
		return nil
	}
	defer dir.Close()
	if isBundle(dir) {
		r.note(e, rel, ReasonProtected)
		return nil
	}
	err := r.walkRoot(w, dir, dev, rel, 0)
	if errors.Is(err, errWalkCap) {
		r.addNote(RuleNote{RuleID: e.ID, Path: root, Reason: ReasonWalkCap,
			Detail: fmt.Sprintf("stopped after %d folders", maxRootFolders)})
		return nil
	}
	if errors.Is(err, errWalkNames) {
		r.addNote(RuleNote{RuleID: e.ID, Path: root, Reason: ReasonWalkCap,
			Detail: fmt.Sprintf("stopped after %d entries", maxRootEntries)})
		return nil
	}
	if err == nil && w.depthHit {
		r.addNote(RuleNote{RuleID: e.ID, Path: root, Reason: ReasonDepthLimit,
			Detail: fmt.Sprintf("folders deeper than %d levels were not searched", maxRootDepth)})
	}
	return err
}

// walkRoot looks at the folder dir, which holds the home-relative path rel and
// sits depth levels below the search folder.
func (r *run) walkRoot(w *rootWalk, dir *fsx.Dir, dev uint64, rel []string, depth int) error {
	if w.count++; w.count > maxRootFolders {
		return errWalkCap
	}
	names, err := dir.Names()
	if err != nil {
		r.note(w.first, rel, openReason(err))
		return nil
	}
	if w.names += len(names); w.names > maxRootEntries {
		return errWalkNames
	}
	for _, name := range names {
		if err := r.ctx.Err(); err != nil {
			return err
		}
		id, st, err := dir.Lstat(name)
		if err != nil {
			continue
		}
		var matches []catalogue.Entry
		for _, e := range w.entries {
			if e.Found.MatchName(name) {
				matches = append(matches, e)
			}
		}
		crel := append(append([]string(nil), rel...), name)
		if id.Type == unix.S_IFLNK {
			if len(matches) > 0 {
				r.note(matches[0], crel, ReasonLink)
			}
			continue
		}
		if id.Type != unix.S_IFDIR {
			continue
		}
		if strings.HasPrefix(name, ".") && !w.hidden[name] {
			continue
		}
		if len(crel) == 1 && (strings.EqualFold(name, "Library") || strings.EqualFold(name, "Applications")) {
			continue
		}
		// What is inside a program belongs to it. A folder is opened only after
		// it is known to be on this disk and one the search may look into.
		if catalogue.BundleName(name) {
			continue
		}
		if id.Dev != dev {
			r.note(w.first, crel, ReasonOtherDevice)
			continue
		}
		if !r.ruleFolderAllowed(r.resolvedPath(crel)) {
			r.note(w.first, crel, ReasonProtected)
			continue
		}
		if isBundleBelow(dir, name) {
			continue
		}
		if len(matches) > 0 {
			found, err := r.offerBuild(w, dir, dev, names, crel, id, st, matches)
			if err != nil {
				return err
			}
			if found {
				continue // never enter a build folder
			}
			// A hidden folder is entered only when an entry names it as
			// something to look for, and this one was not that.
			if strings.HasPrefix(name, ".") || name == "node_modules" {
				continue
			}
		}
		if depth+1 >= maxRootDepth {
			w.depthHit = true
			continue
		}
		sub, err := dir.OpenDir(name)
		if err != nil {
			r.noteOpenError(w.first, crel, err)
			continue
		}
		err = r.walkRoot(w, sub, dev, crel, depth+1)
		sub.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

// claimed reports whether another rule owns the path, or a folder above it.
func (r *run) claimed(rel []string) bool {
	for n := 1; n <= len(rel); n++ {
		if _, ok := r.cat.Claim(rel[:n]); ok {
			return true
		}
	}
	return false
}

// offerBuild decides whether the folder crel is a build folder of one of the
// matching entries, by its marker, and offers it. It returns true when it is
// one, offered or not: such a folder is never entered.
func (r *run) offerBuild(w *rootWalk, dir *fsx.Dir, dev uint64, siblings, crel []string, id fsx.Identity, st unix.Stat_t, matches []catalogue.Entry) (bool, error) {
	name := crel[len(crel)-1]
	var e catalogue.Entry
	var markerTime time.Time
	found := false
	for _, m := range matches {
		t, ok := r.markerTime(dir, name, siblings, m)
		if ok {
			e, markerTime, found = m, t, true
			break
		}
	}
	if !found {
		return false, nil
	}
	// A project that is itself called build or target has its own marker, or a
	// repository, at the top of the folder: that is a project, not output.
	if r.looksLikeProject(dir, name, e) {
		return false, nil
	}
	if e.Found.Inside != "" && r.holdsOwnFiles(dir, name) {
		r.addNote(RuleNote{RuleID: e.ID, Path: r.relPath(crel), Reason: ReasonProtected,
			Detail: "it holds files that are not part of the environment"})
		return false, nil
	}
	if !catalogue.FoundPathOK(crel) {
		return true, nil
	}
	if r.seen[strings.Join(lowerKey(crel), "/")] || r.claimed(crel) {
		return true, nil
	}
	project := filepath.Base(r.plainHome)
	if len(crel) > 1 {
		project = crel[len(crel)-2]
	}
	atLeast := markerTime
	for _, lf := range lockfiles {
		if _, lst, err := dir.Lstat(lf); err == nil {
			if t := mtimeOf(lst); t.After(atLeast) {
				atLeast = t
			}
		}
	}
	if t := mtimeOf(st); t.After(atLeast) {
		atLeast = t
	}
	ext := &listedExt{
		label:   project,
		title:   project + " build folder",
		atLeast: atLeast,
		idle:    buildIdleDays * 24 * time.Hour,
	}
	return true, r.itemExt(e, dir, dev, crel, id, st, ext)
}

func mtimeOf(st unix.Stat_t) time.Time {
	return time.Unix(int64(st.Mtim.Sec), int64(st.Mtim.Nsec))
}

// markerTime says whether the entry's marker is there for the folder name,
// and gives the newest modification time of the markers found. A marker next
// to the folder is one of the folder's siblings; one inside it is looked for
// through a handle that follows no link. A marker is a regular file, except
// the *.xcodeproj and *.xcworkspace forms, which are real folders. A link is
// no marker.
func (r *run) markerTime(dir *fsx.Dir, name string, siblings []string, e catalogue.Entry) (time.Time, bool) {
	var newest time.Time
	ok := false
	if e.Found.Inside != "" {
		sub, err := dir.OpenDir(name)
		if err != nil {
			return time.Time{}, false
		}
		defer sub.Close()
		id, st, err := sub.Lstat(e.Found.Inside)
		if err != nil || id.Type != unix.S_IFREG {
			return time.Time{}, false
		}
		return mtimeOf(st), true
	}
	for _, s := range siblings {
		if !e.Found.MatchMarker(s) {
			continue
		}
		id, st, err := dir.Lstat(s)
		if err != nil || id.Type != markerType(e.Found, s) {
			continue
		}
		ok = true
		if t := mtimeOf(st); t.After(newest) {
			newest = t
		}
	}
	return newest, ok
}

// markerType is the kind of thing the marker called name must be.
func markerType(f *catalogue.FoundRef, name string) uint32 {
	for _, m := range f.Beside {
		if strings.HasPrefix(m, "*") {
			suf := m[1:]
			if len(name) > len(suf) && strings.EqualFold(name[len(name)-len(suf):], suf) {
				return unix.S_IFDIR
			}
		}
	}
	return unix.S_IFREG
}

// looksLikeProject reports whether the folder holds a repository or one of its
// entry's own markers at its top level.
func (r *run) looksLikeProject(dir *fsx.Dir, name string, e catalogue.Entry) bool {
	sub, err := dir.OpenDir(name)
	if err != nil {
		return true // cannot look, so do not offer
	}
	defer sub.Close()
	names, err := sub.Names()
	if err != nil {
		return true
	}
	for _, n := range names {
		if n == ".git" || (e.Found.Inside == "" && e.Found.MatchMarker(n)) {
			return true
		}
	}
	return false
}

// environmentNames are the names that venv, virtualenv, uv and pip put at the
// top of a Python environment.
var environmentNames = map[string]bool{
	"bin": true, "include": true, "lib": true, "lib64": true, "share": true,
	"etc": true, "man": true, "pyvenv.cfg": true, ".gitignore": true,
	".lock": true, ".DS_Store": true, "CACHEDIR.TAG": true,
	"pip-selfcheck.json": true,
}

// holdsOwnFiles reports whether an environment holds, at its top, a name the
// tools do not put there: work of the person, such as a script or the source
// checkouts in src.
func (r *run) holdsOwnFiles(dir *fsx.Dir, name string) bool {
	sub, err := dir.OpenDir(name)
	if err != nil {
		return true // cannot look, so do not offer
	}
	defer sub.Close()
	names, err := sub.Names()
	if err != nil {
		return true
	}
	return slices.ContainsFunc(names, func(n string) bool { return !environmentNames[n] })
}

// isBundle reports whether the folder is an app bundle that lost its suffix:
// it holds Contents/Info.plist as a regular file. Nothing is followed. A
// folder that cannot be looked into counts as no bundle, since the walk could
// not look into it either.
func isBundle(d *fsx.Dir) bool {
	id, _, err := d.Lstat("Contents")
	if err != nil || id.Type != unix.S_IFDIR {
		return false
	}
	c, err := d.OpenDir("Contents")
	if err != nil {
		return false
	}
	defer c.Close()
	id, _, err = c.Lstat("Info.plist")
	return err == nil && id.Type == unix.S_IFREG
}

// isBundleBelow is isBundle for the folder called name inside d.
func isBundleBelow(d *fsx.Dir, name string) bool {
	sub, err := d.OpenDir(name)
	if err != nil {
		return false
	}
	defer sub.Close()
	return isBundle(sub)
}
