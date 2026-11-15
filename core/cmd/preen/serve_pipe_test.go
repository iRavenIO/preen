//go:build preentest

package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"gitlab.com/koushamad/preen/core/paths"
	"gitlab.com/koushamad/preen/core/records"
)

// childHomeVar tells the helper below it is the child of the test and which
// fake home to use. It is read only by this test file.
const childHomeVar = "PREEN_TEST_SERVE_CHILD_HOME"

// TestServeChild is not a test of its own. The test binary runs it as the
// `preen serve` process of TestServeSurvivesClosedStdout, on a fake home.
func TestServeChild(t *testing.T) {
	home := os.Getenv(childHomeVar)
	if home == "" {
		t.Skip("only runs as the child of TestServeSurvivesClosedStdout")
	}
	paths.SetRootForTest(home)
	code := run([]string{"serve"}, os.Stdin, os.Stdout, os.Stderr)
	os.Exit(code)
}

// A front end that dies mid-run closes the read end of stdout and of stdin.
// The engine must not be killed by SIGPIPE: it logs what is left and exits.
func TestServeSurvivesClosedStdout(t *testing.T) {
	home := fakeHome(t)
	const n = 60
	for i := 0; i < n; i++ {
		put(t, filepath.Join(home, "Library/Logs", fmt.Sprintf("f%02d.log", i)), 1)
	}

	cmd := exec.Command(os.Args[0], "-test.run=^TestServeChild$")
	cmd.Env = append(os.Environ(), childHomeVar+"="+home)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	pr, pw, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stdout = pw
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pw.Close() // the child holds the write end
	waited := false
	t.Cleanup(func() {
		if !waited {
			cmd.Process.Kill()
			cmd.Wait()
		}
		pr.Close()
	})

	rd := bufio.NewReaderSize(pr, 1<<20)
	read := func() map[string]any {
		t.Helper()
		line, err := rd.ReadBytes('\n')
		if err != nil {
			t.Fatalf("reading an event: %v (stderr: %s)", err, stderr.String())
		}
		var e map[string]any
		if err := json.Unmarshal(line, &e); err != nil {
			t.Fatalf("event %q: %v", line, err)
		}
		return e
	}
	until := func(typ string, fn func(map[string]any)) map[string]any {
		t.Helper()
		for {
			e := read()
			if fn != nil {
				fn(e)
			}
			if e["type"] == typ {
				return e
			}
			if e["type"] == "error" {
				t.Fatalf("error event: %v", e)
			}
		}
	}
	send := func(s string) {
		t.Helper()
		if _, err := fmt.Fprintln(stdin, s); err != nil {
			t.Fatal(err)
		}
	}

	send(`{"type":"hello","request_id":"1","protocol":1}`)
	hello := until("hello", nil)
	logPath, _ := hello["log_path"].(string)
	if !strings.HasPrefix(logPath, home+string(filepath.Separator)) {
		t.Fatalf("log_path = %q, want a path under %s", logPath, home)
	}
	send(`{"type":"scan","request_id":"2","modules":["cleanup"]}`)
	var ids []string
	var sess string
	until("scan_done", func(e map[string]any) {
		switch e["type"] {
		case "item":
			if it := e["item"].(map[string]any); strings.Contains(it["path"].(string), "/Library/Logs/") {
				ids = append(ids, it["id"].(string))
			}
		case "scan_done":
			sess, _ = e["session"].(string)
		}
	})
	if len(ids) != n {
		t.Fatalf("scan found %d log files, want %d", len(ids), n)
	}
	idsJSON, _ := json.Marshal(ids)
	send(fmt.Sprintf(`{"type":"plan","request_id":"3","session":%q,"items":%s}`, sess, idsJSON))
	planID := until("plan_ready", nil)["plan"].(string)
	send(fmt.Sprintf(`{"type":"execute","request_id":"4","plan":%q,"dry_run":false}`, planID))
	until("result", nil)

	// The app dies: both pipes close while the run is going on.
	pr.Close()
	stdin.Close()
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	select {
	case err := <-exited:
		waited = true
		if ws, ok := cmd.ProcessState.Sys().(syscall.WaitStatus); !ok || ws.Signaled() {
			t.Fatalf("the engine was killed by a signal: %v (stderr: %s)", err, stderr.String())
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the engine did not exit")
	}

	// Every item is in the log, and so is the run line.
	st, err := records.Open(filepath.Dir(logPath))
	if err != nil {
		t.Fatal(err)
	}
	// An asked line comes before a delete; it is not an item's outcome, but
	// every one of them must have its outcome line after it.
	items, runs := 0, 0
	open := map[string]bool{}
	if err := st.ReadEntries(func(e records.Entry) error {
		if e.Run != nil {
			runs++
			if e.Run.Deleted+e.Run.Skipped+e.Run.Failed+e.Run.Trashed != n {
				t.Errorf("run line counts %+v do not add up to %d items", *e.Run, n)
			}
		} else if e.Record.State == records.Asked {
			open[e.Record.Item] = true
		} else {
			items++
			delete(open, e.Record.Item)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(open) != 0 {
		t.Errorf("%d asked lines have no outcome line", len(open))
	}
	if items != n || runs != 1 {
		t.Errorf("log has %d item lines and %d run lines, want %d and 1", items, runs, n)
	}
}
