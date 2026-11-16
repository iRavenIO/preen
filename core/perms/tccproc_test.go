//go:build !preentest

package perms

import (
	"os"
	"path/filepath"
	"testing"
)

// These tests run the real libproc code on the test's own process and on no
// other: its open files, and the process list for its own entry.

func TestRealOpenFilesOfOwnProcess(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(dir, "held"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	files, err := realOpenFiles(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(dir, "held")
	for _, p := range files {
		if p == want {
			return
		}
	}
	t.Errorf("%s not among %d open files", want, len(files))
}

func TestRealProcessesHoldsOwnEntry(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if r, err := filepath.EvalSymlinks(exe); err == nil {
		exe = r
	}
	procs, err := realProcesses()
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range procs {
		if p.PID != os.Getpid() {
			continue
		}
		if p.UID != uint32(os.Getuid()) || p.PPID != os.Getppid() {
			t.Errorf("own entry: %+v", p)
		}
		if got, _ := filepath.EvalSymlinks(p.Path); got != exe {
			t.Errorf("path %q, want %q", got, exe)
		}
		return
	}
	t.Errorf("own pid not among %d processes", len(procs))
}
