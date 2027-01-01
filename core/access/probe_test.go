//go:build preentest

package access

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/iRavenIO/preen/core/paths"
)

func fakeHome(t *testing.T) string {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(paths.SetRootForTest(home))
	return home
}

func TestProbeFDA(t *testing.T) {
	home := fakeHome(t)
	if got := ProbeFDA(); got != FDAUnknown {
		t.Errorf("missing file: %q", got)
	}
	db := filepath.Join(home, "Library/Application Support/com.apple.TCC/TCC.db")
	if err := os.MkdirAll(filepath.Dir(db), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(db, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := ProbeFDA(); got != FDAGranted {
		t.Errorf("readable file: %q", got)
	}
	if err := os.Chmod(db, 0); err != nil {
		t.Fatal(err)
	}
	if os.Geteuid() != 0 {
		if got := ProbeFDA(); got != FDADenied {
			t.Errorf("unreadable file: %q", got)
		}
	}
}

// On macOS 27 the person's TCC database is not at its old path. Found on the
// reference Mac: Full Disk Access was given and the probe still said unknown,
// so the setup never ticked its first step. Another place that needs the same
// access decides then.
func TestProbeFDAWithoutTheOldDatabase(t *testing.T) {
	home := fakeHome(t)
	safari := filepath.Join(home, "Library/Safari")
	if err := os.MkdirAll(safari, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := ProbeFDA(); got != FDAGranted {
		t.Errorf("a readable Safari folder and no database: %q, want granted", got)
	}
	if os.Geteuid() == 0 {
		return
	}
	if err := os.Chmod(safari, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(safari, 0o755) })
	if got := ProbeFDA(); got != FDADenied {
		t.Errorf("a refused Safari folder and no database: %q, want denied", got)
	}
	// A refusal in one place does not hide access shown by another.
	mail := filepath.Join(home, "Library/Mail")
	if err := os.MkdirAll(mail, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := ProbeFDA(); got != FDAGranted {
		t.Errorf("one place refused, one readable: %q, want granted", got)
	}
}

func TestProbeLocation(t *testing.T) {
	home := fakeHome(t)
	if got := ProbeLocation(filepath.Join(home, "missing")); got != LocNotPresent {
		t.Errorf("missing: %q", got)
	}
	dir := filepath.Join(home, "d")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "f"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := ProbeLocation(dir); got != LocReadable {
		t.Errorf("readable: %q", got)
	}
	empty := filepath.Join(home, "empty")
	if err := os.Mkdir(empty, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := ProbeLocation(empty); got != LocReadable {
		t.Errorf("empty: %q", got)
	}
	if err := os.Chmod(dir, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o755) })
	if os.Geteuid() != 0 {
		if got := ProbeLocation(dir); got != LocNotReadable {
			t.Errorf("locked: %q", got)
		}
	}
}
