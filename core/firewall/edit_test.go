package firewall

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestEditTakesTheLock(t *testing.T) {
	_, _ = newService(t) // isRoot false, boot fixed
	path := filepath.Join(t.TempDir(), "firewall.json")
	entered, release := make(chan struct{}), make(chan struct{})
	firstDone := make(chan error, 1)
	go func() {
		_, err := Edit(path, func(st State) (State, error) {
			close(entered)
			<-release
			return st.Add(withID(blockIP("203.0.113.7")))
		})
		firstDone <- err
	}()
	<-entered
	secondDone := make(chan error, 1)
	go func() {
		_, err := Edit(path, func(st State) (State, error) {
			return st.Add(withID(blockIP("203.0.113.8")))
		})
		secondDone <- err
	}()
	select {
	case err := <-secondDone:
		t.Fatalf("the second Edit did not wait for the first: %v", err)
	case <-time.After(150 * time.Millisecond):
	}
	close(release)
	if err := <-firstDone; err != nil {
		t.Fatal(err)
	}
	if err := <-secondDone; err != nil {
		t.Fatal(err)
	}
	st, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	// The second saw the first's rule: neither change was lost.
	if len(st.Rules) != 2 {
		t.Fatalf("rules %+v", st.Rules)
	}
	if _, err := os.Lstat(path + ".lock"); err != nil {
		t.Errorf("the lock file is gone: %v", err)
	}
}

func TestEditKeepsTheFileOnARefusedRule(t *testing.T) {
	_, _ = newService(t)
	path := filepath.Join(t.TempDir(), "firewall.json")
	if _, err := Edit(path, func(st State) (State, error) { return st.Add(withID(blockIP("203.0.113.7"))) }); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = Edit(path, func(st State) (State, error) { return st.Add(withID(blockIP("127.0.0.1"))) })
	if err == nil {
		t.Fatal("a loopback block was saved")
	}
	// A state that the edit made bad is refused by the store's checks too.
	_, err = Edit(path, func(st State) (State, error) {
		st.Lists = map[string]bool{"ads": true}
		return st, nil
	})
	if err == nil {
		t.Fatal("an unknown list was saved")
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatalf("the file changed:\n%s\n%s", before, after)
	}
}

func TestLockFileRefusesALink(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "firewall.json")
	target := filepath.Join(dir, "elsewhere")
	if err := os.Symlink(target, path+".lock"); err != nil {
		t.Fatal(err)
	}
	if unlock, err := lockFile(path); err == nil {
		unlock()
		t.Fatal("a link was taken as the lock")
	}
	if _, err := os.Lstat(target); !os.IsNotExist(err) {
		t.Fatalf("the link was followed: %v", err)
	}
	if _, err := Edit(path, func(st State) (State, error) { return st, nil }); err == nil {
		t.Fatal("Edit saved without its lock")
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("the rule file was written: %v", err)
	}
}

func TestLockFileRefusesAFileNotOwnedByRootAsRoot(t *testing.T) {
	path := filepath.Join(t.TempDir(), "firewall.json")
	old := isRoot
	isRoot = func() bool { return true }
	t.Cleanup(func() { isRoot = old })
	if os.Geteuid() == 0 {
		t.Skip("runs as root")
	}
	if unlock, err := lockFile(path); err == nil {
		unlock()
		t.Fatal("a lock file not owned by root was taken")
	}
}

func TestRefreshTakesAForeignChange(t *testing.T) {
	s, r := newService(t)
	saveState(t, s, State{Version: 1})
	if err := s.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(r.keys()) != 0 {
		t.Fatalf("start ran %v", r.keys())
	}
	// The command line saves beside the started service.
	if _, err := Edit(s.Path, func(st State) (State, error) {
		st.Enabled = true
		return st.Add(withID(blockIP("203.0.113.7")))
	}); err != nil {
		t.Fatal(err)
	}
	applied, err := s.Refresh(context.Background())
	if !applied || err != nil {
		t.Fatalf("applied %v, err %v", applied, err)
	}
	k := r.keys()
	if !has(k, "-a -f") || !has(k, "-E") {
		t.Fatalf("calls %v", k)
	}
	if got := tableOut(t, s); got != "203.0.113.7\n" {
		t.Fatalf("table %q", got)
	}
	n := len(k)
	applied, err = s.Refresh(context.Background())
	if applied || err != nil || len(r.keys()) != n {
		t.Fatalf("second refresh: applied %v, err %v, calls %v", applied, err, r.keys()[n:])
	}
}

func TestRefreshClearsWhenTurnedOffBeside(t *testing.T) {
	s, r := newService(t)
	saveState(t, s, State{Version: 1, Enabled: true, Rules: []Rule{withID(blockIP("203.0.113.7"))}})
	if err := s.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	n := len(r.keys())
	if _, err := Edit(s.Path, func(st State) (State, error) {
		st.Enabled = false
		return st, nil
	}); err != nil {
		t.Fatal(err)
	}
	applied, err := s.Refresh(context.Background())
	if !applied || err != nil {
		t.Fatalf("applied %v, err %v", applied, err)
	}
	k := r.keys()[n:]
	if !has(k, "-a -F") || !has(k, "-X") || has(k, "-E") {
		t.Fatalf("calls %v", k)
	}
	v, err := s.View()
	if err != nil || v.Active || v.ApplyError != "" {
		t.Fatalf("view %+v, %v", v, err)
	}
}

func TestRefreshQuietWhenNothingChanged(t *testing.T) {
	for _, on := range []bool{false, true} {
		s, r := newService(t)
		saveState(t, s, State{Version: 1, Enabled: on, Rules: []Rule{withID(blockIP("203.0.113.7"))}})
		if err := s.Start(context.Background()); err != nil {
			t.Fatal(err)
		}
		n := len(r.keys())
		// A change of the service itself is not a change beside it.
		if _, err := s.Add(context.Background(), blockIP("203.0.113.8")); err != nil {
			t.Fatal(err)
		}
		n2 := len(r.keys())
		if n2 == n {
			t.Fatal("the change ran nothing")
		}
		applied, err := s.Refresh(context.Background())
		if applied || err != nil || len(r.keys()) != n2 {
			t.Fatalf("on %v: applied %v, err %v, calls %v", on, applied, err, r.keys()[n2:])
		}
	}
}
