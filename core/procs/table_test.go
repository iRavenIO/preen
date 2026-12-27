package procs

import (
	"bytes"
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

const (
	helperEnv = "PREEN_TABLE_HELPER"
	secret    = "preen-invented-secret-4711"
	secretEnv = "PREEN_TEST_SECRET=" + secret
)

// tableHelper makes the test binary a child that only waits. "rewrite" first
// writes a title over its own argument area and on into the environment, as
// setproctitle does.
func tableHelper() bool {
	mode := os.Getenv(helperEnv)
	if mode == "" {
		return false
	}
	if mode == "rewrite" {
		start := unsafe.StringData(os.Args[0])
		last := os.Args[len(os.Args)-1]
		n := int(uintptr(unsafe.Pointer(unsafe.StringData(last)))-uintptr(unsafe.Pointer(start))) + len(last) + 1
		area := unsafe.Slice(start, n+8)
		clear(area)
		copy(area, "invented title")
	}
	os.Stdout.WriteString(ready)
	time.Sleep(10 * time.Minute)
	return true
}

// child starts the program bin with exactly argv and waits until it runs.
func child(t *testing.T, bin, mode, dir string, argv []string) (int, int64) {
	t.Helper()
	cmd := &exec.Cmd{Path: bin, Args: argv, Dir: dir, Env: []string{helperEnv + "=" + mode, secretEnv}}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	got := make([]byte, len(ready))
	if _, err := out.Read(got); err != nil {
		t.Fatal(err)
	}
	r, err := lookRow(cmd.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}
	return r.PID, r.Start
}

func self(t *testing.T) string {
	t.Helper()
	p, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func noSecret(t *testing.T, p Program) {
	t.Helper()
	for _, s := range append(slices.Clone(p.Args), p.Path) {
		if strings.Contains(s, secret) || strings.Contains(s, "PREEN_TEST_SECRET") || strings.Contains(s, helperEnv) {
			t.Fatal("an environment entry came out of Args")
		}
	}
}

func TestArgsNeverHoldTheEnvironment(t *testing.T) {
	bin := self(t)
	cases := [][]string{
		{"invented", "one", "two words", "", "last"},
		{"invented"},
		{""},
		{"", "after-an-empty-name"},
		{},
	}
	for _, argv := range cases {
		// Every length of the path up to a full step of the alignment.
		for extra := range 8 {
			link := filepath.Join(t.TempDir(), "p"+strings.Repeat("x", extra))
			if err := os.Symlink(bin, link); err != nil {
				t.Fatal(err)
			}
			pid, start := child(t, link, "sleep", "", argv)
			p, err := Args(pid, start)
			if err != nil {
				t.Fatalf("%q: %v", argv, err)
			}
			noSecret(t, p)
			// exec.Cmd replaces an empty list by the path.
			want := argv
			if len(argv) == 0 {
				want = []string{link}
			}
			if !slices.Equal(p.Args, want) || p.Path != link || p.Cut {
				t.Fatalf("got %q %q %v, want %q", p.Path, p.Args, p.Cut, want)
			}
		}
	}
	t.Run("no arguments at all", func(t *testing.T) {
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		defer r.Close()
		pid, err := syscall.ForkExec(bin, []string{}, &syscall.ProcAttr{
			Env: []string{helperEnv + "=sleep", secretEnv}, Files: []uintptr{0, w.Fd(), 2},
		})
		w.Close()
		if err != nil {
			t.Skipf("the system starts no program without arguments: %v", err)
		}
		defer func() {
			syscall.Kill(pid, syscall.SIGKILL)
			syscall.Wait4(pid, nil, 0, nil)
		}()
		if _, err := r.Read(make([]byte, len(ready))); err != nil {
			t.Skipf("the program did not run without arguments: %v", err)
		}
		row, err := lookRow(pid)
		if err != nil {
			t.Fatal(err)
		}
		p, err := Args(pid, row.Start)
		if err != nil {
			t.Fatal(err)
		}
		noSecret(t, p)
		if len(p.Args) != 0 {
			t.Fatalf("got %d arguments, want none", len(p.Args))
		}
	})
	t.Run("rewritten", func(t *testing.T) {
		pid, start := child(t, bin, "rewrite", "", []string{"invented", "a", "b", "c", "d", "e"})
		p, err := Args(pid, start)
		if err != nil {
			t.Fatal(err)
		}
		noSecret(t, p)
		if len(p.Args) == 0 || p.Args[0] != "invented title" || !p.Cut {
			t.Fatalf("got %q %v", p.Args, p.Cut)
		}
	})
}

// answer builds a KERN_PROCARGS2 answer.
func answer(argc int32, path, strs string) []byte {
	b := binary.LittleEndian.AppendUint32(nil, uint32(argc))
	b = append(b, path...)
	b = append(b, make([]byte, ((len(path)+1+7)&^7)-len(path))...)
	return append(b, strs...)
}

func TestArgsHostileBuffers(t *testing.T) {
	const env = "PREEN_TEST_SECRET=x\x00"
	long := strings.Repeat("k", maxArgBytes+100)
	for _, c := range []struct {
		name string
		in   []byte
		args []string
		cut  bool
		fail bool
	}{
		{name: "plain", in: answer(2, "/p", "a\x00b\x00"+env), args: []string{"a", "b"}},
		{name: "negative", in: answer(-1, "/p", "a\x00"+env), cut: true},
		{name: "zero", in: answer(0, "/p", env)},
		{name: "huge", in: answer(1<<30, "/p", "a\x00"+env), cut: true},
		{name: "more than there are", in: answer(3, "/p", "a\x00b\x00"), cut: true},
		{name: "cut in an argument", in: answer(2, "/p", "a\x00bb"), cut: true},
		{name: "no end", in: answer(1, "/p", "a"), cut: true},
		{name: "empty area", in: answer(1, "/p", ""), cut: true},
		{name: "empty name", in: answer(1, "/p", "\x00"+env), args: []string{""}},
		{name: "not utf-8", in: answer(1, "/p", "\xff\xfe\x00"+env), args: []string{"\xff\xfe"}},
		{name: "rewritten", in: answer(5, "/p", "title\x00\x00\x00\x00ret=x\x00"), args: []string{"title"}, cut: true},
		{name: "long", in: answer(2, "/p", long+"\x00b\x00"+env), args: []string{long[:maxArgBytes]}, cut: true},
		{name: "nothing", in: nil, fail: true},
		{name: "count only", in: []byte{1, 0, 0, 0}, fail: true},
		{name: "path without end", in: append([]byte{1, 0, 0, 0}, "/p"...), fail: true},
		{name: "no padding", in: append([]byte{1, 0, 0, 0}, "/p\x00a\x00bcdefgh\x00"...), fail: true},
	} {
		p, err := parseArgs(c.in)
		if c.fail {
			if err == nil {
				t.Errorf("%s: no error", c.name)
			}
			continue
		}
		if err != nil || !slices.Equal(p.Args, c.args) || p.Cut != c.cut {
			t.Errorf("%s: %d args, first %.20q, cut %v, %v", c.name, len(p.Args), p.Args, p.Cut, err)
		}
	}
}

func FuzzParseArgs(f *testing.F) {
	f.Add(answer(2, "/p", "a\x00b\x00E=1\x00"))
	f.Add(answer(-5, "/path/longer", "\x00\x00\x00"))
	f.Fuzz(func(t *testing.T, b []byte) {
		p, err := parseArgs(b)
		if err != nil {
			return
		}
		argc := int(int32(binary.LittleEndian.Uint32(b)))
		if len(p.Args) > max(argc, 0) {
			t.Fatalf("%d arguments for a count of %d", len(p.Args), argc)
		}
		total := 0
		for _, a := range p.Args {
			total += len(a)
		}
		if total > maxArgBytes {
			t.Fatal("more than the limit")
		}
	})
}

func TestArgsBufferIsWiped(t *testing.T) {
	pid, start := child(t, self(t), "sleep", "", []string{"invented"})
	old := readProcArgs
	t.Cleanup(func() { readProcArgs = old })
	for name, read := range map[string]func(int, []byte) (int, error){
		"good": old,
		"bad form": func(_ int, b []byte) (int, error) {
			return copy(b, "\x01\x00\x00\x00"+secretEnv), nil
		},
		"error after writing": func(_ int, b []byte) (int, error) {
			copy(b, secretEnv)
			return 0, syscall.EIO
		},
	} {
		var held []byte
		readProcArgs = func(pid int, b []byte) (int, error) {
			held = b
			return read(pid, b)
		}
		_, err := Args(pid, start)
		if (err == nil) != (name == "good") {
			t.Fatalf("%s: %v", name, err)
		}
		if err != nil && strings.Contains(err.Error(), secret) {
			t.Fatalf("%s: the error holds the buffer", name)
		}
		if len(held) == 0 || len(bytes.Trim(held, "\x00")) != 0 {
			t.Fatalf("%s: the buffer is not wiped", name)
		}
	}
}

func TestArgsOfAnotherStartAreRefused(t *testing.T) {
	pid, start := child(t, self(t), "sleep", "", []string{"invented"})
	if _, err := Args(pid, start+1000); err == nil {
		t.Fatal("arguments of another start")
	}
	if _, err := Folder(pid, start+1000); err == nil {
		t.Fatal("folder of another start")
	}
	if _, err := Path(pid, start+1000); err == nil {
		t.Fatal("path of another start")
	}
	// The number is used again while the arguments are read.
	old, oldRead := lookRow, readProcArgs
	t.Cleanup(func() { lookRow, readProcArgs = old, oldRead })
	read := false
	readProcArgs = func(pid int, b []byte) (int, error) { read = true; return oldRead(pid, b) }
	lookRow = func(pid int) (Row, error) {
		r, err := old(pid)
		if read {
			r.Start++
		}
		return r, err
	}
	if p, err := Args(pid, start); err == nil || p.Args != nil {
		t.Fatal("arguments of a number that was used again")
	}
	lookRow = old
	// Process 1 is another user's.
	if _, err := Args(1, 0); err == nil {
		t.Fatal("read a process of another user")
	}
}

func TestTableHasMyChild(t *testing.T) {
	pid, start := child(t, self(t), "sleep", "", []string{"invented"})
	rows, err := Table()
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if r.PID == 1 {
			t.Fatal("a process of another user is in the table")
		}
		if r.PID == pid {
			if r.PPID != os.Getpid() || r.Start != start || r.Zombie || r.Name == "" {
				t.Fatalf("row %+v", r)
			}
			path, err := Path(pid, start)
			want, _ := filepath.EvalSymlinks(self(t))
			if err != nil || path != want {
				t.Fatalf("path %q %v, want %q", path, err, want)
			}
			return
		}
	}
	t.Fatal("the child is not in the table")
}

func TestTableTime(t *testing.T) {
	var rows []Row
	const times = 20
	begin := time.Now()
	for range times {
		var err error
		if rows, err = Table(); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("Table: %d rows, %v each", len(rows), time.Since(begin)/times)
	begin = time.Now()
	for range 1000 {
		if _, err := Path(os.Getpid(), mustStart(t)); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("Path with its two checks: %v each", time.Since(begin)/1000)
}

func mustStart(t *testing.T) int64 {
	r, err := lookRow(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	return r.Start
}

func TestFolderOfMyChild(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	pid, start := child(t, self(t), "sleep", dir, []string{"invented"})
	got, err := Folder(pid, start)
	if err != nil || got != dir {
		t.Fatalf("folder %q %v, want %q", got, err, dir)
	}
}
