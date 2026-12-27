package memory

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
	keepFor = 2 * time.Minute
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
		r.PIDs = append([]ProcRef(nil), r.PIDs...)
		c.Rows[i] = r
	}
	return &c
}

// pruneKept drops what is too old and what is beyond the newest keepMax.
// The caller holds keepMu.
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

// Keep remembers a copy of a snapshot the engine took. Take does this itself;
// it is exported for the code that composes snapshots. At most eight are held
// and each is dropped after two minutes. A snapshot without an ID is not kept.
func Keep(s *Snapshot) {
	if s == nil || s.ID == "" {
		return
	}
	now := time.Now()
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
	pruneKept(time.Now())
	for _, k := range kept {
		if k.snap.ID == id && id != "" {
			return copySnapshot(k.snap), true
		}
	}
	return nil, false
}
