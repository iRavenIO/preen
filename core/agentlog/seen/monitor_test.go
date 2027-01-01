package seen

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/speedtest"
)

// followed is a watcher that saw an agent with one child.
func followed(t *testing.T) (*Watcher, *fake, time.Time) {
	t.Helper()
	f := newFake()
	f.add(100, 1, 1e9, "/opt/homebrew/bin/claude", "claude")
	f.add(101, 100, 2e9, "/bin/sh", "sh")
	w, now := New(f.reads()), time.Unix(100, 0)
	if _, err := w.Tick(now); err != nil {
		t.Fatal(err)
	}
	return w, f, now
}

func execEv(pid, ppid int, start, parent int64, path string, args ...string) Event {
	return Event{Kind: EventExec, PID: pid, PPID: ppid, Start: start, ParentStart: parent, Time: start, Path: path, Args: args}
}

func exit(pid int, start, at int64, code int) Event {
	return Event{Kind: EventExit, PID: pid, Start: start, Time: at, Code: code}
}

func TestOneProgramFromBothSources(t *testing.T) {
	w, f, now := followed(t)
	ch := w.Tell(now, []Event{execEv(101, 100, 2e9+300, 1e9, "/bin/sh", "sh", "-c", "x"), execEv(102, 101, 3e9, 2e9, "/bin/ls", "ls")})
	if len(ch.New) != 2 || ch.New[0].ID != "101-2000000000-0" || ch.New[0].Args != "sh -c x" || len(ch.Ended) != 0 {
		t.Fatalf("%+v", ch)
	}
	// The list does not have 102 yet and does not end it; then it has it.
	for range 2 {
		got, err := w.Tick(now)
		if err != nil || len(got.New) != 0 || len(got.Ended) != 0 || !w.Alive("102-3000000000-0") {
			t.Fatalf("%v %+v", err, got)
		}
		f.add(102, 101, 3e9, "/bin/ls", "ls")
	}
}

func TestShortProgramIsKept(t *testing.T) {
	w, _, now := followed(t)
	ch := w.Tell(now, []Event{execEv(103, 101, 3e9, 2e9, "/bin/true", "true"), exit(103, 3e9, 3e9+5, 7),
		execEv(900, 1, 3e9, 5, "/bin/stranger")})
	if len(ch.Ended) != 1 || ch.Ended[0].Code == nil || *ch.Ended[0].Code != 7 || ch.Ended[0].End.UnixNano() != 3e9+5 ||
		ch.Ended[0].Parent != "101-2000000000-0" || len(ch.New) != 0 {
		t.Fatalf("%+v", ch)
	}
}

// A shell starts a worker and ends before the worker's exec is told of.
func TestChildOfAnEndedProgramStaysUnderItsAgent(t *testing.T) {
	w, _, now := followed(t)
	w.Tell(now, []Event{execEv(103, 101, 3e9, 2e9, "/bin/sh", "sh"), exit(103, 3e9, 3e9+5, 0)})
	w.Tell(now, []Event{execEv(104, 103, 4e9, 3e9, "/bin/worker", "worker")})
	if !slices.ContainsFunc(w.Members(100, 1e9), func(m Member) bool { return m.PID == 104 }) {
		t.Fatalf("%+v", w.Members(100, 1e9))
	}
}

func TestExitWinsOverTheList(t *testing.T) {
	w, f, now := followed(t)
	f.remove(101)
	got, _ := w.Tick(now)
	if len(got.Ended) != 1 || !got.Ended[0].End.Equal(now) {
		t.Fatalf("%+v", got)
	}
	ch := w.Tell(now, []Event{exit(101, 2e9, 2e9+9, 1)})
	if len(ch.Ended) != 1 || ch.Ended[0].ID != got.Ended[0].ID || ch.Ended[0].End.UnixNano() != 2e9+9 || *ch.Ended[0].Code != 1 {
		t.Fatalf("%+v", ch)
	}
}

func TestMonitorLostFallsBack(t *testing.T) {
	w, _, now := followed(t)
	w.Tell(now, []Event{execEv(102, 101, 3e9, 2e9, "/bin/ls")})
	w.Lose()
	got, _ := w.Tick(now)
	if len(got.Ended) != 1 || got.Ended[0].PID != 102 {
		t.Fatalf("%+v", got)
	}
}

func TestArgumentsAreMaskedBeforeTheStore(t *testing.T) {
	w, _, now := followed(t)
	ch := w.Tell(now, []Event{execEv(102, 101, 3e9, 2e9, "/usr/bin/curl", "curl", "--password", "hunter2secret")})
	if len(ch.New) != 1 || strings.Contains(ch.New[0].Args, "hunter2secret") || !ch.New[0].Masked {
		t.Fatalf("%+v", ch.New)
	}
}

func TestTellTwentyThousandEvents(t *testing.T) {
	w, _, now := followed(t)
	var events []Event
	for i := range 5000 {
		pid, start := 1000+i, int64(3e9)+int64(i)*1e7
		events = append(events, execEv(pid, 101, start, 2e9, "/bin/ls", "ls", "-l"),
			Event{Kind: EventFile, PID: pid, Start: start, Time: start, Op: "create", Path: "/work/a", Count: 1},
			Event{Kind: EventFile, PID: pid, Start: start, Time: start, Op: "modify", Path: "/work/a", Count: 1},
			exit(pid, start, start+1, 0))
	}
	from := time.Now()
	ch := w.Tell(now, events)
	took := time.Since(from)
	if len(ch.Ended) == 0 || len(ch.Files) != 10_000 {
		t.Fatalf("%d ended, %d files, %v", len(ch.Ended), len(ch.Files), took)
	}
	if speedtest.Over(took, 5*time.Second) && !raceOn {
		speedtest.Slow(t, "20,000 events took %v", took)
	}
}
