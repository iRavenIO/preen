package helper

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"sync"
	"syscall"
	"time"

	"github.com/iRavenIO/preen/core/protect/ignore"
	"github.com/iRavenIO/preen/core/protect/scan"
)

// This file is the list of what the checks found, which the helper owns and the
// monitor only copies.
//
// Lock order: opMu or tableMu first, then the mutex of the list. The list's
// mutex may be taken while the mutex of the hub is held, never the other way
// round. No push is made under any of them: only under the connection's pushMu.

// KeepList keeps the files the person chose to keep, by hash and path.
type KeepList interface {
	Matcher() (ignore.Matcher, error)
	Add(ignore.Entry) error
	Remove(ignore.Entry) (bool, error)
}

const (
	maxHeld = 500
	// maxUnlisted bounds the versions counted beyond the list, maxStarted those
	// remembered until a check lists them.
	maxUnlisted = 10000
	maxStarted  = 1024
	// maxGone bounds the entries whose file was gone, goneFor is how long each
	// is remembered, and unlistedLook how many beyond the list are looked at in
	// one go.
	maxGone = 500
	// maxSaved is what the file holds: the list, what waits and what was
	// dropped lately, so that a full list still saves the rest.
	maxSaved = maxHeld + maxGone
	// maxToldVersions bounds the versions of one file remembered for release.
	maxToldVersions = 64
	goneFor         = 10 * time.Minute
	unlistedLook    = 500
	foundSlack      = 512
	// tableSlack is left free in each part of the table below MaxMessage.
	tableSlack = 1024

	groupMalware  = "malware"
	groupUnwanted = "unwanted"

	// noRules is the version of the rules before they are loaded.
	noRules = 0
)

var (
	errUnknownFinding = errors.New("there is no such finding")
	errChanged        = errors.New("The file changed since it was shown.")
	errKeepWrite      = errors.New("Preen could not save the choice. The file is still held.")
	errKeepRemove     = errors.New("Preen could not change the keep list.")
)

type heldEntry struct {
	id, path, sha256, family, rule, source, severity, desc, group string

	file        scan.FileID
	kept        bool
	keptLasts   bool
	found       time.Time
	lastStopped time.Time
	stopped     uint64
	// by is "team" or "cdhash" when a rule on the signature made the entry, and
	// value the signer it names. Both are empty for a finding in the content.
	by, value string
	// started says the program ran before its check ended.
	started bool
	// moved says the file left path and is somewhere else now. Nothing acts on
	// path then.
	moved bool
	// dirty says that a re-check is owed: none has decided since it was asked.
	dirty bool
	// told are the last versions the monitor has heard of, to release each.
	told []scan.FileID
}

// held says whether the file is stopped from starting and opening.
func (e *heldEntry) held() bool { return e.group == groupMalware && !e.kept }

func (e *heldEntry) keepEntry() ignore.Entry { return ignore.Entry{SHA256: e.sha256, Path: e.path} }

// finding is the answer of a check, or of a rule on the signature.
type finding struct {
	scan.CheckResult
	by, value string
}

// nodeKey names one file, whatever changes in it.
type nodeKey struct {
	dev uint32
	ino uint64
}

func nodeOf(id scan.FileID) nodeKey { return nodeKey{uint32(id.Dev), id.Ino} }

// goneEntry is an entry that left the list because its file was not at its path.
type goneEntry struct {
	e     *heldEntry
	since time.Time
}

type held struct {
	store KeepList
	log   func(string)
	// ruled gives the family of a signer the rules in force call malware.
	ruled func(by, value string) (string, bool)

	// opMu keeps a change of the keep list and the mark that follows it in one
	// piece, and guards unread.
	opMu   sync.Mutex
	unread bool // the store that cannot be read was logged

	// readMu lets movedTo read one file at a time, whoever asks.
	readMu sync.Mutex
	// same is what movedTo found the last time, so that an unchanged file is
	// not hashed again at every question of the app.
	sameMu sync.Mutex
	same   map[sameKey]keptAnswer

	// tableMu makes one table at a time, so that a table of older rules never
	// follows one of newer rules.
	tableMu sync.Mutex

	// mu guards what follows, and the event and the queue of every
	// connection.
	mu      sync.Mutex
	entries []*heldEntry // oldest first
	byPath  map[string][]*heldEntry
	// unlisted are the versions with no room on the list, which the monitor holds
	// all the same; oldest first in unlistedOrder.
	unlisted      map[versionKey]*heldEntry
	unlistedOrder []versionKey
	unlistedAt    int // where the next look for gone files goes on
	// started are files that ran before a check listed them.
	started      map[nodeKey]bool
	startedOrder []nodeKey
	// gone are the entries dropped lately, oldest first: a file that was moved
	// is found again as it was. They are neither shown nor counted.
	gone []goneEntry
	now  func() time.Time
	// restoring are the saved findings that no check has decided yet.
	restoring []*SavedFinding
	// dirtyFile says the saved file is behind; wake tells the writer.
	dirtyFile bool
	wake      chan struct{}
	seq       uint64
	target    *MonitorConn // the connection that gets the changes
}

func newHeld(store KeepList, log func(string)) *held {
	return &held{store: store, log: log, byPath: map[string][]*heldEntry{}, unlisted: map[versionKey]*heldEntry{},
		started: map[nodeKey]bool{}, wake: make(chan struct{}, 1), now: time.Now,
		ruled: func(string, string) (string, bool) { return "", false }}
}

// matcher reads the keep list. One that cannot be read is empty: the file is
// held. opMu is held.
func (h *held) matcher() ignore.Matcher {
	if h.store == nil {
		return nil
	}
	m, err := h.store.Matcher()
	if err != nil {
		if !h.unread {
			h.unread = true
			h.log("monitor: the keep list could not be read: " + err.Error())
		}
		return nil
	}
	h.unread = false
	return m
}

func newFindingID() string {
	var b [16]byte
	// crypto/rand does not fail on the systems Preen runs on.
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// sameVersion compares two identities. The device may come sign extended from
// one side and not from the other.
func sameVersion(a, b scan.FileID) bool {
	return uint32(a.Dev) == uint32(b.Dev) && a.Ino == b.Ino && a.Size == b.Size &&
		a.CtimeSec == b.CtimeSec && a.CtimeNsec == b.CtimeNsec
}

func sameNode(a, b scan.FileID) bool { return uint32(a.Dev) == uint32(b.Dev) && a.Ino == b.Ino }

type pathCase int

const (
	// fileSame is the same version, or an error that says nothing.
	fileSame pathCase = iota
	// fileGone is nothing there, not a plain file, or another file.
	fileGone
	// fileNewVersion is the same file with other content or attributes.
	fileNewVersion
)

// pathState says what lies at an entry's path, and its identity now. The device
// keeps the form the entry has, which is the one the monitor knows.
func pathState(identity func(string) (scan.FileID, error), path string, want scan.FileID) (scan.FileID, pathCase) {
	now, err := identity(path)
	if err != nil {
		var errno syscall.Errno
		if !errors.As(err, &errno) || errno == syscall.ENOENT || errno == syscall.ENOTDIR || errno == syscall.ELOOP {
			return want, fileGone
		}
		return want, fileSame
	}
	switch {
	case !sameNode(now, want):
		return want, fileGone
	case sameVersion(now, want):
		return want, fileSame
	}
	now.Dev = want.Dev
	return now, fileNewVersion
}

// add puts a harmful finding on the list and gives its entry, nil when there is
// no room. A file that is listed already, at the same path with the same device
// and inode, has its entry brought up to date. An entry of this file whose path
// it left comes along.
func (h *held) add(f finding, identity func(string) (scan.FileID, error)) *heldEntry {
	h.opMu.Lock()
	defer h.opMu.Unlock()

	// Which entries there are changes only under opMu.
	h.mu.Lock()
	var listed *heldEntry
	var others []*heldEntry
	for _, e := range h.byPath[f.Path] {
		if sameNode(e.file, f.ID) {
			listed = e
		} else {
			others = append(others, e)
		}
	}
	h.mu.Unlock()
	if listed != nil {
		return h.bringUp(listed, f)
	}

	for _, old := range others {
		if _, state := pathState(identity, old.path, old.file); state != fileGone {
			continue
		}
		elsewhere := movedElsewhere(old.file)
		h.mu.Lock()
		h.leftLocked(old, elsewhere)
		h.mu.Unlock()
	}
	if e := h.carry(f.Path, f.ID, identity); e != nil {
		return h.bringUp(e, f)
	}

	group := groupUnwanted
	if f.Verdict == scan.CheckMalware {
		group = groupMalware
	}
	e := &heldEntry{id: newFindingID(), path: f.Path, file: f.ID, sha256: f.SHA256, family: f.Family,
		rule: f.RuleID, source: f.Source, severity: f.Severity, desc: f.Desc, group: group, found: time.Now(),
		by: f.by, value: f.value}
	if h.lasts(e.sha256, e.path) {
		e.keptLasts = true
		e.kept = h.matcher().Has(e.sha256, e.path)
	}

	h.mu.Lock()
	defer h.mu.Unlock()
	h.resolveLocked(f.Path, f.ID)
	if !h.roomLocked() {
		// All are held. The monitor holds this one too; it is counted.
		h.unlistLocked(e)
		return nil
	}
	delete(h.unlisted, keyOf(e.path, e.file))
	h.insertLocked(e)
	h.takeStartedLocked(e)
	h.changedLocked()
	h.tellLocked(e)
	return e
}

// bringUp applies a finding to the entry of its file. opMu is held.
func (h *held) bringUp(e *heldEntry, f finding) *heldEntry {
	h.apply(e, f)
	h.mu.Lock()
	defer h.mu.Unlock()
	h.resolveLocked(f.Path, f.ID)
	if h.byIDLocked(e.id) != e {
		return nil
	}
	h.takeStartedLocked(e)
	return e
}

// roomLocked makes room for one entry. The oldest that is not held goes to the
// count beyond the list; false when all are held.
func (h *held) roomLocked() bool {
	if len(h.entries) < maxHeld {
		return true
	}
	for _, old := range h.entries {
		if !old.held() {
			h.removeLocked(old)
			h.unlistLocked(old)
			return true
		}
	}
	return false
}

// dropLocked takes an entry off the list whose file is not at its path, and
// remembers it for a while. A remembered entry is not shown and not counted.
func (h *held) dropLocked(e *heldEntry) {
	if h.byIDLocked(e.id) != e {
		return
	}
	h.removeLocked(e)
	h.rememberGoneLocked(e)
}

func (h *held) rememberGoneLocked(e *heldEntry) {
	h.forgetGoneLocked(nodeOf(e.file))
	if len(h.gone) >= maxGone {
		h.gone = h.gone[1:]
	}
	h.gone = append(h.gone, goneEntry{e, h.now()})
}

// expireLocked forgets what was dropped too long ago, so that a deleted file
// leaves the saved file too.
func (h *held) expireLocked() {
	now := h.now()
	for len(h.gone) > 0 && now.Sub(h.gone[0].since) >= goneFor {
		h.gone = h.gone[1:]
		h.changedLocked()
	}
}

func (h *held) goneLocked(node nodeKey) int {
	for i, g := range h.gone {
		if nodeOf(g.e.file) == node {
			return i
		}
	}
	return -1
}

func (h *held) forgetGoneLocked(node nodeKey) {
	if i := h.goneLocked(node); i >= 0 {
		h.gone = append(h.gone[:i:i], h.gone[i+1:]...)
		h.changedLocked()
	}
}

// listedAt says whether this version at this path is listed or counted.
func (h *held) listedAt(path string, id scan.FileID) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.versionLocked(path, id) != nil
}

// tellLocked sends the monitor what a new finding means for it.
func (h *held) tellLocked(e *heldEntry) {
	switch {
	case e.held():
		h.holdLocked(e)
	case e.group == groupMalware:
		// Kept: the monitor hears of it, so that the file's team or hash does
		// not deny it.
		h.releaseLocked(e)
	}
}

func (h *held) insertLocked(e *heldEntry) {
	h.entries = append(h.entries, e)
	h.byPath[e.path] = append(h.byPath[e.path], e)
}

func (h *held) unindexLocked(e *heldEntry) {
	l := h.byPath[e.path]
	for i, x := range l {
		if x == e {
			l = append(l[:i:i], l[i+1:]...)
			break
		}
	}
	if len(l) == 0 {
		delete(h.byPath, e.path)
	} else {
		h.byPath[e.path] = l
	}
}

// changedLocked notes a change of the list, for the app and for the saved file.
func (h *held) changedLocked() {
	h.seq++
	h.dirtyFile = true
	select {
	case h.wake <- struct{}{}:
	default:
	}
}

// lasts says whether a choice to keep this file can be stored.
func (h *held) lasts(sha256, path string) bool {
	return h.store != nil && sha256 != "" && ignore.Check(ignore.Entry{SHA256: sha256, Path: path}) == nil
}

// apply brings an entry up to a check that decided. opMu is held.
func (h *held) apply(e *heldEntry, f finding) {
	// path, sha256, file, by and value change only under opMu.
	moved := !sameVersion(e.file, f.ID)
	// A rule on the signature outlives a check of the same content: the check
	// reads no signature. Other content may be signed by another.
	otherContent := false
	if f.by == "" && e.by != "" {
		if moved && (e.sha256 == "" || f.SHA256 != e.sha256) {
			otherContent = true
		} else if family, ok := h.ruled(e.by, e.value); ok {
			f = ruleFinding(f.CheckResult, e.by, e.value, family)
		}
	}
	// With no hash, another version cannot be told to be the same content.
	same := f.SHA256 == e.sha256 && (e.sha256 != "" || !moved)
	lasts := h.lasts(f.SHA256, e.path)
	storeHas := !same && lasts && h.matcher().Has(f.SHA256, e.path)
	// A Keep made while the file was away, or one whose write failed, is
	// written now that the file is at a path.
	keptLasts := lasts
	if e.kept && same && !e.keptLasts && lasts {
		if err := h.store.Add(ignore.Entry{SHA256: f.SHA256, Path: e.path}); err != nil {
			h.log("monitor: the keep list could not be written: " + err.Error())
			keptLasts = false
		}
	}

	h.mu.Lock()
	defer h.mu.Unlock()
	e.dirty = false
	// A check of this file at this path: it is there again.
	h.backLocked(e)
	if f.Verdict == scan.CheckClean {
		h.removeLocked(e)
		switch {
		case otherContent:
			// Only the older versions: a release of the new one would let it
			// start against its signer.
			for _, old := range e.told {
				if !sameVersion(old, f.ID) {
					h.queueLocked(releaseMsg(old))
				}
			}
		case e.group == groupMalware:
			h.releaseLocked(e)
		}
		return
	}
	group := groupUnwanted
	if f.Verdict == scan.CheckMalware {
		group = groupMalware
	}
	if !moved && same && group == e.group && f.Family == e.family && f.RuleID == e.rule && f.by == e.by {
		if e.kept && e.keptLasts != keptLasts {
			e.keptLasts = keptLasts
			h.changedLocked()
		}
		return
	}
	wasHeld, wasMalware := e.held(), e.group == groupMalware
	file := f.ID
	file.Dev = e.file.Dev
	// Keep is by hash and path: other content is held again.
	e.kept = e.kept && same || storeHas
	e.file, e.sha256, e.keptLasts, e.group = file, f.SHA256, keptLasts, group
	e.family, e.rule, e.source, e.severity, e.desc = f.Family, f.RuleID, f.Source, f.Severity, f.Desc
	e.by, e.value = f.by, f.value
	// started stays: the program that ran is this file, and may still run.
	h.changedLocked()
	switch {
	case group == groupUnwanted:
		if wasMalware {
			h.releaseLocked(e)
		}
	case e.kept:
		if moved || !wasMalware {
			h.releaseLocked(e)
		}
	case moved || !wasHeld:
		// The older version is not released: the monitor holds by device and
		// inode.
		h.holdLocked(e)
	}
}

func (h *held) holdLocked(e *heldEntry) {
	e.told = append(e.told, e.file)
	// A program can change its own held file as often as it likes. The monitor
	// holds by device and inode, so the present version is what counts.
	if len(e.told) > maxToldVersions {
		e.told = slices.Delete(e.told, 0, len(e.told)-maxToldVersions)
	}
	h.queueLocked(holdMsg(e))
}

// releaseLocked releases every version the monitor has heard of.
func (h *held) releaseLocked(e *heldEntry) {
	for _, f := range e.told {
		if !sameVersion(f, e.file) {
			h.queueLocked(releaseMsg(f))
		}
	}
	h.queueLocked(releaseMsg(e.file))
	e.told = nil
}

// removeLocked takes an entry off the list. It pushes nothing. For a file that
// is gone from its path there must be no monitor_release: a file that was moved
// keeps its inode and must stay held, and the monitor forgets a deleted file
// itself on its unlink event.
func (h *held) removeLocked(old *heldEntry) {
	for i, e := range h.entries {
		if e == old {
			h.entries = append(h.entries[:i], h.entries[i+1:]...)
			h.unindexLocked(old)
			h.changedLocked()
			return
		}
	}
}

// prune drops the entries whose file is gone and gives the ids of those that
// are to be checked again. It looks at some of those beyond the list too.
func (h *held) prune(identity func(string) (scan.FileID, error)) (again []string) {
	h.opMu.Lock()
	defer h.opMu.Unlock()
	h.mu.Lock()
	h.expireLocked()
	all := append([]*heldEntry(nil), h.entries...)
	h.mu.Unlock()
	for _, e := range all {
		_, state := pathState(identity, e.path, e.file)
		elsewhere := state == fileGone && movedElsewhere(e.file)
		h.mu.Lock()
		switch {
		case state == fileGone:
			h.leftLocked(e, elsewhere)
		case state == fileNewVersion || e.dirty || e.moved:
			// One that came back to its path is read again before anything.
			h.backLocked(e)
			e.dirty = true
			again = append(again, e.id)
		}
		h.mu.Unlock()
	}
	h.pruneUnlisted(identity)
	return again
}

// pruneUnlisted drops gone files from the count beyond the list, a bounded
// number at a time, going round. opMu is held.
func (h *held) pruneUnlisted(identity func(string) (scan.FileID, error)) {
	h.mu.Lock()
	var keys []versionKey
	var entries []*heldEntry
	for range min(unlistedLook, len(h.unlistedOrder)) {
		if h.unlistedAt >= len(h.unlistedOrder) {
			h.unlistedAt = 0
		}
		k := h.unlistedOrder[h.unlistedAt]
		h.unlistedAt++
		if e := h.unlisted[k]; e != nil {
			keys, entries = append(keys, k), append(entries, e)
		}
	}
	h.mu.Unlock()
	for i, e := range entries {
		// path and file change only under opMu.
		if _, state := pathState(identity, e.path, e.file); state != fileGone {
			continue
		}
		h.mu.Lock()
		if h.unlisted[keys[i]] == e {
			delete(h.unlisted, keys[i])
			h.changedLocked()
		}
		h.mu.Unlock()
	}
}

// owedAll marks every entry for a re-check and gives their ids.
func (h *held) owedAll() (ids []string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, e := range h.entries {
		e.dirty = true
		ids = append(ids, e.id)
	}
	return ids
}

// recheck checks a listed file again with the identity it has now. It runs in
// the worker for changed files. What cannot be decided leaves the entry as it
// is, to be tried at the next prune or change of the rules.
func (m *MonitorHub) recheck(id string) {
	h := m.held
	h.mu.Lock()
	e := h.byIDLocked(id)
	var path string
	var file scan.FileID
	var moved bool
	if e != nil {
		path, file, moved = e.path, e.file, e.moved
	}
	h.mu.Unlock()
	if e == nil {
		return
	}
	now, state := pathState(m.checks.identity, path, file)
	// What lies at the old path of a moved file is not it.
	if moved && state == fileGone {
		return
	}
	var res scan.CheckResult
	if state != fileGone {
		var decided bool
		if res, decided = m.checks.again(path, now); !decided {
			return
		}
	}
	h.settle(e, file, state, res)
	h.flush()
}

// settle takes the result of a re-check, unless the entry was changed or left
// the list while the file was read.
func (h *held) settle(e *heldEntry, was scan.FileID, state pathCase, res scan.CheckResult) {
	h.opMu.Lock()
	defer h.opMu.Unlock()
	elsewhere := state == fileGone && movedElsewhere(was)
	h.mu.Lock()
	current := h.byIDLocked(e.id) == e && e.file == was
	if current && state == fileGone {
		h.leftLocked(e, elsewhere)
	}
	h.mu.Unlock()
	if current && state != fileGone {
		h.apply(e, finding{CheckResult: res})
	}
}

func (h *held) byIDLocked(id string) *heldEntry {
	for _, e := range h.entries {
		if e.id == id {
			return e
		}
	}
	return nil
}

// pathOf is the path of a listed finding.
func (h *held) pathOf(id string) (string, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if e := h.byIDLocked(id); e != nil {
		return e.path, true
	}
	return "", false
}

// keep releases one finding, when it is still what the person was shown. The
// keep list is written first: a write that fails leaves the file held.
func (h *held) keep(id, sha256, group string) error {
	h.opMu.Lock()
	defer h.opMu.Unlock()
	h.mu.Lock()
	e := h.byIDLocked(id)
	h.mu.Unlock()
	if e == nil {
		return errUnknownFinding
	}
	// sha256 and group change only under opMu, which stays held to the end.
	if e.sha256 != sha256 || e.group != group {
		return errChanged
	}
	// A moved file is not at the path the keep list would name, so its Keep is
	// written when the file is found again.
	moved := h.isMoved(id)
	if e.keptLasts && !moved {
		if err := h.store.Add(e.keepEntry()); err != nil {
			h.log("monitor: the keep list could not be written: " + err.Error())
			return errKeepWrite
		}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	e.kept = true
	e.keptLasts = e.keptLasts && !moved
	h.changedLocked()
	if e.group == groupMalware {
		h.releaseLocked(e)
	}
	return nil
}

// unkeep holds the file again, also when the keep list cannot be changed: that
// is the safe side, and the person is told.
func (h *held) unkeep(id string) error {
	h.opMu.Lock()
	defer h.opMu.Unlock()
	h.mu.Lock()
	e := h.byIDLocked(id)
	h.mu.Unlock()
	if e == nil {
		return errUnknownFinding
	}
	if h.isMoved(id) {
		return errChanged
	}
	var failed error
	if e.keptLasts {
		if _, err := h.store.Remove(e.keepEntry()); err != nil {
			h.log("monitor: the keep list could not be changed: " + err.Error())
			failed = errKeepRemove
		}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	e.kept = false
	h.changedLocked()
	if e.held() {
		h.holdLocked(e)
	}
	return failed
}

// judge puts the person's choice and the hold over the answer of a check.
func (h *held) judge(res scan.CheckResult) scan.CheckResult {
	h.mu.Lock()
	defer h.mu.Unlock()
	e := h.versionLocked(res.Path, res.ID)
	if e == nil {
		if u := h.unlisted[keyOf(res.Path, res.ID)]; u != nil {
			e = u
		}
	}
	switch {
	case e == nil:
	case e.kept:
		res.Verdict, res.Family = scan.CheckClean, ""
	case e.held():
		res.Verdict, res.Family = scan.CheckMalware, e.family
	}
	return res
}

// versionLocked is the entry of this version at this path.
func (h *held) versionLocked(path string, id scan.FileID) *heldEntry {
	for _, e := range h.byPath[path] {
		if sameVersion(e.file, id) {
			return e
		}
	}
	return nil
}

func (h *held) seqNow() uint64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.seq
}

func unixOrZero(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.Unix()
}

// found is the list as the app is told it. When it does not fit in one message
// the newest are given and the others are counted in more.
// A moved file is given only when asked for: an app that does not know the
// field reads every item strictly.
func (h *held) found(ctx context.Context, id string, moved bool) []byte {
	var to map[string]string
	if moved {
		to = h.movedTo(ctx)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	msg := monitorFoundMsg{head: head{ID: id, Type: OpMonitorFound}, Seq: h.seq, Items: []foundItem{}}
	// foundSlack is more than the message takes around its items.
	listed := make([]*heldEntry, 0, len(h.entries))
	for _, e := range h.entries {
		if moved || !e.moved {
			listed = append(listed, e)
		}
	}
	size, first := foundSlack, len(listed)
	items := make([]foundItem, len(listed))
	for first > 0 {
		e := listed[first-1]
		by := e.by
		if by == "" {
			by = byFile
		}
		it := foundItem{ID: e.id, Path: e.path, Family: e.family, Group: e.group,
			Severity: e.severity, Source: e.source, Description: clip(e.desc), SHA256: e.sha256,
			Held: e.held(), Kept: e.kept, KeptLasts: e.keptLasts, Found: unixOrZero(e.found),
			LastStopped: unixOrZero(e.lastStopped), Stopped: e.stopped, Started: e.started, By: by, Moved: e.moved}
		if e.moved {
			it.MovedTo = to[e.id]
		}
		if size += len(marshal(it)) + 1; size > MaxMessage {
			break
		}
		first--
		items[first] = it
	}
	msg.Items = append(msg.Items, items[first:]...)
	// What a restart left to be judged counts too.
	msg.More = uint64(first + len(h.unlisted) + len(h.restoring))
	return marshal(msg)
}

// queueLocked puts a change in line for the monitor that has said hello. With
// none, the next table tells.
func (h *held) queueLocked(b []byte) {
	if c := h.target; c != nil && !c.dead.Load() {
		c.queue = append(c.queue, b)
	}
}

// flush sends what waits for the monitor, in order. It is called with no lock
// held.
func (h *held) flush() {
	h.mu.Lock()
	c := h.target
	h.mu.Unlock()
	if c != nil {
		h.send(c)
	}
}

func (h *held) send(c *MonitorConn) {
	c.pushMu.Lock()
	defer c.pushMu.Unlock()
	for {
		h.mu.Lock()
		if len(c.queue) == 0 || c.dead.Load() {
			h.mu.Unlock()
			return
		}
		b, event := c.queue[0], c.event
		c.queue = c.queue[1:]
		h.mu.Unlock()
		event(b)
	}
}

// stop returns when no push of the connection is going on; none starts after,
// because the caller has marked it dead. The transport frees the connection
// right after Close.
func (h *held) stop(c *MonitorConn) {
	c.pushMu.Lock()
	defer c.pushMu.Unlock()
	h.mu.Lock()
	defer h.mu.Unlock()
	c.queue, c.event = nil, nil
	if h.target == c {
		h.target = nil
	}
}

// sendTable puts the whole table in line. With c and event it is the hello of
// c, which gets the changes from now on; without, the rules changed. The list
// is copied and c subscribed in one step, so a change made meanwhile follows
// the table and is not lost.
func (m *MonitorHub) sendTable(c *MonitorConn, event func([]byte)) {
	h := m.held
	h.tableMu.Lock()
	rules, teams, hashes := m.checks.ruleSet()
	h.mu.Lock()
	if c != nil && !c.dead.Load() {
		c.event, h.target = event, c
	}
	if t := h.target; t != nil && !t.dead.Load() && (c == nil || c == t) {
		t.queue = append(t.queue, h.tableLocked(rules, teams, hashes)...)
	}
	h.mu.Unlock()
	h.tableMu.Unlock()
	h.flush()
}

// tableLocked makes the parts of monitor_table, each below MaxMessage bytes.
func (h *held) tableLocked(rules uint64, teams, hashes map[string]string) [][]byte {
	var parts []*monitorTableMsg
	var part *monitorTableMsg
	size := 0
	next := func() {
		part = newTableMsg(rules, len(parts))
		parts = append(parts, part)
		size = tableSlack
	}
	// room starts a new part when v does not fit in this one.
	room := func(v ...any) {
		n := len(v)
		for _, x := range v {
			b, _ := json.Marshal(x)
			n += len(b)
		}
		if size+n > MaxMessage {
			next()
		}
		size += n
	}
	next()
	// The table is all the monitor knows of the list.
	for _, e := range h.entries {
		if e.group == groupMalware {
			e.told = []scan.FileID{e.file}
		}
	}
	for k, v := range teams {
		room(k, v)
		part.Teams[k] = v
	}
	for k, v := range hashes {
		room(k, v)
		part.CDHashes[k] = v
	}
	all := append([]*heldEntry(nil), h.entries...)
	for _, k := range h.unlistedOrder {
		if e := h.unlisted[k]; e != nil {
			all = append(all, e)
		}
	}
	for _, e := range all {
		switch {
		case e.held():
			f := heldFileOf(e)
			room(f)
			part.Held = append(part.Held, f)
		case e.group == groupMalware:
			f := identityOfMsg(e.file)
			room(f)
			part.Kept = append(part.Kept, f)
		}
	}
	part.Last = true
	out := make([][]byte, len(parts))
	for i, p := range parts {
		out[i] = marshal(p)
	}
	return out
}

// appRequest answers the app's ops on the list, after the gate.
func (m *MonitorHub) appRequest(req Request) []byte {
	return m.appRequestCtx(context.Background(), req)
}

// appRequestCtx is appRequest for a client whose going stops the reads of a
// monitor_found.
func (m *MonitorHub) appRequestCtx(ctx context.Context, req Request) []byte {
	var err error
	switch req.Op {
	case OpMonitorFound:
		// Answered at once: a re-check is left to the worker.
		for _, id := range m.held.prune(m.checks.identity) {
			m.checks.recheck(id)
		}
		return m.held.found(ctx, req.ID, req.Moved)
	case OpMonitorKeep:
		err = m.held.keep(req.Finding, req.SHA256, req.Group)
	case OpMonitorUnkeep:
		err = m.held.unkeep(req.Finding)
	case OpMonitorForget:
		err = m.held.forget(req.Finding)
	}
	m.held.flush()
	switch {
	case errors.Is(err, errUnknownFinding):
		return errReply(req.ID, CodeUnknownFinding, err.Error())
	case errors.Is(err, errChanged):
		return errReply(req.ID, CodeChanged, err.Error())
	case err != nil:
		return errReply(req.ID, CodeFailed, err.Error())
	}
	return marshal(head{ID: req.ID, Type: "ok"})
}
