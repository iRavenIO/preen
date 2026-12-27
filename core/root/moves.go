package root

import (
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/iRavenIO/preen/core/records"
)

// ActionFinish is the action of finishing the hand-over of a move that stopped
// between its rename and its outcome line.
const ActionFinish = "finish"

// The statuses of a move in the list of moves.
const (
	// MoveRestorable: done, and the record allows Restore.
	MoveRestorable = "restorable"
	// MoveRestored: put back by a Restore.
	MoveRestored = "restored"
	// MoveNotRestorable: done, and Restore is not available for it (the item was
	// too large, or held something that cannot be made again).
	MoveNotRestorable = "not-restorable"
	// MoveUnfinished: renamed into the person's Trash, and the hand-over did not
	// finish (a moved line and no outcome line). Finish can complete it.
	MoveUnfinished = "unfinished"
	// MoveFailed and MoveRefused: ended with that outcome.
	MoveFailed  = "failed"
	MoveRefused = "refused"
	// MoveStarted: only the asked line is there; it is not known whether the item
	// was moved.
	MoveStarted = "started"
	// MoveInterrupted: a Restore of it stopped without an outcome; it is not
	// offered again.
	MoveInterrupted = "interrupted"
)

// MoveInfo is one move into the person's Trash, as root's log tells it.
type MoveInfo struct {
	ID        string
	Time      time.Time
	Path      string
	TrashedTo string
	Status    string
	Reason    string
	Detail    string
	Entries   int
	// CanRestore says that a Restore of this id may be asked for. CanFinish says
	// that its hand-over can be finished.
	CanRestore bool
	CanFinish  bool
}

// damagedNote is added to what is told when lines of root's log could not be
// read.
const damagedNote = "some lines of root's log are damaged and were not read, so this may be incomplete"

// ListMoves lists the moves into the Trash that root made for the person, oldest
// first, from root's log. It reads only; it asks nothing of the file system. The
// log is the administrator's: it is read through the store that was opened with
// OpenRootLog.
func ListMoves(store *records.Store, person Person) ([]MoveInfo, error) {
	if store == nil {
		return nil, errors.New("root: no log to read")
	}
	if !person.Valid() {
		return nil, ErrNoPerson
	}
	type acc struct {
		MoveInfo
		moved, ended bool
		restore      []records.RootRecord
	}
	byID := map[string]*acc{}
	var order []string
	get := func(id string) *acc {
		a := byID[id]
		if a == nil {
			a = &acc{}
			a.ID = id
			byID[id] = a
			order = append(order, id)
		}
		return a
	}
	err := store.ReadEntries(func(e records.Entry) error {
		r := e.Root
		if r == nil || r.Person != person.UID() {
			return nil
		}
		switch {
		case r.Action == ActionMove && records.ValidRestoreID(r.ID):
			a := get(r.ID)
			if a.Time.IsZero() {
				a.Time = r.Time
			}
			if r.Path != "" {
				a.Path = r.Path
			}
			if r.TrashedTo != "" {
				a.TrashedTo = r.TrashedTo
			}
			switch r.State {
			case records.RootMoved:
				a.moved = true
			case records.RootDone:
				a.ended, a.Status = true, MoveNotRestorable
				a.Entries = r.Entries
				if r.Restorable {
					a.Status = MoveRestorable
				}
			case records.RootFailed, records.RootRefused:
				a.ended, a.Status, a.Reason, a.Detail = true, string(r.State), r.Reason, r.Detail
			}
		case r.Action == ActionRestore && records.ValidRestoreID(r.Of):
			a := get(r.Of)
			a.restore = append(a.restore, *r)
		}
		return nil
	})
	// A damaged line hides no other line: the list is made of what was read.
	damaged := errors.Is(err, records.ErrDamaged)
	if err != nil && !damaged {
		return nil, err
	}
	out := make([]MoveInfo, 0, len(order))
	for _, id := range order {
		a := byID[id]
		restored, crashed, _ := restoreHistory(a.restore)
		switch {
		case a.Path == "" && a.TrashedTo == "":
			continue // a line about an id that no move of this person made
		case restored:
			a.Status = MoveRestored
		case a.ended && a.Status == MoveRestorable && crashed:
			a.Status = MoveInterrupted
		case !a.ended && a.moved:
			a.Status = MoveUnfinished
		case !a.ended:
			a.Status = MoveStarted
		}
		a.CanRestore = a.Status == MoveRestorable
		a.CanFinish = a.Status == MoveUnfinished
		if damaged {
			// Finish needs proof that the move has no outcome, which a damaged
			// log cannot give. Restore looks at the disk itself.
			a.CanFinish = false
			a.Detail = joinDetail(a.Detail, damagedNote)
		}
		out = append(out, a.MoveInfo)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Time.Before(out[j].Time) })
	return out, nil
}

// Reconcile settles the log of a root engine that died: under the lock of the
// one root run at a time (so that no live run is mistaken for a dead one), it
// writes the outcome "failed: interrupted" for an action that has an asked line
// and no outcome. A move that has a moved line is not touched: it is the
// unfinished hand-over that Finish completes. A Restore that has no
// outcome may have done its rename, so the move is not restored again by its id
// (see loadRestore). It returns how many lines it wrote; it is busy, and writes
// nothing, while another run holds the lock.
func Reconcile(store *records.Store) (int, error) {
	if store == nil {
		return 0, errors.New("root: no log to reconcile")
	}
	release, err := store.LockRun()
	if err != nil {
		if errors.Is(err, records.ErrRunLocked) {
			return 0, fmt.Errorf("%w: %v", ErrBusy, err)
		}
		return 0, err
	}
	defer release()
	type key struct{ action, id string }
	type acc struct {
		first   records.RootRecord
		pending int
		moved   bool
	}
	seen := map[key]*acc{}
	var order []key
	err = store.ReadEntries(func(e records.Entry) error {
		r := e.Root
		if r == nil {
			return nil
		}
		var k key
		switch r.Action {
		case ActionMove:
			k = key{ActionMove, r.ID}
		case ActionRestore, ActionFinish:
			k = key{r.Action, r.Of}
		default:
			return nil
		}
		if !records.ValidRestoreID(k.id) {
			return nil
		}
		a := seen[k]
		if a == nil {
			a = &acc{first: *r}
			seen[k] = a
			order = append(order, k)
		}
		switch r.State {
		case records.RootAsked:
			a.pending++
			a.first = *r
		case records.RootMoved:
			a.moved = true
		case records.RootDone, records.RootFailed, records.RootRefused:
			if a.pending > 0 && !refusedUnasked(*r) {
				a.pending--
			}
		}
		return nil
	})
	damaged := errors.Is(err, records.ErrDamaged)
	if err != nil && !damaged {
		return 0, err
	}
	wrote := 0
	for _, k := range order {
		a := seen[k]
		if a.pending == 0 || (k.action == ActionMove && a.moved) {
			continue
		}
		line := records.RootRecord{Action: k.action, State: records.RootFailed, Person: a.first.Person,
			Path: a.first.Path, TrashedTo: a.first.TrashedTo, Reason: ReasonInterrupted,
			Detail: "the engine stopped before it wrote the outcome of this action; it was settled when the engine started again"}
		if k.action == ActionMove {
			line.Detail = "the engine stopped before it wrote the outcome of this move; the item may be in your Trash already " +
				"and may still be owned by root: look at its old place and at your Trash"
			line.ID = k.id
		} else {
			line.Of = k.id
		}
		if damaged {
			line.Detail = joinDetail(line.Detail, damagedNote)
		}
		if err := store.AppendRoot(line); err != nil {
			return wrote, err
		}
		wrote++
	}
	return wrote, nil
}
