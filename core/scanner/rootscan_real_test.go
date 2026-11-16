//go:build preentest

package scanner

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

const realCaseEntries = `- id: sys.caches
  module: cleanup
  group: system-caches
  title: System caches
  scope: root
  paths: ["/Library/Caches/*"]
  risk: review
  remove: trash
  expected_owners: [root]
- id: sys.logs
  module: cleanup
  group: system-logs
  title: System logs
  scope: root
  paths: ["/Library/Logs/*"]
  risk: review
  remove: trash
  expected_owners: [root]
- id: sys.varlog
  module: cleanup
  group: system-logs
  title: Rotated logs
  scope: root
  paths: ["/private/var/log/*.log.*", "/private/var/log/*.gz"]
  risk: review
  remove: trash
  expected_owners: [root]
- id: sys.varlog-other
  module: cleanup
  group: system-logs
  title: Other claim
  scope: root
  paths: ["/private/var/log/*.bz2"]
  risk: review
  remove: trash
  expected_owners: [root]
`

func realCaseWorld(t *testing.T) (string, *RootScanner) {
	sys, sc := rootWorldScan(t, realCaseEntries, func(expected []string, uid uint32) bool { return uid == 0 })
	mkdir(t, filepath.Join(sys, "private/var/log"))
	sc.OwnerOf = func(*unix.Stat_t) uint32 { return 0 } // everything is root's
	return sys, sc
}

func notesBy(s *Session, reason string) []RuleNote {
	var out []RuleNote
	for _, n := range s.Notes() {
		if n.Reason == reason {
			out = append(out, n)
		}
	}
	return out
}

// Real case 1: "System caches: 5 items, 325 MB", of which 320.7 MB is a store
// that belongs to a system account the entry does not expect. The group counts
// only what can be chosen; the blocked items are still listed, with the reason.
func TestRootGroupTotalsLeaveOutWhatCannotBeChosen(t *testing.T) {
	sys, sc := realCaseWorld(t)
	for _, n := range []string{"com.vendor.a", "com.vendor.b"} {
		mkfile(t, filepath.Join(sys, "Library/Caches", n, "f"), 1000)
	}
	mkfile(t, filepath.Join(sys, "Library/Caches/com.apple.iconservices.store/f"), 320000)
	mkfile(t, filepath.Join(sys, "Library/Caches/com.apple.other.store/f"), 5000)
	// The system account _iconservices (uid 240) owns the two stores.
	sc.OwnerOf = func(st *unix.Stat_t) uint32 {
		for _, n := range []string{"com.apple.iconservices.store", "com.apple.other.store"} {
			var want unix.Stat_t
			if unix.Lstat(filepath.Join(sys, "Library/Caches", n), &want) == nil && want.Ino == st.Ino {
				return 240
			}
		}
		return 0
	}
	s := rootScan(t, sc, "cleanup")
	var g GroupSummary
	for _, x := range s.Groups() {
		if x.ID == "system-caches" {
			g = x
		}
	}
	items := byPathOf(s)
	blocked := items["/Library/Caches/com.apple.iconservices.store"]
	if blocked.Blocked != BlockedOwnerUnexpected || blocked.BlockedBy != "user 240" || len(items) != 4 {
		t.Fatalf("the blocked item is not listed as before: %+v (%d items)", blocked, len(items))
	}
	chosen := items["/Library/Caches/com.vendor.a"].SizeOnDisk + items["/Library/Caches/com.vendor.b"].SizeOnDisk
	cannot := blocked.SizeOnDisk + items["/Library/Caches/com.apple.other.store"].SizeOnDisk
	if g.Items != 2 || g.Size != chosen || g.Cannot != 2 || g.CannotSize != cannot || g.State != GroupOK {
		t.Errorf("group %+v, want 2 items %d, 2 that cannot be cleaned %d", g, chosen, cannot)
	}
	// An item that the lists refuse is left out of the totals too.
	if len(s.Groups()) != 2 {
		t.Errorf("groups %+v", s.Groups())
	}
}

// Real case 2: /private/var/log/system.log.0.gz is matched by *.log.* and by
// *.gz of the same entry. Nothing is said. (The load refuses two entries that
// match the same path, so another entry never reaches the same file.)
func TestRootScanSaysNothingWhenTheSameEntryMatchesTwice(t *testing.T) {
	sys, sc := realCaseWorld(t)
	mkfile(t, filepath.Join(sys, "private/var/log/system.log.0.gz"), 100)
	mkfile(t, filepath.Join(sys, "private/var/log/old.bz2"), 100)
	s := rootScan(t, sc, "cleanup")
	got := byPathOf(s)
	if got["/private/var/log/system.log.0.gz"].RuleID != "sys.varlog" || got["/private/var/log/old.bz2"].RuleID != "sys.varlog-other" {
		t.Fatalf("items %+v", got)
	}
	if dups := notesBy(s, ReasonDuplicate); len(dups) != 0 {
		t.Errorf("duplicate notes %+v: the same entry matching twice says nothing", dups)
	}
}

// Real case 3: /Library/Logs/Xsan (an empty folder) and a 0 byte .out.log are
// left out, with one note per group. An item whose size could not be read is not
// empty and is kept.
func TestRootScanLeavesOutEmptyItems(t *testing.T) {
	sys, sc := realCaseWorld(t)
	mkdir(t, filepath.Join(sys, "Library/Logs/Xsan"))
	mkfile(t, filepath.Join(sys, "Library/Logs/real.log"), 100)
	mkfile(t, filepath.Join(sys, "Library/Logs/empty.out.log"), 0)
	mkfile(t, filepath.Join(sys, "private/var/log/zero.log.1"), 0)
	mkfile(t, filepath.Join(sys, "Library/Caches/full/f"), 100)
	// A folder with a file inside that cannot be read: not empty.
	mkfile(t, filepath.Join(sys, "Library/Logs/locked/f"), 100)
	if err := os.Chmod(filepath.Join(sys, "Library/Logs/locked"), 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(filepath.Join(sys, "Library/Logs/locked"), 0o755) })
	s := rootScan(t, sc, "cleanup")
	got := byPathOf(s)
	for _, p := range []string{"/Library/Logs/Xsan", "/Library/Logs/empty.out.log", "/private/var/log/zero.log.1"} {
		if _, listed := got[p]; listed {
			t.Errorf("%s is listed", p)
		}
	}
	if _, ok := got["/Library/Logs/real.log"]; !ok {
		t.Error("a real log is not listed")
	}
	if os.Geteuid() != 0 {
		if _, ok := got["/Library/Logs/locked"]; !ok {
			t.Errorf("an item whose size could not be read was dropped as empty: %v", got)
		}
	}
	notes := notesBy(s, ReasonEmpty)
	if len(notes) != 1 || !strings.HasPrefix(notes[0].RuleID, "sys.") || notes[0].Detail != "3 empty items were left out" || notes[0].Path != "" {
		t.Errorf("empty notes %+v", notes)
	}
	// One empty item says it in the singular, and a group with none has no note.
	if err := os.Remove(filepath.Join(sys, "private/var/log/zero.log.1")); err != nil {
		t.Fatal(err)
	}
	os.RemoveAll(filepath.Join(sys, "Library/Logs/Xsan"))
	notes = notesBy(rootScan(t, sc, "cleanup"), ReasonEmpty)
	if len(notes) != 1 || notes[0].Detail != "1 empty item was left out" {
		t.Errorf("one empty item: %+v", notes)
	}
}
