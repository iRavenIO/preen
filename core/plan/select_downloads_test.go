//go:build preentest

package plan

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"
	"time"

	"gitlab.com/koushamad/preen/core/catalogue"
	"gitlab.com/koushamad/preen/core/paths"
	"gitlab.com/koushamad/preen/core/scanner"
)

// downloadsSession scans a fake home whose Downloads holds entries from several
// apps, with Cleanup in the same scan, so that one installer is Cleanup's.
func downloadsSession(t *testing.T) (*scanner.Session, map[string]scanner.Item) {
	t.Helper()
	home := t.TempDir()
	t.Cleanup(paths.SetRootForTest(home))
	t.Cleanup(scanner.SetLastUsedForTest(func(string) (time.Time, bool) { return time.Time{}, false }))
	from := map[string]string{
		"a.zip":       "0083;5f3e1a2b;Safari;U",
		"b.zip":       "0083;5f3e1a2b;Safari;U",
		"Win.utm":     "0083;5f3e1a2b;Safari;U",
		"stuff":       "0083;5f3e1a2b;Safari;U",
		"setup.dmg":   "0083;5f3e1a2b;Safari;U",
		"photo.heic":  "0081;5f3e1a2b;sharingd;",
		"c.zip":       "0083;5f3e1a2b;Safari Technology Preview;U",
		"$(touch x)":  "0083;5f3e1a2b;Safari;U",
		"nosource.sh": "",
	}
	t.Cleanup(scanner.SetQuarantineForTest(func(name string) ([]byte, bool) {
		v, ok := from[name]
		return []byte(v), ok && v != ""
	}))
	old := time.Now().Add(-400 * 24 * time.Hour)
	for name := range from {
		p := filepath.Join(home, "Downloads", name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if name == "stuff" {
			p = filepath.Join(home, "Downloads", "stuff", "Win.utm", "disk")
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		if name == "Win.utm" {
			if err := os.MkdirAll(p, 0o755); err != nil {
				t.Fatal(err)
			}
			p = filepath.Join(p, "disk")
		}
		if err := os.WriteFile(p, []byte("data"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(filepath.Join(home, "Downloads", name), old, old); err != nil {
			t.Fatal(err)
		}
	}
	cat, err := catalogue.Default()
	if err != nil {
		t.Fatal(err)
	}
	sc := &scanner.Scanner{Catalogue: cat, Now: func() time.Time { return time.Now().Add(100 * 24 * time.Hour) },
		Roots: func(string) ([]string, error) { return nil, nil },
		Open: func(_ context.Context, ts []scanner.OpenTarget) []scanner.OpenState {
			return make([]scanner.OpenState, len(ts))
		}}
	sess, err := sc.ScanWith(context.Background(), []string{"cleanup", "files"}, scanner.ScanOptions{Files: scanner.FilesOptions{MinSize: 10_000_000}}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	items := map[string]scanner.Item{}
	for _, it := range sess.Items() {
		items[it.Module+":"+filepath.Base(it.Path)] = it
	}
	return sess, items
}

func pathsOf(t *testing.T, sess *scanner.Session, ids []string) []string {
	t.Helper()
	var out []string
	for _, id := range ids {
		it, ok := sess.Item(id)
		if !ok {
			t.Fatalf("no item %s", id)
		}
		out = append(out, filepath.Base(it.Path))
	}
	sort.Strings(out)
	return out
}

// A source takes what the app downloaded and can be ticked: not the never-auto
// entry, which needs its own yes, and not the one Cleanup offers.
func TestSelectSourceTakesTheTickableEntriesOfOneApp(t *testing.T) {
	sess, items := downloadsSession(t)
	if it := items["files:setup.dmg"]; it.Elsewhere != "cleanup" || it.Source != "Safari" {
		t.Fatalf("the installer is Cleanup's in this session: %+v", it.FilesFields)
	}
	if it := items["files:Win.utm"]; it.Risk != catalogue.RiskNeverAuto || it.Source != "Safari" {
		t.Fatalf("the virtual machine: %+v", it)
	}
	res := SelectResult(sess, Selection{Sources: []string{"Safari"}})
	want := []string{"$(touch x)", "a.zip", "b.zip"}
	if got := pathsOf(t, sess, res.IDs); !reflect.DeepEqual(got, want) {
		t.Errorf("picked %v, want %v", got, want)
	}
	if len(res.Unmatched) != 0 || len(res.Refused) != 0 {
		t.Errorf("%+v", res)
	}
	if !reflect.DeepEqual(res.SourceLeftOut, []SourceLeftOut{{Source: "Safari", NeverAuto: 2, Elsewhere: 1}}) {
		t.Errorf("left out %+v", res.SourceLeftOut)
	}
	// A plain folder that holds a virtual machine needs its own yes as well.
	if it := items["files:stuff"]; it.Risk != catalogue.RiskNeverAuto || it.Holds != "Win.utm" || !it.Folder {
		t.Errorf("a folder holding a virtual machine: risk %q holds %q folder %v", it.Risk, it.Holds, it.Folder)
	}
	// Every picked item is the module's: review, Trash, none preselected.
	for _, id := range res.IDs {
		it, _ := sess.Item(id)
		if it.Module != "files" || it.Group != "downloads" || it.Risk != catalogue.RiskReview || it.Remove != catalogue.RemoveTrash || it.Preselected {
			t.Errorf("%+v", it)
		}
	}
	// A name is compared whole, without case; nothing is cut, trimmed or matched
	// as a pattern, and an app's name that only starts the same is another app.
	for _, name := range []string{"Safar", "Safari ", "safari*", "*", "", "Safari;", "Safari Tech", "../Safari", "Other "} {
		res := SelectResult(sess, Selection{Sources: []string{name}})
		if len(res.IDs) != 0 || len(res.Unmatched) != 1 || res.Unmatched[0].Kind != "source" {
			t.Errorf("%q: %+v", name, res)
		}
	}
	if res := SelectResult(sess, Selection{Sources: []string{"SAFARI"}}); len(res.IDs) != 3 {
		t.Errorf("case: %v", pathsOf(t, sess, res.IDs))
	}
	if res := SelectResult(sess, Selection{Sources: []string{"Safari Technology Preview"}}); !reflect.DeepEqual(pathsOf(t, sess, res.IDs), []string{"c.zip"}) {
		t.Errorf("another app of a similar name: %v", pathsOf(t, sess, res.IDs))
	}
	if res := SelectResult(sess, Selection{Sources: []string{"airdrop"}}); !reflect.DeepEqual(pathsOf(t, sess, res.IDs), []string{"photo.heic"}) {
		t.Errorf("AirDrop: %v", pathsOf(t, sess, res.IDs))
	}
	if res := SelectResult(sess, Selection{Sources: []string{"Other"}}); !reflect.DeepEqual(pathsOf(t, sess, res.IDs), []string{"nosource.sh"}) {
		t.Errorf("Other: %v", pathsOf(t, sess, res.IDs))
	}
	// An exception still takes an item out, and two sources add up.
	res = SelectResult(sess, Selection{Sources: []string{"Safari", "AirDrop"}, ExceptNamed: []string{items["files:a.zip"].ID}})
	if got := pathsOf(t, sess, res.IDs); !reflect.DeepEqual(got, []string{"$(touch x)", "b.zip", "photo.heic"}) {
		t.Errorf("two sources and an exception: %v", got)
	}
}

// A source takes nothing outside Downloads and nothing of another module, and
// the whole-group selectors of Downloads stay refused with a pointer.
func TestSelectSourceIsTheOnlyGroupSelectorOfDownloads(t *testing.T) {
	sess, _ := downloadsSession(t)
	for name, sel := range map[string]Selection{
		"group": {Groups: []string{"downloads"}},
		"rule":  {Rules: []string{"files.downloads"}},
		"all":   {All: true},
	} {
		res := SelectResult(sess, sel)
		if len(res.Refused) != 1 || res.Refused[0].Reason != RefusedFiles {
			t.Errorf("%s: %+v", name, res.Refused)
		}
		for _, id := range res.IDs {
			if it, _ := sess.Item(id); it.Module == "files" {
				t.Errorf("%s picked %s", name, it.Path)
			}
		}
	}
	// A source that no entry has, with Files not scanned, is a name that matches nothing.
	res := SelectResult(sess, Selection{Sources: []string{"Nobody"}})
	if len(res.IDs) != 0 || len(res.Unmatched) != 1 {
		t.Errorf("%+v", res)
	}
	if _, unmatched := Select(sess, Selection{Sources: []string{"Nobody"}}); len(unmatched) != 1 {
		t.Errorf("Select: %v", unmatched)
	}
	// An attribute cannot name another module's item: a source is not a path or a rule.
	for _, name := range []string{"cleanup", "files.downloads", "downloads", filepath.Join("/", "etc")} {
		if res := SelectResult(sess, Selection{Sources: []string{name}}); len(res.IDs) != 0 {
			t.Errorf("%q picked %v", name, pathsOf(t, sess, res.IDs))
		}
	}
}

// A folder and a file inside it: the folder takes the file along, so the file is
// refused as inside the selected one and the totals count the bytes once.
func TestFilesPlanRefusesAnItemInsideAnotherSelectedItem(t *testing.T) {
	f := newFilesEnv(t)
	f.file("dir", "Downloads/unpacked", func(it *scanner.Item) { it.Package, it.Folder = true, true; it.Group = "downloads" })
	f.file("in", "Downloads/unpacked/a.bin")
	f.file("deep", "Downloads/UNPACKED/sub/b.bin")
	f.file("lookalike", "Downloads/unpacked2/c.bin")
	f.file("other", "Movies/film.mov")
	pl, err := f.plan(Request{Items: []string{"in", "deep", "dir", "lookalike", "other"}})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, a := range pl.Accepted {
		got[a.Item.ID] = true
	}
	if !got["dir"] || !got["lookalike"] || !got["other"] || got["in"] || got["deep"] || len(pl.Accepted) != 3 {
		t.Errorf("accepted %v", got)
	}
	refused := map[string]Reason{}
	for _, r := range pl.Rejected {
		refused[r.ItemID] = r.Reason
	}
	if refused["in"] != ReasonInsideSelected || refused["deep"] != ReasonInsideSelected || len(pl.Rejected) != 2 {
		t.Errorf("rejected %+v", pl.Rejected)
	}
	if pl.Files == nil || pl.Files.Items != 3 || pl.Files.OnDisk != 3*(100<<20) {
		t.Errorf("totals count a path twice: %+v", pl.Files)
	}
	// The file alone is fine.
	if pl := f.one(t, "in"); len(pl.Accepted) != 1 {
		t.Errorf("alone: %+v", pl)
	}
}
