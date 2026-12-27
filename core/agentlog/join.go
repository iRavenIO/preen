package agentlog

import (
	"context"
	"slices"

	"github.com/iRavenIO/preen/core/agentlog/look"
)

// join puts calls and results together over the lines of one read, and over
// reads through the cursor.
type join struct {
	home    string // that of the person, for the rules
	words   *look.Words
	batch   Batch
	open    []OpenCall
	closed  []string
	ended   map[string]bool // the calls in closed
	added   []Action
	updates []Action
	entries []Entry
	// bytes is about what entries hold, and written the IDs in them, so that a
	// line written twice gives one entry.
	bytes   int
	written map[string]bool
	// at is the place of a call of this read in added.
	at map[string]int
	// used are the calls of the model of this read, usedAt their places, and
	// counted the ones the cursor remembers.
	used    []Usage
	usedAt  map[string]int
	counted []Counted
}

func newJoin(ctx context.Context, from Cursor, home string) *join {
	j := &join{home: home, words: wordsOf(ctx), batch: Batch{Cursor: from}, open: slices.Clone(from.Open), closed: slices.Clone(from.Closed),
		ended: map[string]bool{}, at: map[string]int{}, written: map[string]bool{},
		usedAt: map[string]int{}, counted: slices.Clone(from.Counted)}
	for _, c := range j.closed {
		j.ended[c] = true
	}
	return j
}

// full says that the batch holds enough: the rest waits for the next read.
func (j *join) full() bool {
	return len(j.added)+len(j.updates) >= MaxBatch || len(j.entries) >= MaxBatch || len(j.used) >= MaxBatch || j.bytes >= MaxEntryBytes
}

func (j *join) openAt(call string) int {
	return slices.IndexFunc(j.open, func(o OpenCall) bool { return o.Call == call })
}

func (j *join) keep(entries []Entry) {
	for _, e := range entries {
		if j.written[e.ID] {
			continue
		}
		j.written[e.ID] = true
		j.bytes += e.size()
		j.entries = append(j.entries, e)
	}
}

func (j *join) add(e event) {
	if e.usage != nil {
		j.use(*e.usage, e.aside)
		return
	}
	if e.compacted != "" {
		j.batch.Cursor.Compacted = e.compacted
		return
	}
	if e.call == "" {
		j.keep(e.entries) // words, which belong to no call
		return
	}
	i := j.openAt(e.call)
	if e.action != nil {
		if i >= 0 || j.ended[e.call] {
			return // the same call written again
		}
		e.action.judge(j.home, j.words)
		j.keep(e.entries)
		j.at[e.call] = len(j.added)
		j.added = append(j.added, *e.action)
		j.open = append(j.open, OpenCall{Call: e.call, Action: *e.action})
		if len(j.open) > MaxOpen {
			j.open = slices.Delete(j.open, 0, 1)
		}
		return
	}
	if j.ended[e.call] {
		return // a result written again
	}
	// What a call gave back is recorded even when the call itself was not read.
	j.keep(e.entries)
	if i < 0 {
		return
	}
	a := j.open[i].Action
	a.Result, a.RefusedBy, a.End = e.result, e.by, e.at
	if e.created && a.Target != "" {
		a.Created = []string{a.Target}
	}
	// A call that did not end well made nothing.
	if e.result != ResultDone {
		a.Created = nil
	}
	j.open = slices.Delete(j.open, i, i+1)
	j.closed = append(j.closed, e.call)
	j.ended[e.call] = true
	if len(j.closed) > MaxClosed {
		delete(j.ended, j.closed[0])
		j.closed = j.closed[1:]
	}
	if n, ok := j.at[e.call]; ok {
		j.added[n] = a
		return
	}
	j.updates = append(j.updates, a)
}

func (j *join) result(offset int64) Batch {
	b := j.batch
	b.New, b.Updates, b.Entries, b.Usages = j.added, j.updates, j.entries, j.used
	b.Cursor.Counted = j.counted
	b.Cursor.Offset, b.Cursor.Open, b.Cursor.Closed = offset, j.open, j.closed
	return b
}
