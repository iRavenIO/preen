//go:build preentest

package helper

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/protect/scan"
)

func tempStore(t *testing.T) *fileStore {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s, err := OpenHeldStore(home)
	if err != nil {
		t.Fatal(err)
	}
	return s.(*fileStore)
}

func storeFile(s *fileStore) string { return filepath.Join(s.home, heldDirRel, heldFileName) }

// noDelay writes at once.
func noDelay(time.Duration) <-chan time.Time {
	c := make(chan time.Time)
	close(c)
	return c
}

// restart gives a hub on the saved findings, with the rules loaded and every
// saved finding looked at.
func restart(t *testing.T, s HeldStore, f *fakeChecker) *MonitorHub {
	t.Helper()
	m, err := NewMonitorHub(MonitorConfig{Build: fakeBuild, Team: fakeTeam, Saved: s, Load: loads(f), Log: func(string) {}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	m.checks.start()
	settled(t, m)
	idle(t, m)
	return m
}

func TestMonitorSavedFindingsAfterARestart(t *testing.T) {
	s := tempStore(t)
	f := newFake(1)
	paths := map[string]scan.FileID{}
	m, c, _ := heldHub(t, MonitorConfig{Saved: s, Load: loads(f), SaveAfter: noDelay})
	settled(t, m)
	for _, name := range []string{"stays", "gone", "cleaned", "other", "kept"} {
		path, id := tempFile(t, name)
		paths[name] = id
		paths[path] = id
		says(f, path, scan.CheckMalware, testSHA)
		if verdictOf(t, c, path, id) != "malware" {
			t.Fatal(name)
		}
	}
	at := map[string]string{}
	ids := map[string]any{}
	for _, it := range items(t, m) {
		name := filepath.Base(it["path"].(string))
		at[name], ids[name] = it["path"].(string), it["id"]
	}
	monCall(t, c, identityReq(OpMonitorStarted, at["stays"], paths["stays"], ""))
	appCall(t, m, OpMonitorKeep, ids["kept"].(string))
	m.Close()
	if saved, err := s.Load(); err != nil || len(saved) != 5 {
		t.Fatalf("%d saved, %v", len(saved), err)
	}
	if fi, err := os.Stat(storeFile(s)); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("%v", err)
	}
	if err := os.Remove(at["gone"]); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(at["cleaned"], []byte("fine now"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(at["other"], []byte("another harm"), 0o600); err != nil {
		t.Fatal(err)
	}
	g := newFake(2)
	says(g, at["stays"], scan.CheckMalware, testSHA)
	says(g, at["kept"], scan.CheckMalware, testSHA)
	says(g, at["cleaned"], scan.CheckClean, testSHA)
	says(g, at["other"], scan.CheckMalware, strings.Repeat("b", 64))
	m2 := restart(t, s, g)
	got := map[string]msg{}
	for _, it := range items(t, m2) {
		got[filepath.Base(it["path"].(string))] = it
	}
	// With no keep list a Keep ends with the helper.
	if len(got) != 3 || got["kept"]["held"] != true || got["stays"]["id"] != ids["stays"] || got["stays"]["started"] != true || got["stays"]["held"] != true ||
		got["other"]["id"] != ids["other"] || got["other"]["sha256"] != strings.Repeat("b", 64) {
		t.Fatalf("%v", got)
	}
	m2.Close()
	// The one that is gone is remembered for a while, in case it was moved.
	if saved, _ := s.Load(); len(saved) != 4 {
		t.Errorf("%d saved", len(saved))
	}
}

// A Keep outlives the helper, stays on the list, and can be taken back.
func TestMonitorKeptFileIsListedAfterARestart(t *testing.T) {
	s, keep, f := tempStore(t), &memKeep{}, newFake(1)
	path, id := tempFile(t, "kept")
	says(f, path, scan.CheckMalware, testSHA)
	m, c, _ := heldHub(t, MonitorConfig{Saved: s, Kept: keep, Load: loads(f), SaveAfter: noDelay})
	settled(t, m)
	verdictOf(t, c, path, id)
	finding := items(t, m)[0]["id"].(string)
	appCall(t, m, OpMonitorKeep, finding)
	m.Close()

	m2, c2, p2 := heldHub(t, MonitorConfig{Saved: s, Kept: keep, Load: loads(f)})
	settled(t, m2)
	idle(t, m2)
	got := items(t, m2)
	if len(got) != 1 || got[0]["id"] != finding || got[0]["kept"] != true || got[0]["held"] != false {
		t.Fatalf("%v", got)
	}
	if v := verdictOf(t, c2, path, id); v != "clean" {
		t.Errorf("a kept file is %s after the restart", v)
	}
	p2.take()
	appCall(t, m2, OpMonitorUnkeep, finding)
	if types(p2.take()) != "monitor_hold" || verdictOf(t, c2, path, id) != "malware" {
		t.Error("the file is not held again")
	}
}

// Security negative: what the file says is only a path to look at.
func TestMonitorSavedFindingIsNotHeldWithoutACheck(t *testing.T) {
	s := tempStore(t)
	path, id := tempFile(t, "innocent")
	d := identityOfMsg(id)
	if err := s.Save([]SavedFinding{{ID: strings.Repeat("1", 32), Path: path, Dev: d.Dev, Ino: d.Ino, Size: d.Size, CtimeSec: d.CtimeSec,
		CtimeNsec: d.CtimeNsec, SHA256: testSHA, Family: "Forged", Group: groupMalware}}); err != nil {
		t.Fatal(err)
	}
	m := restart(t, s, newFake(1))
	if it := items(t, m); len(it) != 0 {
		t.Fatalf("held from the file: %v", it)
	}
	if v := m.held.judge(scan.CheckResult{Verdict: scan.CheckClean, Path: path, ID: id}); v.Verdict != scan.CheckClean {
		t.Errorf("%v", v.Verdict)
	}
}

func TestMonitorSavedStoreIsReadStrictly(t *testing.T) {
	good, _ := json.Marshal(savedForm{Version: heldVersion, Findings: []SavedFinding{}})
	write := func(s *fileStore, b []byte) {
		t.Helper()
		if err := s.Save(nil); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(storeFile(s), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cases := map[string]func(*fileStore){
		"too large": func(s *fileStore) { write(s, append(good, make([]byte, maxHeldFile)...)) },
		"not JSON":  func(s *fileStore) { write(s, []byte("{")) },
		"unknown":   func(s *fileStore) { write(s, []byte(`{"version":1,"findings":[],"x":1}`)) },
		"trailing":  func(s *fileStore) { write(s, append(good, good...)) },
		"bad entry": func(s *fileStore) { write(s, []byte(`{"version":1,"findings":[{"id":"a","path":"b"}]}`)) },
		"a link": func(s *fileStore) {
			write(s, good)
			real := storeFile(s) + ".real"
			if err := os.Rename(storeFile(s), real); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(real, storeFile(s)); err != nil {
				t.Fatal(err)
			}
		},
		"writable by others": func(s *fileStore) {
			write(s, good)
			if err := os.Chmod(storeFile(s), 0o666); err != nil {
				t.Fatal(err)
			}
		},
		// The folders belong to this user, whom the store now does not accept.
		"another owner": func(s *fileStore) { write(s, good); s.uid++ },
	}
	for name, spoil := range cases {
		s := tempStore(t)
		spoil(s)
		if got, err := s.Load(); err == nil || len(got) != 0 {
			t.Errorf("%s was read", name)
		}
		var lines []string
		m, err := NewMonitorHub(MonitorConfig{Build: fakeBuild, Team: fakeTeam, Saved: s, Log: func(l string) { lines = append(lines, l) }})
		if err != nil {
			t.Fatal(err)
		}
		if len(lines) != 1 || len(m.held.restoring) != 0 {
			t.Errorf("%s: %v", name, lines)
		}
		m.Close()
		if name == "not JSON" {
			path, id := tempFile(t, "x")
			m2, err := NewMonitorHub(MonitorConfig{Build: fakeBuild, Team: fakeTeam, Saved: s, Log: func(string) {}})
			if err != nil {
				t.Fatal(err)
			}
			add(m2, harm(scan.CheckMalware, path, id))
			m2.Close()
			if got, err := s.Load(); err != nil || len(got) != 1 {
				t.Errorf("not written new: %v", err)
			}
		}
	}
}

// A family name that is cut in the middle of a letter must not make the whole
// file unreadable.
func TestMonitorSavedLongFamilyIsReadBack(t *testing.T) {
	h := newHeld(nil, func(string) {})
	h.entries = []*heldEntry{{id: strings.Repeat("1", 32), path: "/tmp/a", group: groupMalware,
		family: strings.Repeat("a", maxSavedFamily-1) + "é"}}
	s := tempStore(t)
	if err := s.Save(h.snapshot()); err != nil {
		t.Fatal(err)
	}
	got, err := s.Load()
	if err != nil || len(got) != 1 {
		t.Fatalf("got %d findings, %v", len(got), err)
	}
}
