package helper

import (
	"slices"
	"time"

	"github.com/iRavenIO/preen/core/protect/ignore"
	"github.com/iRavenIO/preen/core/protect/scan"
)

// This file is what happens when the monitor tells of a file the list may not
// have: a refused start or open, and a program that ran before its check ended.
// The path of such a message is only a place to look.

const (
	maxLooks  = 1024
	lookEvery = 10 * time.Second
	// ruleSource is the source of a finding made from a rule on the signature.
	ruleSource = "preen"
)

// versionKey names one version at one path, whatever the form of the device.
type versionKey struct {
	path string
	id   scan.FileID
}

func keyOf(path string, id scan.FileID) versionKey {
	id.Dev = uint64(uint32(id.Dev))
	return versionKey{path, id}
}

// look is a file to be checked for the list.
type look struct {
	path      string
	id        scan.FileID
	by, value string
	stops     uint64
	last      time.Time
}

// look puts a file in line, one per path. What does not fit is dropped: the
// next stop of the file brings it again.
func (k *checks) look(l look) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.closed {
		return
	}
	old := k.looks[l.path]
	switch {
	case old == nil:
		if len(k.lookOrder) >= maxLooks {
			return
		}
		k.looks[l.path] = &l
		k.lookOrder = append(k.lookOrder, l.path)
	case sameVersion(old.id, l.id):
		old.stops += l.stops
		if l.stops > 0 {
			old.by, old.value, old.last = l.by, l.value, l.last
		}
	default:
		*old = l
	}
	k.cond.Broadcast()
}

// restore puts saved findings in line, each once.
func (k *checks) restore(list []*SavedFinding) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.closed {
		return
	}
	for _, f := range list {
		if !slices.Contains(k.restores, f) {
			k.restores = append(k.restores, f)
		}
	}
	k.cond.Broadcast()
}

// ruled gives the family of a signer the rules in force call malware.
func (m *MonitorHub) ruled(by, value string) (string, bool) {
	_, teams, hashes := m.checks.ruleSet()
	set := teams
	if by == byCDHash {
		set = hashes
	}
	family, ok := set[value]
	return family, ok
}

func ruleFinding(read scan.CheckResult, by, value, family string) finding {
	return finding{CheckResult: scan.CheckResult{Verdict: scan.CheckMalware, ID: read.ID, Path: read.Path,
		SHA256: read.SHA256, Family: family, Source: ruleSource, Severity: groupMalware}, by: by, value: value}
}

// signed makes the finding of a rule on the signature, with the hash the
// checker reads.
func (m *MonitorHub) signed(path string, id scan.FileID, by, value, family string) finding {
	res := m.checks.read(path, id)
	res.ID, res.Path = id, path
	return ruleFinding(res, by, value, family)
}

// look checks a file the monitor told of and lists it. It runs in the worker
// for changed files.
func (m *MonitorHub) look(l look) {
	h := m.held
	defer h.flush()
	now, err := m.checks.identity(l.path)
	if err != nil || !sameVersion(now, l.id) {
		return
	}
	var family string
	if l.by != "" {
		var ok bool
		if family, ok = m.ruled(l.by, l.value); !ok {
			m.log("monitor: a refusal by a " + l.by + " that no rule names was dropped")
			return
		}
	}
	if e := h.follow(l, m.checks.identity); e != nil && sameVersion(e.file, l.id) && (l.by == "" || e.group == groupMalware) {
		h.count(e, l)
		return
	}
	var f finding
	switch res, known := m.checks.remembered(l.id); {
	case l.by != "":
		f = m.signed(l.path, l.id, l.by, l.value, family)
	case known:
		res.ID, res.Path = l.id, l.path
		f = finding{CheckResult: res}
	case l.stops == 0:
		// A start alone reads nothing: its check lists the file.
		return
	default:
		res, decided := m.checks.again(l.path, l.id)
		if !decided {
			return
		}
		if res.Verdict == scan.CheckClean {
			res.ID, res.Path = l.id, l.path
			h.clean(finding{CheckResult: res}, m.checks.identity)
			return
		}
		f = finding{CheckResult: res}
	}
	if e := h.add(f, m.checks.identity); e != nil {
		h.count(e, l)
	}
}

// follow brings the entry of this file to the path a look found it at.
func (h *held) follow(l look, identity func(string) (scan.FileID, error)) *heldEntry {
	h.opMu.Lock()
	defer h.opMu.Unlock()
	return h.carry(l.path, l.id, identity)
}

// carry takes the entry of this file along to path, when nothing of it is left
// where it was: one on the list, one dropped lately, or a saved one not judged
// yet. It keeps its id, choice and counts. A kept file stays kept under its new
// path, and only it. opMu is held.
func (h *held) carry(path string, id scan.FileID, identity func(string) (scan.FileID, error)) *heldEntry {
	node := nodeOf(id)
	h.mu.Lock()
	h.expireLocked()
	all := append([]*heldEntry(nil), h.entries...)
	var e *heldEntry
	if i := h.goneLocked(node); i >= 0 {
		e = h.gone[i].e
	}
	saved := append([]*SavedFinding(nil), h.restoring...)
	h.mu.Unlock()
	left := func(e *heldEntry) bool {
		_, state := pathState(identity, e.path, e.file)
		return state == fileGone
	}
	listed := false
	for _, x := range all {
		if x.path != path && sameNode(x.file, id) && left(x) {
			e, listed = x, true
			break
		}
	}
	for _, s := range saved {
		if e != nil {
			break
		}
		if file := s.file(); sameNode(file, id) {
			if _, state := pathState(identity, s.Path, file); s.Path == path || state == fileGone {
				e = h.entryOf(s)
			}
		}
	}
	if e == nil {
		return nil
	}
	lasts := h.lasts(e.sha256, path)
	// A kept file is written under its path when it came to another one, and
	// when its Keep was never written.
	if e.kept && (e.path != path || !e.keptLasts) && lasts {
		if err := h.store.Add(ignore.Entry{SHA256: e.sha256, Path: path}); err != nil {
			h.log("monitor: the keep list could not be written: " + err.Error())
			lasts = false
		} else if e.keptLasts {
			if _, err := h.store.Remove(e.keepEntry()); err != nil {
				h.log("monitor: the keep list could not be changed: " + err.Error())
			}
		}
	}

	h.mu.Lock()
	defer h.mu.Unlock()
	if listed {
		h.unindexLocked(e)
		h.backLocked(e)
		e.path, e.keptLasts = path, lasts
		h.byPath[path] = append(h.byPath[path], e)
	} else {
		if !h.roomLocked() {
			return nil
		}
		h.forgetGoneLocked(node)
		h.resolveLocked(e.path, e.file)
		e.path, e.keptLasts = path, lasts
		h.insertLocked(e)
	}
	h.takeStartedLocked(e)
	h.changedLocked()
	h.tellLocked(e)
	return e
}

// entryOf makes the entry of a saved finding that no check has judged. opMu is
// held.
func (h *held) entryOf(s *SavedFinding) *heldEntry {
	e := &heldEntry{id: s.ID, path: s.Path, file: s.file(), sha256: s.SHA256, family: s.Family, group: s.Group,
		by: s.By, value: s.Value, stopped: s.Stopped, started: s.Started, found: time.Now(), dirty: true}
	if s.Found > 0 {
		e.found = time.Unix(s.Found, 0)
	}
	if s.LastStopped > 0 {
		e.lastStopped = time.Unix(s.LastStopped, 0)
	}
	if h.lasts(e.sha256, e.path) {
		e.keptLasts = true
		e.kept = h.matcher().Has(e.sha256, e.path)
	}
	return e
}

// clean takes a clean answer for a file: to its entry, also one that was dropped
// lately or whose path it left, which comes along first. Without that the
// monitor would go on holding a file that is no longer harmful.
func (h *held) clean(f finding, identity func(string) (scan.FileID, error)) {
	h.cleared(f.Path, f.ID)
	h.opMu.Lock()
	defer h.opMu.Unlock()
	node := nodeOf(f.ID)
	h.mu.Lock()
	var e *heldEntry
	known := h.goneLocked(node) >= 0
	for _, x := range h.entries {
		if sameNode(x.file, f.ID) {
			known = true
			if x.path == f.Path {
				e = x
			}
		}
	}
	h.mu.Unlock()
	if !known {
		return
	}
	if e == nil {
		if e = h.carry(f.Path, f.ID, identity); e == nil {
			h.mu.Lock()
			defer h.mu.Unlock()
			// No room on the list, so it cannot come along.
			if i := h.goneLocked(node); i >= 0 {
				old := h.gone[i].e
				h.forgetGoneLocked(node)
				if old.group == groupMalware && old.by == "" {
					h.releaseLocked(old)
				}
			}
			return
		}
	}
	// A remembered answer has no hash, so it cannot say whether the content is
	// still what a rule on the signature was about. The next look reads it.
	if e.by != "" && f.SHA256 == "" {
		return
	}
	h.apply(e, f)
}

func (h *held) count(e *heldEntry, l look) {
	if l.stops == 0 {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	e.stopped += l.stops
	e.lastStopped = l.last
	h.changedLocked()
}

// cleared releases a version with no room on the list that a check now calls
// clean.
func (h *held) cleared(path string, id scan.FileID) {
	h.mu.Lock()
	defer h.mu.Unlock()
	k := keyOf(path, id)
	if e := h.unlisted[k]; e != nil {
		delete(h.unlisted, k)
		h.queueLocked(releaseMsg(e.file))
		h.changedLocked()
	}
}

// unlistLocked counts a version that has no room on the list, once while it is
// remembered, and tells the monitor to hold it. The oldest is forgotten first.
func (h *held) unlistLocked(e *heldEntry) {
	k := keyOf(e.path, e.file)
	if _, had := h.unlisted[k]; had {
		return
	}
	for len(h.unlisted) >= maxUnlisted {
		delete(h.unlisted, h.unlistedOrder[0])
		h.unlistedOrder = h.unlistedOrder[1:]
	}
	// Keys that left the map stay in the order until there are too many.
	if len(h.unlistedOrder) >= 2*maxUnlisted {
		live, seen := h.unlistedOrder[:0:0], map[versionKey]bool{}
		for _, o := range h.unlistedOrder {
			if h.unlisted[o] != nil && !seen[o] {
				live, seen[o] = append(live, o), true
			}
		}
		h.unlistedOrder = live
	}
	h.unlisted[k] = e
	h.unlistedOrder = append(h.unlistedOrder, k)
	h.changedLocked()
	// An entry that left the list was told of already.
	if len(e.told) == 0 {
		h.tellLocked(e)
	}
}

// stoppedAt counts a denied start or open on the entry of this version. With
// none it gives the file to look at.
func (h *held) stoppedAt(path string, id scan.FileID, by, value string) *look {
	h.mu.Lock()
	defer h.mu.Unlock()
	// A rule on the signature makes a listed unwanted file malware.
	if e := h.versionLocked(path, id); e != nil && (by == "" || e.group == groupMalware) {
		e.stopped++
		e.lastStopped = time.Now()
		h.changedLocked()
		return nil
	}
	return &look{path: path, id: id, by: by, value: value, stops: 1, last: time.Now()}
}

// startedAt marks the entry of this file, whatever changed in it. With none it
// is remembered for the check that lists it.
func (h *held) startedAt(path string, id scan.FileID) *look {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, e := range h.byPath[path] {
		if !sameNode(e.file, id) {
			continue
		}
		if !e.started {
			e.started = true
			h.changedLocked()
		}
		return nil
	}
	k := nodeOf(id)
	if !h.started[k] {
		if len(h.startedOrder) >= maxStarted {
			delete(h.started, h.startedOrder[0])
			h.startedOrder = h.startedOrder[1:]
		}
		h.started[k] = true
		h.startedOrder = append(h.startedOrder, k)
	}
	return &look{path: path, id: id}
}

func (h *held) takeStartedLocked(e *heldEntry) {
	k := nodeOf(e.file)
	if h.started[k] && !e.started {
		e.started = true
		h.changedLocked()
	}
	delete(h.started, k)
}

// lookForGone drops the listed files that are no longer there, at most every
// ten seconds. It reads identities only. There is no release: a file that was
// moved keeps its identity and must stay held. What changed, and what a restart
// left to be judged, goes in line to be checked.
func (m *MonitorHub) lookForGone() {
	now := time.Now
	if m.cfg.Now != nil {
		now = m.cfg.Now
	}
	m.lookMu.Lock()
	defer m.lookMu.Unlock()
	if t := now(); m.looked.IsZero() || t.Sub(m.looked) >= lookEvery {
		m.looked = t
		for _, id := range m.held.prune(m.checks.identity) {
			m.checks.recheck(id)
		}
		if again := m.held.retries(); len(again) > 0 {
			m.checks.restore(again)
		}
	}
}
