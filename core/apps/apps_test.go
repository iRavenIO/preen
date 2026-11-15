//go:build preentest

package apps

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"gitlab.com/koushamad/preen/core/paths"
)

// ---- the ordinary cases ----

func TestOrdinaryApp(t *testing.T) {
	f := newFake(t)
	p := f.app(f.apps, "Notes Pro.app", "com.example.NotesPro")
	write(t, filepath.Join(p, "Contents", "Info.plist"), plist("com.example.NotesPro", "NotesPro", "Notes Pro"))
	ix := f.build()
	if !ix.Complete() {
		t.Fatalf("incomplete: %v", ix.Incomplete())
	}
	a := find(t, ix, p)
	if a.Name != "Notes Pro" || a.BundleID != "com.example.NotesPro" || a.BundleName != "NotesPro" || a.DisplayName != "Notes Pro" {
		t.Errorf("names: %+v", a)
	}
	if a.Root != f.apps || a.RootName != RootApplications || a.Rel != "Notes Pro.app" || a.Depth != 1 || !a.Offerable {
		t.Errorf("place: %q %q %q %d %v", a.Root, a.RootName, a.Rel, a.Depth, a.Offerable)
	}
	if a.Wrapper || a.AppStore || a.SystemExtension || a.HasDaemon || a.System || a.FromLink || a.IDError != "" {
		t.Errorf("flags: %+v", a)
	}
	if a.OwnerUID != uint32(os.Getuid()) || !a.OwnedByUser || !a.ParentWritable {
		t.Errorf("owner: %d %v %v", a.OwnerUID, a.OwnedByUser, a.ParentWritable)
	}
	if a.Identity.Type != unix.S_IFDIR || a.Identity.Ino == 0 || a.Dev != a.Identity.Dev || a.RootDev != a.Dev {
		t.Errorf("identity: %+v dev %d rootdev %d", a.Identity, a.Dev, a.RootDev)
	}
	var st unix.Stat_t
	if err := unix.Lstat(p, &st); err != nil || st.Ino != a.Identity.Ino {
		t.Errorf("identity does not match the folder: %v", err)
	}
	if !a.LastOpened.IsZero() {
		t.Errorf("last opened without a lookup: %v", a.LastOpened)
	}
	if ix.NoID() != 0 {
		t.Errorf("NoID = %d", ix.NoID())
	}
}

func TestUpperCaseSuffix(t *testing.T) {
	f := newFake(t)
	p := f.app(f.apps, "Loud.APP", "com.example.loud")
	ix := f.build()
	if a := find(t, ix, p); a.BundleID != "com.example.loud" || a.Name != "Loud" {
		t.Errorf("%+v", a)
	}
}

func TestAppStoreSystemExtensionAndDaemon(t *testing.T) {
	f := newFake(t)
	store := f.app(f.apps, "Store.app", "com.example.Store")
	mkdir(t, filepath.Join(store, "Contents", "_MASReceipt"))
	ext := f.app(f.apps, "Ext.app", "com.example.Ext")
	write(t, filepath.Join(ext, "Contents", "Library", "SystemExtensions", "x.systemextension", "Contents", "Info.plist"), plist("com.example.Ext.sext", "", ""))
	emptyExt := f.app(f.apps, "NoExt.app", "com.example.NoExt")
	mkdir(t, filepath.Join(emptyExt, "Contents", "Library", "SystemExtensions"))
	daemon := f.app(f.apps, "Daemon.app", "com.example.Daemon")
	write(t, filepath.Join(daemon, "Contents", "Library", "LaunchDaemons", "com.example.Daemon.plist"), jobPlist("com.example.Daemon"))
	helper := f.app(f.apps, "Helper.app", "com.example.Helper")
	write(t, filepath.Join(helper, "Contents", "Library", "LaunchServices", "com.example.Helper.helper"), "x")
	emptyDaemon := f.app(f.apps, "EmptyD.app", "com.example.EmptyD")
	mkdir(t, filepath.Join(emptyDaemon, "Contents", "Library", "LaunchDaemons"))
	mkdir(t, filepath.Join(emptyDaemon, "Contents", "Library", "LaunchServices"))
	ix := f.build()
	if a := find(t, ix, store); !a.AppStore || a.SystemExtension || a.HasDaemon {
		t.Errorf("store app: %+v", a)
	}
	if a := find(t, ix, ext); !a.SystemExtension || a.AppStore || a.HasDaemon {
		t.Errorf("ext app: %+v", a)
	}
	if a := find(t, ix, emptyExt); a.SystemExtension {
		t.Errorf("empty extension folder counts: %+v", a)
	}
	for _, p := range []string{daemon, helper} {
		if a := find(t, ix, p); !a.HasDaemon || a.SystemExtension {
			t.Errorf("%s: %+v", p, a)
		}
	}
	if a := find(t, ix, emptyDaemon); a.HasDaemon {
		t.Errorf("empty daemon folders count: %+v", a)
	}
	if !ix.Complete() {
		t.Errorf("incomplete: %v", ix.Incomplete())
	}
}

func TestWrapperApp(t *testing.T) {
	f := newFake(t)
	p := filepath.Join(f.apps, "Phone Game.app")
	write(t, filepath.Join(p, "Wrapper", "Phone Game.app", "Info.plist"), plist("com.example.phone", "Phone", "Phone Game"))
	// A second inner bundle that does not carry the outer name must not win,
	// but its id is a nested id.
	write(t, filepath.Join(p, "Wrapper", "Other.app", "Info.plist"), plist("com.example.other", "", ""))
	ix := f.build()
	a := find(t, ix, p)
	if !a.Wrapper || !a.AppStore || a.BundleID != "com.example.phone" || a.DisplayName != "Phone Game" {
		t.Errorf("wrapper app: %+v", a)
	}
	if !ix.Complete() {
		t.Errorf("incomplete: %v", ix.Incomplete())
	}
	if got := ix.ByID("com.example.other"); len(got) != 0 {
		t.Errorf("other inner bundle listed as an app: %v", got)
	}
	if len(a.NestedIDs) != 1 || a.NestedIDs[0] != "com.example.other" {
		t.Errorf("nested ids %v (the app's own id must not be one)", a.NestedIDs)
	}
}

func TestWrapperWithUnusablePlistMakesIndexIncomplete(t *testing.T) {
	f := newFake(t)
	p := filepath.Join(f.apps, "Broken Phone.app")
	write(t, filepath.Join(p, "Wrapper", "Broken Phone.app", "Info.plist"), "garbage")
	ix := f.build()
	if ix.Complete() || !strings.Contains(reasons(ix), "Broken Phone.app") {
		t.Errorf("reasons: %v", ix.Incomplete())
	}
	if a := find(t, ix, p); a.IDError == "" {
		t.Error("no IDError")
	}
}

func TestOrderIsStableAndAppsIsADeepCopy(t *testing.T) {
	f := newFake(t)
	a := f.app(f.apps, "zed.app", "com.example.zed")
	f.nested(a, "Contents/PlugIns/X.appex", "com.example.zed.x")
	f.app(f.apps, "Alpha.app", "com.example.alpha")
	f.app(f.apps, "beta.app", "com.example.beta")
	f.app(f.user, "Gamma.app", "com.example.gamma")
	one := f.build().Apps()
	two := f.build().Apps()
	if len(one) != 4 {
		t.Fatalf("apps: %d", len(one))
	}
	for i := range one {
		if one[i].Path != two[i].Path {
			t.Errorf("order differs between builds")
		}
		if i > 0 && strings.ToLower(one[i-1].Path) > strings.ToLower(one[i].Path) {
			t.Errorf("not in order: %s before %s", one[i-1].Path, one[i].Path)
		}
	}
	ix := f.build()
	got := ix.Apps()
	for i := range got {
		if len(got[i].NestedIDs) > 0 {
			got[i].NestedIDs[0] = "changed"
			got[i].Notes = append(got[i].Notes, "changed")
		}
	}
	for _, a := range ix.Apps() {
		if len(a.NestedIDs) > 0 && a.NestedIDs[0] == "changed" {
			t.Error("Apps shares NestedIDs with the index")
		}
	}
	if !ix.Installed("com.example.zed.x") {
		t.Error("the index lost an id")
	}
}

func TestBuildStopsOnCancel(t *testing.T) {
	f := newFake(t)
	f.app(f.apps, "A.app", "com.example.a")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Build(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v", err)
	}
}

func TestRootsAreAskedFor(t *testing.T) {
	f := newFake(t)
	rs, err := Roots()
	if err != nil {
		t.Fatal(err)
	}
	if len(rs) != 5 {
		t.Fatalf("%d roots", len(rs))
	}
	seen := map[string]bool{}
	for _, r := range rs {
		if seen[r.Path] {
			t.Errorf("two roots at %s", r.Path)
		}
		seen[r.Path] = true
	}
	if p, err := AppRoot(); err != nil || p != f.apps {
		t.Errorf("AppRoot = %q, %v", p, err)
	}
	if f.apps == f.user {
		t.Error("/Applications and ~/Applications are one folder")
	}
}

// With no fake root a test build must not find the real /Applications.
func TestNoRootFailsClosed(t *testing.T) {
	if paths.TestRootSet() {
		t.Skip("a test root is set by another test")
	}
	if rs, err := Roots(); err == nil {
		t.Errorf("Roots = %v, want an error", rs)
	}
	if p, err := AppRoot(); err == nil {
		t.Errorf("AppRoot = %q, want an error", p)
	}
	if ix, err := Build(context.Background()); err == nil || ix != nil {
		t.Errorf("Build = %v, %v, want an error", ix, err)
	}
}

// A fake home with no fake system root must not fall back to the real /.
func TestNoSystemRootFailsClosed(t *testing.T) {
	if paths.SystemRootSet() {
		t.Skip("a system root is set by another test")
	}
	defer paths.SetRootForTest(t.TempDir())()
	if rs, err := Roots(); err == nil {
		t.Errorf("Roots = %v, want an error", rs)
	}
	if ix, err := Build(context.Background()); err == nil || ix != nil {
		t.Errorf("Build = %v, %v, want an error", ix, err)
	}
}

func TestUtilitiesAreReadOnce(t *testing.T) {
	f := newFake(t)
	u := f.app(f.util, "Terminal Tool.app", "com.example.terminaltool")
	ix := f.build()
	if len(ix.Apps()) != 1 {
		t.Fatalf("apps: %v", appPaths(ix))
	}
	a := find(t, ix, u)
	if a.RootName != RootUtilities || a.Rel != "Terminal Tool.app" || a.System || !a.Offerable {
		t.Errorf("utilities app: %+v", a)
	}
}

func TestSystemAppsAreMarkedAndNeverOffered(t *testing.T) {
	f := newFake(t)
	s1 := f.app(f.sys, "Safari.app", "com.apple.Safari")
	s2 := f.app(f.sysU, "Terminal.app", "com.apple.Terminal")
	u := f.app(f.apps, "Mine.app", "com.example.mine")
	ix := f.build()
	for _, p := range []string{s1, s2} {
		if a := find(t, ix, p); !a.System || a.Offerable {
			t.Errorf("%s: system %v offerable %v", p, a.System, a.Offerable)
		}
	}
	if a := find(t, ix, u); a.System || !a.Offerable {
		t.Error("user app flags wrong")
	}
	if !ix.Installed("com.apple.Safari") {
		t.Error("a system app's id is not installed")
	}
}

func TestMissingRoots(t *testing.T) {
	f := newFake(t)
	for _, p := range []string{f.user, f.util, f.sysU} {
		if err := os.Remove(p); err != nil {
			t.Fatal(err)
		}
	}
	ix := f.build()
	if !ix.Complete() {
		t.Errorf("a missing ~/Applications or Utilities made it incomplete: %v", ix.Incomplete())
	}
	missing := 0
	for _, s := range ix.Roots() {
		if s.State == StateMissing {
			missing++
		}
	}
	if missing != 3 {
		t.Errorf("%d missing roots recorded, want 3", missing)
	}
	if err := os.Remove(f.apps); err != nil {
		t.Fatal(err)
	}
	if ix = f.build(); ix.Complete() {
		t.Error("complete without /Applications")
	}
	if err := os.Remove(f.sys); err != nil {
		t.Fatal(err)
	}
	if ix = f.build(); !strings.Contains(reasons(ix), RootSystemApps) {
		t.Errorf("no reason for the missing system root: %v", ix.Incomplete())
	}
}

func TestLinkAsRootIsNotFollowed(t *testing.T) {
	for _, which := range []string{"apps", "util", "user", "sys"} {
		t.Run(which, func(t *testing.T) {
			f := newFake(t)
			target := filepath.Join(f.home, "Elsewhere")
			f.app(target, "Elsewhere.app", "com.example.elsewhere")
			root := map[string]string{"apps": f.apps, "util": f.util, "user": f.user, "sys": f.sys}[which]
			if err := os.RemoveAll(root); err != nil {
				t.Fatal(err)
			}
			symlink(t, target, root)
			ix := f.build()
			if ix.Complete() {
				t.Error("complete with a link as a root")
			}
			if ix.Installed("com.example.elsewhere") || len(ix.Apps()) != 0 {
				t.Errorf("the link was followed: %v", appPaths(ix))
			}
			var seen bool
			for _, s := range ix.Roots() {
				if s.Path == root {
					seen = true
					if s.State != StateLink {
						t.Errorf("state %q", s.State)
					}
				}
			}
			if !seen {
				t.Error("the root is not recorded")
			}
		})
	}
}

func TestLinkAsParentOfRootIsNotFollowed(t *testing.T) {
	f := newFake(t)
	// /Applications becomes a link; /Applications/Utilities then lies below a
	// link and must not be opened through it.
	target := filepath.Join(f.home, "Elsewhere")
	f.app(target, "Utilities/X.app", "com.example.x")
	if err := os.RemoveAll(f.apps); err != nil {
		t.Fatal(err)
	}
	symlink(t, target, f.apps)
	ix := f.build()
	if ix.Complete() || ix.Installed("com.example.x") {
		t.Errorf("complete %v", ix.Complete())
	}
	for _, s := range ix.Roots() {
		if s.Name == RootUtilities && s.State != StateLink {
			t.Errorf("Utilities: state %q", s.State)
		}
	}
}

func TestUnreadableRootMakesIndexIncomplete(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root reads everything")
	}
	f := newFake(t)
	f.app(f.user, "Mine.app", "com.example.mine")
	if err := os.Chmod(f.user, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(f.user, 0o755) })
	ix := f.build()
	if ix.Complete() || !strings.Contains(reasons(ix), RootHomeApplications) {
		t.Errorf("reasons: %v", ix.Incomplete())
	}
	for _, s := range ix.Roots() {
		if s.Name == RootHomeApplications && s.State != StateUnreadable {
			t.Errorf("state %q", s.State)
		}
	}
}

func TestUnreadableBundleMakesIndexIncomplete(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root reads everything")
	}
	f := newFake(t)
	p := f.app(f.apps, "Locked.app", "com.example.locked")
	if err := os.Chmod(p, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(p, 0o755) })
	ix := f.build()
	a := find(t, ix, p)
	if a.BundleID != "" || ix.Complete() || a.IDError == "" {
		t.Errorf("locked: %+v complete %v", a, ix.Complete())
	}
}

// ---- review finding 1 and ruling 1: the Launch Services probe ----

func TestProbeMustBeFound(t *testing.T) {
	f := newFake(t)
	f.app(f.apps, "A.app", "com.example.a")
	// Launch Services that answers "not found" to everything, Finder too.
	defer SetLaunchServicesForTest(func(string) (bool, error) { return false, nil })()
	ix := f.build()
	if ix.Complete() || !strings.Contains(reasons(ix), "Finder") {
		t.Errorf("a probe answering not found left the index complete: %v", ix.Incomplete())
	}
	// And an error is as bad.
	defer SetLaunchServicesForTest(func(string) (bool, error) { return false, errors.New("boom") })()
	if ix = f.build(); ix.Complete() {
		t.Error("a probe that fails left the index complete")
	}
}

func TestDefaultStubKnowsOnlyTheProbe(t *testing.T) {
	f := newFake(t)
	ix := f.build()
	if !ix.Complete() {
		t.Fatalf("incomplete: %v", ix.Incomplete())
	}
	if !ix.Installed(probeID) || ix.Installed("com.example.anything") {
		t.Error("the default stub is not 'Finder only'")
	}
}

// ---- review finding 2 and ruling 2: ids that cannot be read ----

func TestUnusableInfoPlistMakesIndexIncomplete(t *testing.T) {
	f := newFake(t)
	mk := map[string]func(p string){
		"Garbage.app": func(p string) { write(t, filepath.Join(p, "Contents", "Info.plist"), "garbage") },
		"IntID.app": func(p string) {
			write(t, filepath.Join(p, "Contents", "Info.plist"), oneKey("CFBundleIdentifier", "<integer>1</integer>"))
		},
		"ContentsLink.app": func(p string) {
			write(t, filepath.Join(f.home, "real", "Info.plist"), plist("com.example.viacontents", "", ""))
			symlink(t, filepath.Join(f.home, "real"), filepath.Join(p, "Contents"))
		},
		"PlistLink.app": func(p string) {
			write(t, filepath.Join(f.home, "real.plist"), plist("com.example.viaplist", "", ""))
			symlink(t, filepath.Join(f.home, "real.plist"), filepath.Join(p, "Contents", "Info.plist"))
		},
	}
	if os.Getuid() != 0 {
		mk["Mode000.app"] = func(p string) {
			q := filepath.Join(p, "Contents", "Info.plist")
			write(t, q, plist("com.example.mode000", "", ""))
			os.Chmod(q, 0)
			t.Cleanup(func() { os.Chmod(q, 0o644) })
		}
	}
	for name, m := range mk {
		m(filepath.Join(f.apps, name))
	}
	ix := f.build()
	for name := range mk {
		a := find(t, ix, filepath.Join(f.apps, name))
		if a.BundleID != "" || a.IDError == "" {
			t.Errorf("%s: %+v", name, a)
		}
		if !strings.Contains(reasons(ix), name) {
			t.Errorf("no reason names %s: %v", name, ix.Incomplete())
		}
	}
	if ix.Installed("com.example.viacontents") || ix.Installed("com.example.viaplist") {
		t.Error("an id was read through a link")
	}
	if ix.NoID() != 0 {
		t.Errorf("NoID counts apps whose plist is unusable: %d", ix.NoID())
	}
}

func TestBundleWithoutPlistHasNoIDAndStaysComplete(t *testing.T) {
	f := newFake(t)
	bare := filepath.Join(f.apps, "Bare.app")
	mkdir(t, filepath.Join(bare, "Contents", "MacOS"))
	empty := filepath.Join(f.apps, "Empty.app")
	mkdir(t, empty)
	noKey := filepath.Join(f.apps, "NoKey.app")
	write(t, filepath.Join(noKey, "Contents", "Info.plist"), oneKey("Other", "<string>x</string>"))
	ix := f.build()
	if !ix.Complete() {
		t.Errorf("incomplete: %v", ix.Incomplete())
	}
	for _, p := range []string{bare, empty, noKey} {
		a := find(t, ix, p)
		if a.BundleID != "" || a.Name == "" || a.IDError != "" {
			t.Errorf("%s: %+v", p, a)
		}
	}
	if ix.NoID() != 3 {
		t.Errorf("NoID = %d, want 3", ix.NoID())
	}
	if ix.Installed("") || len(ix.ByID("")) != 0 {
		t.Error("the empty id is installed")
	}
}

// ---- review findings 3 and 6, ruling 4: the nested walk ----

func TestNestedIDsFromAnywhereInTheBundle(t *testing.T) {
	f := newFake(t)
	p := f.app(f.apps, "Big.app", "com.example.big")
	for rel, id := range map[string]string{
		"Contents/Library/LoginItems/Login.app":               "com.example.big.login",
		"Contents/Helpers/Help.app":                           "com.example.big.helper",
		"Contents/XPCServices/Svc.xpc":                        "org.vendor.xpc",
		"Contents/PlugIns/Share.appex":                        "org.vendor.share",
		"Contents/Frameworks/Sparkle.app":                     "org.sparkle.updater",
		"Contents/MacOS/Tool.app":                             "org.vendor.inmacos",
		"Contents/Resources/Agent.app":                        "org.vendor.inresources",
		"Contents/SharedSupport/Thing.bundle":                 "org.vendor.bundle",
		"Contents/Library/Spotlight/Imp.mdimporter":           "org.vendor.mdimporter",
		"Contents/Library/QuickLook/Ql.qlgenerator":           "org.vendor.ql",
		"Contents/Library/Other/Plug.plugin":                  "org.vendor.plugin",
		"Contents/Library/SystemExtensions/E.systemextension": "org.vendor.sext",
		"Contents/Applications/Inner.app":                     "org.vendor.innerapp",
		"Contents/Resources/Deep/Er/Deeper.app":               "org.vendor.deep",
		"Contents/Helpers/Help.app/Contents/Helpers/Sub.app":  "org.vendor.nestedinnested",
		"Contents/PlugIns/UPPER.APPEX":                        "org.vendor.upper",
		"Contents/Library/LaunchServices/org.vendor.priv.xpc": "org.vendor.priv",
	} {
		f.nested(p, rel, id)
	}
	// A framework in both layouts, the Current link not followed.
	write(t, filepath.Join(p, "Contents/Frameworks/A.framework/Versions/A/Resources/Info.plist"), plist("org.vendor.fw.versioned", "", ""))
	symlink(t, "A", filepath.Join(p, "Contents/Frameworks/A.framework/Versions/Current"))
	write(t, filepath.Join(p, "Contents/Frameworks/B.framework/Resources/Info.plist"), plist("org.vendor.fw.flat", "", ""))
	// Flat plist.
	write(t, filepath.Join(p, "Contents/PlugIns/Flat.appex/Info.plist"), plist("org.vendor.flat", "", ""))
	// A repeat in another case, a repeat of the app's own id, a folder without
	// a plist, and a folder with a wrong name that is not read.
	f.nested(p, "Contents/PlugIns/Dup.appex", "ORG.VENDOR.SHARE")
	f.nested(p, "Contents/PlugIns/Own.appex", "COM.EXAMPLE.BIG")
	mkdir(t, filepath.Join(p, "Contents/Helpers/NoPlist.app"))
	f.nested(p, "Contents/Resources/Thing.notabundle", "org.vendor.notread")
	write(t, filepath.Join(p, "Contents", "Helpers", "tool"), "#!/bin/sh\n")
	// A link is not followed, and is no problem.
	other := filepath.Join(f.home, "Other")
	f.nested(other, "Out.app", "org.vendor.viaLink")
	symlink(t, other, filepath.Join(p, "Contents", "Resources", "LinkToOut"))

	ix := f.build()
	if !ix.Complete() {
		t.Fatalf("incomplete: %v", ix.Incomplete())
	}
	a := find(t, ix, p)
	have := map[string]bool{}
	for _, g := range a.NestedIDs {
		if have[strings.ToLower(g)] {
			t.Errorf("repeated: %s", g)
		}
		have[strings.ToLower(g)] = true
	}
	for _, w := range []string{"com.example.big.login", "com.example.big.helper", "org.vendor.xpc", "org.vendor.share",
		"org.sparkle.updater", "org.vendor.inmacos", "org.vendor.inresources", "org.vendor.bundle", "org.vendor.mdimporter",
		"org.vendor.ql", "org.vendor.plugin", "org.vendor.sext", "org.vendor.innerapp", "org.vendor.deep",
		"org.vendor.nestedinnested", "org.vendor.upper", "org.vendor.priv", "org.vendor.fw.versioned",
		"org.vendor.fw.flat", "org.vendor.flat"} {
		if !have[w] {
			t.Errorf("missing nested id %s", w)
		}
		if !ix.Installed(w) {
			t.Errorf("%s is not installed", w)
		}
	}
	for _, no := range []string{"org.vendor.notread", "org.vendor.vialink", "com.example.big"} {
		if have[no] {
			t.Errorf("%s must not be a nested id", no)
		}
	}
	if len(ix.ByID("org.vendor.xpc")) != 0 {
		t.Error("a nested id is an app")
	}
	if o, ok := ix.HasPrefixOwner("org.vendor.xpc.cache"); !ok || o != "org.vendor.xpc" {
		t.Errorf("prefix owner of a nested id: %q %v", o, ok)
	}
}

func TestEntryBoundMakesIndexIncomplete(t *testing.T) {
	f := newFake(t)
	p := f.app(f.apps, "Huge.app", "com.example.huge")
	for i := 0; i < 40; i++ {
		mkdir(t, filepath.Join(p, "Contents", "Resources", fmt.Sprintf("d%02d", i)))
	}
	defer func(n int) { maxBundleEntries = n }(maxBundleEntries)
	maxBundleEntries = 30
	ix := f.build()
	if ix.Complete() || !strings.Contains(reasons(ix), "Huge.app") || !strings.Contains(reasons(ix), "more than 30 folders") {
		t.Errorf("reasons: %v", ix.Incomplete())
	}
	if len(find(t, ix, p).Notes) == 0 {
		t.Error("no note on the app")
	}
	maxBundleEntries = 2000000
	ix = f.build()
	if !ix.Complete() {
		t.Errorf("incomplete under the real bound: %v", ix.Incomplete())
	}
	if a := find(t, ix, p); a.Walked != 42 || a.Deepest != 3 {
		t.Errorf("walked %d deepest %d", a.Walked, a.Deepest)
	}
}

// Files cost nothing: only folders count towards the bound.
func TestFilesAreNotCounted(t *testing.T) {
	f := newFake(t)
	p := f.app(f.apps, "Files.app", "com.example.files")
	for i := 0; i < 100; i++ {
		write(t, filepath.Join(p, "Contents", "Resources", fmt.Sprintf("f%03d", i)), "x")
	}
	symlink(t, "Contents", filepath.Join(p, "Alias"))
	defer func(n int) { maxBundleEntries = n }(maxBundleEntries)
	maxBundleEntries = 5
	if ix := f.build(); !ix.Complete() {
		t.Errorf("files or links were counted: %v", ix.Incomplete())
	}
}

func TestDepthBoundOfABundle(t *testing.T) {
	f := newFake(t)
	p := f.app(f.apps, "Deep.app", "com.example.deep")
	// The real bound is 64 levels below the bundle: 64 is fine, 65 is not.
	rel := ""
	for i := 0; i < 64; i++ {
		rel = filepath.Join(rel, fmt.Sprintf("d%d", i))
	}
	mkdir(t, filepath.Join(p, rel))
	ix := f.build()
	if !ix.Complete() {
		t.Fatalf("64 levels: %v", ix.Incomplete())
	}
	if a := find(t, ix, p); a.Deepest != 64 {
		t.Errorf("deepest %d", a.Deepest)
	}
	mkdir(t, filepath.Join(p, rel, "d64"))
	ix = f.build()
	if ix.Complete() || !strings.Contains(reasons(ix), "deeper than 64") {
		t.Errorf("65 levels: %v", ix.Incomplete())
	}
	// And the variable can be lowered.
	defer func(n int) { maxBundleDepth = n }(maxBundleDepth)
	maxBundleDepth = 3
	if ix = f.build(); ix.Complete() || !strings.Contains(reasons(ix), "deeper than 3") {
		t.Errorf("bound 3: %v", ix.Incomplete())
	}
	if maxBundleDepth = 64; maxBundleDepth != 64 || maxBundleEntries != 2000000 || maxRootDepth != 4 || maxRootFolders != 5000 {
		t.Error("a bound is not the one in the design")
	}
}

func TestUnreadableNestedFolderMakesIndexIncomplete(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root reads everything")
	}
	f := newFake(t)
	p := f.app(f.apps, "Locked.app", "com.example.locked")
	h := filepath.Join(p, "Contents", "Library", "LoginItems", "Hidden.app")
	f.nested(filepath.Dir(h), "Hidden.app", "org.vendor.loginitem")
	if err := os.Chmod(h, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(h, 0o755) })
	ix := f.build()
	if ix.Complete() || !strings.Contains(reasons(ix), "Hidden.app") {
		t.Errorf("reasons: %v", ix.Incomplete())
	}
}

func TestUnusableNestedPlistMakesIndexIncomplete(t *testing.T) {
	f := newFake(t)
	p := f.app(f.apps, "Host.app", "com.example.host")
	write(t, filepath.Join(p, "Contents", "PlugIns", "Bad.appex", "Contents", "Info.plist"), "garbage")
	write(t, filepath.Join(p, "Contents", "PlugIns", "IntID.appex", "Contents", "Info.plist"), oneKey("CFBundleIdentifier", "<integer>1</integer>"))
	mkdir(t, filepath.Join(p, "Contents", "PlugIns", "None.appex"))
	ix := f.build()
	r := reasons(ix)
	if ix.Complete() || !strings.Contains(r, "Bad.appex") || !strings.Contains(r, "IntID.appex") || strings.Contains(r, "None.appex") {
		t.Errorf("reasons: %v", ix.Incomplete())
	}
}

// N6: a link inside a bundle is never followed and is not a problem. This is a
// decision, written down by the test: the index stays complete, the id behind
// the link is not read, and no reason is given.
func TestLinkInsideBundleIsNotAProblem(t *testing.T) {
	f := newFake(t)
	target := filepath.Join(f.home, "Out")
	f.nested(target, "X.app", "org.vendor.out")
	p := f.app(f.apps, "Tricky.app", "com.example.tricky")
	symlink(t, target, filepath.Join(p, "Contents", "Helpers"))
	symlink(t, "Contents", filepath.Join(p, "Alias"))
	ix := f.build()
	if !ix.Complete() {
		t.Errorf("incomplete: %v", ix.Incomplete())
	}
	if ix.Installed("org.vendor.out") {
		t.Error("a link inside a bundle was followed")
	}
}

// ---- review finding 5 and ruling 6: depth of the roots ----

func TestRootDepthAndOffering(t *testing.T) {
	f := newFake(t)
	d1 := f.app(f.apps, "D1.app", "com.example.d1")
	d2 := f.app(f.apps, "One/D2.app", "com.example.d2")
	d3 := f.app(f.apps, "One/Two/D3.app", "com.example.d3")
	d4 := f.app(f.apps, "One/Two/Three/D4.app", "com.example.d4")
	d5 := f.app(f.apps, "One/Two/Three/Four/D5.app", "com.example.d5")
	ix := f.build()
	for p, want := range map[string]struct {
		depth int
		offer bool
	}{d1: {1, true}, d2: {2, true}, d3: {3, false}, d4: {4, false}} {
		a := find(t, ix, p)
		if a.Depth != want.depth || a.Offerable != want.offer {
			t.Errorf("%s: depth %d offerable %v", p, a.Depth, a.Offerable)
		}
		if !ix.Installed(a.BundleID) {
			t.Errorf("%s not installed", a.BundleID)
		}
	}
	if has(ix, d5) || ix.Installed("com.example.d5") {
		t.Error("an app at depth five was read")
	}
	if ix.Complete() || !strings.Contains(reasons(ix), "deeper than 4") {
		t.Errorf("a folder deeper than four did not make it incomplete: %v", ix.Incomplete())
	}
	// Without it, complete.
	if err := os.RemoveAll(filepath.Join(f.apps, "One", "Two", "Three", "Four")); err != nil {
		t.Fatal(err)
	}
	if ix = f.build(); !ix.Complete() {
		t.Errorf("incomplete: %v", ix.Incomplete())
	}
}

func TestHiddenFoldersAndNamesAreReadButNotOffered(t *testing.T) {
	f := newFake(t)
	h1 := f.app(f.apps, ".hidden/H.app", "com.example.h1")
	h2 := f.app(f.apps, ".X.app", "com.example.h2")
	h3 := f.app(f.apps, "Visible/.H3.app", "com.example.h3")
	ok := f.app(f.apps, "Visible/V.app", "com.example.v")
	ix := f.build()
	if !ix.Complete() {
		t.Errorf("incomplete: %v", ix.Incomplete())
	}
	for _, p := range []string{h1, h2, h3} {
		if a := find(t, ix, p); a.Offerable || !ix.Installed(a.BundleID) {
			t.Errorf("%s: offerable %v", p, a.Offerable)
		}
	}
	if !find(t, ix, ok).Offerable {
		t.Error("a visible app is not offered")
	}
}

func TestBundleIsNeverDescendedAsFolder(t *testing.T) {
	f := newFake(t)
	outer := f.app(f.apps, "Outer.app", "com.example.outer")
	f.app(outer, "Inside.app", "com.example.inside")
	ix := f.build()
	if n := len(ix.Apps()); n != 1 {
		t.Fatalf("%d apps: %v", n, appPaths(ix))
	}
	// Its id is still found, as a nested id.
	if !ix.Installed("com.example.inside") {
		t.Error("the app inside a bundle is not known")
	}
	if len(find(t, ix, outer).NestedIDs) != 1 {
		t.Errorf("nested: %v", find(t, ix, outer).NestedIDs)
	}
}

func TestFolderCapOfARoot(t *testing.T) {
	f := newFake(t)
	for i := 0; i < 6; i++ {
		mkdir(t, filepath.Join(f.apps, fmt.Sprintf("Folder%d", i)))
	}
	if !f.build().Complete() {
		t.Fatal("incomplete under the real cap")
	}
	defer func(n int) { maxRootFolders = n }(maxRootFolders)
	maxRootFolders = 5
	ix := f.build()
	if ix.Complete() || !strings.Contains(reasons(ix), "more than 5 folders") {
		t.Errorf("reasons: %v", ix.Incomplete())
	}
}

// ---- review finding 12, rulings 7: links and aliases in a root ----

func TestAliasFileNamedAppMakesIndexIncomplete(t *testing.T) {
	f := newFake(t)
	write(t, filepath.Join(f.apps, "Alias.app"), "alias data")
	write(t, filepath.Join(f.apps, "notes.txt"), "x")
	ix := f.build()
	if ix.Complete() || !strings.Contains(reasons(ix), "Alias.app") {
		t.Errorf("reasons: %v", ix.Incomplete())
	}
	ls := ix.Links()
	if len(ls) != 1 || ls[0].Kind != KindAlias {
		t.Errorf("links: %v", ls)
	}
}

func TestLinkedAppIsReadForItsIDAndNeverOffered(t *testing.T) {
	f := newFake(t)
	real := f.app(filepath.Join(f.home, "Cryptex"), "Safari.app", "com.apple.Safari")
	other := f.app(filepath.Join(f.home, "Cryptex"), "Rel.app", "com.example.rel")
	// Relative targets are resolved against the link's folder.
	relTo := func(p string) string {
		r, err := filepath.Rel(f.apps, p)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	symlink(t, relTo(real), filepath.Join(f.apps, "Safari.app"))
	symlink(t, relTo(other), filepath.Join(f.apps, "Rel.app"))
	// And an absolute one.
	abs := f.app(filepath.Join(f.home, "Cryptex"), "Abs.app", "com.example.abs")
	symlink(t, abs, filepath.Join(f.apps, "Abs.app"))
	// A link in the folders that lead to the target is resolved (as for the
	// cryptex that holds Safari); only the bundle itself must be real.
	inWay := f.app(filepath.Join(f.home, "T2"), "Real.app", "com.example.inway")
	symlink(t, "T2", filepath.Join(f.home, "T2link"))
	symlink(t, filepath.Join(f.home, "T2link", "Real.app"), filepath.Join(f.apps, "InWay.app"))
	// A link two levels down is read too. Links to a file, or that dangle,
	// are only recorded, at any depth.
	deep := f.app(filepath.Join(f.home, "Cryptex"), "Deep.app", "com.example.linkdeep")
	symlink(t, deep, filepath.Join(f.apps, "Folder", "Deep.app"))
	write(t, filepath.Join(f.home, "doc.html"), "x")
	symlink(t, filepath.Join(f.home, "doc.html"), filepath.Join(f.apps, "Folder", "Docs.html"))
	symlink(t, filepath.Join(f.home, "missing"), filepath.Join(f.apps, "Folder", "Dangling"))

	ix := f.build()
	if !ix.Complete() {
		t.Fatalf("incomplete: %v", ix.Incomplete())
	}
	a := find(t, ix, real)
	if a.BundleID != "com.apple.Safari" || a.Offerable || !a.FromLink || a.LinkPath != filepath.Join(f.apps, "Safari.app") || a.RootName != RootApplications {
		t.Errorf("linked app: %+v", a)
	}
	if a := find(t, ix, inWay); a.BundleID != "com.example.inway" || !a.FromLink {
		t.Errorf("link in the way: %+v", a)
	}
	for _, id := range []string{"com.example.rel", "com.example.abs", "com.example.linkdeep"} {
		got := ix.ByID(id)
		if len(got) != 1 || got[0].Offerable || !got[0].FromLink {
			t.Errorf("%s: %+v", id, got)
		}
	}
	if len(ix.Links()) != 7 {
		t.Errorf("links: %v", ix.Links())
	}
}

// The same rule for a link to a folder at every depth of the root walk.
func TestLinkToFolderAtAnyDepthMakesIndexIncomplete(t *testing.T) {
	for _, rel := range []string{"Tools", "Vendor/Tools", "Vendor/Deeper/Tools", "A/B/C/Tools"} {
		t.Run(rel, func(t *testing.T) {
			f := newFake(t)
			out := filepath.Join(f.home, "Out")
			f.app(out, "Helper.app", "com.vendor.deephelper")
			symlink(t, out, filepath.Join(f.apps, rel))
			ix := f.build()
			if ix.Complete() || !strings.Contains(reasons(ix), "Tools") {
				t.Errorf("reasons: %v", ix.Incomplete())
			}
			if ix.Installed("com.vendor.deephelper") {
				t.Error("the link was followed")
			}
		})
	}
}

func TestLinkedAppThatCannotBeReadMakesIndexIncomplete(t *testing.T) {
	cases := map[string]func(f *fake, link string){
		"dangling": func(f *fake, link string) { symlink(t, filepath.Join(f.home, "nowhere", "X.app"), link) },
		"target is a file": func(f *fake, link string) {
			write(t, filepath.Join(f.home, "file.app"), "x")
			symlink(t, filepath.Join(f.home, "file.app"), link)
		},
		"target is a link": func(f *fake, link string) {
			f.app(filepath.Join(f.home, "T"), "Real.app", "com.example.real")
			symlink(t, filepath.Join(f.home, "T", "Real.app"), filepath.Join(f.home, "T", "Chain.app"))
			symlink(t, filepath.Join(f.home, "T", "Chain.app"), link)
		},
		"target not named .app": func(f *fake, link string) {
			f.app(filepath.Join(f.home, "T"), "Thing", "com.example.real")
			symlink(t, filepath.Join(f.home, "T", "Thing"), link)
		},
		"target holds no plist": func(f *fake, link string) {
			mkdir(t, filepath.Join(f.home, "T", "Empty.app", "Contents", "MacOS"))
			f.app(filepath.Join(f.home, "T", "Empty.app"), "Inner.app", "com.example.real")
			symlink(t, filepath.Join(f.home, "T", "Empty.app"), link)
		},
		"target is the home": func(f *fake, link string) {
			f.app(f.user, "Mine.app", "com.example.mine")
			symlink(t, f.home, link)
		},
		"target is a root": func(f *fake, link string) { symlink(t, f.user, link) },
		"target is above a root": func(f *fake, link string) {
			symlink(t, filepath.Dir(f.sys), link)
		},
		"target outside the fake roots": func(f *fake, link string) {
			out := t.TempDir()
			f.app(out, "Real.app", "com.example.real")
			symlink(t, filepath.Join(out, "Real.app"), link)
		},
	}
	for name, mk := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFake(t)
			mk(f, filepath.Join(f.apps, "L.app"))
			ix := f.build()
			if ix.Complete() || !strings.Contains(reasons(ix), "L.app") {
				t.Errorf("reasons: %v", ix.Incomplete())
			}
			if ix.Installed("com.example.real") {
				t.Error("a link was followed")
			}
			for _, a := range ix.Apps() {
				if a.FromLink {
					t.Errorf("a refused link was read: %s", a.Path)
				}
			}
		})
	}
}

// The old exception for links into /System is gone, and a test build reads
// nothing outside its two fake roots: links to a real, existing app outside
// them make the index incomplete, and the app behind them is not read.
func TestLinkOutsideTheFakeRootsIsNotRead(t *testing.T) {
	f := newFake(t)
	out := t.TempDir()
	f.app(out, "Elsewhere.app", "com.example.elsewhere")
	symlink(t, filepath.Join(out, "Elsewhere.app"), filepath.Join(f.apps, "Foo.app"))
	symlink(t, out, filepath.Join(f.apps, "OutFolder"))
	symlink(t, "/System/Volumes/Data/Users/nobody/Downloads/Bar.app", filepath.Join(f.apps, "Bar.app"))
	ix := f.build()
	r := reasons(ix)
	if ix.Complete() || !strings.Contains(r, "Foo.app") || !strings.Contains(r, "OutFolder") || !strings.Contains(r, "Bar.app") {
		t.Errorf("reasons: %v", ix.Incomplete())
	}
	if ix.Installed("com.example.elsewhere") || len(ix.Apps()) != 0 {
		t.Errorf("read outside the fake roots: %v", appPaths(ix))
	}
}

func TestTopLevelFolderLinkMakesIndexIncomplete(t *testing.T) {
	f := newFake(t)
	target := filepath.Join(f.home, "Out")
	f.app(target, "X.app", "com.example.x")
	symlink(t, target, filepath.Join(f.apps, "LinkedFolder"))
	ix := f.build()
	if ix.Complete() || !strings.Contains(reasons(ix), "LinkedFolder") {
		t.Errorf("reasons: %v", ix.Incomplete())
	}
	if ix.Installed("com.example.x") {
		t.Error("the link was followed")
	}
	// A top-level link to a file, or one that dangles, is just recorded.
	f2 := newFake(t)
	write(t, filepath.Join(f2.home, "doc.txt"), "x")
	symlink(t, filepath.Join(f2.home, "doc.txt"), filepath.Join(f2.apps, "Doc"))
	symlink(t, filepath.Join(f2.home, "nowhere"), filepath.Join(f2.apps, "Dangling"))
	if ix := f2.build(); !ix.Complete() || len(ix.Links()) != 2 {
		t.Errorf("complete %v links %v", ix.Complete(), ix.Links())
	}
}

func TestOneAppReachedTwiceIsListedOnce(t *testing.T) {
	f := newFake(t)
	real := f.app(f.apps, "Real.app", "com.example.real")
	symlink(t, real, filepath.Join(f.user, "Real.app"))
	ix := f.build()
	got := ix.ByID("com.example.real")
	if len(got) != 1 || got[0].FromLink || !got[0].Offerable {
		t.Errorf("%+v", got)
	}
	if !ix.Complete() {
		t.Errorf("incomplete: %v", ix.Incomplete())
	}
}

func TestTwoAppsOneIDAndOneAppTwice(t *testing.T) {
	f := newFake(t)
	a := f.app(f.apps, "Alpha.app", "com.example.shared")
	b := f.app(f.apps, "Beta.app", "Com.Example.Shared")
	c := f.app(f.apps, "Twice.app", "com.example.twice")
	d := f.app(f.user, "Twice.app", "com.example.twice")
	ix := f.build()
	got := ix.ByID("COM.EXAMPLE.SHARED")
	if len(got) != 2 || got[0].Path != a || got[1].Path != b {
		t.Errorf("shared id: %v", got)
	}
	tw := ix.ByID("com.example.twice")
	if len(tw) != 2 {
		t.Fatalf("twice: %v", tw)
	}
	paths2 := map[string]string{tw[0].Path: tw[0].RootName, tw[1].Path: tw[1].RootName}
	if paths2[c] != RootApplications || paths2[d] != RootHomeApplications {
		t.Errorf("twice: %v", paths2)
	}
}

// ---- ruling 5: owner and write access, without root ----

func TestOwnerAndParentWritableSeams(t *testing.T) {
	f := newFake(t)
	p := f.app(f.apps, "Mine.app", "com.example.mine")
	ix := f.build()
	if a := find(t, ix, p); !a.OwnedByUser || !a.ParentWritable {
		t.Errorf("default: %+v", a)
	}
	// Someone else is "the current user": the app is not theirs, and the
	// folder (mode 0755, owned by the real user) is not writable for them.
	defer SetUIDForTest(uint32(os.Getuid()) + 1)()
	ix = f.build()
	if a := find(t, ix, p); a.OwnedByUser || a.ParentWritable || a.OwnerUID != uint32(os.Getuid()) {
		t.Errorf("another user: %+v", a)
	}
	// A folder open to others is writable for them.
	if err := os.Chmod(f.apps, 0o777); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(f.apps, 0o755) })
	if a := find(t, f.build(), p); !a.ParentWritable {
		t.Error("a world-writable folder is not writable for another user")
	}
}

func TestParentWritableStubAndRealCheck(t *testing.T) {
	f := newFake(t)
	p := f.app(f.apps, "Mine.app", "com.example.mine")
	q := f.app(f.user, "Yours.app", "com.example.yours")
	restore := SetWritableForTest(func(dir string) bool { return dir == f.apps })
	ix := f.build()
	if !find(t, ix, p).ParentWritable || find(t, ix, q).ParentWritable {
		t.Error("the stub is not used")
	}
	restore()
	if os.Getuid() == 0 {
		return
	}
	if err := os.Chmod(f.apps, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(f.apps, 0o755) })
	if a := find(t, f.build(), p); a.ParentWritable {
		t.Error("a read-only folder is writable")
	}
}

// ---- ruling 8: running programs ----

func TestRunningIDsJoinTheOwnedIDs(t *testing.T) {
	f := newFake(t)
	defer SetRunningIDsForTest(func() ([]string, bool, error) {
		return []string{"org.vendor.Running", "Org.Vendor.Other"}, true, nil
	})()
	ix := f.build()
	if !ix.Complete() {
		t.Fatalf("incomplete: %v", ix.Incomplete())
	}
	if !ix.Installed("org.vendor.running") || !ix.Installed("ORG.VENDOR.OTHER") || ix.Installed("org.vendor.idle") {
		t.Error("running ids not used by Installed")
	}
	if o, ok := ix.HasPrefixOwner("org.vendor.Running.cache"); !ok || o != "org.vendor.Running" {
		t.Errorf("HasPrefixOwner: %q %v", o, ok)
	}
	if len(ix.Apps()) != 0 {
		t.Error("a running id became an app")
	}
}

func TestRunningListFailureMakesIndexIncomplete(t *testing.T) {
	f := newFake(t)
	defer SetRunningIDsForTest(func() ([]string, bool, error) { return []string{"a.b"}, false, nil })()
	if ix := f.build(); ix.Complete() || !strings.Contains(reasons(ix), "running") {
		t.Errorf("an incomplete snapshot: %v", ix.Incomplete())
	}
	defer SetRunningIDsForTest(func() ([]string, bool, error) { return nil, false, errors.New("no list") })()
	if ix := f.build(); ix.Complete() || !strings.Contains(reasons(ix), "no list") {
		t.Errorf("a failed snapshot: %v", ix.Incomplete())
	}
}

// ---- lookups ----

func TestPrefixOwner(t *testing.T) {
	f := newFake(t)
	f.app(f.apps, "Chrome.app", "com.google.Chrome")
	f.app(f.apps, "Foo.app", "com.foo.bar")
	f.app(f.apps, "Google.app", "com.google")
	ix := f.build()
	for _, c := range []struct {
		id, owner string
		ok        bool
	}{
		{"com.google.Chrome.app.xyz", "com.google.Chrome", true},
		{"COM.GOOGLE.CHROME.helper", "com.google.Chrome", true},
		{"com.google.Chromium", "com.google", true},
		{"com.google.Chrome", "com.google", true},
		{"com.foo.bar.baz", "com.foo.bar", true},
		{"com.foo.barbaz", "", false},
		{"com.foo.bar", "", false},
		{"com.foo", "", false},
		{"com.googlex.y", "", false},
		{"", "", false},
		{".", "", false},
	} {
		o, ok := ix.HasPrefixOwner(c.id)
		if o != c.owner || ok != c.ok {
			t.Errorf("HasPrefixOwner(%q) = %q, %v; want %q, %v", c.id, o, ok, c.owner, c.ok)
		}
	}
}

func TestCaseInsensitiveLookups(t *testing.T) {
	f := newFake(t)
	p := f.app(f.apps, "Mixed.app", "Com.Example.MixedCase")
	f.nested(p, "Contents/Helpers/H.app", "Com.Example.MixedCase.Helper")
	ix := f.build()
	for _, id := range []string{"com.example.mixedcase", "COM.EXAMPLE.MIXEDCASE", "Com.Example.MixedCase", "com.example.mixedcase.HELPER"} {
		if !ix.Installed(id) {
			t.Errorf("%s not installed", id)
		}
	}
	if got := ix.ByID("com.EXAMPLE.mixedCASE"); len(got) != 1 || got[0].BundleID != "Com.Example.MixedCase" {
		t.Errorf("ByID: %v", got)
	}
	if o, ok := ix.HasPrefixOwner("com.example.MIXEDCASE.thing"); !ok || o != "Com.Example.MixedCase" {
		t.Errorf("owner: %q %v", o, ok)
	}
	if ix.Installed("com.example.mixedcase2") {
		t.Error("an unknown id is installed")
	}
}

func TestLaunchServicesMakesAnIDInstalled(t *testing.T) {
	f := newFake(t)
	f.app(f.apps, "A.app", "com.example.a")
	var asked []string
	defer SetLaunchServicesForTest(func(id string) (bool, error) {
		asked = append(asked, id)
		return id == probeID || strings.EqualFold(id, "com.example.elsewhere"), nil
	})()
	ix := f.build()
	asked = nil
	if !ix.Installed("com.example.a") || len(asked) != 0 {
		t.Errorf("an indexed id asked Launch Services: %v", asked)
	}
	if !ix.Installed("COM.example.Elsewhere") || ix.Installed("com.example.nowhere") {
		t.Error("Launch Services answers not used")
	}
	n := len(asked)
	ix.Installed("COM.example.Elsewhere")
	ix.Installed("com.example.nowhere")
	if len(asked) != n {
		t.Errorf("answers are not remembered: %v", asked)
	}
	if !ix.Complete() {
		t.Errorf("incomplete: %v", ix.Incomplete())
	}
}

// Finding 7, ruling 9: a prefix owner that only Launch Services knows.
func TestHasPrefixOwnerAsksLaunchServices(t *testing.T) {
	f := newFake(t)
	var asked []string
	defer SetLaunchServicesForTest(func(id string) (bool, error) {
		asked = append(asked, id)
		return id == probeID || id == "com.foo.App", nil
	})()
	ix := f.build()
	asked = nil
	o, ok := ix.HasPrefixOwner("com.foo.App.helper.cache")
	if !ok || o != "com.foo.App" {
		t.Fatalf("owner %q %v", o, ok)
	}
	// Only prefixes of at least two parts are asked, never "com".
	for _, a := range asked {
		if a == "com" || !strings.Contains(a, ".") {
			t.Errorf("asked about %q", a)
		}
	}
	if o, ok := ix.HasPrefixOwner("com.bar.Thing.x"); ok {
		t.Errorf("owner %q for an unknown vendor", o)
	}
	if _, ok := ix.HasPrefixOwner("com.foo"); ok {
		t.Error("a two part id has an owner")
	}
}

// Finding 9, ruling 9: the cache does not let one casing decide for another,
// and both forms are asked.
func TestLaunchServicesCaseHandling(t *testing.T) {
	f := newFake(t)
	var asked []string
	defer SetLaunchServicesForTest(func(id string) (bool, error) {
		asked = append(asked, id)
		// A case-sensitive Launch Services that knows two ids.
		return id == probeID || id == "com.Foo.Bar" || id == "com.lower.only", nil
	})()
	ix := f.build()
	if ix.Installed("com.foo.bar") {
		t.Fatal("com.foo.bar is not com.Foo.Bar here")
	}
	if !ix.Installed("com.Foo.Bar") {
		t.Error("an earlier lookup in another case decided this one")
	}
	asked = nil
	if !ix.Installed("Com.Lower.Only") {
		t.Error("the lower-case form is not asked")
	}
	if len(asked) != 2 || asked[0] != "Com.Lower.Only" || asked[1] != "com.lower.only" {
		t.Errorf("asked %v", asked)
	}
}

// Finding 8, ruling 10: a failure met after Build flips Complete, and a caller
// reads Complete after its last lookup.
func TestLaterLaunchServicesFailureFlipsComplete(t *testing.T) {
	f := newFake(t)
	f.app(f.apps, "A.app", "com.example.a")
	fail := errors.New("no database")
	broken := false
	defer SetLaunchServicesForTest(func(id string) (bool, error) {
		if broken {
			return false, fail
		}
		return id == probeID, nil
	})()
	ix := f.build()
	if !ix.Complete() {
		t.Fatalf("incomplete: %v", ix.Incomplete())
	}
	if ix.Installed("com.example.gone") {
		t.Fatal("an unknown id is installed")
	}
	broken = true
	if !ix.Complete() {
		t.Fatal("Complete changed before any failing lookup")
	}
	if !ix.Installed("com.example.later") {
		t.Error("a failing Launch Services answered 'gone'")
	}
	if ix.Complete() {
		t.Error("a later failure did not flip Complete")
	}
	if n := len(ix.Incomplete()); n != 1 {
		t.Errorf("%d reasons: %v", n, ix.Incomplete())
	}
	// HasPrefixOwner fails closed too.
	broken = false
	ix = f.build()
	broken = true
	if _, ok := ix.HasPrefixOwner("org.x.y.z"); !ok || ix.Complete() {
		t.Error("HasPrefixOwner did not fail closed")
	}
}

func TestLaunchServicesFailureAtBuild(t *testing.T) {
	f := newFake(t)
	defer SetLaunchServicesForTest(func(string) (bool, error) { return false, errors.New("no database") })()
	ix := f.build()
	if ix.Complete() || !strings.Contains(reasons(ix), "Launch Services") {
		t.Errorf("reasons: %v", ix.Incomplete())
	}
	if !ix.Installed("com.example.unknown") {
		t.Error("an unknown id counts as gone when Launch Services fails")
	}
}

func TestLastOpenedStub(t *testing.T) {
	f := newFake(t)
	a := f.app(f.apps, "A.app", "com.example.a")
	b := f.app(f.apps, "B.app", "com.example.b")
	when := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	defer SetLastOpenedForTest(func(p string) (time.Time, bool) {
		if p == a {
			return when, true
		}
		return time.Time{}, false
	})()
	ix := f.build()
	if got := find(t, ix, a).LastOpened; !got.Equal(when) {
		t.Errorf("last opened %v", got)
	}
	if !find(t, ix, b).LastOpened.IsZero() {
		t.Error("last opened set without an answer")
	}
}

// ---- the second review ----

// A bundle with a path far over 1100 bytes inside it: lists and plist reads go
// through handles, so the depth of the path does not matter.
func TestVeryLongPathInsideABundle(t *testing.T) {
	f := newFake(t)
	p := f.app(f.apps, "Long.app", "com.example.long")
	fd, err := unix.Open(p, unix.O_RDONLY|unix.O_DIRECTORY, 0)
	if err != nil {
		t.Fatal(err)
	}
	name := strings.Repeat("x", 200)
	total := len(p)
	for i := 0; i < 7; i++ {
		if err := unix.Mkdirat(fd, name, 0o755); err != nil {
			t.Fatal(err)
		}
		nfd, err := unix.Openat(fd, name, unix.O_RDONLY|unix.O_DIRECTORY, 0)
		if err != nil {
			t.Fatal(err)
		}
		unix.Close(fd)
		fd = nfd
		total += 201
	}
	for _, d := range []string{"Deep.appex", "Deep.appex/Contents"} {
		if err := unix.Mkdirat(fd, d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	pf, err := unix.Openat(fd, "Deep.appex/Contents/Info.plist", unix.O_CREAT|unix.O_WRONLY|unix.O_EXCL, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	unix.Write(pf, []byte(plist("org.vendor.verydeep", "", "")))
	unix.Close(pf)
	unix.Close(fd)
	if total < 1100 {
		t.Fatalf("the path is only %d bytes", total)
	}
	ix := f.build()
	if !ix.Complete() {
		t.Fatalf("incomplete: %v", ix.Incomplete())
	}
	if !ix.Installed("org.vendor.verydeep") {
		t.Error("the id below the long path was not read")
	}
}

// N4: a cancelled context stops the walk of a bundle at once, and Build says so.
func TestWalkStopsOnCancel(t *testing.T) {
	f := newFake(t)
	p := f.app(f.apps, "Big.app", "com.example.big")
	for i := 0; i < 50; i++ {
		mkdir(t, filepath.Join(p, "Contents", "Resources", fmt.Sprintf("d%02d", i)))
	}
	ctx, cancel := context.WithCancel(context.Background())
	// The write check runs in readApp before the walk: cancel there.
	defer SetWritableForTest(func(string) bool { cancel(); return true })()
	if _, err := Build(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("Build err = %v", err)
	}
	// And the walk itself looks at the context for every folder.
	d, err := fsxOpen(p)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	cctx, ccancel := context.WithCancel(context.Background())
	ccancel()
	b := &builder{ctx: cctx}
	app := &App{Path: p}
	b.walkBundle(app, d)
	if app.Walked > 1 {
		t.Errorf("walked %d folders with a cancelled context", app.Walked)
	}
	b = &builder{ctx: context.Background()}
	app = &App{Path: p}
	b.walkBundle(app, d)
	if app.Walked != 52 {
		t.Errorf("walked %d folders, want 52", app.Walked)
	}
}

// N5: more bundle kinds carry ids.
func TestMoreBundleKindsAreRead(t *testing.T) {
	f := newFake(t)
	p := f.app(f.apps, "Host.app", "com.example.host")
	for i, k := range []string{"Pane.prefPane", "Screen.saver", "Driver.kext", "Dext.dext", "Audio.component", "UPPER.PREFPANE"} {
		f.nested(p, "Contents/Resources/"+k, fmt.Sprintf("org.vendor.kind%d", i))
	}
	ix := f.build()
	if !ix.Complete() {
		t.Fatalf("incomplete: %v", ix.Incomplete())
	}
	for i := 0; i < 6; i++ {
		if id := fmt.Sprintf("org.vendor.kind%d", i); !ix.Installed(id) {
			t.Errorf("%s not read", id)
		}
	}
}

// N7: a Resources link is skipped only when a real Versions folder is there.
func TestResourcesLinkWithoutVersionsIsAnError(t *testing.T) {
	f := newFake(t)
	p := f.app(f.apps, "Host.app", "com.example.host")
	mkdir(t, filepath.Join(p, "Contents", "PlugIns", "X.appex"))
	hidden := filepath.Join(f.home, "Hidden", "Resources")
	write(t, filepath.Join(hidden, "Info.plist"), plist("org.vendor.hidden", "", ""))
	symlink(t, hidden, filepath.Join(p, "Contents", "PlugIns", "X.appex", "Resources"))
	ix := f.build()
	if ix.Complete() || !strings.Contains(reasons(ix), "X.appex") {
		t.Errorf("reasons: %v", ix.Incomplete())
	}
	if ix.Installed("org.vendor.hidden") {
		t.Error("the link was followed")
	}
}

// N8: one bundle is one entry, found by device and inode, not by path text.
func TestOneBundleUnderTwoSpellingsIsOneEntry(t *testing.T) {
	f := newFake(t)
	real := f.app(f.apps, "Real.app", "com.example.real")
	other := filepath.Join(f.apps, "REAL.app")
	if _, err := os.Stat(other); err != nil {
		t.Skip("a case-sensitive volume")
	}
	rel, err := filepath.Rel(f.user, other)
	if err != nil {
		t.Fatal(err)
	}
	symlink(t, rel, filepath.Join(f.user, "Real.app"))
	ix := f.build()
	got := ix.ByID("com.example.real")
	if len(got) != 1 || got[0].Path != real || got[0].FromLink {
		t.Errorf("%+v", got)
	}
}

// Rule 2: the target of a link is never the home, a root or a folder above
// either.
func TestForbiddenTargets(t *testing.T) {
	b := &builder{home: "/Users/someone", roots: []Root{
		{Path: "/Applications"}, {Path: "/Users/someone/Applications"}, {Path: "/System/Applications"},
	}}
	for p, want := range map[string]bool{
		"/Users/someone":                      true,
		"/users/someone":                      true,
		"/Users":                              true,
		"/":                                   true,
		"/Applications":                       true,
		"/System":                             true,
		"/Users/someone/Applications":         true,
		"/Volumes":                            false,
		"/Volumes/X.app":                      false,
		"/Applications/Foo.app":               false,
		"/Users/someone/Downloads/Foo.app":    false,
		"/System/Cryptexes/App/Safari.app":    false,
		"/Users/someone/Applications/Foo.app": false,
	} {
		if got := b.forbidden(p); got != want {
			t.Errorf("forbidden(%q) = %v, want %v", p, got, want)
		}
	}
}
