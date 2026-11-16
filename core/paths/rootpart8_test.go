package paths

import (
	"os"
	"path/filepath"
	"testing"
)

// The protected rows of part 8 (design 6.4.3), each one in the spellings the
// disk may use, for an act and for a read. Neighbours stay ordinary.
func TestRootPart8ProtectedRows(t *testing.T) {
	f := newFixture(t)
	c := f.checker(func(string) (bool, error) { return false, nil })
	for _, p := range []string{
		"/Library/Application Support/com.apple.foo", "/Library/Application Support/COM.APPLE.Foo",
		"/Library/Application Support/com.apple.", "/Library/Application Support/com.apple.foo/x",
		"/Library/Application Support/com.apple.TCC", "/library/application support/COM.apple.tcc/x",
		"/Library/Application Support/com.apple.TCC/TCC.db-wal", "/Library/Application Support/com.apple.TCC/other",
		"/Library/Application Support/Apple", "/Library/Application Support/APPLE", "/Library/Application Support/apple/Sub",
		"/Library/LaunchDaemons/com.apple.x.plist", "/Library/LaunchDaemons/COM.Apple.x.plist", "/Library/LaunchDaemons/com.apple.",
		"/Library/LaunchAgents/com.apple.x.plist", "/Library/LaunchAgents/Com.Apple.x.plist",
		"/Library/PrivilegedHelperTools/com.apple.x", "/Library/PrivilegedHelperTools/COM.APPLE.x",
		"/Applications/Safari.app", "/applications/safari.app", "/Applications/SAFARI.APP", "/Applications/Safari.app/Contents",
	} {
		want(t, c, true, p, false, RootReasonProtected)
		want(t, c, false, p, false, RootReasonProtected)
	}
	// The privacy database is the one exception, read through its reader.
	want(t, c, false, "/Library/Application Support/com.apple.TCC/TCC.db", true, "")
	want(t, c, true, "/Library/Application Support/com.apple.TCC/TCC.db", false, RootReasonReadOnly)
	// Neighbours are ordinary: another vendor's names, another folder's Safari.
	for _, p := range []string{
		"/Library/Application Support/com.applesauce.x", "/Library/LaunchDaemons/com.vendor.d.plist",
		"/Library/LaunchAgents/com.vendor.a.plist", "/Library/PrivilegedHelperTools/com.vendor.helper",
		"/Applications/Safari Tech.app", "/Applications/Suite/Safari.app",
	} {
		want(t, c, true, p, true, "")
	}
}

// Hard links, links and other devices are refused for the places of apps and
// their parts, as they are for the caches.
func TestRootPart8PlacesRefuseHardLinksLinksAndOtherDevices(t *testing.T) {
	f := newFixture(t)
	f.file("/elsewhere/target")
	hard := func(logical string) {
		t.Helper()
		f.dir(filepath.Dir(logical))
		if err := os.Link(filepath.Join(f.root, "elsewhere/target"), filepath.Join(f.root, logical)); err != nil {
			t.Fatal(err)
		}
	}
	good := []string{
		"/Applications/Foo.app/Contents/x", "/Applications/Suite/Bar.app/Contents/x",
		"/Library/LaunchDaemons/com.vendor.d.plist", "/Library/LaunchAgents/com.vendor.a.plist",
		"/Library/PrivilegedHelperTools/com.vendor.helper", "/Library/Application Support/com.vendor.app/x",
	}
	for _, p := range good {
		f.file(p)
	}
	hard("/Library/LaunchDaemons/com.vendor.hard.plist")
	hard("/Library/LaunchAgents/com.vendor.hard.plist")
	hard("/Library/PrivilegedHelperTools/com.vendor.hard")
	hard("/Library/Application Support/com.vendor.hard")
	f.link("/Applications/Linked.app", "Foo.app")
	f.link("/Applications/Suite/Linked.app", "../Foo.app")
	f.link("/Library/LaunchDaemons/com.vendor.link.plist", "com.vendor.d.plist")
	f.link("/Library/PrivilegedHelperTools/com.vendor.link", "com.vendor.helper")
	f.link("/Library/Application Support/com.vendor.link", "com.vendor.app")
	c := f.checker(func(string) (bool, error) { return false, nil })

	for _, p := range []string{
		"/Applications/Foo.app", "/Applications/Suite/Bar.app", "/Library/LaunchDaemons/com.vendor.d.plist",
		"/Library/LaunchAgents/com.vendor.a.plist", "/Library/PrivilegedHelperTools/com.vendor.helper",
		"/Library/Application Support/com.vendor.app",
	} {
		want(t, c, true, p, true, "")
	}
	// A file with a second name (a bundle is a folder, which has links of its own).
	for _, p := range []string{
		"/Library/LaunchDaemons/com.vendor.hard.plist", "/Library/LaunchAgents/com.vendor.hard.plist",
		"/Library/PrivilegedHelperTools/com.vendor.hard", "/Library/Application Support/com.vendor.hard",
	} {
		want(t, c, true, p, false, RootReasonHardLink)
		want(t, c, false, p, true, "")
	}
	// A link is never the item, in any of the places.
	for _, p := range []string{
		"/Applications/Linked.app", "/Applications/Suite/Linked.app", "/Library/PrivilegedHelperTools/com.vendor.link",
		"/Library/Application Support/com.vendor.link",
	} {
		want(t, c, true, p, false, RootReasonLink)
	}
	want(t, c, true, "/Library/LaunchDaemons/com.vendor.link.plist", false, RootReasonNotFile)

	// Another device: the item, or a folder between its place and it.
	real := c.lstat
	for _, tc := range []struct{ path, other string }{
		{"/Applications/Foo.app", "/Applications/Foo.app"},
		{"/Applications/Suite/Bar.app", "/Applications/Suite"},
		{"/Library/LaunchDaemons/com.vendor.d.plist", "/Library/LaunchDaemons/com.vendor.d.plist"},
		{"/Library/LaunchAgents/com.vendor.a.plist", "/Library/LaunchAgents"},
		{"/Library/PrivilegedHelperTools/com.vendor.helper", "/Library/PrivilegedHelperTools/com.vendor.helper"},
		{"/Library/Application Support/com.vendor.app", "/Library/Application Support"},
	} {
		c.lstat = func(p string) (rootStat, error) {
			st, err := real(p)
			if p == c.physical(tc.other) {
				st.dev++
			}
			return st, err
		}
		want(t, c, true, tc.path, false, RootReasonOtherDevice)
		want(t, c, false, tc.path, true, "")
	}
	c.lstat = real

	// The place itself a link: every item below is refused as moved.
	g := newFixture(t)
	g.dir("/Library/Elsewhere/com.vendor.d.plist")
	g.link("/Library/LaunchDaemons", "Elsewhere")
	g.dir("/Elsewhere/Foo.app")
	g.link("/Applications", "Elsewhere")
	gc := g.checker(func(string) (bool, error) { return false, nil })
	want(t, gc, true, "/Library/LaunchDaemons/com.vendor.d.plist", false, RootReasonLink)
	want(t, gc, true, "/Applications/Foo.app", false, RootReasonLink)
}

// Preen's own id is protected under the folders of launch items and helper
// tools, in any letter case (the prefix rows fold case, as the existing Preen
// support rule does).
func TestRootPreenIDRowsUnderLaunchAndToolFolders(t *testing.T) {
	f := newFixture(t)
	c := f.checker(func(string) (bool, error) { return false, nil })
	for _, p := range []string{
		"/Library/LaunchDaemons/dev.koushamad.preen.helper.plist", "/Library/LaunchDaemons/DEV.KOUSHAMAD.PREEN.helper.plist",
		"/Library/LaunchDaemons/Dev.Koushamad.Preen.plist", "/library/launchdaemons/dev.koushamad.preen.x.plist",
		"/Library/LaunchAgents/dev.koushamad.preen.agent.plist", "/Library/LaunchAgents/DEV.koushamad.PREEN.agent.plist",
		"/Library/PrivilegedHelperTools/dev.koushamad.preen.helper", "/Library/PrivilegedHelperTools/Dev.Koushamad.Preen.Helper",
	} {
		want(t, c, true, p, false, RootReasonProtected)
		want(t, c, false, p, false, RootReasonProtected)
	}
	// Another vendor's name is an ordinary entry.
	want(t, c, true, "/Library/LaunchDaemons/dev.koushamad.other.plist", true, "")
	want(t, c, true, "/Library/PrivilegedHelperTools/com.vendor.dev.koushamad.preen", true, "")
}

// The row for Preen's bundle is one path. A copy of it under another name, or
// in a folder below /Applications, passes the checker; C3 refuses Preen's own
// bundle id by identity. This test records that, so a change shows.
func TestRootPreenBundleRowIsOnePath(t *testing.T) {
	f := newFixture(t)
	c := f.checker(func(string) (bool, error) { return false, nil })
	want(t, c, true, "/Applications/Preen.app", false, RootReasonProtected)
	want(t, c, true, "/Applications/Utilities/Preen.app", true, "")
	want(t, c, true, "/Applications/Preen 2.app", true, "")
}
