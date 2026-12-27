package firewall

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// newerWorld is a started service whose rule file is of a newer version.
func newerWorld(t *testing.T) (*Service, *svcRunner, string, []byte) {
	t.Helper()
	s, path := copyWorld(t, true)
	s.MarkerPath = filepath.Join(t.TempDir(), "choice")
	body := []byte(`{"version":2}`)
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	return s, s.PF.Runner.(*svcRunner), path, body
}

func helperAgain(s *Service) *Service {
	return &Service{Path: s.Path, MarkerPath: s.MarkerPath, PF: s.PF}
}

// Turn Off holds until the Mac starts again, over a restart of the helper and
// every refresh, and writes neither file. Turn On takes it back.
func TestTurnOffWithANewerRuleFile(t *testing.T) {
	s, r, path, body := newerWorld(t)
	ctx := context.Background()
	copied, err := os.ReadFile(path + copySuffix)
	if err != nil {
		t.Fatal(err)
	}
	var told []bool
	s.OnRules = func(st State) { told = append(told, st.Enabled) }
	v, err := s.Enable(ctx, false)
	if err != nil || v.State.Enabled || v.Until != UntilRestart || v.Active {
		t.Fatalf("%+v %v", v, err)
	}
	if len(told) != 1 || told[0] {
		t.Errorf("the filter was told %v", told)
	}
	if _, err := s.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	again := helperAgain(s)
	before := len(r.keys())
	if err := again.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if v, err := again.View(); err != nil || v.State.Enabled || v.Until != UntilRestart {
		t.Errorf("after a restart of the helper: %+v %v", v, err)
	}
	for _, k := range r.keys()[before:] {
		if k == "-E" {
			t.Error("a restart turned pf on")
		}
	}
	if b, _ := os.ReadFile(path); string(b) != string(body) {
		t.Errorf("the file changed: %s", b)
	}
	if b, _ := os.ReadFile(path + copySuffix); string(b) != string(copied) {
		t.Errorf("the copy changed: %s", b)
	}
	if v, err := again.Enable(ctx, true); err != nil || !v.State.Enabled || !v.Active {
		t.Errorf("on again: %+v %v", v, err)
	}
}

// A marker of another boot, one others can write, a link or one of another
// shape counts as none: the firewall is on.
func TestAMarkerThatIsNotOursCountsAsNone(t *testing.T) {
	for name, spoil := range map[string]func(t *testing.T, marker string){
		"another boot": func(t *testing.T, _ string) { setBoot(t, "2000") },
		"a link": func(t *testing.T, marker string) {
			other := marker + ".other"
			if err := errors.Join(os.Rename(marker, other), os.Symlink(other, marker)); err != nil {
				t.Fatal(err)
			}
		},
		"another shape": func(t *testing.T, marker string) {
			if err := os.WriteFile(marker, []byte("off\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		},
		"as root, not root's": func(t *testing.T, _ string) {
			if os.Geteuid() == 0 {
				t.Skip("runs as root")
			}
			old := isRoot
			isRoot = func() bool { return true }
			t.Cleanup(func() { isRoot = old })
		},
	} {
		t.Run(name, func(t *testing.T) {
			s, _, _, _ := newerWorld(t)
			if _, err := s.Enable(context.Background(), false); err != nil {
				t.Fatal(err)
			}
			spoil(t, s.MarkerPath)
			if c := helperAgain(s).readMarker(); c != nil {
				t.Errorf("taken: %+v", c)
			}
		})
	}
}

func TestTurnOffOnAFullDisk(t *testing.T) {
	s, _ := newService(t)
	s.MarkerPath = filepath.Join(t.TempDir(), "choice")
	ctx := context.Background()
	if _, err := s.Enable(ctx, true); err != nil {
		t.Fatal(err)
	}
	if os.Geteuid() == 0 {
		t.Skip("root writes anywhere")
	}
	old := writeMarker
	writeMarker = func(string, []byte) error { return syscall.ENOSPC }
	t.Cleanup(func() { writeMarker = old })
	if err := os.Chmod(filepath.Dir(s.Path), 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(filepath.Dir(s.Path), 0o700) })
	// The lock file is there already; the rule file cannot be replaced.
	v, err := s.Enable(ctx, false)
	if err != nil || v.State.Enabled || v.Until != UntilHelper {
		t.Fatalf("%+v %v", v, err)
	}
	if _, err := s.Add(ctx, blockIP("203.0.113.7")); !errors.Is(err, ErrSave) {
		t.Errorf("another change gave %v", err)
	}
	if _, err := s.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	if v, err := s.View(); err != nil || v.State.Enabled {
		t.Errorf("a refresh turned it on: %+v %v", v.State, err)
	}
	// With room again the next change keeps the choice.
	if err := os.Chmod(filepath.Dir(s.Path), 0o700); err != nil {
		t.Fatal(err)
	}
	if v, err := s.Add(ctx, blockIP("203.0.113.7")); err != nil || v.State.Enabled || v.Until != "" {
		t.Errorf("%+v %v", v, err)
	}
}

// The person turned the firewall off on a full disk. A later change of rules
// beside the helper keeps the old switch in the file: it stays off.
func TestARuleChangeBesideTheHelperDoesNotTurnItOnAgain(t *testing.T) {
	s, _ := newService(t)
	s.MarkerPath = filepath.Join(t.TempDir(), "choice")
	ctx := context.Background()
	if _, err := s.Enable(ctx, true); err != nil {
		t.Fatal(err)
	}
	s.keepChoice(false)
	rule := blockIP("203.0.113.7")
	rule.ID = NewID()
	if _, err := Edit(s.Path, func(st State) (State, error) { return st.Add(rule) }); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	if v, err := s.View(); err != nil || v.State.Enabled {
		t.Fatalf("turned on again: %+v %v", v.State, err)
	}
	// A switch that the file agrees with ends the choice; a later "on" counts.
	for _, on := range []bool{false, true} {
		if _, err := Edit(s.Path, func(st State) (State, error) { st.Enabled = on; return st, nil }); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Refresh(ctx); err != nil {
			t.Fatal(err)
		}
		if v, err := s.View(); err != nil || v.State.Enabled != on {
			t.Errorf("file says %v: %+v %v", on, v.State, err)
		}
	}
}
