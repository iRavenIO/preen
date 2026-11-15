package scanner

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"
	"unicode"

	"golang.org/x/sys/unix"

	"gitlab.com/koushamad/preen/core/apps"
	"gitlab.com/koushamad/preen/core/catalogue"
	"gitlab.com/koushamad/preen/core/fsx"
	"gitlab.com/koushamad/preen/core/paths"
	"gitlab.com/koushamad/preen/core/root"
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

// scanSystem offers the files of apps under /Library as items that this
// program lists and never removes: each of the four folders is listed one
// level deep, through a handle, with no link followed. An entry named by the
// id of exactly one installed app is offered under that app. An entry named by
// an id that no installed app has is offered as a leftover, when the id passes
// the rules the root engine applies and the list of installed apps is
// complete. Everything else that looked like a file of an app is counted in
// notes, so that nothing is hidden.
func (r *run) scanSystem(ix *apps.Index, list []apps.App) error {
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

	var entries []*systemEntry
	var handles []*fsx.Dir
	defer func() {
		for _, d := range handles {
			d.Close()
		}
	}()
	held := map[string]int{}
	examples := map[string][]string{}
	var heldOrder []string
	hold := func(why, example string) {
		if held[why] == 0 {
			heldOrder = append(heldOrder, why)
		}
		held[why]++
		if example != "" && len(examples[why]) < maxNamedSystem {
			examples[why] = append(examples[why], example)
		}
	}
	leftoverCandidates := 0

	for _, folder := range root.SystemFolders() {
		if err := r.ctx.Err(); err != nil {
			return err
		}
		plain, err := paths.SystemPath(folder)
		if err != nil {
			return nil // no system root: nothing under /Library can be looked at
		}
		phys, err := physicalSystemFolder(plain)
		if err != nil {
			return nil
		}
		dir, err := fsx.OpenRoot(phys)
		if err == nil {
			if got, perr := dir.Path(); perr != nil || got != phys {
				dir.Close()
				err = errors.New("moved")
			}
		}
		if err != nil {
			switch {
			case errors.Is(err, fs.ErrNotExist):
			case errors.Is(err, fsx.ErrLink):
				r.addNote(RuleNote{RuleID: RulePart, Path: plain, Reason: ReasonLink})
			default:
				r.addNote(RuleNote{RuleID: RulePart, Path: plain, Reason: openReason(err)})
			}
			continue
		}
		handles = append(handles, dir)
		ident, err := dir.Identity()
		if err != nil {
			continue
		}
		listed, err := dir.List()
		if err != nil {
			r.addNote(RuleNote{RuleID: RulePart, Path: plain, Reason: openReason(err)})
			continue
		}
		for _, en := range listed {
			if err := r.ctx.Err(); err != nil {
				return err
			}
			cands := systemCandidates(folder, en.Name)
			if len(cands) == 0 {
				continue
			}
			base := systemEntry{folder: folder, name: en.Name, typ: en.Type, dir: dir, dev: ident.Dev, plain: plain}

			// Named by the id of an installed app?
			var matched []string
			owners := map[int]bool{}
			for _, c := range cands {
				if ps, ok := byID[c]; ok && root.NameFits(folder, c, en.Name) {
					matched = append(matched, c)
					for _, p := range ps {
						owners[p] = true
					}
				}
			}
			if len(matched) > 0 {
				if len(owners) > 1 {
					hold("the id belongs to more than one installed app", "")
					continue
				}
				var pos int
				for p := range owners {
					pos = p
				}
				a := list[pos]
				if a.System || a.BundleID == "" || apps.IsAppleID(a.BundleID) {
					continue
				}
				for _, c := range matched {
					if why, _ := root.CheckID(r.cat, c); why == "" {
						e := base
						e.id, e.pos = c, pos
						entries = append(entries, &e)
						break
					}
				}
				continue
			}

			// Not an installed app's: a leftover when the id says so.
			id := cands[0]
			if why, _ := root.CheckID(r.cat, id); why != "" || !root.NameFits(folder, id, en.Name) {
				continue
			}
			if ix.Installed(id) {
				continue
			}
			if _, owned := ix.HasPrefixOwner(id); owned || ix.IsPrefixOfInstalled(id) {
				continue
			}
			leftoverCandidates++
			e := base
			e.id, e.pos = id, -1
			entries = append(entries, &e)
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
		id, st, err := e.dir.Lstat(e.name)
		if err != nil {
			continue // gone since the listing
		}
		kind := id.Type
		switch {
		case kind == unix.S_IFLNK:
			hold("it is a link", "")
			continue
		case kind != e.typ:
			continue // changed since the listing
		case (e.folder == root.DaemonFolder || e.folder == root.AgentFolder) && kind != unix.S_IFREG:
			hold("it is not a property list file", "")
			continue
		case kind != unix.S_IFREG && kind != unix.S_IFDIR:
			continue
		}
		if e.folder == root.DaemonFolder {
			if why := daemonLabelProblem(e.dir, e.name); why != "" {
				hold(why, "")
				continue
			}
		}
		// A file of an app that is gone must also pass the evidence checks the
		// root engine makes that need no root. A file of an installed app is
		// listed as it is: those checks are expected to fail while it is there.
		if e.pos < 0 {
			if reason, detail := root.CheckEvidence(e.folder, e.name, r.sc.now()); reason != "" {
				if !strings.HasPrefix(detail, e.name) {
					detail = e.name + ": " + detail
				}
				hold(evidenceWords(reason), plainText(detail))
				continue
			}
		}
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

	sort.SliceStable(heldOrder, func(i, j int) bool { return heldOrder[i] < heldOrder[j] })
	for _, why := range heldOrder {
		detail := fmt.Sprintf("%d files under /Library held back: %s", held[why], why)
		if ex := examples[why]; len(ex) > 0 {
			detail += " (" + strings.Join(ex, "; ") + ")"
		}
		r.addNote(RuleNote{RuleID: RuleLeftover, Reason: ReasonSystemHeld, Detail: shorten(detail)})
	}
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
