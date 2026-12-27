package store

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/agentlog"
)

// busyLog is a log with a cache and one session that grows.
type busyLog struct {
	*env
	file  string
	calls int
}

func newBusy(t *testing.T, o Options) *busyLog {
	o.Cache = &SessionCache{}
	w := &busyLog{env: newEnv(t, o, agentlog.NewClaude()).on()}
	dir := filepath.Join(w.o.Home, ".claude", "projects", "-w-p")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	w.file = filepath.Join(dir, "s1.jsonl")
	return w
}

func (w *busyLog) call() {
	appendTo(w.t, w.file, madeCalls("s1", w.calls, w.calls+1, w.now, "x"))
	w.calls++
}

func (w *busyLog) onDisk() stateID {
	w.t.Helper()
	d, err := w.folder(false)
	if err != nil {
		w.t.Fatal(err)
	}
	defer d.Close()
	id, ok := d.stateID()
	if !ok {
		w.t.Fatal("no state on the disk")
	}
	return id
}

// again is the log as a new process finds it: with nothing in memory.
func (w *busyLog) again() *env {
	w.t.Helper()
	o := w.o
	o.Cache = &SessionCache{}
	s, err := Open(w.dir, o)
	if err != nil {
		w.t.Fatal(err)
	}
	return &env{Store: s, t: w.t, dir: w.dir, now: w.now}
}

func (w *busyLog) holds(e *env, when string) {
	w.t.Helper()
	have := map[string]int{}
	for _, a := range e.all(Filter{}) {
		have[a.ID]++
	}
	if len(have) != w.calls {
		w.t.Fatalf("%s: %d calls, want %d", when, len(have), w.calls)
	}
	for id, n := range have {
		if n != 1 {
			w.t.Fatalf("%s: %s is there %d times", when, id, n)
		}
	}
}

func TestAnAgentAtWorkDoesNotWriteTheStateEachTime(t *testing.T) {
	w := newBusy(t, Options{})
	w.call()
	w.collect()
	first := w.onDisk()
	for tick := range 6 {
		if tick != 3 { // a tick without news must not lose what is not written yet
			w.call()
		}
		w.now = w.now.Add(3 * time.Second)
		if r := w.collect(); tick != 3 && r.Actions != 1 {
			t.Fatalf("tick %d read %d actions again or none", tick, r.Actions)
		}
		if w.onDisk() != first {
			t.Fatalf("tick %d wrote the state", tick)
		}
		if st, err := w.Status(); err != nil || !st.LastRun.Equal(w.now) {
			t.Fatal(st.LastRun, err)
		}
	}
	w.holds(w.env, "while it runs")

	// The process ends without a word: the next one reads the lines again.
	e := w.again()
	w.holds(e, "after the end")
	e.collect()
	w.holds(e, "after the next collection")
	w.call()
	e.collect()
	w.holds(e, "after one more call")
}

func TestTheStateIsWrittenWhenItsTimeHasCome(t *testing.T) {
	w := newBusy(t, Options{stateEvery: 30 * time.Millisecond})
	w.call()
	w.collect()
	first := w.onDisk()
	w.call()
	w.collect()
	time.Sleep(40 * time.Millisecond)
	// No news: what was held back is written all the same.
	w.collect()
	if w.onDisk() == first {
		t.Fatal("the state was never written")
	}
	if r := w.again().collect(); r.Actions != 0 {
		t.Fatalf("%d actions were read again", r.Actions)
	}
}

func TestAClearingIsWrittenAtOnce(t *testing.T) {
	w := newBusy(t, Options{})
	w.call()
	w.collect()
	w.call()
	w.collect()
	w.now = w.now.Add(time.Minute)
	if err := w.Clear(); err != nil {
		t.Fatal(err)
	}
	d, err := w.folder(false)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if st := d.loadState(); st.ScrubbedGen != 1 {
		t.Fatalf("the clearing %d stands on the disk", st.ScrubbedGen)
	}
	for _, e := range []*env{w.env, w.again()} {
		e.collect()
		if a := e.all(Filter{}); len(a) != 0 {
			t.Fatalf("%d cleared calls are back", len(a))
		}
	}
}

// The command line may collect while the app holds a state that is not written.
func TestAnotherProcessBetweenTwoWrites(t *testing.T) {
	w := newBusy(t, Options{})
	w.call()
	w.collect()
	other := w.again()
	for step := range 4 {
		w.call()
		w.collect()
		w.holds(w.env, "the app")
		w.call()
		other.collect()
		w.holds(other, "the other process")
		w.collect()
		w.holds(w.env, "the app after the other process")
		if step == 1 {
			other = w.again()
		}
	}
	w.holds(w.again(), "a third process")
}
