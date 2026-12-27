//go:build preentest

package act

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/protect/scan"
)

// quarantined puts one 0755 file into the quarantine and returns the file's
// place, the entry id and the path of the part inside the entry.
func quarantined(t *testing.T, e *env) (string, string, string) {
	t.Helper()
	f := e.write("Downloads/evil", 0o755, "payload")
	e.run(e.plan(Options{}, finding("f1", f, scan.GroupMalware)), true)
	id := e.entries()[0].ID
	item := filepath.Join(quarantineRootOf(e.home), id, slotItem)
	if mode(t, item)&0o111 != 0 || !hasAttr(item) {
		t.Fatal("the part was not stripped and marked")
	}
	return f, id, item
}

func swapRestoreRename(t *testing.T, f func(efd int, from string, pfd int, to string) error) {
	t.Helper()
	prev := restoreRename
	restoreRename = f
	t.Cleanup(func() { restoreRename = prev })
}

func TestRestoreSetsModesBeforeTheMove(t *testing.T) {
	e := newEnv(t)
	f, id, item := quarantined(t, e)
	seen := false
	swapRestoreRename(t, func(efd int, from string, pfd int, to string) error {
		seen = true
		if m := mode(t, item); m != 0o755 {
			t.Errorf("mode at the move = %o", m)
		}
		if hasAttr(item) {
			t.Error("the mark was still on at the move")
		}
		return renameExcl(efd, from, pfd, to)
	})
	res, err := Restore(e.home, id, true)
	if err != nil || !res.Done || !seen {
		t.Fatalf("%+v %v seen=%v", res, err, seen)
	}
	if mode(t, f) != 0o755 || hasAttr(f) {
		t.Error("the restored file is not as it was")
	}
}

func TestRestoreNeverChangesModesByNameAfterTheMove(t *testing.T) {
	e := newEnv(t)
	f, id, _ := quarantined(t, e)
	victim := e.write("victim", 0o600, "root's file")
	swapRestoreRename(t, func(efd int, from string, pfd int, to string) error {
		if err := renameExcl(efd, from, pfd, to); err != nil {
			return err
		}
		// Another user swaps a hard link to a file of the helper's in.
		if err := os.Remove(f); err != nil {
			t.Error(err)
		}
		if err := os.Link(victim, f); err != nil {
			t.Error(err)
		}
		return nil
	})
	Restore(e.home, id, true)
	if m := mode(t, victim); m != 0o600 {
		t.Fatalf("the victim's mode changed to %o", m)
	}
	if hasAttr(victim) {
		t.Fatal("the victim got an attribute change")
	}
}

func TestRestoreThatCannotMoveStripsTheModesAgain(t *testing.T) {
	e := newEnv(t)
	f, id, item := quarantined(t, e)
	swapRestoreRename(t, func(efd int, from string, pfd int, to string) error {
		if err := os.WriteFile(f, []byte("taken"), 0o644); err != nil {
			t.Error(err)
		}
		return renameExcl(efd, from, pfd, to)
	})
	res, _ := Restore(e.home, id, true)
	if res.Done || res.Reason != string(ReasonChanged) || !strings.Contains(res.Line, f) {
		t.Fatalf("%+v", res)
	}
	if strings.Contains(res.Line, "could not be set back") {
		t.Fatalf("the undo failed: %s", res.Line)
	}
	if m := mode(t, item); m&0o111 != 0 {
		t.Errorf("the part keeps %o in the entry", m)
	}
	if !hasAttr(item) {
		t.Error("the part lost its mark")
	}
	if b, _ := os.ReadFile(f); string(b) != "taken" {
		t.Error("the taken name was overwritten")
	}
	if len(e.entries()) != 1 {
		t.Error("the entry is gone")
	}
}

func TestRestoreDryRunChangesNoModes(t *testing.T) {
	e := newEnv(t)
	_, id, item := quarantined(t, e)
	swapRestoreRename(t, func(int, string, int, string) error {
		t.Error("a dry run moved something")
		return unix.EPERM
	})
	if _, err := Restore(e.home, id, false); err != nil {
		t.Fatal(err)
	}
	if m := mode(t, item); m&0o111 != 0 {
		t.Errorf("mode after a dry run = %o", m)
	}
	if !hasAttr(item) {
		t.Error("the mark was removed by a dry run")
	}
}

func TestRestoreDryRunReplyShape(t *testing.T) {
	e := newEnv(t)
	f, id, _ := quarantined(t, e)
	res, err := Restore(e.home, id, false)
	if err != nil {
		t.Fatal(err)
	}
	if res.Done || res.Reason != "" || len(res.Restored) != 1 || res.Restored[0] != f || len(res.Left) != 0 {
		t.Fatalf("%+v", res)
	}
}

func TestRestoreThatCannotMoveMarksEveryFileAgain(t *testing.T) {
	e := newEnv(t)
	a := e.write("Downloads/pkg/a", 0o755, "one")
	b := e.write("Downloads/pkg/sub/b", 0o700, "two")
	dir := filepath.Dir(a)
	e.run(e.plan(Options{}, finding("f1", dir, scan.GroupMalware)), true)
	id := e.entries()[0].ID
	item := filepath.Join(quarantineRootOf(e.home), id, slotItem)
	files := []string{filepath.Join(item, "a"), filepath.Join(item, "sub", "b")}
	check := func(when string) {
		t.Helper()
		for _, f := range files {
			if !hasAttr(f) {
				t.Errorf("%s: %s has no mark", when, f)
			}
			if m := mode(t, f); m&0o111 != 0 {
				t.Errorf("%s: %s has mode %o", when, f, m)
			}
		}
	}
	check("after the quarantine")
	taken := true
	swapRestoreRename(t, func(efd int, from string, pfd int, to string) error {
		if taken {
			return unix.EEXIST
		}
		return renameExcl(efd, from, pfd, to)
	})
	res, _ := Restore(e.home, id, true)
	if res.Done || strings.Contains(res.Line, "could not be set back") {
		t.Fatalf("%+v", res)
	}
	check("after the failed restore")
	taken = false
	res, err := Restore(e.home, id, true)
	if err != nil || !res.Done || strings.Contains(res.Line, "could not") {
		t.Fatalf("second restore: %+v %v", res, err)
	}
	if mode(t, a) != 0o755 || mode(t, b) != 0o700 || hasAttr(a) || hasAttr(b) {
		t.Error("the restored files are not as they were")
	}
}
