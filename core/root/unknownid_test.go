//go:build preentest

package root

import (
	"context"
	"strings"
	"testing"

	"gitlab.com/koushamad/preen/core/records"
)

func rootLineCount(t *testing.T, st interface {
	ReadEntries(func(records.Entry) error) error
}) int {
	t.Helper()
	n := 0
	if err := st.ReadEntries(func(e records.Entry) error {
		if e.Root != nil {
			n++
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return n
}

// Review of R5 to R7, point 10. A real Restore or Finish with a well-formed id
// that is unknown, or is another person's, writes no line to root's log.
// Mutation caught: the asked line is written before the id is looked up.
func TestAnUnknownOrForeignIDWritesNoLine(t *testing.T) {
	mw := newMWorld(t)
	_, res := mw.movedFolder()
	before := rootLineCount(t, mw.store)
	unknown := strings.Repeat("a", 32)
	_, err := mw.restore(unknown)
	wantMoveError(t, err, StateRefused, ReasonUnknownMove)
	_, err = mw.m.Finish(context.Background(), unknown, Options{})
	wantMoveError(t, err, StateRefused, ReasonUnknownMove)
	if n := rootLineCount(t, mw.store); n != before {
		t.Errorf("an unknown id wrote %d lines", n-before)
	}
	// Another person's move.
	other, err := NewMoverFor(mw.store, Person{uid: personOf(t).UID() + 1, home: personHome, source: SourceSudo, phys: mw.home})
	if err != nil {
		t.Fatal(err)
	}
	_, err = other.Restore(context.Background(), res.ID, Options{})
	wantMoveError(t, err, StateRefused, ReasonNotYours)
	_, err = other.Finish(context.Background(), res.ID, Options{})
	wantMoveError(t, err, StateRefused, ReasonNotYours)
	if n := rootLineCount(t, mw.store); n != before {
		t.Errorf("another person's id wrote %d lines", n-before)
	}
}
