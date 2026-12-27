//go:build preentest

package paths

import (
	"os"
	"path/filepath"
	"testing"
)

func pluginHome(t *testing.T) string {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(SetRootForTest(home))
	return home
}

func pluginDir(t *testing.T, p string) string {
	t.Helper()
	if err := os.MkdirAll(p, 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestPluginEveryFolderWithEverySuffix(t *testing.T) {
	home := pluginHome(t)
	n := 0
	for _, f := range PluginFolders() {
		for _, s := range f.Suffixes {
			n++
			p := pluginDir(t, filepath.Join(home, "Library", f.Folder, "A"+s))
			if v := CheckPlugin(p, home); !v.Allowed {
				t.Errorf("%s: %+v", p, v)
			}
		}
	}
	if n != 9 {
		t.Errorf("%d folder and suffix pairs", n)
	}
}

func TestPluginRefused(t *testing.T) {
	home := pluginHome(t)
	lib := filepath.Join(home, "Library")
	outside := pluginDir(t, filepath.Join(home, "elsewhere/Real.prefPane"))
	pluginDir(t, filepath.Join(lib, "PreferencePanes/Deep/A.prefPane"))
	for _, p := range []string{
		pluginDir(t, filepath.Join(lib, "PreferencePanes/A.plugin")),
		pluginDir(t, filepath.Join(lib, "Spotlight/A.prefPane")),
		pluginDir(t, filepath.Join(lib, "Other/A.prefPane")),
		filepath.Join(lib, "PreferencePanes/Deep/A.prefPane"),
		pluginDir(t, filepath.Join(lib, "PreferencePanes/.hidden.prefPane")),
		pluginDir(t, filepath.Join(lib, "PreferencePanes/.prefPane")),
		pluginDir(t, filepath.Join(lib, "PreferencePanes/a\nb.prefPane")),
		filepath.Join(lib, "PreferencePanes"),
		filepath.Join(lib, "PreferencePanes/gone.prefPane"),
		outside,
	} {
		if v := CheckPlugin(p, home); v.Allowed {
			t.Errorf("allowed %q", p)
		}
	}
	file := filepath.Join(lib, "PreferencePanes/File.prefPane")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(lib, "PreferencePanes/Link.prefPane")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	// A folder of the table that is itself a link.
	real := pluginDir(t, filepath.Join(home, "elsewhere/q"))
	pluginDir(t, filepath.Join(real, "A.qlgenerator"))
	if err := os.Symlink(real, filepath.Join(lib, "QuickLook")); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{file, link, filepath.Join(lib, "QuickLook/A.qlgenerator")} {
		if v := CheckPlugin(p, home); v.Allowed {
			t.Errorf("allowed %q", p)
		}
	}
	upper := pluginDir(t, filepath.Join(lib, "PreferencePanes/B.PREFPANE"))
	if v := CheckPlugin(upper, home); !v.Allowed {
		t.Errorf("other letter case: %+v", v)
	}
	if v := CheckPlugin(upper, filepath.Join(home, "elsewhere")); v.Allowed {
		t.Error("allowed below another home")
	}
}
