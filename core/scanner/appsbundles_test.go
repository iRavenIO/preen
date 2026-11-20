//go:build preentest

package scanner

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"gitlab.com/koushamad/preen/core/apps"
	"gitlab.com/koushamad/preen/core/catalogue"
	"gitlab.com/koushamad/preen/core/paths"
)

var openedAt = time.Date(2026, 9, 1, 8, 30, 0, 0, time.UTC)

// A user-owned app in /Applications, in a folder below it and in
// ~/Applications each give one bundle item, with the fields of the design.
func TestBundleItems(t *testing.T) {
	f := newAppsFix(t)
	a := f.app("", "Acme Foo", "com.acme.foo")
	f.nested(a, "Contents/Frameworks/Helper.app", "com.acme.foo.helper")
	mkfile(t, filepath.Join(a, "Contents/Resources/big.bin"), 200000)
	f.app("", "Quiet App", "com.acme.quiet")
	mkdir(t, filepath.Join(f.root, "Suite"))
	f.app(filepath.Join(f.root, "Suite"), "Inner", "com.acme.inner")
	f.app(filepath.Join(f.home, "Applications"), "Home App", "com.acme.homeapp")
	f.data("Library/Application Support/com.acme.foo") // a part of the first app
	// Spotlight knows when only the first app was opened. The newest file time
	// inside it is later, and must not be used.
	t.Cleanup(apps.SetLastOpenedForTest(func(p string) (time.Time, bool) {
		if strings.HasSuffix(p, "/Acme Foo.app") {
			return openedAt, true
		}
		return time.Time{}, false
	}))
	touchAt(t, filepath.Join(a, "Contents/Resources/big.bin"), appsNow)
	s := f.scan()
	bs := bundles(s)
	if len(bs) != 4 {
		t.Fatalf("bundles %v", keysOfBundles(bs))
	}
	foo := bs["Acme Foo.app"]
	if foo.Path != appPath(t, "Acme Foo") {
		t.Errorf("path %q", foo.Path)
	}
	if foo.Module != "applications" || foo.Group != "installed-apps" || foo.RuleID != "apps.bundle" || foo.Part != "bundle" ||
		foo.Match != "bundle" || foo.Remove != catalogue.RemoveTrash || foo.Risk != catalogue.RiskReview || foo.Preselected {
		t.Errorf("bundle: %+v", foo)
	}
	if foo.App != "com.acme.foo" || foo.AppName != "Acme Foo" || foo.Label != "Acme Foo" || foo.Holds != "" ||
		foo.Blocked != "" || foo.BlockedBy != "" || !foo.AppDefault || foo.Partial || foo.IsLink {
		t.Errorf("bundle: app %q name %q label %q blocked %q default %v", foo.App, foo.AppName, foo.Label, foo.Blocked, foo.AppDefault)
	}
	if !reflect.DeepEqual(foo.Owners, []string{"com.acme.foo", "com.acme.foo.helper"}) {
		t.Errorf("owners %v", foo.Owners)
	}
	if foo.SizeOnDisk < 200000 || foo.NominalSize < 200000 {
		t.Errorf("size %d / %d", foo.SizeOnDisk, foo.NominalSize)
	}
	// The identity is the bundle's own, from a fresh look.
	st, err := os.Lstat(foo.Path)
	if err != nil || foo.Identity.Ino == 0 || foo.Identity.Type != 0x4000 || !st.IsDir() {
		t.Errorf("identity %+v, %v", foo.Identity, err)
	}
	// The key is the parts' key.
	part := f.item(s, "Library/Application Support/com.acme.foo")
	if foo.AppKey == "" || foo.AppKey != part.AppKey || len(foo.AppKeys) != 0 {
		t.Errorf("keys: bundle %q parts %q", foo.AppKey, part.AppKey)
	}
	// The Spotlight date comes through. No date stays unknown, whatever the
	// files inside say.
	if !foo.LastUsed.Equal(openedAt) {
		t.Errorf("last used %v, want %v", foo.LastUsed, openedAt)
	}
	for _, n := range []string{"Quiet App.app", "Inner.app", "Home App.app"} {
		b := bs[n]
		if !b.LastUsed.IsZero() || !b.AppDefault || b.Blocked != "" {
			t.Errorf("%s: last used %v default %v blocked %q", n, b.LastUsed, b.AppDefault, b.Blocked)
		}
	}
	// A bundle with no parts is offered, and the keys of two apps differ.
	if bs["Quiet App.app"].AppKey == "" || bs["Quiet App.app"].AppKey == foo.AppKey {
		t.Error("keys of two apps")
	}
	if !strings.HasSuffix(bs["Inner.app"].Path, "/Suite/Inner.app") || !strings.HasSuffix(bs["Home App.app"].Path, "/Applications/Home App.app") {
		t.Errorf("paths %q %q", bs["Inner.app"].Path, bs["Home App.app"].Path)
	}
	// Nothing in the module is ticked for the person; the group counts bundles.
	for _, it := range s.Items() {
		if it.Preselected {
			t.Errorf("%s is preselected", it.Path)
		}
	}
	if g := s.Groups()[0]; g.Items != 5 || g.Selected != 0 {
		t.Errorf("group %+v", g)
	}
}

func keysOfBundles(m map[string]Item) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

// A deep app, an Apple system app and a linked app give no bundle item.
func TestSomeAppsGiveNoBundleItem(t *testing.T) {
	f := newAppsFix(t)
	f.app("", "Plain", "com.acme.plain")
	mkdir(t, filepath.Join(f.root, "A/B"))
	f.app(filepath.Join(f.root, "A/B"), "Deep", "com.acme.deep")
	putText(t, filepath.Join(f.sys, "Safari.app", "Contents", "Info.plist"), plistXML("com.apple.Safari", "Safari"))
	real := f.app(f.home, "Real", "com.acme.real") // outside every app folder
	symlink(t, real, filepath.Join(f.root, "Linked.app"))
	bs := bundles(f.scan())
	if len(bs) != 1 || bs["Plain.app"].App != "com.acme.plain" {
		t.Errorf("bundles %v", keysOfBundles(bs))
	}
}

// Each reason a bundle is listed but blocked, with the apps package's seams
// for the owner and for write access.
func TestBundleBlockedReasons(t *testing.T) {
	f := newAppsFix(t)
	f.app("", "Fine", "com.acme.fine")
	f.app("", "Faker", "com.apple.FakeApp")
	putText(t, filepath.Join(f.root, "Odd.app", "Contents", "MacOS", "odd"), "x")
	ext := f.app("", "Extender", "com.acme.extender")
	mkdir(t, filepath.Join(ext, "Contents/Library/SystemExtensions/x.systemextension"))
	mkfile(t, filepath.Join(ext, "Contents/Library/SystemExtensions/x.systemextension/f"), 10)
	dmn := f.app("", "Daemon", "com.acme.daemon")
	mkfile(t, filepath.Join(dmn, "Contents/Library/LaunchDaemons/com.acme.daemon.plist"), 10)
	f.app("", "Both", "com.apple.Both") // running as well: the static reason stays

	sc := f.scanner()
	sc.Owners = fakeOwners(map[string]string{"com.apple.Both": "Both", "com.acme.fine": "Fine"})
	bs := bundles(f.scanWith(sc))
	want := map[string][2]string{
		"Fine.app":     {BlockedOwnerRunning, "Fine"},
		"Faker.app":    {BlockedApple, ""},
		"Odd.app":      {BlockedNoID, ""},
		"Extender.app": {BlockedSystemExtension, ""},
		"Daemon.app":   {BlockedNeedsAdmin, ""},
		"Both.app":     {BlockedApple, ""},
	}
	for name, w := range want {
		b, ok := bs[name]
		if !ok {
			t.Errorf("%s is not listed", name)
			continue
		}
		if b.Blocked != w[0] || b.AppDefault || b.Preselected {
			t.Errorf("%s: blocked %q default %v, want %q", name, b.Blocked, b.AppDefault, w[0])
		}
		if w[0] != BlockedOwnerRunning && b.BlockedBy == "" {
			t.Errorf("%s: no text for %q", name, w[0])
		}
		if name == "Fine.app" && b.BlockedBy != "Fine" {
			t.Errorf("running by %q", b.BlockedBy)
		}
	}
	if odd := bs["Odd.app"]; odd.App != "" || len(odd.Owners) != 0 || odd.AppKey == "" {
		t.Errorf("app without an id: %+v", odd)
	}

	// Not owned by the user: a bundle with nothing else against it goes through
	// the Finder (listed, not blocked, never ticked with its app); one with a
	// launch daemon or a system extension keeps its refusal.
	t.Cleanup(apps.SetUIDForTest(uint32(os.Getuid()) + 1))
	bs = bundles(f.scan())
	if b := bs["Fine.app"]; b.Blocked != "" || !b.ViaFinder || b.Note != NoteViaFinder || b.AppDefault || b.Preselected {
		t.Errorf("not owned by the user: %+v", b)
	}
	if b := bs["Daemon.app"]; b.Blocked != BlockedNeedsAdmin || b.ViaFinder || b.Note != "" || b.AppDefault {
		t.Errorf("a daemon and not owned by the user: blocked %q via %v", b.Blocked, b.ViaFinder)
	}
	if b := bs["Extender.app"]; b.Blocked != BlockedNeedsAdmin || b.ViaFinder {
		t.Errorf("a system extension and not owned by the user: blocked %q via %v", b.Blocked, b.ViaFinder)
	}
	for _, n := range []string{"Faker.app", "Odd.app", "Both.app"} {
		if b := bs[n]; b.ViaFinder {
			t.Errorf("%s goes through the Finder", n)
		}
	}
}

// An app owned by another user inside a folder the user can write (the usual
// root-owned app in /Applications) goes through the Finder: it is not blocked.
func TestBundleOwnedByAnotherUserInAWritableFolderGoesThroughTheFinder(t *testing.T) {
	f := newAppsFix(t)
	f.app("", "Fine", "com.acme.fine")
	t.Cleanup(apps.SetUIDForTest(uint32(os.Getuid()) + 1))
	t.Cleanup(apps.SetWritableForTest(func(string) bool { return true }))
	b := bundles(f.scan())["Fine.app"]
	if b.Blocked != "" || b.BlockedBy != "" || !b.ViaFinder || b.Note != NoteViaFinder || b.AppDefault {
		t.Errorf("blocked %q by %q default %v via %v note %q", b.Blocked, b.BlockedBy, b.AppDefault, b.ViaFinder, b.Note)
	}
}

// Preen's own app, and the app that holds the program running the engine, are
// listed blocked as protected and are not ticked with the app.
func TestPreenAndEngineBundlesAreBlocked(t *testing.T) {
	f := newAppsFix(t)
	f.app("", "Preen", apps.PreenID)
	eng := f.app("", "Holder", "com.acme.holder")
	f.app("", "Other", "com.acme.other")
	exe := filepath.Join(eng, "Contents", "MacOS", "preen")
	sc := f.scanner()
	sc.EngineExe = func() (string, error) { return exe, nil }
	bs := bundles(f.scanWith(sc))
	for _, n := range []string{"Preen.app", "Holder.app"} {
		b := bs[n]
		if b.Blocked != BlockedProtected || b.BlockedBy == "" || b.AppDefault || b.Preselected {
			t.Errorf("%s: blocked %q by %q default %v", n, b.Blocked, b.BlockedBy, b.AppDefault)
		}
	}
	if b := bs["Other.app"]; b.Blocked != "" || !b.AppDefault {
		t.Errorf("Other.app: blocked %q default %v", b.Blocked, b.AppDefault)
	}
	// With no engine path, or one that cannot be told, only Preen's own id holds.
	sc.EngineExe = func() (string, error) { return "", os.ErrNotExist }
	if b := bundles(f.scanWith(sc))["Holder.app"]; b.Blocked != "" {
		t.Errorf("Holder.app blocked %q with no engine path", b.Blocked)
	}
}

// A folder the user cannot write to sends the bundle through the Finder as well.
func TestBundleInUnwritableFolderGoesThroughTheFinder(t *testing.T) {
	f := newAppsFix(t)
	f.app("", "Fine", "com.acme.fine")
	t.Cleanup(apps.SetWritableForTest(func(string) bool { return false }))
	b := bundles(f.scan())["Fine.app"]
	if b.Blocked != "" || b.BlockedBy != "" || !b.ViaFinder || b.Note != NoteViaFinder || b.AppDefault {
		t.Errorf("unwritable folder: blocked %q by %q default %v via %v", b.Blocked, b.BlockedBy, b.AppDefault, b.ViaFinder)
	}
}

// The order of the reasons, and the one that no scan can make: another device.
func TestBundleBlockReasonTable(t *testing.T) {
	ok := apps.App{BundleID: "com.acme.x", OwnedByUser: true, ParentWritable: true}
	cases := []struct {
		name string
		a    apps.App
		dev  bool
		want string
	}{
		{"clean", ok, false, ""},
		{"other device", ok, true, BlockedOtherDevice},
		{"no id", apps.App{OwnedByUser: true, ParentWritable: true}, false, BlockedNoID},
		{"apple upper case", apps.App{BundleID: "COM.Apple.Pages", OwnedByUser: true, ParentWritable: true}, false, BlockedApple},
		{"not apple", apps.App{BundleID: "com.applesauce.x", OwnedByUser: true, ParentWritable: true}, false, ""},
		{"system extension", apps.App{BundleID: "com.acme.x", SystemExtension: true, OwnedByUser: true, ParentWritable: true}, false, BlockedSystemExtension},
		{"not owned", apps.App{BundleID: "com.acme.x", ParentWritable: true}, false, BlockedNeedsAdmin},
		{"not writable", apps.App{BundleID: "com.acme.x", OwnedByUser: true}, false, BlockedNeedsAdmin},
		{"daemon", apps.App{BundleID: "com.acme.x", OwnedByUser: true, ParentWritable: true, HasDaemon: true}, false, BlockedNeedsAdmin},
		{"admin before device", apps.App{BundleID: "com.acme.x", ParentWritable: true}, true, BlockedNeedsAdmin},
		{"no id before the rest", apps.App{SystemExtension: true, HasDaemon: true}, true, BlockedNoID},
		{"Preen's own id", apps.App{BundleID: "Dev.Koushamad.Preen", OwnedByUser: true, ParentWritable: true}, false, BlockedProtected},
		{"Preen's own id before admin", apps.App{BundleID: apps.PreenID, SystemExtension: true}, true, BlockedProtected},
		{"admin before system extension", apps.App{BundleID: "com.acme.x", HasDaemon: true, SystemExtension: true, OwnedByUser: true, ParentWritable: true}, false, BlockedNeedsAdmin},
		{"system extension before device", apps.App{BundleID: "com.acme.x", SystemExtension: true, OwnedByUser: true, ParentWritable: true}, true, BlockedSystemExtension},
	}
	for _, c := range cases {
		got, by := bundleBlock(c.a, c.dev, "")
		if got != c.want || (got != "" && by == "") {
			t.Errorf("%s: %q (%q), want %q", c.name, got, by, c.want)
		}
	}
}

// Only a bundle item of the bundle rule takes the CheckBundle branch of the
// path check, and a bundle path never passes the general check.
func TestOnlyBundlesTakeTheBundleBranch(t *testing.T) {
	f := newAppsFix(t)
	f.app("", "Plain", "com.acme.plain")
	app := appPath(t, "Plain")
	ch, err := paths.NewChecker()
	if err != nil {
		t.Fatal(err)
	}
	r := &run{checker: ch}
	rel := []string{bundleMark, "x", "Plain.app"}
	good := &listedExt{app: &appFields{part: catalogue.PartBundle}}
	e := catalogue.Entry{ID: apps.RuleBundle, Module: appsModule}
	if !r.itemPathAllowed(e, good, rel, app) {
		t.Fatal("the bundle is refused")
	}
	for name, c := range map[string]struct {
		e   catalogue.Entry
		ext *listedExt
		rel []string
	}{
		"no ext":        {e, nil, rel},
		"no app fields": {e, &listedExt{}, rel},
		"part support":  {e, &listedExt{app: &appFields{part: catalogue.PartSupport}}, rel},
		"part rule":     {catalogue.Entry{ID: RulePart, Module: appsModule}, good, rel},
		"other module":  {catalogue.Entry{ID: apps.RuleBundle, Module: "cleanup"}, good, rel},
		"home rel":      {e, good, []string{"Applications", "Plain.app"}},
		"short rel":     {e, good, []string{bundleMark}},
	} {
		if r.itemPathAllowed(c.e, c.ext, c.rel, app) {
			t.Errorf("%s: the bundle branch was taken", name)
		}
	}
	// A path that CheckBundle refuses is refused: a folder inside the app.
	if r.itemPathAllowed(e, good, rel, filepath.Join(app, "Contents")) {
		t.Error("CheckBundle's refusal was not honoured")
	}
}

// Bundles that the path check refuses are counted in one note, and not offered.
func TestRefusedBundlesAreCounted(t *testing.T) {
	f := newAppsFix(t)
	f.app("", "Fine", "com.acme.fine")
	p := filepath.Join(f.root, "Bad\x01Name.app")
	putText(t, filepath.Join(p, "Contents", "Info.plist"), plistXML("com.acme.bad", "Bad"))
	s := f.scan()
	bs := bundles(s)
	if _, ok := bs["Fine.app"]; !ok || len(bs) != 1 {
		t.Fatalf("bundles %v", keysOfBundles(bs))
	}
	ns := notesOf(s, "apps.bundle", "bundle-refused")
	if len(ns) != 1 || !strings.HasPrefix(ns[0].Detail, "1 bundles not offered") || !strings.Contains(ns[0].Detail, "bundle-shape") {
		t.Errorf("notes %+v", s.Notes())
	}
}

// bundleViaFinder says "through the Finder" only for a bundle that bundleBlock
// refused as needs-admin, that root does not own, and that has no daemon, no
// system extension and is on its folder's device. A bundle that root owns needs
// Preen's helper (fixes 0.2.1, rule 7). Mutation caught: dropping any one of the
// terms.
func TestBundleViaFinderTable(t *testing.T) {
	root := apps.App{BundleID: "com.acme.x", ParentWritable: true}
	other := apps.App{BundleID: "com.acme.x", ParentWritable: true, OwnerUID: 503}
	cases := []struct {
		name string
		a    apps.App
		dev  bool
		want bool
	}{
		{"owned by root", root, false, false},
		{"owned by another user", other, false, true},
		{"folder not writable", apps.App{BundleID: "com.acme.x", OwnedByUser: true}, false, true},
		{"owned by the user in a writable folder", apps.App{BundleID: "com.acme.x", OwnedByUser: true, ParentWritable: true}, false, false},
		{"root with a daemon", apps.App{BundleID: "com.acme.x", ParentWritable: true, HasDaemon: true}, false, false},
		{"root with a system extension", apps.App{BundleID: "com.acme.x", ParentWritable: true, SystemExtension: true}, false, false},
		{"root on another device", root, true, false},
		{"root with an Apple id", apps.App{BundleID: "com.apple.x", ParentWritable: true}, false, false},
		{"root with no id", apps.App{ParentWritable: true}, false, false},
		{"root with Preen's id", apps.App{BundleID: apps.PreenID, ParentWritable: true}, false, false},
	}
	for _, c := range cases {
		reason, _ := bundleBlock(c.a, c.dev, "")
		if got := bundleViaFinder(c.a, c.dev, reason); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
	// A bundle that root owns needs the helper, whatever else is against it (a
	// daemon, an extension), as long as the check blocks it as needs-admin; another
	// user's bundle, one the user owns and one that macOS or Apple keeps do not.
	helper := []struct {
		name string
		a    apps.App
		want bool
	}{
		{"owned by root", root, true},
		{"root with a daemon", apps.App{BundleID: "com.acme.x", ParentWritable: true, HasDaemon: true}, true},
		{"owned by another user", other, false},
		{"owned by the user, folder not writable", apps.App{BundleID: "com.acme.x", OwnedByUser: true}, false},
		{"root with an Apple id", apps.App{BundleID: "com.apple.x", ParentWritable: true}, false},
	}
	for _, c := range helper {
		reason, _ := bundleBlock(c.a, false, "")
		if got := bundleNeedsHelper(c.a, reason); got != c.want {
			t.Errorf("%s: needs the helper %v, want %v", c.name, got, c.want)
		}
		if got := bundleNeedsHelper(c.a, reason); got && bundleViaFinder(c.a, false, reason) {
			t.Errorf("%s: both the helper and the Finder", c.name)
		}
	}
	// The engine's own bundle.
	a := apps.App{BundleID: "com.acme.x", ParentWritable: true, Path: "/Applications/X.app"}
	reason, _ := bundleBlock(a, false, "/Applications/X.app/Contents/MacOS/x")
	if bundleViaFinder(a, false, reason) {
		t.Error("the bundle that holds the engine goes through the Finder")
	}
}
