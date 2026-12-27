//go:build preentest

package act

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/codesig"
	"github.com/iRavenIO/preen/core/paths"
	"github.com/iRavenIO/preen/core/protect/scan"
	"github.com/iRavenIO/preen/core/records"
)

// TestMain lets the test binary act as a harmless program of its own: it only
// sleeps. The tests start copies of it, so the only processes they ever stop
// are ones they started themselves.
func TestMain(m *testing.M) {
	switch os.Getenv("PREEN_ACT_HELPER") {
	case "sleep":
		fmt.Println("ready")
		time.Sleep(time.Minute)
		os.Exit(0)
	case "ignoreterm":
		signal.Ignore(syscall.SIGTERM)
		fmt.Println("ready")
		time.Sleep(time.Minute)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

type env struct {
	t    *testing.T
	home string
	log  *records.Store
}

func newEnv(t *testing.T) *env {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(paths.SetRootForTest(home))
	t.Cleanup(SetSignerForTest(func(string) (codesig.Facts, error) {
		return codesig.FactsForTest(codesig.DeveloperID, "x", "", "", "T"), nil
	}))
	if err := os.MkdirAll(filepath.Join(home, "Downloads"), 0o755); err != nil {
		t.Fatal(err)
	}
	log, err := records.Open(filepath.Join(home, "Library", "Application Support", "preen"))
	if err != nil {
		t.Fatal(err)
	}
	return &env{t: t, home: home, log: log}
}

func (e *env) write(rel string, mode os.FileMode, data string) string {
	e.t.Helper()
	p := filepath.Join(e.home, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		e.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(data), mode); err != nil {
		e.t.Fatal(err)
	}
	if err := os.Chmod(p, mode); err != nil {
		e.t.Fatal(err)
	}
	return p
}

// finding is what a scan records for path: the hash of the file as it is now, none for a folder.
func finding(id, path string, g scan.Group) scan.Finding {
	f := scan.Finding{ID: id, Path: path, Group: g, Family: "Fam", RuleID: "r1", Size: 10, SHA256: strings.Repeat("ab", 32)}
	if b, err := os.ReadFile(path); err == nil {
		f.SHA256 = sumOf(string(b))
	} else if fi, err := os.Stat(path); err == nil && fi.IsDir() {
		f.SHA256 = ""
	}
	f.Seen = seenAt(path)
	return f
}

// seenAt is what a scan notes of the object at path, zero when there is none.
func seenAt(path string) scan.Seen {
	var st unix.Stat_t
	if unix.Lstat(path, &st) != nil {
		return scan.Seen{}
	}
	return scan.SeenOf(&st)
}

func (e *env) plan(o Options, fs ...scan.Finding) *Plan {
	e.t.Helper()
	o.Home = e.home
	p, err := BuildPlan(scan.Result{Findings: fs}, o)
	if err != nil {
		e.t.Fatal(err)
	}
	return p
}

func (e *env) run(p *Plan, apply bool) []Result {
	e.t.Helper()
	rs, err := Execute(context.Background(), p, RunOptions{Apply: apply, Log: e.log})
	if err != nil {
		e.t.Fatal(err)
	}
	return rs
}

func (e *env) entries() []ListEntry {
	e.t.Helper()
	es, err := List(e.home)
	if err != nil {
		e.t.Fatal(err)
	}
	return es
}

func exists(p string) bool { _, err := os.Lstat(p); return err == nil }

func mode(t *testing.T, p string) os.FileMode {
	t.Helper()
	st, err := os.Lstat(p)
	if err != nil {
		t.Fatal(err)
	}
	return st.Mode().Perm()
}

func hasAttr(p string) bool {
	var buf [64]byte
	_, err := unix.Getxattr(p, quarantineAttr, buf[:])
	return err == nil
}

// logLines counts what the run log holds.
func (e *env) logged() (items []records.Record) {
	e.t.Helper()
	_ = e.log.ReadLog(func(r records.Record) error { items = append(items, r); return nil })
	return items
}

// spawn starts a copy of the test binary as a program named path.
type proc struct {
	cmd  *exec.Cmd
	path string
	done chan struct{}
}

func (e *env) spawn(rel, helper string) *proc {
	e.t.Helper()
	exe, err := os.Executable()
	if err != nil {
		e.t.Fatal(err)
	}
	src, err := os.Open(exe)
	if err != nil {
		e.t.Fatal(err)
	}
	defer src.Close()
	path := filepath.Join(e.home, rel)
	dst, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o755)
	if err != nil {
		e.t.Fatal(err)
	}
	if _, err := io.Copy(dst, src); err != nil {
		e.t.Fatal(err)
	}
	dst.Close()
	cmd := exec.Command(path)
	cmd.Env = append(os.Environ(), "PREEN_ACT_HELPER="+helper)
	out, err := cmd.StdoutPipe()
	if err != nil {
		e.t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		e.t.Fatal(err)
	}
	// The program says "ready" once its signal handling is set up.
	if line, _ := bufio.NewReader(out).ReadString('\n'); strings.TrimSpace(line) != "ready" {
		_ = cmd.Process.Kill()
		e.t.Fatal("the helper program did not start")
	}
	p := &proc{cmd: cmd, path: path, done: make(chan struct{})}
	var once sync.Once
	go func() { _ = cmd.Wait(); once.Do(func() { close(p.done) }) }()
	e.t.Cleanup(func() { _ = cmd.Process.Kill(); <-p.done })
	for i := 0; i < 200; i++ {
		if info, err := realLookup(cmd.Process.Pid, true); err == nil && info.Path == path {
			return p
		}
		time.Sleep(25 * time.Millisecond)
	}
	e.t.Fatal("the helper program did not start")
	return nil
}

func (p *proc) ended() bool {
	select {
	case <-p.done:
		return true
	case <-time.After(3 * time.Second):
		return false
	}
}

func (p *proc) alive() bool {
	select {
	case <-p.done:
		return false
	default:
		return true
	}
}

type codesigFacts = codesig.Facts

func appleFacts() codesig.Facts {
	return codesig.FactsForTest(codesig.Apple, "com.apple.x", "", "Apple", "")
}

func closeFd(fd int) { _ = unix.Close(fd) }
