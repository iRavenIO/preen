//go:build preentest

package apps

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"gitlab.com/koushamad/preen/core/paths"
)

// resolvedSystemRoot is the fake system root with its links resolved, as the
// index names the folders it reads.
func resolvedSystemRoot(t *testing.T) string {
	t.Helper()
	sys, err := paths.SystemRoot()
	if err != nil {
		t.Fatal(err)
	}
	r, err := filepath.EvalSymlinks(sys)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// flagged returns a flags seam that marks every path in the list as restricted.
func flagged(ps ...string) func(string) (uint32, error) {
	return func(p string) (uint32, error) {
		for _, x := range ps {
			if p == x {
				return RestrictedFlagForTest, nil
			}
		}
		return 0, nil
	}
}

// Every app of /System/Applications and its Utilities folder, and Safari
// reached through a link into the cryptex below /System, is protected; an app
// of /Applications is not.
func TestMacOSMarksSystemAppsAndTheCryptexLink(t *testing.T) {
	f := newFake(t)
	sys := resolvedSystemRoot(t)
	var protected []string
	for _, n := range []string{"Calculator", "Mail", "Notes", "Preview"} {
		protected = append(protected, f.app(f.sys, n+".app", "com.apple."+n))
	}
	protected = append(protected, f.app(f.sysU, "Terminal.app", "com.apple.Terminal"))
	safari := f.app(filepath.Join(sys, "System/Cryptexes/App/System/Applications"), "Safari.app", "com.apple.Safari")
	symlink(t, safari, filepath.Join(f.apps, "Safari.app"))
	mine := f.app(f.apps, "Mine.app", "com.example.mine")
	home := f.app(f.user, "Home.app", "com.example.home")
	ix := f.build()
	for _, p := range protected {
		if a := find(t, ix, p); !a.MacOS || a.Offered() {
			t.Errorf("%s: macos %v offered %v", p, a.MacOS, a.Offered())
		}
		// These are macos also through protectedByMacOS alone, as the path
		// rule gives it, not only through the system app folder.
		if !protectedByMacOS(p, "") {
			t.Errorf("%s: the path rule does not protect it", p)
		}
	}
	a := find(t, ix, safari)
	if !a.MacOS || !a.FromLink || a.Offered() {
		t.Errorf("Safari through the link: macos %v link %v offered %v", a.MacOS, a.FromLink, a.Offered())
	}
	for _, p := range []string{mine, home} {
		if a := find(t, ix, p); a.MacOS || !a.Offered() {
			t.Errorf("%s: macos %v offered %v", p, a.MacOS, a.Offered())
		}
	}
}

// A link in an app root whose target is under /System makes the app protected
// even when the target is read through a link in the way, and a name that
// merely starts with "System" does not.
func TestMacOSUnderSystemRule(t *testing.T) {
	f := newFake(t)
	sys, _ := paths.SystemRoot()
	cases := map[string]bool{
		filepath.Join(sys, "System/Applications/A.app"):    true,
		filepath.Join(sys, "system/Applications/A.app"):    true,
		filepath.Join(sys, "System"):                       true,
		filepath.Join(sys, "SystemX/Applications/A.app"):   false,
		filepath.Join(sys, "Applications/System/A.app"):    false,
		filepath.Join(sys, "Applications/A.app"):           false,
		filepath.Join(f.home, "System/Applications/A.app"): false,
	}
	for p, want := range cases {
		if got := underSystem(p); got != want {
			t.Errorf("underSystem(%s) = %v, want %v", strings.TrimPrefix(p, sys), got, want)
		}
	}
}

// The restricted flag on the bundle, on a folder above it, on a folder at the
// top of the way and on the link the app was reached through each protect it.
func TestMacOSRestrictedFlag(t *testing.T) {
	f := newFake(t)
	sys := resolvedSystemRoot(t)
	bundle := f.app(f.apps, "Flagged.app", "com.example.flagged")
	inFolder := f.app(filepath.Join(f.apps, "Suite"), "Inner.app", "com.example.inner")
	plain := f.app(f.apps, "Plain.app", "com.example.plain")
	target := f.app(filepath.Join(f.home, "Elsewhere"), "Linked.app", "com.example.linked")
	link := filepath.Join(f.apps, "Linked.app")
	symlink(t, target, link)
	linkPlain := f.app(filepath.Join(f.home, "Elsewhere"), "Free.app", "com.example.free")
	symlink(t, linkPlain, filepath.Join(f.apps, "Free.app"))

	for name, c := range map[string]struct {
		flags []string
		path  string
		want  bool
	}{
		"none":                  {nil, plain, false},
		"on the bundle":         {[]string{bundle}, bundle, true},
		"on the folder above":   {[]string{filepath.Join(f.apps, "Suite")}, inFolder, true},
		"on the app folder":     {[]string{f.apps}, plain, true},
		"on the system root":    {[]string{sys}, plain, true},
		"on the link":           {[]string{link}, target, true},
		"on the target":         {[]string{target}, target, true},
		"on another sibling":    {[]string{bundle}, plain, false},
		"link not flagged":      {nil, linkPlain, false},
		"the link of the other": {[]string{link}, linkPlain, false},
	} {
		restore := SetFileFlagsForTest(flagged(c.flags...))
		ix := f.build()
		restore()
		if got := find(t, ix, c.path).MacOS; got != c.want {
			t.Errorf("%s: macos %v, want %v", name, got, c.want)
		}
	}
	// Only the flag decides: another flag bit does nothing.
	t.Cleanup(SetFileFlagsForTest(func(string) (uint32, error) { return 0x100000, nil }))
	if find(t, f.build(), plain).MacOS {
		t.Error("a flag other than restricted protects the app")
	}
}

// A path whose flags cannot be read counts as protected: the stricter reading.
func TestMacOSFlagsThatCannotBeReadProtect(t *testing.T) {
	f := newFake(t)
	p := f.app(f.apps, "Plain.app", "com.example.plain")
	t.Cleanup(SetFileFlagsForTest(func(string) (uint32, error) { return 0, errors.New("denied") }))
	if !find(t, f.build(), p).MacOS {
		t.Error("an unreadable flag does not protect")
	}
}

// The volume rule keeps the volumes macOS keeps: the volume of "/" and a volume
// mounted below /System/ besides the Data volume. An external disk, a disk
// image or a network volume is not one, so such an app is not macos (it keeps
// its reason other-device). A volume that cannot be read protects.
func TestMacOSVolume(t *testing.T) {
	f := newFake(t)
	root, err := paths.SystemRoot()
	if err != nil {
		t.Fatal(err)
	}
	app := map[string]string{}
	for _, n := range []string{"OnData", "OnSystem", "OnCryptex", "OnExternal", "OnImage", "OnNetwork", "SameIDAsRoot", "Unreadable", "DataChild"} {
		app[n] = f.app(f.apps, n+".app", "com.example."+strings.ToLower(n))
	}
	infoFor := map[string]VolumeInfo{
		app["OnData"]:       {ID: "data", Mount: "/System/Volumes/Data"},
		app["OnSystem"]:     {ID: "sys", Mount: "/"},
		app["OnCryptex"]:    {ID: "preboot", Mount: "/System/Volumes/Preboot"},
		app["OnExternal"]:   {ID: "ext", Mount: "/Volumes/Backup"},
		app["OnImage"]:      {ID: "img", Mount: "/Volumes/Installer"},
		app["OnNetwork"]:    {ID: "net", Mount: "/Volumes/share"},
		app["SameIDAsRoot"]: {ID: "sys", Mount: "/odd"},
		app["DataChild"]:    {ID: "data2", Mount: "/System/Volumes/Data/Volumes/x"},
	}
	wantMacOS := map[string]bool{"OnSystem": true, "OnCryptex": true, "SameIDAsRoot": true, "Unreadable": true}
	vol := func(rootErr bool) func(string) (VolumeInfo, error) {
		return func(p string) (VolumeInfo, error) {
			if p == root {
				if rootErr {
					return VolumeInfo{}, errors.New("statfs")
				}
				return VolumeInfo{ID: "sys", Mount: "/"}, nil
			}
			if v, ok := infoFor[p]; ok {
				return v, nil
			}
			return VolumeInfo{}, errors.New("statfs")
		}
	}
	restore := SetVolumeForTest(vol(false))
	ix := f.build()
	restore()
	for n, p := range app {
		if got := find(t, ix, p).MacOS; got != wantMacOS[n] {
			t.Errorf("%s: macos %v, want %v", n, got, wantMacOS[n])
		}
	}
	// The volume of the system root cannot be read: no bundle can be told from
	// the volume macOS keeps, so every one is protected.
	restore = SetVolumeForTest(vol(true))
	ix = f.build()
	restore()
	for n, p := range app {
		if got := find(t, ix, p).MacOS; !got {
			t.Errorf("unreadable root, %s: not macos", n)
		}
	}
}

// With no seam set, a test build asks the real disk nothing and protects
// nothing outside /System.
func TestMacOSDefaultsAreQuiet(t *testing.T) {
	f := newFake(t)
	p := f.app(f.apps, "Plain.app", "com.example.plain")
	if find(t, f.build(), p).MacOS {
		t.Error("an ordinary app is protected by default")
	}
}

// The text the person reads.
func TestMacOSText(t *testing.T) {
	if MacOSText != "macOS keeps this app. It cannot be removed." {
		t.Errorf("text: %q", MacOSText)
	}
}
