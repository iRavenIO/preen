//go:build preentest

package scanner

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/catalogue/cattest"
	"github.com/iRavenIO/preen/core/paths"
)

const rootEntries = `- id: sys.caches
  module: cleanup
  group: sysg
  title: System caches
  scope: root
  paths: ["/Library/Caches/*"]
  risk: review
  remove: trash
  expected_owners: [root]
- id: sys.any
  module: cleanup
  group: sysany
  title: Any owner
  scope: root
  paths: ["/Library/Logs/*"]
  risk: safe
  remove: trash
  expected_owners: [any]
- id: sys.apps
  module: cleanup
  group: sysapps
  title: Apps
  scope: root
  kind: dir
  paths: ["/Applications/*.app"]
  risk: review
  remove: trash
  expected_owners: [root]
`

// rootWorldScan makes a fake system root, a fake home, and a root scanner whose
// owner rule is the one given.
func rootWorldScan(t *testing.T, yaml string, ownerOK func([]string, uint32) bool) (sys string, sc *RootScanner) {
	t.Helper()
	fakeHome(t)
	sys, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(paths.SetSystemRootForTest(sys))
	for _, d := range []string{"Library/Caches", "Library/Logs", "Applications"} {
		mkdir(t, filepath.Join(sys, d))
	}
	c, err := catalogue.Load(cattest.FS(yaml), allowAll())
	if err != nil {
		t.Fatal(err)
	}
	if ownerOK == nil {
		ownerOK = func([]string, uint32) bool { return true }
	}
	return sys, &RootScanner{Catalogue: c, OwnerOK: ownerOK}
}

func rootScan(t *testing.T, sc *RootScanner, modules ...string) *Session {
	t.Helper()
	if len(modules) == 0 {
		modules = []string{"cleanup"}
	}
	s, err := sc.Scan(context.Background(), modules, nil)
	if err != nil {
		t.Fatal(err)
	}
	if s.State() != Finished {
		t.Fatalf("state %v", s.State())
	}
	return s
}

func byPathOf(s *Session) map[string]Item {
	m := map[string]Item{}
	for _, it := range s.Items() {
		m[it.Path] = it
	}
	return m
}

// The root scanner reads the entries of scope root only, through the root
// checker; the person's entries are not scanned, and no item is preselected.
func TestRootScanOffersRootEntriesOnly(t *testing.T) {
	yaml := rootEntries + `- id: person.caches
  module: cleanup
  group: pg
  title: Person caches
  paths: ["~/Library/Caches/*"]
  risk: safe
  remove: delete
`
	sys, sc := rootWorldScan(t, yaml, nil)
	mkfile(t, filepath.Join(sys, "Library/Caches/a/f"), 100)
	mkfile(t, filepath.Join(sys, "Library/Logs/x.log"), 50)
	home, err := paths.Expand("~")
	if err != nil {
		t.Fatal(err)
	}
	mkfile(t, filepath.Join(home, "Library/Caches/p/f"), 10)
	s := rootScan(t, sc)
	got := byPathOf(s)
	if len(got) != 2 || got["/Library/Caches/a"].RuleID != "sys.caches" || got["/Library/Logs/x.log"].RuleID != "sys.any" {
		t.Fatalf("items %+v", got)
	}
	for _, it := range got {
		if it.Preselected || it.Blocked != "" || it.Remove != catalogue.RemoveTrash || it.SizeOnDisk == 0 || it.Identity.Ino == 0 {
			t.Errorf("item %+v", it)
		}
	}
	if len(s.Groups()) != 3 {
		t.Errorf("groups %+v", s.Groups())
	}
	if _, err := sc.Scan(context.Background(), []string{"developer"}, nil); !errors.Is(err, ErrUnknownModule) {
		t.Errorf("a module without a root entry: %v", err)
	}
	if mods := sc.RootModules(); len(mods) != 1 || mods[0] != "cleanup" {
		t.Errorf("modules %v", mods)
	}
}

// The owner rule is applied at scan time with the entry's expected owners: an
// item that its entry does not expect, or that is another person's, is listed
// as blocked with the reason, never offered.
func TestRootScanBlocksAnUnexpectedOwner(t *testing.T) {
	var asked [][]string
	sys, sc := rootWorldScan(t, rootEntries, func(expected []string, uid uint32) bool {
		asked = append(asked, expected)
		return uid == 0 || uid < 500
	})
	mkfile(t, filepath.Join(sys, "Library/Caches/rootowned/f"), 10)
	mkfile(t, filepath.Join(sys, "Library/Caches/other/f"), 10)
	mkfile(t, filepath.Join(sys, "Library/Caches/system/f"), 10)
	owners := map[string]uint32{"rootowned": 0, "other": 502, "system": 241}
	sc.OwnerOf = func(st *unix.Stat_t) uint32 {
		for name, uid := range owners {
			var want unix.Stat_t
			if unix.Lstat(filepath.Join(sys, "Library/Caches", name), &want) == nil && want.Ino == st.Ino {
				return uid
			}
		}
		return st.Uid
	}
	sc.OtherPerson = func(uid uint32) bool { return uid >= 500 && uid != 501 }
	sess := rootScan(t, sc)
	got := byPathOf(sess)
	if got["/Library/Caches/rootowned"].Blocked != "" || got["/Library/Caches/system"].Blocked != "" {
		t.Errorf("an expected owner is blocked: %+v %+v", got["/Library/Caches/rootowned"], got["/Library/Caches/system"])
	}
	// Another person's item is not listed at all: one note says how many, with
	// the user id only.
	if _, listed := got["/Library/Caches/other"]; listed {
		t.Errorf("another person's item is listed: %+v", got["/Library/Caches/other"])
	}
	var others []RuleNote
	for _, n := range sess.Notes() {
		if n.Reason == ReasonOtherUser {
			others = append(others, n)
		}
	}
	if len(others) != 1 || others[0].Detail != "1 item of another user (user 502) is not shown" ||
		others[0].Path != "" || others[0].RuleID != "" || others[0].Bytes != 0 {
		t.Errorf("notes %+v", others)
	}
	if len(asked) != 2 || asked[0][0] != "root" {
		t.Errorf("the rule was asked with %v", asked)
	}
	// Without a rule, nothing is offered as unblocked.
	sc.OtherPerson = nil
	sc.OwnerOK = nil
	for _, it := range rootScan(t, sc).Items() {
		if it.Blocked != BlockedOwnerUnexpected {
			t.Errorf("no rule, item %+v", it)
		}
	}
}

// A link is never followed, a protected item is never offered, and an item that
// the root lists would refuse to act on is blocked.
func TestRootScanRefusesLinksProtectedAndHardLinks(t *testing.T) {
	sys, sc := rootWorldScan(t, rootEntries, nil)
	mkfile(t, filepath.Join(sys, "Library/Caches/real/f"), 10)
	if err := os.Symlink("/etc", filepath.Join(sys, "Library/Caches/linked")); err != nil {
		t.Fatal(err)
	}
	mkfile(t, filepath.Join(sys, "Library/Caches/shared"), 10)
	if err := os.Link(filepath.Join(sys, "Library/Caches/shared"), filepath.Join(sys, "Library/Logs/second-name")); err != nil {
		t.Fatal(err)
	}
	mkdir(t, filepath.Join(sys, "Applications/Preen.app/Contents"))
	mkfile(t, filepath.Join(sys, "Applications/Tool.app/Contents/x"), 10)
	s := rootScan(t, sc)
	got := byPathOf(s)
	if _, ok := got["/Library/Caches/linked"]; ok {
		t.Error("a link was offered")
	}
	if _, ok := got["/Applications/Preen.app"]; ok {
		t.Error("Preen's own app was offered")
	}
	if got["/Applications/Tool.app"].Blocked != "" || got["/Library/Caches/real"].Blocked != "" {
		t.Errorf("a plain item is blocked: %+v", got)
	}
	if b := got["/Library/Caches/shared"]; b.Blocked != BlockedNotAllowed || b.BlockedBy != string(paths.RootReasonHardLink) {
		t.Errorf("a file with two names: %+v", b)
	}
	reasons := map[string]string{}
	for _, n := range s.Notes() {
		reasons[n.Path] = n.Reason
	}
	if reasons["/Library/Caches/linked"] != ReasonLink || reasons["/Applications/Preen.app"] != ReasonProtected {
		t.Errorf("notes %+v", s.Notes())
	}
}

// A person's scan never reads an absolute pattern; the root scan never reads a
// pattern below the home.
func TestRootScanRefusesAPatternBelowTheHome(t *testing.T) {
	_, sc := rootWorldScan(t, rootEntries, nil)
	p, err := catalogue.Parse("~/Library/Caches/*")
	if err != nil {
		t.Fatal(err)
	}
	r := &rootRun{sc: sc, ctx: context.Background()}
	if err := r.scanPattern(catalogue.Entry{ID: "x"}, p); err == nil {
		t.Error("a pattern below the home was scanned")
	}
}

// min_age_days is honoured by the root scan as by the person's scanner: the
// entry's own change time, which for a folder is the folder's own (the person's
// scanner reads the same time). A log that was changed within the age is not
// offered; an older one is.
func TestRootScanHonoursMinAgeDays(t *testing.T) {
	yaml := `- id: sys.logs
  module: cleanup
  group: syslogs
  title: Logs
  scope: root
  paths: ["/Library/Logs/*"]
  risk: review
  remove: trash
  expected_owners: [root]
  min_age_days: 7
`
	sys, sc := rootWorldScan(t, yaml, nil)
	now := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
	sc.Now = func() time.Time { return now }
	age := func(name string, days float64) {
		t.Helper()
		at := now.Add(-time.Duration(days * 24 * float64(time.Hour)))
		if err := os.Chtimes(filepath.Join(sys, "Library/Logs", name), at, at); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{"old.log", "fresh.log", "edge.log"} {
		mkfile(t, filepath.Join(sys, "Library/Logs", f), 10)
	}
	mkfile(t, filepath.Join(sys, "Library/Logs/OldDir/x"), 10)
	mkfile(t, filepath.Join(sys, "Library/Logs/FreshDir/x"), 10)
	// An old folder with a file that is still being written to.
	mkfile(t, filepath.Join(sys, "Library/Logs/OldDirFreshFile/x"), 10)
	age("OldDir/x", 30)
	age("OldDirFreshFile/x", 1)
	age("OldDirFreshFile", 30)
	age("old.log", 30)
	age("fresh.log", 1)
	age("edge.log", 7) // exactly the age: not older than the cutoff, as for the person's scanner
	age("OldDir", 30)
	age("FreshDir", 2)
	got := byPathOf(rootScan(t, sc))
	if len(got) != 2 || got["/Library/Logs/old.log"].RuleID == "" || got["/Library/Logs/OldDir"].RuleID == "" {
		var names []string
		for p := range got {
			names = append(names, p)
		}
		t.Errorf("offered %v, want old.log and OldDir only", names)
	}
}
