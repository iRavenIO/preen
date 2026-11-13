package scanner

import (
	"crypto/rand"
	"encoding/hex"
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
	Preselected                                     bool // true only for risk safe
	SizeOnDisk, NominalSize                         int64
	LastUsed                                        time.Time // zero means unknown
	Partial                                         bool
	Owners                                          []string // the entry's owners, or the bundle id the name shows
	Identity                                        fsx.Identity
	IsLink                                          bool
}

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

	mu    sync.RWMutex
	state State
	ended time.Time
	items []Item
	byID  map[string]int
	notes []RuleNote
}

func newID() string {
	var b [16]byte
	rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func newSession(modules []string) *Session {
	return &Session{
		id:      newID(),
		modules: append([]string(nil), modules...),
		byID:    map[string]int{},
	}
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
