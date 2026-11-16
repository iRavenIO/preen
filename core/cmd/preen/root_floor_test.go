//go:build preentest

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gitlab.com/koushamad/preen/core/helper/floor"
	rootengine "gitlab.com/koushamad/preen/core/root"
)

// rootLogOf opens root's log place of the fake system, as the command does, and
// returns its folder.
func rootLogOf(t *testing.T) string {
	t.Helper()
	t.Cleanup(rootengine.SetEffectiveUIDForTest(0))
	dir, err := openRootLogDir()
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

// Mutation caught: the command forgets the floor without root, or in a dry run.
func TestForgetHelperFloorNeedsSudo(t *testing.T) {
	rootWorld(t)
	dir := rootLogOf(t)
	if _, err := floor.Apply(dir, 700); err != nil {
		t.Fatal(err)
	}
	r := runCmd(t, opts{}, "root", "forget-helper-floor")
	if r.code != exitUsage || !strings.Contains(r.err, "sudo preen root forget-helper-floor") || !strings.Contains(r.err, "nothing was done") {
		t.Errorf("code %d stderr %q", r.code, r.err)
	}
	r = runCmd(t, opts{}, "root", "forget-helper-floor", "--dry-run")
	if r.code != exitOK || !strings.Contains(r.stdout, "Dry run") || !strings.Contains(r.stdout, "Nothing was changed") {
		t.Errorf("dry run: code %d out %q err %q", r.code, r.stdout, r.err)
	}
	if got, err := floor.Of(dir); err != nil || got != 700 {
		t.Errorf("the floor is %d (%v), want 700", got, err)
	}
}

func TestForgetHelperFloorRemovesIt(t *testing.T) {
	rootWorld(t)
	dir := rootLogOf(t)
	if _, err := floor.Apply(dir, 700); err != nil {
		t.Fatal(err)
	}
	r := runCmd(t, opts{root: true}, "root", "forget-helper-floor")
	if r.code != exitOK || !strings.Contains(r.stdout, "Removed the floor file (build 00000700)") {
		t.Errorf("code %d out %q err %q", r.code, r.stdout, r.err)
	}
	if _, err := os.Lstat(filepath.Join(dir, floor.File)); !os.IsNotExist(err) {
		t.Errorf("the file is still there: %v", err)
	}
	// Again: there is none, and that is said, not an error.
	r = runCmd(t, opts{root: true}, "root", "forget-helper-floor")
	if r.code != exitOK || !strings.Contains(r.stdout, "There was no floor file") {
		t.Errorf("second run: code %d out %q err %q", r.code, r.stdout, r.err)
	}
	// An older helper may now make its own floor.
	if st, err := floor.Apply(dir, 10); err != nil || st.Older {
		t.Errorf("after forgetting: %+v %v", st, err)
	}
}

// A floor file that cannot be trusted is not removed, and the command fails
// with the reason.
func TestForgetHelperFloorRefusesAFileItCannotTrust(t *testing.T) {
	rootWorld(t)
	dir := rootLogOf(t)
	p := filepath.Join(dir, floor.File)
	if err := os.WriteFile(p, []byte("00000001\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	os.Chmod(p, 0o644)
	r := runCmd(t, opts{root: true}, "root", "forget-helper-floor")
	if r.code == exitOK || !strings.Contains(r.err, "was not removed") {
		t.Errorf("code %d out %q err %q", r.code, r.stdout, r.err)
	}
	if _, err := os.Lstat(p); err != nil {
		t.Errorf("the file was removed: %v", err)
	}
}

// With root claimed but no root log place, nothing is done and it says so.
func TestForgetHelperFloorWithNoLogFolder(t *testing.T) {
	rootWorld(t)
	t.Cleanup(rootengine.SetEffectiveUIDForTest(501))
	r := runCmd(t, opts{root: true}, "root", "forget-helper-floor")
	if r.code == exitOK || !strings.Contains(r.err, "nothing was done") {
		t.Errorf("code %d out %q err %q", r.code, r.stdout, r.err)
	}
}
