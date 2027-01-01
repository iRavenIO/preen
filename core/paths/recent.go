package paths

import (
	"regexp"
	"slices"
	"strings"
)

// The allowance of the lists of recent items. The folder
// also holds the favourites of the Finder sidebar, so a list is let through
// only by its exact place and name.

// ReasonRecentShape is a path that is not one of the lists of recent items.
const ReasonRecentShape Reason = "recent-shape"

const (
	// RecentFolder is the folder of the lists, below the home.
	RecentFolder = "Library/Application Support/com.apple.sharedfilelist"
	// RecentAppFolder holds one list for each app, below the home.
	RecentAppFolder = RecentFolder + "/com.apple.LSSharedFileList.ApplicationRecentDocuments"

	recentEntry = "~/" + RecentFolder
)

// RecentKind says which lists an item holds.
type RecentKind string

const (
	RecentApps      RecentKind = "apps"
	RecentDocuments RecentKind = "documents"
	RecentServers   RecentKind = "servers"
	RecentOfApps    RecentKind = "app-lists"
)

var recentNames = map[string]RecentKind{
	"com.apple.LSSharedFileList.RecentApplications": RecentApps,
	"com.apple.LSSharedFileList.RecentDocuments":    RecentDocuments,
	"com.apple.LSSharedFileList.RecentServers":      RecentServers,
	"com.apple.LSSharedFileList.RecentHosts":        RecentServers,
}

var recentEndings = []string{"sfl", "sfl2", "sfl3", "sfl4"}

// appListRE is the name of a list of one app, without its ending.
var appListRE = regexp.MustCompile(`^[A-Za-z0-9_ -][A-Za-z0-9._ -]*$`)

// RecentAt says which lists a path below the home is one of, and the folder it
// lies in, below the home too. Names are exact, letter case included.
func RecentAt(rel string) (RecentKind, string, bool) {
	i := strings.LastIndex(rel, "/")
	if i < 0 {
		return "", "", false
	}
	dir, name := rel[:i], rel[i+1:]
	dot := strings.LastIndex(name, ".")
	if dot < 0 || !slices.Contains(recentEndings, name[dot+1:]) {
		return "", "", false
	}
	switch stem := name[:dot]; dir {
	case RecentFolder:
		if k, ok := recentNames[stem]; ok {
			return k, dir, true
		}
	case RecentAppFolder:
		if appListRE.MatchString(stem) {
			return RecentOfApps, dir, true
		}
	}
	return "", "", false
}

// CheckRecentList decides whether path is one list of recent items below home,
// with the same demands on the file as CheckBrowserData. Everything else in the
// folder of the lists stays protected.
func CheckRecentList(path, home string, uid ...int) Verdict {
	return checkListedFile(nil, path, home, ReasonRecentShape, "recent items", recentPlace, uid)
}

// CheckRecentList is the function of the same name with the protected lists that
// c already holds, for a scan that looks at many lists. The file itself is looked
// at anew each time. What removes a list asks the function, not this.
func (c *Checker) CheckRecentList(path, home string, uid ...int) Verdict {
	return checkListedFile(c, path, home, ReasonRecentShape, "recent items", recentPlace, uid)
}

func recentPlace(rel string) (string, bool) {
	_, _, ok := RecentAt(rel)
	return recentEntry, ok
}
