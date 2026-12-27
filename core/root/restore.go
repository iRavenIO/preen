package root

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/paths"

	"github.com/iRavenIO/preen/core/records"
)

// Restore. The person owns an item while it sits in
// their Trash: they can change it, and they can keep a descriptor on any of its
// files that can still write after a check. So Restore never gives an object of
// the Trash back to root and never renames it out of the Trash. It builds the
// item anew in root's own staging folder from the bytes it reads in the Trash,
// checks every file against the SHA-256 taken before the move and every entry
// against the record, gives the new tree the recorded owners, modes and times,
// and renames it into the old place. The item in the Trash stays where it is,
// owned by the person.
//
// Order: the engine is root and knows the person; the lock; the asked line; the
// record (a completed move of this person, not restored before, restorable);
// the old place (the root lists, the folder by handles and by its recorded
// identity, the name free); the item in the Trash by the recorded identity; the
// early check against the record of the hand-over (a cheap refusal with a clear
// message); the free space; the staging folder (root's alone, on the old
// place's volume, made by handles); the copy, checked entry by entry and byte by
// byte; the old place once more; the rename (exclusive, no link followed); the
// look at what the old place now holds; the outcome line. A failure before the
// rename leaves the old place and the Trash as they were, and clears what the
// attempt made in its staging folder. Nothing outside the staging folder is
// ever unlinked.

// restoreLoad is what a restore needs of the record of a move.
type restoreLoad struct {
	// damaged says that lines of root's log could not be read.
	damaged bool

	move records.RootRecord
	pre  preRecord
	post postRecord
}

// loadRestore reads the log and the entry record of a move, and checks them.
//
// The caller holds the lock, so no other run is going on, and an asked line of
// an earlier Restore that has no outcome is a Restore that died. If that one
// had made its rename (its moved line is in the log), the old place held the
// item and the move is not restored again by its id; the item is still in the
// person's Trash. One that died before its rename left only a partial copy in
// root's staging folder, and a Restore may be tried again.
func (m *Mover) loadRestore(id string, person Person) (_ *restoreLoad, out *problem) {
	lines, err := m.store.RootLines(id)
	// A damaged line hides no other line. What keeps a move from being put back
	// twice does not rest on the log alone: the marker of an earlier Restore,
	// the free old place and the identity of the item in the Trash are checked.
	damaged := errors.Is(err, records.ErrDamaged)
	defer func() {
		if damaged && out != nil {
			out.detail = joinDetail(out.detail, damagedNote)
		}
	}()
	if err != nil && !damaged {
		return nil, problemf(ReasonNoRecord, "root's log cannot be read: %v", err)
	}
	var l restoreLoad
	var failed, moved records.RootRecord
	have, ended := false, false
	var restoreLines []records.RootRecord
	var owner uint32
	for _, ln := range lines {
		if ln.Action == ActionMove && ln.ID == id && owner == 0 {
			owner = ln.Person
		}
		switch {
		case ln.Action == ActionMove && ln.ID == id && ln.State == records.RootDone:
			l.move, have, ended = ln, true, true
		case ln.Action == ActionMove && ln.ID == id && ln.State == records.RootMoved:
			moved = ln
		case ln.Action == ActionMove && ln.ID == id && (ln.State == records.RootFailed || ln.State == records.RootRefused):
			ended = true
			if ln.TrashedTo != "" {
				failed = ln
			}
		case ln.Action == ActionRestore && ln.Of == id:
			restoreLines = append(restoreLines, ln)
		}
	}
	// The person is checked before the state of the move, so that another
	// person learns nothing about a move that is not theirs.
	if owner != 0 && owner != person.UID() {
		return nil, problemf(ReasonNotYours, "this move was made for another person")
	}
	restored, crashed, _ := restoreHistory(restoreLines)
	switch {
	case restored:
		return nil, problemf(ReasonAlreadyRestored, "this move was put back before")
	case crashed:
		return nil, problemf(ReasonInterrupted, "an earlier Restore of this move stopped after it had put a copy in the old place and before it wrote its outcome: "+
			"look at the old place. Restore is not offered again for this move; what is in your Trash is yours")
	}
	switch {
	case !ended && moved.TrashedTo != "":
		return nil, problemf(ReasonUnfinished, "the move stopped after the item was renamed into your Trash and before it was handed over: "+
			"it is at %s and may still be owned by root; Restore is not available for it until its hand-over is finished", moved.TrashedTo)
	case !have && failed.TrashedTo != "":
		return nil, problemf(ReasonNoRecord, "the move ended as %s (%s) after something was renamed into your Trash, so there is no record to put it back from; look at %s",
			failed.State, failed.Reason, failed.TrashedTo)
	case !have:
		return nil, problemf(ReasonUnknownMove, "root's log has no completed move with this id")
	}
	if !l.move.Restorable {
		return nil, problemf(ReasonNotRestorable, "this move is not restorable: its record says so")
	}
	// A marker means an earlier Restore reached its rename and did not write
	// that it was done: the item may be back in its old place already.
	switch has, err := m.store.HasRestoreMarker(id); {
	case err != nil:
		// It cannot be told that no Restore ran: the safe reading is that one did.
		return nil, problemf(ReasonMayHaveBeenPutBack, "This may have been put back already. Look at its place. (The marker of an earlier Restore cannot be read: %v)", err)
	case has:
		return nil, problemf(ReasonMayHaveBeenPutBack, "This may have been put back already. Look at its place.")
	}
	read := func(stage string, into any) *problem {
		data, err := m.store.GetRestore(id, stage)
		switch {
		case errors.Is(err, records.ErrNoRestoreFile):
			return problemf(ReasonNoRecord, "the entry record (%s) is missing", stage)
		case err != nil:
			return problemf(ReasonNoRecord, "the entry record (%s) cannot be read: %v", stage, err)
		}
		if err := json.Unmarshal(data, into); err != nil {
			return problemf(ReasonNoRecord, "the entry record (%s) cannot be understood: %v", stage, err)
		}
		return nil
	}
	if pr := read("pre", &l.pre); pr != nil {
		return nil, pr
	}
	if pr := read("post", &l.post); pr != nil {
		return nil, pr
	}
	switch {
	case l.pre.Version != recordVersion || l.post.Version != recordVersion || l.pre.ID != id || l.post.ID != id:
		return nil, problemf(ReasonNoRecord, "the entry record is not this move's, or was made by another version of Preen")
	case !l.pre.Restorable || l.pre.Capped:
		return nil, problemf(ReasonNotRestorable, "Restore is not available for this item: %s", l.pre.Why)
	case l.pre.Person != person.UID() || l.pre.Place != l.move.Path:
		return nil, problemf(ReasonNoRecord, "the entry record does not match the log line")
	case !plainName(l.pre.Name) || l.pre.Name != filepath.Base(l.pre.Place):
		return nil, problemf(ReasonNoRecord, "the entry record does not match the log line: the name %q is not the name of %s", l.pre.Name, l.pre.Place)
	case l.post.TrashName == "" || len(l.post.Entries) == 0 || len(l.pre.Entries) != l.pre.Count:
		return nil, problemf(ReasonNoRecord, "the entry record is incomplete")
	}
	l.damaged = damaged
	return &l, nil
}

// plainName says whether name is one name of a folder: not empty, not "." or
// "..", no "/" and no NUL. The record is root's own, so this is a check that a
// damaged or forged record cannot send a call to another place.
func plainName(name string) bool {
	return name != "" && name != "." && name != ".." && !strings.ContainsAny(name, "/\x00")
}

// attributesClause is what the person is told about extended attributes, in
// every Restore text that says the copy was checked.
func attributesClause(had bool) string {
	if had {
		return "Extended attributes are not put back, and the item had some (resource forks and signatures kept in them are lost)"
	}
	return "Extended attributes are not put back (the item had none that were found)"
}

// restoreTarget is a restore that passed every check before the copy, held
// open.
type restoreTarget struct {
	l      *restoreLoad
	parent *chain
	trash  int
	itemFd int
	itemSt unix.Stat_t
	vol    uint64
}

func (t *restoreTarget) close() {
	if t.parent != nil {
		t.parent.close()
	}
	if t.trash >= 0 {
		unix.Close(t.trash)
	}
	if t.itemFd >= 0 {
		unix.Close(t.itemFd)
	}
}

// checkPlace checks the old place: it passes the root checker, its folder
// (opened by handles from the system root) is the one the item came from, and
// the name is free. held, when set, is the folder opened before, which the
// folder opened now must be.
func (m *Mover) checkPlace(l *restoreLoad, held *chain) (*chain, *problem) {
	checker, pr := m.checkerOnce()
	if pr != nil {
		return nil, pr
	}
	var v paths.RootVerdict
	if l.pre.Plugin {
		v = checker.CheckPlugin(l.pre.Place, l.pre.Person)
	} else {
		v = checker.CheckAct(l.pre.Place)
	}
	if !v.Allowed {
		return nil, problemf(reasonOf(v.Reason), "%s is not a place that may be acted on now: %s %s", l.pre.Place, v.Reason, v.Detail)
	}
	dir := dirOf(l.pre.Place)
	c, pr := openChain(dir)
	if pr != nil {
		return nil, pr
	}
	last := c.last()
	switch {
	case uint64(uint32(last.Dev)) != l.pre.ParentDev || last.Ino != l.pre.ParentIno:
		c.close()
		return nil, problemf(ReasonChanged, "the folder %s is not the one the item came from", dir)
	case held != nil && (held.last().Dev != last.Dev || held.last().Ino != last.Ino):
		c.close()
		return nil, problemf(ReasonChanged, "the folder %s changed during the Restore", dir)
	}
	if _, err := statEntry(c.fd, l.pre.Name); err == nil {
		c.close()
		return nil, problemf(ReasonPlaceTaken, "%s is not free", l.pre.Place)
	} else if !isNotExist(err) {
		c.close()
		return nil, problemf(ReasonMoveFailed, "%s cannot be looked at: %v", l.pre.Place, err)
	}
	return c, nil
}

// openRestoreTarget checks the old place and opens the item in the Trash.
func (m *Mover) openRestoreTarget(l *restoreLoad, person Person) (*restoreTarget, *problem) {
	t := &restoreTarget{l: l, trash: -1, itemFd: -1}
	fail := func(pr *problem) (*restoreTarget, *problem) { t.close(); return nil, pr }
	c, pr := m.checkPlace(l, nil)
	if pr != nil {
		return fail(pr)
	}
	t.parent = c
	last := c.last()
	t.vol = volumeID("source", &last)
	tfd, _, _, pr := openTrash(person, t.vol)
	if pr != nil {
		return fail(pr)
	}
	t.trash = tfd
	efd, est, err := openEntry(tfd, l.post.TrashName)
	if err != nil {
		switch {
		case errors.Is(err, errLink):
			return fail(problemf(ReasonLink, "the item in the Trash is a link now"))
		case isNotExist(err):
			return fail(problemf(ReasonGone, "the item is not in the Trash any more"))
		}
		return fail(problemf(ReasonMoveFailed, "the item in the Trash cannot be opened: %v", err))
	}
	t.itemFd, t.itemSt = efd, est
	if !l.pre.Item.identity().is(est) {
		return fail(problemf(ReasonChanged, "what is in the Trash under that name is not the item that was moved"))
	}
	return t, nil
}

func dirOf(p string) string {
	for i := len(p) - 1; i > 0; i-- {
		if p[i] == '/' {
			return p[:i]
		}
	}
	return "/"
}

func differProblem(err error) *problem {
	var d *differ
	if errors.As(err, &d) {
		return problemf(ReasonChanged, "the item in your Trash is not what was moved: %s", d.what)
	}
	return problemf(ReasonMoveFailed, "the item in your Trash could not be copied back: %v", err)
}

// spaceNeeded is the free space a copy of the item needs.
func spaceNeeded(pre preRecord) uint64 {
	return uint64(pre.Bytes) + uint64(pre.Count)*entryAllowance + spaceMargin
}

// checkSpace refuses a copy that does not fit on the volume of fd.
func checkSpace(fd int, pre preRecord) *problem {
	free, err := freeSpace(fd)
	if err != nil {
		return problemf(ReasonNoSpace, "the free space of the volume cannot be read: %v", err)
	}
	if need := spaceNeeded(pre); free < need {
		return problemf(ReasonNoSpace, "Restore makes a new copy of the item and needs %d MB free; the volume has %d MB", need>>20, free>>20)
	}
	return nil
}

// Restore puts the move with this id (a root log line's id, never a path) back
// in its old place, as a new copy built from the record. With DryRun it makes
// every check, including the early check and the read and hash of every file,
// and changes and writes nothing.
func (m *Mover) Restore(ctx context.Context, id string, o Options) (Result, error) {
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	r := newRun(m.store, ActionRestore, "", "", "")
	if !records.ValidRestoreID(id) {
		r.res.State, r.res.Reason = StateRefused, ReasonBadID
		r.res.Detail = "not the id of a move"
		return r.res, &MoveError{State: StateRefused, Reason: ReasonBadID, Detail: r.res.Detail}
	}
	r.rec.Of = id
	if o.DryRun {
		return m.dryRestore(ctx, r, id)
	}
	person, ok, err := m.gate(r)
	if !ok {
		return r.res, err
	}
	end, lerr := m.hold(ctx)
	if lerr != nil {
		res, err := r.refuse(ReasonBusy, lerr.Error())
		if err == nil {
			err = &MoveError{State: StateRefused, Reason: ReasonBusy, Detail: lerr.Error()}
		}
		return res, fmt.Errorf("%w: %w", ErrBusy, err)
	}
	defer end()
	// An id that is unknown, or is another person's, writes nothing: the lines
	// of a real request come only after the id is looked up for the person.
	if _, pr := m.loadRestore(id, person); pr != nil && writesNothing(pr) {
		return m.refuseQuietly(r, pr)
	}
	if ok, err := r.asked(); !ok {
		return r.res, err
	}
	l, pr := m.loadRestore(id, person)
	if pr != nil {
		return m.endRestore(r, pr)
	}
	r.res.Path, r.res.TrashedTo = l.pre.Place, l.move.TrashedTo
	r.rec.Path, r.rec.TrashedTo = l.pre.Place, l.move.TrashedTo
	t, pr := m.openRestoreTarget(l, person)
	if pr != nil {
		return m.endRestore(r, pr)
	}
	defer t.close()
	if err := earlyCheck(t.itemFd, l.post.Entries); err != nil {
		return m.endRestore(r, differProblem(err))
	}
	restoreStep("checked")
	if pr := checkSpace(t.parent.fd, l.pre); pr != nil {
		return m.endRestore(r, pr)
	}
	st, pr := openStaging(id, t.vol)
	if pr != nil {
		return m.endRestore(r, pr)
	}
	defer st.close()
	// From here a failure clears what the attempt made, and only that.
	failed := func(pr *problem) (Result, error) {
		if left, err := clearStaging(st); err != nil {
			pr.detail += fmt.Sprintf("; the partial copy could not be cleared in full (%v, %d entries left): an administrator can remove %s", err, left, st.path)
		}
		return m.endRestore(r, pr)
	}
	// crashAt stands for the engine dying at that moment: nothing more is done,
	// not even the outcome line.
	if err := crashAt(stageRestoreStaged); err != nil {
		return r.res, err
	}
	b := newBuilder(l.pre.Entries, st, t.vol)
	built, err := b.build(t.itemFd, &t.itemSt, l.pre.Name)
	if err != nil {
		return failed(differProblem(err))
	}
	if err := crashAt(stageRestoreBuilt); err != nil {
		return r.res, err
	}
	restoreStep("built")
	// The old place once more, from the system root by handles: the same folder
	// as before, still allowed, the name still free.
	again, pr := m.checkPlace(l, t.parent)
	if pr != nil {
		return failed(pr)
	}
	again.close()
	// The marker comes before the rename and is cleared only after the moved
	// line: an engine that dies in between leaves it, and the next Restore of
	// this move is refused (loadRestore).
	if err := m.store.PutRestoreMarker(id); err != nil {
		return failed(problemf(ReasonRecordFailed, "the marker of this Restore could not be written, so nothing was put back: %v", err))
	}
	restoreStep("rename")
	if err := eintr(func() error {
		return renameat(st.dir, l.pre.Name, t.parent.fd, l.pre.Name, unix.RENAME_EXCL|unix.RENAME_NOFOLLOW_ANY)
	}); err != nil {
		// Nothing was renamed: the marker goes.
		unmark := func(pr *problem) *problem {
			if cerr := m.store.ClearRestoreMarker(id); cerr != nil {
				pr.detail += "; the marker of this Restore could not be cleared, so it is not offered again: " + cerr.Error()
			}
			return pr
		}
		switch err {
		case unix.EEXIST:
			return failed(unmark(problemf(ReasonPlaceTaken, "%s was taken just now; nothing was put there", l.pre.Place)))
		case unix.EXDEV:
			return failed(unmark(problemf(ReasonOtherVolume, "the staging folder is not on the volume of %s", l.pre.Place)))
		}
		return failed(unmark(problemf(ReasonMoveFailed, "the copy could not be moved into %s: %v", l.pre.Place, err)))
	}
	// The rename is made: the old place holds the copy. A line says so before
	// anything else is done, so that an engine that dies from here on is never
	// asked to put the same move back a second time (see loadRestore). If the
	// line cannot be written the Restore goes on and says so.
	var movedNote string
	if err := r.line(records.RootMoved); err != nil {
		movedNote = "the line that says the copy was put in its place could not be written: " + err.Error()
	} else if cerr := m.store.ClearRestoreMarker(id); cerr != nil {
		movedNote = "the marker of this Restore could not be cleared, so it is not offered again: " + cerr.Error()
	}
	// cleared removes the emptied staging folder and says when it stayed.
	cleared := func(detail string) string {
		if left, cerr := clearStaging(st); cerr != nil {
			return joinDetail(detail, fmt.Sprintf("the empty staging folder %s was left (%v, %d entries)", st.path, cerr, left))
		}
		return detail
	}
	detail := "The item was made again in its old place from its record, and the contents of every file were checked byte for byte. " +
		attributesClause(l.pre.Attributes) + ". What is in your Trash at " + l.move.TrashedTo + " is yours to remove"
	if at, err := statEntry(t.parent.fd, l.pre.Name); err != nil || keyOf(&at) != keyOf(&built) {
		detail = joinDetail(detail, "but the name in the old place does not lead to the copy that was made: look at "+l.pre.Place)
		detail = cleared(detail)
		// The copy was renamed into the old place: whatever the name leads to now,
		// this is a failure, not a refusal.
		err := r.endAs(StateFailed, problemf(ReasonChanged, "%s", detail))
		return r.res, err
	}
	if err := crashAt(stageRestoreMoved); err != nil {
		return r.res, err
	}
	// The set-id bits are put back only now, after the last rename.
	if undone, serr := b.applySetID(t.parent.fd, l.pre.Name, person.GID()); serr != nil {
		detail = joinDetail(detail, fmt.Sprintf("%d set-id bits could not be put back (%v)", undone, serr))
	}
	if l.pre.Signing != nil {
		sentence, sig := restoredSignature(l.pre.Signing, l.pre.Place)
		r.res.Signature = sig
		detail = joinDetail(detail, sentence)
	}
	detail = cleared(detail)
	if movedNote != "" {
		detail = joinDetail(detail, movedNote)
	}
	if l.damaged {
		detail = joinDetail(detail, damagedNote)
	}
	return r.end(StateDone, "", detail)
}

// writesNothing says whether a problem of the lookup of a move is one of an id
// that is not the person's to ask about: no line is written for it.
func writesNothing(pr *problem) bool {
	return pr.reason == ReasonUnknownMove || pr.reason == ReasonNotYours
}

// refuseQuietly ends a request as refused with no line in root's log.
func (m *Mover) refuseQuietly(r *run, pr *problem) (Result, error) {
	r.res.State, r.res.Reason, r.res.Detail = StateRefused, pr.reason, pr.detail
	return r.res, &MoveError{State: StateRefused, Reason: pr.reason, Detail: pr.detail}
}

func (m *Mover) endRestore(r *run, pr *problem) (Result, error) {
	res, err := r.end(stateOf(pr.reason), pr.reason, pr.detail)
	if err != nil {
		return res, err
	}
	return res, &MoveError{State: stateOf(pr.reason), Reason: pr.reason, Detail: pr.detail}
}

// A dry run reads and hashes up to 256 MB of files that only root can read, so
// it takes the lock of the one root request at a time like a real Restore: while
// a run or another request holds it, a dry Restore is busy. It writes no line.
func (m *Mover) dryRestore(ctx context.Context, r *run, id string) (Result, error) {
	person, why := m.person()
	if why != "" {
		r.res.State, r.res.Reason, r.res.Detail = StateRefused, ReasonNoPerson, why
		return r.res, &MoveError{State: StateRefused, Reason: ReasonNoPerson, Detail: why}
	}
	fail := func(pr *problem) (Result, error) {
		r.res.State, r.res.Reason, r.res.Detail = stateOf(pr.reason), pr.reason, pr.detail
		return r.res, &MoveError{State: r.res.State, Reason: pr.reason, Detail: pr.detail}
	}
	end, lerr := m.hold(ctx)
	if lerr != nil {
		res, err := fail(problemf(ReasonBusy, "%v", lerr))
		return res, fmt.Errorf("%w: %w", ErrBusy, err)
	}
	defer end()
	l, pr := m.loadRestore(id, person)
	if pr != nil {
		return fail(pr)
	}
	r.res.Path, r.res.TrashedTo = l.pre.Place, l.move.TrashedTo
	t, pr := m.openRestoreTarget(l, person)
	if pr != nil {
		return fail(pr)
	}
	defer t.close()
	if err := earlyCheck(t.itemFd, l.post.Entries); err != nil {
		return fail(differProblem(err))
	}
	if pr := checkSpace(t.parent.fd, l.pre); pr != nil {
		return fail(pr)
	}
	if _, err := newBuilder(l.pre.Entries, nil, t.vol).build(t.itemFd, &t.itemSt, l.pre.Name); err != nil {
		return fail(differProblem(err))
	}
	r.res.State = StateWould
	r.res.Steps = []string{fmt.Sprintf("make the %d entries of %s again from your Trash (%s), with the contents of every file checked byte for byte, and put the copy in its old place; what is in your Trash stays there. %s",
		len(l.pre.Entries), l.pre.Place, l.move.TrashedTo, attributesClause(l.pre.Attributes))}
	return r.res, nil
}

// refusedUnasked says that a line refuses a request before its asked line was
// written, so it is not the outcome of an earlier one.
func refusedUnasked(ln records.RootRecord) bool {
	return ln.State == records.RootRefused &&
		(ln.Reason == ReasonBusy || ln.Reason == ReasonNeedsRoot || ln.Reason == ReasonNoPerson)
}

// restoreHistory reads the lines of the Restores of one move, oldest first. It
// says whether one finished (restored), whether one died after its rename (a
// moved line and no outcome, or an outcome of reason interrupted that
// Reconcile wrote for it: crashed), and whether the last attempt has no outcome
// (open: the caller's own, or one that died).
func restoreHistory(lines []records.RootRecord) (restored, crashed, open bool) {
	openMoved := false
	for _, ln := range lines {
		switch ln.State {
		case records.RootAsked:
			if open && openMoved {
				crashed = true
			}
			open, openMoved = true, false
		case records.RootMoved:
			openMoved = true
		case records.RootDone:
			restored, open, openMoved = true, false, false
		case records.RootFailed, records.RootRefused:
			if refusedUnasked(ln) {
				continue
			}
			if open && openMoved && ln.Reason == ReasonInterrupted {
				crashed = true
			}
			open, openMoved = false, false
		}
	}
	if open && openMoved {
		crashed = true
	}
	return restored, crashed, open
}
