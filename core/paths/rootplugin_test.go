//go:build preentest

package paths

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRootCheckPlugin(t *testing.T) {
	sys, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(SetSystemRootForTest(sys))
	mk := func(p string) {
		if err := os.MkdirAll(filepath.Join(sys, p), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range PluginFolders() {
		for _, s := range f.Suffixes {
			mk("Library/" + f.Folder + "/A" + s)
		}
	}
	c, err := NewRootChecker()
	if err != nil {
		t.Fatal(err)
	}
	uid := uint32(os.Getuid())
	allowed := func(p string) bool { return c.CheckPlugin(p, uid).Allowed }
	for _, f := range PluginFolders() {
		for _, s := range f.Suffixes {
			p := "/Library/" + f.Folder + "/A" + s
			if !allowed(p) || c.CheckAct(p).Allowed {
				t.Errorf("%s: plug-in %v, place %v", p, c.CheckPlugin(p, uid), c.CheckAct(p))
			}
		}
		if allowed("/Library/" + f.Folder) {
			t.Errorf("the folder %s itself", f.Folder)
		}
	}
	mk("Library/Spotlight/d/B.mdimporter")
	if err := os.WriteFile(filepath.Join(sys, "Library/Spotlight/F.mdimporter"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("A.mdimporter", filepath.Join(sys, "Library/Spotlight/L.mdimporter")); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"/Library/Spotlight/d/B.mdimporter", "/Library/Spotlight/F.mdimporter",
		"/Library/Spotlight/L.mdimporter", "/Library/Spotlight/A.plugin", "/Library/Spotlight/../Spotlight/A.mdimporter",
		"Library/Spotlight/A.mdimporter", "/Users/x/Library/Spotlight/A.mdimporter", "/System/Library/Spotlight/A.mdimporter"} {
		if allowed(p) {
			t.Errorf("%s is allowed", p)
		}
	}
	// Another account's, by what the file system says.
	real := c.lstat
	c.lstat = func(p string) (rootStat, error) {
		st, err := real(p)
		if filepath.Ext(p) == ".mdimporter" {
			st.uid = uid + 1
		}
		return st, err
	}
	if allowed("/Library/Spotlight/A.mdimporter") {
		t.Error("another account's plug-in is allowed")
	}
	c.lstat = real
	for _, d := range []string{"Library", "Library/Audio/Plug-Ins"} {
		os.Chmod(filepath.Join(sys, d), 0o777)
		if allowed("/Library/Audio/Plug-Ins/HAL/A.driver") {
			t.Errorf("allowed below %s that everybody writes", d)
		}
		os.Chmod(filepath.Join(sys, d), 0o755)
	}
	mk("elsewhere/HAL/A.driver")
	os.RemoveAll(filepath.Join(sys, "Library/Audio/Plug-Ins/HAL"))
	os.Symlink(filepath.Join(sys, "elsewhere/HAL"), filepath.Join(sys, "Library/Audio/Plug-Ins/HAL"))
	if allowed("/Library/Audio/Plug-Ins/HAL/A.driver") {
		t.Error("allowed through a link")
	}
}
