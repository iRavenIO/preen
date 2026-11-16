//go:build preentest

package plan

import (
	"bytes"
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

// filesSession scans two large files of a fake home, with Cleanup in the same
// scan when asked, and returns the session and the items by file name.
func filesSession(t *testing.T, modules ...string) (*scanner.Session, map[string]scanner.Item) {
	t.Helper()
	home := t.TempDir()
	t.Cleanup(paths.SetRootForTest(home))
	t.Cleanup(scanner.SetLastUsedForTest(func(string) (time.Time, bool) { return time.Time{}, false }))
	for _, rel := range []string{"Movies/a.mov", "Movies/b.mov"} {
		p := filepath.Join(home, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, bytes.Repeat([]byte{1}, 10_000_000+4096), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(home, "Library/Caches/plaincache"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "Library/Caches/plaincache/f"), []byte("cache"), 0o644); err != nil {
		t.Fatal(err)
	}
	cat, err := catalogue.Default()
	if err != nil {
		t.Fatal(err)
	}
	sc := &scanner.Scanner{Catalogue: cat, Now: func() time.Time { return time.Now().Add(100 * 24 * time.Hour) },
		Open: func(_ context.Context, ts []scanner.OpenTarget) []scanner.OpenState {
			return make([]scanner.OpenState, len(ts))
		}}
	sess, err := sc.ScanWith(context.Background(), modules, scanner.ScanOptions{Files: scanner.FilesOptions{MinSize: 10_000_000}}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	items := map[string]scanner.Item{}
	for _, it := range sess.Items() {
		items[it.Module+":"+filepath.Base(it.Path)] = it
	}
	return sess, items
}

// There is no select-all across the module: --all, a group and a rule of Files
// pick nothing of it and are reported as refused, so that the command stops with
// a pointer to --item.
func TestSelectFilesHasNoWholeModuleSelector(t *testing.T) {
	sess, items := filesSession(t, "cleanup", "files")
	for name, sel := range map[string]Selection{
		"all":   {All: true},
		"group": {Groups: []string{"large-old"}},
		"rule":  {Rules: []string{"files.large-old"}},
	} {
		res := SelectResult(sess, sel)
		if len(res.Refused) != 1 || res.Refused[0].Module != "files" || res.Refused[0].Reason != RefusedFiles {
			t.Errorf("%s: refused %+v", name, res.Refused)
		}
		for _, id := range res.IDs {
			if it, _ := sess.Item(id); it.Module == "files" {
				t.Errorf("%s: picked %s", name, it.Path)
			}
		}
		// The caller that knows only unmatched names stops too.
		if _, unmatched := Select(sess, sel); len(unmatched) == 0 {
			t.Errorf("%s: Select does not report the refusal", name)
		}
	}
	// Taken together with an item, the refusal still stands and the item is picked.
	res := SelectResult(sess, Selection{All: true, Named: []string{items["files:a.mov"].ID}})
	if len(res.Refused) != 1 {
		t.Errorf("refused %+v", res.Refused)
	}
	// The ids of the other module are not affected by the refusal of this one.
	if res := SelectResult(sess, Selection{Groups: []string{"user-caches"}}); len(res.Refused) != 0 || len(res.IDs) != 1 {
		t.Errorf("another module: %+v", res)
	}
}

// Nothing of Files is ticked for the person: a selection with no name picks none.
func TestSelectFilesTakesOnlyWhatIsNamed(t *testing.T) {
	sess, items := filesSession(t, "files")
	if res := SelectResult(sess, Selection{}); len(res.IDs) != 0 || len(res.Refused) != 0 {
		t.Errorf("nothing named: %+v", res)
	}
	a, b := items["files:a.mov"], items["files:b.mov"]
	res := SelectResult(sess, Selection{Named: []string{a.ID, b.Path}})
	got := append([]string(nil), res.IDs...)
	want := []string{a.ID, b.ID}
	sort.Strings(got)
	sort.Strings(want)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ids %v, want %v", got, want)
	}
	res = SelectResult(sess, Selection{Named: []string{a.ID, b.ID}, ExceptNamed: []string{b.ID}})
	if !reflect.DeepEqual(res.IDs, []string{a.ID}) {
		t.Errorf("with an exception: %v", res.IDs)
	}
	// A path above the items names nothing.
	res = SelectResult(sess, Selection{Named: []string{filepath.Dir(a.Path)}})
	if len(res.IDs) != 0 || len(res.Unmatched) != 1 {
		t.Errorf("a folder: %+v", res)
	}
	// Every item of the module is review or never-auto and goes to the Trash.
	for _, it := range items {
		if it.Preselected || it.Remove != catalogue.RemoveTrash {
			t.Errorf("%+v", it)
		}
	}
}

// Without the module in the scan a files group is a name that matches nothing, as
// any unknown group is.
func TestSelectFilesGroupWithoutTheModuleIsUnmatched(t *testing.T) {
	sess, _ := filesSession(t, "cleanup")
	res := SelectResult(sess, Selection{Groups: []string{"large-old"}})
	if len(res.Refused) != 0 || len(res.Unmatched) != 1 {
		t.Errorf("%+v", res)
	}
}
