package firewall

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// copyWorld is a rule file saved once with the state given, and its Service.
func copyWorld(t *testing.T, enabled bool) (*Service, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "firewall.json")
	st := DefaultState()
	st.Enabled = enabled
	st.Lists = map[string]bool{"trackers": true}
	if err := Save(path, st); err != nil {
		t.Fatal(err)
	}
	return &Service{Path: path, PF: PF{Runner: &svcRunner{}, Dir: filepath.Join(t.TempDir(), "pf")}}, path
}

func TestStartRepairsADamagedRuleFile(t *testing.T) {
	for name, body := range map[string]string{
		"damaged": "{\"version\":1,", "empty": "", "too large": strings.Repeat(" ", maxFile+1),
		"refused": `{"version":0}`,
	} {
		for _, on := range []bool{true, false} {
			s, path := copyWorld(t, on)
			if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
			_ = s.Start(context.Background())
			st, err := Load(path)
			if err != nil || st.Enabled != on || !st.Lists["trackers"] {
				t.Errorf("%s, on %v: %+v %v", name, on, st, err)
			}
			if b, err := os.ReadFile(path + damagedSuffix); err != nil || string(b) != body {
				t.Errorf("%s: the damaged file is not kept: %v", name, err)
			}
			if v, _ := s.View(); v.RepairedAt == 0 || v.RepairedFrom != RepairedCopy {
				t.Errorf("%s: view says %d %q", name, v.RepairedAt, v.RepairedFrom)
			}
		}
	}
}

func TestStartWithoutAUsableCopyTurnsTheDefaultOn(t *testing.T) {
	for name, spoil := range map[string]func(string) error{
		"no copy": os.Remove,
		"damaged": func(p string) error { return os.WriteFile(p, []byte("x"), 0o600) },
		// A copy that is a link is not read, though what it names says off.
		"link": func(p string) error {
			other := p + "-other"
			if err := os.Rename(p, other); err != nil {
				return err
			}
			return os.Symlink(other, p)
		},
	} {
		s, path := copyWorld(t, false)
		if err := errors.Join(spoil(path+copySuffix), os.WriteFile(path, []byte("x"), 0o600)); err != nil {
			t.Fatal(err)
		}
		_ = s.Start(context.Background())
		if st, err := Load(path); err != nil || !st.Enabled {
			t.Errorf("%s: %+v %v", name, st, err)
		}
		if v, _ := s.View(); v.RepairedFrom != RepairedDefault {
			t.Errorf("%s: from %q", name, v.RepairedFrom)
		}
	}
}

func TestALinkAtTheRuleFileIsNotRepaired(t *testing.T) {
	s, path := copyWorld(t, true)
	other := path + "-other"
	if err := errors.Join(os.WriteFile(other, []byte("x"), 0o600), os.Remove(path), os.Symlink(other, path)); err != nil {
		t.Fatal(err)
	}
	if err := s.Start(context.Background()); err == nil {
		t.Fatal("a link was taken")
	}
	if fi, err := os.Lstat(path); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatal("the link was replaced")
	}
}

func TestACopyThatCannotBeWrittenIsNotLeftStale(t *testing.T) {
	_, path := copyWorld(t, false)
	defer func(f func(string, []byte) error) { writeCopyFile = f }(writeCopyFile)
	writeCopyFile = func(string, []byte) error { return errors.New("no space left on device") }
	st := DefaultState()
	if err := Save(path, st); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(path + copySuffix); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the copy that says off is still there")
	}
}

// A file of a newer Preen is not damaged: neither file is written, the copy is
// in force, a chosen "off" stays and changes are refused.
func TestStartLeavesANewerRuleFileAlone(t *testing.T) {
	for name, tc := range map[string]struct {
		body string
		on   bool
	}{
		"version":           {`{"version":2}`, true},
		"version, off":      {`{"version":2,"enabled":false}`, false},
		"version, on":       {`{"version":2,"enabled":true}`, true},
		"unknown field":     {`{"version":1,"enabled":true,"rules":[],"lists":{},"extra":1}`, true},
		"unknown list, off": {`{"version":1,"enabled":false,"rules":[],"lists":{"later":true}}`, false},
	} {
		s, path := copyWorld(t, true)
		good, err := os.ReadFile(path + copySuffix)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(tc.body), 0o600); err != nil {
			t.Fatal(err)
		}
		ctx := context.Background()
		if err := s.Start(ctx); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		v, err := s.View()
		if err != nil || v.RepairedFrom != RepairedNewer || v.State.Enabled != tc.on || !v.State.Lists["trackers"] {
			t.Errorf("%s: view %+v %v", name, v, err)
		}
		if _, err := s.EnsureDefault(); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if b, _ := os.ReadFile(path); string(b) != tc.body {
			t.Errorf("%s: the file changed: %s", name, b)
		}
		if b, _ := os.ReadFile(path + copySuffix); string(b) != string(good) {
			t.Errorf("%s: the copy changed: %s", name, b)
		}
		if tc.on && len(s.PF.Runner.(*svcRunner).keys()) == 0 {
			t.Errorf("%s: pf is not loaded", name)
		}
	}
}

// Whatever cannot be written, the rules of the copy reach pf.
func TestStartLoadsTheCopyWhenTheRepairCannotBeSaved(t *testing.T) {
	for name, fail := range map[string]func(t *testing.T, path string){
		"disk full": func(t *testing.T, _ string) {
			old := saveRepaired
			saveRepaired = func(string, State) error { return syscall.ENOSPC }
			t.Cleanup(func() { saveRepaired = old })
		},
		"read-only folder": func(t *testing.T, path string) {
			if os.Geteuid() == 0 {
				t.Skip("root writes anywhere")
			}
			if err := os.Chmod(filepath.Dir(path), 0o500); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(filepath.Dir(path), 0o700) })
		},
		"link refused": func(t *testing.T, _ string) {
			old := linkFile
			linkFile = func(string, string) error { return syscall.EPERM }
			t.Cleanup(func() { linkFile = old })
		},
	} {
		t.Run(name, func(t *testing.T) {
			s, path := copyWorld(t, true)
			if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
				t.Fatal(err)
			}
			fail(t, path)
			if err := s.Start(context.Background()); !errors.Is(err, ErrSave) {
				t.Errorf("Start: %v", err)
			}
			if len(s.PF.Runner.(*svcRunner).keys()) == 0 {
				t.Fatal("pf is not loaded")
			}
			v, err := s.View()
			if err != nil || v.RepairedFrom != RepairedCopy || !v.RepairUnsaved || !v.State.Enabled || !v.State.Lists["trackers"] {
				t.Errorf("view %+v %v", v, err)
			}
		})
	}
}

func TestMissingOrUnreadableRuleFileUsesTheCopy(t *testing.T) {
	s, path := copyWorld(t, false)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := s.EnsureDefault(); err != nil {
		t.Fatal(err)
	}
	if st, err := Load(path); err != nil || st.Enabled || !st.Lists["trackers"] {
		t.Errorf("after a missing file: %+v %v", st, err)
	}
	old := readAll
	readAll = func(io.Reader) ([]byte, error) { return nil, syscall.EIO }
	t.Cleanup(func() { readAll = old })
	if _, err := Load(path); !errors.Is(err, ErrDamaged) {
		t.Errorf("a failed read is %v", err)
	}
}

// a plain "on" in the newer file wins over a copy that says off.
func TestNewerFileThatSaysOnWinsOverAnOffCopy(t *testing.T) {
	s, path := copyWorld(t, false)
	if err := os.WriteFile(path, []byte(`{"version":2,"enabled":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if v, err := s.View(); err != nil || !v.State.Enabled {
		t.Errorf("%+v %v", v.State, err)
	}
}

// the rule file is missing and nothing can be written: the copy is used.
func TestStartUsesTheCopyForAMissingFileThatCannotBeWritten(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes anywhere")
	}
	s, path := copyWorld(t, true)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Dir(path), 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(filepath.Dir(path), 0o700) })
	_, _ = s.EnsureDefault()
	_ = s.Start(context.Background())
	v, err := s.View()
	if err != nil || !v.State.Enabled || !v.State.Lists["trackers"] || v.RepairedFrom != RepairedCopy {
		t.Errorf("%+v %v", v, err)
	}
	if len(s.PF.Runner.(*svcRunner).keys()) == 0 {
		t.Error("pf is not loaded")
	}
}
