package scanner

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/fsx"
	"github.com/iRavenIO/preen/core/paths"
)

// The browser sources of the privacy module. Only names,
// sizes and times are looked at: no file of a browser is opened.

// PrivacyModule is the id of the module of the browser sources.
const PrivacyModule = "privacy"

// Member is one file of an item that is a set of files.
type Member struct {
	// Path is relative to the folder of the item's own Path.
	Path       string
	Dev, Ino   uint64
	Size       int64
	Mtime      time.Time
	Ctime      time.Time
	SizeOnDisk int64
}

// MemberNames gives the paths of the members, in their order.
func (it Item) MemberNames() []string {
	var out []string
	for _, m := range it.Members {
		out = append(out, m.Path)
	}
	return out
}

// Blocked values of the browser sources.
const (
	// BlockedHotJournal is a database whose journal is not empty: the browser
	// did not end properly and the database needs it.
	BlockedHotJournal = "hot-journal"
	// BlockedFirefoxHistory is the line for Firefox history, which lies in one
	// file with the bookmarks. It is in no figure of what can be freed.
	BlockedFirefoxHistory = "firefox-history"
)

// Words of the browser items.
const (
	NoteBrowserHistory = "Also clears the list of downloads and the suggestions in the address bar. " +
		"Bookmarks, passwords, open tabs and downloaded files stay. If the browser syncs its history, it can come back."
	// Safari keeps its list of downloads in a file that is not in the table:
	// an unfinished download needs it.
	NoteSafariHistory = "Also clears the suggestions in the address bar. " +
		"Safari's list of downloads, bookmarks, passwords, open tabs and downloaded files stay. " +
		"If Safari syncs its history, it can come back."
	// NoteSafariHistoryFirst is for the first profile, which also has the list
	// of recently closed tabs.
	NoteSafariHistoryFirst = NoteSafariHistory + " The list of recently closed tabs goes too."
	NoteBrowserCookies     = "You will be signed out of websites."
	TextFirefoxHistory     = "Firefox keeps history and bookmarks in one file. Clear the history in Firefox."
)

// TextHotJournal words the refusal of a database with a journal in use.
func TextHotJournal(browser string) string {
	return "Open " + browser + " once and quit it, then scan again."
}

const maxBrowserProfiles = 64

// openBrowserDir opens a folder of a browser without following a link. A test
// replaces it to stand for a folder macOS does not let the program read.
var openBrowserDir = fsx.OpenRoot

func (r *run) scanBrowserData(e catalogue.Entry) error {
	for _, p := range paths.BrowserPlaces() {
		if string(p.Kind) != e.Source {
			continue
		}
		if err := r.browserPlace(e, p); err != nil {
			return err
		}
	}
	if e.Source == string(paths.BrowserHistory) {
		return r.firefoxHistory(e)
	}
	return nil
}

// browserDir opens a folder below the home; nil means there is nothing to read,
// and a note says why when the folder is there.
func (r *run) browserDir(e catalogue.Entry, rel string) *fsx.Dir {
	d, err := openBrowserDir(filepath.Join(r.resolvedHome, rel))
	if err == nil {
		return d
	}
	if !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, unix.ENOTDIR) {
		reason := openReason(err)
		if errors.Is(err, fsx.ErrLink) {
			reason = ReasonLink
		}
		r.addNote(RuleNote{RuleID: e.ID, Path: filepath.Join(r.plainHome, rel), Reason: reason})
	}
	return nil
}

// profiles lists the profile folders of a place, the first 64 by name.
func (r *run) profiles(e catalogue.Entry, root string, shape paths.ProfileShape) []string {
	d := r.browserDir(e, root)
	if d == nil {
		return nil
	}
	defer d.Close()
	full := filepath.Join(r.plainHome, root)
	names, err := d.Names()
	if err != nil {
		r.addNote(RuleNote{RuleID: e.ID, Path: full, Reason: openReason(err)})
		return nil
	}
	slices.Sort(names)
	var out []string
	for _, n := range names {
		if !shape.IsProfile(n) {
			continue
		}
		id, _, err := d.Lstat(n)
		switch {
		case errors.Is(err, fs.ErrNotExist):
		case err != nil:
			r.addNote(RuleNote{RuleID: e.ID, Path: filepath.Join(full, n), Reason: openReason(err)})
		case id.Type == unix.S_IFLNK:
			r.addNote(RuleNote{RuleID: e.ID, Path: filepath.Join(full, n), Reason: ReasonLink})
		case id.Type == unix.S_IFDIR:
			out = append(out, n)
		}
	}
	if len(out) > maxBrowserProfiles {
		r.addNote(RuleNote{RuleID: e.ID, Path: full, Reason: ReasonWalkCap,
			Detail: "only the first " + strconv.Itoa(maxBrowserProfiles) + " profiles were looked at"})
		out = out[:maxBrowserProfiles]
	}
	return out
}

func (r *run) browserPlace(e catalogue.Entry, p paths.BrowserPlace) error {
	if p.Profile == paths.ProfileNone {
		label := ""
		if p.Browser == "Safari" {
			label = "Default"
		}
		return r.browserProfile(e, p, p.Root, label)
	}
	for _, n := range r.profiles(e, p.Root, p.Profile) {
		if err := r.browserProfile(e, p, p.Root+"/"+n, n); err != nil {
			return err
		}
	}
	return nil
}

// browserProfile offers the set of one profile. dir is below the home. One name
// that may not be part of a set keeps the whole set back, because a database
// without its own files is damaged.
func (r *run) browserProfile(e catalogue.Entry, p paths.BrowserPlace, dir, label string) error {
	if err := r.ctx.Err(); err != nil {
		return err
	}
	d := r.browserDir(e, dir)
	if d == nil {
		return nil
	}
	defer d.Close()
	folder, err := d.Identity()
	if err != nil {
		r.addNote(RuleNote{RuleID: e.ID, Path: filepath.Join(r.plainHome, dir), Reason: openReason(err)})
		return nil
	}
	set := ReadBrowserSet(d, r.plainHome, dir, p, uint32(os.Getuid()))
	for _, f := range set.Faults {
		r.addNote(RuleNote{RuleID: e.ID, Path: filepath.Join(r.plainHome, dir, f.Rel), Reason: f.Reason})
	}
	if len(set.Faults) > 0 || set.Main == "" {
		return nil
	}
	full := filepath.Join(r.plainHome, dir, set.Main)
	key := "src:" + strings.ToLower(full)
	if r.seen[key] {
		return nil
	}
	title, note := p.Browser+" history", NoteBrowserHistory
	if p.Browser == "Safari" {
		note = NoteSafariHistory
		if p.Profile == paths.ProfileNone {
			note = NoteSafariHistoryFirst
		}
	}
	if p.Kind == paths.BrowserCookies {
		title, note = p.Browser+" cookies", NoteBrowserCookies
	}
	it := Item{
		ID: newID(), Session: r.sess.id, Path: full,
		RuleID: e.ID, Module: e.Module, Group: e.Group, Title: title,
		Risk: e.Risk, Remove: e.Remove, SetFolder: folder, Label: label, Note: note,
		Owners: append([]string(nil), p.Owners...),
	}
	it.addMembers(set)
	for _, f := range set.Files {
		if f.Rel == set.Main {
			it.Identity = f.ID
		}
		if f.Refused != "" {
			it.Blocked, it.BlockedBy = BlockedPathRule, f.Refused
		}
	}
	// A running browser writes a journal of its own, so that mark comes first:
	// the window can quit the browser.
	r.markBlocked(&it)
	if set.Hot && it.Blocked == "" {
		it.Blocked, it.BlockedBy = BlockedHotJournal, TextHotJournal(p.Browser)
	}
	r.seen[key] = true
	r.offerItem(it)
	return nil
}

// addMembers makes the files of a set the members of its item, with its sizes.
func (it *Item) addMembers(set FileSet) {
	for _, f := range set.Files {
		m := f.Member
		it.Members = append(it.Members, m)
		it.SizeOnDisk += m.SizeOnDisk
		it.NominalSize += m.Size
		if m.Mtime.After(it.LastUsed) {
			it.LastUsed = m.Mtime
		}
	}
}

// firefoxHistory lists one line for each Firefox profile that has history. It
// has no members and can never be chosen.
func (r *run) firefoxHistory(e catalogue.Entry) error {
	const root = "Library/Application Support/Firefox/Profiles"
	for _, n := range r.profiles(e, root, paths.ProfileFirefox) {
		if err := r.ctx.Err(); err != nil {
			return err
		}
		full := filepath.Join(r.plainHome, root, n)
		d := r.browserDir(e, root+"/"+n)
		if d == nil {
			continue
		}
		id, err := d.Identity()
		var f *SetFile
		if err != nil {
			r.addNote(RuleNote{RuleID: e.ID, Path: full, Reason: openReason(err)})
		} else {
			var reason string
			if f, reason = lookBrowserName(d, nil, id.Dev, uint32(os.Getuid()), "places.sqlite"); reason != "" {
				r.addNote(RuleNote{RuleID: e.ID, Path: filepath.Join(full, "places.sqlite"), Reason: reason})
			}
		}
		d.Close()
		if f == nil {
			continue
		}
		r.offerItem(Item{
			ID: newID(), Session: r.sess.id, Path: full,
			RuleID: e.ID, Module: e.Module, Group: e.Group, Title: "Firefox history",
			Risk: e.Risk, Remove: e.Remove, Identity: id, Label: n,
			SizeOnDisk: f.Member.SizeOnDisk, NominalSize: f.Member.Size, LastUsed: f.Member.Mtime,
			Blocked: BlockedFirefoxHistory, BlockedBy: TextFirefoxHistory,
		})
	}
	return nil
}
