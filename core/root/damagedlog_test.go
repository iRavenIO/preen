//go:build preentest

package root

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iRavenIO/preen/core/records"
)

func damageLog(t *testing.T, st *records.Store) {
	t.Helper()
	f, err := os.OpenFile(filepath.Join(st.Dir(), "operations.jsonl"), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString("not a record\n"); err != nil {
		t.Fatal(err)
	}
}

// A damaged line of root's log hides no move, and the list says it may be
// incomplete.
func TestListMovesAndReconcileWithADamagedLog(t *testing.T) {
	mw := newMWorld(t)
	id := strings.Repeat("b", 32)
	if err := mw.store.AppendRoot(records.RootRecord{Action: ActionMove, ID: id, State: records.RootAsked, Person: mw.uid, Path: "/Library/Caches/x"}); err != nil {
		t.Fatal(err)
	}
	damageLog(t, mw.store.Store)
	n, err := Reconcile(mw.store.Store)
	if err != nil || n != 1 {
		t.Fatalf("reconcile: %d %v", n, err)
	}
	list, err := ListMoves(mw.store.Store, personOf(t))
	if err != nil || len(list) != 1 || !strings.Contains(list[0].Detail, damagedNote) {
		t.Fatalf("%v %+v", err, list)
	}
}

// Restore goes by what was read and by what is on the disk: with the lines of
// an earlier Restore lost, the taken place still refuses a second one.
func TestRestoreWithADamagedLog(t *testing.T) {
	mw := newMWorld(t)
	_, res := mw.movedFolder()
	damageLog(t, mw.store.Store)
	got, err := mw.restore(res.ID)
	if err != nil || got.State != StateDone || !strings.Contains(got.Detail, damagedNote) {
		t.Fatalf("%v %+v", err, got)
	}
	log := filepath.Join(mw.store.Dir(), "operations.jsonl")
	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	var kept []string
	for _, ln := range strings.SplitAfter(string(data), "\n") {
		if !strings.Contains(ln, `"action":"`+ActionRestore+`"`) {
			kept = append(kept, ln)
		}
	}
	if err := os.WriteFile(log, []byte(strings.Join(kept, "")), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err = mw.restore(res.ID)
	if err == nil || got.State != StateRefused || got.Reason != ReasonPlaceTaken {
		t.Fatalf("a second Restore: %v %+v", err, got)
	}
}
