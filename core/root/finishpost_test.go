//go:build preentest

package root

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gitlab.com/koushamad/preen/core/records"
)

// finishStoppedAfterPost leaves a move whose Finish stored the post record and
// then could not write the outcome of the move.
func finishStoppedAfterPost(t *testing.T, mw *mworld) string {
	t.Helper()
	id, _ := crashedMove(t, mw)
	mw.store.mu.Lock()
	mw.store.failState = records.RootDone
	mw.store.mu.Unlock()
	mw.m.Finish(context.Background(), id, Options{})
	mw.store.mu.Lock()
	mw.store.failState = ""
	mw.store.mu.Unlock()
	if _, err := mw.store.GetRestore(id, "post"); err != nil {
		t.Fatalf("no post record after the first Finish: %v", err)
	}
	return id
}

// A post record that matches is reused: Finish ends as done and restorable,
// and Restore then works.
func TestFinishReusesAMatchingPostRecord(t *testing.T) {
	mw := newMWorld(t)
	id := finishStoppedAfterPost(t, mw)
	res, err := mw.m.Finish(context.Background(), id, Options{})
	if err != nil || res.State != StateDone || !res.Restorable {
		t.Fatalf("finish %+v %v", res, err)
	}
	if strings.Contains(res.Detail, "could not be stored") {
		t.Errorf("detail %q", res.Detail)
	}
	if _, err := mw.restore(id); err != nil {
		t.Fatalf("restore after the reuse: %v", err)
	}
}

// A post record that does not match is not reused: the move is finished but
// not restorable, as before.
func TestFinishRefusesAPostRecordThatDoesNotMatch(t *testing.T) {
	for _, bend := range []func(*postRecord){
		func(p *postRecord) { p.TrashName = "other" },
		func(p *postRecord) { p.ID = strings.Repeat("0", 32) },
		func(p *postRecord) { p.Entries[len(p.Entries)-1].Size += 1 },
		func(p *postRecord) { p.Entries = p.Entries[1:] },
		func(p *postRecord) { p.Entries[0].Path = "elsewhere" },
	} {
		mw := newMWorld(t)
		id := finishStoppedAfterPost(t, mw)
		file := filepath.Join(mw.store.Dir(), "restore", id+".post.json")
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		var p postRecord
		if err := json.Unmarshal(data, &p); err != nil {
			t.Fatal(err)
		}
		bend(&p)
		data, _ = json.Marshal(p)
		if err := os.WriteFile(file, data, 0o600); err != nil {
			t.Fatal(err)
		}
		res, err := mw.m.Finish(context.Background(), id, Options{})
		if err != nil || res.Restorable || !strings.Contains(res.Detail, "does not match") {
			t.Errorf("finish %+v %v", res, err)
		}
	}
}

// An empty post record, as an older build could leave after a crash, is not
// reused: the move is finished but not restorable. Nothing is put back wrong.
func TestFinishRefusesAnEmptyPostRecord(t *testing.T) {
	mw := newMWorld(t)
	id := finishStoppedAfterPost(t, mw)
	file := filepath.Join(mw.store.Dir(), "restore", id+".post.json")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	res, err := mw.m.Finish(context.Background(), id, Options{})
	if err != nil || res.Restorable || !strings.Contains(res.Detail, "does not match") {
		t.Errorf("finish %+v %v", res, err)
	}
}
