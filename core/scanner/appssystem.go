package scanner

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/apps"
	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/fsx"
	"github.com/iRavenIO/preen/core/paths"
	"github.com/iRavenIO/preen/core/root"
)

// maxSystemPlist is the most of a launch daemon's plist that is read for its
// Label. It is the limit the root engine reads with.
const maxSystemPlist = 1 << 20

// SystemEntryFolder says which of the four folders under /Library a path is a
// direct entry of. The test is on the path string alone, through
// paths.SystemPath, so it is the same in a release build and below a fake
// system root. ok is false for any other path.
func SystemEntryFolder(path string) (folder string, ok bool) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || strings.IndexByte(path, 0) >= 0 {
		return "", false
	}
	dir, base := filepath.Split(path)
	dir = filepath.Clean(dir)
	if base == "" || base == "." || base == ".." {
		return "", false
	}
	for _, f := range root.SystemFolders() {
		plain, err := paths.SystemPath(f)
		if err == nil && plain == dir {
			return f, true
		}
	}
	return "", false
}

// IsSystemEntry reports whether a path is a direct entry of one of the four
// folders under /Library.
func IsSystemEntry(path string) bool {
	_, ok := SystemEntryFolder(path)
	return ok
}

// systemWords says in a few words what kind of file an entry of the folder is.
func systemWords(folder string) string {
	switch folder {
	case root.DaemonFolder:
		return "a launch daemon"
	case root.AgentFolder:
		return "a launch agent"
	case root.HelperFolder:
		return "a privileged helper tool"
	case root.SupportFolder:
		return "a support folder for all users"
	}
	return "a file for all users"
}

// systemCandidates lists the ids an entry's name may be named by, the longest
// first: the whole name without its suffix, then each leading part that ends
// at a dot. An entry that cannot be named by an id in the folder has none.
func systemCandidates(folder, name string) []string {
	stem := name
	if folder == root.DaemonFolder || folder == root.AgentFolder {
		if !strings.HasSuffix(name, ".plist") {
			return nil
		}
		stem = strings.TrimSuffix(name, ".plist")
	}
	out := []string{stem}
	for i := len(stem) - 1; i > 0; i-- {
		if stem[i] == '.' {
			out = append(out, stem[:i])
		}
	}
	return out
}

// systemEntry is one entry of a folder under /Library that is to be offered:
// whose it is, by which id, and the handle of its folder.
type systemEntry struct {
	folder, name, id string
	typ              uint32
	pos              int // position of the installed app in the index, -1 for a leftover
	dir              *fsx.Dir
	dev              uint64
	plain            string // the folder as the person sees it
}

// physicalSystemFolder gives the folder below the resolved system root, the
// form that is opened.
func physicalSystemFolder(plain string) (string, error) {
	rootPath, err := paths.SystemRoot()
	if err != nil {
		return "", err
	}
	res, err := filepath.EvalSymlinks(rootPath)
	if err != nil {
		return "", err
	}
	return filepath.Join(res, strings.TrimPrefix(plain, rootPath)), nil
}

// systemByID maps every id an installed app carries (its own and its nested
// ones, which hold the keys of its privileged helpers and the labels of its
// jobs) to the positions of the apps in the list.
func systemByID(list []apps.App) map[string][]int {
	byID := map[string][]int{}
	for pos, a := range list {
		for _, id := range append([]string{a.BundleID}, a.NestedIDs...) {
			if id == "" {
				continue
			}
			dup := false
			for _, p := range byID[id] {
				dup = dup || p == pos
			}
			if !dup {
				byID[id] = append(byID[id], pos)
			}
		}
	}
	return byID
}

// sysKind is what a name in one of the four folders turned out to be.
type sysKind int

const (
	sysNone     sysKind = iota // not an app's file, or an app's that is never offered
	sysShared                  // the id belongs to more than one installed app
	sysApp                     // named by the id of exactly one installed app
	sysLeftover                // named by an id that no installed app has
)

// sysClass is the answer of classifySystemName.
type sysClass struct {
	kind sysKind
	id   string // the id the name carries
	pos  int    // the installed app, for sysApp
}

// classifySystemName applies the rules for the name of one entry of a
// folder under /Library: the forms of an id (the name without its suffix, then
// each leading part at a dot), an id that exactly one installed app carries, and
// for an id no app carries the rules of a leftover that need no look at the
// disk. It is the one place these rules are written for the person's scan and
// the root scan.
func classifySystemName(cat *catalogue.Catalogue, ix *apps.Index, list []apps.App, byID map[string][]int, folder, name string) sysClass {
	cands := systemCandidates(folder, name)
	if len(cands) == 0 {
		return sysClass{}
	}
	var matched []string
	owners := map[int]bool{}
	for _, c := range cands {
		if ps, ok := byID[c]; ok && root.NameFits(folder, c, name) {
			matched = append(matched, c)
			for _, p := range ps {
				owners[p] = true
			}
		}
	}
	if len(matched) > 0 {
		if len(owners) > 1 {
			return sysClass{kind: sysShared}
		}
		var pos int
		for p := range owners {
			pos = p
		}
		a := list[pos]
		if a.System || a.BundleID == "" || apps.IsAppleID(a.BundleID) {
			return sysClass{}
		}
		for _, c := range matched {
			if why, _ := root.CheckID(cat, c); why == "" {
				return sysClass{kind: sysApp, id: c, pos: pos}
			}
		}
		return sysClass{}
	}
	// Not an installed app's: a leftover when the id says so.
	id := cands[0]
	if why, _ := root.CheckID(cat, id); why != "" || !root.NameFits(folder, id, name) {
		return sysClass{}
	}
	if ix.Installed(id) {
		return sysClass{}
	}
	if _, owned := ix.HasPrefixOwner(id); owned || ix.IsPrefixOfInstalled(id) {
		return sysClass{}
	}
	return sysClass{kind: sysLeftover, id: id, pos: -1}
}

// holdBook counts the files held back, with the reason, for one note each.
type holdBook struct {
	held     map[string]int
	examples map[string][]string
	order    []string
}

func (h *holdBook) hold(why, example string) {
	if h.held == nil {
		h.held, h.examples = map[string]int{}, map[string][]string{}
	}
	if h.held[why] == 0 {
		h.order = append(h.order, why)
	}
	h.held[why]++
	if example != "" && len(h.examples[why]) < maxNamedSystem {
		h.examples[why] = append(h.examples[why], example)
	}
}

func (h *holdBook) flush(r *run) {
	sort.SliceStable(h.order, func(i, j int) bool { return h.order[i] < h.order[j] })
	for _, why := range h.order {
		detail := fmt.Sprintf("%d files under /Library held back: %s", h.held[why], why)
		if ex := h.examples[why]; len(ex) > 0 {
			detail += " (" + strings.Join(ex, "; ") + ")"
		}
		r.addNote(RuleNote{RuleID: RuleLeftover, Reason: ReasonSystemHeld, Detail: shorten(detail)})
	}
}

// sysFolder is one of the four folders, open and listed.
type sysFolder struct {
	folder, plain string
	dir           *fsx.Dir
	dev           uint64
	listed        []fsx.Entry
}

// openSystemFolders opens and lists each of the four folders through a handle,
// with no link followed, one level deep. A folder that is missing is skipped
// without a word; a link or a folder that cannot be read has a note. The caller
// closes the handles.
func (r *run) openSystemFolders() (out []*sysFolder, closeAll func(), err error) {
	closeAll = func() {
		for _, f := range out {
			f.dir.Close()
		}
	}
	for _, folder := range root.SystemFolders() {
		if err := r.ctx.Err(); err != nil {
			return out, closeAll, err
		}
		plain, perr := paths.SystemPath(folder)
		if perr != nil {
			return out, closeAll, nil // no system root: nothing under /Library can be looked at
		}
		phys, perr := physicalSystemFolder(plain)
		if perr != nil {
			r.addNote(RuleNote{RuleID: RulePart, Path: plain, Reason: ReasonUnreadable})
			continue
		}
		dir, oerr := fsx.OpenRoot(phys)
		if oerr == nil {
			if got, perr := dir.Path(); perr != nil || got != phys {
				dir.Close()
				oerr = errors.New("moved")
			}
		}
		if oerr != nil {
			switch {
			case errors.Is(oerr, fs.ErrNotExist):
			case errors.Is(oerr, fsx.ErrLink):
				r.addNote(RuleNote{RuleID: RulePart, Path: plain, Reason: ReasonLink})
			default:
				r.addNote(RuleNote{RuleID: RulePart, Path: plain, Reason: openReason(oerr)})
			}
			continue
		}
		ident, ierr := dir.Identity()
		if ierr != nil {
			dir.Close()
			r.addNote(RuleNote{RuleID: RulePart, Path: plain, Reason: openReason(ierr)})
			continue
		}
		listed, lerr := dir.List()
		if lerr != nil {
			dir.Close()
			r.addNote(RuleNote{RuleID: RulePart, Path: plain, Reason: openReason(lerr)})
			continue
		}
		out = append(out, &sysFolder{folder: folder, plain: plain, dir: dir, dev: ident.Dev, listed: listed})
	}
	return out, closeAll, nil
}

// vetSystemEntry makes the checks on one entry that was named by an id, after
// the listing: it must still be what was listed, a plist file in the two launch
// folders, not a link, a launch daemon's Label must be its file name, and a file
// of an app that is gone must pass the evidence checks the root engine makes
// that need no root. ok is false when the entry is not to be offered; a reason
// worth a note is counted in book.
func vetSystemEntry(dir *fsx.Dir, folder, name string, listedType uint32, leftover bool, now time.Time, book *holdBook) (id fsx.Identity, st unix.Stat_t, ok bool) {
	id, st, err := dir.Lstat(name)
	if err != nil {
		return id, st, false // gone since the listing
	}
	kind := id.Type
	switch {
	case kind == unix.S_IFLNK:
		book.hold("it is a link", "")
		return id, st, false
	case kind != listedType:
		return id, st, false // changed since the listing
	case (folder == root.DaemonFolder || folder == root.AgentFolder) && kind != unix.S_IFREG:
		book.hold("it is not a property list file", "")
		return id, st, false
	case kind != unix.S_IFREG && kind != unix.S_IFDIR:
		return id, st, false
	}
	if folder == root.DaemonFolder {
		if why := daemonLabelProblem(dir, name); why != "" {
			book.hold(why, "")
			return id, st, false
		}
	}
	if leftover {
		if reason, detail := root.CheckEvidence(folder, name, now); reason != "" {
			if !strings.HasPrefix(detail, name) {
				detail = name + ": " + detail
			}
			book.hold(evidenceWords(reason), plainText(detail))
			return id, st, false
		}
	}
	return id, st, true
}

// scanSystem offers the files of apps under /Library as items that this
// program lists and never removes: each of the four folders is listed one
// level deep, through a handle, with no link followed. An entry named by the
// id of exactly one installed app is offered under that app. An entry named by
// an id that no installed app has is offered as a leftover, when the id passes
// the rules the root engine applies and the list of installed apps is
// complete. What is held back is counted in notes. A name that is
// protected, that belongs to macOS or that names no app is left out without a
// note.
func (r *run) scanSystem(ix *apps.Index, list []apps.App) error {
	byID := systemByID(list)
	var entries []*systemEntry
	var book holdBook
	leftoverCandidates := 0

	folders, closeAll, err := r.openSystemFolders()
	defer closeAll()
	if err != nil {
		return err
	}
	for _, f := range folders {
		for _, en := range f.listed {
			if err := r.ctx.Err(); err != nil {
				return err
			}
			cl := classifySystemName(r.cat, ix, list, byID, f.folder, en.Name)
			base := systemEntry{folder: f.folder, name: en.Name, typ: en.Type, dir: f.dir, dev: f.dev, plain: f.plain}
			switch cl.kind {
			case sysShared:
				book.hold("the id belongs to more than one installed app", "")
			case sysApp, sysLeftover:
				e := base
				e.id, e.pos = cl.id, cl.pos
				entries = append(entries, &e)
				if cl.kind == sysLeftover {
					leftoverCandidates++
				}
			}
		}
	}

	// The list of installed apps is read after the last lookup: a failure met
	// by any lookup turns every leftover into a held back one.
	incomplete := len(ix.Incomplete()) > 0
	if incomplete && leftoverCandidates > 0 {
		r.addNote(RuleNote{RuleID: RuleLeftover, Reason: ReasonIndexIncomplete,
			Detail: fmt.Sprintf("%d files of removed apps under /Library are not offered", leftoverCandidates)})
	}

	for _, e := range entries {
		if err := r.ctx.Err(); err != nil {
			return err
		}
		if e.pos < 0 && incomplete {
			continue
		}
		id, st, ok := vetSystemEntry(e.dir, e.folder, e.name, e.typ, e.pos < 0, r.sc.now(), &book)
		if !ok {
			continue
		}
		kind := id.Type
		f := &appFields{
			part: PartSystem, blocked: BlockedNeedsAdmin, blockedBy: systemWords(e.folder),
		}
		rule, group := RuleLeftover, GroupLeftovers
		if e.pos >= 0 {
			a := list[e.pos]
			rule, group = RulePart, GroupInstalledApps
			f.key, f.app, f.name, f.match = appKey(r.sess.id, e.pos), a.BundleID, appName(a), apps.MatchID
		} else {
			f.app, f.name = e.id, e.id
		}
		full := filepath.Join(e.plain, e.name)
		rel := append([]string{bundleMark}, strings.Split(strings.TrimPrefix(full, "/"), "/")...)
		ent := appEntry(rule, group, e.name, catalogue.RiskNeverAuto, kind)
		ext := &listedExt{label: f.name, owners: []string{e.id}, app: f}
		if err := r.itemExt(ent, e.dir, e.dev, rel, id, st, ext); err != nil {
			return err
		}
	}
	book.flush(r)
	return nil
}

// plainText makes text that came from disk safe to show, as plainName does,
// and cuts it at 150 characters.
func plainText(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Zl, r) || unicode.Is(unicode.Zp, r) {
			return '?'
		}
		return r
	}, s)
	if rs := []rune(s); len(rs) > 150 {
		s = string(rs[:150]) + "..."
	}
	return s
}

// maxNamedSystem is how many held back files a note names.
const maxNamedSystem = 3

// evidenceWords words the reason a file of a gone app failed an evidence check.
func evidenceWords(reason string) string {
	switch reason {
	case root.ReasonProgramPresent, root.ReasonHelperInUse:
		return "still in use"
	case root.ReasonTooRecent:
		return "changed in the last 30 days"
	}
	return "could not be checked"
}

// daemonLabelProblem says why a launch daemon's plist is not offered: the root
// engine moves it only when its own Label is its file name. It returns "" when
// the plist can be read and the Label is the file name.
func daemonLabelProblem(dir *fsx.Dir, name string) string {
	f, err := dir.OpenFile(name)
	if err != nil {
		return "the property list cannot be read"
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxSystemPlist+1))
	if err != nil || len(data) > maxSystemPlist {
		return "the property list cannot be read"
	}
	label, err := apps.ParseStringKey(data, "Label", name)
	if err != nil {
		return "the property list has no readable Label"
	}
	if label != strings.TrimSuffix(name, ".plist") {
		return "the Label of the property list is not its file name"
	}
	return ""
}
