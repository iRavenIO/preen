//go:build preentest

package rules

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func allowMyFiles(t *testing.T) {
	t.Helper()
	me := uint32(os.Getuid())
	t.Cleanup(SetOwnerCheckForTest(func(uid uint32) bool { return uid == me || uid == 0 }))
}

func TestLoadXProtectFromTempDir(t *testing.T) {
	allowMyFiles(t)
	set, st, err := LoadXProtect(fixtureDir(t))
	if err != nil {
		t.Fatal(err)
	}
	if st.Rules != 4 || st.Loaded != 4 {
		t.Errorf("stats %+v", st)
	}
	if !set.hasMatch(Facts{Size: 14, Head: []byte("fixture-marker")}) {
		t.Error("yara fixture not loaded")
	}
	if !set.hasMatch(Facts{Size: 3, Head: []byte("abc")}) {
		t.Error("filesize fixture not loaded")
	}
	if got := set.MatchName("com.fx.safari", "FXTEAM1234"); len(got) != 1 {
		t.Errorf("meta fixture: %+v", got)
	}
	if !set.hasMatch(Facts{Size: 8, Head: []byte("#!ABCD..")}) {
		t.Error("plist fixture not loaded")
	}
}

func TestLoadXProtectRefusals(t *testing.T) {
	allowMyFiles(t)
	probe := Facts{Size: 14, Head: []byte("fixture-marker")}

	t.Run("symlink", func(t *testing.T) {
		dir := fixtureDir(t)
		real := filepath.Join(t.TempDir(), "real.yara")
		os.WriteFile(real, []byte(fixtureYara), 0o644)
		os.Remove(filepath.Join(dir, "XProtect.yara"))
		if err := os.Symlink(real, filepath.Join(dir, "XProtect.yara")); err != nil {
			t.Fatal(err)
		}
		set, _, err := LoadXProtect(dir)
		if err == nil || !strings.Contains(err.Error(), "XProtect.yara") {
			t.Fatalf("symlink followed: %v", err)
		}
		if set.hasMatch(probe) {
			t.Error("rules of a symlinked file were loaded")
		}
	})
	for name, mode := range map[string]os.FileMode{"group writable": 0o664, "world writable": 0o646} {
		t.Run(name, func(t *testing.T) {
			dir := fixtureDir(t)
			if err := os.Chmod(filepath.Join(dir, "XProtect.yara"), mode); err != nil {
				t.Fatal(err)
			}
			set, _, err := LoadXProtect(dir)
			if err == nil || !strings.Contains(err.Error(), "writable by group or others") {
				t.Fatalf("writable file accepted: %v", err)
			}
			if set.hasMatch(probe) {
				t.Error("rules of a writable file were loaded")
			}
		})
	}
	t.Run("too large", func(t *testing.T) {
		dir := fixtureDir(t)
		f, _ := os.OpenFile(filepath.Join(dir, "XProtect.yara"), os.O_WRONLY|os.O_TRUNC, 0)
		f.Truncate(MaxRuleFile + 1)
		f.Close()
		if _, _, err := LoadXProtect(dir); err == nil || !strings.Contains(err.Error(), "larger than 16 MiB") {
			t.Fatalf("large file accepted: %v", err)
		}
	})
	t.Run("not a regular file", func(t *testing.T) {
		dir := fixtureDir(t)
		os.Remove(filepath.Join(dir, "XPScripts.yr"))
		os.Mkdir(filepath.Join(dir, "XPScripts.yr"), 0o755)
		if _, _, err := LoadXProtect(dir); err == nil || !strings.Contains(err.Error(), "not a regular file") {
			t.Fatalf("directory accepted: %v", err)
		}
	})
	t.Run("owner check is strict again after the test", func(t *testing.T) {
		restore := SetOwnerCheckForTest(nil)
		defer restore()
		if os.Geteuid() != 0 {
			if _, _, err := LoadXProtect(fixtureDir(t)); err == nil {
				t.Error("strict check accepted the user's files")
			}
		}
	})
}

// Files that the current (not root) user owns are refused when no stand-in
// is set: the check is strict by default.
func TestLoadXProtectRefusesFilesNotOwnedByRoot(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("running as root")
	}
	set, st, err := LoadXProtect(fixtureDir(t))
	if err == nil {
		t.Fatal("files owned by the user were accepted")
	}
	// the first refusal is the user's own folder in the path
	if !strings.Contains(err.Error(), "not owned by root") || st.Rules != 0 ||
		set.hasMatch(Facts{Size: 3, Head: []byte("fixture-marker")}) {
		t.Errorf("refusal: %v %+v", err, st)
	}
}

func TestLoadXProtectMissingFilesAreNotAnError(t *testing.T) {
	allowMyFiles(t)
	set, st, err := LoadXProtect(fixtureDir(t) + "/none")
	if err != nil || st.Rules != 0 || set == nil {
		t.Errorf("missing folder: %v %+v", err, st)
	}
}

func TestLoadXProtectPathChecks(t *testing.T) {
	allowMyFiles(t)
	probe := Facts{Size: 14, Head: []byte("fixture-marker")}
	t.Run("symlink in the path", func(t *testing.T) {
		dir := fixtureDir(t)
		link := filepath.Join(filepath.Dir(dir), "link")
		os.Symlink(dir, link)
		set, _, err := LoadXProtect(link)
		if err == nil || set.hasMatch(probe) {
			t.Fatalf("a symlinked folder was followed: %v", err)
		}
	})
	for name, mode := range map[string]os.FileMode{"group writable folder": 0o775, "world writable folder": 0o757} {
		t.Run(name, func(t *testing.T) {
			dir := fixtureDir(t)
			os.Chmod(dir, mode)
			defer os.Chmod(dir, 0o755)
			set, _, err := LoadXProtect(dir)
			if err == nil || !strings.Contains(err.Error(), "writable by group or others") || set.hasMatch(probe) {
				t.Fatalf("writable folder accepted: %v", err)
			}
		})
	}
	t.Run("parent folder not trusted", func(t *testing.T) {
		restore := SetOwnerCheckForTest(func(uid uint32) bool { return uid == 0 })
		defer restore()
		if os.Geteuid() == 0 {
			t.Skip("running as root")
		}
		if _, _, err := LoadXProtect(fixtureDir(t)); err == nil || !strings.Contains(err.Error(), "folder") {
			t.Fatalf("folder owned by the user accepted: %v", err)
		}
	})
	t.Run("fifo does not block", func(t *testing.T) {
		dir := fixtureDir(t)
		os.Remove(filepath.Join(dir, "XProtect.yara"))
		if err := syscall.Mkfifo(filepath.Join(dir, "XProtect.yara"), 0o644); err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() { _, _, err := LoadXProtect(dir); done <- err }()
		select {
		case err := <-done:
			if err == nil || !strings.Contains(err.Error(), "not a regular file") {
				t.Fatalf("fifo accepted: %v", err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("a FIFO blocked the open")
		}
	})
}
