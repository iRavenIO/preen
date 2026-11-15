//go:build preentest

package scanner

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"gitlab.com/koushamad/preen/core/apps"
	"gitlab.com/koushamad/preen/core/catalogue"
)

const dockerTitle = "Docker Desktop disk (all images, containers and volumes)"

// A5, A3: an app with parts in every location gives one item per part, with
// the fields, the owners and the default flag the design gives them.
func TestAppPartsCarryTheirFields(t *testing.T) {
	f := newAppsFix(t)
	a := f.app("", "Acme Foo", "com.acme.foo")
	f.nested(a, "Contents/Frameworks/Helper.app", "com.acme.foo.helper")
	f.data("Library/Application Support/com.acme.foo")
	f.data("Library/Application Support/Acme Foo")
	f.data("Library/Caches/com.acme.foo")
	f.container("com.acme.foo", "com.acme.foo")
	f.data("Library/Application Scripts/com.acme.foo")
	f.data("Library/Saved Application State/com.acme.foo.savedState")
	mkfile(t, filepath.Join(f.home, "Library/HTTPStorages/com.acme.foo.binarycookies"), 300)
	mkfile(t, filepath.Join(f.home, "Library/LaunchAgents/com.acme.foo.plist"), 300)
	f.data("Library/Logs/Acme Foo")
	f.data("Library/WebKit/com.acme.foo")
	other := f.app("", "Other Thing", "com.acme.other")
	_ = other
	f.data("Library/Application Support/com.acme.other")

	s := f.scan()
	type want struct {
		part, match string
		def         bool
	}
	table := map[string]want{
		"Library/Application Support/com.acme.foo":                {"support", "id", true},
		"Library/Application Support/Acme Foo":                    {"support", "name", false},
		"Library/Caches/com.acme.foo":                             {"caches", "id", true},
		"Library/Containers/com.acme.foo":                         {"container", "id", true},
		"Library/Application Scripts/com.acme.foo":                {"scripts", "id", true},
		"Library/Saved Application State/com.acme.foo.savedState": {"saved-state", "id", true},
		"Library/HTTPStorages/com.acme.foo.binarycookies":         {"web-data", "id", true},
		"Library/LaunchAgents/com.acme.foo.plist":                 {"launch-agent", "id", true},
		"Library/Logs/Acme Foo":                                   {"logs", "name", false},
		"Library/WebKit/com.acme.foo":                             {"web-data", "id", true},
	}
	var key string
	for rel, w := range table {
		it := f.item(s, rel)
		if it.Part != w.part || it.Match != w.match || it.AppDefault != w.def {
			t.Errorf("%s: part %q match %q default %v, want %+v", rel, it.Part, it.Match, it.AppDefault, w)
		}
		if it.Module != "applications" || it.Group != "installed-apps" || it.RuleID != "apps.part" ||
			it.Remove != catalogue.RemoveTrash || it.Risk != catalogue.RiskReview || it.Preselected {
			t.Errorf("%s: module %q group %q rule %q remove %q risk %q preselected %v", rel,
				it.Module, it.Group, it.RuleID, it.Remove, it.Risk, it.Preselected)
		}
		if it.App != "com.acme.foo" || it.AppName != "Acme Foo" || it.Label != "Acme Foo" || it.Holds != "" {
			t.Errorf("%s: app %q name %q label %q holds %q", rel, it.App, it.AppName, it.Label, it.Holds)
		}
		if !reflect.DeepEqual(it.Owners, []string{"com.acme.foo", "com.acme.foo.helper"}) {
			t.Errorf("%s: owners %v", rel, it.Owners)
		}
		if it.AppKey == "" || len(it.AppKeys) != 0 {
			t.Errorf("%s: key %q keys %v", rel, it.AppKey, it.AppKeys)
		}
		if key == "" {
			key = it.AppKey
		} else if it.AppKey != key {
			t.Errorf("%s: key %q differs from %q", rel, it.AppKey, key)
		}
		if it.Session != s.ID() || it.Identity.Ino == 0 || it.IsLink || it.SizeOnDisk == 0 {
			t.Errorf("%s: session %q identity %+v link %v size %d", rel, it.Session, it.Identity, it.IsLink, it.SizeOnDisk)
		}
	}
	if len(f.byPath(s)) != len(table)+1 {
		t.Errorf("%d items, want %d: %v", len(f.byPath(s)), len(table)+1, keysOf(f.byPath(s)))
	}
	o := f.item(s, "Library/Application Support/com.acme.other")
	if o.AppKey == "" || o.AppKey == key || o.App != "com.acme.other" {
		t.Errorf("other app: key %q (first %q) app %q", o.AppKey, key, o.App)
	}
}

// A name match is a weaker claim: review, and never ticked with its app.
func TestNameMatchIsReviewAndNotDefault(t *testing.T) {
	f := newAppsFix(t)
	f.app("", "Acme Foo", "com.acme.foo")
	f.data("Library/Application Support/Acme Foo")
	it := f.item(f.scan(), "Library/Application Support/Acme Foo")
	if it.Match != "name" || it.Risk != catalogue.RiskReview || it.AppDefault || it.Preselected {
		t.Errorf("name match: %+v", it)
	}
}

// A2: one id carried by two bundles gives one item, shown under both.
func TestSharedIDGivesOneItemWithAppKeys(t *testing.T) {
	f := newAppsFix(t)
	one := f.app("", "Dup One", "com.acme.dup")
	two := f.app("", "Dup Two", "com.acme.dup")
	f.nested(one, "Contents/Frameworks/A.app", "com.acme.dup.a")
	f.nested(two, "Contents/Frameworks/B.app", "com.acme.dup.b")
	f.app("", "Solo", "com.acme.solo")
	f.data("Library/Application Support/com.acme.dup")
	f.data("Library/Application Support/com.acme.solo")
	s := f.scan()
	it := f.item(s, "Library/Application Support/com.acme.dup")
	if it.AppKey != "" || len(it.AppKeys) != 2 || it.AppKeys[0] == it.AppKeys[1] || it.AppKeys[0] == "" {
		t.Errorf("shared keys: key %q keys %v", it.AppKey, it.AppKeys)
	}
	if it.App != "com.acme.dup" || it.AppName != "Dup One, Dup Two" || it.Match != "id" || it.AppDefault || it.Risk != catalogue.RiskReview {
		t.Errorf("shared: app %q name %q match %q default %v risk %q", it.App, it.AppName, it.Match, it.AppDefault, it.Risk)
	}
	owners := append([]string(nil), it.Owners...)
	sort.Strings(owners)
	if !reflect.DeepEqual(owners, []string{"com.acme.dup", "com.acme.dup.a", "com.acme.dup.b"}) {
		t.Errorf("shared owners %v", it.Owners)
	}
	solo := f.item(s, "Library/Application Support/com.acme.solo")
	for _, k := range it.AppKeys {
		if k == solo.AppKey {
			t.Errorf("a key is shared between unrelated apps: %q", k)
		}
	}
	if n := len(f.byPath(s)); n != 2 {
		t.Errorf("%d items, want 2", n)
	}
}

// A3: a password manager's parts, and the parts of an app that holds one of
// those, are never-auto and never ticked with the app.
func TestProtectedAppPartsAreNeverAuto(t *testing.T) {
	f := newAppsFix(t)
	f.app("", "Vault One", "com.1password.1password")
	host := f.app("", "Hosty", "com.acme.hosty")
	f.nested(host, "Contents/Frameworks/V.app", "net.mullvad.vpn")
	f.app("", "Plain App", "com.acme.plain")
	f.data("Library/Application Support/com.1password.1password")
	f.data("Library/Caches/com.1password.1password")
	f.data("Library/Application Support/com.acme.hosty")
	f.data("Library/Application Support/com.acme.plain")
	s := f.scan()
	for _, rel := range []string{
		"Library/Application Support/com.1password.1password",
		"Library/Caches/com.1password.1password",
		"Library/Application Support/com.acme.hosty",
	} {
		it := f.item(s, rel)
		if it.Risk != catalogue.RiskNeverAuto || it.AppDefault || it.Preselected {
			t.Errorf("%s: risk %q default %v preselected %v", rel, it.Risk, it.AppDefault, it.Preselected)
		}
	}
	if it := f.item(s, "Library/Application Support/com.acme.plain"); it.Risk != catalogue.RiskReview || !it.AppDefault {
		t.Errorf("control: risk %q default %v", it.Risk, it.AppDefault)
	}
}

// A3: Docker's container holds the VM disk another module calls never-auto.
func TestDockerContainerIsNeverAutoAndHolds(t *testing.T) {
	f := newAppsFix(t)
	f.app("", "Docker", "com.docker.docker")
	mkfile(t, filepath.Join(f.home, "Library/Containers/com.docker.docker/Data/vms/0/data/Docker.raw"), 8192)
	s := f.scan()
	it := f.item(s, "Library/Containers/com.docker.docker")
	if it.Risk != catalogue.RiskNeverAuto || it.Holds != dockerTitle || it.AppDefault || it.Preselected {
		t.Errorf("docker container: risk %q holds %q default %v preselected %v", it.Risk, it.Holds, it.AppDefault, it.Preselected)
	}
	if it.Part != "container" || it.Match != "id" || it.App != "com.docker.docker" {
		t.Errorf("docker container: part %q match %q app %q", it.Part, it.Match, it.App)
	}
	if n := len(f.byPath(s)); n != 1 {
		t.Errorf("%d items, want only the container: %v", n, keysOf(f.byPath(s)))
	}
}

// A leftover container is looked at for documents like an installed app's: the
// person's files in a sandbox container are held, and a container without any
// is not.
func TestLeftoverContainerWithDocumentsHolds(t *testing.T) {
	f := newAppsFix(t)
	mkfile(t, filepath.Join(f.home, "Library/Containers/com.gone.novel/Data/Documents/novel.txt"), 100)
	mkdir(t, filepath.Join(f.home, "Library/Containers/com.gone.plain/Data/Library"))
	f.evidence("com.gone.novel")
	f.evidence("com.gone.plain")
	f.age("Library/Containers/com.gone.novel", 60)
	f.age("Library/Containers/com.gone.plain", 60)
	s := f.scan()
	novel := f.item(s, "Library/Containers/com.gone.novel")
	if novel.Group != "leftovers" || novel.Part != "container" || novel.Holds != "documents" || novel.Risk != catalogue.RiskReview || novel.AppDefault {
		t.Errorf("leftover with documents: %+v", novel)
	}
	plain := f.item(s, "Library/Containers/com.gone.plain")
	if plain.Group != "leftovers" || plain.Holds != "" {
		t.Errorf("leftover without documents: group %q holds %q", plain.Group, plain.Holds)
	}
}

// A3: a container with files in Data/Documents is not ticked with its app.
func TestContainerWithDocumentsHolds(t *testing.T) {
	f := newAppsFix(t)
	for _, id := range []string{"com.acme.notesplus", "com.acme.emptybox", "com.acme.nodocs", "com.acme.linkdocs"} {
		f.app("", id, id)
	}
	f.container("com.acme.notesplus", "com.acme.notesplus")
	mkfile(t, filepath.Join(f.home, "Library/Containers/com.acme.notesplus/Data/Documents/doc.txt"), 100)
	f.container("com.acme.emptybox", "com.acme.emptybox")
	mkdir(t, filepath.Join(f.home, "Library/Containers/com.acme.emptybox/Data/Documents"))
	f.container("com.acme.nodocs", "com.acme.nodocs")
	mkdir(t, filepath.Join(f.home, "Library/Containers/com.acme.nodocs/Data/Library"))
	f.container("com.acme.linkdocs", "com.acme.linkdocs")
	mkdir(t, filepath.Join(f.home, "Library/Containers/com.acme.linkdocs/Data"))
	mkdir(t, filepath.Join(f.home, "Elsewhere"))
	symlink(t, filepath.Join(f.home, "Elsewhere"), filepath.Join(f.home, "Library/Containers/com.acme.linkdocs/Data/Documents"))
	s := f.scan()
	for id, want := range map[string]struct {
		holds string
		def   bool
	}{
		"com.acme.notesplus": {"documents", false},
		"com.acme.emptybox":  {"", true},
		"com.acme.nodocs":    {"", true},
		"com.acme.linkdocs":  {"documents", false}, // a link is never followed: it counts as holding
	} {
		it := f.item(s, "Library/Containers/"+id)
		if it.Holds != want.holds || it.AppDefault != want.def || it.Risk != catalogue.RiskReview {
			t.Errorf("%s: holds %q default %v risk %q, want %+v", id, it.Holds, it.AppDefault, it.Risk, want)
		}
	}
}

// Documents that cannot be looked at count as documents.
func TestUnreadableDocumentsCountAsHeld(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads everything")
	}
	f := newAppsFix(t)
	f.app("", "Locked Box", "com.acme.lockedbox")
	f.container("com.acme.lockedbox", "com.acme.lockedbox")
	docs := filepath.Join(f.home, "Library/Containers/com.acme.lockedbox/Data/Documents")
	mkfile(t, filepath.Join(docs, "x"), 10)
	if err := os.Chmod(docs, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(docs, 0o755) })
	it := f.item(f.scan(), "Library/Containers/com.acme.lockedbox")
	if it.Holds != "documents" || it.AppDefault {
		t.Errorf("unreadable documents: holds %q default %v", it.Holds, it.AppDefault)
	}
}

// A container named after one id whose metadata names another belongs to
// nobody; one found by its metadata is a container match.
func TestContainerMatchesByMetadata(t *testing.T) {
	f := newAppsFix(t)
	f.app("", "Chat Thing", "net.chat.thing")
	f.container("desktop.ChatThing", "net.chat.thing")
	f.app("", "Mixed", "com.acme.mixed")
	f.container("com.acme.mixed", "com.acme.elsewhere")
	s := f.scan()
	it := f.item(s, "Library/Containers/desktop.ChatThing")
	if it.Match != "container" || it.Part != "container" || it.App != "net.chat.thing" || !it.AppDefault {
		t.Errorf("container match: %+v", it)
	}
	if _, ok := f.byPath(s)["Library/Containers/com.acme.mixed"]; ok {
		t.Error("a container named for one app and claimed by another id was offered")
	}
}

// A4: leftovers old enough are offered with the fields of a leftover; a recent
// one is held back and counted in one note for the location.
func TestLeftoversAndTheAgeRule(t *testing.T) {
	f := newAppsFix(t)
	f.data("Library/Application Support/com.gone.old.app")
	f.age("Library/Application Support/com.gone.old.app", 60)
	f.evidence("com.gone.old.app")
	f.data("Library/Application Support/com.gone.recent.app")
	f.age("Library/Application Support/com.gone.recent.app", 5)
	f.evidence("com.gone.recent.app")
	f.evidence("com.1password.1password")
	f.data("Library/Application Scripts/com.gone.scripts.app")
	f.age("Library/Application Scripts/com.gone.scripts.app", 90)
	f.data("Library/Application Support/com.1password.1password")
	f.age("Library/Application Support/com.1password.1password", 60)
	mkfile(t, filepath.Join(f.home, "Library/Containers/com.docker.docker/Data/vms/0/data/Docker.raw"), 8192)
	f.age("Library/Containers/com.docker.docker", 60)
	s := f.scan()

	old := f.item(s, "Library/Application Support/com.gone.old.app")
	if old.Module != "applications" || old.Group != "leftovers" || old.RuleID != "apps.leftover" ||
		old.Remove != catalogue.RemoveTrash || old.Risk != catalogue.RiskReview || old.Preselected || old.AppDefault {
		t.Errorf("leftover: %+v", old)
	}
	if old.App != "com.gone.old.app" || old.AppName != "com.gone.old.app" || old.Label != "com.gone.old.app" ||
		old.AppKey != "" || len(old.AppKeys) != 0 || old.Match != "" || old.Part != "support" || old.Holds != "" {
		t.Errorf("leftover fields: app %q name %q key %q keys %v match %q part %q holds %q",
			old.App, old.AppName, old.AppKey, old.AppKeys, old.Match, old.Part, old.Holds)
	}
	if !reflect.DeepEqual(old.Owners, []string{"com.gone.old.app"}) {
		t.Errorf("leftover owners %v", old.Owners)
	}
	if it := f.item(s, "Library/Application Scripts/com.gone.scripts.app"); it.Part != "scripts" || it.Risk != catalogue.RiskReview {
		t.Errorf("scripts leftover: %+v", it)
	}
	if _, ok := f.byPath(s)["Library/Application Support/com.gone.recent.app"]; ok {
		t.Error("a leftover that changed 5 days ago was offered")
	}
	ns := notesOf(s, "apps.leftover", "too-recent")
	if len(ns) != 1 || !strings.HasSuffix(ns[0].Path, "Library/Application Support") || !strings.HasPrefix(ns[0].Detail, "1 held back") {
		t.Errorf("too-recent notes: %+v", ns)
	}
	pw := f.item(s, "Library/Application Support/com.1password.1password")
	if pw.Risk != catalogue.RiskNeverAuto || pw.Group != "leftovers" || pw.Holds != "" {
		t.Errorf("protected leftover: risk %q holds %q", pw.Risk, pw.Holds)
	}
	dk := f.item(s, "Library/Containers/com.docker.docker")
	if dk.Risk != catalogue.RiskNeverAuto || dk.Holds != dockerTitle || dk.Group != "leftovers" {
		t.Errorf("docker leftover: risk %q holds %q", dk.Risk, dk.Holds)
	}
	for _, it := range s.Items() {
		if it.Preselected || it.Module != "applications" || it.Risk == catalogue.RiskSafe {
			t.Errorf("%s: preselected %v module %q risk %q", it.Path, it.Preselected, it.Module, it.Risk)
		}
	}
}

// A leftover that could not be measured in full is held back, even when what
// was read is old.
func TestPartialLeftoverIsHeldBack(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads everything")
	}
	f := newAppsFix(t)
	f.data("Library/Application Support/com.gone.partial.app")
	locked := filepath.Join(f.home, "Library/Application Support/com.gone.partial.app/locked")
	mkfile(t, filepath.Join(locked, "g"), 100)
	f.age("Library/Application Support/com.gone.partial.app", 60)
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(locked, 0o755) })
	f.evidence("com.gone.partial.app")
	s := f.scan()
	if _, ok := f.byPath(s)["Library/Application Support/com.gone.partial.app"]; ok {
		t.Errorf("a partial leftover was offered: %v", keysOf(f.byPath(s)))
	}
	if ns := notesOf(s, "apps.leftover", "too-recent"); len(ns) != 1 || !strings.HasPrefix(ns[0].Detail, "1 held back") {
		t.Errorf("notes %+v", s.Notes())
	}
}

// A5, A1: an index that is not complete gives no leftover and says why. Parts
// of installed apps are still offered.
func TestIncompleteIndexGivesNoLeftovers(t *testing.T) {
	f := newAppsFix(t)
	t.Cleanup(apps.SetRunningIDsForTest(func() ([]string, bool, error) { return nil, false, nil }))
	f.app("", "Acme Foo", "com.acme.foo")
	f.data("Library/Application Support/com.acme.foo")
	f.data("Library/Application Support/com.gone.old.app")
	f.age("Library/Application Support/com.gone.old.app", 60)
	f.evidence("com.gone.old.app")
	s := f.scan()
	if s.Groups()[1].Items != 0 {
		t.Errorf("a leftover was offered on an incomplete index: %v", keysOf(f.byPath(s)))
	}
	f.item(s, "Library/Application Support/com.acme.foo")
	ns := notesOf(s, "apps.leftover", "index-incomplete")
	if len(ns) != 1 || !strings.Contains(ns[0].Detail, "running programs") {
		t.Errorf("index-incomplete notes: %+v", s.Notes())
	}
}

// A container whose metadata cannot be read is no part and no leftover, and
// the location says so.
func TestUnreadableContainerMetadataGivesANote(t *testing.T) {
	f := newAppsFix(t)
	f.data("Library/Containers/com.gone.box.app")
	mkdir(t, filepath.Join(f.home, "Library/Containers/com.gone.box.app", containerMeta)) // not a file
	f.age("Library/Containers/com.gone.box.app", 60)
	s := f.scan()
	if n := len(s.Items()); n != 0 {
		t.Errorf("items %v", keysOf(f.byPath(s)))
	}
	ns := notesOf(s, "apps.part", "unreadable")
	if len(ns) != 1 || ns[0].Path != filepath.Join(f.home, "Library/Containers/com.gone.box.app") {
		t.Errorf("unreadable notes: %+v", s.Notes())
	}
}

// A8 (notes): apps with no bundle id are counted on the leftovers group.
func TestNoIDNote(t *testing.T) {
	f := newAppsFix(t)
	putText(t, filepath.Join(f.root, "Odd.app", "Contents", "MacOS", "odd"), "x")
	f.app("", "Fine", "com.acme.fine")
	s := f.scan()
	ns := notesOf(s, "apps.leftover", "no-id")
	if len(ns) != 1 || !strings.Contains(ns[0].Detail, ": 1;") {
		t.Errorf("no-id notes: %+v", s.Notes())
	}
	f2 := newAppsFix(t)
	f2.app("", "Fine", "com.acme.fine")
	if ns := notesOf(f2.scan(), "apps.leftover", "no-id"); len(ns) != 0 {
		t.Errorf("no-id note without such an app: %+v", ns)
	}
}

// Apple's entries give nothing: no part, no leftover.
func TestAppleEntriesGiveNothing(t *testing.T) {
	f := newAppsFix(t)
	putText(t, filepath.Join(f.sys, "Safari.app", "Contents", "Info.plist"), plistXML("com.apple.Safari", "Safari"))
	f.app("", "Fake Apple", "com.apple.FakeApp")
	for _, rel := range []string{
		"Library/Application Support/com.apple.Safari", "Library/Caches/com.apple.Safari",
		"Library/Containers/com.apple.Notes", "Library/Application Support/com.apple.gone.thing",
		"Library/Application Support/Safari", "Library/Application Support/com.apple.FakeApp",
		"Library/Logs/Safari",
	} {
		f.data(rel)
		f.age(rel, 90)
	}
	s := f.scan()
	if n := len(f.byPath(s)); n != 0 {
		t.Errorf("items for Apple's entries: %v", keysOf(f.byPath(s)))
	}
}

// A6: one path in two modules stays with Cleanup when both are scanned, and is
// a part when the applications are scanned alone.
func TestSamePathInTwoModules(t *testing.T) {
	f := newAppsFix(t)
	f.app("", "Acme Foo", "com.acme.foo")
	cache := f.data("Library/Caches/com.acme.foo")
	f.data("Library/Application Support/com.acme.foo")

	both := f.scan("cleanup", "applications")
	n := 0
	for _, it := range both.Items() {
		if it.Path == cache {
			n++
			if it.Module != "cleanup" || it.RuleID == "apps.part" {
				t.Errorf("the cache folder is %s's item (rule %s)", it.Module, it.RuleID)
			}
		}
	}
	if n != 1 {
		t.Errorf("the cache folder was offered %d times in the two-module scan", n)
	}
	ns := notesOf(both, "apps.part", "offered-elsewhere")
	if len(ns) != 1 || !strings.Contains(ns[0].Detail, cache) || !strings.Contains(ns[0].Detail, "Acme Foo") {
		t.Errorf("offered-elsewhere notes: %+v", ns)
	}
	if it := f.item(both, "Library/Application Support/com.acme.foo"); it.Module != "applications" {
		t.Errorf("the support folder is not offered by the applications: %+v", it)
	}

	alone := f.scan("applications")
	it := f.item(alone, "Library/Caches/com.acme.foo")
	if it.Module != "applications" || it.Part != "caches" || it.RuleID != "apps.part" {
		t.Errorf("alone: %+v", it)
	}
	if ns := notesOf(alone, "apps.part", "offered-elsewhere"); len(ns) != 0 {
		t.Errorf("alone: offered-elsewhere notes %+v", ns)
	}
}

// A link in a location is never an item: not a part, not a leftover.
func TestLinksInLocationsAreNotItems(t *testing.T) {
	f := newAppsFix(t)
	f.app("", "Acme Foo", "com.acme.foo")
	target := f.data("Elsewhere/target")
	f.age("Elsewhere/target", 90)
	symlink(t, target, filepath.Join(f.home, "Library/Application Support/com.acme.foo"))
	symlink(t, target, filepath.Join(f.home, "Library/Application Support/com.gone.link.app"))
	symlink(t, target, filepath.Join(f.home, "Library/Containers/com.acme.foo"))
	symlink(t, filepath.Join(target, "data"), filepath.Join(f.home, "Library/LaunchAgents/com.acme.foo.plist"))
	s := f.scan()
	if n := len(f.byPath(s)); n != 0 {
		t.Errorf("a link became an item: %v", keysOf(f.byPath(s)))
	}
}

// The protected-path check and the protected-name rule apply as for every
// other item.
func TestProtectedPathsAndNamesAreRefused(t *testing.T) {
	f := newAppsFix(t)
	f.app("", "Firefox", "org.mozilla.firefox")
	f.data("Library/Application Support/Firefox") // a protected subtree
	f.data("Library/Application Support/org.mozilla.firefox")
	f.app("", "Pic Thing", "com.acme.pic")
	mkfile(t, filepath.Join(f.home, "Library/Application Support/com.acme.pic/Lib.photoslibrary/f"), 100)
	s := f.scan()
	m := f.byPath(s)
	if _, ok := m["Library/Application Support/Firefox"]; ok {
		t.Error("a protected folder was offered")
	}
	if _, ok := m["Library/Application Support/org.mozilla.firefox"]; !ok {
		t.Error("the control folder was not offered")
	}
	if _, ok := m["Library/Application Support/com.acme.pic"]; ok {
		t.Error("a folder with a photo library inside was offered")
	}
	if ns := notesOf(s, "apps.part", "protected"); len(ns) != 1 {
		t.Errorf("protected notes: %+v", s.Notes())
	}
}

// Items of the module block on a running owner: any nested id counts.
func TestOwnersBlockPartsOfARunningApp(t *testing.T) {
	f := newAppsFix(t)
	a := f.app("", "Acme Foo", "com.acme.foo")
	f.nested(a, "Contents/Frameworks/Helper.app", "com.acme.foo.helper")
	f.data("Library/Application Support/com.acme.foo")
	f.data("Library/Application Support/com.gone.old.app")
	f.age("Library/Application Support/com.gone.old.app", 60)
	f.evidence("com.gone.old.app")
	sc := f.scanner()
	sc.Owners = fakeOwners(map[string]string{"com.acme.foo.helper": "Foo Helper"})
	s := f.scanWith(sc)
	it := f.item(s, "Library/Application Support/com.acme.foo")
	if it.Blocked != BlockedOwnerRunning || it.BlockedBy != "Foo Helper" {
		t.Errorf("part of a running app: blocked %q by %q", it.Blocked, it.BlockedBy)
	}
	if lo := f.item(s, "Library/Application Support/com.gone.old.app"); lo.Blocked != "" {
		t.Errorf("leftover blocked: %q", lo.Blocked)
	}
}

// A7: parts and leftovers are never bundles and never outside the home; the
// bundles are their own items, under their own rule.
func TestPartsAndLeftoversStayInTheHome(t *testing.T) {
	f := newAppsFix(t)
	f.app("", "Acme Foo", "com.acme.foo")
	f.app(filepath.Join(f.home, "Applications"), "Home App", "com.acme.homeapp")
	f.data("Library/Application Support/com.acme.foo")
	f.data("Library/Application Support/com.acme.homeapp")
	s := f.scan()
	bundles := 0
	for _, it := range s.Items() {
		if it.RuleID == apps.RuleBundle {
			bundles++
			continue
		}
		if strings.HasSuffix(it.Path, ".app") || !strings.HasPrefix(it.Path, f.home+"/") {
			t.Errorf("item outside the home or a bundle: %s", it.Path)
		}
	}
	if bundles != 2 || len(f.byPath(s)) != 2 {
		t.Errorf("bundles %d, home items %v", bundles, keysOf(f.byPath(s)))
	}
}

// A8: both groups are in the summaries, also when empty, and with Cleanup.
func TestGroupSummaries_Applications(t *testing.T) {
	f := newAppsFix(t)
	s := f.scan()
	gs := s.Groups()
	if len(gs) != 2 || gs[0].ID != "installed-apps" || gs[1].ID != "leftovers" {
		t.Fatalf("empty groups = %+v", gs)
	}
	for _, g := range gs {
		if g.State != GroupEmpty || g.Items != 0 {
			t.Errorf("group %+v", g)
		}
	}
	if !reflect.DeepEqual(gs[0].Rules, []string{"apps.bundle", "apps.part"}) || !reflect.DeepEqual(gs[1].Rules, []string{"apps.leftover"}) {
		t.Errorf("rules %v %v", gs[0].Rules, gs[1].Rules)
	}

	f.app("", "Acme Foo", "com.acme.foo")
	f.data("Library/Application Support/com.acme.foo")
	f.data("Library/Application Support/com.gone.old.app")
	f.age("Library/Application Support/com.gone.old.app", 60)
	f.evidence("com.gone.old.app") // a leftover of its own
	gs = f.scan().Groups()
	// Installed apps hold the part and the bundle; leftovers hold the leftover and its evidence.
	if gs[0].Items != 2 || gs[1].Items != 2 || gs[0].Selected != 0 || gs[1].Selected != 0 ||
		gs[0].State != GroupOK || gs[1].State != GroupOK || gs[0].Size == 0 {
		t.Errorf("groups %+v", gs)
	}

	both := f.scan("cleanup", "applications").Groups()
	have := map[string]bool{}
	for _, g := range both {
		have[g.ID] = true
	}
	if !have["installed-apps"] || !have["leftovers"] || !have["user-caches"] {
		t.Errorf("groups of a two-module scan: %+v", both)
	}
	for _, g := range f.scan("cleanup").Groups() {
		if g.ID == "installed-apps" || g.ID == "leftovers" {
			t.Errorf("group %q in a scan without the module", g.ID)
		}
	}
}

// A1: the index is built once, and only when the module is scanned.
func TestAppIndexIsBuiltOncePerScan(t *testing.T) {
	f := newAppsFix(t)
	calls := 0
	sc := f.scanner()
	sc.Apps = func(ctx context.Context) (*apps.Index, error) {
		calls++
		return apps.Build(ctx)
	}
	f.scanWith(sc, "applications")
	if calls != 1 {
		t.Errorf("index built %d times", calls)
	}
	f.scanWith(sc, "cleanup")
	if calls != 1 {
		t.Errorf("index built for a scan without the module (%d)", calls)
	}
}

// A1: no index source, or one that fails, offers nothing and says so.
func TestNoIndexOffersNothing(t *testing.T) {
	f := newAppsFix(t)
	f.data("Library/Application Support/com.gone.old.app")
	f.age("Library/Application Support/com.gone.old.app", 60)
	sc := f.scanner()
	sc.Apps = nil
	s := f.scanWith(sc)
	if len(s.Items()) != 0 || len(notesOf(s, "apps.leftover", "index-incomplete")) != 1 {
		t.Errorf("no Apps: items %d notes %+v", len(s.Items()), s.Notes())
	}
	sc.Apps = func(context.Context) (*apps.Index, error) { return nil, errors.New("no roots") }
	s = f.scanWith(sc)
	ns := notesOf(s, "apps.leftover", "index-incomplete")
	if len(s.Items()) != 0 || len(ns) != 1 || !strings.Contains(ns[0].Detail, "no roots") {
		t.Errorf("failing Apps: items %d notes %+v", len(s.Items()), s.Notes())
	}
}

// The module is unknown to a catalogue without a table of app locations.
func TestApplicationsUnknownWithoutLocations(t *testing.T) {
	fakeHome(t)
	sc := &Scanner{Catalogue: load(t, cachesRule()...), Apps: apps.Build}
	if _, err := sc.Scan(context.Background(), []string{"applications"}, nil); !errors.Is(err, ErrUnknownModule) {
		t.Errorf("err = %v, want ErrUnknownModule", err)
	}
}

// A1: a cancelled context stops the scan, like the other sources.
func TestAppsScanIsCancellable(t *testing.T) {
	f := newAppsFix(t)
	f.app("", "Acme Foo", "com.acme.foo")
	f.data("Library/Application Support/com.acme.foo")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	s, err := f.scanner().Scan(ctx, []string{"applications"}, nil)
	if !errors.Is(err, context.Canceled) || s == nil || s.State() != Cancelled {
		t.Errorf("err %v state %v", err, s)
	}

	// Cancelled from the first item that is emitted.
	f2 := newAppsFix(t)
	f2.app("", "Acme Foo", "com.acme.foo")
	for _, loc := range []string{"Application Support", "Caches", "Application Scripts"} {
		f2.data("Library/" + loc + "/com.acme.foo")
	}
	ctx, cancel = context.WithCancel(context.Background())
	defer cancel()
	seen := 0
	s, err = f2.scanner().Scan(ctx, []string{"applications"}, func(Item) { seen++; cancel() })
	if !errors.Is(err, context.Canceled) || s.State() != Cancelled || seen != 1 {
		t.Errorf("cancel from emit: err %v state %v emitted %d", err, s.State(), seen)
	}
}

// What is emitted is what the session holds, and the copies do not share the
// key list.
func TestEmittedItemsMatchTheSession(t *testing.T) {
	f := newAppsFix(t)
	f.app("", "Dup One", "com.acme.dup")
	f.app("", "Dup Two", "com.acme.dup")
	f.data("Library/Application Support/com.acme.dup")
	var got []Item
	s, err := f.scanner().Scan(context.Background(), []string{"applications"}, func(it Item) { got = append(got, it) })
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || !reflect.DeepEqual(got, s.Items()) {
		t.Fatalf("emitted %+v, session %+v", got, s.Items())
	}
	got[0].AppKeys[0] = "changed"
	if s.Items()[0].AppKeys[0] == "changed" {
		t.Error("the emitted item shares its key list with the session")
	}
}

// A dry-run style check: the scan changes nothing on disk.
func TestAppsScanChangesNothing(t *testing.T) {
	f := newAppsFix(t)
	a := f.app("", "Acme Foo", "com.acme.foo")
	f.nested(a, "Contents/Frameworks/Helper.app", "com.acme.foo.helper")
	f.data("Library/Application Support/com.acme.foo")
	f.container("com.acme.foo", "com.acme.foo")
	mkdir(t, filepath.Join(f.home, "Library/Containers/com.acme.foo/Data/Documents"))
	f.data("Library/Caches/com.acme.foo")
	f.data("Library/Application Support/com.gone.old.app")
	f.age("Library/Application Support/com.gone.old.app", 60)
	f.data("Library/Application Support/com.gone.recent.app")
	f.container("com.gone.box.app", "com.gone.box.app")
	mkfile(t, filepath.Join(f.home, "Library/LaunchAgents/com.acme.foo.plist"), 10)
	f.pref("com.acme.foo.plist")
	sysRoot := filepath.Dir(f.root)
	beforeHome, beforeSys := snapshot(t, f.home), snapshot(t, sysRoot)
	s := f.scan("cleanup", "applications")
	if len(s.Items()) == 0 {
		t.Fatal("the scan found nothing")
	}
	if !reflect.DeepEqual(beforeHome, snapshot(t, f.home)) || !reflect.DeepEqual(beforeSys, snapshot(t, sysRoot)) {
		t.Error("the scan changed the tree")
	}
}

// A1: a location that is missing is skipped without a word; one that cannot be
// read, or that is a link, gets the existing note, under both groups when the
// leftover search looks there.
func TestLocationsThatCannotBeRead(t *testing.T) {
	f := newAppsFix(t)
	f.app("", "Acme Foo", "com.acme.foo")
	f.data("Library/Application Support/com.acme.foo") // the one location that works
	scripts := filepath.Join(f.home, "Library/Application Scripts")
	mkdir(t, scripts)
	if os.Geteuid() != 0 {
		if err := os.Chmod(scripts, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.Chmod(scripts, 0o755) })
	}
	mkdir(t, filepath.Join(f.home, "Elsewhere"))
	symlink(t, filepath.Join(f.home, "Elsewhere"), filepath.Join(f.home, "Library/WebKit"))
	s := f.scan()
	f.item(s, "Library/Application Support/com.acme.foo")
	if os.Geteuid() != 0 {
		for _, rule := range []string{"apps.part", "apps.leftover"} {
			ns := notesOf(s, rule, ReasonUnreadable)
			if len(ns) != 1 || ns[0].Path != scripts {
				t.Errorf("%s: unreadable notes %+v", rule, ns)
			}
		}
	}
	for _, rule := range []string{"apps.part", "apps.leftover"} {
		if ns := notesOf(s, rule, ReasonLink); len(ns) != 1 || !strings.HasSuffix(ns[0].Path, "Library/WebKit") {
			t.Errorf("%s: link notes %+v", rule, ns)
		}
	}
	// ~/Library/LaunchAgents and the others are absent here: no note at all.
	for _, n := range s.Notes() {
		if strings.HasSuffix(n.Path, "LaunchAgents") || strings.HasSuffix(n.Path, "HTTPStorages") {
			t.Errorf("a missing location gave a note: %+v", n)
		}
	}
}

// An owner check that, like the real one, fails for an owner that is neither a
// bundle id nor a path.
func strictOwners(running map[string]string) func() (OwnerCheck, error) {
	return func() (OwnerCheck, error) {
		return OwnerCheck{
			Running: func(owners []string) (bool, string, error) {
				for _, o := range owners {
					if !strings.Contains(o, ".") {
						return false, "", errors.New("owner " + o + " is neither a bundle id nor a path")
					}
				}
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

// Owners: the app's own id, and the nested ids that only it carries and that
// can be bundle ids. A framework two apps ship, a generic id and a name that is
// no id are left out, so another app's running process cannot block this one.
func TestOwnersAreOnlyIDsThatBelongToOneApp(t *testing.T) {
	f := newAppsFix(t)
	a := f.app("", "Alpha", "com.acme.alpha")
	b := f.app("", "Beta", "com.acme.beta")
	for _, app := range []string{a, b} {
		f.nested(app, "Contents/Frameworks/Electron Framework.framework", "com.github.Electron.framework")
		f.nested(app, "Contents/Frameworks/Shared.framework", "com.shared.helper")
	}
	f.nested(a, "Contents/Frameworks/Own.app", "com.acme.alpha.own")
	f.nested(a, "Contents/Resources/SwiftyMarkdown.bundle", "SwiftyMarkdown")
	f.data("Library/Application Support/com.acme.alpha")
	f.data("Library/Application Support/com.acme.beta")
	if ix, err := apps.Build(context.Background()); err != nil {
		t.Fatal(err)
	} else {
		found := false
		for _, app := range ix.Apps() {
			for _, n := range app.NestedIDs {
				found = found || n == "SwiftyMarkdown"
			}
		}
		if !found {
			t.Fatal("the index holds no nested id SwiftyMarkdown: the test would prove nothing")
		}
	}

	run := func(running map[string]string) (alpha, beta Item) {
		sc := f.scanner()
		sc.Owners = strictOwners(running)
		s := f.scanWith(sc)
		return f.item(s, "Library/Application Support/com.acme.alpha"), f.item(s, "Library/Application Support/com.acme.beta")
	}
	alpha, beta := run(map[string]string{"com.github.Electron.framework": "Claude", "com.shared.helper": "Helper"})
	sort.Strings(alpha.Owners)
	if !reflect.DeepEqual(alpha.Owners, []string{"com.acme.alpha", "com.acme.alpha.own"}) || !reflect.DeepEqual(beta.Owners, []string{"com.acme.beta"}) {
		t.Errorf("owners: alpha %v beta %v", alpha.Owners, beta.Owners)
	}
	if alpha.Blocked != "" || beta.Blocked != "" {
		t.Errorf("a framework that runs blocked an app: alpha %q beta %q", alpha.Blocked, beta.Blocked)
	}

	alpha, beta = run(map[string]string{"com.acme.alpha": "Alpha"})
	if alpha.Blocked != BlockedOwnerRunning || alpha.BlockedBy != "Alpha" || beta.Blocked != "" {
		t.Errorf("the app's own process: alpha %q by %q, beta %q", alpha.Blocked, alpha.BlockedBy, beta.Blocked)
	}
	alpha, beta = run(map[string]string{"com.acme.alpha.own": "Own"})
	if alpha.Blocked != BlockedOwnerRunning || beta.Blocked != "" {
		t.Errorf("a nested id only it carries: alpha %q, beta %q", alpha.Blocked, beta.Blocked)
	}
}

// An item of 1 GiB or more on disk is never-auto and never ticked with its
// app; another reason it is held stays.
func TestLargeItemsAreNeverAuto(t *testing.T) {
	apply := func(size int64, holds string) Item {
		it := Item{Risk: catalogue.RiskReview, SizeOnDisk: size}
		(&appFields{match: "id", part: "support", holds: holds}).apply(&it)
		return it
	}
	if largeItemBytes != 1<<30 {
		t.Fatalf("threshold %d", largeItemBytes)
	}
	below := apply(largeItemBytes-1, "")
	if below.Risk != catalogue.RiskReview || below.Holds != "" || !below.AppDefault {
		t.Errorf("just below: %+v", below)
	}
	at := apply(largeItemBytes, "")
	if at.Risk != catalogue.RiskNeverAuto || at.Holds != "large" || at.AppDefault || at.Preselected {
		t.Errorf("at the threshold: risk %q holds %q default %v", at.Risk, at.Holds, at.AppDefault)
	}
	for _, other := range []string{"documents", dockerTitle} {
		it := apply(largeItemBytes*8, other)
		if it.Risk != catalogue.RiskNeverAuto || it.Holds != other || it.AppDefault {
			t.Errorf("large and %q: risk %q holds %q default %v", other, it.Risk, it.Holds, it.AppDefault)
		}
	}
	// A leftover is held the same way.
	lo := Item{Risk: catalogue.RiskReview, SizeOnDisk: largeItemBytes}
	(&appFields{part: "support"}).apply(&lo)
	if lo.Risk != catalogue.RiskNeverAuto || lo.Holds != "large" {
		t.Errorf("large leftover: %+v", lo)
	}
}

func unreadableBoxes(f *appsFix, n int, mode os.FileMode) {
	for i := 0; i < n; i++ {
		name := "com.gone.box" + string(rune('a'+i)) + ".app"
		meta := filepath.Join(f.home, "Library/Containers", name, containerMeta)
		if mode == 0 {
			putText(f.t, meta, "x")
			if err := os.Chmod(meta, 0); err != nil {
				f.t.Fatal(err)
			}
			f.t.Cleanup(func() { os.Chmod(meta, 0o644) })
		} else {
			mkdir(f.t, meta) // not a file: unusable
		}
	}
}

// More than five unreadable containers in a location give one note with the
// count and the reason; five or fewer stay one note each.
func TestManyUnreadableContainersGiveOneNote(t *testing.T) {
	f := newAppsFix(t)
	unreadableBoxes(f, 5, 1)
	s := f.scan()
	ns := notesOf(s, "apps.part", "unreadable")
	if len(ns) != 5 || !strings.HasSuffix(ns[0].Path, ".app") {
		t.Errorf("five containers: %d notes %+v", len(ns), ns)
	}

	f = newAppsFix(t)
	unreadableBoxes(f, 6, 1)
	ns = notesOf(f.scan(), "apps.part", "unreadable")
	if len(ns) != 1 || ns[0].Path != filepath.Join(f.home, "Library/Containers") ||
		!strings.Contains(ns[0].Detail, "6 containers") || strings.Contains(ns[0].Detail, "Full Disk Access") {
		t.Errorf("six containers, not a permission problem: %+v", ns)
	}
}

func TestManyUnreadableContainersSayWhenPermissionIsMissing(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads everything")
	}
	f := newAppsFix(t)
	unreadableBoxes(f, 7, 0)
	ns := notesOf(f.scan(), "apps.part", "unreadable")
	if len(ns) != 1 || !strings.Contains(ns[0].Detail, "7 containers") || !strings.Contains(ns[0].Detail, "Full Disk Access") ||
		!strings.Contains(ns[0].Detail, "permission denied") {
		t.Errorf("permission notes: %+v", ns)
	}
}

// Leftover candidates the matcher holds back give one note for each location
// and reason, with the count.
func TestHeldBackLeftoversAreCounted(t *testing.T) {
	f := newAppsFix(t)
	// No evidence: a command line tool's folders.
	for _, rel := range []string{
		"Library/Application Support/com.tool.one", "Library/Application Support/com.tool.two",
		"Library/Application Support/com.tool.three", "Library/WebKit/com.tool.one",
	} {
		f.data(rel)
		f.age(rel, 90)
	}
	// A game with no bundle id, and the data of an id that looks like its own.
	putText(t, filepath.Join(f.root, "Frostpunk.app", "Contents", "MacOS", "x"), "x")
	f.data("Library/Application Support/com.studio.frostpunk")
	f.age("Library/Application Support/com.studio.frostpunk", 90)
	f.evidence("com.studio.frostpunk")
	s := f.scan()

	byLoc := func(reason string) map[string]string {
		m := map[string]string{}
		for _, n := range notesOf(s, "apps.leftover", reason) {
			m[filepath.Base(n.Path)] = n.Detail
		}
		return m
	}
	ev := byLoc("no-evidence")
	if len(ev) != 2 || !strings.HasPrefix(ev["Application Support"], "3 held back") || !strings.HasPrefix(ev["WebKit"], "1 held back") {
		t.Errorf("no-evidence notes: %v", ev)
	}
	noid := byLoc("no-id-app")
	if len(noid) != 2 || !strings.HasPrefix(noid["Application Support"], "1 held back") ||
		!strings.Contains(noid["Application Support"], "Frostpunk") || !strings.HasPrefix(noid["Application Scripts"], "1 held back") {
		t.Errorf("no-id-app notes: %v", noid)
	}
	for _, rel := range []string{"Library/Application Support/com.tool.one", "Library/Application Support/com.studio.frostpunk"} {
		if _, ok := f.byPath(s)[rel]; ok {
			t.Errorf("%s was offered", rel)
		}
	}
}
