package scanner

import (
	"context"
	"errors"
	"io/fs"
	"path/filepath"
	"time"

	"gitlab.com/koushamad/preen/core/apps"
	"gitlab.com/koushamad/preen/core/fsx"
	"golang.org/x/sys/unix"
)

// Carry says what a step-mode scan takes over from an earlier session instead
// of scanning it again (Overview design section 22). The earlier session is
// read and never changed.
type Carry struct {
	// Base is the earlier session.
	Base *Session
	// Gone reports whether a carried item is no longer on disk. Nil uses Gone,
	// a no-follow lstat that never reads content.
	Gone func(Item) bool
}

// Gone reports whether the item's path no longer names anything on disk. It
// opens the parent folder without following a link in any component and
// describes the last component without following it. Only "no such file" and
// "not a folder" count as gone: an item that cannot be looked at for any other
// reason is kept, and the plan checks it again.
func Gone(it Item) bool {
	if it.Path == "" || !filepath.IsAbs(it.Path) {
		return false
	}
	d, err := fsx.OpenRoot(filepath.Dir(it.Path))
	if err != nil {
		return goneErr(err)
	}
	defer d.Close()
	_, _, err = d.Lstat(filepath.Base(it.Path))
	return goneErr(err)
}

func goneErr(err error) bool {
	return err != nil && (errors.Is(err, fs.ErrNotExist) || errors.Is(err, unix.ENOENT) || errors.Is(err, unix.ENOTDIR))
}

// ScanStepsCarry is ScanSteps with a base session. A step with Carry set is not
// scanned: its record, its items, its groups and its notes are taken from the
// base (items that are gone from disk are left out), and its step event is
// published after the waiting events and before the first step is scanned.
// A scanned step that does not end done (busy, failed, timed out or skipped)
// keeps the state it ended in, and its part of the base is taken instead of
// what it found. The session's end time is the oldest scan time of any of its
// parts, so a carried part never gets younger. Nil carry is ScanSteps.
func (sc *Scanner) ScanStepsCarry(ctx context.Context, steps []Step, carry *Carry, emit func(Item), hooks StepHooks) (*Session, error) {
	if carry != nil && carry.Base == nil {
		return nil, errors.New("scanner: carry without a base session")
	}
	if carry == nil {
		for _, st := range steps {
			if st.Carry {
				return nil, errors.New("scanner: a step carries, but there is no base session")
			}
		}
	}
	return sc.scanSteps(ctx, steps, carry, emit, hooks)
}

// PartTimes returns, for each step of a step-mode scan, when the data of its
// part was scanned: the end of this scan for a scanned step, the base's time
// for a carried one.
func (s *Session) PartTimes() map[string]time.Time {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make(map[string]time.Time, len(s.parts))
	for k, v := range s.parts {
		out[k] = v
	}
	return out
}

// Backdate makes the session's end time at, when at is earlier. It never makes
// a session younger. A part carried from an earlier scan uses it, so that a
// plan judges the age of the session by its oldest part.
func (s *Session) Backdate(at time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !at.IsZero() && at.Before(s.ended) {
		s.ended = at
	}
}

// hasModule reports whether the session covered the module.
func (s *Session) hasModule(m string) bool {
	for _, x := range s.modules {
		if x == m {
			return true
		}
	}
	return false
}

// stepRecord returns the record of the step with the id.
func (s *Session) stepRecord(id string) (StepRecord, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, r := range s.steps {
		if r.ID == id {
			return r, true
		}
	}
	return StepRecord{}, false
}

// groupsOf returns the group definitions of the session whose module is m.
func (s *Session) groupsOf(m string, groupModule map[string]string) []groupDef {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []groupDef
	for _, g := range s.groups {
		if groupModule[g.id] == m {
			out = append(out, groupDef{id: g.id, rules: append([]string(nil), g.rules...)})
		}
	}
	return out
}

// dropModuleItems takes out every item of the module and returns them.
func (s *Session) dropModuleItems(m string) []Item {
	s.mu.Lock()
	defer s.mu.Unlock()
	var gone []Item
	kept := s.items[:0:0]
	for _, it := range s.items {
		if it.Module == m {
			gone = append(gone, it)
			continue
		}
		kept = append(kept, it)
	}
	s.reindex(kept)
	return gone
}

// dropItems takes out the items with the ids.
func (s *Session) dropItems(ids map[string]bool) {
	if len(ids) == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	kept := s.items[:0:0]
	for _, it := range s.items {
		if !ids[it.ID] {
			kept = append(kept, it)
		}
	}
	s.reindex(kept)
}

// reindex sets the items and rebuilds the id index. The lock is held.
func (s *Session) reindex(items []Item) {
	s.items = items
	s.byID = make(map[string]int, len(items))
	for i, it := range items {
		s.byID[it.ID] = i
	}
}

// dropNotesOf takes out the notes whose rule belongs to the module.
func (s *Session) dropNotesOf(m string, ruleModule map[string]string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	kept := s.notes[:0:0]
	for _, n := range s.notes {
		if ruleModule[n.RuleID] != m {
			kept = append(kept, n)
		}
	}
	s.notes = kept
}

func (s *Session) addModule(m string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, x := range s.modules {
		if x == m {
			return
		}
	}
	s.modules = append(s.modules, m)
}

func (s *Session) setPart(id string, at time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.parts == nil {
		s.parts = map[string]time.Time{}
	}
	s.parts[id] = at
}

// carrier takes parts of the base into the session of a run.
type carrier struct {
	r           *run
	c           *Carry
	baseParts   map[string]time.Time
	baseEnded   time.Time
	ruleModule  map[string]string // note rule id (an entry, a group, a module, an app rule) -> module
	groupModule map[string]string
	carried     map[string]bool   // ids of the items taken from the base, sent or not
	pending     map[string][]Item // module -> the base's items still on disk, not yet sent
	goneN       map[string]int    // module -> items left out because they are gone or offered by a scanned item
	goneBytes   map[string]int64
	fellBack    map[string]bool // scanned steps whose part was taken from the base
}

// isCarried reports whether the step was carried from the start.
func (k *carrier) isCarried(id string, list []Step) bool {
	for _, st := range list {
		if st.Module == id {
			return st.Carry
		}
	}
	return false
}

func newCarrier(r *run, c *Carry) *carrier {
	k := &carrier{r: r, c: c, baseParts: c.Base.PartTimes(), baseEnded: c.Base.EndedAt(),
		ruleModule: map[string]string{}, groupModule: map[string]string{}, carried: map[string]bool{},
		pending: map[string][]Item{}, goneN: map[string]int{}, goneBytes: map[string]int64{}, fellBack: map[string]bool{}}
	for _, m := range r.cat.AllModules() {
		k.ruleModule[m.ID] = m.ID
		for _, e := range r.cat.Module(m.ID) {
			k.ruleModule[e.ID] = m.ID
			k.ruleModule[e.Group] = m.ID
			k.groupModule[e.Group] = m.ID
		}
	}
	for _, id := range []string{RulePart, RuleLeftover, apps.RuleBundle, GroupInstalledApps, GroupLeftovers} {
		k.ruleModule[id] = appsModule
	}
	k.groupModule[GroupInstalledApps] = appsModule
	k.groupModule[GroupLeftovers] = appsModule
	if r.carriedPaths == nil {
		r.carriedPaths = map[string]string{}
	}
	return k
}

// partTime is when the base's part of the step was scanned.
func (k *carrier) partTime(id string) time.Time {
	if t, ok := k.baseParts[id]; ok && !t.IsZero() {
		return t
	}
	return k.baseEnded
}

// keptItems returns the base's items of the module that are still on disk, and
// the number and size of those that are gone.
func (k *carrier) keptItems(m string) (kept []Item, goneN int, goneBytes int64) {
	gone := k.c.Gone
	if gone == nil {
		gone = Gone
	}
	for _, it := range k.c.Base.Items() {
		if it.Module != m {
			continue
		}
		if gone(it) {
			goneN++
			goneBytes += it.SizeOnDisk
			continue
		}
		it.Session = k.r.sess.id
		kept = append(kept, it)
	}
	return kept, goneN, goneBytes
}

// shell adds the module's groups and, for the applications module, the app
// index of the base to the session.
func (k *carrier) shell(m string) {
	base, sess := k.c.Base, k.r.sess
	if base.hasModule(m) {
		sess.addModule(m)
	}
	for _, g := range base.groupsOf(m, k.groupModule) {
		sess.addGroup(g.id, g.rules...)
	}
	if m == appsModule {
		if idx := base.IndexApps(); len(idx) > 0 {
			sess.setIndex(idx)
		}
	}
}

// notes adds the base's notes of the module.
func (k *carrier) notes(m string) {
	for _, n := range k.c.Base.Notes() {
		mod, known := k.ruleModule[n.RuleID]
		// A note whose rule no module claims is carried too: a finding is never
		// hidden.
		if mod == m || (!known && !k.r.scanned[m]) {
			k.r.addNote(n)
		}
	}
}

// prepare reads the base's part of a carried step before any step is scanned:
// its groups and app index go into the session, and the paths of its items
// still on disk are marked as held, so that a scanned step does not offer
// them again. Nothing is sent.
func (k *carrier) prepare(m string) {
	k.shell(m)
	kept, n, b := k.keptItems(m)
	k.pending[m] = kept
	k.goneN[m], k.goneBytes[m] = n, b
	for _, it := range kept {
		k.carried[it.ID] = true
		if it.Path != "" {
			k.r.carriedPaths[it.Path] = m
		}
	}
}

// send adds the pending items of a carried step to the session, emits each,
// adds its notes and returns its record: the base's, less the items left out.
func (k *carrier) send(m string) StepRecord {
	sess := k.r.sess
	for _, it := range k.pending[m] {
		sess.add(it)
		if k.r.emit != nil {
			k.r.emit(it)
		}
	}
	k.pending[m] = nil
	k.notes(m)
	sess.setPart(m, k.partTime(m))
	rec, ok := k.c.Base.stepRecord(m)
	if !ok {
		rec = StepRecord{ID: m, State: StepSkipped}
	}
	rec.Items -= k.goneN[m]
	rec.Bytes -= k.goneBytes[m]
	if rec.Items < 0 {
		rec.Items = 0
	}
	if rec.Bytes < 0 {
		rec.Bytes = 0
	}
	return sess.setStep(m, func(r *StepRecord) { *r = rec })
}

// fallBack replaces what a scanned step that did not end done found with the
// base's part of it. Nothing is sent: the client keeps its own copy of that
// part. The step's record keeps the state it ended in.
func (k *carrier) fallBack(m string) {
	k.fellBack[m] = true
	sess := k.r.sess
	sess.dropModuleItems(m)
	sess.dropNotesOf(m, k.ruleModule)
	for n := range k.r.notes {
		if k.ruleModule[n.RuleID] == m {
			delete(k.r.notes, n)
		}
	}
	k.shell(m)
	kept, _, _ := k.keptItems(m)
	for _, it := range kept {
		k.carried[it.ID] = true
		sess.add(it)
	}
	k.notes(m)
	sess.setPart(m, k.partTime(m))
}

// dedupe leaves out a carried item whose path a scanned item of this session
// already offers, so that one path is never offered twice. A pending item that
// is left out is never sent, and its step's figures lose it.
func (k *carrier) dedupe() {
	scanned := map[string]bool{}
	for _, it := range k.r.sess.Items() {
		if !k.carried[it.ID] && it.Path != "" {
			scanned[it.Path] = true
		}
	}
	drop := map[string]bool{}
	for _, it := range k.r.sess.Items() {
		if k.carried[it.ID] && scanned[it.Path] {
			drop[it.ID] = true
		}
	}
	k.r.sess.dropItems(drop)
	for m, items := range k.pending {
		kept := items[:0:0]
		for _, it := range items {
			if scanned[it.Path] {
				k.goneN[m]++
				k.goneBytes[m] += it.SizeOnDisk
				continue
			}
			kept = append(kept, it)
		}
		k.pending[m] = kept
	}
}
