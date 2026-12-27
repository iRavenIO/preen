//go:build preentest

package scanner

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/fsx"
	"github.com/iRavenIO/preen/core/paths"
)

const (
	browserSupport   = "Library/Application Support/"
	safariContainer  = "Library/Containers/com.apple.Safari/Data/Library/"
	safariUUID       = "0F1E2D3C-4B5A-6978-8796-A5B4C3D2E1F0"
	chromeProfiles   = browserSupport + "Google/Chrome/"
	firefoxProfiles  = browserSupport + "Firefox/Profiles/"
	firefoxOneFolder = firefoxProfiles + "abc.default-release"
)

func browserHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Cleanup(paths.SetRootForTest(home))
	return home
}

func privacyScan(t *testing.T, owners func() (OwnerCheck, error)) *Session {
	t.Helper()
	return scanModules(t, &Scanner{Catalogue: builtin(t), Owners: owners}, PrivacyModule)
}

// privacyItems maps the path below home to the item.
func privacyItems(s *Session, home string) map[string]Item {
	out := map[string]Item{}
	for _, it := range s.Items() {
		out[it.Group+" "+strings.TrimPrefix(it.Path, home+"/")] = it
	}
	return out
}

func TestPrivacyListsEachBrowserAndProfile(t *testing.T) {
	home := browserHome(t)
	for _, f := range []string{
		chromeProfiles + "Default/History", chromeProfiles + "Profile 2/History", chromeProfiles + "Guest Profile/History",
		chromeProfiles + "Default/Login Data", chromeProfiles + "Default/Bookmarks", chromeProfiles + "Default2/History",
		chromeProfiles + "Profile x/History", chromeProfiles + "Profile 12345/History", chromeProfiles + "Profile 3/History2",
		chromeProfiles + "Profile 4/history",
		browserSupport + "Microsoft Edge/Default/History", browserSupport + "BraveSoftware/Brave-Browser/Default/Network/Cookies",
		browserSupport + "Arc/User Data/Default/Cookies",
		"Library/Safari/History.db", "Library/Safari/Bookmarks.plist",
		safariContainer + "Safari/Profiles/" + safariUUID + "/History.db",
		safariContainer + "Cookies/Cookies.binarycookies",
		safariContainer + "WebKit/WebsiteDataStore/" + safariUUID + "/Cookies/Cookies.binarycookies",
		firefoxOneFolder + "/cookies.sqlite", firefoxOneFolder + "/places.sqlite", firefoxOneFolder + "/key4.db",
	} {
		mkfile(t, filepath.Join(home, f), 10)
	}
	s := privacyScan(t, nil)
	got := privacyItems(s, home)
	want := map[string]string{
		"browser-history " + chromeProfiles + "Default/History":                                                           "Chrome history|Default",
		"browser-history " + chromeProfiles + "Profile 2/History":                                                         "Chrome history|Profile 2",
		"browser-history " + chromeProfiles + "Guest Profile/History":                                                     "Chrome history|Guest Profile",
		"browser-history " + browserSupport + "Microsoft Edge/Default/History":                                            "Edge history|Default",
		"browser-cookies " + browserSupport + "BraveSoftware/Brave-Browser/Default/Network/Cookies":                       "Brave cookies|Default",
		"browser-cookies " + browserSupport + "Arc/User Data/Default/Cookies":                                             "Arc cookies|Default",
		"browser-history Library/Safari/History.db":                                                                       "Safari history|Default",
		"browser-history " + safariContainer + "Safari/Profiles/" + safariUUID + "/History.db":                            "Safari history|" + safariUUID,
		"browser-cookies " + safariContainer + "Cookies/Cookies.binarycookies":                                            "Safari cookies|Default",
		"browser-cookies " + safariContainer + "WebKit/WebsiteDataStore/" + safariUUID + "/Cookies/Cookies.binarycookies": "Safari cookies|" + safariUUID,
		"browser-cookies " + firefoxOneFolder + "/cookies.sqlite":                                                         "Firefox cookies|abc.default-release",
		"browser-history " + firefoxOneFolder:                                                                             "Firefox history|abc.default-release",
	}
	seen := map[string]string{}
	for k, it := range got {
		seen[k] = it.Title + "|" + it.Label
		if it.Preselected || it.Risk != catalogue.RiskNeverAuto || it.Remove != catalogue.RemoveTrash || it.Module != PrivacyModule {
			t.Errorf("%s: %+v", k, it)
		}
	}
	if !reflect.DeepEqual(seen, want) {
		t.Errorf("items = %v", seen)
	}
	line := got["browser-history "+firefoxOneFolder]
	if line.Blocked != BlockedFirefoxHistory || line.BlockedBy != TextFirefoxHistory || len(line.Members) != 0 || line.CountedSize() != 0 {
		t.Errorf("firefox line = %+v", line)
	}
	for _, g := range s.Groups() {
		var sum int64
		for _, it := range s.Items() {
			if it.Group == g.ID {
				sum += it.CountedSize()
			}
		}
		if g.Size != sum || g.Selected != 0 {
			t.Errorf("group %+v, sum %d", g, sum)
		}
	}
	if n := got["browser-history "+chromeProfiles+"Default/History"].Note; n != NoteBrowserHistory {
		t.Errorf("note = %q", n)
	}
	for key, note := range map[string]string{
		"Library/Safari/History.db":                                       NoteSafariHistoryFirst,
		safariContainer + "Safari/Profiles/" + safariUUID + "/History.db": NoteSafariHistory,
	} {
		n := got["browser-history "+key].Note
		if n != note || strings.Contains(n, "clears the list of downloads") || !strings.Contains(n, "Safari's list of downloads") {
			t.Errorf("Safari note = %q", n)
		}
	}
	if strings.Contains(NoteSafariHistory, "recently closed") || !strings.Contains(NoteSafariHistoryFirst, "recently closed tabs") {
		t.Error("only the first profile has the recently closed tabs")
	}
	if n := got["browser-cookies "+firefoxOneFolder+"/cookies.sqlite"].Note; n != NoteBrowserCookies {
		t.Errorf("note = %q", n)
	}
}

func TestPrivacyMembersAreInTheOrderOfRemoval(t *testing.T) {
	home := browserHome(t)
	p := filepath.Join(home, chromeProfiles+"Default")
	for _, f := range []string{"History", "History-wal", "History-shm", "Top Sites", "Top Sites-shm", "Visited Links", "Shortcuts-wal",
		"Cookies", "Cookies-wal", "Network/Cookies", "Network/Cookies-shm"} {
		mkfile(t, filepath.Join(p, f), 5000)
	}
	mkfile(t, filepath.Join(p, "History-journal"), 0)
	got := privacyItems(privacyScan(t, nil), home)
	h := got["browser-history "+chromeProfiles+"Default/History"]
	want := []string{"Top Sites-shm", "Top Sites", "Shortcuts-wal", "Visited Links", "History-shm", "History-wal", "History-journal", "History"}
	if !reflect.DeepEqual(h.MemberNames(), want) || h.Blocked != "" {
		t.Errorf("history members = %v %q", h.MemberNames(), h.Blocked)
	}
	var sum int64
	for _, m := range h.Members {
		sum += m.SizeOnDisk
		var st unix.Stat_t
		if err := unix.Lstat(filepath.Join(p, m.Path), &st); err != nil || st.Ino != m.Ino || st.Size != m.Size || m.Mtime.IsZero() || m.Ctime.IsZero() {
			t.Errorf("member %+v", m)
		}
	}
	if h.SizeOnDisk != sum || sum == 0 {
		t.Errorf("size %d, sum %d", h.SizeOnDisk, sum)
	}
	// Both places of the cookies are one item of the profile.
	c := got["browser-cookies "+chromeProfiles+"Default/Cookies"]
	want = []string{"Network/Cookies-shm", "Network/Cookies", "Cookies-wal", "Cookies"}
	if !reflect.DeepEqual(c.MemberNames(), want) || len(got) != 2 {
		t.Errorf("cookie members = %v, %d items", c.MemberNames(), len(got))
	}
}

func TestPrivacyKeepsBackASetWithABadName(t *testing.T) {
	home := browserHome(t)
	other := filepath.Join(home, "other")
	mkfile(t, other, 10)
	at := func(rel string) string { return filepath.Join(home, chromeProfiles+rel) }
	mkfile(t, at("Default/History"), 10)
	mkfile(t, at("Default/History-wal"), 10)
	// A profile that is a link.
	if err := os.Symlink(at("Default"), at("Profile 1")); err != nil {
		t.Fatal(err)
	}
	// A database that is a link, a sidecar that is one, a hard link, a FIFO.
	for n, make := range map[string]func(string) error{
		"Profile 2/History":     func(p string) error { return os.Symlink(other, p) },
		"Profile 3/History-wal": func(p string) error { return os.Symlink(other, p) },
		"Profile 4/History-shm": func(p string) error { return os.Link(other, p) },
		"Profile 5/History-wal": func(p string) error { return unix.Mkfifo(p, 0o600) },
	} {
		if !strings.HasSuffix(n, "/History") {
			mkfile(t, at(filepath.Dir(n)+"/History"), 10)
		}
		mkdir(t, filepath.Dir(at(n)))
		if err := make(at(n)); err != nil {
			t.Fatal(err)
		}
	}
	// Sidecars with no database.
	mkfile(t, at("Profile 6/History-wal"), 10)
	s := privacyScan(t, nil)
	got := privacyItems(s, home)
	if len(got) != 1 || got["browser-history "+chromeProfiles+"Default/History"].Path == "" {
		t.Errorf("items = %v", got)
	}
	if len(s.Notes()) < 5 {
		t.Errorf("notes = %+v", s.Notes())
	}
}

func TestPrivacyHotJournalAndRunningBrowser(t *testing.T) {
	home := browserHome(t)
	mkfile(t, filepath.Join(home, chromeProfiles+"Default/History"), 10)
	mkfile(t, filepath.Join(home, chromeProfiles+"Default/History-journal"), 10)
	mkfile(t, filepath.Join(home, firefoxOneFolder+"/cookies.sqlite"), 10)
	got := privacyItems(privacyScan(t, fakeOwners(map[string]string{"org.mozilla.firefoxdeveloperedition": "Firefox"})), home)
	h := got["browser-history "+chromeProfiles+"Default/History"]
	if h.Blocked != BlockedHotJournal || h.BlockedBy != "Open Chrome once and quit it, then scan again." {
		t.Errorf("hot journal = %q %q", h.Blocked, h.BlockedBy)
	}
	c := got["browser-cookies "+firefoxOneFolder+"/cookies.sqlite"]
	if c.Blocked != BlockedOwnerRunning || c.BlockedOwner != "org.mozilla.firefoxdeveloperedition" || len(c.Owners) != 3 {
		t.Errorf("running = %+v", c)
	}
}

func TestPrivacySaysWhenSafariCannotBeRead(t *testing.T) {
	home := browserHome(t)
	mkfile(t, filepath.Join(home, "Library/Safari/History.db"), 10)
	prev := openBrowserDir
	t.Cleanup(func() { openBrowserDir = prev })
	openBrowserDir = func(p string) (*fsx.Dir, error) {
		if strings.HasSuffix(p, "Library/Safari") {
			return nil, &os.PathError{Op: "open", Path: p, Err: unix.EPERM}
		}
		return prev(p)
	}
	s := privacyScan(t, nil)
	if len(s.Items()) != 0 {
		t.Errorf("items = %v", s.Items())
	}
	if g := groupByID(t, s, "browser-history"); g.State != GroupNoAccess {
		t.Errorf("group = %+v", g)
	}
}

func TestPrivacyThroughALinkedHomeAndNotByDefault(t *testing.T) {
	real := t.TempDir()
	link := filepath.Join(t.TempDir(), "home")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(paths.SetRootForTest(link))
	mkfile(t, filepath.Join(real, chromeProfiles+"Default/History"), 10)
	items := privacyScan(t, nil).Items()
	if len(items) != 1 || items[0].Blocked != "" || !strings.HasPrefix(items[0].Path, link+"/") {
		t.Errorf("items = %+v", items)
	}
	if s := scanCleanup(t, nil); len(privacyItems(s, link)) != 0 {
		for _, it := range s.Items() {
			if it.Module == PrivacyModule {
				t.Errorf("cleanup lists %s", it.Path)
			}
		}
	}
}

func TestPrivacyFirefoxNightlyIsAnOwner(t *testing.T) {
	home := browserHome(t)
	mkfile(t, filepath.Join(home, firefoxOneFolder+"/cookies.sqlite"), 10)
	got := privacyItems(privacyScan(t, fakeOwners(map[string]string{"org.mozilla.nightly": "Firefox Nightly"})), home)
	c := got["browser-cookies "+firefoxOneFolder+"/cookies.sqlite"]
	want := []string{"org.mozilla.firefox", "org.mozilla.firefoxdeveloperedition", "org.mozilla.nightly"}
	if c.Blocked != BlockedOwnerRunning || c.BlockedOwner != "org.mozilla.nightly" || !reflect.DeepEqual(c.Owners, want) {
		t.Errorf("Nightly running = %+v", c)
	}
}

// A journal blocks an item only beside its database in the same set.
func TestPrivacyStrayJournalDoesNotBlock(t *testing.T) {
	for name, c := range map[string]struct {
		files []string
		hot   bool
	}{
		"stray at the root":          {[]string{"Network/Cookies", "Cookies-journal"}, false},
		"stray in the folder":        {[]string{"Cookies", "Network/Cookies-journal"}, false},
		"with its database":          {[]string{"Network/Cookies", "Network/Cookies-journal"}, true},
		"beside the second database": {[]string{"Cookies", "Network/Cookies", "Network/Cookies-journal"}, true},
	} {
		t.Run(name, func(t *testing.T) {
			home := browserHome(t)
			for _, f := range c.files {
				mkfile(t, filepath.Join(home, chromeProfiles+"Default", f), 10)
			}
			items := privacyScan(t, nil).Items()
			if len(items) != 1 || (items[0].Blocked == BlockedHotJournal) != c.hot || !c.hot && items[0].Blocked != "" {
				t.Errorf("items = %+v", items)
			}
		})
	}
}
