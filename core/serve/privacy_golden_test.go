//go:build preentest

package serve

import (
	"path/filepath"
	"testing"
)

func TestGoldenPrivacy(t *testing.T) {
	var dir string
	runGolden(t, "privacy", func(home string) {
		dir = filepath.Join(home, "Library/Application Support/Microsoft Edge/Default")
		for _, n := range []string{"History", "History-wal", "Network/Cookies", "Login Data"} {
			put(t, filepath.Join(dir, n), n)
		}
	})
	for _, n := range []string{"History", "History-wal", "Network/Cookies"} {
		if exists(filepath.Join(dir, n)) {
			t.Errorf("%s is still there", n)
		}
	}
	if !exists(filepath.Join(dir, "Login Data")) {
		t.Error("Login Data is gone")
	}
}

func TestGoldenRecentItems(t *testing.T) {
	var dir string
	runGolden(t, "recent", func(home string) {
		dir = filepath.Join(home, "Library/Application Support/com.apple.sharedfilelist")
		for _, n := range []string{"RecentDocuments.sfl3", "RecentServers.sfl3", "RecentHosts.sfl3", "FavoriteItems.sfl3"} {
			put(t, filepath.Join(dir, "com.apple.LSSharedFileList."+n), n)
		}
		put(t, filepath.Join(dir, "com.apple.LSSharedFileList.ApplicationRecentDocuments/com.example.app.sfl3"), "a")
	})
	if !exists(filepath.Join(dir, "com.apple.LSSharedFileList.FavoriteItems.sfl3")) {
		t.Error("the favourites are gone")
	}
	if exists(filepath.Join(dir, "com.apple.LSSharedFileList.RecentHosts.sfl3")) {
		t.Error("the list is still there")
	}
}
