package scan

import (
	"context"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestRestOnlyWhenLoaded(t *testing.T) {
	for _, busy := range []bool{true, false} {
		var waited time.Duration
		s := &scanner{ctx: context.Background(), sm: seams{Busy: func() bool { return busy },
			Wait: func(d time.Duration) { waited += d }}}
		for range 10 {
			s.rest(restAfter / 2)
		}
		want := time.Duration(0)
		if busy {
			want = 5 * restAfter / 4
		}
		if waited != want {
			t.Errorf("loaded %v: waited %v, want %v", busy, waited, want)
		}
	}
}

// All rests of one scan have a bound, and a rest does not use up the limit.
func TestRestsAreBoundedAndNotCounted(t *testing.T) {
	var waited time.Duration
	s := &scanner{sm: seams{Busy: func() bool { return true }, Wait: func(d time.Duration) { waited += d }}}
	s.ctx = context.Background()
	for range 4 {
		s.rest(time.Hour)
	}
	if waited != maxRests {
		t.Errorf("waited %v, want %v", waited, maxRests)
	}
	s = &scanner{sm: seams{Busy: func() bool { return true }, Wait: func(time.Duration) { time.Sleep(600 * time.Millisecond) }}}
	ranOut := s.withLimit(context.Background(), 400*time.Millisecond)
	s.rest(restAfter)
	if s.ctx.Err() != nil || ranOut() {
		t.Error("the rest was counted against the limit")
	}
}

// filled is a scan's Mac with a known program in Downloads and a second place.
func filled(t *testing.T) (*fx, topts) {
	t.Helper()
	x := newFx(t)
	x.put(testHome+"/Downloads/bad", macho("known sample"), 0o755)
	for _, p := range []string{"/Downloads/a", "/Desktop/b", "/Documents/c"} {
		x.put(testHome+p, macho("honest"), 0o755)
	}
	return x, x.opts(hashRule("test.limit", string(macho("known sample"))))
}

// A scan that meets its limit is not stopped by the person: what it found
// stands, and it is never said to be clean.
func TestLimitReached(t *testing.T) {
	for _, withFinding := range []bool{true, false} {
		x, o := filled(t)
		var pass func()
		o.Started = func(f func()) { pass = f }
		passed := false
		o.Progress = func(p Progress) {
			if !passed && (!withFinding || p.Findings > 0) {
				passed = true
				pass()
			}
		}
		r := x.scan(o)
		if !passed || r.Cancelled || !strings.Contains(strings.Join(r.Notes, "\n"), outOfTimeNote) {
			t.Fatalf("finding %v: passed %v, %+v", withFinding, passed, r)
		}
		switch {
		case withFinding && (r.Verdict != VerdictFound || len(r.Findings) != 1 || !strings.Contains(r.Summary, "Not everything")):
			t.Errorf("with a finding: %+v", r)
		case !withFinding && (r.Verdict != VerdictIncomplete || len(r.Findings) != 0):
			t.Errorf("without a finding: %+v", r)
		}
	}
}

// The person's stop stays a stop.
func TestStopByThePersonIsNotTheLimit(t *testing.T) {
	_, o := filled(t)
	ctx, cancel := context.WithCancel(context.Background())
	o.Progress = func(Progress) { cancel() }
	r, err := run(ctx, o.Options, o.seams)
	if err != nil || !r.Cancelled || strings.Contains(strings.Join(r.Notes, "\n"), outOfTimeNote) {
		t.Fatal(r, err)
	}
}

// On a loaded Mac every file is still looked at.
func TestLoadedMacScansEverything(t *testing.T) {
	was := restAfter
	restAfter = 1
	t.Cleanup(func() { restAfter = was })
	x, o := filled(t)
	quiet := x.scan(o)
	waits := 0
	o.Busy, o.Wait = func() bool { return true }, func(time.Duration) { waits++ }
	r := x.scan(o)
	if waits == 0 || r.Counts.Read != quiet.Counts.Read || len(r.Findings) != 1 || r.Verdict != quiet.Verdict {
		t.Fatalf("waits %d, %+v, quiet %+v", waits, r, quiet)
	}
}

// A stopped scan does not wait.
func TestRestEndsWithTheScan(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	s := &scanner{ctx: ctx, sm: seams{Busy: func() bool { return true }}}
	start := time.Now()
	s.rest(time.Hour)
	if time.Since(start) > time.Minute {
		t.Error("a stopped scan waited")
	}
}

// The load is where rest.go reads it, so that a loaded Mac is seen.
func TestLoadCanBeRead(t *testing.T) {
	b, err := unix.SysctlRaw("vm.loadavg")
	if err != nil || len(b) < 24 || b[17]|b[16] == 0 {
		t.Fatal(b, err)
	}
	loaded()
}
