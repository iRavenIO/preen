package owner

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

// The most of a stream that is kept. A list answer may be long; the stderr of
// every command and the output of a remove command go to the log and stay
// short.
const (
	LogLimit  = 64 << 10
	ListLimit = 8 << 20
)

// killGrace is how long a process group gets after SIGTERM before SIGKILL.
var killGrace = 5 * time.Second

// timeoutAfter is the timer of the timeout of a command; a test replaces it.
var timeoutAfter = func(d time.Duration) (<-chan time.Time, func() bool) {
	t := time.NewTimer(d)
	return t.C, t.Stop
}

// ErrNotStarted is wrapped by every error of Run that comes before the
// program started: nothing ran.
var ErrNotStarted = errors.New("owner: the command was not started")

type notStartedError struct{ err error }

func (e notStartedError) Error() string   { return e.err.Error() }
func (e notStartedError) Unwrap() []error { return []error{e.err, ErrNotStarted} }

func notStarted(err error) error { return notStartedError{err} }

// Output is what a finished command left behind.
type Output struct {
	Exit     int  // exit status; -1 when the process was signalled
	Signaled bool // ended by a signal
	TimedOut bool // stopped because the timeout ran out
	Canceled bool // stopped because the context was cancelled
	// Incomplete is set when a process that outlived the command kept the
	// pipes open, so the output may lack its end.
	Incomplete bool
	Stdout     []byte
	Stderr     []byte
	StdoutCut  bool // output beyond the limit was dropped
	StderrCut  bool
	// StdoutDropped and StderrDropped count the dropped bytes.
	StdoutDropped int64
	StderrDropped int64
}

// capture keeps the first LogLimit bytes and counts the rest.
type capture struct {
	limit   int
	mu      sync.Mutex
	buf     []byte
	dropped int64
}

func (c *capture) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	room := c.limit - len(c.buf)
	if room > len(p) {
		room = len(p)
	}
	if room > 0 {
		c.buf = append(c.buf, p[:room]...)
	}
	c.dropped += int64(len(p) - room)
	return len(p), nil
}

// Run vets the binary again, then starts it with the argument list: no shell,
// working folder /, stdin from /dev/null, in its own process group. At most
// stdoutLimit bytes of stdout are kept (LogLimit or ListLimit) and LogLimit of
// stderr. On timeout or
// when ctx ends, the whole group gets SIGTERM and, after a grace period,
// SIGKILL. A command that exits non-zero, is signalled or times out is not an
// error here: it is described by the Output. An error that wraps ErrNotStarted
// means it did not start; any other error came after the start, and the
// command may have done part or all of its work.
func Run(ctx context.Context, b Binary, args []string, env []string, timeout time.Duration, stdoutLimit int) (Output, error) {
	if stdoutLimit != LogLimit && stdoutLimit != ListLimit {
		return Output{}, notStarted(errors.New("owner: the output limit must be LogLimit or ListLimit"))
	}
	// The checks of Resolve again, right before the start: the file, its
	// links and its folders may have changed since.
	resolved, reason := vet(b.candidate)
	if reason != "" {
		return Output{}, notStarted(fmt.Errorf("owner: the binary no longer passes: %s", reason))
	}
	if resolved != b.resolved || !filepath.IsAbs(resolved) {
		return Output{}, notStarted(errors.New("owner: the binary is not the one that was vetted"))
	}
	if timeout <= 0 {
		return Output{}, notStarted(errors.New("owner: the timeout must be above zero"))
	}
	if err := ctx.Err(); err != nil {
		return Output{}, notStarted(err)
	}
	cmd := exec.Command(resolved, args...)
	cmd.Dir = "/"
	cmd.Env = append([]string{}, env...)
	cmd.Stdin = nil
	if b.hasInput {
		cmd.Stdin = strings.NewReader(b.input)
	}
	so, se := capture{limit: stdoutLimit}, capture{limit: LogLimit}
	cmd.Stdout, cmd.Stderr = &so, &se
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	// Bounds the wait for pipes that a surviving grandchild keeps open.
	cmd.WaitDelay = 2 * time.Second
	if err := cmd.Start(); err != nil {
		return Output{}, notStarted(err)
	}
	pgid := cmd.Process.Pid
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	var out Output
	var waitErr error
	expired, stopTimer := timeoutAfter(timeout)
	defer stopTimer()
	select {
	case waitErr = <-done:
		// Nothing started by the command may outlive it.
		_ = syscall.Kill(-pgid, syscall.SIGKILL)
	case <-expired:
		out.TimedOut = true
		waitErr = stopGroup(pgid, done)
	case <-ctx.Done():
		out.Canceled = true
		waitErr = stopGroup(pgid, done)
	}

	so.mu.Lock()
	se.mu.Lock()
	out.Stdout, out.StdoutDropped = append([]byte(nil), so.buf...), so.dropped
	out.Stderr, out.StderrDropped = append([]byte(nil), se.buf...), se.dropped
	se.mu.Unlock()
	so.mu.Unlock()
	out.StdoutCut, out.StderrCut = out.StdoutDropped > 0, out.StderrDropped > 0

	if st := cmd.ProcessState; st != nil {
		if ws, ok := st.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			out.Signaled = true
			out.Exit = -1
		} else {
			out.Exit = st.ExitCode()
		}
	} else {
		out.Exit = -1
	}
	var ee *exec.ExitError
	if errors.Is(waitErr, exec.ErrWaitDelay) {
		out.Incomplete = true
	} else if waitErr != nil && !errors.As(waitErr, &ee) {
		return out, waitErr
	}
	return out, nil
}

// stopGroup sends SIGTERM to the process group, waits for the leader to end
// and sends SIGKILL after the grace period. The SIGKILL after the leader has
// ended (here and after a normal exit) catches children that outlived it.
// The leader is reaped by then, so in theory its pid, which is the group id,
// could belong to someone else; process ids are handed out in turn and a pid
// comes round again only after about a hundred thousand others, so a reuse
// within the microseconds between the reap and the kill is not a real case.
func stopGroup(pgid int, done <-chan error) error {
	_ = syscall.Kill(-pgid, syscall.SIGTERM)
	grace := time.NewTimer(killGrace)
	defer grace.Stop()
	select {
	case err := <-done:
		_ = syscall.Kill(-pgid, syscall.SIGKILL)
		return err
	case <-grace.C:
		_ = syscall.Kill(-pgid, syscall.SIGKILL)
		return <-done
	}
}
