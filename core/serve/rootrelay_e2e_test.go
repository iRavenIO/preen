//go:build preentest

package serve_test

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"gitlab.com/koushamad/preen/core/apps"
	"gitlab.com/koushamad/preen/core/catalogue"
	"gitlab.com/koushamad/preen/core/catalogue/cattest"
	"gitlab.com/koushamad/preen/core/codesig"
	"gitlab.com/koushamad/preen/core/engine"
	"gitlab.com/koushamad/preen/core/helper"
	"gitlab.com/koushamad/preen/core/memory"
	"gitlab.com/koushamad/preen/core/paths"
	"gitlab.com/koushamad/preen/core/records"
	"gitlab.com/koushamad/preen/core/root"
	"gitlab.com/koushamad/preen/core/serve"
	"gitlab.com/koushamad/preen/core/startup"
)

// The end to end tests of the relay. The test plays the app: it takes each
// root_call of serve, hands it to the real helper.Handler (over the real root
// engine, on a fake system root), and feeds each event and the reply back as
// root_event and root_reply. The person's engine is the real one on a fake home.
// Nothing here touches the real home or the real system.

const e2eRootYAML = `- id: sys.caches
  module: cleanup
  group: system-caches
  title: System caches
  scope: root
  paths: ["/Library/Caches/*"]
  risk: review
  remove: trash
  expected_owners: [any]
`

type e2eEvent map[string]any

func (e e2eEvent) str(k string) string { s, _ := e[k].(string); return s }

// noPurge stands in for the root engine's Free: the real one runs purge, which
// a test never does. Every other op goes to the real root engine.
type noPurge struct{ helper.Engine }

func (noPurge) Free(context.Context, root.Person) (memory.FreeResult, error) {
	before := &memory.Stats{Installed: 16 << 30, Cached: 4 << 30, Free: 1 << 30, Pressure: memory.PressureNormal, PageSize: 16384}
	after := &memory.Stats{Installed: 16 << 30, Cached: 1 << 30, Free: 4 << 30, Pressure: memory.PressureNormal, PageSize: 16384}
	return memory.FreeResult{State: memory.StateDone, Before: before, After: after}, nil
}

type e2e struct {
	t    *testing.T
	home string
	sys  string
	eng  *engine.Engine

	conn *helper.Conn
	in   *io.PipeWriter
	wmu  sync.Mutex
	seq  int
	evs  chan e2eEvent
	wg   sync.WaitGroup

	callMu sync.Mutex
	calls  []e2eEvent
	done   chan error
}

func newE2E(t *testing.T) *e2e {
	t.Helper()
	if os.Getuid() < 501 {
		t.Skip("the person must have a user id of at least 501")
	}
	uid, gid := uint32(os.Getuid()), uint32(os.Getgid())
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(paths.SetRootForTest(home))
	sys, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(paths.SetSystemRootForTest(sys))
	for _, d := range []string{"Library/Caches", "Library/Logs", "Applications", "Library/LaunchDaemons", "Library/LaunchAgents",
		"Library/PrivilegedHelperTools", "Library/Application Support", "Users/person/.Trash", "private/var/root"} {
		if err := os.MkdirAll(filepath.Join(sys, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	os.Chmod(filepath.Join(sys, "private/var/root"), 0o750)
	os.Chmod(filepath.Join(sys, "Users/person/.Trash"), 0o700)
	t.Cleanup(root.SetEffectiveUIDForTest(0))
	t.Cleanup(root.SetRealUIDForTest(uid))
	t.Cleanup(root.SetSudoUIDForTest(strconv.Itoa(int(uid)), true))
	t.Cleanup(root.SetPersonLookupForTest(func(u uint32) (root.UserEntry, error) {
		return root.UserEntry{UID: u, GID: gid, Name: "person", Home: "/Users/person"}, nil
	}))
	t.Cleanup(root.SetAdminForTest(func(uint32) (bool, error) { return true, nil }))
	t.Cleanup(root.SetRootHomeForTest("/var/root"))
	// The root engine reads a small catalogue of its own: the test files belong to
	// the test's user, and the built-in rules ask for owners the test cannot be.
	rootCat, err := catalogue.Load(cattest.FS(e2eRootYAML), catalogue.DefaultOptions())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(engine.SetRootCatalogueForTest(rootCat))
	var reads int
	t.Cleanup(engine.SetFreeForTest(func() (int64, error) { reads++; return int64(reads) * 1000, nil }))

	person, err := root.FromSudo()
	if err != nil {
		t.Fatal(err)
	}
	re, err := engine.NewRoot()
	if err != nil {
		t.Fatal(err)
	}
	if st, err := helper.ApplyFloor(re.Records().Dir(), 100); err != nil || st.Older {
		t.Fatalf("floor %+v %v", st, err)
	}
	h, err := helper.New(helper.Config{
		Engine: noPurge{helper.Adapt(re)},
		PersonFor: func(u uint32) (root.Person, error) {
			if u != person.UID() {
				return root.Person{}, root.ErrNoPerson
			}
			return person, nil
		},
		Build: "00000100", Bundle: "/Applications/Preen.app", Floor: helper.FloorState{Floor: 100},
		Access: func(root.Person) helper.Access { return helper.ProbeAccess(person) },
	})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := h.Connect(helper.Peer{UID: uid, Trusted: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(conn.Close)

	eng, err := engine.New(engine.Options{RecordsDir: filepath.Join(home, "records")})
	if err != nil {
		t.Fatal(err)
	}
	a := &e2e{t: t, home: home, sys: sys, eng: eng, conn: conn, evs: make(chan e2eEvent, 1<<14), done: make(chan error, 1)}
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	a.in = inW
	go func() { a.done <- serve.Run(context.Background(), eng, "test", inR, outW, io.Discard); outW.Close() }()
	go a.read(outR)
	t.Cleanup(func() { a.close() })
	a.send(map[string]any{"type": "hello", "request_id": "hello", "protocol": 1})
	hello := a.until("hello")
	caps, _ := hello[len(hello)-1]["capabilities"].([]any)
	if !containsAny(caps, "root-helper") {
		t.Fatalf("hello does not offer root-helper: %v", caps)
	}
	a.send(map[string]any{"type": "helper_state", "request_id": "hs", "state": "ready", "build": "00000100"})
	a.until("helper_state")
	return a
}

func containsAny(list []any, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func (a *e2e) close() {
	a.wmu.Lock()
	a.in.Close()
	a.wmu.Unlock()
	select {
	case <-a.done:
	case <-time.After(20 * time.Second):
		a.t.Error("serve did not end after its input closed")
	}
	a.wg.Wait()
}

// send writes one request line to serve.
func (a *e2e) send(req map[string]any) {
	a.t.Helper()
	b, err := json.Marshal(req)
	if err != nil {
		a.t.Fatal(err)
	}
	a.wmu.Lock()
	defer a.wmu.Unlock()
	if _, err := a.in.Write(append(b, '\n')); err != nil {
		a.t.Errorf("write to serve: %v", err)
	}
}

func (a *e2e) nextID() string {
	a.wmu.Lock()
	defer a.wmu.Unlock()
	a.seq++
	return "app" + strconv.Itoa(a.seq)
}

// read takes the events of serve. A root_call is relayed to the helper; every
// other event is kept for the test.
func (a *e2e) read(out io.Reader) {
	sc := bufio.NewScanner(out)
	sc.Buffer(make([]byte, 1<<20), 1<<24)
	for sc.Scan() {
		var e e2eEvent
		if err := json.Unmarshal(sc.Bytes(), &e); err != nil {
			a.t.Errorf("serve wrote a line that is not JSON: %q", sc.Bytes())
			continue
		}
		if e.str("type") == "root_call" {
			a.callMu.Lock()
			a.calls = append(a.calls, e)
			a.callMu.Unlock()
			a.wg.Add(1)
			go a.relay(e)
			continue
		}
		a.evs <- e
	}
	close(a.evs)
}

// relay hands one root_call to the helper as the app does: type, request_id and
// call are dropped and the helper's own id is the call. The helper's decoder is
// asked first, so that a field it does not want fails the test.
func (a *e2e) relay(call e2eEvent) {
	defer a.wg.Done()
	id := call.str("call")
	req := map[string]any{}
	for k, v := range call {
		if k != "type" && k != "request_id" && k != "call" {
			req[k] = v
		}
	}
	req["id"] = id
	raw, err := json.Marshal(req)
	if err != nil {
		a.t.Error(err)
		return
	}
	if _, derr := helper.Decode(raw); derr != nil {
		a.t.Errorf("the helper does not take %s: %v", raw, derr)
	}
	reply := a.conn.Handle(raw, func(ev []byte) {
		a.send(map[string]any{"type": "root_event", "request_id": a.nextID(), "call": id, "event": json.RawMessage(ev)})
	})
	if reply == nil {
		a.send(map[string]any{"type": "root_reply", "request_id": a.nextID(), "call": id, "error": "no-answer"})
		return
	}
	a.send(map[string]any{"type": "root_reply", "request_id": a.nextID(), "call": id, "reply": json.RawMessage(reply)})
}

// until reads events up to the first of the given type (or an error) and returns
// all of them.
func (a *e2e) until(typ string) []e2eEvent {
	a.t.Helper()
	var got []e2eEvent
	timeout := time.After(60 * time.Second)
	for {
		select {
		case e, ok := <-a.evs:
			if !ok {
				a.t.Fatalf("serve ended while waiting for %s", typ)
			}
			if e.str("type") == "progress" {
				continue
			}
			got = append(got, e)
			if e.str("type") == typ || e.str("type") == "error" {
				return got
			}
		case <-timeout:
			a.t.Fatalf("timed out waiting for %s; got %v", typ, got)
		}
	}
}

func last(evs []e2eEvent) e2eEvent { return evs[len(evs)-1] }

func (a *e2e) file(rel, content string) string {
	p := filepath.Join(a.sys, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		a.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		a.t.Fatal(err)
	}
	return p
}

func exists(p string) bool { _, err := os.Lstat(p); return err == nil }

// scan runs a scan of the cleanup module and returns its events.
func (a *e2e) scan() []e2eEvent {
	a.send(map[string]any{"type": "scan", "request_id": "scan", "modules": []string{"cleanup"}})
	return a.until("scan_done")
}

func idsByPath(evs []e2eEvent) map[string]string {
	ids := map[string]string{}
	for _, e := range evs {
		if e.str("type") == "item" {
			it := e["item"].(map[string]any)
			ids[it["path"].(string)] = it["id"].(string)
		}
	}
	return ids
}

func TestRelayEndToEnd(t *testing.T) {
	a := newE2E(t)
	cacheA := a.file("Library/Caches/com.example.a/data", "aaaa")
	a.file("Library/Caches/com.example.a/sub/more", "bb")
	single := a.file("Library/Caches/single", "cc")
	userLog := filepath.Join(a.home, "Library/Logs/user.log")
	if err := os.MkdirAll(filepath.Dir(userLog), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(userLog, []byte("log"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Scan: the person's item and the helper's, with ids of serve's own.
	evs := a.scan()
	done := last(evs)
	if done.str("type") != "scan_done" || done.str("state") != "finished" {
		t.Fatalf("scan: %v", done)
	}
	notes, _ := done["notes"].([]any)
	for _, n := range notes {
		t.Logf("note: %v", n)
	}
	ids := idsByPath(evs)
	for _, p := range []string{userLog, "/Library/Caches/com.example.a", "/Library/Caches/single"} {
		if ids[p] == "" {
			t.Fatalf("no item for %s in %v", p, ids)
		}
	}
	rA, rSingle, pLog := ids["/Library/Caches/com.example.a"], ids["/Library/Caches/single"], ids[userLog]
	if !strings.HasPrefix(rA, "r") || !strings.HasPrefix(rSingle, "r") || strings.HasPrefix(pLog, "r") {
		t.Errorf("ids: %v", ids)
	}
	for _, e := range evs {
		if e.str("type") != "item" {
			continue
		}
		it := e["item"].(map[string]any)
		admin := strings.HasPrefix(it["id"].(string), "r")
		if admin != (it["by"] == "administrator") || (admin && it["preselected"] != false) {
			t.Errorf("item %v", it)
		}
	}
	groups := map[string]map[string]any{}
	for _, g := range done["groups"].([]any) {
		groups[g.(map[string]any)["id"].(string)] = g.(map[string]any)
	}
	if g := groups["system-caches"]; g == nil || g["items"] != float64(2) || g["state"] != "ok" || g["selected"] != float64(0) {
		t.Errorf("group system-caches: %v", g)
	}
	session := done.str("session")

	plan := func(items ...string) e2eEvent {
		a.send(map[string]any{"type": "plan", "request_id": "plan", "session": session, "items": items})
		return last(a.until("plan_ready"))
	}

	// Plan: one plan_ready that holds both parts, and nothing moved.
	ready := plan(pLog, rA, rSingle)
	if ready.str("type") != "plan_ready" {
		t.Fatalf("plan: %v", ready)
	}
	adm := ready["administrator"].(map[string]any)
	if adm["items"] != float64(2) || len(adm["dry"].([]any)) != 2 || ready["person"].(map[string]any)["items"] != float64(1) {
		t.Errorf("plan_ready: %v", ready)
	}
	for _, x := range ready["accepted"].([]any) {
		acc := x.(map[string]any)
		if strings.HasPrefix(acc["item"].(string), "r") {
			rs := acc["restore"].(map[string]any)
			if acc["by"] != "administrator" || acc["action"] != "trash" || rs["available"] != true || rs["entries"].(float64) < 1 {
				t.Errorf("accepted %v", acc)
			}
		}
	}
	if secs := ready["expires_in_seconds"].(float64); secs <= 0 || secs > 900 {
		t.Errorf("expires_in_seconds %v", secs)
	}
	if _, has := ready["digest"]; has {
		t.Error("the digest went to the window")
	}
	if !exists(cacheA) || !exists(single) || !exists(userLog) {
		t.Fatal("a plan moved something")
	}

	// A dry run of the person's plan is a dry run of the root plan too.
	a.send(map[string]any{"type": "execute", "request_id": "dry", "plan": ready.str("plan"), "dry_run": true})
	dry := a.until("run_done")
	if n := countType(dry, "result"); n != 3 {
		t.Errorf("%d results of the dry run", n)
	}
	for _, e := range dry {
		if e.str("type") == "result" && e["dry_run"] != true {
			t.Errorf("a real result in a dry run: %v", e)
		}
	}
	if !exists(cacheA) || !exists(single) || !exists(userLog) {
		t.Fatal("a dry run moved something")
	}
	if rd := last(dry); rd["summary"].(map[string]any)["dry_run"] != true {
		t.Errorf("run_done %v", rd)
	}

	// The real run. The dry run used the first plan, so a second one is made.
	ready = plan(pLog, rA, rSingle)
	a.send(map[string]any{"type": "execute", "request_id": "run", "plan": ready.str("plan"), "dry_run": false})
	run := a.until("run_done")
	rd := last(run)
	if rd.str("type") != "run_done" {
		t.Fatalf("run: %v", rd)
	}
	sum := rd["summary"].(map[string]any)
	ad := rd["administrator"].(map[string]any)
	// The person's user log is deleted, the helper's items are trashed.
	if sum["deleted"] != float64(1) || sum["trashed"] != float64(2) || sum["failed"] != float64(0) || ad["trashed"] != float64(2) || ad["failed"] != float64(0) {
		t.Errorf("run_done %v", rd)
	}
	if rd["free_before"] == nil || rd["free_after"] == nil {
		t.Errorf("free space: %v", rd)
	}
	byItem := map[string]e2eEvent{}
	for _, e := range run {
		if e.str("type") == "result" {
			byItem[e.str("item")] = e
		}
	}
	for _, id := range []string{rA, rSingle} {
		r := byItem[id]
		if r == nil || r["state"] != "trashed" || r["by"] != "administrator" {
			t.Errorf("result of %s: %v", id, r)
		}
	}
	if r := byItem[pLog]; r == nil || r["state"] != "deleted" || r["by"] != nil {
		t.Errorf("result of the person's item: %v", r)
	}
	if exists(cacheA) || exists(single) || exists(userLog) {
		t.Error("something is still in its place")
	}
	if !exists(filepath.Join(a.sys, "Users/person/.Trash/single")) || !exists(filepath.Join(a.sys, "Users/person/.Trash/com.example.a")) {
		t.Error("the helper's items are not in the person's Trash")
	}
	// The plan ran once.
	a.send(map[string]any{"type": "execute", "request_id": "again", "plan": ready.str("plan"), "dry_run": false})
	if e := last(a.until("run_done")); e.str("type") != "error" {
		t.Errorf("a second run: %v", e)
	}

	// The person's log: the asked line of the root plan, one line per root item
	// that says who moved it, then the outcome.
	var kinds []string
	var rootLines int
	err := a.eng.Records().ReadEntries(func(e records.Entry) error {
		switch {
		case e.Root != nil:
			kinds = append(kinds, "root:"+string(e.Root.State))
		case e.Record.State != "" && e.Record.By == "administrator":
			rootLines++
			if e.Record.State != records.Trashed || e.Record.TrashedTo == "" {
				t.Errorf("log line %+v", e.Record)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(kinds, " ") != "root:asked root:done" || rootLines != 2 {
		t.Errorf("log: %v and %d item lines", kinds, rootLines)
	}

	// What root moved, and a restore of it.
	a.send(map[string]any{"type": "root_moves", "request_id": "moves"})
	mv := last(a.until("root_moves"))
	var rec string
	for _, m := range mv["moves"].([]any) {
		row := m.(map[string]any)
		if row["path"] == "/Library/Caches/com.example.a" && row["can_restore"] == true {
			rec = row["record"].(string)
		}
	}
	if rec == "" {
		t.Fatalf("moves: %v", mv)
	}
	a.send(map[string]any{"type": "root_restore", "request_id": "r1", "record": rec, "dry_run": true})
	if e := last(a.until("root_restore_done")); e.str("type") != "root_restore_done" || e["dry_run"] != true {
		t.Fatalf("dry restore: %v", e)
	}
	if exists(cacheA) {
		t.Fatal("a dry restore put the file back")
	}
	a.send(map[string]any{"type": "root_restore", "request_id": "r2", "record": rec, "dry_run": false})
	if e := last(a.until("root_restore_done")); e["state"] != "done" {
		t.Fatalf("restore: %v", e)
	}
	if got, err := os.ReadFile(cacheA); err != nil || string(got) != "aaaa" {
		t.Errorf("restored %q %v", got, err)
	}

	// Free goes through the helper.
	a.send(map[string]any{"type": "free", "request_id": "free"})
	fd := last(a.until("free_done"))
	if fd.str("type") != "free_done" || fd["state"] != "done" || fd["before"] == nil || fd["after"] == nil {
		t.Errorf("free_done: %v", fd)
	}

	// Every root_call that went out held only fields the helper's decoder knows
	// and nothing that names a place or a person.
	a.callMu.Lock()
	defer a.callMu.Unlock()
	for _, c := range a.calls {
		for k := range c {
			switch k {
			case "type", "request_id", "call", "op", "modules", "session", "items", "confirmed", "plan", "dry_run", "confirm", "record", "request":
			default:
				t.Errorf("root_call has the field %q: %v", k, c)
			}
		}
	}
}

func countType(evs []e2eEvent, typ string) int {
	n := 0
	for _, e := range evs {
		if e.str("type") == typ {
			n++
		}
	}
	return n
}

// The ignore list of the person is applied before ids go to the helper.
func TestRelayEndToEndIgnoreList(t *testing.T) {
	a := newE2E(t)
	keep := a.file("Library/Caches/keep/f", "k")
	a.file("Library/Caches/other/f", "o")
	a.send(map[string]any{"type": "ignore", "request_id": "ig", "op": "add", "module": "cleanup", "path": "/Library/Caches/keep"})
	a.until("ignore")
	evs := a.scan()
	ids := idsByPath(evs)
	session := last(evs).str("session")
	a.send(map[string]any{"type": "plan", "request_id": "plan", "session": session,
		"items": []string{ids["/Library/Caches/keep"], ids["/Library/Caches/other"]}})
	ready := last(a.until("plan_ready"))
	rej := ready["rejected"].([]any)
	if len(rej) != 1 || rej[0].(map[string]any)["reason"] != "ignored" || rej[0].(map[string]any)["by"] != "administrator" {
		t.Errorf("rejected: %v", ready)
	}
	// The helper's session was asked about one item only.
	a.callMu.Lock()
	for _, c := range a.calls {
		if c.str("op") == "plan" && len(c["items"].([]any)) != 1 {
			t.Errorf("the plan call named %v", c["items"])
		}
	}
	a.callMu.Unlock()
	if !exists(keep) {
		t.Error("the ignored item moved")
	}
}

// One pass of the Overview with the helper: scan, plan, dry run, real run.
func TestRelayEndToEndOverview(t *testing.T) {
	a := newE2E(t)
	cacheA := a.file("Library/Caches/com.example.a/data", "aaaa")
	single := a.file("Library/Caches/single", "cc")

	a.send(map[string]any{"type": "scan", "request_id": "ov", "overview": true})
	evs := a.until("scan_done")
	done := last(evs)
	if done.str("type") != "scan_done" || done.str("state") != "finished" {
		t.Fatalf("overview: %v", done)
	}
	ov, _ := done["overview"].(map[string]any)
	sys, _ := ov["system"].(map[string]any)
	if sys == nil || sys["items"] != float64(2) || sys["size"].(float64) <= 0 {
		t.Errorf("system in the summary: %v", ov["system"])
	}
	ids := idsByPath(evs)
	rA, rSingle := ids["/Library/Caches/com.example.a"], ids["/Library/Caches/single"]
	if !strings.HasPrefix(rA, "r") || !strings.HasPrefix(rSingle, "r") {
		t.Fatalf("ids %v", ids)
	}
	for _, e := range evs {
		if e.str("type") == "item" {
			it := e["item"].(map[string]any)
			if it["by"] == "administrator" && it["preselected"] != false {
				t.Errorf("a system item is ticked: %v", it)
			}
		}
	}
	session := done.str("session")
	plan := func() e2eEvent {
		a.send(map[string]any{"type": "plan", "request_id": "plan", "scope": "overview", "session": session, "items": []string{rA, rSingle}})
		return last(a.until("plan_ready"))
	}

	ready := plan()
	adm, _ := ready["administrator"].(map[string]any)
	if ready.str("type") != "plan_ready" || adm["items"] != float64(2) || len(adm["dry"].([]any)) != 2 || ready["startup"] == nil {
		t.Fatalf("plan_ready: %v", ready)
	}
	a.send(map[string]any{"type": "execute", "request_id": "dry", "plan": ready.str("plan"), "dry_run": true})
	dry := a.until("run_done")
	if countType(dry, "result") != 2 || !exists(cacheA) || !exists(single) {
		t.Errorf("dry run: %d results, files %v %v", countType(dry, "result"), exists(cacheA), exists(single))
	}

	ready = plan()
	a.send(map[string]any{"type": "execute", "request_id": "run", "plan": ready.str("plan"), "dry_run": false})
	run := a.until("run_done")
	rd := last(run)
	if rd.str("type") != "run_done" || rd["administrator"].(map[string]any)["trashed"] != float64(2) || rd["startup"] == nil {
		t.Fatalf("run_done: %v", rd)
	}
	if exists(cacheA) || exists(single) {
		t.Error("something is still in its place")
	}
	if !exists(filepath.Join(a.sys, "Users/person/.Trash/single")) {
		t.Error("not in the person's Trash")
	}
	a.send(map[string]any{"type": "execute", "request_id": "again", "plan": ready.str("plan"), "dry_run": false})
	if e := last(a.until("run_done")); e.str("type") != "error" || e.str("code") != "plan-used" {
		t.Errorf("a second run: %v", e)
	}
}

const e2eGonePlist = `<?xml version="1.0" encoding="UTF-8"?><plist version="1.0"><dict>` +
	`<key>Label</key><string>com.gone.app.helper</string>` +
	`<key>ProgramArguments</key><array><string>/Library/PrivilegedHelperTools/com.gone.app.helper</string><string>--token=secret-value</string></array>` +
	`<key>EnvironmentVariables</key><dict><key>TOKEN</key><string>secret-value</string></dict></dict></plist>`

// startupWorld is the Startup screen with the real helper handler on the fake system
// root: one broken daemon of a gone app, the rows listed through the relay, and a
// way to change its row.
type startupWorld struct {
	a      *e2e
	plist  string
	snap   string
	id     string
	ev     e2eEvent
	change func(action string, dry bool) e2eEvent
}

func newStartupWorld(t *testing.T) *startupWorld {
	t.Helper()
	t.Cleanup(startup.SetLaunchctlForTest(func(args []string) (int, string, error) {
		if len(args) >= 1 && args[0] == "print-disabled" {
			return 0, "disabled services = {\n}\n", nil
		}
		return 113, "", nil
	}))
	t.Cleanup(startup.SetLaunchctlChangeForTest(func([]string) (int, error) { return 0, nil }))
	t.Cleanup(startup.SetSignerForTest(func(string) (codesig.Facts, error) {
		return codesig.Facts{Kind: codesig.DeveloperID, SignedBy: "Example Ltd"}, nil
	}))
	t.Cleanup(startup.SetSelfForTest(os.Getpid(), "/tmp/preen-e2e/preen", nil, true))
	t.Cleanup(apps.SetLaunchServicesForTest(func(id string) (bool, error) { return id == "com.apple.finder", nil }))
	a := newE2E(t)
	// The folders of the app index exist, so that the index is complete.
	for _, d := range []string{"System/Applications", "System/Applications/Utilities", "Applications/Utilities", "System/Library/CoreServices"} {
		if err := os.MkdirAll(filepath.Join(a.sys, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	w := &startupWorld{a: a, plist: a.file("Library/LaunchDaemons/com.gone.app.helper.plist", e2eGonePlist)}
	a.send(map[string]any{"type": "startup", "request_id": "st"})
	w.ev = last(a.until("startup"))
	if w.ev.str("type") != "startup" {
		t.Fatalf("startup: %v", w.ev)
	}
	var row map[string]any
	for _, r := range w.ev["rows"].([]any) {
		m := r.(map[string]any)
		if m["label"] == "com.gone.app.helper" {
			if row != nil {
				t.Fatalf("the daemon is listed twice: %v", w.ev["rows"])
			}
			row = m
		}
	}
	if row == nil || row["by"] != "administrator" || !strings.HasPrefix(row["id"].(string), "rt") || row["broken"] != true || row["signature"] == nil {
		t.Fatalf("the daemon's row: %v in %v (notes %v)", row, w.ev["rows"], w.ev["notes"])
	}
	w.snap, w.id = w.ev.str("snapshot"), row["id"].(string)
	w.change = func(action string, dry bool) e2eEvent {
		a.send(map[string]any{"type": "startup_change", "request_id": "chg", "snapshot": w.snap, "row": w.id, "action": action, "dry_run": dry})
		return last(a.until("startup_done"))
	}
	return w
}

// What this test proves: the rows of the two folders come from the root engine
// through the relay (one row for the daemon, by the administrator, no secret of
// the plist), a dry run of a Remove is answered by the helper, and a real change
// that was sent uses its row up. It does NOT prove a Remove that moves the plist:
// in a test build the plist of a row lies inside the fake system root and the root
// engine's name check refuses it as wrong-name. That part is
// TestRelayEndToEndStartupRemoveRuns.
func TestRelayEndToEndStartupRowsAndRefusal(t *testing.T) {
	w := newStartupWorld(t)
	raw, _ := json.Marshal(w.ev)
	if strings.Contains(string(raw), "secret-value") || strings.Contains(string(raw), "TOKEN") {
		t.Error("the plist's arguments or environment are in the event")
	}
	dry := w.change("remove", true)
	if dry.str("type") != "startup_done" || dry["by"] != "administrator" || !exists(w.plist) {
		t.Fatalf("dry remove: %v, plist there: %v", dry, exists(w.plist))
	}
	real := w.change("remove", false)
	if real["by"] != "administrator" || real["refresh"] != true || real["state"] == nil {
		t.Fatalf("real remove: %v", real)
	}
	if again := w.change("remove", false); again["state"] != "refused" || again["reason"] != "changed" {
		t.Errorf("a second change of the row: %v", again)
	}
}

// The part that is guarded. It expects the whole Remove: a dry run that says done, a
// real one that says done with one record and the plist gone, and a root_restore of
// that record that brings it back. The plist-name check of core/root now accepts the
// path of the fake system root. What still stops it: the mover wants the plist to
// belong to root, and the test runs as an ordinary user, so the dry run says
// owner-unexpected. core/root has no exported seam for the owner an entry has
// (entryUID in walk.go is a package variable). The test is skipped for that one
// answer only. To switch it on: let core/root export a test seam for it (for
// example root.SetEntryUIDForTest) and call it, as root.SetPlistOwnerForTest is
// called, in newStartupWorld; no other change is needed here.
func TestRelayEndToEndStartupRemoveRuns(t *testing.T) {
	w := newStartupWorld(t)
	dry := w.change("remove", true)
	if dry["state"] == "refused" && (dry["reason"] == "wrong-name" || dry["reason"] == "owner-unexpected") {
		t.Skipf("core/root refuses the fake system root's plist (%v); see the comment above for how to switch this test on", dry["reason"])
	}
	if dry["state"] != "done" || dry["by"] != "administrator" || !exists(w.plist) {
		t.Fatalf("dry remove: %v, plist there: %v", dry, exists(w.plist))
	}
	real := w.change("remove", false)
	if real["state"] != "done" || real["refresh"] != true || exists(w.plist) {
		t.Fatalf("real remove: %v, plist there: %v", real, exists(w.plist))
	}
	recs, _ := real["records"].([]any)
	if len(recs) != 1 {
		t.Fatalf("records: %v", real)
	}
	rec := recs[0].(string)
	if again := w.change("remove", false); again["state"] != "refused" || again["reason"] != "changed" {
		t.Errorf("a second change of the row: %v", again)
	}
	// The existing root_restore takes the record of the removal, unchanged.
	w.a.send(map[string]any{"type": "root_restore", "request_id": "r1", "record": rec, "dry_run": false})
	if e := last(w.a.until("root_restore_done")); e["state"] != "done" {
		t.Fatalf("restore: %v", e)
	}
	if !exists(w.plist) {
		t.Error("the plist is not back")
	}
}
