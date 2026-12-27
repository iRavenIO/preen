//go:build preentest

package datafile

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSlotSafeRefusesAFolderOfAnotherOwner(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	slot := filepath.Join(base, "slot")
	if err := os.Mkdir(slot, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := SlotSafe(slot); err != nil {
		t.Fatalf("a safe slot: %v", err)
	}
	defer SetEuidForTest(uint32(os.Geteuid()) + 1)()
	if err := SlotSafe(slot); err == nil {
		t.Fatal("a folder of another owner was safe")
	}
}
