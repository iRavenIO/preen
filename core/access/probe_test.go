//go:build preentest

package access

import (
	"os"
	"path/filepath"
	"testing"

	"gitlab.com/koushamad/preen/core/paths"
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
