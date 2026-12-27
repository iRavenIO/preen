//go:build preentest

package scanner

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/paths"
)

const recentIn = paths.RecentFolder + "/com.apple.LSSharedFileList."

func recentPut(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func recentItems(s *Session) map[string]Item {
	out := map[string]Item{}
	for _, it := range s.Items() {
		if it.Group == catalogue.SourceRecentItems {
			out[it.Title] = it
		}
	}
	return out
}

func TestPrivacyListsRecentItemsAsAtMostFour(t *testing.T) {
	home := browserHome(t)
	for _, rel := range []string{
		recentIn + "RecentApplications.sfl3", recentIn + "RecentDocuments.sfl2", recentIn + "RecentServers.sfl3",
		recentIn + "RecentHosts.sfl3", recentIn + "FavoriteItems.sfl3", recentIn + "FavoriteVolumes.sfl3",
		paths.RecentAppFolder + "/b.app.sfl3", paths.RecentAppFolder + "/a.app.sfl2", paths.RecentAppFolder + "/a.app.sfl3",
		paths.RecentAppFolder + "/.DS_Store",
	} {
		recentPut(t, filepath.Join(home, rel), "x")
	}
	items := recentItems(privacyScan(t, nil))
	if len(items) != 4 {
		t.Fatalf("items = %+v", items)
	}
	for title, want := range map[string][]string{
		"Recent apps":          {"com.apple.LSSharedFileList.RecentApplications.sfl3"},
		"Recent documents":     {"com.apple.LSSharedFileList.RecentDocuments.sfl2"},
		"Recent servers":       {"com.apple.LSSharedFileList.RecentHosts.sfl3", "com.apple.LSSharedFileList.RecentServers.sfl3"},
		"Recent items of apps": {"a.app.sfl2", "a.app.sfl3", "b.app.sfl3"},
	} {
		it := items[title]
		if got := it.MemberNames(); !slices.Equal(got, want) {
			t.Errorf("%s members = %v", title, got)
		}
		if it.Risk != catalogue.RiskNeverAuto || it.Preselected || len(it.Owners) != 0 || it.Blocked != "" ||
			!strings.Contains(it.Note, "favourites in the Finder sidebar stay.") {
			t.Errorf("%s = %+v", title, it)
		}
	}
	if n := items["Recent items of apps"].Note; !strings.HasPrefix(n, "Lists of 2 apps. ") {
		t.Errorf("note = %q", n)
	}
}

// A fault of one list leaves that list out, with its note; the others are
// offered.
func TestPrivacyLeavesOutOnlyTheFaultyListOfRecentItems(t *testing.T) {
	home := browserHome(t)
	recentPut(t, filepath.Join(home, recentIn+"RecentHosts.sfl3"), "x")
	if err := os.Mkdir(filepath.Join(home, recentIn+"RecentServers.sfl3"), 0o755); err != nil {
		t.Fatal(err)
	}
	recentPut(t, filepath.Join(home, paths.RecentAppFolder+"/a.sfl3"), "x")
	if err := os.Symlink("a.sfl3", filepath.Join(home, paths.RecentAppFolder+"/b.sfl3")); err != nil {
		t.Fatal(err)
	}
	recentPut(t, filepath.Join(home, paths.RecentAppFolder+"/c.sfl3"), "x")
	if err := os.Link(filepath.Join(home, paths.RecentAppFolder+"/c.sfl3"), filepath.Join(home, "other")); err != nil {
		t.Fatal(err)
	}
	s := privacyScan(t, nil)
	items := recentItems(s)
	for title, want := range map[string][]string{
		"Recent servers":       {"com.apple.LSSharedFileList.RecentHosts.sfl3"},
		"Recent items of apps": {"a.sfl3"},
	} {
		it := items[title]
		if got := it.MemberNames(); !slices.Equal(got, want) {
			t.Errorf("%s members = %v", title, got)
		}
	}
	for _, name := range []string{"RecentServers.sfl3", "b.sfl3", "c.sfl3"} {
		if !strings.Contains(fmt.Sprintf("%+v", s), name) {
			t.Errorf("no note of %s", name)
		}
	}
}

// A kind whose only list is faulty is not offered.
func TestPrivacyOffersNoRecentItemWithoutASoundList(t *testing.T) {
	home := browserHome(t)
	recentPut(t, filepath.Join(home, "other"), "x")
	recentPut(t, filepath.Join(home, paths.RecentAppFolder, ".keep"), "")
	if err := os.Symlink(filepath.Join(home, "other"), filepath.Join(home, paths.RecentAppFolder+"/b.sfl3")); err != nil {
		t.Fatal(err)
	}
	if items := recentItems(privacyScan(t, nil)); len(items) != 0 {
		t.Errorf("items = %+v", items)
	}
}

func TestPrivacyTakesTheFirstListsOfApps(t *testing.T) {
	home := browserHome(t)
	for i := 0; i <= MaxAppLists; i++ {
		recentPut(t, filepath.Join(home, paths.RecentAppFolder, fmt.Sprintf("app%05d.sfl3", i)), "")
	}
	s := privacyScan(t, nil)
	it := recentItems(s)["Recent items of apps"]
	if len(it.Members) != MaxAppLists || it.Members[MaxAppLists-1].Path != fmt.Sprintf("app%05d.sfl3", MaxAppLists-1) {
		t.Fatalf("%d members", len(it.Members))
	}
	if !strings.Contains(fmt.Sprintf("%+v", s), "only the first 5000 lists") {
		t.Error("no note")
	}
}
