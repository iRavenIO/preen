//go:build preentest

package maintain

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/maintain/maintaintest"
)

var ctx = context.Background()

const (
	d1 = "2026-01-01-000001"
	d2 = "2026-01-02-000002"
	d3 = "2026-01-03-000003"
)

func yes() error { return nil }

func shorten(t *testing.T, d time.Duration) {
	a, b, c, e, f := readLimit, launchLimit, dnsLimit, reindexLimit, deleteLimit
	readLimit, launchLimit, dnsLimit, reindexLimit, deleteLimit = d, d, d, d, d
	t.Cleanup(func() { readLimit, launchLimit, dnsLimit, reindexLimit, deleteLimit = a, b, c, e, f })
}

var tasks = map[string]struct {
	run   func(context.Context) (string, error)
	first string // the stand-in of its first command
	calls []string
}{
	TaskLaunchServices: {RebuildLaunchServices, "lsregister", []string{"lsregister|-gc|", "lsregister|-r|-f|-all|system,local,user|"}},
	TaskDNS:            {FlushDNS, "dscacheutil", []string{"dscacheutil|-flushcache|", "killall|-u|_mdnsresponder|-HUP|mDNSResponder|"}},
	TaskSpotlight:      {ReindexSpotlight, "mdutil", []string{"mdutil|-s|/|", "mdutil|-E|/|"}},
}

func TestTasksRunTheirExactCommands(t *testing.T) {
	for name, task := range tasks {
		f := maintaintest.New(t)
		if state, err := task.run(ctx); state != StateDone || err != nil {
			t.Errorf("%s: %s %v", name, state, err)
		}
		if got := f.Calls(); !slices.Equal(got, task.calls) {
			t.Errorf("%s: ran %q, want %q", name, got, task.calls)
		}
	}
}

func TestReadingsRunTheirExactCommands(t *testing.T) {
	f := maintaintest.New(t, d1, d2)
	on, err := SpotlightState(ctx)
	if on != SpotlightOn || err != nil {
		t.Fatal(on, err)
	}
	dates, err := Snapshots(ctx)
	if err != nil || !slices.Equal(dates, []string{d1, d2}) {
		t.Fatal(dates, err)
	}
	if want := []string{"mdutil|-s|/|", "tmutil|listlocalsnapshotdates|/|"}; !slices.Equal(f.Calls(), want) {
		t.Fatalf("ran %q", f.Calls())
	}
}

func TestTheEnvironmentIsSmallAndInTheCLocale(t *testing.T) {
	t.Setenv("PREEN_PROBE", "1")
	f := maintaintest.New(t)
	f.Set("dscacheutil", `[ "$LANG" = C ] && [ "$LC_ALL" = C ] && [ -z "$HOME$PREEN_PROBE" ] || exit 9`+"\n")
	if state, err := FlushDNS(ctx); state != StateDone {
		t.Fatal(state, err)
	}
}

// A run that fails or is cut is never done, and the second command of a task
// does not run after it.
func TestAFirstCommandThatDoesNotEndWellStopsTheTask(t *testing.T) {
	for name, c := range map[string]struct {
		body, want string
		limit      time.Duration
	}{
		"status 1": {"exit 1\n", StateFailed, time.Minute},
		"killed":   {"kill -9 $$\n", StateUnknown, time.Minute},
		"time":     {"exec /bin/sleep 30\n", StateUnknown, 2 * time.Second},
		// Ends with status 0 once the time limit stops it.
		"time, status 0": {"trap 'exit 0' TERM\n/bin/sleep 30 &\nwait\n", StateUnknown, 2 * time.Second},
		"too much":       {"/usr/bin/head -c 9000000 /dev/zero\n", StateUnknown, time.Minute},
	} {
		for task, x := range tasks {
			t.Run(name+" "+task, func(t *testing.T) {
				f := maintaintest.New(t)
				shorten(t, c.limit)
				body := c.body
				if task == TaskSpotlight {
					// The reading goes well; the erasing does not.
					body = `if [ "$1" = -s ]; then /bin/cat "$D/spotlight"; exit 0; fi` + "\n" + body
				}
				f.Set(x.first, body)
				state, err := x.run(ctx)
				if state != c.want || err == nil {
					t.Errorf("%s %v, want %s", state, err, c.want)
				}
				want := x.calls[:1]
				if task == TaskSpotlight {
					want = x.calls
				}
				got := f.Calls()
				if c.limit < time.Minute && len(got) < len(want) {
					// A Mac so busy that the limit ended before the stand-in wrote
					// its call. What counts here is that nothing ran after it.
					want = want[:len(got)]
				}
				if !slices.Equal(got, want) {
					t.Errorf("ran %q, want %q", got, want)
				}
			})
		}
	}
}

func TestASecondCommandThatFailsIsNotDone(t *testing.T) {
	f := maintaintest.New(t)
	f.Set("killall", "exit 1\n")
	if state, _ := FlushDNS(ctx); state != StateFailed {
		t.Fatal(state)
	}
	f.Set("lsregister", `[ "$1" = -gc ] || exit 1`+"\n")
	if state, _ := RebuildLaunchServices(ctx); state != StateFailed {
		t.Fatal(state)
	}
}

func TestBothLaunchServicesCommandsShareTheLimit(t *testing.T) {
	f := maintaintest.New(t)
	shorten(t, 1500*time.Millisecond)
	f.Set("lsregister", "/bin/sleep 1\n")
	if state, _ := RebuildLaunchServices(ctx); state != StateUnknown {
		t.Fatal(state)
	}
}

func TestCancel(t *testing.T) {
	f := maintaintest.New(t)
	f.Set("lsregister", "exec /bin/sleep 30\n")
	if state, err := RebuildLaunchServices(cancelDuring(f, 1)); state != StateUnknown || !errors.Is(err, context.Canceled) {
		t.Fatal(state, err)
	}
	if len(f.Calls()) != 1 {
		t.Fatalf("ran %q", f.Calls())
	}
}

func TestLaunchServicesIsRefusedAsRoot(t *testing.T) {
	f := maintaintest.New(t)
	old := euid
	euid = func() int { return 0 }
	t.Cleanup(func() { euid = old })
	state, err := RebuildLaunchServices(ctx)
	if state != StateRefused || !errors.Is(err, ErrRefused) || len(f.Calls()) != 0 {
		t.Fatal(state, err, f.Calls())
	}
}

func TestSpotlightThatIsNotOnIsNeverErased(t *testing.T) {
	for name, body := range map[string]string{
		"off":           `printf '/:\n\tIndexing disabled.\n'` + "\n",
		"foreign":       "echo what\n",
		"fails":         `printf '/:\n\tIndexing enabled.\n'; exit 1` + "\n",
		"says nothing":  "exit 0\n",
		"killed":        "kill -9 $$\n",
		"two headings":  `printf '/:\n\tIndexing enabled.\n/:\n\tIndexing disabled.\n'` + "\n",
		"extra message": `printf '/:\n\tIndexing enabled. But.\n'` + "\n",
	} {
		f := maintaintest.New(t)
		f.Set("mdutil", body)
		state, err := ReindexSpotlight(ctx)
		if state != StateRefused || !errors.Is(err, ErrRefused) {
			t.Errorf("%s: %s %v", name, state, err)
		}
		if got := f.Calls(); !slices.Equal(got, []string{"mdutil|-s|/|"}) {
			t.Errorf("%s: ran %q", name, got)
		}
	}
}

func TestSnapshotListFailures(t *testing.T) {
	for name, body := range map[string]string{
		"status":   "cat \"$D/dates\"; exit 1\n",
		"too much": "/usr/bin/head -c 70000 /dev/zero\n",
		"foreign":  "echo hello\n",
		"time":     "trap 'exit 0' TERM\ncat \"$D/dates\"\n/bin/sleep 30 &\nwait\n",
	} {
		t.Run(name, func(t *testing.T) {
			f := maintaintest.New(t, d1)
			// Only here may the time run out: no other case passes because of it.
			if name == "time" {
				shorten(t, 500*time.Millisecond)
			}
			f.Set("tmutil", body)
			got, err := Snapshots(ctx)
			if err == nil || strings.Contains(err.Error(), "ran out of time") != (name == "time") {
				t.Errorf("%q, %v", got, err)
			}
		})
	}
}

func TestDeleteSnapshotsAnswersFromTheListNotTheStatus(t *testing.T) {
	f := maintaintest.New(t, d1, d2)
	// d1 leaves the list although the tool fails, which proves nothing; d2 stays
	// although it ends well.
	f.Set("tmutil", `case "$1$2" in
listlocalsnapshotdates/) /bin/cat "$D/dates" ;;
deletelocalsnapshots`+d1+`) /usr/bin/grep -vx `+d1+` "$D/dates" > "$D/new"; /bin/mv "$D/new" "$D/dates"; exit 1 ;;
esac
`)
	got, err := DeleteSnapshots(ctx, []string{d1, d3, d2}, yes)
	if want := []string{StateUnknown, SnapshotNotListed, SnapshotStillHere}; err != nil || !slices.Equal(got, want) {
		t.Fatal(got, err)
	}
	list := "tmutil|listlocalsnapshotdates|/|"
	want := []string{list, "tmutil|deletelocalsnapshots|" + d1 + "|", "tmutil|deletelocalsnapshots|" + d2 + "|", list}
	if !slices.Equal(f.Calls(), want) {
		t.Fatalf("ran %q", f.Calls())
	}
}

func TestDeleteSnapshotsOfDatesThatAreNotListed(t *testing.T) {
	f := maintaintest.New(t, d1)
	got, err := DeleteSnapshots(ctx, []string{d2}, func() error { t.Error("asked"); return nil })
	if err != nil || !slices.Equal(got, []string{SnapshotNotListed}) || len(f.Calls()) != 1 {
		t.Fatal(got, err, f.Calls())
	}
}

func TestDeleteSnapshotsWhenTheListCannotBeReadAfter(t *testing.T) {
	f := maintaintest.New(t, d1)
	f.Set("tmutil", `case "$1" in
listlocalsnapshotdates) [ -f "$D/done" ] && exit 1; /bin/cat "$D/dates" ;;
*) : > "$D/done" ;;
esac
`)
	got, err := DeleteSnapshots(ctx, []string{d1}, yes)
	if err != nil || !slices.Equal(got, []string{StateUnknown}) {
		t.Fatal(got, err)
	}
}

func TestDeleteSnapshotsRefusals(t *testing.T) {
	many := make([]string, MaxDelete+1)
	for i := range many {
		many[i] = time.Date(2026, 1, 1, 0, 0, i, 0, time.UTC).Format("2006-01-02-150405")
	}
	f := maintaintest.New(t, many...)
	for name, dates := range map[string][]string{
		"none":        {},
		"too many":    many,
		"doubled":     {many[0], many[0]},
		"month 13":    {many[0], "2026-13-01-000000"},
		"30 February": {"2026-02-30-000000"},
		"trailing":    {many[0] + " /"},
		"an option":   {"/"},
	} {
		if _, err := DeleteSnapshots(ctx, dates, yes); !errors.Is(err, ErrRefused) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if len(f.Calls()) != 0 {
		t.Fatalf("ran %q", f.Calls())
	}
}

func TestDeleteSnapshotsStops(t *testing.T) {
	f := maintaintest.New(t, d1, d2)
	no := errors.New("no log")
	if _, err := DeleteSnapshots(ctx, []string{d1}, func() error { return no }); !errors.Is(err, no) || len(f.Calls()) != 1 {
		t.Fatal(err, f.Calls())
	}
	c, cancel := context.WithCancel(ctx)
	got, err := DeleteSnapshots(c, []string{d1, d2}, func() error { cancel(); return nil })
	if err != nil || !slices.Equal(got, []string{SnapshotStillHere, SnapshotStillHere}) || len(f.Calls()) != 3 {
		t.Fatal(got, err, f.Calls())
	}
}

// After a cancel the list says what became of the dates that were not reached.
func TestDeleteSnapshotsAfterACancelAsksTheList(t *testing.T) {
	for want, after := range map[string]string{
		SnapshotStillHere: `/bin/cat "$D/dates"`,
		SnapshotGone:      `/usr/bin/grep -vx ` + d2 + ` "$D/dates"`,
		StateUnknown:      "exit 1",
	} {
		f := maintaintest.New(t, d1, d2)
		f.Set("tmutil", `[ "$1" = listlocalsnapshotdates ] || exit 64
[ -f "$D/second" ] || { : > "$D/second"; exec /bin/cat "$D/dates"; }
`+after+"\n")
		c, cancel := context.WithCancel(ctx)
		got, err := DeleteSnapshots(c, []string{d2}, func() error { cancel(); return nil })
		if err != nil || !slices.Equal(got, []string{want}) || len(f.Calls()) != 2 {
			t.Errorf("%s: %q %v, ran %q", want, got, err, f.Calls())
		}
	}
}

// A test build finds no tool without a stand-in below the fake root.
func TestNoRealToolWithoutAStandIn(t *testing.T) {
	for name, task := range tasks {
		if state, err := task.run(ctx); state == StateDone || err == nil {
			t.Errorf("%s: %s %v", name, state, err)
		}
	}
	if _, err := Snapshots(ctx); err == nil {
		t.Error("snapshots were read")
	}
}
