package agentlog

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// Every file here is written by the test. None is taken from a real session.

const (
	stamp   = "2026-03-01T10:00:00.000Z"
	later   = "2026-03-01T10:00:05.000Z"
	mainRel = ".claude/projects/-p/s1.jsonl"
)

type m = map[string]any

func js(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(b) + "\n"
}

func use(id, tool string, input m) m {
	return m{"type": "tool_use", "id": id, "name": tool, "input": input}
}

func result(id string, isError bool, content any) m {
	return m{"type": "tool_result", "tool_use_id": id, "is_error": isError, "content": content}
}

func rec(typ, at string, blocks ...m) m {
	return m{"type": typ, "sessionId": "s1", "cwd": "/work/demo", "version": "2.0.0", "timestamp": at,
		"uuid": "u", "message": m{"role": typ, "content": blocks}}
}

func calls(blocks ...m) string   { return js(rec("assistant", stamp, blocks...)) }
func results(blocks ...m) string { return js(rec("user", later, blocks...)) }

func bash(id, command string) string {
	return calls(use(id, "Bash", m{"command": command}))
}

func write(t *testing.T, home, rel, content string) string {
	t.Helper()
	p := filepath.Join(home, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func appendTo(t *testing.T, p, content string) {
	t.Helper()
	f, err := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(content); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, home, rel string, from Cursor) Batch {
	t.Helper()
	b, err := NewClaude().Read(context.Background(), home, rel, from, ActionsOnly)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// one reads a file made of content from the start.
func one(t *testing.T, content string) Batch {
	t.Helper()
	home := t.TempDir()
	write(t, home, mainRel, content)
	return read(t, home, mainRel, Cursor{})
}

func TestEveryTool(t *testing.T) {
	cases := []struct {
		tool           string
		input          m
		kind           Kind
		target, detail string
	}{
		{"Bash", m{"command": "ls -l", "description": "List files"}, KindCommand, "ls -l", "List files"},
		{"Read", m{"file_path": "/work/a.go"}, KindFileRead, "/work/a.go", ""},
		{"Write", m{"file_path": "/work/b.go", "content": "x"}, KindFileChange, "/work/b.go", ""},
		{"Edit", m{"file_path": "/work/c.go"}, KindFileChange, "/work/c.go", ""},
		{"NotebookEdit", m{"notebook_path": "/work/n.ipynb"}, KindFileChange, "/work/n.ipynb", ""},
		{"Grep", m{"pattern": "func", "path": "/work"}, KindFileRead, "func in /work", ""},
		{"Glob", m{"pattern": "**/*.go"}, KindFileRead, "**/*.go", ""},
		{"WebFetch", m{"url": "https://example.com/a", "prompt": "p"}, KindWeb, "https://example.com/a", ""},
		{"WebSearch", m{"query": "go modules"}, KindWeb, "go modules", ""},
		{"Agent", m{"subagent_type": "explore", "description": "Look around", "prompt": "p"}, KindHelperAgent, "explore", "Look around"},
		{"Task", m{"subagent_type": "plan", "description": "Plan it"}, KindHelperAgent, "plan", "Plan it"},
		{"AskUserQuestion", m{"questions": []any{"which?"}}, KindQuestion, "", ""},
		{"Skill", m{"skill": "review"}, KindOther, "review", ""},
		{"mcp__docs__search", m{"q": "x"}, KindToolServer, "docs/search", ""},
		{"TodoWrite", m{"todos": []any{}}, KindOther, "", ""},
	}
	var text string
	for i, c := range cases {
		text += calls(use("c"+strconv.Itoa(i), c.tool, c.input))
	}
	b := one(t, text)
	if len(b.New) != len(cases) || b.Unreadable != 0 {
		t.Fatalf("got %d actions, %d unreadable", len(b.New), b.Unreadable)
	}
	for i, c := range cases {
		a := b.New[i]
		if a.Tool != c.tool || a.Kind != c.kind || a.Target != c.target || a.Detail != c.detail || a.Result != ResultOpen {
			t.Errorf("%s: %+v", c.tool, a)
		}
	}
	a := b.New[0]
	want := Action{ID: "claude-code:s1:c0", Agent: "Claude Code", Version: "2.0.0", Session: "s1", Project: "/work/demo",
		Kind: KindCommand, Tool: "Bash", Target: "ls -l", Detail: "List files", Result: ResultOpen,
		Start: time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)}
	if !reflect.DeepEqual(a, want) {
		t.Errorf("got %+v\nwant %+v", a, want)
	}
}

func TestResults(t *testing.T) {
	const no = "The user doesn't want to proceed with this tool use. The tool use was rejected."
	denied := rec("user", later, result("kind", true, "no"))
	denied["toolDenialKind"] = "user-rejected"
	b := one(t, bash("ok", "a")+bash("bad", "b")+bash("no", "c")+bash("parts", "d")+bash("kind", "e")+
		bash("word", "f")+bash("output", "g")+
		results(result("ok", false, no), result("bad", true, "Exit code 1\n"+no))+
		results(result("no", true, no))+
		results(result("parts", true, []m{{"type": "text", "text": "The user doesn't want to take this action right now. STOP"}}))+
		js(denied)+
		results(result("word", true, "Exit code 1\npermission denied, rejected, refused"))+
		results(result("output", true, "Error: the user doesn't want to proceed")))
	want := []Result{ResultDone, ResultFailed, ResultRefused, ResultRefused, ResultRefused, ResultFailed, ResultFailed}
	if len(b.New) != len(want) || len(b.Updates) != 0 || len(b.Cursor.Open) != 0 {
		t.Fatalf("%+v", b)
	}
	for i, w := range want {
		if b.New[i].Result != w || b.New[i].End.Sub(b.New[i].Start) != 5*time.Second {
			t.Errorf("%s: %s", b.New[i].ID, b.New[i].Result)
		}
	}
}

func TestJoinOverTwoReads(t *testing.T) {
	home := t.TempDir()
	p := write(t, home, mainRel, bash("a", "make"))
	first := read(t, home, mainRel, Cursor{})
	if len(first.New) != 1 || first.New[0].Result != ResultOpen || len(first.Cursor.Open) != 1 {
		t.Fatalf("%+v", first)
	}
	// The cursor survives being stored.
	var cur Cursor
	stored, _ := json.Marshal(first.Cursor)
	if err := json.Unmarshal(stored, &cur); err != nil {
		t.Fatal(err)
	}
	appendTo(t, p, results(result("a", false, "done")))
	second := read(t, home, mainRel, cur)
	if len(second.New) != 0 || len(second.Updates) != 1 || len(second.Cursor.Open) != 0 {
		t.Fatalf("%+v", second)
	}
	u := second.Updates[0]
	if u.ID != first.New[0].ID || u.Result != ResultDone || u.Target != "make" || u.End.IsZero() {
		t.Errorf("%+v", u)
	}
	third := read(t, home, mainRel, second.Cursor)
	if len(third.New)+len(third.Updates) != 0 || third.Cursor.Offset != second.Cursor.Offset {
		t.Errorf("a read with nothing new: %+v", third)
	}
}

func TestDuplicateLines(t *testing.T) {
	home := t.TempDir()
	p := write(t, home, mainRel, bash("a", "x")+bash("a", "x"))
	first := read(t, home, mainRel, Cursor{})
	if len(first.New) != 1 {
		t.Fatalf("open twice: %d", len(first.New))
	}
	appendTo(t, p, bash("a", "x")+results(result("a", false, ""))+results(result("a", false, ""))+bash("a", "x"))
	second := read(t, home, mainRel, first.Cursor)
	if len(second.New) != 0 || len(second.Updates) != 1 {
		t.Fatalf("%+v", second)
	}
	appendTo(t, p, bash("a", "x")+results(result("a", false, "")))
	third := read(t, home, mainRel, second.Cursor)
	if len(third.New)+len(third.Updates) != 0 {
		t.Errorf("an ended call came again: %+v", third)
	}
}

func TestHelperAgent(t *testing.T) {
	home := t.TempDir()
	rel := ".claude/projects/-p/s1/subagents/agent-7.jsonl"
	deep := ".claude/projects/-p/s1/subagents/workflows/w1/agent-8.jsonl"
	write(t, home, rel, bash("h", "ls"))
	line := rec("assistant", stamp, use("i", "Bash", m{"command": "ls"}))
	delete(line, "sessionId")
	write(t, home, deep, js(line))
	write(t, home, mainRel, "")
	found, err := NewClaude().Discover(context.Background(), home, time.Time{})
	if err != nil || len(found.Files) != 3 || len(found.Unreadable) != 0 || found.Cut {
		t.Fatalf("%v %+v", err, found)
	}
	a := read(t, home, rel, Cursor{}).New[0]
	if a.Session != "agent-7" || a.ParentSession != "s1" || a.ID != "claude-code:agent-7:h" {
		t.Errorf("%+v", a)
	}
	if a := read(t, home, deep, Cursor{}).New[0]; a.ParentSession != "s1" || a.Session != "agent-8" {
		t.Errorf("%+v", a)
	}
}

func TestDiscoverSince(t *testing.T) {
	home := t.TempDir()
	old := write(t, home, ".claude/projects/-p/old.jsonl", "")
	write(t, home, mainRel, "")
	write(t, home, ".claude/projects/-p/notes.txt", "")
	then := time.Now().Add(-30 * 24 * time.Hour)
	if err := os.Chtimes(old, then, then); err != nil {
		t.Fatal(err)
	}
	c := NewClaude()
	found, err := c.Discover(context.Background(), home, time.Now().Add(-FirstRead))
	if err != nil || len(found.Files) != 1 || found.Files[0].Path != mainRel {
		t.Fatalf("%v %+v", err, found)
	}
	all, _ := c.Discover(context.Background(), home, time.Time{})
	if len(all.Files) != 2 || all.Files[0].Path != mainRel {
		t.Errorf("newest first: %+v", all.Files)
	}
	if f, err := c.Discover(context.Background(), t.TempDir(), time.Time{}); err != nil || len(f.Files)+len(f.Unreadable) != 0 {
		t.Errorf("a home with no agent: %v %+v", err, f)
	}
}

func TestCutLastLine(t *testing.T) {
	home := t.TempDir()
	whole := bash("b", "second")
	p := write(t, home, mainRel, bash("a", "first")+whole[:len(whole)/2])
	first := read(t, home, mainRel, Cursor{})
	if len(first.New) != 1 || first.Unreadable != 0 {
		t.Fatalf("%+v", first)
	}
	appendTo(t, p, whole[len(whole)/2:])
	second := read(t, home, mainRel, first.Cursor)
	if len(second.New) != 1 || second.New[0].Target != "second" || second.Unreadable != 0 {
		t.Fatalf("%+v", second)
	}
}

func TestReplacedAndShortened(t *testing.T) {
	home := t.TempDir()
	p := write(t, home, mainRel, bash("a", "one")+bash("b", "two"))
	first := read(t, home, mainRel, Cursor{})

	// Replaced: another file under the same name, as long or longer.
	other := p + ".new"
	if err := os.WriteFile(other, []byte(bash("a", "one")+bash("b", "two")+bash("c", "three")), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(other, p); err != nil {
		t.Fatal(err)
	}
	second := read(t, home, mainRel, first.Cursor)
	if len(second.New) != 3 || second.New[0].ID != first.New[0].ID || second.New[1].ID != first.New[1].ID {
		t.Fatalf("replaced: %+v", second.New)
	}

	// Shorter: the same file cut down.
	if err := os.WriteFile(p, []byte(bash("d", "four")), 0o600); err != nil {
		t.Fatal(err)
	}
	third := read(t, home, mainRel, second.Cursor)
	if len(third.New) != 1 || third.New[0].Target != "four" || len(third.Cursor.Open) != 1 {
		t.Fatalf("shorter: %+v", third)
	}

	// Rewritten in place and longer: the line end before the offset is gone.
	if err := os.WriteFile(p, []byte(bash("e", strings.Repeat("y", 500))), 0o600); err != nil {
		t.Fatal(err)
	}
	if fourth := read(t, home, mainRel, third.Cursor); len(fourth.New) != 1 {
		t.Fatalf("rewritten: %+v", fourth)
	}
}

func TestHugeLine(t *testing.T) {
	big := strings.Repeat("out \"\\\n é ", 1<<20)
	b := one(t, bash("a", "cat big")+results(result("a", true, big))+bash("b", "after"))
	if len(b.New) != 2 || b.Unreadable != 0 || b.New[0].Result != ResultFailed || b.New[0].End.IsZero() {
		t.Fatalf("a result of many MB: %d new, %d unreadable", len(b.New), b.Unreadable)
	}
	// A long command is cut and says so.
	long := one(t, bash("a", strings.Repeat("echo é; ", 40_000)))
	if got := long.New[0].Target; len(got) > MaxTarget || !strings.HasSuffix(got, "…") {
		t.Errorf("target of %d bytes", len(got))
	}
	// Too long even after its strings are cut: skipped and counted.
	many := strings.Repeat(`"x",`, MaxLine/3)
	got := one(t, `{"type":"assistant","x":[`+many+`"x"]}`+"\n"+bash("z", "after"))
	if got.Unreadable != 1 || len(got.New) != 1 {
		t.Errorf("%d unreadable, %d new", got.Unreadable, len(got.New))
	}
}

func TestBrokenAndDeep(t *testing.T) {
	deep := `{"type":"assistant","x":` + strings.Repeat("[", MaxDepth) + strings.Repeat("]", MaxDepth) + "}\n"
	var blocks []m
	for i := range MaxBlocks + 5 {
		blocks = append(blocks, use("m"+strconv.Itoa(i), "Read", m{}))
	}
	b := one(t, "not json\n{\"type\":\n\n"+deep+
		js(m{"type": "summary", "summary": "x"})+js(m{"type": "queue-operation", "message": 5})+
		js(m{"type": "user", "message": m{"content": "words of the person"}})+
		bash("bad id/..", "x")+calls(use("", "Bash", nil))+
		bash("ok", "fine"))
	if len(b.New) != 1 || b.Unreadable != 6 {
		t.Fatalf("%d new, %d unreadable", len(b.New), b.Unreadable)
	}
	if c := one(t, calls(blocks...)); len(c.New) != MaxBlocks || c.Unreadable != 1 {
		t.Errorf("blocks: %d new, %d unreadable", len(c.New), c.Unreadable)
	}
}

func TestOpenAndBatchLimits(t *testing.T) {
	var text strings.Builder
	for i := range MaxBatch * 3 {
		text.WriteString(bash("c"+strconv.Itoa(i), "x"))
	}
	home := t.TempDir()
	write(t, home, mainRel, text.String())
	var cur Cursor
	total, reads := 0, 0
	for {
		b := read(t, home, mainRel, cur)
		total, reads, cur = total+len(b.New), reads+1, b.Cursor
		if len(b.New) > MaxBatch || len(b.Cursor.Open) > MaxOpen {
			t.Fatalf("%d new, %d open", len(b.New), len(b.Cursor.Open))
		}
		if !b.More {
			break
		}
	}
	if total != MaxBatch*3 || reads < 3 {
		t.Errorf("%d actions in %d reads", total, reads)
	}
}

func TestTimestampsMissing(t *testing.T) {
	line := rec("assistant", "", use("a", "Bash", m{"command": "x"}))
	res := rec("user", "yesterday", result("a", false, ""))
	delete(line, "timestamp")
	b := one(t, js(line)+js(res))
	if len(b.New) != 1 || !b.New[0].Start.IsZero() || !b.New[0].End.IsZero() || b.New[0].Result != ResultDone {
		t.Fatalf("%+v", b.New)
	}
	out, _ := json.Marshal(b.New[0])
	if strings.Contains(string(out), `"start"`) || strings.Contains(string(out), `"end"`) {
		t.Errorf("%s", out)
	}
}

func TestNothingOfTheContentIsTaken(t *testing.T) {
	const mark = "MARKER"
	user := rec("user", stamp)
	user["message"] = m{"content": mark + " asked"}
	out := rec("user", later, result("e", true, mark+" output"), m{"type": "text", "text": mark + " typed"})
	out["toolUseResult"] = m{"stdout": mark, "stderr": mark, "originalFile": mark, "content": mark}
	said := rec("assistant", stamp, m{"type": "text", "text": mark + " answer"},
		m{"type": "thinking", "thinking": mark, "signature": mark})
	text := js(user) + js(said) +
		calls(use("w", "Write", m{"file_path": "/w/a", "content": mark}),
			use("e", "Edit", m{"file_path": "/w/b", "old_string": mark, "new_string": mark}),
			use("n", "NotebookEdit", m{"notebook_path": "/w/n", "new_source": mark}),
			use("f", "WebFetch", m{"url": "https://example.com", "prompt": mark}),
			use("g", "Agent", m{"description": "d", "subagent_type": "t", "prompt": mark}),
			use("q", "AskUserQuestion", m{"questions": []any{m{"question": mark}}}),
			use("s", "mcp__a__b", m{"body": mark}), use("o", "Other", m{"text": mark})) +
		js(out) + results(result("w", false, []m{{"type": "text", "text": mark}}))
	home := t.TempDir()
	write(t, home, mainRel, text)
	b := read(t, home, mainRel, Cursor{})
	all, err := json.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}
	if len(b.New) != 8 || strings.Contains(string(all), mark) {
		t.Fatalf("%s", all)
	}
}

// Made-up values in the form of secrets. None opens anything.
func TestSecretsAreMasked(t *testing.T) {
	const s = "Zq8vLm2Xt7Rw4Kp9"
	cases := []string{
		"export API_KEY=" + s, "TOKEN='" + s + "' run", `DB_PASSWORD="` + s + `" run`, "SECRET=" + s,
		"git clone https://me:" + s + "@example.com/r.git", "curl https://example.com/?token=" + s,
		`curl -H "Authorization: Bearer ` + s + `" u`, `curl -H "Authorization: token ` + s + `" u`,
		`curl -H 'Authorization: ApiKey ` + s + `' u`, `curl -H "Authorization: ` + s + `" u`,
		`curl -H "Cookie: id=` + s + `" u`, "curl -u me:" + s + " u",
		"mysql -u root -p" + s + " db", "sshpass -p " + s + " ssh host", "7z a -p" + s + " x.7z d",
		"zip -P " + s + " x.zip d", "docker login -u me -p " + s + " reg", "tool --password " + s,
		"tool --password=" + s, "tool --api-key '" + s + "'", "echo ghp_" + s + s,
		"KEY=" + s + "\nls", "DB_PASSWORD=Zq8 run", "tool --password Zq8",
		"echo \u202e" + "sk-" + s[:4] + "\u200b" + s[4:],
	}
	for _, c := range cases {
		b := one(t, calls(use("a", "Bash", m{"command": c, "description": c})))
		a := b.New[0]
		for _, got := range []string{a.Target, a.Detail} {
			if !a.Masked || strings.Contains(got, s[4:12]) || strings.Contains(got, "Zq8 ") || strings.HasSuffix(got, "Zq8") {
				t.Errorf("%q -> %q", c, got)
			}
		}
	}
	// A secret in a path and in the folder of the session.
	line := rec("assistant", stamp, use("a", "Read", m{"file_path": "/w/token=" + s + "/x"}))
	line["cwd"] = "/w/ghp_" + s + s
	a := one(t, js(line)).New[0]
	if !a.Masked || strings.Contains(a.Target+a.Project, s[4:12]) {
		t.Errorf("%+v", a)
	}
	// Plain text stays as it is.
	for _, c := range []string{"mkdir -p build/a && cp -pr x y", "go test ./...", "git log --oneline"} {
		if a := one(t, bash("a", c)).New[0]; a.Masked || a.Target != c {
			t.Errorf("%q -> %q", c, a.Target)
		}
	}
}

func TestControlCharacters(t *testing.T) {
	bad := "a\x1b[31m\x00b\u202ec\u2066d\u200fe\nf\tg\u2028h\x7f\u009b"
	line := rec("assistant", stamp, use("a", "mcp__s\x1b__t\u202e", m{}), use("b", "Bash", m{"command": bad, "description": bad}))
	line["cwd"], line["version"] = bad, bad
	b := one(t, js(line))
	for _, a := range b.New {
		for _, s := range []string{a.Tool, a.Target, a.Detail, a.Project, a.Version} {
			for _, r := range s {
				if r < 0x20 || r >= 0x7f && r <= 0x9f || r >= 0x2028 && r <= 0x202e || r >= 0x2066 && r <= 0x2069 || r == 0x200f {
					t.Errorf("%U in %q", r, s)
				}
			}
		}
	}
	if got := b.New[1].Target; got != "abcde f g h" {
		t.Errorf("%q", got)
	}
}

func TestDetailLimit(t *testing.T) {
	a := one(t, calls(use("a", "Bash", m{"command": "x", "description": strings.Repeat("é ", 600)}))).New[0]
	if len(a.Detail) > MaxDetail || !strings.HasSuffix(a.Detail, "…") || !strings.HasPrefix(a.Detail, "é é") {
		t.Errorf("%d %q", len(a.Detail), a.Detail)
	}
}

func refusedRead(t *testing.T, c Reader, home, rel string) {
	t.Helper()
	b, err := c.Read(context.Background(), home, rel, Cursor{}, Everything)
	if !errors.Is(err, ErrNotPlain) || len(b.New)+len(b.Entries) != 0 {
		t.Errorf("%s: %v, %d actions", rel, err, len(b.New))
	}
}

func TestLinksAndSpecialFiles(t *testing.T) {
	home, outside := t.TempDir(), t.TempDir()
	target := write(t, outside, "x/s1.jsonl", bash("a", "outside"))
	dir := filepath.Join(home, ".claude/projects/-p")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, to := range map[string]string{"link.jsonl": target, "../-linked": filepath.Dir(target)} {
		if err := os.Symlink(to, filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := unix.Mkfifo(filepath.Join(dir, "pipe.jsonl"), 0o600); err != nil {
		t.Fatal(err)
	}
	c := NewClaude()
	found, err := c.Discover(context.Background(), home, time.Time{})
	if err != nil || len(found.Files) != 0 || len(found.Unreadable) != 3 {
		t.Fatalf("%v %+v", err, found)
	}
	refusedRead(t, c, home, ".claude/projects/-p/link.jsonl")
	refusedRead(t, c, home, ".claude/projects/-p/pipe.jsonl")
	refusedRead(t, c, home, ".claude/projects/-linked/s1.jsonl")

	linked := t.TempDir()
	if err := os.Symlink(filepath.Join(home, ".claude"), filepath.Join(linked, ".claude")); err != nil {
		t.Fatal(err)
	}
	if f, _ := c.Discover(context.Background(), linked, time.Time{}); len(f.Unreadable) != 1 || len(f.Files) != 0 {
		t.Errorf("%+v", f)
	}
	refusedRead(t, c, linked, ".claude/projects/-p/link.jsonl")
}

func TestWrongOwner(t *testing.T) {
	home := t.TempDir()
	write(t, home, mainRel, bash("a", "x"))
	other := &claude{uid: uint32(os.Getuid()) + 1}
	found, err := other.Discover(context.Background(), home, time.Time{})
	if err != nil || len(found.Files) != 0 || len(found.Unreadable) != 1 {
		t.Fatalf("%v %+v", err, found)
	}
	refusedRead(t, other, home, mainRel)
}

func TestPathsOutsideAreRefused(t *testing.T) {
	home := t.TempDir()
	write(t, home, "secret.jsonl", bash("a", "x"))
	for _, p := range []string{"secret.jsonl", "/etc/passwd", ".claude/projects/../../secret.jsonl",
		".claude/projects/-p/../x.jsonl", ".claude/projects/-p/x.json", ".claude/projects/-p/s/other/a.jsonl"} {
		if _, err := NewClaude().Read(context.Background(), home, p, Cursor{}, Everything); !errors.Is(err, ErrPath) {
			t.Errorf("%s: %v", p, err)
		}
	}
}

func TestContextEndsTheRead(t *testing.T) {
	home := t.TempDir()
	write(t, home, mainRel, bash("a", "x"))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	c := NewClaude()
	if b, err := c.Read(ctx, home, mainRel, Cursor{}, Everything); !errors.Is(err, context.Canceled) || b.Cursor.Offset != 0 {
		t.Errorf("read: %v %+v", err, b)
	}
	if _, err := c.Discover(ctx, home, time.Time{}); !errors.Is(err, context.Canceled) {
		t.Errorf("discover: %v", err)
	}
}

func TestNamedLimits(t *testing.T) {
	doc, err := os.ReadFile("README.md")
	if err != nil {
		t.Fatal(err)
	}
	days := "the last " + strconv.Itoa(int(FirstRead/(24*time.Hour))) + " days are read"
	if !strings.Contains(string(doc), days) {
		t.Errorf("the README does not say %q", days)
	}
}

func TestALineWithNoEndIsReadOnce(t *testing.T) {
	was := maxUnended
	maxUnended = 1 << 10
	defer func() { maxUnended = was }()
	home := t.TempDir()
	rel := ".claude/projects/-p/s.jsonl"
	p := write(t, home, rel, strings.Repeat("x", 10_000))
	batch := read(t, home, rel, Cursor{})
	total := batch.Unreadable
	for batch.More {
		batch = read(t, home, rel, batch.Cursor)
		total += batch.Unreadable
	}
	if batch.Cursor.Offset != 10_000 || !batch.Cursor.Skipping || total != 1 {
		t.Fatalf("%+v, unreadable %d", batch.Cursor, total)
	}
	// Only the new bytes are read, and the next line after the end is.
	appendTo(t, p, "xxx\n"+calls(use("t1", "Bash", m{"command": "ls"}))+"\n")
	next := read(t, home, rel, batch.Cursor)
	if next.Cursor.Skipping || next.Unreadable != 0 || len(next.New) != 1 {
		t.Fatalf("%+v %+v", next.Cursor, next)
	}
}
