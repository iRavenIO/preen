//go:build preentest

package scanner

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gitlab.com/koushamad/preen/core/apps"
	"gitlab.com/koushamad/preen/core/catalogue"
	"gitlab.com/koushamad/preen/core/codesig"
	"gitlab.com/koushamad/preen/core/paths"
	"gitlab.com/koushamad/preen/core/startup"
)

// fakeSigner answers the signing facts of the bundles a test names, by path,
// and an error for any other.
type fakeSigner struct {
	facts map[string]codesig.Facts
	asked []string
}

func (s *fakeSigner) Bundle(path string) (codesig.Facts, error) {
	s.asked = append(s.asked, path)
	if f, ok := s.facts[path]; ok {
		return f, nil
	}
	return codesig.Facts{}, codesig.ErrBusy
}

// subject is the person the scan is for. With own set it is the user that owns
// the fake bundles (they are the person's); without, another user id, so that
// the bundles look root-owned and the folder cannot be written by the person.
func (f *appsFix) subject(own bool) apps.Subject {
	uid := uint32(os.Getuid())
	if !own {
		uid++
	}
	return apps.Subject{Home: f.home, UID: uid, GIDs: []uint32{uint32(os.Getgid())}}
}

// rootScanner is a root scanner for the applications module on the fake root.
func (f *appsFix) rootScanner(own bool) (*RootScanner, *fakeSigner) {
	sg := &fakeSigner{facts: map[string]codesig.Facts{}}
	sub := f.subject(own)
	return &RootScanner{
		Catalogue: f.cat,
		Now:       func() time.Time { return appsNow },
		Checker: func() (*paths.RootChecker, error) {
			return paths.NewRootCheckerWith(func(string) (bool, error) { return false, nil })
		},
		OwnerOK:     func([]string, uint32) bool { return true },
		OtherPerson: func(uint32) bool { return false },
		Person:      &sub,
		Signer:      sg,
		SystemRows:  func(context.Context, startup.Person) (startup.SystemList, error) { return startup.SystemList{}, nil },
	}, sg
}

func (f *appsFix) rootScan(sc *RootScanner) *Session {
	f.t.Helper()
	s, err := sc.Scan(context.Background(), []string{"applications"}, nil)
	if err != nil {
		f.t.Fatal(err)
	}
	if s.State() != Finished {
		f.t.Fatalf("state %v", s.State())
	}
	return s
}

// rootItems returns the items of a root scan by logical path.
func rootItems(s *Session) map[string]Item {
	m := map[string]Item{}
	for _, it := range s.Items() {
		m[it.Path] = it
	}
	return m
}

func noteReasons(s *Session, reason string) []string {
	var out []string
	for _, n := range s.Notes() {
		if n.Reason == reason {
			out = append(out, n.Detail+" "+n.Path)
		}
	}
	return out
}

// An app that needs root is an item; one the person's own engine removes is
// not. The rule is 6.2: not the person's, a folder the person cannot write, a
// launch daemon in the bundle, an id-tied file under /Library, or a job in the
// system domain.
func TestRootScanBundlesNeedRoot(t *testing.T) {
	f := newAppsFix(t)
	f.app("", "Plain", "com.acme.plain")
	daemon := f.app("", "Daemon", "com.acme.daemon")
	mkfile(t, filepath.Join(daemon, "Contents/Library/LaunchDaemons/com.acme.daemon.plist"), 10)
	f.app("", "Parted", "com.acme.parted")
	f.sysFile("/Library/LaunchDaemons/com.acme.parted.plist", daemonPlist("com.acme.parted"))
	f.app("", "Jobbed", "com.acme.jobbed")
	f.app(filepath.Join(f.root, "Suite"), "Inner", "com.acme.inner")

	// The person owns everything: only the apps with a root part are items.
	sc, _ := f.rootScanner(true)
	sc.SystemRows = func(context.Context, startup.Person) (startup.SystemList, error) {
		return startup.SystemList{Rows: []startup.Row{{
			Label: "com.acme.jobbed.job", Domain: "system", Match: startup.MatchProgram, App: "com.acme.jobbed",
			AppPath: filepath.Join(f.root, "Jobbed.app"),
		}}}, nil
	}
	got := rootItems(f.rootScan(sc))
	wantPaths := map[string]bool{"/Applications/Daemon.app": true, "/Applications/Parted.app": true, "/Applications/Jobbed.app": true}
	for p := range got {
		if got[p].Part == catalogue.PartBundle && !wantPaths[p] {
			t.Errorf("a bundle the person's engine removes is an item: %s", p)
		}
	}
	for p := range wantPaths {
		if it, ok := got[p]; !ok || it.Part != catalogue.PartBundle {
			t.Errorf("no bundle item at %s", p)
		}
	}
	if it := got["/Applications/Jobbed.app"]; len(it.Stops) != 1 || it.Stops[0] != "com.acme.jobbed.job" {
		t.Errorf("stops %v", it.Stops)
	}

	// Another person's: every app of /Applications, one folder down too.
	sc, _ = f.rootScanner(false)
	got = rootItems(f.rootScan(sc))
	for _, p := range []string{"/Applications/Plain.app", "/Applications/Suite/Inner.app", "/Applications/Daemon.app"} {
		if it, ok := got[p]; !ok || it.Part != catalogue.PartBundle || it.Blocked != "" {
			t.Errorf("%s: %+v", p, it)
		}
	}
}

// The fields of an item, and what is never set.
func TestRootScanBundleItemFields(t *testing.T) {
	f := newAppsFix(t)
	foo := f.app("", "Foo", "com.acme.foo")
	mkfile(t, filepath.Join(foo, "Contents/MacOS/foo"), 4096)
	f.app("", "Bar", "com.acme.bar")
	sc, sg := f.rootScanner(false)
	res, _ := filepath.EvalSymlinks(foo)
	sg.facts[res] = codesig.Facts{Kind: codesig.DeveloperID, SignedBy: "Acme Inc.", Identifier: "com.acme.foo"}
	sc.SystemRows = func(context.Context, startup.Person) (startup.SystemList, error) {
		return startup.SystemList{Rows: []startup.Row{
			{Label: "com.acme.foo.b", Domain: "system", Match: startup.MatchID, App: "com.acme.foo"},
			{Label: "com.acme.foo.a", Domain: "gui", Match: startup.MatchRegistered, App: "com.acme.foo"},
			{Label: "com.acme.foo.declared", Domain: "system", Match: startup.MatchDeclared, App: "com.acme.foo"},
			{Label: "com.acme.foo.locked", Domain: "system", Match: startup.MatchProgram, App: "com.acme.foo", WhyNot: "managed"},
			{Label: "com.acme.foo.two", Domain: "system", Match: startup.MatchProgram, App: "com.acme.foo", Apps: []string{"x", "y"}},
			{Label: "bad label;rm", Domain: "system", Match: startup.MatchProgram, App: "com.acme.foo"},
			{Label: "com.acme.bar.job", Domain: "system", Match: startup.MatchProgram, App: "com.acme.bar", AppPath: "/elsewhere/Bar.app"},
		}}, nil
	}
	s := f.rootScan(sc)
	it := rootItems(s)["/Applications/Foo.app"]
	switch {
	case it.App != "com.acme.foo" || it.AppPath != "/Applications/Foo.app" || it.Part != catalogue.PartBundle || it.Match != MatchBundle:
		t.Errorf("fields: %+v", it)
	case it.RuleID != "apps.system-bundle" || it.Group != GroupInstalledApps || it.Module != "applications":
		t.Errorf("rule: %q group %q module %q", it.RuleID, it.Group, it.Module)
	case it.Preselected || it.AppDefault || it.Risk != catalogue.RiskReview || it.Remove != catalogue.RemoveTrash:
		t.Errorf("selection: preselected %v default %v risk %q remove %q", it.Preselected, it.AppDefault, it.Risk, it.Remove)
	case it.Signature != "developer-id" || it.SignedBy != "Acme Inc.":
		t.Errorf("signature %q by %q", it.Signature, it.SignedBy)
	case len(it.Stops) != 2 || it.Stops[0] != "com.acme.foo.a" || it.Stops[1] != "com.acme.foo.b":
		t.Errorf("stops %v (a declared, a locked, a shared and an unsafe label are left out)", it.Stops)
	case it.SizeOnDisk <= 0 || it.AppKey == "" || it.AppIdentity.Ino == 0 || it.Identity.Ino != it.AppIdentity.Ino:
		t.Errorf("size %d key %q identity %+v app identity %+v", it.SizeOnDisk, it.AppKey, it.Identity, it.AppIdentity)
	}
	// A bundle whose signature cannot be read is unknown, and the scan goes on.
	bar := rootItems(s)["/Applications/Bar.app"]
	if bar.Signature != "unknown" || bar.SignedBy != "" || len(bar.Stops) != 0 {
		t.Errorf("Bar: signature %q by %q stops %v", bar.Signature, bar.SignedBy, bar.Stops)
	}
	for _, p := range sg.asked {
		if !strings.HasPrefix(p, f.root) && !strings.HasPrefix(p, "/private"+f.root) {
			t.Errorf("signature asked for %s", p)
		}
	}
}

// Preen is refused by its bundle id, whatever the bundle is called and wherever
// it lies; so are Apple's apps, apps with no id and links. Each is counted in a
// note and none is an item.
func TestRootScanRefusesPreenAppleNoIDAndLinks(t *testing.T) {
	f := newAppsFix(t)
	f.app("", "Preen", apps.PreenID)
	f.app("", "Preen 2", apps.PreenID)
	f.app(filepath.Join(f.root, "Utilities"), "Preen", apps.PreenID)
	f.app(filepath.Join(f.root, "Suite"), "Renamed", "Dev.Koushamad.PREEN")
	f.app("", "Numbers", "com.apple.iWork.Numbers")
	putText(t, filepath.Join(f.root, "Odd.app", "Contents", "MacOS", "odd"), "x")
	sysRoot, err := paths.SystemRoot()
	if err != nil {
		t.Fatal(err)
	}
	target := f.app(filepath.Join(sysRoot, "opt/Elsewhere"), "Linked", "com.acme.linked")
	symlink(t, target, filepath.Join(f.root, "Linked.app"))
	f.app("", "Fine", "com.acme.fine")
	sc, _ := f.rootScanner(false)
	s := f.rootScan(sc)
	got := rootItems(s)
	for p, it := range got {
		if it.Part == catalogue.PartBundle && p != "/Applications/Fine.app" {
			t.Errorf("an item for %s (%s)", p, it.App)
		}
	}
	if _, ok := got["/Applications/Fine.app"]; !ok {
		t.Error("the ordinary app is not an item")
	}
	notes := strings.Join(noteReasons(s, ReasonBundleRefused), "\n")
	for _, w := range []string{"Preen's own app (4)", "apple (1)", "no id (1)"} {
		if !strings.Contains(notes, w) {
			t.Errorf("note %q does not say %q", notes, w)
		}
	}
	if len(noteReasons(s, ReasonLink)) == 0 {
		t.Error("the link has no note")
	}
}

// What macOS keeps is listed with the reason macos and never offered: a bundle
// with the restricted flag, one inside a folder that has it, Safari reached
// through a link into the cryptex, and a bundle on a volume macOS keeps. An app
// on an external volume is not kept.
func TestRootScanListsWhatMacOSKeeps(t *testing.T) {
	f := newAppsFix(t)
	sysRoot, err := paths.SystemRoot()
	if err != nil {
		t.Fatal(err)
	}
	sys, err := filepath.EvalSymlinks(sysRoot)
	if err != nil {
		t.Fatal(err)
	}
	flagged := f.app("", "Flagged", "com.acme.flagged")
	suite := filepath.Join(f.root, "Suite")
	f.app(suite, "Inner", "com.acme.inner")
	onSys := f.app("", "OnSystem", "com.acme.onsystem")
	onExt := f.app("", "OnExternal", "com.acme.onexternal")
	f.app("", "Free", "com.acme.free")
	safari := f.app(filepath.Join(sys, "System/Cryptexes/App/System/Applications"), "Safari", "com.apple.Safari")
	symlink(t, safari, filepath.Join(f.root, "Safari.app"))
	flaggedR, _ := filepath.EvalSymlinks(flagged)
	suiteR, _ := filepath.EvalSymlinks(suite)
	onSysR, _ := filepath.EvalSymlinks(onSys)
	onExtR, _ := filepath.EvalSymlinks(onExt)
	t.Cleanup(apps.SetFileFlagsForTest(func(p string) (uint32, error) {
		if p == flaggedR || p == suiteR {
			return apps.RestrictedFlagForTest, nil
		}
		return 0, nil
	}))
	t.Cleanup(apps.SetVolumeForTest(func(p string) (apps.VolumeInfo, error) {
		switch p {
		case sys:
			return apps.VolumeInfo{ID: "system", Mount: "/"}, nil
		case onSysR:
			return apps.VolumeInfo{ID: "system", Mount: "/"}, nil
		case onExtR:
			return apps.VolumeInfo{ID: "ext", Mount: "/Volumes/Backup"}, nil
		}
		return apps.VolumeInfo{ID: "data", Mount: "/System/Volumes/Data"}, nil
	}))
	sc, _ := f.rootScanner(false)
	got := rootItems(f.rootScan(sc))
	for _, p := range []string{"/Applications/Flagged.app", "/Applications/Suite/Inner.app", "/Applications/OnSystem.app", "/Applications/Safari.app"} {
		it, ok := got[p]
		if !ok {
			t.Errorf("%s is not listed", p)
			continue
		}
		if it.Blocked != BlockedMacOS || it.BlockedBy != "macOS keeps this app. It cannot be removed." || it.Preselected || it.AppDefault {
			t.Errorf("%s: blocked %q by %q", p, it.Blocked, it.BlockedBy)
		}
	}
	for _, p := range []string{"/Applications/OnExternal.app", "/Applications/Free.app"} {
		if it, ok := got[p]; !ok || it.Blocked != "" {
			t.Errorf("%s: %+v", p, it)
		}
	}
}

// An app with a system extension is an item that is blocked, never offered. A
// hidden bundle is found too.
func TestRootScanSystemExtensionIsListedBlocked(t *testing.T) {
	f := newAppsFix(t)
	for _, name := range []string{"Extender", ".HiddenManager"} {
		p := f.app("", name, "com.acme."+strings.TrimPrefix(strings.ToLower(name), "."))
		mkdir(t, filepath.Join(p, "Contents/Library/SystemExtensions/x.systemextension"))
		mkfile(t, filepath.Join(p, "Contents/Library/SystemExtensions/x.systemextension/f"), 10)
	}
	sc, _ := f.rootScanner(false)
	got := rootItems(f.rootScan(sc))
	for _, p := range []string{"/Applications/Extender.app", "/Applications/.HiddenManager.app"} {
		if it := got[p]; it.Blocked != BlockedSystemExtension || it.Preselected || it.AppDefault {
			t.Errorf("%s: %+v", p, it)
		}
	}
}

// Files of the four folders under /Library: an installed app's by the forms of
// an id, a leftover's by part 5's rules, one name once, and nothing else.
func TestRootScanPartsAndLeftovers(t *testing.T) {
	f := newAppsFix(t)
	foo := f.app("", "Foo", "com.foo.bar")
	f.nested(foo, "Contents/Library/LoginItems/Helper.app", "com.foo.bar.loginhelper")
	a := f.app("", "A", "com.a.one")
	b := f.app("", "B", "com.b.two")
	f.nested(a, "Contents/Library/Helper.app", "com.shared.vendor.lib")
	f.nested(b, "Contents/Library/Helper.app", "com.shared.vendor.lib")
	f.app(filepath.Join(f.home, "Applications"), "Homey", "com.home.app")
	f.app("", "Preen", apps.PreenID)

	f.sysFile("/Library/LaunchDaemons/com.foo.bar.plist", daemonPlist("com.foo.bar"))
	f.sysFile("/Library/LaunchDaemons/com.foo.bar.helper.plist", daemonPlist("com.foo.bar.helper"))
	f.sysFile("/Library/PrivilegedHelperTools/com.foo.bar.helper", strings.Repeat("x", 4096))
	f.sysDir("/Library/Application Support/com.foo.bar.loginhelper")
	f.sysDir("/Library/Application Support/com.shared.vendor.lib")
	f.sysFile("/Library/LaunchDaemons/com.home.app.plist", daemonPlist("com.home.app"))
	f.sysFile("/Library/LaunchDaemons/"+apps.PreenID+".plist", daemonPlist(apps.PreenID))
	f.sysFile("/Library/LaunchDaemons/com.gone.tool.plist", daemonPlist("com.gone.tool"))
	f.sysDir("/Library/Application Support/com.gone.tool")

	sc, _ := f.rootScanner(false)
	s := f.rootScan(sc)
	got := rootItems(s)
	type want struct{ rule, app, group, match string }
	for p, w := range map[string]want{
		"/Library/LaunchDaemons/com.foo.bar.plist":             {"apps.system-part.daemon", "com.foo.bar", GroupInstalledApps, apps.MatchID},
		"/Library/LaunchDaemons/com.foo.bar.helper.plist":      {"apps.system-part.daemon", "com.foo.bar", GroupInstalledApps, apps.MatchID},
		"/Library/PrivilegedHelperTools/com.foo.bar.helper":    {"apps.system-part.helper", "com.foo.bar", GroupInstalledApps, apps.MatchID},
		"/Library/Application Support/com.foo.bar.loginhelper": {"apps.system-part.support", "com.foo.bar", GroupInstalledApps, apps.MatchID},
		"/Library/LaunchDaemons/com.gone.tool.plist":           {"apps.system-leftover.daemon", "com.gone.tool", GroupLeftovers, ""},
		"/Library/Application Support/com.gone.tool":           {"apps.system-leftover.support", "com.gone.tool", GroupLeftovers, ""},
	} {
		it, ok := got[p]
		if !ok {
			t.Errorf("no item at %s", p)
			continue
		}
		if it.RuleID != w.rule || it.App != w.app || it.Group != w.group || it.Match != w.match || it.Part != PartSystem {
			t.Errorf("%s: rule %q app %q group %q match %q part %q", p, it.RuleID, it.App, it.Group, it.Match, it.Part)
		}
		if it.Preselected || it.AppDefault || it.Blocked != "" || it.SizeOnDisk <= 0 {
			t.Errorf("%s: preselected %v default %v blocked %q size %d", p, it.Preselected, it.AppDefault, it.Blocked, it.SizeOnDisk)
		}
		if w.match == apps.MatchID {
			if it.AppPath != "/Applications/Foo.app" || it.AppKey == "" || it.AppIdentity.Ino == 0 {
				t.Errorf("%s: app path %q key %q identity %+v", p, it.AppPath, it.AppKey, it.AppIdentity)
			}
		} else if it.AppPath != "" || it.AppKey != "" {
			t.Errorf("%s: a leftover has app path %q key %q", p, it.AppPath, it.AppKey)
		}
		if it.Risk != catalogue.RiskReview && w.group == GroupInstalledApps || it.Risk != catalogue.RiskNeverAuto && w.group == GroupLeftovers {
			t.Errorf("%s: risk %q", p, it.Risk)
		}
	}
	// Not offered: a shared id, an app outside /Applications, Preen's own.
	for _, p := range []string{
		"/Library/Application Support/com.shared.vendor.lib", "/Library/LaunchDaemons/com.home.app.plist",
		"/Library/LaunchDaemons/" + apps.PreenID + ".plist",
	} {
		if _, ok := got[p]; ok {
			t.Errorf("%s is offered", p)
		}
	}
	// One name is one item, whichever entry's pattern it also fits.
	paths := map[string]int{}
	for _, it := range s.Items() {
		paths[strings.ToLower(it.Path)]++
	}
	for p, n := range paths {
		if n != 1 {
			t.Errorf("%s is emitted %d times", p, n)
		}
	}
	notes := strings.Join(f.systemNotes(s), "\n")
	if !strings.Contains(notes, "the id belongs to more than one installed app") {
		t.Errorf("notes: %q", notes)
	}
}

// With a list of installed apps that is not complete, no file under /Library is
// offered, a leftover's or an installed app's, and one note says so.
func TestRootScanHoldsBackEveryFileUnderLibraryWithAnIncompleteIndex(t *testing.T) {
	f := newAppsFix(t)
	f.app("", "Foo", "com.foo.bar")
	f.sysDir("/Library/Application Support/com.gone.tool")
	f.sysDir("/Library/Application Support/com.foo.bar")
	t.Cleanup(apps.SetLaunchServicesForTest(func(id string) (bool, error) {
		if id == "com.gone.tool" {
			return false, errors.New("launch services is down")
		}
		return id == "com.apple.finder", nil
	}))
	sc, _ := f.rootScanner(false)
	s := f.rootScan(sc)
	got := rootItems(s)
	if _, ok := got["/Library/Application Support/com.gone.tool"]; ok {
		t.Error("a leftover is offered with an index that is not complete")
	}
	if _, ok := got["/Library/Application Support/com.foo.bar"]; ok {
		t.Error("the file of an installed app is offered with an index that is not complete")
	}
	if n := len(noteReasons(s, ReasonIndexIncomplete)); n != 1 {
		t.Errorf("%d notes about the index, want one", n)
	}
	if len(noteReasons(s, ReasonIndexIncomplete)) == 0 {
		t.Error("no note about the index")
	}
}

// No other item of the five places is ever offered.
func TestRootScanOffersNothingElseOfThePlaces(t *testing.T) {
	f := newAppsFix(t)
	f.app("", "Fine", "com.acme.fine") // the person's own: not an item either
	for _, d := range []string{"LaunchDaemons", "LaunchAgents"} {
		for _, n := range []string{"unknown.plist", "random.txt", "x.plist.bak", ".hidden.plist", "com.apple.thing.plist"} {
			f.sysFile("/Library/"+d+"/"+n, daemonPlist("unknown"))
		}
		mkdir(t, sysPath(t, "/Library/"+d+"/Vendor"))
	}
	for _, d := range []string{"PrivilegedHelperTools", "Application Support"} {
		for _, n := range []string{"unknown", "Vendor", "com.two", "readme.txt", ".hidden", "com.apple.thing", "Apple"} {
			f.sysDir("/Library/" + d + "/" + n)
		}
	}
	mkfile(t, filepath.Join(f.root, "notes.txt"), 10)
	mkdir(t, filepath.Join(f.root, "Folder"))
	sc, _ := f.rootScanner(true)
	s := f.rootScan(sc)
	if got := rootItems(s); len(got) != 0 {
		t.Errorf("items %v", got)
	}
}

// The scan of the applications module is for a person it is told about. With
// none it refuses, and it never takes the process's home or user id.
func TestRootScanNeedsThePerson(t *testing.T) {
	f := newAppsFix(t)
	f.app("", "Foo", "com.acme.foo")
	sc, _ := f.rootScanner(false)
	sc.Person = nil
	if _, err := sc.Scan(context.Background(), []string{"applications"}, nil); !errors.Is(err, ErrNoSubject) {
		t.Errorf("err %v", err)
	}
	// The generic modules do not need one.
	if mods := sc.RootModules(); len(mods) != 0 {
		for _, m := range mods {
			if m == "applications" {
				t.Errorf("RootModules lists applications: %v", mods)
			}
		}
	}
}

// The index of an app of the person's own ~/Applications comes from the person
// named, not from the process.
func TestRootScanReadsThePersonsHomeApplications(t *testing.T) {
	f := newAppsFix(t)
	f.app(filepath.Join(f.home, "Applications"), "Homey", "com.home.app")
	var asked apps.Subject
	sc, _ := f.rootScanner(false)
	sc.Index = func(ctx context.Context, s apps.Subject) (*apps.Index, error) {
		asked = s
		return apps.BuildAsRoot(ctx, s)
	}
	f.rootScan(sc)
	if asked.Home != f.home || asked.UID != uint32(os.Getuid())+1 {
		t.Errorf("asked for %+v", asked)
	}
}

// An item of another person is counted and not listed; an owner the entry does
// not expect blocks the item.
func TestRootScanOwnerRules(t *testing.T) {
	f := newAppsFix(t)
	f.app("", "Foo", "com.acme.foo")
	sc, _ := f.rootScanner(false)
	sc.OwnerOK = func([]string, uint32) bool { return false }
	it := rootItems(f.rootScan(sc))["/Applications/Foo.app"]
	if it.Blocked != BlockedOwnerUnexpected {
		t.Errorf("blocked %q", it.Blocked)
	}
	sc, _ = f.rootScanner(false)
	sc.OtherPerson = func(uint32) bool { return true }
	s := f.rootScan(sc)
	if got := rootItems(s); len(got) != 0 {
		t.Errorf("items of another person: %v", got)
	}
	if len(noteReasons(s, ReasonOtherUser)) == 0 {
		t.Error("no note about the other person")
	}
}

// A bundle that holds the running program is never offered, whatever its id
// and name are.
func TestRootScanRefusesABundleThatHoldsTheEngine(t *testing.T) {
	f := newAppsFix(t)
	holder := f.app("", "Renamed", "com.acme.notpreen")
	mkfile(t, filepath.Join(holder, "Contents/MacOS/engine"), 100)
	f.app("", "Other", "com.acme.other")
	exe, err := filepath.EvalSymlinks(filepath.Join(holder, "Contents/MacOS/engine"))
	if err != nil {
		t.Fatal(err)
	}
	sc, _ := f.rootScanner(false)
	sc.EngineExe = func() (string, error) { return exe, nil }
	s := f.rootScan(sc)
	got := rootItems(s)
	if _, ok := got["/Applications/Renamed.app"]; ok {
		t.Error("the bundle that holds the engine is an item")
	}
	if _, ok := got["/Applications/Other.app"]; !ok {
		t.Error("another bundle is not an item")
	}
	if !strings.Contains(strings.Join(noteReasons(s, ReasonBundleRefused), "\n"), "holds the running program (1)") {
		t.Errorf("notes %v", noteReasons(s, ReasonBundleRefused))
	}
}

// A file of an app whose bundle is not offered is listed blocked, with the
// words of its bundle, and never selectable.
func TestRootScanBlocksTheFilesOfAnAppThatCannotBeUninstalled(t *testing.T) {
	f := newAppsFix(t)
	ext := f.app("", "Extender", "com.acme.extender")
	mkdir(t, filepath.Join(ext, "Contents/Library/SystemExtensions/x.systemextension"))
	mkfile(t, filepath.Join(ext, "Contents/Library/SystemExtensions/x.systemextension/f"), 10)
	f.app("", "Fine", "com.acme.fine")
	flagged := f.app("", "Flagged", "com.acme.flagged")
	flaggedR, _ := filepath.EvalSymlinks(flagged)
	t.Cleanup(apps.SetFileFlagsForTest(func(p string) (uint32, error) {
		if p == flaggedR {
			return apps.RestrictedFlagForTest, nil
		}
		return 0, nil
	}))
	f.sysDir("/Library/Application Support/com.acme.extender")
	f.sysDir("/Library/Application Support/com.acme.fine")
	f.sysDir("/Library/Application Support/com.acme.flagged")
	sc, _ := f.rootScanner(false)
	got := rootItems(f.rootScan(sc))
	for p, want := range map[string]string{
		"/Library/Application Support/com.acme.extender": BlockedSystemExtension,
		"/Library/Application Support/com.acme.flagged":  BlockedMacOS,
		"/Library/Application Support/com.acme.fine":     "",
	} {
		it, ok := got[p]
		if !ok {
			t.Errorf("no item at %s", p)
			continue
		}
		if it.Blocked != want || it.Preselected || it.AppDefault {
			t.Errorf("%s: blocked %q, want %q", p, it.Blocked, want)
		}
		if want != "" && !strings.HasPrefix(it.BlockedBy, "its app cannot be uninstalled: ") {
			t.Errorf("%s: words %q", p, it.BlockedBy)
		}
	}
}

// Without an OtherPerson rule the scan uses its own: a user id of 500 or more
// that is not the person's.
func TestRootScanDefaultRuleForAnotherPerson(t *testing.T) {
	if os.Getuid() < 500 {
		t.Skip("the test needs an ordinary account")
	}
	f := newAppsFix(t)
	f.app("", "Foo", "com.acme.foo")
	sc, _ := f.rootScanner(false) // the person is another user id than the owner
	sc.OtherPerson = nil
	s := f.rootScan(sc)
	if got := rootItems(s); len(got) != 0 {
		t.Errorf("items of another person: %v", got)
	}
	if len(noteReasons(s, ReasonOtherUser)) == 0 {
		t.Error("no note")
	}
	// The person's own bundle is not another person's.
	sc, _ = f.rootScanner(true)
	sc.OtherPerson = nil
	sc.SystemRows = func(context.Context, startup.Person) (startup.SystemList, error) {
		return startup.SystemList{Rows: []startup.Row{{Label: "com.acme.foo.job", Domain: "system", Match: startup.MatchID, App: "com.acme.foo"}}}, nil
	}
	if it := rootItems(f.rootScan(sc))["/Applications/Foo.app"]; it.Part != catalogue.PartBundle {
		t.Errorf("the person's own bundle: %+v", it)
	}
}

// Every job of the system domain tied to the app counts toward needing root,
// locked or not. When one cannot be stopped, the bundle is listed blocked.
func TestRootScanALockedSystemJobStillMakesTheAppNeedRoot(t *testing.T) {
	f := newAppsFix(t)
	f.app("", "Foo", "com.acme.foo")
	f.app("", "Plain", "com.acme.plain")
	sc, _ := f.rootScanner(true) // the person owns both
	sc.SystemRows = func(context.Context, startup.Person) (startup.SystemList, error) {
		return startup.SystemList{Rows: []startup.Row{
			{Label: "com.acme.foo.svc", Domain: "system", Match: startup.MatchProgram, App: "com.acme.foo", WhyNot: "state-unknown"},
		}}, nil
	}
	got := rootItems(f.rootScan(sc))
	it, ok := got["/Applications/Foo.app"]
	if !ok {
		t.Fatal("the app with a locked system job is not an item")
	}
	if it.Blocked != BlockedStartupLocked || it.BlockedBy != "a startup item of it cannot be stopped: state-unknown" || len(it.Stops) != 0 {
		t.Errorf("blocked %q by %q stops %v", it.Blocked, it.BlockedBy, it.Stops)
	}
	if _, ok := got["/Applications/Plain.app"]; ok {
		t.Error("an app with no root part is an item")
	}
}

// A folder with an access list counts as not writable for the person, so root
// offers the app and it cannot fall between the two engines.
func TestRootScanAFolderWithAnAccessListIsNotTheirs(t *testing.T) {
	f := newAppsFix(t)
	f.app("", "Plain", "com.acme.plain")
	sc, _ := f.rootScanner(true)
	if _, ok := rootItems(f.rootScan(sc))["/Applications/Plain.app"]; ok {
		t.Fatal("without a list the person's own engine removes it")
	}
	t.Cleanup(apps.SetFolderACLForTest(func(string) (bool, error) { return true, nil }))
	if _, ok := rootItems(f.rootScan(sc))["/Applications/Plain.app"]; !ok {
		t.Error("with a list on the folder, root does not offer the app")
	}
}

// A bundle whose chain of folders cannot be read is listed as unreadable, in
// its own words, and not as one macOS keeps.
func TestRootScanAnUnreadableChainIsNotMacOS(t *testing.T) {
	f := newAppsFix(t)
	p := f.app("", "Odd", "com.acme.odd")
	pr, _ := filepath.EvalSymlinks(p)
	t.Cleanup(apps.SetFileFlagsForTest(func(path string) (uint32, error) {
		if path == pr {
			return 0, errors.New("denied")
		}
		return 0, nil
	}))
	sc, _ := f.rootScanner(false)
	it := rootItems(f.rootScan(sc))["/Applications/Odd.app"]
	if it.Blocked != BlockedUnreadable || strings.Contains(it.BlockedBy, "macOS keeps") || it.BlockedBy == "" {
		t.Errorf("blocked %q by %q", it.Blocked, it.BlockedBy)
	}
}

// The forms of an id the app carries in its own files: the key of a privileged
// helper tool it names (SMPrivilegedExecutables) and the label of a job inside
// its bundle. Each ties a file under /Library to the one app.
func TestRootScanPartsByTheHelperKeyAndTheJobLabel(t *testing.T) {
	f := newAppsFix(t)
	foo := filepath.Join(f.root, "Foo.app")
	putText(t, filepath.Join(foo, "Contents", "Info.plist"), `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict><key>CFBundleIdentifier</key><string>com.foo.bar</string>
<key>SMPrivilegedExecutables</key><dict><key>com.foo.bar.privtool</key><string>anchor apple</string></dict></dict></plist>
`)
	putText(t, filepath.Join(foo, "Contents/Library/LaunchDaemons/com.foo.bar.joblabel.plist"), daemonPlist("com.foo.bar.joblabel"))
	f.sysFile("/Library/PrivilegedHelperTools/com.foo.bar.privtool", strings.Repeat("x", 4096))
	f.sysFile("/Library/LaunchDaemons/com.foo.bar.joblabel.plist", daemonPlist("com.foo.bar.joblabel"))
	f.sysFile("/Library/LaunchDaemons/com.foo.bar.notcarried.plist", daemonPlist("com.foo.bar.notcarried"))
	sc, _ := f.rootScanner(true)
	got := rootItems(f.rootScan(sc))
	for p, rule := range map[string]string{
		"/Library/PrivilegedHelperTools/com.foo.bar.privtool": "apps.system-part.helper",
		"/Library/LaunchDaemons/com.foo.bar.joblabel.plist":   "apps.system-part.daemon",
	} {
		it, ok := got[p]
		if !ok {
			t.Errorf("no item at %s", p)
			continue
		}
		if it.RuleID != rule || it.App != "com.foo.bar" || it.Match != apps.MatchID || it.AppPath != "/Applications/Foo.app" {
			t.Errorf("%s: rule %q app %q match %q app path %q", p, it.RuleID, it.App, it.Match, it.AppPath)
		}
	}
	if it, ok := got["/Applications/Foo.app"]; !ok || it.Part != catalogue.PartBundle {
		t.Errorf("the app that carries them is not an item: %+v", it)
	}
}
