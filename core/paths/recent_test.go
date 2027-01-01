//go:build preentest

package paths

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

const (
	recentIn  = RecentFolder + "/com.apple.LSSharedFileList."
	appListIn = RecentAppFolder + "/"
)

func TestRecentListLetsThroughEachNameAndEnding(t *testing.T) {
	home := t.TempDir()
	t.Cleanup(SetRootForTest(home))
	var rels []string
	for _, ending := range []string{".sfl", ".sfl2", ".sfl3", ".sfl4"} {
		for _, n := range []string{"RecentApplications", "RecentDocuments", "RecentServers", "RecentHosts"} {
			rels = append(rels, recentIn+n+ending)
		}
		rels = append(rels, appListIn+"com.example.my-app_2"+ending, appListIn+"An App"+ending)
	}
	for _, rel := range rels {
		p := browserFileAt(t, filepath.Join(home, rel))
		if v := CheckRecentList(p, home); !v.Allowed {
			t.Errorf("%s refused: %+v", rel, v)
		}
		// Only the allowance lets it through.
		c, err := NewChecker()
		if err != nil {
			t.Fatal(err)
		}
		if v := c.Check(p); v.Allowed {
			t.Errorf("%s is not protected", rel)
		}
	}
}

func TestRecentListRefusesTheNeighbours(t *testing.T) {
	home := t.TempDir()
	t.Cleanup(SetRootForTest(home))
	refused := []string{
		recentIn + "FavoriteItems.sfl3", recentIn + "FavoriteVolumes.sfl3", recentIn + "ProjectsItems.sfl3",
		recentIn + "iCloudItems.sfl4", recentIn + "MediaFavorites.sfl2",
		recentIn + "RecentApplicationsX.sfl3", recentIn + "RecentApplications.sfl5", recentIn + "RecentApplications.SFL3",
		recentIn + "recentdocuments.sfl3", recentIn + "RecentDocuments", recentIn + "RecentDocuments.sfl3.bak",
		RecentFolder + "/RecentDocuments.sfl3", appListIn + ".hidden.sfl3", appListIn + "a(1).sfl3",
		appListIn + "x/com.example.app.sfl3", appListIn + "com.example.app.plist",
		RecentFolder + "/com.apple.LSSharedFileList.Other/com.example.app.sfl3",
		"Library/Application Support/com.apple.sharedfilelistX/com.apple.LSSharedFileList.RecentDocuments.sfl3",
	}
	for _, rel := range refused {
		p := filepath.Join(home, rel)
		if _, err := os.Lstat(p); err != nil {
			browserFileAt(t, p)
		}
		if v := CheckRecentList(p, home); v.Allowed {
			t.Errorf("%s allowed", rel)
		}
	}
	c, err := NewChecker()
	if err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{RecentFolder, RecentAppFolder, recentIn + "FavoriteItems.sfl3"} {
		if v := c.Check(filepath.Join(home, rel)); v.Allowed {
			t.Errorf("%s is not protected", rel)
		}
	}
}

func TestRecentListRefusesWhatIsNotAPlainFileOfThePerson(t *testing.T) {
	home := t.TempDir()
	t.Cleanup(SetRootForTest(home))
	at := func(name string) string { return filepath.Join(home, appListIn+name+".sfl3") }
	real := browserFileAt(t, at("real"))
	if err := os.Symlink(real, at("link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(browserFileAt(t, filepath.Join(home, "other")), at("hard")); err != nil {
		t.Fatal(err)
	}
	if err := unix.Mkfifo(at("fifo"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(at("folder"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"link", "hard", "fifo", "folder"} {
		if v := CheckRecentList(at(n), home); v.Allowed {
			t.Errorf("%s allowed", n)
		}
	}
	if v := CheckRecentList(real, home, os.Getuid()+1); v.Allowed {
		t.Error("another owner allowed")
	}
	if v := CheckRecentList(real, t.TempDir()); v.Allowed {
		t.Error("another home allowed")
	}
}

// A kept Checker saves only the protected lists: each file is looked at anew.
func TestAKeptCheckerJudgesARecentListLikeTheFunction(t *testing.T) {
	home := t.TempDir()
	t.Cleanup(SetRootForTest(home))
	c, err := NewChecker()
	if err != nil {
		t.Fatal(err)
	}
	p := browserFileAt(t, filepath.Join(home, appListIn+"com.example.app.sfl3"))
	other := browserFileAt(t, filepath.Join(home, recentIn+"FavoriteItems.sfl3"))
	same := func(path, home string, want bool, uid ...int) {
		t.Helper()
		kept, fresh := c.CheckRecentList(path, home, uid...), CheckRecentList(path, home, uid...)
		if kept != fresh || kept.Allowed != want {
			t.Errorf("%s: kept %+v, fresh %+v, want allowed %v", path, kept, fresh, want)
		}
	}
	same(p, home, true)
	same(other, home, false)
	same(p, t.TempDir(), false)
	same(p, home, false, os.Getuid()+1)
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	same(p, home, false)
	if err := os.Symlink(other, p); err != nil {
		t.Fatal(err)
	}
	same(p, home, false)
	same(other, home, false)
}
