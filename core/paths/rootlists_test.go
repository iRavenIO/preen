package paths

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// The lists are data; these tests state exactly what the design says they hold,
// so that a row added or changed in the code fails here until the design and
// this table say so too.
func TestRootAllowListMatchesTheDesign(t *testing.T) {
	want := []RootPlace{
		{Path: "/Library/Caches", MinDepth: 1, MaxDepth: 1, Shape: RootShapeAny},
		{Path: "/Library/Logs", MinDepth: 1, MaxDepth: 1, Shape: RootShapeAny},
		{Path: "/Library/Logs/DiagnosticReports", MinDepth: 1, MaxDepth: 1, Shape: RootShapeAny},
		{Path: "/private/var/log", MinDepth: 1, MaxDepth: 1, Shape: RootShapeAny, Exclude: []string{"asl", "DiagnosticMessages"}, OnlyFiles: true},
		{Path: "/Applications", MinDepth: 1, MaxDepth: 2, Shape: RootShapeApp},
		{Path: "/Library/LaunchDaemons", MinDepth: 1, MaxDepth: 1, Shape: RootShapePlist, OnlyFiles: true},
		{Path: "/Library/LaunchAgents", MinDepth: 1, MaxDepth: 1, Shape: RootShapePlist, OnlyFiles: true},
		{Path: "/Library/PrivilegedHelperTools", MinDepth: 1, MaxDepth: 1, Shape: RootShapeID},
		{Path: "/Library/Application Support", MinDepth: 1, MaxDepth: 1, Shape: RootShapeID},
		{Path: "/Library/Application Support/com.apple.TCC/TCC.db", ReadOnly: true},
		{Path: "/private/var/db/receipts", MinDepth: 1, MaxDepth: 1, Shape: RootShapeAny, ReadOnly: true},
	}
	if got := RootPlaces(); !reflect.DeepEqual(got, want) {
		t.Errorf("the allow-list differs from the design:\n got  %+v\n want %+v", got, want)
	}
}

func TestRootProtectedListMatchesTheDesign(t *testing.T) {
	want := []RootProtect{
		{Path: "/System"},
		{Path: "/usr", Except: []string{"/usr/local"}},
		{Path: "/bin"},
		{Path: "/sbin"},
		{Path: "/private/var/db", Except: []string{"/private/var/db/receipts"}},
		{Path: "/Library/Apple"},
		{Path: "/Library/Keychains"},
		{Path: "/Library/Security"},
		{Path: "/Library/Preferences"},
		{Path: "/Library/Managed Preferences"},
		{Path: "/private/etc"},
		{Path: "/private/var/vm"},
		{Path: "/private/var/protected"},
		{Path: "/private/var/folders"},
		{Path: "/Library/Extensions"},
		{Path: "/Library/SystemExtensions"},
		{Path: "/Library/Filesystems"},
		{Path: "/Library/StagedExtensions"},
		{Path: "/Users"},
		{Path: "/Users/Shared"},
		{Path: "/Volumes"},
		{Path: "/.MobileBackups"},
		{Path: "/.MobileBackups.trash"},
		{Path: "/Backups.backupdb"},
		{Path: "/private", Except: []string{"/private/var/log", "/private/var/db/receipts"}},
		{Path: "/private/var/root"},
		{Path: "/etc"},
		{Path: "/var"},
		{Path: "/var/root"},
		{Path: "/tmp"},
		{Path: "/cores"},
		{Path: "/Network"},
		{Path: "/net"},
		{Path: "/home"},
		{Path: "/Applications/Preen.app"},
		{Path: "/Library/Application Support/dev.koushamad.preen", Prefix: true},
		{Path: "/Library/LaunchDaemons/dev.koushamad.preen", Prefix: true},
		{Path: "/Library/LaunchAgents/dev.koushamad.preen", Prefix: true},
		{Path: "/Library/PrivilegedHelperTools/dev.koushamad.preen", Prefix: true},
		// Part 8, 6.4.3.
		{Path: "/Library/Application Support/com.apple.", Prefix: true, Except: []string{"/Library/Application Support/com.apple.TCC/TCC.db"}},
		{Path: "/Library/LaunchDaemons/com.apple.", Prefix: true},
		{Path: "/Library/LaunchAgents/com.apple.", Prefix: true},
		{Path: "/Library/PrivilegedHelperTools/com.apple.", Prefix: true},
		{Path: "/Library/Application Support/Apple"},
		{Path: "/Library/Application Support/com.apple.TCC", Except: []string{"/Library/Application Support/com.apple.TCC/TCC.db"}},
		{Path: "/Applications/Safari.app"},
	}
	if got := RootProtectedList(); !reflect.DeepEqual(got, want) {
		t.Errorf("the protected list differs from the design:\n got  %+v\n want %+v", got, want)
	}
}

// Every path in either list is absolute and clean, and the lists agree with
// each other: no place that may be acted on is protected or sits inside a
// protected folder, unless the row excepts exactly that place; the read-only
// places are excepted from the folders that hold them.
func TestRootListsAreConsistent(t *testing.T) {
	for _, p := range RootPlaces() {
		if !filepath.IsAbs(p.Path) || !isClean(p.Path) {
			t.Errorf("place %q is not absolute and clean", p.Path)
		}
		for _, pr := range RootProtectedList() {
			// A place holds items; a row below it does not protect the place.
			if rel := protectRelation(p.Path, pr); rel == None || rel == Contains {
				continue
			}
			excepted, exactly := false, false
			for _, ex := range pr.Except {
				if r := Relate(p.Path, ex); r == Equal || r == Inside {
					excepted = true
				}
				if ex == p.Path {
					exactly = true
				}
			}
			switch {
			case !excepted:
				t.Errorf("place %s meets protected %s", p.Path, pr.Path)
			case !p.ReadOnly && !exactly:
				t.Errorf("place %s is excepted from %s without being named", p.Path, pr.Path)
			}
		}
	}
	for _, pr := range RootProtectedList() {
		if !filepath.IsAbs(pr.Path) || !isClean(pr.Path) {
			t.Errorf("protected %q is not absolute and clean", pr.Path)
		}
		for _, ex := range pr.Except {
			if r := protectRelation(ex, pr); r != Inside {
				t.Errorf("%s: exception %s is not inside it", pr.Path, ex)
			}
		}
	}
}

func TestRootListCopiesAreIndependent(t *testing.T) {
	a := RootPlaces()
	a[0].Path = "/changed"
	a[3].Exclude[0] = "changed"
	if RootPlaces()[0].Path == "/changed" || RootPlaces()[3].Exclude[0] == "changed" {
		t.Error("RootPlaces shares memory with the list")
	}
	b := RootProtectedList()
	b[0].Path = "/changed"
	b[1].Except[0] = "changed"
	if RootProtectedList()[0].Path == "/changed" || RootProtectedList()[1].Except[0] == "changed" {
		t.Error("RootProtectedList shares memory with the list")
	}
}

func TestRootShapes(t *testing.T) {
	for _, tc := range []struct {
		shape RootShape
		name  string
		ok    bool
	}{
		{RootShapeApp, "Foo.app", true}, {RootShapeApp, ".app", false}, {RootShapeApp, "Foo.App", false}, {RootShapeApp, "Foo", false},
		{RootShapePlist, "com.vendor.x.plist", true}, {RootShapePlist, "com.apple.x.plist", false}, {RootShapePlist, "x.txt", false},
		{RootShapeID, "com.vendor.app", true}, {RootShapeID, "vendor.app", false}, {RootShapeID, "com.Apple.x", false},
		{RootShapeID, "com.vendor.app.helper", true}, {RootShapeID, "com..app", false}, {RootShapeID, "com.v endor.app", false},
		{RootShapeAny, "anything", true}, {RootShape("bogus"), "x", false},
	} {
		if got := rootShapeOK(tc.shape, tc.name); got != tc.ok {
			t.Errorf("shape %s of %q = %v", tc.shape, tc.name, got)
		}
	}
	for _, n := range []string{"", "a\x00b", "a/b", "a\nb", "\xff", strings.Repeat("a", 256)} {
		if rootNameOK(n) {
			t.Errorf("name %q passes", n)
		}
	}
}
