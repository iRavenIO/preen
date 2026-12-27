package serve

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/agentlog"
	"github.com/iRavenIO/preen/core/agentlog/control"
	"github.com/iRavenIO/preen/core/agentlog/seen"
	"github.com/iRavenIO/preen/core/procs"
)

// No test opens the log of the real home: the run ends if one tries.
func init() {
	u, err := user.Current()
	if err != nil {
		panic(err)
	}
	// No test reads the list of processes of this Mac.
	agentlogReads = func() seen.Reads { return (&alTable{}).reads() }
	// Nor is any process looked at.
	agentlogSystem = func() control.System {
		return control.System{Self: 1 << 30, UID: 501, Look: func(int) (procs.Info, error) { return procs.Info{}, nil },
			Parent: func(int) (int, int64, error) { return 1, 0, nil }}
	}
	real := filepath.Clean(u.HomeDir)
	agentlogGuard = func(home string) {
		if strings.EqualFold(filepath.Clean(home), real) {
			panic("a test reached the agent log of the real home")
		}
	}
}

var alT0 = time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)

type alWait struct {
	d    time.Duration
	fire chan time.Time
}

// alClock stands in for the clock and the waits of the watch.
type alClock struct {
	mu      sync.Mutex
	now     time.Time
	waits   chan alWait
	pending alWait
}

func (k *alClock) Now() time.Time {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.now
}

func (k *alClock) add(d time.Duration) {
	k.mu.Lock()
	k.now = k.now.Add(d)
	k.mu.Unlock()
}

func (k *alClock) after(d time.Duration) <-chan time.Time {
	w := alWait{d, make(chan time.Time, 1)}
	k.waits <- w
	return w.fire
}

// idle waits until a pass of the watch is over and gives the wait it chose.
func (k *alClock) idle(t *testing.T) time.Duration {
	t.Helper()
	select {
	case k.pending = <-k.waits:
		return k.pending.d
	case <-time.After(30 * time.Second):
		t.Fatal("the watch did not wait")
		return 0
	}
}

// pass lets the pending wait end, runs one pass and gives the next wait.
func (k *alClock) pass(t *testing.T) time.Duration {
	t.Helper()
	k.add(k.pending.d)
	k.pending.fire <- k.Now()
	return k.idle(t)
}

// alCounting counts the calls that look at an agent's files.
type alCounting struct {
	agentlog.Reader
	n *atomic.Int64
}

func (r alCounting) Discover(ctx context.Context, home string, since time.Time) (agentlog.Found, error) {
	r.n.Add(1)
	return r.Reader.Discover(ctx, home, since)
}

type alEnv struct {
	t    *testing.T
	c    *client
	s    *server
	home string
	k    *alClock
	// ticks times the reads of the list of processes, which procs holds.
	ticks *alClock
	procs *alTable
	reads atomic.Int64
}

func alServer(t *testing.T) *alEnv {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	e := &alEnv{t: t, home: home, k: &alClock{now: alT0, waits: make(chan alWait, 1000)},
		ticks: &alClock{waits: make(chan alWait, 1000)}, procs: &alTable{}}
	s := testServer(&fakeEngine{store: openStore(t)})
	s.home = func() (string, error) { return home, nil }
	s.uid = func() uint32 { return 501 }
	s.alNow, s.alAfter, s.alZone = e.k.Now, e.k.after, time.UTC
	s.alReads, s.alTickAfter = e.procs.reads(), e.ticks.after
	for _, r := range agentlog.Readers() {
		s.alReaders = append(s.alReaders, alCounting{r, &e.reads})
	}
	// These tests watch as a window does that shows the live page, whatever the
	// time of their clock; agentlog_looking_test.go has the others.
	s.alLookUntil = alT0.AddDate(100, 0, 0)
	e.s = s
	e.c = start(t, s)
	e.c.hello()
	return e
}

func (e *alEnv) done() {
	e.t.Helper()
	if err := e.c.finish(); err != nil {
		e.t.Fatal(err)
	}
}

const alSessionFile = ".claude/projects/-p/s1.jsonl"

func alLine(typ string, at time.Time, content any) string {
	b, err := json.Marshal(map[string]any{"type": typ, "sessionId": "s1", "cwd": "/work/demo", "version": "2.0.0",
		"timestamp": at.UTC().Format("2006-01-02T15:04:05.000Z"), "uuid": "u" + at.String(),
		"message": map[string]any{"role": typ, "content": content}})
	if err != nil {
		panic(err)
	}
	return string(b) + "\n"
}

func alCall(id, tool string, at time.Time, input map[string]any) string {
	return alLine("assistant", at, []any{map[string]any{"type": "tool_use", "id": id, "name": tool, "input": input}})
}

func alBash(id, command string, at time.Time) string {
	return alCall(id, "Bash", at, map[string]any{"command": command})
}

func alResult(id string, failed bool, at time.Time) string {
	return alLine("user", at, []any{map[string]any{"type": "tool_result", "tool_use_id": id, "is_error": failed, "content": "out of " + id}})
}

// write appends to a session file and gives it the time of the fake clock.
func (e *alEnv) write(rel, text string) {
	e.t.Helper()
	p := filepath.Join(e.home, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		e.t.Fatal(err)
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		e.t.Fatal(err)
	}
	_, err = f.WriteString(text)
	f.Close()
	if err == nil {
		now := e.k.Now()
		err = os.Chtimes(p, now, now)
	}
	if err != nil {
		e.t.Fatal(err)
	}
}

func (e *alEnv) seed() {
	at := alT0.Add(-time.Hour)
	e.write(alSessionFile, alLine("user", at, "please run make")+
		alBash("c1", "make test", at.Add(time.Second))+alResult("c1", false, at.Add(2*time.Second))+
		alBash("c2", "make lint", at.Add(3*time.Second))+alResult("c2", true, at.Add(4*time.Second))+
		alCall("c3", "Read", at.Add(5*time.Second), map[string]any{"file_path": "/work/demo/go.mod"}))
}

// ask sends one request and gives the next event.
func (e *alEnv) ask(line string) event {
	e.t.Helper()
	e.c.send(line)
	return e.c.next()
}

// fill turns the log on and collects what the home holds.
func (e *alEnv) fill() {
	e.t.Helper()
	if ev := e.ask(`{"type":"agentlog_set","request_id":"on","on":true,"keep":"everything"}`); ev["on"] != true {
		e.t.Fatalf("set: %v", ev)
	}
	st, _, err := e.s.agentLog(nil)
	if err == nil {
		_, err = st.Collect(context.Background())
	}
	if err != nil {
		e.t.Fatal(err)
	}
}

func alList(e event, key string) []map[string]any {
	l, _ := e[key].([]any)
	out := make([]map[string]any, len(l))
	for i, v := range l {
		out[i] = v.(map[string]any)
	}
	return out
}

func alTargets(e event) []string {
	var out []string
	for _, a := range alList(e, "actions") {
		s, _ := a["target"].(string)
		out = append(out, s)
	}
	return out
}

func TestAgentLogStateAndSet(t *testing.T) {
	e := alServer(t)
	e.seed()
	ev := e.ask(`{"type":"agentlog_state","request_id":"a"}`)
	if ev.str("type") != "agentlog_state" || ev["on"] != false || ev.str("keep") != "everything" ||
		len(alList(ev, "agents")) != 5 || len(ev["readable"].([]any)) != 5 || ev["limit"] != float64(1<<30) {
		t.Fatalf("state: %v", ev)
	}
	// on has no default: none of these turns it on.
	for _, bad := range []string{`"keep":"everything"`, `"on":null,"keep":"everything"`, `"on":true`,
		`"on":true,"keep":"all"`, `"on":"true","keep":"actions"`, `"on":true,"keep":"actions","path":"/x"`} {
		e.c.send(`{"type":"agentlog_set","request_id":"b",` + bad + `}`)
		e.c.expectError("b", codeBadRequest)
	}
	if ev = e.ask(`{"type":"agentlog_state","request_id":"c"}`); ev["on"] != false {
		t.Fatalf("a bad request turned it on: %v", ev)
	}
	if _, err := os.Lstat(AgentLogDir(e.home)); !os.IsNotExist(err) {
		t.Fatalf("the folder was made: %v", err)
	}
	e.c.send(`{"type":"agentlog_state","request_id":"x","agent":"Codex"}`)
	e.c.expectError("x", codeBadRequest)
	ev = e.ask(`{"type":"agentlog_set","request_id":"d","on":true,"keep":"actions"}`)
	if ev.str("type") != "agentlog_state" || ev["on"] != true || ev.str("keep") != "actions" || ev.str("since") != "2026-12-24T12:00:00Z" {
		t.Fatalf("set on: %v", ev)
	}
	ev = e.ask(`{"type":"agentlog_set","request_id":"f","on":false,"keep":"actions"}`)
	if ev["on"] != false {
		t.Fatalf("set off: %v", ev)
	}
	if e.reads.Load() != 0 {
		t.Errorf("these requests looked at agent files %d times", e.reads.Load())
	}
	e.done()
}

func TestAgentLogQueries(t *testing.T) {
	e := alServer(t)
	e.seed()
	// Never on: the lists are empty.
	if ev := e.ask(`{"type":"agentlog_list","request_id":"o","limit":200}`); ev.str("type") != "agentlog_list" || len(alList(ev, "actions")) != 0 {
		t.Fatalf("list while never on: %v", ev)
	}
	e.fill()
	ev := e.ask(`{"type":"agentlog_list","request_id":"a","limit":1}`)
	if got := alTargets(ev); !slices.Equal(got, []string{"/work/demo/go.mod"}) || ev.str("next") == "" || ev["more"] != false {
		t.Fatalf("newest first: %v", ev)
	}
	ev = e.ask(`{"type":"agentlog_list","request_id":"b","limit":200,"page":"` + ev.str("next") + `"}`)
	if got := alTargets(ev); !slices.Equal(got, []string{"make lint", "make test"}) || ev.str("next") != "" {
		t.Fatalf("second page: %v", ev)
	}
	for filter, want := range map[string]int{
		`"kind":"command"`: 2, `"result":"failed"`: 1, `"agent":"Claude Code"`: 3, `"agent":"Codex"`: 0,
		`"project":"/work/demo"`: 3, `"session":"s1"`: 3, `"session":"s2"`: 0, `"text":"LINT"`: 1,
		`"text":"out of c1"`: 0, `"text":"out of c1","in_entries":true`: 1, `"needs_look":true`: 0,
		`"from":"2026-12-24T11:00:03Z"`: 2, `"to":"2026-12-24T11:00:03Z"`: 1,
	} {
		ev = e.ask(`{"type":"agentlog_list","request_id":"f","limit":200,` + filter + `}`)
		if ev.str("type") != "agentlog_list" || len(alList(ev, "actions")) != want {
			t.Errorf("%s: %v", filter, ev)
		}
	}
	id := alList(e.ask(`{"type":"agentlog_list","request_id":"g","limit":200,"text":"test"}`), "actions")[0]["id"].(string)
	ev = e.ask(`{"type":"agentlog_entries","request_id":"h","session":"s1","limit":200}`)
	if ev.str("type") != "agentlog_entries" || len(alList(ev, "entries")) < 3 {
		t.Fatalf("entries of a session: %v", ev)
	}
	ev = e.ask(`{"type":"agentlog_entries","request_id":"i","action":"` + id + `","limit":200}`)
	if len(alList(ev, "entries")) == 0 || alList(ev, "entries")[0]["action"] != id {
		t.Fatalf("entries of an action: %v", ev)
	}
	ev = e.ask(`{"type":"agentlog_sessions","request_id":"j"}`)
	if s := alList(ev, "sessions"); len(s) != 1 || s[0]["session"] != "s1" || s[0]["project"] != "/work/demo" ||
		s[0]["kinds"].(map[string]any)["command"] != 2.0 {
		t.Fatalf("sessions: %v", ev)
	}
	if ev = e.ask(`{"type":"agentlog_sessions","request_id":"j2","kind":"web"}`); len(alList(ev, "sessions")) != 0 {
		t.Fatalf("sessions of a kind: %v", ev)
	}
	ev = e.ask(`{"type":"agentlog_activity","request_id":"k"}`)
	if a := alList(ev, "agents"); len(a) != 1 || a[0]["agent"] != "Claude Code" || a[0]["today"] != 3.0 {
		t.Fatalf("activity: %v", ev)
	}
	// Turned off, the log is kept and still read.
	e.ask(`{"type":"agentlog_set","request_id":"off","on":false,"keep":"everything"}`)
	if ev = e.ask(`{"type":"agentlog_list","request_id":"l","limit":200}`); len(alList(ev, "actions")) != 3 {
		t.Fatalf("off: %v", ev)
	}
	e.done()
}

func TestAgentLogInvalidRequests(t *testing.T) {
	e := alServer(t)
	e.seed()
	e.fill()
	list, entries := `"type":"agentlog_list"`, `"type":"agentlog_entries","session":"s1"`
	bad := []string{
		list, list + `,"limit":0`, list + `,"limit":201`, list + `,"limit":"1"`, list + `,"limit":1,"page":"!!"`,
		list + `,"limit":1,"page":"` + strings.Repeat("a", maxAlToken+1) + `"`, list + `,"limit":1,"path":"/x"`,
		list + `,"limit":1,"kind":"x"`, list + `,"limit":1,"result":"x"`, list + `,"limit":1,"agent":"claude code"`,
		list + `,"limit":1,"from":"yesterday"`, list + `,"limit":1,"to":"2026-12-24"`,
		list + `,"limit":1,"from":"2026-12-24T12:00:00Z","to":"2026-12-24T11:00:00Z"`,
		list + `,"limit":1,"text":"a\u001bb"`, list + `,"limit":1,"text":"` + strings.Repeat("a", maxAlText+1) + `"`,
		list + `,"limit":1,"project":"` + strings.Repeat("a", maxAlProject+1) + `"`,
		entries, entries + `,"limit":0`, entries + `,"limit":201`, entries + `,"limit":1,"page":"!!"`,
		entries + `,"limit":1,"kind":"web"`, `"type":"agentlog_entries","limit":1`,
		`"type":"agentlog_sessions","limit":1`, `"type":"agentlog_sessions","kind":"x"`,
		`"type":"agentlog_activity","agent":"Codex"`, `"type":"agentlog_watch","limit":1`,
		`"type":"agentlog_clear","agent":"Codex"`,
		`"type":"agentlog_export","format":"json"`, `"type":"agentlog_export","path":"/tmp/x"`,
		`"type":"agentlog_export","format":"csv","path":"/tmp/x"`, `"type":"agentlog_export","format":"json","path":"x"`,
		`"type":"agentlog_export","format":"json","path":"/tmp/../x"`,
		`"type":"agentlog_export","format":"json","path":"/tmp/x","limit":1`,
	}
	for _, b := range bad {
		e.c.send(`{"request_id":"r",` + b + `}`)
		if ev := e.c.next(); ev.str("type") != "error" || ev.str("code") != codeBadRequest {
			t.Errorf("%.120s: %v", b, ev)
		}
	}
	// Nothing was cleared by the bad clear.
	if ev := e.ask(`{"type":"agentlog_list","request_id":"l","limit":200}`); len(alList(ev, "actions")) != 3 {
		t.Fatalf("list: %v", ev)
	}
	e.done()
}

var alEvery = []string{
	`"type":"agentlog_state"`, `"type":"agentlog_set","on":true,"keep":"everything"`, `"type":"agentlog_list","limit":1`,
	`"type":"agentlog_entries","session":"s1","limit":1`, `"type":"agentlog_sessions"`, `"type":"agentlog_activity"`,
	`"type":"agentlog_watch"`, `"type":"agentlog_clear"`, `"type":"agentlog_export","format":"json","path":"/nowhere/x"`,
}

func TestAgentLogRefusedAsRoot(t *testing.T) {
	e := alServer(t)
	e.s.uid = func() uint32 { return 0 }
	for _, line := range alEvery {
		e.c.send(`{"request_id":"r",` + line + `}`)
		e.c.expectError("r", codeAgentLogAsRoot)
	}
	if _, err := os.Lstat(filepath.Join(e.home, "Library")); !os.IsNotExist(err) {
		t.Fatalf("root made a folder: %v", err)
	}
	e.done()
}

func TestAgentLogCancel(t *testing.T) {
	e := alServer(t)
	e.seed()
	e.fill()
	release := make(chan struct{})
	e.s.home = func() (string, error) { <-release; return e.home, nil }
	out := filepath.Join(e.home, "out.json")
	for _, line := range alEvery {
		if strings.Contains(line, "watch") {
			continue
		}
		e.c.send(`{"request_id":"r",` + strings.Replace(line, "/nowhere/x", out, 1) + `}`)
		e.c.send(`{"type":"cancel","request_id":"k","target":"r"}`)
		// The loop reads the cancel before this is answered.
		e.c.send(`{"type":"agentlog_nothing","request_id":"n"}`)
		e.c.expectError("n", codeUnknownRequest)
		release <- struct{}{}
		e.c.expectError("r", codeCancelled)
	}
	close(release)
	if ev := e.ask(`{"type":"agentlog_list","request_id":"l","limit":200}`); len(alList(ev, "actions")) != 3 {
		t.Fatalf("a cancelled request changed the log: %v", ev)
	}
	if _, err := os.Lstat(out); err == nil {
		t.Error("a cancelled export wrote its file")
	}
	e.done()
}

func TestAgentLogLargeEntriesComeInParts(t *testing.T) {
	e := alServer(t)
	// The longest texts an entry holds, of characters that take two bytes on
	// the wire.
	long := strings.Repeat("\"\\\n\t", agentlog.MaxText/4+10)
	var b strings.Builder
	at := alT0.Add(-time.Hour)
	for i := range 110 {
		id := fmt.Sprintf("e%d", i)
		b.WriteString(alCall(id, "Edit", at.Add(time.Duration(i)*time.Second),
			map[string]any{"file_path": "/work/demo/a", "old_string": long, "new_string": long}))
		b.WriteString(alLine("assistant", at.Add(time.Duration(i)*time.Second+time.Millisecond),
			[]any{map[string]any{"type": "text", "text": long}}))
	}
	e.write(alSessionFile, b.String())
	e.ask(`{"type":"agentlog_set","request_id":"on","on":true,"keep":"everything"}`)
	st, _, err := e.s.agentLog(nil)
	if err == nil {
		_, err = st.Collect(context.Background())
	}
	if err != nil {
		t.Fatal(err)
	}
	e.c.send(`{"type":"agentlog_entries","request_id":"p","session":"s1","limit":200}`)
	n, parts, biggest := 0, 0, 0
	for {
		var line []byte
		select {
		case line = <-e.c.sink.lines:
		case <-time.After(60 * time.Second):
			t.Fatal("no part")
		}
		var ev event
		if err := json.Unmarshal(line, &ev); err != nil || ev.str("type") != "agentlog_entries" {
			t.Fatalf("%.200s", line)
		}
		n, parts, biggest = n+len(alList(ev, "entries")), parts+1, max(biggest, len(line))
		if ev["more"] == false {
			if ev.str("next") == "" {
				t.Error("no token for the rest")
			}
			break
		}
		if ev.str("next") != "" {
			t.Error("a part before the last has a token")
		}
	}
	if n != 200 || parts < 2 || biggest > alPartBytes+4096 || biggest < 1<<18 {
		t.Errorf("%d entries in %d parts, the longest line %d bytes", n, parts, biggest)
	}
	e.done()
}

func TestAgentLogExport(t *testing.T) {
	e := alServer(t)
	e.seed()
	e.fill()
	out := filepath.Join(e.home, "out")
	for format, want := range map[string]string{"json": `"target":"make lint"`, "text": "\tfailed\tmake lint\t"} {
		ev := e.ask(`{"type":"agentlog_export","request_id":"a","format":"` + format + `","path":"` + out + `"}`)
		b, err := os.ReadFile(out)
		fi, serr := os.Stat(out)
		if ev.str("type") != "agentlog_exported" || ev["count"] != 3.0 || err != nil || serr != nil ||
			fi.Mode().Perm() != 0o600 || !strings.Contains(string(b), want) {
			t.Fatalf("%s: %v %v %s", format, ev, err, b)
		}
	}
	other := filepath.Join(e.home, "other")
	if err := os.WriteFile(other, []byte("keep me"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(e.home, "link")
	if err := os.Symlink(other, link); err != nil {
		t.Fatal(err)
	}
	setting := filepath.Join(AgentLogDir(e.home), "setting.json")
	before, _ := os.ReadFile(setting)
	for _, path := range []string{link, e.home, filepath.Join(e.home, "no", "x"), setting,
		filepath.Join(e.home, "library", "application support", "PREEN", "agentlog", "setting.json")} {
		e.c.send(`{"type":"agentlog_export","request_id":"b","format":"json","path":"` + path + `"}`)
		e.c.expectError("b", codeAgentLogFailed)
	}
	if b, _ := os.ReadFile(other); string(b) != "keep me" {
		t.Error("written through a link")
	}
	if b, _ := os.ReadFile(setting); string(b) != string(before) {
		t.Error("the setting was replaced")
	}
	if left, _ := filepath.Glob(filepath.Join(e.home, ".preen-*")); len(left) != 0 {
		t.Errorf("temporary files left: %v", left)
	}
	e.done()
}

func TestAgentLogClearAndUnsafeFolder(t *testing.T) {
	e := alServer(t)
	e.seed()
	e.fill()
	ev := e.ask(`{"type":"agentlog_clear","request_id":"c"}`)
	if ev.str("type") != "agentlog_state" || ev["size"] != 0.0 || ev["on"] != true {
		t.Fatalf("clear: %v", ev)
	}
	if ev = e.ask(`{"type":"agentlog_list","request_id":"l","limit":200}`); len(alList(ev, "actions")) != 0 {
		t.Fatalf("after clear: %v", ev)
	}
	e.unsafe()
	e.c.send(`{"type":"agentlog_clear","request_id":"d"}`)
	m := e.c.expectError("d", codeAgentLogFailed)
	if strings.Contains(m.str("message"), e.home) {
		t.Errorf("the message names a path: %v", m)
	}
	e.done()
}

// unsafe puts a link in the place of the log's folder, and gives the undo.
func (e *alEnv) unsafe() func() {
	e.t.Helper()
	dir := AgentLogDir(e.home)
	if err := os.Rename(dir, dir+".real"); err != nil {
		e.t.Fatal(err)
	}
	if err := os.Symlink(dir+".real", dir); err != nil {
		e.t.Fatal(err)
	}
	return func() {
		e.t.Helper()
		if err := os.Remove(dir); err != nil {
			e.t.Fatal(err)
		}
		if err := os.Rename(dir+".real", dir); err != nil {
			e.t.Fatal(err)
		}
	}
}

// watch starts a watch and reads its events up to the first activity.
func (e *alEnv) watch() []event {
	e.t.Helper()
	e.c.send(`{"type":"agentlog_watch","request_id":"w"}`)
	e.k.idle(e.t)
	return e.queued()
}

// queued gives the events that are there now. The watch sends before it waits.
func (e *alEnv) queued() []event {
	var out []event
	for {
		select {
		case l := <-e.c.sink.lines:
			var ev event
			_ = json.Unmarshal(l, &ev)
			out = append(out, ev)
		default:
			return out
		}
	}
}

func alTypes(evs []event) string {
	var out []string
	for _, e := range evs {
		t := strings.TrimPrefix(e.str("type"), "agentlog_")
		if t == "watch" {
			t += ":" + e.str("state")
			if e.str("error") != "" {
				t += ":error"
			}
		}
		out = append(out, t)
	}
	return strings.Join(out, " ")
}

func TestAgentLogWatchSeesNewAndEndedActions(t *testing.T) {
	e := alServer(t)
	e.seed()
	e.write(".claude/projects/-q/s9.jsonl", alBash("z1", "ls", alT0.Add(-time.Minute)))
	e.ask(`{"type":"agentlog_set","request_id":"on","on":true,"keep":"everything"}`)
	got := e.watch()
	// One progress event: the clock stands still, and at most four come a second.
	if alTypes(got) != "progress watch:on activity" || got[0]["files_total"] != 2.0 {
		t.Fatalf("start: %v", got)
	}
	if d := e.k.pending.d; d != alFast {
		t.Fatalf("wait %v", d)
	}
	e.k.pass(t)
	if got = e.queued(); len(got) != 0 {
		t.Fatalf("a quiet pass sent %v", got)
	}
	e.write(alSessionFile, alBash("n1", "go vet", e.k.Now()))
	e.k.pass(t)
	got = e.queued()
	if alTypes(got) != "changes activity" || !slices.Equal(alTargets(got[0]), []string{"go vet"}) ||
		alList(got[0], "actions")[0]["result"] != "open" || got[0]["reset"] != false {
		t.Fatalf("new action: %v", got)
	}
	e.write(alSessionFile, alResult("n1", false, e.k.Now()))
	e.k.pass(t)
	got = e.queued()
	if len(got) == 0 || got[0].str("type") != "agentlog_changes" || alList(got[0], "actions")[0]["result"] != "done" ||
		alList(got[0], "actions")[0]["target"] != "go vet" {
		t.Fatalf("ended action: %v", got)
	}

	// A second watch is refused while this one runs.
	e.c.send(`{"type":"agentlog_watch","request_id":"w2"}`)
	e.c.expectError("w2", codeBusy)
	e.c.send(`{"type":"cancel","request_id":"k","target":"w"}`)
	e.c.expectError("w", codeCancelled)
	for len(e.k.waits) > 0 {
		<-e.k.waits
	}
	if got = e.watch(); alTypes(got) != "watch:on activity" {
		t.Fatalf("the next watch: %v", got)
	}
	e.done()
	if last := e.c.rest(); len(last) != 1 || last[0].str("code") != codeCancelled {
		t.Errorf("the end of the engine: %v", last)
	}
}

func TestAgentLogWatchSlowsDownAndSpeedsUp(t *testing.T) {
	e := alServer(t)
	e.seed()
	e.ask(`{"type":"agentlog_set","request_id":"on","on":true,"keep":"everything"}`)
	e.watch()
	start := e.k.Now()
	for e.k.pending.d == alFast {
		if e.k.Now().Sub(start) > 2*alQuiet {
			t.Fatal("it never slowed down")
		}
		e.k.pass(t)
	}
	if quiet := e.k.Now().Sub(start); quiet != alQuiet || e.k.pending.d != alSlow {
		t.Fatalf("slowed after %v to %v", quiet, e.k.pending.d)
	}
	if d := e.k.pass(t); d != alSlow {
		t.Fatalf("still quiet: %v", d)
	}
	e.queued()
	e.write(alSessionFile, alBash("n1", "go vet", e.k.Now()))
	if d := e.k.pass(t); d != alFast {
		t.Fatalf("after a change: %v", d)
	}
	e.done()
}

func TestAgentLogWatchWhileOff(t *testing.T) {
	e := alServer(t)
	e.seed()
	if got := e.watch(); alTypes(got) != "watch:off" {
		t.Fatalf("off: %v", got)
	}
	for range 40 {
		e.k.pass(t)
	}
	if got := e.queued(); len(got) != 0 || e.reads.Load() != 0 || e.k.pending.d != alSlow {
		t.Fatalf("off: %v, %d reads, wait %v", got, e.reads.Load(), e.k.pending.d)
	}
	if _, err := os.Lstat(AgentLogDir(e.home)); !os.IsNotExist(err) {
		t.Fatalf("the folder was made: %v", err)
	}
	// Turned on here, the watch wakes and collects.
	e.c.send(`{"type":"agentlog_set","request_id":"on","on":true,"keep":"everything"}`)
	e.k.idle(t)
	got := e.queued()
	if !slices.ContainsFunc(got, func(ev event) bool { return ev.str("state") == "on" }) || e.reads.Load() == 0 {
		t.Fatalf("turned on: %v", got)
	}
	// Turned off elsewhere, it says so and reads no more.
	st, _, err := e.s.agentLog(nil)
	if err == nil {
		err = st.SetSetting(false, "everything")
	}
	if err != nil {
		t.Fatal(err)
	}
	e.k.pass(t)
	reads := e.reads.Load()
	e.k.pass(t)
	if got = e.queued(); alTypes(got) != "watch:off" || e.reads.Load() != reads {
		t.Fatalf("turned off: %v", got)
	}
	e.done()
}

func TestAgentLogWatchSendsResetOnClear(t *testing.T) {
	e := alServer(t)
	e.seed()
	e.ask(`{"type":"agentlog_set","request_id":"on","on":true,"keep":"everything"}`)
	e.watch()
	e.c.send(`{"type":"agentlog_clear","request_id":"c"}`)
	e.k.idle(t)
	got := e.queued()
	i := slices.IndexFunc(got, func(ev event) bool { return ev.str("type") == "agentlog_changes" })
	if i < 0 || got[i]["reset"] != true || len(alList(got[i], "actions")) != 0 {
		t.Fatalf("clear: %v", got)
	}
	e.done()
}

func TestAgentLogWatchTellsAnErrorOnce(t *testing.T) {
	e := alServer(t)
	e.seed()
	e.ask(`{"type":"agentlog_set","request_id":"on","on":true,"keep":"everything"}`)
	e.watch()
	undo := e.unsafe()
	for range 5 {
		e.k.pass(t)
	}
	got := e.queued()
	if alTypes(got) != "watch:on:error" || strings.Contains(got[0].str("error"), e.home) {
		t.Fatalf("an error: %v", got)
	}
	undo()
	e.k.pass(t)
	if got = e.queued(); len(got) == 0 || alTypes(got[:1]) != "watch:on" {
		t.Fatalf("the end of the error: %v", got)
	}
	e.done()
}

func TestAgentLogWatchWhileAnotherCollects(t *testing.T) {
	e := alServer(t)
	e.ask(`{"type":"agentlog_set","request_id":"on","on":true,"keep":"everything"}`)
	lock, err := os.OpenFile(filepath.Join(AgentLogDir(e.home), "collect.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	if got := e.watch(); alTypes(got) != "watch:busy activity" || e.reads.Load() != 0 {
		t.Fatalf("busy: %v", got)
	}
	// What the other one stored is shown: collect in its place, with the lock
	// free for that long.
	e.seed()
	_ = syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	st, _, err := e.s.agentLog(nil)
	if err == nil {
		_, err = st.Collect(context.Background())
	}
	if err == nil {
		err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX)
	}
	if err != nil {
		t.Fatal(err)
	}
	e.k.pass(t)
	got := e.queued()
	if alTypes(got) != "changes activity" || len(alList(got[0], "actions")) != 3 {
		t.Fatalf("what the other stored: %v", got)
	}
	e.done()
}

func TestAgentLogMarks(t *testing.T) {
	e := alServer(t)
	e.seed()
	at := alT0.Add(-30 * time.Minute)
	e.write(alSessionFile, alBash("m1", "sudo rm -rf ~", at)+alResult("m1", true, at.Add(time.Second)))
	e.fill()
	marks := func(a map[string]any) string {
		var out []string
		l, _ := a["look"].([]any)
		for _, v := range l {
			m := v.(map[string]any)
			high, _ := m["high"].(bool)
			out = append(out, fmt.Sprintf("%s %v %v", m["rule"], high, m["why"] != ""))
		}
		return strings.Join(out, " ")
	}
	const want = "big-delete true true admin false true"
	ev := e.ask(`{"type":"agentlog_list","request_id":"l","limit":10,"needs_look":true}`)
	if got := alList(ev, "actions"); len(got) != 1 || marks(got[0]) != want || got[0]["result"] != "failed" {
		t.Fatalf("list: %v", ev)
	}
	ev = e.ask(`{"type":"agentlog_activity","request_id":"a"}`)
	if got := alList(ev, "agents"); len(got) != 1 || got[0]["marked"] != float64(1) || got[0]["high"] != float64(1) {
		t.Fatalf("activity: %v", ev)
	}
	e.done()
}
