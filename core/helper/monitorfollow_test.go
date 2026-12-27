//go:build preentest

package helper

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/protect/scan"
)

// folderA makes root/a/x, listed as malware.
func folderA(t *testing.T, m *MonitorHub, c *MonitorConn, f *fakeChecker) (root, x string, id scan.FileID) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	x = filepath.Join(root, "a", "x")
	if err := os.Mkdir(filepath.Dir(x), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(x, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	id = identityNow(t, x)
	for _, p := range []string{"a", "b", "c"} {
		says(f, filepath.Join(root, p, "x"), scan.CheckMalware, testSHA)
	}
	verdictOf(t, c, x, id)
	return root, x, id
}

func rename(t *testing.T, root, from, to string) string {
	t.Helper()
	if err := os.Rename(filepath.Join(root, from), filepath.Join(root, to)); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(root, to, "x")
}

// changed is what the monitor sends for a file that was written or moved in.
func changed(t *testing.T, m *MonitorHub, c *MonitorConn, path string) {
	t.Helper()
	monCall(t, c, identityReq(OpMonitorChanged, path, identityNow(t, path), `,"program":true`))
	idle(t, m)
}

func TestMonitorFindingGoesWithItsRenamedFolder(t *testing.T) {
	for _, lookFirst := range []bool{false, true} {
		t.Run(fmt.Sprint("look first ", lookFirst), func(t *testing.T) {
			now := time.Unix(1000, 0)
			m, c, p, f := signerHub(t, MonitorConfig{Now: func() time.Time { return now }})
			root, x, id := folderA(t, m, c, f)
			stop(t, c, x, id, "")
			was := items(t, m)[0]["id"]
			moved := rename(t, root, "a", "b")
			if lookFirst {
				m.lookForGone()
				if len(m.held.entries) != 1 || !m.held.entries[0].moved || len(items(t, m)) != 0 {
					t.Fatal("not marked as moved")
				}
			}
			p.take()
			changed(t, m, c, moved)
			it := items(t, m)
			if len(it) != 1 || it[0]["id"] != was || it[0]["path"] != moved || it[0]["stopped"] != float64(1) || it[0]["held"] != true {
				t.Fatalf("%v", it)
			}
			if released(p.take()) != 0 {
				t.Error("released")
			}
			// Twice.
			again := rename(t, root, "b", "c")
			changed(t, m, c, again)
			if it := items(t, m); len(it) != 1 || it[0]["id"] != was || it[0]["path"] != again {
				t.Fatalf("%v", it)
			}
		})
	}
}

func TestMonitorStartedStaysThroughAChmod(t *testing.T) {
	m, c, _, f := signerHub(t, MonitorConfig{})
	bad, id := tempFile(t, "bad")
	says(f, bad, scan.CheckMalware, testSHA)
	verdictOf(t, c, bad, id)
	monCall(t, c, identityReq(OpMonitorStarted, bad, id, ""))
	if err := os.Chmod(bad, 0o755); err != nil {
		t.Fatal(err)
	}
	items(t, m)
	idle(t, m)
	if it := items(t, m); len(it) != 1 || it[0]["started"] != true || it[0]["held"] != true {
		t.Fatalf("%v", it)
	}
}

// Every program let through without a verdict is checked later or counted once.
// The helper's side of it:
//
//	the program check ends       the file as changed ends   counted
//	unknown                      not yet sent               0
//	unknown                      unknown                    1
//	unknown                      clean or harmful           0
//	no room in the waiting list  not yet sent               0
//	no room in the waiting list  unknown                    1
func TestMonitorProgramIsCountedOnce(t *testing.T) {
	for name, tc := range map[string]struct {
		full   bool
		second scan.CheckVerdict
		want   uint64
	}{
		"unknown twice":      {second: scan.CheckUnknown, want: 1},
		"unknown then clean": {second: scan.CheckClean},
		"full then unknown":  {full: true, second: scan.CheckUnknown, want: 1},
		"full then clean":    {full: true, second: scan.CheckClean},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFake(1)
			m, c := checkHub(t, MonitorConfig{Load: loads(f)})
			settled(t, m)
			path, id := tempFile(t, "prog")
			f.answer(path, scan.CheckUnknown, "", "slow")
			if tc.full {
				m.checks.mu.Lock()
				m.checks.programs = make([]*programJob, maxWaitingPrograms)
				m.checks.mu.Unlock()
				res, _, job := m.checks.program(path, id)
				m.checks.mu.Lock()
				m.checks.programs = nil
				m.checks.mu.Unlock()
				if job != nil || res.Verdict != scan.CheckUnknown {
					t.Fatal("room")
				}
			} else if v := verdictOf(t, c, path, id); v != "unknown" {
				t.Fatal(v)
			}
			if n := m.checks.missedCount(); n != 0 {
				t.Fatalf("counted before the later check: %d", n)
			}
			f.answer(path, tc.second, "", "slow")
			changed(t, m, c, path)
			if n := m.checks.missedCount(); n != tc.want {
				t.Errorf("counted %d", n)
			}
		})
	}
}

func TestMonitorSavedFindingIsTriedAgainOnTheLook(t *testing.T) {
	for name, fails := range map[string]int{"once": 1, "thirty times": 31, "for good": 100} {
		t.Run(name, func(t *testing.T) {
			s := tempStore(t)
			path, id := tempFile(t, "bad")
			d := identityOfMsg(id)
			if err := s.Save([]SavedFinding{{ID: strings.Repeat("1", 32), Path: path, Dev: d.Dev, Ino: d.Ino, Size: d.Size,
				CtimeSec: d.CtimeSec, CtimeNsec: d.CtimeNsec, SHA256: testSHA, Family: "Fam", Group: groupMalware}}); err != nil {
				t.Fatal(err)
			}
			now := time.Unix(1000, 0)
			f := newFake(1)
			f.answer(path, scan.CheckUnknown, "", "slow")
			m, err := NewMonitorHub(MonitorConfig{Build: fakeBuild, Team: fakeTeam, Saved: s, Load: loads(f),
				Now: func() time.Time { return now }, Log: func(string) {}})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(m.Close)
			settled(t, m)
			idle(t, m)
			if more := appCall(t, m, OpMonitorFound, "")["more"]; more != float64(1) {
				t.Fatalf("more %v", more)
			}
			for i := 1; i <= 40; i++ {
				if i == fails {
					says(f, path, scan.CheckMalware, testSHA)
				}
				now = now.Add(lookEvery)
				m.lookForGone()
				idle(t, m)
			}
			listed := items(t, m)
			switch {
			case fails < 31:
				if len(listed) != 1 || listed[0]["id"] != strings.Repeat("1", 32) {
					t.Fatalf("%v", listed)
				}
			default:
				// 30 tries of the look and none after. The start has one check, or
				// two when the first rules come while it runs.
				n := len(f.seen())
				for range 5 {
					now = now.Add(lookEvery)
					m.lookForGone()
					idle(t, m)
				}
				if len(listed) != 0 || n < 31 || n > 32 || len(f.seen()) != n || appCall(t, m, OpMonitorFound, "")["more"] != float64(1) {
					t.Fatalf("%d and %d checks, %v", n, len(f.seen()), listed)
				}
			}
		})
	}
}

func TestMonitorCleanedHeldFileIsReleased(t *testing.T) {
	for _, via := range []string{"look", "stopped"} {
		t.Run(via, func(t *testing.T) {
			now := time.Unix(1000, 0)
			m, c, p, f := signerHub(t, MonitorConfig{Now: func() time.Time { return now }})
			bad, id := tempFile(t, "bad")
			says(f, bad, scan.CheckMalware, testSHA)
			verdictOf(t, c, bad, id)
			if err := os.WriteFile(bad, []byte("fine now"), 0o600); err != nil {
				t.Fatal(err)
			}
			says(f, bad, scan.CheckClean, strings.Repeat("c", 64))
			p.take()
			if via == "look" {
				m.lookForGone()
				idle(t, m)
			} else {
				stop(t, c, bad, identityNow(t, bad), "")
			}
			if len(m.held.entries) != 0 || released(p.take()) == 0 {
				t.Errorf("%d listed", len(m.held.entries))
			}
		})
	}
}

func TestMonitorGoneFilesBeyondTheListLeaveTheCount(t *testing.T) {
	m, _, _ := heldHub(t, MonitorConfig{})
	res := harm(scan.CheckUnwanted, "/nowhere/u", scan.FileID{Ino: 1})
	add(m, res)
	for i := range maxHeld {
		add(m, harm(scan.CheckMalware, fmt.Sprintf("/nowhere/%d", i), scan.FileID{Ino: uint64(i + 2)}))
	}
	if len(m.held.unlisted) != 1 {
		t.Fatal(len(m.held.unlisted))
	}
	if r := appCall(t, m, OpMonitorFound, ""); len(m.held.unlisted) != 0 || r["more"] != float64(0) {
		t.Errorf("%v", r["more"])
	}
}

func TestMonitorSavedIDIsOnlyForTheSameFile(t *testing.T) {
	s := tempStore(t)
	path, id := tempFile(t, "bad")
	d := identityOfMsg(id)
	saved := strings.Repeat("1", 32)
	if err := s.Save([]SavedFinding{{ID: saved, Path: path, Dev: d.Dev, Ino: d.Ino + 1<<60, Size: d.Size, CtimeSec: d.CtimeSec,
		CtimeNsec: d.CtimeNsec, SHA256: testSHA, Family: "Fam", Group: groupMalware, Started: true, Stopped: 4}}); err != nil {
		t.Fatal(err)
	}
	f := newFake(1)
	says(f, path, scan.CheckMalware, strings.Repeat("b", 64))
	m := restart(t, s, f)
	it := items(t, m)
	if len(it) != 1 || it[0]["id"] == saved || it[0]["started"] != false || it[0]["stopped"] != float64(0) {
		t.Fatalf("%v", it)
	}
}

func TestMonitorFindingOfAFolderThatMovedInIsListedAtOnce(t *testing.T) {
	m, c, _, f := signerHub(t, MonitorConfig{})
	d := watched(t)
	x := filepath.Join(d, "a", "x")
	files(t, filepath.Join(d, "a"), 0)
	if err := os.WriteFile(x, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	says(f, x, scan.CheckMalware, testSHA)
	verdictOf(t, c, x, identityNow(t, x))
	was := items(t, m)[0]["id"]
	moved := rename(t, d, "a", "b")
	// The folder is what moved: the remembered verdict answers for the file.
	monCall(t, c, bare(filepath.Dir(moved), ""))
	idle(t, m)
	if it := items(t, m); len(it) != 1 || it[0]["id"] != was || it[0]["path"] != moved || it[0]["held"] != true {
		t.Fatalf("%v", it)
	}
	if n := m.checks.missedCount(); n != 0 || len(f.seen()) != 1 {
		t.Errorf("missed %d, %d checks", n, len(f.seen()))
	}
}

func TestMonitorDeletedFileDoesNotComeBack(t *testing.T) {
	now := time.Unix(1000, 0)
	m, c, _, f := signerHub(t, MonitorConfig{Now: func() time.Time { return now }})
	_, x, id := folderA(t, m, c, f)
	monCall(t, c, identityReq(OpMonitorStarted, x, id, ""))
	was := items(t, m)[0]["id"]
	if err := os.Remove(x); err != nil {
		t.Fatal(err)
	}
	r := appCall(t, m, OpMonitorFound, "")
	if len(r["items"].([]any)) != 0 || r["more"] != float64(0) {
		t.Fatalf("shown or counted: %v", r)
	}
	if n := len(m.held.snapshot()); n != 1 {
		t.Fatalf("%d to be saved", n)
	}
	now = now.Add(goneFor)
	m.lookForGone()
	if n := len(m.held.snapshot()); n != 0 || len(m.held.gone) != 0 {
		t.Fatalf("%d still saved", n)
	}
	// Another file at the old path gets no id and no mark.
	if err := os.WriteFile(x, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	verdictOf(t, c, x, identityNow(t, x))
	if it := items(t, m); len(it) != 1 || it[0]["id"] == was || it[0]["started"] != false {
		t.Errorf("%v", it)
	}
}

func TestMonitorKeptFileStaysKeptAndOnlyIt(t *testing.T) {
	for _, lookFirst := range []bool{false, true} {
		t.Run(fmt.Sprint("look first ", lookFirst), func(t *testing.T) {
			keep := &memKeep{}
			m, c, _, f := signerHub(t, MonitorConfig{Kept: keep})
			root, x, id := folderA(t, m, c, f)
			monCall(t, c, identityReq(OpMonitorStarted, x, id, ""))
			was := items(t, m)[0]["id"].(string)
			appCall(t, m, OpMonitorKeep, was)
			moved := rename(t, root, "a", "b")
			// Another file at the old path: other content, so not kept by hash.
			if err := os.Mkdir(filepath.Dir(x), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(x, []byte("y"), 0o600); err != nil {
				t.Fatal(err)
			}
			says(f, x, scan.CheckMalware, strings.Repeat("b", 64))
			if lookFirst {
				m.lookForGone()
				if len(m.held.entries) != 0 {
					t.Fatal("still listed")
				}
				verdictOf(t, c, x, identityNow(t, x))
				changed(t, m, c, moved)
			} else {
				changed(t, m, c, moved)
				verdictOf(t, c, x, identityNow(t, x))
			}
			got := map[any]msg{}
			for _, it := range items(t, m) {
				got[it["path"]] = it
			}
			a, b := got[x], got[moved]
			if len(got) != 2 || b["id"] != was || b["kept"] != true || b["held"] != false || b["started"] != true {
				t.Fatalf("the moved file: %v", got)
			}
			if a["id"] == was || a["kept"] != false || a["held"] != true || a["started"] != false {
				t.Errorf("the other file: %v", a)
			}
			matcher, err := keep.Matcher()
			if err != nil || !matcher.Has(testSHA, moved) || matcher.Has(testSHA, x) {
				t.Errorf("the keep list did not follow: %v", err)
			}
		})
	}
}

func TestMonitorRenameThenRestart(t *testing.T) {
	for _, keep := range []*memKeep{nil, {}} {
		s := tempStore(t)
		f := newFake(1)
		cfg := MonitorConfig{Saved: s, Load: loads(f), SaveAfter: noDelay}
		if keep != nil {
			cfg.Kept = keep
		}
		m, c, _ := heldHub(t, cfg)
		settled(t, m)
		root, x, id := folderA(t, m, c, f)
		monCall(t, c, identityReq(OpMonitorStarted, x, id, ""))
		was := items(t, m)[0]["id"].(string)
		if keep != nil {
			appCall(t, m, OpMonitorKeep, was)
		}
		m.Close()
		moved := rename(t, root, "a", "b")
		m2, c2, _ := heldHub(t, cfg)
		settled(t, m2)
		idle(t, m2)
		if r := appCall(t, m2, OpMonitorFound, ""); len(r["items"].([]any)) != 0 || r["more"] != float64(0) {
			t.Fatalf("%v", r)
		}
		changed(t, m2, c2, moved)
		it := items(t, m2)
		if len(it) != 1 || it[0]["id"] != was || it[0]["path"] != moved || it[0]["started"] != true || it[0]["kept"] != (keep != nil) {
			t.Fatalf("%v", it)
		}
	}
}

func TestMonitorDroppedEntriesAreBounded(t *testing.T) {
	m, _, _ := heldHub(t, MonitorConfig{})
	for i := range maxGone + 1 {
		add(m, harm(scan.CheckUnwanted, fmt.Sprintf("/nowhere/%d", i), scan.FileID{Ino: uint64(i + 1)}))
		items(t, m)
	}
	if len(m.held.gone) != maxGone || m.held.goneLocked(nodeOf(scan.FileID{Ino: 1})) >= 0 {
		t.Errorf("%d remembered", len(m.held.gone))
	}
}

func TestMonitorHarmfulProgramInALargeAppThatMovedInIsListed(t *testing.T) {
	m, c, _, f := signerHub(t, MonitorConfig{})
	d := watched(t)
	macos := filepath.Join(d, "Some.app", "Contents", "MacOS")
	files(t, macos, 1500)
	run := filepath.Join(macos, "run")
	if err := os.WriteFile(run, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	says(f, run, scan.CheckMalware, testSHA)
	monCall(t, c, bare(filepath.Join(d, "Some.app"), ""))
	idle(t, m)
	if it := items(t, m); len(it) != 1 || it[0]["path"] != run {
		t.Fatalf("%v", it)
	}
	// After the first thousand only what can be run was read, and nothing is
	// left unchecked.
	if len(f.seen()) > scan.MaxFolderEntries+1 || m.checks.missedCount() != 0 {
		t.Errorf("%d checks, missed %d", len(f.seen()), m.checks.missedCount())
	}
}

// A held file that was moved and is no longer harmful is released, also when its
// entry was dropped first. The monitor would hold it for good otherwise.
func TestMonitorMovedFileThatIsCleanNowIsReleased(t *testing.T) {
	for _, lookFirst := range []bool{false, true} {
		t.Run(fmt.Sprint("look first ", lookFirst), func(t *testing.T) {
			m, c, p, f := signerHub(t, MonitorConfig{})
			root, x, _ := folderA(t, m, c, f)
			if err := os.WriteFile(x, []byte("fine now"), 0o600); err != nil {
				t.Fatal(err)
			}
			moved := rename(t, root, "a", "b")
			says(f, moved, scan.CheckClean, strings.Repeat("c", 64))
			if lookFirst {
				m.lookForGone()
			}
			p.take()
			changed(t, m, c, moved)
			if len(items(t, m)) != 0 || len(m.held.gone) != 0 || released(p.take()) == 0 {
				t.Errorf("listed %d, dropped %d", len(m.held.entries), len(m.held.gone))
			}
		})
	}
}

// A rule on the signature refused the file. A check of the content knows nothing
// of it, so a clean answer after a move ends neither the finding nor the Keep.
func TestMonitorSignerFindingGoesWithItsRenamedFolder(t *testing.T) {
	for _, lookFirst := range []bool{false, true} {
		for _, kept := range []bool{false, true} {
			t.Run(fmt.Sprint("look first ", lookFirst, " kept ", kept), func(t *testing.T) {
				m, c, p, f := signerHub(t, MonitorConfig{Kept: &memKeep{}})
				root := t.TempDir()
				root, err := filepath.EvalSymlinks(root)
				if err != nil {
					t.Fatal(err)
				}
				x := filepath.Join(root, "a", "x")
				if err := os.Mkdir(filepath.Dir(x), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(x, []byte("x"), 0o600); err != nil {
					t.Fatal(err)
				}
				says(f, x, scan.CheckClean, testSHA)
				says(f, filepath.Join(root, "b", "x"), scan.CheckClean, testSHA)
				stop(t, c, x, identityNow(t, x), byTeamExtra(badTeam))
				was := items(t, m)[0]["id"].(string)
				if kept {
					appCall(t, m, OpMonitorKeep, was)
				}
				moved := rename(t, root, "a", "b")
				if lookFirst {
					m.lookForGone()
				}
				p.take()
				changed(t, m, c, moved)
				it := items(t, m)
				if len(it) != 1 || it[0]["id"] != was || it[0]["path"] != moved || it[0]["by"] != "team" || it[0]["kept"] != kept {
					t.Fatalf("%v", it)
				}
				if !kept && released(p.take()) != 0 {
					t.Error("released")
				}
			})
		}
	}
}
