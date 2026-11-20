package launchd

import (
	"context"
	"testing"
	"time"
)

// fakeClock is a clock that only moves when the wait sleeps.
type fakeClock struct {
	t      time.Time
	sleeps int
}

func (c *fakeClock) waiter() Waiter {
	return Waiter{Interval: StopInterval, Limit: StopLimit,
		Now: func() time.Time { return c.t },
		Sleep: func(ctx context.Context, d time.Duration) bool {
			if ctx.Err() != nil {
				return false
			}
			c.sleeps++
			c.t = c.t.Add(d)
			return true
		}}
}

func TestWaitDefaultsAreTheDesignOnes(t *testing.T) {
	if StopInterval != 250*time.Millisecond || StopLimit != 25*time.Second {
		t.Fatalf("interval %v limit %v", StopInterval, StopLimit)
	}
}

func TestWaitGoneOnTheThirdRead(t *testing.T) {
	c := &fakeClock{t: time.Unix(1000, 0)}
	reads := 0
	got := c.waiter().Gone(context.Background(), func(context.Context) Seen {
		reads++
		if reads < 3 {
			return SeenListed
		}
		return SeenGone
	})
	if got != WaitGone || reads != 3 || c.sleeps != 2 {
		t.Fatalf("got %v reads %d sleeps %d", got, reads, c.sleeps)
	}
}

func TestWaitNeverDropsEndsAtTheLimit(t *testing.T) {
	c := &fakeClock{t: time.Unix(1000, 0)}
	reads := 0
	got := c.waiter().Gone(context.Background(), func(context.Context) Seen { reads++; return SeenListed })
	if got != WaitListed {
		t.Fatalf("got %v", got)
	}
	if c.t.Sub(time.Unix(1000, 0)) != StopLimit || reads != 101 {
		t.Fatalf("waited %v with %d reads", c.t.Sub(time.Unix(1000, 0)), reads)
	}
}

func TestWaitCancelDuringTheWait(t *testing.T) {
	c := &fakeClock{t: time.Unix(1000, 0)}
	ctx, cancel := context.WithCancel(context.Background())
	reads := 0
	got := c.waiter().Gone(ctx, func(context.Context) Seen {
		reads++
		if reads == 2 {
			cancel()
		}
		return SeenListed
	})
	if got != WaitCancelled || reads != 2 {
		t.Fatalf("got %v reads %d", got, reads)
	}
}

func TestWaitCancelledBeforeItReadsNothing(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	reads := 0
	if got := (Waiter{Limit: time.Second}).Gone(ctx, func(context.Context) Seen { reads++; return SeenGone }); got != WaitCancelled || reads != 0 {
		t.Fatalf("got %v reads %d", got, reads)
	}
}

func TestWaitUnknownEndsAtOnce(t *testing.T) {
	c := &fakeClock{t: time.Unix(1000, 0)}
	reads := 0
	got := c.waiter().Gone(context.Background(), func(context.Context) Seen { reads++; return SeenUnknown })
	if got != WaitUnknown || reads != 1 || c.sleeps != 0 {
		t.Fatalf("got %v reads %d sleeps %d", got, reads, c.sleeps)
	}
}
