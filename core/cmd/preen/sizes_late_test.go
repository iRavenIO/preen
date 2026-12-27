//go:build preentest

package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/plan"
	"github.com/iRavenIO/preen/core/scanner"
)

// answer types a line, and runs once before the first byte is read: the
// question has been shown by then.
type answer struct {
	r      io.Reader
	before func()
}

func (a *answer) Read(p []byte) (int, error) {
	if a.before != nil {
		a.before()
		a.before = nil
	}
	return a.r.Read(p)
}

// A file put in while the question waits: the folder stays.
func TestCleanFolderThatGrewUnderTheQuestionStays(t *testing.T) {
	home := fakeHome(t)
	old := filepath.Join(home, "Work", "old")
	put(t, filepath.Join(old, "a.bin"), 30)
	resolved, err := filepath.EvalSymlinks(old)
	if err != nil {
		t.Fatal(err)
	}
	var st unix.Stat_t
	if err := unix.Lstat(resolved, &st); err != nil {
		t.Fatal(err)
	}
	in := &answer{r: strings.NewReader("old\n"), before: func() { put(t, filepath.Join(old, "new.bin"), 5) }}
	r := runCmd(t, opts{terminal: true, reader: in, flush: func(io.Reader) {}}, "clean", "files", "--item", scanner.NodeID(resolved, uint64(uint32(st.Dev)), st.Ino), "--apply")
	if in.before != nil || !strings.Contains(r.stdout+r.err, plan.ChangedWhileAsked) {
		t.Fatalf("exit %d\n%s%s", r.code, r.stdout, r.err)
	}
	if _, err := os.Stat(filepath.Join(old, "new.bin")); err != nil {
		t.Fatal(err)
	}
}
