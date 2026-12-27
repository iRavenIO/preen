//go:build preentest

package store

import (
	"context"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/agentlog"
)

// One tick of the watch, which collects, asks the activity and the status,
// reads state.json once, or not at all while its state is ahead of the file; a write of another store is seen.
func TestOneReadOfTheStateInATick(t *testing.T) {
	ctx := context.Background()
	reads := 0
	e := newEnv(t, Options{Cache: &SessionCache{}, stateRead: func() { reads++ }}, agentlog.NewClaude()).on()
	for tick := range 3 {
		reads = 0
		e.collect()
		if _, err := e.Activity(ctx, time.UTC); err != nil {
			t.Fatal(err)
		}
		st, err := e.Status()
		if err != nil || st.LastRun.IsZero() {
			t.Fatal(st.LastRun, err)
		}
		if reads > 1 || tick == 0 && reads != 1 {
			t.Fatalf("tick %d read the state %d times", tick, reads)
		}
	}
	o := e.o
	o.Cache = nil
	other, err := Open(e.dir, o)
	if err != nil {
		t.Fatal(err)
	}
	d, err := other.folder(false)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	changed := d.loadState()
	changed.Gaps = []Gap{{time.Unix(1, 0), time.Unix(2, 0)}}
	if err := d.saveState(changed, nil); err != nil {
		t.Fatal(err)
	}
	reads = 0
	st, err := e.Status()
	if err != nil || reads != 1 || len(st.Gaps) != 1 {
		t.Fatal(len(st.Gaps), reads, err)
	}
}
