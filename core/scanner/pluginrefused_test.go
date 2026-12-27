//go:build preentest

package scanner

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/codesig"
	"github.com/iRavenIO/preen/core/paths"
)

// Every plug-in of /Library that is never removed is a row with its reason.
func TestSystemPluginsThatAreRefusedAreRows(t *testing.T) {
	home := fakeHome(t)
	sys, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(paths.SetSystemRootForTest(sys))
	lib := filepath.Join(sys, "Library")
	apple := func(rel string) {
		makePlugin(t, sys, rel, "com.apple.thing", "n")
	}
	apple("Spotlight/Broken.mdimporter")
	apple("Spotlight/AdHoc.mdimporter")
	apple("Spotlight/None.mdimporter")
	apple("Spotlight/Stale.mdimporter")
	apple("Spotlight/Dev.mdimporter")
	apple("Spotlight/Store.mdimporter")
	makePlugin(t, sys, "Spotlight/Signed.mdimporter", "org.x", "n")
	makePlugin(t, sys, "Audio/Plug-Ins/VST3/Open.vst3", "org.x", "n")
	makePlugin(t, sys, "QuickLook/Account.qlgenerator", "org.x", "n")
	makePlugin(t, sys, "QuickLook/Person.qlgenerator", "org.x", "n")
	if err := os.Symlink(filepath.Join(lib, "QuickLook/Person.qlgenerator"), filepath.Join(lib, "QuickLook/Link.qlgenerator")); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(lib, "Audio/Plug-Ins/VST3"), 0o777); err != nil {
		t.Fatal(err)
	}
	// In the person's own Library a pretender is not protected by its name.
	makePlugin(t, home, "Spotlight/Mine.mdimporter", "com.apple.thing", "n")

	old := pluginOwner
	t.Cleanup(func() { pluginOwner = old })
	accounts := map[string]uint32{"Account.qlgenerator": 70, "Person.qlgenerator": uint32(os.Getuid()) + 1000}
	inodes := map[uint64]uint32{}
	for n, u := range accounts {
		var st unix.Stat_t
		if err := unix.Lstat(filepath.Join(lib, "QuickLook", n), &st); err != nil {
			t.Fatal(err)
		}
		inodes[st.Ino] = u
	}
	pluginOwner = func(st *unix.Stat_t) uint32 {
		if u, ok := inodes[st.Ino]; ok {
			return u
		}
		return st.Uid
	}

	s := pluginScan(t, pluginSigner{
		"Broken.mdimporter": {Kind: codesig.Broken},
		"AdHoc.mdimporter":  {Kind: codesig.AdHoc, Valid: true},
		"Stale.mdimporter":  {Kind: codesig.DeveloperID},
		"Dev.mdimporter":    {Kind: codesig.DeveloperID, Valid: true},
		"Signed.mdimporter": {Kind: codesig.Apple, Valid: true},
		"Store.mdimporter":  {Kind: codesig.AppStore, Valid: true},
	})
	got := byFolderName(s)
	for n, want := range map[string]string{
		"Broken.mdimporter": BlockedWordsAppleName, "AdHoc.mdimporter": BlockedWordsAppleName,
		"None.mdimporter": BlockedWordsAppleName, "Stale.mdimporter": BlockedWordsAppleName,
		"Signed.mdimporter": BlockedWordsAppleSigned, "Open.vst3": blockedWordsWritable,
		"Account.qlgenerator": blockedWordsAccount, "Link.qlgenerator": blockedWordsLink,
		"Dev.mdimporter": NeedsHelperPlugin,
	} {
		it, ok := got[n]
		if !ok || it.BlockedBy != want || it.Blocked == "" || it.NeedsHelper != (want == NeedsHelperPlugin) {
			t.Errorf("%s: %v %q %q", n, ok, it.Blocked, it.BlockedBy)
		}
	}
	if it := got["Mine.mdimporter"]; it.Blocked != "" {
		t.Errorf("mine: %+v", it)
	}
	if _, ok := got["Store.mdimporter"]; ok {
		t.Error("Apple's own from the App Store is shown")
	}
	if _, ok := got["Person.qlgenerator"]; ok {
		t.Error("another person's plug-in is shown")
	}
	found := false
	for _, n := range s.Notes() {
		found = found || n.Reason == ReasonOtherUser && strings.HasPrefix(n.Detail, "1 plug-in of another user")
	}
	if !found {
		t.Errorf("notes %v", s.Notes())
	}
}

func TestThePersonsLimitDoesNotEndTheLookAtLibrary(t *testing.T) {
	home := fakeHome(t)
	sys, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(paths.SetSystemRootForTest(sys))
	for i := range maxPlugins + 1 {
		makePlugin(t, home, "Spotlight/"+strings.Repeat("a", 1+i%200)+string(rune('a'+i/200))+".mdimporter", "", "")
	}
	makePlugin(t, sys, "QuickLook/Sys.qlgenerator", "", "")
	s := pluginScan(t, pluginSigner{})
	if _, ok := byFolderName(s)["Sys.qlgenerator"]; !ok || len(s.Items()) != maxPlugins+1 {
		t.Errorf("%d items", len(s.Items()))
	}
}
