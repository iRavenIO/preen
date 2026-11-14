//go:build preentest

package scanner

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"gitlab.com/koushamad/preen/core/apps"
	"gitlab.com/koushamad/preen/core/catalogue"
	"gitlab.com/koushamad/preen/core/paths"
)

const prefsRel = "Library/Preferences/"

// B2, B4, C: an installed app's preference file is a part: review, ticked with
// the app, with the app's owners, blocked when the app runs, and counted in the
// group.
func TestPreferenceFileOfAnInstalledApp(t *testing.T) {
	f := newAppsFix(t)
	a := f.app("", "Acme Foo", "com.acme.foo")
	f.nested(a, "Contents/Frameworks/Helper.app", "com.acme.foo.helper")
	f.pref("com.acme.foo.plist")
	f.app("", "Case App", "com.acme.caseapp")
	f.pref("Com.Acme.CaseApp.plist") // differs from the id only in case
	f.app("", "Vault One", "com.1password.1password")
	f.pref("com.1password.1password.plist")
	s := f.scan()

	it := f.item(s, prefsRel+"com.acme.foo.plist")
	if it.Part != "preferences" || it.Match != "id" || it.Risk != catalogue.RiskReview || !it.AppDefault || it.Preselected ||
		it.Module != "applications" || it.Group != "installed-apps" || it.RuleID != "apps.part" || it.Remove != catalogue.RemoveTrash {
		t.Errorf("preference part: %+v", it)
	}
	if it.App != "com.acme.foo" || it.AppName != "Acme Foo" || it.AppKey == "" || it.IsLink || it.SizeOnDisk == 0 || it.Identity.Ino == 0 {
		t.Errorf("preference part: app %q name %q key %q link %v size %d", it.App, it.AppName, it.AppKey, it.IsLink, it.SizeOnDisk)
	}
	if !reflect.DeepEqual(it.Owners, []string{"com.acme.foo", "com.acme.foo.helper"}) {
		t.Errorf("owners %v", it.Owners)
	}
	c := f.item(s, prefsRel+"Com.Acme.CaseApp.plist")
	if c.Match != "id" || c.App != "com.acme.caseapp" || !c.AppDefault {
		t.Errorf("case-insensitive id match: %+v", c)
	}
	v := f.item(s, prefsRel+"com.1password.1password.plist")
	if v.Risk != catalogue.RiskNeverAuto || v.AppDefault {
		t.Errorf("protected app's preference file: risk %q default %v", v.Risk, v.AppDefault)
	}
	if g := s.Groups()[0]; g.Items != 6 || g.Selected != 0 || g.Size == 0 {
		t.Errorf("group %+v", g)
	}

	sc := f.scanner()
	sc.Owners = fakeOwners(map[string]string{"com.acme.foo": "Acme Foo"})
	b := f.item(f.scanWith(sc), prefsRel+"com.acme.foo.plist")
	if b.Blocked != BlockedOwnerRunning || b.BlockedBy != "Acme Foo" {
		t.Errorf("blocked: %q by %q", b.Blocked, b.BlockedBy)
	}
}

// A preference file named for a nested id of an app is not the app's own file;
// the plan refuses it, so the scan does not offer it. The file named for the
// app's own id, in the same scan, is offered.
func TestNestedIDPreferenceFileIsNotOffered(t *testing.T) {
	f := newAppsFix(t)
	a := f.app("", "Acme Foo", "com.acme.foo")
	f.nested(a, "Contents/Frameworks/Helper.app", "com.acme.foo.helper")
	f.pref("com.acme.foo.plist")
	f.pref("com.acme.foo.helper.plist")
	s := f.scan()
	f.item(s, prefsRel+"com.acme.foo.plist")
	if _, ok := f.byPath(s)[prefsRel+"com.acme.foo.helper.plist"]; ok {
		t.Error("the preference file of a nested id is offered")
	}
}

// B3, C: what must never be offered from the folder.
func TestPreferenceFilesThatAreNeverOffered(t *testing.T) {
	f := newAppsFix(t)
	putText(t, filepath.Join(f.sys, "Dock.app", "Contents", "Info.plist"), plistXML("com.apple.dock", "Dock"))
	f.app("", "Fake Apple", "com.apple.FakeApp")
	for _, id := range []string{"com.acme.group", "com.acme.dir", "com.acme.hard", "com.acme.link", "com.acme.byhost", "OnePart", "com.acme.control"} {
		f.app("", id, id)
	}
	f.pref("com.acme.control.plist") // the same scan offers a file that is allowed
	f.pref("com.apple.dock.plist")
	f.pref("com.apple.FakeApp.plist")
	f.pref("group.com.acme.group.plist")
	f.pref("OnePart.plist")
	f.pref(".GlobalPreferences.plist")
	f.pref("com.acme.group.plist.bak")
	mkdir(t, filepath.Join(f.home, prefsRel, "com.acme.dir.plist")) // a folder named like a preference file
	mkfile(t, filepath.Join(f.home, prefsRel, "com.acme.dir.plist", "x"), 10)
	real := f.pref("com.acme.hard.real")
	if err := os.Link(real, filepath.Join(f.home, prefsRel, "com.acme.hard.plist")); err != nil {
		t.Fatal(err)
	}
	mkfile(t, filepath.Join(f.home, "Elsewhere/x.plist"), 10)
	symlink(t, filepath.Join(f.home, "Elsewhere/x.plist"), filepath.Join(f.home, prefsRel, "com.acme.link.plist"))
	mkfile(t, filepath.Join(f.home, prefsRel, "ByHost/com.acme.byhost.ABC.plist"), 10)
	// Leftover candidates of the same kinds, with evidence and old enough.
	for _, id := range []string{"com.apple.gone.thing", "group.com.gone.shared", "com.gone.dir"} {
		f.evidence(id)
	}
	f.pref("com.apple.gone.thing.plist")
	f.pref("group.com.gone.shared.plist")
	mkdir(t, filepath.Join(f.home, prefsRel, "com.gone.dir.plist"))
	for _, n := range []string{"com.apple.gone.thing.plist", "group.com.gone.shared.plist", "com.gone.dir.plist"} {
		f.ageFile(prefsRel+n, 90)
	}
	s := f.scan()
	for rel, it := range f.byPath(s) {
		if strings.HasPrefix(rel, prefsRel) && rel != prefsRel+"com.acme.control.plist" {
			t.Errorf("offered from the preferences folder: %s (%s)", rel, it.RuleID)
		}
	}
	f.item(s, prefsRel+"com.acme.control.plist")
}

// B2: only an item of the applications module, with the part preferences, in
// Library/Preferences, takes the branch that asks paths.CheckPreference.
func TestOnlyAppPreferencesTakeThePreferenceBranch(t *testing.T) {
	f := newAppsFix(t)
	file := f.pref("com.acme.foo.plist")
	ch, err := paths.NewChecker()
	if err != nil {
		t.Fatal(err)
	}
	r := &run{checker: ch}
	rel := []string{"Library", "Preferences", "com.acme.foo.plist"}
	part := catalogue.Entry{ID: RulePart, Module: appsModule}
	ext := &listedExt{app: &appFields{part: catalogue.PartPreferences}}
	if !r.itemPathAllowed(part, ext, rel, file) {
		t.Fatal("the allowed shape is refused")
	}
	for name, c := range map[string]struct {
		e   catalogue.Entry
		ext *listedExt
		rel []string
	}{
		"no ext":         {part, nil, rel},
		"no app fields":  {part, &listedExt{}, rel},
		"other part":     {part, &listedExt{app: &appFields{part: catalogue.PartSupport}}, rel},
		"other rule":     {catalogue.Entry{ID: "cleanup.user-caches", Module: appsModule}, ext, rel},
		"other module":   {catalogue.Entry{ID: RulePart, Module: "cleanup"}, ext, rel},
		"other folder":   {part, ext, []string{"Library", "Caches", "com.acme.foo.plist"}},
		"in a subfolder": {part, ext, []string{"Library", "Preferences", "ByHost", "com.acme.foo.plist"}},
		"case":           {part, ext, []string{"library", "preferences", "com.acme.foo.plist"}},
	} {
		if r.itemPathAllowed(c.e, c.ext, c.rel, file) {
			t.Errorf("%s: the preference branch was taken", name)
		}
	}
}

// C: a leftover preference file needs the evidence of an app and the age rule.
func TestPreferenceLeftovers(t *testing.T) {
	f := newAppsFix(t)
	f.pref("com.gone.old.plist")
	f.evidence("com.gone.old")
	f.pref("com.gone.recent.plist")
	f.evidence("com.gone.recent")
	f.pref("com.gone.tool.plist") // no evidence: a command line tool's file
	f.pref("com.1password.1password.plist")
	f.evidence("com.1password.1password")
	for _, n := range []string{"com.gone.old.plist", "com.gone.tool.plist", "com.1password.1password.plist"} {
		f.ageFile(prefsRel+n, 60)
	}
	f.ageFile(prefsRel+"com.gone.recent.plist", 5)
	s := f.scan()

	it := f.item(s, prefsRel+"com.gone.old.plist")
	if it.Group != "leftovers" || it.RuleID != "apps.leftover" || it.Part != "preferences" || it.Risk != catalogue.RiskReview ||
		it.Preselected || it.AppDefault || it.App != "com.gone.old" || !reflect.DeepEqual(it.Owners, []string{"com.gone.old"}) {
		t.Errorf("preference leftover: %+v", it)
	}
	if p := f.item(s, prefsRel+"com.1password.1password.plist"); p.Risk != catalogue.RiskNeverAuto {
		t.Errorf("protected leftover: %q", p.Risk)
	}
	m := f.byPath(s)
	for _, n := range []string{"com.gone.recent.plist", "com.gone.tool.plist"} {
		if _, ok := m[prefsRel+n]; ok {
			t.Errorf("%s was offered", n)
		}
	}
	dir := filepath.Join(f.home, "Library/Preferences")
	var tooRecent, noEv bool
	for _, n := range s.Notes() {
		tooRecent = tooRecent || (n.Reason == ReasonTooRecent && n.Path == dir && strings.HasPrefix(n.Detail, "1 held back"))
		noEv = noEv || (n.Reason == ReasonNoEvidence && n.Path == dir && strings.HasPrefix(n.Detail, "1 held back"))
	}
	if !tooRecent || !noEv {
		t.Errorf("notes: too-recent %v no-evidence %v in %+v", tooRecent, noEv, s.Notes())
	}
}

// C: the folder is opened only for the preferences row, by exact resolved path.
func TestPreferencesFolderIsOpenedOnlyByItsAllowance(t *testing.T) {
	f := newAppsFix(t)
	r := &run{resolvedHome: "/h"}
	if !r.preferencesFolderAllowed("/h/Library/Preferences") {
		t.Error("the exact folder is refused")
	}
	for _, p := range []string{"/h/Library", "/h/Library/Preferences/ByHost", "/h/Library/preferences", "/x/Library/Preferences", "/h/Library/Preferences/"} {
		if r.preferencesFolderAllowed(p) {
			t.Errorf("%s is allowed", p)
		}
	}
	// A link in place of the folder is refused with the usual note, and no item.
	f.app("", "Acme Foo", "com.acme.foo")
	if err := os.RemoveAll(filepath.Join(f.home, "Library/Preferences")); err != nil {
		t.Fatal(err)
	}
	mkfile(t, filepath.Join(f.home, "Elsewhere/com.acme.foo.plist"), 10)
	symlink(t, filepath.Join(f.home, "Elsewhere"), filepath.Join(f.home, "Library/Preferences"))
	s := f.scan()
	for rel := range f.byPath(s) {
		if strings.HasPrefix(rel, prefsRel) || strings.HasPrefix(rel, "Elsewhere") {
			t.Errorf("an item through a linked Preferences folder: %s", rel)
		}
	}
	if ns := notesOf(s, "apps.part", ReasonLink); len(ns) != 1 || !strings.HasSuffix(ns[0].Path, "Library/Preferences") {
		t.Errorf("link notes: %+v", ns)
	}
}

// C: a scan of both modules offers Cleanup exactly what Cleanup alone offers.
func TestPreferencesDoNotChangeWhatCleanupOffers(t *testing.T) {
	f := newAppsFix(t)
	f.app("", "Acme Foo", "com.acme.foo")
	f.pref("com.acme.foo.plist")
	f.data("Library/Caches/com.acme.foo")
	f.data("Library/Logs/Acme Foo")
	f.data("Library/Application Support/com.acme.foo")
	cleanupItems := func(s *Session) map[string]string {
		m := map[string]string{}
		for _, it := range s.Items() {
			if it.Module == "cleanup" {
				m[it.Path] = it.RuleID
			}
		}
		return m
	}
	alone := cleanupItems(f.scan("cleanup"))
	both := f.scan("cleanup", "applications")
	if len(alone) == 0 || !reflect.DeepEqual(alone, cleanupItems(both)) {
		t.Errorf("cleanup alone %v, with applications %v", alone, cleanupItems(both))
	}
	f.item(both, prefsRel+"com.acme.foo.plist")
}

// B5: a folder of 50,000 entries is listed once, and entries that match
// nothing cost no system call of their own. Times are only logged.
func TestHugePreferencesFolder(t *testing.T) {
	if testing.Short() {
		t.Skip("makes 50,000 files")
	}
	f := newAppsFix(t)
	f.app("", "Acme Foo", "com.acme.foo")
	dir := filepath.Join(f.home, "Library/Preferences")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	const n = 50000
	for i := 0; i < n; i++ {
		fh, err := os.Create(filepath.Join(dir, fmt.Sprintf("%08x-0000-4000-8000-%012x.plist", i, i)))
		if err != nil {
			t.Fatal(err)
		}
		fh.Close()
	}
	f.pref("com.acme.foo.plist")
	var asks atomic.Int64
	t.Cleanup(apps.SetLaunchServicesForTest(func(id string) (bool, error) {
		asks.Add(1)
		return id == "com.apple.finder", nil
	}))
	start := time.Now()
	s := f.scan()
	took := time.Since(start)
	m := f.byPath(s)
	if len(m) != 1 || m[prefsRel+"com.acme.foo.plist"].Part != "preferences" {
		t.Fatalf("items %v", keysOf(m))
	}
	t.Logf("%d names: scan %v, Launch Services asked %d times (the index asks once for Finder)", n, took, asks.Load())
	if asks.Load() > 1 {
		t.Errorf("Launch Services was asked %d times for names that are no bundle ids", asks.Load())
	}

	// For information: names that look like bundle ids cost the matcher one
	// Launch Services question each, and are not decided here.
	for i := 0; i < 2000; i++ {
		mkfile(t, filepath.Join(dir, fmt.Sprintf("com.test.run%d.plist", i)), 0)
	}
	asks.Store(0)
	start = time.Now()
	f.scan()
	t.Logf("2,000 more names shaped like ids: scan %v, Launch Services asked %d times", time.Since(start), asks.Load())
}
