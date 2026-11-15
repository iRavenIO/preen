//go:build preentest

package serve

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"gitlab.com/koushamad/preen/core/engine"
	"gitlab.com/koushamad/preen/core/records"
)

// resultCutWriter hands every line to a channel and fails the write of the
// first result event, as a closed stdout would. It counts every write it is
// asked for, so a test can see that none follows the failure.
type resultCutWriter struct {
	mu      sync.Mutex
	lines   chan string
	failed  bool
	after   int // writes tried after the failed one
	results int
}

func (w *resultCutWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.failed {
		w.after++
		return 0, io.ErrClosedPipe
	}
	if strings.Contains(string(p), `"type":"result"`) {
		w.failed = true
		return 0, io.ErrClosedPipe
	}
	w.lines <- string(p)
	return len(p), nil
}

// With the real engine on a fake home: stdout fails at the first result of a
// run of several items. The first item is removed and logged, every other is
// logged as skipped and left in place, the run line is written, and nothing
// more is written to stdout.
func TestStdoutGoneMidRunLogsTheRestAsSkipped(t *testing.T) {
	home := fakeHome(t)
	const n = 5
	for i := 0; i < n; i++ {
		put(t, filepath.Join(home, "Library/Logs", fmt.Sprintf("f%d.log", i)), "log")
	}
	var reads int
	t.Cleanup(engine.SetFreeForTest(func() (int64, error) { reads++; return int64(reads) * 1000, nil }))
	eng, err := engine.New(engine.Options{RecordsDir: filepath.Join(home, "records")})
	if err != nil {
		t.Fatal(err)
	}
	s := newServer(eng, "test", nil, nil)
	s.free = func(string) (int64, int64, error) { return 1000, 2000, nil }
	w := &resultCutWriter{lines: make(chan string, 1<<10)}
	s.out = w
	pr, pw := io.Pipe()
	done := make(chan error, 1)
	go func() { done <- s.run(context.Background(), pr) }()

	var ids []string
	var sess string
	readUntil := func(typ string) string {
		t.Helper()
		for {
			select {
			case l := <-w.lines:
				e := parseEvent(t, l)
				if e.str("type") == "item" && strings.Contains(e["item"].(map[string]any)["path"].(string), "/Library/Logs/") {
					ids = append(ids, e["item"].(map[string]any)["id"].(string))
				}
				if e.str("type") == "scan_done" {
					sess = e.str("session")
				}
				if e.str("type") == typ {
					return e.str("plan")
				}
				if e.str("type") == "error" {
					t.Fatalf("error event: %s", l)
				}
			case <-time.After(10 * time.Second):
				t.Fatalf("no %s event", typ)
			}
		}
	}
	fmt.Fprintln(pw, `{"type":"hello","request_id":"1","protocol":1}`)
	readUntil("hello")
	fmt.Fprintln(pw, `{"type":"scan","request_id":"2","modules":["cleanup"]}`)
	readUntil("scan_done")
	if len(ids) != n {
		t.Fatalf("scan found %d log files, want %d", len(ids), n)
	}
	quoted := make([]string, len(ids))
	for i, id := range ids {
		quoted[i] = fmt.Sprintf("%q", id)
	}
	fmt.Fprintf(pw, `{"type":"plan","request_id":"3","session":%q,"items":[%s]}`+"\n", sess, strings.Join(quoted, ","))
	planID := readUntil("plan_ready")
	fmt.Fprintf(pw, `{"type":"execute","request_id":"4","plan":%q,"dry_run":false}`+"\n", planID)

	// The engine finishes the run on its own once the write has failed. Run
	// returns when the input ends, as it always does.
	deadline := time.Now().Add(10 * time.Second)
	for {
		var runs int
		eng.Records().ReadEntries(func(e records.Entry) error {
			if e.Run != nil {
				runs++
			}
			return nil
		})
		if runs == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the run line was not written")
		}
		time.Sleep(10 * time.Millisecond)
	}
	pw.Close()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "closed pipe") {
			t.Errorf("Run = %v, want the write error", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not return")
	}

	w.mu.Lock()
	after := w.after
	w.mu.Unlock()
	if after != 0 {
		t.Errorf("%d writes were tried after the failed one", after)
	}
	var states []string
	var run *records.Run
	if err := eng.Records().ReadEntries(func(e records.Entry) error {
		if e.Run != nil {
			run = e.Run
		} else if e.Record.State != records.Asked { // the asked line is not an outcome
			states = append(states, string(e.Record.State))
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(states) != n || states[0] != "deleted" {
		t.Fatalf("log states = %v, want %d with the first deleted", states, n)
	}
	for _, st := range states[1:] {
		if st != "skipped" {
			t.Errorf("log states = %v, want every later item skipped", states)
			break
		}
	}
	if run == nil || run.Deleted != 1 || run.Skipped != n-1 {
		t.Errorf("run line = %+v", run)
	}
	left := 0
	ents, _ := os.ReadDir(filepath.Join(home, "Library/Logs"))
	for range ents {
		left++
	}
	if left != n-1 {
		t.Errorf("%d files left, want %d: only the first item may be removed", left, n-1)
	}
}

func parseEvent(t *testing.T, line string) event {
	t.Helper()
	var e event
	if err := json.Unmarshal([]byte(line), &e); err != nil {
		t.Fatalf("event %q: %v", line, err)
	}
	return e
}
