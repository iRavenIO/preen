package agentlog

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/speedtest"
)

// Every database here is made by the test with the sqlite3 program of macOS.

const ocSchemaNew = `
CREATE TABLE session_v2 (id text PRIMARY KEY, parent_id text, directory text NOT NULL, title text, version text NOT NULL,
  time_created integer NOT NULL, time_updated integer NOT NULL);
CREATE TABLE session_message (id text PRIMARY KEY, session_id text NOT NULL, type text NOT NULL, seq integer NOT NULL,
  time_created integer NOT NULL, time_updated integer NOT NULL, data text NOT NULL);
CREATE INDEX session_message_seq ON session_message (session_id, seq);
CREATE INDEX session_message_type ON session_message (session_id, type, seq);
CREATE INDEX session_message_time_id ON session_message (session_id, time_created, id);
CREATE INDEX session_message_time ON session_message (time_created);
`

// The old tables have no index on message but its id, as far as it is known.
const ocSchemaOld = `
CREATE TABLE session (id text PRIMARY KEY, parent_id text, directory text NOT NULL, title text, version text NOT NULL,
  time_created integer NOT NULL, time_updated integer NOT NULL);
CREATE TABLE message (id text PRIMARY KEY, session_id text NOT NULL, time_created integer NOT NULL,
  time_updated integer NOT NULL, data text NOT NULL);
CREATE TABLE part (id text PRIMARY KEY, message_id text NOT NULL, session_id text NOT NULL,
  time_created integer NOT NULL, time_updated integer NOT NULL, data text NOT NULL);
CREATE INDEX part_session ON part (session_id);
`

const ocT = int64(1_790_000_000_000)

func ocPath(home string) string { return filepath.Join(home, opencodeDB) }

func ocRun(t *testing.T, db, script string) {
	t.Helper()
	cmd := exec.Command("/usr/bin/sqlite3", "-bail", db)
	cmd.Stdin = strings.NewReader(script)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("sqlite3: %v: %s", err, out)
	}
}

// ocHome makes a home with a database in WAL mode.
func ocHome(t *testing.T, schema ...string) (home, db string) {
	t.Helper()
	home = t.TempDir()
	db = ocPath(home)
	if err := os.MkdirAll(filepath.Dir(db), 0o700); err != nil {
		t.Fatal(err)
	}
	ocRun(t, db, "PRAGMA journal_mode=WAL;\n"+strings.Join(schema, ""))
	return home, db
}

func quoted(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

func asJSON(v any) string {
	if s, ok := v.(string); ok {
		return quoted(s)
	}
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return quoted(string(b))
}

func ocSession(table, id, parent string) string {
	p := "NULL"
	if parent != "" {
		p = quoted(parent)
	}
	return fmt.Sprintf("INSERT INTO %s VALUES (%s, %s, '/Users/x/proj', 't', '1.2.3', %d, %d);\n", table, quoted(id), p, ocT, ocT+1000)
}

func ocMsg(id, session, kind string, at int64, data any) string {
	return fmt.Sprintf("INSERT OR REPLACE INTO session_message VALUES (%s, %s, %s, %d, %d, %d, %s);\n",
		quoted(id), quoted(session), quoted(kind), at, ocT+at, ocT+at, asJSON(data))
}

func ocUser(id, session string, at int64, text string) string {
	return ocMsg(id, session, "user", at, m{"time": m{"created": ocT + at}, "text": text, "files": []any{}, "agents": []any{}})
}

func ocAssistant(id, session string, at int64, done bool, parts ...m) string {
	times := m{"created": ocT + at}
	if done {
		times["completed"] = ocT + at + 5
	}
	return ocMsg(id, session, "assistant", at, m{"time": times, "agent": "build", "content": parts, "finish": "stop"})
}

func ocTool(id, name, status string, input m, more ...m) m {
	state := m{"status": status, "input": input, "content": []m{}}
	for _, x := range more {
		for k, v := range x {
			state[k] = v
		}
	}
	times := m{"created": ocT + 1}
	if status == "completed" || status == "error" {
		times["completed"] = ocT + 2
	}
	return m{"type": "tool", "id": id, "name": name, "executed": false, "state": state, "time": times}
}

func said0(text string) m { return m{"content": []m{{"type": "text", "text": text}}} }

func ocRead(t *testing.T, home, session string, from Cursor, keep Keep) Batch {
	t.Helper()
	return readWith(t, NewOpencode(), home, opencodeDB+"#"+session, from, keep)
}

// ocAll reads until nothing more is said, and counts what was given by ID.
func ocAll(t *testing.T, home, session string, cur Cursor, given map[string]int) Cursor {
	t.Helper()
	for range 10_000 {
		b := ocRead(t, home, session, cur, Everything)
		for _, a := range b.New {
			given["new "+a.ID]++
		}
		for _, a := range b.Updates {
			given["update "+a.ID]++
		}
		for _, e := range b.Entries {
			given["entry "+e.ID]++
		}
		cur = b.Cursor
		if !b.More {
			return cur
		}
	}
	t.Fatal("the reading does not end")
	return cur
}

func once(t *testing.T, given map[string]int) {
	t.Helper()
	for id, n := range given {
		if n != 1 {
			t.Errorf("%s given %d times", id, n)
		}
	}
}

func ocEveryKind() string {
	c := secretWords
	return ocSchemaNew + ocSession("session_v2", "ses_1", "") +
		ocUser("msg_1", "ses_1", 1, c+" please") +
		ocMsg("msg_2", "ses_1", "synthetic", 2, m{"text": c + " added"}) +
		ocMsg("msg_3", "ses_1", "system", 3, m{"text": c}) +
		ocAssistant("msg_4", "ses_1", 4, true,
			m{"type": "reasoning", "text": c + " think"},
			m{"type": "text", "text": c + " answer"},
			ocTool("c1", "bash", "completed", m{"command": "go test", "description": "run tests"}, said0(c+" out"), m{"metadata": m{"exit": 1}}),
			ocTool("c2", "read", "completed", m{"path": "/tmp/a"}, said0(c)),
			ocTool("c3", "write", "completed", m{"filePath": "/tmp/b", "content": c}),
			ocTool("c4", "edit", "completed", m{"filePath": "/tmp/c", "oldString": c + " o", "newString": c + " n"}),
			ocTool("c5", "apply_patch", "completed", m{"patchText": "*** Begin Patch\n*** Add File: d.txt\n+" + c + "\n*** End Patch"}),
			ocTool("c6", "grep", "error", m{"pattern": "foo", "path": "/tmp"}, m{"error": m{"type": "x", "message": c + " bad"}}),
			ocTool("c7", "webfetch", "completed", m{"url": "https://example.com/a"}),
			ocTool("c8", "websearch", "completed", m{"query": "go"}),
			ocTool("c9", "task", "completed", m{"subagent_type": "explore", "description": "look", "prompt": c}),
			ocTool("c10", "question", "completed", m{"questions": c}),
			ocTool("c11", "github_search", "completed", m{"q": c}),
			ocTool("c12", "bash", "error", m{"command": "rm x"}, m{"error": m{"message": opencodeRejected + "."}}),
			ocTool("c13", "bash", "error", m{"command": "rm y"}, m{"error": m{"message": opencodeDenied + "."}}),
		)
}

func TestOpencodeEveryKind(t *testing.T) {
	home, _ := ocHome(t, ocEveryKind())
	b := ocRead(t, home, "ses_1", Cursor{}, Everything)
	got := byID(b.New)
	want := []struct {
		call, target string
		kind         Kind
		result       Result
		by           Refuser
	}{
		{"c1", "go test", KindCommand, ResultFailed, ""},
		{"c2", "/tmp/a", KindFileRead, ResultDone, ""},
		{"c3", "/tmp/b", KindFileChange, ResultDone, ""},
		{"c4", "/tmp/c", KindFileChange, ResultDone, ""},
		{"c5", "d.txt", KindFileChange, ResultDone, ""},
		{"c6", "foo in /tmp", KindFileRead, ResultFailed, ""},
		{"c7", "https://example.com/a", KindWeb, ResultDone, ""},
		{"c8", "go", KindWeb, ResultDone, ""},
		{"c9", "explore", KindHelperAgent, ResultDone, ""},
		{"c10", "", KindQuestion, ResultDone, ""},
		{"c11", "", KindOther, ResultDone, ""},
		{"c12", "rm x", KindCommand, ResultRefused, RefusedByPerson},
		{"c13", "rm y", KindCommand, ResultRefused, RefusedByRule},
	}
	if len(got) != len(want) || b.Unreadable != 0 || b.More {
		t.Fatalf("%d actions, %d unreadable", len(got), b.Unreadable)
	}
	for _, w := range want {
		a := got["opencode:ses_1:"+w.call]
		if a.Kind != w.kind || a.Target != w.target || a.Result != w.result || a.RefusedBy != w.by ||
			a.Agent != "opencode" || a.Version != "1.2.3" || a.Project != "/Users/x/proj" || a.Start.IsZero() || a.End.IsZero() {
			t.Errorf("%s: %+v", w.call, a)
		}
	}
	if got["opencode:ses_1:c11"].Tool != "github_search" || got["opencode:ses_1:c9"].Detail != "look" {
		t.Errorf("tool or detail: %+v", got)
	}
	by := map[Asker]int{}
	for _, e := range entriesOf(b.Entries, EntryRequest) {
		by[e.By]++
	}
	if by[ByPerson] != 1 || by[ByProgram] != 1 {
		t.Errorf("requests: %v", by)
	}
	if n := len(entriesOf(b.Entries, EntryAnswer)) + len(entriesOf(b.Entries, EntryThought)); n != 2 {
		t.Errorf("%d words", n)
	}
	if n := len(entriesOf(b.Entries, EntryChange)); n != 3 {
		t.Errorf("%d changes", n)
	}
	if n := len(entriesOf(b.Entries, EntryOutput)); n != 5 {
		t.Errorf("%d outputs", n)
	}
	leaves(t, NewOpencode(), home, opencodeDB+"#ses_1")
	again := ocRead(t, home, "ses_1", b.Cursor, Everything)
	if len(again.New)+len(again.Updates)+len(again.Entries) != 0 {
		t.Errorf("given twice: %+v", again)
	}
}

func TestOpencodeCallOverTwoReads(t *testing.T) {
	first := ocAssistant("msg_2", "ses_1", 2, false,
		m{"type": "text", "text": "half"},
		ocTool("c1", "bash", "running", m{"command": "sleep 1"}),
		m{"type": "tool", "id": "c2", "name": "bash", "state": m{"status": "pending", "input": `{"comm`}})
	home, db := ocHome(t, ocSchemaNew, ocSession("session_v2", "ses_1", ""), ocUser("msg_1", "ses_1", 1, "go"), first)
	given := map[string]int{}
	cur := ocAll(t, home, "ses_1", Cursor{}, given)
	if len(cur.Open) != 1 || given["new opencode:ses_1:c1"] != 1 || given["new opencode:ses_1:c2"] != 0 ||
		given["entry opencode:ses_1:msg_2:0"] != 0 {
		t.Fatalf("%v %+v", given, cur.Open)
	}
	// The same again gives nothing: the open call is not given twice.
	cur = ocAll(t, home, "ses_1", cur, given)
	once(t, given)
	ocRun(t, db, ocAssistant("msg_2", "ses_1", 2, true,
		m{"type": "text", "text": "half and whole"},
		ocTool("c1", "bash", "completed", m{"command": "sleep 1"}, said0("ok")),
		ocTool("c2", "bash", "completed", m{"command": "true"})))
	b := ocRead(t, home, "ses_1", cur, Everything)
	if len(b.Updates) != 1 || b.Updates[0].Result != ResultDone || len(b.New) != 1 || len(b.Cursor.Open) != 0 {
		t.Fatalf("%+v", b)
	}
	if e := entriesOf(b.Entries, EntryAnswer); len(e) != 1 || e[0].Text != "half and whole" {
		t.Errorf("%+v", e)
	}
	cur = ocAll(t, home, "ses_1", cur, given)
	ocAll(t, home, "ses_1", cur, given)
	once(t, given)
	// A message that was removed changes nothing.
	ocRun(t, db, "DELETE FROM session_message;\n"+ocUser("msg_0", "ses_1", 0, "older")+ocUser("msg_9", "ses_1", 9, "newer"))
	n := len(given)
	ocAll(t, home, "ses_1", cur, given)
	once(t, given)
	if len(given) != n+1 {
		t.Errorf("after a removal: %v", given)
	}
}

func TestOpencodeMessageLeftOpen(t *testing.T) {
	home, _ := ocHome(t, ocSchemaNew, ocSession("session_v2", "ses_1", ""),
		ocAssistant("msg_1", "ses_1", 1, false, m{"type": "text", "text": "cut off"}, ocTool("c1", "bash", "running", m{"command": "x"})),
		ocAssistant("msg_2", "ses_1", 2, true, m{"type": "text", "text": "next"}))
	b := ocRead(t, home, "ses_1", Cursor{}, Everything)
	if len(entriesOf(b.Entries, EntryAnswer)) != 2 || b.Cursor.Offset != ocT+2 {
		t.Errorf("a message that was left holds the reading: %d %+v", b.Cursor.Offset-ocT, b.Entries)
	}
}

func TestOpencodeHelperAndMasks(t *testing.T) {
	home, _ := ocHome(t, ocSchemaNew, ocSession("session_v2", "ses_h", "ses_1"), ocUser("msg_1", "ses_h", 1, "do it"))
	b := ocRead(t, home, "ses_h", Cursor{}, Everything)
	if len(b.Entries) != 1 || b.Entries[0].By != ByAgent || b.Entries[0].ParentSession != "ses_1" {
		t.Fatalf("%+v", b.Entries)
	}
	for _, s := range secrets() {
		if strings.ContainsRune(s.text, 0x1b) {
			continue
		}
		home, _ := ocHome(t, ocSchemaNew, ocSession("session_v2", "ses_1", ""), ocUser("msg_1", "ses_1", 1, s.text),
			ocAssistant("msg_2", "ses_1", 2, true, m{"type": "text", "text": s.text},
				ocTool("c1", "bash", "completed", m{"command": s.text, "description": s.text}, said0(s.text)),
				ocTool("c2", "write", "completed", m{"filePath": "/tmp/a", "content": s.text})))
		b := ocRead(t, home, "ses_1", Cursor{}, Everything)
		if len(b.New) != 2 || len(b.Entries) == 0 {
			t.Fatalf("nothing read for %q: %+v", s.text, b)
		}
		if strings.Contains(shownStrings(b), s.secret) {
			t.Errorf("shown: %q in %q", s.secret, shownStrings(b))
		}
	}
}

func ocOldMsg(id, session, role string, at int64, done bool) string {
	times := m{"created": ocT + at}
	if done {
		times["completed"] = ocT + at + 5
	}
	return fmt.Sprintf("INSERT OR REPLACE INTO message VALUES (%s, %s, %d, %d, %s);\n",
		quoted(id), quoted(session), ocT+at, ocT+at, asJSON(m{"role": role, "time": times}))
}

func ocPart(id, msg, session string, at int64, data m) string {
	return fmt.Sprintf("INSERT OR REPLACE INTO part VALUES (%s, %s, %s, %d, %d, %s);\n",
		quoted(id), quoted(msg), quoted(session), ocT+at, ocT+at, asJSON(data))
}

func ocOldTool(call, tool, status string, input m, more m) m {
	state := m{"status": status, "input": input, "time": m{"start": ocT + 1, "end": ocT + 2}}
	for k, v := range more {
		state[k] = v
	}
	return m{"type": "tool", "callID": call, "tool": tool, "state": state}
}

func oldSession() string {
	return ocSession("session", "ses_1", "") +
		ocOldMsg("msg_1", "ses_1", "user", 1, false) +
		ocPart("prt_1", "msg_1", "ses_1", 1, m{"type": "text", "text": "please"}) +
		ocOldMsg("msg_2", "ses_1", "assistant", 2, false) +
		ocPart("prt_2", "msg_2", "ses_1", 2, m{"type": "reasoning", "text": "hm"}) +
		ocPart("prt_3", "msg_2", "ses_1", 3, ocOldTool("c1", "bash", "completed", m{"command": "make"}, m{"output": "built", "metadata": m{"exit": 2}})) +
		ocPart("prt_4", "msg_2", "ses_1", 4, ocOldTool("c2", "edit", "running", m{"filePath": "/tmp/a", "oldString": "a", "newString": "b"}, nil))
}

func TestOpencodeOldFormat(t *testing.T) {
	home, db := ocHome(t, ocSchemaOld, oldSession())
	given := map[string]int{}
	cur := ocAll(t, home, "ses_1", Cursor{}, given)
	if len(cur.Open) != 1 || given["new opencode:ses_1:c1"] != 1 || given["entry opencode:ses_1:prt_1:0"] != 1 ||
		given["entry opencode:ses_1:prt_2:0"] != 0 {
		t.Fatalf("%v", given)
	}
	cur = ocAll(t, home, "ses_1", cur, given)
	ocRun(t, db, ocOldMsg("msg_2", "ses_1", "assistant", 2, true)+
		ocPart("prt_4", "msg_2", "ses_1", 4, ocOldTool("c2", "edit", "error", m{"filePath": "/tmp/a"}, m{"error": "no match"}))+
		ocPart("prt_5", "msg_2", "ses_1", 5, m{"type": "text", "text": "done", "time": m{"start": ocT, "end": ocT}}))
	b := ocRead(t, home, "ses_1", cur, Everything)
	if len(b.Updates) != 1 || b.Updates[0].Result != ResultFailed || len(entriesOf(b.Entries, EntryAnswer)) != 1 ||
		len(entriesOf(b.Entries, EntryThought)) != 1 || len(entriesOf(b.Entries, EntryOutput)) != 1 {
		t.Fatalf("%+v", b)
	}
	cur = ocAll(t, home, "ses_1", cur, given)
	ocAll(t, home, "ses_1", cur, given)
	once(t, given)
	a := ocRead(t, home, "ses_1", Cursor{}, ActionsOnly)
	if len(a.New) != 2 || len(a.Entries) != 0 || a.New[0].Result != ResultFailed {
		t.Errorf("%+v", a)
	}
}

func TestOpencodeBothFormats(t *testing.T) {
	home, db := ocHome(t, ocSchemaNew, ocSchemaOld, ocSession("session_v2", "ses_1", ""), oldSession())
	given := map[string]int{}
	cur := ocAll(t, home, "ses_1", Cursor{}, given) // no message in the new tables yet
	if given["entry opencode:ses_1:prt_1:0"] != 1 {
		t.Fatalf("%v", given)
	}
	// The session moves: what was given is not given again, the open call ends.
	ocRun(t, db, ocUser("msg_1", "ses_1", 1, "please")+
		ocAssistant("msg_2", "ses_1", 2, true, m{"type": "reasoning", "text": "hm"},
			ocTool("c1", "bash", "completed", m{"command": "make"}, said0("built")),
			ocTool("c2", "edit", "completed", m{"filePath": "/tmp/a"}))+
		ocUser("msg_3", "ses_1", 9, "more"))
	b := ocRead(t, home, "ses_1", cur, Everything)
	if len(b.New) != 0 || len(b.Updates) != 1 || b.Updates[0].ID != "opencode:ses_1:c2" {
		t.Fatalf("%+v", b)
	}
	for _, e := range b.Entries {
		if e.Text == "please" {
			t.Errorf("given again: %+v", e)
		}
	}
	found, err := NewOpencode().Discover(context.Background(), home, time.Time{})
	if err != nil || len(found.Files) != 1 {
		t.Errorf("one session in both sets: %v %+v", err, found.Files)
	}
}

func TestOpencodeDiscover(t *testing.T) {
	home, db := ocHome(t, ocSchemaNew, ocSchemaOld, ocSession("session_v2", "ses_a", ""),
		ocSession("session_v2", "ses_b", ""), ocSession("session", "ses_old", ""), ocUser("msg_1", "ses_b", 5000, "x"))
	r := NewOpencode()
	found, err := r.Discover(context.Background(), home, time.UnixMilli(ocT+3000))
	if err != nil || len(found.Files) != 1 || found.Files[0].Path != opencodeDB+"#ses_b" ||
		found.Files[0].ModTime.UnixMilli() != ocT+5000 || found.Files[0].Size != 0 {
		t.Fatalf("%v %+v", err, found)
	}
	if found, _ = r.Discover(context.Background(), home, time.Time{}); len(found.Files) != 3 {
		t.Errorf("%+v", found.Files)
	}
	// A session without a new message is found by the change of its row.
	ocRun(t, db, "UPDATE session_v2 SET time_updated = "+fmt.Sprint(ocT+9000)+" WHERE id = 'ses_a';")
	if found, _ = r.Discover(context.Background(), home, time.UnixMilli(ocT+8000)); len(found.Files) != 1 {
		t.Errorf("%+v", found.Files)
	}
	if found, err := r.Discover(context.Background(), t.TempDir(), time.Time{}); err != nil || len(found.Files) != 0 {
		t.Errorf("nothing installed: %v %+v", err, found)
	}
	for _, p := range []string{opencodeDB, opencodeDB + "#", opencodeDB + "#../x", opencodeDB + "#a/b", opencodeDB + "#a#b",
		"/" + opencodeDB + "#ses_a", "x/../" + opencodeDB + "#ses_a", ".local/share/opencode/other.db#ses_a"} {
		if _, err := r.Read(context.Background(), home, p, Cursor{}, Everything); !errors.Is(err, ErrPath) {
			t.Errorf("%q: %v", p, err)
		}
	}
}

func TestOpencodeLinks(t *testing.T) {
	data := []string{ocSchemaNew, ocSession("session_v2", "ses_1", ""), ocUser("msg_1", "ses_1", 1, "x")}
	for _, link := range []string{".local", ".local/share", ".local/share/opencode", opencodeDB, opencodeDB + "-wal",
		opencodeDB + "-shm"} {
		outside, _ := ocHome(t, data...)
		home, db := ocHome(t, data...)
		if strings.HasSuffix(link, "-wal") || strings.HasSuffix(link, "-shm") {
			target := filepath.Join(outside, "other")
			if err := os.WriteFile(target, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			_ = os.Remove(db + link[len(opencodeDB):])
			if err := os.Symlink(target, filepath.Join(home, link)); err != nil {
				t.Fatal(err)
			}
		} else {
			if err := os.RemoveAll(filepath.Join(home, link)); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(filepath.Join(outside, link), filepath.Join(home, link)); err != nil {
				t.Fatal(err)
			}
		}
		r := NewOpencode()
		found, err := r.Discover(context.Background(), home, time.Time{})
		if err != nil || len(found.Files) != 0 || len(found.Unreadable) != 1 {
			t.Errorf("%s: %v %+v", link, err, found)
		}
		b, err := r.Read(context.Background(), home, opencodeDB+"#ses_1", Cursor{}, Everything)
		if !errors.Is(err, ErrNotPlain) || len(b.New)+len(b.Entries) != 0 {
			t.Errorf("%s: %v %+v", link, err, b)
		}
	}
	home, _ := ocHome(t, data...)
	other := &opencode{files{uid: 1 << 30}}
	if _, err := other.Read(context.Background(), home, opencodeDB+"#ses_1", Cursor{}, Everything); !errors.Is(err, ErrNotPlain) {
		t.Errorf("another owner: %v", err)
	}
}

func TestOpencodeWrongSchema(t *testing.T) {
	for name, schema := range map[string]string{
		"nothing":      "CREATE TABLE other (x);",
		"no column":    strings.Replace(ocSchemaNew, "data text NOT NULL", "body text", 1),
		"no parent":    strings.Replace(ocSchemaNew, "parent_id text, ", "", 1),
		"no table":     "CREATE TABLE session_v2 (id text, parent_id text, directory text, version text, time_updated integer);",
		"old, no part": strings.Split(ocSchemaOld, "CREATE TABLE part")[0],
		"a view":       "CREATE VIEW session_message AS SELECT 1 AS id;",
		"without rowids": strings.Replace(ocSchemaNew, "data text NOT NULL);", "data text NOT NULL) WITHOUT ROWID;", 1) +
			ocSession("session_v2", "ses_1", "") + ocUser("msg_1", "ses_1", 1, "x"),
	} {
		home, _ := ocHome(t, schema)
		b, err := NewOpencode().Read(context.Background(), home, opencodeDB+"#ses_1", Cursor{}, Everything)
		if err == nil || len(b.New)+len(b.Entries) != 0 {
			t.Errorf("%s: %v %+v", name, err, b)
		}
		if name != "without rowids" {
			if _, err := NewOpencode().Discover(context.Background(), home, time.Time{}); !errors.Is(err, ErrSchema) {
				t.Errorf("%s: %v", name, err)
			}
		}
	}
}

func TestOpencodeBrokenData(t *testing.T) {
	home, _ := ocHome(t, ocSchemaNew, ocSession("session_v2", "ses_1", ""),
		ocMsg("msg_1", "ses_1", "user", 1, "{not json"),
		ocMsg("msg_2", "ses_1", "assistant", 2, `{"content":[{"type":"tool",`),
		ocMsg("msg_3", "ses_1", "assistant", 3, strings.Repeat("[", 500)),
		fmt.Sprintf("INSERT INTO session_message VALUES ('msg_4', 'ses_1', 'user', 4, %d, 0, 17);\n", ocT+4),
		ocAssistant("msg_5", "ses_1", 5, true, m{"type": "tool", "id": "a b", "name": "bash", "state": m{"status": "completed", "input": m{}}},
			m{"type": 7}, ocTool("", "bash", "completed", m{})),
		ocUser("msg_6", "ses_1", 6, "still read"))
	b := ocRead(t, home, "ses_1", Cursor{}, Everything)
	if b.Unreadable < 4 || len(b.New) != 1 || len(entriesOf(b.Entries, EntryRequest)) != 1 {
		t.Errorf("%d unreadable %+v %+v", b.Unreadable, b.New, b.Entries)
	}
}

func TestOpencodeBatches(t *testing.T) {
	var sql strings.Builder
	sql.WriteString("BEGIN;\n" + ocSession("session_v2", "ses_1", ""))
	// The first message stays open with nothing after it from the model.
	sql.WriteString(ocAssistant("msg_0000", "ses_1", 1, false, ocTool("c0", "bash", "running", m{"command": "x"})))
	for i := range 1500 {
		// Many of one time, so that a page and a batch end among them.
		sql.WriteString(ocUser(fmt.Sprintf("msg_1%04d", i), "ses_1", 2+int64(i/200), "n"))
	}
	sql.WriteString("COMMIT;\n")
	home, _ := ocHome(t, ocSchemaNew, sql.String())
	given := map[string]int{}
	cur := ocAll(t, home, "ses_1", Cursor{}, given)
	ocAll(t, home, "ses_1", cur, given)
	once(t, given)
	if len(given) != 1501 {
		t.Errorf("%d given", len(given))
	}
}

// The calls of one message are read one by one, so that together they may be
// far longer than one line.
func TestOpencodeManyCallsInOneMessage(t *testing.T) {
	var parts []m
	for i := range 40 {
		parts = append(parts, ocTool(fmt.Sprintf("c%d", i), "bash", "completed", m{"command": "x"}, said0(strings.Repeat("y ", 40_000))))
	}
	home, _ := ocHome(t, ocSchemaNew, ocSession("session_v2", "ses_1", ""), ocAssistant("msg_1", "ses_1", 1, true, parts...))
	if b := ocRead(t, home, "ses_1", Cursor{}, Everything); len(b.New) != 40 || b.Unreadable != 0 {
		t.Errorf("%d actions, %d unreadable", len(b.New), b.Unreadable)
	}
}

func TestOpencodeLargeValue(t *testing.T) {
	big := fmt.Sprintf(`INSERT INTO session_message VALUES ('msg_1', 'ses_1', 'assistant', 1, %d, 0,
'{"time":{"created":1,"completed":2},"content":[{"type":"tool","id":"c1","name":"bash","state":{"status":"completed","input":{"command":"cat big"},"content":[{"type":"text","text":"' || replace(hex(zeroblob(20*1024*1024)),'0','a') || '"}]}}]}');`, ocT+1)
	home, db := ocHome(t, ocSchemaNew, ocSession("session_v2", "ses_1", ""), big)
	if st, err := os.Stat(db + "-wal"); err == nil && st.Size() > 0 {
		t.Log("in the log")
	}
	stop := watchHeap()
	b := ocRead(t, home, "ses_1", Cursor{}, Everything)
	peak := stop()
	t.Logf("40 MB value: peak heap %d MB", peak>>20)
	out := entriesOf(b.Entries, EntryOutput)
	if len(b.New) != 1 || len(out) != 1 || out[0].Length != 40<<20 || !out[0].Cut || len(out[0].Text) > MaxText {
		t.Fatalf("%+v", b.New)
	}
	if peak > 64<<20 {
		t.Errorf("peak heap %d MB", peak>>20)
	}
}

// ocWriter is a sqlite3 program that holds its connection open.
type ocWriter struct {
	t   *testing.T
	in  io.WriteCloser
	out *bufio.Reader
}

func startWriter(t *testing.T, db string) *ocWriter {
	t.Helper()
	cmd := exec.Command("/usr/bin/sqlite3", "-bail", db)
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = cmd.Stdout
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	w := &ocWriter{t, in, bufio.NewReader(out)}
	t.Cleanup(func() { in.Close(); _ = cmd.Wait() })
	return w
}

// do runs statements and waits until they are done.
func (w *ocWriter) do(script string) {
	w.t.Helper()
	if _, err := io.WriteString(w.in, script+"\n.print ok\n"); err != nil {
		w.t.Fatal(err)
	}
	for {
		line, err := w.out.ReadString('\n')
		if err != nil || strings.Contains(strings.ToLower(line), "error") {
			w.t.Fatalf("writer: %q %v", line, err)
		}
		if line == "ok\n" {
			return
		}
	}
}

func TestOpencodeLockedDatabase(t *testing.T) {
	for _, mode := range []string{"PRAGMA locking_mode=EXCLUSIVE;", "PRAGMA journal_mode=DELETE;"} {
		home, db := ocHome(t, ocSchemaNew, ocSession("session_v2", "ses_1", ""), ocUser("msg_1", "ses_1", 1, "x"))
		w := startWriter(t, db)
		w.do(mode)
		w.do("BEGIN EXCLUSIVE; " + ocUser("msg_2", "ses_1", 2, "y"))
		start := time.Now()
		b, err := NewOpencode().Read(context.Background(), home, opencodeDB+"#ses_1", Cursor{}, Everything)
		took := time.Since(start)
		if !errors.Is(err, ErrBusy) || len(b.Entries) != 0 {
			t.Errorf("%s: %v after %v", mode, err, took)
		}
		if took > time.Minute {
			t.Errorf("%s: busy after %v", mode, took)
		}
		if _, err := NewOpencode().Discover(context.Background(), home, time.Time{}); !errors.Is(err, ErrBusy) {
			t.Errorf("%s: discover: %v", mode, err)
		}
		w.do("COMMIT;")
	}
}

func TestOpencodeWriterIsNotHeldUp(t *testing.T) {
	var sql strings.Builder
	sql.WriteString("BEGIN;\n" + ocSession("session_v2", "ses_1", ""))
	for i := range 3000 {
		sql.WriteString(ocUser(fmt.Sprintf("msg_1%05d", i), "ses_1", int64(i), strings.Repeat("w ", 500)))
	}
	sql.WriteString("COMMIT;\n")
	// With the log of opencode no reader holds a writer up, so it needs no
	// patience. Only the first one to open the database makes the log, and
	// whoever comes in that moment waits: so the writer writes once before the
	// reader starts. Without a log it waits, never longer than the busy timeout.
	first := "PRAGMA busy_timeout=60000; " + ocUser("msg_0", "ses_1", 5_000, "first")
	for _, mode := range [][]string{{first, "PRAGMA busy_timeout=0;"}, {"PRAGMA journal_mode=DELETE;", "PRAGMA busy_timeout=60000;"}} {
		writeBeside(t, sql.String(), mode)
	}
}

func writeBeside(t *testing.T, script string, mode []string) {
	t.Helper()
	home, db := ocHome(t, ocSchemaNew, script)
	w := startWriter(t, db)
	for _, p := range mode {
		w.do(p)
	}
	stop, done := make(chan struct{}), make(chan struct{})
	var reads atomic.Int32
	go func() {
		defer close(done)
		cur := Cursor{}
		for {
			select {
			case <-stop:
				return
			default:
			}
			b, err := NewOpencode().Read(context.Background(), home, opencodeDB+"#ses_1", cur, Everything)
			if err != nil && !errors.Is(err, ErrBusy) {
				t.Error(err)
			}
			reads.Add(1)
			if cur = b.Cursor; !b.More {
				cur = Cursor{}
			}
		}
	}()
	i := 0
	for ; i < 200 || reads.Load() < 20 && i < 20_000; i++ {
		// The writer waits for a lock no longer than its own busy timeout (none
		// with the log), so a writer that is held up fails here. No time is
		// taken on the clock: it would time the pipe and the load of the Mac.
		w.do(ocUser(fmt.Sprintf("msg_2%05d", i), "ses_1", 10_000+int64(i), "new"))
	}
	close(stop)
	<-done
	t.Logf("%d reads beside %d writes", reads.Load(), i)
}

func TestOpencodeReadsTheLogAndWritesNothing(t *testing.T) {
	home, db := ocHome(t, ocSchemaNew)
	w := startWriter(t, db)
	w.do("PRAGMA wal_autocheckpoint=0;")
	w.do(ocSession("session_v2", "ses_1", "") + ocUser("msg_1", "ses_1", 1, "only in the log"))
	main, err := os.ReadFile(db)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(main), "only in the log") {
		t.Fatal("the words are in the main file already")
	}
	if b := ocRead(t, home, "ses_1", Cursor{}, Everything); len(b.Entries) != 1 {
		t.Fatalf("the log was not read: %+v", b)
	}
	// A copy with a log and no program that has it open: a reader that could
	// write would put the log into the main file as it closes.
	copied, cdb := ocHome(t)
	for _, tail := range []string{"", "-wal"} {
		data, err := os.ReadFile(db + tail)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(cdb+tail, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	_ = os.Remove(cdb + "-shm")
	logBefore, _ := os.ReadFile(cdb + "-wal")
	if b := ocRead(t, copied, "ses_1", Cursor{}, Everything); len(b.Entries) != 1 {
		t.Fatalf("%+v", b)
	}
	mainAfter, _ := os.ReadFile(cdb)
	logAfter, _ := os.ReadFile(cdb + "-wal")
	if string(mainAfter) != string(main) || string(logAfter) != string(logBefore) {
		t.Error("the database was written")
	}
	// Closed by its program, with no log beside it.
	closed, cl := ocHome(t, ocSchemaNew, ocSession("session_v2", "ses_1", ""), ocUser("msg_1", "ses_1", 1, "x"))
	ocRun(t, cl, "PRAGMA wal_checkpoint(TRUNCATE);")
	_, _ = os.Remove(cl+"-wal"), os.Remove(cl+"-shm")
	_, err = NewOpencode().Read(context.Background(), closed, opencodeDB+"#ses_1", Cursor{}, Everything)
	if !errors.Is(err, ErrBusy) {
		t.Errorf("no log: %v", err)
	}
	if _, err := os.Stat(cl + "-wal"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a log was written: %v", err)
	}
	d, _, err := NewOpencode().(*opencode).database(home)
	if err != nil {
		t.Fatal(err)
	}
	defer d.close()
	if !d.readOnly() {
		t.Error("the database is open for writing")
	}
	source, err := os.ReadFile("sqlite.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"SQLITE_OPEN_READWRITE", "SQLITE_OPEN_CREATE", "immutable", "checkpoint", "sqlite3_exec",
		"sqlite3_blob_write", "mode=rw"} {
		if strings.Contains(string(source), bad) {
			t.Errorf("sqlite.go holds %s", bad)
		}
	}
}

// The only full scans are of the session tables; a part of one that was made
// for the query is one of them.
func TestOpencodeQueryPlans(t *testing.T) {
	home, _ := ocHome(t, ocSchemaNew, ocSchemaOld)
	d, _, err := NewOpencode().(*opencode).database(home)
	if err != nil {
		t.Fatal(err)
	}
	defer d.close()
	allowed := []string{"SCAN session_v2", "SCAN session"}
	for id := stmtChangedNew; id < stmtCount; id++ {
		steps, err := d.plan(id)
		if err != nil || len(steps) == 0 {
			t.Fatalf("%q: %v %v", stmtText[id], err, steps)
		}
		t.Logf("%s\n    %s", stmtText[id], strings.Join(steps, "\n    "))
		for _, s := range steps {
			if strings.HasPrefix(s, "SCAN") && !slices.Contains(allowed, s) || strings.Contains(s, "AUTOMATIC") {
				t.Errorf("%q scans: %s", stmtText[id], s)
			}
		}
	}
}

func TestOpencodeManyMessages(t *testing.T) {
	home, _ := ocHome(t, ocSchemaNew, ocSchemaOld, `
WITH RECURSIVE n(i) AS (SELECT 0 UNION ALL SELECT i+1 FROM n WHERE i < 199)
INSERT INTO session_v2 SELECT 'ses_' || i, NULL, '/Users/x/p', 't', '1', 1, 1000+i FROM n;
WITH RECURSIVE n(i) AS (SELECT 0 UNION ALL SELECT i+1 FROM n WHERE i < 99999)
INSERT INTO session_message SELECT printf('msg_%08d', i), 'ses_' || (i % 200), 'user', i, `+fmt.Sprint(ocT)+` + i, 0,
  '{"time":{"created":1},"text":"hello","files":[],"agents":[]}' FROM n;`)
	start := time.Now()
	found, err := NewOpencode().Discover(context.Background(), home, time.UnixMilli(ocT))
	discover := time.Since(start)
	if err != nil || len(found.Files) != 200 {
		t.Fatalf("%v %d", err, len(found.Files))
	}
	start = time.Now()
	b := ocRead(t, home, "ses_7", Cursor{}, Everything)
	one := time.Since(start)
	t.Logf("Discover %v, one Read %v with %d entries", discover, one, len(b.Entries))
	if len(b.Entries) == 0 {
		t.Error("no entries")
	}
	if speedtest.Over(discover, 5*time.Second) || speedtest.Over(one, 5*time.Second) {
		speedtest.Slow(t, "Discover %v, Read %v", discover, one)
	}
	given := map[string]int{}
	ocAll(t, home, "ses_7", Cursor{}, given)
	once(t, given)
	if len(given) != 500 {
		t.Errorf("%d given", len(given))
	}
}
