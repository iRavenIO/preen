package paths

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// rootFixture is a fake system root in a temporary folder. Nothing here
// reaches the real /Library, /Applications or /private.
type rootFixture struct {
	t    *testing.T
	root string
}

func newFixture(t *testing.T) *rootFixture {
	t.Helper()
	return &rootFixture{t: t, root: t.TempDir()}
}

func (f *rootFixture) dir(logical string) {
	f.t.Helper()
	if err := os.MkdirAll(filepath.Join(f.root, logical), 0o755); err != nil {
		f.t.Fatal(err)
	}
}

func (f *rootFixture) file(logical string) {
	f.t.Helper()
	f.dir(filepath.Dir(logical))
	if err := os.WriteFile(filepath.Join(f.root, logical), []byte("x"), 0o644); err != nil {
		f.t.Fatal(err)
	}
}

func (f *rootFixture) link(logical, target string) {
	f.t.Helper()
	f.dir(filepath.Dir(logical))
	if err := os.Symlink(target, filepath.Join(f.root, logical)); err != nil {
		f.t.Fatal(err)
	}
}

func (f *rootFixture) checker(restricted func(string) (bool, error)) *RootChecker {
	f.t.Helper()
	c, err := newRootChecker(rootPlaces, rootProtectedList, f.root, restricted)
	if err != nil {
		f.t.Fatal(err)
	}
	return c
}

func want(t *testing.T, c *RootChecker, act bool, path string, ok bool, reason RootReason) {
	t.Helper()
	v := c.check(path, act)
	if v.Allowed != ok || v.Reason != reason {
		t.Errorf("check(%q, act=%v) = %+v, want allowed=%v reason=%q", path, act, v, ok, reason)
	}
}

// Every kind of path, with what may be acted on and what may not.
func TestRootAllowListPathClasses(t *testing.T) {
	f := newFixture(t)
	for _, d := range []string{
		"/Library/Caches/com.vendor.app", "/Library/Logs/Vendor", "/Library/Logs/DiagnosticReports",
		"/private/var/log/asl", "/private/var/log/DiagnosticMessages", "/private/var/log/sub",
		"/Applications/Foo.app", "/Applications/Suite/Bar.app", "/Applications/Suite/Deep/Baz.app",
		"/Library/PrivilegedHelperTools", "/Library/Application Support/com.vendor.app",
		"/Library/Application Support/com.apple.TCC", "/private/var/db/receipts",
		"/Applications/Pack/Contents", "/Applications/Pack/Inner.app",
	} {
		f.dir(d)
	}
	for _, p := range []string{
		"/Library/Logs/DiagnosticReports/crash.ips", "/private/var/log/system.log", "/private/var/log/asl/x",
		"/Library/LaunchDaemons/com.vendor.d.plist", "/Library/LaunchAgents/com.vendor.a.plist",
		"/Library/LaunchDaemons/notaplist.txt", "/Library/LaunchDaemons/com.apple.thing.plist",
		"/Library/PrivilegedHelperTools/com.vendor.helper", "/Library/Application Support/com.apple.TCC/TCC.db",
		"/private/var/db/receipts/com.vendor.pkg.plist",
	} {
		f.file(p)
	}
	c := f.checker(func(string) (bool, error) { return false, nil })
	for _, tc := range []struct {
		path   string
		act    bool
		ok     bool
		reason RootReason
	}{
		// Caches and logs: one entry directly inside.
		{"/Library/Caches/com.vendor.app", true, true, ""},
		{"/Library/Caches/com.vendor.app/inner", true, false, RootReasonTooDeep},
		{"/Library/Caches", true, false, RootReasonPlaceItself},
		{"/Library/Logs/Vendor", true, true, ""},
		{"/Library/Logs/DiagnosticReports", true, false, RootReasonPlaceItself},
		{"/Library/Logs/DiagnosticReports/crash.ips", true, true, ""},
		// The same folder in another letter case is still the place.
		{"/Library/Logs/diagnosticreports", true, false, RootReasonPlaceItself},
		// /private/var/log: files only, not the system's logging folders.
		{"/private/var/log/system.log", true, true, ""},
		{"/private/var/log/sub", true, false, RootReasonNotFile},
		{"/private/var/log/asl", true, false, RootReasonExcluded},
		{"/private/var/log/DiagnosticMessages", true, false, RootReasonExcluded},
		{"/private/var/log/ASL", true, false, RootReasonExcluded},
		{"/private/var/log/asl/x", true, false, RootReasonTooDeep},
		// Applications: a bundle, or a bundle one level down in a folder.
		{"/Applications/Foo.app", true, true, ""},
		{"/Applications/Suite/Bar.app", true, true, ""},
		{"/Applications/Suite/Deep/Baz.app", true, false, RootReasonTooDeep},
		{"/Applications/Foo.app/Contents", true, false, RootReasonShape},
		{"/Applications/Foo.app/Inner.app", true, false, RootReasonShape},
		{"/Applications/Suite", true, false, RootReasonShape},
		{"/Applications", true, false, RootReasonPlaceItself},
		{"/Applications/Foo.APP/Inner.app", true, false, RootReasonShape},
		{"/Applications/Foo.bundle/Inner.app", true, false, RootReasonShape},
		{"/Applications/.h/Inner.app", true, false, RootReasonShape},
		{"/Applications/.Hidden.app", true, false, RootReasonShape},
		{"/Applications/.Hidden.app", false, true, ""},
		{"/Applications/Pack/Inner.app", true, false, RootReasonShape},
		// Launch items: one plist, not Apple's.
		{"/Library/LaunchDaemons/com.vendor.d.plist", true, true, ""},
		{"/Library/LaunchAgents/com.vendor.a.plist", true, true, ""},
		{"/Library/LaunchDaemons/notaplist.txt", true, false, RootReasonShape},
		{"/Library/LaunchDaemons/com.apple.thing.plist", true, false, RootReasonProtected},
		// Helper tools and support folders: named by an app's id.
		{"/Library/PrivilegedHelperTools/com.vendor.helper", true, true, ""},
		{"/Library/PrivilegedHelperTools/helper", true, false, RootReasonShape},
		{"/Library/Application Support/com.vendor.app", true, true, ""},
		{"/Library/Application Support/Vendor", true, false, RootReasonShape},
		{"/Library/Application Support/com.apple.TCC", true, false, RootReasonProtected},
		// The read-only places: read through their readers, never acted on.
		{"/Library/Application Support/com.apple.TCC/TCC.db", true, false, RootReasonReadOnly},
		{"/Library/Application Support/com.apple.TCC/TCC.db", false, true, ""},
		{"/private/var/db/receipts/com.vendor.pkg.plist", true, false, RootReasonReadOnly},
		{"/private/var/db/receipts/com.vendor.pkg.plist", false, true, ""},
		{"/private/var/db/receipts", false, true, ""},
		// Reading a place itself is allowed; acting on it is not.
		{"/Library/Caches", false, true, ""},
		// Outside every place.
		{"/Library/Preferences/x", true, false, RootReasonProtected},
		{"/Library/Fonts/x", true, false, RootReasonNotAllowed},
		{"/opt/x", true, false, RootReasonNotAllowed},
		{"/", true, false, RootReasonProtected},
		{"/Library", true, false, RootReasonProtected},
	} {
		want(t, c, tc.act, tc.path, tc.ok, tc.reason)
	}
}

func TestRootCheckNeedsAnAbsoluteCleanPath(t *testing.T) {
	f := newFixture(t)
	f.dir("/Library/Caches/x")
	c := f.checker(func(string) (bool, error) { return false, nil })
	want(t, c, true, "Library/Caches/x", false, RootReasonNotAbsolute)
	want(t, c, true, "", false, RootReasonNotAbsolute)
	for _, p := range []string{
		"/Library/Caches/x/", "/Library/Caches//x", "/Library/Caches/./x", "/Library/Caches/x/.",
		"/Library/Caches/x/..", "/Library/Caches/../Caches/x", "/Library/Caches/x\x00", "/Library/Caches/../../Users/someone",
		"/Library/Caches/../../System/Library", "/Library/Caches/../Keychains/login.keychain-db",
	} {
		want(t, c, true, p, false, RootReasonNotClean)
		want(t, c, false, p, false, RootReasonNotClean)
	}
}

// A path that reaches a protected place by a trailing component, by case or by
// a link is refused, and protected wins over the allow-list.
func TestRootProtectedListPathClasses(t *testing.T) {
	f := newFixture(t)
	c := f.checker(func(string) (bool, error) { return false, nil })
	for _, p := range []string{
		"/System", "/System/Library/Caches/x", "/System/Volumes/Data/Library/Caches/x",
		"/usr", "/usr/bin/x", "/usr/lib/x", "/bin/ls", "/sbin/x",
		"/private/var/db", "/private/var/db/dslocal/x", "/Library/Apple/x",
		"/Library/Keychains/x", "/Library/Security/x", "/Library/Preferences/x", "/Library/Managed Preferences/x",
		"/private/etc/passwd", "/etc/hosts", "/private/var/vm/sleepimage", "/private/var/protected/x",
		"/private/var/folders/zz/x", "/var/folders/zz/x", "/var/db/x", "/var/vm/x",
		"/Library/Extensions/x.kext", "/Library/SystemExtensions/x", "/Library/Filesystems/x", "/Library/StagedExtensions/x",
		"/Users", "/Users/someone", "/Users/someone/Library/Caches/x", "/Users/Shared", "/Users/Shared/x",
		"/Volumes", "/Volumes/Other/x", "/Volumes/Time Machine Backups/Backups.backupdb/x", "/.MobileBackups/x", "/Backups.backupdb/x",
	} {
		want(t, c, true, p, false, RootReasonProtected)
		want(t, c, false, p, false, RootReasonProtected)
	}
	// The exceptions of the list are only for reading, and only the receipts.
	want(t, c, false, "/private/var/db/receipts/x.plist", true, "")
	want(t, c, false, "/var/db/receipts/x.plist", false, RootReasonProtected)
	want(t, c, false, "/private/var/db/dslocal", false, RootReasonProtected)
	want(t, c, true, "/usr/local/bin/x", false, RootReasonNotAllowed)
	// A path that contains a protected path is protected too.
	for _, p := range []string{"/Library", "/private", "/private/var", "/private/var/db"} {
		want(t, c, true, p, false, RootReasonProtected)
	}
	// Case: the volume may be case-insensitive, so the protected list is
	// compared without regard to case or Unicode spelling.
	for _, p := range []string{
		"/system/Library/x", "/SYSTEM/library/x", "/USR/bin/x", "/library/keychains/x", "/LIBRARY/KEYCHAINS",
		"/Library/APPLE/x", "/users/someone", "/USERS/SHARED/x", "/Private/VAR/DB/x", "/library/preferences/x",
		"/Volumes/x", "/VOLUMES/x",
	} {
		want(t, c, true, p, false, RootReasonProtected)
	}
	// The allow-list is not folded: a different spelling of a place is not it.
	for _, p := range []string{"/library/caches/x", "/LIBRARY/CACHES/x", "/Library/caches/x", "/applications/Foo.app"} {
		want(t, c, true, p, false, RootReasonNotAllowed)
	}
}

// Protected inside allowed: a protected path under a place, whatever the
// place allows, is refused and the neighbours stay allowed.
func TestRootProtectedBeatsAllowed(t *testing.T) {
	f := newFixture(t)
	f.dir("/Library/Caches/Secret/inner")
	f.dir("/Library/Caches/Other")
	places := []RootPlace{{Path: "/Library/Caches", MinDepth: 1, MaxDepth: 3, Shape: RootShapeAny}}
	prot := []RootProtect{{Path: "/Library/Caches/Secret"}, {Path: "/Library/Caches/Vault", Except: []string{"/Library/Caches/Vault/open"}}}
	c, err := newRootChecker(places, prot, f.root, func(string) (bool, error) { return false, nil })
	if err != nil {
		t.Fatal(err)
	}
	want(t, c, true, "/Library/Caches/Other", true, "")
	want(t, c, true, "/Library/Caches/Secret", false, RootReasonProtected)
	want(t, c, true, "/Library/Caches/Secret/inner", false, RootReasonProtected)
	want(t, c, true, "/Library/Caches/secret/inner", false, RootReasonProtected)
	want(t, c, true, "/Library/Caches/Vault", false, RootReasonProtected)
	want(t, c, true, "/Library/Caches/Vault/open/x", true, "")
	want(t, c, true, "/Library/Caches/Vault/closed/x", false, RootReasonProtected)
	// The real data: the privacy database sits in an allowed place and stays
	// untouched, as does its whole folder.
	rc := f.checker(func(string) (bool, error) { return false, nil })
	want(t, rc, true, "/Library/Application Support/com.apple.TCC", false, RootReasonProtected)
	want(t, rc, true, "/Library/Application Support/com.apple.TCC/TCC.db", false, RootReasonReadOnly)
	want(t, rc, true, "/Library/Application Support", false, RootReasonReadOnly)
}

// A link in a folder above the item moves the path: it is refused, whether
// the link stays inside the system root or leaves it.
func TestRootLinkInParent(t *testing.T) {
	f := newFixture(t)
	f.dir("/Users/someone/Library/Caches/x")
	f.dir("/Library/Logs/real")
	// The place itself is a link to a folder elsewhere below the system root.
	f.link("/Library/Caches", filepath.Join(f.root, "Users/someone/Library/Caches"))
	f.dir("/Applications/Real")
	f.link("/Applications/Suite", "Real")
	f.dir("/elsewhere/Foo.app")
	f.link("/Applications/Out", "../elsewhere")
	c := f.checker(func(string) (bool, error) { return false, nil })
	want(t, c, true, "/Library/Caches/x", false, RootReasonLink)
	want(t, c, true, "/Applications/Suite/Foo.app", false, RootReasonLink)
	want(t, c, true, "/Applications/Out/Foo.app", false, RootReasonLink)

	g := newFixture(t)
	g.dir("/Library/Logs/real")
	g.dir("/Library/Elsewhere/x")
	g.link("/Library/Caches", "Logs") // inside the root, to another place
	gc := g.checker(func(string) (bool, error) { return false, nil })
	want(t, gc, true, "/Library/Caches/real", false, RootReasonLink)

	// A link as the item itself is acted on as a link, never followed.
	h := newFixture(t)
	h.dir("/Library/Caches")
	h.link("/Library/Caches/ln", "/Users")
	hc := h.checker(func(string) (bool, error) { return false, nil })
	want(t, hc, true, "/Library/Caches/ln", true, "")
	// ... except in a place of files only.
	h.dir("/private/var/log")
	h.link("/private/var/log/ln", "/etc/hosts")
	want(t, hc, true, "/private/var/log/ln", false, RootReasonNotFile)
}

// The restricted flag is asked of the entry and of every folder above it,
// through the seam, with logical paths.
func TestRootRestrictedFlagThroughTheSeam(t *testing.T) {
	f := newFixture(t)
	f.dir("/Library/Caches/x")
	var asked []string
	flagged := map[string]bool{}
	c := f.checker(func(p string) (bool, error) {
		asked = append(asked, p)
		return flagged[p], nil
	})
	want(t, c, true, "/Library/Caches/x", true, "")
	if got := strings.Join(asked, " "); got != "/Library/Caches/x /Library/Caches /Library /" {
		t.Errorf("asked about %q", got)
	}
	for _, p := range []string{"/Library/Caches/x", "/Library/Caches", "/Library", "/"} {
		flagged = map[string]bool{p: true}
		v := c.check("/Library/Caches/x", true)
		if v.Allowed || v.Reason != RootReasonRestricted || v.Detail != p {
			t.Errorf("flag on %s: %+v", p, v)
		}
	}
	// A seam that cannot tell fails closed.
	bad := f.checker(func(string) (bool, error) { return false, errors.New("no") })
	want(t, bad, true, "/Library/Caches/x", false, RootReasonUnresolved)
	// A flag is checked in a read too.
	flagged = map[string]bool{"/Library": true}
	want(t, c, false, "/Library/Caches/x", false, RootReasonRestricted)
}

// With no seam given the flag is read from the file system. A fresh temporary
// folder carries none, so an ordinary path is allowed.
func TestRootRestrictedFlagFromDisk(t *testing.T) {
	f := newFixture(t)
	f.dir("/Library/Caches/x")
	c := f.checker(nil)
	want(t, c, true, "/Library/Caches/x", true, "")
	if r, err := c.restrictedOnDisk("/Library/Caches/missing"); r || err != nil {
		t.Errorf("a missing entry: %v %v", r, err)
	}
}

// The public constructor uses the system root of the build and the lists of
// this package.
func TestRootCheckerDefaults(t *testing.T) {
	c, err := NewRootChecker()
	if err != nil {
		t.Skip("no system root in this build:", err)
	}
	if len(c.places) != len(rootPlaces) || len(c.protected) != len(rootProtectedList) {
		t.Error("the checker does not hold the package lists")
	}
}

// A file with more than one name is refused, so that a link made by
// any user in a shared folder cannot get a system file handed over; so is an
// item on another device than its place.
func TestRootRefusesHardLinksAndOtherDevices(t *testing.T) {
	f := newFixture(t)
	f.file("/Library/Caches/one")
	f.file("/elsewhere/target")
	if err := os.Link(filepath.Join(f.root, "elsewhere/target"), filepath.Join(f.root, "Library/Caches/linked")); err != nil {
		t.Fatal(err)
	}
	f.dir("/Library/Caches/folder/inner")
	f.dir("/Applications/Suite/Bar.app")
	f.file("/private/var/log/a.log")
	if err := os.Link(filepath.Join(f.root, "private/var/log/a.log"), filepath.Join(f.root, "private/var/log/b.log")); err != nil {
		t.Fatal(err)
	}
	c := f.checker(func(string) (bool, error) { return false, nil })
	want(t, c, true, "/Library/Caches/one", true, "")
	want(t, c, true, "/Library/Caches/linked", false, RootReasonHardLink)
	want(t, c, true, "/private/var/log/b.log", false, RootReasonHardLink)
	// A folder has links of its own (one for each subfolder): fine.
	want(t, c, true, "/Library/Caches/folder", true, "")
	// A read does not mind a second name.
	want(t, c, false, "/Library/Caches/linked", true, "")

	// Another device: the same tree, with the device of one entry changed
	// through the checker's stat function.
	real := c.lstat
	for _, tc := range []struct{ path, other string }{
		{"/Library/Caches/one", "/Library/Caches/one"},
		{"/Applications/Suite/Bar.app", "/Applications/Suite"},
		{"/Applications/Suite/Bar.app", "/Applications/Suite/Bar.app"},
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
	// The place on another device than the item reads the same way.
	c.lstat = func(p string) (rootStat, error) {
		st, err := real(p)
		if p == c.physical("/Library/Caches") {
			st.dev++
		}
		return st, err
	}
	want(t, c, true, "/Library/Caches/one", false, RootReasonOtherDevice)
	// A stat that fails for another reason refuses.
	c.lstat = func(p string) (rootStat, error) {
		if p == c.physical("/Library/Caches/one") {
			return rootStat{}, errors.New("io")
		}
		return real(p)
	}
	want(t, c, true, "/Library/Caches/one", false, RootReasonUnresolved)
}

// Names that differ only in Unicode spelling, and the link names
// of /var and /tmp.
func TestRootUnicodeAndLinkNames(t *testing.T) {
	f := newFixture(t)
	f.dir("/Library/Caches/x")
	c := f.checker(func(string) (bool, error) { return false, nil })
	// A protected name written with a precomposed letter is the same name as
	// one written with a combining accent, as the file system sees them.
	places := []RootPlace{{Path: "/Library/Caches", MinDepth: 1, MaxDepth: 2, Shape: RootShapeAny}}
	uc, err := newRootChecker(places, []RootProtect{{Path: "/Library/Caches/Café"}}, f.root, func(string) (bool, error) { return false, nil })
	if err != nil {
		t.Fatal(err)
	}
	want(t, uc, true, "/Library/Caches/Café/x", false, RootReasonProtected)
	want(t, uc, true, "/Library/Caches/Café/x", false, RootReasonProtected)
	want(t, uc, true, "/Library/Caches/CAFÉ", false, RootReasonProtected)
	want(t, uc, true, "/Library/Caches/Cafe", true, "")
	// The allow-list is exact: an NFD spelling of a place is not the place.
	want(t, c, true, "/Library/Cacheś/x", false, RootReasonNotAllowed)
	// /var, /tmp and their contents are protected as a whole; nothing in them
	// is an allow-list place.
	for _, p := range []string{"/var/log/x", "/var/log", "/var/root/x", "/tmp/x", "/var/db/receipts/x", "/private/tmp/x", "/private/var/root/x"} {
		want(t, c, true, p, false, RootReasonProtected)
	}
}

// Folders protected as a whole, and Preen's own places.
func TestRootProtectedWholeFoldersAndPreenPlaces(t *testing.T) {
	f := newFixture(t)
	c := f.checker(func(string) (bool, error) { return false, nil })
	for _, p := range []string{
		"/private", "/private/x", "/private/var", "/private/var/other", "/private/var/root", "/private/var/root/Library/Application Support/preen/helper-floor",
		"/var", "/var/root/Library", "/tmp", "/tmp/x", "/cores/core.1", "/Network/x", "/net/x", "/home/x",
		"/Applications/Preen.app", "/Applications/Preen.app/Contents", "/applications/preen.app",
		"/Library/Application Support/dev.koushamad.preen", "/Library/Application Support/dev.koushamad.preen.helper",
		"/Library/Application Support/dev.koushamad.preen/x", "/library/application support/DEV.KOUSHAMAD.PREEN.x",
	} {
		want(t, c, true, p, false, RootReasonProtected)
		want(t, c, false, p, false, RootReasonProtected)
	}
	// The exceptions: the system logs are an allow-list place, the receipts
	// are read, and a neighbour of Preen's folders is an ordinary entry.
	want(t, c, true, "/private/var/log/system.log", true, "")
	want(t, c, false, "/private/var/db/receipts/x.plist", true, "")
	want(t, c, true, "/private/var/db/receipts/x.plist", false, RootReasonReadOnly)
	want(t, c, true, "/Library/Application Support/dev.someonemad.other", true, "")
	want(t, c, true, "/Library/Application Support/com.vendor.dev.koushamad.preen", true, "")
}
