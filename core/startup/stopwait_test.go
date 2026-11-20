//go:build preentest

package startup

import (
	"context"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"gitlab.com/koushamad/preen/core/launchd"
)

// stepClock is a clock that moves only when the wait sleeps, so no test waits
// 25 seconds of real time. onSleep runs at every sleep, before the clock moves.
type stepClock struct {
	mu      sync.Mutex
	t       time.Time
	sleeps  int
	onSleep func(n int) bool
}

func newStepClock(t *testing.T) *stepClock {
	c := &stepClock{t: time.Unix(5000, 0)}
	t.Cleanup(launchd.SetStopWaiterForTest(launchd.Waiter{
		Interval: launchd.StopInterval, Limit: launchd.StopLimit,
		Now: func() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t },
		Sleep: func(ctx context.Context, d time.Duration) bool {
			c.mu.Lock()
			c.sleeps++
			n := c.sleeps
			f := c.onSleep
			c.mu.Unlock()
			if f != nil && !f(n) {
				return false
			}
			if ctx.Err() != nil {
				return false
			}
			c.mu.Lock()
			c.t = c.t.Add(d)
			c.mu.Unlock()
			return true
		}}))
	return c
}

func (c *stepClock) waited() time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t.Sub(time.Unix(5000, 0))
}

// takes makes launchd take the stop request (status 0) and drop the job only at
// the n-th read of its state that follows. n 0 never drops it.
func (s *simMac) takes(label string, n int) *int {
	s.ignore["bootout"] = true
	u := s.u()
	armed, reads := false, 0
	s.hook = func(args []string) {
		if args[0] == "bootout" {
			armed = true
		}
	}
	prev := s.lc.fn
	t := s.t
	restore := SetLaunchctlForTest(func(args []string) (int, string, error) {
		if armed && strings.Join(args, " ") == "print gui/"+u+"/"+label {
			reads++
			if n > 0 && reads == n {
				s.mu.Lock()
				delete(s.loaded, label)
				s.mu.Unlock()
				s.sync()
			}
		}
		return prev(args)
	})
	t.Cleanup(restore)
	return &reads
}

func TestRemoveWaitsUntilLaunchdDropsTheJob(t *testing.T) {
	c := newStepClock(t)
	s := newSim(t)
	plist := s.agent("com.kousha.a", true)
	snap := s.take()
	reads := s.takes("com.kousha.a", 3)
	l := &memLog{}
	res, err := Remove(context.Background(), l, snap.ID, rowNamed(t, snap, "com.kousha.a").ID, false)
	if err != nil {
		t.Fatal(err)
	}
	if res.State != ResultDone || res.MovedTo == "" {
		t.Fatalf("%+v", res)
	}
	if *reads != 3 || c.sleeps != 2 || c.waited() != 2*launchd.StopInterval {
		t.Errorf("reads %d, sleeps %d, waited %v", *reads, c.sleeps, c.waited())
	}
	s.forms2("bootout gui/" + s.u() + "/com.kousha.a")
	if _, err := os.Lstat(plist); err == nil {
		t.Error("the plist did not move")
	}
}

func TestRemoveWhenLaunchdNeverDropsTheJob(t *testing.T) {
	c := newStepClock(t)
	s := newSim(t)
	plist := s.agent("com.kousha.a", true)
	snap := s.take()
	s.takes("com.kousha.a", 0)
	l := &memLog{}
	res, err := Remove(context.Background(), l, snap.ID, rowNamed(t, snap, "com.kousha.a").ID, false)
	if err != nil {
		t.Fatal(err)
	}
	if res.State != ResultFailed || res.Reason != ReasonStopFailed ||
		res.Detail != "launchd was asked to stop it and still lists it; nothing was moved" {
		t.Fatalf("%+v", res)
	}
	if c.waited() != launchd.StopLimit {
		t.Errorf("waited %v, want %v", c.waited(), launchd.StopLimit)
	}
	// The job is never loaded again, the plist stays, and the record keeps the run.
	s.forms2("bootout gui/" + s.u() + "/com.kousha.a")
	if _, err := os.Lstat(plist); err != nil || len(s.moves) != 0 {
		t.Errorf("the plist was touched: %v %v", err, s.moves)
	}
	if len(res.Runs) != 1 || res.Runs[0].Exit != 0 || strings.Contains(res.Detail, "nothing was changed") {
		t.Errorf("runs %+v detail %q", res.Runs, res.Detail)
	}
}

func TestRemoveCancelledDuringTheWait(t *testing.T) {
	c := newStepClock(t)
	s := newSim(t)
	s.agent("com.kousha.a", true)
	snap := s.take()
	s.takes("com.kousha.a", 0)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c.onSleep = func(n int) bool {
		if n == 2 {
			cancel()
			return false
		}
		return true
	}
	res, err := Remove(ctx, &memLog{}, snap.ID, rowNamed(t, snap, "com.kousha.a").ID, false)
	if err != nil {
		t.Fatal(err)
	}
	if res.State != ResultFailed || res.Reason != ReasonCancelled ||
		!strings.Contains(res.Detail, "not known whether it stopped") || strings.Contains(res.Detail, "nothing was changed") {
		t.Fatalf("%+v", res)
	}
	if c.sleeps != 2 {
		t.Errorf("sleeps %d", c.sleeps)
	}
}

func TestDisableWaitsUntilLaunchdDropsTheJob(t *testing.T) {
	c := newStepClock(t)
	s := newSim(t)
	s.agent("com.kousha.a", true)
	snap := s.take()
	s.takes("com.kousha.a", 3)
	res, err := Disable(context.Background(), &memLog{}, snap.ID, rowNamed(t, snap, "com.kousha.a").ID, false)
	if err != nil {
		t.Fatal(err)
	}
	if res.State != ResultDone || c.sleeps != 2 {
		t.Fatalf("%+v sleeps %d", res, c.sleeps)
	}
	s.forms2("disable gui/"+s.u()+"/com.kousha.a", "bootout gui/"+s.u()+"/com.kousha.a")
}

func TestDisableWhenLaunchdNeverDropsTheJob(t *testing.T) {
	c := newStepClock(t)
	s := newSim(t)
	s.agent("com.kousha.a", true)
	snap := s.take()
	s.takes("com.kousha.a", 0)
	res, err := Disable(context.Background(), &memLog{}, snap.ID, rowNamed(t, snap, "com.kousha.a").ID, false)
	if err != nil {
		t.Fatal(err)
	}
	if res.State != ResultFailed || res.Reason != ReasonStopFailed ||
		!strings.Contains(res.Detail, "launchd was asked to stop it and still lists it. It is off from the next login") {
		t.Fatalf("%+v", res)
	}
	if c.waited() != launchd.StopLimit {
		t.Errorf("waited %v", c.waited())
	}
	for _, f := range s.forms() {
		if strings.HasPrefix(f, "bootstrap") {
			t.Errorf("the job was loaded again: %q", f)
		}
	}
}

func TestDisableCancelledDuringTheWait(t *testing.T) {
	c := newStepClock(t)
	s := newSim(t)
	s.agent("com.kousha.a", true)
	snap := s.take()
	s.takes("com.kousha.a", 0)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c.onSleep = func(n int) bool {
		if n == 1 {
			cancel()
			return false
		}
		return true
	}
	res, _ := Disable(ctx, &memLog{}, snap.ID, rowNamed(t, snap, "com.kousha.a").ID, false)
	if res.State != ResultFailed || res.Reason != ReasonCancelled {
		t.Fatalf("%+v", res)
	}
}

// A stop of an app's job that launchd keeps listing fails, and nothing says it
// stopped. The wait reaches its limit.
func TestStopJobWhenTheJobStaysListed(t *testing.T) {
	c := newStepClock(t)
	f := newFoo(t)
	f.idAgent(true)
	snap := f.take()
	j := jobNamed(t, JobsOfApp(snap, "com.foo.app", f.app), "com.foo.app")
	f.takes("com.foo.app", 0)
	res, err := StopJob(context.Background(), snap.ID, j.RowID, StopOptions{Inside: f.inside})
	if err != nil {
		t.Fatal(err)
	}
	if res.State != ResultFailed || res.Reason != ReasonStopFailed || res.Loaded != Yes ||
		res.Detail != "launchd was asked to stop it and still lists it" {
		t.Fatalf("%+v", res)
	}
	if c.waited() != launchd.StopLimit {
		t.Errorf("waited %v", c.waited())
	}
	f.forms2("bootout gui/" + f.u() + "/com.foo.app")
}

// launchctl may answer that it is busy while launchd stops the job. The wait
// then reads as after status 0, and the result follows what it reads.
func TestAStopThatLaunchctlAnswersBusyIsWaitedOn(t *testing.T) {
	c := newStepClock(t)
	f := newFoo(t)
	f.idAgent(true)
	snap := f.take()
	j := jobNamed(t, JobsOfApp(snap, "com.foo.app", f.app), "com.foo.app")
	f.exit["bootout"] = 36
	f.takes("com.foo.app", 3)
	res, err := StopJob(context.Background(), snap.ID, j.RowID, StopOptions{Inside: f.inside})
	if err != nil || res.State != ResultDone || res.RunExit != 36 || res.Loaded != No || c.sleeps != 2 {
		t.Fatalf("%+v %v sleeps %d", res, err, c.sleeps)
	}
}

func TestRemoveAfterABusyAnswerFollowsWhatItReads(t *testing.T) {
	c := newStepClock(t)
	s := newSim(t)
	s.agent("com.kousha.a", true)
	snap := s.take()
	s.exit["bootout"] = 36
	s.takes("com.kousha.a", 3)
	l := &memLog{}
	res, err := Remove(context.Background(), l, snap.ID, rowNamed(t, snap, "com.kousha.a").ID, false)
	if err != nil || res.State != ResultDone || c.sleeps != 2 {
		t.Fatalf("%+v %v sleeps %d", res, err, c.sleeps)
	}
	if len(l.lines) != 2 || len(l.lines[1].Runs) != 1 || l.lines[1].Runs[0].Exit != 36 {
		t.Errorf("the record does not keep the exit status: %+v", l.lines)
	}
	// The same busy answer with a job that stays listed fails, and moves nothing.
	c2 := newStepClock(t)
	s2 := newSim(t)
	plist := s2.agent("com.kousha.b", true)
	snap2 := s2.take()
	s2.exit["bootout"] = 36
	s2.takes("com.kousha.b", 0)
	res, _ = Remove(context.Background(), &memLog{}, snap2.ID, rowNamed(t, snap2, "com.kousha.b").ID, false)
	if res.State != ResultFailed || res.Reason != ReasonStopFailed || c2.waited() != launchd.StopLimit || len(s2.moves) != 0 {
		t.Fatalf("%+v waited %v", res, c2.waited())
	}
	if _, err := os.Lstat(plist); err != nil {
		t.Errorf("the plist was touched: %v", err)
	}
}

// Sentences changes no letter and ends every part and the whole with a full stop.
func TestSentencesChangeNoLetter(t *testing.T) {
	cases := []struct {
		in   []string
		want string
	}{
		{[]string{"iTerm may write it again on its next launch"}, "iTerm may write it again on its next launch."},
		{[]string{"The plist is in your Trash", "", "Put Back restores it.", "the job was stopped"}, "The plist is in your Trash. Put Back restores it. the job was stopped."},
		{[]string{"Done!", " why? "}, "Done! why?"},
		{nil, ""},
	}
	for _, c := range cases {
		if got := Sentences(c.in...); got != c.want {
			t.Errorf("%q: got %q want %q", c.in, got, c.want)
		}
	}
}
