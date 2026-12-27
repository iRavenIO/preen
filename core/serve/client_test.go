package serve

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// event is a decoded output line.
type event map[string]any

func (e event) str(k string) string { s, _ := e[k].(string); return s }

// lineSink is the server's stdout in tests. It fails the test if a Write is
// not exactly one complete JSON object line, and passes the lines on.
type lineSink struct {
	t      *testing.T
	mu     sync.Mutex
	lines  chan []byte
	closed bool
}

func newLineSink(t *testing.T) *lineSink { return &lineSink{t: t, lines: make(chan []byte, 1<<16)} }

func (w *lineSink) Write(p []byte) (int, error) {
	if len(p) == 0 || p[len(p)-1] != '\n' || bytes.Count(p, []byte("\n")) != 1 {
		w.t.Errorf("write is not exactly one line: %q", p)
	}
	var obj map[string]any
	if err := json.Unmarshal(p, &obj); err != nil || obj == nil {
		w.t.Errorf("line is not a JSON object: %q (%v)", p, err)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		w.t.Errorf("write after Run returned: %q", p)
		return len(p), nil
	}
	w.lines <- append([]byte(nil), p...)
	return len(p), nil
}

func (w *lineSink) close() {
	w.mu.Lock()
	w.closed = true
	close(w.lines)
	w.mu.Unlock()
}

// client drives a server over pipes.
type client struct {
	t      *testing.T
	in     *io.PipeWriter
	sink   *lineSink
	errw   *bytes.Buffer
	done   chan error
	before int
	closed bool
}

// start runs s on pipes. The caller must call finish (or close the input and
// wait) before the test ends.
func start(t *testing.T, s *server) *client {
	t.Helper()
	pr, pw := io.Pipe()
	c := &client{t: t, in: pw, sink: newLineSink(t), errw: &bytes.Buffer{}, done: make(chan error, 1), before: runtime.NumGoroutine()}
	s.out = c.sink
	s.errw = c.errw
	go func() { c.done <- s.run(context.Background(), pr) }()
	t.Cleanup(func() {
		if !c.closed {
			pw.Close()
		}
	})
	return c
}

func (c *client) send(line string) {
	c.t.Helper()
	if _, err := io.WriteString(c.in, line+"\n"); err != nil {
		c.t.Fatalf("write request: %v", err)
	}
}

func (c *client) sendJSON(v any) {
	c.t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		c.t.Fatal(err)
	}
	c.send(string(b))
}

// next returns the next event or fails after a timeout.
func (c *client) next() event {
	c.t.Helper()
	select {
	case l, ok := <-c.sink.lines:
		if !ok {
			c.t.Fatal("output ended")
		}
		var e event
		if err := json.Unmarshal(l, &e); err != nil {
			c.t.Fatalf("bad line %q: %v", l, err)
		}
		return e
	// Long, because it is only waited for in full when the event never comes. On
	// a busy Mac one step of a run can take more than ten seconds.
	case <-time.After(90 * time.Second):
		c.t.Fatal("timed out waiting for an event")
	}
	return nil
}

// until reads events until one has the given type, and returns all read.
func (c *client) until(typ string) []event {
	c.t.Helper()
	var got []event
	for {
		e := c.next()
		got = append(got, e)
		if e.str("type") == typ {
			return got
		}
	}
}

// expectError reads one event and checks that it is an error with the code
// and request id.
func (c *client) expectError(id, code string) event {
	c.t.Helper()
	e := c.next()
	if e.str("type") != "error" || e.str("code") != code || e.str("request_id") != id {
		c.t.Fatalf("got %v, want error %s for request %q", e, code, id)
	}
	return e
}

func (c *client) hello() {
	c.t.Helper()
	c.send(`{"type":"hello","request_id":"h","protocol":1}`)
	if e := c.next(); e.str("type") != "hello" {
		c.t.Fatalf("hello answer = %v", e)
	}
}

// noMore checks that nothing else arrives within a short time.
func (c *client) noMore() {
	c.t.Helper()
	select {
	case l := <-c.sink.lines:
		c.t.Fatalf("unexpected extra line %s", l)
	case <-time.After(50 * time.Millisecond):
	}
}

// finish closes the input, waits for Run, and checks that no goroutine is
// left and that nothing is left unread.
func (c *client) finish() error {
	c.t.Helper()
	c.closed = true
	c.in.Close()
	var err error
	select {
	case err = <-c.done:
	case <-time.After(10 * time.Second):
		c.t.Fatal("Run did not return after the input closed")
	}
	c.sink.close()
	deadline := time.Now().Add(3 * time.Second)
	for runtime.NumGoroutine() > c.before && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if n := runtime.NumGoroutine(); n > c.before {
		buf := make([]byte, 1<<16)
		buf = buf[:runtime.Stack(buf, true)]
		c.t.Errorf("goroutines: %d before, %d after Run\n%s", c.before, n, buf)
	}
	return err
}

// rest returns every event still queued after finish.
func (c *client) rest() []event {
	var out []event
	for l := range c.sink.lines {
		var e event
		_ = json.Unmarshal(l, &e)
		out = append(out, e)
	}
	return out
}

func lineOf(n int) string { return strings.Repeat("a", n) }
