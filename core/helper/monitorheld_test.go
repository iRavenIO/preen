//go:build preentest

package helper

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/iRavenIO/preen/core/protect/ignore"
	"github.com/iRavenIO/preen/core/protect/scan"
)

// memKeep is a keep list in memory that can be made to fail.
type memKeep struct {
	mu                        sync.Mutex
	m                         ignore.Matcher
	noRead, noAdd, noRemove   bool
	matcherCalls, addedRemove int
}

func (k *memKeep) Matcher() (ignore.Matcher, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.matcherCalls++
	if k.noRead {
		return nil, errors.New("damaged")
	}
	out := ignore.Matcher{}
	for e := range k.m {
		out[e] = true
	}
	return out, nil
}

func (k *memKeep) Add(e ignore.Entry) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.addedRemove++
	if k.noAdd {
		return errors.New("full")
	}
	if k.m == nil {
		k.m = ignore.Matcher{}
	}
	k.m[e] = true
	return nil
}

func (k *memKeep) Remove(e ignore.Entry) (bool, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.addedRemove++
	if k.noRemove {
		return false, errors.New("read only")
	}
	had := k.m[e]
	delete(k.m, e)
	return had, nil
}

// pushes records what the monitor is sent.
type pushes struct {
	mu  sync.Mutex
	all []msg
	raw [][]byte
}

func (p *pushes) event(b []byte) {
	var m msg
	if err := json.Unmarshal(b, &m); err != nil {
		panic(err)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.all = append(p.all, m)
	p.raw = append(p.raw, b)
}

// take gives what came since the last take.
func (p *pushes) take() []msg {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := p.all
	p.all, p.raw = nil, nil
	return out
}

func types(ms []msg) string {
	var out []string
	for _, m := range ms {
		out = append(out, m["type"].(string))
	}
	return strings.Join(out, ",")
}

// heldHub is a hub whose monitor has said hello and takes pushes.
func heldHub(t *testing.T, cfg MonitorConfig) (*MonitorHub, *MonitorConn, *pushes) {
	t.Helper()
	cfg.Build, cfg.Team = fakeBuild, fakeTeam
	if cfg.Log == nil {
		cfg.Log = func(string) {}
	}
	m, err := NewMonitorHub(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	c := dialMonitor(t, m)
	p := &pushes{}
	c.Handle([]byte(monHello), p.event)
	return m, c, p
}

func tempFile(t *testing.T, name string) (string, scan.FileID) {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(name), 0o600); err != nil {
		t.Fatal(err)
	}
	id, err := scan.IdentityOf(path)
	if err != nil {
		t.Fatal(err)
	}
	return path, id
}

var testSHA = strings.Repeat("a", 64)

func harm(v scan.CheckVerdict, path string, id scan.FileID) scan.CheckResult {
	return scan.CheckResult{Verdict: v, Path: path, ID: id, SHA256: testSHA, Family: "Fam", RuleID: "r", Source: "s", Severity: "high", Desc: "d"}
}

// add is what a finished check does.
func add(m *MonitorHub, res scan.CheckResult) { m.checks.hold(res) }

func identityReq(op, path string, id scan.FileID, extra string) string {
	return fmt.Sprintf(`{"op":%q,"path":%q,"dev":%d,"ino":%d,"size":%d,"ctime_sec":%d,"ctime_nsec":%d%s}`,
		op, path, int64(id.Dev), id.Ino, id.Size, id.CtimeSec, id.CtimeNsec, extra)
}

// appCall is a request of the app on the list, past the gate.
func appCall(t *testing.T, m *MonitorHub, op, finding string) msg {
	t.Helper()
	req := Request{Op: op, Finding: finding}
	if op == OpMonitorKeep {
		// The app names what it was shown.
		m.held.mu.Lock()
		if e := m.held.byIDLocked(finding); e != nil {
			req.SHA256, req.Group = e.sha256, e.group
		}
		m.held.mu.Unlock()
	}
	return parse(t, m.appRequest(req))
}

func items(t *testing.T, m *MonitorHub) []msg {
	t.Helper()
	var out []msg
	for _, x := range appCall(t, m, OpMonitorFound, "")["items"].([]any) {
		out = append(out, msg(x.(map[string]any)))
	}
	return out
}

func verdictOf(t *testing.T, c *MonitorConn, path string, id scan.FileID) string {
	t.Helper()
	return monCall(t, c, identityReq(OpMonitorCheck, path, id, ""))["verdict"].(string)
}

func TestMonitorHeldMalwareIsHeldAndUnwantedIsNot(t *testing.T) {
	f := newFake(7)
	bad, badID := tempFile(t, "bad")
	ad, adID := tempFile(t, "ad")
	f.answers[bad] = harm(scan.CheckMalware, "", scan.FileID{})
	f.answers[ad] = harm(scan.CheckUnwanted, "", scan.FileID{})
	m, c, p := heldHub(t, MonitorConfig{Load: loads(f)})
	if v := verdictOf(t, c, bad, badID); v != "malware" {
		t.Fatalf("verdict %s", v)
	}
	if v := verdictOf(t, c, ad, adID); v != "unwanted" {
		t.Fatalf("verdict %s", v)
	}
	var holds []msg
	for _, x := range p.take() {
		if x["type"] != "monitor_table" {
			holds = append(holds, x)
		}
	}
	want := msg{"type": "monitor_hold", "path": bad, "dev": float64(int64(badID.Dev)), "ino": float64(badID.Ino), "size": float64(badID.Size),
		"ctime_sec": float64(badID.CtimeSec), "ctime_nsec": float64(badID.CtimeNsec), "family": "Fam"}
	if len(holds) != 1 || fmt.Sprint(holds[0]) != fmt.Sprint(want) {
		t.Errorf("pushed %v", holds)
	}
	got := items(t, m)
	if len(got) != 2 || got[0]["held"] != true || got[0]["group"] != "malware" || got[1]["held"] != false || got[1]["group"] != "unwanted" {
		t.Fatalf("items %v", got)
	}
	if id := got[0]["id"].(string); len(id) != 32 || id == got[1]["id"] || got[0]["sha256"] != testSHA || got[0]["kept_lasts"] != false {
		t.Errorf("item %v", got[0])
	}
}

func TestMonitorHeldAnswersMalwareWhateverTheCheckSays(t *testing.T) {
	f := newFake(7)
	m, c, _ := heldHub(t, MonitorConfig{})
	setRules(m, f, 7)
	path, id := tempFile(t, "x")
	add(m, harm(scan.CheckMalware, path, id))
	if v := verdictOf(t, c, path, id); v != "malware" {
		t.Errorf("held file answered %s", v)
	}
}

func TestMonitorHeldSamePath(t *testing.T) {
	m, _, p := heldHub(t, MonitorConfig{})
	path, id := tempFile(t, "x")
	add(m, harm(scan.CheckMalware, path, id))
	p.take()
	seq := m.held.seqNow()
	add(m, harm(scan.CheckMalware, path, id))
	if m.held.seqNow() != seq || len(p.take()) != 0 {
		t.Error("the same finding changed something")
	}
	// The file is still the older version: both stay.
	other := id
	// A number no file has: the next one may belong to another file, which would
	// read as moved.
	other.Ino += 1 << 60
	add(m, harm(scan.CheckMalware, path, other))
	if n := len(m.held.entries); n != 2 {
		t.Fatalf("%d entries", n)
	}
	p.take()
	// A new version of the same file: its entry takes it, and the entry of the
	// other file, which is not there, leaves without a release.
	if err := os.WriteFile(path, []byte("a longer text"), 0o600); err != nil {
		t.Fatal(err)
	}
	now, err := scan.IdentityOf(path)
	if err != nil {
		t.Fatal(err)
	}
	add(m, harm(scan.CheckMalware, path, now))
	if n := len(m.held.entries); n != 2 || m.held.entries[0].file != now {
		t.Fatalf("%d entries", n)
	}
	if items(t, m); len(m.held.entries) != 1 {
		t.Fatalf("%d entries", len(m.held.entries))
	}
	if got := types(p.take()); got != "monitor_hold" {
		t.Errorf("pushed %s", got)
	}
}

func TestMonitorKeepAndUnkeep(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	store, err := ignore.OpenAt(dir)
	if err != nil {
		t.Fatal(err)
	}
	path, id := tempFile(t, "x")
	m, c, p := heldHub(t, MonitorConfig{Kept: store})
	add(m, harm(scan.CheckMalware, path, id))
	p.take()
	it := items(t, m)[0]
	if it["kept_lasts"] != true {
		t.Fatalf("%v", it)
	}
	find := it["id"].(string)
	seq := m.held.seqNow()
	if r := appCall(t, m, OpMonitorKeep, find); r["type"] != "ok" {
		t.Fatalf("keep %v", r)
	}
	if m.held.seqNow() <= seq || types(p.take()) != "monitor_release" || verdictOf(t, c, path, id) != "clean" {
		t.Error("keep did not release")
	}
	if got := items(t, m)[0]; got["kept"] != true || got["held"] != false {
		t.Errorf("%v", got)
	}

	// A new hub with the same store does not hold it.
	m2, c2, p2 := heldHub(t, MonitorConfig{Kept: store})
	p2.take()
	add(m2, harm(scan.CheckMalware, path, id))
	if got := types(p2.take()); got != "monitor_release" {
		t.Errorf("a kept file was pushed %s", got)
	}
	if got := items(t, m2)[0]; got["kept"] != true || got["held"] != false || verdictOf(t, c2, path, id) != "clean" {
		t.Errorf("a kept file is held: %v", got)
	}
	find = items(t, m2)[0]["id"].(string)
	p2.take()
	if r := appCall(t, m2, OpMonitorUnkeep, find); r["type"] != "ok" {
		t.Fatalf("unkeep %v", r)
	}
	if types(p2.take()) != "monitor_hold" || verdictOf(t, c2, path, id) != "malware" {
		t.Error("unkeep did not hold")
	}
	if es, err := store.List(); err != nil || len(es) != 0 {
		t.Errorf("the store keeps %v %v", es, err)
	}
	wantErr(t, appCall(t, m2, OpMonitorKeep, "nothing"), CodeUnknownFinding)
	wantErr(t, appCall(t, m2, OpMonitorUnkeep, "nothing"), CodeUnknownFinding)
}

func TestMonitorKeepStoreFails(t *testing.T) {
	k := &memKeep{noAdd: true}
	path, id := tempFile(t, "x")
	m, c, p := heldHub(t, MonitorConfig{Kept: k})
	add(m, harm(scan.CheckMalware, path, id))
	p.take()
	find := items(t, m)[0]["id"].(string)
	wantErr(t, appCall(t, m, OpMonitorKeep, find), CodeFailed)
	if len(p.take()) != 0 || items(t, m)[0]["held"] != true || verdictOf(t, c, path, id) != "malware" {
		t.Error("a failed write released the file")
	}
	k.noAdd, k.noRemove = false, true
	appCall(t, m, OpMonitorKeep, find)
	p.take()
	wantErr(t, appCall(t, m, OpMonitorUnkeep, find), CodeFailed)
	if types(p.take()) != "monitor_hold" || items(t, m)[0]["held"] != true {
		t.Error("a failed unkeep did not hold")
	}
}

func TestMonitorUnreadableKeepStoreHolds(t *testing.T) {
	var logs []string
	path, id := tempFile(t, "x")
	k := &memKeep{noRead: true, m: ignore.Matcher{{SHA256: testSHA, Path: path}: true}}
	m, _, p := heldHub(t, MonitorConfig{Kept: k, Log: func(s string) { logs = append(logs, s) }})
	p.take()
	add(m, harm(scan.CheckMalware, path, id))
	add(m, harm(scan.CheckMalware, path+"2", id))
	if got := types(p.take()); got != "monitor_hold,monitor_hold" {
		t.Errorf("pushed %s", got)
	}
	if len(logs) != 1 {
		t.Errorf("logs %v", logs)
	}
}

func TestMonitorKeepWithoutHashOrStoreDoesNotLast(t *testing.T) {
	k := &memKeep{}
	path, id := tempFile(t, "x")
	for name, store := range map[string]KeepList{"no hash": k, "no store": nil} {
		m, _, _ := heldHub(t, MonitorConfig{Kept: store})
		res := harm(scan.CheckMalware, path, id)
		if store != nil {
			res.SHA256 = ""
		}
		add(m, res)
		it := items(t, m)[0]
		if r := appCall(t, m, OpMonitorKeep, it["id"].(string)); r["type"] != "ok" || it["kept_lasts"] != false {
			t.Errorf("%s: %v %v", name, r, it)
		}
		if got := items(t, m)[0]; got["held"] != false || got["kept"] != true {
			t.Errorf("%s: %v", name, got)
		}
		appCall(t, m, OpMonitorUnkeep, it["id"].(string))
		if items(t, m)[0]["held"] != true {
			t.Errorf("%s: not held again", name)
		}
	}
	if k.addedRemove != 0 {
		t.Error("the store was written with no hash")
	}
}

func TestMonitorUnwantedIsNeverPushed(t *testing.T) {
	m, _, p := heldHub(t, MonitorConfig{Kept: &memKeep{}})
	p.take()
	path, id := tempFile(t, "x")
	add(m, harm(scan.CheckUnwanted, path, id))
	find := items(t, m)[0]["id"].(string)
	appCall(t, m, OpMonitorKeep, find)
	appCall(t, m, OpMonitorUnkeep, find)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	items(t, m)
	if got := p.take(); len(got) != 0 {
		t.Errorf("pushed %v", got)
	}
}

func TestMonitorHeldLimit(t *testing.T) {
	m, _, _ := heldHub(t, MonitorConfig{})
	res := func(v scan.CheckVerdict, i int) scan.CheckResult {
		return harm(v, fmt.Sprintf("/x/%d", i), scan.FileID{Ino: uint64(i)})
	}
	add(m, res(scan.CheckMalware, 0))
	add(m, res(scan.CheckUnwanted, 1))
	add(m, res(scan.CheckMalware, 2))
	for i := 3; i < maxHeld; i++ {
		add(m, res(scan.CheckMalware, i))
	}
	add(m, res(scan.CheckMalware, maxHeld))
	// The oldest that is not held went, not the oldest.
	if len(m.held.entries) != maxHeld || m.held.entries[0].path != "/x/0" || m.held.entries[1].path != "/x/2" {
		t.Fatalf("%d %s %s", len(m.held.entries), m.held.entries[0].path, m.held.entries[1].path)
	}
	add(m, res(scan.CheckMalware, maxHeld+1))
	if len(m.held.entries) != maxHeld || len(m.held.unlisted) != 2 {
		t.Errorf("the limit: %d listed, %d counted", len(m.held.entries), len(m.held.unlisted))
	}
}

func TestMonitorStoppedCounts(t *testing.T) {
	m, c, _ := heldHub(t, MonitorConfig{})
	path, id := tempFile(t, "x")
	add(m, harm(scan.CheckMalware, path, id))
	seq := m.held.seqNow()
	other := id
	other.Ino++
	for _, raw := range []string{identityReq(OpMonitorStopped, path+"no", id, `,"what":"open"`), identityReq(OpMonitorStopped, path, other, `,"what":"open"`)} {
		if r := monCall(t, c, raw); r["type"] != "ok" {
			t.Errorf("%v", r)
		}
	}
	if m.held.seqNow() != seq || len(m.held.entries) != 1 || items(t, m)[0]["stopped"] != float64(0) || items(t, m)[0]["last_stopped"] != float64(0) {
		t.Error("an unknown file was counted")
	}
	for _, what := range []string{"start", "open"} {
		monCall(t, c, identityReq(OpMonitorStopped, path, id, `,"what":"`+what+`"`))
	}
	if it := items(t, m)[0]; it["stopped"] != float64(2) || it["last_stopped"].(float64) <= 0 || m.held.seqNow() != seq+2 {
		t.Errorf("%v", it)
	}
}

func TestMonitorStoppedDecoderAndHello(t *testing.T) {
	_, c := checkHub(t, MonitorConfig{})
	id := scan.FileID{Dev: 1, Ino: 2, Size: 3, CtimeSec: 4, CtimeNsec: 5}
	good := identityReq(OpMonitorStopped, "/a", id, `,"what":"start"`)
	if r := monCall(t, c, good); r["type"] != "ok" {
		t.Fatal(r)
	}
	for name, raw := range map[string]string{
		"no what": identityReq(OpMonitorStopped, "/a", id, ""), "null what": identityReq(OpMonitorStopped, "/a", id, `,"what":null`),
		"other what": identityReq(OpMonitorStopped, "/a", id, `,"what":"read"`), "number what": identityReq(OpMonitorStopped, "/a", id, `,"what":1`),
		"no path": strings.Replace(good, `"path":"/a",`, "", 1), "relative": strings.Replace(good, `"/a"`, `"a"`, 1),
		"no dev": strings.Replace(good, `"dev":1,`, "", 1), "no ino": strings.Replace(good, `"ino":2,`, "", 1),
		"no size": strings.Replace(good, `"size":3,`, "", 1), "no ctime_sec": strings.Replace(good, `"ctime_sec":4,`, "", 1),
		"no ctime_nsec": strings.Replace(good, `"ctime_nsec":5,`, "", 1), "extra": identityReq(OpMonitorStopped, "/a", id, `,"what":"start","gaps":1`),
		"what on check": identityReq(OpMonitorCheck, "/a", id, `,"what":"start"`),
	} {
		if r := monCall(t, c, raw); r["code"] != CodeBadRequest {
			t.Errorf("%s: %v", name, r)
		}
	}
	fresh := dialMonitor(t, c.m)
	if r := monCall(t, fresh, good); r["message"] != "monitor_hello comes first" {
		t.Errorf("before hello: %v", r)
	}
}

func TestMonitorListOpsAreTheAppsOnly(t *testing.T) {
	_, c := checkHub(t, MonitorConfig{})
	for _, raw := range []string{`{"op":"monitor_found"}`, `{"op":"monitor_keep","finding":"a","sha256":"","group":"malware"}`, `{"op":"monitor_unkeep","finding":"a"}`, `{"op":"monitor_forget","finding":"a"}`} {
		if r := monCall(t, c, raw); r["code"] != CodeBadRequest {
			t.Errorf("monitor service: %s: %v", raw, r)
		}
		if _, e := decodeMonitor([]byte(raw)); e == nil {
			t.Errorf("the monitor's decoder knows %s", raw)
		}
		if _, e := Decode([]byte(raw)); e != nil {
			t.Errorf("%s: %v", raw, e)
		}
	}
	if _, e := Decode([]byte(`{"op":"monitor_stopped"}`)); e == nil || e.Message != codeUnknownOpMessage {
		t.Errorf("monitor_stopped on the app service: %v", e)
	}
	for _, op := range []string{OpMonitorKeep, OpMonitorUnkeep, OpMonitorForget} {
		for _, rest := range []string{``, `,"finding":null`, `,"finding":""`, `,"finding":1`, `,"finding":"a b"`, `,"finding":"a\u0000"`,
			`,"finding":"` + strings.Repeat("a", MaxIDLen+1) + `"`, `,"finding":"a","path":"/etc"`, `,"finding":["a"]`} {
			raw := `{"op":"` + op + `"` + rest + `}`
			if _, e := Decode([]byte(raw)); e == nil || e.Code != CodeBadRequest {
				t.Errorf("%s: %v", raw, e)
			}
		}
	}
	for _, raw := range []string{`{"op":"monitor_found","finding":"a"}`, `{"op":"monitor_found","path":"/a"}`} {
		if _, e := Decode([]byte(raw)); e == nil {
			t.Errorf("%s accepted", raw)
		}
	}
}

func TestMonitorListOfTheApp(t *testing.T) {
	m, _, _ := heldHub(t, MonitorConfig{})
	path, id := tempFile(t, "x")
	add(m, harm(scan.CheckMalware, path, id))
	find := m.held.entries[0].id
	_, call := statusHandler(t, m)
	asks := []string{`{"op":"monitor_found"}`, `{"op":"monitor_keep","finding":"` + find + `","sha256":"` + testSHA + `","group":"malware"}`, `{"op":"monitor_unkeep","finding":"` + find + `"}`, `{"op":"monitor_forget","finding":"` + find + `"}`}
	for _, raw := range asks {
		wantErr(t, call(700, raw), CodeNotAdmin)
	}
	if m.held.entries[0].kept {
		t.Fatal("a person who is no administrator released a file")
	}
	if got := call(502, `{"op":"monitor_status"}`); got["found_seq"] != float64(1) {
		t.Errorf("status %v", got)
	}
	if got := call(502, asks[0]); got["type"] != "monitor_found" || got["seq"] != float64(1) || len(got["items"].([]any)) != 1 {
		t.Errorf("found %v", got)
	}
	if got := call(502, asks[1]); got["type"] != "ok" || !m.held.entries[0].kept {
		t.Errorf("keep %v", got)
	}
	_, bare := statusHandler(t, nil)
	for _, raw := range asks {
		wantErr(t, bare(502, raw), CodeUnsupported)
		wantErr(t, bare(700, raw), CodeNotAdmin)
	}
}

// signerFake is a checker with signers, whose look for them can be held up.
type signerFake struct {
	*fakeChecker
	teams, hashes map[string]string
	gate          chan struct{}
	asked         chan struct{}
}

func (s signerFake) Teams() map[string]string {
	if s.gate != nil {
		s.asked <- struct{}{}
		<-s.gate
	}
	return s.teams
}
func (s signerFake) CDHashes() map[string]string { return s.hashes }

// setRules puts a checker in place with no load, so that nothing is checked
// again behind the test's back.
func setRules(m *MonitorHub, f FileChecker, version uint64) {
	m.checks.mu.Lock()
	defer m.checks.mu.Unlock()
	m.checks.checker, m.checks.version, m.checks.tried = f, version, true
}

func TestMonitorTableBeforeAndAfterTheRules(t *testing.T) {
	gate := make(chan struct{})
	version := uint64(0x2a)
	m, _, p := heldHub(t, MonitorConfig{Load: func() (FileChecker, error) {
		<-gate
		return signerFake{fakeChecker: newFake(version), teams: map[string]string{"TEAM": "Fam"}}, nil
	}})
	first := p.take()
	if len(first) != 1 || first[0]["rules"] != "0000000000000000" || first[0]["last"] != true || first[0]["part"] != float64(0) {
		t.Fatalf("first %v", first)
	}
	close(gate)
	count := func() int { p.mu.Lock(); defer p.mu.Unlock(); return len(p.all) }
	until(t, "the table of the loaded rules", func() bool { return count() == 1 })
	if got := p.take()[0]; got["rules"] != "000000000000002a" || fmt.Sprint(got["teams"]) != "map[TEAM:Fam]" {
		t.Errorf("loaded %v", got)
	}
	logged := false
	m.checks.reload(&logged)
	if n := count(); n != 0 {
		t.Errorf("the same version pushed %d", n)
	}
	version = 0x2b
	m.checks.reload(&logged)
	if got := p.take(); len(got) != 1 || got[0]["rules"] != "000000000000002b" {
		t.Errorf("changed %v", got)
	}
}

func TestMonitorTableInParts(t *testing.T) {
	teams, hashes := map[string]string{}, map[string]string{}
	for i := 0; i < 3000; i++ {
		teams[fmt.Sprintf("T%09d", i)] = "Family.<name>"
		hashes[fmt.Sprintf("%040d", i)] = "Family"
	}
	s := signerFake{fakeChecker: newFake(9), teams: teams, hashes: hashes}
	m, c, _ := heldHub(t, MonitorConfig{})
	setRules(m, s, 9)
	long := "/" + strings.Repeat("<", 1000)
	for i := 0; i < 200; i++ {
		add(m, harm(scan.CheckMalware, fmt.Sprintf("%s%d", long, i), scan.FileID{Ino: uint64(i)}))
	}
	for i := 0; i < 200; i++ {
		add(m, harm(scan.CheckMalware, fmt.Sprintf("/k/%d", i), scan.FileID{Ino: uint64(1000 + i)}))
		if err := m.held.keep(m.held.entries[len(m.held.entries)-1].id, testSHA, groupMalware); err != nil {
			t.Fatal(err)
		}
	}
	p := &pushes{}
	c.Handle([]byte(monHello), p.event)
	for _, raw := range p.raw {
		if len(raw) >= MaxMessage {
			t.Errorf("a part of %d bytes", len(raw))
		}
	}
	got := map[string]int{}
	var tables []msg
	for _, x := range p.take() {
		if x["type"] == "monitor_table" {
			tables = append(tables, x)
		}
	}
	for i, x := range tables {
		if x["part"] != float64(i) || x["last"] != (i == len(tables)-1) {
			t.Errorf("part %d: %v %v", i, x["part"], x["last"])
		}
		got["teams"] += len(x["teams"].(map[string]any))
		got["cdhashes"] += len(x["cdhashes"].(map[string]any))
		got["held"] += len(x["held"].([]any))
		got["kept"] += len(x["kept"].([]any))
	}
	if len(tables) < 3 || fmt.Sprint(got) != "map[cdhashes:3000 held:200 kept:200 teams:3000]" {
		t.Errorf("%d parts %v", len(tables), got)
	}
}

// Changes that come while the table is made or sent follow it, and none is lost.
func TestMonitorTableThenChanges(t *testing.T) {
	gate, asked := make(chan struct{}), make(chan struct{}, 8)
	s := signerFake{fakeChecker: newFake(9), gate: gate, asked: asked}
	m, err := NewMonitorHub(MonitorConfig{Build: fakeBuild, Team: fakeTeam, Log: func(string) {}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	m.checks.checker, m.checks.version = s, 9
	c := dialMonitor(t, m)
	p := &pushes{}
	greeted := make(chan struct{})
	go func() { c.Handle([]byte(monHello), p.event); close(greeted) }()
	recv(t, asked) // the table is being made
	const n = 100
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			add(m, harm(scan.CheckMalware, fmt.Sprintf("/x/%d", i), scan.FileID{Ino: uint64(i)}))
		}()
		if i == n/2 {
			close(gate)
		}
	}
	wg.Wait()
	recv(t, greeted)
	all := p.take()
	if len(all) == 0 || all[0]["type"] != "monitor_table" {
		t.Fatalf("first is not the table: %s", types(all))
	}
	seen := map[string]int{}
	for i, x := range all {
		switch x["type"] {
		case "monitor_table":
			if i != 0 {
				t.Error("a second table")
			}
			for _, h := range x["held"].([]any) {
				seen[h.(map[string]any)["path"].(string)]++
			}
		case "monitor_hold":
			seen[x["path"].(string)]++
		}
	}
	if len(seen) != n {
		t.Errorf("%d of %d told", len(seen), n)
	}
	for path, times := range seen {
		if times != 1 {
			t.Errorf("%s told %d times", path, times)
		}
	}
}

// parkedInClose says whether a goroutine waits for a lock inside Close.
func parkedInClose() bool {
	buf := make([]byte, 1<<20)
	for _, g := range strings.Split(string(buf[:runtime.Stack(buf, true)]), "\n\n") {
		if strings.Contains(g, "sync.(*Mutex).Lock") && strings.Contains(g, "(*MonitorConn).Close") {
			return true
		}
	}
	return false
}

func TestMonitorCloseWaitsForAPush(t *testing.T) {
	m, c, _ := heldHub(t, MonitorConfig{})
	inPush, release := make(chan struct{}, 1), make(chan struct{})
	free := sync.OnceFunc(func() { close(release) })
	defer free()
	var armed atomic.Bool
	c.Handle([]byte(monHello), func([]byte) {
		if armed.Load() {
			inPush <- struct{}{}
			<-release
		}
	})
	armed.Store(true)
	pushed := make(chan struct{})
	go func() { add(m, harm(scan.CheckMalware, "/x/1", scan.FileID{Ino: 1})); close(pushed) }()
	recv(t, inPush)
	closed := make(chan struct{})
	go func() { c.Close(); close(closed) }()
	until(t, "Close waits", func() bool {
		select {
		case <-closed:
			t.Fatal("Close returned while a push was going on")
		default:
		}
		return parkedInClose()
	})
	free()
	recv(t, closed)
	recv(t, pushed)
}

func TestMonitorNoPushAfterClose(t *testing.T) {
	m, _ := checkHub(t, MonitorConfig{})
	for round := 0; round < 100; round++ {
		c := dialMonitor(t, m)
		var gone atomic.Bool
		event := func([]byte) {
			runtime.Gosched()
			if gone.Load() {
				t.Error("a push after Close returned")
			}
		}
		var wg sync.WaitGroup
		wg.Add(3)
		go func() { defer wg.Done(); c.Handle([]byte(monHello), event) }()
		go func() {
			defer wg.Done()
			for i := 0; i < 5; i++ {
				add(m, harm(scan.CheckMalware, fmt.Sprintf("/x/%d/%d", round, i), scan.FileID{Ino: uint64(i)}))
			}
		}()
		go func() { defer wg.Done(); c.Close(); gone.Store(true) }()
		wg.Wait()
	}
}

func TestMonitorNoPushToAReplacedOrSilentConnection(t *testing.T) {
	m, _, old := heldHub(t, MonitorConfig{})
	old.take()
	newer := dialMonitor(t, m)
	add(m, harm(scan.CheckMalware, "/x/1", scan.FileID{Ino: 1}))
	if got := old.take(); len(got) != 0 {
		t.Errorf("the replaced connection got %v", got)
	}
	p := &pushes{}
	newer.Handle([]byte(`{"op":"monitor_state","state":"on","gaps":0}`), p.event)
	add(m, harm(scan.CheckMalware, "/x/2", scan.FileID{Ino: 2}))
	if got := p.take(); len(got) != 0 {
		t.Errorf("before hello: %v", got)
	}
	newer.Handle([]byte(monHello), p.event)
	if got := p.take(); types(got) != "monitor_table" || len(got[0]["held"].([]any)) != 2 {
		t.Errorf("after hello: %v", got)
	}
	add(m, harm(scan.CheckMalware, "/x/3", scan.FileID{Ino: 3}))
	if types(p.take()) != "monitor_hold" || len(old.take()) != 0 {
		t.Error("the change went the wrong way")
	}
}

// recheckHub is a hub whose rules the test changes by hand, with one listed
// file that the rules call malware.
func recheckHub(t *testing.T, cfg MonitorConfig) (m *MonitorHub, p *pushes, f *fakeChecker, path string, id scan.FileID) {
	t.Helper()
	m, _, p = heldHub(t, cfg)
	f = newFake(1)
	setRules(m, f, 1)
	path, id = tempFile(t, "x")
	says(f, path, scan.CheckMalware, testSHA)
	add(m, harm(scan.CheckMalware, path, id))
	p.take()
	return m, p, f, path, id
}

func says(f *fakeChecker, path string, v scan.CheckVerdict, sha string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.answers[path] = scan.CheckResult{Verdict: v, SHA256: sha, Family: "Fam", RuleID: "r"}
}

// settled waits until the worker is past every re-check asked before: one more
// entry is put in line behind them.
func settled(t *testing.T, m *MonitorHub) {
	t.Helper()
	done := make(chan struct{})
	m.checks.mu.Lock()
	was := m.checks.recheckEntry
	m.checks.recheckEntry = func(id string) {
		if id == "last" {
			close(done)
			return
		}
		was(id)
	}
	m.checks.mu.Unlock()
	m.checks.recheck("last")
	recv(t, done)
	m.checks.mu.Lock()
	m.checks.recheckEntry = was
	m.checks.mu.Unlock()
}

// newRules changes the version, as a reload does.
func newRules(m *MonitorHub, f FileChecker, version uint64) {
	m.checks.mu.Lock()
	clear(m.checks.verdicts)
	m.checks.order = nil
	m.checks.mu.Unlock()
	setRules(m, f, version)
	m.checks.rulesChanged()
}

func identityNow(t *testing.T, path string) scan.FileID {
	t.Helper()
	id, err := scan.IdentityOf(path)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestMonitorNewVersionStaysHeld(t *testing.T) {
	for name, change := range map[string]func(path string) error{
		"chmod": func(path string) error { return os.Chmod(path, 0o755) },
		"append": func(path string) error {
			h, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
			if err != nil {
				return err
			}
			_, werr := h.WriteString("more")
			return errors.Join(werr, h.Close())
		},
		"hard link": func(path string) error { return os.Link(path, path+".link") },
	} {
		t.Run(name, func(t *testing.T) {
			m, p, _, path, id := recheckHub(t, MonitorConfig{})
			find := m.held.entries[0].id
			m.held.stoppedAt(path, id, "", "")
			if err := change(path); err != nil {
				t.Fatal(err)
			}
			now := identityNow(t, path)
			if now == id {
				t.Fatal("the identity did not change")
			}
			if got := items(t, m); len(got) != 1 || got[0]["held"] != true {
				t.Fatalf("items %v", got)
			}
			settled(t, m)
			got := p.take()
			if types(got) != "monitor_hold" || got[0]["ctime_nsec"] != float64(now.CtimeNsec) || got[0]["size"] != float64(now.Size) {
				t.Errorf("pushed %v", got)
			}
			e := m.held.entries
			if len(e) != 1 || e[0].file != now || e[0].id != find || e[0].stopped != 1 || !e[0].held() {
				t.Errorf("entry %+v", e[0])
			}
		})
	}
}

func TestMonitorCleanedInPlaceIsReleased(t *testing.T) {
	m, p, f, path, id := recheckHub(t, MonitorConfig{})
	if err := os.WriteFile(path, []byte("harmless now"), 0o600); err != nil {
		t.Fatal(err)
	}
	now := identityNow(t, path)
	if now.Ino != id.Ino {
		t.Fatal("not written in place")
	}
	says(f, path, scan.CheckClean, "")
	items(t, m)
	settled(t, m)
	// The version the monitor was told of.
	got := p.take()
	if types(got) != "monitor_release" || got[0]["size"] != float64(id.Size) {
		t.Errorf("pushed %v", got)
	}
	if len(m.held.entries) != 0 {
		t.Error("still listed")
	}
}

func TestMonitorGoneLeavesWithoutRelease(t *testing.T) {
	for name, change := range map[string]func(path string) error{
		"moved":   func(path string) error { return os.Rename(path, path+".moved") },
		"deleted": os.Remove,
		"link":    func(path string) error { return errors.Join(os.Remove(path), os.Symlink("/etc/hosts", path)) },
		"folder":  func(path string) error { return errors.Join(os.Remove(path), os.Mkdir(path, 0o700)) },
		"new inode": func(path string) error {
			return errors.Join(os.Rename(path, path+".old"), os.WriteFile(path, nil, 0o600))
		},
	} {
		for _, by := range []string{"found", "rules"} {
			t.Run(name+" "+by, func(t *testing.T) {
				m, p, f, path, _ := recheckHub(t, MonitorConfig{})
				if err := change(path); err != nil {
					t.Fatal(err)
				}
				seq := m.held.seqNow()
				if by == "found" {
					if got := items(t, m); len(got) != 0 {
						t.Errorf("items %v", got)
					}
				} else {
					newRules(m, f, 2)
				}
				settled(t, m)
				// Whatever waits in line counts too.
				m.held.flush()
				for _, x := range p.take() {
					if x["type"] != "monitor_table" {
						t.Errorf("pushed %v", x)
					}
				}
				// A file that is still there under another name is marked, and
				// only the app that asks for moved files is told of it.
				moved := name == "moved" || name == "new inode"
				if len(m.held.entries) != 0 != moved || m.held.seqNow() <= seq {
					t.Errorf("entries %d, moved %v", len(m.held.entries), moved)
				}
				if got := items(t, m); len(got) != 0 {
					t.Errorf("items %v", got)
				}
			})
		}
	}
}

func TestMonitorNewRulesClearAHeldFileOnce(t *testing.T) {
	m, p, f, path, _ := recheckHub(t, MonitorConfig{})
	says(f, path, scan.CheckClean, "")
	newRules(m, f, 2)
	settled(t, m)
	items(t, m)
	newRules(m, f, 3)
	settled(t, m)
	if got := types(p.take()); got != "monitor_table,monitor_release,monitor_table" {
		t.Errorf("pushed %s", got)
	}
}

func TestMonitorNewRulesMakeMalwareUnwanted(t *testing.T) {
	m, p, f, path, _ := recheckHub(t, MonitorConfig{})
	says(f, path, scan.CheckUnwanted, testSHA)
	newRules(m, f, 2)
	settled(t, m)
	if got := types(p.take()); got != "monitor_table,monitor_release" {
		t.Errorf("pushed %s", got)
	}
	if got := items(t, m); len(got) != 1 || got[0]["group"] != "unwanted" || got[0]["held"] != false {
		t.Errorf("items %v", got)
	}
}

func TestMonitorUnknownKeepsTheHold(t *testing.T) {
	m, p, f, path, _ := recheckHub(t, MonitorConfig{})
	says(f, path, scan.CheckUnknown, "")
	newRules(m, f, 2)
	settled(t, m)
	if got := types(p.take()); got != "monitor_table" || !m.held.entries[0].held() {
		t.Fatalf("pushed %s", got)
	}
	// Tried again at the next look, with the file unchanged.
	says(f, path, scan.CheckClean, "")
	items(t, m)
	settled(t, m)
	if got := types(p.take()); got != "monitor_release" || len(m.held.entries) != 0 {
		t.Errorf("pushed %s", got)
	}
}

func TestMonitorKeptFileThatChangesIsHeldAgain(t *testing.T) {
	other := strings.Repeat("b", 64)
	for name, stored := range map[string]bool{"held": false, "new hash kept": true} {
		t.Run(name, func(t *testing.T) {
			k := &memKeep{}
			m, p, f, path, _ := recheckHub(t, MonitorConfig{Kept: k})
			if err := m.held.keep(m.held.entries[0].id, m.held.entries[0].sha256, groupMalware); err != nil {
				t.Fatal(err)
			}
			if stored {
				if err := k.Add(ignore.Entry{SHA256: other, Path: path}); err != nil {
					t.Fatal(err)
				}
			}
			// The same content: still kept.
			if err := os.Chmod(path, 0o755); err != nil {
				t.Fatal(err)
			}
			items(t, m)
			settled(t, m)
			if !m.held.entries[0].kept {
				t.Fatal("the same content is held")
			}
			p.take()
			if err := os.WriteFile(path, []byte("other content"), 0o600); err != nil {
				t.Fatal(err)
			}
			says(f, path, scan.CheckMalware, other)
			items(t, m)
			settled(t, m)
			e := m.held.entries[0]
			if e.kept != stored || e.sha256 != other {
				t.Errorf("entry %+v", e)
			}
			if held := strings.Contains(types(p.take()), "monitor_hold"); held == stored {
				t.Errorf("held %v", held)
			}
		})
	}
}

func TestMonitorOneRecheckWaitsAndNoneAfterClose(t *testing.T) {
	m, _, f, path, _ := recheckHub(t, MonitorConfig{})
	open := f.gate(path)
	defer open()
	find := m.held.entries[0].id
	m.checks.recheck(find)
	recv(t, f.started) // one goes on; the next one waits
	if err := os.Chmod(path, 0o755); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		items(t, m) // answered while the worker is held up
	}
	m.checks.mu.Lock()
	waiting, changed := len(m.checks.rechecks), len(m.checks.changed)
	m.checks.mu.Unlock()
	if waiting != 1 || changed != 0 {
		t.Errorf("%d wait, %d changed", waiting, changed)
	}
	m.Close()
	m.checks.recheck(find)
	if n := len(f.seen()); n != 1 || len(m.checks.rechecks) != 0 {
		t.Errorf("%d checks, %d wait after Close", n, len(m.checks.rechecks))
	}
}
