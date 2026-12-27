//go:build preentest

package scanner

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/catalogue"
)

func scanWith(t *testing.T, sc *Scanner) *Session {
	t.Helper()
	s, err := sc.Scan(context.Background(), []string{"cleanup"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// fakeOwners says which owners run, with a display name for each.
func fakeOwners(running map[string]string) func() (OwnerCheck, error) {
	return func() (OwnerCheck, error) {
		return OwnerCheck{
			Running: func(owners []string) (bool, string, error) {
				for _, o := range owners {
					if _, ok := running[o]; ok {
						return true, o, nil
					}
				}
				return false, "", nil
			},
			Name: func(o string) string { return running[o] },
		}, nil
	}
}

func blockedHome(t *testing.T) string {
	t.Helper()
	home := fakeHome(t)
	mkfile(t, filepath.Join(home, "Library/Caches/org.mozilla.firefox/f"), 10)
	mkfile(t, filepath.Join(home, "Library/Caches/com.example.idle/f"), 10)
	mkfile(t, filepath.Join(home, "Library/Caches/plain/f"), 10)
	return home
}

func TestBlockedByRunningOwner(t *testing.T) {
	home := blockedHome(t)
	sc := &Scanner{Catalogue: load(t, cachesRule()...), Owners: fakeOwners(map[string]string{"org.mozilla.firefox": "Firefox"})}
	s := scanWith(t, sc)
	ff := byRel(t, home, s, "Library/Caches/org.mozilla.firefox")
	if ff.Blocked != BlockedOwnerRunning || ff.BlockedBy != "Firefox" || ff.Preselected {
		t.Errorf("running owner: %+v", ff)
	}
	for _, rel := range []string{"Library/Caches/com.example.idle", "Library/Caches/plain"} {
		it := byRel(t, home, s, rel)
		if it.Blocked != "" || it.BlockedBy != "" || !it.Preselected {
			t.Errorf("%s: %+v", rel, it)
		}
	}
}

func TestBlockedNameFallsBackToTheOwner(t *testing.T) {
	home := blockedHome(t)
	owners := func() (OwnerCheck, error) {
		return OwnerCheck{Running: func(o []string) (bool, string, error) { return true, o[0], nil }}, nil
	}
	s := scanWith(t, &Scanner{Catalogue: load(t, cachesRule()...), Owners: owners})
	if it := byRel(t, home, s, "Library/Caches/com.example.idle"); it.BlockedBy != "com.example.idle" {
		t.Errorf("BlockedBy = %q", it.BlockedBy)
	}
}

func TestBlockedUnknownWhenTheCheckFails(t *testing.T) {
	home := blockedHome(t)
	owners := func() (OwnerCheck, error) {
		return OwnerCheck{Running: func([]string) (bool, string, error) { return false, "", errors.New("incomplete") }}, nil
	}
	s := scanWith(t, &Scanner{Catalogue: load(t, cachesRule()...), Owners: owners})
	it := byRel(t, home, s, "Library/Caches/com.example.idle")
	if it.Blocked != BlockedOwnerUnknown || it.BlockedBy != "" || it.Preselected {
		t.Errorf("failing check: %+v", it)
	}
	if p := byRel(t, home, s, "Library/Caches/plain"); p.Blocked != "" || !p.Preselected {
		t.Errorf("an item with no owners must never be blocked: %+v", p)
	}
}

func TestBlockedUnknownWhenTheSnapshotFails(t *testing.T) {
	home := blockedHome(t)
	owners := func() (OwnerCheck, error) { return OwnerCheck{}, errors.New("no process list") }
	s := scanWith(t, &Scanner{Catalogue: load(t, cachesRule()...), Owners: owners})
	for rel, want := range map[string]string{
		"Library/Caches/org.mozilla.firefox": BlockedOwnerUnknown,
		"Library/Caches/com.example.idle":    BlockedOwnerUnknown,
		"Library/Caches/plain":               "",
	} {
		if got := byRel(t, home, s, rel).Blocked; got != want {
			t.Errorf("%s: blocked = %q, want %q", rel, got, want)
		}
	}
}

func TestOneSnapshotPerScan(t *testing.T) {
	blockedHome(t)
	n := 0
	owners := func() (OwnerCheck, error) {
		n++
		return OwnerCheck{Running: func([]string) (bool, string, error) { return false, "", nil }}, nil
	}
	scanWith(t, &Scanner{Catalogue: load(t, cachesRule()...), Owners: owners})
	if n != 1 {
		t.Errorf("%d snapshots, want 1", n)
	}
}

func TestNoOwnerSeamMarksNothing(t *testing.T) {
	home := blockedHome(t)
	s := scanWith(t, &Scanner{Catalogue: load(t, cachesRule()...)})
	for _, it := range s.Items() {
		if it.Blocked != "" || it.BlockedBy != "" || !it.Preselected {
			t.Errorf("%s: %+v", it.Path, it)
		}
	}
	if byRel(t, home, s, "Library/Caches/org.mozilla.firefox").Owners == nil {
		t.Error("the owners should still be listed")
	}
}

func TestPartialAndReviewAreNotPreselected(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads everything")
	}
	home := fakeHome(t)
	mkfile(t, filepath.Join(home, "Library/Caches/app/ok/f"), 3000)
	mkfile(t, filepath.Join(home, "Library/Caches/app/locked/g"), 9000)
	locked := filepath.Join(home, "Library/Caches/app/locked")
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(locked, 0o755) })
	mkfile(t, filepath.Join(home, "Work/r/a/f"), 10)
	c := load(t, spec{id: "safe", paths: []string{"~/Library/Caches/*"}},
		spec{id: "rev", group: "r", risk: "review", remove: "trash", paths: []string{"~/Work/r/*"}})
	s := scan(t, c, time.Time{})
	if it := byRel(t, home, s, "Library/Caches/app"); !it.Partial || it.Preselected {
		t.Errorf("partial item: %+v", it)
	}
	if it := byRel(t, home, s, "Work/r/a"); it.Preselected {
		t.Errorf("review item: %+v", it)
	}
}

func TestOpenReason(t *testing.T) {
	wrap := func(e error) error { return &os.PathError{Op: "open", Path: "/x", Err: e} }
	for _, tt := range []struct {
		err  error
		want string
	}{
		{unix.EPERM, ReasonNoAccess},
		{wrap(unix.EPERM), ReasonNoAccess},
		{unix.EACCES, ReasonUnreadable},
		{wrap(unix.EACCES), ReasonUnreadable},
		{wrap(unix.EIO), ReasonUnreadable},
		{errors.New("other"), ReasonUnreadable},
	} {
		if got := openReason(tt.err); got != tt.want {
			t.Errorf("openReason(%v) = %q, want %q", tt.err, got, tt.want)
		}
	}
}

// groupCat has three groups: two safe ones and a trash group.
func groupCat(t *testing.T) *catalogue.Catalogue {
	t.Helper()
	return load(t,
		spec{id: "a1", group: "ga", paths: []string{"~/Library/Caches/*"}},
		spec{id: "a2", group: "ga", paths: []string{"~/Library/Logs/*"}},
		spec{id: "b1", group: "gb", risk: "review", remove: "trash", paths: []string{"~/Work/r/*"}},
		spec{id: "t1", group: catalogue.GroupTrash, risk: "review", paths: []string{"~/.Trash/*"}},
	)
}

func TestGroupSummaries(t *testing.T) {
	home := fakeHome(t)
	mkfile(t, filepath.Join(home, "Library/Caches/one/f"), 5000)
	mkfile(t, filepath.Join(home, "Library/Logs/two.log"), 5000)
	mkfile(t, filepath.Join(home, "Work/r/x/f"), 5000)
	s := scan(t, groupCat(t), time.Time{})
	got := s.Groups()
	if len(got) != 3 {
		t.Fatalf("groups = %+v", got)
	}
	wantOrder := []string{"ga", "gb", "trash"}
	for i, g := range got {
		if g.ID != wantOrder[i] {
			t.Errorf("group %d = %q, want %q", i, g.ID, wantOrder[i])
		}
	}
	ga, gb, tr := got[0], got[1], got[2]
	if !reflect.DeepEqual(ga.Rules, []string{"a1", "a2"}) || ga.Items != 2 || ga.Selected != 2 ||
		ga.Size != ga.SelectedSize || ga.Size == 0 || ga.State != GroupOK {
		t.Errorf("ga = %+v", ga)
	}
	if gb.Items != 1 || gb.Size == 0 || gb.Selected != 0 || gb.SelectedSize != 0 || gb.State != GroupOK {
		t.Errorf("gb = %+v", gb)
	}
	if tr.Items != 0 || tr.Size != 0 || tr.State != GroupEmpty || !reflect.DeepEqual(tr.Rules, []string{"t1"}) {
		t.Errorf("trash = %+v", tr)
	}
}

func TestGroupSummaryNoAccessKeepsItems(t *testing.T) {
	fakeHome(t)
	cat := groupCat(t)
	s := newSession([]string{"cleanup"}, cat.Module("cleanup"))
	s.note(RuleNote{RuleID: "t1", Path: "/x", Reason: ReasonNoAccess})
	s.note(RuleNote{RuleID: "b1", Path: "/y", Reason: ReasonUnreadable})
	s.add(Item{ID: "i", Group: "gb", SizeOnDisk: 10})
	s.add(Item{ID: "j", Group: catalogue.GroupTrash, SizeOnDisk: 10, Preselected: true})
	states := map[string]string{}
	for _, g := range s.Groups() {
		states[g.ID] = g.State
	}
	want := map[string]string{"ga": GroupEmpty, "gb": GroupOK, "trash": GroupOK}
	if !reflect.DeepEqual(states, want) {
		t.Errorf("states = %v, want %v", states, want)
	}
}

func groupByID(t *testing.T, s *Session, id string) GroupSummary {
	t.Helper()
	for _, g := range s.Groups() {
		if g.ID == id {
			return g
		}
	}
	t.Fatalf("no group %q", id)
	return GroupSummary{}
}

func TestGroupsKeepItemsWhenOneFolderIsUnreadable(t *testing.T) {
	fakeHome(t)
	s := newSession([]string{"cleanup"}, groupCat(t).Module("cleanup"))
	s.note(RuleNote{RuleID: "b1", Path: "/y", Reason: ReasonNoAccess})
	s.add(Item{ID: "i", Group: "gb", SizeOnDisk: 10})
	g := groupByID(t, s, "gb")
	if g.State != GroupOK || !g.Unread || g.Items != 1 || g.Size != 10 {
		t.Errorf("gb = %+v", g)
	}
	if other := groupByID(t, s, "ga"); other.Unread {
		t.Errorf("ga = %+v", other)
	}
}

func TestGroupsNoAccessOnlyWhenNothingIsListed(t *testing.T) {
	fakeHome(t)
	s := newSession([]string{"cleanup"}, groupCat(t).Module("cleanup"))
	s.note(RuleNote{RuleID: "t1", Path: "/x", Reason: ReasonNoAccess})
	s.note(RuleNote{RuleID: "b1", Path: "/y", Reason: ReasonNoAccess})
	s.add(Item{ID: "i", Group: "gb", SizeOnDisk: 10, Blocked: BlockedOwnerUnexpected})
	if g := groupByID(t, s, "trash"); g.State != GroupNoAccess || !g.Unread {
		t.Errorf("trash = %+v", g)
	}
	if g := groupByID(t, s, "gb"); g.State != GroupEmpty || !g.Unread || g.Cannot != 1 {
		t.Errorf("gb = %+v", g)
	}
}

func TestOtherVolumeNotes(t *testing.T) {
	fakeHome(t)
	vols := []string{"/Volumes/Backup", "/Volumes/Stick"}
	s := scanWith(t, &Scanner{Catalogue: groupCat(t), Volumes: func() []string { return vols }})
	var got []RuleNote
	for _, n := range s.Notes() {
		if n.Reason == ReasonOtherVolume {
			got = append(got, n)
		}
	}
	want := []RuleNote{
		{RuleID: "t1", Path: "/Volumes/Backup", Reason: ReasonOtherVolume},
		{RuleID: "t1", Path: "/Volumes/Stick", Reason: ReasonOtherVolume},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("notes = %v, want %v", got, want)
	}
}

func TestNoOtherVolumeNoteWithoutTrashGroup(t *testing.T) {
	fakeHome(t)
	called := false
	sc := &Scanner{Catalogue: load(t, cachesRule()...), Volumes: func() []string { called = true; return []string{"/Volumes/X"} }}
	s := scanWith(t, sc)
	if len(s.Notes()) != 0 || called {
		t.Errorf("notes = %v, volumes asked = %v", s.Notes(), called)
	}
}

func TestTestBuildFindsNoVolumes(t *testing.T) {
	fakeHome(t)
	s := scanWith(t, &Scanner{Catalogue: groupCat(t)})
	for _, n := range s.Notes() {
		if n.Reason == ReasonOtherVolume {
			t.Errorf("unexpected note %v", n)
		}
	}
}

func TestOtherVolumesFilter(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"Macintosh HD", "Backup", "Home", "Stick", "file", "Gone"} {
		if err := os.Mkdir(filepath.Join(dir, n), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	info := map[string]volInfo{
		dir:                                {dev: 1, dir: true},
		filepath.Join(dir, "Macintosh HD"): {dev: 1, dir: false}, // a link to /
		filepath.Join(dir, "Backup"):       {dev: 2, dir: true},
		filepath.Join(dir, "Home"):         {dev: 3, dir: true}, // the home folder's volume
		filepath.Join(dir, "Stick"):        {dev: 4, dir: true},
		filepath.Join(dir, "file"):         {dev: 5, dir: false},
		filepath.Join(dir, "Gone"):         {dev: 6, dir: true},
	}
	stat := func(p string) (volInfo, error) {
		if filepath.Base(p) == "Gone" {
			return volInfo{}, os.ErrNotExist
		}
		return info[p], nil
	}
	got, err := otherVolumes(dir, 3, stat)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{filepath.Join(dir, "Backup"), filepath.Join(dir, "Stick")}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("volumes = %v, want %v", got, want)
	}
	if got, err := otherVolumes(filepath.Join(dir, "missing"), 3, func(string) (volInfo, error) { return volInfo{}, os.ErrNotExist }); got != nil || err == nil {
		t.Errorf("missing root: %v, %v", got, err)
	}
}

func TestLstatVolSeesLinksAndDirs(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "d"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dir, filepath.Join(dir, "l")); err != nil {
		t.Fatal(err)
	}
	if v, err := lstatVol(filepath.Join(dir, "d")); err != nil || !v.dir {
		t.Errorf("dir: %+v %v", v, err)
	}
	if v, err := lstatVol(filepath.Join(dir, "l")); err != nil || v.dir {
		t.Errorf("link: %+v %v", v, err)
	}
}

func TestBlockedBackgroundIsCarried(t *testing.T) {
	home := blockedHome(t)
	owners := func() (OwnerCheck, error) {
		return OwnerCheck{
			Running:    func(o []string) (bool, string, error) { return true, o[0], nil },
			Background: func(who string) bool { return who == "org.mozilla.firefox" },
		}, nil
	}
	s := scanWith(t, &Scanner{Catalogue: load(t, cachesRule()...), Owners: owners})
	if it := byRel(t, home, s, "Library/Caches/org.mozilla.firefox"); !it.BlockedBackground || it.Blocked != BlockedOwnerRunning {
		t.Errorf("background owner: %+v", it)
	}
	if it := byRel(t, home, s, "Library/Caches/com.example.idle"); it.BlockedBackground {
		t.Errorf("app owner: %+v", it)
	}
}
