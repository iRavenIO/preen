//go:build preentest

package apps

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func statOf(t *testing.T, p string) unix.Stat_t {
	t.Helper()
	var st unix.Stat_t
	if err := unix.Stat(p, &st); err != nil {
		t.Fatal(err)
	}
	return st
}

// The verdict for an engine that acts as root walks the chain from the system
// root down by open handles and refuses a link anywhere on the way. In a test
// build the flags and the volume of each handle come from the test seams (keyed
// by the folder's path); the real reads of a handle are proven by
// TestRealHandleReadsOfTheSystemVolume, in the release build.
func TestKeptByMacOSAtWalksTheChainWithTheSeams(t *testing.T) {
	f := newFake(t)
	root := resolvedSystemRoot(t)
	f.app(f.apps, "Plain.app", "com.example.plain")
	f.app(filepath.Join(f.apps, "Suite"), "Inner.app", "com.example.inner")
	f.app(filepath.Join(root, "System/Applications"), "Calc.app", "com.apple.calc")
	suite := filepath.Join(f.apps, "Suite")
	cases := []struct {
		name    string
		flags   []string
		rel     []string
		kept    bool
		wantErr bool
	}{
		{"plain", nil, []string{"Applications", "Plain.app"}, false, false},
		{"flag on the bundle", []string{filepath.Join(f.apps, "Plain.app")}, []string{"Applications", "Plain.app"}, true, false},
		{"flag on a folder", []string{suite}, []string{"Applications", "Suite", "Inner.app"}, true, false},
		{"flag on /Applications", []string{f.apps}, []string{"Applications", "Plain.app"}, true, false},
		{"flag on the root", []string{root}, []string{"Applications", "Plain.app"}, true, false},
		{"under System, in any case", nil, []string{"system", "Applications", "Calc.app"}, true, false},
		{"missing", nil, []string{"Applications", "Nope.app"}, true, true},
	}
	for _, c := range cases {
		restore := SetFileFlagsForTest(flagged(c.flags...))
		kept, err := KeptByMacOSAt(root, c.rel, nil)
		restore()
		if kept != c.kept || (err != nil) != c.wantErr {
			t.Errorf("%s: kept %v err %v, want %v %v", c.name, kept, err, c.kept, c.wantErr)
		}
	}

	// A link on the way is refused: the verdict is "kept" with an error.
	symlink(t, filepath.Join(f.apps, "Suite"), filepath.Join(f.apps, "SuiteLink"))
	if kept, err := KeptByMacOSAt(root, []string{"Applications", "SuiteLink", "Inner.app"}, nil); !kept || err == nil {
		t.Errorf("a link in the chain: kept %v err %v", kept, err)
	}
	// The link itself, reached through, carries the flag.
	link := filepath.Join(f.apps, "Safari.app")
	symlink(t, filepath.Join(f.apps, "Plain.app"), link)
	restore := SetFileFlagsForTest(flagged(link))
	kept, err := KeptByMacOSAt(root, []string{"Applications", "Plain.app"}, []string{"Applications", "Safari.app"})
	restore()
	if !kept || err != nil {
		t.Errorf("a flagged link: kept %v err %v", kept, err)
	}
	if kept, err := KeptByMacOSAt(root, []string{"Applications", "Plain.app"}, []string{"Applications", "Safari.app"}); kept || err != nil {
		t.Errorf("an unflagged link: kept %v err %v", kept, err)
	}
	// Bad input is refused.
	for _, rel := range [][]string{nil, {""}, {"Applications", ".."}, {"a/b"}} {
		if kept, err := KeptByMacOSAt(root, rel, nil); !kept || err == nil {
			t.Errorf("%q: kept %v err %v", rel, kept, err)
		}
	}
}

// The volume of the bundle's handle decides rule 3: the
// system volume and one below /System/ other than the Data volume are kept, an
// external disk is not.
func TestKeptByMacOSAtVolumeRule(t *testing.T) {
	f := newFake(t)
	root := resolvedSystemRoot(t)
	app := f.app(f.apps, "Plain.app", "com.example.plain")
	for name, c := range map[string]struct {
		vol  VolumeInfo
		kept bool
	}{
		"data":     {VolumeInfo{ID: "data", Mount: "/System/Volumes/Data"}, false},
		"system":   {VolumeInfo{ID: "sys", Mount: "/"}, true},
		"same id":  {VolumeInfo{ID: "sysroot", Mount: "/odd"}, true},
		"cryptex":  {VolumeInfo{ID: "pre", Mount: "/System/Volumes/Preboot"}, true},
		"external": {VolumeInfo{ID: "ext", Mount: "/Volumes/Backup"}, false},
		"image":    {VolumeInfo{ID: "img", Mount: "/Volumes/Installer"}, false},
	} {
		restore := SetVolumeForTest(func(p string) (VolumeInfo, error) {
			switch p {
			case root:
				return VolumeInfo{ID: "sysroot", Mount: "/"}, nil
			case app:
				return c.vol, nil
			}
			return VolumeInfo{ID: "data", Mount: "/System/Volumes/Data"}, nil
		})
		kept, err := KeptByMacOSAt(root, []string{"Applications", "Plain.app"}, nil)
		restore()
		if kept != c.kept || err != nil {
			t.Errorf("%s: kept %v err %v, want %v", name, kept, err, c.kept)
		}
	}
}

// The judgement returns the identity of the handle it judged, which is the
// bundle's own device and inode.
func TestJudgeBundleAtReturnsTheJudgedIdentity(t *testing.T) {
	f := newFake(t)
	root := resolvedSystemRoot(t)
	p := f.app(f.apps, "Plain.app", "com.example.plain")
	st := statOf(t, p)
	j, err := JudgeBundleAt(root, []string{"Applications", "Plain.app"}, nil)
	if err != nil || j.Kept || j.Dev != uint64(uint32(st.Dev)) || j.Ino != st.Ino {
		t.Errorf("%+v %v, want dev %d ino %d", j, err, uint32(st.Dev), st.Ino)
	}
	// A bundle swapped for another object is told by the identity.
	// The second bundle is made beside the first, so it cannot take its inode.
	next := f.app(f.apps, "Next.app", "com.example.plain")
	if err := os.RemoveAll(p); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(next, p); err != nil {
		t.Fatal(err)
	}
	j2, err := JudgeBundleAt(root, []string{"Applications", "Plain.app"}, nil)
	if err != nil || j2.Ino == j.Ino && j2.Dev == j.Dev {
		t.Errorf("the swapped bundle has the old identity: %+v %v", j2, err)
	}
}
