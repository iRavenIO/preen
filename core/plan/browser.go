package plan

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/fsx"
	"github.com/iRavenIO/preen/core/paths"
	"github.com/iRavenIO/preen/core/scanner"
)

// An item that is a set of files: the history or the cookies of one browser
// profile, or lists of recent items. It goes to the
// Trash and nowhere else, with its own yes, and never as root.

// Words the confirmation states for a set of browser files.
const (
	NoteSignedOut  = scanner.NoteBrowserCookies
	NoteTrashKeeps = "The Trash keeps it until you empty it."
)

// IsFileSet says whether an item is, or claims to be, a set of files. Each of these signs alone is enough, so that no such item is judged by
// the rules of an ordinary one.
func IsFileSet(it scanner.Item) bool {
	return len(it.Members) > 0 || it.Module == scanner.PrivacyModule ||
		it.Group == catalogue.SourceBrowserHistory || it.Group == catalogue.SourceBrowserCookies ||
		it.Group == catalogue.SourceRecentItems
}

func setNotes(it scanner.Item) []string {
	if it.Group == catalogue.SourceBrowserCookies {
		return []string{NoteSignedOut, NoteTrashKeeps}
	}
	// The row that says what else a history clean clears need not have been read.
	if it.Group == catalogue.SourceBrowserHistory && it.Note != "" {
		return []string{it.Note, NoteTrashKeeps}
	}
	return []string{NoteTrashKeeps}
}

// SetPlace says where the files of a set lie, and how they are judged and read
// again.
type SetPlace struct {
	// Dir is the folder of the set, below the home.
	Dir string
	// Browser is the name of the browser whose files these are, empty for lists
	// of recent items.
	Browser string
	// Check judges one file of the set.
	Check func(path, home string, uid ...int) paths.Verdict
	// Read reads the set in the held folder now. home is the plain home.
	Read func(folder *fsx.Dir, home string, uid uint32) scanner.FileSet
}

// SetKindName is what a refusal calls the files of an item that is a set.
func SetKindName(it scanner.Item) string {
	if it.Group == catalogue.SourceRecentItems {
		return "the lists of recent items"
	}
	return "browser data"
}

// SetShape says why an item is not a set a table knows, or returns its place.
// It looks at names only: the owner of the files may remove one at any time.
// The executor asks the same.
func SetShape(it scanner.Item, home string) (SetPlace, string) {
	no := func(why string) (SetPlace, string) { return SetPlace{}, why }
	recent := it.Group == catalogue.SourceRecentItems
	switch {
	case it.Module != scanner.PrivacyModule ||
		!recent && it.Group != catalogue.SourceBrowserHistory && it.Group != catalogue.SourceBrowserCookies:
		return no("a set of files is only taken for the history or the cookies of a browser, or for recent items")
	case it.RuleID != "privacy."+it.Group || it.Remove != catalogue.RemoveTrash || it.Risk != catalogue.RiskNeverAuto ||
		it.Preselected || it.Part != "" || it.AppKey != "" || len(it.Command) > 0:
		return no("a set of files is never-auto and goes to the Trash")
	case len(it.Members) == 0:
		return no("the item names no files")
	}
	rel, ok := strings.CutPrefix(it.Path, home+"/")
	if !ok || filepath.Clean(it.Path) != it.Path {
		return no("the item is not in your home folder")
	}
	if recent {
		return recentShape(it, rel)
	}
	return browserShape(it, rel)
}

func browserShape(it scanner.Item, rel string) (SetPlace, string) {
	no := func(why string) (SetPlace, string) { return SetPlace{}, why }
	place, dir, ok := paths.BrowserAt(rel)
	if !ok || string(place.Kind) != it.Group || !slices.Equal(place.Owners, it.Owners) {
		return no("the item is not the history or the cookies of a browser")
	}
	base := filepath.Dir(rel)
	for _, m := range it.Members {
		full := filepath.Join(base, m.Path)
		mp, mdir, ok := paths.BrowserAt(full)
		if !ok || mdir != dir || mp.Kind != place.Kind || filepath.IsAbs(m.Path) {
			return no("the item names a file that is not of its profile")
		}
	}
	return SetPlace{Dir: dir, Browser: place.Browser, Check: paths.CheckBrowserData,
		Read: func(folder *fsx.Dir, home string, uid uint32) scanner.FileSet {
			return scanner.ReadBrowserSet(folder, home, dir, place, uid)
		}}, ""
}

func recentShape(it scanner.Item, rel string) (SetPlace, string) {
	no := func(why string) (SetPlace, string) { return SetPlace{}, why }
	kind, dir, ok := paths.RecentAt(rel)
	if !ok || len(it.Owners) != 0 {
		return no("the item is not a list of recent items")
	}
	for _, m := range it.Members {
		mk, mdir, ok := paths.RecentAt(dir + "/" + m.Path)
		if !ok || mk != kind || mdir != dir {
			return no("the item names a file that is not a list of its kind")
		}
	}
	return SetPlace{Dir: dir, Check: paths.CheckRecentList,
		Read: func(folder *fsx.Dir, home string, uid uint32) scanner.FileSet {
			return scanner.ReadRecentSet(folder, home, dir, kind, uid)
		}}, ""
}

// checkSet runs the checks of a set of files, in order.
func (p *Planner) checkSet(it scanner.Item, ignored []string, confirmed bool, st *makeState) (Action, *Rejected) {
	rej := func(r Reason, format string, args ...any) (Action, *Rejected) {
		return "", &Rejected{ItemID: it.ID, Path: it.Path, Reason: r, Detail: fmt.Sprintf(format, args...)}
	}
	isRoot := p.d.IsRoot
	if isRoot == nil {
		isRoot = RunsAsRoot
	}
	if p.d.RootEngine || isRoot() {
		return rej(ReasonPolicy, "%s", SetKindName(it)+neverAsRoot(it))
	}
	// A blocked item keeps its own words.
	switch it.Blocked {
	case "", scanner.BlockedOwnerRunning, scanner.BlockedOwnerUnknown:
	default:
		return rej(ReasonBlocked, "%s", it.BlockedBy)
	}
	h, err := st.homeForms()
	if err != nil {
		return rej(ReasonProtected, "home folder: %v", err)
	}
	place, why := SetShape(it, h.Plain)
	if why != "" {
		return rej(ReasonPolicy, "%s", why)
	}
	if it.Partial {
		return rej(ReasonPartial, "part of the item could not be read")
	}
	if v := place.Check(it.Path, h.Plain, os.Getuid()); !v.Allowed {
		return rej(ReasonProtected, "%s (%s)", v.Reason, v.Protected)
	}
	base := filepath.Dir(it.Path)
	for _, m := range it.Members {
		if ig, _, hit := IgnoredBy(filepath.Join(base, m.Path), ignored); hit {
			return rej(ReasonIgnored, "the path is on the ignore list: %s", ig)
		}
	}
	var running bool
	var who string
	if len(it.Owners) > 0 {
		running, who, err = p.d.Owners(it.Owners)
	}
	switch {
	case err != nil:
		return rej(ReasonOwnerUnknown, "could not tell whether the owners run: %v", err)
	case running:
		q, ok := p.quittableOwners(it.Owners, st)
		if !ok {
			if p.d.OwnerName != nil {
				if name := p.d.OwnerName(who); name != "" {
					return rej(ReasonOwnerRunning, "quit %s to clean (%s is running)", name, who)
				}
			}
			return rej(ReasonOwnerRunning, "%s is running", who)
		}
		st.quitOwners = q
	}
	if !confirmed {
		return rej(ReasonNeedsConfirmation, "this item needs to be confirmed on its own")
	}
	return ActionTrash, nil
}

func neverAsRoot(it scanner.Item) string {
	if it.Group == catalogue.SourceRecentItems {
		return " are never removed as root"
	}
	return " is never removed as root"
}
