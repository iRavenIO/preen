//go:build preentest

package helper

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/protect/scan"
)

var badCD = strings.Repeat("c", 40)

const badTeam = "BADTEAM123"

// idle waits until the worker for changed files has done all that waits.
func idle(t *testing.T, m *MonitorHub) {
	t.Helper()
	done := make(chan struct{})
	m.checks.mu.Lock()
	prior := m.checks.recheckEntry
	m.checks.recheckEntry = func(id string) {
		if id == "idle" {
			// Looks and restores go after rechecks: wait until none is left.
			m.checks.mu.Lock()
			left := len(m.checks.lookOrder) + len(m.checks.restores) + len(m.checks.changed)
			m.checks.mu.Unlock()
			if left > 0 {
				time.AfterFunc(time.Millisecond, func() { m.checks.recheck("idle") })
				return
			}
			close(done)
			return
		}
		prior(id)
	}
	m.checks.mu.Unlock()
	m.checks.recheck("idle")
	recv(t, done)
	m.checks.mu.Lock()
	m.checks.recheckEntry = prior
	m.checks.mu.Unlock()
}

func stop(t *testing.T, c *MonitorConn, path string, id scan.FileID, extra string) {
	t.Helper()
	if r := monCall(t, c, identityReq(OpMonitorStopped, path, id, `,"what":"start"`+extra)); r["type"] != "ok" {
		t.Fatalf("%v", r)
	}
	idle(t, c.m)
}

func byTeamExtra(v string) string { return `,"by":"team","value":"` + v + `"` }

// signerHub has rules that call one team and one code hash malware.
func signerHub(t *testing.T, cfg MonitorConfig) (*MonitorHub, *MonitorConn, *pushes, *fakeChecker) {
	t.Helper()
	f := newFake(3)
	cfg.Load = loads(signerFake{fakeChecker: f, teams: map[string]string{badTeam: "Signed"}, hashes: map[string]string{badCD: "Hashed"}})
	// The look for new rules is first asked for when the first load has ended,
	// its recheck of the list with it: without this wait a late one drops the
	// paths a test makes up.
	loaded := make(chan struct{})
	done := sync.OnceFunc(func() { close(loaded) })
	cfg.After = func(time.Duration) <-chan time.Time {
		done()
		return nil
	}
	m, c, p := heldHub(t, cfg)
	recv(t, loaded)
	settled(t, m)
	return m, c, p, f
}

func released(ms []msg) (n int) {
	for _, m := range ms {
		if m["type"] == "monitor_release" {
			n++
		}
	}
	return n
}

func TestMonitorStoppedUnlistedFileIsListed(t *testing.T) {
	m, c, p, f := signerHub(t, MonitorConfig{})
	bad, id := tempFile(t, "bad")
	says(f, bad, scan.CheckMalware, testSHA)
	stop(t, c, bad, id, `,"by":"file"`)
	it := items(t, m)
	if len(it) != 1 || it[0]["stopped"] != float64(1) || it[0]["by"] != "file" || it[0]["held"] != true {
		t.Fatalf("%v", it)
	}
	if !strings.Contains(types(p.take()), "monitor_hold") {
		t.Error("no hold")
	}
	// Removed from the list and stopped again: listed from memory.
	m.held.mu.Lock()
	m.held.removeLocked(m.held.entries[0])
	m.held.mu.Unlock()
	reads := len(f.seen())
	stop(t, c, bad, id, "")
	if len(items(t, m)) != 1 || len(f.seen()) != reads {
		t.Errorf("not listed from memory: %d reads", len(f.seen())-reads)
	}
	// Negative: a clean file, another version and a path with nothing add none.
	fine, fineID := tempFile(t, "fine")
	other := id
	other.Size++
	says(f, fine, scan.CheckClean, testSHA)
	stop(t, c, fine, fineID, "")
	stop(t, c, fine, other, "")
	stop(t, c, fine+"no", fineID, "")
	if len(items(t, m)) != 1 {
		t.Errorf("%v", items(t, m))
	}
}

func TestMonitorStoppedBySigner(t *testing.T) {
	keep := &memKeep{}
	var lines []string
	var mu sync.Mutex
	m, c, p, f := signerHub(t, MonitorConfig{Kept: keep, Log: func(s string) { mu.Lock(); lines = append(lines, s); mu.Unlock() }})
	app, id := tempFile(t, "app")
	says(f, app, scan.CheckClean, testSHA)
	// Negative: a signer no rule names lists nothing and logs one line.
	stop(t, c, app, id, byTeamExtra("GOODTEAM12"))
	stop(t, c, app, id, `,"by":"cdhash","value":"`+strings.Repeat("d", 40)+`"`)
	if len(items(t, m)) != 0 || len(lines) != 2 {
		t.Fatalf("%v %v", items(t, m), lines)
	}
	stop(t, c, app, id, byTeamExtra(badTeam))
	it := items(t, m)
	if len(it) != 1 || it[0]["family"] != "Signed" || it[0]["by"] != "team" || it[0]["group"] != "malware" || it[0]["sha256"] != testSHA {
		t.Fatalf("%v", it)
	}
	// A check of the same content does not clear what the signature says.
	for _, i := range m.held.owedAll() {
		m.checks.recheck(i)
	}
	idle(t, m)
	if len(items(t, m)) != 1 || verdictOf(t, c, app, id) != "malware" {
		t.Fatalf("cleared by content: %v", items(t, m))
	}
	p.take()
	if r := appCall(t, m, OpMonitorKeep, it[0]["id"].(string)); r["type"] != "ok" {
		t.Fatalf("%v", r)
	}
	if released(p.take()) != 1 || verdictOf(t, c, app, id) != "clean" || len(keep.m) != 1 {
		t.Error("keep did not release the one version")
	}
	cd, cdID := tempFile(t, "cd")
	says(f, cd, scan.CheckClean, strings.Repeat("b", 64))
	stop(t, c, cd, cdID, `,"by":"cdhash","value":"`+badCD+`"`)
	if it := items(t, m); len(it) != 2 || it[1]["family"] != "Hashed" || it[1]["held"] != true {
		t.Errorf("%v", it)
	}
}

func TestMonitorStoppedRenamedFolderMovesTheEntry(t *testing.T) {
	m, c, p, f := signerHub(t, MonitorConfig{})
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	a, b := filepath.Join(root, "a"), filepath.Join(root, "b")
	if err := os.Mkdir(a, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(a, "x"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	id := identityNow(t, filepath.Join(a, "x"))
	says(f, filepath.Join(a, "x"), scan.CheckMalware, testSHA)
	stop(t, c, filepath.Join(a, "x"), id, "")
	was := items(t, m)[0]["id"]
	if err := os.Rename(a, b); err != nil {
		t.Fatal(err)
	}
	p.take()
	stop(t, c, filepath.Join(b, "x"), id, "")
	it := items(t, m)
	if len(it) != 1 || it[0]["id"] != was || it[0]["path"] != filepath.Join(b, "x") || it[0]["stopped"] != float64(2) {
		t.Fatalf("%v", it)
	}
	if ms := p.take(); types(ms) != "monitor_hold" || released(ms) != 0 {
		t.Errorf("%s", types(ms))
	}
}

func TestMonitorStartedBeforeTheCheckEnded(t *testing.T) {
	m, c, _, f := signerHub(t, MonitorConfig{})
	bad, id := tempFile(t, "bad")
	fine, fineID := tempFile(t, "fine")
	says(f, bad, scan.CheckMalware, testSHA)
	// Negative: it makes no entry by itself, nor reads.
	for path, i := range map[string]scan.FileID{bad: id, fine: fineID} {
		monCall(t, c, identityReq(OpMonitorStarted, path, i, ""))
	}
	idle(t, m)
	if len(items(t, m)) != 0 || len(f.seen()) != 0 {
		t.Fatal("made by a start alone")
	}
	verdictOf(t, c, bad, id)
	verdictOf(t, c, fine, fineID)
	it := items(t, m)
	if len(it) != 1 || it[0]["started"] != true {
		t.Fatalf("%v", it)
	}
	// A new version of the same file keeps the mark: the program may still run.
	if err := os.WriteFile(bad, []byte("other content"), 0o600); err != nil {
		t.Fatal(err)
	}
	says(f, bad, scan.CheckMalware, strings.Repeat("b", 64))
	items(t, m)
	idle(t, m)
	if it := items(t, m); it[0]["started"] != true {
		t.Errorf("%v", it)
	}
	monCall(t, c, identityReq(OpMonitorStarted, bad, identityNow(t, bad), ""))
	if it := items(t, m); it[0]["started"] != true {
		t.Errorf("%v", it)
	}
}

func TestMonitorKeepNamesWhatWasSeen(t *testing.T) {
	keep := &memKeep{}
	m, _, p, _ := signerHub(t, MonitorConfig{Kept: keep})
	path, id := tempFile(t, "x")
	add(m, harm(scan.CheckMalware, path, id))
	find := items(t, m)[0]["id"].(string)
	changed := harm(scan.CheckMalware, path, id)
	changed.SHA256 = strings.Repeat("b", 64)
	add(m, changed)
	p.take()
	for _, seen := range [][2]string{{testSHA, "malware"}, {changed.SHA256, "unwanted"}, {"", "malware"}} {
		r := parse(t, m.appRequest(Request{Op: OpMonitorKeep, Finding: find, SHA256: seen[0], Group: seen[1]}))
		wantErr(t, r, CodeChanged)
		if r["message"] != "The file changed since it was shown." {
			t.Errorf("%v", r)
		}
	}
	if len(keep.m) != 0 || len(p.take()) != 0 || items(t, m)[0]["held"] != true {
		t.Fatal("released or stored")
	}
	if r := parse(t, m.appRequest(Request{Op: OpMonitorKeep, Finding: find, SHA256: changed.SHA256, Group: "malware"})); r["type"] != "ok" {
		t.Errorf("%v", r)
	}
}

func TestMonitorNewOpsAreRefusedWhereTheyDoNotBelong(t *testing.T) {
	_, c := checkHub(t, MonitorConfig{})
	id := scan.FileID{Dev: 1, Ino: 2, Size: 3, CtimeSec: 4, CtimeNsec: 5}
	stopped := func(extra string) string { return identityReq(OpMonitorStopped, "/a", id, `,"what":"start"`+extra) }
	for _, raw := range []string{
		stopped(`,"by":"path"`), stopped(`,"by":null`), stopped(`,"by":"team"`), stopped(`,"by":"file","value":"x"`),
		stopped(`,"value":"` + badTeam + `"`), stopped(byTeamExtra("short")), stopped(`,"by":"cdhash","value":"` + badTeam + `"`),
		identityReq(OpMonitorStarted, "/a", id, `,"what":"start"`), identityReq(OpMonitorStarted, "a", id, ""),
		`{"op":"monitor_started","path":"/a"}`, `{"op":"monitor_keep","finding":"a","sha256":"","group":"malware"}`,
	} {
		if r := monCall(t, c, raw); r["type"] != "error" {
			t.Errorf("%s: %v", raw, r)
		}
	}
	for _, raw := range []string{
		identityReq(OpMonitorStarted, "/a", id, ""), stopped(""),
		`{"op":"monitor_keep","finding":"a"}`, `{"op":"monitor_keep","finding":"a","sha256":""}`,
		`{"op":"monitor_keep","finding":"a","group":"malware"}`, `{"op":"monitor_keep","finding":"a","sha256":"AB","group":"malware"}`,
		`{"op":"monitor_keep","finding":"a","sha256":"","group":"clean"}`, `{"op":"monitor_keep","finding":"a","sha256":null,"group":"malware"}`,
		`{"op":"monitor_unkeep","finding":"a","sha256":""}`,
	} {
		if _, err := Decode([]byte(raw)); err == nil {
			t.Errorf("the app's service took %s", raw)
		}
	}
}

func TestMonitorLimitCountsMore(t *testing.T) {
	m, c, p, f := signerHub(t, MonitorConfig{})
	id := func(i int) scan.FileID { return scan.FileID{Ino: uint64(i + 1)} }
	res := func(i int) scan.CheckResult { return harm(scan.CheckMalware, fmt.Sprintf("/x/%d", i), id(i)) }
	// found would prune these paths, which do not exist.
	listed := func() (int, int) {
		m.held.mu.Lock()
		defer m.held.mu.Unlock()
		return len(m.held.entries), len(m.held.unlisted)
	}
	for i := range 501 {
		add(m, res(i))
	}
	if l, u := listed(); l != 500 || u != 1 {
		t.Fatalf("%d %d", l, u)
	}
	for i := range 3000 {
		add(m, res(i))
		add(m, res(i))
	}
	if l, u := listed(); l != 500 || u != 2500 {
		t.Fatalf("%d %d", l, u)
	}
	p.take()
	held := 0
	m.sendTable(nil, nil)
	for _, part := range p.take() {
		if part["type"] == "monitor_table" {
			held += len(part["held"].([]any))
		}
	}
	if held != 3000 {
		t.Errorf("%d held in the table", held)
	}
	if v := m.held.judge(scan.CheckResult{Verdict: scan.CheckClean, Path: "/x/2999", ID: id(2999)}); v.Verdict != scan.CheckMalware {
		t.Errorf("not held: %v", v.Verdict)
	}
	m.held.mu.Lock()
	m.held.removeLocked(m.held.entries[0])
	m.held.mu.Unlock()
	last, lastID := tempFile(t, "last")
	m.held.mu.Lock()
	for len(m.held.entries) < maxHeld {
		m.held.insertLocked(&heldEntry{id: newFindingID(), path: "/fill", group: groupMalware})
	}
	m.held.mu.Unlock()
	add(m, harm(scan.CheckMalware, last, lastID))
	_, before := listed()
	m.held.mu.Lock()
	m.held.removeLocked(m.held.entries[0])
	m.held.mu.Unlock()
	says(f, last, scan.CheckMalware, testSHA)
	stop(t, c, last, lastID, "")
	if l, u := listed(); l != 500 || u != before-1 {
		t.Errorf("the free place was not filled: %d %d", l, u)
	}
}

func TestMonitorFoundFitsInAMessage(t *testing.T) {
	m, _, _ := heldHub(t, MonitorConfig{})
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var newest string
	for i := range 400 {
		newest = filepath.Join(dir, fmt.Sprintf("%d", i))
		if err := os.WriteFile(newest, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		res := harm(scan.CheckMalware, newest, identityNow(t, newest))
		res.Desc = strings.Repeat("<", 600)
		add(m, res)
	}
	raw := m.appRequest(Request{Op: OpMonitorFound})
	var got struct {
		Items []foundItem `json:"items"`
		More  int         `json:"more"`
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if len(raw) > MaxMessage || len(got.Items) == 0 || len(got.Items)+got.More != 400 || got.Items[len(got.Items)-1].Path != newest {
		t.Errorf("%d bytes, %d items, %d more", len(raw), len(got.Items), got.More)
	}
}

func TestMonitorGoneFilesLeaveOnStatus(t *testing.T) {
	now := time.Unix(1000, 0)
	m, _, p := heldHub(t, MonitorConfig{Now: func() time.Time { return now }})
	path, id := tempFile(t, "x")
	other, otherID := tempFile(t, "y")
	add(m, harm(scan.CheckMalware, path, id))
	add(m, harm(scan.CheckMalware, other, otherID))
	m.lookForGone()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	p.take()
	seq := m.held.seqNow()
	now = now.Add(9 * time.Second)
	m.lookForGone()
	if m.held.seqNow() != seq {
		t.Fatal("looked too soon")
	}
	now = now.Add(time.Second)
	m.lookForGone()
	if m.held.seqNow() != seq+1 || len(m.held.entries) != 1 || m.held.entries[0].path != other {
		t.Errorf("%d listed", len(m.held.entries))
	}
	// A file that was moved keeps its identity: it is not released.
	if released(p.take()) != 0 {
		t.Error("released")
	}
}

func TestMonitorStopKeepPruneAndCheckAtOnce(t *testing.T) {
	m, c, _, f := signerHub(t, MonitorConfig{Kept: &memKeep{}, Saved: tempStore(t)})
	path, id := tempFile(t, "x")
	says(f, path, scan.CheckMalware, testSHA)
	add(m, harm(scan.CheckMalware, path, id))
	find := items(t, m)[0]["id"].(string)
	var wg sync.WaitGroup
	for _, do := range []func(){
		func() { c.Handle([]byte(identityReq(OpMonitorStopped, path, id, `,"what":"start"`)), nil) },
		func() {
			c.Handle([]byte(identityReq(OpMonitorStopped, path, id, `,"what":"start"`+byTeamExtra(badTeam))), nil)
		},
		func() { c.Handle([]byte(identityReq(OpMonitorStarted, path, id, "")), nil) },
		func() { c.Handle([]byte(identityReq(OpMonitorCheck, path, id, "")), nil) },
		func() { m.appRequest(Request{Op: OpMonitorKeep, Finding: find, SHA256: testSHA, Group: "malware"}) },
		func() { m.appRequest(Request{Op: OpMonitorUnkeep, Finding: find}) },
		func() { m.appRequest(Request{Op: OpMonitorFound}) },
		func() { m.lookForGone() },
		func() { m.held.snapshot() },
	} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 100 {
				do()
			}
		}()
	}
	wg.Wait()
	idle(t, m)
	if len(items(t, m)) != 1 {
		t.Errorf("%v", items(t, m))
	}
}

func TestMonitorReplacedConnectionCannotTell(t *testing.T) {
	m, c, _, f := signerHub(t, MonitorConfig{})
	path, id := tempFile(t, "x")
	says(f, path, scan.CheckMalware, testSHA)
	c2 := dialMonitor(t, m)
	monCall(t, c2, monHello)
	for _, raw := range []string{identityReq(OpMonitorStarted, path, id, ""), identityReq(OpMonitorStopped, path, id, `,"what":"start"`)} {
		wantErr(t, monCall(t, c, raw), CodeReplaced)
	}
	idle(t, m)
	if len(items(t, m)) != 0 {
		t.Fatal("the replaced monitor was taken")
	}
	stop(t, c2, path, id, "")
	if len(items(t, m)) != 1 {
		t.Error("not listed")
	}
}

func TestMonitorSignerEntryWhenTheFileOrTheRulesChange(t *testing.T) {
	m, c, p, f := signerHub(t, MonitorConfig{})
	path, id := tempFile(t, "app")
	says(f, path, scan.CheckClean, testSHA)
	stop(t, c, path, id, byTeamExtra(badTeam))
	// Other content: the new version is not released, its signer may be the same.
	if err := os.WriteFile(path, []byte("an update"), 0o600); err != nil {
		t.Fatal(err)
	}
	now := identityNow(t, path)
	says(f, path, scan.CheckClean, strings.Repeat("b", 64))
	p.take()
	items(t, m)
	idle(t, m)
	if len(items(t, m)) != 0 {
		t.Fatalf("%v", items(t, m))
	}
	for _, x := range p.take() {
		if x["type"] == "monitor_release" && x["size"] == float64(now.Size) {
			t.Error("the new version was released")
		}
	}
	// The rule leaves: the version it named is released.
	says(f, path, scan.CheckClean, testSHA)
	stop(t, c, path, now, byTeamExtra(badTeam))
	p.take()
	setRules(m, signerFake{fakeChecker: f}, 4)
	for _, i := range m.held.owedAll() {
		m.checks.recheck(i)
	}
	idle(t, m)
	if len(items(t, m)) != 0 || released(p.take()) == 0 {
		t.Errorf("%v", items(t, m))
	}
}
