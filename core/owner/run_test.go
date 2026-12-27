package owner

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

var baseEnv = []string{"PATH=/usr/bin:/bin", "LANG=C"}

func TestRunArgvAndEnvironment(t *testing.T) {
	t.Setenv("PREEN_LEAK", "secret")
	b := script(t, `
printf 'argc=%s\n' "$#"
for a in "$@"; do printf 'arg=[%s]\n' "$a"; done
printf 'leak=[%s]\n' "${PREEN_LEAK-unset}"
printf 'mine=[%s]\n' "$MINE"
printf 'pwd=[%s]\n' "$(pwd)"
printf 'stdin=[%s]\n' "$(cat)"
echo oops >&2
exit 3
`)
	out, err := Run(context.Background(), b, []string{"a b", "", "$(id)", ";x", "*"}, append(baseEnv, "MINE=1"), time.Minute, LogLimit)
	if err != nil {
		t.Fatal(err)
	}
	if out.Exit != 3 || out.Signaled || out.TimedOut || out.Canceled {
		t.Errorf("status %+v", out)
	}
	for _, want := range []string{"argc=5", "arg=[a b]", "arg=[]", "arg=[$(id)]", "arg=[;x]", "arg=[*]",
		"leak=[unset]", "mine=[1]", "pwd=[/]", "stdin=[]"} {
		if !strings.Contains(string(out.Stdout), want+"\n") {
			t.Errorf("stdout lacks %q:\n%s", want, out.Stdout)
		}
	}
	if string(out.Stderr) != "oops\n" || out.StdoutCut || out.StderrCut {
		t.Errorf("stderr %q cut %v %v", out.Stderr, out.StdoutCut, out.StderrCut)
	}
}

func TestRunSignalled(t *testing.T) {
	b := script(t, "kill -9 $$\n")
	out, err := Run(context.Background(), b, nil, baseEnv, time.Minute, LogLimit)
	if err != nil || !out.Signaled || out.Exit != -1 || out.TimedOut {
		t.Errorf("%+v %v", out, err)
	}
}

func TestRunCutsLongOutput(t *testing.T) {
	b := script(t, `
head -c 200000 /dev/zero | tr '\0' x
head -c 70000 /dev/zero | tr '\0' y >&2
`)
	out, err := Run(context.Background(), b, nil, baseEnv, time.Minute, LogLimit)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Stdout) != LogLimit || !out.StdoutCut || out.StdoutDropped != 200000-LogLimit {
		t.Errorf("stdout %d cut %v dropped %d", len(out.Stdout), out.StdoutCut, out.StdoutDropped)
	}
	if len(out.Stderr) != LogLimit || !out.StderrCut || out.StderrDropped != 70000-LogLimit {
		t.Errorf("stderr %d cut %v dropped %d", len(out.Stderr), out.StderrCut, out.StderrDropped)
	}
	if out.Exit != 0 {
		t.Errorf("exit %d", out.Exit)
	}
}

func TestRunUnderLimitIsNotCut(t *testing.T) {
	b := script(t, "head -c 65536 /dev/zero | tr '\\0' x\n")
	out, err := Run(context.Background(), b, nil, baseEnv, time.Minute, LogLimit)
	if err != nil || len(out.Stdout) != LogLimit || out.StdoutCut {
		t.Errorf("%d %v %v", len(out.Stdout), out.StdoutCut, err)
	}
}

// alive reports whether a process still exists.
func alive(pid int) bool { return syscall.Kill(pid, 0) == nil }

func waitGone(t *testing.T, pid int) {
	t.Helper()
	for i := 0; i < 100; i++ {
		if !alive(pid) {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	_ = syscall.Kill(pid, syscall.SIGKILL)
	t.Fatalf("process %d still runs", pid)
}

func childPID(t *testing.T, out Output) int {
	t.Helper()
	s := strings.TrimSpace(string(out.Stdout))
	pid, err := strconv.Atoi(s)
	if err != nil || pid <= 1 {
		t.Fatalf("no child pid in %q", out.Stdout)
	}
	return pid
}

// timeoutWhen makes the timeout of the next command run out when the file is
// there, not after a time, so that a loaded Mac cannot end the script before it
// is ready. It gives the timeouts that were asked for.
func timeoutWhen(t *testing.T, marker string) *[]time.Duration {
	t.Helper()
	old := timeoutAfter
	t.Cleanup(func() { timeoutAfter = old })
	asked := &[]time.Duration{}
	timeoutAfter = func(d time.Duration) (<-chan time.Time, func() bool) {
		*asked = append(*asked, d)
		c, done := make(chan time.Time, 1), make(chan struct{})
		go func() {
			for {
				if _, err := os.Stat(marker); err == nil {
					c <- time.Time{}
					return
				}
				select {
				case <-done:
					return
				case <-time.After(5 * time.Millisecond):
				}
			}
		}()
		return c, func() bool { close(done); return true }
	}
	return asked
}

func TestRunTimeoutKillsTheGroup(t *testing.T) {
	ready := filepath.Join(t.TempDir(), "ready")
	asked := timeoutWhen(t, ready)
	// A grace this long leaves only SIGTERM to end the group in time.
	old := killGrace
	killGrace = time.Minute
	defer func() { killGrace = old }()
	// The child would end after 300 seconds: a command that was not stopped
	// shows in the Output.
	b := script(t, "sleep 300 &\necho $!\n: > '"+ready+"'\nwait\n")
	start := time.Now()
	out, err := Run(context.Background(), b, nil, baseEnv, 500*time.Millisecond, LogLimit)
	if err != nil {
		t.Fatal(err)
	}
	if !out.TimedOut || !out.Signaled || time.Since(start) >= killGrace {
		t.Errorf("SIGTERM did not end it: %+v after %s", out, time.Since(start))
	}
	if len(*asked) != 1 || (*asked)[0] != 500*time.Millisecond {
		t.Errorf("timeouts asked for: %v", *asked)
	}
	waitGone(t, childPID(t, out))
}

func TestRunTimeoutEscalatesToKill(t *testing.T) {
	old := killGrace
	killGrace = 300 * time.Millisecond
	defer func() { killGrace = old }()
	// Both the shell and its child ignore SIGTERM.
	b := script(t, "trap '' TERM\nsleep 300 &\necho $!\nwhile :; do sleep 1; done\n")
	start := time.Now()
	out, err := Run(context.Background(), b, nil, baseEnv, 700*time.Millisecond, LogLimit)
	if err != nil {
		t.Fatal(err)
	}
	// SIGTERM is ignored: the end comes by SIGKILL, and only after the grace.
	if !out.TimedOut || time.Since(start) < 700*time.Millisecond+killGrace || time.Since(start) > 6*time.Second {
		t.Errorf("%+v after %s", out, time.Since(start))
	}
	waitGone(t, childPID(t, out))
}

func TestRunContextCancelKillsTheGroup(t *testing.T) {
	b := script(t, "sleep 300 &\necho $!\nwait\n")
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(500 * time.Millisecond); cancel() }()
	out, err := Run(ctx, b, nil, baseEnv, time.Minute, LogLimit)
	if err != nil {
		t.Fatal(err)
	}
	if !out.Canceled || out.TimedOut {
		t.Errorf("%+v", out)
	}
	waitGone(t, childPID(t, out))
	if _, err := Run(ctx, b, nil, baseEnv, time.Minute, LogLimit); err == nil {
		t.Error("a cancelled context started a command")
	}
}

func TestRunRefusals(t *testing.T) {
	b := script(t, "exit 0\n")
	if _, err := Run(context.Background(), b, nil, baseEnv, 0, LogLimit); err == nil {
		t.Error("zero timeout accepted")
	}
	if _, err := Run(context.Background(), b, nil, baseEnv, time.Minute, 12345); err == nil {
		t.Error("an odd output limit accepted")
	}
}

// Only Resolve makes a Binary that runs: one made by hand is vetted again and
// refused.
func TestRunRefusesAHandMadeBinary(t *testing.T) {
	good := script(t, "echo ran\n")
	if out, err := Run(context.Background(), good, nil, baseEnv, time.Minute, LogLimit); err != nil || string(out.Stdout) != "ran\n" {
		t.Fatalf("the vetted binary does not run: %v %q", err, out.Stdout)
	}
	other := script(t, "echo other\n")
	loose := script(t, "echo loose\n")
	if err := os.Chmod(loose.resolved, 0o775); err != nil {
		t.Fatal(err)
	}
	for name, b := range map[string]Binary{
		"zero":                 {},
		"only resolved":        {resolved: good.resolved},
		"relative":             {tool: "x", candidate: "tool", resolved: "tool"},
		"other resolved":       {tool: good.tool, candidate: good.candidate, resolved: other.resolved},
		"other candidate":      {tool: good.tool, candidate: other.candidate, resolved: good.resolved},
		"missing":              {tool: "x", candidate: good.candidate + "-missing", resolved: good.candidate + "-missing"},
		"unvetted group write": {tool: "x", candidate: loose.candidate, resolved: loose.resolved},
	} {
		if out, err := Run(context.Background(), b, nil, baseEnv, time.Minute, LogLimit); err == nil {
			t.Errorf("%s: ran: %q", name, out.Stdout)
		}
	}
}

// A file that changes after Resolve is refused when Run starts it.
func TestRunVetsAgainBeforeStart(t *testing.T) {
	b := script(t, "echo ran\n")
	if err := os.Chmod(b.resolved, 0o757); err != nil {
		t.Fatal(err)
	}
	if out, err := Run(context.Background(), b, nil, baseEnv, time.Minute, LogLimit); err == nil {
		t.Errorf("a binary that became world-writable ran: %q", out.Stdout)
	}
}

func TestRunAnswerBetweenTheTwoLimits(t *testing.T) {
	b := script(t, "head -c 300000 /dev/zero | tr '\\0' x\nhead -c 300000 /dev/zero | tr '\\0' y >&2\n")
	out, err := Run(context.Background(), b, nil, baseEnv, time.Minute, ListLimit)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Stdout) != 300000 || out.StdoutCut {
		t.Errorf("list limit: %d bytes, cut %v", len(out.Stdout), out.StdoutCut)
	}
	if len(out.Stderr) != LogLimit || !out.StderrCut {
		t.Errorf("stderr keeps %d bytes, cut %v", len(out.Stderr), out.StderrCut)
	}
	out, err = Run(context.Background(), b, nil, baseEnv, time.Minute, LogLimit)
	if err != nil || len(out.Stdout) != LogLimit || !out.StdoutCut || out.StdoutDropped != 300000-LogLimit {
		t.Errorf("log limit: %d bytes, cut %v, dropped %d, %v", len(out.Stdout), out.StdoutCut, out.StdoutDropped, err)
	}
}

func TestRunNormalExitKillsGrandchildren(t *testing.T) {
	// The child lets go of the pipes, so the command ends at once.
	b := script(t, "sleep 300 >/dev/null 2>&1 &\necho $!\n")
	out, err := Run(context.Background(), b, nil, baseEnv, time.Minute, LogLimit)
	if err != nil || out.Exit != 0 || out.Incomplete {
		t.Fatalf("%+v %v", out, err)
	}
	waitGone(t, childPID(t, out))
}

func TestRunMarksOutputIncompleteWhenAChildHoldsThePipes(t *testing.T) {
	b := script(t, "sleep 300 &\necho $!\nexit 0\n")
	out, err := Run(context.Background(), b, nil, baseEnv, time.Minute, LogLimit)
	if err != nil {
		t.Fatal(err)
	}
	if !out.Incomplete || out.Exit != 0 {
		t.Errorf("%+v", out)
	}
	waitGone(t, childPID(t, out))
}

func TestDirAndFileReasons(t *testing.T) {
	const me = 501
	dir := func(perm os.FileMode, uid, gid uint32) string { return dirReason(os.ModeDir|perm, uid, gid, true, me) }
	for name, tc := range map[string]struct {
		got  string
		fail bool
	}{
		"user 755":              {dir(0o755, me, 20), false},
		"root 755":              {dir(0o755, 0, 0), false},
		"root admin 775":        {dir(0o775, 0, 80), false},
		"root wheel 775":        {dir(0o775, 0, 0), false},
		"user staff 775":        {dir(0o775, me, 20), true},
		"other user":            {dir(0o755, 777, 0), true},
		"world writable":        {dir(0o757, 0, 0), true},
		"sticky world":          {dir(0o777|os.ModeSticky, 0, 0), true},
		"unknown owner":         {dirReason(os.ModeDir|0o755, 0, 0, false, me), true},
		"not a folder":          {dirReason(0o755, 0, 0, true, me), true},
		"file user 755":         {fileReason(0o755, me, 20, true, me), false},
		"file root 755":         {fileReason(0o755, 0, 0, true, me), false},
		"file not executable":   {fileReason(0o644, me, 20, true, me), true},
		"file group writable":   {fileReason(0o775, me, 20, true, me), true},
		"file other writable":   {fileReason(0o757, me, 20, true, me), true},
		"file group admin 775":  {fileReason(0o775, 0, 80, true, me), true},
		"file other user":       {fileReason(0o755, 777, 20, true, me), true},
		"file is a symlink":     {fileReason(os.ModeSymlink|0o755, me, 20, true, me), true},
		"file is a folder":      {fileReason(os.ModeDir|0o755, me, 20, true, me), true},
		"file unknown owner":    {fileReason(0o755, me, 20, false, me), true},
		"file setuid root 4755": {fileReason(os.ModeSetuid|0o755, 0, 0, true, me), false},
	} {
		if (tc.got != "") != tc.fail {
			t.Errorf("%s: reason %q", name, tc.got)
		}
	}
}

// Every refusal before the start wraps ErrNotStarted, and keeps the error it
// wraps. A run that started and ended, even with a bad status, is no error.
func TestRunMarksErrorsBeforeTheStart(t *testing.T) {
	b := script(t, "exit 4\n")
	loose := script(t, "exit 0\n")
	if err := os.Chmod(loose.resolved, 0o757); err != nil {
		t.Fatal(err)
	}
	gone, cancel := context.WithCancel(context.Background())
	cancel()
	for name, run := range map[string]func() error{
		"zero timeout": func() error { _, err := Run(context.Background(), b, nil, baseEnv, 0, LogLimit); return err },
		"odd limit":    func() error { _, err := Run(context.Background(), b, nil, baseEnv, time.Minute, 12345); return err },
		"hand-made": func() error {
			_, err := Run(context.Background(), Binary{}, nil, baseEnv, time.Minute, LogLimit)
			return err
		},
		"changed": func() error {
			_, err := Run(context.Background(), loose, nil, baseEnv, time.Minute, LogLimit)
			return err
		},
		"cancelled": func() error { _, err := Run(gone, b, nil, baseEnv, time.Minute, LogLimit); return err },
	} {
		err := run()
		if err == nil || !errors.Is(err, ErrNotStarted) {
			t.Errorf("%s: %v does not say it did not start", name, err)
		}
	}
	if _, err := Run(gone, b, nil, baseEnv, time.Minute, LogLimit); !errors.Is(err, context.Canceled) {
		t.Errorf("the cancel is no longer wrapped: %v", err)
	}
	if out, err := Run(context.Background(), b, nil, baseEnv, time.Minute, LogLimit); err != nil || out.Exit != 4 {
		t.Errorf("a started run: %+v %v", out, err)
	}
}
