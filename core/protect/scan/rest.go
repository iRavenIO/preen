package scan

// A scan has a limit on the time of its work. A loaded Mac gets part of the processor back: after each piece of work the
// walk of the files waits for a quarter of the time the work took. It reads one
// file at a time as it is, so nothing else is to be limited. Nothing is left
// out, and a Mac that is not loaded is not waited for.

import (
	"context"
	"time"

	"golang.org/x/sys/unix"
)

const (
	// maxRests is the most all rests of one scan take together.
	maxRests = 5 * time.Minute
	// outOfTimeNote is said when a scan met its limit.
	outOfTimeNote = "The scan did not get through everything in the time it has. What it did not look at counts as not checked."
)

// restAfter is how much work is done between two rests; a test makes it small.
var restAfter = 200 * time.Millisecond

// withLimit lets the scan work for d, rests not counted. The function it gives
// ends the clock and says whether the limit ended the scan: then the scan goes
// on to its result as one that was not stopped, and checked only in part.
func (s *scanner) withLimit(parent context.Context, d time.Duration) (ranOut func() bool) {
	if s.sm.Limit > 0 {
		d = s.sm.Limit
	}
	timed, cancel := context.WithCancel(parent)
	s.ctx, s.end = timed, time.Now().Add(d)
	s.timer = time.AfterFunc(d, cancel)
	if s.sm.Started != nil {
		s.sm.Started(cancel)
	}
	return func() bool {
		s.timer.Stop()
		out := parent.Err() == nil && timed.Err() != nil
		cancel()
		s.ctx = parent
		return out
	}
}

// loaded says that more wants to run than the Mac has processors, by the load
// of the last minute. A load that cannot be read is no load.
func loaded() bool {
	// struct loadavg: three fixed point numbers of 32 bits, padding, the scale.
	b, err := unix.SysctlRaw("vm.loadavg")
	n, nerr := unix.SysctlUint32("hw.ncpu")
	if err != nil || nerr != nil || len(b) < 24 {
		return false
	}
	number := func(at, size int) (v uint64) {
		for i := at + size - 1; i >= at; i-- {
			v = v<<8 | uint64(b[i])
		}
		return v
	}
	scale := number(16, 8)
	return scale > 0 && number(0, 4) > scale*uint64(n)
}

// rest counts the time a file took, and waits when it is due.
func (s *scanner) rest(took time.Duration) {
	s.worked += took
	if s.worked < restAfter {
		return
	}
	busy, wait := s.sm.Busy, s.sm.Wait
	if busy == nil {
		busy = loaded
	}
	pause := min(s.worked/4, maxRests-s.rested)
	s.worked = 0
	if pause <= 0 || !busy() {
		return
	}
	s.rested += pause
	// The clock of the limit stands still for the rest.
	if s.timer != nil {
		if !s.timer.Stop() {
			return
		}
		left := time.Until(s.end)
		defer func() {
			s.end = time.Now().Add(left)
			s.timer.Reset(left)
		}()
	}
	if wait != nil {
		wait(pause)
		return
	}
	select {
	case <-s.ctx.Done():
	case <-time.After(pause):
	}
}
