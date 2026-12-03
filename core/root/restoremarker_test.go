//go:build preentest

package root

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gitlab.com/koushamad/preen/core/records"
)

func markerPath(mw *mworld, id string) string {
	return filepath.Join(mw.store.Dir(), "restore", id+".restoring")
}

// A Restore that ends leaves no marker.
func TestRestoreClearsItsMarker(t *testing.T) {
	mw := newMWorld(t)
	dir, res := mw.movedFolder()
	if _, err := mw.restore(res.ID); err != nil {
		t.Fatal(err)
	}
	if !exists(dir) || exists(markerPath(mw, res.ID)) {
		t.Errorf("back %v, marker left %v", exists(dir), exists(markerPath(mw, res.ID)))
	}
}

// The engine dies after the rename and before the moved line: the marker
// stays, and the next Restore of this move is refused before anything is done,
// even with the old place free again.
func TestRestoreRefusesWhenAMarkerIsThere(t *testing.T) {
	mw := newMWorld(t)
	dir, res := mw.movedFolder()
	mw.store.failState = records.RootMoved
	crashAt = func(s string) error {
		if s == stageRestoreMoved {
			return errors.New("the engine died")
		}
		return nil
	}
	mw.restore(res.ID)
	crashAt = func(string) error { return nil }
	mw.store.failState = ""
	if !exists(dir) || !exists(markerPath(mw, res.ID)) {
		t.Fatalf("back %v, marker %v", exists(dir), exists(markerPath(mw, res.ID)))
	}
	os.RemoveAll(dir)
	_, err := mw.restore(res.ID)
	me := wantMoveError(t, err, StateRefused, ReasonMayHaveBeenPutBack)
	if !strings.Contains(me.Detail, "This may have been put back already. Look at its place.") {
		t.Errorf("detail %q", me.Detail)
	}
	if exists(dir) {
		t.Error("put back a second time")
	}
	if !exists(mw.trashPath("com.example.cache")) {
		t.Error("the item in the Trash was touched")
	}
}

// A marker that cannot be written stops the Restore before the rename.
func TestRestoreStopsWhenTheMarkerCannotBeWritten(t *testing.T) {
	mw := newMWorld(t)
	dir, res := mw.movedFolder()
	mw.store.failMarker = true
	_, err := mw.restore(res.ID)
	wantMoveError(t, err, StateFailed, ReasonRecordFailed)
	if exists(dir) || exists(markerPath(mw, res.ID)) {
		t.Errorf("put back %v, marker %v", exists(dir), exists(markerPath(mw, res.ID)))
	}
	mw.store.failMarker = false
	if _, err := mw.restore(res.ID); err != nil {
		t.Fatalf("a later Restore: %v", err)
	}
}

// When the asked line cannot be written, Restore stops before anything with
// log-failed.
func TestRestoreStopsWhenAskedCannotBeWritten(t *testing.T) {
	mw := newMWorld(t)
	dir, res := mw.movedFolder()
	mw.store.failState = records.RootAsked
	_, err := mw.restore(res.ID)
	if !errors.Is(err, ErrLog) && !strings.Contains(err.Error(), ReasonLogFailed) {
		t.Fatalf("err %v", err)
	}
	if exists(dir) || exists(markerPath(mw, res.ID)) || len(mw.staged()) != 0 {
		t.Errorf("did something: back %v, staging %v", exists(dir), mw.staged())
	}
}

// A marker that cannot be checked is read as one that is there: nothing is put
// back, and the person is told to look at the place.
func TestRestoreRefusesWhenTheMarkerCannotBeChecked(t *testing.T) {
	mw := newMWorld(t)
	dir, res := mw.movedFolder()
	mw.store.mu.Lock()
	mw.store.failHasMarker = true
	mw.store.mu.Unlock()
	_, err := mw.restore(res.ID)
	wantMoveError(t, err, StateRefused, ReasonMayHaveBeenPutBack)
	if exists(dir) {
		t.Error("put back although the marker could not be checked")
	}
}
