//go:build preentest

package control

// The only processes these tests look at or signal are copies of the test
// binary that they started themselves, under names they choose.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/agentlog/seen"
	"github.com/iRavenIO/preen/core/agentlog/store"
	"github.com/iRavenIO/preen/core/netmon"
	"github.com/iRavenIO/preen/core/procs"
)

const (
	envSpec = "PREEN_CONTROL_HELPER"
	envRoot = "PREEN_CONTROL_ROOT"
)

// spec is one helper process and what it starts.
type spec struct {
	Label string
	// Exe is the path of its program below the root of the test.
	Exe string
	// Args are the arguments it is started with.
	Args []string
	// Mode is "", "ignoreterm", "forker" or "leaves" (it ends when the file
	// "leave" appears), or "execs" (it becomes the program "other" when the file
	// "exec" appears).
	Mode string
	// Group starts it in a process group of its own.
	Group bool
	Kids  []spec
}

func TestMain(m *testing.M) {
	if v := os.Getenv(envSpec); v != "" {
		helper(v)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func start(root string, s spec, attr *syscall.SysProcAttr, stdio *os.File) (*exec.Cmd, error) {
	b, err := json.Marshal(s)
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(filepath.Join(root, s.Exe), s.Args...)
	cmd.Env = append(os.Environ(), envSpec+"="+string(b), envRoot+"="+root)
	cmd.Dir = filepath.Join(root, "work")
	cmd.SysProcAttr = attr
	if stdio != nil {
		cmd.Stdin, cmd.Stdout, cmd.Stderr = stdio, stdio, stdio
	}
	return cmd, cmd.Start()
}

// helper is what a started copy does. It ends itself after at most a minute.
func helper(v string) {
	var s spec
	if json.Unmarshal([]byte(v), &s) != nil {
		return
	}
	root := os.Getenv(envRoot)
	life := 55 * time.Second
	if s.Mode == "ignoreterm" {
		signal.Ignore(syscall.SIGTERM)
	}
	// "turns" answers the first signal by becoming the program "other".
	turn := make(chan os.Signal, 1)
	if s.Mode == "turns" {
		signal.Notify(turn, syscall.SIGTERM)
	}
	for _, k := range s.Kids {
		var attr *syscall.SysProcAttr
		if k.Group {
			attr = &syscall.SysProcAttr{Setpgid: true}
		}
		if _, err := start(root, k, attr, nil); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return
		}
	}
	f, err := os.OpenFile(filepath.Join(root, "pids"), os.O_APPEND|os.O_WRONLY|os.O_CREATE, 0o600)
	if err != nil {
		return
	}
	fmt.Fprintf(f, "%s %d\n", s.Label, os.Getpid())
	f.Close()
	end := time.After(life)
	if s.Mode == "forker" {
		for range 200 {
			if _, err := start(root, spec{Label: "leaf", Exe: "kid", Mode: "leaf"}, nil, nil); err != nil {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	if s.Mode == "leaf" {
		end = time.After(20 * time.Second)
	}
	for {
		select {
		case <-turn:
			s.Mode, s.Label = "ignoreterm", "after"
			b, _ := json.Marshal(s)
			p := filepath.Join(root, "other")
			os.Setenv(envSpec, string(b))
			_ = syscall.Exec(p, []string{p}, os.Environ())
			return
		case <-end:
			return
		case <-time.After(10 * time.Millisecond):
		}
		if s.Mode == "execs" {
			if _, err := os.Stat(filepath.Join(root, "exec")); err == nil {
				s.Mode, s.Label = "", "after"
				b, _ := json.Marshal(s)
				p := filepath.Join(root, "other")
				os.Setenv(envSpec, string(b))
				_ = syscall.Exec(p, []string{p}, os.Environ())
				return
			}
		}
		if s.Mode == "leaves" {
			if _, err := os.Stat(filepath.Join(root, "leave")); err == nil {
				return
			}
		}
	}
}

// world is one test: its folder, the processes it started and a log with the
// session s1 at work in the folder of the helpers.
type world struct {
	t    *testing.T
	root string
	st   *store.Store

	mu   sync.Mutex
	reg  map[int]int64
	cmds []*exec.Cmd
}

func newWorld(t *testing.T) *world {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	w := &world{t: t, root: root, reg: map[int]int64{}}
	if err := os.Mkdir(filepath.Join(root, "work"), 0o700); err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(root, "home")
	w.st, err = store.Open(filepath.Join(home, "support", "agentlog"), store.Options{Home: home})
	if err == nil {
		err = w.st.SetSetting(true, store.KeepEverything)
	}
	if err != nil {
		t.Fatal(err)
	}
	w.session("s1")
	t.Cleanup(w.end)
	return w
}

// session writes a session at work in the folder of the helpers.
func (w *world) session(id string) { w.sessionAt(id, time.Now()) }

// sessionAt writes a session whose last line is at that time.
func (w *world) sessionAt(id string, at time.Time) {
	w.t.Helper()
	b, err := json.Marshal(map[string]any{"type": "assistant", "sessionId": id, "cwd": filepath.Join(w.root, "work"),
		"version": "2.0.0", "timestamp": at.UTC().Format("2006-01-02T15:04:05.000Z"), "uuid": "u" + id,
		"message": map[string]any{"role": "assistant", "content": []any{map[string]any{"type": "tool_use",
			"id": "c" + id, "name": "Bash", "input": map[string]any{"command": "make"}}}}})
	if err != nil {
		w.t.Fatal(err)
	}
	p := filepath.Join(w.root, "home", ".claude", "projects", "-p", id+".jsonl")
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		w.t.Fatal(err)
	}
	if err := os.WriteFile(p, append(b, '\n'), 0o600); err != nil {
		w.t.Fatal(err)
	}
	if _, err := w.st.Collect(context.Background()); err != nil {
		w.t.Fatal(err)
	}
}

// copyExe puts a copy of the test binary at rel: a link would keep the name of
// the test binary.
func (w *world) copyExe(rel string) {
	p := filepath.Join(w.root, rel)
	if _, err := os.Stat(p); err == nil {
		return
	}
	in, err := os.Open(os.Args[0])
	if err != nil {
		w.t.Fatal(err)
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		w.t.Fatal(err)
	}
	out, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o700)
	if err != nil {
		w.t.Fatal(err)
	}
	_, err = io.Copy(out, in)
	if c := out.Close(); err != nil || c != nil {
		w.t.Fatal(errors.Join(err, c))
	}
}

func (w *world) exes(s spec) int {
	w.copyExe(s.Exe)
	n := 1
	for _, k := range s.Kids {
		n += w.exes(k)
	}
	return n
}

func startOf(pid int) (int64, bool) {
	kp, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil || int(kp.Proc.P_pid) != pid {
		return 0, false
	}
	return int64(kp.Proc.P_starttime.Sec)*1e9 + int64(kp.Proc.P_starttime.Usec)*1e3, true
}

func (w *world) register(pid int, start int64) {
	w.reg[pid] = start
	AllowForTest(pid, start)
}

// run starts a tree and gives the pid of each label.
func (w *world) run(s spec) map[string]int {
	w.t.Helper()
	// Its own session, so that no terminal of the person is in the picture.
	return w.runWith(s, &syscall.SysProcAttr{Setsid: true}, nil)
}

func (w *world) runWith(s spec, attr *syscall.SysProcAttr, tty *os.File) map[string]int {
	w.t.Helper()
	want := w.exes(s)
	if s.Mode == "forker" {
		w.copyExe("kid")
	}
	before := len(w.pids())
	cmd, err := start(w.root, s, attr, tty)
	if err != nil {
		w.t.Fatal(err)
	}
	at, ok := startOf(cmd.Process.Pid)
	if !ok {
		w.t.Fatal("the helper is gone")
	}
	w.mu.Lock()
	w.register(cmd.Process.Pid, at)
	w.cmds = append(w.cmds, cmd)
	w.mu.Unlock()
	for until := time.Now().Add(20 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		lines := w.pids()
		n, out := 0, map[string]int{}
		for _, l := range lines[before:] {
			if l.label != "leaf" {
				out[l.label] = l.pid
				n++
			}
		}
		if n >= want {
			w.rows()
			return out
		}
		if time.Now().After(until) {
			w.t.Fatalf("the helpers did not start: %v", out)
		}
	}
}

type pidLine struct {
	label string
	pid   int
}

func (w *world) pids() []pidLine {
	b, _ := os.ReadFile(filepath.Join(w.root, "pids"))
	var out []pidLine
	for _, l := range strings.Split(string(b), "\n") {
		label, n, ok := strings.Cut(l, " ")
		if pid, err := strconv.Atoi(n); ok && err == nil {
			out = append(out, pidLine{label, pid})
		}
	}
	return out
}

// rows is the list of processes, filtered to those of this test: the ones it
// started and what those started, seen while the parent lived.
func (w *world) rows() ([]procs.Row, error) {
	all, err := procs.Table()
	if err != nil {
		return nil, err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	by := map[int]procs.Row{}
	for _, r := range all {
		by[r.PID] = r
	}
	for grew := true; grew; {
		grew = false
		for _, r := range all {
			up, ok := by[r.PPID]
			if s, have := w.reg[r.PID]; have && s == r.Start {
				continue
			}
			if at, mine := w.reg[r.PPID]; ok && mine && at == up.Start && r.Start >= up.Start {
				w.register(r.PID, r.Start)
				grew = true
			}
		}
	}
	var out []procs.Row
	for _, r := range all {
		if s, ok := w.reg[r.PID]; ok && s == r.Start {
			out = append(out, r)
		}
	}
	return out, nil
}

func (w *world) row(pid int) (procs.Row, bool) {
	rows, err := w.rows()
	if err != nil {
		w.t.Fatal(err)
	}
	for _, r := range rows {
		if r.PID == pid && !r.Zombie {
			return r, true
		}
	}
	return procs.Row{}, false
}

func (w *world) stopped(pid int) bool {
	r, ok := w.row(pid)
	return ok && r.Stopped
}

// signalOwn signals a process that this test registered, and only that one.
func (w *world) signalOwn(pid int, sig syscall.Signal) {
	w.mu.Lock()
	at, ok := w.reg[pid]
	w.mu.Unlock()
	if now, alive := startOf(pid); ok && alive && now == at && pid > 1 {
		_ = syscall.Kill(pid, sig)
	}
}

func (w *world) end() {
	// Freeze first, so that none starts another while they are collected.
	for n := -1; ; {
		w.mu.Lock()
		var pids []int
		for pid := range w.reg {
			pids = append(pids, pid)
		}
		w.mu.Unlock()
		if len(pids) == n {
			for _, pid := range pids {
				w.signalOwn(pid, syscall.SIGKILL)
			}
			break
		}
		n = len(pids)
		for _, pid := range pids {
			w.signalOwn(pid, syscall.SIGSTOP)
		}
		time.Sleep(20 * time.Millisecond)
		_, _ = w.rows()
	}
	for _, c := range w.cmds {
		_ = c.Wait()
	}
}

func (w *world) system() System {
	sys := Mac()
	// Preen is an invented process with no parent; every other one is read.
	sys.Self = 1 << 30
	sys.Parent = func(pid int) (int, int64, error) {
		if pid == 1<<30 {
			return 1, 0, nil
		}
		return procs.Parent(pid)
	}
	sys.Reads.Table = w.rows
	sys.Reads.Conns = func([]int) ([]netmon.Conn, error) { return nil, nil }
	return sys
}

func (w *world) control() *Controller { return &Controller{Store: w.st, Sys: w.system()} }

// watching is a controller whose watcher has seen what runs now.
func (w *world) watching() *Controller {
	c := w.control()
	c.Watch = seen.New(c.Sys.Reads)
	if err := c.Watch.Refresh(time.Now()); err != nil {
		w.t.Fatal(err)
	}
	return c
}

var key = Key{"Claude Code", "s1"}

type sent struct {
	pid int
	sig unix.Signal
}

// signals records every signal and lets it go on to the seam. before runs
// ahead of each.
func signals(t *testing.T, before func(sent)) func() []sent {
	var mu sync.Mutex
	var got []sent
	t.Cleanup(HookSignalsForTest(func(pid int, _ int64, sig unix.Signal) (bool, error) {
		mu.Lock()
		got = append(got, sent{pid, sig})
		mu.Unlock()
		if before != nil {
			before(sent{pid, sig})
		}
		return false, nil
	}))
	return func() []sent {
		mu.Lock()
		defer mu.Unlock()
		return append([]sent{}, got...)
	}
}
