package startup

import (
	"strconv"
	"testing"
	"time"
)

func resetKept(t *testing.T) *time.Time {
	t.Helper()
	now := time.Date(2026, 11, 15, 9, 0, 0, 0, time.UTC)
	keepMu.Lock()
	kept = nil
	keepMu.Unlock()
	keepClock = func() time.Time { return now }
	t.Cleanup(func() {
		keepMu.Lock()
		kept = nil
		keepMu.Unlock()
		keepClock = time.Now
	})
	return &now
}

func snapOf(id string) *Snapshot {
	return &Snapshot{ID: id, Rows: []Row{{ID: "r1", Label: "com.example.a", Locks: []string{ReasonApple}, Starts: []string{"at load"}}}}
}

// design 7: the last eight snapshots, for 15 minutes. Mutation caught: a
// limit of seven or nine, or a lifetime of two minutes (the memory module's).
func TestKeepsEightSnapshots(t *testing.T) {
	resetKept(t)
	for i := 1; i <= 9; i++ {
		keep(snapOf("s" + strconv.Itoa(i)))
	}
	if _, ok := Find("s1"); ok {
		t.Error("the ninth snapshot did not push out the first")
	}
	for i := 2; i <= 9; i++ {
		if _, ok := Find("s" + strconv.Itoa(i)); !ok {
			t.Errorf("s%d was dropped", i)
		}
	}
}

func TestKeepsSnapshotsFor15Minutes(t *testing.T) {
	now := resetKept(t)
	keep(snapOf("old"))
	*now = now.Add(15 * time.Minute)
	if _, ok := Find("old"); !ok {
		t.Error("dropped at 15 minutes")
	}
	*now = now.Add(time.Second)
	if _, ok := Find("old"); ok {
		t.Error("kept beyond 15 minutes")
	}
}

func TestKeepFindCopiesAndRefusesStrangers(t *testing.T) {
	resetKept(t)
	s := snapOf("one")
	keep(s)
	s.Rows[0].Label = "changed"
	s.Rows[0].Locks[0] = "changed"
	got, ok := Find("one")
	if !ok || got.Rows[0].Label != "com.example.a" || got.Rows[0].Locks[0] != ReasonApple {
		t.Fatalf("the kept snapshot shares with the caller: %+v", got)
	}
	got.Rows[0].Starts[0] = "changed"
	again, _ := Find("one")
	if again.Rows[0].Starts[0] != "at load" {
		t.Error("a found snapshot shares with the kept one")
	}
	for _, id := range []string{"", "unknown"} {
		if _, ok := Find(id); ok {
			t.Errorf("found %q", id)
		}
	}
	keep(snapOf(""))
	keep(nil)
	if _, ok := Find(""); ok {
		t.Error("a snapshot without an id was kept")
	}
	// Keeping an id again replaces it and does not take a second place.
	for i := 0; i < 10; i++ {
		keep(snapOf("one"))
	}
	if len(kept) != 1 {
		t.Errorf("%d kept", len(kept))
	}
}

// The age of a snapshot is judged once, by Find, on the time it was taken: one
// that is older than 15 minutes is never found, whatever time it was kept at,
// so every caller gets the same answer.
func TestFindJudgesTheAgeOnTheTimeTaken(t *testing.T) {
	now := resetKept(t)
	old := snapOf("old")
	old.Taken = now.Add(-16 * time.Minute)
	keep(old)
	if _, ok := Find("old"); ok {
		t.Error("a snapshot taken 16 minutes ago was found")
	}
	fresh := snapOf("fresh")
	fresh.Taken = now.Add(-14 * time.Minute)
	keep(fresh)
	if _, ok := Find("fresh"); !ok {
		t.Error("a snapshot taken 14 minutes ago was not found")
	}
	future := snapOf("future")
	future.Taken = now.Add(time.Minute)
	keep(future)
	if _, ok := Find("future"); ok {
		t.Error("a snapshot from the future was found")
	}
}
