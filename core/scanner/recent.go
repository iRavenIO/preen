package scanner

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/paths"
)

// The lists of recent items. Only names, sizes and times
// are looked at: no list is opened, so nothing is said about what is in one.

const stayFavourites = " and the favourites in the Finder sidebar stay."

var recentItemsOrder = []struct {
	kind        paths.RecentKind
	folder      string
	title, note string
}{
	{paths.RecentApps, paths.RecentFolder, "Recent apps",
		"Clears the list of recent apps. The apps themselves" + stayFavourites},
	{paths.RecentDocuments, paths.RecentFolder, "Recent documents",
		"Clears the list of recent documents. The files themselves" + stayFavourites},
	{paths.RecentServers, paths.RecentFolder, "Recent servers",
		"Clears the list of recent servers. The servers, their files" + stayFavourites},
	{paths.RecentOfApps, paths.RecentAppFolder, "Recent items of apps",
		"Clears the recent documents each app shows. The files, the apps" + stayFavourites},
}

func (r *run) scanRecentItems(e catalogue.Entry) error {
	for _, g := range recentItemsOrder {
		if err := r.ctx.Err(); err != nil {
			return err
		}
		d := r.browserDir(e, g.folder)
		if d == nil {
			continue
		}
		folder, err := d.Identity()
		if err != nil {
			r.addNote(RuleNote{RuleID: e.ID, Path: filepath.Join(r.plainHome, g.folder), Reason: ReasonUnreadable})
			d.Close()
			continue
		}
		set := ReadRecentSet(d, r.plainHome, g.folder, g.kind, uint32(os.Getuid()))
		d.Close()
		dir := filepath.Join(r.plainHome, g.folder)
		for _, f := range append(set.Faults, set.Left...) {
			r.addNote(RuleNote{RuleID: e.ID, Path: filepath.Join(dir, f.Rel), Reason: f.Reason})
		}
		if len(set.Faults) > 0 || set.Main == "" {
			continue
		}
		full := filepath.Join(dir, set.Main)
		key := "src:" + strings.ToLower(full)
		if r.seen[key] {
			continue
		}
		note := g.note
		if g.kind == paths.RecentOfApps {
			note = appListsCount(set) + " " + note
		}
		if set.Capped {
			r.addNote(RuleNote{RuleID: e.ID, Path: dir, Reason: ReasonWalkCap,
				Detail: "only the first " + strconv.Itoa(MaxAppLists) + " lists of apps were looked at"})
		}
		it := Item{
			ID: newID(), Session: r.sess.id, Path: full, Identity: set.Files[0].ID,
			RuleID: e.ID, Module: e.Module, Group: e.Group, Title: g.title,
			Risk: e.Risk, Remove: e.Remove, SetFolder: folder, Note: note,
		}
		it.addMembers(set)
		for _, f := range set.Files {
			if f.Refused != "" {
				it.Blocked, it.BlockedBy = BlockedPathRule, f.Refused
			}
		}
		r.seen[key] = true
		r.offerItem(it)
	}
	return nil
}

// appListsCount counts apps, not files: an app can have a list in two formats.
func appListsCount(set FileSet) string {
	apps := map[string]bool{}
	for _, f := range set.Files {
		apps[strings.TrimSuffix(f.Rel, filepath.Ext(f.Rel))] = true
	}
	if len(apps) == 1 {
		return "List of 1 app."
	}
	return "Lists of " + strconv.Itoa(len(apps)) + " apps."
}
