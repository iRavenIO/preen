//go:build preentest

package helper

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/protect/scan"
)

// movedItems is the list as an app that asks for moved files sees it.
func movedItems(t *testing.T, m *MonitorHub) []msg {
	t.Helper()
	var out []msg
	for _, x := range parse(t, m.appRequest(Request{Op: OpMonitorFound, Moved: true}))["items"].([]any) {
		out = append(out, msg(x.(map[string]any)))
	}
	return out
}

func TestMonitorHeldFileThatMovedStaysListed(t *testing.T) {
	m, p, _, path, _ := recheckHub(t, MonitorConfig{Kept: &memKeep{}})
	find := items(t, m)[0]["id"].(string)
	if err := os.Rename(path, path+".away"); err != nil {
		t.Fatal(err)
	}
	// Another file at the old path gets nothing of it.
	if err := os.WriteFile(path, []byte("other"), 0o600); err != nil {
		t.Fatal(err)
	}
	// The path is named only for a file with the finding's size and hash.
	sha := func(v string) {
		m.held.mu.Lock()
		defer m.held.mu.Unlock()
		m.held.entries[0].sha256 = v
	}
	if got := movedItems(t, m); len(got) != 1 || got[0]["moved_to"] != nil {
		t.Errorf("a file with another hash is named: %v", got)
	}
	sum := sha256.Sum256([]byte("x"))
	sha(hex.EncodeToString(sum[:]))
	got := movedItems(t, m)
	// path is where it was found, moved_to where it is; the harmless file at
	// the old path is named by neither as the moved one.
	now, err := filepath.EvalSymlinks(path + ".away")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0]["moved"] != true || got[0]["moved_to"] != now || got[0]["path"] != path || got[0]["id"] != find || got[0]["held"] != true {
		t.Fatalf("items %v", got)
	}
	if len(items(t, m)) != 0 {
		t.Error("an app that does not ask is told of it")
	}
	settled(t, m)
	m.held.flush()
	for _, x := range p.take() {
		if x["type"] == "monitor_release" {
			t.Errorf("released: %v", x)
		}
	}
	sha(testSHA)
	// Nothing acts on the path, and it is not held anew by hand.
	wantErr(t, appCall(t, m, OpMonitorUnkeep, find), CodeChanged)
	if r := appCall(t, m, OpMonitorKeep, find); r["type"] != "ok" {
		t.Fatalf("keep %v", r)
	}
	if got := movedItems(t, m); len(got) != 1 || got[0]["kept"] != true || got[0]["kept_lasts"] != false {
		t.Fatalf("after keep %v", got)
	}
	released := false
	m.held.flush()
	for _, x := range p.take() {
		released = released || x["type"] == "monitor_release"
	}
	if !released {
		t.Error("Keep released nothing")
	}
	if st, _ := m.held.store.Matcher(); st.Has(testSHA, path) {
		t.Error("the keep list names the old path")
	}
	if r := appCall(t, m, OpMonitorForget, find); r["type"] != "ok" {
		t.Fatalf("forget %v", r)
	}
	if len(movedItems(t, m)) != 0 {
		t.Error("still listed")
	}
}

func TestMonitorForgetTakesOnlyAMovedFile(t *testing.T) {
	m, _, _, _, _ := recheckHub(t, MonitorConfig{})
	find := items(t, m)[0]["id"].(string)
	wantErr(t, appCall(t, m, OpMonitorForget, find), CodeChanged)
	wantErr(t, appCall(t, m, OpMonitorForget, "nothing"), CodeUnknownFinding)
	if len(items(t, m)) != 1 {
		t.Error("a held file left the list")
	}
}

func TestMonitorMovedFileComesBackOrLeaves(t *testing.T) {
	m, _, _, path, _ := recheckHub(t, MonitorConfig{})
	away := path + ".away"
	if err := os.Rename(path, away); err != nil {
		t.Fatal(err)
	}
	if got := movedItems(t, m); len(got) != 1 || got[0]["moved"] != true {
		t.Fatalf("items %v", got)
	}
	if err := os.Rename(away, path); err != nil {
		t.Fatal(err)
	}
	movedItems(t, m)
	settled(t, m)
	if got := movedItems(t, m); len(got) != 1 || got[0]["moved"] != nil || got[0]["moved_to"] != nil {
		t.Fatalf("back %v", got)
	}
	// Deleted after a move: it is nowhere, so it leaves.
	if err := os.Rename(path, away); err != nil {
		t.Fatal(err)
	}
	movedItems(t, m)
	if err := os.Remove(away); err != nil {
		t.Fatal(err)
	}
	if got := movedItems(t, m); len(got) != 0 {
		t.Fatalf("deleted %v", got)
	}
}

func TestMovedElsewhereLeavesOutTheQuarantine(t *testing.T) {
	path, id := tempFile(t, "f")
	dir := filepath.Dir(path)
	if !movedElsewhere(id) {
		t.Fatal("a file that is there is not found")
	}
	was := ownerHome
	t.Cleanup(func() { ownerHome = was })
	ownerHome = func(uint32) (string, error) { return dir, nil }
	q := filepath.Join(dir, "Library", "Application Support", "Preen", "Quarantine")
	if err := os.MkdirAll(q, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path, filepath.Join(q, "f")); err != nil {
		t.Fatal(err)
	}
	if movedElsewhere(id) {
		t.Error("a quarantined file is taken for a moved one")
	}
	// The same names below a folder that is nobody's home hide nothing.
	other := filepath.Join(dir, "Shared", "Library", "Application Support", "Preen", "Quarantine")
	if err := os.MkdirAll(other, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(q, "f"), filepath.Join(other, "f")); err != nil {
		t.Fatal(err)
	}
	if !movedElsewhere(id) {
		t.Error("a folder of the same names hides a moved file")
	}
}

// A file moved while the helper was away is listed as moved after its start.
func TestMonitorSavedFileThatMovedIsListedAsMoved(t *testing.T) {
	path, id := tempFile(t, "x")
	if err := os.Rename(path, path+".away"); err != nil {
		t.Fatal(err)
	}
	m, _, _ := heldHub(t, MonitorConfig{})
	sum := sha256.Sum256([]byte("x"))
	s := &SavedFinding{ID: newFindingID(), Path: path, Dev: int64(id.Dev), Ino: id.Ino, Size: id.Size,
		CtimeSec: id.CtimeSec, CtimeNsec: id.CtimeNsec, SHA256: hex.EncodeToString(sum[:]), Family: "Fam", Group: groupMalware}
	m.held.mu.Lock()
	m.held.restoring = append(m.held.restoring, s)
	m.held.mu.Unlock()
	m.restore(s)
	if got := movedItems(t, m); len(got) != 1 || got[0]["moved"] != true || got[0]["id"] != s.ID {
		t.Fatalf("items %v", got)
	}
}

// After a restart a number can belong to another file: it is not held.
func TestMonitorSavedFileWithAnotherContentIsNotHeld(t *testing.T) {
	sum := sha256.Sum256([]byte("x"))
	good := hex.EncodeToString(sum[:])
	for _, c := range []struct {
		name string
		sha  string
		size int64
	}{{"size", good, 1}, {"hash", testSHA, 0}, {"no hash", "", 0}} {
		path, id := tempFile(t, "x")
		if err := os.Rename(path, path+".away"); err != nil {
			t.Fatal(err)
		}
		m, _, p := heldHub(t, MonitorConfig{})
		p.take()
		s := &SavedFinding{ID: newFindingID(), Path: path, Dev: int64(id.Dev), Ino: id.Ino, Size: id.Size + c.size,
			CtimeSec: id.CtimeSec, CtimeNsec: id.CtimeNsec, SHA256: c.sha, Family: "Fam", Group: groupMalware}
		m.held.mu.Lock()
		m.held.restoring = append(m.held.restoring, s)
		m.held.mu.Unlock()
		m.restore(s)
		m.held.flush()
		if got := movedItems(t, m); len(got) != 0 {
			t.Errorf("%s: listed %v", c.name, got)
		}
		for _, x := range p.take() {
			if x["type"] == "monitor_hold" {
				t.Errorf("%s: held %v", c.name, x)
			}
		}
	}
}

// The path of a moved file is not scanned or planned: it is not that file.
func TestMonitorSessionRefusesAMovedFile(t *testing.T) {
	m, _, _, path, _ := recheckHub(t, MonitorConfig{})
	find := items(t, m)[0]["id"].(string)
	if err := os.Rename(path, path+".away"); err != nil {
		t.Fatal(err)
	}
	movedItems(t, m)
	e := newEnv(t)
	e.start(func(c *Config) { c.Monitor = m })
	wantErr(t, e.call(e.dial(502), `{"op":"monitor_session","finding":"`+find+`"}`), CodeChanged)
	if e.fe.total() != 0 {
		t.Error("the engine was asked")
	}
}

// The name of a folder is the person's, or a hostile program's, to choose. A
// letter that is longer in lower case must not move the place that is cut out.
func TestAQuarantineBelowLongLettersDoesNotCrash(t *testing.T) {
	p := "/" + strings.Repeat("\u0130", 200) + scan.QuarantineDir("/") + "/a"
	if inQuarantine(p) {
		t.Fatal("a folder that does not exist is no home")
	}
}

// A moved file is hashed once, not at every question, and again as soon as it
// changed: a changed file is no longer named.
func TestMonitorMovedFileIsHashedOnlyWhenItChanged(t *testing.T) {
	reads := 0
	old := hashOf
	hashOf = func(r io.Reader, size int64) string { reads++; return old(r, size) }
	t.Cleanup(func() { hashOf = old })
	m, _, _, path, _ := recheckHub(t, MonitorConfig{Kept: &memKeep{}})
	sum := sha256.Sum256([]byte("x"))
	m.held.mu.Lock()
	m.held.entries[0].sha256 = hex.EncodeToString(sum[:])
	m.held.mu.Unlock()
	if err := os.Rename(path, path+".away"); err != nil {
		t.Fatal(err)
	}
	named := func() bool { return movedItems(t, m)[0]["moved_to"] != nil }
	for range 3 {
		if !named() {
			t.Fatal("the moved file is not named")
		}
	}
	if reads != 1 {
		t.Errorf("%d reads of an unchanged file", reads)
	}
	// The same number and size with other content.
	if err := os.WriteFile(path+".away", []byte("y"), 0o600); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if named() {
			t.Error("a changed file is named")
		}
	}
	if reads != 2 {
		t.Errorf("%d reads after one change", reads)
	}
	// An answer is not kept for longer than keepAnswer.
	later, oldClock := time.Now().Add(keepAnswer), answerClock
	answerClock = func() time.Time { return later }
	t.Cleanup(func() { answerClock = oldClock })
	named()
	if reads != 3 {
		t.Errorf("%d reads after the answer got old", reads)
	}
	// A volume with a coarse change time keeps none.
	oldType := volumeType
	volumeType = func(*os.File) string { return "exfat" }
	t.Cleanup(func() { volumeType = oldType })
	later = later.Add(keepAnswer)
	named()
	named()
	if reads != 5 {
		t.Errorf("%d reads on exfat", reads)
	}
}
