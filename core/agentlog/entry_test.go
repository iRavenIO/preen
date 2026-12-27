package agentlog

import (
	"context"
	"encoding/json"
	"os"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// Every file here is written by the test, and every key is invented. The keys
// are put together from parts, so that no scanner takes them for real ones.

func readAs(t *testing.T, home, rel string, from Cursor, keep Keep) Batch {
	t.Helper()
	b, err := NewClaude().Read(context.Background(), home, rel, from, keep)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// full reads a file made of content from the start, with Everything.
func full(t *testing.T, content string) Batch {
	t.Helper()
	home := t.TempDir()
	write(t, home, mainRel, content)
	return readAs(t, home, mainRel, Cursor{}, Everything)
}

// line is one line with its own uuid and any content.
func msg(typ, uuid string, content any, more ...m) string {
	r := m{"type": typ, "sessionId": "s1", "timestamp": stamp, "uuid": uuid, "message": m{"role": typ, "content": content}}
	for _, x := range more {
		for k, v := range x {
			r[k] = v
		}
	}
	return js(r)
}

func text(s string) m { return m{"type": "text", "text": s} }

func picture(data string) m {
	return m{"type": "image", "source": m{"type": "base64", "media_type": "image/png", "data": data}}
}

const marker = "UElDVFVSRU1BUktFUg"

func everyKind() string {
	return msg("user", "u1", "Please fix it\n\tnow") +
		msg("assistant", "u2", []m{{"type": "thinking", "thinking": "Let me look."}}) +
		msg("assistant", "u3", []m{{"type": "thinking", "thinking": " \n", "signature": "x"}}) +
		msg("assistant", "u4", []m{text("I will look.")}) +
		msg("assistant", "u5", []m{use("c1", "Bash", m{"command": "cat <<EOF > a\nbody line\nEOF"})}) +
		msg("user", "u6", []m{result("c1", false, []m{text("first"), picture(marker + strings.Repeat("A", 16000-len(marker))), {"type": "tool_reference"}})}) +
		msg("assistant", "u7", []m{use("c2", "Write", m{"file_path": "/work/a", "content": "new\n\ttext"})}) +
		msg("assistant", "u8", []m{use("c3", "Edit", m{"file_path": "/work/b", "old_string": "o", "new_string": "n"})}) +
		msg("assistant", "u9", []m{use("c4", "Edit", m{"file_path": "/work/c", "edits": []m{{"old_string": "1", "new_string": "2"}, {"old_string": "3", "new_string": "4"}}})}) +
		msg("assistant", "u10", []m{use("c5", "NotebookEdit", m{"notebook_path": "/work/n", "new_source": "cell"})}) +
		msg("assistant", "u11", []m{use("c6", "Bash", m{"command": "ls"})}) +
		msg("user", "u12", []m{result("c6", false, "a\r\nb"), text("And this"), picture("AAAA")})
}

func TestEveryKindOfEntry(t *testing.T) {
	b := full(t, everyKind())
	id := func(c string) string { return "claude-code:s1:" + c }
	type e struct {
		kind                       EntryKind
		id, action                 string
		by                         Asker
		text, path, removed, added string
	}
	want := []e{
		{EntryRequest, id("u1:0"), "", ByPerson, "Please fix it\n\tnow", "", "", ""},
		{EntryThought, id("u2:0"), "", "", "Let me look.", "", "", ""},
		{EntryAnswer, id("u4:0"), "", "", "I will look.", "", "", ""},
		{EntryCommand, id("c1:command"), id("c1"), "", "cat <<EOF > a\nbody line\nEOF", "", "", ""},
		{EntryOutput, id("c1:output"), id("c1"), "", "first\nPicture, 12 KB\nOther part", "", "", ""},
		{EntryChange, id("c2:change"), id("c2"), "", "", "/work/a", "", "new\n\ttext"},
		{EntryChange, id("c3:change"), id("c3"), "", "", "/work/b", "o", "n"},
		{EntryChange, id("c4:change:0"), id("c4"), "", "", "/work/c", "1", "2"},
		{EntryChange, id("c4:change:1"), id("c4"), "", "", "/work/c", "3", "4"},
		{EntryChange, id("c5:change"), id("c5"), "", "", "/work/n", "", "cell"},
		{EntryOutput, id("c6:output"), id("c6"), "", "a\nb", "", "", ""},
		{EntryRequest, id("u12:1"), "", ByPerson, "And this", "", "", ""},
		{EntryRequest, id("u12:2"), "", ByPerson, "Picture, 1 KB", "", "", ""},
	}
	var got []e
	for _, n := range b.Entries {
		got = append(got, e{n.Kind, n.ID, n.Action, n.By, n.Text, n.Path, n.Removed, n.Added})
		if n.Agent != "Claude Code" || n.Session != "s1" || n.Time.IsZero() || n.Cut || n.Masked || n.Length == 0 {
			t.Errorf("%+v", n)
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %q\nwant %q", got, want)
	}
	all, err := json.Marshal(b)
	if err != nil || strings.Contains(string(all), marker) {
		t.Errorf("the data of a picture is kept: %v", err)
	}
	if b.Unreadable != 0 {
		t.Errorf("%d unreadable", b.Unreadable)
	}
}

func TestActionsOnlyGivesNoEntry(t *testing.T) {
	long := strings.Repeat("é\n", 60_000)
	content := everyKind() +
		msg("assistant", "l1", []m{use("l1", "Bash", m{"command": long, "description": long})}) +
		msg("assistant", "l2", []m{use("l2", "Write", m{"file_path": long, "content": long})}) +
		msg("user", "l3", []m{result("l1", true, long)})
	home := t.TempDir()
	write(t, home, mainRel, content)
	less, all := readAs(t, home, mainRel, Cursor{}, ActionsOnly), readAs(t, home, mainRel, Cursor{}, Everything)
	if len(less.Entries) != 0 || len(all.Entries) == 0 {
		t.Fatalf("%d and %d entries", len(less.Entries), len(all.Entries))
	}
	all.Entries = nil
	if !reflect.DeepEqual(less, all) {
		t.Errorf("the choice changes more than the entries:\n%+v\n%+v", less, all)
	}
}

func TestEntriesOfAHelper(t *testing.T) {
	home := t.TempDir()
	rel := ".claude/projects/-p/s1/subagents/agent-x.jsonl"
	write(t, home, rel, msg("user", "h1", "Look around")+msg("assistant", "h2", []m{text("Done.")}))
	b := readAs(t, home, rel, Cursor{}, Everything)
	if len(b.Entries) != 2 || b.Entries[0].By != ByAgent || b.Entries[1].By != "" {
		t.Fatalf("%+v", b.Entries)
	}
	for _, e := range b.Entries {
		if e.Session != "agent-x" || e.ParentSession != "s1" {
			t.Errorf("%+v", e)
		}
	}
}

func TestWordsOfTheProgram(t *testing.T) {
	b := full(t, msg("user", "a", "note", m{"isMeta": true})+
		msg("user", "b", "summary", m{"isCompactSummary": true})+
		msg("user", "c", "<command-name>/clear</command-name>")+
		msg("user", "d", []m{text("[Request interrupted by user]")})+
		msg("user", "e", []m{text("skill text")}, m{"sourceToolUseID": "t1"})+
		msg("user", "f", "a helper in the same file", m{"isSidechain": true})+
		msg("user", "g", "mine"))
	want := []Asker{ByProgram, ByProgram, ByProgram, ByProgram, ByProgram, ByAgent, ByPerson}
	var got []Asker
	for _, e := range b.Entries {
		got = append(got, e.By)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%q", got)
	}
}

func TestEntryIDsStay(t *testing.T) {
	home := t.TempDir()
	content := everyKind() + js(m{"type": "user", "timestamp": stamp, "message": m{"content": "no uuid"}})
	p := write(t, home, mainRel, content)
	ids := func(b Batch) (out []string) {
		for _, e := range b.Entries {
			out = append(out, e.ID)
		}
		return out
	}
	first := readAs(t, home, mainRel, Cursor{}, Everything)
	if again := readAs(t, home, mainRel, Cursor{}, Everything); !reflect.DeepEqual(first.Entries, again.Entries) {
		t.Error("two reads differ")
	}
	// In two parts, with a call in the first and its result in the second.
	cut := strings.Index(content, `"uuid":"u6"`)
	cut = strings.LastIndex(content[:cut], "\n") + 1
	if err := os.WriteFile(p, []byte(content[:cut]), 0o600); err != nil {
		t.Fatal(err)
	}
	one := readAs(t, home, mainRel, Cursor{}, Everything)
	appendTo(t, p, content[cut:])
	two := readAs(t, home, mainRel, one.Cursor, Everything)
	if got := append(ids(one), ids(two)...); !reflect.DeepEqual(got, ids(first)) {
		t.Errorf("in two parts: %q", got)
	}
	// A new file in its place, with one more line at its start.
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	write(t, home, mainRel, msg("user", "z", "first")+content+content)
	after := readAs(t, home, mainRel, two.Cursor, Everything)
	if got := ids(after); !reflect.DeepEqual(got[1:], ids(first)) {
		t.Errorf("after a replaced file: %q", got)
	}
}

func TestLongTextsKeepTheirTrueLength(t *testing.T) {
	// Escapes of every width, so that the bytes of the file are not the bytes
	// of the text.
	unit := "plain é € 😀 \"q\" \\ \n\t<&>"
	long := strings.Repeat(unit, 200_000/len(unit)+1)
	n := int64(len(long))
	// JSON written by hand has every rune as a \u escape.
	escapedLine := `{"type":"user","uuid":"x","message":{"content":"` + strings.Repeat(`\u00e9\u20ac\ud83d\ude00\n`, 20_000) + `"}}` + "\n"
	b := full(t, msg("user", "a", long)+
		msg("assistant", "b", []m{text(long)})+
		msg("assistant", "c", []m{use("c1", "Bash", m{"command": long})})+
		msg("assistant", "d", []m{use("c2", "Edit", m{"file_path": "/a", "old_string": long, "new_string": "n"})})+
		msg("user", "e", []m{result("c1", false, []m{text(long), text("after")})})+
		escapedLine)
	want := []int64{n, n, n, n + 1, n + 1 + 5, 20_000 * (2 + 3 + 4 + 1)}
	if len(b.Entries) != len(want) {
		t.Fatalf("%d entries", len(b.Entries))
	}
	for i, e := range b.Entries {
		s := e.Text
		if e.Kind == EntryChange {
			s = e.Removed
		}
		if e.Length != want[i] || !e.Cut || len(s) > MaxText || len(s) < MaxText-8 || !utf8.ValidString(s) ||
			!strings.HasSuffix(s, "…") || strings.Contains(s, "after") || strings.ContainsRune(s, 0) {
			t.Errorf("%d %s: length %d want %d, %d bytes kept, cut %v", i, e.Kind, e.Length, want[i], len(s), e.Cut)
		}
	}
	// Cut here, not by the line reader.
	mid := full(t, msg("user", "a", strings.Repeat("y ", 10_000))).Entries[0]
	if mid.Length != 20_000 || !mid.Cut {
		t.Errorf("%d %v", mid.Length, mid.Cut)
	}
}

func TestLongPictureNamesItsSize(t *testing.T) {
	b := full(t, msg("user", "a", []m{result("c", false, []m{picture(strings.Repeat("A", 400_000))})}))
	if len(b.Entries) != 1 || b.Entries[0].Text != "Picture, 300 KB" || b.Entries[0].Cut {
		t.Errorf("%+v", b.Entries)
	}
}

// secrets are invented values of every form, with what must not be seen.
func secrets() (out []struct{ text, secret string }) {
	a := strings.Repeat("aB3dE5fG7h", 5)
	add := func(before, secret, after string) {
		out = append(out, struct{ text, secret string }{before + secret + after, secret})
	}
	j := func(p ...string) string { return strings.Join(p, "") }
	for _, s := range []string{
		j("AK", "IA", "QWERTYUIOPASDFGH"), j("gh", "p_", a[:36]), j("github", "_pat_", a[:40]), j("gl", "pat-", a[:20]),
		j("gl", "rt-", a[:20]), j("gl", "dt-", a[:20]), j("GR13", "48941", a[:20]), j("xo", "xb-123456789012-", a[:24]),
		j("AI", "za", a[:35]), j("ya", "29.", a[:40]), j("1/", "/0", a[:40]), j("sk_", "live_", a[:24]), j("np", "m_", a[:36]),
		j("sk-", "ant-api03-", a[:40]), j("sk-", "proj-", a[:40]), j("ey", "JhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxIn0.", a[:32]),
	} {
		add("seen ", s, " here")
	}
	add("aws_secret_access_key = ", a[:40], "")
	add("password: ", "hunter2x", "")
	add(`{"password": "`, "hunter2x", `"}`)
	add("DB_PASSWORD=", "hunter2x", "")
	add("postgres://u:", "hunter2x", "@db:5432/x")
	add("password\x1b[0m: \x1b[31m", "hunter2x", "\x1b[0m")
	add("     1\t-----BEGIN "+"PRIVATE KEY-----\n     2\t", a[:48], "\n     3\t-----END PRIVATE KEY-----")
	add("-----BEGIN RSA "+"PRIVATE KEY-----\n", a[:48], "\n") // no end
	return out
}

func TestEveryKindOfEntryIsMasked(t *testing.T) {
	for _, c := range secrets() {
		s := c.text
		b := full(t, msg("user", "a", s)+
			msg("assistant", "b", []m{text(s)})+
			msg("assistant", "c", []m{{"type": "thinking", "thinking": s}})+
			msg("assistant", "d", []m{use("c1", "Bash", m{"command": "cat <<E\n" + s + "\nE"})})+
			msg("assistant", "e", []m{use("c2", "Edit", m{"file_path": "/a", "old_string": s, "new_string": s})})+
			msg("user", "f", []m{result("c1", false, s)})+
			msg("user", "g", []m{result("c3", true, []m{text(s)})}))
		if len(b.Entries) != 7 {
			t.Fatalf("%d entries for %q", len(b.Entries), s)
		}
		for _, e := range b.Entries {
			if all := e.Text + e.Removed + e.Added; strings.Contains(all, c.secret) || !e.Masked {
				t.Errorf("%s: %q", e.Kind, all)
			}
		}
	}
}

func TestPrivateKeyWithoutItsEnd(t *testing.T) {
	body := strings.Repeat(strings.Repeat("aB3dE5fG7h", 6)+"\n", 3000) // past the cut of the reader
	b := full(t, msg("user", "a", []m{result("c", false, "key:\n-----BEGIN "+"OPENSSH PRIVATE KEY-----\n"+body)}))
	if e := b.Entries[0]; strings.Contains(e.Text, "aB3dE5fG7h") || !e.Masked || !e.Cut {
		t.Errorf("%+v", e)
	}
}

// A secret cut in two by the line reader no longer looks like one, and a masked
// key before it brings the end of the text into what is shown.
func TestEndOfACutStringIsDropped(t *testing.T) {
	head := "-----BEGIN " + "PRIVATE KEY-----\n" + strings.Repeat("abcd\n", 10) + "-----END PRIVATE KEY-----\n"
	half := "postgres://u:" + "hunter2x"
	s := head + strings.Repeat(" ", MaxString-200-len(head)-len(half)) + half + "@db/x" + strings.Repeat("z", 1000)
	// The reader counts the bytes in the file, where a line end takes two.
	s = head + strings.Repeat(" ", MaxString-len(half)-len(head)-strings.Count(head, "\n")) + half + "@db/x" + strings.Repeat("z", len(s))
	b := full(t, msg("user", "a", s))
	if e := b.Entries[0]; strings.Contains(e.Text, "hunter2x") || !e.Cut || e.Length != int64(len(s)) {
		t.Errorf("%q %d", e.Text[max(len(e.Text)-60, 0):], e.Length)
	}
}

func TestEntriesHaveNoControlCharacters(t *testing.T) {
	const bad = "a\x00\x07\x1b]0;t\u202eb\u2066c\r\nd\re\tf"
	b := full(t, msg("user", "a", bad)+msg("assistant", "b", []m{use("c", "Write", m{"file_path": "/x\ny\u202e", "content": bad})}))
	if got := b.Entries[0].Text; got != "a]0;tbc\nd\ne\tf" {
		t.Errorf("%q", got)
	}
	if e := b.Entries[1]; e.Added != "a]0;tbc\nd\ne\tf" || e.Path != "/x y" {
		t.Errorf("%q %q", e.Added, e.Path)
	}
}

func TestWhichCommandsGetAnEntry(t *testing.T) {
	b := full(t, bash("a", "ls -l\necho two")+bash("b", "cat <<E\nx\nE")+bash("c", strings.Repeat("echo ", 2000)))
	if len(b.Entries) != 2 || b.Entries[0].Action != "claude-code:s1:b" || b.Entries[1].Action != "claude-code:s1:c" || b.Entries[1].Cut {
		t.Errorf("%+v", b.Entries)
	}
}

func TestWhoRefused(t *testing.T) {
	const no = "The user doesn't want to proceed with this tool use."
	var content string
	kinds := []string{"user-rejected", "permission-rule", "automode-blocked", "something-new", "", ""}
	for i := range kinds {
		content += bash("c"+strconv.Itoa(i), "x")
	}
	for i, k := range kinds {
		r := rec("user", later, result("c"+strconv.Itoa(i), true, no))
		if i == 5 {
			r = rec("user", later, result("c5", true, "Exit code 1"))
		}
		if k != "" {
			r["toolDenialKind"] = k
		}
		content += js(r)
	}
	b := one(t, content)
	want := []Refuser{RefusedByPerson, RefusedByRule, RefusedByRule, "", RefusedByPerson, ""}
	for i, a := range b.New {
		if a.RefusedBy != want[i] || (i < 5) != (a.Result == ResultRefused) {
			t.Errorf("%d: %s by %q", i, a.Result, a.RefusedBy)
		}
	}
}

func TestEntryLimitsOfABatch(t *testing.T) {
	for name, c := range map[string]struct {
		text  string
		lines int
	}{"bytes": {strings.Repeat("y ", 8000), 600}, "count": {"short", 1200}} {
		var content strings.Builder
		for i := range c.lines {
			content.WriteString(msg("user", "u"+strconv.Itoa(i), c.text))
		}
		home := t.TempDir()
		write(t, home, mainRel, content.String())
		var cur Cursor
		total, batches := 0, 0
		for start := time.Now(); time.Since(start) < time.Minute; {
			b := readAs(t, home, mainRel, cur, Everything)
			size := 0
			for _, e := range b.Entries {
				size += e.size()
			}
			if len(b.Entries) > MaxBatch || size > MaxEntryBytes+MaxLine {
				t.Errorf("%s: %d entries, %d bytes", name, len(b.Entries), size)
			}
			total, batches, cur = total+len(b.Entries), batches+1, b.Cursor
			if !b.More {
				break
			}
		}
		if total != c.lines || batches < 2 {
			t.Errorf("%s: %d entries in %d batches", name, total, batches)
		}
	}
}
