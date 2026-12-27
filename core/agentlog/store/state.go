package store

import (
	"golang.org/x/sys/unix"

	"encoding/json"
	"reflect"
	"time"

	"github.com/iRavenIO/preen/core/agentlog"
)

const (
	maxState = 256 << 20
	maxGaps  = 200
	// gapAfter is how long without a collection counts as a gap.
	gapAfter = 5 * time.Minute
)

// Gap is a span of time in which Preen did not collect.
type Gap struct {
	From time.Time `json:"from"`
	To   time.Time `json:"to"`
}

// AgentState is what the last collection found of one agent.
type AgentState struct {
	// Error is in plain words, and empty when all went well.
	Error string    `json:"error,omitempty"`
	At    time.Time `json:"at,omitzero"`
	// Unreadable counts lines, and files, that could not be read, over all runs.
	Unreadable int `json:"unreadable,omitempty"`
	// Refused counts records with a character that must not be stored.
	Refused int `json:"refused,omitempty"`
	// Since is where the next search for changed files starts.
	Since time.Time `json:"since,omitzero"`
	// Last is the time of the newest action stored, and Newest that action, so
	// that no day file is opened to show what an idle agent did last.
	Last   time.Time `json:"last,omitzero"`
	Newest *Action   `json:"newest,omitempty"`
}

type fileState struct {
	Cursor agentlog.Cursor `json:"cursor"`
	Size   int64           `json:"size"`
	Mod    time.Time       `json:"mod"`
	Done   bool            `json:"done,omitempty"`
}

type state struct {
	Version int                              `json:"version"`
	LastRun time.Time                        `json:"last_run,omitzero"`
	Agents  map[string]*AgentState           `json:"agents"`
	Files   map[string]map[string]*fileState `json:"files"`
	Gaps    []Gap                            `json:"gaps,omitempty"`
	// UsageSince is from when the calls of models are recorded.
	UsageSince time.Time `json:"usage_since,omitzero"`
	// Dropped is the first day after the ones removed for size, of the clearing
	// Gen: older lines are not written again.
	Dropped    time.Time `json:"dropped,omitzero"`
	DroppedGen int64     `json:"dropped_gen,omitempty"`
	// ScrubbedGen is the last clearing whose text was taken out of the cursors.
	ScrubbedGen int64 `json:"scrubbed_gen,omitempty"`
}

// quiet is the state without the times that move at every run, for a
// comparison with sameAs. It shares the files with st.
func (st *state) quiet() *state {
	c := *st
	c.LastRun, c.Agents = time.Time{}, map[string]*AgentState{}
	for name, a := range st.Agents {
		v := *a
		v.At, v.Since = time.Time{}, time.Time{}
		c.Agents[name] = &v
	}
	return &c
}

// sameAs says that two states are written alike.
func (st *state) sameAs(other *state) bool {
	return alike(reflect.ValueOf(st).Elem(), reflect.ValueOf(other).Elem())
}

// must is the part of the state that is written at once when it changed: the
// clearings, the days removed, the gaps and the faults. All else is where the
// reading stands. When that is lost, the lines are read again, and the same ID
// twice is one.
func (st *state) must() []byte {
	c := *st
	c.LastRun, c.Files, c.Agents = time.Time{}, nil, map[string]*AgentState{}
	for name, a := range st.Agents {
		c.Agents[name] = &AgentState{Error: a.Error}
	}
	b, err := json.Marshal(&c)
	if err != nil {
		return nil
	}
	return b
}

// clone is a copy that shares nothing with st.
func (st *state) clone() *state {
	return deepCopy(reflect.ValueOf(st)).Interface().(*state)
}

// loadState reads the state. A missing or damaged one is empty: the files are
// read again, and the same ID twice is one.
func (d *folder) loadState() *state {
	st := &state{}
	if b, err := d.read(stateName, maxState); err == nil && (json.Unmarshal(b, st) != nil || st.Version != version) {
		st = &state{}
	}
	st.Version = version
	if st.Agents == nil {
		st.Agents = map[string]*AgentState{}
	}
	if st.Files == nil {
		st.Files = map[string]map[string]*fileState{}
	}
	return st
}

func (d *folder) saveState(st *state, beforeRename func() error) error {
	b, err := json.Marshal(st)
	if err != nil {
		return err
	}
	return d.replace(stateName, b, beforeRename)
}

// scrub takes the text and the paths out of what was kept before a clearing.
// The ends of open calls of before are not stored, so the call name is all the
// cursor needs.
func (st *state) scrub(c cleared) {
	for _, files := range st.Files {
		for _, f := range files {
			scrubOpen(&f.Cursor, c.At)
		}
	}
	if st.ScrubbedGen == c.Gen {
		return
	}
	// Once for each clearing: what later lines say is learned again.
	st.ScrubbedGen = c.Gen
	for _, files := range st.Files {
		for _, f := range files {
			f.Cursor.Project, f.Cursor.ProjectMasked = "", false
		}
	}
	for _, a := range st.Agents {
		a.Newest = nil
	}
}

func scrubOpen(c *agentlog.Cursor, before time.Time) {
	for i := range c.Open {
		if a := &c.Open[i].Action; a.Start.Before(before) {
			a.Tool, a.Target, a.Detail, a.Project = "", "", "", ""
			a.Created, a.Look = nil, nil
		}
	}
}

// keptState is the state read or reached last, so that one tick of the watch
// reads state.json once: the collection reads it, and what follows takes it
// from here. No one changes a state after it was kept.
type keptState struct {
	dir string
	// id is the state.json that st was read from, was written to, or follows.
	id stateID
	st *state
	// ahead says that st is newer than state.json, which was written at wrote.
	ahead bool
	wrote time.Time
}

// stateEvery is how often the place of the reading is written while a cache
// holds it. With many sessions the state has megabytes, and an agent at work
// moves it every few seconds. It is well below gapAfter.
const stateEvery = 2 * time.Minute

// stateToChange is the state for a collection, which changes it: the one that
// is ahead of state.json, else what is on the disk. The caller holds the
// collect lock.
func (s *Store) stateToChange(d *folder) (st *state, ahead bool, wrote time.Time) {
	if c := s.o.Cache; c != nil {
		id, ok := d.stateID()
		c.mu.Lock()
		kept := c.state
		c.mu.Unlock()
		if ok && kept.dir == s.dir && kept.id == id {
			if kept.ahead {
				return kept.st.clone(), true, kept.wrote
			}
			return s.readState(d), false, kept.wrote
		}
	}
	return s.readState(d), false, time.Time{}
}

// stateID tells one state.json from the next: each write makes a new file.
type stateID struct {
	dev, ino        uint64
	size, sec, nsec int64
}

func (d *folder) stateID() (stateID, bool) {
	var s unix.Stat_t
	if err := unix.Fstatat(d.fd, stateName, &s, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return stateID{}, false
	}
	return stateID{uint64(s.Dev), s.Ino, s.Size, s.Mtim.Sec, s.Mtim.Nsec}, true
}

// readState reads and parses state.json.
func (s *Store) readState(d *folder) *state {
	if s.o.stateRead != nil {
		s.o.stateRead()
	}
	return d.loadState()
}

// stateNow is the state for a question that only reads it.
func (s *Store) stateNow(d *folder) *state {
	c := s.o.Cache
	if c == nil {
		return s.readState(d)
	}
	id, ok := d.stateID()
	c.mu.Lock()
	kept := c.state
	c.mu.Unlock()
	if ok && kept.st != nil && kept.dir == s.dir && kept.id == id {
		return kept.st
	}
	st := s.readState(d)
	if ok {
		c.mu.Lock()
		c.state = keptState{dir: s.dir, id: id, st: st}
		c.mu.Unlock()
	}
	return st
}

// keepState keeps the state of a collection that ended. The caller holds the
// collect lock, so no one else wrote state.json since, and it changes st no
// more.
func (s *Store) keepState(d *folder, st *state, ahead bool, wrote time.Time) {
	c := s.o.Cache
	if c == nil {
		return
	}
	id, ok := d.stateID()
	if !ok {
		return
	}
	c.mu.Lock()
	c.state = keptState{s.dir, id, st, ahead, wrote}
	c.mu.Unlock()
}
