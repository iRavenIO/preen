package agentlog

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/speedtest"
)

// generate writes a session file of about size bytes and gives its calls.
func generate(t *testing.T, home string, size int) int {
	t.Helper()
	p := filepath.Join(home, mainRel)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	w := bufio.NewWriter(f)
	small := strings.Repeat("line of output\n", 100)
	big := strings.Repeat("x y ", 1<<20)
	n, written := 0, 0
	for written < size {
		id := "c" + strconv.Itoa(n)
		out := small
		if n%2000 == 0 {
			out = big
		}
		s := bash(id, "go test ./pkg/"+id+" -count=1") + results(result(id, false, out))
		if _, err := w.WriteString(s); err != nil {
			t.Fatal(err)
		}
		n, written = n+1, written+len(s)
	}
	if err := w.Flush(); err != nil {
		t.Fatal(err)
	}
	return n
}

// readAll reads the file to its end and gives the most heap seen.
func readAll(t *testing.T, home string, keep Keep) (actions int, peak uint64, took time.Duration) {
	t.Helper()
	runtime.GC()
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		var ms runtime.MemStats
		for {
			runtime.ReadMemStats(&ms)
			peak = max(peak, ms.HeapAlloc)
			select {
			case <-stop:
				return
			case <-time.After(5 * time.Millisecond):
			}
		}
	}()
	start := time.Now()
	var cur Cursor
	c := NewClaude()
	for {
		b, err := c.Read(context.Background(), home, mainRel, cur, keep)
		if err != nil {
			t.Fatal(err)
		}
		actions, cur = actions+len(b.New), b.Cursor
		if b.Unreadable != 0 {
			t.Fatalf("%d unreadable", b.Unreadable)
		}
		if !b.More {
			break
		}
	}
	took = time.Since(start)
	close(stop)
	<-done
	return actions, peak, took
}

func TestLargeFileStaysSmallAndLinear(t *testing.T) {
	quarter, full := t.TempDir(), t.TempDir()
	generate(t, quarter, 50<<20/4)
	want := generate(t, full, 50<<20)
	for _, keep := range []Keep{ActionsOnly, Everything} {
		_, _, small := readAll(t, quarter, keep)
		got, peak, large := readAll(t, full, keep)
		t.Logf("keep %d, 50 MB: %d actions in %v (12.5 MB in %v), most heap %d MB", keep, got, large, small, peak>>20)
		if got != want {
			t.Errorf("%d actions, want %d", got, want)
		}
		if peak >= 64<<20 {
			t.Errorf("heap reached %d bytes", peak)
		}
		// Four times the file: about four times the time, not sixteen.
		if large > 9*small+time.Second {
			speedtest.Slow(t, "%v for four times the file that took %v", large, small)
		}
	}
}

// The masks must stay quick on a whole string as the line reader keeps it.
func TestMasksOnLongTextAreQuick(t *testing.T) {
	for _, unit := range []string{"a", "aB3 ", "key=", "--a-token ", "password ", "eyJ.", "://", "a:b@", "zip ",
		"zip -p a ", "mysql -p", "authorization: ", "\"", "sk-", "1//", "glrt-", "-----BEGIN ", "\x1b[", "secret: ", "\n", "= "} {
		s := strings.Repeat(unit, MaxString/len(unit))
		took := func(s string) time.Duration {
			start := time.Now()
			shown(s, false)
			return time.Since(start)
		}
		small, large := took(s[:len(s)/4]), took(s)
		if large > 20*small+200*time.Millisecond {
			speedtest.Slow(t, "%q: %v for four times the text that took %v", unit, large, small)
		}
	}
}

func FuzzLine(f *testing.F) {
	f.Add([]byte(bash("a", "export TOKEN=abcd1234 ; mysql -ppw x")))
	f.Add([]byte(results(result("a", true, "The user doesn't want to proceed with this tool use."))))
	f.Add([]byte(`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"é\u00`))
	f.Add([]byte(`{"a":"` + strings.Repeat(`\"`, 40_000) + `"}` + "\n"))
	f.Add([]byte(js(rec("assistant", stamp, use("e", "Edit", m{"file_path": "/a", "edits": []m{{"old_string": "x", "new_string": "y"}}})))))
	f.Add([]byte(results(result("a", false, []m{{"type": "image", "source": m{"type": "base64", "data": "AAAA"}}}))))
	f.Add([]byte(`{"type":"user","message":{"content":"\ud83d\ude00"}}`))
	f.Fuzz(func(t *testing.T, data []byte) {
		lines := newLineReader(strings.NewReader(string(data) + "\n"))
		lines.lengths = true
		for {
			l, err := lines.next(context.Background())
			if err != nil {
				return
			}
			if len(l.text) > MaxLine {
				t.Fatalf("%d bytes kept", len(l.text))
			}
			if l.bad {
				continue
			}
			events, _ := parseLine(l.text, source{stem: "s"}, Everything)
			for _, e := range events {
				for _, n := range e.entries {
					all := n.Text + n.Path + n.Removed + n.Added
					if len(n.Text) > MaxText || len(n.Removed) > MaxText || len(n.Added) > MaxText ||
						strings.ContainsAny(all, "\r\x00\x1b\u202e") {
						t.Fatalf("%+v", n)
					}
				}
				if e.action == nil {
					continue
				}
				a := *e.action
				if len(a.Target) > MaxTarget || len(a.Detail) > MaxDetail || strings.ContainsAny(a.Target+a.Detail+a.Project, "\n\r\t\x00\x1b") {
					t.Fatalf("%+v", a)
				}
				if _, err := json.Marshal(a); err != nil {
					t.Skip() // a time outside what JSON can write
				}
			}
		}
	})
}
