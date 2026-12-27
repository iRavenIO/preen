//go:build preentest

package scanner

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/dupes"
	"github.com/iRavenIO/preen/core/fsx"
)

// dupSize is above the floor of the duplicate scan (100,000 bytes).
const dupSize = 120_000

// dupfile writes a file whose content depends on the seed only.
func dupfile(t *testing.T, path string, seed byte, size int) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	b := make([]byte, size)
	for i := range b {
		b[i] = byte(i*7) + seed
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
	old(t, path)
}

// dupScanner is a scanner whose process policies are a no-op: a test must not
// change the policies of the test process.
func dupScanner(t *testing.T) *Scanner {
	sc := filesScanner(t)
	sc.Policy = func() error { return nil }
	return sc
}

// dupOpts asks for the duplicate scan with a least size above the test files, so
// that only the Downloads list and the duplicates offer them.
func dupOpts(folder string) FilesOptions {
	return FilesOptions{MinSize: 1_000_000, Folder: folder, Duplicates: true}
}

func dupItems(s *Session) []Item {
	var out []Item
	for _, it := range s.Items() {
		if it.DupGroup != "" {
			out = append(out, it)
		}
	}
	return out
}

func byGroup(items []Item) map[string][]Item {
	m := map[string][]Item{}
	for _, it := range items {
		m[it.DupGroup] = append(m[it.DupGroup], it)
	}
	return m
}

// The scan reads contents only when asked: without the option nothing is a
// duplicate and the group does not exist.
func TestDupScanOffByDefault(t *testing.T) {
	home := filesTest(t)
	dupfile(t, filepath.Join(home, "Documents", "a.bin"), 1, dupSize)
	dupfile(t, filepath.Join(home, "Documents", "b.bin"), 1, dupSize)
	s := scanFilesWith(t, dupScanner(t), FilesOptions{MinSize: 1_000_000})
	if len(s.Items()) != 0 || len(dupItems(s)) != 0 {
		t.Fatalf("items %d", len(s.Items()))
	}
	for _, g := range s.Groups() {
		if g.ID == GroupDuplicates {
			t.Fatalf("group %q listed without the option", g.ID)
		}
	}
}

// Groups, the item fields, one DupKeep per group, nothing selected.
func TestDupScanGroupsAndMarks(t *testing.T) {
	home := filesTest(t)
	dupfile(t, filepath.Join(home, "Documents", "a.bin"), 1, dupSize)
	dupfile(t, filepath.Join(home, "Pictures", "x", "a-copy.bin"), 1, dupSize)
	dupfile(t, filepath.Join(home, "Movies", "a3.bin"), 1, dupSize)
	dupfile(t, filepath.Join(home, "Documents", "other.bin"), 2, dupSize)
	dupfile(t, filepath.Join(home, "Documents", "other2.bin"), 2, dupSize)
	dupfile(t, filepath.Join(home, "Documents", "unique.bin"), 3, dupSize)
	dupfile(t, filepath.Join(home, "Documents", "tiny1.bin"), 4, 5000)
	dupfile(t, filepath.Join(home, "Documents", "tiny2.bin"), 4, 5000)
	s := scanFilesWith(t, dupScanner(t), dupOpts(""))
	items := dupItems(s)
	groups := byGroup(items)
	if len(items) != 5 || len(groups) != 2 {
		t.Fatalf("%d items in %d groups", len(items), len(groups))
	}
	var sizes []int
	for id, g := range groups {
		sizes = append(sizes, len(g))
		keeps := 0
		for _, it := range g {
			if it.DupGroup != id || it.Group != GroupDuplicates || it.RuleID != RuleDuplicates || it.Module != FilesModule {
				t.Errorf("%s: group %q rule %q", it.Path, it.Group, it.RuleID)
			}
			if it.Preselected || it.Remove != "trash" || it.Risk != "review" {
				t.Errorf("%s: preselected %v remove %q risk %q", it.Path, it.Preselected, it.Remove, it.Risk)
			}
			if it.DupKeep {
				keeps++
			}
		}
		if keeps != 1 {
			t.Errorf("group %s has %d kept copies", id, keeps)
		}
	}
	sort.Ints(sizes)
	if !reflect.DeepEqual(sizes, []int{2, 3}) {
		t.Errorf("group sizes %v", sizes)
	}
	found := false
	for _, g := range s.Groups() {
		found = found || g.ID == GroupDuplicates
	}
	if !found {
		t.Error("the duplicates group is not listed")
	}
	for _, it := range s.Items() {
		if it.Preselected {
			t.Errorf("%s is selected", it.Path)
		}
	}
}

// The suggested copy follows the order that `pickKeep` names, rule by rule.
func TestDupKeepOrder(t *testing.T) {
	home := "/Users/x"
	homeRel := func(p string) ([]string, bool) {
		if len(p) > len(home)+1 && p[:len(home)+1] == home+"/" {
			return splitPath(p[len(home)+1:]), true
		}
		return nil, false
	}
	at := func(path string, birthDays int) Item {
		it := Item{Path: path, Title: filepath.Base(path)}
		if birthDays > 0 {
			it.Identity = fsx.Identity{Birth: time.Unix(0, 0).Add(time.Duration(birthDays) * 24 * time.Hour)}
		}
		return it
	}
	pick := func(items ...Item) string { return items[pickKeep(items, homeRel)].Path }
	// 1. Outside Downloads and Desktop wins, even when it is newer or longer.
	if got := pick(at(home+"/Downloads/a", 1), at(home+"/Documents/deep/er/a", 90), at(home+"/Desktop/a", 2)); got != home+"/Documents/deep/er/a" {
		t.Errorf("rule 1: %s", got)
	}
	// Both inside the strays: the rules below decide.
	if got := pick(at(home+"/Downloads/a", 5), at(home+"/Desktop/a", 3)); got != home+"/Desktop/a" {
		t.Errorf("rule 1, both strays: %s", got)
	}
	// 2. The earliest creation time.
	if got := pick(at(home+"/Documents/a", 30), at(home+"/Pictures/a", 10), at(home+"/Music/a", 20)); got != home+"/Pictures/a" {
		t.Errorf("rule 2: %s", got)
	}
	// An unknown creation time comes after a known one.
	if got := pick(at(home+"/Documents/a", 0), at(home+"/Pictures/long/a", 50)); got != home+"/Pictures/long/a" {
		t.Errorf("rule 2, unknown: %s", got)
	}
	// 3. The shortest path, then the name, then the path.
	if got := pick(at(home+"/Documents/aaaa", 7), at(home+"/Pictures/b", 7), at(home+"/Music/zzzzz", 7)); got != home+"/Pictures/b" {
		t.Errorf("rule 3, shortest: %s", got)
	}
	if got := pick(at(home+"/Music/b", 7), at(home+"/Photo/a", 7)); got != home+"/Photo/a" {
		t.Errorf("rule 3, name: %s", got)
	}
	if got := pick(at(home+"/Bbbbb/c", 7), at(home+"/Aaaaa/c", 7)); got != home+"/Aaaaa/c" {
		t.Errorf("rule 3, path: %s", got)
	}
	// The result does not depend on the order of the input.
	a, b, c := at(home+"/Documents/q", 9), at(home+"/Pictures/q", 9), at(home+"/Downloads/q", 1)
	for _, in := range [][]Item{{a, b, c}, {c, b, a}, {b, c, a}} {
		if got := pick(in...); got != home+"/Pictures/q" {
			t.Errorf("order %v: %s", in, got)
		}
	}
}

func splitPath(p string) []string {
	var out []string
	cur := ""
	for _, r := range p {
		if r == '/' {
			out = append(out, cur)
			cur = ""
			continue
		}
		cur += string(r)
	}
	return append(out, cur)
}

// Through a scan: a copy in Downloads is the one that is not kept.
func TestDupKeepOutsideDownloads(t *testing.T) {
	home := filesTest(t)
	dupfile(t, filepath.Join(home, "Downloads", "a.bin"), 1, dupSize)
	dupfile(t, filepath.Join(home, "Desktop", "a.bin"), 1, dupSize)
	dupfile(t, filepath.Join(home, "Documents", "deeper", "still", "a.bin"), 1, dupSize)
	s := scanFilesWith(t, dupScanner(t), dupOpts(""))
	var kept []string
	for _, it := range dupItems(s) {
		if it.DupKeep {
			kept = append(kept, it.Path)
		}
	}
	if want := []string{filepath.Join(home, "Documents", "deeper", "still", "a.bin")}; !reflect.DeepEqual(kept, want) {
		t.Fatalf("kept %v", kept)
	}
}

// One path is one item across downloads, duplicates and large-old: an item that
// another list has keeps its id and says which lists it is in.
func TestDupOnePathOneItem(t *testing.T) {
	home := filesTest(t)
	dl := filepath.Join(home, "Downloads", "d.bin")
	doc := filepath.Join(home, "Documents", "d.bin")
	solo := filepath.Join(home, "Pictures", "d.bin")
	for _, p := range []string{dl, doc, solo} {
		dupfile(t, p, 1, dupSize)
	}
	// The Downloads and Documents copies are also large files for this scan.
	opts := FilesOptions{MinSize: 100_000, Duplicates: true}
	s := scanFilesWith(t, dupScanner(t), opts)
	paths := map[string]int{}
	for _, it := range s.Items() {
		paths[it.Path]++
	}
	for p, n := range paths {
		if n != 1 {
			t.Errorf("%s is %d items", p, n)
		}
	}
	m := map[string]Item{}
	for _, it := range s.Items() {
		m[it.Path] = it
	}
	if len(m) != 3 {
		t.Fatalf("%d items", len(m))
	}
	d := m[dl]
	if d.Group != GroupDownloads || d.RuleID != RuleDownloads || d.DupGroup == "" || !reflect.DeepEqual(d.AlsoIn, []string{GroupDuplicates, GroupLargeOld}) {
		t.Errorf("downloads copy: group %q rule %q dup %q alsoIn %v", d.Group, d.RuleID, d.DupGroup, d.AlsoIn)
	}
	// A large file that is a copy belongs to duplicates first, and is also large-old.
	p := m[doc]
	if p.Group != GroupDuplicates || p.RuleID != RuleDuplicates || p.DupGroup != d.DupGroup || !reflect.DeepEqual(p.AlsoIn, []string{GroupLargeOld}) {
		t.Errorf("documents copy: group %q rule %q alsoIn %v", p.Group, p.RuleID, p.AlsoIn)
	}
	kept := 0
	for _, it := range m {
		if it.DupKeep {
			kept++
		}
		if it.DupGroup != d.DupGroup {
			t.Errorf("%s in group %q", it.Path, it.DupGroup)
		}
	}
	if kept != 1 {
		t.Errorf("%d kept", kept)
	}
	// The Pictures copy is large too, so it is a duplicates item that is also large-old.
	if s := m[solo]; s.Group != GroupDuplicates || !reflect.DeepEqual(s.AlsoIn, []string{GroupLargeOld}) {
		t.Errorf("pictures copy: group %q alsoIn %v", s.Group, s.AlsoIn)
	}
}

// Below the least size, a copy that no other list has is a plain duplicates item
// with nothing in AlsoIn, and a Downloads copy is also in duplicates only.
func TestDupSoloCopyBelowTheLeastSize(t *testing.T) {
	home := filesTest(t)
	dl := filepath.Join(home, "Downloads", "d.bin")
	solo := filepath.Join(home, "Pictures", "d.bin")
	doc := filepath.Join(home, "Documents", "d.bin")
	for _, p := range []string{dl, doc, solo} {
		dupfile(t, p, 1, dupSize)
	}
	s := scanFilesWith(t, dupScanner(t), dupOpts(""))
	m := map[string]Item{}
	for _, it := range s.Items() {
		m[it.Path] = it
	}
	if len(m) != 3 {
		t.Fatalf("%d items", len(m))
	}
	for _, p := range []string{solo, doc} {
		if it := m[p]; it.Group != GroupDuplicates || it.AlsoIn != nil {
			t.Errorf("%s: group %q alsoIn %v", p, it.Group, it.AlsoIn)
		}
	}
	if it := m[dl]; it.Group != GroupDownloads || !reflect.DeepEqual(it.AlsoIn, []string{GroupDuplicates}) {
		t.Errorf("downloads: group %q alsoIn %v", it.Group, it.AlsoIn)
	}
}

// The floor is 100,000 bytes: one byte less is not compared, 100,000 is.
func TestDupFloorBoundary(t *testing.T) {
	for size, groups := range map[int]int{99_999: 0, 100_000: 1, 102_399: 1, 102_400: 1} {
		home := filesTest(t)
		dupfile(t, filepath.Join(home, "Documents", "a.bin"), 1, size)
		dupfile(t, filepath.Join(home, "Pictures", "a.bin"), 1, size)
		s := scanFilesWith(t, dupScanner(t), dupOpts(""))
		if got := len(byGroup(dupItems(s))); got != groups {
			t.Errorf("size %d: %d groups, want %d", size, got, groups)
		}
	}
}

// A file with the hidden flag is hidden like one with a dot name: never a copy.
func TestDupScanLeavesOutFilesWithTheHiddenFlag(t *testing.T) {
	home := filesTest(t)
	a := filepath.Join(home, "Documents", "a.bin")
	b := filepath.Join(home, "Pictures", "a.bin")
	h := filepath.Join(home, "Music", "a.bin")
	for _, p := range []string{a, b, h} {
		dupfile(t, p, 1, dupSize)
	}
	if err := unix.Chflags(h, unix.UF_HIDDEN); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { unix.Chflags(h, 0) })
	s := scanFilesWith(t, dupScanner(t), dupOpts(""))
	got := dupItems(s)
	if len(got) != 2 {
		t.Fatalf("%d copies", len(got))
	}
	for _, it := range got {
		if it.Path == h {
			t.Error("the hidden file is a copy")
		}
	}
}

// A Downloads file replaced between the read of Downloads and the walk is not the
// file the other list shows: the group is left out and nothing is marked.
func TestDupSwappedFileLeavesTheGroupOut(t *testing.T) {
	home := filesTest(t)
	dl := filepath.Join(home, "Downloads", "d.bin")
	dupfile(t, dl, 1, dupSize)
	dupfile(t, filepath.Join(home, "Documents", "d.bin"), 1, dupSize)
	afterDownloads = func() {
		os.Remove(dl)
		dupfile(t, dl, 1, dupSize) // same content and size, another file
		when := filesNow.Add(-300 * 24 * time.Hour)
		os.Chtimes(dl, when, when)
	}
	t.Cleanup(func() { afterDownloads = nil })
	s := scanFilesWith(t, dupScanner(t), dupOpts(""))
	for _, it := range s.Items() {
		if it.DupGroup != "" || it.DupKeep {
			t.Errorf("%s is marked", it.Path)
		}
	}
	if n, ok := noteOf(s, ReasonDupGroupDropped); !ok || n.RuleID != RuleDuplicates {
		t.Errorf("notes %+v", s.Notes())
	}
}

// The notes count what the scan left out: hard links, read errors.
func TestDupScanNotes(t *testing.T) {
	home := filesTest(t)
	a := filepath.Join(home, "Documents", "a.bin")
	dupfile(t, a, 1, dupSize)
	dupfile(t, filepath.Join(home, "Pictures", "a.bin"), 1, dupSize)
	if err := os.Link(a, filepath.Join(home, "Documents", "a-link.bin")); err != nil {
		t.Fatal(err)
	}
	unreadable := filepath.Join(home, "Music", "u.bin")
	dupfile(t, unreadable, 1, dupSize)
	if err := os.Chmod(unreadable, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(unreadable, 0o644) })
	forked := filepath.Join(home, "Desktop", "forked.bin")
	dupfile(t, forked, 1, dupSize)
	if err := unix.Setxattr(forked, "com.apple.ResourceFork", []byte("fork"), 0); err != nil {
		t.Fatal(err)
	}
	s := scanFilesWith(t, dupScanner(t), dupOpts(""))
	if _, ok := noteOf(s, ReasonDupResourceFork); !ok {
		t.Errorf("resource fork note: %+v", s.Notes())
	}
	if n, ok := noteOf(s, ReasonDupHardLinks); !ok || n.RuleID != RuleDuplicates {
		t.Errorf("hard links note: %+v", s.Notes())
	}
	if _, ok := noteOf(s, ReasonDupReadErrors); !ok {
		t.Errorf("read errors note: %+v", s.Notes())
	}
	if len(byGroup(dupItems(s))) != 1 {
		t.Errorf("groups: %v", byGroup(dupItems(s)))
	}
}

// A cancelled scan makes no groups: the session is cancelled and nothing is sent.
func TestDupScanCancelledMakesNoItems(t *testing.T) {
	home := filesTest(t)
	dupfile(t, filepath.Join(home, "Documents", "a.bin"), 1, dupSize)
	dupfile(t, filepath.Join(home, "Pictures", "a.bin"), 1, dupSize)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	opts := dupOpts("")
	opts.DupProgress = func(dupes.Progress) { cancel() }
	var got []Item
	s, err := dupScanner(t).ScanWith(ctx, []string{"files"}, ScanOptions{Files: opts}, func(it Item) { got = append(got, it) }, nil)
	if s == nil || s.State() != Cancelled || !errors.Is(err, context.Canceled) || len(got) != 0 {
		t.Errorf("state %v, error %v, %d items", s.State(), err, len(got))
	}
}

// Progress reaches the seam with the bytes read.
func TestDupScanProgress(t *testing.T) {
	home := filesTest(t)
	dupfile(t, filepath.Join(home, "Documents", "a.bin"), 1, dupSize)
	dupfile(t, filepath.Join(home, "Pictures", "a.bin"), 1, dupSize)
	var last dupes.Progress
	opts := dupOpts("")
	opts.DupProgress = func(p dupes.Progress) { last = p }
	scanFilesWith(t, dupScanner(t), opts)
	if last.Read <= 0 {
		t.Errorf("progress %+v", last)
	}
}

// Groups whose copies share their space already come after the groups that free
// space, whatever their size.
func TestDupGroupsThatShareSpaceSortLast(t *testing.T) {
	home := filesTest(t)
	dupfile(t, filepath.Join(home, "Documents", "clone1.bin"), 1, dupSize*3)
	dupfile(t, filepath.Join(home, "Pictures", "clone2.bin"), 1, dupSize*3)
	dupfile(t, filepath.Join(home, "Documents", "plain1.bin"), 2, dupSize)
	dupfile(t, filepath.Join(home, "Pictures", "plain2.bin"), 2, dupSize)
	// Both clones report that removing them frees nothing.
	zero := func(d *fsx.Detail) { d.HavePrivate, d.Private = true, 0 }
	override(t, map[string]func(*fsx.Detail){"clone1.bin": zero, "clone2.bin": zero})
	s := scanFilesWith(t, dupScanner(t), dupOpts(""))
	var order []string
	seen := map[string]bool{}
	for _, it := range s.Items() {
		if it.DupGroup != "" && !seen[it.DupGroup] {
			seen[it.DupGroup] = true
			order = append(order, filepath.Base(it.Path)[:5])
		}
	}
	if !reflect.DeepEqual(order, []string{"plain", "clone"}) {
		t.Fatalf("group order %v", order)
	}
}

func TestDupSharesSpace(t *testing.T) {
	keep := Item{FilesFields: FilesFields{DupKeep: true, Frees: 100, FreesKnown: true}}
	zero := Item{FilesFields: FilesFields{FreesKnown: true}}
	some := Item{FilesFields: FilesFields{Frees: 5, FreesKnown: true}}
	unknown := Item{}
	if !SharesSpace([]Item{keep, zero, zero}) || SharesSpace([]Item{keep, zero, some}) || SharesSpace([]Item{keep, unknown}) {
		t.Error("SharesSpace is wrong")
	}
}

// A file the walk may not offer (a protected or hidden place) is never handed to
// the hasher, so it does not become a copy.
func TestDupScanLeavesHiddenAndLibraryOut(t *testing.T) {
	home := filesTest(t)
	dupfile(t, filepath.Join(home, "Documents", "a.bin"), 1, dupSize)
	dupfile(t, filepath.Join(home, ".hidden", "a.bin"), 1, dupSize)
	dupfile(t, filepath.Join(home, "Library", "Caches", "a.bin"), 1, dupSize)
	dupfile(t, filepath.Join(home, "App.app", "Contents", "a.bin"), 1, dupSize)
	s := scanFilesWith(t, dupScanner(t), dupOpts(""))
	if got := dupItems(s); len(got) != 0 {
		t.Fatalf("%d copies offered", len(got))
	}
}
