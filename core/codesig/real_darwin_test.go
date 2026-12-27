//go:build darwin

package codesig

import (
	"os"
	"path/filepath"
	"testing"
)

// The real framework, on programs every Mac has. No codesign is run and no
// installed app is read.
func TestRealCallsOnASystemProgram(t *testing.T) {
	f, err := New().Program("/bin/ls")
	if err != nil {
		t.Fatal(err)
	}
	if f.Kind != Apple || !f.Valid {
		t.Fatalf("/bin/ls: %v", f)
	}
	if f.Identifier == "" || f.CDHash == "" {
		t.Errorf("no identifier or hash: %v", f)
	}
	t.Logf("/bin/ls: %v", f)
}

// The Go tool signs the test program ad hoc on Apple silicon.
func TestRealCallsOnThisTestProgram(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Skip(err)
	}
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		t.Skip(err)
	}
	f, err := New().Program(exe)
	if err != nil {
		t.Fatal(err)
	}
	if f.Kind != AdHoc && f.Kind != Unsigned {
		t.Errorf("test program: %v", f)
	}
}

func TestRealCallOnAFileThatIsNotCode(t *testing.T) {
	p := tmp(t) + "/text"
	if err := os.WriteFile(p, []byte("hello\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := New().Program(p)
	t.Logf("text file: %v %v", f, err)
	if err == nil && f.Valid {
		t.Errorf("a text file is valid: %v", f)
	}
}
