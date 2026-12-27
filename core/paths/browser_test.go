//go:build preentest

package paths

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func browserFileAt(t *testing.T, path string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

const (
	testUUID  = "0F1E2D3C-4B5A-6978-8796-A5B4C3D2E1F0"
	support   = "Library/Application Support/"
	container = "Library/Containers/com.apple.Safari/Data/Library/"
)

func TestBrowserDataAllowsOnlyTheFilesOfTheTable(t *testing.T) {
	home := t.TempDir()
	t.Cleanup(SetRootForTest(home))
	allowed := []string{
		support + "Google/Chrome/Default/History",
		support + "Google/Chrome/Default/History-journal",
		support + "Google/Chrome/Profile 1/Top Sites-wal",
		support + "Google/Chrome/Profile 1234/Shortcuts-shm",
		support + "Google/Chrome/Guest Profile/Network Action Predictor",
		support + "Google/Chrome/Default/Visited Links",
		support + "Google/Chrome/Default/Cookies",
		support + "Google/Chrome/Default/Network/Cookies-wal",
		support + "Microsoft Edge/Default/History",
		support + "BraveSoftware/Brave-Browser/Default/Cookies",
		support + "Arc/User Data/Default/History",
		"Library/Safari/History.db",
		"Library/Safari/History.db-wal",
		"Library/Safari/RecentlyClosedTabs.plist",
		container + "Safari/Profiles/" + testUUID + "/History.db",
		container + "Cookies/Cookies.binarycookies",
		container + "WebKit/WebsiteDataStore/0f1e2d3c-4b5a-6978-8796-a5b4c3d2e1f0/Cookies/Cookies.binarycookies",
		support + "Firefox/Profiles/abc.default-release/cookies.sqlite",
		support + "Firefox/Profiles/abc.default-release/cookies.sqlite-wal",
	}
	for _, rel := range allowed {
		p := browserFileAt(t, filepath.Join(home, rel))
		if v := CheckBrowserData(p, home); !v.Allowed {
			t.Errorf("%s refused: %+v", rel, v)
		}
		if v := CheckBrowserData(p, home, os.Getuid()+1); v.Allowed {
			t.Errorf("%s allowed for another owner", rel)
		}
		if v := Check(p); v.Allowed && (!strings.HasPrefix(rel, container) || strings.HasPrefix(rel, container+"Safari/")) {
			t.Errorf("%s: the ordinary check now allows it", rel)
		}
	}
	chrome := support + "Google/Chrome/"
	refused := []string{
		chrome + "Default/Login Data", chrome + "Default/Login Data-journal", chrome + "Default/Bookmarks",
		chrome + "Default/Web Data", chrome + "Default/Sessions/Session_1", chrome + "Default/Sessions",
		chrome + "Default/Preferences", chrome + "Default/History2", chrome + "Default/history", chrome + "Default/History-journal2",
		chrome + "Default2/History", chrome + "Profile x/History", chrome + "Profile 12345/History", chrome + "default/History",
		chrome + "System Profile/History", chrome + "History", chrome + "Default/Network/History", chrome + "Default/x/Cookies",
		support + "Microsoft Edge/Default/Login Data", support + "Vivaldi/Default/History",
		support + "Firefox/Profiles/abc.default-release/places.sqlite", support + "Firefox/Profiles/abc.default-release/key4.db",
		support + "Firefox/Profiles/abc.default-release/logins.json", support + "Firefox/Profiles/.hidden/cookies.sqlite",
		support + "Firefox/Profiles/a/b/cookies.sqlite", support + "Firefox/profiles.ini",
		"Library/Safari/Bookmarks.plist", "Library/Safari/LastSession.plist", "Library/Safari/Profiles/" + testUUID + "/History.db",
		container + "Safari/Profiles/not-a-uuid/History.db", container + "Safari/Profiles/" + testUUID + "/Bookmarks.plist",
		"Library/Cookies/Cookies.binarycookies",
	}
	for _, rel := range refused {
		// A name that differs only in case is the same file on this disk: it is
		// refused by its text.
		p := filepath.Join(home, rel)
		if _, err := os.Lstat(p); err != nil {
			browserFileAt(t, p)
		}
		if v := CheckBrowserData(p, home); v.Allowed {
			t.Errorf("%s allowed", rel)
		}
	}
	if v := CheckBrowserData(filepath.Join(home, allowed[0]), t.TempDir()); v.Allowed {
		t.Error("another home allowed")
	}
}

func TestBrowserDataRefusesLinks(t *testing.T) {
	home := t.TempDir()
	t.Cleanup(SetRootForTest(home))
	chrome := filepath.Join(home, support+"Google/Chrome")
	real := browserFileAt(t, filepath.Join(chrome, "Default/History"))
	mustLink := func(old, name string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(old, name); err != nil {
			t.Fatal(err)
		}
	}
	mustLink(filepath.Join(chrome, "Default"), filepath.Join(chrome, "Profile 1"))
	mustLink(real, filepath.Join(chrome, "Profile 2/History"))
	hard := filepath.Join(chrome, "Profile 3/History")
	if err := os.MkdirAll(filepath.Dir(hard), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(browserFileAt(t, filepath.Join(home, "other")), hard); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(chrome, "Profile 4/History")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{filepath.Join(chrome, "Profile 1/History"), filepath.Join(chrome, "Profile 2/History"), hard, dir} {
		if v := CheckBrowserData(p, home); v.Allowed {
			t.Errorf("%s allowed", p)
		}
	}
}
