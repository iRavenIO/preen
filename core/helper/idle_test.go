package helper

import (
	"testing"
	"time"
)

type fakeClock struct{ t time.Time }

func (c *fakeClock) now() time.Time          { return c.t }
func (c *fakeClock) advance(d time.Duration) { c.t = c.t.Add(d) }

func TestIdleExpiresTenSecondsAfterTheLastThing(t *testing.T) {
	c := &fakeClock{t: time.Unix(1000, 0)}
	i := NewIdle(c.now, 0)
	c.advance(9 * time.Second)
	if i.Expired() {
		t.Error("expired after 9 s")
	}
	c.advance(time.Second)
	if !i.Expired() {
		t.Error("not expired after 10 s with nothing")
	}
	i.Enter() // a connection
	c.advance(time.Hour)
	if i.Expired() {
		t.Error("expired while a connection is open")
	}
	i.Enter() // a run
	i.Leave() // the connection goes
	c.advance(time.Hour)
	if i.Expired() || i.Holding() != 1 {
		t.Error("expired while a run goes on")
	}
	i.Leave() // the run ends: the time starts now
	if i.Expired() {
		t.Error("expired at once")
	}
	c.advance(9 * time.Second)
	if i.Expired() {
		t.Error("expired after 9 s")
	}
	c.advance(time.Second)
	if !i.Expired() {
		t.Error("not expired 10 s after the last thing")
	}
	i.Leave() // one Leave too many does not make it negative
	if i.Holding() != 0 {
		t.Errorf("holding %d", i.Holding())
	}
}
