package agentlog

import (
	"bufio"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/speedtest"
)

func itoa(i int) string { return strconv.Itoa(i) }

const (
	geminiRel      = ".gemini/tmp/proj/chats/session-1.json"
	geminiLinesRel = ".gemini/tmp/proj/chats/session-2.jsonl"
)

func gmsg(id, typ string, content any, more m) m {
	out := m{"id": id, "timestamp": stamp, "type": typ, "content": content}
	for k, v := range more {
		out[k] = v
	}
	return out
}

func gcall(id, tool, status string, args m, output string) m {
	out := m{"id": id, "name": tool, "args": args, "status": status, "timestamp": later, "resultDisplay": m{"fileDiff": "DIFF"}}
	if output != "" {
		out["result"] = []m{{"functionResponse": m{"id": id, "name": tool, "response": m{"output": output}}}}
	}
	return out
}

// whole is a session file that is one value.
func wholeFile(messages ...m) string {
	// The agent writes the list last.
	list := strings.TrimSuffix(js(append([]m{}, messages...)), "\n")
	return `{"sessionId":"g1","projectHash":"h","startTime":"` + stamp + `","lastUpdated":"` + stamp + `","messages":` + list + "}\n"
}

var geminiHead = js(m{"sessionId": "g1", "projectHash": "h", "startTime": stamp, "lastUpdated": stamp, "kind": "main"})

func set(messages ...m) string {
	return js(m{"$set": m{"messages": messages, "lastUpdated": later}})
}

func geminiMessages(status string) []m {
	output := ""
	if status != "executing" {
		output = "out " + secretWords
	}
	return []m{
		gmsg("u1", "user", []m{{"text": "please " + secretWords}}, nil),
		gmsg("u2", "user", "<session_context> "+secretWords, nil),
		gmsg("i", "info", "info", nil),
		gmsg("e", "error", "error", nil),
		gmsg("g1m", "gemini", "sure "+secretWords, m{
			"thoughts": []m{{"subject": "Plan", "description": "think", "timestamp": stamp}},
			"toolCalls": []m{
				gcall("run", "run_shell_command", "success", m{"command": "make", "description": "Build"}, "built"),
				gcall("slow", "run_shell_command", status, m{"command": "sleep 9"}, output),
				gcall("read", "read_file", "error", m{"absolute_path": "/work/a"}, "gone"),
				gcall("many", "read_many_files", "success", m{"paths": []string{"a", "b"}}, ""),
				gcall("ls", "list_directory", "success", m{"path": "/work"}, ""),
				gcall("grep", "search_file_content", "success", m{"pattern": "func", "path": "/work"}, ""),
				gcall("glob", "glob", "success", m{"pattern": "*.go"}, ""),
				gcall("write", "write_file", "cancelled", m{"file_path": "/work/b", "content": secretWords}, ""),
				gcall("replace", "replace", "success", m{"file_path": "/work/c", "old_string": "1" + secretWords, "new_string": "2"}, ""),
				gcall("search", "google_web_search", "success", m{"query": "go"}, ""),
				gcall("fetch", "web_fetch", "success", m{"prompt": "read https://example.com/x " + secretWords}, ""),
				gcall("mcp1", "docs__find", "success", m{"q": secretWords}, ""),
				gcall("mcp2", "mcp_wiki_get_page", "success", m{}, ""),
				gcall("memo", "save_memory", "success", m{"fact": secretWords}, ""),
			}}),
	}
}

func checkGemini(t *testing.T, b Batch) {
	t.Helper()
	got := byID(b.New)
	for call, w := range map[string][3]string{
		"run": {"command", "make", "done"}, "slow": {"command", "sleep 9", "open"},
		"read": {"file_read", "/work/a", "failed"}, "many": {"file_read", "a, b", "done"},
		"ls": {"file_read", "/work", "done"}, "grep": {"file_read", "func in /work", "done"},
		"glob": {"file_read", "*.go", "done"}, "write": {"file_change", "/work/b", "refused"},
		"replace": {"file_change", "/work/c", "done"}, "search": {"web", "go", "done"},
		"fetch": {"web", "https://example.com/x", "done"}, "mcp1": {"tool_server", "docs/find", "done"},
		"mcp2": {"tool_server", "wiki/get_page", "done"}, "memo": {"other", "", "done"},
	} {
		a := got["gemini-cli:g1:"+call]
		if string(a.Kind) != w[0] || a.Target != w[1] || string(a.Result) != w[2] || a.Project != "/work/demo" || a.Agent != "Gemini CLI" {
			t.Errorf("%s: %+v", call, a)
		}
	}
	if a := got["gemini-cli:g1:write"]; a.RefusedBy != RefusedByPerson {
		t.Errorf("%+v", a)
	}
	if r := entriesOf(b.Entries, EntryRequest); len(r) != 2 || r[0].By != ByPerson || r[1].By != ByProgram {
		t.Errorf("%+v", r)
	}
	th, an, ch, out := entriesOf(b.Entries, EntryThought), entriesOf(b.Entries, EntryAnswer), entriesOf(b.Entries, EntryChange), entriesOf(b.Entries, EntryOutput)
	if len(th) != 1 || th[0].Text != "Plan\nthink" || len(an) != 1 || len(ch) != 2 || ch[0].Added != secretWords ||
		ch[1].Removed != "1"+secretWords || len(out) != 2 || out[0].Text != "built" {
		t.Errorf("%+v %+v %+v %+v", th, an, ch, out)
	}
}

func geminiHome(t *testing.T, rel, content string) (home, path string) {
	t.Helper()
	home = t.TempDir()
	write(t, home, ".gemini/tmp/proj/.project_root", "/work/demo\nmore")
	return home, write(t, home, rel, content)
}

// replace writes a new file in the place of an old one, as the agent does.
func replace(t *testing.T, p, content string) {
	t.Helper()
	if err := os.WriteFile(p+".tmp", []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(p+".tmp", p); err != nil {
		t.Fatal(err)
	}
}

func TestGeminiWholeFile(t *testing.T) {
	messages := geminiMessages("executing")
	home, p := geminiHome(t, geminiRel, wholeFile(messages...))
	one := readWith(t, NewGemini(), home, geminiRel, Cursor{}, Everything)
	if one.Unreadable != 0 || len(one.New) != 14 || one.More {
		t.Fatalf("%d unreadable, %d actions", one.Unreadable, len(one.New))
	}
	checkGemini(t, one)
	leaves(t, NewGemini(), home, geminiRel)

	// Nothing changed: nothing is given.
	same := readWith(t, NewGemini(), home, geminiRel, one.Cursor, Everything)
	if len(same.New)+len(same.Updates)+len(same.Entries) != 0 {
		t.Errorf("%+v", same)
	}
	// Written again with the call ended and one more message.
	messages = append(geminiMessages("success"), gmsg("u3", "user", "thanks", nil))
	replace(t, p, wholeFile(messages...))
	two := readWith(t, NewGemini(), home, geminiRel, one.Cursor, Everything)
	if len(two.New) != 0 || len(two.Updates) != 1 || two.Updates[0].ID != "gemini-cli:g1:slow" ||
		two.Updates[0].Result != ResultDone || len(two.Entries) != 2 || two.Entries[0].Kind != EntryOutput ||
		two.Entries[1].Text != "thanks" {
		t.Fatalf("%+v", two)
	}
	replace(t, p, wholeFile(messages...)+"\n")
	three := readWith(t, NewGemini(), home, geminiRel, two.Cursor, Everything)
	if len(three.New)+len(three.Updates)+len(three.Entries) != 0 {
		t.Errorf("given twice: %+v", three)
	}
	found, err := NewGemini().Discover(context.Background(), home, time.Time{})
	if err != nil || len(found.Files) != 1 || found.Files[0].Path != geminiRel || len(found.Unreadable) != 0 {
		t.Errorf("%v %+v", err, found)
	}
	// From the start the replaced file has the same IDs.
	all := readWith(t, NewGemini(), home, geminiRel, Cursor{}, Everything)
	for i := range one.New {
		if all.New[i].ID != one.New[i].ID {
			t.Errorf("%s became %s", one.New[i].ID, all.New[i].ID)
		}
	}
}

func TestGeminiLines(t *testing.T) {
	messages := geminiMessages("executing")
	content := geminiHead
	for _, x := range messages {
		content += js(x)
	}
	home, p := geminiHome(t, geminiLinesRel, content+`{"id":"half`)
	one := readWith(t, NewGemini(), home, geminiLinesRel, Cursor{}, Everything)
	if one.Unreadable != 0 || len(one.New) != 14 {
		t.Fatalf("%d unreadable, %d actions", one.Unreadable, len(one.New))
	}
	checkGemini(t, one)
	replace(t, p, content)
	// $set repeats all messages: only what ended is new.
	appendTo(t, p, set(geminiMessages("success")...)+js(m{"$set": m{"lastUpdated": later}})+
		"broken\n"+`{"$set":{"messages":[{`+"\n"+js(gmsg("u3", "user", "thanks", nil)))
	two := readWith(t, NewGemini(), home, geminiLinesRel, one.Cursor, Everything)
	if len(two.New) != 0 || len(two.Updates) != 1 || two.Updates[0].Result != ResultDone || len(two.Entries) != 2 ||
		two.Unreadable != 2 {
		t.Fatalf("%d %+v %+v %+v", two.Unreadable, two.New, two.Updates, two.Entries)
	}
	appendTo(t, p, set(geminiMessages("success")...))
	three := readWith(t, NewGemini(), home, geminiLinesRel, two.Cursor, Everything)
	if len(three.New)+len(three.Updates)+len(three.Entries) != 0 {
		t.Errorf("given twice: %+v", three)
	}
}

func TestGeminiHalfWritten(t *testing.T) {
	full := wholeFile(geminiMessages("success")...)
	home, p := geminiHome(t, geminiRel, "")
	for _, cut := range []int{0, 1, 40, len(full) / 2, len(full) - 3} {
		replace(t, p, full[:cut])
		b, err := NewGemini().Read(context.Background(), home, geminiRel, Cursor{}, Everything)
		if !errors.Is(err, ErrHalfWritten) || len(b.New)+len(b.Updates)+len(b.Entries) != 0 || len(b.Cursor.Seen) != 0 {
			t.Errorf("cut at %d: %v %d", cut, err, len(b.New))
		}
	}
	replace(t, p, full)
	if b := readWith(t, NewGemini(), home, geminiRel, Cursor{}, Everything); len(b.New) != 14 {
		t.Errorf("%d", len(b.New))
	}
	// A full batch does not hide that the end is missing.
	var many []m
	for i := range MaxBatch + 10 {
		many = append(many, gmsg("m"+itoa(i), "gemini", "", m{"toolCalls": []m{gcall("c"+itoa(i), "glob", "success", m{}, "")}}))
	}
	content := wholeFile(many...)
	replace(t, p, content[:len(content)-4])
	if _, err := NewGemini().Read(context.Background(), home, geminiRel, Cursor{}, Everything); !errors.Is(err, ErrHalfWritten) {
		t.Errorf("%v", err)
	}
}

// manyCalls is n messages with one ended call each.
func manyCalls(n int) []m {
	var many []m
	for i := range n {
		many = append(many, gmsg("m"+itoa(i), "gemini", "", m{"timestamp": time.Unix(int64(1e9+i), 0).UTC().Format(time.RFC3339),
			"toolCalls": []m{gcall("c"+itoa(i), "glob", "success", m{}, "")}}))
	}
	return many
}

// all reads until no more, and counts how often each call was given.
func allOf(t *testing.T, home, rel string, cur Cursor) (map[string]int, Cursor) {
	t.Helper()
	got := map[string]int{}
	for range 1000 {
		b := readWith(t, NewGemini(), home, rel, cur, ActionsOnly)
		for _, a := range b.New {
			got[a.ID]++
		}
		if cur = b.Cursor; !b.More {
			return got, cur
		}
	}
	t.Fatal("no end")
	return nil, cur
}

func TestGeminiBatchesAndTheBoundOfSeen(t *testing.T) {
	for _, n := range []int{MaxBatch*2 + 7, MaxSeen + 700} {
		for rel, content := range map[string]func([]m) string{
			geminiRel:      func(x []m) string { return wholeFile(x...) },
			geminiLinesRel: func(x []m) string { return geminiHead + set(x[:n/2]...) + set(x...) },
		} {
			home, p := geminiHome(t, rel, content(manyCalls(n)))
			got, cur := allOf(t, home, rel, Cursor{})
			if len(got) != n || len(cur.Seen) > MaxSeen {
				t.Errorf("%s %d: %d calls, %d seen", rel, n, len(got), len(cur.Seen))
			}
			for id, times := range got {
				if times != 1 {
					t.Fatalf("%s given %d times", id, times)
				}
			}
			replace(t, p, content(manyCalls(n+3)))
			if got, _ := allOf(t, home, rel, cur); len(got) != 3 {
				t.Errorf("%s %d: %d after it was written again", rel, n, len(got))
			}
		}
	}
}

func TestGeminiSessionNamedAfterTheList(t *testing.T) {
	home, _ := geminiHome(t, geminiRel, `{"messages":[{"id":"m","type":"gemini","toolCalls":[{"id":"c","name":"glob"}]}],"sessionId":"late"}`)
	one := readWith(t, NewGemini(), home, geminiRel, Cursor{}, ActionsOnly)
	if len(one.New) != 1 || one.New[0].Session != "session-1" || one.Cursor.Session != "session-1" {
		t.Errorf("%+v", one)
	}
}

// A list opened again and again is read in a time that grows with the file.
func TestGeminiManyListsAreQuick(t *testing.T) {
	home, _ := geminiHome(t, geminiRel, `{"x":"`+strings.Repeat("y", MaxString)+`",`+
		strings.Repeat(`"messages":[],`, 40_000)+`"z":1}`)
	began := time.Now()
	readWith(t, NewGemini(), home, geminiRel, Cursor{}, Everything)
	if took := time.Since(began); speedtest.Over(took, 3*time.Second) {
		speedtest.Slow(t, "took %v", took)
	}
}

func TestGeminiSecretsLinksAndBroken(t *testing.T) {
	noSecret(t, NewGemini(), geminiRel, func(s string) string {
		return wholeFile(gmsg("u", "user", s, nil), gmsg("g", "gemini", s, m{"toolCalls": []m{
			gcall("a", "run_shell_command", "success", m{"command": s}, s),
			gcall("b", "write_file", "success", m{"file_path": "/f", "content": s}, "")}}))
	})
	linked(t, NewGemini(), geminiRel, wholeFile())
	linked(t, NewGemini(), geminiLinesRel, geminiHead)

	// A linked .project_root is not followed.
	home, _ := geminiHome(t, geminiRel, wholeFile(manyCalls(1)...))
	root := filepath.Join(home, ".gemini/tmp/proj/.project_root")
	outside := write(t, t.TempDir(), "secret", "/elsewhere\n")
	if err := os.Remove(root); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, root); err != nil {
		t.Fatal(err)
	}
	if b := readWith(t, NewGemini(), home, geminiRel, Cursor{}, ActionsOnly); b.New[0].Project != "" {
		t.Errorf("%+v", b.New[0])
	}

	home, _ = geminiHome(t, geminiRel, wholeFile(
		gmsg("a", "new kind", "x", nil),
		m{"id": "b", "type": 5},
		gmsg("c", "gemini", "", m{"toolCalls": []m{{"id": "a b", "name": "x"}, {"id": "d"}}}),
		gmsg("e", "gemini", "", m{"toolCalls": []m{gcall("ok", "glob", "success", m{}, "")}})))
	if b := readWith(t, NewGemini(), home, geminiRel, Cursor{}, Everything); len(b.New) != 1 || b.Unreadable != 3 {
		t.Errorf("%d unreadable %+v", b.Unreadable, b.New)
	}
}

// watchHeap looks at the heap until the returned function is called, which
// gives the most seen.
func watchHeap() func() uint64 {
	runtime.GC()
	stop, most := make(chan struct{}), make(chan uint64)
	go func() {
		var peak uint64
		var ms runtime.MemStats
		for {
			runtime.ReadMemStats(&ms)
			peak = max(peak, ms.HeapAlloc)
			select {
			case <-stop:
				most <- peak
				return
			case <-time.After(5 * time.Millisecond):
			}
		}
	}()
	return func() uint64 { close(stop); return <-most }
}

func TestGeminiLargeFileStaysSmall(t *testing.T) {
	home, p := geminiHome(t, geminiRel, "")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	w := bufio.NewWriter(f)
	w.WriteString(`{"sessionId":"g1","messages":[`)
	small, big := strings.Repeat("line of output\n", 100), strings.Repeat("x y ", 1<<20)
	want, size := 0, 0
	for ; size < 50<<20; want++ {
		out := small
		if want%2000 == 0 {
			out = big
		}
		at := time.Unix(int64(1e9+want), 0).UTC().Format(time.RFC3339)
		msg := strings.TrimSuffix(js(gmsg("m"+itoa(want), "gemini", "words", m{"timestamp": at, "toolCalls": []m{
			gcall("c"+itoa(want), "run_shell_command", "success", m{"command": "go test ./p" + itoa(want)}, out)}})), "\n")
		if want > 0 {
			msg = "," + msg
		}
		n, _ := w.WriteString(msg)
		size += n
	}
	w.WriteString("]}")
	if err := w.Flush(); err != nil {
		t.Fatal(err)
	}
	for _, keep := range []Keep{ActionsOnly, Everything} {
		runtime.GC()
		peak := watchHeap()
		var cur Cursor
		got, began := 0, time.Now()
		for {
			b, err := NewGemini().Read(context.Background(), home, geminiRel, cur, keep)
			if err != nil || b.Unreadable != 0 {
				t.Fatal(err, b.Unreadable)
			}
			got, cur = got+len(b.New), b.Cursor
			if !b.More {
				break
			}
		}
		took, most := time.Since(began), peak()
		t.Logf("keep %d, 50 MB: %d actions in %v, most heap %d MB", keep, got, took, most>>20)
		if got != want || most >= 64<<20 {
			t.Errorf("%d actions of %d, heap %d", got, want, most)
		}
	}
}

func FuzzGemini(f *testing.F) {
	f.Add([]byte(wholeFile(geminiMessages("success")[4:]...)), false)
	f.Add([]byte(geminiHead+set(geminiMessages("executing")[:2]...)+js(gmsg("u", "user", "x", nil))), true)
	f.Add([]byte(`{"messages":[1,"]",[{}],{"a":"`), false)
	f.Add([]byte("{\"$set\":{\"messages\":[{}]}}}]\n{"), true)
	f.Fuzz(func(t *testing.T, data []byte, lines bool) {
		rel := geminiRel
		if lines {
			rel = geminiLinesRel
		}
		home, _ := geminiHome(t, rel, string(data))
		var cur Cursor
		for range 3 {
			b, err := NewGemini().Read(context.Background(), home, rel, cur, Everything)
			if err != nil && !errors.Is(err, ErrHalfWritten) {
				t.Fatal(err)
			}
			if cur = b.Cursor; !b.More {
				break
			}
		}
	})
}
