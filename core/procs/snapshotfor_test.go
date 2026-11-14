package procs

import (
	"os"
	"testing"
)

func hasPID(s Snap, pid int) bool {
	for _, p := range s.Procs {
		if p.PID == pid {
			return true
		}
	}
	return false
}

// Mutation caught: the uid list is ignored, or only the first uid is used.
func TestSnapshotForSelectsByUser(t *testing.T) {
	me := uint32(os.Getuid())
	other := me + 12345 // no such user runs anything
	own, err := SnapshotFor([]uint32{me})
	if err != nil || !hasPID(own, os.Getpid()) {
		t.Fatalf("own uid: %v, has self %v", err, hasPID(own, os.Getpid()))
	}
	none, err := SnapshotFor([]uint32{other})
	if err != nil || len(none.Procs) != 0 || hasPID(none, os.Getpid()) {
		t.Errorf("another uid: %v, %d processes", err, len(none.Procs))
	}
	both, err := SnapshotFor([]uint32{other, me})
	if err != nil || !hasPID(both, os.Getpid()) {
		t.Errorf("second uid of the list not used: %v", err)
	}
	// What Snapshot returns for the current user is unchanged.
	cur, err := Snapshot()
	if err != nil || !hasPID(cur, os.Getpid()) {
		t.Errorf("Snapshot: %v", err)
	}
}

// Mutation caught: an empty list means "everybody" or "the current user".
func TestSnapshotForNeedsAUser(t *testing.T) {
	if _, err := SnapshotFor(nil); err == nil {
		t.Error("an empty list was accepted")
	}
	if _, err := SnapshotFor([]uint32{}); err == nil {
		t.Error("an empty list was accepted")
	}
}

// Mutation caught: a user other than the caller is read as the caller's own.
func TestSnapshotForOtherUserExcludesCaller(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root runs as uid 0")
	}
	s, _ := SnapshotFor([]uint32{0})
	if hasPID(s, os.Getpid()) {
		t.Error("uid 0 list holds the caller's process")
	}
}
