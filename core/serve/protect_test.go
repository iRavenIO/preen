package serve

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/protect/ignore"
	"github.com/iRavenIO/preen/core/protect/scan"
)

const (
	protSHA1 = "1111111111111111111111111111111111111111111111111111111111111111"
	protSHA2 = "2222222222222222222222222222222222222222222222222222222222222222"
)

// fakeProtect stands in for scan.Scan. It records every Options it gets.
type fakeProtect struct {
	mu    sync.Mutex
	calls []scan.Options
	run   func(ctx context.Context, o scan.Options) (scan.Result, error)
}

func (f *fakeProtect) scan(ctx context.Context, o scan.Options) (scan.Result, error) {
	f.mu.Lock()
	f.calls = append(f.calls, o)
	f.mu.Unlock()
	if f.run != nil {
		return f.run(ctx, o)
	}
	return protDefault(ctx, o)
}

// protDefault is the result of the fake scan: two findings.
func protDefault(context.Context, scan.Options) (scan.Result, error) {
	return scan.Result{
		Verdict: scan.VerdictFound,
		Summary: "Preen found 2 items.",
		Findings: []scan.Finding{
			{ID: "f1", Path: "/fake/a", Size: 10, SHA256: protSHA1, Group: scan.GroupMalware},
			{ID: "f2", Path: "/fake/b", Size: 20, SHA256: protSHA2, Group: scan.GroupSuspicious},
		},
		Counts: scan.Counts{Files: 5, Read: 4, Bytes: 300},
	}, nil
}

func (f *fakeProtect) got() []scan.Options {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]scan.Options(nil), f.calls...)
}

// protectHome is a temp home with no link on its way, as the keep list needs.
func protectHome(t *testing.T) string {
	t.Helper()
	h, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func protectServer(t *testing.T, f *fakeProtect, home string) *server {
	t.Helper()
	s := testServer(&fakeEngine{store: openStore(t)})
	s.home = func() (string, error) { return home, nil }
	if f != nil {
		s.protScan = f.scan
	}
	return s
}

func keepStore(t *testing.T, home string, es ...ignore.Entry) *ignore.Store {
	t.Helper()
	st, err := ignore.OpenAt(home)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range es {
		if err := st.Add(e); err != nil {
			t.Fatal(err)
		}
	}
	return st
}

func TestProtectScanAnswerHasTheResult(t *testing.T) {
	c := start(t, protectServer(t, &fakeProtect{}, protectHome(t)))
	c.hello()
	c.send(`{"type":"protect_scan","request_id":"7"}`)
	e := c.next()
	if e.str("type") != "protect_scan_done" || e.str("request_id") != "7" || e.str("scan") != "p1" {
		t.Fatalf("event = %v", e)
	}
	if e.str("verdict") != "found" || e.str("summary") != "Preen found 2 items." {
		t.Errorf("verdict, summary = %q, %q", e.str("verdict"), e.str("summary"))
	}
	counts, _ := e["counts"].(map[string]any)
	if counts["files"] != float64(5) || counts["read"] != float64(4) || counts["bytes"] != float64(300) {
		t.Errorf("counts = %v", counts)
	}
	fs, _ := e["findings"].([]any)
	if len(fs) != 2 {
		t.Fatalf("findings = %v", e["findings"])
	}
	for i, want := range []string{"f1", "f2"} {
		if f, _ := fs[i].(map[string]any); f["id"] != want {
			t.Errorf("finding %d = %v", i, fs[i])
		}
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestProtectScanFindingsEmptyIsAList(t *testing.T) {
	f := &fakeProtect{run: func(context.Context, scan.Options) (scan.Result, error) {
		return scan.Result{Verdict: scan.VerdictClean, Summary: "No threats found."}, nil
	}}
	c := start(t, protectServer(t, f, protectHome(t)))
	c.hello()
	c.send(`{"type":"protect_scan","request_id":"7"}`)
	e := c.next()
	fs, ok := e["findings"].([]any)
	if !ok || len(fs) != 0 {
		t.Errorf("findings = %#v, want []", e["findings"])
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestProtectScanPassesHomeVersionAndKeepList(t *testing.T) {
	home := protectHome(t)
	keepStore(t, home, ignore.Entry{SHA256: protSHA1, Path: "/fake/a"})
	f := &fakeProtect{}
	c := start(t, protectServer(t, f, home))
	c.hello()
	c.send(`{"type":"protect_scan","request_id":"7","path":"/elsewhere","folder":"/elsewhere"}`)
	if e := c.next(); e.str("type") != "protect_scan_done" {
		t.Fatalf("event = %v", e)
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
	got := f.got()
	if len(got) != 1 {
		t.Fatalf("calls = %v", got)
	}
	o := got[0]
	if o.Home != home || o.Version != "9.9.9" {
		t.Errorf("home, version = %q, %q", o.Home, o.Version)
	}
	if o.Ignore == nil || !o.Ignore.Has(protSHA1, "/fake/a") || o.Ignore.Has(protSHA2, "/fake/b") {
		t.Errorf("ignore = %v", o.Ignore)
	}
	if o.Progress == nil {
		t.Error("no progress callback")
	}
}

func TestProtectScanKeepListUnreadableAddsANote(t *testing.T) {
	home := protectHome(t)
	dir := filepath.Join(home, "Library", "Application Support", "Preen")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ignore.FileName), []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	f := &fakeProtect{}
	c := start(t, protectServer(t, f, home))
	c.hello()
	c.send(`{"type":"protect_scan","request_id":"7"}`)
	e := c.next()
	notes, _ := e["notes"].([]any)
	if len(notes) != 1 || notes[0] != "The list of findings you keep could not be read." {
		t.Errorf("notes = %v", e["notes"])
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
	if o := f.got()[0]; o.Ignore != nil {
		t.Errorf("ignore = %v, want none", o.Ignore)
	}
}

func TestProtectScanSendsProgress(t *testing.T) {
	f2 := &fakeProtect{run: func(ctx context.Context, o scan.Options) (scan.Result, error) {
		o.Progress(scan.Progress{Place: "/Users/x/Down\x1bloads", Counts: scan.Counts{Files: 3, Read: 2, Bytes: 99}, Findings: 1})
		o.Progress(scan.Progress{Place: "/Users/x/Too/soon", Counts: scan.Counts{Files: 4}})
		return protDefault(ctx, o)
	}}
	s := protectServer(t, f2, protectHome(t))
	fixed := time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return fixed }
	c := start(t, s)
	c.hello()
	c.send(`{"type":"protect_scan","request_id":"7"}`)
	got := c.until("protect_scan_done")
	if len(got) != 2 {
		t.Fatalf("events = %v, want one progress (the second is within the throttle) and the answer", got)
	}
	p := got[0]
	if p.str("type") != "protect_progress" || p.str("request_id") != "7" || p.str("place") != "/Users/x/Down?loads" {
		t.Errorf("progress = %v", p)
	}
	if p["files"] != float64(3) || p["read"] != float64(2) || p["bytes"] != float64(99) || p["findings"] != float64(1) {
		t.Errorf("progress figures = %v", p)
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestProtectScanFailureHidesTheError(t *testing.T) {
	f := &fakeProtect{run: func(context.Context, scan.Options) (scan.Result, error) {
		return scan.Result{}, errors.New("open /Users/secret/Library: denied")
	}}
	c := start(t, protectServer(t, f, protectHome(t)))
	c.hello()
	c.send(`{"type":"protect_scan","request_id":"v"}`)
	e := c.expectError("v", "protect-failed")
	if e.str("message") != "the Protection scan could not run" {
		t.Errorf("message = %q", e.str("message"))
	}
	b, _ := json.Marshal(e)
	if strings.Contains(string(b), "/Users/secret") {
		t.Errorf("the path reached the client: %s", b)
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(c.errw.String(), "/Users/secret") {
		t.Errorf("the raw error is not in the log: %q", c.errw.String())
	}
}

func TestProtectScanHomeUnknownFails(t *testing.T) {
	s := protectServer(t, &fakeProtect{}, "")
	s.home = func() (string, error) { return "", errors.New("no home") }
	c := start(t, s)
	c.hello()
	c.send(`{"type":"protect_scan","request_id":"v"}`)
	c.expectError("v", "protect-failed")
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestProtectScanCancelled(t *testing.T) {
	started := make(chan struct{})
	f := &fakeProtect{run: func(ctx context.Context, _ scan.Options) (scan.Result, error) {
		close(started)
		<-ctx.Done()
		return scan.Result{Verdict: scan.VerdictIncomplete, Cancelled: true}, nil
	}}
	s := protectServer(t, f, protectHome(t))
	c := start(t, s)
	c.hello()
	c.send(`{"type":"protect_scan","request_id":"v"}`)
	<-started
	c.send(`{"type":"cancel","request_id":"x","target":"v"}`)
	e := c.expectError("v", "cancelled")
	if e.str("message") != "the request was cancelled" {
		t.Errorf("message = %q", e.str("message"))
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
	s.protMu.Lock()
	defer s.protMu.Unlock()
	if s.protID != "" || s.protRunning {
		t.Errorf("kept %q, running %v after a cancel", s.protID, s.protRunning)
	}
}

func TestProtectScanSecondWhileRunningIsBusy(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	f := &fakeProtect{}
	var once sync.Once
	f.run = func(ctx context.Context, o scan.Options) (scan.Result, error) {
		first := false
		once.Do(func() { first = true })
		if first {
			close(started)
			<-release
		}
		return protDefault(ctx, o)
	}
	c := start(t, protectServer(t, f, protectHome(t)))
	c.hello()
	c.send(`{"type":"protect_scan","request_id":"1"}`)
	<-started
	c.send(`{"type":"protect_scan","request_id":"2"}`)
	e := c.expectError("2", "busy")
	if e.str("message") != "a Protection scan is already running" {
		t.Errorf("message = %q", e.str("message"))
	}
	close(release)
	if e := c.next(); e.str("type") != "protect_scan_done" || e.str("request_id") != "1" {
		t.Fatalf("event = %v", e)
	}
	c.send(`{"type":"protect_scan","request_id":"3"}`)
	if e := c.next(); e.str("type") != "protect_scan_done" || e.str("scan") != "p2" {
		t.Fatalf("after the first ended: %v", e)
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestProtectScanNewIdEachTime(t *testing.T) {
	s := protectServer(t, &fakeProtect{}, protectHome(t))
	c := start(t, s)
	c.hello()
	for i, want := range []string{"p1", "p2", "p3"} {
		c.sendJSON(map[string]any{"type": "protect_scan", "request_id": "r" + want})
		if e := c.next(); e.str("scan") != want {
			t.Errorf("scan %d = %v", i, e)
		}
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
	s.protMu.Lock()
	defer s.protMu.Unlock()
	if s.protID != "p3" || len(s.protRes.Findings) != 2 {
		t.Errorf("kept %q with %d findings", s.protID, len(s.protRes.Findings))
	}
}

func entriesOf(t *testing.T, e event) []map[string]any {
	t.Helper()
	raw, ok := e["entries"].([]any)
	if !ok {
		t.Fatalf("entries = %#v", e["entries"])
	}
	out := make([]map[string]any, 0, len(raw))
	for _, r := range raw {
		out = append(out, r.(map[string]any))
	}
	return out
}

func TestProtectIgnoreListAndRemove(t *testing.T) {
	home := protectHome(t)
	st := keepStore(t, home,
		ignore.Entry{SHA256: protSHA1, Path: "/fake/a"},
		ignore.Entry{Key: "rule-x|ext-y"})
	c := start(t, protectServer(t, nil, home))
	c.hello()
	c.send(`{"type":"protect_ignore","request_id":"8","op":"list"}`)
	e := c.next()
	if e.str("type") != "protect_ignore_done" || e.str("request_id") != "8" {
		t.Fatalf("event = %v", e)
	}
	if _, ok := e["removed"]; ok {
		t.Errorf("list carries removed: %v", e)
	}
	es := entriesOf(t, e)
	if len(es) != 2 {
		t.Fatalf("entries = %v", es)
	}
	for _, x := range es {
		for _, k := range []string{"sha256", "path", "key"} {
			if _, ok := x[k]; !ok {
				t.Errorf("entry %v has no %s", x, k)
			}
		}
	}
	c.send(`{"type":"protect_ignore","request_id":"9","op":"remove","entry":{"sha256":"` + protSHA1 + `","path":"/fake/a"}}`)
	e = c.next()
	if e.str("type") != "protect_ignore_done" || e["removed"] != true {
		t.Fatalf("remove = %v", e)
	}
	if es := entriesOf(t, e); len(es) != 1 || es[0]["key"] != "rule-x|ext-y" {
		t.Errorf("entries left = %v", es)
	}
	c.send(`{"type":"protect_ignore","request_id":"10","op":"list"}`)
	if es := entriesOf(t, c.next()); len(es) != 1 {
		t.Errorf("list after remove = %v", es)
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(st.Path())
	if err != nil {
		t.Fatal(err)
	}
	disk, err := ignore.Parse(b)
	if err != nil || len(disk) != 1 || disk[0].Key != "rule-x|ext-y" {
		t.Errorf("file on disk = %v, %v", disk, err)
	}
}

func TestProtectIgnoreRemoveUnknownIsFalse(t *testing.T) {
	home := protectHome(t)
	keepStore(t, home, ignore.Entry{SHA256: protSHA1, Path: "/fake/a"})
	c := start(t, protectServer(t, nil, home))
	c.hello()
	c.send(`{"type":"protect_ignore","request_id":"9","op":"remove","entry":{"key":"not-there"}}`)
	e := c.next()
	if e.str("type") != "protect_ignore_done" || e["removed"] != false {
		t.Fatalf("event = %v", e)
	}
	if es := entriesOf(t, e); len(es) != 1 {
		t.Errorf("entries = %v", es)
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestProtectIgnoreBadEntryIsRefused(t *testing.T) {
	home := protectHome(t)
	st := keepStore(t, home, ignore.Entry{SHA256: protSHA1, Path: "/fake/a"})
	c := start(t, protectServer(t, nil, home))
	c.hello()
	for i, entry := range []string{
		`{"sha256":"` + protSHA1 + `","path":"/fake/../fake/a"}`,
		`{"sha256":"ABC","path":"/fake/a"}`,
		`{"key":"k","path":"/fake/a"}`,
		`null`,
	} {
		id := string(rune('a' + i))
		c.send(`{"type":"protect_ignore","request_id":"` + id + `","op":"remove","entry":` + entry + `}`)
		e := c.expectError(id, "bad-request")
		if e.str("message") != "the entry is not well formed" {
			t.Errorf("entry %s: message = %q", entry, e.str("message"))
		}
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
	if es, err := st.List(); err != nil || len(es) != 1 {
		t.Errorf("list = %v, %v", es, err)
	}
}

func TestProtectIgnoreBadOp(t *testing.T) {
	c := start(t, protectServer(t, nil, protectHome(t)))
	c.hello()
	for i, op := range []string{"add", ""} {
		id := string(rune('a' + i))
		c.sendJSON(map[string]any{"type": "protect_ignore", "request_id": id, "op": op, "entry": map[string]any{"key": "k"}})
		e := c.expectError(id, "bad-request")
		if e.str("message") != "op is list or remove" {
			t.Errorf("op %q: message = %q", op, e.str("message"))
		}
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestProtectIgnoreStoreFails(t *testing.T) {
	home := protectHome(t)
	dir := filepath.Join(home, "Library", "Application Support", "Preen")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ignore.FileName), []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	c := start(t, protectServer(t, nil, home))
	c.hello()
	c.send(`{"type":"protect_ignore","request_id":"a","op":"list"}`)
	if e := c.expectError("a", "protect-failed"); e.str("message") != "the list of findings you keep could not be read" {
		t.Errorf("message = %q", e.str("message"))
	}
	c.send(`{"type":"protect_ignore","request_id":"b","op":"remove","entry":{"key":"k"}}`)
	if e := c.expectError("b", "protect-failed"); e.str("message") != "the list of findings you keep could not be read" {
		t.Errorf("message = %q", e.str("message"))
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

func TestHelloListsProtect(t *testing.T) {
	c := start(t, testServer(&fakeEngine{store: openStore(t)}))
	c.send(`{"type":"hello","request_id":"1","protocol":1}`)
	caps, _ := c.next()["capabilities"].([]any)
	at := -1
	for i, v := range caps {
		if v == "protect" {
			at = i
		}
	}
	if at < 1 || caps[at-1] != "vitals" {
		t.Errorf("capabilities = %v, want protect right after vitals", caps)
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}

// A judgement of one file does not take the place of the last scan; the next
// scan does.
func TestProtectFileKeepsTheLastScan(t *testing.T) {
	home := protectHome(t)
	s := protectServer(t, &fakeProtect{}, home)
	s.protFile = func(context.Context, scan.Options, string) (scan.Result, error) { return scan.Result{}, nil }
	c := start(t, s)
	c.hello()
	held := func(id string) bool {
		s.protMu.Lock()
		defer s.protMu.Unlock()
		_, ok := s.protHeld(id)
		return ok
	}
	c.sendJSON(map[string]any{"type": "protect_scan", "request_id": "r1"})
	c.next()
	c.sendJSON(map[string]any{"type": "protect_file", "request_id": "r2", "path": filepath.Join(home, "x")})
	if e := c.next(); e.str("scan") != "p2" || !held("p1") || !held("p2") || held("") {
		t.Errorf("after one file: %v", e)
	}
	c.sendJSON(map[string]any{"type": "protect_scan", "request_id": "r3"})
	c.next()
	if held("p1") || held("p2") || !held("p3") {
		t.Error("an older scan is still held")
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}
