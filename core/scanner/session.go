package scanner

import (
	"crypto/rand"
	"encoding/hex"
	"sort"
	"sync"
	"time"

	"gitlab.com/koushamad/preen/core/catalogue"
	"gitlab.com/koushamad/preen/core/fsx"
)

// Item is one thing a scan found that a rule allows to be removed.
type Item struct {
	ID, Session, Path, RuleID, Module, Group, Title string
	Risk                                            catalogue.Risk
	Remove                                          catalogue.Remove
	Preselected                                     bool // risk safe, not the Trash, fully read and not blocked
	SizeOnDisk, NominalSize                         int64
	LastUsed                                        time.Time // zero means unknown
	Partial                                         bool
	Owners                                          []string // the entry's owners, or the bundle id the name shows
	Identity                                        fsx.Identity
	IsLink                                          bool
	// Blocked is empty, BlockedOwnerRunning or BlockedOwnerUnknown. It is for
	// display: the plan and the executor ask again and decide.
	Blocked string
	// BlockedBy is the name of the running app when Blocked is
	// BlockedOwnerRunning.
	BlockedBy string
}

// Blocked values.
const (
	BlockedOwnerRunning = "owner-running"
	BlockedOwnerUnknown = "owner-unknown"
)

func (it Item) clone() Item {
	it.Owners = append([]string(nil), it.Owners...)
	return it
}

// Note reasons.
const (
	ReasonLink        = "link"
	ReasonUnreadable  = "unreadable"
	ReasonProtected   = "protected"
	ReasonOtherDevice = "other-device"
	// ReasonNoAccess means the system refused to open a folder for lack of
	// permission, such as Full Disk Access.
	ReasonNoAccess = "no-access"
	// ReasonOtherVolume tells that a rule does not cover another mounted
	// volume. The note's path is the volume.
	ReasonOtherVolume = "other-volume"
)

// RuleNote tells why a rule offered nothing for a place, so that the absence
// is not silent.
type RuleNote struct{ RuleID, Path, Reason string }

// State is where a scan session stands.
type State int

const (
	Running State = iota
	Finished
	Cancelled
	Failed
)

func (s State) String() string {
	switch s {
	case Running:
		return "running"
	case Finished:
		return "finished"
	case Cancelled:
		return "cancelled"
	case Failed:
		return "failed"
	}
	return "unknown"
}

// Session holds what one scan found. It is safe for concurrent use.
type Session struct {
	id      string
	modules []string

	mu     sync.RWMutex
	state  State
	ended  time.Time
	items  []Item
	byID   map[string]int
	notes  []RuleNote
	groups []groupDef
}

// groupDef is a group of the scanned modules and the ids of its rules.
type groupDef struct {
	id    string
	rules []string
}

func newID() string {
	var b [16]byte
	rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func newSession(modules []string, entries []catalogue.Entry) *Session {
	s := &Session{
		id:      newID(),
		modules: append([]string(nil), modules...),
		byID:    map[string]int{},
	}
	at := map[string]int{}
	for _, e := range entries {
		i, ok := at[e.Group]
		if !ok {
			i = len(s.groups)
			at[e.Group] = i
			s.groups = append(s.groups, groupDef{id: e.Group})
		}
		s.groups[i].rules = append(s.groups[i].rules, e.ID)
	}
	for i := range s.groups {
		sort.Strings(s.groups[i].rules)
	}
	return s
}

// ID returns the opaque session id.
func (s *Session) ID() string { return s.id }

// State returns the current state.
func (s *Session) State() State {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.state
}

// EndedAt returns when the scan stopped, or the zero time while it runs.
func (s *Session) EndedAt() time.Time {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.ended
}

// Modules returns the modules the scan was asked for.
func (s *Session) Modules() []string { return append([]string(nil), s.modules...) }

// Item returns the item with the given id from this session.
func (s *Session) Item(id string) (Item, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	i, ok := s.byID[id]
	if !ok {
		return Item{}, false
	}
	return s.items[i].clone(), true
}

// Items returns every item found so far, in the order they were found.
func (s *Session) Items() []Item {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Item, len(s.items))
	for i, it := range s.items {
		out[i] = it.clone()
	}
	return out
}

// Notes returns the notes recorded so far.
func (s *Session) Notes() []RuleNote {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]RuleNote(nil), s.notes...)
}

// Group states.
const (
	GroupOK       = "ok"
	GroupEmpty    = "empty"
	GroupNoAccess = "no-access"
)

// GroupSummary tells what a scan found in one group.
type GroupSummary struct {
	ID           string
	Rules        []string // rule ids of the group, sorted
	Items        int
	Size         int64 // size on disk of all items
	Selected     int   // preselected items
	SelectedSize int64
	State        string // GroupOK, GroupEmpty or GroupNoAccess
}

// Groups returns one summary for every group of the scanned modules, in
// catalogue order of first appearance, also for groups with no items. A
// group with a no-access note is GroupNoAccess, whatever else it holds.
func (s *Session) Groups() []GroupSummary {
	s.mu.RLock()
	defer s.mu.RUnlock()
	byGroup := map[string]*GroupSummary{}
	byRule := map[string]string{}
	out := make([]GroupSummary, len(s.groups))
	for i, g := range s.groups {
		out[i] = GroupSummary{ID: g.id, Rules: append([]string{}, g.rules...)}
		byGroup[g.id] = &out[i]
		for _, r := range g.rules {
			byRule[r] = g.id
		}
	}
	for _, it := range s.items {
		g := byGroup[it.Group]
		if g == nil {
			continue
		}
		g.Items++
		g.Size += it.SizeOnDisk
		if it.Preselected {
			g.Selected++
			g.SelectedSize += it.SizeOnDisk
		}
	}
	noAccess := map[string]bool{}
	for _, n := range s.notes {
		if n.Reason == ReasonNoAccess {
			noAccess[byRule[n.RuleID]] = true
		}
	}
	for i := range out {
		switch {
		case noAccess[out[i].ID]:
			out[i].State = GroupNoAccess
		case out[i].Items == 0:
			out[i].State = GroupEmpty
		default:
			out[i].State = GroupOK
		}
	}
	return out
}

func (s *Session) add(it Item) {
	s.mu.Lock()
	s.byID[it.ID] = len(s.items)
	s.items = append(s.items, it)
	s.mu.Unlock()
}

func (s *Session) note(n RuleNote) {
	s.mu.Lock()
	s.notes = append(s.notes, n)
	s.mu.Unlock()
}

func (s *Session) end(st State, at time.Time) {
	s.mu.Lock()
	s.state, s.ended = st, at
	s.mu.Unlock()
}

// Registry keeps sessions by id. It is safe for concurrent use.
type Registry struct {
	mu   sync.RWMutex
	byID map[string]*Session
}

// Add stores s under its id.
func (r *Registry) Add(s *Session) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.byID == nil {
		r.byID = map[string]*Session{}
	}
	r.byID[s.id] = s
}

// Get returns the session with the given id.
func (r *Registry) Get(id string) (*Session, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	s, ok := r.byID[id]
	return s, ok
}
