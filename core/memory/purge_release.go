//go:build !preentest

package memory

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"
)

// This is the one release file of the package that may start a program, and
// the program is purgeBinary alone. See release_test.go for what the guard
// holds it to.

// stderrCap is how much of the end of the command's stderr is kept.
const stderrCap = 4 << 10

// tailBuffer keeps the last stderrCap bytes written to it.
type tailBuffer struct {
	mu  sync.Mutex
	buf []byte
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, p...)
	if len(t.buf) > stderrCap {
		t.buf = append([]byte(nil), t.buf[len(t.buf)-stderrCap:]...)
	}
	return len(p), nil
}

func (t *tailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(bytes.TrimSpace(t.buf))
}

// statNoFollow reads the mode and the owner of path without following a link.
func statNoFollow(path string) (fileMeta, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		return fileMeta{}, err
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return fileMeta{}, errors.New("no owner in the file information")
	}
	return fileMeta{Mode: fi.Mode(), UID: st.Uid}, nil
}

// runPurge runs the vetted command: its absolute path, no arguments, no
// shell, the working folder /, an environment of one line, stdin and stdout
// on /dev/null, the end of stderr kept. Only this child is stopped when the
// timeout runs out or ctx ends; the error is then ErrPurgeTimeout for our
// own limit, or the context's own error when the caller ended it. A command that ends with a status is not an error.
// The exit status is -1 when the command did not run or did not end by itself.
func runPurge(ctx context.Context) (exit int, stderrTail string, err error) {
	if err := ctx.Err(); err != nil {
		return -1, "", err
	}
	run, cancel := context.WithTimeout(ctx, purgeTimeout)
	defer cancel()
	cmd := exec.CommandContext(run, purgeBinary)
	cmd.Dir = "/"
	cmd.Env = []string{"PATH=/usr/bin:/bin:/usr/sbin:/sbin"}
	cmd.Stdin, cmd.Stdout = nil, nil
	var se tailBuffer
	cmd.Stderr = &se
	// Bounds the wait for a pipe that a child of purge would keep open.
	cmd.WaitDelay = 2 * time.Second
	werr := cmd.Run()
	tail := se.String()
	if werr == nil {
		return 0, tail, nil
	}
	if run.Err() != nil {
		// The context ended first: the caller's reason wins over our timeout.
		if cerr := ctx.Err(); cerr != nil {
			return -1, tail, cerr
		}
		return -1, tail, ErrPurgeTimeout
	}
	var ee *exec.ExitError
	if errors.As(werr, &ee) {
		// ExitCode is -1 when the command was ended by a signal.
		return ee.ExitCode(), tail, nil
	}
	return -1, tail, werr
}
