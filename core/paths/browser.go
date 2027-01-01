package paths

import (
	"io/fs"
	"os"
	"regexp"
	"strings"
	"syscall"
)

// The allowance of browser data. Browser profiles lie in
// protected folders and hold passwords and bookmarks beside the traces, so a
// file is let through only by its exact place: browser, kind, profile shape
// and name, all written here. The scan reads the same table, so that it can
// not offer a name the check would refuse.

// ReasonBrowserShape is a path that is not one of the files of the table.
const ReasonBrowserShape Reason = "browser-shape"

// BrowserKind says which trace a place holds. The values are group ids.
type BrowserKind string

const (
	BrowserHistory BrowserKind = "browser-history"
	BrowserCookies BrowserKind = "browser-cookies"
)

// ProfileShape says which folder names are profiles of a place.
type ProfileShape int

const (
	// ProfileNone is a place with no profile folder: the files lie in Root.
	ProfileNone ProfileShape = iota
	ProfileChromium
	ProfileFirefox
	ProfileUUID
)

// BrowserFile is one file of a place. Name is relative to the profile folder
// and has at most one fixed subfolder. A database has files beside it.
type BrowserFile struct {
	Name     string
	Database bool
}

// SidecarSuffixes are the files SQLite keeps beside a database, in the order
// they are removed, before the database itself.
var SidecarSuffixes = []string{"-shm", "-wal", "-journal"}

// BrowserPlace is one row of the table.
type BrowserPlace struct {
	Browser string // the name the person knows
	Owners  []string
	Kind    BrowserKind
	Root    string // below the home
	Profile ProfileShape
	// Files in the order of the table; the first that exists names the item.
	Files []BrowserFile
	entry string // the protected list entry the place lies in, or ""
}

func db(name string) BrowserFile    { return BrowserFile{Name: name, Database: true} }
func plain(name string) BrowserFile { return BrowserFile{Name: name} }

const (
	chromeEntry  = "~/Library/Application Support/Google/Chrome"
	edgeEntry    = "~/Library/Application Support/Microsoft Edge"
	braveEntry   = "~/Library/Application Support/BraveSoftware/Brave-Browser"
	arcEntry     = "~/Library/Application Support/Arc"
	firefoxEntry = "~/Library/Application Support/Firefox"
	safariEntry  = "~/Library/Safari"
	safariData   = "Library/Containers/com.apple.Safari/Data/Library/"
	safariStore  = "~/" + safariData + "Safari"
)

// BrowserPlaces gives a copy of the table.
func BrowserPlaces() []BrowserPlace {
	chromium := func(name, id, dir, entry string) []BrowserPlace {
		root := "Library/Application Support/" + dir
		return []BrowserPlace{
			{Browser: name, Owners: []string{id}, Kind: BrowserHistory, Root: root, Profile: ProfileChromium, entry: entry,
				Files: []BrowserFile{db("History"), db("Top Sites"), db("Shortcuts"), db("Network Action Predictor"), plain("Visited Links")}},
			{Browser: name, Owners: []string{id}, Kind: BrowserCookies, Root: root, Profile: ProfileChromium, entry: entry,
				Files: []BrowserFile{db("Cookies"), db("Network/Cookies")}},
		}
	}
	safari := []string{"com.apple.Safari"}
	var out []BrowserPlace
	out = append(out, chromium("Chrome", "com.google.Chrome", "Google/Chrome", chromeEntry)...)
	out = append(out, chromium("Edge", "com.microsoft.edgemac", "Microsoft Edge", edgeEntry)...)
	out = append(out, chromium("Brave", "com.brave.Browser", "BraveSoftware/Brave-Browser", braveEntry)...)
	out = append(out, chromium("Arc", "company.thebrowser.Browser", "Arc/User Data", arcEntry)...)
	out = append(out,
		BrowserPlace{Browser: "Safari", Owners: safari, Kind: BrowserHistory, Root: "Library/Safari", entry: safariEntry,
			Files: []BrowserFile{db("History.db"), plain("RecentlyClosedTabs.plist")}},
		BrowserPlace{Browser: "Safari", Owners: safari, Kind: BrowserHistory, Root: safariData + "Safari/Profiles", Profile: ProfileUUID, entry: safariStore,
			Files: []BrowserFile{db("History.db")}},
		BrowserPlace{Browser: "Safari", Owners: safari, Kind: BrowserCookies, Root: safariData + "Cookies",
			Files: []BrowserFile{plain("Cookies.binarycookies")}},
		BrowserPlace{Browser: "Safari", Owners: safari, Kind: BrowserCookies, Root: safariData + "WebKit/WebsiteDataStore", Profile: ProfileUUID,
			Files: []BrowserFile{plain("Cookies/Cookies.binarycookies")}},
		BrowserPlace{Browser: "Firefox", Owners: []string{"org.mozilla.firefox", "org.mozilla.firefoxdeveloperedition", "org.mozilla.nightly"},
			Kind: BrowserCookies, Root: "Library/Application Support/Firefox/Profiles", Profile: ProfileFirefox, entry: firefoxEntry,
			Files: []BrowserFile{db("cookies.sqlite")}},
	)
	return out
}

var (
	chromiumProfileRE = regexp.MustCompile(`^(Default|Guest Profile|Profile [0-9]{1,4})$`)
	uuidRE            = regexp.MustCompile(`^([0-9A-F]{8}-[0-9A-F]{4}-[0-9A-F]{4}-[0-9A-F]{4}-[0-9A-F]{12}|[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})$`)
)

// IsProfile says whether a folder name is a profile of this shape.
func (s ProfileShape) IsProfile(name string) bool {
	switch s {
	case ProfileChromium:
		return chromiumProfileRE.MatchString(name)
	case ProfileUUID:
		return uuidRE.MatchString(name)
	case ProfileFirefox:
		return name != "" && !strings.HasPrefix(name, ".") && !strings.Contains(name, "/")
	}
	return false
}

// fits says whether rel, below the home, is a file of the place: exact names,
// letter case included.
func (p BrowserPlace) fits(rel string) bool {
	rest, ok := strings.CutPrefix(rel, p.Root+"/")
	if !ok {
		return false
	}
	if p.Profile != ProfileNone {
		var profile string
		if profile, rest, ok = strings.Cut(rest, "/"); !ok || !p.Profile.IsProfile(profile) {
			return false
		}
	}
	for _, f := range p.Files {
		if rest == f.Name {
			return true
		}
		if f.Database {
			for _, s := range SidecarSuffixes {
				if rest == f.Name+s {
					return true
				}
			}
		}
	}
	return false
}

// BrowserAt says which place of the table a path below the home is a file of,
// and the profile folder of that place, below the home too.
func BrowserAt(rel string) (BrowserPlace, string, bool) {
	for _, p := range BrowserPlaces() {
		if !p.fits(rel) {
			continue
		}
		if p.Profile == ProfileNone {
			return p, p.Root, true
		}
		profile, _, _ := strings.Cut(strings.TrimPrefix(rel, p.Root+"/"), "/")
		return p, p.Root + "/" + profile, true
	}
	return BrowserPlace{}, "", false
}

// CheckBrowserData decides whether path is one file of the browser table below
// home: a plain file with one link, reached through no link, on one device and
// owned by the person. home must be the home of the person, in either of its
// spellings. uid replaces the person in a test. Only the browser groups may use
// it. Every other name in a profile stays protected.
func CheckBrowserData(path, home string, uid ...int) Verdict {
	return checkListedFile(nil, path, home, ReasonBrowserShape, "browser data", func(rel string) (string, bool) {
		for _, p := range BrowserPlaces() {
			if p.fits(rel) {
				return p.entry, true
			}
		}
		return "", false
	}, uid)
}

// checkListedFile is what the privacy files share. place says whether a path
// below the home has an allowed shape, and which protected entry it lies in. Without a c it reads the
// protected lists itself.
func checkListedFile(c *Checker, path, home string, shape Reason, entry string, place func(rel string) (string, bool), uid []int) Verdict {
	if v := cleanShape(path, shape); !v.Allowed {
		return v
	}
	if c == nil {
		var err error
		if c, err = NewChecker(); err != nil {
			return refuse(ReasonUnresolvable, "")
		}
	}
	if home != c.plain && home != c.resolved {
		return refuse(ReasonOutsideHome, "~")
	}
	rel, ok := strings.CutPrefix(path, home+"/")
	if !ok {
		return refuse(ReasonOutsideHome, "~")
	}
	protected, ok := place(rel)
	if !ok {
		return refuse(shape, entry)
	}
	me := os.Getuid()
	if len(uid) > 0 {
		me = uid[0]
	}
	comps := strings.Split(rel, "/")
	if v := walkReal(stepsOf(home, comps, 0), true, false, entry, shape); !v.Allowed {
		return v
	}
	for _, step := range stepsOf(home, comps, 0) {
		fi, err := os.Lstat(step)
		if err != nil {
			return refuse(ReasonUnresolvable, entry)
		}
		st, ok := fi.Sys().(*syscall.Stat_t)
		switch {
		case !ok:
			return refuse(ReasonUnresolvable, entry)
		case int(st.Uid) != me:
			return refuse(ReasonNotYours, entry)
		case step == path && (!fi.Mode().IsRegular() || fi.Mode()&fs.ModeSymlink != 0):
			return refuse(ReasonNotRegular, entry)
		case step == path && st.Nlink != 1:
			return refuse(shape, entry)
		}
	}
	if v := resolvedOK(c, comps, shape, entry); !v.Allowed {
		return v
	}
	if protected != "" {
		c = c.without(protected)
	}
	return c.Check(path)
}
