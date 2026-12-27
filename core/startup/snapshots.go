package startup

import (
	"sync"
	"time"

	"github.com/iRavenIO/preen/core/wallclock"
)

// The engine keeps the last few snapshots it took itself, so that a later
// request names one by its ID and nothing a caller built or decoded is ever
// acted on. They are held in memory only.
var (
	keepMu  sync.Mutex
	kept    []keptSnapshot
	keepMax = 8
	keepFor = 15 * time.Minute
	// keepClock gives the time snapshots are dated with.
	keepClock = time.Now
)

type keptSnapshot struct {
	snap *Snapshot
	at   time.Time
}

// copySnapshot returns a copy that shares nothing with s.
func copySnapshot(s *Snapshot) *Snapshot {
	c := *s
	c.Rows = make([]Row, len(s.Rows))
	for i, r := range s.Rows {
		r.Apps = append([]string(nil), r.Apps...)
		r.Starts = append([]string(nil), r.Starts...)
		r.Locks = append([]string(nil), r.Locks...)
		c.Rows[i] = r
	}
	c.Notes.IndexIncomplete = append([]string(nil), s.Notes.IndexIncomplete...)
	c.Notes.Lines = append([]string(nil), s.Notes.Lines...)
	return &c
}

// pruneKept drops what is too old and what is beyond the newest keepMax. The
// caller holds keepMu.
func pruneKept(now time.Time) {
	live := kept[:0]
	for _, k := range kept {
		if !wallclock.Stale(now, k.at, keepFor) {
			live = append(live, k)
		}
	}
	kept = live
	if len(kept) > keepMax {
		kept = append([]keptSnapshot(nil), kept[len(kept)-keepMax:]...)
	}
}

// keep remembers a copy of a snapshot the engine took. Take does this itself,
// and nothing else keeps one.
// At most eight are held and each is dropped after 15 minutes. A snapshot
// without an ID is not kept.
func keep(s *Snapshot) {
	if s == nil || s.ID == "" {
		return
	}
	now := keepClock()
	keepMu.Lock()
	defer keepMu.Unlock()
	for i, k := range kept {
		if k.snap.ID == s.ID {
			kept = append(kept[:i], kept[i+1:]...)
			break
		}
	}
	kept = append(kept, keptSnapshot{snap: copySnapshot(s), at: now})
	pruneKept(now)
}

// Find returns a copy of the kept snapshot with this ID, or false when there
// is none or it has been dropped.
func Find(id string) (*Snapshot, bool) {
	keepMu.Lock()
	defer keepMu.Unlock()
	now := keepClock()
	pruneKept(now)
	for _, k := range kept {
		if k.snap.ID == id && id != "" {
			// The age is judged here, by the one clock, on the time the
			// snapshot was taken: a snapshot Find returns is one an action
			// accepts.
			if age := wallclock.Age(now, k.snap.Taken); !k.snap.Taken.IsZero() && (age > keepFor || age < -5*time.Second) {
				return nil, false
			}
			return copySnapshot(k.snap), true
		}
	}
	return nil, false
}

// KeepFor is how long the engine keeps a snapshot it took.
func KeepFor() time.Duration {
	keepMu.Lock()
	defer keepMu.Unlock()
	return keepFor
}
