//go:build preentest

package scanner

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gitlab.com/koushamad/preen/core/apps"
	"gitlab.com/koushamad/preen/core/paths"
)

// Safari, reached through a link into the cryptex, and every app of
// /System/Applications and its Utilities folder get the reason macos, with its
// plain text, ahead of every other reason. None is offered as an item.
func TestMacOSReasonForSystemAppsAndSafari(t *testing.T) {
	f := newAppsFix(t)
	sysBase, err := paths.SystemRoot()
	if err != nil {
		t.Fatal(err)
	}
	sysBase, err = filepath.EvalSymlinks(sysBase)
	if err != nil {
		t.Fatal(err)
	}
	f.app(f.sys, "Calculator", "com.apple.calculator")
	f.app(f.sys, "Mail", "com.apple.mail")
	f.app(filepath.Join(f.sys, "Utilities"), "Terminal", "com.apple.Terminal")
	safari := f.app(filepath.Join(sysBase, "System/Cryptexes/App/System/Applications"), "Safari", "com.apple.Safari")
	if err := os.Symlink(safari, filepath.Join(f.root, "Safari.app")); err != nil {
		t.Fatal(err)
	}
	f.app("", "Mine", "com.acme.mine")

	ix, err := apps.Build(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, a := range ix.Apps() {
		got, by := bundleBlock(a, false, "")
		if a.System || a.FromLink {
			seen[a.Name] = true
			if got != BlockedMacOS || by != "macOS keeps this app. It cannot be removed." {
				t.Errorf("%s: %q (%q)", a.Name, got, by)
			}
			if a.Offered() {
				t.Errorf("%s is offered", a.Name)
			}
			continue
		}
		if got != "" {
			t.Errorf("%s: blocked %q", a.Name, got)
		}
	}
	for _, n := range []string{"Calculator", "Mail", "Terminal", "Safari"} {
		if !seen[n] {
			t.Errorf("%s was not in the index as a protected app", n)
		}
	}
	bs := bundles(f.scan())
	for _, n := range []string{"Calculator.app", "Mail.app", "Terminal.app", "Safari.app"} {
		if _, ok := bs[n]; ok {
			t.Errorf("%s is offered as an item", n)
		}
	}
	if b, ok := bs["Mine.app"]; !ok || b.Blocked != "" {
		t.Errorf("an ordinary app: %+v", b)
	}
}

// A bundle of /Applications that carries the restricted flag, or sits in a
// folder that does, or sits on another volume than the Data volume, is listed
// blocked as macos, never ticked, and macos wins over the Apple id reason.
func TestMacOSReasonForARestrictedBundleInApplications(t *testing.T) {
	f := newAppsFix(t)
	flagged := f.app("", "Flagged", "com.acme.flagged")
	f.app("", "AppleFlagged", "com.apple.flagged")
	suite := filepath.Join(f.root, "Suite")
	f.app(suite, "Inner", "com.acme.inner")
	f.app(suite, "PrebootApp", "com.acme.preboot")
	f.app("", "Free", "com.acme.free")
	t.Cleanup(apps.SetFileFlagsForTest(func(p string) (uint32, error) {
		if p == flagged || p == filepath.Join(f.root, "AppleFlagged.app") || p == suite {
			return apps.RestrictedFlagForTest, nil
		}
		return 0, nil
	}))
	root, err := paths.SystemRoot()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(apps.SetVolumeForTest(func(p string) (apps.VolumeInfo, error) {
		switch p {
		case root:
			return apps.VolumeInfo{ID: "system", Mount: "/"}, nil
		case filepath.Join(suite, "PrebootApp.app"):
			return apps.VolumeInfo{ID: "preboot", Mount: "/System/Volumes/Preboot"}, nil
		}
		return apps.VolumeInfo{ID: "data", Mount: "/System/Volumes/Data"}, nil
	}))
	bs := bundles(f.scan())
	for _, n := range []string{"Flagged.app", "AppleFlagged.app", "Inner.app", "PrebootApp.app"} {
		b, ok := bs[n]
		if !ok {
			t.Errorf("%s is not listed", n)
			continue
		}
		if b.Blocked != BlockedMacOS || !strings.Contains(b.BlockedBy, "macOS keeps this app") || b.AppDefault || b.Preselected || b.ViaFinder {
			t.Errorf("%s: blocked %q by %q default %v preselected %v via %v", n, b.Blocked, b.BlockedBy, b.AppDefault, b.Preselected, b.ViaFinder)
		}
	}
	if b := bs["Free.app"]; b.Blocked != "" {
		t.Errorf("an ordinary app is blocked %q", b.Blocked)
	}
}

// macos comes before every other reason of the table.
func TestMacOSReasonComesFirst(t *testing.T) {
	cases := []apps.App{
		{MacOS: true},
		{MacOS: true, BundleID: "com.apple.x"},
		{MacOS: true, BundleID: apps.PreenID, HasDaemon: true, SystemExtension: true},
		{MacOS: true, BundleID: "com.acme.x", OwnedByUser: true, ParentWritable: true},
	}
	for i, a := range cases {
		if got, by := bundleBlock(a, true, ""); got != BlockedMacOS || by != apps.MacOSText {
			t.Errorf("case %d: %q (%q)", i, got, by)
		}
	}
	if got, _ := bundleBlock(apps.App{BundleID: "com.acme.x", OwnedByUser: true, ParentWritable: true}, false, ""); got != "" {
		t.Errorf("an ordinary app: %q", got)
	}
}

// An app on an external volume is not macos: it keeps the reason it had
// before, other-device, while an app on the system volume or on the cryptex
// volume is macos.
func TestMacOSVolumeRuleLeavesOtherDeviceForExternalVolumes(t *testing.T) {
	f := newAppsFix(t)
	ext := f.app("", "External", "com.acme.external")
	sysv := f.app("", "OnSystem", "com.acme.onsystem")
	cry := f.app("", "OnCryptex", "com.acme.oncryptex")
	root, err := paths.SystemRoot()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(apps.SetVolumeForTest(func(p string) (apps.VolumeInfo, error) {
		switch p {
		case root:
			return apps.VolumeInfo{ID: "system", Mount: "/"}, nil
		case ext:
			return apps.VolumeInfo{ID: "ext", Mount: "/Volumes/Backup"}, nil
		case sysv:
			return apps.VolumeInfo{ID: "system", Mount: "/"}, nil
		case cry:
			return apps.VolumeInfo{ID: "preboot", Mount: "/System/Volumes/Preboot"}, nil
		}
		return apps.VolumeInfo{ID: "data", Mount: "/System/Volumes/Data"}, nil
	}))
	ix, err := apps.Build(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range ix.Apps() {
		got, _ := bundleBlock(a, true, "")
		switch a.Path {
		case ext:
			if a.MacOS || got != BlockedOtherDevice {
				t.Errorf("external: macos %v, reason %q", a.MacOS, got)
			}
		case sysv, cry:
			if !a.MacOS || got != BlockedMacOS {
				t.Errorf("%s: macos %v, reason %q", a.Name, a.MacOS, got)
			}
		}
	}
}
