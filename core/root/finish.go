package root

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"

	"golang.org/x/sys/unix"

	"gitlab.com/koushamad/preen/core/records"
)

// Finish completes the hand-over of a move that stopped between its rename into
// the person's Trash and its outcome line (root helper design 6.5, "crashes").
// Such a move has a moved line and no outcome. The item is in the person's Trash
// and may still be root's; the entry record made before the move (the "pre"
// record) names every entry of it by device, inode and creation time, which is
// all the hand-over needs.
//
// Order: the engine is root and knows the person; the lock; the asked line; the
// lines and the record (a move of this person with a moved line and no outcome,
// whose Trash place is a plain name directly in the person's Trash); the
// person's Trash, opened from the home in the user database with no link; the
// item in it, opened with no link, which must be the object that was moved
// (device, inode, kind and creation time); the hand-over through that
// descriptor, entry by entry by matched identity, exactly as at the move; the
// record after the hand-over; the outcome line of the move, which then holds
// what a finished move holds, and the outcome line of the Finish. Nothing is
// deleted or renamed, and the name in the Trash is never used after it was
// matched. With DryRun it makes every check up to the open of the item and
// writes and changes nothing.
func (m *Mover) Finish(ctx context.Context, id string, o Options) (Result, error) {
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	r := newRun(m.store, ActionFinish, "", "", "")
	if !records.ValidRestoreID(id) {
		r.res.State, r.res.Reason, r.res.Detail = StateRefused, ReasonBadID, "not the id of a move"
		return r.res, &MoveError{State: StateRefused, Reason: ReasonBadID, Detail: r.res.Detail}
	}
	r.rec.Of = id
	var person Person
	if o.DryRun {
		p, why := m.person()
		if why != "" {
			r.res.State, r.res.Reason, r.res.Detail = StateRefused, ReasonNoPerson, why
			return r.res, &MoveError{State: StateRefused, Reason: ReasonNoPerson, Detail: why}
		}
		person = p
	} else {
		p, ok, err := m.gate(r)
		if !ok {
			return r.res, err
		}
		person = p
	}
	end, lerr := m.hold(ctx)
	if lerr != nil {
		pr := problemf(ReasonBusy, "%v", lerr)
		if o.DryRun {
			r.res.State, r.res.Reason, r.res.Detail = stateOf(pr.reason), pr.reason, pr.detail
			return r.res, fmt.Errorf("%w: %w", ErrBusy, &MoveError{State: r.res.State, Reason: pr.reason, Detail: pr.detail})
		}
		res, err := r.refuse(ReasonBusy, lerr.Error())
		if err == nil {
			err = &MoveError{State: StateRefused, Reason: ReasonBusy, Detail: lerr.Error()}
		}
		return res, fmt.Errorf("%w: %w", ErrBusy, err)
	}
	defer end()
	if !o.DryRun {
		if _, pr := m.loadFinish(id, person); pr != nil && writesNothing(pr) {
			return m.refuseQuietly(r, pr)
		}
		if ok, err := r.asked(); !ok {
			return r.res, err
		}
	}
	done := func(pr *problem) (Result, error) {
		if o.DryRun {
			r.res.State, r.res.Reason, r.res.Detail = stateOf(pr.reason), pr.reason, pr.detail
			return r.res, &MoveError{State: r.res.State, Reason: pr.reason, Detail: pr.detail}
		}
		return m.endRestore(r, pr)
	}
	l, pr := m.loadFinish(id, person)
	if pr != nil {
		return done(pr)
	}
	r.res.Path, r.res.TrashedTo = l.pre.Place, l.moved.TrashedTo
	r.rec.Path, r.rec.TrashedTo = l.pre.Place, l.moved.TrashedTo
	tfd, _, _, pr := openTrash(person, l.pre.Item.Dev)
	if pr != nil {
		return done(pr)
	}
	defer unix.Close(tfd)
	efd, est, err := openEntry(tfd, l.name)
	if err != nil {
		if isNotExist(err) {
			return done(problemf(ReasonGone, "%s is not in your Trash any more, so there is nothing to finish", l.moved.TrashedTo))
		}
		return done(problemf(ReasonMoveFailed, "%s cannot be opened: %v", l.moved.TrashedTo, err))
	}
	defer unix.Close(efd)
	if !l.pre.Item.identity().is(est) {
		return done(problemf(ReasonChanged, "%s is not the object that was moved: it was replaced after the move, and it is not handed over", l.moved.TrashedTo))
	}
	restorable := l.pre.Restorable && !l.pre.Capped
	if o.DryRun {
		r.res.State = StateWould
		r.res.Steps = []string{fmt.Sprintf("give %s and what is inside it to you (the %d entries of its record), as the move would have; nothing is moved, deleted or renamed", l.moved.TrashedTo, len(l.pre.Entries))}
		return r.res, nil
	}
	ids := make(map[fileKey]stamp, len(l.pre.Entries))
	for _, e := range l.pre.Entries {
		ids[fileKey{e.Dev, e.Ino}] = stamp{e.BSec, e.BNsec}
	}
	// A Finish that stopped after it stored the post record left the item
	// handed over already. When that record is of this move, agrees with the
	// pre record, and the item in the Trash is still exactly as it describes,
	// it is reused and the item is not handed over again (design phase 1,
	// section 3.4). Any other post record is not reused.
	var ho handedOver
	var herr error
	reused := false
	if restorable {
		if old, ok := m.reusablePost(id, l.name, l.pre.Entries); ok && earlyCheck(efd, old.Entries) == nil {
			ho, reused = handedOver{left: old.Left, post: old.Entries}, true
		}
	}
	if !reused {
		ho, herr = handOverRecord(efd, person.UID(), person.GID(), ids, restorable)
	}
	stopped := errors.Is(herr, errGiveStopped)
	if herr != nil && !stopped {
		r.res.Left = ho.left
		return m.endRestore(r, problemf(ReasonNotGiven, "%s could not be given to you: %v", l.moved.TrashedTo, herr))
	}
	r.res.Left, r.res.GiveStopped = ho.left, stopped
	detail := leftDetail(handed{left: ho.left, stopped: stopped}, maxSurveyEntries)
	if stopped || l.pre.Capped {
		restorable = false
		detail = joinDetail(detail, "the hand-over could not cover every entry, so Restore is not available for it")
	}
	if restorable && !reused {
		post := postRecord{Version: recordVersion, ID: id, TrashName: l.name, Left: ho.left, Stopped: stopped, Entries: ho.post}
		data, jerr := json.Marshal(post)
		if jerr == nil {
			jerr = m.store.PutRestore(id, "post", data)
		}
		if jerr != nil && errors.Is(jerr, unix.EEXIST) {
			jerr = errors.New("an entry record from before is there and does not match this move or the item in the Trash")
		}
		if jerr != nil {
			restorable = false
			detail = joinDetail(detail, "the entry record could not be stored, so Restore is not available: "+jerr.Error())
		}
	} else if l.pre.Why != "" {
		detail = joinDetail(detail, "Restore is not available for it: "+l.pre.Why)
	}
	// The move now has its outcome, as if it had finished: Restore reads it.
	mv := records.RootRecord{Action: ActionMove, State: records.RootDone, Person: person.UID(), Path: l.pre.Place,
		TrashedTo: l.moved.TrashedTo, ID: id, Entries: l.pre.Count, Restorable: restorable,
		Detail: joinDetail("the hand-over was finished afterwards by Finish", detail)}
	if err := m.store.AppendRoot(mv); err != nil {
		return r.fail(ReasonLogFailed, "the hand-over was finished, but the outcome line of the move could not be written: "+err.Error())
	}
	r.res.ID, r.res.Entries, r.res.Restorable = id, l.pre.Count, restorable
	return r.end(StateDone, "", joinDetail("The hand-over of "+l.moved.TrashedTo+" to you is finished", detail))
}

// finishLoad is what a Finish needs of a stopped move.
type finishLoad struct {
	moved records.RootRecord
	pre   preRecord
	name  string // the item's name in the person's Trash
}

// loadFinish reads the log and the entry record of a move that stopped in its
// hand-over, and checks them.
func (m *Mover) loadFinish(id string, person Person) (*finishLoad, *problem) {
	lines, err := m.store.RootLines(id)
	if err != nil {
		return nil, problemf(ReasonNoRecord, "root's log cannot be read: %v", err)
	}
	var l finishLoad
	haveMoved, ended := false, false
	var owner uint32
	for _, ln := range lines {
		if ln.Action == ActionMove && ln.ID == id && owner == 0 {
			owner = ln.Person
		}
		switch {
		case ln.Action == ActionMove && ln.ID == id && ln.State == records.RootMoved:
			l.moved, haveMoved = ln, true
		case ln.Action == ActionMove && ln.ID == id && (ln.State == records.RootDone || ln.State == records.RootFailed || ln.State == records.RootRefused):
			ended = true
		}
	}
	// The person is checked before the state of the move, so that another
	// person learns nothing about a move that is not theirs.
	switch {
	case owner != 0 && owner != person.UID():
		return nil, problemf(ReasonNotYours, "this move was made for another person")
	case !haveMoved && !ended:
		return nil, problemf(ReasonUnknownMove, "root's log has no move with this id that reached your Trash")
	case ended:
		return nil, problemf(ReasonNotUnfinished, "this move has an outcome in root's log, so there is no hand-over to finish")
	}
	data, err := m.store.GetRestore(id, "pre")
	switch {
	case errors.Is(err, records.ErrNoRestoreFile):
		return nil, problemf(ReasonNoRecord, "the entry record (pre) is missing, so the hand-over cannot be finished: an administrator can look at %s", l.moved.TrashedTo)
	case err != nil:
		return nil, problemf(ReasonNoRecord, "the entry record (pre) cannot be read: %v", err)
	}
	if err := json.Unmarshal(data, &l.pre); err != nil {
		return nil, problemf(ReasonNoRecord, "the entry record (pre) cannot be understood: %v", err)
	}
	l.name = filepath.Base(l.moved.TrashedTo)
	switch {
	case l.pre.Version != recordVersion || l.pre.ID != id:
		return nil, problemf(ReasonNoRecord, "the entry record is not this move's, or was made by another version of Preen")
	case l.pre.Person != person.UID() || l.pre.Place != l.moved.Path || len(l.pre.Entries) == 0:
		return nil, problemf(ReasonNoRecord, "the entry record does not match the log line")
	case !plainName(l.name) || l.moved.TrashedTo != filepath.Join(person.Home(), trashName, l.name):
		return nil, problemf(ReasonNoRecord, "%s is not an item directly in your Trash", l.moved.TrashedTo)
	}
	return &l, nil
}

// reusablePost reads the post record already stored for the move id and says
// whether it may be reused: it is of this record version and this move, names
// the item in the Trash, its hand-over did not stop, and its entries are the
// entries of the pre record, path for path, with the same kind and size.
func (m *Mover) reusablePost(id, name string, pre []entryRec) (postRecord, bool) {
	data, err := m.store.GetRestore(id, "post")
	if err != nil {
		return postRecord{}, false
	}
	var old postRecord
	if err := json.Unmarshal(data, &old); err != nil {
		return postRecord{}, false
	}
	if old.Version != recordVersion || old.ID != id || old.TrashName != name || old.Stopped || len(old.Entries) != len(pre) {
		return postRecord{}, false
	}
	type shape struct {
		kind string
		size int64
	}
	want := make(map[string]shape, len(pre))
	for _, e := range pre {
		want[e.Path] = shape{e.Kind, e.Size}
	}
	if len(want) != len(pre) {
		return postRecord{}, false
	}
	seen := make(map[string]bool, len(old.Entries))
	for _, e := range old.Entries {
		if seen[e.Path] {
			return postRecord{}, false
		}
		seen[e.Path] = true
		if w, ok := want[e.Path]; !ok || w != (shape{e.Kind, e.Size}) {
			return postRecord{}, false
		}
	}
	return old, true
}
